package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBrainReference(t *testing.T) {
	b := adultFlyBrain()
	labels := map[string]bool{}
	ids := map[string]bool{}
	for _, c := range b.Claims {
		if ids[c.ID] || c.Evidence.Anchor != "Figure 1E" || c.Evidence.Field != c.CellType || len(c.Evidence.SHA256) != 64 || c.PMID != "29909982" || c.Kind != claimComputed {
			t.Fatalf("invalid claim %+v", c)
		}
		ids[c.ID] = true
		labels[c.CellType] = true
	}
	if len(labels) != 12 || len(ids) != 80 {
		t.Fatalf("%d groups, %d claims", len(labels), len(ids))
	}
}

func TestBrainPanelReview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "genes.csv")
	csv := "cluster,gene,rank,pct_in,pct_out\nA,Mmp2,1,65,3\nA,Tk,2,45,10\nA,sosie,3,41,7\nA,bsh,4,1,20\nB,Awh,1,18,4\nB,orb,2,49,12\nB,hbn,3,50,1\nB,CG14274,4,80,9\n"
	if err := os.WriteFile(path, []byte(csv), 0600); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		id, label string
		n         int
	}{{"A", "Mi1", 3}, {"B", "T1", 4}, {"A", "T1", 0}} {
		args := []string{"--markers", path, "--cluster", x.id, "--panel-label", x.label}
		var buf bytes.Buffer
		if err := curate(args, &buf); err != nil || bytes.Contains(buf.Bytes(), []byte("29909982")) {
			t.Fatal("reference must be opt-in", err)
		}
		var first string
		for i := 0; i < 2; i++ {
			buf.Reset()
			if err := curate(append(args, "--fly-brain"), &buf); err != nil {
				t.Fatal(err)
			}
			if i == 1 && first != buf.String() {
				t.Fatal("unstable output")
			}
			first = buf.String()
			var got struct {
				Panel   []panelSupport `json:"candidate_markers"`
				Reviews []panelReview
			}
			if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Panel) != x.n {
				t.Fatalf("%s got %+v", x.label, got.Panel)
			}
			if x.id == "A" && len(got.Reviews[0].Evidence["Tm1/TmY8"]["Tk"]) != 1 {
				t.Fatal("lost competing label")
			}
		}
	}
}
