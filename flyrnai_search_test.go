package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const flyCatalog = `<table id="marker_data_table"><thead><tr>
<th>paper title</th><th>pubmed id</th><th>pubmed date</th><th>dataset id</th>
<th>species</th><th>subset name</th><th>tissue_type</th><th>treatment</th><th>cluster counts</th><th></th>
</tr></thead><tbody>
<tr><td>The Cellular Diversity and Transcription Factor Code of Drosophila Enteroendocrine Cells</td>
<td>31851941</td><td>2019 Dec 17</td><td>4</td><td>Drosophila</td><td>WT</td><td>Intestine</td><td>-</td><td>11</td>
<td><a href="/tools/single_cell/web/show_markers/4">details</a></td></tr>
<tr><td>A cell atlas of the adult Drosophila midgut.</td>
<td>31915294</td><td>2020 Jan 21</td><td>8</td><td>Drosophila</td><td>WT</td><td>Intestine</td><td>-</td><td>22</td>
<td><a href="/tools/single_cell/web/show_markers/8">details</a></td></tr>
<tr><td>FCA Data</td><td>35239393</td><td>2020 July 7</td><td>127</td><td>Drosophila</td><td>mixed</td><td>Intestine</td><td>-</td><td>23</td>
<td><a href="/tools/single_cell/web/show_markers/127">details</a></td></tr>
<tr><td>FCA Data</td><td>35239393</td><td>2020 July 7</td><td>128</td><td>Drosophila</td><td>mixed</td><td>Haltere</td><td>-</td><td>8</td>
<td><a href="/tools/single_cell/web/show_markers/128">details</a></td></tr>
<tr><td>FCA Data</td><td>35239393</td><td>2020 July 7</td><td>122</td><td>Drosophila</td><td>mixed</td><td>whole body</td><td>-</td><td>252</td>
<td><a href="/tools/single_cell/web/show_markers/122">details</a></td></tr>
<tr><td>A single-cell survey of the small intestinal epithelium</td>
<td>29144463</td><td>2017 Nov 16</td><td>111</td><td>Mouse</td><td>all</td><td>Intestine</td><td>-</td><td>12</td>
<td><a href="/tools/single_cell/web/show_markers/111">details</a></td></tr>
<tr><td>A Single-Cell Transcriptome Atlas of the Aging Drosophila Brain.</td>
<td>29909982</td><td>2018 Aug 9</td><td>65</td><td>Drosophila</td><td>age_30</td><td>Brain</td><td>-</td><td>87</td>
<td><a href="/tools/single_cell/web/show_markers/65">details</a></td></tr>
</tbody></table>`

func flyMeta(title, tissue, ontology, stage, subset, pmid string) string {
	return `<h3>Dataset: ` + title + `</h3><ul>
<li>tissue: ` + tissue + `</li><li>ontology: ` + ontology + `</li><li>stage: ` + stage + `</li>
<li>pmid: ` + pmid + `</li><li>subset name: ` + subset + `</li></ul>`
}

func flyOneCluster(id, cluster, name, gene string) (string, string) {
	index := flyMeta("dataset "+id, "Intestine", "Midgut", "Adult", "WT", "1") + `<br> Rows:1 <br>
<table id="marker_results"><thead><tr><th>dataset id</th><th>cluster id</th><th>cluster name</th>
<th>cell type name</th><th>sample id</th></tr><th></th></thead><tbody>
<tr><td>` + id + `</td><td>` + cluster + `</td><td>` + name + `</td><td></td><td>sample</td>
<td><a href="/tools/single_cell/web/show_markers_table/` + id + `/` + cluster + `/NULL">Details</a></td></tr>
</tbody></table>`
	table := `<br> Rows:1 <br>
<table id="marker_results"><thead><tr><th>dataset id</th><th>cluster id</th><th>cluster name</th>
<th>cell type name</th><th>sample id</th><th>gene symbol</th><th>entrez geneid</th>
<th>species specific geneid</th><th><div>avg log fc (?)</div></th>
<th>pct 1</th><th>pct 2</th><th>p value</th><th>padj</th></tr></thead><tbody>
<tr><td>` + id + `</td><td>` + cluster + `</td><td>` + name + `</td><td></td><td>sample</td>
<td>` + gene + `</td><td>1</td><td>FBgn1</td><td>2.5</td><td></td><td></td><td></td><td>0.01</td></tr>
</tbody></table>`
	return index, table
}

