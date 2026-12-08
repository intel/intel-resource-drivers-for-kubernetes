//
// Copyright (C) 2025-2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package discovery_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"

	"k8s.io/utils/ptr"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/fakesysfs"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/discovery"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/helpers"
	testhelpers "github.com/intel/intel-resource-drivers-for-kubernetes/pkg/plugintesthelpers"
)

func createFakeSysfsWithSingleGpu(sysfsRoot, devfsRoot string) error {
	if err := fakesysfs.FakeSysFsGpuContents(
		sysfsRoot,
		devfsRoot,
		device.DevicesInfo{
			"0000-0f-00-0-0x56c0": {
				Model:         "0x56c0",
				ModelName:     "Flex 170",
				FamilyName:    "Data Center Flex",
				PCIAddress:    "0000:0f:00.0",
				MemoryMiB:     8192,
				DeviceType:    "gpu",
				CardName:      "card0",
				MEIName:       "mei0",
				RenderDName:   "renderD128",
				Millicores:    1000,
				UID:           "0000-0f-00-0-0x56c0",
				MaxVFs:        16,
				Driver:        device.SysfsI915DriverName,
				CurrentDriver: device.SysfsI915DriverName,
			},
		},
		false,
	); err != nil {
		return fmt.Errorf("could not set up fake sysfs gpu contents: %v", err)
	}
	return nil
}

func createFakeSysfsWithSingleVFIOGpu(sysfsRoot, devfsRoot string) error {
	if err := fakesysfs.FakeSysFsGpuContents(
		sysfsRoot,
		devfsRoot,
		device.DevicesInfo{
			"0000-0f-00-0-0xe211": {
				Model:         "0xe211",
				PCIAddress:    "0000:0f:00.0",
				MemoryMiB:     8192,
				DeviceType:    "gpu",
				VFIODevice:    "vfio0",
				IOMMUGroup:    "15",
				Millicores:    1000,
				UID:           "0000-0f-00-0-0xe211",
				MaxVFs:        16,
				Driver:        device.SysfsXeVFIODriverName,
				CurrentDriver: device.SysfsXeVFIODriverName,
			},
		},
		false,
	); err != nil {
		return fmt.Errorf("could not set up fake sysfs gpu contents: %v", err)
	}
	return nil
}

// createFakeSysfsWithSingleSurvivabilityGpu creates a GPU that the KMD probed in survivability
// mode: no DRM devices, only the MEI device for firmware reflashing.
func createFakeSysfsWithSingleSurvivabilityGpu(sysfsRoot, devfsRoot string) error {
	if err := fakesysfs.FakeSysFsGpuContents(
		sysfsRoot,
		devfsRoot,
		device.DevicesInfo{
			"0000-0f-00-0-0xe211": {
				Model:         "0xe211",
				PCIAddress:    "0000:0f:00.0",
				DeviceType:    "gpu",
				MEIName:       "mei0",
				I2CName:       "i2c-0",
				Millicores:    1000,
				UID:           "0000-0f-00-0-0xe211",
				Driver:        device.SysfsXeDriverName,
				CurrentDriver: device.SysfsXeDriverName,
				Survivability: true,
			},
		},
		false,
	); err != nil {
		return fmt.Errorf("could not set up fake sysfs gpu contents: %v", err)
	}
	return nil
}

func createFakeSysfsWithSinglePFTwoVFIOGpus(sysfsRoot, devfsRoot string) error {
	if err := fakesysfs.FakeSysFsGpuContents(
		sysfsRoot,
		devfsRoot,
		device.DevicesInfo{
			"0000-0f-00-0-0xe211": {
				Model:         "0xe211",
				PCIAddress:    "0000:0f:00.0",
				MemoryMiB:     8192,
				DeviceType:    "gpu",
				CardName:      "card0",
				RenderDName:   "renderD128",
				MEIName:       "mei0",
				Millicores:    1000,
				UID:           "0000-0f-00-0-0xe211",
				MaxVFs:        7,
				Driver:        device.SysfsXeDriverName,
				CurrentDriver: device.SysfsXeDriverName,
			},
			"0000-0f-00-1-0xe211": {
				Model:         "0xe211",
				PCIAddress:    "0000:0f:00.1",
				MemoryMiB:     8192,
				DeviceType:    "vf",
				VFIndex:       1,
				VFIODevice:    "vfio0",
				IOMMUGroup:    "15",
				Millicores:    1000,
				UID:           "0000-0f-00-1-0xe211",
				Driver:        device.SysfsXeVFIODriverName,
				CurrentDriver: device.SysfsXeVFIODriverName,
				ParentUID:     "0000-0f-00-0-0xe211",
			},
			"0000-0f-00-2-0xe211": {
				Model:         "0xe211",
				PCIAddress:    "0000:0f:00.2",
				MemoryMiB:     8192,
				DeviceType:    "vf",
				VFIndex:       2,
				VFIODevice:    "vfio1",
				IOMMUGroup:    "16",
				Millicores:    1000,
				UID:           "0000-0f-00-2-0xe211",
				Driver:        device.SysfsXeVFIODriverName,
				CurrentDriver: device.SysfsXeVFIODriverName,
				ParentUID:     "0000-0f-00-0-0xe211",
			},
		},
		false,
	); err != nil {
		return fmt.Errorf("could not set up fake sysfs gpu contents: %v", err)
	}
	return nil
}

