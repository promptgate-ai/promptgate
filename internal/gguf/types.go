// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gguf

// blockSizes are the ggml tensor types as elements per block and bytes
// per block (ggml.h, ggml-common.h). A type missing here makes the
// trailing-data check say it can't tell, never raise a false alarm.
var blockSizes = map[uint32][2]uint64{
	0:  {1, 4},     // F32
	1:  {1, 2},     // F16
	2:  {32, 18},   // Q4_0
	3:  {32, 20},   // Q4_1
	6:  {32, 22},   // Q5_0
	7:  {32, 24},   // Q5_1
	8:  {32, 34},   // Q8_0
	9:  {32, 36},   // Q8_1
	10: {256, 84},  // Q2_K
	11: {256, 110}, // Q3_K
	12: {256, 144}, // Q4_K
	13: {256, 176}, // Q5_K
	14: {256, 210}, // Q6_K
	15: {256, 292}, // Q8_K
	16: {256, 66},  // IQ2_XXS
	17: {256, 74},  // IQ2_XS
	18: {256, 98},  // IQ3_XXS
	19: {256, 50},  // IQ1_S
	20: {32, 18},   // IQ4_NL
	21: {256, 110}, // IQ3_S
	22: {256, 82},  // IQ2_S
	23: {256, 136}, // IQ4_XS
	24: {1, 1},     // I8
	25: {1, 2},     // I16
	26: {1, 4},     // I32
	27: {1, 8},     // I64
	28: {1, 8},     // F64
	29: {256, 56},  // IQ1_M
	30: {1, 2},     // BF16
	34: {256, 54},  // TQ1_0
	35: {256, 66},  // TQ2_0
	39: {32, 17},   // MXFP4
}

// bytes is a tensor's data size; ok is false for an unknown type or a
// shape that doesn't fill whole blocks.
func (t Tensor) bytes() (uint64, bool) {
	bs, ok := blockSizes[t.Type]
	if !ok {
		return 0, false
	}
	n := uint64(1)
	for _, d := range t.Dims {
		if d != 0 && n > ^uint64(0)/d {
			return 0, false
		}
		n *= d
	}
	if n%bs[0] != 0 {
		return 0, false
	}
	return n / bs[0] * bs[1], true
}
