package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const flyHost = "https://www.flyrnai.org"
const flyPath = "/tools/single_cell/web/"

type flyOptions struct {
	cellType, cluster string
	top               int
	details           bool
}

type flyResult struct {
	DatasetID  string       `json:"dataset_id"`
	Dataset    string       `json:"dataset,omitempty"`
	PMID       string       `json:"pmid,omitempty"`
	Species    string       `json:"species,omitempty"`
	Tissue     string       `json:"tissue,omitempty"`
	Ontology   string       `json:"ontology,omitempty"`
	Stage      string       `json:"stage,omitempty"`
	StageMatch string       `json:"stage_match,omitempty"`
	Sex        string       `json:"sex,omitempty"`
	Subset     string       `json:"subset,omitempty"`
	Treatment  string       `json:"treatment,omitempty"`
	Reference  bool         `json:"reference,omitempty"`
	Source     string       `json:"source_url"`
	Order      string       `json:"order"`
	Clusters   []flyCluster `json:"clusters"`
}

type flyCluster struct {
	ID       string      `json:"cluster_id"`
	Name     string      `json:"cluster_name"`
	NameCut  bool        `json:"cluster_name_may_be_cut,omitempty"`
	CellType string      `json:"cell_type,omitempty"`
	Sample   string      `json:"sample_id,omitempty"`
	Source   string      `json:"source_url"`
	Total    int         `json:"total"`
	Genes    []string    `json:"genes"`
	Markers  []flyMarker `json:"markers,omitempty"`
}

// Keep reported precision, including very small adjusted p-values. Blank
// fields are absent, not zero. Rank is the one-based source table row.
type flyMarker struct {
	Rank     int    `json:"rank"`
	Gene     string `json:"gene"`
	ID       string `json:"gene_id,omitempty"`
	Entrez   string `json:"entrez_id,omitempty"`
	AvgLogFC string `json:"avg_log_fc,omitempty"`
	Pct1     string `json:"pct_1,omitempty"`
	Pct2     string `json:"pct_2,omitempty"`
	PValue   string `json:"p_value,omitempty"`
	Padj     string `json:"padj,omitempty"`
}

func runFlyRNAi(ctx context.Context, args []string, out io.Writer, c geoClient, fail func(int, error) int) int {
	client := c.http
	if len(args) > 0 && (args[0] == "gene" || args[0] == "enrich" || args[0] == "datasets") {
		return runDRscDB(ctx, args[0], args[1:], out, c, fail)
	}
	if len(args) < 1 || args[0] != "markers" {
		return fail(2, errors.New("expected drscdb gene, enrich, datasets, or markers; run schades --help"))
	}
	flags := flag.NewFlagSet("flyrnai markers", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var opts flyOptions
	var fields sampleFields
	flags.StringVar(&opts.cellType, "cell-type", "", "exact cluster or cell type name")
	flags.StringVar(&opts.cluster, "cluster", "", "DRscDB cluster ID")
	flags.IntVar(&opts.top, "top", 10, "first N genes per cluster")
	flags.BoolVar(&opts.details, "details", false, "include marker statistics")
	all := flags.Bool("all-genes", false, "all genes per cluster")
	addSampleFlags(flags, &fields, map[string]string{})
	id := ""
	flagArgs := args[1:]
	if len(flagArgs) > 0 && flyDatasetID.MatchString(flagArgs[0]) {
		id, flagArgs = flagArgs[0], flagArgs[1:]
	}
	if err := flags.Parse(flagArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, geoUsage)
			return 0
		}
		return fail(2, err)
	}
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	opts.cellType = strings.TrimSpace(opts.cellType)
	opts.cluster = strings.TrimSpace(opts.cluster)
	if flags.NArg() != 0 || (set["cell-type"] && opts.cellType == "") || (set["cluster"] && opts.cluster == "") ||
		(set["cluster"] && set["cell-type"]) || opts.top < 1 || (*all && set["top"]) {
		return fail(2, errors.New("expected [--cell-type NAME | --cluster ID] [--top positive_integer | --all-genes] [--details]"))
	}
	if *all {
		opts.top = 0
	}
	search := fields.species != "" || fields.tissue != "" || fields.stage != "" || fields.sex != ""
	if id == "" && !search {
		return fail(2, errors.New("expected flyrnai markers DATASET_ID or --species NAME --tissue NAME; run schades --help"))
	}
	if id != "" && search {
		return fail(2, errors.New("use either DATASET_ID or --species/--tissue, not both"))
	}
	if search && (fields.species == "" || fields.tissue == "") {
		return fail(2, errors.New("marker search requires --species and --tissue"))
	}
	if search && opts.cluster != "" {
		return fail(2, errors.New("--cluster requires DATASET_ID; cluster IDs are local to one dataset"))
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var result any
	var err error
	if search {
		result, err = flySearchMarkers(ctx, client, fields, opts)
	} else {
		result, err = flyMarkers(ctx, client, id, opts)
	}
	if err != nil {
		return fail(1, err)
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return fail(1, err)
	}
	return 0
}

