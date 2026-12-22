package main

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
)

// These bindings are versioned with the claim ruleset. A supplement binding
// applies to a reviewed file, not to other papers with similarly named tabs.
type claimSheetBinding struct {
	SourceName, Digest, Table, CellType, Tissue, Analysis string
	Headers                                               []string
}

func reviewedSheets(pmid string) []claimSheetBinding {
	if pmid != "31915294" {
		return nil
	}
	base := claimSheetBinding{
		SourceName: "pnas.1916820117.sd07.xlsx",
		Digest:     "219f5ecc7219c110a19748e8c2339cf18fe9a2022425c854472b4d10423fbef3",
		Tissue:     "midgut",
		Analysis:   "integrated atlas ROC marker table (Dataset S7)",
		Headers:    []string{"gene", "myAUC", "avg_diff", "power", "pct.1", "pct.2"},
	}
	// Published assignments in Dataset S2, technology sheet. The unidentified
	// workbook tabs unk1 and unk2 are deliberately not bound.
	labels := []string{"cardia", "ISC/EB", "AstA-EE", "NPF-EE", "AstC-EE", "dEC",
		"aEC1", "aEC2", "aEC3", "aEC4", "mEC", "copper and iron", "LFC",
		"pEC1", "pEC2", "pEC3", "EC-like1", "EC-like2", "EC-like3", "others"}
	out := make([]claimSheetBinding, 0, len(labels))
	for _, label := range labels {
		b := base
		b.CellType, b.Table = label, label
		switch label {
		case "ISC/EB":
			b.Table = "ISCEB"
		case "copper and iron":
			b.Table = "copper&iron"
		}
		out = append(out, b)
	}
	return out
}

func reviewedTableContext(pmid string, source markerSource, table markerCluster) map[string]string {
	var analysis string
	if pmid == "31915294" {
		switch {
		case source.Name == "pnas.1916820117.sd02.xlsx" && table.Table == "technology" &&
			source.SHA256 == "c410175c9a2df3f4a4ef574316e08fc42ceaed0b7ba68031a5af13cf71e40d6d":
			analysis = "integrated atlas identity table (Dataset S2)"
		case source.Name == "pnas.1916820117.sd06.csv" &&
			source.SHA256 == "803da0335edcd278f0e309112d899c169189fb19972c4c91da1e61135788324c":
			analysis = "10x-only Wilcoxon comparison (Dataset S6)"
		}
	}
	if analysis == "" {
		return table.Context
	}
	context := maps.Clone(table.Context)
	if context == nil {
		context = map[string]string{}
	}
	context["tissue"], context["analysis"] = "midgut", analysis
	return context
}

type claimObservedTable struct {
	source string
	table  markerTable
}

func boundSheetClaims(pmid string, source markerSource, table markerTable, binding claimSheetBinding) ([]markerClaim, error) {
	if source.Name != binding.SourceName || source.SHA256 != binding.Digest || source.Status != "read" ||
		table.name != binding.Table || table.reason != "" || len(table.rows) < 2 {
		return nil, fmt.Errorf("%s / %s: reviewed file version or readable sheet not available", binding.SourceName, binding.Table)
	}
	header := table.rows[0]
	for i, field := range binding.Headers {
		if header.Cells[markerColumn(i)] != field {
			return nil, fmt.Errorf("%s / %s: marker table schema changed", binding.SourceName, binding.Table)
		}
	}
	context := map[string]string{"tissue": binding.Tissue, "analysis": binding.Analysis}
	claims := make([]markerClaim, 0, len(table.rows)-1)
	for _, row := range table.rows[1:] {
		v := row.Cells["A"]
		genes := claimGenes(v, false)
		if len(genes) != 1 {
			return nil, fmt.Errorf("%s / %s: invalid gene in row %d", binding.SourceName, binding.Table, row.Row)
		}
		values := make(map[string]string, len(binding.Headers)-1)
		for i, field := range binding.Headers[1:] {
			raw := row.Cells[markerColumn(i+1)]
			n, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, fmt.Errorf("%s / %s: invalid statistic %s in row %d", binding.SourceName, binding.Table, field, row.Row)
			}
			values[field] = raw
		}
		claims = append(claims, finalizeClaim(markerClaim{
			PMID: pmid, CellType: binding.CellType, Gene: genes[0], Kind: claimStatistical,
			Context: context, Values: values,
			Evidence: claimEvidence{
				SourceID: source.ID, URL: source.URL, SHA256: source.SHA256, Table: table.name,
				Row: row.Row, Column: "A", Field: "gene", Quote: v,
				Mapping: fmt.Sprintf("reviewed tab %q to published label %q; %s", binding.Table, binding.CellType, binding.Analysis),
			},
		}))
	}
	return claims, nil
}

