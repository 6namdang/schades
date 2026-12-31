package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const drTestGene = `<br> Rows : 3 <br><table id="gene_data_results_summary"><thead><tr><th>Entrez Gene Id</th><th>dataset id</th>
<th>pubmed id</th><th>tissue type</th><th>dataset_name</th><th>clusters expressing</th><th>clusters of marker</th></tr></thead><tbody>
<tr><td>34903</td><td>152</td><td><a href="x">37722602</a></td><td>midgut</td><td>all</td><td>LFC,Cu,Fe, proEC</td><td>-</td></tr>
<tr><td>34903</td><td>8</td><td><a href="x">31915294</a></td><td>Intestine</td><td>WT</td><td>ISC/EB, aEC4</td><td>ISC/EB , aEC4</td></tr>
<tr><td>34903</td><td>7</td><td><a href="x">32175841</a></td><td>Malpighian Tubules</td><td>WT</td><td>-</td><td>stem</td></tr></tbody></table>`

const drTestExpression = `<br> Rows:4 <br><table id="gene_data_results"><thead><tr><th>id</th><th>pubmed_id</th><th>tissue type</th><th>condition</th>
<th>dataset ID</th><th>dataset id</th><th>cluster name</th><th>cluster description</th><th>Species specific geneid</th>
<th>avg exp</th><th>% exp</th><th>gene symbol</th></tr></thead><tbody>
<tr><td>id</td><td>31915294</td><td>Intestine</td><td>WT</td><td>8</td><td><a href="/m/8">Markers</a></td><td>aEC4</td><td></td><td>FBgn0001981</td><td>0.00436112</td><td>0.253807</td><td>esg</td></tr>
<tr><td>id</td><td>31915294</td><td>Intestine</td><td>WT</td><td>8</td><td><a href="/m/8">Markers</a></td><td>ISC/EB</td><td></td><td>FBgn0001981</td><td>730240000000</td><td>63.0788</td><td>esg</td></tr>
<tr><td>id</td><td>37722602</td><td>midgut</td><td>all</td><td>152</td><td><a href="/m/152">Markers</a></td><td>LFC,Cu,Fe</td><td></td><td>FBgn0001981</td><td>0.1</td><td>2</td><td>esg</td></tr>
<tr><td>id</td><td>37722602</td><td>midgut</td><td>all</td><td>152</td><td><a href="/m/152">Markers</a></td><td>proEC</td><td></td><td>FBgn0001981</td><td>0.2</td><td>10</td><td>esg</td></tr></tbody></table>`

const drTestMarkers = `<br> Rows:3 <br><table id="gene_data_results"><thead><tr><th>dataset_id</th><th>pubmed_id</th><th>tissue type</th>
<th>treatment_condition</th><th>cluster_id</th><th>cluster_name</th><th>sample_id</th><th>species_specific_geneid</th>
<th><div>avg_log_fc (?)</div></th><th>p_value</th><th>padj</th></tr></thead><tbody>
<tr><td>8</td><td>31915294</td><td>Intestine</td><td>WT</td><td>9</td><td>aEC4</td><td>WT</td><td>FBgn0001981</td><td>-0.84</td><td>1.6E-24</td><td>1.6E-20</td></tr>
<tr><td>8</td><td>31915294</td><td>Intestine</td><td>WT</td><td>3</td><td>ISC/EB</td><td>WT</td><td>FBgn0001981</td><td>1.62</td><td>2.623488579417E-321</td><td>2.6604797683868E-317</td></tr>
<tr><td>7</td><td>32175841</td><td>Malpighian Tubules</td><td>WT</td><td>1</td><td>stem</td><td>WT</td><td>FBgn0001981</td><td>2</td><td>0</td><td>0</td></tr></tbody></table>`

