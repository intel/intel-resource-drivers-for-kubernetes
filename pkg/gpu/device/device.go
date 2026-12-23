//
// Copyright (C) 2024-2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package device

import (
	"fmt"
	"path/filepath"
	"regexp"
	"time"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/helpers"
)

var (
	PciRegexp        = regexp.MustCompile(`[0-9a-f]{4}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)
	CardRegexp       = regexp.MustCompile(`^card[0-9]{1,3}$`)
	RenderdRegexp    = regexp.MustCompile(`^renderD[0-9]{1,3}$`)
	MEIRegexp        = regexp.MustCompile(`^mei[0-9]+$`)
	VFIORegexp       = regexp.MustCompile(`^vfio[0-9]+$`)
	IOMMUGroupRegexp = regexp.MustCompile(`^[0-9]+$`)
	I2CDirRegexp     = regexp.MustCompile(`^i2c_designware\.[0-9]+$`)
	I2CDeviceRegexp  = regexp.MustCompile(`^i2c-[0-9]+$`)
)

const (
	DevfsDriPath = "dri"

	// driver.sysfsI915Dir and driver.sysfsDRMDir are sysfsI915path and sysfsDRMpath
	// respectively prefixed with $SYSFS_ROOT.
	SysfsPCIDevicesPath        = "bus/pci/devices"
	SysfsPCIDriversPath        = "bus/pci/drivers"
	SysfsI915DriverName        = "i915"
	SysfsXeDriverName          = "xe"
	SysfsVFIODriverName        = "vfio-pci"
	SysfsXeVFIODriverName      = "xe-vfio-pci"
	SysfsDRMpath               = "class/drm/"
	SysfsMEIpath               = "class/mei/"
	SysfsI2Cpath               = "class/i2c-dev/"
	SysfsIOMMUpath             = "class/iommu/"
	SysfsSurvivabilityModeFile = "survivability_mode"
	DevfsVFIOPath              = "vfio"
	DevfsVFIODevicesPath       = "vfio/devices"
	DevfsIOMMUPath             = "iommu"

	CDIVendor   = "intel.com"
	CDIGPUClass = "gpu"
	CDIGPUKind  = CDIVendor + "/" + CDIGPUClass
	CDIClass    = CDIGPUClass
	CDIKind     = CDIGPUKind
	CDII2CClass = "gpu-i2c"
	CDII2CKind  = CDIVendor + "/" + CDII2CClass
	CDIMEIClass = "gpu-mei"
	CDIMEIKind  = CDIVendor + "/" + CDIMEIClass
	DriverName  = CDIGPUClass + "." + CDIVendor

	VFIODeviceClassName = "gpu-vfio" + "." + CDIVendor

	UIDLength = len("0000-00-00-0-0x0000")

	PreparedClaimsFileName = "preparedClaims.json"

	DefaultNamingStyle = "machine"
	GpuDeviceType      = "gpu"
	VfDeviceType       = "vf"

	DriverChangeDelay = 1000 * time.Millisecond

	MaxMillicores     = 1000
	MaxGPUSharesLimit = 16

	HealthUnknown   = "Unknown"
	HealthHealthy   = "Healthy"
	HealthUnhealthy = "Unhealthy"
	// These four are used manually in particular scenarios.
	HealthStatusDeviceAbsent     = "DeviceAbsent"       // part of HealthCustomList
	HealthStatusUnexpectedDriver = "UnexpectedDriver"   // part of HealthCustomList
	HealthStatusSurvivability    = "Survivability"      // part of HealthCustomList
	UnboundUnmanagedTaintKey     = "UnboundUnmanaged"   // part of HealthCustomList
	DriverChangeFailed           = "DriverChangeFailed" // part of HealthCustomList
	UnsupportedHealthTaintKey    = "UnsupportedHealth"

	PCIVendorId                         = "0x8086"
	PCIVGAClassID                       = "0x030000"
	PCIDisplayClassID                   = "0x038000"
	PCIProcessingAcceleratorClassID     = "0x120000"
	UDEVPCIVendorId                     = "8086"
	UDEVPCIVGAClassID                   = "30000"
	UDEVPCIDisplayClassID               = "38000"
	UDEVPCIProcessingAcceleratorClassID = "120000"
)

// VfAttributeFiles is a list of filenames that needs to be configured for a VF
// profile to be applied.
var VfAttributeFiles = []string{
	"contexts_quota",
	"doorbells_quota",
	"exec_quantum_ms",
	"ggtt_quota",
	"lmem_quota",
	"preempt_timeout_us",
}

// HealthCustomList is a convenience lookup map for filtering out non xpumd-supplied health.
// When new health info comes from xpumd - the list can be different from previous
// messages, some categories can be no longer reported, and to clean DeviceInfo.HealthStatus
// properly without leaving unreported categories lingering, we need to know which health status
// keys not to delete. Every other category that is not in this list will be wiped in
// nodeState.applyDeviceUpdates().
var HealthCustomList = map[string]bool{
	HealthStatusDeviceAbsent:     true,
	HealthStatusUnexpectedDriver: true,
	HealthStatusSurvivability:    true,
	UnboundUnmanagedTaintKey:     true,
	DriverChangeFailed:           true,
}

// DeviceInfo is an internal structure type to store info about discovered device.
type DeviceInfo struct {
	// UID is a unique identifier on node, used in ResourceSlice K8s API object as RFC1123-compliant identifier.
	// Consists of PCIAddress and Model with colons and dots replaced with hyphens, e.g. 0000-01-02-0-0x1234.
	UID           string            `json:"uid"`
	PCIAddress    string            `json:"pciaddress"`    // PCI address in Linux DBDF notation for use with sysfs, e.g. 0000:00:00.0
	SubVendorId   string            `json:"subvendorid"`   // PCI subvendor ID, identifies the board vendor, e.g. 0x8086 for Intel
	SubDeviceId   string            `json:"subdeviceid"`   // PCI subdevice ID, identifies the board vendor's product, e.g. 0x0aef for Flex 140
	Model         string            `json:"model"`         // PCI device ID
	ModelName     string            `json:"modelname"`     // SKU name, usually Series + Model, e.g. Flex 140
	FamilyName    string            `json:"familyname"`    // SKU family name, usually Series, e.g. Flex or Max
	MEIName       string            `json:"meiname"`       // MEI name discovered for this GPU, e.g. mei0 for /dev/mei0
	I2CName       string            `json:"i2cname"`       // I2C name discovered for this GPU, e.g. i2c-0 for /dev/i2c-0
	CardName      string            `json:"cardname"`      // card device name (e.g. card0 for /dev/dri/card0)
	RenderDName   string            `json:"renderdname"`   // renderD device name (e.g. renderD128 for /dev/dri/renderD128)
	MemoryMiB     uint64            `json:"memorymib"`     // in MiB
	Millicores    uint64            `json:"millicores"`    // [0-1000] where 1000 means whole GPU.
	DeviceType    string            `json:"devicetype"`    // gpu, vf
	MaxVFs        uint64            `json:"maxvfs"`        // if enabled, non-zero maximum amount of VFs
	ParentUID     string            `json:"parentuid"`     // uid of gpu device where VF is
	VFProfile     string            `json:"vfprofile"`     // name of the SR-IOV profile
	VFIndex       uint64            `json:"vfindex"`       // 0-based PCI index of the VF on the GPU, DRM indexing starts with 1
	Provisioned   bool              `json:"provisioned"`   // true if the SR-IOV VF is configured and enabled
	Driver        string            `json:"driver"`        // i915 | xe
	CurrentDriver string            `json:"currentdriver"` // Current bound driver: xe, i915, vfio-pci, xe-vfio-pci, or empty if unbound
	PCIRoot       string            `json:"pciroot"`       // PCI Root of the device
	NUMANode      *int64            `json:"numanode"`      // NUMA node of the device, nil when it has no NUMA affinity
	HealthStatus  map[string]string `json:"healthstatus"`  // Detailed per-category health status information
	Firmware      map[string]string `json:"firmware"`      // Firmware versions per firmware name, e.g. gfx_data: 0.0.0.0
	VFIODevice    string            `json:"vfiodevice"`    // VFIO device name, e.g. vfio0
	IOMMUGroup    string            `json:"iommugroup"`    // IOMMU group of the device, e.g. 12
	Survivability bool              `json:"survivability"` // survivability mode
}

func (g DeviceInfo) CDIName() string {
	return fmt.Sprintf("%s=%s", CDIKind, g.UID)
}

func (g DeviceInfo) MEICDIName() string {
	if g.MEIName == "" {
		return ""
	}

	return fmt.Sprintf("%s=%s", CDIMEIKind, g.UID)
}

func (g DeviceInfo) I2CCDIName() string {
	if g.I2CName == "" {
		return ""
	}

	return fmt.Sprintf("%s=%s", CDII2CKind, g.UID)
}

func (g *DeviceInfo) DeepCopy() *DeviceInfo {
	di := *g
	return &di
}

func (g *DeviceInfo) DrmVFIndex() uint64 {
	return g.VFIndex + 1
}

func (g *DeviceInfo) SriovEnabled() bool {
	return g.MaxVFs != 0
}

func (g *DeviceInfo) ParentPCIAddress() string {
	pciAddress, _ := helpers.PciInfoFromDeviceUID(g.ParentUID)
	return pciAddress
}

func (g *DeviceInfo) SetModelInfo() {
	if deviceDetails, found := ModelDetails[g.Model]; found {
		g.ModelName = deviceDetails["model"]
		g.FamilyName = deviceDetails["family"]

		return
	}

	g.ModelName = "Unknown"
	g.FamilyName = "Unknown"
}

// Health method returns:
// - HealthUnknown when g.HealthStatus has no entries,
// - HealthUnhealthy when any entry in g.HealthStatus is unhealthy,
// - HealthHealthy otherwise.
func (g *DeviceInfo) Health() string {
	if g.HealthStatus == nil {
		g.HealthStatus = make(map[string]string)
		return HealthUnknown // No health information available, treat as unknown.
	}

	if len(g.HealthStatus) == 0 {
		return HealthUnknown // No health information available, treat as unknown.
	}

	unknownOnly := true // If any Healthy category found, and no unhealthy - report healthy.
	for _, health := range g.HealthStatus {
		if health == HealthUnhealthy {
			return HealthUnhealthy
		}
		if health == HealthHealthy {
			unknownOnly = false
		}
	}

	if unknownOnly {
		return HealthUnknown
	}

	return HealthHealthy
}

// IsDRMBound checks if the device is currently bound to its a DRM driver.
func (g *DeviceInfo) IsDRMBound() bool {
	return g.CurrentDriver == SysfsI915DriverName || g.CurrentDriver == SysfsXeDriverName
}

// IsVFIOBound checks if the device is currently bound to any VFIO kernel driver.
func (g *DeviceInfo) IsVFIOBound() bool {
	return g.CurrentDriver == SysfsVFIODriverName || g.CurrentDriver == SysfsXeVFIODriverName
}

// DevicesInfo is a dictionary with DeviceInfo.uid being the key.
type DevicesInfo map[string]*DeviceInfo

func (g *DevicesInfo) DeepCopy() DevicesInfo {
	devicesInfoCopy := DevicesInfo{}
	for duid, device := range *g {
		devicesInfoCopy[duid] = device.DeepCopy()
	}
	return devicesInfoCopy
}

func GetDriDevPath() string {
	return filepath.Join(helpers.GetDevfsRoot(DevfsDriPath), DevfsDriPath)
}

func IsGPUClass(classId string) bool {
	return classId == PCIVGAClassID || classId == PCIDisplayClassID || classId == PCIProcessingAcceleratorClassID
}
