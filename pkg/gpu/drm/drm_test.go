//
// Copyright (C) 2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package drm

import (
	"os"
	"testing"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/fakesysfs"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gpu/device"
	testhelpers "github.com/intel/intel-resource-drivers-for-kubernetes/pkg/plugintesthelpers"
)

//nolint:cyclop // test code
func TestDeduceCardAndRenderDNames(t *testing.T) {

	testDirs, err := testhelpers.NewTestDirs(device.DriverName)
	defer testhelpers.CleanupTest(t, "TestGPUFakeSysfs", testDirs.TestRoot)
	if err != nil {
		t.Errorf("could not create fake system dirs: %v", err)
		return
	}

	if err := fakesysfs.FakeSysFsGpuContents(
		testDirs.SysfsRoot,
		testDirs.DevfsRoot,
		device.DevicesInfo{
			"0000-00-02-0-0x56c0": {Model: "0x56c0", MemoryMiB: 8192, DeviceType: "gpu", CardName: "card0", RenderDName: "renderD128", UID: "0000-00-02-0-0x56c0", MaxVFs: 16, Driver: "i915", CurrentDriver: "i915"},
			"0000-00-03-0-0x56c0": {Model: "0x56c0", MemoryMiB: 8192, DeviceType: "gpu", CardName: "card1", RenderDName: "renderD129", UID: "0000-00-03-0-0x56c0", MaxVFs: 16, Driver: "xe", CurrentDriver: "xe"},
		},
		false,
	); err != nil {
		t.Errorf("setup error: could not create fake sysfs: %v", err)
		return
	}

	cardName, renderDName, err := DeduceCardAndRenderDNames(testDirs.SysfsRoot + "/bus/pci/drivers/i915/0000:00:02.0")
	if err != nil {
		t.Errorf("DeduceCardAndRenderDNames failed: %v", err)
		return
	}
	if cardName != "card0" || renderDName != "renderD128" {
		t.Errorf("DeduceCardAndRenderDNames returned wrong names: got card %v and render %v, want card0 and renderD128", cardName, renderDName)
	}

	cardName, renderDName, err = DeduceCardAndRenderDNames(testDirs.SysfsRoot + "/bus/pci/drivers/xe/0000:00:03.0")
	if err != nil {
		t.Errorf("DeduceCardAndRenderDNames failed: %v", err)
		return
	}
	if cardName != "card1" || renderDName != "renderD129" {
		t.Errorf("DeduceCardAndRenderDNames returned wrong names: got card %v and render %v, want card1 and renderD129", cardName, renderDName)
	}

	os.RemoveAll(testDirs.SysfsRoot + "/bus/pci/drivers/xe/0000:00:03.0/drm/renderD129")
	cardName, renderDName, err = DeduceCardAndRenderDNames(testDirs.SysfsRoot + "/bus/pci/drivers/xe/0000:00:03.0")
	if err != nil {
		t.Errorf("DeduceCardAndRenderDNames failed: %v", err)
		return
	}
	if cardName != "card1" || renderDName != "" {
		t.Errorf("DeduceCardAndRenderDNames returned wrong names after removing renderD129: got card %v and render %v, want card1 and empty renderDName", cardName, renderDName)
	}

	os.RemoveAll(testDirs.SysfsRoot + "/bus/pci/drivers/xe/0000:00:03.0/drm/card1")
	cardName, renderDName, err = DeduceCardAndRenderDNames(testDirs.SysfsRoot + "/bus/pci/drivers/xe/0000:00:03.0")
	expectedErr := "failed to find DRM card device in " + testDirs.SysfsRoot + "/bus/pci/drivers/xe/0000:00:03.0/drm"
	if err == nil || err.Error() != expectedErr {
		t.Errorf("DeduceCardAndRenderDNames failed: expected error: %v, got: %v", expectedErr, err)
		return
	}
	if cardName != "" || renderDName != "" {
		t.Errorf("DeduceCardAndRenderDNames returned wrong names: got card %v and render %v, want empty card and empty renderDName", cardName, renderDName)
	}

	os.RemoveAll(testDirs.SysfsRoot + "/bus/pci/drivers/xe/0000:00:03.0/drm")
	cardName, renderDName, err = DeduceCardAndRenderDNames(testDirs.SysfsRoot + "/bus/pci/drivers/xe/0000:00:03.0")
	expectedErr = "cannot read device DRM dir: open " + testDirs.SysfsRoot + "/bus/pci/drivers/xe/0000:00:03.0/drm: no such file or directory"
	if err == nil || err.Error() != expectedErr {
		t.Errorf("DeduceCardAndRenderDNames failed: expected error: %v, got: %v", expectedErr, err)
		return
	}
	if cardName != "" || renderDName != "" {
		t.Errorf("DeduceCardAndRenderDNames returned wrong names: got card %v and render %v, want empty card and empty renderDName", cardName, renderDName)
	}
}
