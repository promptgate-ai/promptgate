// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"bytes"
	"compress/lzw"
	"context"
	"math/rand/v2"
	"testing"
)

// compress/lzw writes the late-change variant (EarlyChange 0).
func TestUnLZWLate(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{0, 1, 300, 5000, 200_000} {
		in := make([]byte, n)
		for i := range in {
			in[i] = "abcdefgh  \n"[r.IntN(11)]
		}
		var z bytes.Buffer
		w := lzw.NewWriter(&z, lzw.MSB, 8)
		w.Write(in)
		w.Close()
		out, err := unLZW(z.Bytes(), false, newWork(context.Background(), DefaultLimits))
		if err != nil || !bytes.Equal(out, in) {
			t.Errorf("%d bytes: got %d, %v", n, len(out), err)
		}
	}
}
