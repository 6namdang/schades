package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPubMedBodyCommand(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/elink.fcgi":
			if r.URL.Query().Get("dbfrom") != "pubmed" || r.URL.Query().Get("linkname") != "pubmed_pmc" {
				t.Errorf("PMC link lookup: %s", r.URL.RawQuery)
			}
			switch r.URL.Query().Get("id") {
			case "31915294":
				fmt.Fprint(w, `{"linksets":[{"ids":["31915294"],"linksetdbs":[{"dbto":"pmc","linkname":"pubmed_pmc","links":["6983450"]}]}]}`)
			case "11111111":
				fmt.Fprint(w, `{"linksets":[{"ids":["11111111"],"linksetdbs":[{"dbto":"pmc","linkname":"pubmed_pmc","links":["111"]}]}]}`)
			case "22222222":
				fmt.Fprint(w, `{"linksets":[{"ids":["22222222"]}]}`)
			default:
				t.Errorf("unexpected PMID %s", r.URL.Query().Get("id"))
				http.NotFound(w, r)
			}
		case r.URL.Path == "/efetch.fcgi":
			if r.URL.Query().Get("db") != "pmc" {
				t.Errorf("full-text fetch used the wrong database: %s", r.URL.RawQuery)
			}
			switch r.URL.Query().Get("id") {
			case "6983450":
				fmt.Fprint(w, `<pmc-articleset><article><front><article-meta><article-id pub-id-type="pmc">6983450</article-id><title-group><article-title>A cell atlas of the adult Drosophila midgut.</article-title></title-group><abstract><p>Recovered known markers.</p></abstract></article-meta></front><!--The publisher of this article does not allow downloading of the full text in XML form.--></article></pmc-articleset>`)
			case "111":
				fmt.Fprint(w, `<pmc-articleset><article><front><article-meta><title-group><article-title>Open full text.</article-title></title-group></article-meta></front><body><sec><title>Results</title><p>ISC/EB cells express Dl and esg.</p></sec></body></article></pmc-articleset>`)
			default:
				http.NotFound(w, r)
			}
		case r.URL.Path == "/articles/PMC6983450/":
			fmt.Fprint(w, `<html><body><section class="body main-article-body"><section class="abstract"><p>Recovered known markers.</p></section><p>One cluster, ISC and EB progenitors (ISC/EB), is based on the expression of <em>Dl</em> and <em>esg</em>.</p></section></body></html>`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := geoClient{http: server.Client(), eutils: server.URL, pmc: server.URL}
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLI(context.Background(), append([]string{"pubmed", "body"}, args...), &out, &errOut, client)
		return out.String(), errOut.String(), code
	}

	t.Run("returns the paper body when PMC XML includes it", func(t *testing.T) {
		out, stderr, status := run("--pmid", "11111111")
		var got struct {
			PMID, PMCID, Title, Body, Source string
			Available                        bool
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || status != 0 || stderr != "" {
			t.Fatalf("expected JSON, got %q; stderr %q; exit %d: %v", out, stderr, status, err)
		}
		if !got.Available || got.PMID != "11111111" || got.PMCID != "PMC111" ||
			!strings.Contains(got.Body, "ISC/EB cells express Dl and esg.") {
			t.Fatalf("unexpected XML body: %+v", got)
		}
	})
	t.Run("falls back to the public PMC page when XML omits the body", func(t *testing.T) {
		out, stderr, status := run("--pmid", "31915294")
		var got struct {
			PMID, PMCID, Body string
			BodySource        string `json:"body_source"`
			Available         bool
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || status != 0 || stderr != "" {
			t.Fatalf("expected JSON, got %q; stderr %q; exit %d: %v", out, stderr, status, err)
		}
		if !got.Available || got.PMCID != "PMC6983450" || got.BodySource != "pmc-html" ||
			!strings.Contains(got.Body, "based on the expression of Dl and esg") {
			t.Fatalf("unexpected HTML body: %+v", got)
		}
	})
	t.Run("reports when no public full text is linked", func(t *testing.T) {
		out, stderr, status := run("--pmid", "22222222")
		var got struct {
			Available bool
			BodyError string `json:"body_error"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || status != 0 || stderr != "" {
			t.Fatalf("expected JSON, got %q; stderr %q; exit %d: %v", out, stderr, status, err)
		}
		if got.Available || got.BodyError == "" {
			t.Fatalf("missing full text should be explicit: %+v", got)
		}
	})
	t.Run("rejects an invalid PMID", func(t *testing.T) {
		if out, stderr, status := run("--pmid", "abc"); out != "" || stderr == "" || status != 2 {
			t.Fatalf("invalid PMID: %q %q %d", out, stderr, status)
		}
	})
}
