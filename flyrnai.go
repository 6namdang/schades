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
	"time"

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
	DatasetID string       `json:"dataset_id"`
	Dataset   string       `json:"dataset,omitempty"`
	PMID      string       `json:"pmid,omitempty"`
	Tissue    string       `json:"tissue,omitempty"`
	Source    string       `json:"source_url"`
	Order     string       `json:"order"`
	Clusters  []flyCluster `json:"clusters"`
}

type flyCluster struct {
	ID       string      `json:"cluster_id"`
	Name     string      `json:"cluster_name"`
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

func runFlyRNAi(ctx context.Context, args []string, out io.Writer, client *http.Client, fail func(int, error) int) int {
	if len(args) < 2 || args[0] != "markers" || !flyDatasetID.MatchString(args[1]) {
		return fail(2, errors.New("expected flyrnai markers DATASET_ID (positive integer); run schades --help"))
	}
	flags := flag.NewFlagSet("flyrnai markers", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var opts flyOptions
	flags.StringVar(&opts.cellType, "cell-type", "", "exact cluster or cell type name")
	flags.StringVar(&opts.cluster, "cluster", "", "DRscDB cluster ID")
	flags.IntVar(&opts.top, "top", 10, "first N genes per cluster")
	flags.BoolVar(&opts.details, "details", false, "include marker statistics")
	all := flags.Bool("all-genes", false, "all genes per cluster")
	if err := flags.Parse(args[2:]); err != nil {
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
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	result, err := flyMarkers(ctx, client, args[1], opts)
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
	index, err := fetchFlyTable(ctx, client, result.Source, result)
	if err != nil {
		return nil, fmt.Errorf("FlyRNAi dataset %s: %w", id, err)
	}
	var available []string
	for _, row := range index {
		c := flyCluster{ID: row["cluster id"], Name: row["cluster name"], CellType: row["cell type name"], Sample: row["sample id"]}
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
		if err := c.readMarkers(ctx, client, id, opts); err != nil {
			return nil, fmt.Errorf("FlyRNAi cluster %s (%s): %w", c.ID, c.Source, err)
		}
		result.Clusters = append(result.Clusters, c)
	}
	if len(result.Clusters) == 0 {
		return nil, fmt.Errorf("no matching FlyRNAi cluster in dataset %s; available: %s", id, strings.Join(available, ", "))
	}
	return result, nil
}

func (c *flyCluster) readMarkers(ctx context.Context, client *http.Client, id string, opts flyOptions) error {
	rows, err := fetchFlyTable(ctx, client, c.Source, nil)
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
var flyRows = regexp.MustCompile(`^Rows:\s*([0-9]+)$`)

func fetchFlyTable(ctx context.Context, client *http.Client, address string, metadata *flyResult) ([]map[string]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "schades")
	res, err := client.Do(req)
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
			switch strings.ToLower(key) {
			case "dataset":
				metadata.Dataset = strings.TrimSpace(value)
			case "pmid":
				metadata.PMID = strings.TrimSpace(value)
			case "tissue":
				metadata.Tissue = strings.TrimSpace(value)
			}
		}
		if n.Data == "table" && flyAttr(n, "id") == "marker_results" {
			rows := flyTableRows(n)
			if expected != len(rows) {
				return nil, fmt.Errorf("missing or inconsistent FlyRNAi row count (reported %d, read %d)", expected, len(rows))
			}
			return rows, nil
		}
	}
	return nil, errors.New("marker table not found")
}

// Resolve by header, not position. DRscDB's index has an extra unlabeled
// link column and statistics have a nested tooltip in the fold-change header.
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
					row[headers[col]] = flyText(cell)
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
