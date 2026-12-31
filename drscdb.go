package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

type drGene struct {
	Query  string `json:"query"`
	Entrez string `json:"entrez_id"`
	Symbol string `json:"ncbi_symbol,omitempty"`

	// The rows below keep the FBgn that DRscDB uses, which can be an old one.
	FlyBase      *flyGene `json:"flybase,omitempty"`
	FlyBaseError string   `json:"flybase_error,omitempty"`
}

type ncbiGene struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Aliases     string `json:"otheraliases"`
	Status      any    `json:"status"`
	Current     any    `json:"currentid"`
	Error       string `json:"error"`
	Organism    struct {
		Name  string `json:"scientificname"`
		TaxID int    `json:"taxid"`
	} `json:"organism"`
}

// NCBI keeps dead records searchable under the same symbol. Status is empty or
// 0 for a live gene, 1 for replaced, and 2 for discontinued.
func (g ncbiGene) retired() bool { return !ncbiUnset(g.Status) || !ncbiUnset(g.Current) }

func ncbiUnset(v any) bool { return v == nil || slices.Contains([]string{"", "0"}, fmt.Sprint(v)) }

func (c geoClient) ncbiGenes(ctx context.Context, ids []string) (map[string]ncbiGene, error) {
	genes := map[string]ncbiGene{}
	for chunk := range slices.Chunk(ids, 200) {
		var summary struct {
			Result map[string]json.RawMessage `json:"result"`
		}
		if err := c.entrez(ctx, "esummary.fcgi", url.Values{"db": {"gene"}, "id": {strings.Join(chunk, ",")}}, &summary); err != nil {
			return nil, fmt.Errorf("NCBI Gene lookup: %w", err)
		}
		for _, id := range chunk {
			var g ncbiGene
			if raw := summary.Result[id]; raw == nil {
				continue
			} else if err := json.Unmarshal(raw, &g); err != nil {
				return nil, fmt.Errorf("invalid NCBI Gene record %s: %w", id, err)
			}
			if g.Error == "" {
				genes[id] = g
			}
		}
	}
	return genes, nil
}

type drCounts struct {
	Datasets   int `json:"datasets"`
	Expression int `json:"expression_rows"`
	Markers    int `json:"marker_rows"`
}

type drGeneResult struct {
	Gene             drGene          `json:"gene"`
	Tissue           string          `json:"tissue_filter,omitempty"`
	Dataset          string          `json:"dataset_filter,omitempty"`
	Sources          []string        `json:"source_urls"`
	Total            drCounts        `json:"total"`
	Returned         drCounts        `json:"returned"`
	AvailableTissues []string        `json:"available_tissues,omitempty"`
	Datasets         []drGeneDataset `json:"datasets"`
}

type drGeneDataset struct {
	ID         string         `json:"dataset_id"`
	Study      string         `json:"study,omitempty"`
	PMID       string         `json:"pmid,omitempty"`
	Reference  string         `json:"reference,omitempty"`
	Species    string         `json:"species,omitempty"`
	Tissue     string         `json:"tissue"`
	Ontology   string         `json:"ontology,omitempty"`
	Stage      string         `json:"stage,omitempty"`
	Subset     string         `json:"subset,omitempty"`
	Expression []drExpression `json:"expression"`
	Markers    []drMarker     `json:"marker_statistics"`
}

// Numbers stay as DRscDB prints them. Scales differ between datasets.
type drExpression struct {
	Cluster     string `json:"cluster_name"`
	NameCut     bool   `json:"cluster_name_may_be_cut,omitempty"`
	Description string `json:"cluster_description,omitempty"`
	Condition   string `json:"condition,omitempty"`
	Gene        string `json:"gene"`
	ID          string `json:"gene_id,omitempty"`
	AvgExp      string `json:"avg_exp"`
	PctExp      string `json:"pct_exp"`
}

type drMarker struct {
	ClusterID string `json:"cluster_id"`
	Cluster   string `json:"cluster_name"`
	NameCut   bool   `json:"cluster_name_may_be_cut,omitempty"`
	Sample    string `json:"sample_id,omitempty"`
	Condition string `json:"condition,omitempty"`
	ID        string `json:"gene_id,omitempty"`
	AvgLogFC  string `json:"avg_log_fc,omitempty"`
	Direction string `json:"direction,omitempty"`
	PValue    string `json:"p_value,omitempty"`
	Padj      string `json:"padj,omitempty"`
}

