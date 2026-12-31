package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const flyGeneLimit = 1000

// flyGene links the names and IDs that different sources use for one gene.
// Status, matched_by, and note are FlyBase's own words where it gives them.
type flyGene struct {
	Query      string    `json:"query,omitempty"`
	Status     string    `json:"status,omitempty"`
	MatchedBy  string    `json:"matched_by,omitempty"`
	Note       string    `json:"note,omitempty"`
	ID         string    `json:"flybase_id,omitempty"`
	Symbol     string    `json:"symbol,omitempty"`
	Name       string    `json:"name,omitempty"`
	Annotation string    `json:"annotation_id,omitempty"`
	Entrez     string    `json:"entrez_id,omitempty"`
	Species    string    `json:"species,omitempty"`
	Type       string    `json:"gene_type,omitempty"`
	Source     string    `json:"source_url,omitempty"`
	Synonyms   []string  `json:"synonyms,omitempty"`
	GO         *flyGO    `json:"gene_ontology,omitempty"`
	Candidates []flyGene `json:"candidates,omitempty"`
}

type flyGO struct {
	Process   []flyGOTerm `json:"biological_process"`
	Function  []flyGOTerm `json:"molecular_function"`
	Component []flyGOTerm `json:"cellular_component"`
}

// A negated term records that the gene does not have this role.
type flyGOTerm struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Qualifier    string          `json:"qualifier,omitempty"`
	Negated      bool            `json:"negated,omitempty"`
	Experimental bool            `json:"experimental"`
	Evidence     []flyGOEvidence `json:"evidence,omitempty"`
}

type flyGOEvidence struct {
	Text      string `json:"text"`
	Reference string `json:"reference,omitempty"`
}

type flyGenesResult struct {
	Source  string         `json:"source_url"`
	Release string         `json:"release"`
	Counts  map[string]int `json:"counts"`
	Genes   []flyGene      `json:"genes"`
}

