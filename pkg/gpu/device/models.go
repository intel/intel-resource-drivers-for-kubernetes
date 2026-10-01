//
// Copyright (C) 2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package device

var ModelDetails = map[string]map[string]string{
	"0x4626": {
		"model":  "Alder Lake-P",
		"family": "Iris Xe",
		"driver": "i915",
	},
	"0x56a0": {
		"model":  "A770",
		"family": "Arc A-Series",
		"driver": "i915",
	},
	"0x56a1": {
		"model":  "A750",
		"family": "Arc A-Series",
		"driver": "i915",
	},
	"0x56a2": {
		"model":  "A580",
		"family": "Arc A-Series",
		"driver": "i915",
	},
	"0x56a5": {
		"model":  "A380",
		"family": "Arc A-Series",
		"driver": "i915",
	},
	"0x56a6": {
		"model":  "A310",
		"family": "Arc A-Series",
		"driver": "i915",
	},
	"0x56b0": {
		"model":  "A30M",
		"family": "Arc Pro A-Series",
		"driver": "i915",
	},
	"0x56b1": {
		"model":  "A40/A50",
		"family": "Arc Pro A-Series",
		"driver": "i915",
	},
	"0x56b2": {
		"model":  "A60M",
		"family": "Arc Pro A-Series",
		"driver": "i915",
	},
	"0x56b3": {
		"model":  "A60",
		"family": "Arc Pro A-Series",
		"driver": "i915",
	},
	"0x56c0": {
		"model":  "Flex 170",
		"family": "Data Center Flex",
		"driver": "i915",
	},
	"0x56c1": {
		"model":  "Flex 140",
		"family": "Data Center Flex",
		"driver": "i915",
	},
	"0x7d67": {
		"model":  "Arrow Lake-S",
		"family": "Intel Graphics",
		"driver": "i915",
	},
	"0x0b69": {
		"model":  "Max 1550",
		"family": "Data Center Max",
		"driver": "i915",
	},
	"0x0bd0": {
		"model":  "Max 1550",
		"family": "Data Center Max",
		"driver": "i915",
	},
	"0x0bd5": {
		"model":  "Max 1550",
		"family": "Data Center Max",
		"driver": "i915",
	},
	"0x0bd6": {
		"model":  "Max 1450",
		"family": "Data Center Max",
		"driver": "i915",
	},
	"0x0bd9": {
		"model":  "Max 1100",
		"family": "Data Center Max",
		"driver": "i915",
	},
	"0x0bda": {
		"model":  "Max 1100",
		"family": "Data Center Max",
		"driver": "i915",
	},
	"0x0bdb": {
		"model":  "Max 1100",
		"family": "Data Center Max",
		"driver": "i915",
	},
	/* temporary until CRI models are announced */
	/* https://github.com/torvalds/linux/blob/587858367581b9c55c3690f4e63382ad622719d4/include/drm/intel/pciids.h#L900 */
	"0x674c": {
		"model":  "CRI",
		"family": "CRI",
		"driver": "xe",
	},
	"0x674d": {
		"model":  "CRI",
		"family": "CRI",
		"driver": "xe",
	},
	"0x674e": {
		"model":  "CRI",
		"family": "CRI",
		"driver": "xe",
	},
	"0x674f": {
		"model":  "CRI",
		"family": "CRI",
		"driver": "xe",
	},
	"0x6750": {
		"model":  "CRI",
		"family": "CRI",
		"driver": "xe",
	},
	"0x6751": {
		"model":  "CRI",
		"family": "CRI",
		"driver": "xe",
	},
	/* end of temporary CRI models */
	"0xa7a0": {
		"model":  "Raptor Lake-P",
		"family": "Iris Xe",
		"driver": "i915",
	},
	"0xb080": {
		"model":  "B390",
		"family": "Arc B-Series",
		"driver": "xe",
	},
	"0xb081": {
		"model":  "B370",
		"family": "Arc B-Series",
		"driver": "xe",
	},
	"0xb082": {
		"model":  "B390",
		"family": "Arc B-Series",
		"driver": "xe",
	},
	"0xb083": {
		"model":  "B370",
		"family": "Arc B-Series",
		"driver": "xe",
	},
	"0xb084": {
		"model":  "B390",
		"family": "Arc B-Series",
		"driver": "xe",
	},
	"0xb085": {
		"model":  "B370",
		"family": "Arc B-Series",
		"driver": "xe",
	},
	"0xb086": {
		"model":  "B390",
		"family": "Arc B-Series",
		"driver": "xe",
	},
	"0xb087": {
		"model":  "B370",
		"family": "Arc B-Series",
		"driver": "xe",
	},
	"0xe20b": {
		"model":  "B580",
		"family": "Arc B-Series",
		"driver": "xe",
	},
	"0xe20c": {
		"model":  "B570",
		"family": "Arc B-Series",
		"driver": "xe",
	},
	"0xe211": {
		"model":  "B60",
		"family": "Arc Pro B-Series",
		"driver": "xe",
	},
	"0xe212": {
		"model":  "B50",
		"family": "Arc Pro B-Series",
		"driver": "xe",
	},
	"0xe222": {
		"model":  "B65",
		"family": "Arc Pro B-Series",
		"driver": "xe",
	},
	"0xe223": {
		"model":  "B70",
		"family": "Arc Pro B-Series",
		"driver": "xe",
	},
}