type drStudy struct {
	PMID     string            `json:"pmid,omitempty"`
	Title    string            `json:"title"`
	Species  string            `json:"species"`
	Tissue   string            `json:"tissue"`
	Ontology string            `json:"ontology,omitempty"`
	Stage    string            `json:"stage,omitempty"`
	Datasets []drStudyDataset  `json:"datasets"`
	Details  map[string]string `json:"details"`
}

type drStudyDataset struct {
	ID        string `json:"dataset_id"`
	Subset    string `json:"subset,omitempty"`
	Tissue    string `json:"tissue,omitempty"`
	Treatment string `json:"treatment,omitempty"`
}

type drEnrichResult struct {
	Source         string         `json:"source_url"`
	Results        string         `json:"results_url,omitempty"`
	Species        string         `json:"species"`
	IDType         string         `json:"id_type"`
	Top            string         `json:"markers_per_set"`
	Sets           []string       `json:"gene_sets_searched"`
	Input          []string       `json:"input_genes"`
	WithoutOverlap []string       `json:"without_overlap,omitempty"`
	CaseChanged    []string       `json:"case_changed,omitempty"`
	Total          int            `json:"total"`
	Enrichment     []drEnrichment `json:"enrichment"`
}

type drEnrichment struct {
	Set        string   `json:"gene_set"`
	Cluster    string   `json:"cluster_name"`
	NameCut    bool     `json:"cluster_name_may_be_cut,omitempty"`
	SourceName string   `json:"drscdb_cluster_name,omitempty"`
	Overlap    string   `json:"overlap"`
	InputSize  string   `json:"input_size"`
	SetSize    string   `json:"set_size"`
	Background string   `json:"background_size"`
	Genes      []string `json:"genes"`
	GeneIDs    []string `json:"gene_ids"`
	Fold       string   `json:"fold_enrichment"`
	Log2Fold   string   `json:"log2_fold"`
	PValue     string   `json:"p_value"`
	Bonferroni string   `json:"bonferroni"`
	BH         string   `json:"fdr_bh"`
	BY         string   `json:"fdr_by"`
}

type drSpecies struct{ taxid, code string }

var drSpeciesCodes = map[string]drSpecies{
	"drosophila": {"7227", "dm"}, "human": {"9606", "hs"}, "mouse": {"10090", "mm"},
	"zebrafish": {"7955", "dr"}, "mosquito": {"7165", "ag"},
}

