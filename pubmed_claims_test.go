package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPubMedClaimsKeepsAssignmentsAndDifferentialExpressionSeparate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/elink.fcgi":
			fmt.Fprint(w, `{"linksets":[{"linksetdbs":[{"linkname":"pubmed_pmc","links":["6983450"]}]}]}`)
		case r.URL.Path == "/efetch.fcgi" && r.URL.Query().Get("db") == "pubmed":
			fmt.Fprint(w, `<PubmedArticleSet><PubmedArticle><MedlineCitation><PMID>31915294</PMID></MedlineCitation></PubmedArticle></PubmedArticleSet>`)
		case r.URL.Path == "/efetch.fcgi" && r.URL.Query().Get("db") == "pmc":
			fmt.Fprint(w, `<article><front><article-meta><article-id pub-id-type="pmid">31915294</article-id></article-meta></front>
<body><sec id="s2"><title>Results</title><p>We compared clusters.</p><table-wrap id="assign"><label>Table 2</label><table>
<tr><th>cell type</th><th>markers used for identity</th><th>tissue</th></tr>
<tr><td>ISC/EB</td><td>Dl, esg</td><td>midgut</td></tr>
<tr><td>ISC</td><td>Dl</td><td>midgut</td></tr></table></table-wrap>
<table-wrap id="stats"><label>Table 3</label><table>
<tr><th>target cluster</th><th>gene</th><th>logfc</th><th>adjusted p-value</th><th>tissue</th></tr>
<tr><td>ISC/EB</td><td>Dl</td><td>1.3</td><td>0.0040</td><td>midgut</td></tr></table></table-wrap>
</sec></body></article>`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	args := []string{"pubmed", "claims", "--pmid", "31915294", "--cluster", "ISC/EB", "--gene", "Dl", "--tissue", "midgut"}
	client := geoClient{http: server.Client(), eutils: server.URL}
	run := func() []byte {
		var out, stderr bytes.Buffer
		if code := runCLI(context.Background(), args, &out, &stderr, client); code != 0 {
			t.Fatalf("exit %d: %s", code, &stderr)
		}
		return out.Bytes()
	}
	first := run()
	if !bytes.Equal(first, run()) {
		t.Fatal("identical evidence and filters produced a different bundle")
	}
	var result struct {
		Schema string `json:"schema_version"`
		Claims []struct {
			ID, Kind, Gene string
			CellType       string            `json:"cell_type"`
			Values         map[string]string `json:"reported_values"`
			Evidence       struct {
				Row                         int
				Column, Anchor, URL, SHA256 string
			}
		}
	}
	if err := json.Unmarshal(first, &result); err != nil {
		t.Fatal(err)
	}
	if result.Schema != "1" || len(result.Claims) != 2 {
		t.Fatal(string(first))
	}
	a, b := result.Claims[0], result.Claims[1]
	if a.Kind != "identification_marker" || b.Kind != "statistical_marker" || a.CellType != "ISC/EB" ||
		b.CellType != "ISC/EB" || a.Gene != "Dl" || b.Gene != "Dl" || a.Evidence.Row != 2 ||
		a.Evidence.Column != "B" || a.Evidence.Anchor != "assign" || b.Evidence.Anchor != "stats" ||
		b.Values["adjusted p-value"] != "0.0040" || a.ID == "" || a.ID == b.ID || a.Evidence.SHA256 == "" {
		t.Fatal(string(first))
	}
}

func TestReviewedSupplementRequiresVersionAndSchema(t *testing.T) {
	binding := claimSheetBinding{
		SourceName: "published.xlsx", Digest: "fixture-digest", Table: "AB", CellType: "A/B", Tissue: "midgut",
		Analysis: "published ROC", Headers: []string{"gene", "myAUC", "avg_diff"},
	}
	source := markerSource{ID: "s1", Name: "published.xlsx", Status: "read", SHA256: "fixture-digest", URL: "https://example.test/published.xlsx"}
	raw := markerTable{name: "AB", rows: []markerTableRow{
		{1, map[string]string{"A": "gene", "B": "myAUC", "C": "avg_diff"}},
		{2, map[string]string{"A": "Dl", "B": "0.61", "C": "0.0030"}},
		{3, map[string]string{"A": "esg", "B": "0.82", "C": "1.3"}},
	}}
	got, err := boundSheetClaims("101", source, raw, binding)
	if err != nil || len(got) != 2 || got[0].CellType != "A/B" || got[0].Kind != "statistical_marker" ||
		got[0].Evidence.Table != "AB" || got[0].Evidence.Row != 2 || got[0].Evidence.Mapping == "" ||
		got[0].Values["avg_diff"] != "0.0030" || got[1].Gene != "esg" {
		t.Fatalf("%+v %v", got, err)
	}
	changed := source
	changed.SHA256 = "new-file"
	if got, err := boundSheetClaims("101", changed, raw, binding); err == nil || len(got) != 0 {
		t.Fatal("an unreviewed workbook version must not establish a label")
	}
	raw.rows[0].Cells["B"] = "count"
	if got, err := boundSheetClaims("101", source, raw, binding); err == nil || len(got) != 0 {
		t.Fatal("an unexpected table schema must not be interpreted")
	}
}

