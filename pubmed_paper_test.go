package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func gzipText(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPubMedPMIDLookupReturnsPaperAndGEO(t *testing.T) {
	const soft = `^SERIES = GSE120537
!Series_status = Public
!Series_overall_design = adult female midgut
^SAMPLE = GSM1
!Sample_source_name_ch1 = midgut
!Sample_characteristics_ch1 = Sex: female
!Sample_characteristics_ch1 = age: 7-day old adult
`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch {
		case r.URL.Path == "/esearch.fcgi" && query.Get("db") == "pubmed":
			switch query.Get("term") {
			case "31915294[pmid]":
				fmt.Fprint(w, `{"esearchresult":{"count":"1","idlist":["31915294"]}}`)
			case `"single"[tw] AND "cell"[tw]`:
				fmt.Fprint(w, `{"esearchresult":{"count":"1","idlist":["31915294"]}}`)
			default:
				t.Errorf("unexpected PubMed term %q", query.Get("term"))
				http.NotFound(w, r)
			}
		case r.URL.Path == "/esearch.fcgi" && query.Get("db") == "gds":
			fmt.Fprint(w, `{"esearchresult":{"idlist":["200120537"]}}`)
		case r.URL.Path == "/esummary.fcgi" && query.Get("db") == "pubmed":
			fmt.Fprint(w, `{"result":{"uids":["31915294"],"31915294":{"uid":"31915294","title":"A cell atlas of the adult Drosophila midgut.","fulljournalname":"PNAS","pubdate":"2020 Jan 21","authors":[{"name":"Hung RJ"}],"articleids":[]}}}`)
		case r.URL.Path == "/esummary.fcgi":
			fmt.Fprint(w, `{"result":{"uids":["200120537"],"200120537":{"accession":"GSE120537","title":"A cell atlas of the adult Drosophila midgut","taxon":"Drosophila melanogaster","pubmedids":["31915294"]}}}`)
		case r.URL.Path == "/efetch.fcgi" && query.Get("db") == "pubmed":
			fmt.Fprint(w, `<PubmedArticleSet><PubmedArticle><MedlineCitation><PMID>31915294</PMID><Article><Abstract><AbstractText>Recovered known markers.</AbstractText></Abstract></Article></MedlineCitation></PubmedArticle></PubmedArticleSet>`)
		case r.URL.Path == "/efetch.fcgi" && query.Get("db") == "pmc":
			fmt.Fprint(w, `<pmc-articleset><article><front><article-meta><title-group><article-title>A cell atlas of the adult Drosophila midgut.</article-title></title-group></article-meta></front><body><p>ISC/EB is based on the expression of Dl and esg.</p></body></article></pmc-articleset>`)
		case r.URL.Path == "/elink.fcgi" && query.Get("db") == "gds":
			fmt.Fprint(w, `{"linksets":[{"ids":["31915294"],"linksetdbs":[{"dbto":"gds","links":["200120537"]}]}]}`)
		case r.URL.Path == "/elink.fcgi" && query.Get("linkname") == "pubmed_pmc":
			fmt.Fprint(w, `{"linksets":[{"ids":["31915294"],"linksetdbs":[{"dbto":"pmc","linkname":"pubmed_pmc","links":["6983450"]}]}]}`)
		case r.URL.Path == "/geo/series/GSE120nnn/GSE120537/suppl/":
			fmt.Fprint(w, `<title>Index of /suppl</title><a href="GSE120537_metadata.csv.gz">Metadata</a><a href="GSE120537_counts.csv.gz">Counts</a>`)
		case r.URL.Path == "/geo/series/GSE120nnn/GSE120537/matrix/":
			fmt.Fprint(w, `<title>Index of /matrix</title><a href="GSE120537_series_matrix.txt.gz">Matrix</a>`)
		case r.URL.Path == "/geo/series/GSE120nnn/GSE120537/soft/":
			fmt.Fprint(w, `<title>Index of /soft</title><a href="GSE120537_family.soft.gz">SOFT</a>`)
		case r.URL.Path == "/geo/series/GSE120nnn/GSE120537/miniml/":
			http.NotFound(w, r)
		case r.URL.Path == "/geo/series/GSE120nnn/GSE120537/soft/GSE120537_family.soft.gz":
			w.Write(gzipText(t, soft))
		case r.URL.Path == "/geo/series/GSE120nnn/GSE120537/suppl/GSE120537_metadata.csv.gz":
			w.Write(gzipText(t, "cell,celltype,sex\ncell1,ISC/EB,female\n"))
		case r.URL.Path == "/geo/series/GSE120nnn/GSE120537/matrix/GSE120537_series_matrix.txt.gz":
			w.Write(gzipText(t, "!Series_title = atlas\n"))
		case strings.HasSuffix(r.URL.Path, "GSE120537_counts.csv.gz"):
			t.Errorf("count matrix contents should not be fetched: %s", r.URL.Path)
			http.NotFound(w, r)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := geoClient{http: server.Client(), eutils: server.URL, ftp: server.URL + "/geo", pmc: server.URL}

	t.Run("pmid lookup returns body, GEO details, and small metadata contents", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := runCLI(context.Background(), []string{"pubmed", "search", "--pmid", "31915294"}, &out, &errOut, client)
		var page struct {
			Results []struct {
				PMID     string
				Body     string
				Datasets []struct {
					Accession string
					Details   *struct {
						Samples []struct {
							Characteristics []string
						}
					}
					Files []struct {
						Name, URL, Content string
					}
				}
			}
		}
		if err := json.Unmarshal(out.Bytes(), &page); err != nil || code != 0 || errOut.Len() != 0 {
			t.Fatalf("pmid lookup: %q %q %d %v", out.String(), errOut.String(), code, err)
		}
		if len(page.Results) != 1 || !strings.Contains(page.Results[0].Body, "Dl and esg") {
			t.Fatalf("pmid lookup missing body: %+v", page.Results)
		}
		ds := page.Results[0].Datasets[0]
		if ds.Accession != "GSE120537" || ds.Details == nil || len(ds.Details.Samples) != 1 ||
			!strings.Contains(strings.Join(ds.Details.Samples[0].Characteristics, ","), "Sex: female") {
			t.Fatalf("pmid lookup missing GEO details: %+v", ds)
		}
		var metadata, counts string
		for _, file := range ds.Files {
			if file.Name == "GSE120537_metadata.csv.gz" {
				metadata = file.Content
			}
			if file.Name == "GSE120537_counts.csv.gz" {
				counts = file.Content
				if file.URL == "" {
					t.Fatal("count matrix URL missing")
				}
			}
		}
		if !strings.Contains(metadata, "ISC/EB") || counts != "" {
			t.Fatalf("metadata content %q counts content %q", metadata, counts)
		}
	})
	t.Run("a one-result keyword search stays abstract and file URLs only", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := runCLI(context.Background(), []string{"pubmed", "search", "--keyword", "single cell"}, &out, &errOut, client)
		var page struct {
			Results []struct {
				Body     string
				Datasets []struct {
					Details any
					Files   []struct{ Content string }
				}
			}
		}
		if err := json.Unmarshal(out.Bytes(), &page); err != nil || code != 0 || errOut.Len() != 0 {
			t.Fatalf("keyword search: %q %q %d %v", out.String(), errOut.String(), code, err)
		}
		if len(page.Results) != 1 || page.Results[0].Body != "" {
			t.Fatalf("keyword search should not include body: %+v", page.Results)
		}
		if len(page.Results[0].Datasets) != 1 || page.Results[0].Datasets[0].Details != nil {
			t.Fatalf("keyword search should not include GEO details: %+v", page.Results[0].Datasets)
		}
		for _, file := range page.Results[0].Datasets[0].Files {
			if file.Content != "" {
				t.Fatalf("keyword search should not include file contents: %+v", file)
			}
		}
	})
}
