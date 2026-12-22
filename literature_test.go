package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestLiteratureVerifiesCohortsBeforeRelaxing(t *testing.T) {
	const full = `("Drosophila melanogaster"[tw] OR "Drosophila"[tw]) AND "midgut"[tw] AND "adult"[tw] AND "female"[tw]`
	const relaxed = `("Drosophila melanogaster"[tw] OR "Drosophila"[tw]) AND "midgut"[tw] AND "adult"[tw]`
	var attempts []string
	var sampleReads int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/esearch.fcgi" && q.Get("db") == "pubmed":
			if q.Get("sort") != "relevance" {
				t.Errorf("expected a relevance-ranked PubMed page: %s", q.Encode())
			}
			term := q.Get("term")
			attempts = append(attempts, term)
			switch term {
			case full:
				fmt.Fprint(w, `{"esearchresult":{"count":"1","idlist":["101"],"querytranslation":"full query"}}`)
			case relaxed:
				fmt.Fprint(w, `{"esearchresult":{"count":"2","idlist":["101","102"]}}`)
			default:
				t.Errorf("unexpected fallback: %s", term)
				http.NotFound(w, r)
			}
		case r.URL.Path == "/esummary.fcgi" && q.Get("db") == "pubmed":
			fmt.Fprint(w, `{"result":{"101":{"title":"Female midgut is mentioned","articleids":[{"idtype":"doi","value":"10.1234/fixture"}]},"102":{"title":"Early-stage comparison"}}}`)
		case r.URL.Path == "/elink.fcgi" && q.Get("db") == "gds":
			id := q.Get("id")
			fmt.Fprintf(w, `{"linksets":[{"ids":[%q],"linksetdbs":[{"links":[%q]}]}]}`, id, "200000"+id)
		case r.URL.Path == "/esummary.fcgi" && q.Get("db") == "gds":
			id := q.Get("id")
			fmt.Fprintf(w, `{"result":{%q:{"accession":%q,"title":"Fixture series"}}}`, id, "GSE"+strings.TrimPrefix(id, "200000"))
		case r.URL.Path == "/sample-metadata":
			if q.Get("targ") != "all" || q.Get("form") != "text" || q.Get("view") != "brief" {
				t.Errorf("not a metadata-only request: %s", r.URL)
			}
			sampleReads++
			switch q.Get("acc") {
			case "GSE101":
				fmt.Fprint(w, `^SERIES = GSE101
!Series_last_update_date = Dec 17 2020
!Series_sample_id = GSM1011
!Series_sample_id = GSM1012
^SAMPLE = GSM1011
!Sample_organism_ch1 = Drosophila melanogaster
!Sample_source_name_ch1 = dissected gut
!Sample_characteristics_ch1 = tissue: midgut
!Sample_characteristics_ch1 = age: 7-day old adult
!Sample_characteristics_ch1 = sex: male
^SAMPLE = GSM1012
!Sample_organism_ch1 = Drosophila melanogaster
!Sample_characteristics_ch1 = tissue: brain
!Sample_characteristics_ch1 = stage: adult
!Sample_characteristics_ch1 = sex: female
`)
			case "GSE102":
				fmt.Fprint(w, `^SERIES = GSE102
!Series_sample_id = GSM1021
^SAMPLE = GSM1021
!Sample_organism_ch1 = Drosophila melanogaster
!Sample_characteristics_ch1 = tissue: midgut
!Sample_characteristics_ch1 = sex: female
`)
			}
		case r.URL.Path == "/efetch.fcgi" && q.Get("db") == "pubmed":
			id := q.Get("id")
			fmt.Fprintf(w, `<PubmedArticleSet><PubmedArticle><MedlineCitation><PMID>%s</PMID></MedlineCitation></PubmedArticle></PubmedArticleSet>`, id)
		case r.URL.Path == "/elink.fcgi" && q.Get("db") == "pmc":
			fmt.Fprint(w, `{"linksets":[]}`)
		default:
			t.Errorf("unexpected request (no GEO files or atlas requests): %s %s", r.URL.Path, q.Encode())
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	var out, stderr bytes.Buffer
	client := geoClient{http: rewriteLiteratureTestClient(server), eutils: server.URL}
	code := runCLI(context.Background(), []string{
		"pubmed", "literature", "--species", "Drosophila melanogaster", "--tissue", "midgut", "--stage", "adult", "--sex", "female",
	}, &out, &stderr, client)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	var result struct {
		Schema  string `json:"schema_version"`
		Status  string
		Relaxed []string
		Matches []struct {
			PMID    string
			Cohorts []string
		}
		Studies []struct {
			PMID, DOI string
			Cohorts   []struct {
				ID     string
				Fields map[string]struct {
					Status   string
					Evidence []struct{ Value, Locator, Source string }
				}
			}
		}
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(attempts, []string{full, relaxed}) || sampleReads != 2 ||
		result.Schema != "1" || result.Status != "matched" || !reflect.DeepEqual(result.Relaxed, []string{"sex"}) ||
		len(result.Matches) != 1 || result.Matches[0].PMID != "101" ||
		!reflect.DeepEqual(result.Matches[0].Cohorts, []string{"GSE101/GSM1011/ch1"}) || len(result.Studies) != 2 {
		t.Fatalf("attempts %v, sample reads %d: %s", attempts, sampleReads, &out)
	}
	male := result.Studies[0].Cohorts[0].Fields["sex"]
	if result.Studies[0].DOI != "10.1234/fixture" || male.Status != "mismatch" || len(male.Evidence) != 1 ||
		male.Evidence[0].Value != "male" || !strings.Contains(male.Evidence[0].Locator, "GSM1011") ||
		result.Studies[1].Cohorts[0].Fields["stage"].Status != "unknown" {
		t.Fatal(out.String())
	}
}

type literatureTestTransport struct {
	transport http.RoundTripper
	server    *url.URL
}

func (c literatureTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "www.ncbi.nlm.nih.gov" && req.URL.Path == "/geo/query/acc.cgi" {
		req = req.Clone(req.Context())
		req.URL.Scheme, req.URL.Host, req.URL.Path = c.server.Scheme, c.server.Host, "/sample-metadata"
	}
	return c.transport.RoundTrip(req)
}

func rewriteLiteratureTestClient(server *httptest.Server) *http.Client {
	client := *server.Client()
	base, _ := url.Parse(server.URL)
	client.Transport = literatureTestTransport{client.Transport, base}
	return &client
}

func TestLiteratureKeepsChannelsAndRejectsUnsupportedContext(t *testing.T) {
	const brief = `^SERIES = GSE1
!Series_sample_id = GSM1
^SAMPLE = GSM1
!Sample_organism_ch1 = Drosophila melanogaster
!Sample_characteristics_ch1 = tissue: gut
!Sample_characteristics_ch1 = stage: adult
!Sample_characteristics_ch1 = sex: female
!Sample_organism_ch2 = Mus musculus
!Sample_characteristics_ch2 = tissue: midgut
!Sample_characteristics_ch2 = stage: adult
!Sample_characteristics_ch2 = sex: female
!Sample_library_strategy = RNA-Seq
^SAMPLE = GSM999
!Sample_organism_ch1 = Drosophila melanogaster
!Sample_characteristics_ch1 = tissue: midgut
!Sample_characteristics_ch1 = assay: scRNA-seq
`
	context := sampleFields{species: "Drosophila melanogaster", tissue: "midgut", stage: "adult", sex: "female", assay: "scRNA-seq"}
	details, err := parseSeriesSOFT(strings.NewReader(brief), "GSE1")
	if err != nil {
		t.Fatal(err)
	}
	cohorts := literatureGEOCohorts("GSE1", details.Samples, details.sampleIDs, "geo-GSE1", context)
	if len(cohorts) != 2 || cohorts[0].Fields["tissue"].Status != "unknown" || cohorts[0].Fields["assay"].Status != "unknown" ||
		cohorts[1].Fields["species"].Status != "mismatch" {
		t.Fatalf("unexpected cohorts: %+v", cohorts)
	}
	for _, tier := range literatureTiers(context) {
		if got := citedLiteratureMatches([]literatureStudy{{PMID: "1", Cohorts: cohorts}}, tier); len(got) != 0 {
			t.Fatalf("verification mixed GEO channels or promoted broad tissue/RNA-seq metadata: %+v", got)
		}
	}
}

func TestLiteratureConflictingSampleEvidenceIsNotExact(t *testing.T) {
	target := sampleFields{species: "Drosophila melanogaster", tissue: "midgut", stage: "6-8 days adult", sex: "female"}
	makeCohort := func(id, sex, stage string) literatureCohort {
		context := map[string][]literatureEvidence{
			"species": {{Source: id, Value: "Drosophila melanogaster"}},
			"tissue":  {{Source: id, Value: "midgut"}},
			"sex":     {{Source: id, Value: sex}},
			"stage":   {{Source: id, Value: stage}},
		}
		cohort := makeLiteratureCohort(id, context, target)
		cohort.Sample = "GSM1"
		return cohort
	}
	cohorts := reconcileLiteratureCohorts(
		[]literatureCohort{makeCohort("geo", "female", "7-day old adult")},
		[]literatureCohort{makeCohort("article", "male", "7-day old adult")}, target,
	)
	if len(cohorts) != 1 || cohorts[0].Fields["sex"].Status != "conflicting" ||
		cohorts[0].Fields["stage"].Status != "match" || len(cohorts[0].Fields["sex"].Evidence) != 2 {
		t.Fatalf("sample reconciliation: %+v", cohorts)
	}
	if got := citedLiteratureMatches([]literatureStudy{{PMID: "1", Cohorts: cohorts}}, literatureTiers(target)[0]); len(got) != 0 {
		t.Fatal("conflicting fields satisfied the exact tier")
	}
	if got := literatureCompare("stage", "6-8 days adult", "7-9 days adult"); got != "unknown" {
		t.Fatalf("overlapping ages cannot establish a full match: %s", got)
	}
	if got := literatureCompare("assay", "snRNA-seq", "single-cell RNA-seq"); got != "mismatch" {
		t.Fatalf("different assay modalities must not match: %s", got)
	}
	if got := literatureCompare("sex", "female,unknown", "female"); got != "unknown" {
		t.Fatalf("a partially unknown mixture cannot establish equivalence: %s", got)
	}
}

func TestLiteratureLinksArticleEvidenceDespiteBlockedSupplement(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/esummary.fcgi" && q.Get("db") == "pubmed":
			fmt.Fprint(w, `{"result":{"101":{"title":"A study","articleids":[{"idtype":"doi","value":"10.1234/fixture"}]}}}`)
		case r.URL.Path == "/elink.fcgi" && q.Get("db") == "gds":
			fmt.Fprint(w, `{"linksets":[{"ids":["101"]}]}`)
		case r.URL.Path == "/elink.fcgi" && q.Get("db") == "pmc":
			fmt.Fprint(w, `{"linksets":[{"linksetdbs":[{"linkname":"pubmed_pmc","links":["6983450"]}]}]}`)
		case r.URL.Path == "/efetch.fcgi" && q.Get("db") == "pubmed":
			fmt.Fprint(w, `<PubmedArticleSet><PubmedArticle><MedlineCitation><PMID>101</PMID></MedlineCitation></PubmedArticle></PubmedArticleSet>`)
		case r.URL.Path == "/cloud/":
			fmt.Fprint(w, `<ListBucketResult>
<Contents><Key>PMC6983450.1/PMC6983450.1.xml</Key><Size>2000</Size></Contents>
<Contents><Key>PMC6983450.1/blocked.xlsx</Key><Size>200</Size></Contents>
</ListBucketResult>`)
		case r.URL.Path == "/cloud/PMC6983450.1/PMC6983450.1.xml":
			fmt.Fprint(w, `<article xmlns:xlink="http://www.w3.org/1999/xlink">
<front><article-meta><article-id pub-id-type="pmid">101</article-id></article-meta></front>
<body><sec id="methods"><title>Materials and Methods</title><p>We compared two cohorts.</p>
<table-wrap id="metadata"><label>Table 1</label><table>
<tr><th>sample id</th><th>species</th><th>tissue</th><th>age</th><th>sex</th></tr>
<tr><td>cohort-A</td><td>Drosophila melanogaster</td><td>midgut</td><td>7-day old adult</td><td>female</td></tr>
</table></table-wrap></sec>
<sec id="results"><title>Results</title><table-wrap id="labels"><label>Table 2</label><table>
<tr><th>cell type</th><th>markers used for identity</th></tr>
<tr><td>ISC/EB</td><td>Dl, esg</td></tr><tr><td>EB</td><td>klu</td></tr>
</table></table-wrap>
<supplementary-material><media xlink:href="blocked.xlsx"/></supplementary-material></sec></body></article>`)
		case r.URL.Path == "/cloud/PMC6983450.1/blocked.xlsx":
			http.Error(w, "unavailable on this endpoint", http.StatusForbidden)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	var out, stderr bytes.Buffer
	client := geoClient{http: server.Client(), eutils: server.URL, pmc: server.URL, pmcCloud: server.URL + "/cloud"}
	code := runCLI(context.Background(), []string{
		"pubmed", "literature", "--pmid", "101", "--species", "Drosophila melanogaster", "--tissue", "midgut",
		"--stage", "adult", "--sex", "female", "--cluster", "ISC/EB",
	}, &out, &stderr, client)
	var page literatureResult
	if code != 0 || json.Unmarshal(out.Bytes(), &page) != nil || len(page.Matches) != 1 ||
		len(page.Relaxed) != 0 || len(page.Studies) != 1 {
		t.Fatalf("exit %d %s %s", code, &stderr, &out)
	}
	paper := page.Studies[0]
	if paper.PMCID != "PMC6983450" || paper.Evidence == nil || len(paper.Evidence.Clusters) != 1 ||
		paper.Evidence.Clusters[0].Identification[0].Value != "Dl, esg" {
		t.Fatal(out.String())
	}
	f := paper.Cohorts[0].Fields["tissue"].Evidence[0]
	if f.Locator != "Table 1 row 2 column C (tissue)" || !slices.ContainsFunc(paper.Sources, func(s markerSource) bool {
		return s.ID == f.Source && s.SHA256 != ""
	}) || !slices.ContainsFunc(paper.Sources, func(s markerSource) bool {
		return s.Name == "blocked.xlsx" && s.Status == "blocked"
	}) {
		t.Fatal(out.String())
	}
}

func TestLiteratureTitleDiscoveryWithPublicArticleAndBioStudiesFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/esearch.fcgi" && q.Get("db") == "pubmed":
			if q.Get("term") != `"Fixture"[ti] AND "midgut"[ti] AND "atlas"[ti]` {
				t.Errorf("a known title should not require context words in the PubMed index: %s", q.Get("term"))
			}
			fmt.Fprint(w, `{"esearchresult":{"count":"1","idlist":["101"]}}`)
		case r.URL.Path == "/esummary.fcgi" && q.Get("db") == "pubmed":
			fmt.Fprint(w, `{"result":{"101":{"title":"Fixture midgut atlas"}}}`)
		case r.URL.Path == "/elink.fcgi" && q.Get("db") == "gds":
			fmt.Fprint(w, `{"linksets":[{"ids":["101"]}]}`)
		case r.URL.Path == "/elink.fcgi" && q.Get("db") == "pmc":
			fmt.Fprint(w, `{"linksets":[{"linksetdbs":[{"linkname":"pubmed_pmc","links":["6983450"]}]}]}`)
		case r.URL.Path == "/efetch.fcgi" && q.Get("db") == "pubmed":
			fmt.Fprint(w, `<PubmedArticleSet><PubmedArticle><MedlineCitation><PMID>101</PMID></MedlineCitation></PubmedArticle></PubmedArticleSet>`)
		case r.URL.Path == "/efetch.fcgi" && q.Get("db") == "pmc":
			fmt.Fprint(w, `<article/>`)
		case r.URL.Path == "/cloud/":
			fmt.Fprint(w, `<ListBucketResult/>`)
		case r.URL.Path == "/articles/PMC6983450/":
			fmt.Fprint(w, `<html><head><meta name="citation_pmid" content="101"></head><body>`+
				`<section class="main-article-body"><section id="progenitors"><h2>Progenitors</h2>`+
				`<p>Examples include Df31 and so forth.</p></section></section></body></html>`)
		case r.URL.Path == "/studies/S-EPMC6983450":
			fmt.Fprint(w, `{"accno":"S-EPMC6983450","section":{"files":[
				{"path":"identity table.csv","size":50,"type":"file"},
				{"path":"raw_counts.csv","size":50,"type":"file"},
				{"path":"figure.pdf","size":50,"type":"file"},
				{"path":"../unrelated.csv","size":50,"type":"file"}]}}`)
		case r.URL.Path == "/studies/S-EPMC6983450/info":
			fmt.Fprint(w, `{"isPublic":true,"relPath":"S-EPMC/450/S-EPMC6983450","httpLink":"https://not-the-repository.invalid"}`)
		case r.URL.Path == "/files/S-EPMC/450/S-EPMC6983450/Files/identity table.csv":
			fmt.Fprint(w, "cell type,markers used for identity\nISC/EB,\"Dl, esg\"\nEB,klu\n")
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := geoClient{http: server.Client(), eutils: server.URL, pmc: server.URL, pmcCloud: server.URL + "/cloud",
		bioStudies: server.URL + "/studies", bioStudiesFTP: server.URL + "/files"}
	var out, stderr bytes.Buffer
	code := runCLI(context.Background(), []string{
		"pubmed", "literature", "--title", "Fixture midgut atlas", "--species", "Drosophila melanogaster",
		"--tissue", "midgut", "--stage", "adult", "--sex", "female", "--cluster", "ISC/EB",
	}, &out, &stderr, client)
	var page literatureResult
	if code != 0 || json.Unmarshal(out.Bytes(), &page) != nil || len(page.Studies) != 1 ||
		page.Status != "insufficient_evidence" || len(page.Attempts) != 1 || page.Attempts[0].Discovery != "title" ||
		len(page.Attempts[0].Filters) != 0 || len(page.Matches) != 0 {
		t.Fatalf("exit %d %s %s", code, &stderr, &out)
	}
	paper := page.Studies[0]
	if paper.Evidence == nil || len(paper.Evidence.Clusters) != 1 {
		t.Fatal(out.String())
	}
	cluster := paper.Evidence.Clusters[0]
	assignment := cluster.Identification
	if len(assignment) != 1 || assignment[0].Value != "Dl, esg" ||
		!slices.ContainsFunc(paper.Evidence.Sources, func(s markerSource) bool {
			return s.ID == cluster.Source && s.Origin == "biostudies" && s.SHA256 != ""
		}) || !slices.ContainsFunc(paper.Evidence.Sources, func(s markerSource) bool {
		return s.Name == "raw_counts.csv" && s.Status == "skipped"
	}) || !strings.Contains(out.String(), "and so forth") {
		t.Fatal(out.String())
	}
}
