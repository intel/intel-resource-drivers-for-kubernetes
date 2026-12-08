//
// Copyright (C) 2025-2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package cdihelpers

import (
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	cdiapi "tags.cncf.io/container-device-interface/pkg/cdi"
	specs "tags.cncf.io/container-device-interface/specs-go"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/fakesysfs"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/helpers"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/plugintesthelpers"
)

//nolint:cyclop // test code
func TestAddDetectedDevicesToCDIRegistry(t *testing.T) {

	tests := []struct {
		name             string
		existingSpecs    []*cdiapi.Spec
		detectedDevices  device.DevicesInfo
		skipVFIOLegacy   bool
		expectedError    bool
		expectedGPUNames []string
		expectedMEINames []string
		expectedI2CNames []string
	}{
		{
			name:             "No existing specs, no detected devices",
			existingSpecs:    nil,
			detectedDevices:  device.DevicesInfo{},
			expectedError:    false,
			expectedGPUNames: nil,
			expectedMEINames: nil,
			expectedI2CNames: nil,
		},
		{
			name:          "No existing specs, only unbound devices are detected",
			existingSpecs: nil,
			detectedDevices: device.DevicesInfo{
				"0000-0f-00-0-0x56c0": {
					Model:       "0x56c0",
					ModelName:   "Flex 170",
					FamilyName:  "Data Center Flex",
					PCIAddress:  "0000:0f:00.0",
					MemoryMiB:   8192,
					DeviceType:  "gpu",
					RenderDName: "renderD128",
					Millicores:  1000,
					UID:         "0000-0f-00-0-0x56c0",
					MaxVFs:      16,
				},
			},
			expectedError: false,
		},
		{
			name:          "No existing specs, VFIO devices with and without iommufd",
			existingSpecs: nil,
			detectedDevices: device.DevicesInfo{
				"0000-0f-00-0-0xe211": {
					Model:         "0xe211",
					PCIAddress:    "0000:0f:00.0",
					DeviceType:    "gpu",
					VFIODevice:    "vfio0",
					IOMMUGroup:    "15",
					UID:           "0000-0f-00-0-0xe211",
					Driver:        "xe",
					CurrentDriver: "xe-vfio-pci",
				},
				"0000-10-00-0-0xe211": {
					Model:         "0xe211",
					PCIAddress:    "0000:10:00.0",
					DeviceType:    "gpu",
					IOMMUGroup:    "16",
					UID:           "0000-10-00-0-0xe211",
					Driver:        "xe",
					CurrentDriver: "xe-vfio-pci",
				},
			},
			expectedError:    false,
			expectedGPUNames: []string{"0000-0f-00-0-0xe211", "0000-10-00-0-0xe211"},
		},
		{
			// A device without iommufd has only legacy VFIO device nodes, skipping them leaves the
			// device without device nodes, so it is not added to the CDI spec.
			name:          "No existing specs, VFIO devices with and without iommufd, legacy VFIO skipped",
			existingSpecs: nil,
			detectedDevices: device.DevicesInfo{
				"0000-0f-00-0-0xe211": {
					Model:         "0xe211",
					PCIAddress:    "0000:0f:00.0",
					DeviceType:    "gpu",
					VFIODevice:    "vfio0",
					IOMMUGroup:    "15",
					UID:           "0000-0f-00-0-0xe211",
					Driver:        "xe",
					CurrentDriver: "xe-vfio-pci",
				},
				"0000-10-00-0-0xe211": {
					Model:         "0xe211",
					PCIAddress:    "0000:10:00.0",
					DeviceType:    "gpu",
					IOMMUGroup:    "16",
					UID:           "0000-10-00-0-0xe211",
					Driver:        "xe",
					CurrentDriver: "xe-vfio-pci",
				},
			},
			skipVFIOLegacy:   true,
			expectedError:    false,
			expectedGPUNames: []string{"0000-0f-00-0-0xe211"},
		},
		{
			name:          "No existing specs, add two new devices",
			existingSpecs: nil,
			detectedDevices: device.DevicesInfo{
				"0000-0f-00-0-0xe211": {
					Model:         "0xe211",
					ModelName:     "B60",
					FamilyName:    "Arc Pro B-Series",
					PCIAddress:    "0000:0f:00.0",
					MemoryMiB:     8192,
					DeviceType:    "gpu",
					CardName:      "card0",
					MEIName:       "mei0",
					I2CName:       "i2c-0",
					NUMANode:      &[]int64{0}[0],
					RenderDName:   "renderD128",
					Millicores:    1000,
					UID:           "0000-0f-00-0-0xe211",
					MaxVFs:        16,
					Driver:        "xe",
					CurrentDriver: "xe",
				},
				"0000-03-00-0-0x56c0": {
					Model:         "0x56c0",
					ModelName:     "Flex 170",
					FamilyName:    "Data Center Flex",
					PCIAddress:    "0000:03:00.0",
					MemoryMiB:     8192,
					DeviceType:    "gpu",
					CardName:      "card1",
					RenderDName:   "renderD129",
					Millicores:    1000,
					UID:           "0000-03-00-0-0x56c0",
					MaxVFs:        0,
					Driver:        "i915",
					CurrentDriver: "i915",
				},
			},
			expectedError:    false,
			expectedGPUNames: []string{"0000-0f-00-0-0xe211", "0000-03-00-0-0x56c0"},
			expectedMEINames: []string{"0000-0f-00-0-0xe211"},
			expectedI2CNames: []string{"0000-0f-00-0-0xe211"},
		},
		{
			name: "Existing MEI spec is replaced",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDIMEIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "mei9",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/mei9", HostPath: "/dev/mei9", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices: device.DevicesInfo{
				"0000-0f-00-0-0x56c0": {UID: "0000-0f-00-0-0x56c0", CardName: "card0", RenderDName: "renderD128", MEIName: "mei0", CurrentDriver: "i915"},
			},
			expectedError:    false,
			expectedGPUNames: []string{"0000-0f-00-0-0x56c0"},
			expectedMEINames: []string{"0000-0f-00-0-0x56c0"},
		},
		{
			name: "Existing I2C spec is replaced",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDII2CKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "i2c-1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/i2c-1", HostPath: "/dev/i2c-1", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices: device.DevicesInfo{
				"0000-0f-00-0-0xe211": {UID: "0000-0f-00-0-0xe211", CardName: "card0", RenderDName: "renderD128", MEIName: "mei0", I2CName: "i2c-0", CurrentDriver: "xe"},
			},
			expectedError:    false,
			expectedGPUNames: []string{"0000-0f-00-0-0xe211"},
			expectedMEINames: []string{"0000-0f-00-0-0xe211"},
			expectedI2CNames: []string{"0000-0f-00-0-0xe211"},
		},
		{
			name: "Existing specs, detected devices replace old ones",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu2",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card1", HostPath: "/dev/dri/card1", Type: "c"},
										{Path: "/dev/dri/renderD129", HostPath: "/dev/dri/renderD129", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices: device.DevicesInfo{
				"0000-0f-00-0-0x56c0": {UID: "0000-0f-00-0-0x56c0", CardName: "card0", RenderDName: "renderD128", CurrentDriver: "i915"},
			},
			expectedError:    false,
			expectedGPUNames: []string{"0000-0f-00-0-0x56c0"},
			expectedMEINames: nil,
		},
		{
			name: "Existing specs, update device indices",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card1", HostPath: "/dev/dri/card1", Type: "c"},
										{Path: "/dev/dri/renderD129", HostPath: "/dev/dri/renderD129", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices: device.DevicesInfo{
				"gpu1": {UID: "gpu1", CardName: "card0", RenderDName: "renderD128", CurrentDriver: "i915"},
			},
			expectedError:    false,
			expectedGPUNames: []string{"gpu1"},
			expectedMEINames: nil,
		},
		{
			name: "Existing specs, remove absent devices",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
										{Path: "/dev/dri/renderD128", HostPath: "/dev/dri/renderD128", Type: "c"},
									},
								},
							},
							{
								Name: "gpu2",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card1", HostPath: "/dev/dri/card1", Type: "c"},
										{Path: "/dev/dri/renderD129", HostPath: "/dev/dri/renderD129", Type: "c"},
									},
								},
							},
						},
					},
				},
				{
					Spec: &specs.Spec{
						Kind:    device.CDIMEIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/mei0", HostPath: "/dev/mei0", Type: "c"},
									},
								},
							},
							{
								Name: "gpu2",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/mei1", HostPath: "/dev/mei1", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices: device.DevicesInfo{
				"gpu1": {UID: "gpu1", CardName: "card0", RenderDName: "renderD128", MEIName: "mei0", CurrentDriver: "i915"},
			},
			expectedError:    false,
			expectedGPUNames: []string{"gpu1"},
			expectedMEINames: []string{"gpu1"},
		},
		{
			name: "Existing specs, one device got unbound from DRM driver",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
										{Path: "/dev/dri/renderD128", HostPath: "/dev/dri/renderD128", Type: "c"},
									},
								},
							},
							{
								Name: "gpu2",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card1", HostPath: "/dev/dri/card1", Type: "c"},
										{Path: "/dev/dri/renderD129", HostPath: "/dev/dri/renderD129", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices: device.DevicesInfo{
				"gpu1": {UID: "gpu1", CardName: "card0", RenderDName: "renderD128", CurrentDriver: "i915"},
				"gpu2": {UID: "gpu2", CardName: "card1", RenderDName: "renderD129", CurrentDriver: ""},
			},
			expectedError:    false,
			expectedGPUNames: []string{"gpu1"},
			expectedMEINames: nil,
		},
		{
			name: "Existing specs, all devices removed",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
										{Path: "/dev/dri/renderD128", HostPath: "/dev/dri/renderD128", Type: "c"},
									},
								},
							},
							{
								Name: "gpu2",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card1", HostPath: "/dev/dri/card1", Type: "c"},
										{Path: "/dev/dri/renderD129", HostPath: "/dev/dri/renderD129", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices:  device.DevicesInfo{},
			expectedError:    false,
			expectedGPUNames: nil,
			expectedMEINames: nil,
		},
		{
			name: "Existing specs, replace with new device",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
										{Path: "/dev/dri/renderD128", HostPath: "/dev/dri/renderD128", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices: device.DevicesInfo{
				"gpu2": {UID: "gpu2", CardName: "card1", RenderDName: "renderD129", CurrentDriver: "i915"},
			},
			expectedError:    false,
			expectedGPUNames: []string{"gpu2"},
			expectedMEINames: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testDirs, err := plugintesthelpers.NewTestDirs(device.DriverName)
			defer plugintesthelpers.CleanupTest(t, tt.name, testDirs.TestRoot)
			if err != nil {
				t.Fatalf("could not create fake system dirs: %v", err)
			}

			cdiCache, err := cdiapi.NewCache(cdiapi.WithSpecDirs(testDirs.CdiRoot))
			if err != nil {
				t.Fatalf("failed to create CDI cache: %v", err)
			}

			for _, spec := range tt.existingSpecs {
				if err := cdiCache.WriteSpec(spec.Spec, device.CDIVendor); err != nil {
					t.Fatalf("failed to write spec, %v", err)
				}
			}
			plugintesthelpers.CDICacheDelay()

			t.Logf("existing specs: %v", cdiCache.GetVendorSpecs(device.CDIVendor))

			if err := AddDetectedDevicesToCDIRegistry(cdiCache, tt.detectedDevices, tt.skipVFIOLegacy); (err != nil) != tt.expectedError {
				t.Errorf("AddDetectedDevicesToCDIRegistry() error = %v, expectedError %v", err, tt.expectedError)
			}

			plugintesthelpers.CDICacheDelay()

			/* GPU validation */
			actualGPUNames := []string{}
			for _, gpuSpec := range getGPUSpecs(cdiCache) {
				for _, gpuDevice := range gpuSpec.Devices {
					actualGPUNames = append(actualGPUNames, gpuDevice.Name)
				}
			}
			sort.Strings(actualGPUNames)

			expectedGPUNames := tt.expectedGPUNames
			sort.Strings(expectedGPUNames)

			if len(actualGPUNames) != len(expectedGPUNames) {
				t.Fatalf("expected GPU CDI devices %v, got %v", expectedGPUNames, actualGPUNames)
			}
			for i := range actualGPUNames {
				if actualGPUNames[i] != expectedGPUNames[i] {
					t.Fatalf("expected GPU CDI devices %v, got %v", expectedGPUNames, actualGPUNames)
				}
			}

			/* MEI validation */
			actualMEINames := []string{}
			for _, meiSpec := range getMEISpecs(cdiCache) {
				for _, meiDevice := range meiSpec.Devices {
					actualMEINames = append(actualMEINames, meiDevice.Name)
				}
			}
			sort.Strings(actualMEINames)

			expectedMEINames := tt.expectedMEINames
			sort.Strings(expectedMEINames)

			if len(actualMEINames) != len(expectedMEINames) {
				t.Fatalf("expected MEI CDI devices %v, got %v", expectedMEINames, actualMEINames)
			}
			for i := range actualMEINames {
				if actualMEINames[i] != expectedMEINames[i] {
					t.Fatalf("expected MEI CDI devices %v, got %v", expectedMEINames, actualMEINames)
				}
			}

			/* I2C validation */
			actualI2CNames := []string{}
			for _, i2cSpec := range getI2CSpecs(cdiCache) {
				for _, i2cDevice := range i2cSpec.Devices {
					actualI2CNames = append(actualI2CNames, i2cDevice.Name)
				}
			}
			sort.Strings(actualI2CNames)

			expectedI2CNames := tt.expectedI2CNames
			sort.Strings(expectedI2CNames)

			if len(actualI2CNames) != len(expectedI2CNames) {
				t.Fatalf("expected I2C CDI devices %v, got %v", expectedI2CNames, actualI2CNames)
			}
			for i := range actualI2CNames {
				if actualI2CNames[i] != expectedI2CNames[i] {
					t.Fatalf("expected I2C CDI devices %v, got %v", expectedI2CNames, actualI2CNames)
				}
			}
		})
	}
}