func parseFlyBaseGenes(args []string) (genes []string, details bool, err error) {
	for len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		genes, args = append(genes, args[0]), args[1:]
	}
	flags := flag.NewFlagSet("flybase genes", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("genes-file", "", "file of genes separated by commas or lines")
	flags.BoolVar(&details, "details", false, "include synonyms and GO evidence")
	if err := flags.Parse(args); err != nil {
		return nil, false, err
	}
	if flags.NArg() != 0 {
		return nil, false, fmt.Errorf("unexpected argument %q; put genes before the flags", flags.Arg(0))
	}
	if *path != "" {
		data, err := os.ReadFile(*path)
		if err != nil {
			return nil, false, err
		}
		genes = append(genes, string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	}
	if genes = drGeneList(genes); len(genes) == 0 || len(genes) > flyGeneLimit {
		return nil, false, fmt.Errorf("expected flybase genes GENE ... [--genes-file PATH] [--details], with 1 to %d genes", flyGeneLimit)
	}
	return genes, details, nil
}

var flyAnnotationAlias = regexp.MustCompile(`^Dmel[_\\](C[GR][0-9]+)$`)

// flybaseGenes accepts symbols, names, synonyms, CG numbers, current or old
// FBgn IDs, and Entrez IDs. It reports ambiguous names instead of choosing.
func (c geoClient) flybaseGenes(ctx context.Context, queries []string, details bool) (*flyGenesResult, error) {
	result := &flyGenesResult{Source: c.flybase, Counts: map[string]int{}, Genes: make([]flyGene, len(queries))}
	// FlyBase reads a bare number as a stock, so find the CG number of an Entrez
	// ID through NCBI. The report's own Entrez link then has to agree.
	var entrez []string
	for _, query := range queries {
		if flyDatasetID.MatchString(query) {
			entrez = append(entrez, query)
		}
	}
	records, err := c.ncbiGenes(ctx, entrez)
	if err != nil {
		return nil, err
	}
	var names []string
	var asked []int
	for i, query := range queries {
		g := &result.Genes[i]
		g.Query = query
		if flyDatasetID.MatchString(query) {
			record, ok := records[query]
			switch {
			case !ok:
				g.Status, g.Note = "unknown", "NCBI Gene has no record with this ID"
			case record.Organism.TaxID != 7227:
				g.Status, g.Note = "unknown", "this Entrez ID belongs to "+cmp.Or(record.Organism.Name, "another species")
			case record.retired():
				g.Status, g.Note = "unknown", "NCBI Gene retired this ID"
				if !ncbiUnset(record.Current) {
					g.Note += "; replaced by " + fmt.Sprint(record.Current)
				}
			}
			if g.Status != "" {
				continue
			}
			query = record.Name
			for alias := range strings.SplitSeq(record.Aliases, ", ") {
				if match := flyAnnotationAlias.FindStringSubmatch(alias); match != nil {
					query = match[1]
					break
				}
			}
		}
		names, asked = append(names, query), append(asked, i)
	}
	if len(names) > 0 {
		ids := make([][]string, len(queries))
		if result.Release, err = c.flybaseValidate(ctx, names, asked, result.Genes, ids); err != nil {
			return nil, err
		}
		if err := c.flybaseReports(ctx, result.Genes, ids, details); err != nil {
			return nil, err
		}
	}
	for i := range result.Genes {
		g := &result.Genes[i]
		if flyDatasetID.MatchString(g.Query) && g.ID != "" {
			if g.Entrez != g.Query {
				*g = flyGene{Query: g.Query, Status: "unknown", Note: "FlyBase does not link a gene to this Entrez ID"}
			} else {
				g.Status, g.MatchedBy, g.Note = "matched", "entrez_id", ""
			}
		}
		if g.Note == "" && g.Query != g.Symbol && strings.EqualFold(g.Query, g.Symbol) {
			g.Note = "letter case differs from the FlyBase symbol"
		}
		result.Counts[g.Status]++
	}
	return result, nil
}

func (c geoClient) flybaseValidate(ctx context.Context, names []string, asked []int, genes []flyGene, ids [][]string) (string, error) {
	arguments := map[string]json.RawMessage{"species": json.RawMessage(`"Dmel"`), "target_class": json.RawMessage(`"gene"`), "limit": json.RawMessage(fmt.Sprint(flyGeneLimit))}
	arguments["ids"], _ = json.Marshal(names)
	reply, err := c.flybaseCall(ctx, "validate_ids", arguments)
	if err != nil {
		return "", err
	}
	var data struct {
		Release string `json:"release"`
		Results []struct {
			Input     string   `json:"input"`
			IDs       []string `json:"current_ids"`
			MatchedBy string   `json:"matched_by"`
			Note      string   `json:"note"`
			Status    string   `json:"status"`
		} `json:"results"`
	}
	if err := json.Unmarshal(reply.Data, &data); err != nil {
		return "", fmt.Errorf("invalid FlyBase ID reply: %w", err)
	}
	if len(data.Results) != len(names) {
		return "", fmt.Errorf("FlyBase answered %d of %d gene names", len(data.Results), len(names))
	}
	for i, row := range data.Results {
		if row.Input != names[i] || row.Status == "" {
			return "", fmt.Errorf("FlyBase's answer for %q does not match the request", names[i])
		}
		g := &genes[asked[i]]
		g.Status, g.Note = row.Status, row.Note
		if row.MatchedBy != "none" {
			g.MatchedBy = row.MatchedBy
		}
		ids[asked[i]] = slices.DeleteFunc(row.IDs, func(id string) bool { return !drGeneID.MatchString(id) })
	}
	return data.Release, nil
}

// flybaseReports fills in each gene, or its candidates when several match.
func (c geoClient) flybaseReports(ctx context.Context, genes []flyGene, ids [][]string, details bool) error {
	type job struct {
		target *flyGene
		id     string
		full   bool
	}
	var jobs []job
	for i := range genes {
		if len(ids[i]) == 1 {
			jobs = append(jobs, job{&genes[i], ids[i][0], true})
			continue
		}
		genes[i].Candidates = make([]flyGene, len(ids[i]))
		for j, id := range ids[i] {
			jobs = append(jobs, job{&genes[i].Candidates[j], id, false})
		}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			if err := c.flybaseReport(ctx, j.target, j.id, j.full, details); err != nil {
				cancel(fmt.Errorf("FlyBase gene %s: %w", j.id, err))
			}
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}

func (c geoClient) flybaseReport(ctx context.Context, g *flyGene, id string, full, details bool) error {
	sections := []string{"identity", "external_links"}
	if full {
		sections = append(sections, "go_full")
	}
	if full && details {
		sections = append(sections, "synonyms")
	}
	arguments := map[string]json.RawMessage{}
	arguments["id"], _ = json.Marshal(id)
	arguments["sections"], _ = json.Marshal(sections)
	reply, err := c.flybaseCall(ctx, "get_report", arguments)
	if err != nil {
		return err
	}
	type annotation struct {
		ID           string `json:"term_id"`
		Name         string `json:"term"`
		Qualifier    string `json:"qualifier"`
		Negated      bool   `json:"negated"`
		Experimental bool   `json:"is_experimental"`
		Evidence     string `json:"evidence"`
		Reference    string `json:"reference_id"`
	}
	var data struct {
		Truncated bool `json:"truncated"`
		Links     struct {
			Report string `json:"report"`
		} `json:"links"`
		Sections struct {
			Identity struct {
				ID, Symbol, Name, Species string
				Annotation                string `json:"annotation_id"`
				Type                      string `json:"gene_type"`
			} `json:"identity"`
			Links []struct{ Accession, Database string } `json:"external_links"`
			GO    struct {
				Process   []annotation `json:"biological_process"`
				Function  []annotation `json:"molecular_function"`
				Component []annotation `json:"cellular_component"`
			} `json:"go_full"`
			Synonyms []struct {
				Name    string `json:"name"`
				Current bool   `json:"is_current"`
			} `json:"synonyms"`
		} `json:"sections"`
	}
	if err := json.Unmarshal(reply.Data, &data); err != nil {
		return fmt.Errorf("invalid report: %w", err)
	}
	identity := data.Sections.Identity
	if data.Truncated || identity.ID != id || identity.Symbol == "" {
		return errors.New("the report is incomplete or belongs to another gene")
	}
	g.ID, g.Symbol, g.Name, g.Species = identity.ID, identity.Symbol, identity.Name, identity.Species
	g.Annotation, g.Type, g.Source = identity.Annotation, identity.Type, data.Links.Report
	for _, link := range data.Sections.Links {
		if link.Database != "EntrezGene" {
			continue
		}
		if g.Entrez != "" && g.Entrez != link.Accession {
			return fmt.Errorf("FlyBase links it to more than one Entrez ID (%s, %s)", g.Entrez, link.Accession)
		}
		g.Entrez = link.Accession
	}
	for _, s := range data.Sections.Synonyms {
		if !s.Current && !slices.Contains(g.Synonyms, s.Name) {
			g.Synonyms = append(g.Synonyms, s.Name)
		}
	}
	if !full {
		return nil
	}
	// FlyBase has one row per experiment. Give each term once.
	terms := func(rows []annotation) []flyGOTerm {
		out := []flyGOTerm{}
		for _, row := range rows {
			i := slices.IndexFunc(out, func(t flyGOTerm) bool { return t.ID == row.ID && t.Qualifier == row.Qualifier })
			if i < 0 {
				i = len(out)
				out = append(out, flyGOTerm{ID: row.ID, Name: row.Name, Qualifier: row.Qualifier, Negated: row.Negated})
			}
			out[i].Experimental = out[i].Experimental || row.Experimental
			if details {
				out[i].Evidence = append(out[i].Evidence, flyGOEvidence{row.Evidence, row.Reference})
			}
		}
		return out
	}
	g.GO = &flyGO{terms(data.Sections.GO.Process), terms(data.Sections.GO.Function), terms(data.Sections.GO.Component)}
	return nil
}
