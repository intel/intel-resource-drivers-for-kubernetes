//
// Copyright (C) 2022-2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package main

import (
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/dynamic-resource-allocation/deviceattribute"
	"k8s.io/dynamic-resource-allocation/kubeletplugin"
	"k8s.io/dynamic-resource-allocation/resourceslice"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	cdiapi "tags.cncf.io/container-device-interface/pkg/cdi"

	cdihelpers "github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/cdihelpers"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/discovery"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/vfio"
)

// firmwareAttributePrefix is prepended to the firmware name to get the name of
// the Device.DeviceAttribute announcing the firmware version, e.g. firmware_gfx_data.
const firmwareAttributePrefix = "firmware_"

type nodeState struct {
	sync.Mutex
	CdiCache               *cdiapi.Cache
	Allocatable            interface{}
	Prepared               ClaimPreparations
	PreparedClaimsFilePath string
	NodeName               string
	SysfsRoot              string
	ManageBinding          bool
	SkipVFIOLegacy         bool
	MaxGPUShares           int
}

func newNodeState(detectedDevices map[string]*device.DeviceInfo, cdiRoots []string, preparedClaimFilePath, sysfsRoot, nodeName string, manageBinding, skipVFIOLegacy bool, maxGPUShares int) (*nodeState, error) {
	for ddev := range detectedDevices {
		klog.V(3).Infof("new device: %+v", ddev)
	}

	klog.V(5).Info("Refreshing CDI registry")
	if err := cdiapi.Configure(cdiapi.WithSpecDirs(cdiRoots...)); err != nil {
		return nil, fmt.Errorf("unable to refresh the CDI registry: %v", err)
	}

	cdiCache := cdiapi.GetDefaultCache()

	if err := cdihelpers.AddDetectedDevicesToCDIRegistry(cdiCache, detectedDevices, skipVFIOLegacy); err != nil {
		return nil, fmt.Errorf("unable to add detected devices to CDI registry: %v", err)
	}

	// hack for tests on slow machines
	time.Sleep(250 * time.Millisecond)

	klog.V(5).Info("Allocatable devices after CDI registry refresh:")
	for duid, ddev := range detectedDevices {
		klog.V(5).Infof("CDI device: %v : %+v", duid, ddev)
	}

	preparedClaims, err := GetOrCreatePreparedClaims(preparedClaimFilePath)
	if err != nil {
		klog.Errorf("Error getting prepared claims: %v", err)
		return nil, fmt.Errorf("failed to get prepared claims: %v", err)
	}

	if maxGPUShares < 1 || maxGPUShares > device.MaxGPUSharesLimit {
		return nil, fmt.Errorf("invalid maximum number of GPU shares: %v, it has to be between 1 and %v", maxGPUShares, device.MaxGPUSharesLimit)
	}

	klog.V(5).Info("Creating NodeState")
	state := nodeState{
		CdiCache:               cdiCache,
		Allocatable:            detectedDevices,
		Prepared:               preparedClaims,
		PreparedClaimsFilePath: preparedClaimFilePath,
		SysfsRoot:              sysfsRoot,
		NodeName:               nodeName,
		ManageBinding:          manageBinding,
		SkipVFIOLegacy:         skipVFIOLegacy,
		MaxGPUShares:           maxGPUShares,
	}

	allocatableDevices, ok := state.Allocatable.(map[string]*device.DeviceInfo)
	if !ok {
		return nil, fmt.Errorf("unexpected type for state.Allocatable")
	}
	for duid, ddev := range allocatableDevices {
		klog.V(5).Infof("Allocatable device: %v : %+v", duid, ddev)
	}

	return &state, nil
}

// addFirmwareAttributes adds one 'firmware_<name>' Device.DeviceAttribute per known
// firmware of the device, with firmware version as the attribute value. Firmware
// entries that cannot be represented as a valid device attribute, or that do not fit
// into the per device attributes limit, are skipped.
func addFirmwareAttributes(newDevice *resourcev1.Device, gpu *device.DeviceInfo) {
	for _, firmwareName := range slices.Sorted(maps.Keys(gpu.Firmware)) {
		version := gpu.Firmware[firmwareName]
		attributeName := firmwareAttributePrefix + firmwareName

		if errs := validation.IsCIdentifier(attributeName); len(errs) > 0 {
			klog.Errorf("Cannot publish firmware %v of device %v: %q is not a valid attribute name: %v", firmwareName, gpu.UID, attributeName, errs)
			continue
		}

		if len(attributeName) > resourcev1.DeviceMaxIDLength {
			klog.Errorf("Cannot publish firmware %v of device %v: attribute name %q is longer than %v characters", firmwareName, gpu.UID, attributeName, resourcev1.DeviceMaxIDLength)
			continue
		}

		if len(version) > resourcev1.DeviceAttributeMaxValueLength {
			klog.Errorf("Cannot publish firmware %v of device %v: version %q is longer than %v characters", firmwareName, gpu.UID, version, resourcev1.DeviceAttributeMaxValueLength)
			continue
		}

		if len(newDevice.Attributes)+len(newDevice.Capacity) >= resourcev1.ResourceSliceMaxAttributesAndCapacitiesPerDevice {
			klog.Errorf("Cannot publish firmware %v of device %v: limit of %v attributes and capacities per device is reached", firmwareName, gpu.UID, resourcev1.ResourceSliceMaxAttributesAndCapacitiesPerDevice)
			return
		}

		newDevice.Attributes[resourcev1.QualifiedName(attributeName)] = resourcev1.DeviceAttribute{StringValue: &version}
	}
}

