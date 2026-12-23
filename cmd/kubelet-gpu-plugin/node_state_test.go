//
// Copyright (C) 2022-2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package main

import (
	"context"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/dynamic-resource-allocation/kubeletplugin"
	"k8s.io/utils/ptr"
	cdiapi "tags.cncf.io/container-device-interface/pkg/cdi"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/fakesysfs"
	cdihelpers "github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/cdihelpers"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/discovery"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/helpers"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/plugintesthelpers"
)

func TestDeviceInfoDeepCopy(t *testing.T) {
	di := device.DeviceInfo{
		UID:         "f",
		Model:       "ff",
		CardName:    "card2",
		RenderDName: "renderD3",
		MemoryMiB:   4,
		Millicores:  5,
		DeviceType:  "fff",
		MaxVFs:      6,
		ParentUID:   "ffff",
		VFProfile:   "fffff",
		VFIndex:     7,
		MEIName:     "mei0",
	}

	dc := di.DeepCopy()

	if !reflect.DeepEqual(&di, dc) {
		t.Fatalf("device infos %v and %v do not match", di, dc)
	}
}

func errorCheck(t *testing.T, name, substr string, err error) {
	switch {
	case err == nil:
		if substr != "" {
			t.Errorf("%v: unexpected success, expected: %s", name, substr)
		}
	case substr == "":
		t.Errorf("%v: unexpected failure: %v", name, err)
	case !strings.Contains(err.Error(), substr):
		t.Errorf("%v: unexpected error: %v, expected error: %v", name, err, substr)
	}
}

func TestGetResourcesTaintsUnboundUnmanagedDevice(t *testing.T) {
	state := &nodeState{
		Allocatable: map[string]*device.DeviceInfo{
			"gpu-unprepared": {
				UID:           "gpu-unprepared",
				PCIAddress:    "0000:00:01.0",
				Model:         "0x56c0",
				ModelName:     "Flex 170",
				FamilyName:    "Data Center Flex",
				MemoryMiB:     16384,
				Driver:        "xe",
				CurrentDriver: "",
			},
			"gpu-prepared": {
				UID:           "gpu-prepared",
				PCIAddress:    "0000:00:02.0",
				Model:         "0x56c1",
				ModelName:     "Flex 140",
				FamilyName:    "Data Center Flex",
				MemoryMiB:     16384,
				Driver:        "xe",
				CurrentDriver: "xe-vfio-pci",
				IOMMUGroup:    "15",
				VFIODevice:    "vfio0",
			},
		},
		Prepared: ClaimPreparations{
			"claim-1": {
				PreparedDevices: []PreparedDevice{
					{
						KubeletpluginDevice: kubeletplugin.Device{
							DeviceName: "gpu-prepared",
						},
						AdminAccess: false,
					},
				},
			},
		},
		NodeName:      "test-node",
		ManageBinding: false,
	}

	resources := state.GetResources()
	devices := resources.Pools["test-node"].Slices[0].Devices
	if len(devices) != 2 {
		t.Fatalf("expected 2 devices, got %d", len(devices))
	}

	deviceByName := map[string]resourcev1.Device{}
	for _, dev := range devices {
		deviceByName[dev.Name] = dev
	}

	if len(deviceByName["gpu-unprepared"].Taints) != 1 || deviceByName["gpu-unprepared"].Taints[0].Key != device.UnboundUnmanagedTaintKey {
		t.Fatalf("unexpected taints: expected 1 x %v taint, got: %v", device.UnboundUnmanagedTaintKey, deviceByName["gpu-unprepared"].Taints)
	}

	if len(deviceByName["gpu-prepared"].Taints) != 0 {
		t.Fatalf("unexpected taints: expected gpu-prepared to have no taints, got: %v", deviceByName["gpu-prepared"].Taints)
	}
}

func TestGetResourcesTaintsPerUnhealthyType(t *testing.T) {
	state := &nodeState{
		Allocatable: map[string]*device.DeviceInfo{
			"gpu-unhealthy": {
				UID:           "gpu-unhealthy",
				PCIAddress:    "0000:00:01.0",
				Driver:        "xe",
				CurrentDriver: "xe",
				HealthStatus: map[string]string{
					"temperature.core.gpu":          device.HealthUnhealthy,
					"frequency":                     device.HealthHealthy,
					device.HealthStatusDeviceAbsent: device.HealthUnhealthy,
				},
			},
		},
		NodeName:      "test-node",
		ManageBinding: true,
	}

	devices := state.GetResources().Pools["test-node"].Slices[0].Devices
	if len(devices) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devices))
	}

	taints := devices[0].Taints
	if len(taints) != 2 {
		t.Fatalf("expected 2 taints, got %d: %v", len(taints), taints)
	}

	if taints[0].Key != "health-DeviceAbsent" || taints[0].Effect != resourcev1.DeviceTaintEffectNoExecute {
		t.Errorf("unexpected taint[0]:  got key=%v, effect=%v, expected key=health-DeviceAbsent, effect=NoExecute", taints[0].Key, taints[0].Effect)
	}

	if taints[1].Key != "health-xpumd-temperature.core.gpu" || taints[1].Effect != resourcev1.DeviceTaintEffectNoExecute {
		t.Errorf("unexpected taint[1]:  got key=%v, effect=%v, expected key=health-xpumd-temperature.core.gpu, effect=NoExecute", taints[1].Key, taints[1].Effect)
	}
}

func TestGetResourcesTaintsSurvivabilityMode(t *testing.T) {
	state := &nodeState{
		Allocatable: map[string]*device.DeviceInfo{
			"gpu-survivability": {
				UID:           "gpu-survivability",
				PCIAddress:    "0000:00:01.0",
				Driver:        "xe",
				CurrentDriver: "xe",
				MEIName:       "mei0",
				Survivability: true,
				HealthStatus: map[string]string{
					device.HealthStatusSurvivability: device.HealthUnhealthy,
				},
			},
		},
		NodeName:      "test-node",
		ManageBinding: true,
	}

	devices := state.GetResources().Pools["test-node"].Slices[0].Devices
	if len(devices) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devices))
	}

	if health := devices[0].Attributes["health"].StringValue; health == nil || *health != device.HealthUnhealthy {
		t.Errorf("unexpected health attribute: %v, expected %v", health, device.HealthUnhealthy)
	}

	taints := devices[0].Taints
	if len(taints) != 1 {
		t.Fatalf("expected 1 taint, got %d: %v", len(taints), taints)
	}

	if taints[0].Key != "health-Survivability" || taints[0].Effect != resourcev1.DeviceTaintEffectNoExecute {
		t.Errorf("unexpected taint: got key=%v, effect=%v, expected key=health-Survivability, effect=NoExecute", taints[0].Key, taints[0].Effect)
	}
}

