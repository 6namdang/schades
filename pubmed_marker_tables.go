package main

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

const markerMaxColumns = 256
const markerMaxRows = 25_000

type markerTable struct {
	name, anchor, caption string
	section               []string
	rows                  []markerTableRow
	reason                string
}

type markerTableRow struct {
	Row   int               `json:"row"`
	Cells map[string]string `json:"cells"`
}

type markerReview struct {
	Source   string           `json:"source_id"`
	Table    string           `json:"sheet_or_table"`
	Section  []string         `json:"section,omitempty"`
	Anchor   string           `json:"anchor,omitempty"`
	Caption  string           `json:"caption,omitempty"`
	Reason   string           `json:"reason"`
	RowCount int              `json:"row_count"`
	Rows     []markerTableRow `json:"rows,omitempty"`
}

type markerEvidence struct {
	Row     int               `json:"row"`
	Column  string            `json:"column"`
	Header  string            `json:"header"`
	Value   string            `json:"value"`
	Values  map[string]string `json:"reported_values,omitempty"`
	Cells   map[string]string `json:"source_cells"`
	Partial bool              `json:"partial,omitempty"`
}

type markerCluster struct {
	CellType       string            `json:"cell_type"`
	Context        map[string]string `json:"context,omitempty"`
	Source         string            `json:"source_id"`
	Table          string            `json:"sheet_or_table"`
	Section        []string          `json:"section,omitempty"`
	Anchor         string            `json:"anchor,omitempty"`
	Caption        string            `json:"caption,omitempty"`
	Headers        map[string]string `json:"headers"`
	HeaderRow      int               `json:"header_row"`
	Identification []markerEvidence  `json:"identification_markers"`
	Enriched       []markerEvidence  `json:"enriched_genes"`
	Statistical    []markerEvidence  `json:"statistical_markers"`
	Computed       []markerEvidence  `json:"computed_marker_lists,omitempty"`
}

func markerColumn(i int) string {
	var s string
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('A'+(i-1)%26)) + s
	}
	return s
}

func markerInlineTable(node *markerXML, name string, section []string, anchor string) markerTable {
	t := markerTable{name: name, section: section, anchor: anchor, caption: node.child("caption").plain()}
	row := 0
	node.child("table").descendants(func(n *markerXML) bool {
		if n.name != "tr" {
			return true
		}
		row++
		cells := map[string]string{}
		col := 0
		for _, c := range n.children {
			if c.name != "td" && c.name != "th" {
				continue
			}
			if (c.attr("colspan") != "" && c.attr("colspan") != "1") || (c.attr("rowspan") != "" && c.attr("rowspan") != "1") {
				t.reason = "row or column spans require manual interpretation"
			}
			if col >= markerMaxColumns {
				t.reason = "table exceeds the column limit"
				break
			}
			cells[markerColumn(col)] = c.plain()
			col++
		}
		if len(t.rows) >= markerMaxRows {
			t.reason = "table exceeds the row limit"
		} else {
			t.rows = append(t.rows, markerTableRow{row, cells})
		}
		return false
	})
	return t
}

func markerDelimited(name string, data []byte) (markerTable, error) {
	t := markerTable{name: name}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return t, errors.New("expected UTF-8 delimited text")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	start := bytes.ToLower(bytes.TrimSpace(data))
	if bytes.HasPrefix(start, []byte("<html")) || bytes.HasPrefix(start, []byte("<!doctype")) || bytes.HasPrefix(start, []byte("<?xml")) {
		return t, errors.New("response is not a delimited table")
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	if strings.EqualFold(path.Ext(name), ".tsv") {
		r.Comma = '\t'
	}
	for {
		fields, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return t, err
		}
		if len(t.rows) >= markerMaxRows || len(fields) > markerMaxColumns {
			return t, fmt.Errorf("%w: delimited table dimensions", errMarkerLimit)
		}
		cells := make(map[string]string, len(fields))
		for i, value := range fields {
			cells[markerColumn(i)] = value
		}
		line, _ := r.FieldPos(0)
		t.rows = append(t.rows, markerTableRow{line, cells})
	}
	if len(t.rows) == 0 {
		return t, errors.New("empty delimited table")
	}
	return t, nil
}

type markerSchema struct {
	label, assign, enriched, gene string
	context, stats, computed      []string
	labelPriority                 int
}