//nolint:cyclop
func TestDiscoverDevices(t *testing.T) {
	tests := []struct {
		name        string
		setupFunc   func(sysfsDir string, namingStyle string) error
		namingStyle string
		expected    map[string]*device.DeviceInfo
	}{
		{
			name:      "no device",
			setupFunc: nil,
			expected:  map[string]*device.DeviceInfo{},
		},
		{
			name:      "single device",
			setupFunc: createFakeSysfsWithSingleGpu,
			expected: map[string]*device.DeviceInfo{
				"0000-0f-00-0-0x56c0": {
					Model:         "0x56c0",
					ModelName:     "Flex 170",
					FamilyName:    "Data Center Flex",
					PCIAddress:    "0000:0f:00.0",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "gpu",
					CardName:      "card0",
					MEIName:       "mei0",
					RenderDName:   "renderD128",
					Millicores:    1000,
					UID:           "0000-0f-00-0-0x56c0",
					MaxVFs:        16,
					Driver:        device.SysfsI915DriverName,
					CurrentDriver: device.SysfsI915DriverName,
					HealthStatus:  map[string]string{},
				},
			},
		},
		{
			name: "single device with subsystem vendor and device IDs",
			setupFunc: func(sysfsRoot, devfsRoot string) error {
				if err := createFakeSysfsWithSingleGpu(sysfsRoot, devfsRoot); err != nil {
					return err
				}

				pciDeviceDir := path.Join(sysfsRoot, device.SysfsPCIDevicesPath, "0000:0f:00.0")
				if err := helpers.WriteFile(path.Join(pciDeviceDir, "subsystem_vendor"), "0x1043"); err != nil {
					return err
				}

				return helpers.WriteFile(path.Join(pciDeviceDir, "subsystem_device"), "0x8888")
			},
			expected: map[string]*device.DeviceInfo{
				"0000-0f-00-0-0x56c0": {
					Model:         "0x56c0",
					ModelName:     "Flex 170",
					FamilyName:    "Data Center Flex",
					PCIAddress:    "0000:0f:00.0",
					PCIRoot:       "pci0000:00",
					SubVendorId:   "0x1043",
					SubDeviceId:   "0x8888",
					MemoryMiB:     0,
					DeviceType:    "gpu",
					CardName:      "card0",
					MEIName:       "mei0",
					RenderDName:   "renderD128",
					Millicores:    1000,
					UID:           "0000-0f-00-0-0x56c0",
					MaxVFs:        16,
					Driver:        device.SysfsI915DriverName,
					CurrentDriver: device.SysfsI915DriverName,
					HealthStatus:  map[string]string{},
				},
			},
		},
		{
			name: "with 1 vf",
			setupFunc: func(sysfsRoot, devfsRoot string) error {
				if err := fakesysfs.FakeSysFsGpuContents(
					sysfsRoot,
					devfsRoot,
					device.DevicesInfo{
						"0000-0f-00-0-0x56c0": {
							Model:         "0x56c0",
							ModelName:     "Flex 170",
							FamilyName:    "Data Center Flex",
							PCIAddress:    "0000:0f:00.0",
							MemoryMiB:     8192,
							DeviceType:    "gpu",
							CardName:      "card0",
							MEIName:       "mei0",
							RenderDName:   "renderD128",
							Millicores:    1000,
							UID:           "0000-0f-00-0-0x56c0",
							MaxVFs:        16,
							Driver:        device.SysfsI915DriverName,
							CurrentDriver: device.SysfsI915DriverName,
						},
						"0000-0f-00-1-0x56c0": {
							Model:         "0x56c0",
							ModelName:     "Flex 170",
							FamilyName:    "Data Center Flex",
							PCIAddress:    "0000:0f:00.1",
							MemoryMiB:     8192,
							DeviceType:    "vf",
							ParentUID:     "0000-0f-00-0-0x56c0",
							CardName:      "card1",
							RenderDName:   "renderD129",
							Millicores:    1000,
							UID:           "0000-0f-00-1-0x56c0",
							MaxVFs:        0,
							Driver:        device.SysfsI915DriverName,
							CurrentDriver: device.SysfsI915DriverName,
						},
					},
					false,
				); err != nil {
					return fmt.Errorf("could not set up fake sysfs gpu contents: %v", err)
				}
				return nil
			},
			expected: map[string]*device.DeviceInfo{
				"0000-0f-00-0-0x56c0": {
					Model:         "0x56c0",
					ModelName:     "Flex 170",
					FamilyName:    "Data Center Flex",
					PCIAddress:    "0000:0f:00.0",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "gpu",
					CardName:      "card0",
					MEIName:       "mei0",
					RenderDName:   "renderD128",
					Millicores:    1000,
					UID:           "0000-0f-00-0-0x56c0",
					MaxVFs:        16,
					Driver:        device.SysfsI915DriverName,
					CurrentDriver: device.SysfsI915DriverName,
					HealthStatus:  map[string]string{},
				},
				"0000-0f-00-1-0x56c0": {
					Model:         "0x56c0",
					ModelName:     "Flex 170",
					FamilyName:    "Data Center Flex",
					PCIAddress:    "0000:0f:00.1",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "vf",
					ParentUID:     "0000-0f-00-0-0x56c0",
					CardName:      "card1",
					RenderDName:   "renderD129",
					Millicores:    1000,
					UID:           "0000-0f-00-1-0x56c0",
					MaxVFs:        0,
					Driver:        device.SysfsI915DriverName,
					CurrentDriver: device.SysfsI915DriverName,
					HealthStatus:  map[string]string{},
				},
			},
		},
		{
			name: "i915 device file read error",
			setupFunc: func(sysfsRoot, devfsRoot string) error {
				if err := createFakeSysfsWithSingleGpu(sysfsRoot, devfsRoot); err != nil {
					return err
				}
				return os.Remove(path.Join(sysfsRoot, device.SysfsPCIDriversPath, device.SysfsI915DriverName, "0000:0f:00.0", "device"))
			},
			expected: map[string]*device.DeviceInfo{},
		},
		{
			name: "totalvfs read error",
			setupFunc: func(sysfsRoot, devfsRoot string) error {
				if err := createFakeSysfsWithSingleGpu(sysfsRoot, devfsRoot); err != nil {
					return err
				}
				return os.Remove(path.Join(sysfsRoot, device.SysfsPCIDriversPath, device.SysfsI915DriverName, "0000:0f:00.0", "sriov_totalvfs"))
			},
			expected: map[string]*device.DeviceInfo{
				"0000-0f-00-0-0x56c0": {
					Model:         "0x56c0",
					ModelName:     "Flex 170",
					FamilyName:    "Data Center Flex",
					PCIAddress:    "0000:0f:00.0",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "gpu",
					CardName:      "card0",
					MEIName:       "mei0",
					RenderDName:   "renderD128",
					Millicores:    1000,
					UID:           "0000-0f-00-0-0x56c0",
					MaxVFs:        0,
					Driver:        device.SysfsI915DriverName,
					CurrentDriver: device.SysfsI915DriverName,
					HealthStatus:  map[string]string{},
				},
			},
		},
		{
			name: "driversAutoprobeFile read error",
			setupFunc: func(sysfsRoot, devfsRoot string) error {
				if err := createFakeSysfsWithSingleGpu(sysfsRoot, devfsRoot); err != nil {
					return err
				}
				return os.RemoveAll(path.Join(sysfsRoot, device.SysfsPCIDriversPath, device.SysfsI915DriverName, "0000:0f:00.0", "sriov_drivers_autoprobe"))
			},
			expected: map[string]*device.DeviceInfo{
				"0000-0f-00-0-0x56c0": {
					Model:         "0x56c0",
					ModelName:     "Flex 170",
					FamilyName:    "Data Center Flex",
					PCIAddress:    "0000:0f:00.0",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "gpu",
					CardName:      "card0",
					MEIName:       "mei0",
					RenderDName:   "renderD128",
					Millicores:    1000,
					UID:           "0000-0f-00-0-0x56c0",
					MaxVFs:        0,
					Driver:        device.SysfsI915DriverName,
					CurrentDriver: device.SysfsI915DriverName,
					HealthStatus:  map[string]string{},
				},
			},
		},
		{
			name: "drm dir read error",
			setupFunc: func(sysfsRoot, devfsRoot string) error {
				if err := createFakeSysfsWithSingleGpu(sysfsRoot, devfsRoot); err != nil {
					return err
				}
				return os.RemoveAll(path.Join(sysfsRoot, device.SysfsPCIDriversPath, device.SysfsI915DriverName, "0000:0f:00.0", "drm"))
			},
			expected: map[string]*device.DeviceInfo{},
		},
		{
			name: "drm dir read error",
			setupFunc: func(sysfsRoot, devfsRoot string) error {
				if err := createFakeSysfsWithSingleGpu(sysfsRoot, devfsRoot); err != nil {
					return err
				}
				return os.RemoveAll(path.Join(sysfsRoot, device.SysfsPCIDriversPath, device.SysfsI915DriverName, "0000:0f:00.0", "drm"))
			},
			expected: map[string]*device.DeviceInfo{},
		},
		{
			name:        "classic naming style",
			setupFunc:   createFakeSysfsWithSingleGpu,
			namingStyle: "classic",
			expected: map[string]*device.DeviceInfo{
				"card0": {
					Model:         "0x56c0",
					ModelName:     "Flex 170",
					FamilyName:    "Data Center Flex",
					PCIAddress:    "0000:0f:00.0",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "gpu",
					CardName:      "card0",
					MEIName:       "mei0",
					RenderDName:   "renderD128",
					Millicores:    1000,
					UID:           "0000-0f-00-0-0x56c0",
					MaxVFs:        16,
					Driver:        device.SysfsI915DriverName,
					CurrentDriver: device.SysfsI915DriverName,
					HealthStatus:  map[string]string{},
				},
			},
		},
		{
			name:      "single xe-vfio-pci device",
			setupFunc: createFakeSysfsWithSingleVFIOGpu,
			expected: map[string]*device.DeviceInfo{
				"0000-0f-00-0-0xe211": {
					Model:         "0xe211",
					ModelName:     "B60",
					FamilyName:    "Arc Pro B-Series",
					PCIAddress:    "0000:0f:00.0",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "gpu",
					VFIODevice:    "vfio0",
					IOMMUGroup:    "15",
					Millicores:    1000,
					UID:           "0000-0f-00-0-0xe211",
					MaxVFs:        16,
					Driver:        device.SysfsXeDriverName,
					CurrentDriver: device.SysfsXeVFIODriverName,
					HealthStatus:  map[string]string{},
				},
			},
		},
		{
			name:      "single device in survivability mode",
			setupFunc: createFakeSysfsWithSingleSurvivabilityGpu,
			expected: map[string]*device.DeviceInfo{
				"0000-0f-00-0-0xe211": {
					Model:         "0xe211",
					ModelName:     "B60",
					FamilyName:    "Arc Pro B-Series",
					PCIAddress:    "0000:0f:00.0",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "gpu",
					MEIName:       "mei0",
					I2CName:       "i2c-0",
					Millicores:    1000,
					UID:           "0000-0f-00-0-0xe211",
					Driver:        device.SysfsXeDriverName,
					CurrentDriver: device.SysfsXeDriverName,
					Survivability: true,
					HealthStatus:  map[string]string{device.HealthStatusSurvivability: device.HealthUnhealthy},
				},
			},
		},
		{
			name:        "single device in survivability mode with classic naming",
			setupFunc:   createFakeSysfsWithSingleSurvivabilityGpu,
			namingStyle: "classic",
			expected: map[string]*device.DeviceInfo{
				"0000-0f-00-0-0xe211": {
					Model:         "0xe211",
					ModelName:     "B60",
					FamilyName:    "Arc Pro B-Series",
					PCIAddress:    "0000:0f:00.0",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "gpu",
					MEIName:       "mei0",
					I2CName:       "i2c-0",
					Millicores:    1000,
					UID:           "0000-0f-00-0-0xe211",
					Driver:        device.SysfsXeDriverName,
					CurrentDriver: device.SysfsXeDriverName,
					Survivability: true,
					HealthStatus:  map[string]string{device.HealthStatusSurvivability: device.HealthUnhealthy},
				},
			},
		},
		{
			name:        "one xe PF and two xe-vfio-pci VF devices",
			namingStyle: "classic",
			setupFunc:   createFakeSysfsWithSinglePFTwoVFIOGpus,
			expected: map[string]*device.DeviceInfo{
				"card0": {
					Model:         "0xe211",
					ModelName:     "B60",
					FamilyName:    "Arc Pro B-Series",
					PCIAddress:    "0000:0f:00.0",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "gpu",
					CardName:      "card0",
					RenderDName:   "renderD128",
					MEIName:       "mei0",
					Millicores:    1000,
					UID:           "0000-0f-00-0-0xe211",
					MaxVFs:        7,
					Driver:        device.SysfsXeDriverName,
					CurrentDriver: device.SysfsXeDriverName,
					HealthStatus:  map[string]string{},
				},
				"vfio0": {
					Model:         "0xe211",
					ModelName:     "B60",
					FamilyName:    "Arc Pro B-Series",
					PCIAddress:    "0000:0f:00.1",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "vf",
					VFIndex:       1,
					VFIODevice:    "vfio0",
					IOMMUGroup:    "15",
					Millicores:    1000,
					UID:           "0000-0f-00-1-0xe211",
					Driver:        device.SysfsXeDriverName,
					CurrentDriver: device.SysfsXeVFIODriverName,
					HealthStatus:  map[string]string{},
					ParentUID:     "0000-0f-00-0-0xe211",
				},
				"vfio1": {
					Model:         "0xe211",
					ModelName:     "B60",
					FamilyName:    "Arc Pro B-Series",
					PCIAddress:    "0000:0f:00.2",
					PCIRoot:       "pci0000:00",
					MemoryMiB:     0,
					DeviceType:    "vf",
					VFIndex:       2,
					VFIODevice:    "vfio1",
					IOMMUGroup:    "16",
					Millicores:    1000,
					UID:           "0000-0f-00-2-0xe211",
					Driver:        device.SysfsXeDriverName,
					CurrentDriver: device.SysfsXeVFIODriverName,
					HealthStatus:  map[string]string{},
					ParentUID:     "0000-0f-00-0-0xe211",
				},
			},
		},
	}

	// Unset will be needed after test concludes, env var gets overwritten in test loop.
	defer os.Unsetenv(helpers.SysfsEnvVarName)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testDirs, err := testhelpers.NewTestDirs(device.DriverName)
			defer testhelpers.CleanupTest(t, tt.name, testDirs.TestRoot)
			if err != nil {
				t.Fatalf("could not create fake system dirs: %v", err)
			}
			os.Setenv(helpers.SysfsEnvVarName, testDirs.SysfsRoot)

			// Setup fake sysfs gpu contents
			if tt.setupFunc != nil {
				if err := tt.setupFunc(testDirs.SysfsRoot, testDirs.DevfsRoot); err != nil {
					t.Fatalf("could not set up test: %v", err)
				}
			}

			// Discover devices.
			devices := discovery.DiscoverDevices(testDirs.SysfsRoot, tt.namingStyle, false)

			// Validate results
			if len(devices) != len(tt.expected) {
				t.Errorf("expected %d devices, got %d", len(tt.expected), len(devices))
			}
			for name, expectedDevice := range tt.expected {
				actualDevice, exists := devices[name]
				if !exists {
					t.Errorf("expected device %v not found", name)
					continue
				}
				if !reflect.DeepEqual(actualDevice, expectedDevice) {
					expectedJSON, _ := json.MarshalIndent(expectedDevice, "", "\t")
					actualJSON, _ := json.MarshalIndent(actualDevice, "", "\t")
					t.Errorf("device %s mismatch:\nexpected: %s\nactual: %s", name, expectedJSON, actualJSON)
				}
			}
		})
	}
}

