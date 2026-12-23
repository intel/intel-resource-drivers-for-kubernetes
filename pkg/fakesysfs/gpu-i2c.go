//
// Copyright (C) 2023-2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package fakesysfs

import (
	"fmt"
	"os"
	"path"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
)

/* Snapshot from real system with U24.04 / Linux 7.0.0
$ lspci | grep CRI
3f:00.0 Processing accelerators: Intel Corporation CRI
43:00.0 Processing accelerators: Intel Corporation CRI
bc:00.0 Processing accelerators: Intel Corporation CRI
cf:00.0 Processing accelerators: Intel Corporation CRI

$ ls /sys/class/i2c-dev/ -al
total 0
drwxr-xr-x  2 root root 0 Nov 25 09:40 .
drwxr-xr-x 92 root root 0 Nov 25 11:28 ..
lrwxrwxrwx  1 root root 0 Nov 26 12:16 i2c-0 -> ../../devices/pci0000:00/0000:00:1f.4/i2c-0/i2c-dev/i2c-0
lrwxrwxrwx  1 root root 0 Nov 26 12:16 i2c-1 -> ../../devices/pci0000:3a/0000:3a:02.0/0000:3b:00.0/0000:3c:00.0/0000:3d:00.0/0000:3e:01.0/0000:3f:00.0/i2c_designware.16128/i2c-1/i2c-dev/i2c-1
lrwxrwxrwx  1 root root 0 Nov 26 12:16 i2c-2 -> ../../devices/pci0000:3a/0000:3a:02.0/0000:3b:00.0/0000:3c:01.0/0000:41:00.0/0000:42:01.0/0000:43:00.0/i2c_designware.17152/i2c-2/i2c-dev/i2c-2
lrwxrwxrwx  1 root root 0 Nov 26 12:16 i2c-3 -> ../../devices/pci0000:b7/0000:b7:02.0/0000:b8:00.0/0000:b9:00.0/0000:ba:00.0/0000:bb:01.0/0000:bc:00.0/i2c_designware.48128/i2c-3/i2c-dev/i2c-3
lrwxrwxrwx  1 root root 0 Nov 26 12:16 i2c-4 -> ../../devices/pci0000:c8/0000:c8:02.0/0000:c9:00.0/0000:ca:02.0/0000:cd:00.0/0000:ce:01.0/0000:cf:00.0/i2c_designware.52992/i2c-4/i2c-dev/i2c-4

$ ls -al /sys/bus/pci/devices/0000\:3f\:00.0/ | grep i2c
drwxr-xr-x  4 root root            0 Nov 25 09:40 i2c_designware.16128

$ ls -al /sys/bus/pci/devices/0000\:3f\:00.0/i2c_designware.16128/
total 0
drwxr-xr-x  4 root root    0 Nov 27 12:04 .
drwxr-xr-x 14 root root    0 Nov 25 16:09 ..
lrwxrwxrwx  1 root root    0 Nov 27 12:04 driver -> ../../../../../../../../../bus/platform/drivers/i2c_designware
-rw-r--r--  1 root root 4096 Nov 27 12:04 driver_override
drwxr-xr-x  5 root root    0 Nov 25 09:40 i2c-1
-r--r--r--  1 root root 4096 Nov 27 12:04 modalias
-r--r--r--  1 root root 4096 Nov 27 12:04 numa_node
drwxr-xr-x  2 root root    0 Nov 25 11:28 power
lrwxrwxrwx  1 root root    0 Nov 27 12:04 software_node -> ../../../../../../../../../kernel/software_nodes/node2
lrwxrwxrwx  1 root root    0 Nov 25 09:40 subsystem -> ../../../../../../../../../bus/platform
-rw-r--r--  1 root root 4096 Nov 25 09:40 uevent

$ ls -al /sys/bus/pci/devices/0000\:3f\:00.0/i2c_designware.16128/i2c-1/
total 0
drwxr-xr-x 5 root root    0 Nov 27 12:04 .
drwxr-xr-x 4 root root    0 Nov 27 12:04 ..
drwxr-xr-x 3 root root    0 Nov 25 09:40 1-0040
--w------- 1 root root 4096 Nov 27 13:06 delete_device
drwxr-xr-x 3 root root    0 Nov 25 09:40 i2c-dev
-r--r--r-- 1 root root 4096 Nov 25 09:40 name
--w------- 1 root root 4096 Nov 27 13:06 new_device
drwxr-xr-x 2 root root    0 Nov 25 11:28 power
lrwxrwxrwx 1 root root    0 Nov 27 13:06 software_node -> ../../../../../../../../../../kernel/software_nodes/node2
lrwxrwxrwx 1 root root    0 Nov 25 09:40 subsystem -> ../../../../../../../../../../bus/i2c
-rw-r--r-- 1 root root 4096 Nov 25 09:40 uevent
-r--r--r-- 1 root root 4096 Nov 27 13:06 waiting_for_supplier

$ ls -al /sys/bus/pci/devices/0000\:3f\:00.0/i2c_designware.16128/i2c-1/i2c-dev/
total 0
drwxr-xr-x 3 root root 0 Nov 27 13:06 .
drwxr-xr-x 5 root root 0 Nov 27 12:04 ..
drwxr-xr-x 3 root root 0 Nov 27 12:03 i2c-1

$ ls -al /sys/bus/pci/devices/0000\:3f\:00.0/i2c_designware.16128/i2c-1/i2c-dev/i2c-1/
total 0
drwxr-xr-x 3 root root    0 Nov 27 12:03 .
drwxr-xr-x 3 root root    0 Nov 27 13:06 ..
-r--r--r-- 1 root root 4096 Nov 27 13:07 dev
lrwxrwxrwx 1 root root    0 Nov 27 13:07 device -> ../../../i2c-1
-r--r--r-- 1 root root 4096 Nov 27 13:07 name
drwxr-xr-x 2 root root    0 Nov 25 11:28 power
lrwxrwxrwx 1 root root    0 Nov 26 12:16 subsystem -> ../../../../../../../../../../../../class/i2c-dev
-rw-r--r-- 1 root root 4096 Nov 25 09:40 uevent

*/