const drTestSummary = `<br> Rows:3 <br><table id="project_results"><thead><tr><th>pubmed id</th><th>paper title</th><th>dataset ids</th><th>subset names</th>
<th>species</th><th>tissue type</th><th>ontology</th><th>stage</th><th>data accession number</th></tr></thead><tbody>
<tr><td>31915294</td><td>A cell atlas of the adult Drosophila midgut.</td><td>8</td><td>WT</td><td>Drosophila</td><td>Intestine</td><td>Midgut</td><td>Adult</td><td>GSE120537</td></tr>
<tr><td>37722602</td><td>Recovery</td><td>151,152</td><td>all,recovery</td><td>Drosophila</td><td>midgut</td><td></td><td>Adult</td><td></td></tr>
<tr><td>27365425</td><td>Mouse blood</td><td>100</td><td>all</td><td>Mouse</td><td>Blood</td><td>Blood</td><td>Adult</td><td>GSE81682</td></tr></tbody></table>`

const drTestCatalog = `<table id="marker_data_table"><thead><tr><th>dataset id</th><th>paper title</th><th>pubmed id</th><th>species</th>
<th>subset name</th><th>tissue_type</th><th>treatment</th></tr></thead><tbody>
<tr><td>8</td><td>Atlas</td><td>31915294</td><td>Drosophila</td><td>WT</td><td>Intestine</td><td></td></tr>
<tr><td>151</td><td>Recovery</td><td>37722602</td><td>Drosophila</td><td>recovery</td><td>midgut</td><td></td></tr>
<tr><td>152</td><td>Recovery</td><td>37722602</td><td>Drosophila</td><td>all</td><td>midgut</td><td></td></tr></tbody></table>`

const drTestForm = `<form><select name="form[target_gene_species]"><option value="7227">Fly</option><option value="10116">Mosquito</option></select>
<input type="checkbox" name="form[dataset4][]" value="Intestine_dm_31915294_Hung"><input type="checkbox" name="form[dataset4][]" value="Proboscis&amp;maxillary palps_dm_FCAvs2_10x">
<input type="checkbox" name="form[dataset5][]" value="Immune_ag_32855340_Raddi"><input type="hidden" name="form[_token]" value="secret"></form>`

const drTestJob = `<div id="messages"> </div><script>var dirs = {"single_group":{"dirname":"enrichment_20261228_1_ab","result_rows":2}};</script>`

const drTestTSV = "\"go_id\"\t\"gene_1\"\t\"gene_set_name\"\t\"gene_set\"\t\"gene_names\"\t\"count\"\t\"input_list_count\"\t\"genes_in_gene_set\"\t\"background_count\"\t\"fold_change\"\t\"fold_change_calc\"\t\"fold_change_log_2\"\t\"p_value\"\t\"bon\"\t\"fdr\"\t\"by\"\n" +
	"0\t\"FBgn0000463,FBgn0001981\"\t\"ISC/EB\"\t\"Intestine_dm_31915294_Hung\"\t\"Dl,esg\"\t2\t3\t100\t13933\t92.88\t\"\n   (2 /3 )\"\t6.537\t0.000152284888499642\t0.0003\t0.0003\t0.0004\n" +
	"1\t\"FBgn0001981\"\t\"NPF \\\"EE\\\"\"\t\"Intestine_dm_31915294_Hung\"\t\"esg\"\t1\t3\t100\t13933\t46\t\"\"\t5.5\t0.02\t0.04\t0.02\t0.03\n"

type drServer struct {
	pages map[string]string
	forms []string
}

func (s *drServer) RoundTrip(r *http.Request) (*http.Response, error) {
	key := strings.TrimPrefix(r.URL.String(), flyTestRoot)
	header := http.Header{}
	if r.URL.Host == "ncbi.test" {
		key = strings.TrimPrefix(r.URL.Path, "/")
	}
	if r.Method == http.MethodPost {
		data, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if cookie, err := r.Cookie("PHPSESSID"); err != nil || cookie.Value != "one" {
			return &http.Response{StatusCode: 403, Body: http.NoBody, Header: header}, nil
		}
		s.forms = append(s.forms, string(data))
		key = "POST " + key
	} else if key == "enrichment" {
		header.Set("Set-Cookie", "PHPSESSID=one; path=/; secure")
	}
	body, ok := s.pages[key]
	code := 200
	if !ok {
		code = 404
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: header}, nil
}