func reviewedSheetClaims(p *markerPacket, observed []claimObservedTable, bindings []claimSheetBinding, cluster string) ([]markerClaim, []string) {
	var claims []markerClaim
	var warnings []string
	for _, binding := range bindings {
		if cluster != "" && cluster != binding.CellType {
			continue
		}
		var failure error
		found := false
		for _, obs := range observed {
			src, ok := claimSource(p.Sources, obs.source)
			if !ok || src.Name != binding.SourceName || obs.table.name != binding.Table {
				continue
			}
			var rows []markerClaim
			rows, failure = boundSheetClaims(p.PMID, src, obs.table, binding)
			if failure == nil {
				found = true
				claims = append(claims, rows...)
				break
			}
		}
		if failure != nil {
			warnings = append(warnings, failure.Error())
		} else if !found {
			warnings = append(warnings, fmt.Sprintf("%s / %s: reviewed table unavailable", binding.SourceName, binding.Table))
		}
	}
	return claims, warnings
}

func reviewedPassageClaims(p *markerPacket) ([]markerClaim, string) {
	if p.PMID != "37319212" || (p.Cluster != "" && p.Cluster != "indirect flight muscle") {
		return nil, ""
	}
	const n = "The gene, Nlg1, which was used as a marker gene to annotate the indirect flight muscle, showed a dramatic decrease with age, similar to a number of other young marker genes (Fig. 5D and fig. S6A)."
	const ch = "Meanwhile, many other genes’ transcripts, like Chchd2, began to appear in this cell type with aging."
	for _, passage := range p.Passages {
		src, ok := claimSource(p.Sources, passage.Source)
		if !ok || src.Kind != "article" || p.PMCID != "PMC10829769" ||
			!slices.Contains(passage.Section, "Comprehensive Aging Features") ||
			!strings.Contains(strings.Join(strings.Fields(passage.Text), " "), n+" "+ch) {
			continue
		}
		ev := claimEvidence{SourceID: src.ID, URL: src.URL, SHA256: src.SHA256,
			Section: passage.Section, Anchor: passage.Anchor, Paragraph: passage.Paragraph, Quote: n}
		claim := func(kind, gene, relation, quote string, context map[string]string) markerClaim {
			evidence := ev
			evidence.Quote = quote
			return finalizeClaim(markerClaim{PMID: p.PMID, CellType: "indirect flight muscle", Kind: kind,
				Gene: gene, Relation: relation, Context: context, Partial: true, Evidence: evidence})
		}
		comparison := map[string]string{"comparison": "old vs young", "factor": "aging"}
		return []markerClaim{
			claim(claimIdentification, "Nlg1", "", n, map[string]string{"stage": "young"}),
			claim(claimExpression, "Nlg1", "decreased", n, comparison),
			claim(claimExpression, "Chchd2", "appeared", n+" "+ch, comparison),
		}, ""
	}
	return nil, "reviewed AFCA aging passage unavailable or changed; no direction-of-change claim emitted"
}
