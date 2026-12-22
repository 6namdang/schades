package main

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const flyCatalogURL = flyHost + flyPath + "marker_home/"
const flyAtlasPMID = "35239393"

type flySearchQuery struct {
	Species string `json:"species"`
	Tissue  string `json:"tissue"`
	Stage   string `json:"stage,omitempty"`
	Sex     string `json:"sex,omitempty"`
}

type flySearchResult struct {
	Query           flySearchQuery `json:"query"`
	MatchedWith     []string       `json:"matched_with"`
	Relaxed         []string       `json:"relaxed,omitempty"`
	Fallback        bool           `json:"fallback"`
	FallbackReason  string         `json:"fallback_reason,omitempty"`
	Mismatches      []string       `json:"mismatches,omitempty"`
	UnknownFields   []string       `json:"unknown_fields,omitempty"`
	Results         []flyResult    `json:"results"`
	References      []flyReference `json:"references,omitempty"`
	AvailableLabels []string       `json:"available_specific_labels,omitempty"`
}

type flyReference struct {
	DatasetID  string `json:"dataset_id"`
	Title      string `json:"title"`
	PMID       string `json:"pmid,omitempty"`
	Tissue     string `json:"tissue"`
	StageMatch string `json:"stage_match,omitempty"`
	Source     string `json:"source_url"`
}

type flyCandidate struct {
	flyResult
	index []map[string]string
}

type flyCatalogRow struct {
	ID, Title, PMID, Species, Subset, Tissue, Treatment string
}

