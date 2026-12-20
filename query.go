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
)

type sampleFields struct {
	species, tissue, stage, sex  string
	disease, perturbation, assay string
}

type queryResult struct {
	Ready        bool     `json:"ready"`
	Species      string   `json:"species,omitempty"`
	Tissue       string   `json:"tissue,omitempty"`
	Stage        string   `json:"stage,omitempty"`
	Sex          string   `json:"sex,omitempty"`
	Disease      string   `json:"disease,omitempty"`
	Perturbation string   `json:"perturbation,omitempty"`
	Assay        string   `json:"assay,omitempty"`
	Missing      []string `json:"missing,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
}

type fieldFilter struct {
	name  string
	value string
}

func addSampleFlags(flags *flag.FlagSet, fields *sampleFields, seen map[string]string) {
	bind := func(name string, dest *string) {
		flags.Func(name, name, func(value string) error {
			value = strings.TrimSpace(value)
			if value == "" {
				return fmt.Errorf("--%s must not be empty", name)
			}
			if prev, ok := seen[name]; ok && !strings.EqualFold(prev, value) {
				return fmt.Errorf("conflicting --%s values %q and %q", name, prev, value)
			}
			seen[name] = value
			*dest = value
			return nil
		})
	}
	bind("species", &fields.species)
	bind("tissue", &fields.tissue)
	bind("stage", &fields.stage)
	bind("sex", &fields.sex)
	bind("disease", &fields.disease)
	bind("perturbation", &fields.perturbation)
	bind("assay", &fields.assay)
}

func parseQuery(args []string) (sampleFields, error) {
	flags := flag.NewFlagSet("query", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var fields sampleFields
	addSampleFlags(flags, &fields, map[string]string{})
	if err := flags.Parse(args); err != nil {
		return fields, err
	}
	if flags.NArg() != 0 {
		return fields, errors.New("pass extracted fields as flags, for example --species NAME --tissue NAME")
	}
	if err := fields.validateValues(); err != nil {
		return fields, err
	}
	return fields, nil
}

func (f sampleFields) used() bool {
	return f.tissue != "" || f.stage != "" || f.sex != "" ||
		f.disease != "" || f.perturbation != "" || f.assay != ""
}

func (f sampleFields) validateValues() error {
	for _, value := range []string{f.species, f.tissue, f.stage, f.sex, f.disease, f.perturbation, f.assay} {
		if strings.ContainsAny(value, "\"[]") {
			return errors.New("field values cannot contain quotes or Entrez field tags")
		}
	}
	return nil
}

func (f sampleFields) requireReady() error {
	if !f.used() {
		return nil
	}
	if f.species == "" || f.tissue == "" {
		return errors.New("structured search requires --species and --tissue; run schades query first")
	}
	return f.validateValues()
}

func (f sampleFields) warnings() []string {
	var warnings []string
	if unknownOrEmpty(f.stage) {
		warnings = append(warnings, "stage unknown")
	}
	if unknownOrEmpty(f.sex) {
		warnings = append(warnings, "sex unknown")
	}
	return warnings
}

func unknownOrEmpty(value string) bool {
	return value == "" || strings.EqualFold(value, "unknown")
}

func splitMixture(value string) []string {
	var parts []string
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part != "" && !strings.EqualFold(part, "unknown") {
			parts = append(parts, part)
		}
	}
	return parts
}

func (f sampleFields) filters() []fieldFilter {
	var filters []fieldFilter
	add := func(name, value string) {
		if !unknownOrEmpty(value) {
			filters = append(filters, fieldFilter{name: name, value: value})
		}
	}
	add("species", f.species)
	add("tissue", f.tissue)
	add("stage", f.stage)
	add("sex", f.sex)
	add("disease", f.disease)
	add("perturbation", f.perturbation)
	add("assay", f.assay)
	return filters
}

func relaxFilters(filters []fieldFilter) [][]fieldFilter {
	steps := [][]fieldFilter{filters}
	drop := func(name string) {
		last := steps[len(steps)-1]
		var next []fieldFilter
		removed := false
		for _, filter := range last {
			if filter.name == name {
				removed = true
				continue
			}
			next = append(next, filter)
		}
		if removed {
			steps = append(steps, next)
		}
	}
	drop("sex")
	drop("stage")
	drop("tissue")
	return steps
}

func filterNames(filters []fieldFilter) []string {
	names := make([]string, 0, len(filters))
	for _, filter := range filters {
		names = append(names, filter.name)
	}
	return names
}

func droppedNames(all, kept []fieldFilter) []string {
	have := map[string]bool{}
	for _, filter := range kept {
		have[filter.name] = true
	}
	var dropped []string
	for _, name := range []string{"sex", "stage", "tissue"} {
		for _, filter := range all {
			if filter.name == name && !have[name] {
				dropped = append(dropped, name)
				break
			}
		}
	}
	return dropped
}

func geoFieldTerm(filter fieldFilter) string {
	parts := splitMixture(filter.value)
	tag := map[string]string{
		"species": "Organism", "tissue": "Sample Source", "stage": "Attribute",
		"sex": "Attribute", "disease": "Attribute", "perturbation": "Attribute",
	}[filter.name]
	if tag == "" {
		return quoteOR(parts, "")
	}
	return quoteOR(parts, tag)
}

func pubmedFieldTerm(filter fieldFilter) string {
	return quoteOR(splitMixture(filter.value), "tw")
}

func quoteOR(parts []string, tag string) string {
	var terms []string
	for _, part := range parts {
		if tag == "" {
			terms = append(terms, strconv.Quote(part))
		} else {
			terms = append(terms, fmt.Sprintf("%q[%s]", part, tag))
		}
	}
	if len(terms) == 1 {
		return terms[0]
	}
	return "(" + strings.Join(terms, " OR ") + ")"
}

func (c geoClient) checkQuery(ctx context.Context, fields sampleFields) (queryResult, error) {
	result := queryResult{
		Species: fields.species, Tissue: fields.tissue, Stage: fields.stage, Sex: fields.sex,
		Disease: fields.disease, Perturbation: fields.perturbation, Assay: fields.assay,
		Warnings: fields.warnings(),
	}
	if fields.species == "" {
		result.Missing = append(result.Missing, "species")
	}
	if fields.tissue == "" {
		result.Missing = append(result.Missing, "tissue")
	}
	if fields.species != "" {
		for _, name := range splitMixture(fields.species) {
			ok, err := c.taxonomyHasSpecies(ctx, name)
			if err != nil {
				return queryResult{}, err
			}
			if !ok {
				result.Warnings = append(result.Warnings, "species unresolved: "+name)
				result.Ready = false
				return result, nil
			}
		}
	}
	result.Ready = len(result.Missing) == 0
	return result, nil
}

func (c geoClient) taxonomyHasSpecies(ctx context.Context, name string) (bool, error) {
	var response struct {
		Result *struct {
			Count string `json:"count"`
		} `json:"esearchresult"`
	}
	err := c.entrez(ctx, "esearch.fcgi", url.Values{
		"db":     {"taxonomy"},
		"term":   {name + "[Scientific Name]"},
		"retmax": {"1"},
	}, &response)
	if err != nil {
		return false, err
	}
	if response.Result == nil {
		return false, errors.New("NCBI Taxonomy returned no search result")
	}
	count, err := strconv.Atoi(response.Result.Count)
	return err == nil && count > 0, err
}
