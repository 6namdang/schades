package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestGEOSearchCommand(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		switch r.URL.Path {
		case "/esearch.fcgi":
			if query.Get("db") != "gds" {
				t.Error("search did not target GEO DataSets")
			}
			switch query.Get("term") {
			case "(breast cancer OR melanoma) AND gse[ETYP] AND \"Homo sapiens\"[Organism]":
				if query.Get("retmax") != "2" || query.Get("retstart") != "4" {
					t.Errorf("search pagination: %s", r.URL.RawQuery)
				}
				fmt.Fprint(w, `{"esearchresult":{"count":"11","retstart":"4","idlist":["200002034","200002035"]}}`)
			case "(breast cancer) AND gse[ETYP]":
				if query.Get("retmax") != "20" || query.Get("retstart") != "0" {
					t.Errorf("default pagination: %s", r.URL.RawQuery)
				}
				fmt.Fprint(w, `{"esearchresult":{"count":"1","retstart":"0","idlist":["200002034"]}}`)
			case "(no studies here)":
				fmt.Fprint(w, `{"esearchresult":{"count":"0","retstart":"0","idlist":[]}}`)
			default:
				t.Errorf("unexpected GEO search term: %q", query.Get("term"))
				http.NotFound(w, r)
			}
		case "/esummary.fcgi":
			switch query.Get("id") {
			case "200002034,200002035":
				fmt.Fprint(w, `{"result":{"uids":["200002035","200002034"],"200002035":{"accession":"GSE2035","title":"Study B","n_samples":3},"200002034":{"accession":"GSE2034","title":"Study A","taxon":"Homo sapiens","n_samples":7,"samples":[{"accession":"GSM36839","title":"Sample 1"}]}}}`)
			case "200002034":
				fmt.Fprint(w, `{"result":{"uids":["200002034"],"200002034":{"accession":"GSE2034","title":"Study A"}}}`)
			default:
				t.Errorf("search issued an unnecessary or invalid summary request: %s", r.URL.RawQuery)
				http.NotFound(w, r)
			}
		default:
			t.Errorf("unexpected endpoint: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := geoClient{http: server.Client(), eutils: server.URL}
	run := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLI(context.Background(), append([]string{"geo", "search"}, args...), &out, &errOut, client)
		return out.String(), errOut.String(), code
	}
	type result struct {
		Query      string
		Total      int
		Offset     int
		NextOffset *int              `json:"next_offset"`
		Results    []json.RawMessage `json:"results"`
	}
	search := func(t *testing.T, args ...string) result {
		t.Helper()
		out, stderr, status := run(args...)
		var reply result
		if err := json.Unmarshal([]byte(out), &reply); err != nil || status != 0 || stderr != "" {
			t.Fatalf("expected JSON, got %q; stderr %q; exit %d: %v", out, stderr, status, err)
		}
		return reply
	}

	t.Run("filtered pages preserve NCBI result order and include the next offset", func(t *testing.T) {
		reply := search(t, "breast cancer OR melanoma", "--organism", "Homo sapiens", "--limit", "2", "--offset", "4")
		if reply.Query != "breast cancer OR melanoma" || reply.Total != 11 || reply.Offset != 4 ||
			reply.NextOffset == nil || *reply.NextOffset != 6 || len(reply.Results) != 2 {
			t.Fatalf("unexpected page: %+v", reply)
		}
		var ids []string
		for _, raw := range reply.Results {
			var hit struct{ Accession, Title string }
			if err := json.Unmarshal(raw, &hit); err != nil || hit.Title == "" || strings.Contains(string(raw), `"samples"`) {
				t.Fatalf("expected compact study metadata, got %s: %v", raw, err)
			}
			ids = append(ids, hit.Accession)
		}
		if !reflect.DeepEqual(ids, []string{"GSE2034", "GSE2035"}) {
			t.Fatalf("wrong result order: %v", ids)
		}
	})
	t.Run("the last page and zero results omit next_offset", func(t *testing.T) {
		reply := search(t, "breast cancer")
		if reply.Total != 1 || reply.NextOffset != nil || len(reply.Results) != 1 {
			t.Fatalf("unexpected final page: %+v", reply)
		}
		empty := search(t, "no studies here", "--type", "all")
		if empty.Total != 0 || empty.NextOffset != nil || empty.Results == nil || len(empty.Results) != 0 {
			t.Fatalf("expected an empty results array: %+v", empty)
		}
	})
	t.Run("invalid search arguments fail without a network request", func(t *testing.T) {
		for _, args := range [][]string{
			{" "}, {"breast cancer", "--limit", "51"}, {"breast cancer", "--offset", "-1"},
			{"breast cancer", "--type", "invalid"}, {"breast cancer", "--organism", `"human"`},
		} {
			if out, stderr, status := run(args...); out != "" || stderr == "" || status != 2 {
				t.Fatalf("invalid args %q: stdout %q, stderr %q, status %d", args, out, stderr, status)
			}
		}
	})
}