func TestGetResourcesFirmwareAttributes(t *testing.T) {
	state := &nodeState{
		Allocatable: map[string]*device.DeviceInfo{
			"gpu-firmwares": {
				UID:           "gpu-firmwares",
				PCIAddress:    "0000:00:01.0",
				Driver:        "xe",
				CurrentDriver: "xe",
				Firmware: map[string]string{
					"gfx_data": "Major : 203, OEM Manufacturing Data : 5, Major VCN : 0",
					"fantable": "0.0.0.0",
					// Skipped: not a valid C identifier.
					"gfx.data": "1.2.3",
					// Skipped: attribute name longer than resourcev1.DeviceMaxIDLength.
					"gfx_data_of_the_second_subdevice": "1.2.3",
					// Skipped: version longer than resourcev1.DeviceAttributeMaxValueLength.
					"amc": strings.Repeat("1", resourcev1.DeviceAttributeMaxValueLength+1),
				},
			},
		},
		NodeName:      "test-node",
		ManageBinding: true,
	}

	devices := state.GetResources().Pools["test-node"].Slices[0].Devices
	if len(devices) != 1 {
		t.Fatalf("expected 1 device, got %d", len(devices))
	}

	expectedAttributes := map[resourcev1.QualifiedName]string{
		"firmware_gfx_data": "Major : 203, OEM Manufacturing Data : 5, Major VCN : 0",
		"firmware_fantable": "0.0.0.0",
	}

	for attributeName, attribute := range devices[0].Attributes {
		if !strings.HasPrefix(string(attributeName), firmwareAttributePrefix) {
			continue
		}

		expectedValue, expected := expectedAttributes[attributeName]
		if !expected {
			t.Errorf("unexpected firmware attribute %v: %v", attributeName, attribute)
			continue
		}

		if attribute.StringValue == nil || *attribute.StringValue != expectedValue {
			t.Errorf("unexpected value of firmware attribute %v: %v, expected %v", attributeName, attribute.StringValue, expectedValue)
		}

		delete(expectedAttributes, attributeName)
	}

	if len(expectedAttributes) != 0 {
		t.Errorf("missing firmware attributes: %v", expectedAttributes)
	}
}

func TestDeviceCDINames(t *testing.T) {
	testcases := []struct {
		name        string
		gpu         *device.DeviceInfo
		adminAccess bool
		expected    []string
	}{
		{
			name:     "regular device",
			gpu:      &device.DeviceInfo{UID: "0000-00-02-0-0x56c0", MEIName: "mei0", CardName: "card0", CurrentDriver: "xe"},
			expected: []string{"intel.com/gpu=0000-00-02-0-0x56c0"},
		},
		{
			name:        "regular device with admin access",
			gpu:         &device.DeviceInfo{UID: "0000-00-02-0-0x56c0", MEIName: "mei0", CardName: "card0", CurrentDriver: "xe"},
			adminAccess: true,
			expected:    []string{"intel.com/gpu=0000-00-02-0-0x56c0", "intel.com/gpu-mei=0000-00-02-0-0x56c0"},
		},
		{
			name:        "unhealthy device with admin access",
			gpu:         &device.DeviceInfo{UID: "0000-00-02-0-0x56c0", MEIName: "mei0", CardName: "card0", CurrentDriver: "xe", HealthStatus: map[string]string{"health-xpumd-blabla": device.HealthUnhealthy}},
			adminAccess: true,
			expected:    []string{"intel.com/gpu=0000-00-02-0-0x56c0", "intel.com/gpu-mei=0000-00-02-0-0x56c0"},
		},
		{
			name:        "unhealthy device with no admin access",
			gpu:         &device.DeviceInfo{UID: "0000-00-02-0-0x56c0", MEIName: "mei0", CardName: "card0", CurrentDriver: "xe", HealthStatus: map[string]string{"health-xpumd-blabla": device.HealthUnhealthy}},
			adminAccess: false,
			expected:    []string{},
		},
		{
			name:        "regular device without MEI device with admin access",
			gpu:         &device.DeviceInfo{UID: "0000-00-02-0-0x56c0", CardName: "card0", CurrentDriver: "xe"},
			adminAccess: true,
			expected:    []string{"intel.com/gpu=0000-00-02-0-0x56c0"},
		},
		{
			name:     "device in survivability mode",
			gpu:      &device.DeviceInfo{UID: "0000-00-02-0-0x56c0", MEIName: "mei0", Survivability: true, CurrentDriver: "xe"},
			expected: []string{"intel.com/gpu-mei=0000-00-02-0-0x56c0"},
		},
		{
			name:        "device in survivability mode with admin access",
			gpu:         &device.DeviceInfo{UID: "0000-00-02-0-0x56c0", MEIName: "mei0", Survivability: true, CurrentDriver: "xe"},
			adminAccess: true,
			expected:    []string{"intel.com/gpu-mei=0000-00-02-0-0x56c0"},
		},
		{
			name:     "device in survivability mode without MEI device",
			gpu:      &device.DeviceInfo{UID: "0000-00-02-0-0x56c0", Survivability: true, CurrentDriver: "xe"},
			expected: []string{},
		},
		{
			name:     "unbound device",
			gpu:      &device.DeviceInfo{UID: "0000-00-02-0-0x56c0"},
			expected: []string{},
		},
	}

	for _, testcase := range testcases {
		t.Run(testcase.name, func(t *testing.T) {
			got := deviceCDINames(testcase.gpu, testcase.adminAccess)

			if !reflect.DeepEqual(got, testcase.expected) {
				t.Errorf("expected CDI device names %v, got %v", testcase.expected, got)
			}
		})
	}
}

