//
// Copyright (C) 2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package discovery

import (
	"os"
	"path"
	"strings"
	"testing"
)

func TestDiscoverI2CForDevice(t *testing.T) {
	// Each entry is a path relative to the fake sysfs device directory.
	// Entries ending with "/" are created as directories, others as regular files.
	tests := []struct {
		name        string
		entries     []string
		noDeviceDir bool
		expected    string
		expectedErr string
	}{
		{
			name:        "device sysfs directory does not exist",
			noDeviceDir: true,
			expectedErr: "cannot read device sysfs directory",
		},
		{
			name:     "empty device directory",
			entries:  []string{},
			expected: "",
		},
		{
			name: "no matching i2c_designware directory",
			entries: []string{
				"i2c_designware/",
				"i2c_designware.abc/",
				"xi2c_designware.123/",
				"i2c_designware.123x/",
				"mei/",
				"vendor",
			},
			expected: "",
		},
		{
			name:        "i2c_designware entry is a regular file",
			entries:     []string{"i2c_designware.16128"},
			expectedErr: "cannot read I2C device sysfs directory",
		},
		{
			name: "i2c_designware directory without i2c device",
			entries: []string{
				"i2c_designware.16128/power/",
				"i2c_designware.16128/modalias",
				"i2c_designware.16128/i2c-abc/i2c-dev/i2c-abc/",
			},
			expected: "",
		},
		{
			name:     "i2c device without i2c-dev subdirectory",
			entries:  []string{"i2c_designware.16128/i2c-1/power/"},
			expected: "",
		},
		{
			name:     "i2c-dev subdirectory with mismatching device name",
			entries:  []string{"i2c_designware.16128/i2c-1/i2c-dev/i2c-2/"},
			expected: "",
		},
		{
			name: "valid i2c device",
			entries: []string{
				"i2c_designware.16128/i2c-1/i2c-dev/i2c-1/",
				"i2c_designware.16128/i2c-1/1-0040/",
				"i2c_designware.16128/modalias",
				"vendor",
			},
			expected: "i2c-1",
		},
		{
			name: "first i2c device lacks i2c-dev, second is valid",
			entries: []string{
				"i2c_designware.52992/i2c-3/",
				"i2c_designware.52992/i2c-4/i2c-dev/i2c-4/",
			},
			expected: "i2c-4",
		},
		{
			name: "multiple i2c_designware directories, first one is used",
			entries: []string{
				"i2c_designware.100/i2c-5/i2c-dev/i2c-5/",
				"i2c_designware.200/i2c-6/i2c-dev/i2c-6/",
			},
			expected: "i2c-5",
		},
		{
			name: "first i2c_designware directory has no valid device",
			entries: []string{
				"i2c_designware.100/",
				"i2c_designware.200/i2c-6/i2c-dev/i2c-6/",
			},
			expected: "",
		},
		{
			name:        "i2c-dev is a regular file",
			entries:     []string{"i2c_designware.16128/i2c-1/i2c-dev"},
			expectedErr: "cannot stat I2C device sysfs directory",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deviceDir := path.Join(t.TempDir(), "0000:3f:00.0")

			if !tt.noDeviceDir {
				if err := os.MkdirAll(deviceDir, 0750); err != nil {
					t.Fatalf("creating device dir: %v", err)
				}
			}

			for _, entry := range tt.entries {
				fullPath := path.Join(deviceDir, entry)
				if strings.HasSuffix(entry, "/") {
					if err := os.MkdirAll(fullPath, 0750); err != nil {
						t.Fatalf("creating dir %v: %v", fullPath, err)
					}
					continue
				}
				if err := os.MkdirAll(path.Dir(fullPath), 0750); err != nil {
					t.Fatalf("creating dir %v: %v", path.Dir(fullPath), err)
				}
				if err := os.WriteFile(fullPath, []byte{}, 0600); err != nil {
					t.Fatalf("creating file %v: %v", fullPath, err)
				}
			}

			i2cName, err := DiscoverI2CForDevice(deviceDir)

			if tt.expectedErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil (result %q)", tt.expectedErr, i2cName)
				}
				if !strings.Contains(err.Error(), tt.expectedErr) {
					t.Fatalf("expected error containing %q, got %q", tt.expectedErr, err.Error())
				}
				if i2cName != "" {
					t.Errorf("expected empty name on error, got %q", i2cName)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if i2cName != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, i2cName)
			}
		})
	}
}

// TestDiscoverI2CForDeviceSymlink verifies discovery works when the device
// directory is reached through a symlink, as with /sys/bus/pci/devices/<addr>.
func TestDiscoverI2CForDeviceSymlink(t *testing.T) {
	root := t.TempDir()
	realDeviceDir := path.Join(root, "devices", "pci0000:3a", "0000:3f:00.0")
	if err := os.MkdirAll(path.Join(realDeviceDir, "i2c_designware.16128", "i2c-1", "i2c-dev", "i2c-1"), 0750); err != nil {
		t.Fatalf("creating fake sysfs: %v", err)
	}

	busDir := path.Join(root, "bus", "pci", "devices")
	if err := os.MkdirAll(busDir, 0750); err != nil {
		t.Fatalf("creating bus dir: %v", err)
	}
	linkPath := path.Join(busDir, "0000:3f:00.0")
	if err := os.Symlink(realDeviceDir, linkPath); err != nil {
		t.Fatalf("creating symlink: %v", err)
	}

	i2cName, err := DiscoverI2CForDevice(linkPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if i2cName != "i2c-1" {
		t.Errorf("expected %q, got %q", "i2c-1", i2cName)
	}
}
