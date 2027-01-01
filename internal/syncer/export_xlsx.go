package syncer

import (
	"archive/zip"
	"bufio"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// XLSX (docs/spec/09 §1): the same columns as the CSV, in a workbook a spreadsheet opens directly. It is written by hand, as
// the smallest OOXML package that Excel, LibreOffice and Numbers open: the sheet is streamed into a zip entry row by row, so
// memory does not grow with the number of messages (EXP-6).

// metaHeader is the columns of the metadata formats (CSV and XLSX), in order. Columns 0 and 8 are numbers.
var metaHeader = []string{"id", "date", "received", "from_name", "from_address", "to", "subject", "folder", "size_bytes", "message_id", "tags"}

var metaNumeric = map[int]bool{0: true, 8: true}

// metaCells is what a message puts in those columns. The text cells are made safe against formulas (EXP-3).
func metaCells(r exportRow) []string {
	return []string{
		strconv.FormatInt(r.ID, 10), dateOf(r), r.ReceivedAt.UTC().Format(time.RFC3339), safeCell(r.FromName), safeCell(r.FromAddr),
		safeCell(strings.Join(r.To, "; ")), safeCell(r.Subject), safeCell(r.Mailbox), strconv.FormatInt(r.SizeBytes, 10), safeCell(r.MessageID), safeCell(strings.Join(r.Tags, "; ")),
	}
}

const (
	// xlsxMaxRows is the most rows a sheet can hold, less the header.
	xlsxMaxRows = 1_048_576 - 1
	// xlsxMaxCell is the most characters a cell can hold.
	xlsxMaxCell = 32_767
)

type xlsxExport struct {
	zw    *zip.Writer
	sheet io.Writer
	w     *bufio.Writer
	rows  int
}

func newXLSX(out io.Writer) (*xlsxExport, error) {
	zw := zip.NewWriter(out)
	static := []struct{ name, body string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
			`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>` +
			`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>` +
			`</Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
			`</Relationships>`},
		{"xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
			`<sheets><sheet name="Messages" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
			`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>` +
			`</Relationships>`},
		// Style 0 is the default; style 1 is the bold header.
		{"xl/styles.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
			`<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
			`<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts>` +
			`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
			`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
			`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
			`<cellXfs count="2"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/><xf numFmtId="0" fontId="1" fillId="0" borderId="0" xfId="0" applyFont="1"/></cellXfs>` +
			`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`},
	}
	for _, s := range static {
		w, err := zw.Create(s.name)
		if err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, s.body); err != nil {
			return nil, err
		}
	}
	sw, err := zw.Create("xl/worksheets/sheet1.xml")
	if err != nil {
		return nil, err
	}
	x := &xlsxExport{zw: zw, sheet: sw, w: bufio.NewWriterSize(sw, 64<<10)}
	widths := []int{10, 22, 22, 24, 30, 40, 50, 16, 12, 36, 24}
	x.w.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
		`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
		`<sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews><cols>`)
	for i, wd := range widths {
		fmt.Fprintf(x.w, `<col min="%d" max="%d" width="%d" customWidth="1"/>`, i+1, i+1, wd)
	}
	x.w.WriteString(`</cols><sheetData>`)
	if err := x.row(metaHeader, 1, true); err != nil {
		return nil, err
	}
	return x, nil
}

// colName is the spreadsheet name of a column: A to K here.
func colName(i int) string { return string(rune('A' + i)) }

// xlsxText makes a cell's text fit the format: valid XML characters only (the escaper replaces the rest) and at most 32,767.
func xlsxText(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if utf8.RuneCountInString(s) > xlsxMaxCell {
		s = string([]rune(s)[:xlsxMaxCell])
	}
	return s
}

func (x *xlsxExport) row(cells []string, n int, header bool) error {
	fmt.Fprintf(x.w, `<row r="%d">`, n)
	for i, c := range cells {
		ref := colName(i) + strconv.Itoa(n)
		switch {
		case !header && metaNumeric[i]:
			fmt.Fprintf(x.w, `<c r="%s"><v>%s</v></c>`, ref, c)
		case c == "":
			// an empty cell is left out
		default:
			style := ""
			if header {
				style = ` s="1"`
			}
			// An inline string is text and never a formula, whatever it starts with; safeCell has also quoted the risky ones (EXP-3).
			fmt.Fprintf(x.w, `<c r="%s"%s t="inlineStr"><is><t xml:space="preserve">`, ref, style)
			if err := xml.EscapeText(x.w, []byte(xlsxText(c))); err != nil {
				return err
			}
			x.w.WriteString(`</t></is></c>`)
		}
	}
	_, err := x.w.WriteString(`</row>`)
	return err
}

func (x *xlsxExport) add(r exportRow, _ []byte) error {
	if x.rows >= xlsxMaxRows {
		return errors.New("syncer: more rows than a sheet can hold")
	}
	x.rows++
	return x.row(metaCells(r), x.rows+1, false)
}

func (x *xlsxExport) close() error {
	fmt.Fprintf(x.w, `</sheetData><autoFilter ref="A1:%s%d"/></worksheet>`, colName(len(metaHeader)-1), x.rows+1)
	if err := x.w.Flush(); err != nil {
		return err
	}
	return x.zw.Close()
}
