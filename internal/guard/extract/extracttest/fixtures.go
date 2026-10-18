// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package extracttest builds small attachments (PDF, Office) for tests.
package extracttest

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
)

// MakePDF builds a minimal PDF with one page per text, each shown with
// a standard font — enough for a real text layer.
func MakePDF(pages ...string) []byte {
	var objs []string
	kids := ""
	for i := range pages {
		kids += fmt.Sprintf("%d 0 R ", 4+2*i)
	}
	objs = append(objs, "<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, len(pages)),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	for i, text := range pages {
		stream := fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET", strings.NewReplacer("(", `\(`, ")", `\)`).Replace(text))
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+2*i),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream))
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}

// MakeZip builds an archive from name → content pairs.
func MakeZip(files ...string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i+1 < len(files); i += 2 {
		w, _ := z.Create(files[i])
		_, _ = w.Write([]byte(files[i+1]))
	}
	_ = z.Close()
	return b.Bytes()
}

// MakeDOCX, MakeXLSX and MakePPTX build minimal Office documents.
func MakeDOCX(paras ...string) []byte {
	body := ""
	for _, p := range paras {
		body += `<w:p><w:r><w:t>` + p + `</w:t></w:r></w:p>`
	}
	return MakeZip("[Content_Types].xml", "<Types/>",
		"word/document.xml", `<w:document xmlns:w="w"><w:body>`+body+`</w:body></w:document>`,
		"word/footer1.xml", `<w:ftr xmlns:w="w"><w:p><w:r><w:t>footer text</w:t></w:r></w:p></w:ftr>`)
}

func MakeXLSX(shared []string, inline string) []byte {
	ss := ""
	for _, s := range shared {
		ss += "<si><t>" + s + "</t></si>"
	}
	return MakeZip("xl/workbook.xml", "<workbook/>",
		"xl/sharedStrings.xml", "<sst>"+ss+"</sst>",
		"xl/worksheets/sheet1.xml", `<worksheet><sheetData><row><c t="inlineStr"><is><t>`+inline+`</t></is></c><c><v>4111111111111111</v></c></row></sheetData></worksheet>`)
}

func MakePPTX(slides ...string) []byte {
	files := []string{"ppt/presentation.xml", "<p:presentation/>"}
	for i, s := range slides {
		files = append(files, fmt.Sprintf("ppt/slides/slide%d.xml", i+1), `<p:sld><a:t>`+s+`</a:t></p:sld>`)
	}
	return MakeZip(files...)
}