// GetResources returns resourceslice.DriverResources based on the current node state.
func (s *nodeState) GetResources() resourceslice.DriverResources {
	s.Lock()
	defer s.Unlock()

	devices := []resourcev1.Device{}

	allocatableDevices, _ := s.Allocatable.(map[string]*device.DeviceInfo)

	for gpuUID, gpu := range allocatableDevices {
		sriovSupported := gpu.MaxVFs > 0
		amcSupported := gpu.I2CName != ""
		newDevice := resourcev1.Device{
			Name: gpuUID,
			Attributes: map[resourcev1.QualifiedName]resourcev1.DeviceAttribute{
				"model": {
					StringValue: &gpu.ModelName,
				},
				"family": {
					StringValue: &gpu.FamilyName,
				},
				"driver": {
					StringValue: &gpu.CurrentDriver,
				},
				"sriov": {
					BoolValue: &sriovSupported,
				},
				"amc": {
					BoolValue: &amcSupported,
				},
				"type": {
					StringValue: &gpu.DeviceType,
				},
				"pciId": {
					StringValue: &gpu.Model,
				},
				// Deprecated: will be removed in 1.0.0 release, use 'resource.kubernetes.io/pciBusID'.
				"pciAddress": {
					StringValue: &gpu.PCIAddress,
				},
				"subVendorId": {
					StringValue: &gpu.SubVendorId,
				},
				"subDeviceId": {
					StringValue: &gpu.SubDeviceId,
				},
				"health": {
					StringValue: ptr.To(gpu.Health()),
				},
				deviceattribute.StandardDeviceAttributePCIeRoot: {
					StringValue: &gpu.PCIRoot,
				},
				deviceattribute.StandardDeviceAttributePCIBusID: {
					StringValue: &gpu.PCIAddress,
				},
			},
			Capacity: s.deviceCapacity(gpu),
		}

		if s.MaxGPUShares > 1 && !gpu.IsVFIOBound() {
			newDevice.AllowMultipleAllocations = ptr.To(true)
		}

		// Only add numaNode when the device has one.
		if gpu.NUMANode != nil {
			newDevice.Attributes[deviceattribute.StandardDeviceAttributeNUMANode] = resourcev1.DeviceAttribute{
				IntValue: gpu.NUMANode,
			}
		}

		// pciRoot Device.DeviceAttribute is deprecated: will be removed in 1.0.0 release, use resource.kubernetes.io/pcieRoot'.
		// For backwards compatibility, strip domain, only bus was in the value.
		if len(gpu.PCIRoot) > 0 {
			parts := strings.Split(gpu.PCIRoot, ":")
			if len(parts) == 2 {
				newDevice.Attributes["pciRoot"] = resourcev1.DeviceAttribute{
					StringValue: &parts[1],
				}
			}
		}

		addFirmwareAttributes(&newDevice, gpu)

		// One DeviceTaint per unhealthy HealthStatus entry.
		// driver-managed UnhealthyTypes get the "health-" prefix.
		// xpumd-managed UnhealthyTypes get the "health-xpumd-" prefix.
		unhealthyTypes := []string{}
		for healthType, healthStatus := range gpu.HealthStatus {
			if healthStatus == device.HealthUnhealthy {
				unhealthyTypes = append(unhealthyTypes, healthType)
			}
		}

		sort.Strings(unhealthyTypes)
		unsupportedHealth := false
		for _, healthType := range unhealthyTypes {
			prefix := "health-"
			if !device.HealthCustomList[healthType] {
				prefix = "health-xpumd-"
			}

			key := prefix + healthType
			if errs := validation.IsValidLabelValue(key); len(errs) > 0 {
				klog.Errorf("Cannot taint device %v with health type %v: %q is not a valid label value: %v. Tainting with %q", gpuUID, healthType, key, errs, device.UnsupportedHealthTaintKey)
				unsupportedHealth = true
				continue
			}

			newDevice.Taints = append(newDevice.Taints, resourcev1.DeviceTaint{
				Key:    key,
				Effect: resourcev1.DeviceTaintEffectNoExecute,
			})
		}

		// Taint the device with a generic key if it has unsupported health type.
		if unsupportedHealth {
			newDevice.Taints = append(newDevice.Taints, resourcev1.DeviceTaint{
				Key:    device.UnsupportedHealthTaintKey,
				Effect: resourcev1.DeviceTaintEffectNoExecute,
			})
		}

		// Taint the device if it is not bound to any kernel driver and binding
		// management is disabled.
		if gpu.CurrentDriver == "" && !s.ManageBinding {
			newDevice.Taints = append(newDevice.Taints, resourcev1.DeviceTaint{
				Key:    device.UnboundUnmanagedTaintKey,
				Effect: resourcev1.DeviceTaintEffectNoSchedule,
			})
		}

		devices = append(devices, newDevice)
	}

	return resourceslice.DriverResources{Pools: map[string]resourceslice.Pool{
		s.NodeName: {Slices: []resourceslice.Slice{{Devices: devices}}}}}
}

// deviceCapacity returns the capacity of a GPU or of a VF for the ResourceSlice. When GPU sharing
// is enabled, the capacities also get a request policy that tells the scheduler how much of them a
// single claim consumes.
func (s *nodeState) deviceCapacity(gpu *device.DeviceInfo) map[resourcev1.QualifiedName]resourcev1.DeviceCapacity {

	memory := resourcev1.DeviceCapacity{Value: *resource.NewQuantity(0, resource.BinarySI)}
	cores := resourcev1.DeviceCapacity{Value: *resource.NewQuantity(0, resource.DecimalSI)}

	if !gpu.IsVFIOBound() {
		memory.Value = resource.MustParse(fmt.Sprintf("%vMi", gpu.MemoryMiB))
		cores.Value = *resource.NewQuantity(int64(gpu.Millicores), resource.DecimalSI)

		if s.MaxGPUShares > 1 {
			memory.RequestPolicy = capacityRequestPolicy(memory.Value, s.MaxGPUShares)
			cores.RequestPolicy = capacityRequestPolicy(cores.Value, s.MaxGPUShares)
		}
	}

	return map[resourcev1.QualifiedName]resourcev1.DeviceCapacity{
		"memory":     memory,
		"millicores": cores,
	}
}

func capacityRequestPolicy(total resource.Quantity, maxGPUShares int) *resourcev1.CapacityRequestPolicy {
	if total.IsZero() {
		return nil
	}

	return &resourcev1.CapacityRequestPolicy{
		Default: ptr.To(total.DeepCopy()),
		ValidRange: &resourcev1.CapacityRequestPolicyRange{
			Min: resource.NewQuantity(max(total.Value()/int64(maxGPUShares), 1), total.Format),
		},
	}
}