func flySearchMarkers(ctx context.Context, client *http.Client, fields sampleFields, opts flyOptions) (*flySearchResult, error) {
	rows, err := fetchFlyCatalog(ctx, client)
	if err != nil {
		return nil, err
	}
	result := &flySearchResult{
		Query:   flySearchQuery{Species: fields.species, Tissue: fields.tissue, Stage: fields.stage, Sex: fields.sex},
		Results: []flyResult{},
	}
	var specific, atlas []flyCandidate
	var atlasRows []flyCatalogRow
	for _, row := range rows {
		if !flySpeciesMatch(fields.species, row.Species) {
			continue
		}
		if !flyTissueMatch(fields.tissue, row.Tissue, "") {
			continue
		}
		if row.PMID == flyAtlasPMID || strings.EqualFold(row.Title, "FCA Data") {
			atlasRows = append(atlasRows, row)
			result.References = append(result.References, flyReference{
				row.ID, "Fly Cell Atlas", row.PMID, row.Tissue, flyStageStatus(fields.stage, "", row.Subset),
				flyHost + flyPath + "show_markers/" + row.ID,
			})
			continue
		}
		meta, err := flyDatasetMeta(ctx, client, row)
		if err != nil {
			return nil, err
		}
		if meta.Reference {
			atlas = append(atlas, meta)
			result.References = append(result.References, flyReference{
				meta.DatasetID, "Fly Cell Atlas", meta.PMID, meta.Tissue, flyStageStatus(fields.stage, meta.Stage, meta.Subset), meta.Source,
			})
			continue
		}
		specific = append(specific, meta)
	}
	steps := []struct {
		keepStage, keepSex bool
		relaxed            []string
	}{
		{true, true, nil},
		{true, false, []string{"sex"}},
		{false, false, []string{"sex", "stage"}},
	}
	if unknownOrEmpty(fields.sex) {
		steps[0].keepSex = false
		steps[1].keepSex = false
		steps[1].relaxed = nil
		steps[2].relaxed = []string{"stage"}
	}
	if unknownOrEmpty(fields.stage) {
		for i := range steps {
			steps[i].keepStage = false
		}
		if !unknownOrEmpty(fields.sex) {
			steps = []struct {
				keepStage, keepSex bool
				relaxed            []string
			}{{false, true, nil}, {false, false, []string{"sex"}}}
		} else {
			steps = steps[:1]
			steps[0].keepSex = false
		}
	}
	for _, step := range steps {
		matched, contextHits, labels, err := flyCollect(ctx, client, specific, fields, opts, step.keepStage, step.keepSex)
		if err != nil {
			return nil, err
		}
		if contextHits == 0 {
			continue
		}
		if len(matched) > 0 {
			result.Results = matched
		} else {
			result.AvailableLabels = labels
		}
		result.Relaxed = flyRelaxed(fields, step.relaxed)
		result.MatchedWith = flyMatchedWith(fields, result.Relaxed)
		return result, nil
	}
	if !flySpeciesMatch(fields.species, "Drosophila") {
		result.MatchedWith = []string{"species", "tissue"}
		result.Relaxed = flyRelaxed(fields, []string{"sex", "stage"})
		return result, nil
	}
	for _, row := range atlasRows {
		meta, err := flyDatasetMeta(ctx, client, row)
		if err != nil {
			return nil, err
		}
		atlas = append(atlas, meta)
	}
	matched, _, _, err := flyCollect(ctx, client, atlas, fields, opts, false, false)
	if err != nil {
		return nil, err
	}
	usedWholeBody := false
	if len(matched) == 0 {
		for _, row := range rows {
			if !flySpeciesMatch(fields.species, row.Species) || !(row.PMID == flyAtlasPMID || strings.EqualFold(row.Title, "FCA Data")) {
				continue
			}
			if !flyTissueMatch("whole body", row.Tissue, "") {
				continue
			}
			meta, err := flyDatasetMeta(ctx, client, row)
			if err != nil {
				return nil, err
			}
			atlas = append(atlas, meta)
		}
		matched, _, _, err = flyCollectAtlasBody(ctx, client, atlas, opts)
		if err != nil {
			return nil, err
		}
		usedWholeBody = len(matched) > 0
	}
	if len(matched) > 0 {
		result.Results = matched
	}
	result.Fallback = len(matched) > 0
	result.Relaxed = flyRelaxed(fields, []string{"sex", "stage"})
	if usedWholeBody {
		result.Relaxed = append(result.Relaxed, "tissue")
	}
	result.MatchedWith = flyMatchedWith(fields, result.Relaxed)
	if result.Fallback {
		result.FallbackReason = "no specific DRscDB dataset matched; used Fly Cell Atlas"
		if usedWholeBody {
			result.FallbackReason = "no same-tissue dataset matched; used whole-body Fly Cell Atlas"
		}
		result.Mismatches, result.UnknownFields = flyMismatches(fields, matched[0])
		for i := range result.Results {
			d := &result.Results[i]
			d.StageMatch = flyStageStatus(fields.stage, d.Stage, d.Subset)
		}
	}
	return result, nil
}

func flyCollect(ctx context.Context, client *http.Client, candidates []flyCandidate, fields sampleFields, opts flyOptions, keepStage, keepSex bool) ([]flyResult, int, []string, error) {
	var matched []flyResult
	var labels []string
	contextHits := 0
	for _, meta := range candidates {
		if !flyTissueMatch(fields.tissue, meta.Tissue, meta.Ontology) {
			continue
		}
		meta.StageMatch = flyStageStatus(fields.stage, meta.Stage, meta.Subset)
		if keepStage && meta.StageMatch == "mismatch" {
			continue
		}
		if keepSex && !unknownOrEmpty(fields.sex) && !flySexMatch(fields.sex, meta.Sex, meta.Subset) {
			continue
		}
		contextHits++
		markers, err := readFlyDataset(ctx, client, meta.flyResult, meta.index, opts)
		if err != nil {
			if strings.Contains(err.Error(), "no matching FlyRNAi cluster") {
				if _, rest, ok := strings.Cut(err.Error(), "available: "); ok {
					labels = append(labels, rest)
				}
				continue
			}
			return nil, 0, nil, err
		}
		matched = append(matched, *markers)
	}
	sort.Slice(matched, func(i, j int) bool {
		a, _ := strconv.Atoi(matched[i].DatasetID)
		b, _ := strconv.Atoi(matched[j].DatasetID)
		return a < b
	})
	return matched, contextHits, labels, nil
}