func classifyMarkerHeader(cells map[string]string) markerSchema {
	var s markerSchema
	label := func(col string, priority int) {
		if priority > s.labelPriority {
			s.label, s.labelPriority = col, priority
		}
	}
	for i := range markerMaxColumns {
		col := markerColumn(i)
		switch strings.Join(strings.Fields(strings.ToLower(cells[col])), " ") {
		case "target cell type":
			label(col, 5)
		case "target cluster":
			label(col, 4)
		case "cell type", "cell_type", "cell type name", "cell-type", "celltype", "annotation":
			label(col, 3)
		case "cluster name", "cluster_name":
			label(col, 2)
		case "cluster":
			label(col, 1)
		case "markers used for identity", "identification markers", "curators markers", "curator markers", "annotation markers":
			s.assign = col
		case "enriched genes":
			s.enriched = col
		case "top computed markers", "top computed markers (no cr, no cg)":
			s.computed = append(s.computed, col)
		case "gene", "gene symbol", "gene_symbol", "gene name":
			if s.gene == "" {
				s.gene = col
			}
		case "logfc", "log2fc", "avg_logfc", "avg_log2fc", "avg log fc", "avg_diff", "myauc", "auc", "p_val", "p_val_adj", "pvalue", "p value", "p.value", "padj", "adjusted p-value", "fdr":
			s.stats = append(s.stats, col)
		case "tissue", "condition", "technology", "assay", "analysis", "contrast", "comparison", "reference cluster", "reference cell type", "sample", "sample id", "stage", "sex":
			s.context = append(s.context, col)
		}
	}
	// Some author composition tables have an unlabeled first column
	// followed by counts and an explicitly named identity-marker column.
	if s.label == "" && s.assign != "" && cells["A"] == "" &&
		strings.EqualFold(strings.TrimSpace(cells[s.assign]), "markers used for identity") {
		s.label = "A"
	}
	return s
}

func (s markerSchema) scoped() bool {
	return s.label != "" && (s.assign != "" || s.enriched != "" || len(s.computed) > 0 || (s.gene != "" && len(s.stats) != 0))
}

func (p *markerPacket) addTable(source string, table markerTable) {
	if p.observeTable != nil {
		p.observeTable(source, table)
	}
	var schema markerSchema
	var head map[string]string
	var start int
	for i, r := range table.rows {
		if i >= 20 {
			break
		}
		s := classifyMarkerHeader(r.Cells)
		if s.scoped() {
			schema, head, start = s, r.Cells, i+1
			break
		}
	}
	if head == nil || table.reason != "" {
		reason := table.reason
		if reason == "" {
			reason = "no explicit label and marker schema recognized; sheet names and nearby text do not establish cell identity"
		}
		rows := table.rows
		if len(rows) > p.reviewRows {
			rows = rows[:p.reviewRows]
			reason += fmt.Sprintf("; included %d of %d raw rows", len(rows), len(table.rows))
		}
		p.Review = append(p.Review, markerReview{source, table.name, table.section, table.anchor, table.caption, reason, len(table.rows), rows})
		return
	}
	index := map[string]int{}
	for _, row := range table.rows[start:] {
		label := strings.TrimSpace(row.Cells[schema.label])
		if label == "" || strings.EqualFold(label, "total") || (p.Cluster != "" && p.Cluster != label) {
			continue
		}
		context := map[string]string{}
		key := strconv.Quote(label)
		for _, col := range schema.context {
			if value := row.Cells[col]; strings.TrimSpace(value) != "" {
				context[head[col]] = value
			}
			key += "/" + strconv.Quote(row.Cells[col])
		}
		value := func(col string) string {
			v := strings.TrimSpace(row.Cells[col])
			switch v {
			case "NA", "N/A", "-", "None", "none":
				return ""
			}
			return v
		}
		var computed []string
		for _, col := range schema.computed {
			if value(col) != "" {
				computed = append(computed, col)
			}
		}
		stat := schema.gene != "" && len(schema.stats) != 0 && value(schema.gene) != ""
		if stat {
			stat = false
			for _, col := range schema.stats {
				if _, err := strconv.ParseFloat(value(col), 64); err == nil {
					stat = true
					break
				}
			}
		}
		if value(schema.assign) == "" && value(schema.enriched) == "" && len(computed) == 0 && !stat {
			continue
		}
		i, exists := index[key]
		if !exists {
			i = len(p.Clusters)
			index[key] = i
			p.Clusters = append(p.Clusters, markerCluster{
				CellType: label, Context: context, Source: source, Table: table.name,
				Section: table.section, Anchor: table.anchor, Caption: table.caption, Headers: head, HeaderRow: table.rows[start-1].Row,
				Identification: []markerEvidence{}, Enriched: []markerEvidence{}, Statistical: []markerEvidence{},
			})
		}
		c := &p.Clusters[i]
		entry := func(col string) markerEvidence {
			return markerEvidence{Row: row.Row, Column: col, Header: head[col], Value: row.Cells[col], Cells: row.Cells, Partial: markerOpenEnded(row.Cells[col])}
		}
		if value(schema.assign) != "" {
			c.Identification = append(c.Identification, entry(schema.assign))
		}
		if value(schema.enriched) != "" {
			c.Enriched = append(c.Enriched, entry(schema.enriched))
		}
		for _, col := range computed {
			c.Computed = append(c.Computed, entry(col))
		}
		if stat {
			e := entry(schema.gene)
			e.Values = make(map[string]string, len(head))
			for j := range markerMaxColumns {
				col := markerColumn(j)
				if name := head[col]; name != "" && row.Cells[col] != "" {
					e.Values[name] = row.Cells[col]
				}
			}
			c.Statistical = append(c.Statistical, e)
		}
	}
}
