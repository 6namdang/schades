package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

var pubmedID = regexp.MustCompile(`^[1-9][0-9]*$`)

type pubmedSearchOptions struct {
	name, title, keyword, pmid           string
	abstract, journal, affiliation, mesh string
	doi, year                            string
	limit, offset                        int
	fields                               sampleFields
}

type pubmedDatasetFile struct {
	geoFile
	Content      string `json:"content,omitempty"`
	ContentError string `json:"content_error,omitempty"`
}

type pubmedDataset struct {
	Accession  string              `json:"accession"`
	Title      string              `json:"title,omitempty"`
	Details    *geoSeriesDetails   `json:"details,omitempty"`
	Files      []pubmedDatasetFile `json:"files,omitempty"`
	FilesError string              `json:"files_error,omitempty"`
}

type pubmedPaper struct {
	PMID       string          `json:"pmid"`
	Title      string          `json:"title"`
	Abstract   string          `json:"abstract,omitempty"`
	Authors    []string        `json:"authors"`
	Journal    string          `json:"journal,omitempty"`
	Published  string          `json:"published,omitempty"`
	DOI        string          `json:"doi,omitempty"`
	Source     string          `json:"source_url"`
	Body       string          `json:"body,omitempty"`
	BodySource string          `json:"body_source,omitempty"`
	BodyError  string          `json:"body_error,omitempty"`
	Datasets   []pubmedDataset `json:"datasets"`
}

type pubmedSearchPage struct {
	Query       pubmedSearchOptions `json:"query"`
	EntrezTerm  string              `json:"entrez_term"`
	Translation string              `json:"query_translation,omitempty"`
	Total       int                 `json:"total"`
	Offset      int                 `json:"offset"`
	NextOffset  *int                `json:"next_offset,omitempty"`
	MatchedWith []string            `json:"matched_with,omitempty"`
	Relaxed     []string            `json:"relaxed,omitempty"`
	Warnings    []string            `json:"warnings,omitempty"`
	Results     []pubmedPaper       `json:"results"`
}

func (o pubmedSearchOptions) MarshalJSON() ([]byte, error) {
	query := map[string]string{}
	for key, value := range map[string]string{
		"name": o.name, "title": o.title, "keyword": o.keyword, "pmid": o.pmid,
		"abstract": o.abstract, "journal": o.journal, "affiliation": o.affiliation,
		"mesh": o.mesh, "doi": o.doi, "year": o.year,
		"species": o.fields.species, "tissue": o.fields.tissue, "stage": o.fields.stage,
		"sex": o.fields.sex, "disease": o.fields.disease, "perturbation": o.fields.perturbation,
		"assay": o.fields.assay,
	} {
		if value != "" {
			query[key] = value
		}
	}
	return json.Marshal(query)
}