// TestDiscoverDevicesNUMANode checks that devices are discovered with the correct NUMA node.
// Devices with numa_node = -1 must have no NUMA node.
func TestDiscoverDevicesNUMANode(t *testing.T) {
	testcases := []struct {
		name string
		// Sets numa_node in the fake device. If nil, the file is not created.
		numaNode *int64
		expected *int64
	}{
		{
			name:     "device on a NUMA node",
			numaNode: ptr.To(int64(1)),
			expected: ptr.To(int64(1)),
		},
		{
			name:     "device with no NUMA affinity",
			numaNode: ptr.To(int64(-1)),
		},
		{
			name: "device without a numa_node file",
		},
	}

	defer os.Unsetenv(helpers.SysfsEnvVarName)
	for _, testcase := range testcases {
		t.Run(testcase.name, func(t *testing.T) {
			testDirs, err := testhelpers.NewTestDirs(device.DriverName)
			defer testhelpers.CleanupTest(t, testcase.name, testDirs.TestRoot)
			if err != nil {
				t.Fatalf("could not create fake system dirs: %v", err)
			}
			os.Setenv(helpers.SysfsEnvVarName, testDirs.SysfsRoot)

			deviceUID := "0000-0f-00-0-0x56c0"
			if err := fakesysfs.FakeSysFsGpuContents(testDirs.SysfsRoot, testDirs.DevfsRoot, device.DevicesInfo{
				deviceUID: {
					UID:           deviceUID,
					Model:         "0x56c0",
					PCIAddress:    "0000:0f:00.0",
					DeviceType:    device.GpuDeviceType,
					CardName:      "card0",
					RenderDName:   "renderD128",
					Driver:        device.SysfsI915DriverName,
					CurrentDriver: device.SysfsI915DriverName,
					NUMANode:      testcase.numaNode,
				},
			}, false); err != nil {
				t.Fatalf("could not set up fake sysfs gpu contents: %v", err)
			}

			discoveredDevice, found := discovery.DiscoverDevices(testDirs.SysfsRoot, device.DefaultNamingStyle, false)[deviceUID]
			if !found {
				t.Fatalf("device %v was not discovered", deviceUID)
			}

			if !reflect.DeepEqual(discoveredDevice.NUMANode, testcase.expected) {
				t.Errorf("expected NUMA node %v, got %v",
					ptr.Deref(testcase.expected, -1), ptr.Deref(discoveredDevice.NUMANode, -1))
			}
		})
	}
}

