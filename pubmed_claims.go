package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const claimRulesetVersion = "1"

const (
	claimIdentification = "identification_marker"
	claimEnriched       = "enriched_gene"
	claimStatistical    = "statistical_marker"
	claimComputed       = "computed_marker"
	claimCuratorSupport = "curator_annotation_support"
	claimExpression     = "expression_change"
)

type claimQuery struct {
	PMIDs      []string `json:"pmids"`
	Cluster    string   `json:"cluster,omitempty"`
	Gene       string   `json:"gene,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	Tissue     string   `json:"tissue,omitempty"`
	ReviewText string   `json:"review_text,omitempty"`
	Limit      int      `json:"limit"`
	Offset     int      `json:"offset"`
}

type claimBundle struct {
	SchemaVersion string        `json:"schema_version"`
	Ruleset       string        `json:"ruleset_version"`
	Query         claimQuery    `json:"query"`
	Total         int           `json:"total"`
	NextOffset    *int          `json:"next_offset,omitempty"`
	Claims        []markerClaim `json:"claims"`
	Studies       []claimStudy  `json:"studies"`
}

type claimStudy struct {
	PMID     string          `json:"pmid"`
	PMCID    string          `json:"pmcid,omitempty"`
	Title    string          `json:"title,omitempty"`
	Coverage string          `json:"coverage"`
	Sources  []markerSource  `json:"sources"`
	Warnings []string        `json:"warnings,omitempty"`
	Review   []claimEvidence `json:"review_passages,omitempty"`
}

type markerClaim struct {
	ID       string            `json:"id"`
	PMID     string            `json:"pmid"`
	CellType string            `json:"cell_type"`
	Ontology string            `json:"ontology_id,omitempty"`
	Gene     string            `json:"gene"`
	GeneID   string            `json:"gene_id,omitempty"`
	Kind     string            `json:"kind"`
	Relation string            `json:"relation,omitempty"`
	Context  map[string]string `json:"context,omitempty"`
	Values   map[string]string `json:"reported_values,omitempty"`
	Partial  bool              `json:"partial,omitempty"`
	Evidence claimEvidence     `json:"evidence"`
}

type claimEvidence struct {
	SourceID  string   `json:"source_id,omitempty"`
	URL       string   `json:"url"`
	SHA256    string   `json:"sha256"`
	Section   []string `json:"section,omitempty"`
	Anchor    string   `json:"anchor,omitempty"`
	Paragraph int      `json:"paragraph,omitempty"`
	Table     string   `json:"sheet_or_table,omitempty"`
	Row       int      `json:"row,omitempty"`
	Column    string   `json:"column,omitempty"`
	Field     string   `json:"field,omitempty"`
	Quote     string   `json:"quote,omitempty"`
	Mapping   string   `json:"scope_mapping,omitempty"`
}

func runPubMedClaims(ctx context.Context, args []string, out io.Writer, client geoClient, fail func(int, error) int) int {
	flags := flag.NewFlagSet("pubmed claims", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var q claimQuery
	flags.Func("pmid", "PubMed ID (repeatable)", func(value string) error {
		value = strings.TrimSpace(value)
		if !pubmedID.MatchString(value) || len(q.PMIDs) >= 10 {
			return errors.New("expected a PubMed ID (at most ten)")
		}
		if !slices.Contains(q.PMIDs, value) {
			q.PMIDs = append(q.PMIDs, value)
		}
		return nil
	})
	flags.StringVar(&q.Cluster, "cluster", "", "exact published cell-type label")
	flags.StringVar(&q.Gene, "gene", "", "exact published gene symbol or ID")
	flags.StringVar(&q.Kind, "kind", "", "evidence class")
	flags.StringVar(&q.Tissue, "tissue", "", "explicit tissue recorded in claim provenance")
	flags.StringVar(&q.ReviewText, "review-text", "", "additional literal phrase required in review passages, not a claim filter")
	flags.IntVar(&q.Limit, "limit", 100, "maximum claims to print per page")
	flags.IntVar(&q.Offset, "offset", 0, "number of claims to skip")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, geoUsage)
			return 0
		}
		return fail(2, err)
	}
	blank := false
	flags.Visit(func(f *flag.Flag) {
		blank = blank || (f.Name != "pmid" && strings.TrimSpace(f.Value.String()) == "")
	})
	q.Cluster, q.Gene, q.Kind, q.Tissue = strings.TrimSpace(q.Cluster), strings.TrimSpace(q.Gene), strings.TrimSpace(q.Kind), strings.TrimSpace(q.Tissue)
	q.ReviewText = strings.TrimSpace(q.ReviewText)
	if len(q.PMIDs) == 0 || flags.NArg() != 0 || blank || q.Offset < 0 || q.Limit < 1 || q.Limit > 5000 ||
		!slices.Contains([]string{"", claimIdentification, claimEnriched, claimStatistical, claimComputed, claimCuratorSupport, claimExpression}, q.Kind) {
		return fail(2, errors.New("invalid pubmed claims arguments; see --help"))
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	bundle := client.pubmedClaims(ctx, q)
	if err := json.NewEncoder(out).Encode(bundle); err != nil {
		return fail(1, err)
	}
	return 0
}

func (c geoClient) pubmedClaims(ctx context.Context, q claimQuery) claimBundle {
	b := claimBundle{SchemaVersion: "1", Ruleset: claimRulesetVersion, Query: q, Claims: []markerClaim{}, Studies: []claimStudy{}}
	ids := map[string]bool{}
	for _, pmid := range q.PMIDs {
		paper, claims := c.paperClaims(ctx, pmid, q)
		b.Studies = append(b.Studies, paper)
		for _, claim := range claims {
			if ids[claim.ID] || !q.matches(claim) {
				continue
			}
			ids[claim.ID] = true
			if b.Total >= q.Offset && len(b.Claims) < q.Limit {
				b.Claims = append(b.Claims, claim)
			}
			b.Total++
		}
	}
	if next := q.Offset + len(b.Claims); next < b.Total {
		b.NextOffset = &next
	}
	return b
}

func (q claimQuery) matches(c markerClaim) bool {
	if q.Cluster != "" && q.Cluster != c.CellType ||
		q.Gene != "" && q.Gene != c.Gene && q.Gene != c.GeneID ||
		q.Kind != "" && q.Kind != c.Kind {
		return false
	}
	if q.Tissue == "" {
		return true
	}
	for field, value := range c.Context {
		if contextFieldName(field) == "tissue" {
			for _, tissue := range splitMixture(value) {
				if literatureCompare("tissue", q.Tissue, tissue) == "match" {
					return true
				}
			}
		}
	}
	return false
}

func (c geoClient) paperClaims(ctx context.Context, pmid string, q claimQuery) (claimStudy, []markerClaim) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	study := claimStudy{PMID: pmid, Coverage: "unavailable", Sources: []markerSource{}}
	if q.Kind == claimCuratorSupport && q.ReviewText == "" {
		claims := c.atlasClaims(ctx, &study, q)
		if len(claims) > 0 {
			study.Coverage = "partial"
		}
		return study, claims
	}
	bindings := reviewedSheets(pmid)
	var observed []claimObservedTable
	p, err := c.buildMarkerPacket(ctx, pmid, q.Cluster, "", nil, 0, false, func(source string, table markerTable) {
		if slices.ContainsFunc(bindings, func(b claimSheetBinding) bool {
			return b.Table == table.name && (q.Cluster == "" || q.Cluster == b.CellType)
		}) {
			observed = append(observed, claimObservedTable{source, table})
		}
	})
	if err != nil {
		study.Warnings = append(study.Warnings, err.Error())
		claims := c.atlasClaims(ctx, &study, q)
		if len(claims) > 0 {
			study.Coverage = "partial"
		}
		return study, claims
	}
	study.PMCID, study.Title, study.Sources = p.PMCID, p.Title, p.Sources
	study.Review = claimReviewPassages(p, q)
	claims := typedTableClaims(p)
	supplements, warnings := reviewedSheetClaims(p, observed, bindings, q.Cluster)
	claims = append(claims, supplements...)
	study.Warnings = append(study.Warnings, warnings...)
	prose, warning := reviewedPassageClaims(p)
	claims = append(claims, prose...)
	if warning != "" {
		study.Warnings = append(study.Warnings, warning)
	}
	claims = append(claims, c.atlasClaims(ctx, &study, q)...)
	if len(claims) > 0 || p.Coverage != "unavailable" {
		study.Coverage = "partial"
	}
	unresolved := len(p.Review)
	mapped := make(map[[2]string]bool)
	for _, row := range supplements {
		mapped[[2]string{row.Evidence.SourceID, row.Evidence.Table}] = true
	}
	for _, table := range p.Review {
		if mapped[[2]string{table.Source, table.Table}] {
			unresolved--
		}
	}
	if unresolved > 0 {
		study.Warnings = append(study.Warnings, fmt.Sprintf("%d table(s) outside the requested claim scope or requiring review; use pubmed markers to inspect them", unresolved))
	}
	return study, claims
}

func claimReviewPassages(p *markerPacket, q claimQuery) []claimEvidence {
	var terms []string
	for _, term := range []string{q.Cluster, q.Gene, q.ReviewText} {
		if term != "" {
			terms = append(terms, strings.ToLower(strings.Join(strings.Fields(term), " ")))
		}
	}
	if len(terms) == 0 {
		return nil
	}
	var review []claimEvidence
	for _, passage := range p.Passages {
		src, ok := claimSource(p.Sources, passage.Source)
		if !ok {
			continue
		}
		text := strings.ToLower(strings.Join(strings.Fields(passage.Text), " "))
		if slices.ContainsFunc(terms, func(term string) bool { return !containsClaimTerm(text, term) }) {
			continue
		}
		review = append(review, claimEvidence{
			SourceID: src.ID, URL: src.URL, SHA256: src.SHA256,
			Section: passage.Section, Anchor: passage.Anchor, Paragraph: passage.Paragraph, Quote: passage.Text,
		})
		if len(review) == 5 {
			break
		}
	}
	return review
}

func containsClaimTerm(text, term string) bool {
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_' || r == '-' }
	for start := 0; start < len(text); {
		i := strings.Index(text[start:], term)
		if i < 0 {
			return false
		}
		i += start
		end := i + len(term)
		left, _ := utf8.DecodeLastRuneInString(text[:i])
		right, _ := utf8.DecodeRuneInString(text[end:])
		if !word(left) && !word(right) {
			return true
		}
		start = end
	}
	return false
}

func typedTableClaims(p *markerPacket) []markerClaim {
	var claims []markerClaim
	for _, c := range p.Clusters {
		src, ok := claimSource(p.Sources, c.Source)
		if !ok {
			continue
		}
		context := reviewedTableContext(p.PMID, src, c)
		for _, set := range []struct {
			kind string
			rows []markerEvidence
		}{
			{claimIdentification, c.Identification}, {claimEnriched, c.Enriched},
			{claimStatistical, c.Statistical}, {claimComputed, c.Computed},
		} {
			for _, row := range set.rows {
				for _, gene := range claimGenes(row.Value, set.kind != claimStatistical) {
					claims = append(claims, finalizeClaim(markerClaim{
						PMID: p.PMID, CellType: c.CellType, Gene: gene, Kind: set.kind,
						Context: context, Values: row.Values, Partial: row.Partial,
						Evidence: claimEvidence{
							SourceID: src.ID, URL: src.URL, SHA256: src.SHA256, Section: c.Section,
							Anchor: c.Anchor, Table: c.Table, Row: row.Row, Column: row.Column, Field: row.Header, Quote: row.Value,
						},
					}))
				}
			}
		}
	}
	return claims
}

func claimSource(sources []markerSource, id string) (markerSource, bool) {
	for _, s := range sources {
		if s.ID == id && s.Status == "read" && s.URL != "" && s.SHA256 != "" {
			return s, true
		}
	}
	return markerSource{}, false
}

var claimSymbol = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_.:()\-]*$`)

func claimGenes(value string, list bool) []string {
	tokens := []string{value}
	if list {
		tokens = strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ';' })
	}
	var genes []string
	for _, v := range tokens {
		v = strings.TrimSpace(v)
		if list && (strings.EqualFold(v, "and so forth") || strings.EqualFold(v, "and others") || strings.EqualFold(v, "etc.")) {
			continue
		}
		if !claimSymbol.MatchString(v) || literatureUnknown(v) {
			return nil // A prose field is not a list of independently verified symbols.
		}
		if !slices.Contains(genes, v) {
			genes = append(genes, v)
		}
	}
	return genes
}

func finalizeClaim(c markerClaim) markerClaim {
	// Source IDs are scoped to a response and may shift when another endpoint
	// is unavailable. The content-addressed ID uses the persistent locator.
	e := c.Evidence
	c.Evidence.SourceID = ""
	data, _ := json.Marshal(c)
	c.ID = fmt.Sprintf("sha256:%x", sha256.Sum256(data))
	c.Evidence = e
	return c
}
