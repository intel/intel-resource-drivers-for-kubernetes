//
// Copyright (C) 2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package main

import (
	"context"
	"net"
	"path"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	xpumapi "github.com/intel/xpumanager/xpumd/exporter/intelxpuinfo/api/deviceinfo/v1alpha2"
	"google.golang.org/grpc"
	drahealth "k8s.io/kubelet/pkg/apis/dra-health/v1"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/fakesysfs"
	gpudevice "github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
	testhelpers "github.com/intel/intel-resource-drivers-for-kubernetes/pkg/plugintesthelpers"
)

const xpumdTestDeviceUID = "0000-00-02-0-0x56c0"

// newXPUMDTestDriver returns a fake driver with a single GPU, and the test root dir.
func newXPUMDTestDriver(t *testing.T) (*driver, string) {
	t.Helper()

	testDirs, err := testhelpers.NewTestDirs(gpudevice.DriverName)
	t.Cleanup(func() { testhelpers.CleanupTest(t, t.Name(), testDirs.TestRoot) })
	if err != nil {
		t.Fatalf("setup error creating test dirs: %v", err)
	}

	testDevices := gpudevice.DevicesInfo{
		xpumdTestDeviceUID: {
			UID:           xpumdTestDeviceUID,
			Model:         "0x56c0",
			DeviceType:    "gpu",
			Driver:        "i915",
			CurrentDriver: "i915",
			CardName:      "card0",
			RenderDName:   "renderD128",
			MemoryMiB:     8192,
			MaxVFs:        16,
		},
	}
	if err := fakesysfs.FakeSysFsGpuContents(testDirs.SysfsRoot, testDirs.DevfsRoot, testDevices, false); err != nil {
		t.Fatalf("could not create fake sysfs: %v", err)
	}

	drv, err := getFakeDriver(testDirs)
	if err != nil {
		t.Fatalf("could not create fake driver: %v", err)
	}
	t.Cleanup(func() { _ = drv.Shutdown(context.TODO()) })

	return drv, testDirs.TestRoot
}

