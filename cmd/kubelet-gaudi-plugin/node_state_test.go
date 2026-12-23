//
// Copyright (C) 2022-2025 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package main

import (
	"reflect"
	"testing"

	resourcev1 "k8s.io/api/resource/v1"
	"k8s.io/dynamic-resource-allocation/deviceattribute"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/gaudi/device"
	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/helpers"
)

func TestDeviceInfoDeepCopy(t *testing.T) {
	di := device.DeviceInfo{
		UID:   "f",
		Model: "ff",
	}

	dc := di.DeepCopy()

	if !reflect.DeepEqual(&di, dc) {
		t.Fatalf("device infos %v and %v do not match", di, dc)
	}
}

func TestGetResourcesNUMANode(t *testing.T) {
	type testCase struct {
		name                   string
		allocatable            map[string]*device.DeviceInfo
		expectedNUMAAttributes map[string]*resourcev1.DeviceAttribute
	}

	numaNode := int64(1)
	testcases := []testCase{
		{
			name: "with-numa",
			allocatable: map[string]*device.DeviceInfo{
				"with-numa": {UID: "with-numa", NUMANode: &numaNode},
			},
			expectedNUMAAttributes: map[string]*resourcev1.DeviceAttribute{
				"with-numa": {IntValue: &numaNode},
			},
		},
		{
			name: "without-numa",
			allocatable: map[string]*device.DeviceInfo{
				"without-numa": {UID: "without-numa"},
			},
			expectedNUMAAttributes: map[string]*resourcev1.DeviceAttribute{
				"without-numa": nil,
			},
		},
		{
			name: "mixed-numa",
			allocatable: map[string]*device.DeviceInfo{
				"with-numa":    {UID: "with-numa", NUMANode: &numaNode},
				"without-numa": {UID: "without-numa"},
			},
			expectedNUMAAttributes: map[string]*resourcev1.DeviceAttribute{
				"with-numa":    {IntValue: &numaNode},
				"without-numa": nil,
			},
		},
	}

	for _, testcase := range testcases {
		t.Log(testcase.name)

		state := &nodeState{
			NodeState: &helpers.NodeState{
				NodeName:    "node1",
				Allocatable: testcase.allocatable,
			},
		}

		slices := state.GetResources().Pools["node1"].Slices
		if len(slices) != 1 {
			t.Errorf("%v: expected a single slice, got %v", testcase.name, len(slices))
			continue
		}
		if len(slices[0].Devices) != len(testcase.expectedNUMAAttributes) {
			t.Errorf("%v: expected %v devices, got %v", testcase.name, len(testcase.expectedNUMAAttributes), len(slices[0].Devices))
			continue
		}

		numaAttributes := map[string]*resourcev1.DeviceAttribute{}
		for _, published := range slices[0].Devices {
			numaAttributes[published.Name] = nil
			if attribute, found := published.Attributes[deviceattribute.StandardDeviceAttributeNUMANode]; found {
				numaAttributes[published.Name] = &attribute
			}
		}
		if !reflect.DeepEqual(testcase.expectedNUMAAttributes, numaAttributes) {
			t.Errorf("%v: expected NUMA attributes %+v, got %+v", testcase.name, testcase.expectedNUMAAttributes, numaAttributes)
		}
	}
}
