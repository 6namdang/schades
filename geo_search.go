package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

type geoSearchOptions struct {
	query        string
	entryType    string
	organism     string
	limit        int
	offset       int
	includeFiles bool
	fields       sampleFields
}

type geoSearchHit struct {
	Accession      string `json:"accession"`
	Type           string `json:"type"`
	Title          string `json:"title"`
	Organism       string `json:"organism,omitempty"`
	ExperimentType string `json:"experiment_type,omitempty"`
	Published      string `json:"published,omitempty"`
	SampleCount    *int   `json:"sample_count,omitempty"`
	Source         string `json:"source_url"`
	geoFileInventory
}

type geoSearchPage struct {
	Query       string         `json:"query"`
	Total       int            `json:"total"`
	Offset      int            `json:"offset"`
	NextOffset  *int           `json:"next_offset,omitempty"`
	MatchedWith []string       `json:"matched_with,omitempty"`
	Relaxed     []string       `json:"relaxed,omitempty"`
	Warnings    []string       `json:"warnings,omitempty"`
	Results     []geoSearchHit `json:"results"`
}

func parseGeoSearch(query string, args []string) (geoSearchOptions, error) {
	flags := flag.NewFlagSet("geo search", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	options := geoSearchOptions{query: strings.TrimSpace(query)}
	flags.StringVar(&options.organism, "organism", "", "organism name")
	flags.IntVar(&options.limit, "limit", 20, "maximum results per page")
	flags.IntVar(&options.offset, "offset", 0, "number of results to skip")
	flags.BoolVar(&options.includeFiles, "include-files", false, "include listed files and download URLs")
	kind := flags.String("type", "series", "series, dataset, sample, platform, or all")
	addSampleFlags(flags, &options.fields, map[string]string{})
	if err := flags.Parse(args); err != nil {
		return options, err
	}
	if options.query == "" || flags.NArg() != 0 {
		return options, errors.New("pass a nonempty search query as one argument before the options")
	}
	if options.limit < 1 || options.limit > 50 || options.offset < 0 {
		return options, errors.New("--limit must be 1–50 and --offset must be nonnegative")
	}
	options.organism = strings.TrimSpace(options.organism)
	if strings.ContainsAny(options.organism, "\"[]") {
		return options, errors.New("--organism takes an organism name, not an Entrez expression")
	}
	if options.fields.species != "" {
		if options.organism != "" && !strings.EqualFold(options.organism, options.fields.species) {
			return options, errors.New("--organism and --species must match when both are set")
		}
		options.organism = options.fields.species
	} else if options.organism != "" {
		options.fields.species = options.organism
	}
	if err := options.fields.requireReady(); err != nil {
		return options, err
	}
	switch strings.ToLower(*kind) {
	case "series", "gse":
		options.entryType = "gse"
	case "dataset", "gds":
		options.entryType = "gds"
	case "sample", "gsm":
		options.entryType = "gsm"
	case "platform", "gpl":
		options.entryType = "gpl"
	case "all":
	default:
		return options, fmt.Errorf("unknown GEO search type %q; choose series, dataset, sample, platform, or all", *kind)
	}
	return options, nil
}

func (c geoClient) search(ctx context.Context, options geoSearchOptions) (geoSearchPage, error) {
	filters := options.fields.filters()
	if options.organism != "" && options.fields.species == "" {
		filters = append([]fieldFilter{{name: "species", value: options.organism}}, filters...)
	}
	steps := [][]fieldFilter{filters}
	if options.fields.used() {
		steps = relaxFilters(filters)
	}
	var page geoSearchPage
	var err error
	for i, step := range steps {
		page, err = c.searchGEO(ctx, options, step)
		if err != nil {
			return geoSearchPage{}, err
		}
		if page.Total > 0 || i == len(steps)-1 {
			if options.fields.used() {
				page.MatchedWith = filterNames(step)
				page.Relaxed = droppedNames(filters, step)
				page.Warnings = options.fields.warnings()
			}
			return page, nil
		}
	}
	return page, nil
}

func (c geoClient) searchGEO(ctx context.Context, options geoSearchOptions, filters []fieldFilter) (geoSearchPage, error) {
	term := "(" + options.query + ")"
	if options.entryType != "" {
		term += " AND " + options.entryType + "[ETYP]"
	}
	for _, filter := range filters {
		term += " AND " + geoFieldTerm(filter)
	}
	var response struct {
		Result *struct {
			Count string   `json:"count"`
			IDs   []string `json:"idlist"`
		} `json:"esearchresult"`
	}
	err := c.entrez(ctx, "esearch.fcgi", url.Values{
		"term":     {term},
		"retmax":   {strconv.Itoa(options.limit)},
		"retstart": {strconv.Itoa(options.offset)},
	}, &response)
	if err != nil {
		return geoSearchPage{}, err
	}
	if response.Result == nil {
		return geoSearchPage{}, errors.New("NCBI GEO returned no search result")
	}
	total, err := strconv.Atoi(response.Result.Count)
	if err != nil || total < 0 {
		return geoSearchPage{}, errors.New("NCBI GEO returned an invalid result count")
	}
	page := geoSearchPage{Query: options.query, Total: total, Offset: options.offset, Results: []geoSearchHit{}}
	ids := response.Result.IDs
	if len(ids) == 0 {
		return page, nil
	}
	rows, err := c.summaries(ctx, ids)
	if err != nil {
		return geoSearchPage{}, err
	}
	if len(rows) != len(ids) {
		return geoSearchPage{}, errors.New("NCBI GEO returned an incomplete page of study summaries")
	}
	for _, row := range rows {
		if !geoAccession.MatchString(row.Accession) {
			return geoSearchPage{}, errors.New("NCBI GEO returned a search hit without a valid accession")
		}
		page.Results = append(page.Results, geoSearchHit{
			Accession: row.Accession, Type: row.Accession[:3], Title: row.Title, Organism: row.Taxon,
			ExperimentType: row.Experiment, Published: row.Published,
			SampleCount: geoSampleCount(row.SampleCount), Source: geoViewer + row.Accession,
		})
	}
	if options.offset < total && len(ids) < total-options.offset {
		next := options.offset + len(ids)
		page.NextOffset = &next
	}
	if options.includeFiles {
		c.addSearchFileInventories(ctx, page.Results)
	}
	return page, nil
}

func (c geoClient) addSearchFileInventories(ctx context.Context, hits []geoSearchHit) {
	// Bound simultaneous FTP requests and fill in place to preserve search order.
	workers := min(4, len(hits))
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < len(hits); i += workers {
				hits[i].geoFileInventory = c.fileInventory(ctx, hits[i].Accession)
			}
		})
	}
	wg.Wait()
}