// WARNING: THIS IS A STATEFUL TEST - THE DRIVER IS _NOT_ CREATED PER TEST CASE,
// INSTEAD IT IS CREATED ONCE BEFORE THE TEST LOOP, AND EVERY NEXT TEST CASE MUTATES
// THE SAME DRIVER STATE. EACH TEST CASE EXPECTS THE DEVICE STATE LEFT BY THE PREVIOUS
// ONE, E.G. WHETHER AN UPDATE CHANGES ANYTHING AND REQUIRES PUBLISHING.
func TestConsumeXPUMDDeviceDetails(t *testing.T) {
	drv, _ := newXPUMDTestDriver(t)

	//nolint:forcetypeassert // We want the code to panic if our assumption turns out to be wrong.
	allocatable := drv.state.Allocatable.(map[string]*gpudevice.DeviceInfo)
	if _, found := allocatable[xpumdTestDeviceUID]; !found {
		t.Fatalf("device %v not found in allocatable", xpumdTestDeviceUID)
	}

	// Health updates are broadcast to the health streams only when the device changed,
	// together with publishing the ResourceSlice.
	healthUpdates := make(chan *drahealth.NodeWatchResourcesResponse, 1)
	drv.registerHealthStream(healthUpdates)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tests := []struct {
		name                string
		updates             []*xpumapi.DeviceHealth
		ignoreHealthWarning bool
		expectedHealth      string
		expectedUpdate      bool // if true, the update changes the device and is published
		expectedFirmwares   map[string]string
		missingDevice       bool // if true, the device should not be in allocatable
	}{
		{
			name: "One device, only health update with healthy status",
			updates: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:00:02.0",
							DeviceId: "56c0",
						},
						Model:  "Intel Arc A770",
						Memory: []*xpumapi.MemoryInfo{},
						Firmwares: []*xpumapi.FirmwareInfo{
							{Name: "gfx_data", Version: "Major+%3A+203%2C+OEM+Manufacturing+Data+%3A+5%2C+Major+VCN+%3A+0"},
							{Name: "fantable", Version: "0.0.0.0"},
							{Name: "vrconfig", Version: "0.0.0.0"},
						},
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "frequency", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK, Reason: "ok"},
						{Name: "memory", Reason: "unknown"},
						{Name: "temperature.core.gpu", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK, Reason: "ok"},
						{Name: "temperature.memory.memory", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK, Reason: "ok"},
					},
				},
			},
			expectedFirmwares: map[string]string{
				"gfx_data": "Major : 203, OEM Manufacturing Data : 5, Major VCN : 0",
				"fantable": "0.0.0.0",
				"vrconfig": "0.0.0.0",
			},
			ignoreHealthWarning: false,
			expectedHealth:      "Healthy",
			expectedUpdate:      true,
		},
		{
			name: "One device full update with healthy status",
			updates: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:00:02.0",
							DeviceId: "56c0",
						},
						Model: "Intel Arc A770",
						Memory: []*xpumapi.MemoryInfo{
							{
								Type: "gddr6",
								Size: uint64(16 * 1024 * 1024 * 1024),
							},
						},
						Firmwares: []*xpumapi.FirmwareInfo{
							{Name: "gfx_data", Version: "Major+%3A+203%2C+OEM+Manufacturing+Data+%3A+5%2C+Major+VCN+%3A+0"},
							{Name: "fantable", Version: "0.0.0.0"},
							{Name: "vrconfig", Version: "0.0.0.0"},
						},
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "frequency", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK, Reason: "ok"},
						{Name: "memory", Reason: "unknown"},
						{Name: "temperature.core.gpu", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK, Reason: "ok"},
						{Name: "temperature.memory.memory", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK, Reason: "ok"},
					},
				},
			},
			ignoreHealthWarning: false,
			expectedHealth:      "Healthy",
			expectedUpdate:      true,
			expectedFirmwares: map[string]string{
				"gfx_data": "Major : 203, OEM Manufacturing Data : 5, Major VCN : 0",
				"fantable": "0.0.0.0",
				"vrconfig": "0.0.0.0",
			},
		},
		{
			name: "Repeated full device update with healthy status, no changes",
			updates: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:00:02.0",
							DeviceId: "56c0",
						},
						Model: "Intel Arc A770",
						Memory: []*xpumapi.MemoryInfo{
							{
								Type: "gddr6",
								Size: uint64(16 * 1024 * 1024 * 1024),
							},
						},
						Firmwares: []*xpumapi.FirmwareInfo{
							{Name: "gfx_data", Version: "Major+%3A+203%2C+OEM+Manufacturing+Data+%3A+5%2C+Major+VCN+%3A+0"},
							{Name: "fantable", Version: "0.0.0.0"},
							{Name: "vrconfig", Version: "0.0.0.0"},
						},
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "frequency", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK, Reason: "ok"},
						{Name: "memory", Reason: "unknown"},
						{Name: "temperature.core.gpu", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK, Reason: "ok"},
						{Name: "temperature.memory.memory", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK, Reason: "ok"},
					},
				},
			},
			ignoreHealthWarning: false,
			expectedHealth:      "Healthy",
			expectedUpdate:      false,
			expectedFirmwares: map[string]string{
				"gfx_data": "Major : 203, OEM Manufacturing Data : 5, Major VCN : 0",
				"fantable": "0.0.0.0",
				"vrconfig": "0.0.0.0",
			},
		},
		{
			name: "One device full update with unhealthy status",
			updates: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:00:02.0",
							DeviceId: "56c0",
						},
						Model: "Intel Arc A770",
						Memory: []*xpumapi.MemoryInfo{
							{
								Type: "gddr6",
								Size: uint64(1 * 1024 * 1024 * 1024),
							},
						},
						Firmwares: []*xpumapi.FirmwareInfo{
							{Name: "gfx_data", Version: "Major+%3A+203%2C+OEM+Manufacturing+Data+%3A+5%2C+Major+VCN+%3A+0"},
							{Name: "fantable", Version: "0.0.0.0"},
							{Name: "vrconfig", Version: "0.0.0.0"},
						},
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "frequency", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_CRITICAL, Reason: "oops"},
						{Name: "memory", Reason: "unknown"},
						{Name: "temperature.core.gpu", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK, Reason: "ok"},
						{Name: "temperature.memory.memory", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK, Reason: "ok"},
					},
				},
			},
			ignoreHealthWarning: false,
			expectedHealth:      "Unhealthy",
			expectedUpdate:      true,
			expectedFirmwares: map[string]string{
				"gfx_data": "Major : 203, OEM Manufacturing Data : 5, Major VCN : 0",
				"fantable": "0.0.0.0",
				"vrconfig": "0.0.0.0",
			},
		},
		{
			// TODO: implement rediscovery. For now this just triggers error log message from the driver.
			name: "Unexpected undiscovered device missing from allocatable",
			updates: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:03:00.0",
							DeviceId: "56c0",
						},
						Model: "DataCenter Flex 170",
						Memory: []*xpumapi.MemoryInfo{
							{
								Type: "gddr6",
								Size: uint64(16 * 1024 * 1024 * 1024),
							},
						},
					},
				},
			},
			ignoreHealthWarning: false,
			expectedHealth:      "Unhealthy",
			expectedUpdate:      false,
			missingDevice:       true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Set the driver's ignoreHealthWarning setting.
			drv.ignoreHealthWarning = tt.ignoreHealthWarning
			drv.ConsumeXPUMDDeviceDetails(ctx, tt.updates)

			select {
			case <-healthUpdates:
				if !tt.expectedUpdate {
					t.Error("expected no health update for an update without changes")
				}
			default:
				if tt.expectedUpdate {
					t.Error("expected health update to be broadcast")
				}
			}

			// Check drv.state.Allocatable has been updated with the new health and memory info.
			updatedDev, exists := allocatable[xpumdTestDeviceUID]
			if tt.missingDevice {
				// Nothing to check, the error must have been logged.
				return
			}
			if !exists {
				t.Fatalf("device %v not found in allocatable after update", xpumdTestDeviceUID)
			}
			if updatedDev.Health() != tt.expectedHealth {
				t.Errorf("expected health %s, got %s", tt.expectedHealth, updatedDev.Health())
			}
			expectedMemoryMiB := uint64(0)
			if len(tt.updates[0].Info.Memory) > 0 {
				expectedMemoryMiB = tt.updates[0].Info.Memory[0].Size / (1024 * 1024)
			}
			if updatedDev.MemoryMiB != expectedMemoryMiB {
				t.Errorf("expected MemoryMiB %d, got %d", expectedMemoryMiB, updatedDev.MemoryMiB)
			}
			if !reflect.DeepEqual(updatedDev.Firmware, tt.expectedFirmwares) {
				t.Errorf("expected firmwares %v, got %v", tt.expectedFirmwares, updatedDev.Firmware)
			}
		})
	}
}

