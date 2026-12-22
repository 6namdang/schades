package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type literatureEvidence struct {
	Source          string `json:"source"`
	Locator         string `json:"locator"`
	Value           string `json:"value"`
	rawTissueSource bool
}

type literatureField struct {
	Status   string               `json:"status"`
	Evidence []literatureEvidence `json:"evidence,omitempty"`
}

type literatureCohort struct {
	ID     string                     `json:"id"`
	Sample string                     `json:"sample_accession,omitempty"`
	Review string                     `json:"review_only,omitempty"`
	Fields map[string]literatureField `json:"fields"`
}

func contextFieldName(s string) string {
	switch literatureText(s) {
	case "organism", "species", "scientific name":
		return "species"
	case "tissue", "tissue type", "organ", "anatomical site", "anatomic site", "anatomical region", "body site":
		return "tissue"
	case "stage", "age", "developmental stage", "development stage":
		return "stage"
	case "sex", "biological sex":
		return "sex"
	case "assay", "assay modality", "sequencing assay", "library strategy":
		return "assay"
	case "disease", "disease state", "disease condition":
		return "disease"
	case "perturbation", "treatment", "treatment condition":
		return "perturbation"
	}
	return ""
}

func literatureText(s string) string {
	s = strings.NewReplacer("_", " ", "‐", "-", "–", "-", "—", "-").Replace(s)
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func literatureUnknown(s string) bool {
	switch literatureText(s) {
	case "", "-", "unknown", "not known", "not available", "not provided", "not reported", "not specified", "not applicable", "na", "n/a", "unspecified", "missing":
		return true
	}
	return false
}

func makeLiteratureCohort(id string, observations map[string][]literatureEvidence, query sampleFields) literatureCohort {
	requested := map[string]string{
		"species": query.species, "tissue": query.tissue, "stage": query.stage, "sex": query.sex,
		"assay": query.assay, "disease": query.disease, "perturbation": query.perturbation,
	}
	c := literatureCohort{ID: id, Fields: make(map[string]literatureField, len(requested))}
	for name, queryValue := range requested {
		evidence := observations[name]
		if name == "tissue" && slices.ContainsFunc(evidence, func(e literatureEvidence) bool {
			return !e.rawTissueSource && !literatureUnknown(e.Value)
		}) {
			// A designated tissue supersedes an often opaque source name.
			evidence = slices.DeleteFunc(slices.Clone(evidence), func(e literatureEvidence) bool { return e.rawTissueSource })
		}
		if name == "stage" || name == "sex" || name == "species" || name == "tissue" ||
			len(evidence) > 0 || !literatureUnknown(queryValue) {
			c.Fields[name] = literatureField{Status: literatureFieldStatus(name, queryValue, evidence), Evidence: evidence}
		}
	}
	return c
}

func literatureFieldStatus(field, want string, evidence []literatureEvidence) string {
	match, mismatch := false, false
	for i, item := range evidence {
		for _, other := range evidence[:i] {
			if literatureCompare(field, other.Value, item.Value) == "mismatch" &&
				literatureCompare(field, item.Value, other.Value) == "mismatch" {
				return "conflicting"
			}
		}
		switch literatureCompare(field, want, item.Value) {
		case "match":
			match = true
		case "mismatch":
			mismatch = mismatch || !item.rawTissueSource
		}
	}
	switch {
	case match && mismatch:
		return "conflicting"
	case match:
		return "match"
	case mismatch:
		return "mismatch"
	default:
		return "unknown"
	}
}

func literatureValues(field, raw string) []string {
	var values []string
	for _, v := range splitMixture(raw) {
		if literatureUnknown(v) {
			continue
		}
		v = literatureText(v)
		switch field {
		case "species":
			switch v {
			case "d. melanogaster", "taxid:7227", "ncbitaxon:7227":
				v = "drosophila melanogaster"
			case "human", "taxid:9606", "ncbitaxon:9606":
				v = "homo sapiens"
			case "house mouse", "mouse", "taxid:10090", "ncbitaxon:10090":
				v = "mus musculus"
			}
		case "sex":
			switch v {
			case "m", "male", "males":
				v = "male"
			case "f", "female", "females":
				v = "female"
			case "both sexes", "male and female", "female and male", "male/female", "female/male":
				values = append(values, "male", "female")
				continue
			case "mixed", "hermaphrodite", "intersex":
			default:
				continue
			}
		case "tissue":
			switch v {
			case "mid-gut":
				v = "midgut"
			case "malpighian tubules":
				v = "malpighian tubule"
			case "whole-body":
				v = "whole body"
			}
		case "assay":
			switch v {
			case "scrna-seq", "scrnaseq", "single-cell rna-seq", "single cell rna-seq", "single-cell rna sequencing", "single cell rna sequencing":
				v = "scrna-seq"
			case "snrna-seq", "snrnaseq", "single-nucleus rna-seq", "single nucleus rna-seq", "single-nucleus rna sequencing", "single nucleus rna sequencing":
				v = "snrna-seq"
			case "rna seq", "rna sequencing":
				v = "rna-seq"
			}
		}
		values = append(values, v)
	}
	slices.Sort(values)
	return slices.Compact(values)
}

func literatureCompare(field, want, got string) string {
	if slices.ContainsFunc(strings.Split(want, ","), literatureUnknown) ||
		slices.ContainsFunc(strings.Split(got, ","), literatureUnknown) {
		return "unknown"
	}
	a, b := literatureValues(field, want), literatureValues(field, got)
	if len(a) == 0 || len(b) == 0 {
		return "unknown"
	}
	if slices.Equal(a, b) {
		return "match"
	}
	if field == "stage" && len(a) == 1 && len(b) == 1 {
		return compareLiteratureAge(a[0], b[0])
	}
	for _, x := range a {
		for _, y := range b {
			if x == y || contextBroadOverlap(field, x, y) {
				return "unknown" // overlap alone cannot establish equivalence
			}
		}
	}
	return "mismatch"
}

func contextBroadOverlap(field, a, b string) bool {
	switch field {
	case "species":
		return strings.HasPrefix(a, b+" ") || strings.HasPrefix(b, a+" ")
	case "tissue":
		broad := func(x, y string) bool {
			return x == "whole body" || x == "whole organism" ||
				((x == "gut" || x == "intestine") &&
					(y == "gut" || y == "intestine" || strings.Contains(y, "midgut") || strings.Contains(y, "hindgut") || strings.Contains(y, "foregut")))
		}
		// Qualified/ancestor terms cannot establish an exact tissue match.
		return broad(a, b) || broad(b, a) ||
			strings.HasPrefix(a, b+" ") || strings.HasSuffix(a, " "+b) ||
			strings.HasPrefix(b, a+" ") || strings.HasSuffix(b, " "+a)
	case "sex":
		return a == "mixed" || b == "mixed"
	case "assay":
		return a == "rna-seq" || b == "rna-seq" || a == "single cell" || b == "single cell"
	}
	return false
}

var literatureStage = regexp.MustCompile(`\b(adult|embryo|embryonic|larva|larval|pupa|pupal|juvenile|neonate|neonatal)\b`)
var literatureAge = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)(?:\s*(?:-|to)\s*([0-9]+(?:\.[0-9]+)?))?[ -]*(hours?|days?|weeks?|months?|years?)\b(?:[ -]*(old))?(?: +([a-z]+))?$`)

func stageValue(text string) string {
	switch stage := literatureStage.FindString(text); stage {
	case "embryonic":
		return "embryo"
	case "larval":
		return "larva"
	case "pupal":
		return "pupa"
	case "neonatal":
		return "neonate"
	default:
		return stage
	}
}

func compareLiteratureAge(want, got string) string {
	qAge, actualAge := literatureAge.FindStringSubmatch(want), literatureAge.FindStringSubmatch(got)
	knownStage := func(value string, age []string) string {
		if len(age) != 0 {
			return stageValue(age[5])
		}
		if literatureStage.FindString(value) == value {
			return stageValue(value)
		}
		return ""
	}
	qStage, actualStage := knownStage(want, qAge), knownStage(got, actualAge)
	if qStage != "" && actualStage != "" && qStage != actualStage {
		return "mismatch"
	}
	if qStage != "" && len(qAge) == 0 && qStage == actualStage {
		return "match"
	}
	if len(qAge) == 0 || len(actualAge) == 0 || qStage != actualStage ||
		strings.TrimSuffix(qAge[3], "s") != strings.TrimSuffix(actualAge[3], "s") {
		return "unknown"
	}
	rangeOf := func(parts []string) (float64, float64) {
		minimum, _ := strconv.ParseFloat(parts[1], 64)
		maximum := minimum
		if parts[2] != "" {
			maximum, _ = strconv.ParseFloat(parts[2], 64)
		}
		return minimum, maximum
	}
	lo, hi := rangeOf(qAge)
	actualLo, actualHi := rangeOf(actualAge)
	switch {
	case lo > hi || actualLo > actualHi:
		return "unknown"
	case lo <= actualLo && actualHi <= hi:
		return "match"
	case actualHi < lo || hi < actualLo:
		return "mismatch"
	default:
		return "unknown"
	}
}

var literatureSampleField = regexp.MustCompile(`^!Sample_(characteristics|source_name|organism)_ch([1-9][0-9]*)$`)
var literatureGSM = regexp.MustCompile(`^GSM[1-9][0-9]*$`)

func literatureGEOCohorts(series string, samples []geoSeriesSample, sampleIDs []string, src string, query sampleFields) []literatureCohort {
	listed := make(map[string]bool, len(sampleIDs))
	for _, id := range sampleIDs {
		listed[id] = true
	}
	var cohorts []literatureCohort
	for _, sample := range samples {
		if !literatureGSM.MatchString(sample.Accession) || (len(listed) != 0 && !listed[sample.Accession]) {
			continue
		}
		fields := make([]string, 0, len(sample.fields))
		for key := range sample.fields {
			fields = append(fields, key)
		}
		slices.Sort(fields)
		byChannel := map[string]map[string][]literatureEvidence{}
		for _, key := range fields {
			parts := literatureSampleField.FindStringSubmatch(key)
			if parts == nil {
				continue
			}
			observations := byChannel[parts[2]]
			if observations == nil {
				observations = map[string][]literatureEvidence{}
				byChannel[parts[2]] = observations
			}
			for i, raw := range sample.fields[key] {
				field, value := "", raw
				switch parts[1] {
				case "organism":
					field = "species"
				case "source_name":
					field = "tissue"
				case "characteristics":
					k, v, ok := strings.Cut(raw, ":")
					if ok {
						field, value = contextFieldName(k), strings.TrimSpace(v)
					}
				}
				if field != "" {
					observations[field] = append(observations[field], literatureEvidence{
						Source: src, Locator: fmt.Sprintf("%s %s[%d]: %s", sample.Accession, key, i+1, raw),
						Value: value, rawTissueSource: parts[1] == "source_name",
					})
				}
			}
		}
		channels := make([]string, 0, len(byChannel))
		for ch := range byChannel {
			channels = append(channels, ch)
		}
		slices.Sort(channels)
		for _, ch := range channels {
			obs := byChannel[ch]
			if len(obs["assay"]) == 0 && sample.LibraryStrategy != "" {
				obs["assay"] = []literatureEvidence{{Source: src, Locator: sample.Accession + " !Sample_library_strategy", Value: sample.LibraryStrategy}}
			}
			cohort := makeLiteratureCohort(series+"/"+sample.Accession+"/ch"+ch, obs, query)
			cohort.Sample = sample.Accession
			cohorts = append(cohorts, cohort)
		}
	}
	return cohorts
}

func literatureTableCohorts(source string, table markerTable, query sampleFields) []literatureCohort {
	if table.reason != "" {
		return nil
	}
	for i, row := range table.rows {
		if i >= 20 {
			break
		}
		fields, identity := map[string]string{}, ""
		for col := range markerMaxColumns {
			key := markerColumn(col)
			name := literatureText(row.Cells[key])
			switch name {
			case "sample id", "sample accession", "gsm", "cohort", "cohort id":
				if identity == "" {
					identity = key
				}
			default:
				if field := contextFieldName(name); field != "" {
					fields[key] = field
				}
			}
		}
		var species, tissue bool
		for _, name := range fields {
			species = species || name == "species"
			tissue = tissue || name == "tissue"
		}
		if identity == "" || !species || !tissue {
			continue
		}
		var out []literatureCohort
		for _, sample := range table.rows[i+1:] {
			id := strings.TrimSpace(sample.Cells[identity])
			if literatureUnknown(id) || strings.EqualFold(id, "total") {
				continue
			}
			observations := map[string][]literatureEvidence{}
			for i := range markerMaxColumns {
				col := markerColumn(i)
				field, value := fields[col], sample.Cells[col]
				if field != "" && value != "" {
					observations[field] = append(observations[field], literatureEvidence{
						Source: source, Locator: fmt.Sprintf("%s row %d column %s (%s)", table.name, sample.Row, col, row.Cells[col]), Value: value,
					})
				}
			}
			cohort := makeLiteratureCohort(fmt.Sprintf("%s/%s/%d:%s", source, table.name, sample.Row, id), observations, query)
			if literatureGSM.MatchString(id) {
				cohort.Sample = id
			}
			// A comparison table elsewhere in a paper need not describe
			// samples that this study generated or analyzed.
			if !literatureDesignatedSampleTable(table) {
				cohort.Review = "table is not designated as study sample/cohort metadata"
			}
			out = append(out, cohort)
		}
		return out
	}
	return nil
}

func literatureDesignatedSampleTable(t markerTable) bool {
	for _, section := range t.section {
		switch literatureText(section) {
		case "materials and methods", "methods", "star methods", "method details", "experimental procedures":
			return true
		}
	}
	scope := literatureText(t.name + " " + t.caption)
	for _, name := range []string{"sample metadata", "sample information", "sample characteristics", "cohort metadata", "cohort characteristics", "sample manifest"} {
		if strings.Contains(scope, name) || strings.Contains(scope, strings.ReplaceAll(name, " ", "-")) {
			return true
		}
	}
	return false
}

func reconcileLiteratureCohorts(geo, paper []literatureCohort, query sampleFields) []literatureCohort {
	// A GSM can recur in multiple series. Reconcile only the records for
	// that explicitly shared accession, and never merge GEO channels.
	bySample := map[string][]int{}
	for i, c := range geo {
		if c.Sample != "" {
			bySample[c.Sample] = append(bySample[c.Sample], i)
		}
	}
	for _, c := range paper {
		index := bySample[c.Sample]
		if len(index) == 0 || c.Review != "" {
			if c.Sample != "" && c.Review == "" {
				bySample[c.Sample] = []int{len(geo)}
			}
			geo = append(geo, c)
			continue
		}
		if len(index) != 1 {
			c.Review = "sample accession maps to multiple GEO contexts; table does not specify which one"
			geo = append(geo, c)
			continue
		}
		first := geo[index[0]]
		observations := map[string][]literatureEvidence{}
		for name, f := range first.Fields {
			observations[name] = append(observations[name], f.Evidence...)
		}
		for name, f := range c.Fields {
			observations[name] = append(observations[name], f.Evidence...)
		}
		merged := makeLiteratureCohort(first.ID, observations, query)
		merged.Sample = c.Sample
		geo[index[0]] = merged
	}
	return geo
}
