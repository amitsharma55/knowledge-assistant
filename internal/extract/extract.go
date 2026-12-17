// Package extract turns uploaded bytes into plain text suitable for chunking.
// Supports PDF (text-only), Word (.docx), Excel (.xlsx), Markdown, plain text.
// Scanned/image-only PDFs return the empty string — OCR is a separate concern.
package extract

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ledongthuc/pdf"
	"github.com/xuri/excelize/v2"
)

var ErrUnsupported = errors.New("unsupported file type")

// FromBytes dispatches on the filename extension.
func FromBytes(filename string, data []byte) (string, error) {
	name := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(name, ".pdf"):
		return fromPDF(data)
	case strings.HasSuffix(name, ".docx"):
		return fromDOCX(data)
	case strings.HasSuffix(name, ".xlsx"):
		return fromXLSX(data)
	case strings.HasSuffix(name, ".md"),
		strings.HasSuffix(name, ".markdown"),
		strings.HasSuffix(name, ".txt"),
		strings.HasSuffix(name, ".text"):
		return string(data), nil
	default:
		return "", fmt.Errorf("%w: %s", ErrUnsupported, filename)
	}
}

// Supported reports whether FromBytes can read the file named name.
func Supported(name string) bool {
	n := strings.ToLower(name)
	return strings.HasSuffix(n, ".pdf") ||
		strings.HasSuffix(n, ".docx") ||
		strings.HasSuffix(n, ".xlsx") ||
		strings.HasSuffix(n, ".md") ||
		strings.HasSuffix(n, ".markdown") ||
		strings.HasSuffix(n, ".txt") ||
		strings.HasSuffix(n, ".text")
}

func fromPDF(data []byte) (string, error) {
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("pdf open: %w", err)
	}
	var b strings.Builder
	for i := 1; i <= r.NumPage(); i++ {
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		txt, err := p.GetPlainText(nil)
		if err != nil {
			continue // skip unparseable pages, keep going
		}
		b.WriteString(txt)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// fromDOCX renders document.xml as markdown lines: heading styles become
// "##".."######", list paragraphs "- ", table rows "a | b", other paragraphs
// one line each. It used to join every text run onto one line, so an upload
// was one heading-less section that chunked into windows cut mid-topic.
// Headings start at "##": review.Body puts the filename H1 on top, which is
// the title both the approve-time index and the reseed derive.
func fromDOCX(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("extract: docx open: %w", err)
	}
	var doc, styles []byte
	for _, f := range zr.File {
		switch f.Name {
		case "word/document.xml":
			doc, err = readZipFile(f)
		case "word/styles.xml":
			styles, err = readZipFile(f)
		}
		if err != nil {
			return "", fmt.Errorf("extract: docx read: %w", err)
		}
	}
	if doc == nil {
		return "", fmt.Errorf("extract: docx: no word/document.xml")
	}
	levels := headingLevels(styles)

	var out, para, cell strings.Builder
	var row []string
	var style string
	var list, inText bool
	tableDepth := 0
	dec := xml.NewDecoder(bytes.NewReader(doc))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("extract: docx parse: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "tbl":
				tableDepth++
			case "p":
				para.Reset()
				style, list = "", false
			case "pStyle":
				style = attr(t, "val")
			case "numPr":
				list = true
			case "t":
				inText = true
			case "tab", "br":
				para.WriteByte(' ')
			}
		case xml.CharData:
			if inText {
				para.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				text := strings.Join(strings.Fields(para.String()), " ")
				switch {
				case text == "":
				case tableDepth > 0:
					if cell.Len() > 0 {
						cell.WriteByte(' ')
					}
					cell.WriteString(text)
				case levels[style] > 0:
					out.WriteString("\n" + strings.Repeat("#", levels[style]) + " " + text + "\n")
				case list:
					out.WriteString("- " + text + "\n")
				default:
					out.WriteString(text + "\n")
				}
			case "tc":
				if tableDepth == 1 {
					row = append(row, cell.String())
					cell.Reset()
				}
			case "tr":
				if tableDepth == 1 {
					if line := strings.Join(row, " | "); strings.Trim(line, " |") != "" {
						out.WriteString(line + "\n")
					}
					row = row[:0]
				}
			case "tbl":
				tableDepth--
			}
		}
	}
	return strings.TrimLeft(out.String(), "\n"), nil
}

// headingLevels maps paragraph style ids to markdown heading depth. Ids are
// "Title" and "Heading1".."Heading9" in English Word, LibreOffice and Google
// Docs; a localized Word names the id in its language ("berschrift1") but
// keeps the built-in name ("heading 1") in styles.xml, so both are read.
func headingLevels(styles []byte) map[string]int {
	level := func(name string) int {
		n := strings.ToLower(strings.ReplaceAll(name, " ", ""))
		if n == "title" {
			return 2
		}
		if d, ok := strings.CutPrefix(n, "heading"); ok && len(d) == 1 && d[0] >= '1' && d[0] <= '9' {
			return min(int(d[0]-'0')+1, 6)
		}
		return 0
	}
	levels := map[string]int{"Title": 2}
	for i := 1; i <= 9; i++ {
		levels[fmt.Sprintf("Heading%d", i)] = min(i+1, 6)
	}
	dec := xml.NewDecoder(bytes.NewReader(styles))
	var id string
	for {
		tok, err := dec.Token()
		if err != nil { // EOF, or a malformed styles.xml: keep the defaults
			return levels
		}
		if t, ok := tok.(xml.StartElement); ok {
			switch t.Name.Local {
			case "style":
				id = attr(t, "styleId")
			case "name":
				if l := level(attr(t, "val")); l > 0 && id != "" {
					levels[id] = l
				}
			}
		}
	}
}

func attr(e xml.StartElement, local string) string {
	for _, a := range e.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// fromXLSX flattens every sheet to "header: value" lines so a spreadsheet
// becomes retrievable prose. Tables chunk poorly (see the upload-review spec's
// Risks); this is the pragmatic demo behavior, not high-quality tabular handling.
func fromXLSX(data []byte) (string, error) {
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("extract: xlsx open: %w", err)
	}
	defer f.Close()
	var b strings.Builder
	for _, sheet := range f.GetSheetList() {
		rows, err := f.GetRows(sheet)
		if err != nil {
			return "", fmt.Errorf("extract: xlsx rows: %w", err)
		}
		if len(rows) == 0 {
			continue
		}
		headers := rows[0]
		for _, row := range rows[1:] {
			for i, cell := range row {
				if cell == "" {
					continue
				}
				h := ""
				if i < len(headers) {
					h = headers[i]
				}
				b.WriteString(h + ": " + cell + "\n")
			}
		}
	}
	return b.String(), nil
}