func TestXpumDevicesToAllocatableDevicesInfo(t *testing.T) {
	tests := []struct {
		name          string
		xpumDevices   []*xpumapi.DeviceHealth
		ignoreWarning bool
		expectDevices gpudevice.DevicesInfo
	}{
		{
			name:          "Empty device list returns empty DevicesInfo",
			xpumDevices:   []*xpumapi.DeviceHealth{},
			ignoreWarning: true,
			expectDevices: gpudevice.DevicesInfo{},
		},
		{
			name: "Healthy device with no severity issues",
			xpumDevices: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:00:02.0",
							DeviceId: "56c0",
						},
						Model: "Intel Arc A770",
						Memory: []*xpumapi.MemoryInfo{
							{Size: uint64(16 * 1024 * 1024 * 1024)},
						},
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "CoreThermal", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK},
					},
				},
			},
			ignoreWarning: true,
			expectDevices: gpudevice.DevicesInfo{
				"0000-00-02-0-0x56c0": &gpudevice.DeviceInfo{
					UID:        "0000-00-02-0-0x56c0",
					PCIAddress: "0000:00:02.0",
					Model:      "0x56c0",
					ModelName:  "Intel Arc A770",
					MemoryMiB:  16384,
					Firmware:   map[string]string{},
					HealthStatus: map[string]string{
						"CoreThermal": "Healthy",
					},
				},
			},
		},
		{
			name: "Device firmware versions are URL-decoded",
			xpumDevices: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:00:02.0",
							DeviceId: "56c0",
						},
						Model: "Intel Arc A770",
						Firmwares: []*xpumapi.FirmwareInfo{
							{Name: "gfx_data", Version: "Major+%3A+203%2C+OEM+Manufacturing+Data+%3A+5%2C+Major+VCN+%3A+0"},
							{Name: "fantable", Version: "0.0.0.0"},
							{Name: "gfx", Version: "not+decodable+%ZZ"},
						},
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "CoreThermal", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK},
					},
				},
			},
			ignoreWarning: true,
			expectDevices: gpudevice.DevicesInfo{
				"0000-00-02-0-0x56c0": &gpudevice.DeviceInfo{
					UID:        "0000-00-02-0-0x56c0",
					PCIAddress: "0000:00:02.0",
					Model:      "0x56c0",
					ModelName:  "Intel Arc A770",
					Firmware: map[string]string{
						"gfx_data": "Major : 203, OEM Manufacturing Data : 5, Major VCN : 0",
						"fantable": "0.0.0.0",
						"gfx":      "not decodable %ZZ",
					},
					HealthStatus: map[string]string{
						"CoreThermal": "Healthy",
					},
				},
			},
		},
		{
			name: "Device with WARNING severity unhealthy when ignoreWarning=false",
			xpumDevices: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:00:02.0",
							DeviceId: "0x56c0",
						},
						Model: "Intel Arc A770",
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "CoreThermal", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_WARNING},
					},
				},
			},
			ignoreWarning: false,
			expectDevices: gpudevice.DevicesInfo{
				"0000-00-02-0-0x56c0": &gpudevice.DeviceInfo{
					UID:        "0000-00-02-0-0x56c0",
					PCIAddress: "0000:00:02.0",
					Model:      "0x56c0",
					ModelName:  "Intel Arc A770",
					Firmware:   map[string]string{},
					HealthStatus: map[string]string{
						"CoreThermal": "Unhealthy",
					},
				},
			},
		},
		{
			name: "Device with WARNING severity healthy when ignoreWarning=true",
			xpumDevices: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:00:02.0",
							DeviceId: "0x56c0",
						},
						Model: "Intel Arc A770",
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "CoreThermal", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_WARNING},
					},
				},
			},
			ignoreWarning: true,
			expectDevices: gpudevice.DevicesInfo{
				"0000-00-02-0-0x56c0": &gpudevice.DeviceInfo{
					UID:        "0000-00-02-0-0x56c0",
					PCIAddress: "0000:00:02.0",
					Model:      "0x56c0",
					ModelName:  "Intel Arc A770",
					Firmware:   map[string]string{},
					HealthStatus: map[string]string{
						"CoreThermal": "Healthy",
					},
				},
			},
		},
		{
			name: "Device with CRITICAL severity always unhealthy",
			xpumDevices: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:00:02.0",
							DeviceId: "0x56c0",
						},
						Model: "Intel Arc A770",
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "CoreThermal", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_CRITICAL},
					},
				},
			},
			ignoreWarning: true,
			expectDevices: gpudevice.DevicesInfo{
				"0000-00-02-0-0x56c0": &gpudevice.DeviceInfo{
					UID:        "0000-00-02-0-0x56c0",
					PCIAddress: "0000:00:02.0",
					Model:      "0x56c0",
					ModelName:  "Intel Arc A770",
					Firmware:   map[string]string{},
					HealthStatus: map[string]string{
						"CoreThermal": "Unhealthy",
					},
				},
			},
		},
		{
			name: "Device with multiple health metrics",
			xpumDevices: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:00:02.0",
							DeviceId: "0x56c0",
						},
						Model: "Intel Arc A770",
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "CoreThermal", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK},
						{Name: "Memory", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_WARNING},
						{Name: "Power", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK},
					},
				},
			},
			ignoreWarning: true,
			expectDevices: gpudevice.DevicesInfo{
				"0000-00-02-0-0x56c0": &gpudevice.DeviceInfo{
					UID:        "0000-00-02-0-0x56c0",
					PCIAddress: "0000:00:02.0",
					Model:      "0x56c0",
					ModelName:  "Intel Arc A770",
					Firmware:   map[string]string{},
					HealthStatus: map[string]string{
						"CoreThermal": "Healthy",
						"Memory":      "Healthy",
						"Power":       "Healthy",
					},
				},
			},
		},
		{
			name: "Multiple devices processed correctly",
			xpumDevices: []*xpumapi.DeviceHealth{
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:03:00.0",
							DeviceId: "0x56c0",
						},
						Model: "Intel Arc A770",
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "CoreThermal", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK},
						{Name: "Memory", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_WARNING},
						{Name: "Power", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK},
					},
				},
				{
					Info: &xpumapi.DeviceInformation{
						Pci: &xpumapi.PciInfo{
							Bdf:      "0000:05:00.0",
							DeviceId: "0x56c1",
						},
						Model: "Intel Arc A750",
					},
					Health: []*xpumapi.HealthStatus{
						{Name: "CoreThermal", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK},
						{Name: "Memory", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_OK},
						{Name: "Power", Severity: xpumapi.SeverityLevel_SEVERITY_LEVEL_CRITICAL},
					},
				},
			},
			ignoreWarning: true,
			expectDevices: gpudevice.DevicesInfo{
				"0000-03-00-0-0x56c0": &gpudevice.DeviceInfo{
					UID:        "0000-03-00-0-0x56c0",
					PCIAddress: "0000:03:00.0",
					Model:      "0x56c0",
					ModelName:  "Intel Arc A770",
					Firmware:   map[string]string{},
					HealthStatus: map[string]string{
						"CoreThermal": "Healthy",
						"Memory":      "Healthy",
						"Power":       "Healthy",
					},
				},
				"0000-05-00-0-0x56c1": &gpudevice.DeviceInfo{
					UID:        "0000-05-00-0-0x56c1",
					PCIAddress: "0000:05:00.0",
					Model:      "0x56c1",
					ModelName:  "Intel Arc A750",
					Firmware:   map[string]string{},
					HealthStatus: map[string]string{
						"CoreThermal": "Healthy",
						"Memory":      "Healthy",
						"Power":       "Unhealthy",
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			devicesInfo := xpumDevicesToAllocatableDevicesInfo(tt.xpumDevices, tt.ignoreWarning)

			if len(devicesInfo) != len(tt.expectDevices) {
				t.Fatalf("expected %d devices, got %d", len(tt.expectDevices), len(devicesInfo))
			}

			for uid, expectedInfo := range tt.expectDevices {
				actualInfo, exists := devicesInfo[uid]
				if !exists {
					t.Fatalf("expected device with UID %s not found in result", uid)
				}
				if !reflect.DeepEqual(actualInfo, expectedInfo) {
					t.Fatalf("expected device info for UID %s:\n%+v\ngot:\n%+v", uid, expectedInfo, actualInfo)
				}
			}
		})
	}
}

