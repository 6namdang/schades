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
  schades geo search QUERY [--organism NAME] [--type TYPE] [--limit N] [--offset N]
  schades geo view ACCESSION
  schades geo files ACCESSION
  schades geo download ACCESSION [--file NAME] [--out DIR]

Accessions: GSE (series), GSM (sample), GPL (platform), GDS (curated dataset).
Search defaults to Series records. Types: series, dataset, sample, platform, all.
Download the only Series Matrix by default, or select a file listed by geo files.
Commands write JSON to stdout and errors to stderr.`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		first := via[0].URL
		if len(via) >= 10 || req.URL.Host != first.Host || req.URL.Scheme != first.Scheme {
			return errors.New("unexpected redirect from NCBI GEO")
		}
		return nil
	}}
	code := runCLI(ctx, os.Args[1:], os.Stdout, os.Stderr, geoClient{
		http:   client,
		eutils: "https://eutils.ncbi.nlm.nih.gov/entrez/eutils",
		ftp:    "https://ftp.ncbi.nlm.nih.gov/geo",
		email:  os.Getenv("NCBI_EMAIL"),
		apiKey: os.Getenv("NCBI_API_KEY"),
	})
	stop()
	os.Exit(code)
}

func runCLI(ctx context.Context, args []string, out, stderr io.Writer, client geoClient) int {
	fail := func(code int, err error) int {
		fmt.Fprintln(stderr, "schades:", err)
		return code
	}
	if len(args) == 0 {
		fmt.Fprintln(out, "Hello, world!")
		return 0
	}
	isHelp := func(arg string) bool { return arg == "-h" || arg == "--help" || arg == "help" }
	if isHelp(args[0]) || (args[0] == "geo" && (len(args) == 1 || isHelp(args[1]))) ||
		(len(args) == 3 && args[0] == "geo" && (args[2] == "-h" || args[2] == "--help")) {
		fmt.Fprintln(out, geoUsage)
		return 0
	}
	if len(args) < 3 || args[0] != "geo" {
		return fail(2, errors.New("expected a GEO command; run schades --help"))
	}

	action := args[1]
	var acc string
	if action != "search" {
		acc = strings.ToUpper(strings.TrimSpace(args[2]))
		if !geoAccession.MatchString(acc) {
			return fail(2, fmt.Errorf("invalid GEO accession %q (expected GSE, GSM, GPL, or GDS followed by digits)", args[2]))
		}
		if action != "download" && len(args) != 3 {
			return fail(2, fmt.Errorf("unexpected arguments for geo %s; run schades --help", action))
		}
	}

	timeout := 30 * time.Second
	if action == "download" {
		timeout = time.Hour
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
		result, err = client.view(ctx, acc)
	case "files":
		result, err = client.files(ctx, acc)
	case "download":
		flags := flag.NewFlagSet("geo download", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		name := flags.String("file", "", "exact filename from geo files")
		outDir := flags.String("out", acc, "destination directory")
		if err := flags.Parse(args[3:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprintln(out, geoUsage)
				return 0
			}
			return fail(2, err)
		}
		if flags.NArg() != 0 || *outDir == "" {
			return fail(2, errors.New("expected --file NAME and/or --out DIR after the accession"))
		}
		result, err = client.download(ctx, acc, *name, *outDir)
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
