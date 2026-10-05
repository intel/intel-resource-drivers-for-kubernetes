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
	"regexp"

	"k8s.io/klog/v2"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/helpers"
)

/*
Borrowed from https://www.qemu.org/docs/master/devel/vfio-iommufd.html

                    VFIO                           AddressSpace/Memory
    +-------+  +----------+  +-----+  +-----+
    |  pci  |  | platform |  |  ap |  | ccw |
    +---+---+  +----+-----+  +--+--+  +--+--+     +----------------------+
        |           |           |        |        |   AddressSpace       |
        |           |           |        |        +------------+---------+
    +---V-----------V-----------V--------V----+               /
    |           VFIOAddressSpace              | <------------+
    |                  |                      |  MemoryListener
    |        VFIOContainerBase list           |
    +-------+----------------------------+----+
            |                            |
            |                            |
    +-------V------+            +--------V----------+
    |   iommufd    |            |    vfio legacy    |
    |  container   |            |     container     |
    +-------+------+            +--------+----------+
            |                            |
            | /dev/iommu                 | /dev/vfio/vfio
            | /dev/vfio/devices/vfioX    | /dev/vfio/$group_id
Userspace   |                            |
============+============================+===========================
Kernel      |  device fd                 |
            +---------------+            | group/container fd
            | (BIND_IOMMUFD |            | (SET_CONTAINER/SET_IOMMU)
            |  ATTACH_IOAS) |            | device fd
            |               |            |
            |       +-------V------------V-----------------+
    iommufd |       |                vfio                  |
(map/unmap  |       +---------+--------------------+-------+
ioas_copy)  |                 |                    | map/unmap
            |                 |                    |
     +------V------+    +-----V------+      +------V--------+
     | iommfd core |    |  device    |      |  vfio iommu   |
     +-------------+    +------------+      +---------------+

*/

var (
	VFIORegexp = regexp.MustCompile(`^vfio[0-9]+$`)
)

func GetIOMMUGroup(pciAddress string) (string, error) {
	iommuGroupPath := path.Join(helpers.GetSysfsRoot(device.SysfsPCIDevicesPath), device.SysfsPCIDevicesPath, pciAddress, "iommu_group")
	iommuGroupLink, err := os.Readlink(iommuGroupPath)
	if err != nil {
		return "", fmt.Errorf("failed to read IOMMU group link for device %s: %v", pciAddress, err)
	}

	iommuGroup := path.Base(iommuGroupLink)
	return iommuGroup, nil
}

// GetVFIODevice tries to find iommufd-based VFIO device for the given PCI address.
// If the iommufd is not supported (e.g. kernel older than v6.6), it returns an empty string and no error.
// If the iommufd _is_ supported, but no VFIO device is found, it returns an error.
func GetVFIODevice(pciAddress string) (string, error) {
	// read vfio-dev/vfioX device name
	sysfsRoot := helpers.GetSysfsRoot(device.SysfsPCIDevicesPath)
	vfioDeviceDir := path.Join(sysfsRoot, device.SysfsPCIDevicesPath, pciAddress, "vfio-dev")
	vfioDevices, err := os.ReadDir(vfioDeviceDir)
	if err != nil {
		// Check if iommufd is supported.
		iommuTestPath := path.Join(sysfsRoot, device.SysfsIOMMUpath)
		if _, statErr := os.Stat(iommuTestPath); statErr == nil {
			return "", fmt.Errorf("cannot read VFIO device folder %v: %v", vfioDeviceDir, err)
		}

		klog.Warningf("%s not found, iommufd might not be supported on this system.", iommuTestPath)
		return "", nil
	}

	foundDevice := ""
	foundDevices := 0
	for _, vfioDevice := range vfioDevices {
		vfioDeviceName := vfioDevice.Name()
		if VFIORegexp.MatchString(vfioDeviceName) {
			foundDevice = vfioDeviceName
			foundDevices++
			klog.V(5).Infof("Found VFIO device %s for PCI address %s", vfioDeviceName, pciAddress)
		}
	}

	if foundDevices != 1 {
		return "", fmt.Errorf("expected exactly one VFIO device for PCI address %s, found %d", pciAddress, foundDevices)
	}

	return foundDevice, nil
}
