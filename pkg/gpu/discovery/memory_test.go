//
// Copyright (C) 2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package discovery

import (
	"os"
	"path"
	"syscall"
	"testing"
	"unsafe"
)

const mib = 1024 * 1024

// fakeIoctl describes how the fake kernel driver responds to the two-step query:
// the first call is a size probe, the second call fills the buffer.
type fakeIoctl struct {
	payload   []byte
	size      int // reported size, defaults to len(payload) when negative
	probeErr  syscall.Errno
	dataErr   syscall.Errno
	callCount int
}

func (f *fakeIoctl) reportedSize() int {
	if f.size < 0 {
		return len(f.payload)
	}
	return f.size
}

func (f *fakeIoctl) xe(t *testing.T) func(uintptr, *XeDeviceQuery, []byte) syscall.Errno {
	return func(_ uintptr, q *XeDeviceQuery, buf []byte) syscall.Errno {
		f.callCount++
		if q.Query != XeQueryTypeMemRegions {
			t.Fatalf("unexpected xe query type: %v", q.Query)
		}
		if buf == nil {
			if q.Data != 0 {
				t.Fatal("size probe with non-zero data pointer")
			}
			if f.probeErr != 0 {
				return f.probeErr
			}
			q.Size = uint32(f.reportedSize()) //nolint:gosec // test data is small
			return 0
		}
		if q.Data != uint64(uintptr(unsafe.Pointer(&buf[0]))) || int(q.Size) != len(buf) { //nolint:gosec // comparing addresses only
			t.Fatal("data pointer / size do not match the buffer")
		}
		if f.dataErr != 0 {
			return f.dataErr
		}
		copy(buf, f.payload)
		return 0
	}
}

func (f *fakeIoctl) i915(t *testing.T) func(uintptr, *I915Query, *I915QueryItem, []byte) syscall.Errno {
	return func(_ uintptr, q *I915Query, item *I915QueryItem, buf []byte) syscall.Errno {
		f.callCount++
		if q.Num_items != 1 || q.Items_ptr != uint64(uintptr(unsafe.Pointer(item))) { //nolint:gosec // comparing addresses only
			t.Fatal("query does not point to the query item")
		}
		if item.Query_id != I915QueryMemRegions {
			t.Fatalf("unexpected query id: %v", item.Query_id)
		}
		if buf == nil {
			if item.Data_ptr != 0 {
				t.Fatal("size probe with non-zero data pointer")
			}
			if f.probeErr != 0 {
				return f.probeErr
			}
			item.Length = int32(f.reportedSize()) //nolint:gosec // test data is small
			return 0
		}
		if item.Data_ptr != uint64(uintptr(unsafe.Pointer(&buf[0]))) || int(item.Length) != len(buf) { //nolint:gosec // comparing addresses only
			t.Fatal("data pointer / length do not match the buffer")
		}
		if f.dataErr != 0 {
			return f.dataErr
		}
		copy(buf, f.payload)
		return 0
	}
}

func structBytes[T any](v *T) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(v)), unsafe.Sizeof(*v))
}

func xePayload(declaredRegions uint32, regions ...XeMemRegion) []byte {
	hdr := XeQueryMemRegions{Mem_regions: declaredRegions}
	buf := append([]byte{}, structBytes(&hdr)...)
	for i := range regions {
		buf = append(buf, structBytes(&regions[i])...)
	}
	return buf
}

func i915Payload(declaredRegions uint32, regions ...I915MemoryRegionInfo) []byte {
	hdr := I915QueryMemoryRegions{Regions: declaredRegions}
	buf := append([]byte{}, structBytes(&hdr)...)
	for i := range regions {
		buf = append(buf, structBytes(&regions[i])...)
	}
	return buf
}

func setFakeXeIoctl(t *testing.T, fake func(uintptr, *XeDeviceQuery, []byte) syscall.Errno) {
	t.Helper()
	orig := xeDeviceQueryIoctl
	xeDeviceQueryIoctl = fake
	t.Cleanup(func() { xeDeviceQueryIoctl = orig })
}

func setFakeI915Ioctl(t *testing.T, fake func(uintptr, *I915Query, *I915QueryItem, []byte) syscall.Errno) {
	t.Helper()
	orig := i915QueryIoctl
	i915QueryIoctl = fake
	t.Cleanup(func() { i915QueryIoctl = orig })
}