func TestGetResourcesTaintsUnsupportedHealth(t *testing.T) {
	state := &nodeState{
		Allocatable: map[string]*device.DeviceInfo{
			"gpu-unhealthy": {
				UID:          "gpu-unhealthy",
				HealthStatus: map[string]string{"invalid category": device.HealthUnhealthy},
			},
		},
		NodeName:      "test-node",
		ManageBinding: true,
	}

	taints := state.GetResources().Pools["test-node"].Slices[0].Devices[0].Taints
	if len(taints) != 1 {
		t.Fatalf("expected 1 taint, got %d: %v", len(taints), taints)
	}

	if taints[0].Key != device.UnsupportedHealthTaintKey || taints[0].Effect != resourcev1.DeviceTaintEffectNoExecute {
		t.Errorf("unexpected taint:  got key=%v, effect=%v, expected key=%v, effect=NoExecute", taints[0].Key, taints[0].Effect, device.UnsupportedHealthTaintKey)
	}
}

// TestGetResourceCapacity checks the capacity reported for a GPU,
// and that sharing request policies are added only when sharing is enabled.
//
//nolint:cyclop
func TestGetResourcesCapacity(t *testing.T) {
	newState := func(maxGPUShares int) *nodeState {
		return &nodeState{
			Allocatable: map[string]*device.DeviceInfo{
				"gpu": {
					UID:        "gpu",
					MemoryMiB:  16384,
					Millicores: device.MaxMillicores,
					DeviceType: device.GpuDeviceType,
				},
				"vf": {
					UID:        "vf",
					MemoryMiB:  8192,
					Millicores: 500,
					DeviceType: device.VfDeviceType,
				},
				"gpu-without-memory": {
					UID:        "gpu-without-memory",
					Millicores: device.MaxMillicores,
					DeviceType: device.GpuDeviceType,
				},
				"gpu-vfio": {
					UID:           "gpu-vfio",
					MemoryMiB:     16384,
					Millicores:    device.MaxMillicores,
					DeviceType:    device.GpuDeviceType,
					CurrentDriver: device.SysfsXeVFIODriverName,
				},
			},
			NodeName:      "test-node",
			ManageBinding: true,
			MaxGPUShares:  maxGPUShares,
		}
	}

	type expectedCapacity struct {
		memory    string
		cores     int64
		minMemory string
		minCores  int64
	}

	testcases := []struct {
		name         string
		maxGPUShares int
		expected     map[string]expectedCapacity
	}{
		{
			name:         "sharing disabled",
			maxGPUShares: 1,
			expected: map[string]expectedCapacity{
				"gpu":                {memory: "16384Mi", cores: 1000},
				"vf":                 {memory: "8192Mi", cores: 500},
				"gpu-without-memory": {memory: "0", cores: 1000},
				"gpu-vfio":           {memory: "0", cores: 0},
			},
		},
		{
			name:         "four shares per device",
			maxGPUShares: 4,
			expected: map[string]expectedCapacity{
				"gpu":                {memory: "16384Mi", cores: 1000, minMemory: "4096Mi", minCores: 250},
				"vf":                 {memory: "8192Mi", cores: 500, minMemory: "2048Mi", minCores: 125},
				"gpu-without-memory": {memory: "0", cores: 1000, minCores: 250},
				"gpu-vfio":           {memory: "0", cores: 0},
			},
		},
		{
			name:         "largest allowed number of shares",
			maxGPUShares: device.MaxGPUSharesLimit,
			expected: map[string]expectedCapacity{
				"gpu":                {memory: "16384Mi", cores: 1000, minMemory: "1024Mi", minCores: 62},
				"vf":                 {memory: "8192Mi", cores: 500, minMemory: "512Mi", minCores: 31},
				"gpu-without-memory": {memory: "0", cores: 1000, minCores: 62},
				"gpu-vfio":           {memory: "0", cores: 0},
			},
		},
	}

	for _, testcase := range testcases {
		t.Run(testcase.name, func(t *testing.T) {
			devices := newState(testcase.maxGPUShares).GetResources().Pools["test-node"].Slices[0].Devices
			if len(devices) != len(testcase.expected) {
				t.Fatalf("expected %d devices, got %d", len(testcase.expected), len(devices))
			}

			for _, dev := range devices {
				expected, found := testcase.expected[dev.Name]
				if !found {
					t.Fatalf("unexpected device %v", dev.Name)
				}

				// A device is only shareable when it has a policy telling how much of its
				// capacity a claim consumes.
				shareable := expected.minCores != 0
				if ptr.Deref(dev.AllowMultipleAllocations, false) != shareable {
					t.Errorf("device %v: expected allowMultipleAllocations=%v, got %v",
						dev.Name, shareable, dev.AllowMultipleAllocations)
				}

				checkCapacity(t, dev.Name, "memory", dev.Capacity["memory"], expected.memory, expected.minMemory)
				checkCapacity(t, dev.Name, "millicores", dev.Capacity["millicores"],
					fmt.Sprintf("%v", expected.cores), fmt.Sprintf("%v", expected.minCores))
			}
		})
	}
}

// checkCapacity verifies one announced capacity: its amount, and the smallest share of it a claim
// can request. An expected minimum of zero means that no request policy is expected.
func checkCapacity(t *testing.T, deviceName, capacityName string,
	got resourcev1.DeviceCapacity, expectedValue, expectedMin string) {
	t.Helper()

	if expected := resource.MustParse(expectedValue); got.Value.Cmp(expected) != 0 {
		t.Errorf("device %v: expected %v capacity %v, got %v", deviceName, capacityName, &expected, &got.Value)
	}

	if expectedMin == "" || expectedMin == "0" {
		if got.RequestPolicy != nil {
			t.Errorf("device %v: expected no %v request policy, got %+v", deviceName, capacityName, got.RequestPolicy)
		}

		return
	}

	if got.RequestPolicy == nil || got.RequestPolicy.Default == nil || got.RequestPolicy.ValidRange == nil {
		t.Fatalf("device %v: expected a %v request policy with a default and a range, got %+v",
			deviceName, capacityName, got.RequestPolicy)
	}

	// A claim that does not request the capacity consumes all of it and gets the device for its
	// exclusive use.
	if got.RequestPolicy.Default.Cmp(got.Value) != 0 {
		t.Errorf("device %v: expected %v request policy to default to the whole capacity %v, got %v",
			deviceName, capacityName, &got.Value, got.RequestPolicy.Default)
	}

	if expected := resource.MustParse(expectedMin); got.RequestPolicy.ValidRange.Min.Cmp(expected) != 0 {
		t.Errorf("device %v: expected smallest %v share of %v, got %v",
			deviceName, capacityName, &expected, got.RequestPolicy.ValidRange.Min)
	}
}