// Prepare handles single ResourceClaim devices preparation, including changing
// kernel driver if needed. Returns bool indicating if new ResourceSlice needs
// to be published, and the PrepareResult that will be forwarded to the kubelet.
func (s *nodeState) Prepare(ctx context.Context, claim *resourcev1.ResourceClaim) (needToPublishSlice bool, prepareResult kubeletplugin.PrepareResult) {
	s.Lock()
	defer s.Unlock()

	var err error
	preparedDevices := []PreparedDevice{}
	allocatableDevices, _ := s.Allocatable.(map[string]*device.DeviceInfo)

	for _, allocatedDevice := range claim.Status.Allocation.Devices.Results {
		// ATM the only pool is cluster node's pool: all devices on current node.
		if allocatedDevice.Driver != device.DriverName || allocatedDevice.Pool != s.NodeName {
			klog.FromContext(ctx).Info("ignoring claim allocation device", "device", allocatedDevice, "expected pool", s.NodeName, "expected driver", device.DriverName)
			continue
		}

		allocatableDevice, found := allocatableDevices[allocatedDevice.Device]
		if !found {
			prepareResult.Err = fmt.Errorf("could not find allocatable device %v (pool %v)", allocatedDevice.Device, allocatedDevice.Pool)
			return
		}

		// Protection against force-deleted claims making cluster think the device is free.
		adminAccess := ptr.Deref(allocatedDevice.AdminAccess, false)
		deviceOccupied := s.isDeviceShareUsedAlready(allocatedDevice.Device, allocatedDevice.Pool, allocatedDevice.ShareID, claim.UID)
		if deviceOccupied {
			if !adminAccess {
				prepareResult.Err = fmt.Errorf(
					"device %v (pool %v) is already allocated to another claim and cannot be prepared without adminAccess flag",
					allocatedDevice.Device, allocatedDevice.Pool)
				return
			}
			// else: adminAccess.
			if allocatableDevice.IsVFIOBound() {
				klog.FromContext(ctx).Info("GPU is bound to VFIO, ignoring this device for adminAccess", "device", allocatableDevice.PCIAddress)
				continue
			}
		}

		// Prevent cases where claim requests Unhealthy devices but without admin access, and the device is in survivability mode.
		if !adminAccess && allocatableDevice.Survivability {
			prepareResult.Err = fmt.Errorf(
				"device %v (pool %v) is in survivability mode and cannot be prepared without adminAccess flag",
				allocatedDevice.Device, allocatedDevice.Pool)
			return
		}

		needToPublishSlice, err = s.prepareDeviceForClaim(claim, allocatedDevice, allocatableDevice, adminAccess)
		if err != nil {
			prepareResult.Err = err
			return
		}

		newDevice := PreparedDevice{
			KubeletpluginDevice: kubeletplugin.Device{
				Requests:     []string{allocatedDevice.Request},
				PoolName:     allocatedDevice.Pool,
				DeviceName:   allocatedDevice.Device,
				ShareID:      allocatedDevice.ShareID,
				CDIDeviceIDs: deviceCDINames(allocatableDevice, adminAccess),
				Metadata: &kubeletplugin.DeviceMetadata{
					Attributes: deviceMetadataAttributes(allocatableDevice),
				},
			},
			AdminAccess: adminAccess,
		}
		preparedDevices = append(preparedDevices, newDevice)
	}

	s.Prepared[claim.UID] = ClaimPreparation{
		PreparedDevices: preparedDevices,
		Namespace:       claim.Namespace,
		Name:            claim.Name,
	}

	if err = WritePreparedClaimsToFile(s.PreparedClaimsFilePath, s.Prepared); err != nil {
		klog.Errorf("Error writing prepared claims to file: %v", err)
		prepareResult.Err = fmt.Errorf("failed to write prepared claims to file: %v", err)

		return
	}

	klog.V(5).Infof("Created prepared claim %v allocation", claim.UID)
	prepareResult = s.Prepared[claim.UID].PrepareResult()

	return
}

func deviceMetadataAttributes(allocatableDevice *device.DeviceInfo) map[string]resourcev1.DeviceAttribute {
	attributes := map[string]resourcev1.DeviceAttribute{
		string(deviceattribute.StandardDeviceAttributePCIBusID): {
			StringValue: &allocatableDevice.PCIAddress,
		},
	}

	if allocatableDevice.PCIRoot != "" {
		attributes[string(deviceattribute.StandardDeviceAttributePCIeRoot)] = resourcev1.DeviceAttribute{
			StringValue: &allocatableDevice.PCIRoot,
		}
	}

	if allocatableDevice.NUMANode != nil {
		attributes[string(deviceattribute.StandardDeviceAttributeNUMANode)] = resourcev1.DeviceAttribute{
			IntValue: allocatableDevice.NUMANode,
		}
	}

	return attributes
}

// prepareDeviceForClaim binds the device to the kernel driver that the device class of the claim
// request needs, and returns whether a new ResourceSlice has to be published.
func (s *nodeState) prepareDeviceForClaim(claim *resourcev1.ResourceClaim,
	allocatedDevice resourcev1.DeviceRequestAllocationResult, allocatableDevice *device.DeviceInfo,
	adminAccess bool) (bool, error) {
	deviceClassName := s.getRequestDeviceClassNameFromClaim(allocatedDevice.Request, claim)
	klog.V(5).Infof("Device class name for request %v: %v", allocatedDevice.Request, deviceClassName)

	// Preparing a device binds it to the kernel driver the requested device class needs, which
	// pulls the device from under the workloads that are already using it through the other
	// kind of driver. Without sharing this cannot happen: a device in use by another claim is
	// rejected by the caller, unless the claim has adminAccess, and such claim does not get the
	// device re-bound either.
	vfioRequested := deviceClassName == device.VFIODeviceClassName
	if s.MaxGPUShares > 1 && !adminAccess && vfioRequested != allocatableDevice.IsVFIOBound() &&
		s.isDeviceShareUsedAlready(allocatedDevice.Device, allocatedDevice.Pool, nil, claim.UID) {
		return false, fmt.Errorf(
			"device %v (pool %v) is shared with another claim and cannot be re-bound to the kernel driver that device class %v needs",
			allocatedDevice.Device, allocatedDevice.Pool, deviceClassName)
	}

	if vfioRequested {
		klog.V(5).Infof("Device %v is requested as VFIO device, preparing with VFIO driver", allocatableDevice.PCIAddress)
		needToPublishSlice, err := s.prepareVFIODevice(allocatableDevice)
		if err != nil {
			return needToPublishSlice, fmt.Errorf("failed to prepare VFIO device %v: %v", allocatableDevice.PCIAddress, err)
		}

		return needToPublishSlice, nil
	}

	klog.V(5).Infof("Device %v is requested as regular GPU device, preparing with DRM driver", allocatableDevice.PCIAddress)
	needToPublishSlice, err := s.prepareDRMDevice(allocatableDevice)
	// Skip error for adminAccess claims, xpumd might make use of the device still.
	if !adminAccess && err != nil {
		return needToPublishSlice, fmt.Errorf("failed to prepare DRM device %v: %v", allocatableDevice.PCIAddress, err)
	}

	return needToPublishSlice, nil
}

