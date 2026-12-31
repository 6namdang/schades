package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"
)

const geoUsage = `Usage:
  schades curate --markers FILE.csv [--fly-brain] [--cluster ID] [--claims FILE.json ...] [--pmid ID ...] [--panel-label NAME]
    Use --fly-brain for adult Drosophila brain panel matching offline.
  schades flyrnai markers DATASET_ID [--cell-type NAME | --cluster ID]
                          [--top N | --all-genes] [--details]
  schades flyrnai markers --species NAME --tissue NAME [--stage TEXT] [--sex TEXT]
                          [--cell-type NAME] [--top N | --all-genes] [--details]
  schades drscdb gene GENE [--species NAME] [--tissue NAME] [--dataset ID]
  schades drscdb enrich --species NAME (--gene NAME ... | --genes-file PATH)
                        [--id-type symbol|gene-id|entrez] [--tissue NAME | --set NAME ...]
                        [--top 10|50|100|200]
  schades drscdb datasets [--species NAME] [--tissue NAME] [--pmid ID]
  schades flybase genes GENE ... [--genes-file PATH] [--details]
  schades flybase tools [NAME]
  schades flybase call TOOL [--arg NAME=VALUE ...] [--args-file PATH]
  schades geo search QUERY [--organism NAME] [--type TYPE] [--limit N] [--offset N] [--include-files]
  schades geo view ACCESSION [--details] [--include-files]
  schades geo files ACCESSION [--file NAME]
  schades geo download ACCESSION [--file NAME ... | --all] [--out DIR]
  schades pubmed search [--name NAME] [--title TEXT] [--keyword TEXT] [--pmid ID]
                        [--abstract TEXT] [--journal NAME] [--affiliation TEXT]
                        [--mesh TERM] [--doi DOI] [--year YEAR] [--limit N] [--offset N]
                        [--species NAME] [--tissue NAME] [--stage TEXT] [--sex TEXT]
                        [--disease TEXT] [--perturbation TEXT] [--assay TEXT]
  schades query [--species NAME] [--tissue NAME] [--stage TEXT] [--sex TEXT]
                [--disease TEXT] [--perturbation TEXT] [--assay TEXT]
  schades pubmed body --pmid ID
  schades pubmed markers --pmid ID [--cluster LABEL] [--article PATH] [--supplement PATH ...]
                         [--review-rows N]
  schades pubmed claims --pmid ID [--pmid ID ...] [--cluster LABEL] [--gene SYMBOL_OR_ID]
                        [--kind TYPE] [--tissue NAME] [--review-text PHRASE] [--limit N] [--offset N]
  schades pubmed literature --species NAME --tissue NAME [--stage TEXT] [--sex TEXT]
                            [--keyword TEXT | --title TEXT | --pmid ID] [--limit N] [--offset N]
                            [--assay TEXT] [--disease TEXT] [--perturbation TEXT]
                            [--evidence] [--cluster LABEL] [--article PATH] [--supplement PATH ...]
                            [--review-rows N]

FlyRNAi: precomputed DRscDB marker tables, no expression matrix. Default:
first 10 genes per cluster in source order, all clusters unless filtered.
Use --details for gene IDs and published statistics. Marker search keeps
species and tissue, then relaxes sex, then stage when needed. Unknown stages
remain candidates. Same-tissue Fly Cell Atlas references are listed separately.
  schades flyrnai markers --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female
  schades flyrnai markers 127 --cell-type "intestinal stem cell" --top 10

DRscDB: the same database as flyrnai (drscdb markers works too). Covers fly,
human, mouse, zebrafish, and mosquito. Results are complete, not a top-N list.
gene returns expression in every cluster (pct_exp is 0-100) and, separately,
marker statistics; direction "down" means depleted in that cluster. GENE is a
symbol with --species, an Entrez ID, or an FBgn/Ensembl ID. Ambiguous symbols
fail and list the candidate IDs. cluster_name_may_be_cut marks names that reach
DRscDB's 64-character limit. enrich tests a gene list against cluster marker
sets and returns every set sharing a gene, including non-significant ones. It
counts unknown genes in the input size, so check without_overlap and
case_changed. --id-type entrez avoids both problems; get the IDs from flybase
genes. --id-type gene-id takes HGNC or MGI numbers without the prefix, or FBgn
IDs, but DRscDB still uses old FBgn IDs and misses genes whose ID has changed.
  schades drscdb gene FBgn0000463 --tissue midgut
  schades drscdb enrich --species Drosophila --tissue midgut --gene esg --gene Dl --gene zfh2

FlyBase: genes links the names and IDs of fly genes. Give it symbols, synonyms,
CG numbers, current or old FBgn IDs, or Entrez IDs, up to 1,000 at once. Each
gene comes back with its current FBgn, symbol, full name, CG number, Entrez ID,
and Gene Ontology terms. An ambiguous name lists its candidates instead.
"negated": true means the gene does not have that GO role. --details adds
synonyms and the evidence for each GO term.
  schades flybase genes esg FBgn0001981 CG3758 34903

tools and call reach every tool on the official FlyBase MCP server. List the
tools, read one tool's argument schema, then call it. Repeat --arg with the
same name for a list. --args-file reads a JSON object; --arg overrides it.
Follow next_offset in data for more rows. validate_ids flags ambiguous symbols;
use the FlyBase ID it lists for the gene you mean.
  schades flybase tools get_report
  schades flybase call get_report --arg id=esg --arg sections=flycellatlas

Accessions: GSE (series), GSM (sample), GPL (platform), GDS (curated dataset).
Search defaults to Series records. Types: series, dataset, sample, platform, all.
View --details adds submitted metadata and citations for a GEO Series (GSE).
Use --include-files for exact names, kinds, and URLs in the same JSON response
(files_error means that file lookup failed). This does not download the files.
Download the only Series Matrix by default, select exact names with --file,
or use --all for all GEO files listed for that accession.
PubMed search returns abstract, authors, journal, date, linked GEO
accessions, and file lists. pubmed search --pmid also returns the paper
body, GEO sample details, and small metadata file contents.
pubmed body returns the public full text for one PMID when PMC provides it.
pubmed markers returns cited article passages and supplement evidence with
explicit source coverage. GEO accessions are pointers only.
pubmed claims returns source-verified gene claims in versioned JSON.
pubmed literature verifies context from cited sample/cohort records. It
relaxes sex, then stage, but never substitutes species or tissue.
query checks extracted species, tissue, stage, and sex before search.
Structured search requires species and tissue. If a full field set returns
zero matches, search drops sex, then stage, then tissue, and reports that.
Commands write JSON to stdout and errors to stderr. Exit status 3 means a site
is down. It was already tried three times, so skip it and use other sources.
Status 2 means wrong arguments, and 1 means any other failure.

Example: schades query --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 2 * time.Minute
	client := &http.Client{Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		first := via[0].URL
		if len(via) >= 10 || req.URL.Host != first.Host || req.URL.Scheme != first.Scheme {
			return errors.New("unexpected HTTP redirect")
		}
		return nil
	}}
	code := runCLI(ctx, os.Args[1:], os.Stdout, os.Stderr, geoClient{
		http:          client,
		eutils:        "https://eutils.ncbi.nlm.nih.gov/entrez/eutils",
		ftp:           "https://ftp.ncbi.nlm.nih.gov/geo",
		pmc:           "https://pmc.ncbi.nlm.nih.gov",
		pmcCloud:      "https://pmc-oa-opendata.s3.amazonaws.com",
		bioStudies:    "https://www.ebi.ac.uk/biostudies/api/v1/studies",
		bioStudiesFTP: "https://ftp.ebi.ac.uk/pub/databases/biostudies",
		atlas:         "https://asap.epfl.ch",
		flybase:       "https://mcp.flybase.org/mcp",
		email:         os.Getenv("NCBI_EMAIL"),
		apiKey:        os.Getenv("NCBI_API_KEY"),
		retryDelay:    time.Second,
	})
	stop()
	os.Exit(code)
}

func runCLI(ctx context.Context, args []string, out, stderr io.Writer, client geoClient) int {
	client.http = withRetries(client.http, client.retryDelay)
	fail := func(code int, err error) int {
		fmt.Fprintln(stderr, "schades:", err)
		if down := (*serviceDown)(nil); code == 1 && errors.As(err, &down) {
			return 3
		}
		return code
	}
	if len(args) == 0 {
		fmt.Fprintln(out, "Hello, world!")
		return 0
	}
	isHelp := func(arg string) bool { return arg == "-h" || arg == "--help" || arg == "help" }
	group := args[0] == "curate" || args[0] == "geo" || args[0] == "pubmed" || args[0] == "flyrnai" || args[0] == "drscdb" || args[0] == "flybase"
	if isHelp(args[0]) || (group && (len(args) == 1 || isHelp(args[1]))) ||
		(args[0] == "query" && (len(args) == 1 || isHelp(args[1]))) ||
		(len(args) == 3 && group && (args[2] == "-h" || args[2] == "--help")) {
		fmt.Fprintln(out, geoUsage)
		return 0
	}
	if args[0] == "curate" {
		if err := curateWithClient(ctx, client, args[1:], out); err != nil {
			return fail(2, err)
		}
		return 0
	}
	if args[0] == "flyrnai" || args[0] == "drscdb" {
		return runFlyRNAi(ctx, args[1:], out, client, fail)
	}
	if args[0] == "flybase" {
		return runFlyBase(ctx, args[1:], out, client, fail)
	}
	if args[0] == "query" {
		return runQuery(ctx, args[1:], out, stderr, client, fail)
	}
	if args[0] == "pubmed" {
		return runPubMed(ctx, args[1:], out, stderr, client, fail)
	}
	if len(args) < 3 || args[0] != "geo" {
		return fail(2, errors.New("expected curate, geo, pubmed, drscdb, flyrnai, flybase or query; run schades --help"))
	}

	action := args[1]
	var acc string
	if action != "search" {
		acc = strings.ToUpper(strings.TrimSpace(args[2]))
		if !geoAccession.MatchString(acc) {
			return fail(2, fmt.Errorf("invalid GEO accession %q (expected GSE, GSM, GPL, or GDS followed by digits)", args[2]))
		}
	}

	timeout := 30 * time.Second
	if action == "download" {
		timeout = time.Hour
	} else if action == "view" && len(args) > 3 {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var result any
	var err error
	switch action {
	case "search":
		options, optErr := parseGeoSearch(args[2], args[3:])
		if optErr != nil {
			if errors.Is(optErr, flag.ErrHelp) {
				fmt.Fprintln(out, geoUsage)
				return 0
			}
			return fail(2, optErr)
		}
		result, err = client.search(ctx, options)
	case "view":
		flags := flag.NewFlagSet("geo view", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		details := flags.Bool("details", false, "include Series SOFT metadata and citations")
		includeFiles := flags.Bool("include-files", false, "include listed files and download URLs")
		if err := flags.Parse(args[3:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprintln(out, geoUsage)
				return 0
			}
			return fail(2, err)
		}
		if flags.NArg() != 0 {
			return fail(2, errors.New("expected --details or --include-files after the accession"))
		}
		var record geoRecord
		if *details {
			if !strings.HasPrefix(acc, "GSE") {
				return fail(2, errors.New("--details requires a GEO Series (GSE) accession"))
			}
			record, err = client.viewSeriesDetails(ctx, acc)
		} else {
			record, err = client.view(ctx, acc)
		}
		if err == nil && *includeFiles {
			record.geoFileInventory = client.fileInventory(ctx, acc)
		}
		result = record
	case "files":
		flags := flag.NewFlagSet("geo files", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		name := flags.String("file", "", "show only this exact filename")
		if err := flags.Parse(args[3:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprintln(out, geoUsage)
				return 0
			}
			return fail(2, err)
		}
		if flags.NArg() != 0 || (flags.NFlag() != 0 && *name == "") {
			return fail(2, errors.New("expected only --file NAME after the accession"))
		}
		list, listErr := client.files(ctx, acc)
		if listErr == nil && *name != "" {
			var file geoFile
			file, listErr = list.exact(*name)
			list.Files = []geoFile{file}
		}
		result, err = list, listErr
	case "download":
		flags := flag.NewFlagSet("geo download", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		var names []string
		flags.Func("file", "exact filename from geo files (repeatable)", func(name string) error {
			if name == "" {
				return errors.New("filename must not be empty")
			}
			names = append(names, name)
			return nil
		})
		all := flags.Bool("all", false, "download all listed files for this accession")
		outDir := flags.String("out", acc, "destination directory")
		if err := flags.Parse(args[3:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprintln(out, geoUsage)
				return 0
			}
			return fail(2, err)
		}
		if flags.NArg() != 0 || *outDir == "" {
			return fail(2, errors.New("expected --file NAME, --all, or --out DIR after the accession"))
		}
		if *all && len(names) != 0 {
			return fail(2, errors.New("--all and --file cannot be used together"))
		}
		result, err = client.download(ctx, acc, *outDir, names, *all)
	default:
		return fail(2, fmt.Errorf("unknown GEO command %q; run schades --help", action))
	}
	if err != nil {
		return fail(1, err)
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return fail(1, err)
	}
	return 0
}

func runQuery(ctx context.Context, args []string, out, stderr io.Writer, client geoClient, fail func(int, error) int) int {
	fields, err := parseQuery(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, geoUsage)
			return 0
		}
		return fail(2, err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result, err := client.checkQuery(ctx, fields)
	if err != nil {
		return fail(1, err)
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return fail(1, err)
	}
	return 0
}

func runPubMedBody(ctx context.Context, args []string, out, stderr io.Writer, client geoClient, fail func(int, error) int) int {
	flags := flag.NewFlagSet("pubmed body", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	pmid := flags.String("pmid", "", "PubMed ID")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, geoUsage)
			return 0
		}
		return fail(2, err)
	}
	id := strings.TrimSpace(*pmid)
	if flags.NArg() != 0 || !pubmedID.MatchString(id) {
		return fail(2, fmt.Errorf("invalid PubMed ID %q", *pmid))
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	result, err := client.pubmedBody(ctx, id)
	if err != nil {
		return fail(1, err)
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return fail(1, err)
	}
	return 0
}

func runPubMed(ctx context.Context, args []string, out, stderr io.Writer, client geoClient, fail func(int, error) int) int {
	if len(args) > 0 && args[0] == "literature" {
		return runLiterature(ctx, args[1:], out, client, fail)
	}
	if len(args) > 0 && args[0] == "claims" {
		return runPubMedClaims(ctx, args[1:], out, client, fail)
	}
	if len(args) == 0 || (args[0] != "search" && args[0] != "body" && args[0] != "markers") {
		return fail(2, errors.New("expected pubmed search, body, markers, claims, or literature; run schades --help"))
	}
	if args[0] == "body" {
		return runPubMedBody(ctx, args[1:], out, stderr, client, fail)
	}
	if args[0] == "markers" {
		return runPubMedMarkers(ctx, args[1:], out, client, fail)
	}
	options, err := parsePubMedSearch(args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, geoUsage)
			return 0
		}
		return fail(2, err)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	result, err := client.searchPubMed(ctx, options)
	if err != nil {
		return fail(1, err)
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		return fail(1, err)
	}
	return 0
}