func parsePubMedSearch(args []string) (pubmedSearchOptions, error) {
	flags := flag.NewFlagSet("pubmed search", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var options pubmedSearchOptions
	flags.StringVar(&options.name, "name", "", "author name")
	flags.StringVar(&options.title, "title", "", "paper title")
	flags.StringVar(&options.keyword, "keyword", "", "keyword")
	flags.StringVar(&options.pmid, "pmid", "", "PubMed ID")
	flags.StringVar(&options.abstract, "abstract", "", "abstract text")
	flags.StringVar(&options.journal, "journal", "", "journal name")
	flags.StringVar(&options.affiliation, "affiliation", "", "author affiliation")
	flags.StringVar(&options.mesh, "mesh", "", "MeSH term")
	flags.StringVar(&options.doi, "doi", "", "DOI")
	flags.StringVar(&options.year, "year", "", "publication year")
	flags.IntVar(&options.limit, "limit", 10, "maximum results per page")
	flags.IntVar(&options.offset, "offset", 0, "number of results to skip")
	addSampleFlags(flags, &options.fields, map[string]string{})
	if err := flags.Parse(args); err != nil {
		return options, err
	}
	if flags.NArg() != 0 {
		return options, errors.New("pass PubMed search filters as flags, for example --name \"Claire Hu\"")
	}
	if options.limit < 1 || options.limit > 50 || options.offset < 0 {
		return options, errors.New("--limit must be 1–50 and --offset must be nonnegative")
	}
	for _, field := range []*string{
		&options.name, &options.title, &options.keyword, &options.pmid, &options.abstract,
		&options.journal, &options.affiliation, &options.mesh, &options.doi, &options.year,
	} {
		*field = strings.TrimSpace(*field)
	}
	if options.name == "" && options.title == "" && options.keyword == "" && options.pmid == "" &&
		options.abstract == "" && options.journal == "" && options.affiliation == "" &&
		options.mesh == "" && options.doi == "" && options.year == "" && !options.fields.used() && options.fields.species == "" {
		return options, errors.New("provide at least one PubMed search flag, such as --name, --title, --keyword, or --pmid")
	}
	if err := options.fields.requireReady(); err != nil {
		return options, err
	}
	if options.pmid != "" && !pubmedID.MatchString(options.pmid) {
		return options, fmt.Errorf("invalid PubMed ID %q", options.pmid)
	}
	for _, value := range []string{
		options.name, options.title, options.keyword, options.abstract, options.journal,
		options.affiliation, options.mesh, options.doi, options.year,
	} {
		if strings.ContainsAny(value, "\"[]") {
			return options, errors.New("search values cannot contain quotes or Entrez field tags")
		}
	}
	return options, nil
}

func (o pubmedSearchOptions) term() string {
	var parts []string
	add := func(value, tag string) {
		if value != "" {
			parts = append(parts, fmt.Sprintf("%q[%s]", value, tag))
		}
	}
	if o.name != "" {
		parts = append(parts, o.name+"[au]")
	}
	// A tag after a multiword value still attempts phrase lookup. Scope
	// each term explicitly so non-adjacent words stay in the requested field.
	for _, word := range pubmedSearchWords(o.title, true) {
		add(word, "ti")
	}
	for _, word := range pubmedSearchWords(o.keyword, false) {
		add(word, "tw")
	}
	if o.pmid != "" {
		parts = append(parts, o.pmid+"[pmid]")
	}
	add(o.abstract, "tiab")
	add(o.journal, "ta")
	add(o.affiliation, "ad")
	add(o.mesh, "mh")
	add(o.doi, "aid")
	if o.year != "" {
		parts = append(parts, o.year+"[dp]")
	}
	return strings.Join(parts, " AND ")
}

func pubmedSearchWords(value string, title bool) []string {
	words := strings.Fields(value)
	if len(words) < 2 {
		return words
	}
	var indexed []string
	for _, word := range words {
		// Common connective stopwords are not searchable as standalone
		// field-tagged terms. Preserve capitalized keywords such as gene symbols.
		stopword := strings.TrimFunc(word, unicode.IsPunct)
		if title {
			stopword = strings.ToLower(stopword)
		}
		switch stopword {
		case "a", "an", "and", "are", "as", "at", "be", "between", "by", "for", "from",
			"in", "into", "is", "it", "of", "on", "that", "the", "their", "these", "this",
			"those", "to", "was", "were", "which", "with", "within", "without":
		default:
			indexed = append(indexed, word)
		}
	}
	if len(indexed) == 0 {
		return words
	}
	return indexed
}

func (o pubmedSearchOptions) termWith(filters []fieldFilter) string {
	term := o.term()
	for _, filter := range filters {
		part := pubmedFieldTerm(filter)
		if term == "" {
			term = part
		} else {
			term += " AND " + part
		}
	}
	return term
}

func (c geoClient) searchPubMed(ctx context.Context, options pubmedSearchOptions) (pubmedSearchPage, error) {
	filters := options.fields.filters()
	steps := [][]fieldFilter{filters}
	if options.fields.used() {
		steps = relaxFilters(filters)
	}
	var page pubmedSearchPage
	var err error
	for i, step := range steps {
		page, err = c.searchPubMedOnce(ctx, options, step)
		if err != nil {
			return pubmedSearchPage{}, err
		}
		if page.Total > 0 || i == len(steps)-1 {
			if options.fields.used() {
				page.MatchedWith = filterNames(step)
				page.Relaxed = droppedNames(filters, step)
				page.Warnings = append(page.Warnings, options.fields.warnings()...)
			}
			if options.pmid != "" && len(page.Results) == 1 {
				if err := c.enrichPMIDLookup(ctx, &page.Results[0]); err != nil {
					return pubmedSearchPage{}, err
				}
			}
			return page, nil
		}
	}
	return page, nil
}

func (c geoClient) searchPubMedOnce(ctx context.Context, options pubmedSearchOptions, filters []fieldFilter) (pubmedSearchPage, error) {
	page, ids, err := c.expandPubMedSearch(ctx, options, filters)
	if err != nil || len(ids) == 0 {
		return page, err
	}
	page.Results, err = c.pubmedPapers(ctx, ids)
	if err != nil {
		return pubmedSearchPage{}, err
	}
	return page, nil
}

func (c geoClient) expandPubMedSearch(ctx context.Context, options pubmedSearchOptions, filters []fieldFilter) (pubmedSearchPage, []string, error) {
	return c.pubmedSearchIDs(ctx, options, options.termWith(filters), "")
}

func (c geoClient) pubmedSearchIDs(ctx context.Context, options pubmedSearchOptions, term, sortOrder string) (pubmedSearchPage, []string, error) {
	var response struct {
		Result *struct {
			Count       string   `json:"count"`
			IDs         []string `json:"idlist"`
			Translation string   `json:"querytranslation"`
			Errors      struct {
				PhrasesNotFound []string `json:"phrasesnotfound"`
			} `json:"errorlist"`
			Warnings struct {
				PhrasesNotFound []string `json:"quotedphrasesnotfound"`
			} `json:"warninglist"`
		} `json:"esearchresult"`
	}
	params := url.Values{
		"db":       {"pubmed"},
		"term":     {term},
		"retmax":   {strconv.Itoa(options.limit)},
		"retstart": {strconv.Itoa(options.offset)},
	}
	if sortOrder != "" {
		params.Set("sort", sortOrder)
	}
	err := c.entrez(ctx, "esearch.fcgi", params, &response)
	if err != nil {
		return pubmedSearchPage{}, nil, err
	}
	if response.Result == nil {
		return pubmedSearchPage{}, nil, errors.New("NCBI PubMed returned no search result")
	}
	total, err := strconv.Atoi(response.Result.Count)
	if err != nil || total < 0 {
		return pubmedSearchPage{}, nil, errors.New("NCBI PubMed returned an invalid result count")
	}
	page := pubmedSearchPage{Query: options, EntrezTerm: term, Translation: response.Result.Translation, Total: total, Offset: options.offset, Results: []pubmedPaper{}}
	for _, terms := range [][]string{response.Result.Errors.PhrasesNotFound, response.Result.Warnings.PhrasesNotFound} {
		for _, unindexed := range terms {
			page.Warnings = append(page.Warnings, "PubMed did not find indexed term or phrase: "+unindexed)
		}
	}
	ids := response.Result.IDs
	if len(ids) > 0 && options.offset < total && len(ids) < total-options.offset {
		next := options.offset + len(ids)
		page.NextOffset = &next
	}
	return page, ids, nil
}

func (c geoClient) pubmedCitations(ctx context.Context, ids []string) (map[string]pubmedPaper, error) {
	var summaries struct {
		Result map[string]json.RawMessage `json:"result"`
	}
	if err := c.entrez(ctx, "esummary.fcgi", url.Values{
		"db": {"pubmed"},
		"id": {strings.Join(ids, ",")},
	}, &summaries); err != nil {
		return nil, err
	}
	papers := make(map[string]pubmedPaper, len(ids))
	for _, id := range ids {
		raw := summaries.Result[id]
		if raw == nil {
			continue
		}
		var row struct {
			Title     string `json:"title"`
			Journal   string `json:"fulljournalname"`
			Published string `json:"pubdate"`
			Authors   []struct {
				Name string `json:"name"`
			} `json:"authors"`
			ArticleIDs []struct {
				Type  string `json:"idtype"`
				Value string `json:"value"`
			} `json:"articleids"`
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, fmt.Errorf("invalid NCBI PubMed summary: %w", err)
		}
		paper := pubmedPaper{
			PMID: id, Title: xmlPlain(row.Title),
			Authors: []string{}, Journal: row.Journal, Published: row.Published,
			Source:   "https://pubmed.ncbi.nlm.nih.gov/" + url.PathEscape(id) + "/",
			Datasets: []pubmedDataset{},
		}
		for _, author := range row.Authors {
			if author.Name != "" {
				paper.Authors = append(paper.Authors, author.Name)
			}
		}
		for _, articleID := range row.ArticleIDs {
			if articleID.Type == "doi" {
				paper.DOI = articleID.Value
				break
			}
		}
		papers[id] = paper
	}
	return papers, nil
}

func (c geoClient) pubmedPapers(ctx context.Context, ids []string) ([]pubmedPaper, error) {
	citations, err := c.pubmedCitations(ctx, ids)
	if err != nil {
		return nil, err
	}
	abstracts, err := c.pubmedAbstracts(ctx, ids)
	if err != nil {
		return nil, err
	}
	links, err := c.pubmedGEOLinks(ctx, ids)
	if err != nil {
		return nil, err
	}
	papers := make([]pubmedPaper, 0, len(ids))
	for _, id := range ids {
		paper, ok := citations[id]
		if !ok {
			return nil, fmt.Errorf("NCBI PubMed returned no summary for %s", id)
		}
		paper.Abstract = abstracts[id]
		datasets, err := c.pubmedDatasets(ctx, links[id])
		if err != nil {
			return nil, err
		}
		paper.Datasets = datasets
		papers = append(papers, paper)
	}
	return papers, nil
}

func (c geoClient) pubmedAbstracts(ctx context.Context, ids []string) (map[string]string, error) {
	data, err := c.entrezXML(ctx, "efetch.fcgi", url.Values{
		"db":      {"pubmed"},
		"id":      {strings.Join(ids, ",")},
		"rettype": {"abstract"},
		"retmode": {"xml"},
	})
	if err != nil {
		return nil, err
	}
	var set struct {
		Articles []struct {
			Citation struct {
				PMID    string `xml:"PMID"`
				Article struct {
					Abstract struct {
						Texts []struct {
							Inner string `xml:",innerxml"`
						} `xml:"AbstractText"`
					} `xml:"Abstract"`
				} `xml:"Article"`
			} `xml:"MedlineCitation"`
		} `xml:"PubmedArticle"`
	}
	if err := xml.Unmarshal(data, &set); err != nil {
		return nil, fmt.Errorf("invalid NCBI PubMed abstract: %w", err)
	}
	abstracts := make(map[string]string, len(ids))
	for _, article := range set.Articles {
		var parts []string
		for _, text := range article.Citation.Article.Abstract.Texts {
			if plain := xmlPlain(text.Inner); plain != "" {
				parts = append(parts, plain)
			}
		}
		abstracts[article.Citation.PMID] = strings.Join(parts, " ")
	}
	return abstracts, nil
}

func (c geoClient) pubmedGEOLinks(ctx context.Context, ids []string) (map[string][]string, error) {
	query := url.Values{"dbfrom": {"pubmed"}, "db": {"gds"}}
	query["id"] = ids
	var response struct {
		LinkSets []struct {
			IDs        []string `json:"ids"`
			LinkSetDBs []struct {
				Links []string `json:"links"`
			} `json:"linksetdbs"`
		} `json:"linksets"`
	}
	if err := c.entrez(ctx, "elink.fcgi", query, &response); err != nil {
		return nil, err
	}
	links := make(map[string][]string, len(ids))
	for _, set := range response.LinkSets {
		if len(set.IDs) != 1 {
			return nil, errors.New("NCBI PubMed returned a combined GEO link set")
		}
		var uids []string
		for _, db := range set.LinkSetDBs {
			uids = append(uids, db.Links...)
		}
		links[set.IDs[0]] = uids
	}
	return links, nil
}

const pubmedMetadataLimit = 16 << 20

func smallMetadataFile(file geoFile) bool {
	name := strings.ToLower(file.Name)
	if strings.Contains(name, "counts") || strings.HasSuffix(name, ".tar") || strings.Contains(name, "matrix.mtx") {
		return false
	}
	switch file.Kind {
	case "series-matrix", "family-soft":
		return true
	}
	return strings.Contains(name, "metadata") || strings.Contains(name, "codebook") || strings.Contains(name, "code-book")
}

func (c geoClient) enrichPMIDLookup(ctx context.Context, paper *pubmedPaper) error {
	body, err := c.pubmedBody(ctx, paper.PMID)
	if err != nil {
		paper.BodyError = err.Error()
	} else {
		paper.Body, paper.BodySource, paper.BodyError = body.Body, body.BodySource, body.BodyError
	}
	for i := range paper.Datasets {
		ds := &paper.Datasets[i]
		if strings.HasPrefix(ds.Accession, "GSE") {
			record, err := c.viewSeriesDetails(ctx, ds.Accession)
			if err != nil {
				ds.FilesError = err.Error()
			} else {
				ds.Details = record.Details
			}
		}
		for j := range ds.Files {
			if !smallMetadataFile(ds.Files[j].geoFile) {
				continue
			}
			content, err := c.readMetadataFile(ctx, ds.Files[j].geoFile)
			if err != nil {
				ds.Files[j].ContentError = err.Error()
				continue
			}
			ds.Files[j].Content = content
		}
	}
	return nil
}

func (c geoClient) readMetadataFile(ctx context.Context, file geoFile) (string, error) {
	res, err := c.get(ctx, file.URL)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("read %s: GEO returned HTTP %d", file.Name, res.StatusCode)
	}
	var reader io.Reader = res.Body
	if strings.HasSuffix(strings.ToLower(file.Name), ".gz") {
		zr, err := gzip.NewReader(res.Body)
		if err != nil {
			return "", err
		}
		defer zr.Close()
		reader = zr
	}
	data, err := io.ReadAll(io.LimitReader(reader, pubmedMetadataLimit+1))
	if err != nil {
		return "", err
	}
	if len(data) > pubmedMetadataLimit {
		return "", fmt.Errorf("%s is larger than the inline metadata limit", file.Name)
	}
	if bytes.ContainsRune(data, 0) {
		return "", fmt.Errorf("%s is not text metadata", file.Name)
	}
	return string(data), nil
}