// deviceCDINames returns the names of the CDI devices that the kubelet should inject into the
// container for the prepared device. Both, VFIO and DRM devices are considered.
func deviceCDINames(allocatableDevice *device.DeviceInfo, adminAccess bool) []string {
	klog.V(5).Infof("Getting CDI device names for allocatable device %v with adminAccess %v", allocatableDevice.UID, adminAccess)

	cdiNames := []string{}
	// This function is called from ValidatePreparedClaim, so it may encounter devices that are no longer present
	// or have changed since the claim was prepared.
	if allocatableDevice.CurrentDriver == "" {
		return cdiNames
	}

	// No CDI devices corresponding to DRM device are added in cases when:
	// - the GPU is in survivability mode, in this mode there is no /dev/dri/ device;
	// - the GPU is unhealthy and ResourceClaim is without AdminAccess;
	if !allocatableDevice.Survivability && (adminAccess || allocatableDevice.Health() != device.HealthUnhealthy) {
		cdiNames = append(cdiNames, allocatableDevice.CDIName())
	}

	if adminAccess || allocatableDevice.Survivability {
		// MEI device is needed for the firmware reflashing of a device in survivability mode, and it is
		// added to admin access claims, e.g. for the firmware version query of a monitoring deployment.
		if allocatableDevice.MEIName != "" {
			klog.V(5).Infof("Adding MEI CDI device for device %v with MEI name %v", allocatableDevice.UID, allocatableDevice.MEIName)
			cdiNames = append(cdiNames, allocatableDevice.MEICDIName())
		}

		// I2C device is needed for AMC access.
		if allocatableDevice.I2CName != "" {
			klog.V(5).Infof("Adding I2C CDI device for device %v with I2C name %v", allocatableDevice.UID, allocatableDevice.I2CName)
			cdiNames = append(cdiNames, allocatableDevice.I2CCDIName())
		}
	}

	return cdiNames
}

// ValidatePreparedClaim returns true if the cached preparation of the claim with given UID is
// still up to date. Allocatable devices and their CDI devices are rediscovered on every driver
// start, while prepared claims are restored from the checkpoint file, so what was prepared before
// can be stale: a device may be gone from the node altogether, or its cardName, renderDName or
// MEIName may have changed, e.g. after a node reboot. A stale claim has to be prepared again.
func (s *nodeState) ValidatePreparedClaim(claimUID types.UID) bool {
	s.Lock()
	defer s.Unlock()

	claimPreparation, found := s.Prepared[claimUID]
	if !found {
		klog.V(5).Infof("Claim %v is not prepared", claimUID)
		return false
	}

	allocatableDevices, _ := s.Allocatable.(map[string]*device.DeviceInfo)

	for _, preparedDevice := range claimPreparation.PreparedDevices {
		deviceName := preparedDevice.KubeletpluginDevice.DeviceName

		// ATM the only pool is cluster node's pool: all devices on current node.
		if preparedDevice.KubeletpluginDevice.PoolName != s.NodeName {
			klog.V(5).Infof("Prepared device %v of claim %v is from pool %v, expected pool %v",
				deviceName, claimUID, preparedDevice.KubeletpluginDevice.PoolName, s.NodeName)
			return false
		}

		allocatableDevice, found := allocatableDevices[deviceName]
		if !found {
			klog.V(5).Infof("Prepared device %v of claim %v is not among %v allocatable devices",
				deviceName, claimUID, len(allocatableDevices))
			return false
		}

		// The set of CDI devices of a GPU depends on its MEIName and on whether it is in
		// survivability mode, both of which can have changed since the claim was prepared.
		expectedCDINames := deviceCDINames(allocatableDevice, preparedDevice.AdminAccess)
		if !slices.Equal(preparedDevice.KubeletpluginDevice.CDIDeviceIDs, expectedCDINames) {
			klog.V(5).Infof("Prepared device %v of claim %v has CDI devices %v, expected %v",
				deviceName, claimUID, preparedDevice.KubeletpluginDevice.CDIDeviceIDs, expectedCDINames)
			return false
		}

		// There's no need to check CDI device contents because the kubelet is given just the
		// identities of the CDI devices, and they can have deviceNodes different from the previous
		// time when this claim was prepared.
	}

	return true
}

// isDeviceShareUsedAlready returns true if the given share is already in use
// in some other claim without adminAccess flag.
func (s *nodeState) isDeviceShareUsedAlready(deviceName, poolName string, shareID *types.UID, claimUID types.UID) bool {
	for preparedClaimUID, claimPreparation := range s.Prepared {
		// Ignore currently processed claim if it was prepared before.
		if preparedClaimUID == claimUID {
			continue
		}

		for _, preparedDevice := range claimPreparation.PreparedDevices {
			if preparedDevice.AdminAccess {
				continue
			}
			if preparedDevice.KubeletpluginDevice.DeviceName != deviceName ||
				preparedDevice.KubeletpluginDevice.PoolName != poolName {
				continue
			}
			if shareID == nil || ptr.Deref(preparedDevice.KubeletpluginDevice.ShareID, "") == ptr.Deref(shareID, "") {
				return true
			}
		}
	}
	return false
}