func runDRscDB(ctx context.Context, action string, args []string, out io.Writer, client geoClient, fail func(int, error) int) int {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	flags := flag.NewFlagSet("drscdb "+action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	species := flags.String("species", "", "fly, human, mouse, zebrafish, or mosquito")
	tissue := flags.String("tissue", "", "tissue name")
	usage := func(err error) int {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, geoUsage)
			return 0
		}
		return fail(2, err)
	}
	parse := func(args []string) error {
		if err := flags.Parse(args); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return fmt.Errorf("unexpected argument %q", flags.Arg(0))
		}
		var blank error
		flags.Visit(func(f *flag.Flag) {
			if strings.TrimSpace(f.Value.String()) == "" && f.Name != "gene" && f.Name != "set" {
				blank = fmt.Errorf("--%s must not be empty", f.Name)
			}
		})
		if _, ok := drSpeciesCodes[flyCanonSpecies(*species)]; blank == nil && *species != "" && !ok {
			return fmt.Errorf("DRscDB has no species %q; expected Drosophila, human, mouse, zebrafish, or mosquito", *species)
		}
		return blank
	}

	var result any
	var err error
	switch action {
	case "gene":
		dataset := flags.String("dataset", "", "DRscDB dataset ID")
		if len(args) == 0 || strings.TrimSpace(args[0]) == "" || strings.HasPrefix(args[0], "-") {
			return fail(2, errors.New("expected drscdb gene GENE [--species NAME] [--tissue NAME] [--dataset ID]"))
		}
		if err := parse(args[1:]); err != nil {
			return usage(err)
		}
		if *dataset != "" && !flyDatasetID.MatchString(*dataset) {
			return fail(2, fmt.Errorf("invalid DRscDB dataset ID %q", *dataset))
		}
		gene := strings.TrimSpace(args[0])
		if *species == "" && !flyDatasetID.MatchString(gene) && !drGeneID.MatchString(gene) {
			return fail(2, errors.New("a gene symbol needs --species; Entrez, FBgn, and Ensembl gene IDs do not"))
		}
		result, err = client.drscdbGene(ctx, gene, *species, *tissue, *dataset)
	case "datasets":
		pmid := flags.String("pmid", "", "PubMed ID")
		if err := parse(args); err != nil {
			return usage(err)
		}
		var studies []drStudy
		if studies, err = drStudies(ctx, client.http); err == nil {
			studies = filterDRStudies(studies, *species, *tissue, *pmid)
			result = map[string]any{"source_url": flyHost + flyPath + "summary", "total": len(studies), "studies": studies}
		}
	case "enrich":
		var genes, sets []string
		flags.Func("gene", "gene (repeatable)", func(v string) error { genes = append(genes, v); return nil })
		flags.Func("set", "exact gene set name (repeatable)", func(v string) error { sets = append(sets, v); return nil })
		path := flags.String("genes-file", "", "file of genes separated by commas or lines")
		idType := flags.String("id-type", "symbol", "symbol, gene-id, or entrez")
		top := flags.String("top", "100", "markers per gene set")
		if err := parse(args); err != nil {
			return usage(err)
		}
		if *path != "" {
			data, err := os.ReadFile(*path)
			if err != nil {
				return fail(2, err)
			}
			genes = append(genes, string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
		}
		genes = drGeneList(genes)
		column := map[string]string{"symbol": "gene_name", "gene-id": "gene_1", "entrez": "gene_id"}[*idType]
		if *species == "" || len(genes) == 0 || column == "" || !slices.Contains([]string{"10", "50", "100", "200"}, *top) || (*tissue != "" && len(sets) > 0) {
			return fail(2, errors.New("expected drscdb enrich --species NAME (--gene NAME ... | --genes-file PATH) [--id-type symbol|gene-id|entrez] [--tissue NAME | --set NAME ...] [--top 10|50|100|200]"))
		}
		request := drEnrichResult{Species: flyCanonSpecies(*species), IDType: *idType, Top: *top, Sets: sets, Input: genes}
		result, err = drEnrich(ctx, client.http, request, column, *tissue)
	}
	if err != nil {
		return fail(1, err)
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return fail(1, err)
	}
	return 0
}

var drGeneID = regexp.MustCompile(`^(?:FBgn[0-9]+|ENS[A-Z]*G[0-9]+)$`)

// DRscDB's own lookup maps Dl (Delta) to dl (dorsal), so resolve through NCBI
// Gene and refuse to guess when a name belongs to more than one gene.
func (c geoClient) drscdbResolve(ctx context.Context, gene, species string) (drGene, error) {
	if flyDatasetID.MatchString(gene) {
		return drGene{Query: gene, Entrez: gene}, nil
	}
	// NCBI finds only the current FBgn, but DRscDB prints old ones.
	if strings.HasPrefix(gene, "FBgn") && c.flybase != "" {
		if found, err := c.flybaseGenes(ctx, []string{gene}, false); err == nil {
			g := found.Genes[0]
			if g.Entrez == "" {
				return drGene{}, fmt.Errorf("FlyBase links no single gene with an Entrez ID to %s (%s)", gene, cmp.Or(g.Note, g.Status))
			}
			return drGene{Query: gene, Entrez: g.Entrez, FlyBase: &g}, nil
		}
	}
	quoted := `"` + strings.ReplaceAll(gene, `"`, "") + `"`
	term := quoted + "[Gene Name]"
	if drGeneID.MatchString(gene) {
		term = quoted + "[All Fields]"
	}
	if species != "" {
		term += " AND " + drSpeciesCodes[flyCanonSpecies(species)].taxid + "[Taxonomy ID]"
	}
	var search struct {
		Result *struct {
			IDs []string `json:"idlist"`
		} `json:"esearchresult"`
	}
	if err := c.entrez(ctx, "esearch.fcgi", url.Values{"db": {"gene"}, "term": {term}, "retmax": {"100"}}, &search); err != nil {
		return drGene{}, fmt.Errorf("NCBI Gene lookup for %s: %w", gene, err)
	}
	if search.Result == nil {
		return drGene{}, fmt.Errorf("NCBI Gene returned no search result for %s", gene)
	}
	var found, symbols, aliases []drGene
	var labels, retired []string
	if len(search.Result.IDs) > 0 {
		records, err := c.ncbiGenes(ctx, search.Result.IDs)
		if err != nil {
			return drGene{}, fmt.Errorf("%s: %w", gene, err)
		}
		for _, id := range search.Result.IDs {
			row, ok := records[id]
			if !ok {
				return drGene{}, fmt.Errorf("NCBI Gene returned no record for %s", id)
			}
			label := id + " (" + strings.TrimSuffix(row.Name+", "+row.Description, ", ") + ")"
			if row.retired() {
				if !ncbiUnset(row.Current) {
					label += " replaced by " + fmt.Sprint(row.Current)
				}
				retired = append(retired, label)
				continue
			}
			g := drGene{Query: gene, Entrez: id, Symbol: row.Name}
			found = append(found, g)
			labels = append(labels, label)
			if row.Name == gene {
				symbols = append(symbols, g)
			}
			if slices.Contains(strings.Split(row.Aliases, ", "), gene) {
				aliases = append(aliases, g)
			}
		}
	}
	// NCBI ignores case, but fly symbols do not: Dl is Delta and dl is dorsal.
	// Accept the one gene that has this exact symbol, then this exact synonym.
	switch {
	case len(symbols) == 1:
		return symbols[0], nil
	case len(symbols) == 0 && len(aliases) == 1:
		return aliases[0], nil
	case len(found) == 1:
		return found[0], nil
	case len(found) == 0 && len(retired) > 0:
		return drGene{}, fmt.Errorf("NCBI Gene has only retired records for %q: %s", gene, strings.Join(retired, ", "))
	case len(found) == 0:
		return drGene{}, fmt.Errorf("NCBI Gene has no match for %q; check the symbol or pass an Entrez ID", gene)
	}
	return drGene{}, fmt.Errorf("%q names more than one gene; rerun with the Entrez ID you mean: %s", gene, strings.Join(labels, ", "))
}

