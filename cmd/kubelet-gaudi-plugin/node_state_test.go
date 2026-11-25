//
// Copyright (C) 2022-2025 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package main

import (
	"reflect"
	"testing"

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
	numaNode := int64(1)
	state := &nodeState{
		NodeState: &helpers.NodeState{
			NodeName: "node1",
			Allocatable: map[string]*device.DeviceInfo{
				"with-numa":    {UID: "with-numa", NUMANode: &numaNode},
				"without-numa": {UID: "without-numa"},
			},
		},
	}

	slices := state.GetResources().Pools["node1"].Slices
	if len(slices) != 1 {
		t.Fatalf("expected a single slice, got %v", len(slices))
	}

	seen := map[string]bool{}
	for _, published := range slices[0].Devices {
		seen[published.Name] = true
		attribute, found := published.Attributes[deviceattribute.StandardDeviceAttributeNUMANode]
		switch published.Name {
		case "with-numa":
			if !found || attribute.IntValue == nil || *attribute.IntValue != numaNode {
				t.Errorf("device %v: expected NUMA node %v, got %+v", published.Name, numaNode, attribute)
			}
		case "without-numa":
			// A device with no NUMA affinity must not announce the attribute at all.
			if found {
				t.Errorf("device %v: unexpected NUMA node %+v", published.Name, attribute)
			}
		default:
			t.Errorf("unexpected device %v", published.Name)
		}
	}

	if len(seen) != 2 {
		t.Fatalf("expected 2 devices in the slice, got %v", len(slices[0].Devices))
	}
}