func TestGetPCIDeviceDriver(t *testing.T) {
	testDirs, err := testhelpers.NewTestDirs(device.DriverName)
	defer testhelpers.CleanupTest(t, "TestGetPCIDeviceDriver", testDirs.TestRoot)
	if err != nil {
		t.Fatalf("could not create fake system dirs: %v", err)
	}

	if err := fakesysfs.FakeSysFsGpuContents(testDirs.SysfsRoot, testDirs.DevfsRoot, device.DevicesInfo{
		"0000-00-02-0-0x56c0": {
			UID:           "0000-00-02-0-0x56c0",
			Model:         "0x56c0",
			DeviceType:    device.GpuDeviceType,
			CardName:      "card0",
			RenderDName:   "renderD128",
			MEIName:       "mei0",
			Driver:        device.SysfsXeDriverName,
			CurrentDriver: device.SysfsXeDriverName,
		},
		"0000-00-03-0-0x56c0": {
			UID:        "0000-00-03-0-0x56c0",
			Model:      "0x56c0",
			DeviceType: device.GpuDeviceType,
			Driver:     device.SysfsXeDriverName,
		},
	}, false); err != nil {
		t.Fatalf("could not create fake sysfs: %v", err)
	}

	tests := map[string]string{
		"0000:00:02.0": device.SysfsXeDriverName,
		"0000:00:03.0": "", // unbound
	}
	for pciAddress, expectedDriver := range tests {
		sysfsDevicePath := path.Join(testDirs.SysfsRoot, device.SysfsPCIDevicesPath, pciAddress)
		if driver := discovery.GetPCIDeviceDriver(sysfsDevicePath); driver != expectedDriver {
			t.Errorf("device %v: expected driver %q, got %q", pciAddress, expectedDriver, driver)
		}
	}
}