func (c geoClient) drscdbGene(ctx context.Context, query, species, tissue, dataset string) (*drGeneResult, error) {
	gene, err := c.drscdbResolve(ctx, query, species)
	if err != nil {
		return nil, err
	}
	// Always read tissue=All. DRscDB's own filter treats Intestine and midgut as
	// different tissues, and it ignores dataset_ids.
	root := flyHost + flyPath
	pages := []string{
		root + "show_genedata/ssgid=" + gene.Entrez + "/tissue=All",
		root + "show_gene_graph_bar/ssgid=" + gene.Entrez + "/dataset_ids=all/tissue=All",
		root + "show_markerset/ssgid=" + gene.Entrez + "/dataset_ids=all/tissue=All",
	}
	summary, err := fetchFlyTable(ctx, c.http, pages[0], "gene_data_results_summary", nil)
	if errors.Is(err, errNoFlyTable) {
		return nil, fmt.Errorf("DRscDB has no data table for Entrez gene %s (%s)", gene.Entrez, pages[0])
	}
	if err != nil {
		return nil, fmt.Errorf("DRscDB gene %s: %w", gene.Entrez, err)
	}
	result := &drGeneResult{Gene: gene, Tissue: tissue, Dataset: dataset, Sources: pages, Datasets: []drGeneDataset{}}
	byID := map[string]*drGeneDataset{}
	expectExpression, expectMarkers := map[string]bool{}, map[string]bool{}
	for _, row := range summary {
		id := row["dataset id"]
		if row["entrez gene id"] != gene.Entrez || !flyDatasetID.MatchString(id) || byID[id] != nil {
			return nil, fmt.Errorf("unexpected DRscDB gene record in %s", pages[0])
		}
		byID[id] = &drGeneDataset{
			ID: id, PMID: flyPMID(row["pubmed id"]), Tissue: row["tissue type"], Subset: row["dataset_name"],
			Expression: []drExpression{}, Markers: []drMarker{},
		}
		if byID[id].PMID == "" {
			byID[id].Reference = row["pubmed id"]
		}
		if v := row["clusters expressing"]; v != "" && v != "-" {
			expectExpression[id] = true
		}
		if v := row["clusters of marker"]; v != "" && v != "-" {
			expectMarkers[id] = true
		}
	}
	read := func(address string, expected map[string]bool, idColumn string, add func(*drGeneDataset, map[string]string) error) (int, error) {
		rows, err := fetchFlyTable(ctx, c.http, address, "gene_data_results", nil)
		if errors.Is(err, errNoFlyTable) && len(expected) == 0 {
			return 0, nil
		}
		if err != nil {
			return 0, fmt.Errorf("DRscDB gene %s (%s): %w", gene.Entrez, address, err)
		}
		seen := map[string]bool{}
		for i, row := range rows {
			d := byID[row[idColumn]]
			if d == nil || flyPMID(row["pubmed_id"]) != d.PMID {
				return 0, fmt.Errorf("row %d of %s does not match the DRscDB gene summary", i+1, address)
			}
			if err := add(d, row); err != nil {
				return 0, fmt.Errorf("row %d of %s: %w", i+1, address, err)
			}
			seen[d.ID] = true
		}
		// The summary names every dataset with rows, so a gap means a partial page.
		for id := range expected {
			if !seen[id] {
				return 0, fmt.Errorf("%s is missing rows for dataset %s", address, id)
			}
		}
		return len(rows), nil
	}
	result.Total.Datasets = len(summary)
	result.Total.Expression, err = read(pages[1], expectExpression, "dataset id", func(d *drGeneDataset, row map[string]string) error {
		e := drExpression{
			Cluster: row["cluster name"], Description: row["cluster description"], Condition: row["condition"],
			Gene: row["gene symbol"], ID: row["species specific geneid"], AvgExp: row["avg exp"], PctExp: row["% exp"],
		}
		e.NameCut = flyNameCut(e.Cluster)
		if e.Condition == d.Subset {
			e.Condition = ""
		}
		// Some datasets have unnamed clusters (92, for one). Keep those rows, but
		// stop if the page no longer has the columns.
		for _, name := range []string{"cluster name", "avg exp", "% exp"} {
			if _, ok := row[name]; !ok {
				return fmt.Errorf("no %q column", name)
			}
		}
		d.Expression = append(d.Expression, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	result.Total.Markers, err = read(pages[2], expectMarkers, "dataset_id", func(d *drGeneDataset, row map[string]string) error {
		m := drMarker{
			ClusterID: row["cluster_id"], Cluster: row["cluster_name"], Sample: row["sample_id"], Condition: row["treatment_condition"],
			ID: row["species_specific_geneid"], AvgLogFC: row["avg_log_fc"], PValue: row["p_value"], Padj: row["padj"],
		}
		if m.ClusterID == "" && m.Cluster == "" {
			return errors.New("missing cluster")
		}
		m.NameCut = flyNameCut(m.Cluster)
		if m.Condition == d.Subset {
			m.Condition = ""
		}
		if fc := drNumber(m.AvgLogFC); fc > 0 {
			m.Direction = "up"
		} else if fc < 0 {
			m.Direction = "down"
		}
		d.Markers = append(d.Markers, m)
		return nil
	})
	if err != nil {
		return nil, err
	}

	studies, err := drStudies(ctx, c.http)
	if err != nil {
		return nil, err
	}
	for _, study := range studies {
		for _, ref := range study.Datasets {
			if d := byID[ref.ID]; d != nil {
				d.Study, d.Species, d.Stage = study.Title, study.Species, study.Stage
				d.Ontology = study.ontologyFor(d.Tissue)
			}
		}
	}
	fly := slices.ContainsFunc(slices.Collect(maps.Values(byID)), func(d *drGeneDataset) bool { return flySpeciesMatch("Drosophila", d.Species) })
	if fly && c.flybase != "" && gene.FlyBase == nil {
		// DRscDB's answer stands without FlyBase, so report a failure beside it.
		if found, err := c.flybaseGenes(ctx, []string{gene.Entrez}, false); err != nil {
			result.Gene.FlyBaseError = err.Error()
		} else {
			result.Gene.FlyBase = &found.Genes[0]
		}
	}
	for _, d := range byID {
		if dataset != "" && d.ID != dataset || tissue != "" && !flyTissueMatch(tissue, d.Tissue, d.Ontology) {
			continue
		}
		// DRscDB returns rows in a different order on each request.
		slices.SortStableFunc(d.Expression, func(a, b drExpression) int {
			return cmp.Or(cmp.Compare(drNumber(b.PctExp), drNumber(a.PctExp)), cmp.Compare(a.Cluster, b.Cluster), cmp.Compare(a.Gene, b.Gene), cmp.Compare(a.AvgExp, b.AvgExp))
		})
		slices.SortStableFunc(d.Markers, func(a, b drMarker) int {
			return cmp.Or(cmp.Compare(drNumber(b.AvgLogFC), drNumber(a.AvgLogFC)), cmp.Compare(a.Cluster, b.Cluster), cmp.Compare(a.ClusterID, b.ClusterID), cmp.Compare(a.Sample, b.Sample))
		})
		result.Datasets = append(result.Datasets, *d)
		result.Returned.Datasets++
		result.Returned.Expression += len(d.Expression)
		result.Returned.Markers += len(d.Markers)
	}
	slices.SortFunc(result.Datasets, func(a, b drGeneDataset) int { return cmp.Compare(drNumber(a.ID), drNumber(b.ID)) })
	if len(result.Datasets) == 0 {
		for _, d := range byID {
			result.AvailableTissues = append(result.AvailableTissues, d.Tissue)
		}
		slices.Sort(result.AvailableTissues)
		result.AvailableTissues = slices.Compact(result.AvailableTissues)
	}
	return result, nil
}

// Used for order and sign only. The source text is what gets reported.
func drNumber(value string) float64 {
	n, _ := strconv.ParseFloat(value, 64)
	return n
}

func drStudies(ctx context.Context, client *http.Client) ([]drStudy, error) {
	address := flyHost + flyPath + "summary"
	rows, err := fetchFlyTable(ctx, client, address, "project_results", nil)
	if err != nil {
		return nil, fmt.Errorf("DRscDB datasets (%s): %w", address, err)
	}
	// The summary lists subset names in an order that does not follow its dataset
	// IDs, so take each dataset's subset and tissue from the marker catalog.
	catalog, err := fetchFlyCatalog(ctx, client)
	if err != nil {
		return nil, err
	}
	known := map[string]flyCatalogRow{}
	for _, row := range catalog {
		known[row.ID] = row
	}
	var studies []drStudy
	for _, row := range rows {
		study := drStudy{
			PMID: flyPMID(row["pubmed id"]), Title: row["paper title"], Species: row["species"], Tissue: row["tissue type"],
			Ontology: row["ontology"], Stage: row["stage"], Details: map[string]string{},
		}
		for id := range strings.SplitSeq(row["dataset ids"], ",") {
			id = strings.TrimSpace(id)
			if !flyDatasetID.MatchString(id) {
				return nil, fmt.Errorf("unexpected DRscDB dataset record in %s", address)
			}
			d := known[id]
			study.Datasets = append(study.Datasets, drStudyDataset{ID: id, Subset: d.Subset, Tissue: d.Tissue, Treatment: d.Treatment})
		}
		for name, value := range row {
			switch name {
			case "", "href", "pubmed id", "paper title", "species", "tissue type", "ontology", "stage", "dataset ids":
			default:
				if value != "" {
					study.Details[strings.NewReplacer(" ", "_", "/", "_").Replace(name)] = value
				}
			}
		}
		studies = append(studies, study)
	}
	return studies, nil
}

// A study's ontology term describes its main tissue. Atlas studies also hold
// datasets from other tissues, which the term does not cover.
func (s drStudy) ontologyFor(tissue string) string {
	if flyCanonTissue(tissue) == flyCanonTissue(s.Tissue) {
		return s.Ontology
	}
	return ""
}

func filterDRStudies(studies []drStudy, species, tissue, pmid string) []drStudy {
	matched := []drStudy{}
	for _, study := range studies {
		if species != "" && !flySpeciesMatch(species, study.Species) || pmid != "" && pmid != study.PMID {
			continue
		}
		if tissue != "" {
			study.Datasets = slices.DeleteFunc(study.Datasets, func(d drStudyDataset) bool {
				name := cmp.Or(d.Tissue, study.Tissue)
				return !flyTissueMatch(tissue, name, study.ontologyFor(name))
			})
		}
		if len(study.Datasets) > 0 {
			matched = append(matched, study)
		}
	}
	return matched
}

func drGeneList(values []string) []string {
	var genes []string
	for _, value := range values {
		for gene := range strings.FieldsFuncSeq(value, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' || r == '\t' }) {
			if gene = strings.TrimSpace(gene); gene != "" && !slices.Contains(genes, gene) {
				genes = append(genes, gene)
			}
		}
	}
	return genes
}

var drJobs = regexp.MustCompile(`var dirs = (\{.*?\});`)
var drJobName = regexp.MustCompile(`^enrichment_[0-9A-Za-z_]+$`)

func drEnrich(ctx context.Context, client *http.Client, result drEnrichResult, column, tissue string) (*drEnrichResult, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	// The form token is tied to a session cookie, so keep cookies for this query.
	session := *client
	session.Jar = jar
	result.Source = flyHost + flyPath + "enrichment"
	page, err := fetchFlyDoc(ctx, &session, result.Source)
	if err != nil {
		return nil, fmt.Errorf("DRscDB enrichment form: %w", err)
	}
	form := url.Values{
		"form[gene_column]": {column}, "form[genelist]": {strings.Join(result.Input, "\n")},
		"form[top]": {result.Top}, "form[background_list]": {""}, "form[submit]": {""},
	}
	fields := map[string]string{}
	var available []string
	for n := range page.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		name, value := flyAttr(n, "name"), flyAttr(n, "value")
		if name == "form[_token]" {
			form.Set(name, value)
		}
		// Enrichment uses its own code for mosquito, so read the code by label.
		if n.Data == "option" && flyAttr(n.Parent, "name") == "form[target_gene_species]" {
			if flyCanonSpecies(flyText(n)) == result.Species {
				form.Set("form[target_gene_species]", value)
			}
		}
		if strings.HasPrefix(name, "form[dataset") && strings.Contains(value, "_"+drSpeciesCodes[result.Species].code+"_") {
			available = append(available, value)
			fields[value] = name
		}
	}
	if form.Get("form[_token]") == "" || form.Get("form[target_gene_species]") == "" || len(available) == 0 {
		return nil, errors.New("DRscDB enrichment form has changed or is unavailable")
	}
	selected := result.Sets
	if len(selected) == 0 {
		for _, set := range available {
			name, _, _ := strings.Cut(set, "_"+drSpeciesCodes[result.Species].code+"_")
			if tissue == "" || flyTissueMatch(tissue, name, "") {
				selected = append(selected, set)
			}
		}
	}
	for _, set := range selected {
		if fields[set] == "" {
			return nil, fmt.Errorf("DRscDB has no %s gene set %q; available: %s", result.Species, set, strings.Join(available, ", "))
		}
		form.Add(fields[set], set)
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("DRscDB has no %s gene set for tissue %q; available: %s", result.Species, tissue, strings.Join(available, ", "))
	}
	result.Sets = selected
	result.Enrichment = []drEnrichment{}

	body, err := drRead(ctx, &session, http.MethodPost, result.Source, form)
	if err != nil {
		return nil, fmt.Errorf("DRscDB enrichment: %w", err)
	}
	match := drJobs.FindSubmatch(body)
	if match == nil {
		message := drMessage(body)
		if strings.Contains(message, "No results found") {
			result.markInput()
			return &result, nil
		}
		return nil, fmt.Errorf("DRscDB enrichment failed: %s", cmp.Or(message, "no job was started"))
	}
	var jobs map[string]struct {
		Name string `json:"dirname"`
		Rows int    `json:"result_rows"`
	}
	if err := json.Unmarshal(match[1], &jobs); err != nil {
		return nil, fmt.Errorf("invalid DRscDB enrichment job: %w", err)
	}
	job, ok := jobs["single_group"]
	if !ok || !drJobName.MatchString(job.Name) {
		return nil, errors.New("unexpected DRscDB enrichment job")
	}
	result.Results = flyHost + flyPath + "show_results_from_file/" + job.Name
	// This request runs the statistics and answers when they finish.
	for attempt := 0; ; attempt++ {
		body, err := drRead(ctx, &session, http.MethodGet, flyHost+flyPath+"ajax_calculate_stats/"+job.Name, nil)
		if err != nil {
			return nil, fmt.Errorf("DRscDB enrichment statistics: %w", err)
		}
		var status struct {
			Ready bool `json:"file_ready"`
		}
		if err := json.Unmarshal(body, &status); err != nil {
			return nil, fmt.Errorf("invalid DRscDB enrichment status: %w", err)
		}
		if status.Ready {
			break
		}
		if attempt == 4 {
			return nil, fmt.Errorf("DRscDB did not finish the enrichment statistics; check %s", result.Results)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	// The results page loads data.stats.tsv, which leaves out weaker sets. This
	// file has every set counted in result_rows.
	body, err = drRead(ctx, &session, http.MethodGet, flyHost+"/tools/single_cell/output/"+job.Name+"/data.stats_processed.tsv", nil)
	if err != nil {
		return nil, fmt.Errorf("DRscDB enrichment results: %w", err)
	}
	if result.Enrichment, err = parseDREnrichment(body); err != nil {
		return nil, err
	}
	if len(result.Enrichment) != job.Rows {
		return nil, fmt.Errorf("incomplete DRscDB enrichment results (reported %d, read %d)", job.Rows, len(result.Enrichment))
	}
	result.Total = len(result.Enrichment)
	result.markInput()
	return &result, nil
}

// DRscDB's enrichment copy of the abdomen study cut two letters off three names
// and swapped two: "nocytes" (Oenocytes) holds the genes that the study's own
// table, dataset 140, lists under Muscle, and "scle" holds the Oenocyte genes.
// These keys stop matching if DRscDB repairs the names.
var drEnrichmentNames = map[string]map[string]string{
	"Abdomen_dm_33107824_Ghosh": {"nocytes": "Muscle", "scle": "Oenocyte", "uster 10": "Cluster 10"},
}

func parseDREnrichment(data []byte) ([]drEnrichment, error) {
	// R escapes quotes with a backslash; CSV doubles them.
	reader := csv.NewReader(bytes.NewReader(bytes.ReplaceAll(data, []byte(`\"`), []byte(`""`))))
	reader.Comma = '\t'
	records, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("invalid DRscDB enrichment table: %w", err)
	}
	if len(records) == 0 {
		return nil, errors.New("empty DRscDB enrichment table")
	}
	column := map[string]int{}
	for i, name := range records[0] {
		column[name] = i
	}
	for _, name := range []string{
		"gene_set", "gene_set_name", "count", "input_list_count", "genes_in_gene_set", "background_count", "gene_names",
		"gene_1", "fold_change", "fold_change_log_2", "p_value", "bon", "fdr", "by",
	} {
		if _, ok := column[name]; !ok {
			return nil, fmt.Errorf("DRscDB enrichment table has no %q column", name)
		}
	}
	out := make([]drEnrichment, 0, len(records)-1)
	for _, r := range records[1:] {
		get := func(name string) string { return r[column[name]] }
		row := drEnrichment{
			Set: get("gene_set"), Cluster: get("gene_set_name"), Overlap: get("count"), InputSize: get("input_list_count"),
			SetSize: get("genes_in_gene_set"), Background: get("background_count"),
			Genes: strings.Split(get("gene_names"), ","), GeneIDs: strings.Split(get("gene_1"), ","),
			Fold: get("fold_change"), Log2Fold: get("fold_change_log_2"),
			PValue: get("p_value"), Bonferroni: get("bon"), BH: get("fdr"), BY: get("by"),
		}
		if row.Set == "" || row.Cluster == "" || row.PValue == "" {
			return nil, errors.New("DRscDB enrichment row has no gene set or p-value")
		}
		row.NameCut = flyNameCut(row.Cluster)
		if name := drEnrichmentNames[row.Set][row.Cluster]; name != "" {
			row.Cluster, row.SourceName = name, row.Cluster
		}
		out = append(out, row)
	}
	return out, nil
}

// DRscDB counts unknown genes in the input size and matches without regard to
// case, although Dl and dl are different fly genes. Report both.
func (r *drEnrichResult) markInput() {
	if r.IDType == "entrez" {
		return // The table names overlapping genes by symbol and species ID only.
	}
	matched := map[string][]string{}
	for _, row := range r.Enrichment {
		names := row.Genes
		if r.IDType == "gene-id" {
			names = row.GeneIDs
		}
		for _, name := range names {
			if key := strings.ToLower(name); !slices.Contains(matched[key], name) {
				matched[key] = append(matched[key], name)
			}
		}
	}
	for _, gene := range r.Input {
		names := matched[strings.ToLower(gene)]
		if len(names) == 0 {
			r.WithoutOverlap = append(r.WithoutOverlap, gene)
		} else if !slices.Contains(names, gene) {
			r.CaseChanged = append(r.CaseChanged, gene+" matched "+strings.Join(names, ", "))
		}
	}
}

func drRead(ctx context.Context, client *http.Client, method, address string, form url.Values) ([]byte, error) {
	res, err := flyDo(ctx, client, method, address, form)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d %s", res.StatusCode, http.StatusText(res.StatusCode))
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 32<<20+1))
	if err == nil && len(data) > 32<<20 {
		err = errors.New("DRscDB reply exceeded 32 MiB")
	}
	return data, err
}

func drMessage(page []byte) string {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return ""
	}
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && flyAttr(n, "id") == "messages" {
			return strings.TrimSpace(strings.TrimPrefix(flyText(n), "x "))
		}
	}
	return ""
}
