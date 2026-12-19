package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

type geoFile struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	URL  string `json:"url"`
}

type geoFiles struct {
	Accession string    `json:"accession"`
	Files     []geoFile `json:"files"`
}

type geoDownload struct {
	Accession string `json:"accession"`
	geoFile
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

func (c geoClient) files(ctx context.Context, acc string) (geoFiles, error) {
	prefix := acc[:3]
	group := acc[:max(3, len(acc)-3)] + "nnn"
	category := map[string]string{"GSE": "series", "GSM": "samples", "GPL": "platforms", "GDS": "datasets"}[prefix]
	root := c.ftp + "/" + category + "/" + group + "/" + acc + "/"
	dirs := []struct{ path, kind string }{{"suppl", "supplementary"}}
	switch prefix {
	case "GSE":
		dirs = append(dirs, struct{ path, kind string }{"matrix", "series-matrix"})
	case "GDS":
		dirs = []struct{ path, kind string }{{"soft", "dataset-soft"}}
	}

	result := geoFiles{Accession: acc, Files: []geoFile{}}
	for _, dir := range dirs {
		address := root + dir.path + "/"
		names, err := c.listDir(ctx, address)
		if err != nil {
			return geoFiles{}, fmt.Errorf("list %s %s files: %w", acc, dir.kind, err)
		}
		for _, name := range names {
			if dir.kind == "series-matrix" && !strings.HasSuffix(name, "_series_matrix.txt.gz") {
				continue
			}
			result.Files = append(result.Files, geoFile{Name: name, Kind: dir.kind, URL: address + url.PathEscape(name)})
		}
	}
	return result, nil
}

func (c geoClient) listDir(ctx context.Context, address string) ([]string, error) {
	res, err := c.get(ctx, address)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNotFound:
		return nil, nil // GEO omits directories that have no files of this kind.
	case http.StatusOK:
	default:
		return nil, fmt.Errorf("GEO download server returned HTTP %d", res.StatusCode)
	}
	data, err := readGEOMetadata(res.Body)
	if err != nil {
		return nil, err
	}

	var names []string
	seen := map[string]bool{}
	index := false
	tokens := html.NewTokenizer(bytes.NewReader(data))
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			if err := tokens.Err(); err != io.EOF {
				return nil, err
			}
			if !index {
				return nil, fmt.Errorf("GEO returned a page instead of a file index")
			}
			slices.Sort(names)
			return names, nil
		case html.StartTagToken:
			tag, more := tokens.TagName()
			switch string(tag) {
			case "title":
				if tokens.Next() == html.TextToken {
					index = strings.HasPrefix(strings.TrimSpace(string(tokens.Text())), "Index of ")
				}
			case "a":
				for more {
					key, value, next := tokens.TagAttr()
					more = next
					if string(key) != "href" {
						continue
					}
					if name := geoHrefName(string(value)); name != "" && !seen[name] {
						names = append(names, name)
						seen[name] = true
					}
				}
			}
		}
	}
}

func geoHrefName(href string) string {
	u, err := url.Parse(href)
	if err != nil || u.IsAbs() || u.Host != "" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	name := u.Path
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\:*?"<>|`) ||
		strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || strings.ContainsFunc(name, unicode.IsControl) ||
		!filepath.IsLocal(name) {
		return ""
	}
	return name
}

func (c geoClient) download(ctx context.Context, acc, name, dir string) (geoDownload, error) {
	list, err := c.files(ctx, acc)
	if err != nil {
		return geoDownload{}, err
	}
	var selected []geoFile
	for _, file := range list.Files {
		if (name == "" && file.Kind == "series-matrix") || (name != "" && file.Name == name) {
			selected = append(selected, file)
		}
	}
	switch {
	case len(selected) == 1:
		return c.save(ctx, acc, dir, selected[0])
	case name != "" && len(selected) == 0:
		return geoDownload{}, fmt.Errorf("%s has no listed file %q; run schades geo files %s", acc, name, acc)
	case name != "":
		return geoDownload{}, fmt.Errorf("%s lists multiple files named %q", acc, name)
	case len(selected) == 0:
		return geoDownload{}, fmt.Errorf("%s has no Series Matrix; run schades geo files %s and choose a file with --file", acc, acc)
	default:
		return geoDownload{}, fmt.Errorf("%s has multiple Series Matrices; run schades geo files %s and choose one with --file", acc, acc)
	}
}

func (c geoClient) save(ctx context.Context, acc, dir string, file geoFile) (geoDownload, error) {
	res, err := c.get(ctx, file.URL)
	if err != nil {
		return geoDownload{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return geoDownload{}, fmt.Errorf("download %s: GEO returned HTTP %d", file.Name, res.StatusCode)
	}
	if strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") &&
		!strings.HasSuffix(strings.ToLower(file.Name), ".html") && !strings.HasSuffix(strings.ToLower(file.Name), ".htm") {
		return geoDownload{}, fmt.Errorf("GEO returned an HTML page instead of %s", file.Name)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return geoDownload{}, err
	}
	tmp, err := os.CreateTemp(dir, ".schades-download-*")
	if err != nil {
		return geoDownload{}, err
	}
	defer os.Remove(tmp.Name())
	n, copyErr := io.Copy(tmp, res.Body)
	closeErr := tmp.Close()
	if copyErr != nil {
		return geoDownload{}, fmt.Errorf("download %s: %w", file.Name, copyErr)
	}
	if closeErr != nil {
		return geoDownload{}, closeErr
	}
	if n == 0 {
		return geoDownload{}, fmt.Errorf("GEO returned an empty file for %s", file.Name)
	}
	target := filepath.Join(dir, file.Name)
	if err := os.Rename(tmp.Name(), target); err != nil {
		return geoDownload{}, err
	}
	return geoDownload{Accession: acc, geoFile: file, Path: target, Bytes: n}, nil
}
