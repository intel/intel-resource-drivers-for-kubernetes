//
// Copyright (C) 2022-2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package main

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"sync"

	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/runtime"
	coreclientset "k8s.io/client-go/kubernetes"
	devicemetadata "k8s.io/dynamic-resource-allocation/api/metadata/v1alpha1"
	devicemetadatav1beta1 "k8s.io/dynamic-resource-allocation/api/metadata/v1beta1"
	"k8s.io/dynamic-resource-allocation/kubeletplugin"
	"k8s.io/klog/v2"
	drahealth "k8s.io/kubelet/pkg/apis/dra-health/v1"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/discovery"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/helpers"
	driverVersion "github.com/intel/intel-resource-drivers-for-kubernetes/pkg/version"
)

type driver struct {
	client coreclientset.Interface
	state  *nodeState
	helper *kubeletplugin.Helper

	// Flag to stop XPUMD listener and prevent it from attempting to connect to XPUMD.
	stopXPUMDListener   bool
	ignoreHealthWarning bool // true if devices with health warnings should still be considered as healthy.

	// Health streaming support
	healthStreams      map[int]chan *drahealth.NodeWatchResourcesResponse
	healthStreamsMutex sync.RWMutex
	healthStreamID     int
	healthcheck        *healthcheck

	// Optional OTLP metrics of claim preparations, nil when disabled.
	claimMetrics *claimMetrics
	// Watches the Pods of the node for the claims they use when claimMetrics
	// are enabled, nil otherwise.
	podWatcher *podWatcher

	// Embed unimplemented server for forward compatibility
	drahealth.UnimplementedDRAResourceHealthServer
}

func getGPUFlags(someFlags any) (*GPUFlags, error) {
	switch v := someFlags.(type) {
	case *GPUFlags:
		return v, nil
	default:
		return &GPUFlags{}, fmt.Errorf("could not parse driver flags as GPUFlags (got type: %T)", v)
	}
}