func TestIsDeviceShareUsedAlready(t *testing.T) {
	shareA := types.UID("00000000-0000-0000-0000-00000000000a")
	shareB := types.UID("00000000-0000-0000-0000-00000000000b")

	state := &nodeState{
		Allocatable: map[string]*device.DeviceInfo{
			"gpu-prepared": {
				UID:        "gpu-prepared",
				PCIAddress: "0000:00:02.0",
			},
			"gpu-shared": {
				UID:        "gpu-shared",
				PCIAddress: "0000:00:05.0",
			},
			"gpu-being-prepared": {
				UID:        "gpu-being-prepared",
				PCIAddress: "0000:00:04.0",
			},
			"gpu-free": {
				UID:        "gpu-free",
				PCIAddress: "0000:00:03.0",
			},
			"gpu-prepared-with-admin-access": {
				UID:        "gpu-prepared-with-admin-access",
				PCIAddress: "0000:00:01.0",
			},
		},
		Prepared: ClaimPreparations{
			"claim-1": {
				PreparedDevices: []PreparedDevice{
					{
						KubeletpluginDevice: kubeletplugin.Device{
							DeviceName: "gpu-prepared",
							PoolName:   "pool0",
						},
					},
				},
			},
			"claim-2": {
				PreparedDevices: []PreparedDevice{
					{
						KubeletpluginDevice: kubeletplugin.Device{
							DeviceName: "gpu-prepared-with-admin-access",
							PoolName:   "pool0",
						},
						AdminAccess: true,
					},
				},
			},
			"claim-new": {
				PreparedDevices: []PreparedDevice{
					{
						KubeletpluginDevice: kubeletplugin.Device{
							DeviceName: "gpu-being-prepared",
							PoolName:   "pool0",
						},
					},
				},
			},
			"claim-3": {
				PreparedDevices: []PreparedDevice{
					{
						KubeletpluginDevice: kubeletplugin.Device{
							DeviceName: "gpu-shared",
							PoolName:   "pool0",
							ShareID:    &shareA,
						},
					},
				},
			},
		},
	}

	testcases := []struct {
		name        string
		uid         string
		expected    bool
		expectError bool
		claimUid    types.UID
		shareID     *types.UID
	}{
		{
			name:     "prepared device",
			uid:      "gpu-prepared",
			expected: true,
			claimUid: "claim-x",
		},
		{
			name:     "unprepared device",
			uid:      "gpu-free",
			claimUid: "claim-x",
			expected: false,
		},
		{
			name:     "unknown device",
			uid:      "gpu-unknown",
			claimUid: "claim-x",
			expected: false,
		},
		{
			name:     "prepared device with admin access",
			uid:      "gpu-prepared-with-admin-access",
			claimUid: "claim-x",
			expected: false, // AdminAccess devices should not be considered prepared for exclusivity checks.
		},
		{
			name:     "already-prepared-claim repeats",
			uid:      "gpu-being-prepared",
			claimUid: "claim-new",
			expected: false, // AdminAccess devices should not be considered prepared for exclusivity checks.
		},
		{
			name:     "share of an exclusively prepared device",
			uid:      "gpu-prepared",
			claimUid: "claim-x",
			shareID:  &shareB,
			expected: false,
		},
		{
			name:     "another share of a shared device",
			uid:      "gpu-shared",
			claimUid: "claim-x",
			shareID:  &shareB,
			expected: false,
		},
		{
			name:     "share of a shared device prepared for another claim",
			uid:      "gpu-shared",
			claimUid: "claim-x",
			shareID:  &shareA,
			expected: true, // Stale preparation, e.g. left over from a force-deleted claim.
		},
		{
			name:     "shared device requested as a whole",
			uid:      "gpu-shared",
			claimUid: "claim-x",
			expected: true,
		},
		{
			name:     "share of a device prepared for the same claim",
			uid:      "gpu-shared",
			claimUid: "claim-3",
			shareID:  &shareA,
			expected: false,
		},
	}

	for _, testcase := range testcases {
		t.Run(testcase.name, func(t *testing.T) {
			got := state.isDeviceShareUsedAlready(testcase.uid, "pool0", testcase.shareID, testcase.claimUid)

			if got != testcase.expected {
				t.Fatalf("expected isDeviceShareUsedAlready()=%v, got %v", testcase.expected, got)
			}
		})
	}
}