func flySearchFixture() flyTransport {
	pages := flyTransport{flyTestRoot + "marker_home/": flyCatalog}
	add := func(id, title, tissue, ontology, stage, subset, pmid, cluster, name, gene string) {
		index, table := flyOneCluster(id, cluster, name, gene)
		pages[flyTestRoot+"show_markers/"+id] = flyMeta(title, tissue, ontology, stage, subset, pmid) + index[strings.Index(index, "<br> Rows:1"):]
		pages[flyTestRoot+"show_markers_table/"+id+"/"+cluster+"/NULL"] = table
	}
	add("4", "The Cellular Diversity and Transcription Factor Code of Drosophila Enteroendocrine Cells", "Intestine", "Midgut", "Adult", "WT", "31851941", "1", "enteroendocrine cell", "pros")
	add("8", "A cell atlas of the adult Drosophila midgut.", "Intestine", "Midgut", "", "WT", "31915294", "0", "ISC/EB", "Dl")
	add("127", "FCA Data", "Intestine", "Intestine", "Adult", "mixed", "35239393", "29", "intestinal stem cell", "esg")
	add("128", "FCA Data", "Haltere", "Haltere", "Adult", "mixed", "35239393", "1", "epithelial cell", "nub")
	add("122", "FCA Data", "whole body", "whole body", "Adult", "mixed", "35239393", "1", "fat cell", "apolpp")
	add("111", "A single-cell survey of the small intestinal epithelium", "Intestine", "Intestine", "", "all", "29144463", "1", "enterocyte", "Apoa1")
	add("65", "A Single-Cell Transcriptome Atlas of the Aging Drosophila Brain.", "Brain", "Brain", "", "age_30", "29909982", "10", "Astrocyte-like", "repo")
	return pages
}

func decodeFlySearch(t *testing.T, out string) map[string]any {
	t.Helper()
	var data map[string]any
	if err := json.Unmarshal([]byte(out), &data); err != nil {
		t.Fatal(out, err)
	}
	return data
}

func flyResultIDs(data map[string]any) []string {
	var ids []string
	for _, row := range data["results"].([]any) {
		ids = append(ids, row.(map[string]any)["dataset_id"].(string))
	}
	return ids
}

func TestFlyRNAiSearchPrefersSpecificStudyAfterDroppingSex(t *testing.T) {
	pages := flySearchFixture()
	delete(pages, flyTestRoot+"show_markers/127")
	delete(pages, flyTestRoot+"show_markers_table/127/29/NULL")
	code, out, stderr := pages.run("--species", "Drosophila melanogaster", "--tissue", "midgut", "--stage", "adult", "--sex", "female", "--top", "1")
	if code != 0 {
		t.Fatal(stderr)
	}
	data := decodeFlySearch(t, out)
	if data["fallback"] != false || strings.Join(flyResultIDs(data), ",") != "4,8" {
		t.Fatal(out)
	}
	if strings.Join(toStrings(data["relaxed"]), ",") != "sex" {
		t.Fatal(out)
	}
	refs := data["references"].([]any)
	if len(refs) != 1 || refs[0].(map[string]any)["dataset_id"] != "127" || refs[0].(map[string]any)["clusters"] != nil {
		t.Fatal(out)
	}
	for i, want := range []string{"match", "unknown"} {
		if got := data["results"].([]any)[i].(map[string]any)["stage_match"]; got != want {
			t.Fatalf("stage status %v; want %s: %s", got, want, out)
		}
	}
	genes := data["results"].([]any)[0].(map[string]any)["clusters"].([]any)[0].(map[string]any)["genes"].([]any)
	if len(genes) != 1 || genes[0] != "pros" {
		t.Fatal(out)
	}
}

func TestFlyRNAiUnknownStageDoesNotAdmitKnownMismatch(t *testing.T) {
	code, out, stderr := flySearchFixture().run("--species", "Drosophila", "--tissue", "midgut", "--stage", "50 day", "--sex", "female", "--top", "1")
	if code != 0 {
		t.Fatal(stderr)
	}
	data := decodeFlySearch(t, out)
	if data["fallback"] != false || strings.Join(flyResultIDs(data), ",") != "8" {
		t.Fatal(out)
	}
	if strings.Join(toStrings(data["relaxed"]), ",") != "sex" {
		t.Fatal(out)
	}
}