func newDRServer() *drServer {
	return &drServer{pages: map[string]string{
		"show_genedata/ssgid=34903/tissue=All":                       drTestGene,
		"show_gene_graph_bar/ssgid=34903/dataset_ids=all/tissue=All": drTestExpression,
		"show_markerset/ssgid=34903/dataset_ids=all/tissue=All":      drTestMarkers,
		"summary":         drTestSummary,
		"marker_home/":    drTestCatalog,
		"enrichment":      drTestForm,
		"POST enrichment": drTestJob,
		"ajax_calculate_stats/enrichment_20261228_1_ab":                                                      `{"file_ready":true}`,
		"https://www.flyrnai.org/tools/single_cell/output/enrichment_20261228_1_ab/data.stats_processed.tsv": drTestTSV,
	}}
}

func (s *drServer) run(args ...string) (int, string, string) {
	var out, stderr bytes.Buffer
	client := geoClient{http: &http.Client{Transport: s}, eutils: "https://ncbi.test"}
	code := runCLI(context.Background(), append([]string{"drscdb"}, args...), &out, &stderr, client)
	return code, out.String(), stderr.String()
}

func (s *drServer) gene(t *testing.T, args ...string) drGeneResult {
	t.Helper()
	code, out, stderr := s.run(append([]string{"gene"}, args...)...)
	var result drGeneResult
	if code != 0 || json.Unmarshal([]byte(out), &result) != nil {
		t.Fatalf("gene %v: %d %s %s", args, code, out, stderr)
	}
	return result
}

func TestDRscDBGeneReturnsEveryRow(t *testing.T) {
	r := newDRServer().gene(t, "34903")
	if want := (drCounts{3, 4, 3}); r.Total != want || r.Returned != want {
		t.Fatalf("counts: %+v %+v", r.Total, r.Returned)
	}
	if len(r.Datasets) != 3 || r.Datasets[0].ID != "7" || r.Datasets[1].ID != "8" || r.Datasets[2].ID != "152" {
		t.Fatalf("datasets: %+v", r.Datasets)
	}
	d := r.Datasets[1]
	if d.Study != "A cell atlas of the adult Drosophila midgut." || d.Stage != "Adult" || d.Ontology != "Midgut" {
		t.Fatalf("study metadata: %+v", d)
	}
	if d.Expression[0].Cluster != "ISC/EB" || d.Expression[0].AvgExp != "730240000000" || d.Expression[1].PctExp != "0.253807" {
		t.Fatalf("expression: %+v", d.Expression)
	}
	if m := d.Markers; m[0].Direction != "up" || m[0].PValue != "2.623488579417E-321" || m[1].Cluster != "aEC4" || m[1].Direction != "down" {
		t.Fatalf("markers: %+v", m)
	}
	if r.Datasets[2].Expression[1].Cluster != "LFC,Cu,Fe" {
		t.Fatalf("cluster name was split: %+v", r.Datasets[2].Expression)
	}
}

func TestDRscDBGeneFilters(t *testing.T) {
	s := newDRServer()
	r := s.gene(t, "34903", "--tissue", "intestine")
	if len(r.Datasets) != 2 || r.Total.Datasets != 3 || r.Returned.Markers != 2 {
		t.Fatalf("intestine must include midgut: %+v", r)
	}
	if r = s.gene(t, "34903", "--dataset", "152"); len(r.Datasets) != 1 || r.Datasets[0].ID != "152" {
		t.Fatalf("dataset filter: %+v", r.Datasets)
	}
	if r = s.gene(t, "34903", "--tissue", "brain"); len(r.Datasets) != 0 || !slices.Contains(r.AvailableTissues, "midgut") {
		t.Fatalf("no match must list tissues: %+v", r)
	}
}

