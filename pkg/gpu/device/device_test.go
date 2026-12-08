//
// Copyright (C) 2025-2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package device

import (
	"reflect"
	"testing"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/helpers"
)

func TestCDIName(t *testing.T) {
	tests := []struct {
		name     string
		device   DeviceInfo
		expected string
	}{
		{
			name: "Valid device UID",
			device: DeviceInfo{
				UID: "0000-01-02-0-0x1234",
			},
			expected: "intel.com/gpu=0000-01-02-0-0x1234",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.device.CDIName()
			if result != tt.expected {
				t.Errorf("expected %v, got %v", tt.expected, result)
			}
		})
	}
}

func TestMEICDIName(t *testing.T) {
	tests := []struct {
		name     string
		device   DeviceInfo
		expected string
	}{
		{
			name: "Valid MEI name",
			device: DeviceInfo{
				UID:     "gpu0",
				MEIName: "mei1",
			},
			expected: "intel.com/gpu-mei=gpu0",
		},
		{
			name: "Missing MEI name",
			device: DeviceInfo{
				UID: "gpu0",
			},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.device.MEICDIName()
			if result != tt.expected {
				t.Errorf("expected %v, got %v", tt.expected, result)
			}
		})
	}
}

func TestI2CCDIName(t *testing.T) {
	tests := []struct {
		name     string
		device   DeviceInfo
		expected string
	}{
		{
			name: "Valid I2C name",
			device: DeviceInfo{
				UID:     "gpu0",
				I2CName: "i2c-1",
			},
			expected: "intel.com/gpu-i2c=gpu0",
		},
		{
			name: "Missing I2C name",
			device: DeviceInfo{
				UID: "gpu0",
			},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.device.I2CCDIName()
			if result != tt.expected {
				t.Errorf("expected %v, got %v", tt.expected, result)
			}
		})
	}
}

func TestDevicesInfoDeepCopy(t *testing.T) {
	original := DevicesInfo{
		"0000-01-02-0-0x1234": {
			UID:          "0000-01-02-0-0x1234",
			PCIAddress:   "0000:01:02.0",
			DeviceType:   "GPU",
			HealthStatus: map[string]string{"CoreThermal": "OK"},
		},
	}

	copy := original.DeepCopy()

	if &copy == &original {
		t.Error("DeepCopy() returned the same pointer, expected different pointers")
	}

	for key, originalDevice := range original {
		copyDevice, exists := copy[key]
		if !exists {
			t.Errorf("DeepCopy() missing device with key %v", key)
			continue
		}

		if copyDevice == originalDevice {
			t.Errorf("DeepCopy() returned the same pointer for device with key %v, expected different pointers", key)
		}

		if !reflect.DeepEqual(copyDevice, originalDevice) {
			t.Errorf("DeepCopy() returned different values for device with key %v, expected identical values", key)
		}
	}
}

func TestDrmVFIndex(t *testing.T) {
	device := DeviceInfo{
		VFIndex: 5,
	}
	expected := uint64(6)
	if device.DrmVFIndex() != expected {
		t.Errorf("expected %d, got %d", expected, device.DrmVFIndex())
	}
}

func TestSriovEnabled(t *testing.T) {
	device := DeviceInfo{
		MaxVFs: 4,
	}
	if !device.SriovEnabled() {
		t.Error("expected SR-IOV to be enabled, but it was not")
	}

	device.MaxVFs = 0
	if device.SriovEnabled() {
		t.Error("expected SR-IOV to be disabled, but it was enabled")
	}
}

func TestParentPCIAddress(t *testing.T) {
	t.Run("Valid Parent UID", func(t *testing.T) {
		device := DeviceInfo{
			ParentUID: "0000-01-02-0-0x1234",
		}
		expected := "0000:01:02.0"
		result := device.ParentPCIAddress()
		if result != expected {
			t.Errorf("expected %v, got %v", expected, result)
		}
	})
}

func TestSetModelInfo(t *testing.T) {
	tests := []struct {
		name           string
		device         DeviceInfo
		expectedName   string
		expectedFamily string
	}{
		{
			name: "Known model ID",
			device: DeviceInfo{
				Model: "0x56a0",
			},
			expectedName:   "A770",
			expectedFamily: "Arc A-Series",
		},
		{
			name: "Unknown model ID",
			device: DeviceInfo{
				Model: "0x9999",
			},
			expectedName:   "Unknown",
			expectedFamily: "Unknown",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.device.SetModelInfo()
			if tt.device.ModelName != tt.expectedName {
				t.Errorf("expected model name %v, got %v", tt.expectedName, tt.device.ModelName)
			}
			if tt.device.FamilyName != tt.expectedFamily {
				t.Errorf("expected family name %v, got %v", tt.expectedFamily, tt.device.FamilyName)
			}
		})
	}
}