func TestFlyRNAiRelaxesStageWhenAllStagesConflict(t *testing.T) {
	pages := flySearchFixture()
	pages[flyTestRoot+"show_markers/8"] = strings.Replace(pages[flyTestRoot+"show_markers/8"], "stage: ", "stage: Adult", 1)
	code, out, stderr := pages.run("--species", "Drosophila", "--tissue", "midgut", "--stage", "larva", "--top", "1")
	if code != 0 {
		t.Fatal(stderr)
	}
	data := decodeFlySearch(t, out)
	if strings.Join(flyResultIDs(data), ",") != "4,8" || strings.Join(toStrings(data["relaxed"]), ",") != "stage" ||
		data["results"].([]any)[0].(map[string]any)["stage_match"] != "mismatch" {
		t.Fatal(out)
	}
}

func TestFlyRNAiSearchFallsBackToTissueAtlas(t *testing.T) {
	code, out, stderr := flySearchFixture().run("--species", "Drosophila melanogaster", "--tissue", "haltere", "--stage", "adult", "--sex", "female", "--top", "1")
	if code != 0 {
		t.Fatal(stderr)
	}
	data := decodeFlySearch(t, out)
	if data["fallback"] != true || strings.Join(flyResultIDs(data), ",") != "128" {
		t.Fatal(out)
	}
	if !strings.Contains(strings.Join(toStrings(data["mismatches"]), ","), "sex") {
		t.Fatal(out)
	}
}

func TestFlyRNAiWholeBodyFallbackDoesNotClaimTissueMatch(t *testing.T) {
	code, out, stderr := flySearchFixture().run("--species", "Drosophila", "--tissue", "unknown-tissue", "--stage", "adult", "--top", "1")
	if code != 0 {
		t.Fatal(stderr)
	}
	data := decodeFlySearch(t, out)
	if data["fallback"] != true || strings.Join(flyResultIDs(data), ",") != "122" ||
		strings.Join(toStrings(data["matched_with"]), ",") != "species" || strings.Join(toStrings(data["relaxed"]), ",") != "stage,tissue" {
		t.Fatal(out)
	}
}

func TestFlyRNAiSearchKeepsSpeciesAndDoesNotUseFlyAtlasForMouse(t *testing.T) {
	code, out, stderr := flySearchFixture().run("--species", "Mus musculus", "--tissue", "intestine", "--top", "1")
	if code != 0 {
		t.Fatal(stderr)
	}
	data := decodeFlySearch(t, out)
	if data["fallback"] != false || strings.Join(flyResultIDs(data), ",") != "111" || strings.Contains(out, "Drosophila") {
		t.Fatal(out)
	}
}

func TestFlyRNAiSearchMatchesAgingSubset(t *testing.T) {
	code, out, stderr := flySearchFixture().run("--species", "Drosophila melanogaster", "--tissue", "brain", "--stage", "30 day", "--top", "1")
	if code != 0 || !strings.Contains(out, `"dataset_id":"65"`) || strings.Contains(out, `"fallback":true`) {
		t.Fatal(out, stderr)
	}
}

func TestFlyRNAiSearchDoesNotFallbackWhenSpecificLabelsDiffer(t *testing.T) {
	code, out, stderr := flySearchFixture().run("--species", "Drosophila", "--tissue", "midgut", "--stage", "adult", "--sex", "female", "--cell-type", "intestinal stem cell", "--top", "1")
	if code != 0 || !strings.Contains(out, "enteroendocrine cell") || !strings.Contains(out, `"dataset_id":"127"`) {
		t.Fatalf("show available labels and the reference without substituting its genes: %d %s %s", code, out, stderr)
	}
	data := decodeFlySearch(t, out)
	if data["fallback"] != false || len(flyResultIDs(data)) != 0 {
		t.Fatal(out)
	}
}

func TestFlyRNAiSearchRequiresSpeciesAndTissue(t *testing.T) {
	for _, args := range [][]string{
		{"--tissue", "midgut"},
		{"--species", "Drosophila melanogaster"},
		{"127", "--species", "Drosophila melanogaster", "--tissue", "midgut"},
	} {
		if code, out, stderr := flySearchFixture().run(args...); code != 2 || out != "" || stderr == "" {
			t.Fatalf("args %v: %d %s %s", args, code, out, stderr)
		}
	}
}

func toStrings(value any) []string {
	raw, _ := value.([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		out = append(out, item.(string))
	}
	return out
}