// fakeXPUMDServer imitates xpumd being restarted once. On the first connection it streams
// devicesBeforeRestart and closes the stream when restart is closed. On any later connection
// it streams devicesAfterRestart and keeps the stream open until the client goes away.
type fakeXPUMDServer struct {
	xpumapi.UnimplementedDeviceInfoServer
	devicesBeforeRestart []*xpumapi.DeviceHealth
	devicesAfterRestart  []*xpumapi.DeviceHealth
	restart              chan struct{}
	connections          atomic.Int32
}

func (f *fakeXPUMDServer) WatchDeviceHealth(_ *xpumapi.WatchDeviceHealthRequest, stream grpc.ServerStreamingServer[xpumapi.DeviceHealthResponse]) error {
	if f.connections.Add(1) == 1 {
		if err := stream.Send(&xpumapi.DeviceHealthResponse{Devices: f.devicesBeforeRestart}); err != nil {
			return err
		}
		select {
		case <-f.restart:
		case <-stream.Context().Done():
		}
		// Returning ends the stream, the client receives EOF.
		return nil
	}

	if err := stream.Send(&xpumapi.DeviceHealthResponse{Devices: f.devicesAfterRestart}); err != nil {
		return err
	}
	<-stream.Context().Done()

	return nil
}

func xpumdFrequencyHealth(severity xpumapi.SeverityLevel) []*xpumapi.DeviceHealth {
	return []*xpumapi.DeviceHealth{
		{
			Info:   &xpumapi.DeviceInformation{Pci: &xpumapi.PciInfo{Bdf: "0000:00:02.0", DeviceId: "56c0"}},
			Health: []*xpumapi.HealthStatus{{Name: "frequency", Severity: severity}},
		},
	}
}