func TestDRscDBGeneRejectsPartialData(t *testing.T) {
	expression, markers := "show_gene_graph_bar/ssgid=34903/dataset_ids=all/tissue=All", "show_markerset/ssgid=34903/dataset_ids=all/tissue=All"
	for name, edit := range map[string]func(map[string]string){
		"row count": func(p map[string]string) { p[expression] = strings.Replace(drTestExpression, "Rows:4", "Rows:5", 1) },
		"missing dataset": func(p map[string]string) {
			p[markers] = strings.ReplaceAll(drTestMarkers, "<td>7</td><td>32175841</td>", "<td>8</td><td>31915294</td>")
		},
		"unknown dataset": func(p map[string]string) {
			p[expression] = strings.ReplaceAll(drTestExpression, "<td>152</td>", "<td>999</td>")
		},
		"missing table": func(p map[string]string) { p[markers] = "<html>unavailable</html>" },
		"wrong gene": func(p map[string]string) {
			p["show_genedata/ssgid=34903/tissue=All"] = strings.ReplaceAll(drTestGene, "34903", "1")
		},
		"no data": func(p map[string]string) {
			p["show_genedata/ssgid=34903/tissue=All"] = "<p>No Marker Data Available</p>"
		},
	} {
		s := newDRServer()
		edit(s.pages)
		if code, out, stderr := s.run("gene", "34903"); code != 1 || out != "" || stderr == "" {
			t.Errorf("%s accepted: %d %s", name, code, stderr)
		}
	}
}

func TestDRscDBGeneKeepsUnnamedClusters(t *testing.T) {
	s := newDRServer()
	page := "show_gene_graph_bar/ssgid=34903/dataset_ids=all/tissue=All"
	s.pages[page] = strings.ReplaceAll(drTestExpression, "<td>proEC</td>", "<td></td>")
	r := s.gene(t, "34903", "--dataset", "152")
	if e := r.Datasets[0].Expression; len(e) != 2 || e[0].Cluster != "" || e[0].PctExp != "10" {
		t.Fatalf("unnamed cluster: %+v", e)
	}
	s.pages[page] = strings.Replace(drTestExpression, "<th>% exp</th>", "<th>other</th>", 1)
	if code, _, stderr := s.run("gene", "34903"); code != 1 || !strings.Contains(stderr, "% exp") {
		t.Fatalf("missing column: %d %s", code, stderr)
	}
}

func TestDRscDBStudyWithoutPubMedRecord(t *testing.T) {
	s := newDRServer()
	s.pages["show_genedata/ssgid=34903/tissue=All"] = strings.ReplaceAll(drTestGene, ">32175841<", ">https://journal.test/1 Transplantation<")
	page := "show_markerset/ssgid=34903/dataset_ids=all/tissue=All"
	s.pages[page] = strings.ReplaceAll(drTestMarkers, "32175841", "9000000002")
	r := s.gene(t, "34903", "--dataset", "7")
	if d := r.Datasets[0]; d.PMID != "" || d.Reference != "https://journal.test/1 Transplantation" || len(d.Markers) != 1 {
		t.Fatalf("placeholder PMID: %+v", d)
	}
	s.pages[page] = strings.ReplaceAll(drTestMarkers, "32175841", "32175842")
	if code, _, stderr := s.run("gene", "34903"); code != 1 || stderr == "" {
		t.Fatalf("another study's row was accepted: %d %s", code, stderr)
	}
}

func TestDRscDBGeneSymbols(t *testing.T) {
	s := newDRServer()
	s.pages["esearch.fcgi"] = `{"esearchresult":{"idlist":["42313","35047"]}}`
	s.pages["esummary.fcgi"] = `{"result":{"uids":["42313","35047"],"42313":{"name":"Delta","currentid":""},"35047":{"name":"dl","currentid":""}}}`
	code, out, stderr := s.run("gene", "Dl", "--species", "Drosophila")
	if code != 1 || out != "" || !strings.Contains(stderr, "42313 (Delta), 35047 (dl)") {
		t.Fatalf("ambiguous symbol: %d %s %s", code, out, stderr)
	}
	s.pages["esearch.fcgi"] = `{"esearchresult":{"idlist":["34903","1"]}}`
	s.pages["esummary.fcgi"] = `{"result":{"34903":{"name":"esg","currentid":""},"1":{"name":"esg","currentid":"34903"}}}`
	if r := s.gene(t, "esg", "--species", "Drosophila melanogaster"); r.Gene.Entrez != "34903" || r.Gene.Symbol != "esg" {
		t.Fatalf("gene: %+v", r.Gene)
	}
}