// createFakeVFIOTestGpu creates fake sysfs with GPU 0000:00:02.0 bound to the given driver. When bound
// to vfio-pci, the GPU has VFIO device vfio0 in IOMMU group 5. Additional vfio-dev entries and iommufd
// support can be faked on top.
func createFakeVFIOTestGpu(t *testing.T, testDirs testhelpers.TestDirsType, currentDriver string, iommufd bool, extraVFIODevDirs []string) {
	t.Helper()

	gpu := &device.DeviceInfo{
		UID:           "0000-00-02-0-0x56c0",
		PCIAddress:    "0000:00:02.0",
		Model:         "0x56c0",
		DeviceType:    device.GpuDeviceType,
		MEIName:       "mei0",
		Driver:        device.SysfsXeDriverName,
		CurrentDriver: currentDriver,
	}
	if currentDriver == device.SysfsVFIODriverName {
		gpu.VFIODevice = "vfio0"
		gpu.IOMMUGroup = "5"
	} else {
		gpu.CardName = "card0"
		gpu.RenderDName = "renderD128"
	}
	if err := fakesysfs.FakeSysFsGpuContents(testDirs.SysfsRoot, testDirs.DevfsRoot, device.DevicesInfo{gpu.UID: gpu}, false); err != nil {
		t.Fatalf("could not create fake sysfs: %v", err)
	}

	if iommufd {
		if err := os.MkdirAll(path.Join(testDirs.SysfsRoot, device.SysfsIOMMUpath), 0755); err != nil {
			t.Fatalf("setup error: could not create fake iommu class dir: %v", err)
		}
	}
	for _, dir := range extraVFIODevDirs {
		if err := os.MkdirAll(path.Join(testDirs.SysfsRoot, device.SysfsPCIDevicesPath, gpu.PCIAddress, "vfio-dev", dir), 0755); err != nil {
			t.Fatalf("setup error: could not create fake vfio-dev dir: %v", err)
		}
	}
}