func fakeGpuI2C(sysfsRoot, devfsRoot, pciRoot, pciAddress, i2cName, driverName string, realDevices bool) error {
	if i2cName == "" {
		return nil
	}

	if driverName != device.SysfsXeDriverName {
		return fmt.Errorf("I2C can only be faked for Xe driver")
	}

	i2cSysfsClassDir := path.Join(sysfsRoot, device.SysfsI2Cpath)
	if err := os.MkdirAll(i2cSysfsClassDir, 0750); err != nil {
		return fmt.Errorf("creating I2C class directory %v: %v", i2cSysfsClassDir, err)
	}

	auxDirName := "i2c_designware.12345"

	i2cDeviceDir := path.Join(sysfsRoot, "devices", pciRoot, pciAddress, auxDirName, i2cName, "i2c-dev", i2cName)
	if err := os.MkdirAll(i2cDeviceDir, 0750); err != nil {
		return fmt.Errorf("creating I2C device directory %v: %v", i2cDeviceDir, err)
	}

	i2cClassLink := path.Join(i2cSysfsClassDir, i2cName)
	if err := createRelativeSymlink(i2cDeviceDir, i2cClassLink); err != nil {
		return fmt.Errorf("creating I2C class symlink %v: %v", i2cClassLink, err)
	}

	if err := os.MkdirAll(devfsRoot, 0750); err != nil {
		return fmt.Errorf("creating fake devfs root: %v", err)
	}

	if err := createDevice(path.Join(devfsRoot, i2cName), realDevices); err != nil {
		return fmt.Errorf("creating device %v: %v", i2cName, err)
	}

	return nil
}
