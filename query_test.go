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

func TestQueryCommand(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/esearch.fcgi" || r.URL.Query().Get("db") != "taxonomy" {
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("term") {
		case "Drosophila melanogaster[Scientific Name]":
			fmt.Fprint(w, `{"esearchresult":{"count":"1","idlist":["7227"]}}`)
		case "Homo sapiens[Scientific Name]":
			fmt.Fprint(w, `{"esearchresult":{"count":"1","idlist":["9606"]}}`)
		case "Mus musculus[Scientific Name]":
			fmt.Fprint(w, `{"esearchresult":{"count":"1","idlist":["10090"]}}`)
		case "not a species[Scientific Name]":
			fmt.Fprint(w, `{"esearchresult":{"count":"0","idlist":[]}}`)
		default:
			t.Errorf("unexpected taxonomy term: %q", r.URL.Query().Get("term"))
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := geoClient{http: server.Client(), eutils: server.URL}
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLI(context.Background(), append([]string{"query"}, args...), &out, &errOut, client)
		return out.String(), errOut.String(), code
	}

	t.Run("ready fields keep mixtures and optional assay details", func(t *testing.T) {
		out, stderr, status := run("--species", "Drosophila melanogaster", "--tissue", "midgut", "--stage", "adult,larva", "--sex", "female", "--assay", "single cell")
		var got struct {
			Ready    bool
			Species  string
			Tissue   string
			Stage    string
			Sex      string
			Assay    string
			Warnings []string
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || status != 0 || stderr != "" {
			t.Fatalf("expected JSON, got %q; stderr %q; exit %d: %v", out, stderr, status, err)
		}
		if !got.Ready || got.Species != "Drosophila melanogaster" || got.Tissue != "midgut" ||
			got.Stage != "adult,larva" || got.Sex != "female" || got.Assay != "single cell" || len(got.Warnings) != 0 {
			t.Fatalf("unexpected query result: %+v", got)
		}
	})
	t.Run("missing tissue is not ready", func(t *testing.T) {
		out, stderr, status := run("--species", "Drosophila melanogaster", "--stage", "adult")
		var got struct {
			Ready   bool
			Missing []string
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || status != 0 || stderr != "" {
			t.Fatalf("expected JSON, got %q; stderr %q; exit %d: %v", out, stderr, status, err)
		}
		if got.Ready || !reflect.DeepEqual(got.Missing, []string{"tissue"}) {
			t.Fatalf("missing tissue should block readiness: %+v", got)
		}
	})
	t.Run("missing age and sex stay ready with warnings", func(t *testing.T) {
		out, stderr, status := run("--species", "Homo sapiens", "--tissue", "blood")
		var got struct {
			Ready    bool
			Warnings []string
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || status != 0 || stderr != "" {
			t.Fatalf("expected JSON, got %q; stderr %q; exit %d: %v", out, stderr, status, err)
		}
		if !got.Ready || !reflect.DeepEqual(got.Warnings, []string{"stage unknown", "sex unknown"}) {
			t.Fatalf("missing age/sex should warn: %+v", got)
		}
	})
	t.Run("repeated species values conflict", func(t *testing.T) {
		out, stderr, status := run("--species", "Homo sapiens", "--species", "Mus musculus", "--tissue", "liver")
		if out != "" || status != 2 || stderr == "" {
			t.Fatalf("conflict should fail: stdout %q stderr %q exit %d", out, stderr, status)
		}
	})
	t.Run("unresolved species is not ready", func(t *testing.T) {
		out, stderr, status := run("--species", "not a species", "--tissue", "midgut")
		var got struct {
			Ready    bool
			Warnings []string
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil || status != 0 || stderr != "" {
			t.Fatalf("expected JSON, got %q; stderr %q; exit %d: %v", out, stderr, status, err)
		}
		if got.Ready {
			t.Fatalf("unresolved species should not be ready: %+v", got)
		}
	})
}