func TestGetVFIODevice(t *testing.T) {
	const pciAddress = "0000:00:02.0"

	tests := []struct {
		name               string
		currentDriver      string
		iommufd            bool
		extraVFIODevDirs   []string
		expectedVFIODevice string
		expectedIOMMUGroup string
		expectedErr        string
	}{
		{
			name:               "legacy VFIO only, no iommufd support",
			currentDriver:      device.SysfsXeDriverName,
			expectedVFIODevice: "",
			expectedErr:        "",
		},
		{
			name:               "iommufd supported but device has no VFIO device",
			currentDriver:      device.SysfsXeDriverName,
			iommufd:            true,
			expectedVFIODevice: "",
			expectedErr:        "cannot read VFIO device folder",
		},
		{
			name:               "single iommufd VFIO device",
			currentDriver:      device.SysfsVFIODriverName,
			iommufd:            true,
			extraVFIODevDirs:   []string{"not-a-vfio-device"},
			expectedVFIODevice: "vfio0",
			expectedIOMMUGroup: "5",
		},
		{
			name:             "multiple VFIO devices",
			currentDriver:    device.SysfsVFIODriverName,
			iommufd:          true,
			extraVFIODevDirs: []string{"vfio1"},
			expectedErr:      "expected exactly one VFIO device",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testDirs, err := testhelpers.NewTestDirs(device.DriverName)
			defer testhelpers.CleanupTest(t, tt.name, testDirs.TestRoot)
			if err != nil {
				t.Fatalf("could not create fake system dirs: %v", err)
			}
			t.Setenv(helpers.SysfsEnvVarName, testDirs.SysfsRoot)

			createFakeVFIOTestGpu(t, testDirs, tt.currentDriver, tt.iommufd, tt.extraVFIODevDirs)

			vfioDevice, err := discovery.GetVFIODevice(pciAddress)
			if tt.expectedErr == "" {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tt.expectedErr) {
				t.Errorf("expected error containing %q, got: %v", tt.expectedErr, err)
			}
			if vfioDevice != tt.expectedVFIODevice {
				t.Errorf("expected VFIO device %q, got %q", tt.expectedVFIODevice, vfioDevice)
			}

			if tt.expectedIOMMUGroup == "" {
				return
			}
			iommuGroup, err := discovery.GetIOMMUGroup(pciAddress)
			if err != nil || iommuGroup != tt.expectedIOMMUGroup {
				t.Errorf("expected IOMMU group %q, got %q (err: %v)", tt.expectedIOMMUGroup, iommuGroup, err)
			}
		})
	}
}

