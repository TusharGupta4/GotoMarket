package collect

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// readXLSXFirstSheet reads sheet1 (or the first worksheet) of a simple .xlsx workbook
// into a dense [][]string table using only the Go standard library.
func readXLSXFirstSheet(r io.Reader) ([][]string, error) {
	if r == nil {
		return nil, fmt.Errorf("ref_list: nil xlsx reader")
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("ref_list: xlsx read: %w", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, fmt.Errorf("ref_list: xlsx zip: %w", err)
	}
	shared, err := readXLSXSharedStrings(zr)
	if err != nil {
		return nil, err
	}
	sheetName := firstWorksheetPath(zr)
	if sheetName == "" {
		return nil, fmt.Errorf("ref_list: xlsx: no worksheet found")
	}
	f, err := zr.Open(sheetName)
	if err != nil {
		return nil, fmt.Errorf("ref_list: xlsx sheet: %w", err)
	}
	defer f.Close()
	return parseXLSXSheet(f, shared)
}

func firstWorksheetPath(zr *zip.Reader) string {
	var sheets []string
	for _, f := range zr.File {
		name := f.Name
		if strings.HasPrefix(name, "xl/worksheets/sheet") && strings.HasSuffix(name, ".xml") {
			sheets = append(sheets, name)
		}
	}
	if len(sheets) == 0 {
		return ""
	}
	// Prefer sheet1.xml when present.
	for _, s := range sheets {
		if strings.HasSuffix(s, "/sheet1.xml") || s == "xl/worksheets/sheet1.xml" {
			return s
		}
	}
	return sheets[0]
}

type xlsxSST struct {
	Items []xlsxSI `xml:"si"`
}

type xlsxSI struct {
	T string   `xml:"t"`
	R []xlsxR  `xml:"r"`
}

type xlsxR struct {
	T string `xml:"t"`
}

func readXLSXSharedStrings(zr *zip.Reader) ([]string, error) {
	var f *zip.File
	for _, zf := range zr.File {
		if zf.Name == "xl/sharedStrings.xml" {
			f = zf
			break
		}
	}
	if f == nil {
		return nil, nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("ref_list: xlsx sharedStrings: %w", err)
	}
	defer rc.Close()
	var sst xlsxSST
	if err := xml.NewDecoder(rc).Decode(&sst); err != nil {
		return nil, fmt.Errorf("ref_list: xlsx sharedStrings xml: %w", err)
	}
	out := make([]string, 0, len(sst.Items))
	for _, si := range sst.Items {
		if si.T != "" {
			out = append(out, si.T)
			continue
		}
		var b strings.Builder
		for _, r := range si.R {
			b.WriteString(r.T)
		}
		out = append(out, b.String())
	}
	return out, nil
}

type xlsxSheetData struct {
	Rows []xlsxRow `xml:"sheetData>row"`
}

type xlsxRow struct {
	Cells []xlsxCell `xml:"c"`
}

type xlsxCell struct {
	R string `xml:"r,attr"`
	T string `xml:"t,attr"`
	V string `xml:"v"`
}

func parseXLSXSheet(r io.Reader, shared []string) ([][]string, error) {
	var sheet xlsxSheetData
	if err := xml.NewDecoder(r).Decode(&sheet); err != nil {
		return nil, fmt.Errorf("ref_list: xlsx sheet xml: %w", err)
	}
	out := make([][]string, 0, len(sheet.Rows))
	for _, row := range sheet.Rows {
		if len(row.Cells) == 0 {
			continue
		}
		maxCol := 0
		vals := map[int]string{}
		for _, c := range row.Cells {
			col := xlsxColIndex(c.R)
			if col < 0 {
				continue
			}
			if col > maxCol {
				maxCol = col
			}
			vals[col] = xlsxCellValue(c, shared)
		}
		line := make([]string, maxCol+1)
		for i := 0; i <= maxCol; i++ {
			line[i] = vals[i]
		}
		// Skip fully empty rows.
		empty := true
		for _, v := range line {
			if strings.TrimSpace(v) != "" {
				empty = false
				break
			}
		}
		if empty {
			continue
		}
		out = append(out, line)
	}
	return out, nil
}

func xlsxCellValue(c xlsxCell, shared []string) string {
	switch c.T {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(c.V))
		if err != nil || i < 0 || i >= len(shared) {
			return c.V
		}
		return shared[i]
	case "inlineStr":
		return c.V
	default:
		return c.V
	}
}

// xlsxColIndex parses A1-style refs to a 0-based column index ("C12" → 2).
func xlsxColIndex(ref string) int {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return -1
	}
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		n = n*26 + int(r-'A'+1)
	}
	if n == 0 {
		return -1
	}
	return n - 1
}
