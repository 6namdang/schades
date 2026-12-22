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

func TestStructuredSearchRelaxation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch r.URL.Path {
		case "/esearch.fcgi":
			switch query.Get("db") {
			case "gds":
				switch query.Get("term") {
				case `(midgut) AND gse[ETYP] AND "Drosophila melanogaster"[Organism] AND "midgut"[Sample Source] AND "adult"[Attribute] AND "female"[Attribute]`:
					fmt.Fprint(w, `{"esearchresult":{"count":"0","idlist":[]}}`)
				case `(midgut) AND gse[ETYP] AND "Drosophila melanogaster"[Organism] AND "midgut"[Sample Source] AND "adult"[Attribute]`:
					fmt.Fprint(w, `{"esearchresult":{"count":"1","idlist":["200120537"]}}`)
				case `(none) AND gse[ETYP] AND "Drosophila melanogaster"[Organism] AND "midgut"[Sample Source] AND "adult"[Attribute] AND "female"[Attribute]`,
					`(none) AND gse[ETYP] AND "Drosophila melanogaster"[Organism] AND "midgut"[Sample Source] AND "adult"[Attribute]`,
					`(none) AND gse[ETYP] AND "Drosophila melanogaster"[Organism] AND "midgut"[Sample Source]`,
					`(none) AND gse[ETYP] AND "Drosophila melanogaster"[Organism]`:
					fmt.Fprint(w, `{"esearchresult":{"count":"0","idlist":[]}}`)
				default:
					t.Errorf("unexpected GEO term: %q", query.Get("term"))
					http.NotFound(w, r)
				}
			case "pubmed":
				switch query.Get("term") {
				case `"single"[tw] AND "cell"[tw] AND "Drosophila melanogaster"[tw] AND "midgut"[tw] AND "adult"[tw] AND "female"[tw]`:
					fmt.Fprint(w, `{"esearchresult":{"count":"0","idlist":[]}}`)
				case `"single"[tw] AND "cell"[tw] AND "Drosophila melanogaster"[tw] AND "midgut"[tw] AND "adult"[tw]`:
					fmt.Fprint(w, `{"esearchresult":{"count":"1","idlist":["31915294"]}}`)
				default:
					t.Errorf("unexpected PubMed term: %q", query.Get("term"))
					http.NotFound(w, r)
				}
			default:
				t.Errorf("unexpected database: %s", r.URL.RawQuery)
				http.NotFound(w, r)
			}
		case "/esummary.fcgi":
			switch query.Get("db") {
			case "gds", "":
				fmt.Fprint(w, `{"result":{"uids":["200120537"],"200120537":{"accession":"GSE120537","title":"A cell atlas of the adult Drosophila midgut","taxon":"Drosophila melanogaster"}}}`)
			case "pubmed":
				fmt.Fprint(w, `{"result":{"uids":["31915294"],"31915294":{"uid":"31915294","title":"A cell atlas of the adult Drosophila midgut.","fulljournalname":"PNAS","pubdate":"2020 Jan 21","authors":[{"name":"Hung RJ"}],"articleids":[]}}}`)
			}
		case "/efetch.fcgi":
			fmt.Fprint(w, `<PubmedArticleSet><PubmedArticle><MedlineCitation><PMID>31915294</PMID><Article><Abstract><AbstractText>Midgut atlas.</AbstractText></Abstract></Article></MedlineCitation></PubmedArticle></PubmedArticleSet>`)
		case "/elink.fcgi":
			fmt.Fprint(w, `{"linksets":[{"ids":["31915294"]}]}`)
		default:
			t.Errorf("unexpected endpoint: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := geoClient{http: server.Client(), eutils: server.URL, ftp: server.URL + "/geo"}

	t.Run("GEO search drops sex after zero matches", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := runCLI(context.Background(), []string{"geo", "search", "midgut", "--species", "Drosophila melanogaster", "--tissue", "midgut", "--stage", "adult", "--sex", "female"}, &out, &errOut, client)
		var page struct {
			Total       int
			MatchedWith []string `json:"matched_with"`
			Relaxed     []string `json:"relaxed"`
			Results     []struct{ Accession string }
		}
		if err := json.Unmarshal(out.Bytes(), &page); err != nil || code != 0 || errOut.Len() != 0 {
			t.Fatalf("GEO search: %q %q %d %v", out.String(), errOut.String(), code, err)
		}
		if page.Total != 1 || len(page.Results) != 1 || page.Results[0].Accession != "GSE120537" ||
			!reflect.DeepEqual(page.MatchedWith, []string{"species", "tissue", "stage"}) ||
			!reflect.DeepEqual(page.Relaxed, []string{"sex"}) {
			t.Fatalf("unexpected relaxed GEO page: %+v", page)
		}
	})
	t.Run("GEO search declares no match after relaxing tissue", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := runCLI(context.Background(), []string{"geo", "search", "none", "--species", "Drosophila melanogaster", "--tissue", "midgut", "--stage", "adult", "--sex", "female"}, &out, &errOut, client)
		var page struct {
			Total       int
			MatchedWith []string `json:"matched_with"`
			Relaxed     []string `json:"relaxed"`
			Results     []any
		}
		if err := json.Unmarshal(out.Bytes(), &page); err != nil || code != 0 || errOut.Len() != 0 {
			t.Fatalf("GEO search: %q %q %d %v", out.String(), errOut.String(), code, err)
		}
		if page.Total != 0 || len(page.Results) != 0 ||
			!reflect.DeepEqual(page.MatchedWith, []string{"species"}) ||
			!reflect.DeepEqual(page.Relaxed, []string{"sex", "stage", "tissue"}) {
			t.Fatalf("expected an explicit no-match page: %+v", page)
		}
	})
	t.Run("PubMed search drops sex after zero matches", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := runCLI(context.Background(), []string{"pubmed", "search", "--keyword", "single cell", "--species", "Drosophila melanogaster", "--tissue", "midgut", "--stage", "adult", "--sex", "female"}, &out, &errOut, client)
		var page struct {
			Total       int
			MatchedWith []string `json:"matched_with"`
			Relaxed     []string `json:"relaxed"`
			Results     []struct{ PMID string }
		}
		if err := json.Unmarshal(out.Bytes(), &page); err != nil || code != 0 || errOut.Len() != 0 {
			t.Fatalf("PubMed search: %q %q %d %v", out.String(), errOut.String(), code, err)
		}
		if page.Total != 1 || len(page.Results) != 1 || page.Results[0].PMID != "31915294" ||
			!reflect.DeepEqual(page.Relaxed, []string{"sex"}) {
			t.Fatalf("unexpected relaxed PubMed page: %+v", page)
		}
	})
	t.Run("structured search without species or tissue is rejected", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := runCLI(context.Background(), []string{"geo", "search", "midgut", "--sex", "female"}, &out, &errOut, client)
		if out.Len() != 0 || code != 2 || errOut.Len() == 0 {
			t.Fatalf("incomplete structured search should fail: %q %q %d", out.String(), errOut.String(), code)
		}
	})
}

func TestPubMedTitleAndKeywordsScopeEveryTerm(t *testing.T) {
	o, err := parsePubMedSearch([]string{"--title", "A cell atlas of the adult Drosophila midgut.", "--keyword", "stem AND enteroblast", "--doi", "10.1073/pnas.1916820117"})
	if err != nil {
		t.Fatal(err)
	}
	want := `"cell"[ti] AND "atlas"[ti] AND "adult"[ti] AND "Drosophila"[ti] AND "midgut."[ti] AND "stem"[tw] AND "AND"[tw] AND "enteroblast"[tw] AND "10.1073/pnas.1916820117"[aid]`
	if got := o.term(); got != want {
		t.Fatalf("got %s; want %s", got, want)
	}
}
