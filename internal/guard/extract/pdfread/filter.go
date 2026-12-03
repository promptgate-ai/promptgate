// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pdfread

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"encoding/ascii85"
	"errors"
	"io"
)

// errImage marks image data, which has no text to read.
var errImage = errors.New("pdfread: image data")

// decode applies a stream's filters, every one through the inflate
// budget: no stream grows past Limits.Stream, no file past Limits.Total.
func (d *doc) decode(s *Stream) ([]byte, error) {
	var filters []Name
	var parms []Dict
	switch f := d.resolve(s.Dict["Filter"]).(type) {
	case Name:
		filters = []Name{f}
		parms = []Dict{d.dict(s.Dict["DecodeParms"])}
	case Array:
		pa, _ := d.resolve(s.Dict["DecodeParms"]).(Array)
		for i, v := range f {
			n, _ := d.resolve(v).(Name)
			filters = append(filters, n)
			var p Dict
			if i < len(pa) {
				p = d.dict(pa[i])
			}
			parms = append(parms, p)
		}
	}
	data := s.Raw
	for i, f := range filters {
		var err error
		switch f {
		case "FlateDecode", "Fl":
			data, err = d.inflate(zlibReader(data))
		case "LZWDecode", "LZW":
			early := true
			if e, ok := integer(parms[i]["EarlyChange"]); ok {
				early = e != 0
			}
			data, err = unLZW(data, early, d.w)
		case "ASCII85Decode", "A85":
			data, err = d.inflate(ascii85.NewDecoder(bytes.NewReader(trimA85(data))), nil)
		case "ASCIIHexDecode", "AHx":
			l := &lexer{b: append(append([]byte{'<'}, data...), '>')}
			h, _ := l.hex()
			data = h.(String)
		case "RunLengthDecode", "RL":
			data, err = runLength(data, d.w)
		case "DCTDecode", "DCT", "JPXDecode", "JBIG2Decode", "CCITTFaxDecode", "CCF":
			return nil, errImage
		default:
			return nil, ErrSyntax
		}
		if err != nil {
			return nil, err
		}
		if p := parms[i]; p != nil && (f == "FlateDecode" || f == "Fl" || f == "LZWDecode" || f == "LZW") {
			if data, err = predict(data, p); err != nil {
				return nil, err
			}
		}
	}
	return data, nil
}

// zlibReader reads zlib data, or raw deflate when the zlib header is
// missing (some producers leave it out).
func zlibReader(data []byte) (io.Reader, error) {
	if r, err := zlib.NewReader(bytes.NewReader(data)); err == nil {
		return r, nil
	}
	return flate.NewReader(bytes.NewReader(data)), nil
}

// inflate reads r to its end, charging every byte to the budget.
func (d *doc) inflate(r io.Reader, err error) ([]byte, error) {
	if err != nil {
		return nil, ErrSyntax
	}
	var out bytes.Buffer
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if !d.w.inflated(n, out.Len()) {
				return nil, ErrLimit
			}
			out.Write(buf[:n])
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return out.Bytes(), nil // a truncated stream: what there is
		}
		if err != nil {
			if out.Len() > 0 {
				return out.Bytes(), nil
			}
			return nil, ErrSyntax
		}
	}
}

func trimA85(b []byte) []byte {
	b = bytes.TrimSpace(b)
	b = bytes.TrimPrefix(b, []byte("<~"))
	if i := bytes.Index(b, []byte("~>")); i >= 0 {
		b = b[:i]
	}
	return b
}

// runLength decodes RunLengthDecode: a length byte, then literal or
// repeated bytes; 128 ends the data.
func runLength(b []byte, w *work) ([]byte, error) {
	var out []byte
	for i := 0; i < len(b); {
		n := int(b[i])
		i++
		switch {
		case n == 128:
			return out, nil
		case n < 128:
			end := min(i+n+1, len(b))
			out = append(out, b[i:end]...)
			i = end
		case i < len(b):
			out = append(out, bytes.Repeat([]byte{b[i]}, 257-n)...)
			i++
		}
		if !w.inflated(0, len(out)) {
			return nil, ErrLimit
		}
	}
	return out, nil
}

// predict undoes PNG (Predictor ≥ 10) and TIFF (2) predictors, as xref
// streams and some images use.
func predict(data []byte, p Dict) ([]byte, error) {
	pred, _ := integer(p["Predictor"])
	if pred < 2 {
		return data, nil
	}
	colors, bpc, cols := int64(1), int64(8), int64(1)
	if v, ok := integer(p["Colors"]); ok && v > 0 && v <= 32 {
		colors = v
	}
	if v, ok := integer(p["BitsPerComponent"]); ok && v > 0 && v <= 16 {
		bpc = v
	}
	if v, ok := integer(p["Columns"]); ok && v > 0 && v <= 1<<20 {
		cols = v
	}
	bpp := int(max(1, (colors*bpc+7)/8))
	row := int((colors*bpc*cols + 7) / 8)
	if pred == 2 {
		if bpc != 8 {
			return data, nil
		}
		for r := 0; r+row <= len(data); r += row {
			for i := bpp; i < row; i++ {
				data[r+i] += data[r+i-bpp]
			}
		}
		return data, nil
	}
	out := make([]byte, 0, len(data))
	prev := make([]byte, row)
	for r := 0; r+row+1 <= len(data); r += row + 1 {
		typ, cur := data[r], data[r+1:r+1+row]
		line := make([]byte, row)
		for i := range row {
			var a, b, c byte
			if i >= bpp {
				a, c = line[i-bpp], prev[i-bpp]
			}
			b = prev[i]
			switch typ {
			case 0:
				line[i] = cur[i]
			case 1:
				line[i] = cur[i] + a
			case 2:
				line[i] = cur[i] + b
			case 3:
				line[i] = cur[i] + byte((int(a)+int(b))/2)
			case 4:
				line[i] = cur[i] + paeth(a, b, c)
			default:
				return nil, ErrSyntax
			}
		}
		out = append(out, line...)
		prev = line
	}
	return out, nil
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	switch {
	case pa <= pb && pa <= pc:
		return a
	case pb <= pc:
		return b
	}
	return c
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