// startFakeXPUMDServer serves fake xpumd on the socket until the test ends.
func startFakeXPUMDServer(t *testing.T, socketPath string, devicesBeforeRestart, devicesAfterRestart []*xpumapi.DeviceHealth) *fakeXPUMDServer {
	t.Helper()

	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatalf("could not listen on socket %v: %v", socketPath, err)
	}

	fakeServer := &fakeXPUMDServer{
		devicesBeforeRestart: devicesBeforeRestart,
		devicesAfterRestart:  devicesAfterRestart,
		restart:              make(chan struct{}),
	}
	grpcServer := grpc.NewServer()
	xpumapi.RegisterDeviceInfoServer(grpcServer, fakeServer)
	go func() { _ = grpcServer.Serve(listener) }()
	t.Cleanup(grpcServer.Stop)

	return fakeServer
}

// waitForDeviceHealth waits until the device health reported by the driver becomes expected.
func waitForDeviceHealth(t *testing.T, drv *driver, deviceUID, expected string) {
	t.Helper()

	//nolint:forcetypeassert
	dev := drv.state.Allocatable.(map[string]*gpudevice.DeviceInfo)[deviceUID]
	deadline := time.Now().Add(5 * time.Second)
	for {
		drv.state.Lock()
		health := dev.Health()
		drv.state.Unlock()

		if health == expected {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected device %v health %v, got %v", deviceUID, expected, health)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestXPUMDListenReconnectsAfterXPUMDRestart(t *testing.T) {
	drv, testRoot := newXPUMDTestDriver(t)
	socketPath := path.Join(testRoot, DefaultSocketFilename)
	fakeServer := startFakeXPUMDServer(t, socketPath,
		xpumdFrequencyHealth(xpumapi.SeverityLevel_SEVERITY_LEVEL_CRITICAL),
		xpumdFrequencyHealth(xpumapi.SeverityLevel_SEVERITY_LEVEL_OK))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		drv.xpumdListen(ctx, socketPath, false)
	}()

	waitForDeviceHealth(t, drv, xpumdTestDeviceUID, gpudevice.HealthUnhealthy)

	// xpumd restarts: the listener must reconnect and keep consuming health updates.
	close(fakeServer.restart)
	waitForDeviceHealth(t, drv, xpumdTestDeviceUID, gpudevice.HealthHealthy)
	if connections := fakeServer.connections.Load(); connections != 2 {
		t.Errorf("expected listener to connect twice, got %d connections", connections)
	}

	// Canceling the context interrupts the stream, the listener stops after the error retry delay.
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("xpumd listener did not stop")
	}
}