func TestUpdateGPUDevices(t *testing.T) {

	tests := []struct {
		name            string
		existingSpecs   []*cdiapi.Spec
		detectedDevices []*device.DeviceInfo
		skipVFIOLegacy  bool
		// fakeDevfs creates fake devfs for detected devices, expected host paths are then prefixed with fakeDevfsRoot.
		fakeDevfs          bool
		expectedError      bool
		expectedGPUDevices []specs.Device
		expectedMEIDevices []specs.Device
	}{
		{
			name: "No existing specs, update a device with by-path links",
			detectedDevices: []*device.DeviceInfo{
				{UID: "0000-03-00-0-0x56c0", PCIAddress: "0000:03:00.0", CardName: "card0", RenderDName: "renderD128", MEIName: "mei0", DeviceType: device.GpuDeviceType, Driver: "xe", CurrentDriver: "xe"},
			},
			fakeDevfs:     true,
			expectedError: false,
			expectedGPUDevices: []specs.Device{
				{
					Name: "0000-03-00-0-0x56c0",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/dri/card0", HostPath: fakeDevfsRoot + "/dri/card0", Type: "c"},
							{Path: "/dev/dri/renderD128", HostPath: fakeDevfsRoot + "/dri/renderD128", Type: "c"},
						},
						Mounts: []*specs.Mount{
							{HostPath: fakeDevfsRoot + "/dri/by-path/pci-0000:03:00.0-card", ContainerPath: "/dev/dri/by-path/pci-0000:03:00.0-card", Type: "none", Options: []string{"bind", "rw"}},
							{HostPath: fakeDevfsRoot + "/dri/by-path/pci-0000:03:00.0-render", ContainerPath: "/dev/dri/by-path/pci-0000:03:00.0-render", Type: "none", Options: []string{"bind", "rw"}},
						},
					},
				},
			},
			expectedMEIDevices: []specs.Device{
				{
					Name: "0000-03-00-0-0x56c0",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/mei0", HostPath: fakeDevfsRoot + "/mei0", Type: "c"},
						},
					},
				},
			},
		},
		{
			name: "No existing specs, update a device without render node, only card by-path link is mounted",
			detectedDevices: []*device.DeviceInfo{
				{UID: "0000-03-00-0-0x56c0", PCIAddress: "0000:03:00.0", CardName: "card0", DeviceType: device.GpuDeviceType, Driver: "xe", CurrentDriver: "xe"},
			},
			fakeDevfs:     true,
			expectedError: false,
			expectedGPUDevices: []specs.Device{
				{
					Name: "0000-03-00-0-0x56c0",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/dri/card0", HostPath: fakeDevfsRoot + "/dri/card0", Type: "c"},
						},
						Mounts: []*specs.Mount{
							{HostPath: fakeDevfsRoot + "/dri/by-path/pci-0000:03:00.0-card", ContainerPath: "/dev/dri/by-path/pci-0000:03:00.0-card", Type: "none", Options: []string{"bind", "rw"}},
						},
					},
				},
			},
			expectedMEIDevices: []specs.Device{},
		},
		{
			name:          "No existing specs, update a VFIO device with legacy VFIO skipped",
			existingSpecs: []*cdiapi.Spec{},
			detectedDevices: []*device.DeviceInfo{
				{UID: "gpu1", VFIODevice: "vfio0", IOMMUGroup: "15", Driver: "xe", CurrentDriver: "xe-vfio-pci", PCIAddress: "addr0"},
			},
			skipVFIOLegacy: true,
			expectedError:  false,
			expectedGPUDevices: []specs.Device{
				{
					Name: "gpu1",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/vfio/devices/vfio0", HostPath: "/dev/vfio/devices/vfio0", Type: "c"},
							{Path: "/dev/iommu", HostPath: "/dev/iommu", Type: "c"},
						},
						Env: []string{
							"PCIDEVICE_gpu1=addr0",
						},
					},
				},
			},
			expectedMEIDevices: []specs.Device{},
		},
		{
			name:          "No existing specs, update a VFIO device without iommufd",
			existingSpecs: []*cdiapi.Spec{},
			detectedDevices: []*device.DeviceInfo{
				{UID: "gpu1", IOMMUGroup: "15", Driver: "xe", CurrentDriver: "xe-vfio-pci", PCIAddress: "addr0"},
			},
			expectedError: false,
			expectedGPUDevices: []specs.Device{
				{
					Name: "gpu1",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/vfio/15", HostPath: "/dev/vfio/15", Type: "c"},
							{Path: "/dev/vfio/vfio", HostPath: "/dev/vfio/vfio", Type: "c"},
						},
						Env: []string{
							"PCIDEVICE_gpu1=addr0",
						},
					},
				},
			},
			expectedMEIDevices: []specs.Device{},
		},
		{
			// Without iommufd, only legacy VFIO device nodes are available. Skipping them leaves the
			// device without device nodes, so it is not added to the CDI spec.
			name:          "No existing specs, update a VFIO device without iommufd, legacy VFIO skipped",
			existingSpecs: []*cdiapi.Spec{},
			detectedDevices: []*device.DeviceInfo{
				{UID: "gpu1", IOMMUGroup: "15", Driver: "xe", CurrentDriver: "xe-vfio-pci", PCIAddress: "addr0"},
			},
			skipVFIOLegacy:     true,
			expectedError:      false,
			expectedGPUDevices: []specs.Device{},
			expectedMEIDevices: []specs.Device{},
		},
		{
			name:          "No existing specs, update a device",
			existingSpecs: []*cdiapi.Spec{},
			detectedDevices: []*device.DeviceInfo{
				{UID: "gpu1", CardName: "card0", RenderDName: "renderD128", MEIName: "mei0", Driver: "xe", CurrentDriver: "xe"},
			},
			expectedError: false,
			expectedGPUDevices: []specs.Device{
				{
					Name: "gpu1",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
							{Path: "/dev/dri/renderD128", HostPath: "/dev/dri/renderD128", Type: "c"},
						},
					},
				},
			},
			expectedMEIDevices: []specs.Device{
				{
					Name: "gpu1",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/mei0", HostPath: "/dev/mei0", Type: "c"},
						},
					},
				},
			},
		},
		{
			name: "Existing specs, update a device",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDIKind,
						Version: "0.6.0",

						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
										{Path: "/dev/dri/renderD128", HostPath: "/dev/dri/renderD128", Type: "c"},
									},
								},
							},
							{
								Name: "gpu2",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card1", HostPath: "/dev/dri/card1", Type: "c"},
										{Path: "/dev/dri/renderD129", HostPath: "/dev/dri/renderD129", Type: "c"},
									},
								},
							},
						},
					},
				},
				{
					Spec: &specs.Spec{
						Kind:    device.CDIMEIKind,
						Version: "0.6.0",

						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/mei0", HostPath: "/dev/mei0", Type: "c"},
									},
								},
							},
							{
								Name: "gpu2",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/mei1", HostPath: "/dev/mei1", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices: []*device.DeviceInfo{
				{UID: "gpu2", VFIODevice: "vfio0", IOMMUGroup: "15", Driver: "xe", CurrentDriver: "xe-vfio-pci", PCIAddress: "addr0"},
			},
			expectedError: false,
			expectedGPUDevices: []specs.Device{
				{
					Name: "gpu1",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
							{Path: "/dev/dri/renderD128", HostPath: "/dev/dri/renderD128", Type: "c"},
						},
					},
				},
				{
					Name: "gpu2",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/vfio/devices/vfio0", HostPath: "/dev/vfio/devices/vfio0", Type: "c"},
							{Path: "/dev/iommu", HostPath: "/dev/iommu", Type: "c"},
							{Path: "/dev/vfio/15", HostPath: "/dev/vfio/15", Type: "c"},
							{Path: "/dev/vfio/vfio", HostPath: "/dev/vfio/vfio", Type: "c"},
						},
						Env: []string{
							"PCIDEVICE_gpu2=addr0",
						},
					},
				},
			},
			expectedMEIDevices: []specs.Device{
				{
					Name: "gpu1",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/mei0", HostPath: "/dev/mei0", Type: "c"},
						},
					},
				},
			},
		},
		{
			// Single-GPU host: rebinding the only GPU to a VFIO driver drops its
			// MEI device, so removing the old entry empties the MEI spec. CDI rejects
			// a spec with no devices, so the spec has to be deleted rather than
			// written back empty.
			name: "Existing spec, updating the only device empties the spec",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
										{Path: "/dev/dri/renderD128", HostPath: "/dev/dri/renderD128", Type: "c"},
									},
								},
							},
						},
					},
				},
				{
					Spec: &specs.Spec{
						Kind:    device.CDIMEIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/mei0", HostPath: "/dev/mei0", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices: []*device.DeviceInfo{
				{UID: "gpu1", VFIODevice: "vfio0", IOMMUGroup: "15", Driver: "xe", CurrentDriver: "xe-vfio-pci", PCIAddress: "addr1"},
			},
			expectedError: false,
			expectedGPUDevices: []specs.Device{
				{
					Name: "gpu1",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/vfio/devices/vfio0", HostPath: "/dev/vfio/devices/vfio0", Type: "c"},
							{Path: "/dev/iommu", HostPath: "/dev/iommu", Type: "c"},
							{Path: "/dev/vfio/15", HostPath: "/dev/vfio/15", Type: "c"},
							{Path: "/dev/vfio/vfio", HostPath: "/dev/vfio/vfio", Type: "c"},
						},
						Env: []string{
							"PCIDEVICE_gpu1=addr1",
						},
					},
				},
			},
			expectedMEIDevices: []specs.Device{},
		},
		{
			// Device unbound from its driver has no device nodes, its CDI devices are only removed.
			name: "Existing specs, unbound device is removed",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
									},
								},
							},
							{
								Name: "gpu2",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card1", HostPath: "/dev/dri/card1", Type: "c"},
									},
								},
							},
						},
					},
				},
				{
					Spec: &specs.Spec{
						Kind:    device.CDIMEIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu2",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/mei1", HostPath: "/dev/mei1", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices: []*device.DeviceInfo{
				{UID: "gpu2", CardName: "card1", MEIName: "mei1", Driver: "xe", CurrentDriver: ""},
			},
			expectedError: false,
			expectedGPUDevices: []specs.Device{
				{
					Name: "gpu1",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
						},
					},
				},
			},
			expectedMEIDevices: []specs.Device{},
		},
		{
			name: "Device in survivability mode is removed from the GPU spec, MEI is unchanged",
			existingSpecs: []*cdiapi.Spec{
				{
					Spec: &specs.Spec{
						Kind:    device.CDIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
										{Path: "/dev/dri/renderD128", HostPath: "/dev/dri/renderD128", Type: "c"},
									},
								},
							},
							{
								Name: "gpu2",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/dri/card1", HostPath: "/dev/dri/card1", Type: "c"},
									},
								},
							},
						},
					},
				},
				{
					Spec: &specs.Spec{
						Kind:    device.CDIMEIKind,
						Version: "0.6.0",
						Devices: []specs.Device{
							{
								Name: "gpu1",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/mei0", HostPath: "/dev/mei0", Type: "c"},
									},
								},
							},
							{
								Name: "gpu2",
								ContainerEdits: specs.ContainerEdits{
									DeviceNodes: []*specs.DeviceNode{
										{Path: "/dev/mei1", HostPath: "/dev/mei1", Type: "c"},
									},
								},
							},
						},
					},
				},
			},
			detectedDevices: []*device.DeviceInfo{
				{UID: "gpu2", MEIName: "mei1", Driver: "xe", CurrentDriver: "xe", Survivability: true},
			},
			expectedError: false,
			expectedGPUDevices: []specs.Device{
				{
					Name: "gpu1",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"},
							{Path: "/dev/dri/renderD128", HostPath: "/dev/dri/renderD128", Type: "c"},
						},
					},
				},
			},
			expectedMEIDevices: []specs.Device{
				{
					Name: "gpu1",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/mei0", HostPath: "/dev/mei0", Type: "c"},
						},
					},
				},
				{
					Name: "gpu2",
					ContainerEdits: specs.ContainerEdits{
						DeviceNodes: []*specs.DeviceNode{
							{Path: "/dev/mei1", HostPath: "/dev/mei1", Type: "c"},
						},
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testDirs, err := plugintesthelpers.NewTestDirs(device.DriverName)
			defer plugintesthelpers.CleanupTest(t, tt.name, testDirs.TestRoot)
			if err != nil {
				t.Fatalf("could not create fake system dirs: %v", err)
			}

			cdiCache, err := cdiapi.NewCache(cdiapi.WithSpecDirs(testDirs.CdiRoot))
			if err != nil {
				t.Fatalf("failed to create CDI cache: %v", err)
			}

			if tt.fakeDevfs {
				devices := device.DevicesInfo{}
				for _, detectedDevice := range tt.detectedDevices {
					devices[detectedDevice.UID] = detectedDevice
				}
				if err := fakesysfs.FakeSysFsGpuContents(testDirs.SysfsRoot, testDirs.DevfsRoot, devices, false); err != nil {
					t.Fatalf("could not create fake sysfs: %v", err)
				}
				t.Setenv(helpers.DevfsEnvVarName, testDirs.DevfsRoot)
				withDevfsRoot(tt.expectedGPUDevices, testDirs.DevfsRoot)
				withDevfsRoot(tt.expectedMEIDevices, testDirs.DevfsRoot)
			}

			for _, existingSpec := range tt.existingSpecs {
				if err := writeSpecSpec(cdiCache, existingSpec.Spec, ""); err != nil {
					t.Fatalf("failed to write spec, %v", err)
				}
			}
			plugintesthelpers.CDICacheDelay()

			if err := UpdateGPUDevices(cdiCache, tt.detectedDevices, tt.skipVFIOLegacy); (err != nil) != tt.expectedError {
				t.Errorf("UpdateGPUDevices() error = %v, expectedError %v", err, tt.expectedError)
			}

			plugintesthelpers.CDICacheDelay()

			// Validate CDI GPU.
			actualCDIDevices := []specs.Device{}
			for _, gpuSpec := range getGPUSpecs(cdiCache) {
				actualCDIDevices = append(actualCDIDevices, gpuSpec.Devices...)
			}
			// By-path mounts are added in random order.
			for _, cdiDevice := range actualCDIDevices {
				sort.Slice(cdiDevice.ContainerEdits.Mounts, func(i, j int) bool {
					return cdiDevice.ContainerEdits.Mounts[i].ContainerPath < cdiDevice.ContainerEdits.Mounts[j].ContainerPath
				})
			}

			if !reflect.DeepEqual(actualCDIDevices, tt.expectedGPUDevices) {
				actualJSON, _ := json.MarshalIndent(actualCDIDevices, "", "\t")
				expectedJSON, _ := json.MarshalIndent(tt.expectedGPUDevices, "", "\t")
				t.Errorf("expected GPU CDI devices %v, got %v", string(expectedJSON), string(actualJSON))
			}

			// Validate CDI MEI.
			actualCDIMEIDevices := []specs.Device{}
			for _, meiSpec := range getMEISpecs(cdiCache) {
				actualCDIMEIDevices = append(actualCDIMEIDevices, meiSpec.Devices...)
			}

			if !reflect.DeepEqual(actualCDIMEIDevices, tt.expectedMEIDevices) {
				actualMEIJSON, _ := json.MarshalIndent(actualCDIMEIDevices, "", "\t")
				expectedMEIJSON, _ := json.MarshalIndent(tt.expectedMEIDevices, "", "\t")
				t.Errorf("expected MEI CDI devices %v, got %v", string(expectedMEIJSON), string(actualMEIJSON))
			}
		})
	}
}

