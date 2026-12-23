//
// Copyright (C) 2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package main

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/contrib/exporters/autoexport"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
	driverVersion "github.com/intel/intel-resource-drivers-for-kubernetes/pkg/version"
)

const (
	claimMetricsMeterName = "github.com/intel/intel-resource-drivers-for-kubernetes/cmd/kubelet-gpu-plugin"
	devicePodsMetric      = "com.intel.gpu.device.pod"

	// xpumd / sysman uses pci.bdf for the PCI address.
	pciAddressAttribute  = attribute.Key("pci.bdf")
	adminAccessAttribute = attribute.Key("com.intel.gpu.admin_access")

	// Not defined in OpenTelemetry semantic conventions yet, named after the
	// k8s.<resource>.name and k8s.<resource>.uid ones.
	resourceClaimNameAttribute = attribute.Key("k8s.resourceclaim.name")
	resourceClaimUIDAttribute  = attribute.Key("k8s.resourceclaim.uid")

	claimMetricsFlushTimeout    = 10 * time.Second
	claimMetricsShutdownTimeout = 5 * time.Second

	// Note: Default export interval is 60s and is controlled by OTEL_METRIC_EXPORT_INTERVAL env var.
)

// claimPod identifies a Pod that uses a ResourceClaim.
type claimPod struct {
	Namespace string
	Name      string
	UID       string
}

// devicePod is a Pod that uses a prepared device through a ResourceClaim.
type devicePod struct {
	claimPod
	ClaimName   string
	ClaimUID    types.UID
	AdminAccess bool
}

// devicePodsFunc returns the Pods using each of the allocatable devices, and
// the claims they use them through, keyed by device PCI address. Unused
// devices have no Pods.
type devicePodsFunc func() map[string][]devicePod

// claimMetrics sends devicePodsMetric to OpenTelemetry Collector: in every
// export, a data point with value 1 per device and each Pod and claim using
// it, with the claim name and UID, or a single data point with value 0 for an
// unused device, so that all devices are visible.
//
// A nil *claimMetrics is valid and does nothing.
//
// Data points are gauges, because unlike sums gauges have no temporality, and
// Prometheus OTLP endpoint accepts only cumulative sums by default. It is an
// observable gauge, which exports only the data points observed in the current
// collection regardless of the configured temporality, so data points of Pods
// and claims that are gone are not exported again.
type claimMetrics struct {
	nodeName string
	provider *sdkmetric.MeterProvider
}

// newClaimMetrics creates the metrics exporter with autoexport. Exporter type,
// OTLP protocol (http/protobuf by default, or grpc), collector endpoint, export
// interval and other settings are taken from the standard OTEL_* environment
// variables. Returns nil *claimMetrics when the exporter is set to "none".
func newClaimMetrics(ctx context.Context, nodeName string, devicePods devicePodsFunc) (*claimMetrics, error) {
	reader, err := autoexport.NewMetricReader(ctx)
	if err != nil {
		return nil, fmt.Errorf("create metrics exporter: %w", err)
	}
	if autoexport.IsNoneMetricReader(reader) {
		klog.Info("Claim metrics exporter is set to none, claim metrics are disabled")
		return nil, nil
	}

	res, err := resource.Merge(resource.Default(), resource.NewWithAttributes(semconv.SchemaURL,
		semconv.ServiceName(device.DriverName),
		semconv.ServiceVersion(driverVersion.GetVersion()),
		semconv.K8SNodeName(nodeName),
	))
	if err != nil {
		_ = reader.Shutdown(ctx)
		return nil, fmt.Errorf("create metrics resource: %w", err)
	}

	provider := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		sdkmetric.WithReader(reader),
	)

	m, err := newClaimMetricsWithProvider(provider, nodeName, devicePods)
	if err != nil {
		_ = provider.Shutdown(ctx)
		return nil, err
	}

	return m, nil
}

// newClaimMetricsWithProvider creates the metric instruments.
func newClaimMetricsWithProvider(provider *sdkmetric.MeterProvider, nodeName string, devicePods devicePodsFunc) (*claimMetrics, error) {
	m := &claimMetrics{
		nodeName: nodeName,
		provider: provider,
	}

	meter := provider.Meter(claimMetricsMeterName)

	if _, err := meter.Int64ObservableGauge(devicePodsMetric,
		metric.WithDescription("Pods using the GPU device: 1 per Pod, or 0 when the device is unused"),
		metric.WithUnit("{pod}"),
		metric.WithInt64Callback(func(_ context.Context, observer metric.Int64Observer) error {
			m.observeDevicePods(observer, devicePods())
			return nil
		}),
	); err != nil {
		return nil, fmt.Errorf("create %v gauge: %w", devicePodsMetric, err)
	}

	return m, nil
}

func (m *claimMetrics) observeDevicePods(observer metric.Int64Observer, devicePods map[string][]devicePod) {
	for pciAddress, pods := range devicePods {
		if len(pods) == 0 {
			observer.Observe(0, metric.WithAttributes(m.devicePodAttributes(pciAddress, devicePod{})...))
			continue
		}
		for _, pod := range pods {
			observer.Observe(1, metric.WithAttributes(m.devicePodAttributes(pciAddress, pod)...))
		}
	}
}

func (m *claimMetrics) devicePodAttributes(pciAddress string, pod devicePod) []attribute.KeyValue {
	return []attribute.KeyValue{
		semconv.K8SNodeName(m.nodeName),
		pciAddressAttribute.String(pciAddress),
		semconv.K8SNamespaceName(pod.Namespace),
		semconv.K8SPodName(pod.Name),
		semconv.K8SPodUID(pod.UID),
		resourceClaimNameAttribute.String(pod.ClaimName),
		resourceClaimUIDAttribute.String(string(pod.ClaimUID)),
		adminAccessAttribute.Bool(pod.AdminAccess),
	}
}

// flush sends the current Pods of the devices to the collector right away, without waiting for the next periodic export, and
// without blocking the caller.
func (m *claimMetrics) flush(ctx context.Context) {
	if m == nil {
		return
	}

	go func() {
		// Export must not be canceled when the kubelet request completes.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), claimMetricsFlushTimeout)
		defer cancel()
		if err := m.provider.ForceFlush(ctx); err != nil {
			klog.Errorf("Failed to export claim metrics: %v", err)
		}
	}()
}

func (m *claimMetrics) shutdown(ctx context.Context) {
	if m == nil {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, claimMetricsShutdownTimeout)
	defer cancel()
	if err := m.provider.Shutdown(ctx); err != nil {
		klog.Errorf("Failed to shut down claim metrics exporter: %v", err)
	}
}
