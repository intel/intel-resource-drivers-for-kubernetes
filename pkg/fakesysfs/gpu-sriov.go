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
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/helpers"
)

func countVFs(devices device.DevicesInfo) map[string]int {
	perDeviceNumvfs := map[string]int{}
	for deviceUID, gpu := range devices {
		if gpu.DeviceType == device.VfDeviceType {
			perDeviceNumvfs[deviceUID] += 1
		}
	}
	return perDeviceNumvfs
}

// fakeSysfsSRIOVContents adds symlinks and IOV layout for PF and VFs.
func fakeSysfsSRIOVContents(sysfsRoot string, gpus device.DevicesInfo) error {
	perDeviceNumvfs := countVFs(gpus)
	for deviceUID, gpu := range gpus {
		if gpu.PCIAddress == "" {
			// attempt getting it from UID
			if len(gpu.UID) != device.UIDLength {
				return fmt.Errorf("cannot determine PCI address for device: %v. Neither PCIAddress nor UID contain valid PCI address", gpu)
			}
			gpu.PCIAddress, _ = helpers.PciInfoFromDeviceUID(deviceUID)
		}
		driverDevDir := path.Join(sysfsRoot, "bus/pci/drivers/", gpu.Driver, gpu.PCIAddress)

		switch gpu.DeviceType {
		case "gpu":
			if err := fakeSysfsPF(gpu, perDeviceNumvfs[deviceUID], driverDevDir); err != nil {
				return fmt.Errorf("error creating fake sysfs, err: %v", err)
			}
		case "vf":
			if gpu.ParentUID == "" {
				return fmt.Errorf("cannot determine parent device for VF: %+v. ParentUID is empty", gpu)
			}

			parentGpu, found := gpus[gpu.ParentUID]
			if !found {
				// check if PF already exists
				if _, err := os.Stat(path.Join(driverDevDir, "../", gpu.ParentPCIAddress())); err != nil {
					return fmt.Errorf("parent device %v of VF %v is not found and will not be created", gpu.ParentUID, deviceUID)
				}
			}
			if err := fakeSysfsVF(gpu, parentGpu, sysfsRoot, driverDevDir); err != nil {
				return fmt.Errorf("creating fake sysfs, err: %v", err)
			}
		default:
			return fmt.Errorf("unsupported device type: %v (device %v)", gpu.DeviceType, deviceUID)
		}
	}

	return nil
}

func fakeSysfsVF(vf, parentGpu *device.DeviceInfo, sysfsRoot string, driverDevDir string) error {
	if err := os.Symlink(fmt.Sprintf("../%s", vf.ParentPCIAddress()), path.Join(driverDevDir, "physfn")); err != nil {
		return fmt.Errorf("creating fake sysfs, err: %v", err)
	}

	parentDevDir := path.Join(sysfsRoot, "bus/pci/drivers", parentGpu.CurrentDriver, vf.ParentPCIAddress())

	parentLinkName := path.Join(parentDevDir, fmt.Sprintf("virtfn%d", vf.VFIndex))
	if vf.PCIAddress == "" {
		if len(vf.UID) != device.UIDLength {
			return fmt.Errorf("cannot determine PCI address for VF: %v. Neither PCIAddress nor UID contain valid PCI address", vf)
		}
		vf.PCIAddress, _ = helpers.PciInfoFromDeviceUID(vf.UID)
	}
	targetName := fmt.Sprintf("../%s", vf.PCIAddress)

	if err := os.Symlink(targetName, parentLinkName); err != nil {
		return fmt.Errorf("creating fake sysfs, err: %v", err)
	}

	return nil
}
