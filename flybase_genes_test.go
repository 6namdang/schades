package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Records as FlyBase and NCBI returned them in December 2026, shortened.
var flyGeneTestReports = map[string]string{
	"FBgn0287768": `{"links":{"report":"https://flybase.org/reports/FBgn0287768"},"sections":{
"identity":{"annotation_id":"CG3758","gene_type":"protein_coding_gene","id":"FBgn0287768","name":"escargot","species":"Dmel","symbol":"esg"},
"external_links":[{"accession":"34903/tissue=All","database":"DRscDB"},{"accession":"34903","database":"EntrezGene"}],
"synonyms":[{"is_current":true,"name":"esg"},{"is_current":false,"name":"flg"},{"is_current":false,"name":"flg"}],
"go_full":{"biological_process":[
{"evidence":"inferred from mutant phenotype","is_experimental":true,"negated":false,"qualifier":"involved_in","reference_id":"FBrf1","term":"intestinal stem cell homeostasis","term_id":"GO:0036335"},
{"evidence":"inferred from electronic annotation","is_experimental":false,"negated":false,"qualifier":"involved_in","reference_id":"FBrf2","term":"intestinal stem cell homeostasis","term_id":"GO:0036335"},
{"evidence":"inferred from mutant phenotype","is_experimental":true,"negated":true,"qualifier":"NOT|involved_in","reference_id":"FBrf3","term":"gravitaxis","term_id":"GO:0042332"}],
"molecular_function":[],"cellular_component":[]}}}`,
	"FBgn0000463": `{"sections":{"identity":{"id":"FBgn0000463","symbol":"Delta","name":"Delta"},"external_links":[{"accession":"42313","database":"EntrezGene"}]}}`,
	"FBgn0260632": `{"sections":{"identity":{"id":"FBgn0260632","symbol":"dl","name":"dorsal"},"external_links":[{"accession":"35047","database":"EntrezGene"}]}}`,
}

var flyGeneTestIDs = map[string]string{
	"esg":         `"current_ids":["FBgn0287768"],"matched_by":"symbol","status":"matched"`,
	"ESG":         `"current_ids":["FBgn0287768"],"matched_by":"symbol","status":"matched"`,
	"CG3758":      `"current_ids":["FBgn0287768"],"matched_by":"external_id","note":"via FlyBase Annotation IDs","status":"matched"`,
	"FBgn0001981": `"current_ids":["FBgn0287768"],"matched_by":"flybase_id","note":"secondary ID; use the replacement","status":"updated"`,
	"Dl":          `"current_ids":["FBgn0000463","FBgn0260632"],"matched_by":"synonym","note":"2 entities match; pick one","status":"ambiguous"`,
}

func flyGeneServer(t *testing.T) geoClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/esummary.fcgi" {
			io.WriteString(w, `{"result":{"34903":{"name":"esg","otheraliases":"4B7, Dmel_CG3758","status":"","currentid":"","organism":{"taxid":7227}},
"99":{"name":"esg","otheraliases":"CG3758, Dmel_CG3758","status":"","currentid":"","organism":{"taxid":7227}},
"7157":{"name":"TP53","organism":{"scientificname":"Homo sapiens","taxid":9606}},
"5":{"name":"old","status":1,"currentid":"34903","organism":{"taxid":7227}},"6":{"uid":"6","error":"cannot get document summary"}}}`)
			return
		}
		var req struct {
			Params struct {
				Name      string
				Arguments struct {
					ID       string
					IDs      []string
					Sections []string
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Params.Name == "get_report" {
			var report map[string]any
			if err := json.Unmarshal([]byte(flyGeneTestReports[req.Params.Arguments.ID]), &report); err != nil {
				t.Error(err)
			}
			sections := report["sections"].(map[string]any)
			for name := range sections {
				if !slices.Contains(req.Params.Arguments.Sections, name) {
					delete(sections, name)
				}
			}
			data, _ := json.Marshal(report)
			io.WriteString(w, flybaseText(string(data), false))
			return
		}
		var rows []string
		for _, id := range req.Params.Arguments.IDs {
			answer := flyGeneTestIDs[id]
			if answer == "" {
				answer = `"current_ids":[],"matched_by":"none","status":"unknown"`
			}
			rows = append(rows, `{"input":"`+id+`",`+answer+`}`)
		}
		io.WriteString(w, flybaseText(`{"release":"FB2026_04","results":[`+strings.Join(rows, ",")+`]}`, false))
	}))
	t.Cleanup(server.Close)
	return geoClient{http: server.Client(), flybase: server.URL, eutils: server.URL}
}