func TestDiscoverPCIDeviceSRIOV(t *testing.T) {
	const pfAddress = "0000:0f:00.0"
	const vfAddress = "0000:0f:00.2"

	replaceFile := func(name, content string) func(pfDir string) error {
		return func(pfDir string) error {
			return os.WriteFile(path.Join(pfDir, name), []byte(content), 0600)
		}
	}

	tests := []struct {
		name       string
		pciAddress string
		modifyPF   func(pfDir string) error
		expectedVF bool
		expected   device.DeviceInfo
	}{
		{
			name:       "PF with SR-IOV and drivers autoprobe enabled",
			pciAddress: pfAddress,
			expected:   device.DeviceInfo{DeviceType: device.GpuDeviceType, MaxVFs: 7},
		},
		{
			name:       "PF with drivers autoprobe disabled cannot provision VFs",
			pciAddress: pfAddress,
			modifyPF:   replaceFile("sriov_drivers_autoprobe", "0"),
			expected:   device.DeviceInfo{DeviceType: device.GpuDeviceType},
		},
		{
			name:       "PF without drivers autoprobe file cannot provision VFs",
			pciAddress: pfAddress,
			modifyPF: func(pfDir string) error {
				return os.Remove(path.Join(pfDir, "sriov_drivers_autoprobe"))
			},
			expected: device.DeviceInfo{DeviceType: device.GpuDeviceType},
		},
		{
			name:       "PF with malformed totalvfs",
			pciAddress: pfAddress,
			modifyPF:   replaceFile("sriov_totalvfs", "many"),
			expected:   device.DeviceInfo{DeviceType: device.GpuDeviceType},
		},
		{
			name:       "VF index and parent are deduced from PF virtfn link",
			pciAddress: vfAddress,
			expected: device.DeviceInfo{
				DeviceType: device.VfDeviceType,
				VFIndex:    2,
				ParentUID:  "0000-0f-00-0-0xe211",
			},
		},
		{
			name:       "VF is not recognized when PF has no matching virtfn link",
			pciAddress: vfAddress,
			modifyPF: func(pfDir string) error {
				if err := os.Remove(path.Join(pfDir, "virtfn2")); err != nil {
					return err
				}
				if err := os.Symlink("../../unexpected/target", path.Join(pfDir, "virtfn3")); err != nil {
					return err
				}
				return os.WriteFile(path.Join(pfDir, "virtfn4"), []byte("not a link"), 0600)
			},
			expected: device.DeviceInfo{DeviceType: device.GpuDeviceType},
		},
		{
			name:       "VF is not recognized when matching virtfn index is malformed",
			pciAddress: vfAddress,
			modifyPF: func(pfDir string) error {
				return os.Rename(path.Join(pfDir, "virtfn2"), path.Join(pfDir, "virtfnX"))
			},
			expected: device.DeviceInfo{DeviceType: device.GpuDeviceType},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testDirs, err := testhelpers.NewTestDirs(device.DriverName)
			defer testhelpers.CleanupTest(t, tt.name, testDirs.TestRoot)
			if err != nil {
				t.Fatalf("could not create fake system dirs: %v", err)
			}
			t.Setenv(helpers.SysfsEnvVarName, testDirs.SysfsRoot)
			if err := createFakeSysfsWithSinglePFTwoVFIOGpus(testDirs.SysfsRoot, testDirs.DevfsRoot); err != nil {
				t.Fatalf("could not set up test: %v", err)
			}

			sysfsDevicesDir := path.Join(testDirs.SysfsRoot, device.SysfsPCIDevicesPath)
			if tt.modifyPF != nil {
				if err := tt.modifyPF(path.Join(sysfsDevicesDir, pfAddress)); err != nil {
					t.Fatalf("setup error: could not modify fake PF sysfs: %v", err)
				}
			}

			discovered, err := discovery.DiscoverPCIDevice(path.Join(sysfsDevicesDir, tt.pciAddress), testDirs.SysfsRoot)
			if err != nil {
				t.Fatalf("unexpected discovery error: %v", err)
			}
			if discovered.DeviceType != tt.expected.DeviceType ||
				discovered.MaxVFs != tt.expected.MaxVFs ||
				discovered.VFIndex != tt.expected.VFIndex ||
				discovered.ParentUID != tt.expected.ParentUID {
				t.Errorf("expected %+v, got %+v", tt.expected, discovered)
			}
		})
	}
}