func newDriver(ctx context.Context, config *helpers.Config) (helpers.Driver, error) {
	driverVersion.PrintDriverVersion(device.DriverName)
	sysfsRoot := helpers.GetSysfsRoot("bus/pci")
	klog.Infof("sysfs root: %v", sysfsRoot)
	klog.Infof("devfs root: %v", helpers.GetDevfsRoot("dri"))
	klog.Infof("CDI roots: %v", config.CommonFlags.CDIRoots)

	gpuFlags, err := getGPUFlags(config.DriverFlags)
	if err != nil {
		return nil, fmt.Errorf("get GPU flags: %w", err)
	}

	driver := &driver{
		client: config.Coreclient,
		state: &nodeState{
			PreparedClaimsFilePath: path.Join(config.CommonFlags.KubeletPluginDir, device.PreparedClaimsFileName),
			SysfsRoot:              sysfsRoot,
			NodeName:               config.CommonFlags.NodeName,
		},
		healthStreams:       make(map[int]chan *drahealth.NodeWatchResourcesResponse),
		ignoreHealthWarning: gpuFlags.IgnoreHealthWarning,
	}

	// If we run in privileged mode, device details can be obtained from devfs, otherwise XPUMD has
	// to supply the details after at some point later when it's up.
	detectedDevices := discovery.DiscoverDevices(driver.state.SysfsRoot, device.DefaultNamingStyle, gpuFlags.Healthcare)
	if len(detectedDevices) == 0 {
		klog.Warning("No supported devices detected on this node")
	}

	if !gpuFlags.Healthcare {
		klog.V(5).Info("Health monitoring is disabled")
	}

	klog.V(3).Info("Creating new NodeState")
	driver.state, err = newNodeState(detectedDevices, config.CommonFlags.CDIRoots, driver.state.PreparedClaimsFilePath, driver.state.SysfsRoot, driver.state.NodeName, gpuFlags.ManageBinding, gpuFlags.SkipVFIOLegacy, gpuFlags.MaxGPUShares)
	if err != nil {
		return nil, fmt.Errorf("failed to create new NodeState: %v", err)
	}

	if gpuFlags.OTLPMetrics {
		klog.Info("Enabling OTLP claim metrics")
		// Created before the metrics, which read the Pods from it during exports.
		podWatcher := newPodWatcher(config.Coreclient, driver.state.NodeName, driver.claimPodsChanged)
		driver.claimMetrics, err = newClaimMetrics(ctx, driver.state.NodeName, func() map[string][]devicePod {
			return driver.state.DevicePods(podWatcher.claimPods)
		})
		if err != nil {
			return nil, fmt.Errorf("failed to enable OTLP claim metrics: %v", err)
		}

		// Pods are not needed when the exporter is set to none.
		// Check is needed because the env vars might override default otel autoexport behavior,
		// and exporter might be set to none, in which case claimMetrics would be nil.
		if driver.claimMetrics != nil {
			driver.podWatcher = podWatcher
			if err := driver.podWatcher.start(ctx); err != nil {
				driver.claimMetrics.shutdown(ctx)
				return nil, fmt.Errorf("failed to watch Pods of the node: %v", err)
			}
		}
	}

	klog.Infof(`Starting DRA kubelet-plugin
RegistrarDirectoryPath: %v
PluginDataDirectoryPath: %v`,
		config.CommonFlags.KubeletPluginsRegistryDir,
		config.CommonFlags.KubeletPluginDir)

	helper, err := kubeletplugin.Start(
		ctx,
		driver,
		kubeletplugin.KubeClient(config.Coreclient),
		kubeletplugin.NodeName(config.CommonFlags.NodeName),
		kubeletplugin.DriverName(device.DriverName),
		kubeletplugin.RegistrarDirectoryPath(config.CommonFlags.KubeletPluginsRegistryDir),
		kubeletplugin.PluginDataDirectoryPath(config.CommonFlags.KubeletPluginDir),
		kubeletplugin.EnableDeviceMetadata(true, []schema.GroupVersion{devicemetadata.SchemeGroupVersion, devicemetadatav1beta1.SchemeGroupVersion}),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to start kubelet-plugin: %v", err)
	}
	driver.helper = helper

	klog.V(3).Info("Publishing ResourceSlice")
	if err := driver.PublishResourceSlice(ctx); err != nil {
		return nil, err
	}

	// Enable health- and readiness- probes endpoints.
	hc, err := startHealthcheck(ctx, gpuFlags.HealthcheckPort,
		config.CommonFlags.KubeletPluginsRegistryDir,
		config.CommonFlags.KubeletPluginDir,
		device.DriverName)
	if err != nil {
		klog.Errorf("Failed to start health check server: %v", err)
	}
	driver.healthcheck = hc

	if gpuFlags.Healthcare {
		// Enable monitoring health stream from xpumd 2.0+.
		klog.Info("Starting health monitoring")
		go driver.xpumdListen(ctx, gpuFlags.XPUMDSocketFilePath, gpuFlags.HealthcareOptional)
	}

	// Start udev device events listener.
	go driver.watchDevices(ctx)

	klog.V(3).Info("Finished creating new driver")
	return driver, nil
}

func (d *driver) PublishResourceSlice(ctx context.Context) error {
	resources := d.state.GetResources()

	klog.FromContext(ctx).Info("Publishing resources", "len", len(resources.Pools[d.state.NodeName].Slices[0].Devices))
	klog.V(5).Infof("devices: %+v", resources.Pools[d.state.NodeName].Slices[0].Devices)
	if err := d.helper.PublishResources(ctx, resources); err != nil {
		return fmt.Errorf("error publishing resources: %v", err)
	}

	return nil
}

func (d *driver) PrepareResourceClaims(ctx context.Context, claims []*resourceapi.ResourceClaim) (map[types.UID]kubeletplugin.PrepareResult, error) {
	klog.V(5).Infof("PrepareResourceClaims is called: number of claims: %d", len(claims))
	response := map[types.UID]kubeletplugin.PrepareResult{}

	var needToPublishSlice, needToFlushMetrics bool

	for _, claim := range claims {
		var needToPublish bool
		needToPublish, response[claim.UID] = d.prepareResourceClaim(ctx, claim)
		if needToPublish {
			needToPublishSlice = true
		}
		if response[claim.UID].Err == nil {
			needToFlushMetrics = true
		}
	}

	if needToFlushMetrics {
		d.claimMetrics.flush(ctx)
	}

	if needToPublishSlice {
		if err := d.PublishResourceSlice(ctx); err != nil {
			klog.Errorf("Failed to publish resource slice: %v", err)
		}
	}
	return response, nil
}

