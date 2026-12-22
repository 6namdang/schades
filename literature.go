package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"
)

type literatureOptions struct {
	search      pubmedSearchOptions
	evidence    bool
	cluster     string
	article     string
	supplements []string
	reviewRows  int
}

type literatureResult struct {
	SchemaVersion string              `json:"schema_version"`
	Status        string              `json:"status"`
	Query         pubmedSearchOptions `json:"query"`
	Attempts      []literatureAttempt `json:"attempts"`
	MatchedWith   []string            `json:"matched_with,omitempty"`
	Relaxed       []string            `json:"relaxed,omitempty"`
	Matches       []literatureMatch   `json:"matches"`
	Studies       []literatureStudy   `json:"studies"`
	Warnings      []string            `json:"warnings,omitempty"`
}

type literatureAttempt struct {
	Term        string   `json:"entrez_term,omitempty"`
	Translation string   `json:"query_translation,omitempty"`
	Sort        string   `json:"sort"`
	Discovery   string   `json:"discovery,omitempty"`
	Filters     []string `json:"filters"`
	Relaxed     []string `json:"relaxed,omitempty"`
	Total       int      `json:"total"`
	Returned    int      `json:"returned"`
	New         int      `json:"new_studies_inspected"`
	NextOffset  *int     `json:"next_offset,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
	Error       string   `json:"error,omitempty"`
}

type literatureMatch struct {
	PMID    string   `json:"pmid"`
	Cohorts []string `json:"cohorts"`
}

type literatureStudy struct {
	PMID          string              `json:"pmid"`
	PMCID         string              `json:"pmcid,omitempty"`
	DOI           string              `json:"doi,omitempty"`
	Title         string              `json:"title,omitempty"`
	Source        string              `json:"source_url"`
	GEO           []literatureDataset `json:"geo"`
	Cohorts       []literatureCohort  `json:"cohorts"`
	Sources       []markerSource      `json:"sources"`
	MarkerCommand []string            `json:"marker_command"`
	Evidence      *markerPacket       `json:"marker_evidence,omitempty"`
	Warnings      []string            `json:"warnings,omitempty"`
}

type literatureDataset struct {
	Accession string `json:"accession"`
	Title     string `json:"title,omitempty"`
	URL       string `json:"url"`
	Updated   string `json:"last_updated,omitempty"`
	Source    string `json:"metadata_source,omitempty"`
}

type literatureSeries struct {
	details geoSeriesDetails
	source  markerSource
}

func runLiterature(ctx context.Context, args []string, out io.Writer, client geoClient, fail func(int, error) int) int {
	flags := flag.NewFlagSet("pubmed literature", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var options literatureOptions
	s := &options.search
	flags.StringVar(&s.pmid, "pmid", "", "check one published study without searching")
	flags.StringVar(&s.keyword, "keyword", "", "PubMed text words")
	flags.StringVar(&s.title, "title", "", "PubMed title words")
	flags.IntVar(&s.limit, "limit", 5, "maximum abstracts to check per search attempt")
	flags.IntVar(&s.offset, "offset", 0, "offset applied to each PubMed search attempt")
	flags.BoolVar(&options.evidence, "evidence", false, "include marker evidence packets")
	flags.StringVar(&options.cluster, "cluster", "", "filter typed marker evidence by exact published label")
	flags.StringVar(&options.article, "article", "", "local article for one PMID")
	flags.IntVar(&options.reviewRows, "review-rows", 200, "raw preview rows per unclassified table")
	flags.Func("supplement", "local supplement for one PMID; repeatable", func(value string) error {
		if strings.TrimSpace(value) == "" || len(options.supplements) >= markerMaxAttachments {
			return errors.New("expected a nonempty supplement path (maximum 48)")
		}
		options.supplements = append(options.supplements, value)
		return nil
	})
	addSampleFlags(flags, &s.fields, map[string]string{})
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, geoUsage)
			return 0
		}
		return fail(2, err)
	}
	s.pmid, s.keyword, s.title = strings.TrimSpace(s.pmid), strings.TrimSpace(s.keyword), strings.TrimSpace(s.title)
	options.cluster = strings.TrimSpace(options.cluster)
	provided := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { provided[f.Name] = true })
	if flags.NArg() != 0 || s.limit < 1 || s.limit > 20 || s.offset < 0 ||
		options.reviewRows < 0 || options.reviewRows > markerMaxRows ||
		(provided["pmid"] && (!pubmedID.MatchString(s.pmid) || s.title != "" || s.keyword != "" || provided["offset"])) ||
		(provided["article"] && strings.TrimSpace(options.article) == "") ||
		(provided["cluster"] && options.cluster == "") ||
		(s.pmid == "" && (options.article != "" || len(options.supplements) != 0)) ||
		strings.ContainsAny(s.keyword+s.title, "\"[]") {
		return fail(2, errors.New("invalid pubmed literature arguments; local article/supplement inputs require --pmid; see --help"))
	}
	if len(literatureValues("species", s.fields.species)) == 0 || len(literatureValues("tissue", s.fields.tissue)) == 0 {
		return fail(2, errors.New("pubmed literature requires a known --species and --tissue"))
	}
	if err := s.fields.validateValues(); err != nil {
		return fail(2, err)
	}
	options.evidence = options.evidence || options.cluster != "" || provided["review-rows"] || options.article != "" || len(options.supplements) != 0
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	page, err := client.literature(ctx, options)
	if err != nil {
		return fail(1, err)
	}
	if err := json.NewEncoder(out).Encode(page); err != nil {
		return fail(1, err)
	}
	return 0
}

func literatureTiers(fields sampleFields) [][]fieldFilter {
	filters := slices.DeleteFunc(fields.filters(), func(f fieldFilter) bool { return literatureUnknown(f.value) })
	tiers := [][]fieldFilter{filters}
	for _, field := range []string{"sex", "stage"} {
		if slices.ContainsFunc(filters, func(f fieldFilter) bool { return f.name == field }) {
			filters = slices.DeleteFunc(slices.Clone(filters), func(f fieldFilter) bool { return f.name == field })
			tiers = append(tiers, filters)
		}
	}
	return tiers
}

func citedLiteratureMatches(studies []literatureStudy, filters []fieldFilter) []literatureMatch {
	matches := []literatureMatch{}
	for _, study := range studies {
		match := literatureMatch{PMID: study.PMID}
		for _, cohort := range study.Cohorts {
			if cohort.Review == "" && !slices.ContainsFunc(filters, func(f fieldFilter) bool { return cohort.Fields[f.name].Status != "match" }) {
				match.Cohorts = append(match.Cohorts, cohort.ID)
			}
		}
		if len(match.Cohorts) > 0 {
			matches = append(matches, match)
		}
	}
	return matches
}

func literatureDiscoveryTerm(search pubmedSearchOptions, filters []fieldFilter) string {
	var clauses []string
	if term := search.term(); term != "" {
		clauses = append(clauses, term)
	}
	for _, field := range filters {
		terms := splitMixture(field.value)
		add := func(value string) {
			if !slices.ContainsFunc(terms, func(term string) bool { return strings.EqualFold(value, term) }) {
				terms = append(terms, value)
			}
		}
		// Indexed search terms widen discovery only. Original fields are
		// still checked at their full resolution against cohort evidence.
		for _, value := range literatureValues(field.name, field.value) {
			switch field.name {
			case "species":
				switch value {
				case "drosophila melanogaster":
					add("Drosophila melanogaster")
					add("Drosophila")
				case "homo sapiens":
					add("Homo sapiens")
					add("human")
				case "mus musculus":
					add("Mus musculus")
					add("mouse")
				}
			case "tissue":
				switch value {
				case "gut", "intestine":
					add("gut")
					add("midgut")
					add("hindgut")
					add("foregut")
					add("intestine")
				case "malpighian tubule":
					add("Malpighian tubule")
					add("Malpighian tubules")
				}
			}
		}
		clauses = append(clauses, quoteOR(terms, "tw"))
	}
	return strings.Join(clauses, " AND ")
}

func (c geoClient) literature(ctx context.Context, options literatureOptions) (*literatureResult, error) {
	target := options.search.fields
	result := &literatureResult{
		SchemaVersion: "1", Status: "insufficient_evidence", Query: options.search,
		Attempts: []literatureAttempt{}, Matches: []literatureMatch{}, Studies: []literatureStudy{},
		Warnings: target.warnings(),
	}
	seen := map[string]bool{}
	series := map[string]literatureSeries{}
	tiers := literatureTiers(target)
	setMatches := func(to int) bool {
		for _, tier := range tiers[:to+1] {
			if matches := citedLiteratureMatches(result.Studies, tier); len(matches) > 0 {
				result.Status = "matched"
				result.Matches, result.MatchedWith = matches, filterNames(tier)
				result.Relaxed = droppedNames(tiers[0], tier)
				return true
			}
		}
		return false
	}
	if options.search.pmid != "" {
		study, err := c.inspectLiteratureStudy(ctx, options, options.search.pmid, series)
		if err != nil {
			return nil, err
		}
		result.Studies = append(result.Studies, study)
		setMatches(len(tiers) - 1)
	} else {
		type searchTier struct {
			filters  []fieldFilter
			verifyTo int
		}
		var plan []searchTier
		if options.search.title != "" {
			// Context words need not appear in PubMed's index for an already
			// named paper. Discovery does not qualify it as a context match.
			plan = []searchTier{{verifyTo: len(tiers) - 1}}
		} else {
			for i, filters := range tiers {
				plan = append(plan, searchTier{filters, i})
			}
		}
		for i, step := range plan {
			const sortOrder = "relevance"
			term := literatureDiscoveryTerm(options.search, step.filters)
			page, ids, err := c.pubmedSearchIDs(ctx, options.search, term, sortOrder)
			a := literatureAttempt{
				Term: term, Translation: page.Translation, Sort: sortOrder,
				Filters: filterNames(step.filters), Total: page.Total,
				Returned: len(ids), NextOffset: page.NextOffset, Warnings: page.Warnings,
			}
			if options.search.title != "" {
				a.Discovery = "title"
			} else {
				a.Relaxed = droppedNames(tiers[0], step.filters)
			}
			if err != nil {
				a.Error = err.Error()
				result.Attempts = append(result.Attempts, a)
				if i == 0 {
					result.Status = "unavailable"
				}
				// A transport failure is not evidence that the strict query
				// found nothing. Report it without silently broadening.
				break
			}
			for _, id := range ids {
				if !pubmedID.MatchString(id) || seen[id] {
					continue
				}
				if ctx.Err() != nil {
					a.Error = ctx.Err().Error()
					break
				}
				seen[id] = true
				study, err := c.inspectLiteratureStudy(ctx, options, id, series)
				if err != nil {
					study.Warnings = append(study.Warnings, err.Error())
				}
				result.Studies = append(result.Studies, study)
				a.New++
			}
			result.Attempts = append(result.Attempts, a)
			if setMatches(step.verifyTo) || a.Error != "" {
				break
			}
		}
	}
	if result.Status == "insufficient_evidence" {
		result.Warnings = append(result.Warnings, "no verified same-cohort match in the inspected results; this does not establish that no suitable paper exists")
	}
	return result, nil
}

func (c geoClient) inspectLiteratureStudy(ctx context.Context, opt literatureOptions, pmid string, cache map[string]literatureSeries) (literatureStudy, error) {
	study := literatureStudy{
		PMID: pmid, Source: "https://pubmed.ncbi.nlm.nih.gov/" + pmid + "/", GEO: []literatureDataset{},
		Cohorts: []literatureCohort{}, Sources: []markerSource{},
		MarkerCommand: []string{"pubmed", "markers", "--pmid", pmid},
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	citations, err := c.pubmedCitations(ctx, []string{pmid})
	pub := markerSource{ID: "citation", Kind: "citation", Origin: "pubmed", URL: study.Source}
	if paper, ok := citations[pmid]; ok {
		study.Title, study.DOI = paper.Title, paper.DOI
	} else if err == nil {
		err = fmt.Errorf("PubMed record %s has no citation summary", pmid)
	}
	pub.finish(nil, err)
	study.Sources = append(study.Sources, pub)

	link := markerSource{ID: "geo-links", Kind: "geo_links", Origin: "pubmed", URL: c.eutils + "/elink.fcgi?" +
		url.Values{"dbfrom": {"pubmed"}, "db": {"gds"}, "id": {pmid}}.Encode()}
	links, linkErr := c.pubmedGEOLinks(ctx, []string{pmid})
	var summaries []geoSummary
	if linkErr == nil && len(links[pmid]) > 0 {
		summaries, linkErr = c.summaries(ctx, links[pmid])
	}
	link.finish(nil, linkErr)
	if linkErr == nil && len(summaries) < len(links[pmid]) {
		link.Status, link.Reason = "limited", "some linked GEO records lack an accession summary"
	}
	study.Sources = append(study.Sources, link)
	var primary []string
	addSeries := func(acc, title string) {
		if !strings.HasPrefix(acc, "GSE") || !geoAccession.MatchString(acc) || slices.Contains(primary, acc) {
			return
		}
		primary = append(primary, acc)
		s, ok := cache[acc]
		if !ok {
			s = c.literatureSeries(ctx, acc)
			cache[acc] = s
		}
		study.Sources = append(study.Sources, s.source)
		study.GEO = append(study.GEO, literatureDataset{acc, title, geoViewer + acc, s.details.Updated, s.source.ID})
		study.Cohorts = append(study.Cohorts, literatureGEOCohorts(acc, s.details.Samples, s.details.sampleIDs, s.source.ID, opt.search.fields)...)
	}
	for _, row := range summaries {
		if strings.HasPrefix(row.Accession, "GSE") {
			addSeries(row.Accession, row.Title)
		} else {
			if geoAccession.MatchString(row.Accession) && !slices.ContainsFunc(study.GEO, func(d literatureDataset) bool { return d.Accession == row.Accession }) {
				study.GEO = append(study.GEO, literatureDataset{Accession: row.Accession, Title: row.Title, URL: geoViewer + row.Accession})
			}
			for _, acc := range prefixedIDs("GSE", row.Series) {
				addSeries(acc, "")
			}
		}
	}

	if opt.evidence || err != nil || len(citedLiteratureMatches([]literatureStudy{study}, literatureTiers(opt.search.fields)[0])) == 0 {
		reviewRows := 0
		if opt.evidence {
			reviewRows = opt.reviewRows
		}
		paperCohorts := map[string][]literatureCohort{}
		packet, packetErr := c.buildMarkerPacket(ctx, pmid, opt.cluster, opt.article, opt.supplements, reviewRows, false, func(source string, table markerTable) {
			paperCohorts[source] = append(paperCohorts[source], literatureTableCohorts("paper-"+source, table, opt.search.fields)...)
		})
		if packetErr != nil {
			study.Warnings = append(study.Warnings, "article evidence: "+packetErr.Error())
			if opt.article != "" {
				return study, packetErr
			}
		} else {
			study.PMCID = packet.PMCID
			if study.Title == "" {
				study.Title = packet.Title
			}
			var documented []literatureCohort
			for _, src := range packet.Sources {
				for _, cohort := range paperCohorts[src.ID] {
					if src.Origin == "user_supplied" {
						cohort.Review = "user-supplied article or table was not independently verified against the PMID"
					} else if cohort.Review != "" && literatureDesignatedSampleTable(markerTable{name: src.Name, caption: src.Label}) {
						cohort.Review = ""
					}
					documented = append(documented, cohort)
				}
				src.ID = "paper-" + src.ID
				study.Sources = append(study.Sources, src)
			}
			study.Cohorts = reconcileLiteratureCohorts(study.Cohorts, documented, opt.search.fields)
			if opt.evidence {
				i := packet.source(link)
				for _, ds := range study.GEO {
					packet.addGEO(ds.Accession, packet.Sources[i].ID)
				}
				study.Evidence = packet
			}
		}
	} else {
		// Metadata alone can verify a context. Still resolve the article ID
		// without downloading the article or its supplements.
		lookup := markerSource{ID: "pmc-link", Kind: "article_lookup", Origin: "pubmed", URL: study.Source}
		pmcid, err := c.pubmedPMCID(ctx, pmid)
		lookup.finish(nil, err)
		if err == nil && pubmedID.MatchString(pmcid) {
			study.PMCID = "PMC" + pmcid
		} else if err == nil {
			lookup.Status, lookup.Reason = "unavailable", "no linked PMC ID"
		}
		study.Sources = append(study.Sources, lookup)
	}
	if opt.search.pmid != "" && err != nil && study.Title == "" && len(study.Cohorts) == 0 {
		return study, err
	}
	return study, nil
}

func (c geoClient) literatureSeries(ctx context.Context, acc string) literatureSeries {
	address := geoViewer + acc + "&targ=all&form=text&view=brief"
	s := literatureSeries{source: markerSource{
		ID: "geo-" + acc, Kind: "sample_metadata", Origin: "geo", URL: address, Name: acc,
	}}
	raw, err := c.getMarkerFile(ctx, address, geoMetaLimit)
	if err == nil {
		s.details, err = parseSeriesSOFT(bytes.NewReader(raw), acc)
	}
	s.source.finish(raw, err)
	if err == nil && len(s.details.Samples) == 0 {
		s.source.Status, s.source.Reason = "unavailable", "no sample records in GEO brief SOFT metadata"
	}
	return s
}
