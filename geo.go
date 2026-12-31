package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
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
	retryDelay    time.Duration // first wait before repeating a request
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
	data, err := c.eutilsGet(ctx, operation, query, entrezReplyError)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, result)
}

func (c geoClient) entrezXML(ctx context.Context, operation string, query url.Values) ([]byte, error) {
	return c.eutilsGet(ctx, operation, query, func([]byte) error { return nil })
}

// NCBI reports a failed search or link inside an HTTP 200 reply, as "error" or
// "ERROR". encoding/json matches both.
func entrezReplyError(data []byte) error {
	var reply struct {
		Error  any `json:"error"`
		Search *struct {
			Error any `json:"error"`
		} `json:"esearchresult"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return fmt.Errorf("invalid NCBI reply: %w", err)
	}
	if reply.Error == nil && reply.Search != nil {
		reply.Error = reply.Search.Error
	}
	if reply.Error != nil && reply.Error != "" {
		return fmt.Errorf("NCBI reported an error: %s", strings.Join(strings.Fields(fmt.Sprint(reply.Error)), " "))
	}
	return nil
}

// retryTransport handles status codes. NCBI also reports passing faults inside
// an HTTP 200 reply, so give those the same two extra tries.
func (c geoClient) eutilsGet(ctx context.Context, operation string, query url.Values, check func([]byte) error) ([]byte, error) {
	query.Set("tool", "schades")
	if c.email != "" {
		query.Set("email", c.email)
	}
	if c.apiKey != "" {
		query.Set("api_key", c.apiKey)
	}
	address := c.eutils + "/" + operation + "?" + query.Encode()
	for attempt := 1; ; attempt++ {
		res, err := c.get(ctx, address)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			return nil, fmt.Errorf("NCBI request failed: HTTP %d %s", res.StatusCode, http.StatusText(res.StatusCode))
		}
		data, err := readGEOMetadata(res.Body)
		res.Body.Close()
		if err == nil {
			err = check(data)
		}
		if err == nil {
			return data, nil
		}
		if attempt == 3 {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w (ran out of time to retry)", err)
		case <-time.After(time.Duration(attempt)*c.retryDelay + rand.N(c.retryDelay+1)):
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
		return nil, fmt.Errorf("request to %s failed: %w", req.URL.Host, err)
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
