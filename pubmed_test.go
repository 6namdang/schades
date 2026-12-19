package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestPubMedSearchCommand(t *testing.T) {
	const abstractXML = `<?xml version="1.0"?>
<PubmedArticleSet>
  <PubmedArticle>
    <MedlineCitation>
      <PMID>31915294</PMID>
      <Article>
        <ArticleTitle>A cell atlas of the adult <i>Drosophila</i> midgut.</ArticleTitle>
        <Abstract>
          <AbstractText>Studies of the adult <i>Drosophila</i> midgut epithelium.</AbstractText>
        </Abstract>
      </Article>
    </MedlineCitation>
  </PubmedArticle>
  <PubmedArticle>
    <MedlineCitation>
      <PMID>11111111</PMID>
      <Article>
        <ArticleTitle>A methods note with no GEO deposit.</ArticleTitle>
        <Abstract>
          <AbstractText Label="BACKGROUND">First section.</AbstractText>
          <AbstractText Label="RESULTS">Second section.</AbstractText>
        </Abstract>
      </Article>
    </MedlineCitation>
  </PubmedArticle>
</PubmedArticleSet>`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch r.URL.Path {
		case "/esearch.fcgi":
			if query.Get("db") != "pubmed" {
				t.Errorf("search did not target PubMed: %s", r.URL.RawQuery)
			}
			switch query.Get("term") {
			case `"Claire Hu"[au]`:
				if query.Get("retmax") != "10" || query.Get("retstart") != "0" {
					t.Errorf("default PubMed pagination: %s", r.URL.RawQuery)
				}
				fmt.Fprint(w, `{"esearchresult":{"count":"3","idlist":["31915294","11111111"]}}`)
			case `"Claire Hu"[au] AND "Harvard"[ad]`:
				fmt.Fprint(w, `{"esearchresult":{"count":"1","idlist":["31915294"]}}`)
			case `31915294[pmid]`:
				fmt.Fprint(w, `{"esearchresult":{"count":"1","idlist":["31915294"]}}`)
			case `"no papers here"[tw]`:
				fmt.Fprint(w, `{"esearchresult":{"count":"0","idlist":[]}}`)
			default:
				t.Errorf("unexpected PubMed term: %q", query.Get("term"))
				http.NotFound(w, r)
			}
		case "/esummary.fcgi":
			switch query.Get("db") {
			case "pubmed":
				switch query.Get("id") {
				case "31915294,11111111":
					fmt.Fprint(w, `{"result":{"uids":["11111111","31915294"],"31915294":{"uid":"31915294","title":"A cell atlas of the adult Drosophila midgut.","fulljournalname":"Proceedings of the National Academy of Sciences of the United States of America","pubdate":"2020 Jan 21","authors":[{"name":"Hung RJ"},{"name":"Hu Y"}],"articleids":[{"idtype":"doi","value":"10.1073/pnas.1916820117"}]},"11111111":{"uid":"11111111","title":"A methods note with no GEO deposit.","fulljournalname":"Example Journal","pubdate":"2021 Jan 1","authors":[{"name":"Hu Y"}],"articleids":[]}}}`)
				case "31915294":
					fmt.Fprint(w, `{"result":{"uids":["31915294"],"31915294":{"uid":"31915294","title":"A cell atlas of the adult Drosophila midgut.","fulljournalname":"Proceedings of the National Academy of Sciences of the United States of America","pubdate":"2020 Jan 21","authors":[{"name":"Hung RJ"},{"name":"Hu Y"}],"articleids":[{"idtype":"doi","value":"10.1073/pnas.1916820117"}]}}}`)
				default:
					t.Errorf("unexpected PubMed summary IDs: %s", query.Get("id"))
					http.NotFound(w, r)
				}
			case "gds":
				if query.Get("id") != "200120537" {
					t.Errorf("unexpected GEO summary IDs: %s", query.Get("id"))
				}
				fmt.Fprint(w, `{"result":{"uids":["200120537"],"200120537":{"accession":"GSE120537","title":"A cell atlas of the adult Drosophila midgut"}}}`)
			default:
				t.Errorf("summary used the wrong database: %s", r.URL.RawQuery)
				http.NotFound(w, r)
			}
		case "/efetch.fcgi":
			if query.Get("db") != "pubmed" || query.Get("retmode") != "xml" {
				t.Errorf("abstract fetch: %s", r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, abstractXML)
		case "/elink.fcgi":
			if query.Get("dbfrom") != "pubmed" || query.Get("db") != "gds" {
				t.Errorf("GEO link lookup: %s", r.URL.RawQuery)
			}
			ids := query["id"]
			if reflect.DeepEqual(ids, []string{"31915294", "11111111"}) {
				fmt.Fprint(w, `{"linksets":[{"ids":["31915294"],"linksetdbs":[{"dbto":"gds","links":["200120537"]}]},{"ids":["11111111"]}]}`)
				return
			}
			if reflect.DeepEqual(ids, []string{"31915294"}) {
				fmt.Fprint(w, `{"linksets":[{"ids":["31915294"],"linksetdbs":[{"dbto":"gds","links":["200120537"]}]}]}`)
				return
			}
			t.Errorf("ELink must keep one result per PMID: %v", ids)
			http.NotFound(w, r)
		case "/geo/series/GSE120nnn/GSE120537/suppl/":
			fmt.Fprint(w, `<title>Index of /suppl</title><a href="GSE120537_counts.csv.gz">Counts</a><a href="GSE120537_metadata.csv.gz">Metadata</a>`)
		case "/geo/series/GSE120nnn/GSE120537/matrix/", "/geo/series/GSE120nnn/GSE120537/soft/", "/geo/series/GSE120nnn/GSE120537/miniml/":
			http.NotFound(w, r)
		default:
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := geoClient{http: server.Client(), eutils: server.URL, ftp: server.URL + "/geo"}
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLI(context.Background(), append([]string{"pubmed", "search"}, args...), &out, &errOut, client)
		return out.String(), errOut.String(), code
	}
	type dataset struct {
		Accession string
		Title     string
		Files     []geoFile
	}
	type paper struct {
		PMID      string
		Title     string
		Abstract  string
		Authors   []string
		Journal   string
		Published string
		DOI       string
		Datasets  []dataset
	}
	type page struct {
		Total      int
		Offset     int
		NextOffset *int `json:"next_offset"`
		Results    []paper
	}
	search := func(t *testing.T, args ...string) page {
		t.Helper()
		out, stderr, status := run(args...)
		var reply page
		if err := json.Unmarshal([]byte(out), &reply); err != nil || status != 0 || stderr != "" {
			t.Fatalf("expected JSON, got %q; stderr %q; exit %d: %v", out, stderr, status, err)
		}
		return reply
	}

	t.Run("returns complete papers with linked GEO files", func(t *testing.T) {
		reply := search(t, "--name", "Claire Hu")
		if reply.Total != 3 || reply.Offset != 0 || reply.NextOffset == nil || *reply.NextOffset != 2 || len(reply.Results) != 2 {
			t.Fatalf("unexpected page: %+v", reply)
		}
		got := reply.Results[0]
		if got.PMID != "31915294" || got.Title != "A cell atlas of the adult Drosophila midgut." ||
			got.Abstract != "Studies of the adult Drosophila midgut epithelium." ||
			!reflect.DeepEqual(got.Authors, []string{"Hung RJ", "Hu Y"}) ||
			got.Journal != "Proceedings of the National Academy of Sciences of the United States of America" ||
			got.Published != "2020 Jan 21" || got.DOI != "10.1073/pnas.1916820117" ||
			len(got.Datasets) != 1 || got.Datasets[0].Accession != "GSE120537" ||
			len(got.Datasets[0].Files) != 2 || got.Datasets[0].Files[0].Name != "GSE120537_counts.csv.gz" ||
			got.Datasets[0].Files[1].URL != server.URL+"/geo/series/GSE120nnn/GSE120537/suppl/GSE120537_metadata.csv.gz" {
			t.Fatalf("incomplete paper result: %+v", got)
		}
		empty := reply.Results[1]
		if empty.PMID != "11111111" || empty.Abstract != "First section. Second section." ||
			empty.Datasets == nil || len(empty.Datasets) != 0 {
			t.Fatalf("paper without GEO should still be complete: %+v", empty)
		}
	})
	t.Run("combines filters and looks up one PMID", func(t *testing.T) {
		combined := search(t, "--name", "Claire Hu", "--affiliation", "Harvard")
		if combined.Total != 1 || len(combined.Results) != 1 || combined.Results[0].PMID != "31915294" {
			t.Fatalf("combined filters: %+v", combined)
		}
		byID := search(t, "--pmid", "31915294")
		if byID.Total != 1 || byID.Results[0].Datasets[0].Accession != "GSE120537" {
			t.Fatalf("PMID lookup: %+v", byID)
		}
	})
	t.Run("empty results stay an empty array", func(t *testing.T) {
		reply := search(t, "--keyword", "no papers here")
		if reply.Total != 0 || reply.NextOffset != nil || reply.Results == nil || len(reply.Results) != 0 {
			t.Fatalf("expected empty results: %+v", reply)
		}
	})
	t.Run("invalid arguments fail without a network request", func(t *testing.T) {
		for _, args := range [][]string{
			{},
			{"--name", " "},
			{"--name", `"Claire"`},
			{"--pmid", "abc"},
			{"--name", "Claire Hu", "--limit", "51"},
			{"--name", "Claire Hu", "--offset", "-1"},
		} {
			if out, stderr, status := run(args...); out != "" || stderr == "" || status != 2 {
				t.Fatalf("invalid args %q: stdout %q, stderr %q, status %d", args, out, stderr, status)
			}
		}
	})
}