// RefreshDeviceOnDriverEvent rediscovers the device information and returns bool indicating
// if the device was updated and an updated ResourceSlice needs to be published.
func (s *nodeState) RefreshDeviceOnDriverEvent(pciAddress, expectedDriver string) (bool, error) {
	s.Lock()
	defer s.Unlock()
	needToPublish := false
	needToUpdateCDI := false

	discoveredDeviceInfo, discoveredDeviceInfoErr := discovery.DiscoverPCIDevice(path.Join(s.SysfsRoot, device.SysfsPCIDevicesPath, pciAddress), s.SysfsRoot)
	cachedDeviceInfo, cachedDeviceInfoErr := s.getAllocatableByPCIAddress(pciAddress)
	// cachedDeviceInfoErr, discoveredDeviceInfoErr
	// 0 - 0 : compare fields
	// 0 - 1 : device disappeared?
	// 1 - 0 : new device appeared (e.g. a VF)
	// 1 - 1 : what is happening in udev?!!1!
	//         do we lack permission to discover or sysfs mismounted / mistargeted via env var ?! Just log the error.
	switch {
	case cachedDeviceInfoErr != nil && discoveredDeviceInfoErr != nil:
		klog.Errorf("Device with PCI address %s is not discoverable and was not in allocatable devices: %v. Is sysfs mounted correctly at %v?", pciAddress, discoveredDeviceInfoErr, s.SysfsRoot)
	case cachedDeviceInfoErr == nil && discoveredDeviceInfoErr != nil:
		needToPublish = true
		if s.isDeviceInPreparedClaims(pciAddress, "") {
			// Keep the device in the ResourceSlice so that the workload using it can see why it fails.
			klog.Warningf("Previously discoverable device with PCI address %s is no longer discoverable and is in use, tainting it.", pciAddress)
			cachedDeviceInfo.HealthStatus[device.HealthStatusDeviceAbsent] = device.HealthUnhealthy
			break
		}

		klog.Infof("Previously discoverable device with PCI address %s is no longer discoverable and is not in use, removing it.", pciAddress)
		s.removeAllocatableByPCIAddress(pciAddress)
		if err := cdihelpers.RemoveDevices(s.CdiCache, []string{cachedDeviceInfo.UID}); err != nil {
			return needToPublish, fmt.Errorf("failed to remove device %v from CDI registry: %v", cachedDeviceInfo.UID, err)
		}
	case cachedDeviceInfoErr != nil && discoveredDeviceInfoErr == nil:
		klog.Infof("Previously undiscoverable device with PCI address %s found. Adding to allocatable devices. Device info: %+v", pciAddress, discoveredDeviceInfo)
		// Add to allocatable, CDI, indicate need to publish ResourceSlice.
		needToUpdateCDI = true
		needToPublish = true
		allocatableDevices, _ := s.Allocatable.(map[string]*device.DeviceInfo)
		allocatableDevices[discovery.DetermineDeviceName(discoveredDeviceInfo, device.DefaultNamingStyle)] = discoveredDeviceInfo
	default: // if cachedDeviceInfoErr == nil && discoveredDeviceInfoErr == nil
		needToPublish, needToUpdateCDI = s.refreshCachedDevice(cachedDeviceInfo, discoveredDeviceInfo, expectedDriver)
	}

	if needToUpdateCDI {
		if err := cdihelpers.UpdateGPUDevices(s.CdiCache, []*device.DeviceInfo{discoveredDeviceInfo}, s.SkipVFIOLegacy); err != nil {
			return needToPublish, fmt.Errorf("failed to add detected devices to CDI registry: %v", err)
		}
	}

	return needToPublish, nil
}

// refreshCachedDevice updates the cached device info of a still discoverable device based on the
// freshly discovered info. It returns bools indicating whether a new ResourceSlice needs to be
// published, and whether the CDI spec of the device needs to be updated.
// The caller is expected to hold the nodeState lock.
func (s *nodeState) refreshCachedDevice(cachedDeviceInfo, discoveredDeviceInfo *device.DeviceInfo, expectedDriver string) (bool, bool) {
	needToPublish := false
	needToUpdateCDI := false

	// Untaint if the device was observed as absent before.
	if healthStatus, found := cachedDeviceInfo.HealthStatus[device.HealthStatusDeviceAbsent]; found && healthStatus == device.HealthUnhealthy {
		cachedDeviceInfo.HealthStatus[device.HealthStatusDeviceAbsent] = device.HealthHealthy
		needToPublish = true
	}

	// Firmware reflashing, and re-probing of a device with broken firmware, change whether the
	// device is in survivability mode. Both keep the device bound to the same driver, so this
	// cannot be handled as part of the driver change below.
	if syncSurvivabilityMode(cachedDeviceInfo, discoveredDeviceInfo) {
		needToUpdateCDI = true
		needToPublish = true
	}

	if discoveredDeviceInfo.CurrentDriver != expectedDriver {
		// TODO: FIXME: expectedDriver is from udev event. Was there too much lag / lock wait that the next udev already too place and is in queue,
		// and we're processing old event? Ignore the change.
		klog.Warningf("Device %s has unexpected driver after udev event. Expected: %s, actual: %s.", cachedDeviceInfo.PCIAddress, expectedDriver, discoveredDeviceInfo.CurrentDriver)
	} else if cachedDeviceInfo.CurrentDriver != discoveredDeviceInfo.CurrentDriver {
		// Something else than the DRA driver has changed the driver.
		// - If the device was not prepared for workload Pod:
		//   - just update the cached info, no need to taint it
		// - If the device was prepared for workload Pod:
		//   - update cached info
		//   - taint the device
		cachedDeviceInfo.CurrentDriver = discoveredDeviceInfo.CurrentDriver
		cachedDeviceInfo.CardName = discoveredDeviceInfo.CardName
		cachedDeviceInfo.RenderDName = discoveredDeviceInfo.RenderDName
		cachedDeviceInfo.MemoryMiB = discoveredDeviceInfo.MemoryMiB
		cachedDeviceInfo.MEIName = discoveredDeviceInfo.MEIName
		cachedDeviceInfo.I2CName = discoveredDeviceInfo.I2CName
		cachedDeviceInfo.VFIODevice = discoveredDeviceInfo.VFIODevice
		cachedDeviceInfo.IOMMUGroup = discoveredDeviceInfo.IOMMUGroup
		cachedDeviceInfo.VFIndex = discoveredDeviceInfo.VFIndex
		if s.isDeviceShareUsedAlready(cachedDeviceInfo.UID, s.NodeName, nil, "") {
			// This taint is removed when the device is unprepared.
			cachedDeviceInfo.HealthStatus[device.HealthStatusUnexpectedDriver] = device.HealthUnhealthy
		}
		// The CDI device nodes of the device depend on the kernel driver it is bound to: DRM device
		// nodes, VFIO device nodes, or none at all when the device is unbound.
		needToUpdateCDI = true
		needToPublish = true
	} // TODO: SR-IOV: handle number of VFs changed on PF.

	return needToPublish, needToUpdateCDI
}