// Records as NCBI returned them in December 2026.
func TestDRscDBGeneSymbolRecords(t *testing.T) {
	const live, dead = `,"status":"","currentid":""`, `,"status":2,"currentid":""`
	for name, tc := range map[string]struct{ gene, ids, records, want, failure string }{
		"discontinued duplicate": {gene: "bond", ids: `"5658556","34903"`,
			records: `"34903":{"name":"bond"` + live + `},"5658556":{"name":"bond"` + dead + `}`, want: "34903"},
		"exact symbol before synonym": {gene: "pio", ids: `"34903","35200","44684"`,
			records: `"34903":{"name":"pio"` + live + `},"35200":{"name":"pigeon","otheraliases":"lio, pio"` + live + `},"44684":{"name":"pio"` + dead + `}`, want: "34903"},
		"one synonym with this case": {gene: "Cp1", ids: `"34903","40616"`,
			records: `"34903":{"name":"CtsL1","otheraliases":"CG6692, Cp1"` + live + `},"40616":{"name":"corto","otheraliases":"CP-1"` + live + `}`, want: "34903"},
		"dead symbol, two live synonyms": {gene: "rad", ids: `"53569","32253","32251"`,
			records: `"53569":{"name":"pins","description":"partner of inscuteable","otheraliases":"raps, rad"` + live + `},"32253":{"name":"rsh","description":"radish","otheraliases":"Rad, rad"` + live + `},"32251":{"name":"rad"` + dead + `}`,
			failure: "53569 (pins, partner of inscuteable), 32253 (rsh, radish)"},
		"only retired records": {gene: "old", ids: `"1","2"`,
			records: `"1":{"name":"old"` + dead + `},"2":{"name":"old","status":1,"currentid":"34903"}`, failure: "only retired records for \"old\": 1 (old), 2 (old) replaced by 34903"},
	} {
		s := newDRServer()
		s.pages["esearch.fcgi"] = `{"esearchresult":{"idlist":[` + tc.ids + `]}}`
		s.pages["esummary.fcgi"] = `{"result":{` + tc.records + `}}`
		if tc.want != "" {
			if r := s.gene(t, tc.gene, "--species", "Drosophila"); r.Gene.Entrez != tc.want || r.Gene.Query != tc.gene {
				t.Errorf("%s: %+v", name, r.Gene)
			}
			continue
		}
		if code, out, stderr := s.run("gene", tc.gene, "--species", "Drosophila"); code != 1 || out != "" || !strings.Contains(stderr, tc.failure) || strings.Contains(stderr, "32251") {
			t.Errorf("%s: %d %s %s", name, code, out, stderr)
		}
	}
}

