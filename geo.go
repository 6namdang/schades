package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	geoViewer    = "https://www.ncbi.nlm.nih.gov/geo/query/acc.cgi?acc="
	geoMetaLimit = 16 << 20 // 16 MiB for metadata or an index, not for download files.
)

var geoAccession = regexp.MustCompile(`^G(?:SE|SM|PL|DS)[1-9][0-9]*$`)

type geoClient struct {
	http          *http.Client
	eutils        string
	ftp           string
	pmc           string
	pmcCloud      string
	bioStudies    string
	bioStudiesFTP string
	atlas         string
	flybase       string
	email         string
	apiKey        string
}

type geoSample struct {
	Accession string `json:"accession"`
	Title     string `json:"title"`
}

type geoRecord struct {
	Accession      string            `json:"accession"`
	Type           string            `json:"type"`
	Title          string            `json:"title"`
	Organism       string            `json:"organism,omitempty"`
	Summary        string            `json:"summary,omitempty"`
	ExperimentType string            `json:"experiment_type,omitempty"`
	Published      string            `json:"published,omitempty"`
	SampleCount    *int              `json:"sample_count,omitempty"`
	Samples        []geoSample       `json:"samples,omitempty"`
	PubMedIDs      []string          `json:"pubmed_ids,omitempty"`
	Series         []string          `json:"series_accessions,omitempty"`
	Platforms      []string          `json:"platform_accessions,omitempty"`
	Source         string            `json:"source_url"`
	Details        *geoSeriesDetails `json:"details,omitempty"`
	geoFileInventory
}

type geoSummary struct {
	Accession   string          `json:"accession"`
	Title       string          `json:"title"`
	Summary     string          `json:"summary"`
	Taxon       string          `json:"taxon"`
	Experiment  string          `json:"gdstype"`
	Published   string          `json:"pdat"`
	SampleCount json.RawMessage `json:"n_samples"`
	Samples     []geoSample     `json:"samples"`
	PubMedIDs   []string        `json:"pubmedids"`
	Series      string          `json:"gse"`
	Platforms   string          `json:"gpl"`
}

func (c geoClient) view(ctx context.Context, acc string) (geoRecord, error) {
	var search struct {
		Result *struct {
			IDs []string `json:"idlist"`
		} `json:"esearchresult"`
	}
	kind := strings.ToLower(acc[:3])
	err := c.entrez(ctx, "esearch.fcgi", url.Values{
		"term":   {acc + "[ACCN] AND " + kind + "[ETYP]"},
		"retmax": {"100"},
	}, &search)
	if err != nil {
		return geoRecord{}, err
	}
	if search.Result == nil {
		return geoRecord{}, errors.New("NCBI GEO returned no search result")
	}
	if len(search.Result.IDs) == 0 {
		return geoRecord{}, fmt.Errorf("no public GEO record found for %s", acc)
	}
	summaries, err := c.summaries(ctx, search.Result.IDs)
	if err != nil {
		return geoRecord{}, err
	}
	for _, row := range summaries {
		if row.Accession == acc {
			return geoRecord{
				Accession: acc, Type: acc[:3], Title: row.Title, Organism: row.Taxon,
				Summary: row.Summary, ExperimentType: row.Experiment, Published: row.Published,
				SampleCount: geoSampleCount(row.SampleCount), Samples: row.Samples, PubMedIDs: row.PubMedIDs,
				Series: prefixedIDs("GSE", row.Series), Platforms: prefixedIDs("GPL", row.Platforms),
				Source: geoViewer + acc,
			}, nil
		}
	}
	return geoRecord{}, fmt.Errorf("NCBI GEO returned no exact record for %s", acc)
}

func (c geoClient) summaries(ctx context.Context, ids []string) ([]geoSummary, error) {
	var summaries struct {
		Result map[string]json.RawMessage `json:"result"`
	}
	if err := c.entrez(ctx, "esummary.fcgi", url.Values{
		"id": {strings.Join(ids, ",")},
	}, &summaries); err != nil {
		return nil, err
	}
	rows := make([]geoSummary, 0, len(ids))
	for _, id := range ids {
		var row geoSummary
		if raw := summaries.Result[id]; raw == nil {
			continue
		} else if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("invalid NCBI GEO summary: %w", err)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func geoSampleCount(raw json.RawMessage) *int {
	// GEO emits a JSON number when known and an empty string on some sample records.
	n, err := strconv.Atoi(strings.Trim(string(raw), `"`))
	if err != nil || n < 0 {
		return nil
	}
	return &n
}

func prefixedIDs(prefix, raw string) []string {
	var ids []string
	for token := range strings.FieldsFuncSeq(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' '
	}) {
		if id := prefix + token; geoAccession.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func (c geoClient) entrez(ctx context.Context, operation string, query url.Values, result any) error {
	if !query.Has("db") {
		query.Set("db", "gds")
	}
	query.Set("retmode", "json")
	query.Set("tool", "schades")
	if c.email != "" {
		query.Set("email", c.email)
	}
	if c.apiKey != "" {
		query.Set("api_key", c.apiKey)
	}
	address := c.eutils + "/" + operation + "?" + query.Encode()
	for attempt := 0; ; attempt++ {
		res, err := c.get(ctx, address)
		if err != nil {
			return err
		}
		if res.StatusCode == http.StatusOK {
			defer res.Body.Close()
			data, err := readGEOMetadata(res.Body)
			if err != nil {
				return err
			}
			var envelope struct {
				Error json.RawMessage `json:"error"`
			}
			if err := json.Unmarshal(data, &envelope); err != nil {
				return fmt.Errorf("invalid NCBI GEO response: %w", err)
			}
			if len(envelope.Error) > 0 {
				return errors.New("NCBI GEO rejected the metadata request")
			}
			return json.Unmarshal(data, result)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusTooManyRequests || attempt == 2 {
			return fmt.Errorf("NCBI GEO metadata request failed: HTTP %d %s", res.StatusCode, http.StatusText(res.StatusCode))
		}
		delay := time.Duration(attempt+1) * time.Second
		header := res.Header.Get("Retry-After")
		if seconds, err := strconv.Atoi(header); err == nil && seconds > 0 {
			// A GEO metadata command has a 30-second deadline.
			delay = max(delay, time.Duration(min(seconds, 30))*time.Second)
		} else if until, err := http.ParseTime(header); err == nil {
			delay = max(delay, time.Until(until))
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (c geoClient) get(ctx context.Context, address string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("could not construct NCBI GEO request")
	}
	req.Header.Set("User-Agent", "schades")
	// Preserve the bytes of published archives rather than decoding gzip in net/http.
	req.Header.Set("Accept-Encoding", "identity")
	res, err := c.http.Do(req)
	if err != nil {
		// net/http wraps transport errors with the requested URL, which can include an API key.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("request to NCBI GEO failed: %w", err)
	}
	return res, nil
}

func readGEOMetadata(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, geoMetaLimit+1))
	if err == nil && len(data) > geoMetaLimit {
		err = errors.New("NCBI GEO metadata reply exceeded 16 MiB")
	}
	return data, err
}