func flyMarkers(ctx context.Context, client *http.Client, id string, opts flyOptions) (*flyResult, error) {
	result := &flyResult{DatasetID: id, Source: flyHost + flyPath + "show_markers/" + id, Order: "source"}
	index, err := fetchFlyTable(ctx, client, result.Source, "marker_results", result)
	if err != nil {
		return nil, fmt.Errorf("FlyRNAi dataset %s: %w", id, err)
	}
	return readFlyDataset(ctx, client, *result, index, opts)
}

func readFlyDataset(ctx context.Context, client *http.Client, result flyResult, index []map[string]string, opts flyOptions) (*flyResult, error) {
	id := result.DatasetID
	var available []string
	var selected []flyCluster
	for _, row := range index {
		c := flyCluster{ID: row["cluster id"], Name: row["cluster name"], CellType: row["cell type name"], Sample: row["sample id"]}
		c.NameCut = flyNameCut(c.Name)
		if row["dataset id"] != id || c.ID == "" || (c.Name == "" && c.CellType == "") {
			return nil, fmt.Errorf("unexpected FlyRNAi cluster record in %s", result.Source)
		}
		available = append(available, c.ID+": "+c.Name)
		if opts.cluster != "" && opts.cluster != c.ID {
			continue
		}
		if opts.cellType != "" && !strings.EqualFold(opts.cellType, c.Name) && !strings.EqualFold(opts.cellType, c.CellType) {
			continue
		}
		// Follow only the listed table for this dataset/cluster on FlyRNAi.
		path := row["href"]
		if !strings.HasPrefix(path, flyPath+"show_markers_table/"+id+"/"+c.ID+"/") || strings.Contains(path, "..") {
			return nil, fmt.Errorf("missing or inconsistent FlyRNAi table link for cluster %s", c.ID)
		}
		c.Source = flyHost + path
		selected = append(selected, c)
	}
	clusters, err := readFlyClusters(ctx, client, id, opts, selected)
	if err != nil {
		return nil, err
	}
	result.Clusters = append(result.Clusters, clusters...)
	if len(result.Clusters) == 0 {
		return nil, fmt.Errorf("no matching FlyRNAi cluster in dataset %s; available: %s", id, strings.Join(available, ", "))
	}
	return &result, nil
}

