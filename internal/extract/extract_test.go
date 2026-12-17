package extract_test

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"github.com/example/knowledge-assistant/internal/extract"
	"github.com/xuri/excelize/v2"
)

func TestFromBytes_XLSX(t *testing.T) {
	f := excelize.NewFile()
	_ = f.SetCellValue("Sheet1", "A1", "Team")
	_ = f.SetCellValue("Sheet1", "B1", "Owner")
	_ = f.SetCellValue("Sheet1", "A2", "Coupa")
	_ = f.SetCellValue("Sheet1", "B2", "Alex")
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	got, err := extract.FromBytes("report.xlsx", buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Coupa") || !strings.Contains(got, "Alex") {
		t.Fatalf("xlsx text missing cell values: %q", got)
	}
}

func TestFromBytes_DOCX(t *testing.T) {
	data := makeDocx(t, "Invoice resend runbook", "Retry from the Coupa queue.")
	got, err := extract.FromBytes("runbook.docx", data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "Invoice resend runbook") || !strings.Contains(got, "Coupa queue") {
		t.Fatalf("docx text missing paragraphs: %q", got)
	}
}

// A Word table's <w:tbl>/<w:tblPr>/<w:tr>/<w:tc> tags all start with "<w:t";
// a pattern that matched them pasted raw table XML into the indexed text
// (73% of a real leave-policy upload), and the upload stopped being retrievable.
func TestFromBytes_DOCXTableKeepsOnlyText(t *testing.T) {
	table := `</w:t></w:r></w:p><w:tbl><w:tblPr><w:tblW w:w="0"/></w:tblPr>` +
		`<w:tr><w:tc><w:tcPr/><w:p><w:r><w:t xml:space="preserve">60 hrs</w:t></w:r></w:p></w:tc></w:tr>` +
		`</w:tbl><w:p><w:r><w:t>`
	data := makeDocx(t, "Carryover"+table+"Sick leave")
	got, err := extract.FromBytes("policy.docx", data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "<") || !strings.Contains(got, "60 hrs") || !strings.Contains(got, "Sick leave") {
		t.Fatalf("docx table text wrong: %q", got)
	}
}

func TestSupported_OfficeFormats(t *testing.T) {
	for _, n := range []string{"a.docx", "b.xlsx"} {
		if !extract.Supported(n) {
			t.Errorf("Supported(%q) = false, want true", n)
		}
	}
}

// makeDocx builds the minimal OOXML zip that FromBytes needs: a
// word/document.xml with each argument as its own <w:p><w:t> paragraph.
func makeDocx(t *testing.T, paras ...string) []byte {
	t.Helper()
	var body strings.Builder
	for _, p := range paras {
		body.WriteString("<w:p><w:r><w:t>" + p + "</w:t></w:r></w:p>")
	}
	return makeDocxXML(t, body.String(), "")
}

// makeDocxXML zips a document.xml body and, when styles is set, a styles.xml.
func makeDocxXML(t *testing.T, body, styles string) []byte {
	t.Helper()
	files := map[string]string{
		"word/document.xml": `<?xml version="1.0"?><w:document xmlns:w="x"><w:body>` + body + `</w:body></w:document>`,
	}
	if styles != "" {
		files["word/styles.xml"] = `<?xml version="1.0"?><w:styles xmlns:w="x">` + styles + `</w:styles>`
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func para(style, text string) string {
	ppr := ""
	if style != "" {
		ppr = `<w:pPr><w:pStyle w:val="` + style + `"/></w:pPr>`
	}
	return `<w:p>` + ppr + `<w:r><w:t>` + text + `</w:t></w:r></w:p>`
}

// Flattened to one line, a whole policy was one heading-less section, so its
// chunks were fixed-size windows cut mid-topic and every citation read
// "Enterprise_Leave_Policy_2027.docx" with no section. Headings, list items
// and table rows now survive as markdown lines the chunker splits on.
func TestFromBytes_DOCXKeepsStructure(t *testing.T) {
	cell := func(s string) string { return `<w:tc><w:tcPr/>` + para("", s) + `</w:tc>` }
	list := `<w:p><w:pPr><w:pStyle w:val="ListParagraph"/><w:numPr><w:numId w:val="1"/></w:numPr></w:pPr>` +
		`<w:r><w:t>Single PTO bank</w:t></w:r></w:p>`
	body := para("Title", "Leave Policy 2027") +
		para("", "Owner: HR &amp; Rewards") +
		para("Heading1", "1. Purpose") +
		para("", "Applies to all employees.") +
		para("Heading2", "Changes") +
		list +
		`<w:tbl><w:tblPr/><w:tr>` + cell("Tier") + cell("Carryover") + `</w:tr>` +
		`<w:tr>` + cell("3 to 7 years") + cell("60 hrs") + `</w:tr></w:tbl>` +
		para("Berschrift1", "Kontakt") +
		para("Heading1", "")
	// A non-English Word names its style ids in its own language; styles.xml
	// still carries the built-in "heading 1" name.
	styles := `<w:style w:type="paragraph" w:styleId="Berschrift1"><w:name w:val="heading 1"/></w:style>`

	got, err := extract.FromBytes("policy.docx", makeDocxXML(t, body, styles))
	if err != nil {
		t.Fatal(err)
	}
	want := "## Leave Policy 2027\n" +
		"Owner: HR & Rewards\n" +
		"\n## 1. Purpose\n" +
		"Applies to all employees.\n" +
		"\n### Changes\n" +
		"- Single PTO bank\n" +
		"Tier | Carryover\n" +
		"3 to 7 years | 60 hrs\n" +
		"\n## Kontakt\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