func TestValidatePreparedClaim(t *testing.T) {
	testDirs, err := plugintesthelpers.NewTestDirs(device.DriverName)
	defer plugintesthelpers.CleanupTest(t, "TestValidatePreparedClaim", testDirs.TestRoot)
	if err != nil {
		t.Fatalf("could not create fake system dirs: %v", err)
	}

	gpuUID := "0000-0f-00-0-0x56c0"
	detectedDevice := &device.DeviceInfo{
		UID:           gpuUID,
		PCIAddress:    "0000:0f:00.0",
		Model:         "0x56c0",
		DeviceType:    "gpu",
		CardName:      "card0",
		RenderDName:   "renderD128",
		MEIName:       "mei0",
		Driver:        "xe",
		CurrentDriver: "xe",
	}

	cdiCache, err := cdiapi.NewCache(cdiapi.WithSpecDirs(testDirs.CdiRoot))
	if err != nil {
		t.Fatalf("failed to create CDI cache: %v", err)
	}

	if err := cdihelpers.AddDetectedDevicesToCDIRegistry(cdiCache, device.DevicesInfo{gpuUID: detectedDevice}, false); err != nil {
		t.Fatalf("failed to add detected devices to CDI registry: %v", err)
	}
	plugintesthelpers.CDICacheDelay()

	preparedDevice := func(adminAccess bool, cdiDeviceIDs []string) PreparedDevice {
		return PreparedDevice{
			AdminAccess: adminAccess,
			KubeletpluginDevice: kubeletplugin.Device{
				PoolName:     "test-node",
				DeviceName:   gpuUID,
				CDIDeviceIDs: cdiDeviceIDs,
			},
		}
	}

	testcases := []struct {
		name string
		// changeAllocatable emulates changes in the device info discovered after driver restart.
		changeAllocatable func(*device.DeviceInfo)
		removeAllocatable bool
		claimUID          types.UID
		preparedDevices   []PreparedDevice
		expected          bool
	}{
		{
			name:            "unchanged device",
			claimUID:        "claim-1",
			preparedDevices: []PreparedDevice{preparedDevice(false, []string{"intel.com/gpu=" + gpuUID})},
			expected:        true,
		},
		{
			name:            "unchanged device with admin access",
			claimUID:        "claim-1",
			preparedDevices: []PreparedDevice{preparedDevice(true, []string{"intel.com/gpu=" + gpuUID, "intel.com/gpu-mei=" + gpuUID})},
			expected:        true,
		},
		{
			name:            "claim was not prepared",
			claimUID:        "claim-2",
			preparedDevices: []PreparedDevice{preparedDevice(false, []string{"intel.com/gpu=" + gpuUID})},
			expected:        false,
		},
		{
			name:              "device is gone from allocatable devices",
			claimUID:          "claim-1",
			removeAllocatable: true,
			preparedDevices:   []PreparedDevice{preparedDevice(false, []string{"intel.com/gpu=" + gpuUID})},
			expected:          false,
		},
		{
			name:              "cardName changed",
			claimUID:          "claim-1",
			changeAllocatable: func(di *device.DeviceInfo) { di.CardName = "card1" },
			preparedDevices:   []PreparedDevice{preparedDevice(false, []string{"intel.com/gpu=" + gpuUID})},
			expected:          true,
		},
		{
			name:              "renderDName changed",
			claimUID:          "claim-1",
			changeAllocatable: func(di *device.DeviceInfo) { di.RenderDName = "renderD129" },
			preparedDevices:   []PreparedDevice{preparedDevice(false, []string{"intel.com/gpu=" + gpuUID})},
			expected:          true,
		},
		{
			name:              "MEIName changed, MEI device in claim",
			claimUID:          "claim-1",
			changeAllocatable: func(di *device.DeviceInfo) { di.MEIName = "mei1" },
			preparedDevices:   []PreparedDevice{preparedDevice(true, []string{"intel.com/gpu=" + gpuUID, "intel.com/gpu-mei=mei0"})},
			expected:          false,
		},
		{
			name:              "device entered survivability mode",
			claimUID:          "claim-1",
			changeAllocatable: func(di *device.DeviceInfo) { di.Survivability = true },
			preparedDevices:   []PreparedDevice{preparedDevice(false, []string{"intel.com/gpu=" + gpuUID})},
			expected:          false,
		},
		{
			name:            "device is from another pool",
			claimUID:        "claim-1",
			preparedDevices: []PreparedDevice{{KubeletpluginDevice: kubeletplugin.Device{PoolName: "other-node", DeviceName: gpuUID}}},
			expected:        false,
		},
	}

	for _, testcase := range testcases {
		t.Run(testcase.name, func(t *testing.T) {
			allocatableDevice := detectedDevice.DeepCopy()
			if testcase.changeAllocatable != nil {
				testcase.changeAllocatable(allocatableDevice)
			}

			allocatable := map[string]*device.DeviceInfo{gpuUID: allocatableDevice}
			if testcase.removeAllocatable {
				allocatable = map[string]*device.DeviceInfo{}
			}

			state := &nodeState{
				CdiCache:    cdiCache,
				Allocatable: allocatable,
				Prepared:    ClaimPreparations{"claim-1": {PreparedDevices: testcase.preparedDevices}},
				NodeName:    "test-node",
			}

			if got := state.ValidatePreparedClaim(testcase.claimUID); got != testcase.expected {
				t.Errorf("expected claim %v validity %v, got %v", testcase.claimUID, testcase.expected, got)
			}
		})
	}
}

func TestGetRequestDeviceClassNameFromClaim(t *testing.T) {
	claim := &resourcev1.ResourceClaim{
		ObjectMeta: metav1.ObjectMeta{Namespace: "namespace1", Name: "claim1"},
		Spec: resourcev1.ResourceClaimSpec{
			Devices: resourcev1.DeviceClaim{
				Requests: []resourcev1.DeviceRequest{
					{
						Name:    "exact-request",
						Exactly: &resourcev1.ExactDeviceRequest{DeviceClassName: device.DriverName, Count: 1},
					},
					{
						Name: "prioritized-request",
						FirstAvailable: []resourcev1.DeviceSubRequest{
							{Name: "vfio", DeviceClassName: device.VFIODeviceClassName, Count: 1},
							{Name: "drm", DeviceClassName: device.DriverName, Count: 1},
						},
					},
					{
						Name: "unknown-request-type",
					},
				},
			},
		},
	}

	testcases := []struct {
		name        string
		requestName string
		expected    string
	}{
		{
			name:        "exactly request",
			requestName: "exact-request",
			expected:    device.DriverName,
		},
		{
			name:        "firstAvailable request, first subrequest selected",
			requestName: "prioritized-request/vfio",
			expected:    device.VFIODeviceClassName,
		},
		{
			name:        "firstAvailable request, second subrequest selected",
			requestName: "prioritized-request/drm",
			expected:    device.DriverName,
		},
		{
			name:        "firstAvailable request without subrequest name",
			requestName: "prioritized-request",
			expected:    "",
		},
		{
			name:        "firstAvailable request with unknown subrequest name",
			requestName: "prioritized-request/nonexistent",
			expected:    "",
		},
		{
			name:        "exactly request with unexpected subrequest name",
			requestName: "exact-request/vfio",
			expected:    device.DriverName,
		},
		{
			name:        "request of unsupported type",
			requestName: "unknown-request-type",
			expected:    "",
		},
		{
			name:        "unknown request",
			requestName: "nonexistent-request",
			expected:    "",
		},
	}

	state := &nodeState{}
	for _, testcase := range testcases {
		t.Run(testcase.name, func(t *testing.T) {
			got := state.getRequestDeviceClassNameFromClaim(testcase.requestName, claim)

			if got != testcase.expected {
				t.Errorf("expected device class %q, got %q", testcase.expected, got)
			}
		})
	}
}