func TestDiscoverPCIDeviceVFIOErrors(t *testing.T) {
	const pciAddress = "0000:00:02.0"

	removeFiles := func(names ...string) func(deviceDir string) error {
		return func(deviceDir string) error {
			for _, name := range names {
				if err := os.RemoveAll(path.Join(deviceDir, name)); err != nil {
					return err
				}
			}
			return nil
		}
	}

	tests := []struct {
		name          string
		currentDriver string
		iommufd       bool
		modify        func(deviceDir string) error
		// Messages with sysfs paths and OS errors are checked up to the path.
		expectedErr string
	}{
		{
			name:          "VFIO-bound device with unknown device ID",
			currentDriver: device.SysfsVFIODriverName,
			modify: func(deviceDir string) error {
				return os.WriteFile(path.Join(deviceDir, "device"), []byte("0xffff"), 0600)
			},
			expectedErr: "ignoring device 0000:00:02.0 (vendorId: 0x8086, deviceId: 0xffff): unknown default driver",
		},
		{
			name:          "VFIO-bound device without IOMMU group",
			currentDriver: device.SysfsVFIODriverName,
			modify:        removeFiles("iommu_group"),
			expectedErr:   "failed to get IOMMU group for device 0000:00:02.0: failed to read IOMMU group link for device 0000:00:02.0: ",
		},
		{
			name:          "VFIO-bound device without VFIO device on iommufd host",
			currentDriver: device.SysfsVFIODriverName,
			iommufd:       true,
			modify:        removeFiles("vfio-dev"),
			expectedErr:   "failed to get IOMMU VFIO device for PCI address 0000:00:02.0: cannot read VFIO device folder ",
		},
		{
			name:          "Device without vendor file",
			currentDriver: device.SysfsVFIODriverName,
			iommufd:       true,
			modify:        removeFiles("vendor"),
			expectedErr:   "not an Intel GPU",
		},
		{
			name:          "Device without class file",
			currentDriver: device.SysfsVFIODriverName,
			iommufd:       true,
			modify:        removeFiles("class"),
			expectedErr:   "not an Intel GPU",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testDirs, err := testhelpers.NewTestDirs(device.DriverName)
			defer testhelpers.CleanupTest(t, tt.name, testDirs.TestRoot)
			if err != nil {
				t.Fatalf("could not create fake system dirs: %v", err)
			}
			t.Setenv(helpers.SysfsEnvVarName, testDirs.SysfsRoot)

			createFakeVFIOTestGpu(t, testDirs, tt.currentDriver, tt.iommufd, nil)
			deviceDir := path.Join(testDirs.SysfsRoot, device.SysfsPCIDevicesPath, pciAddress)
			if err := tt.modify(deviceDir); err != nil {
				t.Fatalf("setup error: could not modify fake device: %v", err)
			}

			deviceInfo, err := discovery.DiscoverPCIDevice(deviceDir, testDirs.SysfsRoot)
			if err == nil || !strings.Contains(err.Error(), tt.expectedErr) {
				t.Errorf("expected error containing %q, got: %v", tt.expectedErr, err)
			}
			if deviceInfo != nil {
				t.Errorf("expected no device info, got: %+v", deviceInfo)
			}
		})
	}
}