func flyCollectAtlasBody(ctx context.Context, client *http.Client, atlas []flyCandidate, opts flyOptions) ([]flyResult, int, []string, error) {
	var body []flyCandidate
	for _, meta := range atlas {
		if flyTissueMatch("whole body", meta.Tissue, meta.Ontology) {
			body = append(body, meta)
		}
	}
	return flyCollect(ctx, client, body, sampleFields{tissue: "whole body"}, opts, false, false)
}

func fetchFlyCatalog(ctx context.Context, client *http.Client) ([]flyCatalogRow, error) {
	doc, err := fetchFlyDoc(ctx, client, flyCatalogURL)
	if err != nil {
		return nil, fmt.Errorf("FlyRNAi marker catalog: %w", err)
	}
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "table" || flyAttr(n, "id") != "marker_data_table" {
			continue
		}
		var rows []flyCatalogRow
		for _, raw := range flyTableRows(n) {
			row := flyCatalogRow{
				ID: raw["dataset id"], Title: raw["paper title"], PMID: raw["pubmed id"],
				Species: raw["species"], Subset: raw["subset name"], Tissue: raw["tissue_type"], Treatment: raw["treatment"],
			}
			if !flyDatasetID.MatchString(row.ID) || row.Species == "" || row.Tissue == "" {
				return nil, fmt.Errorf("unexpected FlyRNAi catalog row in %s", flyCatalogURL)
			}
			rows = append(rows, row)
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("FlyRNAi marker catalog is empty")
		}
		return rows, nil
	}
	return nil, fmt.Errorf("FlyRNAi marker catalog table not found")
}

func flyDatasetMeta(ctx context.Context, client *http.Client, row flyCatalogRow) (flyCandidate, error) {
	meta := flyResult{
		DatasetID: row.ID, Dataset: row.Title, PMID: row.PMID, Species: row.Species,
		Tissue: row.Tissue, Subset: row.Subset, Sex: flySubsetSex(row.Subset), Treatment: row.Treatment,
		Reference: row.PMID == flyAtlasPMID || strings.EqualFold(row.Title, "FCA Data"),
		Source:    flyHost + flyPath + "show_markers/" + row.ID, Order: "source",
	}
	page := flyResult{}
	index, err := fetchFlyTable(ctx, client, meta.Source, &page)
	if err != nil {
		return flyCandidate{}, fmt.Errorf("FlyRNAi dataset %s: %w", row.ID, err)
	}
	if page.Dataset != "" {
		meta.Dataset = page.Dataset
	}
	if page.PMID != "" {
		meta.PMID = page.PMID
	}
	if page.Tissue != "" {
		meta.Tissue = page.Tissue
	}
	meta.Ontology, meta.Stage, meta.Treatment = page.Ontology, page.Stage, page.Treatment
	if page.Subset != "" {
		meta.Subset, meta.Sex = page.Subset, page.Sex
	}
	meta.Reference = meta.Reference || meta.PMID == flyAtlasPMID || strings.EqualFold(meta.Dataset, "FCA Data")
	return flyCandidate{meta, index}, nil
}

func fetchFlyDoc(ctx context.Context, client *http.Client, address string) (*html.Node, error) {
	res, err := flyGET(ctx, client, address)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d %s", res.StatusCode, http.StatusText(res.StatusCode))
	}
	return html.Parse(res.Body)
}

func flyGET(ctx context.Context, client *http.Client, address string) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "schades")
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusTooManyRequests && res.StatusCode != http.StatusServiceUnavailable || attempt == 3 {
			return res, nil
		}
		res.Body.Close()
		timer := time.NewTimer(time.Duration(attempt+1) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func flySpeciesMatch(query, value string) bool {
	return flyCanonSpecies(query) != "" && flyCanonSpecies(query) == flyCanonSpecies(value)
}

func flyCanonSpecies(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "drosophila", "drosophila melanogaster", "d. melanogaster":
		return "drosophila"
	case "human", "homo sapiens":
		return "human"
	case "mouse", "mus musculus":
		return "mouse"
	case "zebrafish", "danio rerio":
		return "zebrafish"
	case "mosquito":
		return "mosquito"
	default:
		return strings.ToLower(strings.TrimSpace(value))
	}
}

