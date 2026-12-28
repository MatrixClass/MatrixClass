package core

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// ReadXLSX returns the first worksheet of an .xlsx workbook as rows of cell
// text. Only what the roster needs is read: values, inline and shared strings.
func ReadXLSX(data []byte) ([][]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("不是有效的 .xlsx 文件")
	}
	// shortcut: sheet files are picked by name, a workbook whose first sheet
	// is not xl/worksheets/sheet1.xml needs the workbook.xml rels mapping.
	var shared []byte
	var sheet []byte
	sheetName := ""
	for _, f := range zr.File {
		if f.Name == "xl/sharedStrings.xml" {
			shared = readZipFile(f)
		}
		if strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".xml") {
			if sheetName == "" || f.Name < sheetName {
				sheetName, sheet = f.Name, readZipFile(f)
			}
		}
	}
	if sheet == nil {
		return nil, errors.New("Excel 文件里没有工作表")
	}
	return xlsxRows(sheet, xlsxSharedStrings(shared))
}

func readZipFile(f *zip.File) []byte {
	rc, err := f.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()
	b, _ := io.ReadAll(rc)
	return b
}

func xlsxAttr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// xlsxSharedStrings reads the shared string table; phonetic runs (rPh) are
// skipped so furigana text is not appended to the value.
func xlsxSharedStrings(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	var out []string
	var cur strings.Builder
	inSI, phonetic := false, 0
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI, cur = true, strings.Builder{}
			case "rPh":
				phonetic++
			case "t":
				if inSI && phonetic == 0 {
					var s string
					if dec.DecodeElement(&s, &t) == nil {
						cur.WriteString(s)
					}
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				out = append(out, cur.String())
				inSI = false
			case "rPh":
				phonetic--
			}
		}
	}
	return out
}

type xlsxCell struct {
	T      string `xml:"t,attr"`
	V      string `xml:"v"`
	Inline string `xml:"is>t"`
}

func xlsxRows(sheet []byte, shared []string) ([][]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(sheet))
	var rows [][]string
	var row []string
	inRow := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				row, inRow = nil, true
			case "c":
				if !inRow {
					continue
				}
				var c xlsxCell
				if dec.DecodeElement(&c, &t) != nil {
					continue
				}
				col := xlsxColIndex(xlsxAttr(t, "r"))
				if col < 0 {
					col = len(row)
				}
				for len(row) <= col {
					row = append(row, "")
				}
				switch c.T {
				case "s":
					if i, err := strconv.Atoi(strings.TrimSpace(c.V)); err == nil && i >= 0 && i < len(shared) {
						row[col] = shared[i]
					}
				case "inlineStr":
					row[col] = c.Inline
				default:
					row[col] = strings.TrimSuffix(strings.TrimSpace(c.V), ".0")
				}
			}
		case xml.EndElement:
			if t.Name.Local == "row" && inRow {
				for len(row) > 0 && row[len(row)-1] == "" {
					row = row[:len(row)-1]
				}
				rows = append(rows, row)
				inRow = false
			}
		}
	}
	return rows, nil
}

// xlsxColIndex maps a cell reference such as "B2" to its 0-based column.
func xlsxColIndex(ref string) int {
	col := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			return col - 1
		}
		col = col*26 + int(r-'A') + 1
	}
	if col == 0 {
		return -1
	}
	return col - 1
}

// RosterFromRows turns worksheet rows (学号, 姓名, 班级, with or without a
// header row) into roster entries. A header row names the columns, so rows
// after it are read by name: an extra 序号 column or another column order
// does not shift the student number, name and class.
func RosterFromRows(rows [][]string) []RosterEntry {
	var text strings.Builder
	order := [3]int{-1, -1, -1} // 学号, 姓名, 班级 columns once a header named them
	byName := false
	for _, row := range rows {
		named := map[string]int{}
		for i, cell := range row {
			switch name := strings.TrimSpace(cell); name {
			case "学号", "姓名", "班级":
				named[name] = i
			}
		}
		if len(named) > 0 {
			if !byName {
				// Rows above the header are a title line, not students.
				text.Reset()
			}
			byName = true
			order = [3]int{-1, -1, -1}
			for k, key := range []string{"学号", "姓名", "班级"} {
				if i, ok := named[key]; ok {
					order[k] = i
				}
			}
			continue
		}
		if !byName {
			text.WriteString(strings.Join(row, ","))
			text.WriteString("\n")
			continue
		}
		cells := make([]string, 3)
		for k, i := range order {
			if i >= 0 && i < len(row) {
				cells[k] = row[i]
			}
		}
		text.WriteString(strings.Join(cells, ","))
		text.WriteString("\n")
	}
	return ParseRoster(text.String())
}

// RosterText renders entries in the settings text format, one per line.
func RosterText(entries []RosterEntry) string {
	var text strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&text, "%s,%s,%s\n", e.StudentNo, e.Name, e.ClassName)
	}
	return strings.TrimSpace(text.String())
}

// RosterTemplateXLSX is the Excel template teachers fill in: header row only,
// no sample students — the teacher types their own roster.
func RosterTemplateXLSX() []byte {
	data, err := WriteXLSX([][]string{
		{"学号", "姓名", "班级"},
	})
	if err != nil {
		return nil
	}
	return data
}

// WriteXLSX builds a single-sheet .xlsx whose cells are inline strings.
func WriteXLSX(rows [][]string) ([]byte, error) {
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for ri, row := range rows {
		fmt.Fprintf(&sheet, `<row r="%d">`, ri+1)
		for ci, cell := range row {
			fmt.Fprintf(&sheet, `<c r="%s%d" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, xlsxColName(ci), ri+1, xlsxEscape(cell))
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)

	const xmlHead = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`
	files := []struct{ name, body string }{
		{"[Content_Types].xml", xmlHead + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`},
		{"_rels/.rels", xmlHead + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", xmlHead + `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="班级名单" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", xmlHead + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`},
		{"xl/styles.xml", xmlHead + `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><fonts count="1"><font><sz val="11"/><name val="Calibri"/></font></fonts><fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills><borders count="1"><border/></borders><cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs><cellXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/></cellXfs></styleSheet>`},
		{"xl/worksheets/sheet1.xml", sheet.String()},
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f.name)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, f.body); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func xlsxColName(i int) string {
	name := ""
	for i++; i > 0; i = (i - 1) / 26 {
		name = string(rune('A'+(i-1)%26)) + name
	}
	return name
}

func xlsxEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
