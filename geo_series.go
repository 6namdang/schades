package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

type geoSeriesDetails struct {
	Status           string              `json:"status,omitempty"`
	Submitted        string              `json:"submitted,omitempty"`
	Updated          string              `json:"last_updated,omitempty"`
	Design           string              `json:"overall_design,omitempty"`
	Institution      string              `json:"institution,omitempty"`
	Contributors     []string            `json:"contributors,omitempty"`
	Relations        []string            `json:"relations,omitempty"`
	Platforms        []geoSeriesPlatform `json:"platforms,omitempty"`
	Samples          []geoSeriesSample   `json:"samples,omitempty"`
	Publications     []geoPublication    `json:"publications,omitempty"`
	PublicationError string              `json:"publication_error,omitempty"`
	Source           string              `json:"source_url"`
	sampleIDs        []string
}

type geoSeriesPlatform struct {
	Accession  string `json:"accession"`
	Title      string `json:"title,omitempty"`
	Technology string `json:"technology,omitempty"`
}

type geoSeriesSample struct {
	Accession       string   `json:"accession"`
	Title           string   `json:"title,omitempty"`
	Sources         []string `json:"sources,omitempty"`
	Organisms       []string `json:"organisms,omitempty"`
	Characteristics []string `json:"characteristics,omitempty"`
	LibraryStrategy string   `json:"library_strategy,omitempty"`
	Instrument      string   `json:"instrument,omitempty"`
	Platform        string   `json:"platform_accession,omitempty"`
	Files           []string `json:"supplementary_files,omitempty"`
	fields          map[string][]string
}

type geoPublication struct {
	PMID        string `json:"pmid"`
	FirstAuthor string `json:"first_author,omitempty"`
	Journal     string `json:"journal,omitempty"`
	Published   string `json:"published,omitempty"`
	Source      string `json:"source_url"`
}

func (c geoClient) viewSeriesDetails(ctx context.Context, acc string) (geoRecord, error) {
	record, err := c.view(ctx, acc)
	if err != nil {
		return geoRecord{}, err
	}
	address := c.accessionRoot(acc) + "soft/" + acc + "_family.soft.gz"
	resp, err := c.get(ctx, address)
	if err != nil {
		return geoRecord{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return geoRecord{}, fmt.Errorf("download GEO SOFT for %s: HTTP %d", acc, resp.StatusCode)
	}
	z, err := gzip.NewReader(resp.Body)
	if err != nil {
		return geoRecord{}, fmt.Errorf("read GEO SOFT for %s: %w", acc, err)
	}
	defer z.Close()
	details, err := parseSeriesSOFT(z, acc)
	if err != nil {
		return geoRecord{}, fmt.Errorf("read GEO SOFT for %s: %w", acc, err)
	}
	details.Source = address
	if len(record.PubMedIDs) > 0 {
		details.Publications, err = c.publications(ctx, record.PubMedIDs)
		if err != nil {
			// A PubMed outage does not make the submitted GEO metadata unusable.
			details.PublicationError = err.Error()
		}
	}
	record.Details = &details
	return record, nil
}

type softEntry struct {
	kind, accession string
	values          map[string][]string
}

func (e softEntry) first(key string) string {
	if v := e.values[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func (e softEntry) prefixed(prefix string) []string {
	var keys []string
	for k := range e.values {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var out []string
	for _, k := range keys {
		out = append(out, e.values[k]...)
	}
	return out
}

func parseSeriesSOFT(r io.Reader, acc string) (geoSeriesDetails, error) {
	var d geoSeriesDetails
	var current softEntry
	found := false
	flush := func() {
		switch current.kind {
		case "^SERIES":
			if current.accession == acc {
				found = true
				d.Status = current.first("!Series_status")
				d.Submitted = current.first("!Series_submission_date")
				d.Updated = current.first("!Series_last_update_date")
				d.Design = strings.Join(current.values["!Series_overall_design"], "\n")
				d.Institution = current.first("!Series_contact_institute")
				d.Contributors = current.values["!Series_contributor"]
				d.Relations = current.values["!Series_relation"]
				d.sampleIDs = current.values["!Series_sample_id"]
			}
		case "^PLATFORM":
			d.Platforms = append(d.Platforms, geoSeriesPlatform{
				Accession: current.accession, Title: current.first("!Platform_title"),
				Technology: current.first("!Platform_technology"),
			})
		case "^SAMPLE":
			d.Samples = append(d.Samples, geoSeriesSample{
				Accession: current.accession, Title: current.first("!Sample_title"),
				Sources: current.prefixed("!Sample_source_name_ch"), Organisms: current.prefixed("!Sample_organism_ch"),
				Characteristics: current.prefixed("!Sample_characteristics_ch"),
				LibraryStrategy: current.first("!Sample_library_strategy"),
				Instrument:      current.first("!Sample_instrument_model"),
				Platform:        current.first("!Sample_platform_id"),
				Files:           current.prefixed("!Sample_supplementary_file"),
				fields:          current.values,
			})
		}
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 || (line[0] != '^' && line[0] != '!') {
			continue // Expression rows are not metadata.
		}
		key, value, ok := strings.Cut(string(line), "=")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if line[0] == '^' {
			flush()
			current = softEntry{kind: key, accession: value, values: make(map[string][]string)}
		} else if current.values != nil && value != "" && keepSOFTField(key) {
			current.values[key] = append(current.values[key], value)
		}
	}
	if err := scanner.Err(); err != nil {
		return geoSeriesDetails{}, err
	}
	flush()
	if !found {
		return geoSeriesDetails{}, fmt.Errorf("no matching Series record for %s", acc)
	}
	return d, nil
}

func keepSOFTField(key string) bool {
	switch key {
	case "!Series_status", "!Series_submission_date", "!Series_last_update_date", "!Series_overall_design",
		"!Series_contact_institute", "!Series_contributor", "!Series_relation", "!Series_sample_id", "!Platform_title",
		"!Platform_technology", "!Sample_title", "!Sample_library_strategy", "!Sample_instrument_model", "!Sample_platform_id":
		return true
	}
	return strings.HasPrefix(key, "!Sample_source_name_ch") || strings.HasPrefix(key, "!Sample_organism_ch") ||
		strings.HasPrefix(key, "!Sample_characteristics_ch") || strings.HasPrefix(key, "!Sample_supplementary_file")
}

func (c geoClient) publications(ctx context.Context, ids []string) ([]geoPublication, error) {
	var response struct {
		Result map[string]json.RawMessage `json:"result"`
	}
	if err := c.entrez(ctx, "esummary.fcgi", url.Values{"db": {"pubmed"}, "id": {strings.Join(ids, ",")}}, &response); err != nil {
		return nil, fmt.Errorf("lookup PubMed citations: %w", err)
	}
	pubs := make([]geoPublication, 0, len(ids))
	for _, id := range ids {
		pub := geoPublication{PMID: id, Source: "https://pubmed.ncbi.nlm.nih.gov/" + url.PathEscape(id) + "/"}
		if raw := response.Result[id]; raw != nil {
			var doc struct {
				Journal   string `json:"fulljournalname"`
				Published string `json:"pubdate"`
				Authors   []struct {
					Name string `json:"name"`
				} `json:"authors"`
			}
			if err := json.Unmarshal(raw, &doc); err != nil {
				return nil, fmt.Errorf("invalid PubMed citation: %w", err)
			}
			pub.Journal, pub.Published = doc.Journal, doc.Published
			if len(doc.Authors) > 0 {
				pub.FirstAuthor = doc.Authors[0].Name
			}
		}
		pubs = append(pubs, pub)
	}
	return pubs, nil
}