// TestGetResourcesNUMANode checks that devices report their NUMA node,
// and devices without NUMA affinity have no NUMA attribute.
func TestGetResourcesNUMANode(t *testing.T) {
	numaNode := int64(1)
	state := &nodeState{
		Allocatable: map[string]*device.DeviceInfo{
			"gpu-with-numa-node": {
				UID:      "gpu-with-numa-node",
				NUMANode: &numaNode,
			},
			"gpu-without-numa-node": {
				UID: "gpu-without-numa-node",
			},
		},
		NodeName:      "test-node",
		ManageBinding: true,
	}

	expected := map[string]*int64{
		"gpu-with-numa-node":    &numaNode,
		"gpu-without-numa-node": nil,
	}

	devices := state.GetResources().Pools["test-node"].Slices[0].Devices
	if len(devices) != len(expected) {
		t.Fatalf("expected %d devices, got %d", len(expected), len(devices))
	}

	for _, dev := range devices {
		got, announced := dev.Attributes["resource.kubernetes.io/numaNode"]
		if expected[dev.Name] == nil {
			if announced {
				t.Errorf("device %v: expected no NUMA node attribute, got %+v", dev.Name, got)
			}

			continue
		}

		if !announced {
			t.Fatalf("device %v: expected a NUMA node attribute, got none", dev.Name)
		}
		if !reflect.DeepEqual(got.IntValue, expected[dev.Name]) {
			t.Errorf("device %v: expected NUMA node %v, got %v",
				dev.Name, *expected[dev.Name], ptr.Deref(got.IntValue, -1))
		}
	}
}

func TestDeviceMetadataAttributes(t *testing.T) {
	pciAddress := "0000:03:00.0"
	pciRoot := "pci0000:00"
	numaNode := int64(1)

	testcases := []struct {
		name     string
		gpu      *device.DeviceInfo
		expected map[string]resourcev1.DeviceAttribute
	}{
		{
			name: "PCIe root detected",
			gpu:  &device.DeviceInfo{PCIAddress: pciAddress, PCIRoot: pciRoot},
			expected: map[string]resourcev1.DeviceAttribute{
				"resource.kubernetes.io/pciBusID": {StringValue: &pciAddress},
				"resource.kubernetes.io/pcieRoot": {StringValue: &pciRoot},
			},
		},
		{
			name: "PCIe root unknown",
			gpu:  &device.DeviceInfo{PCIAddress: pciAddress},
			expected: map[string]resourcev1.DeviceAttribute{
				"resource.kubernetes.io/pciBusID": {StringValue: &pciAddress},
			},
		},
		{
			name: "NUMA node detected",
			gpu:  &device.DeviceInfo{PCIAddress: pciAddress, PCIRoot: pciRoot, NUMANode: &numaNode},
			expected: map[string]resourcev1.DeviceAttribute{
				"resource.kubernetes.io/pciBusID": {StringValue: &pciAddress},
				"resource.kubernetes.io/pcieRoot": {StringValue: &pciRoot},
				"resource.kubernetes.io/numaNode": {IntValue: &numaNode},
			},
		},
	}

	for _, testcase := range testcases {
		t.Run(testcase.name, func(t *testing.T) {
			got := deviceMetadataAttributes(testcase.gpu)

			if !reflect.DeepEqual(testcase.expected, got) {
				t.Errorf("expected attributes %v, got %v", testcase.expected, got)
			}
		})
	}
}

// newFakeSysfsWithGpu creates fake sysfs with a single xe-bound GPU, points the sysfs root env
// var to it, and returns the test dirs. The caller is expected to cleanup the test root.
func newFakeSysfsWithGpu(t *testing.T, pciAddress string) plugintesthelpers.TestDirsType {
	t.Helper()

	testDirs, err := plugintesthelpers.NewTestDirs(device.DriverName)
	if err != nil {
		t.Fatalf("setup error: %v", err)
	}

	deviceUID := helpers.DeviceUIDFromPCIinfo(pciAddress, "0x56c0")
	if err := fakesysfs.FakeSysFsGpuContents(testDirs.SysfsRoot, testDirs.DevfsRoot, device.DevicesInfo{
		deviceUID: {
			UID:           deviceUID,
			PCIAddress:    pciAddress,
			Model:         "0x56c0",
			DeviceType:    device.GpuDeviceType,
			CardName:      "card0",
			RenderDName:   "renderD128",
			MEIName:       "mei0",
			Driver:        device.SysfsXeDriverName,
			CurrentDriver: device.SysfsXeDriverName,
		},
	}, false); err != nil {
		t.Fatalf("setup error: could not create fake sysfs: %v", err)
	}
	t.Setenv(helpers.SysfsEnvVarName, testDirs.SysfsRoot)

	return testDirs
}

func TestDeduceTargetVFIODriver(t *testing.T) {
	tests := []struct {
		name            string
		defaultDriver   string
		unloadedDrivers []string
		expectedDriver  string
		expectedErr     string
	}{
		{
			name:           "xe prefers xe-vfio-pci",
			defaultDriver:  device.SysfsXeDriverName,
			expectedDriver: device.SysfsXeVFIODriverName,
		},
		{
			name:            "xe falls back to vfio-pci",
			defaultDriver:   device.SysfsXeDriverName,
			unloadedDrivers: []string{device.SysfsXeVFIODriverName},
			expectedDriver:  device.SysfsVFIODriverName,
		},
		{
			name:           "i915 uses vfio-pci",
			defaultDriver:  device.SysfsI915DriverName,
			expectedDriver: device.SysfsVFIODriverName,
		},
		{
			name:            "no VFIO driver loaded",
			defaultDriver:   device.SysfsXeDriverName,
			unloadedDrivers: []string{device.SysfsXeVFIODriverName, device.SysfsVFIODriverName},
			expectedErr:     "no suitable kernel module is available",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testDirs := newFakeSysfsWithGpu(t, "0000:00:02.0")
			defer plugintesthelpers.CleanupTest(t, tt.name, testDirs.TestRoot)

			for _, driver := range tt.unloadedDrivers {
				if err := os.RemoveAll(path.Join(testDirs.SysfsRoot, "bus/pci/drivers", driver)); err != nil {
					t.Fatalf("setup error: could not remove fake driver dir: %v", err)
				}
			}

			driver, err := deduceTargetVFIODriver(tt.defaultDriver)
			errorCheck(t, tt.name, tt.expectedErr, err)
			if driver != tt.expectedDriver {
				t.Errorf("expected driver %q, got %q", tt.expectedDriver, driver)
			}
		})
	}
}

