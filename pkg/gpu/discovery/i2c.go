//
// Copyright (C) 2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package discovery

import (
	"fmt"
	"os"
	"path"

	"k8s.io/klog/v2"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
)

// DiscoverI2CForDevice returns the I2C device names such as i2c-0,
// that corresponds to the sysfs device directory provided.
func DiscoverI2CForDevice(sysfsDeviceDir string) (string, error) {
	i2cName := ""
	i2cDirName := ""

	// Find i2c directory, e.g. i2c_designware.16128 .
	sysfsDeviceFiles, err := os.ReadDir(sysfsDeviceDir)
	if err != nil {
		return "", fmt.Errorf("cannot read device sysfs directory %v: %v", sysfsDeviceDir, err)
	}

	for _, loopFile := range sysfsDeviceFiles {
		dirName := loopFile.Name()
		if device.I2CDirRegexp.MatchString(dirName) {
			i2cDirName = dirName
			break
		}
	}

	if i2cDirName == "" {
		return "", nil
	}

	// Find the device name inside found directory.
	sysfsDeviceI2CDir := path.Join(sysfsDeviceDir, i2cDirName)
	sysfsDeviceFiles, err = os.ReadDir(sysfsDeviceI2CDir)
	if err != nil {
		return "", fmt.Errorf("cannot read I2C device sysfs directory %v: %v", sysfsDeviceI2CDir, err)
	}

	for _, loopFile := range sysfsDeviceFiles {
		dirName := loopFile.Name()
		if device.I2CDeviceRegexp.MatchString(dirName) {
			// ensure i2c-dev subdir exists, e.g.: .../i2c_designware.52992/i2c-4/i2c-dev/i2c-4
			i2cDevDir := path.Join(sysfsDeviceI2CDir, dirName, "i2c-dev", dirName)
			if _, err := os.Stat(i2cDevDir); err != nil {
				if os.IsNotExist(err) {
					klog.Warningf("I2C device sysfs directory exists, but i2c-dev subdir %v does not exist", i2cDevDir)
					continue
				}
				return "", fmt.Errorf("cannot stat I2C device sysfs directory %v: %v", i2cDevDir, err)
			}

			i2cName = dirName
			break
		}
	}

	return i2cName, nil
}
