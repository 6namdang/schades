package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
)

const markerArchiveLimit = 64 << 20
const markerMaxArchiveEntries = 512

type markerZIP struct {
	reader    *zip.Reader
	files     map[string]*zip.File
	remaining int64
	total     *int64
}

func openMarkerZIP(data []byte, total *int64) (*markerZIP, error) {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	if len(r.File) > markerMaxArchiveEntries {
		return nil, fmt.Errorf("%w: archive member count", errMarkerLimit)
	}
	z := &markerZIP{r, make(map[string]*zip.File, len(r.File)), markerArchiveLimit, total}
	for _, file := range r.File {
		if !file.Mode().IsRegular() || !validMarkerPath(file.Name) {
			continue
		}
		if z.files[file.Name] != nil {
			return nil, fmt.Errorf("duplicate archive member %q", file.Name)
		}
		z.files[file.Name] = file
	}
	return z, nil
}

func validMarkerPath(name string) bool {
	return name != "" && name != "." && !strings.HasPrefix(name, "/") && !strings.ContainsAny(name, "\\:\x00") &&
		path.Clean(name) == name && name != ".." && !strings.HasPrefix(name, "../")
}

func (z *markerZIP) read(name string) ([]byte, error) {
	f := z.files[name]
	if f == nil {
		return nil, fmt.Errorf("missing archive member %q", name)
	}
	limit := min(int64(markerFileLimit), z.remaining, *z.total)
	if f.UncompressedSize64 > uint64(limit) || limit <= 0 {
		return nil, fmt.Errorf("%w: expanded archive member %s", errMarkerLimit, name)
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := readMarkerBytes(r, limit)
	if err != nil {
		// Stop further decompression after a member violates declared limits.
		z.remaining, *z.total = 0, *z.total-limit
		return nil, err
	}
	z.remaining -= int64(len(data))
	*z.total -= int64(len(data))
	return data, nil
}

func (z *markerZIP) readXML(name string, v any) error {
	data, err := z.read(name)
	if err != nil {
		return err
	}
	return xml.Unmarshal(data, v)
}

type markerXLSXString struct {
	Text string `xml:"t"`
	Runs []struct {
		Text string `xml:"t"`
	} `xml:"r"`
}

func (s markerXLSXString) String() string {
	var b strings.Builder
	b.WriteString(s.Text)
	for _, run := range s.Runs {
		b.WriteString(run.Text)
	}
	return b.String()
}

func markerWorkbook(data []byte, budgetBytes *int64) ([]markerTable, error) {
	z, err := openMarkerZIP(data, budgetBytes)
	if err != nil {
		return nil, err
	}
	var workbook struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			ID   string `xml:"id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := z.readXML("xl/workbook.xml", &workbook); err != nil {
		return nil, err
	}
	var rels struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
			Mode   string `xml:"TargetMode,attr"`
			Type   string `xml:"Type,attr"`
		} `xml:"Relationship"`
	}
	if err := z.readXML("xl/_rels/workbook.xml.rels", &rels); err != nil {
		return nil, err
	}
	files := map[string]string{}
	stringsPart := "xl/sharedStrings.xml"
	for _, rel := range rels.Rels {
		if strings.EqualFold(rel.Mode, "external") {
			continue
		}
		target, absolute := strings.CutPrefix(rel.Target, "/")
		if !absolute {
			target = path.Join("xl", target)
		}
		if !validMarkerPath(target) {
			continue
		}
		files[rel.ID] = target
		if strings.HasSuffix(rel.Type, "/sharedStrings") {
			stringsPart = target
		}
	}
	var shared struct {
		Strings []markerXLSXString `xml:"si"`
	}
	if z.files[stringsPart] != nil {
		if err := z.readXML(stringsPart, &shared); err != nil {
			return nil, err
		}
	}
	if len(workbook.Sheets) == 0 {
		return nil, errors.New("workbook has no worksheets")
	}
	var tables []markerTable
	budget := markerMaxRows
	var failures []error
	for _, sheet := range workbook.Sheets {
		t := markerTable{name: sheet.Name}
		if markerMatrixName(sheet.Name) {
			t.reason = "worksheet name indicates raw counts or an expression matrix; not read"
		} else if budget <= 0 {
			t.reason = "workbook row limit reached; worksheet not read"
			failures = append(failures, errMarkerLimit)
		} else {
			t.rows, err = markerWorksheet(z, files[sheet.ID], shared.Strings, budget)
			if err != nil {
				t.reason = err.Error()
				failures = append(failures, fmt.Errorf("%s: %w", sheet.Name, err))
			}
			budget -= len(t.rows)
		}
		tables = append(tables, t)
	}
	return tables, errors.Join(failures...)
}

func markerWorksheet(z *markerZIP, filename string, shared []markerXLSXString, budget int) ([]markerTableRow, error) {
	var worksheet struct {
		Rows []struct {
			Number int `xml:"r,attr"`
			Cells  []struct {
				Ref     string           `xml:"r,attr"`
				Type    string           `xml:"t,attr"`
				Value   string           `xml:"v"`
				Inline  markerXLSXString `xml:"is"`
				Formula *string          `xml:"f"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := z.readXML(filename, &worksheet); err != nil {
		return nil, err
	}
	var rows []markerTableRow
	number := 0
	for _, row := range worksheet.Rows {
		if len(rows) >= budget || len(row.Cells) > markerMaxColumns {
			return rows, fmt.Errorf("%w: worksheet dimensions", errMarkerLimit)
		}
		if row.Number != 0 && row.Number <= number {
			return rows, fmt.Errorf("duplicate or out-of-order worksheet row %d", row.Number)
		}
		if row.Number > 0 {
			number = row.Number
		} else {
			number++
		}
		cells := make(map[string]string, len(row.Cells))
		lastColumn := -1
		for _, c := range row.Cells {
			col := ""
			if c.Ref == "" {
				col = markerColumn(lastColumn + 1)
				lastColumn++
			} else {
				col = strings.TrimRight(c.Ref, "0123456789")
				pos, err := strconv.Atoi(c.Ref[len(col):])
				if err != nil || pos != number {
					return rows, fmt.Errorf("cell %q does not match worksheet row %d", c.Ref, number)
				}
				lastColumn = 0
				for _, letter := range col {
					if letter < 'A' || letter > 'Z' || lastColumn >= markerMaxColumns {
						return rows, fmt.Errorf("invalid cell reference %q", c.Ref)
					}
					lastColumn = lastColumn*26 + int(letter-'A'+1)
				}
				lastColumn--
			}
			if lastColumn < 0 || lastColumn >= markerMaxColumns {
				return rows, fmt.Errorf("%w: worksheet column %q", errMarkerLimit, col)
			}
			if c.Formula != nil && c.Value == "" {
				// No cached result: do not evaluate formulas or use formulas as marker evidence.
				continue
			}
			value := c.Value
			switch c.Type {
			case "inlineStr":
				value = c.Inline.String()
			case "s":
				i, err := strconv.Atoi(value)
				if err != nil || i < 0 || i >= len(shared) {
					return rows, fmt.Errorf("invalid shared string in cell %s", c.Ref)
				}
				value = shared[i].String()
			case "e":
				continue
			}
			if value != "" {
				cells[col] = value
			}
		}
		rows = append(rows, markerTableRow{number, cells})
	}
	return rows, nil
}