func (d *driver) prepareResourceClaim(ctx context.Context, claim *resourceapi.ResourceClaim) (bool, kubeletplugin.PrepareResult) {
	klog.V(5).Infof("prepareResourceClaim is called for claim %v", claim.UID)

	if claimPreparation, found := d.state.Prepared[claim.UID]; found {
		klog.V(5).Infof("Claim %v was already prepared, validating", claim.UID)
		if d.state.ValidatePreparedClaim(claim.UID) {
			klog.V(5).Infof("Claim %v is still valid", claim.UID)
			return false, claimPreparation.PrepareResult()
		} // Else - prepare it again.
	}

	if claim.Status.Allocation == nil {
		return false, kubeletplugin.PrepareResult{
			Err: fmt.Errorf("no allocation found in claim %v/%v status", claim.Namespace, claim.Name),
		}
	}

	return d.state.Prepare(ctx, claim)
}

// claimPodsChanged is called by podWatcher when a Pod of the node starts or stops
// using claims, or with no claims when the Pods are synced, and sends the
// updated Pods of the devices to the OpenTelemetry Collector.
func (d *driver) claimPodsChanged(ctx context.Context, claims []types.NamespacedName) {
	if len(claims) > 0 && !slices.ContainsFunc(claims, func(claim types.NamespacedName) bool {
		return d.state.HasPreparedClaim(claim.Namespace, claim.Name)
	}) {
		return
	}

	klog.V(5).Infof("Number of Pods using claim(s) %+v changed", claims)
	d.claimMetrics.flush(ctx)
}

func (d *driver) UnprepareResourceClaims(ctx context.Context, claims []kubeletplugin.NamespacedObject) (map[types.UID]error, error) {
	klog.V(5).Infof("UnprepareResourceClaims is called: number of claims: %d", len(claims))
	response := map[types.UID]error{}

	var needToPublishSlice, needToFlushMetrics bool

	for _, claim := range claims {
		_, prepared := d.state.Prepared[claim.UID]
		needToPublish, err := d.state.Unprepare(ctx, claim.UID)
		if needToPublish {
			needToPublishSlice = true
		}
		if err != nil {
			response[claim.UID] = fmt.Errorf("could not unprepare resource: %v", err)
			klog.V(5).Infof("claim %v: %v", claim.UID, response[claim.UID])
			continue
		}
		response[claim.UID] = nil
		if prepared {
			needToFlushMetrics = true
		}
	}

	if needToFlushMetrics {
		d.claimMetrics.flush(ctx)
	}

	if needToPublishSlice {
		if err := d.PublishResourceSlice(ctx); err != nil {
			klog.Errorf("Failed to publish resource slice: %v", err)
		}
	}

	return response, nil
}

func (d *driver) Shutdown(ctx context.Context) error {
	d.healthcheck.stop()
	d.helper.Stop()
	d.podWatcher.stop()
	d.claimMetrics.shutdown(ctx)
	// udev monitor is stopped by the destroyed context - nothing to do.
	return nil
}

// HandleError is called by Kubelet when an error occures asyncronously, and
// needs to be communicated to the DRA driver.
//
// This is a mandatory method because drivers should check for errors
// which won't get resolved by retrying and then fail or change the
// slices that they are trying to publish:
// - dropped fields (see [resourceslice.DroppedFieldsError])
// - validation errors (see [apierrors.IsInvalid]).
func (d *driver) HandleError(ctx context.Context, err error, message string) {
	if errors.Is(err, kubeletplugin.ErrRecoverable) {
		// TODO: FIXME: error is ignored ATM, handle it properly.
		klog.FromContext(ctx).Error(err, "DRAPlugin encountered an error.")
	} else {
		klog.Errorf("Unrecoverable error: %v", err)
	}

	runtime.HandleErrorWithContext(ctx, err, message)
}

// Stub for K8s v1.37 where this became mandatory.
func (d *driver) WatchHealthStatus(ctx context.Context, healthStatusCh chan<- kubeletplugin.DeviceHealthReport) error {
	return kubeletplugin.ErrHealthNotSupported
}
