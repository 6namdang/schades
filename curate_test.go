package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCurateReview(t *testing.T) {
	dir := t.TempDir()
	save := func(name, data string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	csv := save("genes.csv", "cluster,gene,rank,pct_in,pct_out\nX,A,1,90,30\nX,B,2,75,1\nX,C,3,20,18\nY,A,1,90,40\nY,b,2,75,1\n")
	bundle := claimBundle{SchemaVersion: "1"}
	for i, g := range []string{"A", "B", "A", "C", "C", "b"} {
		cl := markerClaim{ID: string(rune('a' + i)), Gene: g, Kind: claimIdentification, PMID: "1", CellType: "alpha"}
		if i == 2 {
			cl.CellType = "beta"
		}
		if i == 3 {
			cl.Partial = true
		}
		if i == 4 {
			cl.Kind = claimExpression
		}
		bundle.Claims = append(bundle.Claims, cl)
	}
	data, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	path := save("claims.json", string(data))
	var buf bytes.Buffer
	if err := curate([]string{"--markers", csv, "--cluster", "X", "--claims", path, "--claims", path}, &buf); err != nil {
		t.Fatal(err)
	}
	var got struct{ Reviews []panelReview }
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Reviews) != 1 {
		t.Fatal(buf.String())
	}
	r := got.Reviews[0]
	if len(r.Shared) != 1 || r.Shared[0].PeerRanks["Y"] != 1 || len(r.Distinct) != 2 || r.Distinct[0].Gene != "B" {
		t.Fatal(buf.String())
	}
	if len(r.Contrasts) != 2 || strings.Join(r.Contrasts[0].Unique, ",") != "B" || strings.Join(r.Contrasts[0].Shared, ",") != "A" || len(r.Evidence["alpha"]["A"]) != 1 {
		t.Fatal(buf.String())
	}
}

func TestCurateInvalid(t *testing.T) {
	for _, row := range []string{"", "X,A,1,NaN,2", "X,A,1,101,2", "X,A,1,1,2\nX,A,2,1,2", "X,A,0,3,4"} {
		if _, err := readPanels(strings.NewReader("cluster,gene,rank,pct_in,pct_out\n" + row)); err == nil {
			t.Errorf("accepted %q", row)
		}
	}
}

func TestCurationPanelSupport(t *testing.T) {
	for _, v := range []string{"-1", "0", "NaN", "missing"} {
		if positiveClaim(markerClaim{Values: map[string]string{"avg_log2FC": v}}) {
			t.Errorf("accepted %s", v)
		}
	}
	if !positiveClaim(markerClaim{Values: map[string]string{"logFC": "1.2"}}) {
		t.Fatal("lost positive fold change")
	}
	r := panelReview{Distinct: []panelGene{{Gene: "A", In: 50}, {Gene: "B", In: 40}, {Gene: "C", In: 5, Out: 10}, {Gene: "D", In: 50}},
		Evidence: map[string]map[string][]markerClaim{"alpha": {}}}
	for i, g := range []string{"A", "A", "B", "B", "C", "D"} {
		c := markerClaim{Gene: g, PMID: "1", Evidence: claimEvidence{URL: "https://example.org/table", SHA256: "digest", Row: i + 1}}
		if i == 3 {
			c.PMID = "2"
		}
		if g == "D" {
			c.Evidence.URL = ""
		}
		r.Evidence["alpha"][g] = append(r.Evidence["alpha"][g], finalizeClaim(c))
	}
	got := shortlist(r, "alpha")
	if len(got) != 2 || got[0].Gene != "B" || len(got[1].PMIDs) != 1 || len(got[1].ClaimIDs) != 2 || len(shortlist(r, "beta")) != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestCurationClaimIntegrity(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "markers.csv")
	if err := os.WriteFile(file, []byte("cluster,gene,rank,pct_in,pct_out\nX,A,1,50,1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	claim := finalizeClaim(markerClaim{PMID: "1", Gene: "A", CellType: "alpha", Kind: claimIdentification, Evidence: claimEvidence{URL: "https://example.org", SHA256: "hash"}})
	path := filepath.Join(dir, "claims.json")
	run := func() error {
		data, err := json.Marshal(claimBundle{SchemaVersion: "1", Claims: []markerClaim{claim}})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		err = curate([]string{"--cluster", "X", "--markers", file, "--panel-label", "alpha", "--claims", path}, &b)
		if err == nil && !strings.Contains(b.String(), `"candidate_markers":[{"gene":"A"`) {
			t.Fatal(b.String())
		}
		return err
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	claim.CellType = "changed"
	if err := run(); err == nil {
		t.Fatal("accepted altered label")
	}
}

func curate(args []string, out io.Writer) error {
	return curateWithClient(context.Background(), geoClient{}, args, out)
}