func (c geoClient) pubmedDatasets(ctx context.Context, uids []string) ([]pubmedDataset, error) {
	datasets := []pubmedDataset{}
	if len(uids) == 0 {
		return datasets, nil
	}
	rows, err := c.summaries(ctx, uids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if !geoAccession.MatchString(row.Accession) {
			continue
		}
		datasets = append(datasets, pubmedDataset{Accession: row.Accession, Title: row.Title})
	}
	workers := min(4, len(datasets))
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < len(datasets); i += workers {
				inv := c.fileInventory(ctx, datasets[i].Accession)
				datasets[i].FilesError = inv.FilesError
				for _, file := range inv.Files {
					datasets[i].Files = append(datasets[i].Files, pubmedDatasetFile{geoFile: file})
				}
			}
		})
	}
	wg.Wait()
	return datasets, nil
}

func (c geoClient) entrezXML(ctx context.Context, operation string, query url.Values) ([]byte, error) {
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
			return nil, err
		}
		if res.StatusCode == http.StatusOK {
			defer res.Body.Close()
			return readGEOMetadata(res.Body)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusTooManyRequests || attempt == 2 {
			return nil, fmt.Errorf("NCBI PubMed metadata request failed: HTTP %d %s", res.StatusCode, http.StatusText(res.StatusCode))
		}
		timer := time.NewTimer(time.Duration(attempt+1) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func xmlPlain(raw string) string {
	var b strings.Builder
	inTag := false
	for _, r := range html.UnescapeString(raw) {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return strings.Join(strings.FieldsFunc(b.String(), unicode.IsSpace), " ")
}