func TestDRscDBDatasets(t *testing.T) {
	code, out, stderr := newDRServer().run("datasets", "--species", "Drosophila melanogaster", "--tissue", "gut")
	var r struct {
		Total   int
		Studies []drStudy
	}
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil || r.Total != 2 {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	if r.Studies[0].Details["data_accession_number"] != "GSE120537" {
		t.Fatalf("details: %+v", r.Studies[0])
	}
	if d := r.Studies[1].Datasets; len(d) != 2 || d[0].ID != "151" || d[0].Subset != "recovery" {
		t.Fatalf("subset paired by position: %+v", d)
	}
}

func TestDRscDBEnrich(t *testing.T) {
	s := newDRServer()
	code, out, stderr := s.run("enrich", "--species", "Drosophila", "--gene", "esg,DL", "--gene", "notagene", "--gene", "esg")
	var r drEnrichResult
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	if r.Total != 2 || len(r.Sets) != 2 || len(r.Input) != 3 || r.Enrichment[1].Cluster != `NPF "EE"` || r.Enrichment[0].PValue != "0.000152284888499642" {
		t.Fatalf("%+v", r)
	}
	if !slices.Equal(r.WithoutOverlap, []string{"notagene"}) || !slices.Equal(r.CaseChanged, []string{"DL matched Dl"}) {
		t.Fatalf("input checks: %v %v", r.WithoutOverlap, r.CaseChanged)
	}
	for _, want := range []string{"form%5B_token%5D=secret", "form%5Btarget_gene_species%5D=7227", "Proboscis%26maxillary", "esg%0ADL%0Anotagene"} {
		if !strings.Contains(s.forms[0], want) {
			t.Errorf("form is missing %s: %s", want, s.forms[0])
		}
	}
	if strings.Contains(s.forms[0], "Immune_ag") {
		t.Error("selected another species' gene set")
	}
	if code, _, stderr := s.run("enrich", "--species", "Drosophila", "--gene", "esg", "--tissue", "midgut"); code != 0 || strings.Contains(s.forms[1], "Proboscis") {
		t.Fatalf("tissue filter: %s", stderr)
	}
}

func TestDRscDBClusterNames(t *testing.T) {
	const cut = "adult olfactory receptor neuron Or47a, Or56a and likely other OR"
	s := newDRServer()
	page := "https://www.flyrnai.org/tools/single_cell/output/enrichment_20261228_1_ab/data.stats_processed.tsv"
	s.pages[page] = strings.NewReplacer("Intestine_dm_31915294_Hung", "Abdomen_dm_33107824_Ghosh", "ISC/EB", "nocytes", `NPF \"EE\"`, cut).Replace(drTestTSV)
	code, out, stderr := s.run("enrich", "--species", "Drosophila", "--gene", "esg")
	var r drEnrichResult
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	if e := r.Enrichment[0]; e.Cluster != "Muscle" || e.SourceName != "nocytes" || e.NameCut {
		t.Errorf("damaged name: %+v", e)
	}
	if e := r.Enrichment[1]; e.Cluster != cut || e.SourceName != "" || !e.NameCut {
		t.Errorf("cut name: %+v", e)
	}
	s.pages["show_gene_graph_bar/ssgid=34903/dataset_ids=all/tissue=All"] = strings.ReplaceAll(drTestExpression, "<td>proEC</td>", "<td>"+cut+"</td>")
	if e := s.gene(t, "34903", "--dataset", "152").Datasets[0].Expression; !e[0].NameCut || e[1].NameCut {
		t.Errorf("cut name in gene rows: %+v", e)
	}
}

func TestDRscDBEnrichFailures(t *testing.T) {
	s := newDRServer()
	s.pages["POST enrichment"] = `<div id="messages"><div><button>x</button> No results found </div></div>`
	if code, out, stderr := s.run("enrich", "--species", "Drosophila", "--gene", "none"); code != 0 || !strings.Contains(out, `"without_overlap":["none"],"total":0,"enrichment":[]`) {
		t.Fatalf("empty result: %d %s %s", code, out, stderr)
	}
	s.pages["POST enrichment"] = `<div id="messages"><div><button>x</button> Database error </div></div>`
	if code, _, stderr := s.run("enrich", "--species", "Drosophila", "--gene", "esg"); code != 1 || !strings.Contains(stderr, "Database error") {
		t.Fatalf("site error: %d %s", code, stderr)
	}
	s.pages["POST enrichment"] = strings.Replace(drTestJob, `"result_rows":2`, `"result_rows":9`, 1)
	if code, out, stderr := s.run("enrich", "--species", "Drosophila", "--gene", "esg"); code != 1 || out != "" || !strings.Contains(stderr, "reported 9, read 2") {
		t.Fatalf("partial result: %d %s", code, stderr)
	}
	if code, _, stderr := s.run("enrich", "--species", "Drosophila", "--gene", "esg", "--set", "nope"); code != 1 || !strings.Contains(stderr, "Intestine_dm_31915294_Hung") {
		t.Fatalf("unknown set: %d %s", code, stderr)
	}
}

func TestDRscDBInvalidArguments(t *testing.T) {
	for _, args := range [][]string{
		{"nope"}, {"gene", "esg"}, {"gene", "--species", "fly"}, {"gene", "esg", "--species", "yeast"}, {"gene", "1", "--dataset", "x"},
		{"gene", "1", "--tissue", ""}, {"gene", "1", "extra"}, {"enrich", "--gene", "esg"}, {"enrich", "--species", "human"},
		{"enrich", "--species", "human", "--gene", "A", "--top", "7"}, {"enrich", "--species", "human", "--gene", "A", "--id-type", "x"},
		{"enrich", "--species", "human", "--gene", "A", "--tissue", "gut", "--set", "B"}, {"datasets", "extra"},
	} {
		if code, out, stderr := newDRServer().run(args...); code != 2 || out != "" || stderr == "" {
			t.Errorf("args %v: %d %s %s", args, code, out, stderr)
		}
	}
}