func TestGetDriDevPath(t *testing.T) {
	tests := []struct {
		name         string
		envVarValue  string
		expectedPath string
	}{
		{
			name:         "Default devfs path",
			envVarValue:  "",
			expectedPath: "/dev/dri",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(helpers.DevfsEnvVarName, tt.envVarValue)
			result := GetDriDevPath()
			if result != tt.expectedPath {
				t.Errorf("expected %v, got %v", tt.expectedPath, result)
			}
		})
	}
}

func TestGetDevfsRoot(t *testing.T) {
	testDevfsRoot := t.TempDir()
	t.Setenv(helpers.DevfsEnvVarName, testDevfsRoot)
	result := helpers.GetDevfsRoot("")
	if result != testDevfsRoot {
		t.Errorf("expected %v, got %v", testDevfsRoot, result)
	}
}

func TestDeviceHealth(t *testing.T) {
	tests := []struct {
		name         string
		healthStatus map[string]string
		expected     string
	}{
		{
			name:         "Healthy status",
			healthStatus: map[string]string{"CoreThermal": HealthHealthy},
			expected:     HealthHealthy,
		},
		{
			name:         "Unhealthy status",
			healthStatus: map[string]string{"CoreThermal": HealthUnhealthy},
			expected:     HealthUnhealthy,
		},
		{
			name:         "Unknown status - no healthStatus entries",
			healthStatus: map[string]string{},
			expected:     HealthUnknown,
		},
		{
			name:         "Unknown status - nil healthStatus",
			healthStatus: nil,
			expected:     HealthUnknown,
		},
		{
			name:         "Unknown status - only healthStatus entries with UnknownValue",
			healthStatus: map[string]string{"CoreThermal": "UnknownValue"},
			expected:     HealthUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			device := DeviceInfo{
				HealthStatus: tt.healthStatus,
			}
			result := device.Health()
			if result != tt.expected {
				t.Errorf("expected %v, got %v", tt.expected, result)
			}
		})
	}
}

func TestIsDRMBoundIsVFIOBound(t *testing.T) {
	tests := []struct {
		name         string
		device       DeviceInfo
		expectedDRM  bool
		expectedVFIO bool
	}{
		{
			name:        "i915",
			device:      DeviceInfo{Driver: SysfsI915DriverName, CurrentDriver: SysfsI915DriverName},
			expectedDRM: true,
		},
		{
			name:        "xe",
			device:      DeviceInfo{Driver: SysfsXeDriverName, CurrentDriver: SysfsXeDriverName},
			expectedDRM: true,
		},
		{
			name:         "vfio-pci",
			device:       DeviceInfo{Driver: SysfsI915DriverName, CurrentDriver: SysfsVFIODriverName},
			expectedVFIO: true,
		},
		{
			name:         "xe-vfio-pci",
			device:       DeviceInfo{Driver: SysfsXeDriverName, CurrentDriver: SysfsXeVFIODriverName},
			expectedVFIO: true,
		},
		{
			name:   "unbound, default driver is not considered",
			device: DeviceInfo{Driver: SysfsXeDriverName, CurrentDriver: ""},
		},
		{
			name:   "unknown driver",
			device: DeviceInfo{Driver: SysfsXeDriverName, CurrentDriver: "unknown"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if result := tt.device.IsDRMBound(); result != tt.expectedDRM {
				t.Errorf("IsDRMBound: expected %v, got %v", tt.expectedDRM, result)
			}
			if result := tt.device.IsVFIOBound(); result != tt.expectedVFIO {
				t.Errorf("IsVFIOBound: expected %v, got %v", tt.expectedVFIO, result)
			}
		})
	}
}

func TestIsGPUClass(t *testing.T) {
	tests := []struct {
		name     string
		classID  string
		expected bool
	}{
		{name: "VGA compatible controller", classID: PCIVGAClassID, expected: true},
		{name: "display controller", classID: PCIDisplayClassID, expected: true},
		{name: "processing accelerator", classID: PCIProcessingAcceleratorClassID, expected: true},
		{name: "3D controller", classID: "0x030200", expected: false},
		{name: "audio device", classID: "0x040300", expected: false},
		{name: "udev formatted VGA class", classID: UDEVPCIVGAClassID, expected: false},
		{name: "udev formatted display class", classID: UDEVPCIDisplayClassID, expected: false},
		{name: "udev formatted processing accelerator class", classID: UDEVPCIProcessingAcceleratorClassID, expected: false},
		{name: "empty", classID: "", expected: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if result := IsGPUClass(tt.classID); result != tt.expected {
				t.Errorf("expected %v, got %v", tt.expected, result)
			}
		})
	}
}
