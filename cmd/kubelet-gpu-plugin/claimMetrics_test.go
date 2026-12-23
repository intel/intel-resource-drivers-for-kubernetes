//
// Copyright (C) 2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package main

import (
	"context"
	"reflect"
	"sort"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	resourceapi "k8s.io/api/resource/v1"
	"k8s.io/dynamic-resource-allocation/deviceattribute"
	"k8s.io/dynamic-resource-allocation/kubeletplugin"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
)

func TestPreparedDevicePCIAddress(t *testing.T) {
	pciAddress := "0000:00:01.0"
	state := &nodeState{
		Allocatable: map[string]*device.DeviceInfo{
			"gpu-with-metadata":    {UID: "gpu-with-metadata", PCIAddress: "0000:00:09.0"},
			"gpu-without-metadata": {UID: "gpu-without-metadata", PCIAddress: "0000:00:02.0"},
		},
	}

	tests := []struct {
		name          string
		device        kubeletplugin.Device
		expectAddress string
		expectFound   bool
	}{
		{
			name: "metadata",
			device: kubeletplugin.Device{
				DeviceName: "gpu-with-metadata",
				Metadata: &kubeletplugin.DeviceMetadata{Attributes: map[string]resourceapi.DeviceAttribute{
					string(deviceattribute.StandardDeviceAttributePCIBusID): {StringValue: &pciAddress},
				}},
			},
			expectAddress: pciAddress,
			expectFound:   true,
		},
		{
			name:          "no metadata",
			device:        kubeletplugin.Device{DeviceName: "gpu-without-metadata"},
			expectAddress: "0000:00:02.0",
			expectFound:   true,
		},
		{
			name:   "device gone",
			device: kubeletplugin.Device{DeviceName: "gpu-gone"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			address, found := state.preparedDevicePCIAddress(PreparedDevice{KubeletpluginDevice: tt.device})
			if address != tt.expectAddress || found != tt.expectFound {
				t.Errorf("unexpected PCI address %q, found %v, expected %q, %v", address, found, tt.expectAddress, tt.expectFound)
			}
		})
	}
}

// collectGauge returns the data points of the named gauge, keyed by encoded attributes.
func collectGauge(t *testing.T, reader sdkmetric.Reader, name string) map[string]int64 {
	t.Helper()

	var collected metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &collected); err != nil {
		t.Fatalf("failed to collect metrics: %v", err)
	}

	points := map[string]int64{}
	for _, scopeMetrics := range collected.ScopeMetrics {
		for _, m := range scopeMetrics.Metrics {
			if m.Name != name {
				continue
			}
			gauge, ok := m.Data.(metricdata.Gauge[int64])
			if !ok {
				t.Fatalf("unexpected %v data type: %T", name, m.Data)
			}
			for _, point := range gauge.DataPoints {
				points[point.Attributes.Encoded(attribute.DefaultEncoder())] = point.Value
			}
		}
	}

	return points
}

func encodedAttributes(pciAddress string, pod devicePod) string {
	set := attribute.NewSet(
		attribute.String("k8s.node.name", "node1"),
		attribute.String("pci.bdf", pciAddress),
		attribute.String("k8s.namespace.name", pod.Namespace),
		attribute.String("k8s.pod.name", pod.Name),
		attribute.String("k8s.pod.uid", pod.UID),
		attribute.String("k8s.resourceclaim.name", pod.ClaimName),
		attribute.String("k8s.resourceclaim.uid", string(pod.ClaimUID)),
		attribute.Bool("com.intel.gpu.admin_access", pod.AdminAccess),
	)
	return set.Encoded(attribute.DefaultEncoder())
}

// temporalities are the temporalities that the exporter might be configured
// with, the data points must be the same for all of them.
var temporalities = map[string]sdkmetric.TemporalitySelector{
	"cumulative": sdkmetric.DefaultTemporalitySelector,
	"delta": func(sdkmetric.InstrumentKind) metricdata.Temporality {
		return metricdata.DeltaTemporality
	},
}

func newTestClaimMetrics(t *testing.T, temporality sdkmetric.TemporalitySelector, devicePods devicePodsFunc) sdkmetric.Reader {
	t.Helper()

	reader := sdkmetric.NewManualReader(sdkmetric.WithTemporalitySelector(temporality))
	if _, err := newClaimMetricsWithProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)), "node1", devicePods); err != nil {
		t.Fatalf("failed to create claim metrics: %v", err)
	}

	return reader
}

