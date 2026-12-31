package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNCBIRetries(t *testing.T) {
	const good = `{"esearchresult":{"count":"0","idlist":[]}}`
	const backend = `{"esearchresult":{"ERROR":"Search Backend failed: temporarily\nunavailable"}}`
	type reply struct {
		code int
		body string
	}
	for name, tc := range map[string]struct {
		replies []reply // the last one repeats
		calls   int
		failure string
	}{
		"rate limit clears":           {[]reply{{429, ""}, {429, ""}, {429, ""}, {200, good}}, 4, ""},
		"rate limit persists":         {[]reply{{429, ""}}, 8, "HTTP 429 Too Many Requests"},
		"server fault clears":         {[]reply{{502, ""}, {200, good}}, 2, ""},
		"service down":                {[]reply{{503, ""}}, 3, "is down (HTTP 503 Service Unavailable, tried 3 times)"},
		"server fault persists":       {[]reply{{500, ""}}, 3, "HTTP 500 Internal Server Error"},
		"bad request is final":        {[]reply{{400, ""}}, 1, "HTTP 400 Bad Request"},
		"error inside a 200 clears":   {[]reply{{200, backend}, {200, good}}, 2, ""},
		"error inside a 200 persists": {[]reply{{200, backend}}, 3, "NCBI reported an error: Search Backend failed: temporarily unavailable"},
		"elink error":                 {[]reply{{200, `{"linksets":[],"ERROR":"Couldn't resolve #exLinkSrv2"}`}}, 3, "Couldn't resolve"},
		"cut-off JSON clears":         {[]reply{{200, `{"esearchresult":`}, {200, good}}, 2, ""},
	} {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			r := tc.replies[min(calls, len(tc.replies)-1)]
			calls++
			w.WriteHeader(r.code)
			fmt.Fprint(w, r.body)
		}))
		var out, stderr bytes.Buffer
		code := runCLI(context.Background(), []string{"pubmed", "search", "--title", "chordotonal"}, &out, &stderr, geoClient{http: server.Client(), eutils: server.URL, apiKey: "secret"})
		server.Close()
		if calls != tc.calls || (code != 0) != (tc.failure != "") || !strings.Contains(stderr.String(), tc.failure) || strings.Contains(stderr.String(), "secret") {
			t.Errorf("%s: %d calls, exit %d, stdout %s, stderr %s", name, calls, code, out.String(), stderr.String())
		}
	}
}