// syncSurvivabilityMode updates the cached device info when the device has entered or left the
// survivability mode, and returns true if the cached info was changed. A device in survivability
// mode has no DRM devices and is unusable until its firmware has been reflashed, so it is marked
// unhealthy, which taints it in the published ResourceSlice.
func syncSurvivabilityMode(cachedDeviceInfo, discoveredDeviceInfo *device.DeviceInfo) bool {
	if cachedDeviceInfo.Survivability == discoveredDeviceInfo.Survivability {
		return false
	}

	klog.Infof("Device %v survivability mode changed to %v", cachedDeviceInfo.PCIAddress, discoveredDeviceInfo.Survivability)

	cachedDeviceInfo.Survivability = discoveredDeviceInfo.Survivability
	cachedDeviceInfo.CardName = discoveredDeviceInfo.CardName
	cachedDeviceInfo.RenderDName = discoveredDeviceInfo.RenderDName
	cachedDeviceInfo.MEIName = discoveredDeviceInfo.MEIName
	cachedDeviceInfo.I2CName = discoveredDeviceInfo.I2CName

	if discoveredDeviceInfo.Survivability {
		cachedDeviceInfo.MemoryMiB = 0
		cachedDeviceInfo.HealthStatus[device.HealthStatusSurvivability] = device.HealthUnhealthy
	} else {
		delete(cachedDeviceInfo.HealthStatus, device.HealthStatusSurvivability)
	}

	return true
}

// Unprepare handles single ResourceClaim devices unpreparation, including changing.
func (s *nodeState) Unprepare(ctx context.Context, claimUID types.UID) (needToPublishSlice bool, err error) {
	s.Lock()
	defer s.Unlock()
	var unwrappedErr error

	if _, found := s.Prepared[claimUID]; !found {
		return
	}

	needToPublishSlice = s.unprepareDevices(claimUID)

	klog.V(5).Infof("Freeing devices from claim %v", claimUID)
	delete(s.Prepared, claimUID)

	// write prepared claims to file
	if unwrappedErr = WritePreparedClaimsToFile(s.PreparedClaimsFilePath, s.Prepared); unwrappedErr != nil {
		err = fmt.Errorf("failed to write prepared claims to file: %v", unwrappedErr)
	}

	return
}

// HasPreparedClaim returns true when the claim with the namespace and name is
// prepared.
func (s *nodeState) HasPreparedClaim(namespace, name string) bool {
	s.Lock()
	defer s.Unlock()

	for _, claimPreparation := range s.Prepared {
		if claimPreparation.Namespace == namespace && claimPreparation.Name == name {
			return true
		}
	}

	return false
}

func (s *nodeState) preparedDevicePCIAddress(preparedDevice PreparedDevice) (string, bool) {
	kubeletpluginDevice := preparedDevice.KubeletpluginDevice
	if kubeletpluginDevice.Metadata != nil {
		pciBusID := kubeletpluginDevice.Metadata.Attributes[string(deviceattribute.StandardDeviceAttributePCIBusID)]
		if pciBusID.StringValue != nil {
			return *pciBusID.StringValue, true
		}
	}

	// Checkpoints of older driver versions do not have device metadata.
	allocatableDevices, _ := s.Allocatable.(map[string]*device.DeviceInfo)
	if allocatableDevice, found := allocatableDevices[kubeletpluginDevice.DeviceName]; found {
		return allocatableDevice.PCIAddress, true
	}

	return "", false
}

// DevicePods returns the Pods using each of the allocatable devices, and the
// claims they use them through, keyed by device PCI address. Pods of a claim are
// looked up with claimPods. Unused devices have no Pods. A prepared claim with
// no Pods known is reported as one Pod with empty identity.
func (s *nodeState) DevicePods(claimPods func(namespace, name string) []claimPod) map[string][]devicePod {
	s.Lock()
	defer s.Unlock()

	devicePods := map[string][]devicePod{}
	allocatableDevices, _ := s.Allocatable.(map[string]*device.DeviceInfo)
	for _, allocatableDevice := range allocatableDevices {
		devicePods[allocatableDevice.PCIAddress] = []devicePod{}
	}

	for claimUID, claimPreparation := range s.Prepared {
		var pods []claimPod
		// Claims prepared by older driver versions have no namespace and name.
		if claimPreparation.Name != "" {
			pods = claimPods(claimPreparation.Namespace, claimPreparation.Name)
		}
		if len(pods) == 0 {
			pods = []claimPod{{}}
		}
		for _, preparedDevice := range claimPreparation.PreparedDevices {
			pciAddress, found := s.preparedDevicePCIAddress(preparedDevice)
			if !found {
				continue
			}
			for _, pod := range pods {
				newPod := devicePod{
					claimPod:    pod,
					ClaimName:   claimPreparation.Name,
					ClaimUID:    claimUID,
					AdminAccess: preparedDevice.AdminAccess,
				}
				// The same claim can have several shares of the device.
				if !slices.Contains(devicePods[pciAddress], newPod) {
					devicePods[pciAddress] = append(devicePods[pciAddress], newPod)
				}
			}
		}
	}

	return devicePods
}

