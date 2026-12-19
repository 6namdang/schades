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

func TestGEOInlineFileInventory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/esearch.fcgi":
			switch r.URL.Query().Get("term") {
			case "(fly atlas) AND gse[ETYP]":
				fmt.Fprint(w, `{"esearchresult":{"count":"4","idlist":["200120537","200120538","200120539"]}}`)
			case "GSE120537[ACCN] AND gse[ETYP]":
				fmt.Fprint(w, `{"esearchresult":{"idlist":["200120537"]}}`)
			default:
				t.Errorf("unexpected query %s", r.URL)
				http.NotFound(w, r)
			}
		case "/esummary.fcgi":
			fmt.Fprint(w, `{"result":{"200120537":{"accession":"GSE120537","title":"Fly atlas"},"200120538":{"accession":"GSE120538","title":"Unavailable index"},"200120539":{"accession":"GSE120539","title":"No listed files"}}}`)
		case "/geo/series/GSE120nnn/GSE120537/suppl/":
			fmt.Fprint(w, `<title>Index of /suppl</title><a href="counts.csv.gz">Counts</a><a href="cells.csv.gz">Cells</a>`)
		case "/geo/series/GSE120nnn/GSE120538/suppl/":
			w.WriteHeader(http.StatusBadGateway)
		default:
			if !strings.HasSuffix(r.URL.Path, "/") {
				t.Errorf("retrieval should list files without fetching contents: %s", r.URL)
			}
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := geoClient{http: server.Client(), eutils: server.URL, ftp: server.URL + "/geo"}
	type hit struct {
		Accession  string
		Files      []geoFile
		FilesError string `json:"files_error"`
	}
	run := func(t *testing.T, dest any, args ...string) {
		t.Helper()
		var out, stderr bytes.Buffer
		code := runCLI(context.Background(), append([]string{"geo"}, args...), &out, &stderr, client)
		if code != 0 || stderr.Len() != 0 {
			t.Fatalf("exit %d, stderr %q", code, stderr.String())
		}
		if err := json.Unmarshal(out.Bytes(), dest); err != nil {
			t.Fatalf("invalid JSON %q: %v", out.String(), err)
		}
	}
	checkInventory := func(t *testing.T, h hit) {
		t.Helper()
		if h.Accession != "GSE120537" || h.FilesError != "" || len(h.Files) != 2 ||
			h.Files[0].Name != "cells.csv.gz" || h.Files[0].Kind != "supplementary" ||
			h.Files[1].Name != "counts.csv.gz" || h.Files[1].URL != server.URL+"/geo/series/GSE120nnn/GSE120537/suppl/counts.csv.gz" {
			t.Fatalf("metadata and file list should be in the same record: %+v", h)
		}
	}
	t.Run("search keeps order and reports a failed inventory per hit", func(t *testing.T) {
		var page struct {
			Results    []hit
			NextOffset int `json:"next_offset"`
		}
		run(t, &page, "search", "fly atlas", "--limit", "3", "--include-files")
		if len(page.Results) != 3 || page.NextOffset != 3 {
			t.Fatalf("unexpected page: %+v", page)
		}
		checkInventory(t, page.Results[0])
		failed, empty := page.Results[1], page.Results[2]
		if failed.Accession != "GSE120538" || !strings.Contains(failed.FilesError, "HTTP 502") || failed.Files != nil {
			t.Errorf("failed file lookup should preserve the hit and expose the error: %+v", failed)
		}
		if empty.Accession != "GSE120539" || empty.FilesError != "" || empty.Files == nil || len(empty.Files) != 0 {
			t.Errorf("a successful empty inventory should be an empty array: %+v", empty)
		}
	})
	t.Run("view returns the study and files together", func(t *testing.T) {
		var record hit
		run(t, &record, "view", "GSE120537", "--include-files")
		checkInventory(t, record)
	})
}