func TestChangeKernelDriverErrors(t *testing.T) {
	const pciAddress = "0000:00:02.0"

	tests := []struct {
		name          string
		driver        string
		manageBinding bool
		expectedErr   string
	}{
		{
			name:          "unsupported driver",
			driver:        "nvidia",
			manageBinding: true,
			expectedErr:   "unsupported driver",
		},
		{
			name:          "binding management disabled",
			driver:        device.SysfsVFIODriverName,
			manageBinding: false,
			expectedErr:   "driver binding management is disabled",
		},
		{
			name:          "unbinding fails",
			driver:        device.SysfsVFIODriverName,
			manageBinding: true,
			expectedErr:   "failed to unbind device",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testDirs := newFakeSysfsWithGpu(t, pciAddress)
			defer plugintesthelpers.CleanupTest(t, tt.name, testDirs.TestRoot)

			// The current driver of the device cannot unbind it.
			if err := os.Remove(path.Join(testDirs.SysfsRoot, "bus/pci/drivers", device.SysfsXeDriverName, "unbind")); err != nil {
				t.Fatalf("setup error: could not remove fake unbind file: %v", err)
			}

			state := &nodeState{ManageBinding: tt.manageBinding}
			err := state.changeKernelDriver(pciAddress, tt.driver)
			errorCheck(t, tt.name, tt.expectedErr, err)
		})
	}
}

// newPrepareTestState creates fake sysfs with the given GPU and a nodeState with the discovered
// devices. The test root is removed when the test finishes.
func newPrepareTestState(t *testing.T, gpu *device.DeviceInfo, manageBinding bool, maxGPUShares int) (*nodeState, plugintesthelpers.TestDirsType) {
	t.Helper()

	testDirs, err := plugintesthelpers.NewTestDirs(device.DriverName)
	if err != nil {
		t.Fatalf("setup error: %v", err)
	}
	t.Cleanup(func() { plugintesthelpers.CleanupTest(t, t.Name(), testDirs.TestRoot) })
	t.Setenv(helpers.SysfsEnvVarName, testDirs.SysfsRoot)
	t.Setenv(helpers.DevfsEnvVarName, testDirs.DevfsRoot)

	recreateFakeGpu(t, testDirs, gpu)

	detectedDevices := discovery.DiscoverDevices(testDirs.SysfsRoot, device.DefaultNamingStyle, false)
	if _, found := detectedDevices[gpu.UID]; !found {
		t.Fatalf("setup error: device %v not discovered: %+v", gpu.UID, detectedDevices)
	}

	preparedClaimsFilePath := path.Join(testDirs.KubeletPluginDir, device.PreparedClaimsFileName)
	state, err := newNodeState(detectedDevices, []string{testDirs.CdiRoot}, preparedClaimsFilePath, testDirs.SysfsRoot, "node1", manageBinding, false, maxGPUShares)
	if err != nil {
		t.Fatalf("setup error: could not create node state: %v", err)
	}

	return state, testDirs
}