func TestFlyBaseGenesLinksIDs(t *testing.T) {
	client := flyGeneServer(t)
	run := func(args ...string) flyGenesResult {
		t.Helper()
		var out, stderr bytes.Buffer
		var r flyGenesResult
		if code := runCLI(context.Background(), append([]string{"flybase", "genes"}, args...), &out, &stderr, client); code != 0 || json.Unmarshal(out.Bytes(), &r) != nil {
			t.Fatalf("%v: %d %s %s", args, code, &out, &stderr)
		}
		return r
	}
	r := run("esg", "ESG", "CG3758", "FBgn0001981", "34903", "Dl", "nonsense", "7157", "5", "6", "99")
	for i, g := range r.Genes[:5] {
		if g.ID != "FBgn0287768" || g.Symbol != "esg" || g.Name != "escargot" || g.Annotation != "CG3758" || g.Entrez != "34903" || len(g.Synonyms) != 0 {
			t.Errorf("gene %d: %+v", i, g)
		}
	}
	if r.Release != "FB2026_04" || r.Genes[3].Status != "updated" || r.Genes[4].MatchedBy != "entrez_id" || !strings.Contains(r.Genes[1].Note, "letter case") {
		t.Errorf("notes: %+v", r)
	}
	go1 := r.Genes[0].GO.Process
	if len(go1) != 2 || !go1[0].Experimental || go1[0].Negated || !go1[1].Negated || go1[0].Evidence != nil {
		t.Errorf("GO terms: %+v", go1)
	}
	if g := r.Genes[5]; g.Status != "ambiguous" || g.ID != "" || g.GO != nil || len(g.Candidates) != 2 || g.Candidates[0].Entrez != "42313" || g.Candidates[1].Symbol != "dl" {
		t.Errorf("ambiguous name: %+v", g)
	}
	for i, want := range map[int]string{6: "", 7: "Homo sapiens", 8: "replaced by 34903", 9: "no record", 10: "does not link"} {
		if g := r.Genes[i]; g.Status != "unknown" || g.ID != "" || !strings.Contains(g.Note, want) {
			t.Errorf("%s: %+v", g.Query, g)
		}
	}
	path := filepath.Join(t.TempDir(), "genes.txt")
	if err := os.WriteFile(path, []byte("\xef\xbb\xbfesg\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r = run("--genes-file", path, "--details")
	if g := r.Genes[0]; len(r.Genes) != 1 || len(g.Synonyms) != 1 || len(g.GO.Process[0].Evidence) != 2 || g.GO.Process[0].Evidence[1].Reference != "FBrf2" {
		t.Errorf("details: %+v", g)
	}
}

func TestDRscDBGeneLinksFlyBase(t *testing.T) {
	client := flyGeneServer(t)
	s := newDRServer()
	run := func(gene string) (int, drGeneResult, string) {
		var out, stderr bytes.Buffer
		var r drGeneResult
		mixed := client
		mixed.http = &http.Client{Transport: hostSplit{fly: s, other: client.http.Transport}}
		code := runCLI(context.Background(), []string{"drscdb", "gene", gene}, &out, &stderr, mixed)
		_ = json.Unmarshal(out.Bytes(), &r)
		return code, r, stderr.String()
	}
	// DRscDB prints the old FBgn, which NCBI no longer finds.
	for _, gene := range []string{"FBgn0001981", "34903"} {
		code, r, stderr := run(gene)
		if code != 0 || r.Gene.Entrez != "34903" || r.Gene.FlyBase == nil || r.Gene.FlyBase.ID != "FBgn0287768" || r.Gene.FlyBase.GO == nil {
			t.Errorf("%s: %d %+v %s", gene, code, r.Gene, stderr)
		}
	}
	if code, _, stderr := run("FBgn9999999"); code != 1 || !strings.Contains(stderr, "FlyBase links no single gene") {
		t.Errorf("unknown FBgn: %d %s", code, stderr)
	}
	client.flybase += "/\x7f"
	if code, r, stderr := run("34903"); code != 0 || r.Gene.FlyBase != nil || r.Gene.FlyBaseError == "" || len(r.Datasets) != 3 {
		t.Errorf("DRscDB rows must survive a FlyBase failure: %d %+v %s", code, r.Gene, stderr)
	}
}

type hostSplit struct{ fly, other http.RoundTripper }

func (h hostSplit) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "www.flyrnai.org" {
		return h.fly.RoundTrip(r)
	}
	return h.other.RoundTrip(r)
}

func TestFlyBaseGenesInvalidArguments(t *testing.T) {
	for _, args := range [][]string{{}, {"--details"}, {"esg", "--x"}, {"--details", "esg"}, {"--genes-file", "does-not-exist"}, {" , "}} {
		var out, stderr bytes.Buffer
		if code := runCLI(context.Background(), append([]string{"flybase", "genes"}, args...), &out, &stderr, geoClient{}); code != 2 || out.Len() != 0 || stderr.Len() == 0 {
			t.Errorf("%v: %d %s %s", args, code, &out, &stderr)
		}
	}
}
