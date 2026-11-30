// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package otlp exports traces, metrics and logs with the OpenTelemetry
// protocol over HTTP — protobuf (the default every backend accepts) or
// JSON. The messages are written by hand from the OTLP 1.x schema: the
// OpenTelemetry SDK would pull gRPC, protobuf and some thirty modules
// into a binary that otherwise has almost none.
package otlp

import (
	"encoding/binary"
	"math"
)

// Protobuf wire types.
const (
	wireVarint = 0
	wire64     = 1
	wireBytes  = 2
	wire32     = 5
)

// pb appends protobuf fields to a buffer. Nested messages are written
// into the same buffer and their length is filled in afterwards, so a
// whole request costs one growing allocation.
type pb struct{ b []byte }

func (p *pb) tag(field, wire int) { p.varint(uint64(field)<<3 | uint64(wire)) }

func (p *pb) varint(v uint64) { p.b = binary.AppendUvarint(p.b, v) }

// uint writes a varint field, skipping the default 0 as proto3 does.
func (p *pb) uint(field int, v uint64) {
	if v != 0 {
		p.tag(field, wireVarint)
		p.varint(v)
	}
}

// int writes an int64 field (two's complement varint).
func (p *pb) int(field int, v int64) { p.uint(field, uint64(v)) }

func (p *pb) bool(field int, v bool) {
	if v {
		p.uint(field, 1)
	}
}

func (p *pb) fixed64(field int, v uint64) {
	if v != 0 {
		p.tag(field, wire64)
		p.b = binary.LittleEndian.AppendUint64(p.b, v)
	}
}

func (p *pb) fixed32(field int, v uint32) {
	if v != 0 {
		p.tag(field, wire32)
		p.b = binary.LittleEndian.AppendUint32(p.b, v)
	}
}

func (p *pb) double(field int, v float64) {
	if v != 0 {
		p.tag(field, wire64)
		p.b = binary.LittleEndian.AppendUint64(p.b, math.Float64bits(v))
	}
}

func (p *pb) bytes(field int, v []byte) {
	if len(v) > 0 {
		p.tag(field, wireBytes)
		p.varint(uint64(len(v)))
		p.b = append(p.b, v...)
	}
}

func (p *pb) string(field int, v string) {
	if v != "" {
		p.tag(field, wireBytes)
		p.varint(uint64(len(v)))
		p.b = append(p.b, v...)
	}
}

// message writes a nested message: fill writes its fields. The length
// prefix is a varint of unknown size, so the body is written first and
// moved right by the prefix's size.
func (p *pb) message(field int, fill func(*pb)) {
	p.tag(field, wireBytes)
	start := len(p.b)
	fill(p)
	n := len(p.b) - start
	var prefix [binary.MaxVarintLen64]byte
	k := binary.PutUvarint(prefix[:], uint64(n))
	p.b = append(p.b, prefix[:k]...) // grow by k
	copy(p.b[start+k:], p.b[start:start+n])
	copy(p.b[start:], prefix[:k])
}

func appendFloat(b []byte, v float64) []byte {
	return binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
}