// prepareVFIODevice is called when a GPU needs to be prepared to be used in a VM.
func (s *nodeState) prepareVFIODevice(allocatableDevice *device.DeviceInfo) (bool, error) {
	needToPublishSlice := false
	targetDriver, err := deduceTargetVFIODriver(allocatableDevice.Driver)
	if err != nil {
		return needToPublishSlice, fmt.Errorf("failed to deduce target VFIO driver for device %v: %v", allocatableDevice.PCIAddress, err)
	}

	if allocatableDevice.CurrentDriver == targetDriver {
		return needToPublishSlice, nil
	}

	// Remove old CDI device if it exists, if the device was bound.
	if allocatableDevice.IsDRMBound() {
		if err := cdihelpers.RemoveDevices(s.CdiCache, []string{allocatableDevice.UID}); err != nil {
			return needToPublishSlice, fmt.Errorf("failed to remove old GPU devices from CDI spec: %v", err)
		}
	}

	err = s.changeKernelDriver(allocatableDevice.PCIAddress, targetDriver)
	if err != nil {
		// If the driver change failed, mark the device as unhealthy and return the error.
		allocatableDevice.HealthStatus[device.DriverChangeFailed] = device.HealthUnhealthy
		needToPublishSlice = true

		return needToPublishSlice, fmt.Errorf("failed to change driver for device %v: %v", allocatableDevice.PCIAddress, err)
	}
	time.Sleep(device.DriverChangeDelay)

	// update current driver in device info after successful driver change
	allocatableDevice.CurrentDriver = targetDriver
	// If the driver change succeeded, cleanup driver change failure taint.
	delete(allocatableDevice.HealthStatus, device.DriverChangeFailed)
	needToPublishSlice = true

	// Discover iommufd-based VFIO device.
	vfioDevice, err := discovery.GetVFIODevice(allocatableDevice.PCIAddress)
	if err != nil {
		return needToPublishSlice, fmt.Errorf("failed to get VFIO device for PCI address %v: %v", allocatableDevice.PCIAddress, err)
	}
	allocatableDevice.VFIODevice = vfioDevice

	// Discover the IOMMU group for the VFIO device.
	iommuGroup, err := discovery.GetIOMMUGroup(allocatableDevice.PCIAddress)
	if err != nil {
		return needToPublishSlice, fmt.Errorf("failed to get IOMMU group for device %v: %v", allocatableDevice.PCIAddress, err)
	}
	allocatableDevice.IOMMUGroup = iommuGroup

	// Save new CDI device
	if err := cdihelpers.UpdateGPUDevices(s.CdiCache, []*device.DeviceInfo{allocatableDevice}, s.SkipVFIOLegacy); err != nil {
		return needToPublishSlice, fmt.Errorf("failed to add device %v to CDI registry: %v", allocatableDevice.PCIAddress, err)
	}

	return needToPublishSlice, nil
}

func deduceTargetVFIODriver(defaultDriver string) (string, error) {
	if defaultDriver == device.SysfsXeDriverName { // try xe-vfio-pci
		if err := vfio.EnsureKernelModuleLoaded(device.SysfsXeVFIODriverName); err == nil {
			return device.SysfsXeVFIODriverName, nil
		}
		klog.Warningf("preferred kernel module %v is not available, falling back to %v", device.SysfsXeVFIODriverName, device.SysfsVFIODriverName)
	}

	if err := vfio.EnsureKernelModuleLoaded(device.SysfsVFIODriverName); err == nil {
		return device.SysfsVFIODriverName, nil
	}

	return "", fmt.Errorf("no suitable kernel module is available [%v, %v]", device.SysfsXeVFIODriverName, device.SysfsVFIODriverName)
}

// prepareDRMDevice is called when a GPU needs to be prepared to be used in a non-VM Pod.
func (s *nodeState) prepareDRMDevice(allocatableDevice *device.DeviceInfo) (needToPublishSlice bool, err error) {
	klog.V(5).Info("prepareDRMDevice")
	var unwrappedErr error

	if unwrappedErr := vfio.EnsureKernelModuleLoaded(allocatableDevice.Driver); unwrappedErr != nil {
		klog.Errorf("kernel module %v is not loaded", allocatableDevice.Driver)
		err = fmt.Errorf("kernel module %v is not loaded", allocatableDevice.Driver)
		return
	}

	if allocatableDevice.CurrentDriver == allocatableDevice.Driver {
		return needToPublishSlice, nil
	}

	// Remove old CDI device if it exists, if the device was bound.
	if allocatableDevice.IsVFIOBound() {
		if err := cdihelpers.RemoveDevices(s.CdiCache, []string{allocatableDevice.UID}); err != nil {
			return needToPublishSlice, fmt.Errorf("failed to remove old GPU devices from CDI spec: %v", err)
		}
	}

	unwrappedErr = s.changeKernelDriver(allocatableDevice.PCIAddress, allocatableDevice.Driver)
	if unwrappedErr != nil {
		// If the driver change failed, mark the device as unhealthy and return the error.
		allocatableDevice.HealthStatus[device.DriverChangeFailed] = device.HealthUnhealthy
		needToPublishSlice = true

		err = fmt.Errorf("failed to change driver for device %v: %v", allocatableDevice.PCIAddress, unwrappedErr)
		return
	}
	time.Sleep(device.DriverChangeDelay)

	// update current driver in device info after successful driver change
	allocatableDevice.CurrentDriver = allocatableDevice.Driver
	// If the driver change succeeded, cleanup driver change failure taint.
	delete(allocatableDevice.HealthStatus, device.DriverChangeFailed)
	needToPublishSlice = true

	deviceSysfsDir := path.Join(s.SysfsRoot, device.SysfsPCIDevicesPath, allocatableDevice.PCIAddress)
	discoveredDeviceInfo, discoveryErr := discovery.DiscoverPCIDevice(deviceSysfsDir, s.SysfsRoot)
	if discoveryErr != nil {
		err = fmt.Errorf("failed to get DRM device for PCI address %v: %v", allocatableDevice.PCIAddress, discoveryErr)
		return
	}
	allocatableDevice.CardName = discoveredDeviceInfo.CardName
	allocatableDevice.RenderDName = discoveredDeviceInfo.RenderDName
	allocatableDevice.MEIName = discoveredDeviceInfo.MEIName
	allocatableDevice.I2CName = discoveredDeviceInfo.I2CName

	// Save new CDI device
	if unwrappedErr := cdihelpers.UpdateGPUDevices(s.CdiCache, []*device.DeviceInfo{allocatableDevice}, s.SkipVFIOLegacy); unwrappedErr != nil {
		err = fmt.Errorf("failed to add device %v to CDI registry: %v", allocatableDevice.PCIAddress, unwrappedErr)
		return
	}

	return
}

func (s *nodeState) getAllocatableByPCIAddress(pciAddress string) (*device.DeviceInfo, error) {
	// nolint:forcetypeassert
	allocatable := s.Allocatable.(map[string]*device.DeviceInfo)

	for _, deviceInfo := range allocatable {
		if deviceInfo.PCIAddress == pciAddress {
			return deviceInfo, nil
		}
	}

	return nil, fmt.Errorf("no device found with PCI address %s", pciAddress)
}

