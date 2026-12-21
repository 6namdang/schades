package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

const flyIndex = `<h3>Dataset: FCA Data</h3><ul><li>pmid: 35239393</li><li>tissue: Intestine</li></ul>
<br> Rows:2 <br>
<table id="marker_results"><thead><tr><th>dataset id</th><th>cluster id</th><th>cluster name</th>
<th>cell type name</th><th>sample id</th></tr><th></th></thead>
<tbody>
<tr><td>127</td><td>24</td><td>enteroblast</td><td></td><td>gut</td>
<td><a href="/tools/single_cell/web/show_markers_table/127/24/NULL">Details</a></td></tr>
<tr><td>127</td><td>29</td><td>intestinal stem cell</td><td></td><td>gut</td>
<td><a href="/tools/single_cell/web/show_markers_table/127/29/NULL">Details</a></td></tr>
</tbody></table>`

const flyTable = `<br> Rows:3 <br>
<table id="marker_results"><thead><tr><th>dataset id</th><th>cluster id</th><th>cluster name</th>
<th>cell type name</th><th>sample id</th><th>gene symbol</th><th>entrez geneid</th>
<th>species specific geneid</th><th><div>avg log fc (?)</div></th>
<th>pct 1</th><th>pct 2</th><th>p value</th><th>padj</th></tr></thead>
<tbody>
<tr><td>127</td><td>29</td><td>intestinal stem cell</td><td></td><td>gut</td>
<td> ktub </td><td>37400</td><td>FBgn0015721</td><td>5.8351173400879</td><td></td><td></td><td></td><td>1.3556312466545E-5</td></tr>
<tr><td>127</td><td>29</td><td>intestinal stem cell</td><td></td><td>gut</td>
<td>zfh2</td><td>43795</td><td>FBgn0004607</td><td>5.7325916290283</td><td></td><td></td><td></td><td>1.6290947345184E-100</td></tr>
<tr><td>127</td><td>29</td><td>intestinal stem cell</td><td></td><td>gut</td>
<td>Pen</td><td>34338</td><td>FBgn0267727</td><td>5.2522139549255</td><td></td><td></td><td></td><td>0.031678166717214</td></tr>
</tbody></table>`

type flyTransport map[string]string

func (f flyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body, ok := f[r.URL.String()]
	code := 200
	if !ok {
		code = 404
	}
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
}

const flyTestRoot = "https://www.flyrnai.org/tools/single_cell/web/"
const flyTestISC = flyTestRoot + "show_markers_table/127/29/NULL"

func (f flyTransport) run(args ...string) (int, string, string) {
	var out, stderr bytes.Buffer
	client := geoClient{http: &http.Client{Transport: f}}
	code := runCLI(context.Background(), append([]string{"flyrnai", "markers"}, args...), &out, &stderr, client)
	return code, out.String(), stderr.String()
}

func TestFlyRNAiPreservesSourceOrderAndEvidence(t *testing.T) {
	f := flyTransport{flyTestRoot + "show_markers/127": flyIndex, flyTestISC: flyTable}
	code, out, stderr := f.run("127", "--cell-type", "Intestinal Stem Cell", "--top", "2", "--details")
	if code != 0 {
		t.Fatalf("marker lookup failed: %s", stderr)
	}
	var data struct {
		PMID     string
		Clusters []struct {
			Genes   []string
			Total   int
			Source  string `json:"source_url"`
			Markers []map[string]any
		}
	}
	if err := json.Unmarshal([]byte(out), &data); err != nil || data.PMID != "35239393" || len(data.Clusters) != 1 {
		t.Fatalf("unexpected result: %s (%v)", out, err)
	}
	c := data.Clusters[0]
	if strings.Join(c.Genes, ",") != "ktub,zfh2" || c.Total != 3 || c.Source != flyTestISC || len(c.Markers) != 2 {
		t.Fatal(out)
	}
	m := c.Markers[0]
	if m["gene_id"] != "FBgn0015721" || m["avg_log_fc"] != "5.8351173400879" || m["padj"] != "1.3556312466545E-5" || m["pct_1"] != nil {
		t.Fatal(m)
	}
}

func TestFlyRNAiAllClustersAndExactID(t *testing.T) {
	eb := strings.NewReplacer(">29<", ">24<", "intestinal stem cell", "enteroblast", "ktub", "E(spl)m3-HLH").Replace(flyTable)
	f := flyTransport{flyTestRoot + "show_markers/127": flyIndex, flyTestISC: flyTable, flyTestRoot + "show_markers_table/127/24/NULL": eb}
	code, out, stderr := f.run("127", "--top", "1")
	if code != 0 || !strings.Contains(out, `"genes":["E(spl)m3-HLH"]`) || !strings.Contains(out, `"genes":["ktub"]`) || strings.Contains(out, `"markers":`) {
		t.Fatal(out, stderr)
	}
	code, out, stderr = f.run("127", "--cluster", "29", "--all-genes")
	if code != 0 || !strings.Contains(out, `"genes":["ktub","zfh2","Pen"]`) || strings.Contains(out, "enteroblast") {
		t.Fatal(out, stderr)
	}
}

func TestFlyRNAiRejectsMisleadingResults(t *testing.T) {
	for _, table := range []string{
		"", "<html>unavailable</html>", strings.Replace(flyTable, "Rows:3", "Rows:4", 1),
		strings.Replace(flyTable, ">29<", ">28<", 1), strings.Replace(flyTable, "gene symbol", "unrelated", 1),
	} {
		f := flyTransport{flyTestRoot + "show_markers/127": flyIndex, flyTestISC: table}
		if code, out, stderr := f.run("127", "--cluster", "29"); code != 1 || out != "" || stderr == "" {
			t.Fatalf("invalid table accepted: %d %s %s", code, out, stderr)
		}
	}
	f := flyTransport{flyTestRoot + "show_markers/127": flyIndex}
	if code, _, stderr := f.run("127", "--cell-type", "stem"); code != 1 || !strings.Contains(stderr, "intestinal stem cell") {
		t.Fatalf("expected exact matching and available labels: %s", stderr)
	}
	if code, _, stderr := f.run("127", "--cluster", "29"); code != 1 || !strings.Contains(stderr, "404") {
		t.Fatalf("missing upstream failure: %s", stderr)
	}
}

func TestFlyRNAiInvalidArguments(t *testing.T) {
	for _, args := range [][]string{{}, {"../127"}, {"127", "--top", "0"}, {"127", "--cell-type", " "},
		{"127", "--cell-type", "ISC", "--cluster", "29"}, {"127", "--top", "3", "--all-genes"}} {
		if code, out, stderr := (flyTransport{}).run(args...); code != 2 || out != "" || stderr == "" {
			t.Fatalf("args %v: %d %s %s", args, code, out, stderr)
		}
	}
}