func TestReviewedAgingClaimsRequireThePublishedComparison(t *testing.T) {
	const n = "The gene, Nlg1, which was used as a marker gene to annotate the indirect flight muscle, showed a dramatic decrease with age, similar to a number of other young marker genes (Fig. 5D and fig. S6A)."
	const ch = "Meanwhile, many other genes’ transcripts, like Chchd2, began to appear in this cell type with aging."
	p := markerPacket{
		PMID:     "37319212",
		PMCID:    "PMC10829769",
		Sources:  []markerSource{{ID: "s3", Kind: "article", Origin: "pmc_cloud", Status: "read", URL: "https://example.test/afca.xml", SHA256: "verified-digest"}},
		Passages: []markerPassage{{Source: "s3", Section: []string{"Results", "Comprehensive Aging Features"}, Anchor: "P26", Paragraph: 3, Text: n + " " + ch}},
	}
	got, warning := reviewedPassageClaims(&p)
	if warning != "" || len(got) != 3 || got[0].Kind != "identification_marker" ||
		got[1].Gene != "Nlg1" || got[1].Relation != "decreased" || got[1].Evidence.Quote != n ||
		got[2].Gene != "Chchd2" || got[2].Relation != "appeared" || got[2].Evidence.Anchor != "P26" ||
		got[2].Evidence.Quote != n+" "+ch || !got[2].Partial {
		t.Fatalf("%+v %s", got, warning)
	}
	p.Passages[0].Text = "In another cell type, " + ch
	if got, warning := reviewedPassageClaims(&p); len(got) != 0 || warning == "" {
		t.Fatal("the 'this cell type' statement is not verified without its cited antecedent")
	}
}

func TestAtlasAnnotationClaimsAcceptOnlyCuratedScopedRecords(t *testing.T) {
	entry := atlasClaimBinding{Project: "fixture", ProjectID: 11, Annotation: 12, Category: 15,
		Label: "enteroendocrine cell", Tissue: "gut", Variant: "10x Stringent"}
	const payload = `{"annot_id":12,"cat_idx":15,"cat_name":"enteroendocrine cell","project_id":11,"bookmark_status":"consensus","clas":[
{"id":21,"name":"enteroendocrine cell","origin":"SCope manual","obsolete":false,"project_id":11,"project":{"key":"fixture"},
 "cell_ontology_terms":[{"identifier":"FBbt:00007038"}],
 "up_genes":[{"symbol":"pros","ensembl_id":"FBgn0004595"}],"comment":"Tissues: gut. Curated."},
{"id":22,"name":"enteroendocrine cell","origin":"SCope manual","obsolete":true,"project_id":11,"project":{"key":"fixture"},
 "up_genes":[{"symbol":"old"}],"comment":"Tissues: gut. Curated."},
{"id":23,"name":"enteroendocrine cell","origin":"computed","obsolete":false,"project_id":11,"project":{"key":"fixture"},
 "up_genes":[{"symbol":"ranked"}],"comment":"Tissues: gut. Computed."}]}`
	src := markerSource{ID: "s1", URL: "https://example.test/annotation", SHA256: "verified-digest", Status: "read"}
	claims, err := atlasAnnotationClaims("35239393", entry, src, []byte(payload))
	if err != nil || len(claims) != 1 || claims[0].Kind != "curator_annotation_support" ||
		claims[0].CellType != "enteroendocrine cell" || claims[0].Gene != "pros" ||
		claims[0].GeneID != "FBgn0004595" || claims[0].Ontology != "FBbt:00007038" ||
		claims[0].Context["tissue"] != "gut" || claims[0].Evidence.Field != "clas[0].up_genes[0].symbol" {
		t.Fatalf("%+v %v", claims, err)
	}
	entry.Category++
	if claims, err := atlasAnnotationClaims("35239393", entry, src, []byte(payload)); err == nil || len(claims) != 0 {
		t.Fatal("the service response must match the requested project, annotation and category")
	}
}

func TestClaimReviewPassagesDoNotBecomeClaims(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/elink.fcgi":
			fmt.Fprint(w, `{"linksets":[{"linksetdbs":[{"linkname":"pubmed_pmc","links":["9001"]}]}]}`)
		case r.URL.Query().Get("db") == "pubmed":
			fmt.Fprint(w, `<PubmedArticleSet><PubmedArticle><MedlineCitation><PMID>101</PMID></MedlineCitation></PubmedArticle></PubmedArticleSet>`)
		case r.URL.Query().Get("db") == "pmc":
			fmt.Fprint(w, `<article><front><article-meta><article-id pub-id-type="pmid">101</article-id></article-meta></front>
<body><sec id="states"><title>Cell states</title><p id="one">Bas-d had reduced KRT5 expression.</p>
<p id="two">Bas-d2 had increased KRT5 expression.</p><p id="three">An unrelated type had reduced KRT5 expression.</p></sec></body></article>`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	var out, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{"pubmed", "claims", "--pmid", "101", "--cluster", "Bas-d", "--gene", "KRT5"},
		&out, &stderr, geoClient{http: server.Client(), eutils: server.URL})
	var result struct {
		Total   int
		Studies []struct {
			Review []struct{ Anchor, Quote, SHA256 string } `json:"review_passages"`
		}
	}
	if code != 0 || json.Unmarshal(out.Bytes(), &result) != nil || result.Total != 0 ||
		len(result.Studies) != 1 || len(result.Studies[0].Review) != 1 {
		t.Fatalf("exit %d %s %s", code, &stderr, &out)
	}
	got := result.Studies[0].Review[0]
	if got.Anchor != "one" || got.Quote != "Bas-d had reduced KRT5 expression." || got.SHA256 == "" {
		t.Fatal(out.String())
	}
}
