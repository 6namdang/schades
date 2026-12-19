package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGEOSeriesDetailAndDownloadSelection(t *testing.T) {
	const root = "/geo/series/GSE138nnn/GSE138266/"
	const soft = `^DATABASE = GeoMiame
^SERIES = GSE138266
!Series_status = Public on Dec 10 2019
!Series_submission_date = Oct 01 2019
!Series_last_update_date = Jan 17 2020
!Series_overall_design = 5 vs. 5 case-control study
!Series_contact_institute = UC Berkeley
!Series_relation = BioProject: https://www.ncbi.nlm.nih.gov/bioproject/PRJNA575241
!Series_relation = SRA: https://www.ncbi.nlm.nih.gov/sra?term=SRP223886
^PLATFORM = GPL18573
!Platform_title = Illumina NextSeq 500 (Homo sapiens)
^SAMPLE = GSM4104122
!Sample_title = MS19270_CSF
!Sample_source_name_ch1 = Cerebrospinal fluid
!Sample_characteristics_ch1 = disease condition: Multiple Sclerosis
!Sample_library_strategy = RNA-Seq
!Sample_supplementary_file_1 = ftp://ftp.ncbi.nlm.nih.gov/geo/samples/GSM4104nnn/GSM4104122/suppl/counts.mtx.gz
!sample_table_begin
ID_REF	VALUE
ignore this expression table
!sample_table_end
^SAMPLE = GSM4104123
!Sample_source_name_ch1 = Peripheral blood
`
	const archive = "GSE138266_RAW.tar"
	const matrix = "GSE138266_series_matrix.txt.gz"
	const family = "GSE138266_family.soft.gz"
	const miniml = "GSE138266_family.xml.tgz"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/esearch.fcgi":
			fmt.Fprint(w, `{"esearchresult":{"idlist":["200138266"]}}`)
		case "/esummary.fcgi":
			if r.URL.Query().Get("db") == "pubmed" {
				fmt.Fprint(w, `{"result":{"uids":["31937773"],"31937773":{"pubdate":"2020 Jan 14","fulljournalname":"Nature Communications","authors":[{"name":"Schafflick D","authtype":"Author"}]}}}`)
				return
			}
			fmt.Fprint(w, `{"result":{"uids":["200138266"],"200138266":{"accession":"GSE138266","title":"Integrated single cell analysis","n_samples":22,"pubmedids":["31937773"]}}}`)
		case root + "suppl/":
			fmt.Fprintf(w, `<title>Index of /suppl</title><a href="%s">Archive</a>`, archive)
		case root + "matrix/":
			fmt.Fprintf(w, `<title>Index of /matrix</title><a href="%s">Matrix</a>`, matrix)
		case root + "soft/":
			fmt.Fprintf(w, `<title>Index of /soft</title><a href="%s">SOFT</a>`, family)
		case root + "miniml/":
			fmt.Fprintf(w, `<title>Index of /miniml</title><a href="%s">MINiML</a>`, miniml)
		case root + "soft/" + family:
			w.Header().Set("Content-Type", "application/gzip")
			writer := gzip.NewWriter(w)
			fmt.Fprint(writer, soft)
			writer.Close()
		case root + "suppl/" + archive, root + "matrix/" + matrix, root + "miniml/" + miniml:
			fmt.Fprint(w, "GEO file contents")
		default:
			t.Errorf("unexpected GEO request to %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := geoClient{http: server.Client(), eutils: server.URL, ftp: server.URL + "/geo"}
	call := func(args ...string) (string, string, int) {
		var out, errOut bytes.Buffer
		code := runCLI(context.Background(), append([]string{"geo"}, args...), &out, &errOut, client)
		return out.String(), errOut.String(), code
	}
	success := func(t *testing.T, dest any, args ...string) {
		t.Helper()
		out, stderr, status := call(args...)
		if status != 0 || stderr != "" {
			t.Fatalf("exit %d, stderr %q", status, stderr)
		}
		if err := json.Unmarshal([]byte(out), dest); err != nil {
			t.Fatalf("invalid JSON %q: %v", out, err)
		}
	}

	t.Run("shows submitted design, platform, tissues, and paper", func(t *testing.T) {
		var result struct {
			Accession   string
			SampleCount int `json:"sample_count"`
			Details     struct {
				Status, Institution string
				Design              string `json:"overall_design"`
				Platforms           []struct{ Title string }
				Samples             []struct {
					Sources []string
				}
				Publications []struct{ Journal string }
			}
		}
		success(t, &result, "view", "GSE138266", "--details")
		d := result.Details
		if result.Accession != "GSE138266" || result.SampleCount != 22 || d.Status != "Public on Dec 10 2019" ||
			d.Institution != "UC Berkeley" || d.Design != "5 vs. 5 case-control study" ||
			len(d.Platforms) != 1 || d.Platforms[0].Title != "Illumina NextSeq 500 (Homo sapiens)" ||
			len(d.Samples) != 2 || strings.Join(d.Samples[1].Sources, ",") != "Peripheral blood" ||
			len(d.Publications) != 1 || d.Publications[0].Journal != "Nature Communications" {
			t.Fatalf("unexpected details: %+v", result)
		}
	})
	t.Run("can look up one exact listed file", func(t *testing.T) {
		var result struct {
			Files []struct{ Name, Kind, URL string }
		}
		success(t, &result, "files", "GSE138266", "--file", archive)
		if len(result.Files) != 1 || result.Files[0].Name != archive || result.Files[0].Kind != "supplementary" ||
			!strings.HasSuffix(result.Files[0].URL, "/suppl/"+archive) {
			t.Fatalf("unexpected file metadata: %+v", result.Files)
		}
	})
	t.Run("downloads multiple exact files or all listed files", func(t *testing.T) {
		for _, tc := range []struct{ flags, names []string }{
			{[]string{"--file", matrix, "--file", miniml}, []string{matrix, miniml}},
			{[]string{"--all"}, []string{archive, matrix, family, miniml}},
		} {
			dir := t.TempDir()
			var result struct{ Downloads []struct{ Name, Path string } }
			success(t, &result, append([]string{"download", "GSE138266", "--out", dir}, tc.flags...)...)
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != len(tc.names) || len(result.Downloads) != len(tc.names) {
				t.Fatalf("wrong files downloaded: %+v, %v, %v", result, entries, err)
			}
			for _, name := range tc.names {
				if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() == 0 {
					t.Fatalf("expected file %s: %v", name, err)
				}
			}
		}
	})
	t.Run("checks every requested filename before writing anything", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "not yet created")
		out, stderr, status := call("download", "GSE138266", "--file", matrix, "--file", "missing", "--out", dir)
		if _, err := os.Stat(dir); out != "" || !strings.Contains(stderr, "missing") || status == 0 || !os.IsNotExist(err) {
			t.Fatalf("bad selection created output: %q, %q, %d, %v", out, stderr, status, err)
		}
	})
	t.Run("rejects mixing all and exact filenames", func(t *testing.T) {
		if out, stderr, status := call("download", "GSE138266", "--all", "--file", archive); out != "" || !strings.Contains(stderr, "--all and --file") || status != 2 {
			t.Fatalf("invalid options should fail: %q, %q, %d", out, stderr, status)
		}
	})
}
