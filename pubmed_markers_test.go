package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPubMedMarkersEvidencePacket(t *testing.T) {
	book := markerTestZIP(t, [][2]string{
		{"xl/workbook.xml", `<workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="technology" r:id="rId3"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships><Relationship Id="rId3" Target="worksheets/sheet7.xml"/></Relationships>`},
		{"xl/sharedStrings.xml", `<sst><si><r><t>Dl, </t></r><r><t>esg</t></r></si></sst>`},
		{"xl/worksheets/sheet7.xml", `<worksheet><sheetData>
<row r="2"><c r="B2" t="inlineStr"><is><t>10x</t></is></c><c r="F2" t="inlineStr"><is><t>markers used for identity</t></is></c></row>
<row r="4"><c r="A4" t="inlineStr"><is><t>ISC/EB</t></is></c><c r="F4" t="s"><v>0</v></c></row>
<row r="5"><c r="A5" t="inlineStr"><is><t>ISC</t></is></c><c r="F5" t="inlineStr"><is><t>not-in-combined-label</t></is></c></row>
</sheetData></worksheet>`},
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/elink.fcgi" && r.URL.Query().Get("db") == "pmc":
			fmt.Fprint(w, `{"linksets":[{"linksetdbs":[{"linkname":"pubmed_pmc","links":["6983450"]}]}]}`)
		case r.URL.Path == "/elink.fcgi" && r.URL.Query().Get("db") == "gds":
			fmt.Fprint(w, `{"linksets":[{"ids":["31915294"]}]}`)
		case r.URL.Path == "/efetch.fcgi" && r.URL.Query().Get("db") == "pubmed":
			fmt.Fprint(w, `<PubmedArticleSet><PubmedArticle><MedlineCitation><PMID>31915294</PMID></MedlineCitation></PubmedArticle></PubmedArticleSet>`)
		case r.URL.Path == "/cloud/":
			fmt.Fprint(w, `<ListBucketResult>`+
				`<Contents><Key>PMC6983450.2/PMC6983450.2.xml</Key><Size>2000</Size></Contents>`+
				`<Contents><Key>PMC6983450.2/ds2.xlsx</Key><Size>2000</Size></Contents>`+
				`<Contents><Key>PMC6983450.2/de.csv</Key><Size>200</Size></Contents>`+
				`<Contents><Key>PMC6983450.2/blocked.xlsx</Key><Size>200</Size></Contents>`+
				`<Contents><Key>PMC6983450.2/corrupt.xlsx</Key><Size>200</Size></Contents>`+
				`<Contents><Key>PMC6983450.2/raw_counts.csv</Key><Size>200</Size></Contents></ListBucketResult>`)
		case r.URL.Path == "/cloud/PMC6983450.2/PMC6983450.2.xml":
			fmt.Fprint(w, `<article xmlns:xlink="http://www.w3.org/1999/xlink">
<front><article-meta><article-id pub-id-type="pmid">31915294</article-id><title-group><article-title>Adult <italic>Drosophila</italic> midgut</article-title></title-group></article-meta></front>
<body><sec id="s1"><title>Results</title><sec id="s2"><title>Progenitor markers</title>
<p>ISC/EB markers include <italic>Df31</italic>, <italic>fs(1)h</italic>, and so forth (padj &lt; 0.05).</p>
<p>GEO accession GSE120537.</p>
<supplementary-material id="d2"><label>Dataset S2</label><media xlink:href="ds2.xlsx"/></supplementary-material>
<supplementary-material id="si"><media xlink:href="https://publisher.example/appendix.pdf"/></supplementary-material>
<supplementary-material><media xlink:href="missing.xlsx"/></supplementary-material>
</sec></sec></body></article>`)
		case r.URL.Path == "/cloud/PMC6983450.2/ds2.xlsx":
			w.Write(book)
		case r.URL.Path == "/cloud/PMC6983450.2/de.csv":
			fmt.Fprint(w, "cluster,gene,padj,tissue\nISC/EB,lncRNA:CR40469,1.2200E-120,midgut\nisc/eb,lowercase-label,0.01,midgut\n")
		case r.URL.Path == "/cloud/PMC6983450.2/blocked.xlsx":
			http.Error(w, "blocked", http.StatusForbidden)
		case r.URL.Path == "/cloud/PMC6983450.2/corrupt.xlsx":
			fmt.Fprint(w, `<html>Challenge</html>`)
		default:
			t.Errorf("unexpected request (must not fetch raw counts or GEO files): %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := geoClient{http: server.Client(), eutils: server.URL, pmc: server.URL, pmcCloud: server.URL + "/cloud"}
	var out, stderr bytes.Buffer
	if code := runCLI(context.Background(), []string{"pubmed", "markers", "--pmid", "31915294", "--cluster", "ISC/EB"}, &out, &stderr, client); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	var packet markerPacket
	if err := json.Unmarshal(out.Bytes(), &packet); err != nil {
		t.Fatal(err)
	}
	if packet.Coverage != "partial" || len(packet.GEO) != 1 || packet.GEO[0].Accession != "GSE120537" ||
		len(packet.Passages) != 2 || !packet.Passages[0].Partial || packet.Passages[0].Text != "ISC/EB markers include Df31, fs(1)h, and so forth (padj < 0.05)." ||
		strings.Join(packet.Passages[0].Section, "/") != "Results/Progenitor markers" {
		t.Fatal(out.String())
	}
	if len(packet.Clusters) != 2 || packet.Clusters[0].CellType != "ISC/EB" ||
		len(packet.Clusters[0].Identification) != 1 || packet.Clusters[0].Identification[0].Value != "Dl, esg" ||
		packet.Clusters[0].Identification[0].Row != 4 || packet.Clusters[0].Identification[0].Column != "F" ||
		len(packet.Clusters[1].Statistical) != 1 || packet.Clusters[1].Statistical[0].Values["padj"] != "1.2200E-120" ||
		strings.Contains(out.String(), "lowercase-label") || strings.Contains(out.String(), "not-in-combined-label") {
		t.Fatal(out.String())
	}
	want := map[string]string{"ds2.xlsx": "read", "de.csv": "read", "blocked.xlsx": "blocked", "corrupt.xlsx": "failed",
		"raw_counts.csv": "skipped", "missing.xlsx": "unavailable", "appendix.pdf": "unsupported"}
	for _, s := range packet.Sources {
		if status, ok := want[s.Name]; ok {
			if status != s.Status || (s.Status != "read" && s.Reason == "") {
				t.Fatalf("source %+v; wanted status %s", s, status)
			}
			delete(want, s.Name)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing source statuses: %v", want)
	}
}

func markerTestZIP(t *testing.T, files [][2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, file := range files {
		part, err := w.Create(file[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write([]byte(file[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMarkerLocalInputsAndReview(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	dir := t.TempDir()
	htmlFile := filepath.Join(dir, "article.html")
	if err := os.WriteFile(htmlFile, []byte(`<meta name="citation_pmid" content="31915294">
<section class="main-article-body"><section id="results"><h2>Results</h2>
<p>Fewer <i>Dl</i>+ cells (p &lt; 0.05).</p>
<a href="/articles/instance/6983450/bin/ds2.xlsx">Dataset S2</a>
</section></section>`), 0600); err != nil {
		t.Fatal(err)
	}
	supp := filepath.Join(dir, "tables.zip")
	if err := os.WriteFile(supp, markerTestZIP(t, [][2]string{
		{"assignment.tsv", "Annotation\tTissue\tCurators Markers\tTop Computed Markers\nExact\tgut\tDl, esg\tcib\nExact\ttubule\tct\tesg\n"},
		{"rank.csv", "gene,myAUC\nx,0.8\ny,0.7\n"},
		{"../not-a-source.csv", "gene,padj\nx,0.1"},
	}), 0600); err != nil {
		t.Fatal(err)
	}
	client := geoClient{http: server.Client(), eutils: server.URL}
	var out, stderr bytes.Buffer
	if code := runCLI(context.Background(), []string{
		"pubmed", "markers", "--pmid", "31915294", "--cluster", "Exact", "--article", htmlFile,
		"--supplement", supp, "--review-rows", "1",
	}, &out, &stderr, client); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	var packet markerPacket
	if err := json.Unmarshal(out.Bytes(), &packet); err != nil {
		t.Fatal(err)
	}
	if len(packet.Passages) != 1 || packet.Passages[0].Text != "Fewer Dl+ cells (p < 0.05)." ||
		packet.Passages[0].Anchor != "results" || len(packet.Clusters) != 2 || packet.Clusters[0].Context["Tissue"] != "gut" ||
		packet.Clusters[1].Context["Tissue"] != "tubule" || packet.Clusters[0].Computed[0].Value != "cib" ||
		len(packet.Review) != 1 || len(packet.Review[0].Rows) != 1 || packet.Review[0].RowCount != 3 ||
		strings.Contains(out.String(), "not-a-source") {
		t.Fatal(out.String())
	}
	out.Reset()
	stderr.Reset()
	if code := runCLI(context.Background(), []string{"pubmed", "markers", "--pmid", "123", "--article", htmlFile}, &out, &stderr, client); code != 1 ||
		!strings.Contains(stderr.String(), "identifiers do not match") || out.Len() != 0 {
		t.Fatalf("conflicting provenance: %d %s %s", code, &out, &stderr)
	}
}

func TestMarkerInlineTableAndUnclassifiedPassage(t *testing.T) {
	article, err := parseMarkerArticle([]byte(`<article><body><sec id="s4"><title>Findings</title>
<p>Not a marker: gene C in ISC/EB.</p>
<table-wrap id="t1"><label>Table 1</label><caption><p>Reported enrichment</p></caption><table><tr>
<th>cell type</th><th>enriched genes</th></tr><tr><td>ISC/EB</td><td>Df31, mamo, and so forth</td></tr></table></table-wrap>
<table-wrap id="t2"><label>Table 2</label><table><tr><th>group 1</th><th>group 2</th><th>gene</th><th>padj</th></tr>
<tr><td>ISC/EB</td><td>EB</td><td>Dl</td><td>0.001</td></tr></table></table-wrap></sec></body></article>`), "s1")
	if err != nil {
		t.Fatal(err)
	}
	p := markerPacket{Cluster: "ISC/EB", reviewRows: 10}
	for _, table := range article.tables {
		p.addTable("s1", table)
	}
	if len(p.Clusters) != 1 || p.Clusters[0].Anchor != "t1" || len(p.Clusters[0].Identification) != 0 ||
		len(p.Clusters[0].Statistical) != 0 || !p.Clusters[0].Enriched[0].Partial || len(p.Review) != 1 ||
		p.Review[0].Anchor != "t2" || article.passages[0].Text != "Not a marker: gene C in ISC/EB." {
		t.Fatalf("unexpected evidence: %+v", p)
	}
}