// fakeDevfsRoot is replaced with the test devfs root in expected CDI devices.
const fakeDevfsRoot = "FAKE_DEVFS_ROOT"

// withDevfsRoot replaces fakeDevfsRoot prefix in expected host paths with the test devfs root.
func withDevfsRoot(devices []specs.Device, devfsRoot string) {
	for _, d := range devices {
		for _, node := range d.ContainerEdits.DeviceNodes {
			node.HostPath = strings.Replace(node.HostPath, fakeDevfsRoot, devfsRoot, 1)
		}
		for _, mount := range d.ContainerEdits.Mounts {
			mount.HostPath = strings.Replace(mount.HostPath, fakeDevfsRoot, devfsRoot, 1)
		}
	}
}

func TestCDIRegistryWriteFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("read-only CDI root does not prevent writes by root")
	}

	gpu1 := &device.DeviceInfo{UID: "gpu1", CardName: "card0", MEIName: "mei0", Driver: "xe", CurrentDriver: "xe"}
	oldGPU1 := specs.Device{
		Name: "gpu1",
		ContainerEdits: specs.ContainerEdits{
			DeviceNodes: []*specs.DeviceNode{{Path: "/dev/dri/card0", HostPath: "/dev/dri/card0", Type: "c"}},
		},
	}

	tests := []struct {
		name         string
		existingSpec bool
		update       func(cdiCache *cdiapi.Cache) error
		// Error messages end with spec details and OS error, only the beginning is checked.
		expectedErr string
		// expectedGPUDevices are the GPU devices in CDI specs on disk after the failure.
		expectedGPUDevices []specs.Device
	}{
		{
			name: "detected devices cannot be written",
			update: func(cdiCache *cdiapi.Cache) error {
				return AddDetectedDevicesToCDIRegistry(cdiCache, device.DevicesInfo{"gpu1": gpu1}, false)
			},
			expectedErr:        "failed adding devices to new GPU CDI spec: failed to write CDI spec intel.com-gpu: ",
			expectedGPUDevices: []specs.Device{},
		},
		{
			name:         "old spec cannot be replaced with detected devices",
			existingSpec: true,
			update: func(cdiCache *cdiapi.Cache) error {
				return AddDetectedDevicesToCDIRegistry(cdiCache, device.DevicesInfo{"gpu1": gpu1}, false)
			},
			expectedErr:        "failed to remove old GPU CDI spec ",
			expectedGPUDevices: []specs.Device{oldGPU1},
		},
		{
			name: "updated device cannot be added",
			update: func(cdiCache *cdiapi.Cache) error {
				return UpdateGPUDevices(cdiCache, []*device.DeviceInfo{gpu1}, false)
			},
			expectedErr:        "failed to add updated GPU device to CDI spec: failed adding devices to new GPU CDI spec: failed to write CDI spec intel.com-gpu: ",
			expectedGPUDevices: []specs.Device{},
		},
		{
			name:         "updated device cannot be removed from old spec",
			existingSpec: true,
			update: func(cdiCache *cdiapi.Cache) error {
				return UpdateGPUDevices(cdiCache, []*device.DeviceInfo{gpu1}, false)
			},
			expectedErr:        "failed to remove old GPU devices from CDI spec: failed to write CDI spec ",
			expectedGPUDevices: []specs.Device{oldGPU1},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testDirs, err := plugintesthelpers.NewTestDirs(device.DriverName)
			defer plugintesthelpers.CleanupTest(t, tt.name, testDirs.TestRoot)
			if err != nil {
				t.Fatalf("could not create fake system dirs: %v", err)
			}

			cdiCache, err := cdiapi.NewCache(cdiapi.WithSpecDirs(testDirs.CdiRoot))
			if err != nil {
				t.Fatalf("failed to create CDI cache: %v", err)
			}
			if tt.existingSpec {
				spec := &specs.Spec{Kind: device.CDIKind, Version: "0.6.0", Devices: []specs.Device{oldGPU1}}
				if err := cdiCache.WriteSpec(spec, device.CDIVendor); err != nil {
					t.Fatalf("failed to write spec: %v", err)
				}
				plugintesthelpers.CDICacheDelay()
			}

			// CDI specs cannot be created, modified or removed.
			if err := os.Chmod(testDirs.CdiRoot, 0500); err != nil {
				t.Fatalf("could not make CDI root read-only: %v", err)
			}
			defer func() { _ = os.Chmod(testDirs.CdiRoot, 0750) }()

			err = tt.update(cdiCache)
			if err == nil || !strings.Contains(err.Error(), tt.expectedErr) {
				t.Errorf("expected error containing %q, got: %v", tt.expectedErr, err)
			}

			// Existing CDI specs on disk must be left intact.
			diskCache, err := cdiapi.NewCache(cdiapi.WithSpecDirs(testDirs.CdiRoot), cdiapi.WithAutoRefresh(false))
			if err != nil {
				t.Fatalf("failed to create CDI cache: %v", err)
			}
			actualGPUDevices := []specs.Device{}
			for _, gpuSpec := range getGPUSpecs(diskCache) {
				actualGPUDevices = append(actualGPUDevices, gpuSpec.Devices...)
			}
			if !reflect.DeepEqual(actualGPUDevices, tt.expectedGPUDevices) {
				actualJSON, _ := json.MarshalIndent(actualGPUDevices, "", "\t")
				expectedJSON, _ := json.MarshalIndent(tt.expectedGPUDevices, "", "\t")
				t.Errorf("expected GPU CDI devices on disk %v, got %v", string(expectedJSON), string(actualJSON))
			}
		})
	}
}