func readFlyClusters(ctx context.Context, client *http.Client, id string, opts flyOptions, selected []flyCluster) ([]flyCluster, error) {
	out := make([]flyCluster, len(selected))
	errs := make([]error, len(selected))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, cluster := range selected {
		wg.Add(1)
		go func(i int, c flyCluster) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if err := c.readMarkers(ctx, client, id, opts); err != nil {
				errs[i] = fmt.Errorf("FlyRNAi cluster %s (%s): %w", c.ID, c.Source, err)
				return
			}
			out[i] = c
		}(i, cluster)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (c *flyCluster) readMarkers(ctx context.Context, client *http.Client, id string, opts flyOptions) error {
	rows, err := fetchFlyTable(ctx, client, c.Source, "marker_results", nil)
	if err != nil {
		return err
	}
	c.Total = len(rows)
	c.Genes = []string{}
	for i, row := range rows {
		if row["dataset id"] != id || row["cluster id"] != c.ID || row["cluster name"] != c.Name || row["sample id"] != c.Sample {
			return fmt.Errorf("row %d does not match the requested cluster", i+1)
		}
		gene := row["gene symbol"]
		if gene == "" {
			return fmt.Errorf("missing gene symbol in row %d", i+1)
		}
		if opts.top > 0 && i >= opts.top {
			continue
		}
		c.Genes = append(c.Genes, gene)
		if opts.details {
			c.Markers = append(c.Markers, flyMarker{
				Rank: i + 1, Gene: gene, ID: row["species specific geneid"], Entrez: row["entrez geneid"],
				AvgLogFC: row["avg log fc"], Pct1: row["pct 1"], Pct2: row["pct 2"],
				PValue: row["p value"], Padj: row["padj"],
			})
		}
	}
	return nil
}

var flyDatasetID = regexp.MustCompile(`^[1-9][0-9]*$`)
var flyRows = regexp.MustCompile(`^Rows\s*:\s*([0-9]+)$`)
var errNoFlyTable = errors.New("marker table not found")

func fetchFlyTable(ctx context.Context, client *http.Client, address, table string, metadata *flyResult) ([]map[string]string, error) {
	res, err := flyGET(ctx, client, address)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d %s", res.StatusCode, http.StatusText(res.StatusCode))
	}
	reader := &io.LimitedReader{R: res.Body, N: 32<<20 + 1}
	doc, err := html.Parse(reader)
	if err != nil {
		return nil, err
	}
	if reader.N == 0 {
		return nil, errors.New("marker page exceeded 32 MiB")
	}
	expected := -1
	for n := range doc.Descendants() {
		if n.Type == html.TextNode {
			if match := flyRows.FindStringSubmatch(strings.TrimSpace(n.Data)); match != nil {
				expected, err = strconv.Atoi(match[1])
				if err != nil {
					return nil, err
				}
			}
			continue
		}
		if n.Type != html.ElementNode {
			continue
		}
		if metadata != nil && (n.Data == "li" || n.Data == "h3") {
			key, value, _ := strings.Cut(flyText(n), ":")
			value = strings.TrimSpace(value)
			switch strings.ToLower(key) {
			case "dataset":
				metadata.Dataset = value
			case "pmid":
				metadata.PMID = flyPMID(value)
			case "tissue":
				metadata.Tissue = value
			case "ontology":
				metadata.Ontology = value
			case "stage":
				metadata.Stage = value
			case "subset name":
				metadata.Subset = value
				metadata.Sex = flySubsetSex(value)
			case "treatment condition":
				metadata.Treatment = value
			}
		}
		if n.Data == "table" && flyAttr(n, "id") == table {
			rows := flyTableRows(n)
			if expected != len(rows) {
				return nil, fmt.Errorf("missing or inconsistent FlyRNAi row count (reported %d, read %d)", expected, len(rows))
			}
			return rows, nil
		}
	}
	return nil, errNoFlyTable
}

// Resolve by header, not position. DRscDB's index has an extra unlabeled
// link column and statistics have a nested tooltip in the fold-change header.
// The expression table repeats "dataset id" for a link, so the first one wins.
func flyTableRows(table *html.Node) []map[string]string {
	var headers []string
	var rows []map[string]string
	for tr := range table.Descendants() {
		if tr.Type != html.ElementNode || tr.Data != "tr" {
			continue
		}
		row := make(map[string]string)
		col := 0
		for cell := range tr.ChildNodes() {
			if cell.Type != html.ElementNode {
				continue
			}
			switch cell.Data {
			case "th":
				name := strings.TrimSuffix(strings.ToLower(flyText(cell)), " (?)")
				headers = append(headers, name)
			case "td":
				if col < len(headers) {
					if _, seen := row[headers[col]]; !seen {
						row[headers[col]] = flyText(cell)
					}
				}
				for a := range cell.Descendants() {
					if a.Type == html.ElementNode && a.Data == "a" {
						row["href"] = flyAttr(a, "href")
					}
				}
				col++
			}
		}
		if col > 0 {
			rows = append(rows, row)
		}
	}
	return rows
}

// DRscDB stores cluster names in 64 characters, so a name of that length may
// have lost its end.
func flyNameCut(name string) bool {
	return utf8.RuneCountInString(name) == 64
}

// DRscDB gives studies without a PubMed record a placeholder such as 9000000002
// or a citation. Neither may be reported as a PMID.
func flyPMID(value string) string {
	if len(value) > 8 || !flyDatasetID.MatchString(value) {
		return ""
	}
	return value
}

func flyText(n *html.Node) string {
	var text strings.Builder
	for child := range n.Descendants() {
		if child.Type == html.TextNode {
			text.WriteString(child.Data)
		}
	}
	return strings.Join(strings.Fields(text.String()), " ")
}

func flyAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