func flyTissueMatch(query, tissue, ontology string) bool {
	q := flyCanonTissue(query)
	return q != "" && (q == flyCanonTissue(tissue) || q == flyCanonTissue(ontology))
}

func flyCanonTissue(value string) string {
	v := strings.ToLower(strings.TrimSpace(value))
	v = strings.ReplaceAll(v, "_", " ")
	switch v {
	case "midgut", "gut", "intestine", "intestinal", "adult midgut":
		return "gut"
	case "malpighian tubule", "malpighian tubules", "fly kidney":
		return "malpighian tubule"
	case "whole body", "whole-body":
		return "whole body"
	default:
		return v
	}
}

func flyStageStatus(query, stage, subset string) string {
	if unknownOrEmpty(query) {
		return ""
	}
	q := flyCanonStage(query)
	s := flyCanonStage(stage)
	age := ""
	if raw, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(subset)), "age_"); ok {
		age = flyCanonStage(raw)
	}
	if q == s || (age != "" && q == age) {
		return "match"
	}
	switch s {
	case "", "-", "n/a", "na", "not specified", "unknown":
		if age == "" {
			return "unknown"
		}
	}
	return "mismatch"
}

func flyCanonStage(value string) string {
	v := strings.ToLower(strings.TrimSpace(value))
	v = strings.ReplaceAll(v, "_", " ")
	v = strings.TrimPrefix(v, "age ")
	v = strings.TrimSuffix(v, " days")
	v = strings.TrimSuffix(v, " day")
	if age, ok := strings.CutSuffix(v, "d"); ok {
		if _, err := strconv.Atoi(strings.TrimSpace(age)); err == nil {
			v = age
		}
	}
	return strings.TrimSpace(v)
}

func flySexMatch(query, sex, subset string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	return q != "" && (q == strings.ToLower(sex) || q == strings.ToLower(subset))
}

func flySubsetSex(subset string) string {
	switch strings.ToLower(strings.TrimSpace(subset)) {
	case "female", "male", "mixed":
		return strings.ToLower(strings.TrimSpace(subset))
	default:
		return ""
	}
}

func flyRelaxed(fields sampleFields, dropped []string) []string {
	var out []string
	for _, name := range dropped {
		if name == "sex" && unknownOrEmpty(fields.sex) {
			continue
		}
		if name == "stage" && unknownOrEmpty(fields.stage) {
			continue
		}
		out = append(out, name)
	}
	return out
}

func flyMatchedWith(fields sampleFields, relaxed []string) []string {
	dropped := map[string]bool{}
	for _, name := range relaxed {
		dropped[name] = true
	}
	var matched []string
	for _, name := range []string{"species", "tissue", "stage", "sex"} {
		value := map[string]string{"species": fields.species, "tissue": fields.tissue, "stage": fields.stage, "sex": fields.sex}[name]
		if unknownOrEmpty(value) || dropped[name] {
			continue
		}
		matched = append(matched, name)
	}
	return matched
}

func flyMismatches(fields sampleFields, got flyResult) (out, unknown []string) {
	if status := flyStageStatus(fields.stage, got.Stage, got.Subset); status == "unknown" {
		unknown = append(unknown, "stage")
	} else if status == "mismatch" {
		stage := got.Stage
		if stage == "" {
			stage = got.Subset
		}
		if stage == "" {
			stage = "unknown"
		}
		out = append(out, "stage: "+stage)
	}
	if !unknownOrEmpty(fields.sex) && !flySexMatch(fields.sex, got.Sex, got.Subset) {
		sex := got.Sex
		if sex == "" {
			unknown = append(unknown, "sex")
		} else {
			out = append(out, "sex: "+sex)
		}
	}
	if !flyTissueMatch(fields.tissue, got.Tissue, got.Ontology) {
		out = append(out, "tissue: "+got.Tissue)
	}
	return out, unknown
}