func TestXeReadMemoryMiB(t *testing.T) {
	vram1 := XeMemRegion{Mem_class: XeMemRegionClassVRAM, Total_size: 8192 * mib}
	vram2 := XeMemRegion{Mem_class: XeMemRegionClassVRAM, Instance: 1, Total_size: 4096 * mib}
	sysmem := XeMemRegion{Mem_class: 0, Total_size: 65536 * mib}

	tests := []struct {
		name        string
		fake        fakeIoctl
		expectedMiB uint64
		expectErr   bool
	}{
		{
			name:        "VRAM regions are summed, system memory ignored",
			fake:        fakeIoctl{payload: xePayload(3, sysmem, vram1, vram2), size: -1},
			expectedMiB: 12288,
		},
		{
			name:        "declared regions exceeding buffer are skipped",
			fake:        fakeIoctl{payload: xePayload(5, vram1), size: -1},
			expectedMiB: 8192,
		},
		{
			name:        "no regions",
			fake:        fakeIoctl{payload: xePayload(0), size: -1},
			expectedMiB: 0,
		},
		{
			name:      "size probe fails",
			fake:      fakeIoctl{probeErr: syscall.EACCES},
			expectErr: true,
		},
		{
			name:      "zero size",
			fake:      fakeIoctl{size: 0},
			expectErr: true,
		},
		{
			name:      "data call fails",
			fake:      fakeIoctl{payload: xePayload(1, vram1), size: -1, dataErr: syscall.EINVAL},
			expectErr: true,
		},
		{
			name:      "buffer too small for header",
			fake:      fakeIoctl{payload: []byte{1, 0, 0, 0}, size: -1},
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setFakeXeIoctl(t, tt.fake.xe(t))

			memMiB, err := xeReadMemoryMiB(0)
			if (err != nil) != tt.expectErr {
				t.Fatalf("expected error: %v, got: %v", tt.expectErr, err)
			}
			if memMiB != tt.expectedMiB {
				t.Errorf("expected %v MiB, got %v MiB", tt.expectedMiB, memMiB)
			}
		})
	}
}

func TestI915ReadMemoryMiB(t *testing.T) {
	lmem := I915MemoryRegionInfo{Region: I915GemMemClassInstance{Class: I915MemClassDevice}, Probed_size: 16384 * mib}
	lmem2 := I915MemoryRegionInfo{Region: I915GemMemClassInstance{Class: I915MemClassDevice, Instance: 1}, Probed_size: 2048 * mib}
	smem := I915MemoryRegionInfo{Region: I915GemMemClassInstance{Class: 0}, Probed_size: 65536 * mib}

	tests := []struct {
		name        string
		fake        fakeIoctl
		expectedMiB uint64
		expectErr   bool
	}{
		{
			name:        "device regions are summed, system memory ignored",
			fake:        fakeIoctl{payload: i915Payload(3, smem, lmem, lmem2), size: -1},
			expectedMiB: 18432,
		},
		{
			name:        "declared regions exceeding buffer are skipped",
			fake:        fakeIoctl{payload: i915Payload(4, lmem), size: -1},
			expectedMiB: 16384,
		},
		{
			name:      "size probe fails",
			fake:      fakeIoctl{probeErr: syscall.ENODEV},
			expectErr: true,
		},
		{
			name:      "non-positive length",
			fake:      fakeIoctl{size: 0},
			expectErr: true,
		},
		{
			name:      "data call fails",
			fake:      fakeIoctl{payload: i915Payload(1, lmem), size: -1, dataErr: syscall.EFAULT},
			expectErr: true,
		},
		{
			name:      "buffer too small for header",
			fake:      fakeIoctl{payload: []byte{1, 0, 0, 0}, size: -1},
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setFakeI915Ioctl(t, tt.fake.i915(t))

			memMiB, err := i915ReadMemoryMiB(0)
			if (err != nil) != tt.expectErr {
				t.Fatalf("expected error: %v, got: %v", tt.expectErr, err)
			}
			if memMiB != tt.expectedMiB {
				t.Errorf("expected %v MiB, got %v MiB", tt.expectedMiB, memMiB)
			}
		})
	}
}

func TestGetDeviceMemoryMiB(t *testing.T) {
	// The DRM device only needs to be openable, ioctls are served by the fake driver.
	// A plain file in a temp dir is enough, full fake sysfs/devfs setup is not needed.
	cardPath := path.Join(t.TempDir(), "card0")
	if err := os.WriteFile(cardPath, nil, 0600); err != nil {
		t.Fatalf("could not create fake DRM device: %v", err)
	}

	tests := []struct {
		name         string
		fake         fakeIoctl
		install      func(*testing.T, *fakeIoctl)
		getMemoryMiB func(string) (uint64, error)
		expectedMiB  uint64
	}{
		{
			name: "xe",
			fake: fakeIoctl{
				payload: xePayload(1, XeMemRegion{Mem_class: XeMemRegionClassVRAM, Total_size: 24576 * mib}),
				size:    -1,
			},
			install:      func(t *testing.T, f *fakeIoctl) { setFakeXeIoctl(t, f.xe(t)) },
			getMemoryMiB: GetXeDeviceMemoryMiB,
			expectedMiB:  24576,
		},
		{
			name: "i915",
			fake: fakeIoctl{
				payload: i915Payload(1, I915MemoryRegionInfo{Region: I915GemMemClassInstance{Class: I915MemClassDevice}, Probed_size: 8192 * mib}),
				size:    -1,
			},
			install:      func(t *testing.T, f *fakeIoctl) { setFakeI915Ioctl(t, f.i915(t)) },
			getMemoryMiB: GetI915DeviceMemoryMiB,
			expectedMiB:  8192,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.install(t, &tt.fake)

			memMiB, err := tt.getMemoryMiB(cardPath)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if memMiB != tt.expectedMiB {
				t.Errorf("expected %v MiB, got %v MiB", tt.expectedMiB, memMiB)
			}
			if tt.fake.callCount != 2 {
				t.Errorf("expected 2 ioctl calls (size probe + data), got %v", tt.fake.callCount)
			}
		})
	}
}