func TestApplyHealthStatus(t *testing.T) {
	tests := []struct {
		name            string
		oldHealth       map[string]string
		newHealth       map[string]string
		expectedPublish bool
		expectedHealth  map[string]string
	}{
		{
			name:            "unchanged health",
			oldHealth:       map[string]string{"temperature": gpudevice.HealthHealthy},
			newHealth:       map[string]string{"temperature": gpudevice.HealthHealthy},
			expectedPublish: false,
			expectedHealth:  map[string]string{"temperature": gpudevice.HealthHealthy},
		},
		{
			name:            "known health changes",
			oldHealth:       map[string]string{"temperature": gpudevice.HealthHealthy},
			newHealth:       map[string]string{"temperature": gpudevice.HealthUnhealthy},
			expectedPublish: true,
			expectedHealth:  map[string]string{"temperature": gpudevice.HealthUnhealthy},
		},
		{
			// Overall health is published in the ResourceSlice, it changes from unknown to healthy.
			name:            "first healthy status of device with unknown health needs publishing",
			oldHealth:       map[string]string{},
			newHealth:       map[string]string{"temperature": gpudevice.HealthHealthy},
			expectedPublish: true,
			expectedHealth:  map[string]string{"temperature": gpudevice.HealthHealthy},
		},
		{
			name:            "new healthy status of healthy device does not need publishing",
			oldHealth:       map[string]string{"temperature": gpudevice.HealthHealthy},
			newHealth:       map[string]string{"temperature": gpudevice.HealthHealthy, "memory": gpudevice.HealthHealthy},
			expectedPublish: false,
			expectedHealth:  map[string]string{"temperature": gpudevice.HealthHealthy, "memory": gpudevice.HealthHealthy},
		},
		{
			name:            "unhealthy status no longer reported is considered healthy",
			oldHealth:       map[string]string{"temperature": gpudevice.HealthUnhealthy},
			newHealth:       map[string]string{},
			expectedPublish: true,
			expectedHealth:  map[string]string{},
		},
		{
			name: "driver's own health statuses are kept",
			oldHealth: map[string]string{
				"temperature":                          gpudevice.HealthHealthy,
				gpudevice.DriverChangeFailed:           gpudevice.HealthUnhealthy,
				gpudevice.HealthStatusUnexpectedDriver: gpudevice.HealthUnhealthy,
			},
			newHealth: map[string]string{"temperature": gpudevice.HealthHealthy},
			// xpumd does not report the driver's own health statuses, so they are seen as no longer
			// reported unhealthy statuses, and republishing is requested even though they are kept.
			expectedPublish: true,
			expectedHealth: map[string]string{
				"temperature":                          gpudevice.HealthHealthy,
				gpudevice.DriverChangeFailed:           gpudevice.HealthUnhealthy,
				gpudevice.HealthStatusUnexpectedDriver: gpudevice.HealthUnhealthy,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			foundDevice := &gpudevice.DeviceInfo{UID: "uid1", HealthStatus: tt.oldHealth}
			newDeviceInfo := &gpudevice.DeviceInfo{UID: "uid1", HealthStatus: tt.newHealth}

			if needToPublish := applyHealthStatus(foundDevice, newDeviceInfo); needToPublish != tt.expectedPublish {
				t.Errorf("expected ResourceSlice publishing needed %v, got %v", tt.expectedPublish, needToPublish)
			}
			if !reflect.DeepEqual(foundDevice.HealthStatus, tt.expectedHealth) {
				t.Errorf("expected health status %v, got %v", tt.expectedHealth, foundDevice.HealthStatus)
			}
		})
	}
}