func TestClaimMetricsDevicePods(t *testing.T) {
	for name, temporality := range temporalities {
		t.Run(name, func(t *testing.T) {
			testClaimMetricsDevicePods(t, temporality)
		})
	}
}

func testClaimMetricsDevicePods(t *testing.T, temporality sdkmetric.TemporalitySelector) {
	pod1 := claimPod{Namespace: "ns1", Name: "pod1", UID: "uid1"}
	pod2 := claimPod{Namespace: "ns1", Name: "pod2", UID: "uid2"}
	monitor := claimPod{Namespace: "monitoring", Name: "monitor", UID: "uid3"}
	pod1Claim1 := devicePod{claimPod: pod1, ClaimName: "claim1", ClaimUID: "claim-uid1"}
	pod2Claim1 := devicePod{claimPod: pod2, ClaimName: "claim1", ClaimUID: "claim-uid1"}
	// The same Pod using the same device through another claim.
	pod2Claim2 := devicePod{claimPod: pod2, ClaimName: "claim2", ClaimUID: "claim-uid2"}
	monitorClaim := devicePod{claimPod: monitor, ClaimName: "monitor", ClaimUID: "claim-uid3", AdminAccess: true}
	devicePods := map[string][]devicePod{
		"0000:00:01.0": {pod1Claim1, pod2Claim1, pod2Claim2, monitorClaim},
		"0000:00:02.0": {},
	}
	reader := newTestClaimMetrics(t, temporality, func() map[string][]devicePod { return devicePods })

	expected := map[string]int64{
		encodedAttributes("0000:00:01.0", pod1Claim1):   1,
		encodedAttributes("0000:00:01.0", pod2Claim1):   1,
		encodedAttributes("0000:00:01.0", pod2Claim2):   1,
		encodedAttributes("0000:00:01.0", monitorClaim): 1,
		encodedAttributes("0000:00:02.0", devicePod{}):  0,
	}
	// Current state is exported every time.
	for range 2 {
		if got := collectGauge(t, reader, devicePodsMetric); !reflect.DeepEqual(got, expected) {
			t.Errorf("unexpected data points:\n%v\nexpected:\n%v", got, expected)
		}
	}

	// Pods and claims that are gone are not exported anymore.
	devicePods["0000:00:01.0"] = []devicePod{pod2Claim2}
	expected = map[string]int64{
		encodedAttributes("0000:00:01.0", pod2Claim2):  1,
		encodedAttributes("0000:00:02.0", devicePod{}): 0,
	}
	if got := collectGauge(t, reader, devicePodsMetric); !reflect.DeepEqual(got, expected) {
		t.Errorf("unexpected data points after Pod change:\n%v\nexpected:\n%v", got, expected)
	}
}