// removeAllocatableByPCIAddress removes the device with given PCI address from allocatable devices.
// The caller is expected to hold the nodeState lock.
func (s *nodeState) removeAllocatableByPCIAddress(pciAddress string) {
	// nolint:forcetypeassert
	allocatable := s.Allocatable.(map[string]*device.DeviceInfo)

	for deviceName, deviceInfo := range allocatable {
		if deviceInfo.PCIAddress == pciAddress {
			delete(allocatable, deviceName)
		}
	}
}

// isDeviceInPreparedClaims returns true if the device with given PCI address is used by any
// prepared claim other than ignoredClaimUID, including claims with adminAccess.
// The caller is expected to hold the nodeState lock.
func (s *nodeState) isDeviceInPreparedClaims(pciAddress string, ignoredClaimUID types.UID) bool {
	for claimUID, claimPreparation := range s.Prepared {
		if claimUID == ignoredClaimUID {
			continue
		}
		for _, preparedDevice := range claimPreparation.PreparedDevices {
			if preparedPCIAddress, found := s.preparedDevicePCIAddress(preparedDevice); found && preparedPCIAddress == pciAddress {
				return true
			}
		}
	}

	return false
}

func (s *nodeState) changeKernelDriver(pciAddress, driverName string) error {
	klog.V(5).Infof("Changing driver for device %v to %v", pciAddress, driverName)
	supportedDrivers := map[string]struct{}{
		device.SysfsI915DriverName:   {},
		device.SysfsXeDriverName:     {},
		device.SysfsVFIODriverName:   {},
		device.SysfsXeVFIODriverName: {},
	}
	if _, found := supportedDrivers[driverName]; !found {
		return fmt.Errorf("unsupported driver: %v", driverName)
	}

	if !s.ManageBinding {
		klog.Errorf("driver binding management is disabled, cannot change driver for device %v to %v", pciAddress, driverName)
		return fmt.Errorf("driver binding management is disabled, cannot change driver for device %v to %v", pciAddress, driverName)
	}

	if err := vfio.UnbindDeviceFromKernelDriver(pciAddress); err != nil {
		klog.Errorf("error unbinding device %v from current driver: %v", pciAddress, err)
		return fmt.Errorf("failed to unbind device %v from current driver: %v", pciAddress, err)
	}

	time.Sleep(device.DriverChangeDelay)

	if err := vfio.BindDeviceToDriver(pciAddress, driverName); err != nil {
		klog.Errorf("failed binding device %v to %v: %v", pciAddress, driverName, err)
		return fmt.Errorf("failed to bind device %v to driver %v: %v", pciAddress, driverName, err)
	}

	klog.V(5).Infof("Successfully changed driver for device %v to %v", pciAddress, driverName)
	return nil
}

func (s *nodeState) getRequestDeviceClassNameFromClaim(requestName string, claim *resourcev1.ResourceClaim) string {
	klog.V(5).Infof("Getting device class name for request %v in claim %v", requestName, claim.Name)

	requestNameParts := strings.SplitN(requestName, "/", 2)

	for _, deviceRequest := range claim.Spec.Devices.Requests {
		klog.V(5).Infof("Checking device request %v: %+v", deviceRequest.Name, deviceRequest)
		if deviceRequest.Name != requestNameParts[0] {
			continue
		}

		if deviceRequest.Exactly != nil {
			klog.V(5).Infof("Exact request %v: %+v", requestName, deviceRequest.Exactly)
			return deviceRequest.Exactly.DeviceClassName
		}

		if len(deviceRequest.FirstAvailable) > 0 && len(requestNameParts) == 2 {
			for _, subRequest := range deviceRequest.FirstAvailable {
				if subRequest.Name == requestNameParts[1] {
					klog.V(5).Infof("FirstAvailable request %v: %+v", requestName, subRequest)
					return subRequest.DeviceClassName
				}
			}
		}

		klog.Warningf("Could not find device class name for request %v in claim %v", requestName, claim.Name)

		return ""
	}

	klog.Warningf("Could not find request %v in claim %v", requestName, claim.Name)

	return ""
}

// unprepareDevices checks if any taints need to be cleaned up from devices.
func (s *nodeState) unprepareDevices(claimUID types.UID) bool {
	preparedClaim, found := s.Prepared[claimUID]
	needToPublishSlice := false
	if !found {
		return needToPublishSlice
	}

	klog.V(5).Infof("Freeing devices from claim %v", claimUID)

	allocatableDevices, _ := s.Allocatable.(map[string]*device.DeviceInfo)

	for _, preparedDevice := range preparedClaim.PreparedDevices {
		klog.V(5).Infof(
			"Unpreparing device %v (CDI ids: %v) for claim %v",
			preparedDevice.KubeletpluginDevice.DeviceName,
			preparedDevice.KubeletpluginDevice.CDIDeviceIDs,
			claimUID)
		allocatableDevice, found := allocatableDevices[preparedDevice.KubeletpluginDevice.DeviceName]
		if !found {
			// Could be a stuck pod after reboot.
			klog.Errorf("could not find allocatable device %v for claim %v", preparedDevice.KubeletpluginDevice.DeviceName, claimUID)
			continue
		}

		// cleanup UnexpectedDriver taint that could have been placed when the device was in use / in prepared claim, and the driver was changed.
		if allocatableDevice.HealthStatus[device.HealthStatusUnexpectedDriver] == device.HealthUnhealthy {
			klog.Infof("Cleaning up %v taint from device %v", device.HealthStatusUnexpectedDriver, allocatableDevice.PCIAddress)
			allocatableDevice.HealthStatus[device.HealthStatusUnexpectedDriver] = device.HealthHealthy
			needToPublishSlice = true
		}

		// The device disappeared while in use and was kept in the ResourceSlice tainted, remove it once it is no longer used.
		if allocatableDevice.HealthStatus[device.HealthStatusDeviceAbsent] == device.HealthUnhealthy &&
			!s.isDeviceInPreparedClaims(allocatableDevice.PCIAddress, claimUID) {
			klog.Infof("Removing absent device %v that is no longer in use", allocatableDevice.PCIAddress)
			s.removeAllocatableByPCIAddress(allocatableDevice.PCIAddress)
			if err := cdihelpers.RemoveDevices(s.CdiCache, []string{allocatableDevice.UID}); err != nil {
				klog.Errorf("failed to remove absent device %v from CDI registry: %v", allocatableDevice.UID, err)
			}
			needToPublishSlice = true
		}
	}

	return needToPublishSlice
}