//nolint:cyclop // test code
func TestPrepareDriverBinding(t *testing.T) {
	const deviceUID = "0000-00-02-0-0x56c0"
	const pciAddress = "0000:00:02.0"

	drmBoundGpu := &device.DeviceInfo{
		UID: deviceUID, PCIAddress: pciAddress, Model: "0x56c0", DeviceType: device.GpuDeviceType,
		CardName: "card0", RenderDName: "renderD128", MEIName: "mei0",
		Driver: device.SysfsXeDriverName, CurrentDriver: device.SysfsXeDriverName,
	}
	vfioBoundGpu := &device.DeviceInfo{
		UID: deviceUID, PCIAddress: pciAddress, Model: "0x56c0", DeviceType: device.GpuDeviceType,
		VFIODevice: "vfio0", IOMMUGroup: "15",
		Driver: device.SysfsI915DriverName, CurrentDriver: device.SysfsVFIODriverName,
	}

	gpuClaim := func(adminAccess bool) *resourcev1.ResourceClaim {
		return plugintesthelpers.NewClaim("ns", "claim", "uid1", "request1", device.DriverName, "node1", device.DriverName, []string{deviceUID}, adminAccess)
	}
	vfioClaim := plugintesthelpers.NewClaim("ns", "claim", "uid1", "request1", device.DriverName, "node1", device.VFIODeviceClassName, []string{deviceUID}, false)
	shareA := types.UID("share-a")
	sharedVFIOClaim := vfioClaim.DeepCopy()
	sharedVFIOClaim.Status.Allocation.Devices.Results[0].ShareID = ptr.To(types.UID("share-b"))

	pciBusID := pciAddress
	pcieRoot := "pci0000:00"

	tests := []struct {
		name          string
		gpu           *device.DeviceInfo
		manageBinding bool
		// maxGPUShares defaults to DefaultMaxGPUShares (no sharing) when not set.
		maxGPUShares    int
		unloadedDrivers []string
		// readOnlyCheckpoint makes prepared claims checkpoint file read-only.
		readOnlyCheckpoint bool
		preparedClaims     ClaimPreparations
		claim              *resourcev1.ResourceClaim
		expectedErr        string
		expectedPublish    bool
		expectedTaint      bool
		// expectedPreparedDevices are the devices of the claim in the checkpoint file,
		// nil if the claim is not expected to be in the checkpoint.
		expectedPreparedDevices []PreparedDevice
	}{
		{
			name:            "VFIO request fails when driver binding management is disabled",
			gpu:             drmBoundGpu,
			claim:           vfioClaim,
			expectedErr:     "failed to prepare VFIO device 0000:00:02.0: failed to change driver for device 0000:00:02.0: driver binding management is disabled",
			expectedPublish: true,
			expectedTaint:   true,
		},
		{
			name:            "VFIO request fails when no VFIO kernel module is loaded",
			gpu:             drmBoundGpu,
			manageBinding:   true,
			unloadedDrivers: []string{device.SysfsXeVFIODriverName, device.SysfsVFIODriverName},
			claim:           vfioClaim,
			expectedErr:     "failed to prepare VFIO device 0000:00:02.0: failed to deduce target VFIO driver for device 0000:00:02.0: no suitable kernel module is available",
		},
		{
			name:            "GPU request fails when driver binding management is disabled",
			gpu:             vfioBoundGpu,
			claim:           gpuClaim(false),
			expectedErr:     "failed to prepare DRM device 0000:00:02.0: failed to change driver for device 0000:00:02.0: driver binding management is disabled",
			expectedPublish: true,
			expectedTaint:   true,
		},
		{
			name:            "GPU request fails when no GPU kernel module is loaded",
			gpu:             vfioBoundGpu,
			manageBinding:   true,
			unloadedDrivers: []string{device.SysfsI915DriverName, device.SysfsXeDriverName},
			claim:           gpuClaim(false),
			expectedErr:     "failed to prepare DRM device 0000:00:02.0: kernel module i915 is not loaded",
		},
		{
			name:            "admin access GPU request is prepared despite failed driver change",
			gpu:             vfioBoundGpu,
			claim:           gpuClaim(true),
			expectedPublish: true,
			expectedTaint:   true,
			expectedPreparedDevices: []PreparedDevice{
				{
					AdminAccess: true,
					KubeletpluginDevice: kubeletplugin.Device{
						Requests:     []string{"request1"},
						PoolName:     "node1",
						DeviceName:   deviceUID,
						CDIDeviceIDs: []string{"intel.com/gpu=" + deviceUID},
						Metadata: &kubeletplugin.DeviceMetadata{Attributes: map[string]resourcev1.DeviceAttribute{
							"resource.kubernetes.io/pciBusID": {StringValue: &pciBusID},
							"resource.kubernetes.io/pcieRoot": {StringValue: &pcieRoot},
						}},
					},
				},
			},
		},
		{
			name: "admin access request skips VFIO-bound device used exclusively by another claim",
			gpu:  vfioBoundGpu,
			preparedClaims: ClaimPreparations{
				"uid0": {PreparedDevices: []PreparedDevice{
					{KubeletpluginDevice: kubeletplugin.Device{Requests: []string{"request0"}, PoolName: "node1", DeviceName: deviceUID}},
				}},
			},
			claim:                   gpuClaim(true),
			expectedPreparedDevices: []PreparedDevice{},
		},
		{
			name:          "VFIO request for GPU shared with another claim is rejected",
			gpu:           drmBoundGpu,
			manageBinding: true,
			maxGPUShares:  4,
			preparedClaims: ClaimPreparations{
				"uid0": {PreparedDevices: []PreparedDevice{
					{KubeletpluginDevice: kubeletplugin.Device{Requests: []string{"request0"}, PoolName: "node1", DeviceName: deviceUID, ShareID: &shareA}},
				}},
			},
			claim:       sharedVFIOClaim,
			expectedErr: "device 0000-00-02-0-0x56c0 (pool node1) is shared with another claim and cannot be re-bound to the kernel driver that device class gpu-vfio.intel.com needs",
		},
		{
			name:        "request for device that is not allocatable fails",
			gpu:         drmBoundGpu,
			claim:       plugintesthelpers.NewClaim("ns", "claim", "uid1", "request1", device.DriverName, "node1", device.DriverName, []string{"0000-00-09-0-0x56c0"}, false),
			expectedErr: "could not find allocatable device 0000-00-09-0-0x56c0 (pool node1)",
		},
		{
			name:               "checkpoint write failure fails the request",
			gpu:                drmBoundGpu,
			readOnlyCheckpoint: true,
			claim:              gpuClaim(false),
			expectedErr:        "failed to write prepared claims to file: ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.readOnlyCheckpoint && os.Geteuid() == 0 {
				t.Skip("read-only checkpoint file does not prevent writes by root")
			}

			maxGPUShares := tt.maxGPUShares
			if maxGPUShares == 0 {
				maxGPUShares = DefaultMaxGPUShares
			}
			state, testDirs := newPrepareTestState(t, tt.gpu, tt.manageBinding, maxGPUShares)

			for uid, preparation := range tt.preparedClaims {
				state.Prepared[uid] = preparation
			}
			for _, driver := range tt.unloadedDrivers {
				if err := os.RemoveAll(path.Join(testDirs.SysfsRoot, "bus/pci/drivers", driver)); err != nil {
					t.Fatalf("setup error: could not remove fake driver dir: %v", err)
				}
			}
			if tt.readOnlyCheckpoint {
				if err := os.Chmod(state.PreparedClaimsFilePath, 0400); err != nil {
					t.Fatalf("setup error: could not make checkpoint read-only: %v", err)
				}
			}

			needToPublish, result := state.Prepare(context.TODO(), tt.claim)
			errorCheck(t, tt.name, tt.expectedErr, result.Err)
			if needToPublish != tt.expectedPublish {
				t.Errorf("expected ResourceSlice publishing needed %v, got %v", tt.expectedPublish, needToPublish)
			}

			//nolint:forcetypeassert
			allocatable := state.Allocatable.(map[string]*device.DeviceInfo)
			tainted := allocatable[deviceUID].HealthStatus[device.DriverChangeFailed] == device.HealthUnhealthy
			if tainted != tt.expectedTaint {
				t.Errorf("expected %v taint %v, got health status: %+v", device.DriverChangeFailed, tt.expectedTaint, allocatable[deviceUID].HealthStatus)
			}

			preparedClaims, err := readPreparedClaimsFromFile(state.PreparedClaimsFilePath)
			if err != nil {
				t.Fatalf("could not read prepared claims checkpoint: %v", err)
			}
			preparation, prepared := preparedClaims[tt.claim.UID]
			if prepared != (tt.expectedPreparedDevices != nil) {
				t.Fatalf("expected claim in checkpoint %v, got %v", tt.expectedPreparedDevices != nil, prepared)
			}
			if prepared && !reflect.DeepEqual(preparation.PreparedDevices, tt.expectedPreparedDevices) {
				t.Errorf("expected prepared devices %+v, got %+v", tt.expectedPreparedDevices, preparation.PreparedDevices)
			}
		})
	}
}