func TestDevicePods(t *testing.T) {
	pod1 := claimPod{Namespace: "ns1", Name: "pod1", UID: "uid1"}
	pod2 := claimPod{Namespace: "ns1", Name: "pod2", UID: "uid2"}
	state := &nodeState{
		Allocatable: map[string]*device.DeviceInfo{
			"gpu1": {UID: "gpu1", PCIAddress: "0000:00:01.0"},
			"gpu2": {UID: "gpu2", PCIAddress: "0000:00:02.0"},
			"gpu3": {UID: "gpu3", PCIAddress: "0000:00:03.0"},
			// Unused device.
			"gpu4": {UID: "gpu4", PCIAddress: "0000:00:04.0"},
		},
		Prepared: ClaimPreparations{
			"claim1": {
				Namespace: "ns1",
				Name:      "claim1",
				// Two shares of the same device in the same claim.
				PreparedDevices: []PreparedDevice{
					{KubeletpluginDevice: kubeletplugin.Device{DeviceName: "gpu1"}},
					{KubeletpluginDevice: kubeletplugin.Device{DeviceName: "gpu1"}},
				},
			},
			// Another share of the same device for the same Pod.
			"claim2": {
				Namespace:       "ns1",
				Name:            "claim2",
				PreparedDevices: []PreparedDevice{{KubeletpluginDevice: kubeletplugin.Device{DeviceName: "gpu1"}}},
			},
			"monitor": {
				Namespace: "ns1",
				Name:      "monitor",
				PreparedDevices: []PreparedDevice{
					{AdminAccess: true, KubeletpluginDevice: kubeletplugin.Device{DeviceName: "gpu2"}},
				},
			},
			// Claim of an older driver version, with namespace and name not known.
			"claim3": {
				PreparedDevices: []PreparedDevice{{KubeletpluginDevice: kubeletplugin.Device{DeviceName: "gpu3"}}},
			},
			"claim4": {
				Namespace:       "ns1",
				Name:            "claim4",
				PreparedDevices: []PreparedDevice{{KubeletpluginDevice: kubeletplugin.Device{DeviceName: "gpu-gone"}}},
			},
		},
	}

	claimPods := map[string][]claimPod{
		"ns1/claim1":  {pod1, pod2},
		"ns1/claim2":  {pod1},
		"ns1/monitor": {pod2},
		"ns1/claim4":  {pod1},
	}
	devicePods := state.DevicePods(func(namespace, name string) []claimPod {
		if namespace == "" || name == "" {
			t.Errorf("Pods looked up for claim with unknown namespace or name: %q/%q", namespace, name)
		}
		return claimPods[namespace+"/"+name]
	})
	for _, pods := range devicePods {
		sort.Slice(pods, func(i, j int) bool {
			if pods[i].ClaimUID != pods[j].ClaimUID {
				return pods[i].ClaimUID < pods[j].ClaimUID
			}
			return pods[i].UID < pods[j].UID
		})
	}
	expected := map[string][]devicePod{
		"0000:00:01.0": {
			{claimPod: pod1, ClaimName: "claim1", ClaimUID: "claim1"},
			{claimPod: pod2, ClaimName: "claim1", ClaimUID: "claim1"},
			{claimPod: pod1, ClaimName: "claim2", ClaimUID: "claim2"},
		},
		"0000:00:02.0": {{claimPod: pod2, ClaimName: "monitor", ClaimUID: "monitor", AdminAccess: true}},
		"0000:00:03.0": {{ClaimUID: "claim3"}},
		"0000:00:04.0": {},
	}
	if !reflect.DeepEqual(devicePods, expected) {
		t.Errorf("unexpected device pods: %+v, expected: %+v", devicePods, expected)
	}
}

func TestClaimMetricsNil(t *testing.T) {
	var metrics *claimMetrics
	metrics.flush(context.Background())
	metrics.shutdown(context.Background())
}

func TestNewClaimMetrics(t *testing.T) {
	tests := []struct {
		name        string
		env         map[string]string
		expectNil   bool
		expectError bool
	}{
		{name: "default"},
		{name: "otlp http", env: map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf"}},
		{name: "otlp grpc", env: map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "grpc"}},
		{name: "otlp metrics grpc", env: map[string]string{"OTEL_EXPORTER_OTLP_METRICS_PROTOCOL": "grpc"}},
		{name: "unsupported protocol", env: map[string]string{"OTEL_EXPORTER_OTLP_PROTOCOL": "http/json"}, expectError: true},
		{name: "unsupported exporter", env: map[string]string{"OTEL_METRICS_EXPORTER": "unknown"}, expectError: true},
		{name: "none exporter", env: map[string]string{"OTEL_METRICS_EXPORTER": "none"}, expectNil: true},
	}

	ctx := context.Background()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Collector is unreachable, exporters connect lazily.
			t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
			for _, env := range []string{"OTEL_METRICS_EXPORTER", "OTEL_EXPORTER_OTLP_PROTOCOL", "OTEL_EXPORTER_OTLP_METRICS_PROTOCOL"} {
				t.Setenv(env, tt.env[env])
			}

			metrics, err := newClaimMetrics(ctx, "node1", func() map[string][]devicePod { return nil })
			if tt.expectError {
				if err == nil {
					t.Error("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if (metrics == nil) != tt.expectNil {
				t.Fatalf("expected nil metrics: %v, got %v", tt.expectNil, metrics)
			}

			// Do not wait for the final export to the unreachable collector.
			shutdownCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
			defer cancel()
			metrics.shutdown(shutdownCtx)
		})
	}
}