func TestGEOCommands(t *testing.T) {
	const matrix = "GSE2034_series_matrix.txt.gz"
	const matrixDir = "/geo/series/GSE2nnn/GSE2034/matrix/"
	const supplDir = "/geo/series/GSE2nnn/GSE2034/suppl/"
	const sampleDir = "/geo/samples/GSMnnn/GSM575/suppl/"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/esearch.fcgi":
			switch r.URL.Query().Get("term") {
			case "GSE2034[ACCN] AND gse[ETYP]":
				fmt.Fprint(w, `{"esearchresult":{"idlist":["1","200002034"]}}`)
			case "GSM575[ACCN] AND gsm[ETYP]":
				fmt.Fprint(w, `{"esearchresult":{"idlist":["300000575"]}}`)
			case "GSE999999999[ACCN] AND gse[ETYP]":
				fmt.Fprint(w, `{"esearchresult":{"idlist":[]}}`)
			default:
				t.Errorf("unexpected GEO search: %s", r.URL.RawQuery)
				w.WriteHeader(http.StatusBadRequest)
			}
		case "/esummary.fcgi":
			if r.URL.Query().Get("id") == "300000575" {
				fmt.Fprint(w, `{"result":{"uids":["300000575"],"300000575":{"accession":"GSM575","title":"Sample record","n_samples":"","gse":"2034"}}}`)
				return
			}
			if r.URL.Query().Get("id") != "1,200002034" {
				t.Errorf("lookup did not include all candidate IDs: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"result":{"uids":["1","200002034"],"1":{"accession":"GSE1"},"200002034":{"accession":"GSE2034","entrytype":"GSE","title":"Breast cancer relapse free survival","taxon":"Homo sapiens","n_samples":286,"samples":[{"accession":"GSM36839","title":"Sample 1"}]}}}`)
		case matrixDir:
			fmt.Fprint(w, `<title>Index of /geo/series/GSE2nnn/GSE2034/matrix</title><a href="?C=N;O=D">Sort</a><a href="../">Parent</a><a href="GSE2034_series_matrix.txt.gz">Matrix</a><a href="https://elsewhere.test/GSE2034_series_matrix.txt.gz">External</a>`)
		case supplDir:
			fmt.Fprint(w, `<title>Index of /geo/series/GSE2nnn/GSE2034/suppl</title><a href="counts%20matrix.tsv.gz">Counts</a><a href="broken.csv">Broken</a><a href="%2e%2e%2ftest.txt">Invalid</a>`)
		case sampleDir:
			fmt.Fprint(w, `<title>Index of /geo/samples/GSMnnn/GSM575/suppl</title><a href="barcodes.tsv.gz">Barcodes</a>`)
		case "/geo/series/GSEnnn/GSE321/matrix/":
			fmt.Fprint(w, `<title>Index of /geo/series/GSEnnn/GSE321/matrix</title><a href="GSE321-GPL1_series_matrix.txt.gz">GPL1</a><a href="GSE321-GPL2_series_matrix.txt.gz">GPL2</a>`)
		case matrixDir + matrix:
			fmt.Fprint(w, "the archived matrix")
		case supplDir + "counts matrix.tsv.gz":
			fmt.Fprint(w, "the archived counts")
		case supplDir + "broken.csv":
			w.Header().Set("Content-Length", "100")
			fmt.Fprint(w, "truncated")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := geoClient{http: server.Client(), eutils: server.URL, ftp: server.URL + "/geo"}
	call := func(args ...string) (string, string, int) {
		var stdout, stderr bytes.Buffer
		code := runCLI(context.Background(), args, &stdout, &stderr, client)
		return stdout.String(), stderr.String(), code
	}
	success := func(t *testing.T, dest any, args ...string) {
		t.Helper()
		out, stderr, code := call(args...)
		if code != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		if err := json.Unmarshal([]byte(out), dest); err != nil {
			t.Fatalf("expected JSON, got %q: %v", out, err)
		}
	}

	t.Run("view selects the exact accession and includes samples", func(t *testing.T) {
		var result struct {
			Accession, Title, Organism string
			SampleCount                int `json:"sample_count"`
			Samples                    []struct{ Accession string }
		}
		success(t, &result, "geo", "view", "gse2034")
		if result.Accession != "GSE2034" || result.Title != "Breast cancer relapse free survival" ||
			result.Organism != "Homo sapiens" || result.SampleCount != 286 ||
			len(result.Samples) != 1 || result.Samples[0].Accession != "GSM36839" {
			t.Fatalf("unexpected metadata: %+v", result)
		}
	})
	t.Run("view accepts an empty sample count from NCBI", func(t *testing.T) {
		var result struct {
			Accession   string
			SampleCount *int     `json:"sample_count"`
			Series      []string `json:"series_accessions"`
		}
		success(t, &result, "geo", "view", "GSM575")
		if result.Accession != "GSM575" || result.SampleCount != nil || !reflect.DeepEqual(result.Series, []string{"GSE2034"}) {
			t.Fatalf("unexpected sample metadata: %+v", result)
		}
	})
	t.Run("missing and invalid accessions fail with no JSON", func(t *testing.T) {
		for _, acc := range []string{"GSE999999999", "../GSE2034"} {
			if out, stderr, code := call("geo", "view", acc); out != "" || !strings.Contains(stderr, acc) || code == 0 {
				t.Fatalf("expected error for %q: %d, stdout %q, stderr %q", acc, code, out, stderr)
			}
		}
	})
	t.Run("lists direct GEO files with their distinct kinds", func(t *testing.T) {
		var result struct {
			Files []struct{ Name, Kind, URL string }
		}
		success(t, &result, "geo", "files", "GSE2034")
		got := make(map[string]string)
		for _, file := range result.Files {
			got[file.Name] = file.Kind
			if !strings.HasPrefix(file.URL, server.URL+"/geo/") {
				t.Errorf("not a direct GEO file: %s", file.URL)
			}
		}
		want := map[string]string{matrix: "series-matrix", "broken.csv": "supplementary", "counts matrix.tsv.gz": "supplementary"}
		if !reflect.DeepEqual(got, want) || len(result.Files) != len(want) {
			t.Fatalf("wrong files: %+v", result.Files)
		}
		success(t, &result, "geo", "files", "GSM575")
		if len(result.Files) != 1 || result.Files[0].Name != "barcodes.tsv.gz" {
			t.Fatalf("sample files: %+v", result.Files)
		}
	})
	t.Run("downloads the sole matrix or a selected supplementary file", func(t *testing.T) {
		for _, tc := range []struct {
			name, data string
			flags      []string
		}{
			{matrix, "the archived matrix", nil},
			{"counts matrix.tsv.gz", "the archived counts", []string{"--file", "counts matrix.tsv.gz"}},
		} {
			dir := filepath.Join(t.TempDir(), "GEO files")
			args := append([]string{"geo", "download", "GSE2034", "--out", dir}, tc.flags...)
			var result struct {
				Path  string
				Bytes int64
			}
			success(t, &result, args...)
			data, err := os.ReadFile(filepath.Join(dir, tc.name))
			if err != nil || string(data) != tc.data || result.Path != filepath.Join(dir, tc.name) || result.Bytes != int64(len(tc.data)) {
				t.Fatalf("download: %+v, file %q, error %v", result, data, err)
			}
		}
	})
	t.Run("does not guess between matrices or download supplementary files by default", func(t *testing.T) {
		for _, acc := range []string{"GSE321", "GSM575"} {
			dir := filepath.Join(t.TempDir(), "not created")
			out, stderr, code := call("geo", "download", acc, "--out", dir)
			if _, err := os.Stat(dir); out != "" || !strings.Contains(stderr, "--file") || code == 0 || !os.IsNotExist(err) {
				t.Fatalf("unexpected default resolution for %s: %d, stdout %q, stderr %q, output dir stat %v", acc, code, out, stderr, err)
			}
		}
	})
	t.Run("an interrupted transfer preserves an existing file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "broken.csv"), []byte("previous download"), 0600); err != nil {
			t.Fatal(err)
		}
		out, stderr, code := call("geo", "download", "GSE2034", "--file", "broken.csv", "--out", dir)
		data, err := os.ReadFile(filepath.Join(dir, "broken.csv"))
		entries, dirErr := os.ReadDir(dir)
		if out != "" || stderr == "" || code == 0 || err != nil || string(data) != "previous download" || dirErr != nil || len(entries) != 1 {
			t.Fatalf("partial transfer: exit %d, stdout %q, stderr %q, file %q, errors %v, %v, entries %v", code, out, stderr, data, err, dirErr, entries)
		}
	})
	t.Run("a partial batch keeps complete files without exposing staged data", func(t *testing.T) {
		dir := t.TempDir()
		out, stderr, status := call("geo", "download", "GSE2034", "--file", matrix, "--file", "broken.csv", "--out", dir)
		entries, err := os.ReadDir(dir)
		if out != "" || !strings.Contains(stderr, "stopped after 1 of 2") || status == 0 ||
			err != nil || len(entries) != 1 || entries[0].Name() != matrix {
			t.Fatalf("unexpected partial batch: %q, %q, %d, entries %v, error %v", out, stderr, status, entries, err)
		}
	})
}
