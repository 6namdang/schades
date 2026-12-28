# scHades

scHades is a command-line tool for single-cell literature and marker lookup. Search PubMed and GEO, retrieve published marker evidence, fetch FlyRNAi marker tables, and query FlyBase. Every command prints JSON.

It works with any person or agent that can run a shell command. No account, API key, or source checkout is required.

## Quickstart

### Install

**Ubuntu and macOS**

```sh
curl -fsSL https://github.com/6namdang/schades/releases/latest/download/install.sh -o install.sh &&
  sh install.sh && export PATH="$HOME/.local/bin:$PATH" && schades --help
```

Add `$HOME/.local/bin` to your shell `PATH` if it is not already there.

**Windows PowerShell**

```powershell
curl.exe -fsSL https://github.com/6namdang/schades/releases/latest/download/install.ps1 -o install.ps1
if ($LASTEXITCODE -eq 0) {
    .\install.ps1
    schades --help
}
```

The installer adds `%LOCALAPPDATA%\schades\bin` to your user `PATH`. If PowerShell blocks the downloaded script, run `Unblock-File -LiteralPath .\install.ps1` and try again.

You can also download a binary from [Releases](https://github.com/6namdang/schades/releases). `darwin` is macOS; `amd64` is x64.

### First commands

```sh
schades query --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female
schades pubmed literature --species "Drosophila melanogaster" --tissue gut --stage adult --sex female --keyword "cell atlas"
schades pubmed claims --pmid 31915294 --cluster "ISC/EB" --gene Dl
```

Those three commands check the sample fields, find papers that match the sample, and return cited marker claims for one gene.

## Tutorial

This walkthrough uses the adult *Drosophila* midgut. Replace the species, tissue, stage, and sex with your own sample.

### 1. Check the sample fields

```sh
schades query --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female
```

`ready: true` means species and tissue are present and the species resolves in NCBI Taxonomy. Missing stage or sex is allowed and reported as a warning. Use this command before searching so the later lookups use the same fields.

### 2. Find papers that match the sample

```sh
schades pubmed literature --species "Drosophila melanogaster" --tissue gut --stage adult --sex female --keyword "cell atlas"
```

Look at:

- `matches`: PMIDs whose cited sample or cohort records support the requested fields
- `matched_with`: the fields that were actually used
- `relaxed`: fields dropped after a stricter search found nothing
- `studies`: citations, GEO accessions, and per-field evidence

If sex or stage cannot be confirmed, scHades drops sex first, then stage. Species and tissue stay required. A title or abstract mention is not treated as a verified match.

To check one known paper:

```sh
schades pubmed literature --pmid 31915294 --species "Drosophila melanogaster" --tissue gut --stage adult --sex female
```

### 3. Read the paper

```sh
schades pubmed search --pmid 31915294
schades pubmed body --pmid 31915294
```

`pubmed search --pmid` returns the citation, abstract, linked GEO accessions, and file lists. `pubmed body` returns the public full text when PMC provides it. If `available` is false, `body_error` says why.

For a keyword search across many papers:

```sh
schades pubmed search --keyword "intestinal stem cell" --limit 10
```

Use `next_offset` as `--offset` to fetch the next page.

### 4. Get published marker evidence

Start with claims when you already know the paper, cell type, and gene:

```sh
schades pubmed claims --pmid 31915294 --cluster "ISC/EB" --gene Dl
```

Each claim keeps the published cell-type label and the evidence class:

| `--kind` | Meaning |
|---|---|
| `identification_marker` | Gene used to assign or identify the published cell type |
| `enriched_gene` | Gene later described as enriched in that cell type |
| `statistical_marker` | Gene from a published statistical marker table |
| `computed_marker` | Computed list without gene-level statistics |
| `curator_annotation_support` | Curator-supported annotation evidence |
| `expression_change` | Reported expression change |

`--cluster` matches the whole published label, including case. `ISC/EB`, `ISC`, `EB`, and `ISCEB` stay separate.

Use the full evidence packet when you need passages, tables, and source coverage:

```sh
schades pubmed markers --pmid 31915294 --cluster "ISC/EB"
```

- `clusters` holds labeled marker tables
- `passages` holds article text with section and paragraph locations
- `review` holds tables that could not be classified automatically
- `sources` shows what was read, blocked, or missing
- `coverage: "partial"` means the packet is for review and may omit some published evidence

If the claim list is empty, inspect `pubmed markers` and the paper itself.

If PMC does not distribute a supplement, download it from the publisher and pass the local file:

```sh
schades pubmed markers --pmid 31915294 --cluster "ISC/EB" --supplement DatasetS2.xlsx
```

### 5. Get FlyRNAi ranked marker lists

FlyRNAi is useful for *Drosophila*. These tables are precomputed DRscDB ranks. Use `pubmed claims` or `pubmed markers` when you need the genes a paper used to assign a cell type.

Search by sample context:

```sh
schades flyrnai markers --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female --top 10
```

Then open one dataset and cell type:

```sh
schades flyrnai markers 8 --cell-type "ISC/EB" --top 10 --details
schades flyrnai markers 127 --cell-type "intestinal stem cell" --top 10
```

Use a [DRscDB dataset ID](https://www.flyrnai.org/tools/single_cell/web/marker_home/). Dataset [8](https://www.flyrnai.org/tools/single_cell/web/show_markers/8) is the Hung 2020 midgut study. Dataset [127](https://www.flyrnai.org/tools/single_cell/web/show_markers/127) is the Fly Cell Atlas gut table.

`--cell-type` matches the published cluster name. `--details` adds rank, gene IDs, and the published statistics. The first rows are the source ranking against the other clusters combined.

### 6. Look up genes in FlyBase

`schades flybase` calls the official [FlyBase MCP server](https://github.com/FlyBase/flybase-mcp). It covers gene reports, expression, orthologs, stocks, alleles, interactions, ontology terms, sequences, and BLAST.

Check your marker symbols first:

```sh
schades flybase call validate_ids --arg ids=esg --arg ids=Dl --arg ids=klu
```

`Dl` comes back as `ambiguous` because it matches both Delta and dl. Use the FlyBase ID of the gene you mean:

```sh
schades flybase call get_report --arg id=FBgn0000463
schades flybase call get_report --arg id=esg --arg sections=flycellatlas
schades flybase call get_orthologs --arg id=esg --arg species=Hsap
```

To find other tools and their arguments:

```sh
schades flybase tools
schades flybase tools get_report
```

- Repeat `--arg` with the same name to pass a list
- `summary` is FlyBase's one-line answer and `data` is the full record, including the FlyBase `release` when reported
- If `data` has `next_offset`, repeat the call with `--arg offset=N` for the next page
- For long gene lists, put the arguments in a JSON file and pass `--args-file genes.json`

Your arguments are sent to FlyBase, including any sequence you submit to BLAST.

### 7. Find and download GEO files

```sh
schades geo search "adult midgut single cell atlas" --organism "Drosophila melanogaster" --limit 3 --include-files
schades geo view GSE120537 --details --include-files
schades geo files GSE120537
schades geo download GSE120537 --file GSE120537_metadata.csv.gz --out data/GSE120537
```

`--include-files` returns filenames and URLs without downloading them. `geo download` saves files locally. Use `--file NAME` for one file, repeat `--file` for several, or `--all` for every file GEO lists for that accession.

## Command guide

Run `schades --help` for the full syntax. Commands write JSON to stdout and errors to stderr.

| Goal | Command |
|---|---|
| Check sample fields | `schades query --species NAME --tissue NAME` |
| Find papers by sample context | `schades pubmed literature --species NAME --tissue NAME` |
| Search PubMed | `schades pubmed search --keyword TEXT` |
| Look up one paper | `schades pubmed search --pmid ID` |
| Read full text | `schades pubmed body --pmid ID` |
| Get cited marker claims | `schades pubmed claims --pmid ID --cluster LABEL --gene SYMBOL` |
| Get the full marker packet | `schades pubmed markers --pmid ID --cluster LABEL` |
| Search FlyRNAi by tissue | `schades flyrnai markers --species NAME --tissue NAME` |
| Open one FlyRNAi table | `schades flyrnai markers DATASET_ID --cell-type NAME` |
| List FlyBase tools | `schades flybase tools` |
| Query FlyBase | `schades flybase call TOOL --arg NAME=VALUE` |
| Search GEO | `schades geo search QUERY --include-files` |
| Inspect a GEO record | `schades geo view ACCESSION --details --include-files` |
| Download GEO files | `schades geo download ACCESSION --file NAME --out DIR` |

Optional environment variables:

- `NCBI_EMAIL` and `NCBI_API_KEY` are sent only with NCBI metadata lookups
- `SCHADES_RELEASE_URL` points the installer at a pinned release or mirror, for example `https://github.com/6namdang/schades/releases/download/v0.13.0`

## Use from an agent

Install `schades` on the agent runner and put it on `PATH`. The agent can call the CLI directly. No MCP server is required.

A practical order:

1. `schades query` to check extracted species, tissue, stage, and sex
2. `schades pubmed literature` to find papers with cited sample support
3. `schades pubmed claims` for source-verified gene claims
4. `schades pubmed markers` when a claim is missing or a table needs review
5. `schades flyrnai markers` for *Drosophila* ranked lists
6. `schades flybase call` to validate *Drosophila* gene symbols and look up gene details
7. `schades geo view` and `schades geo download` when the agent needs the public data files

Keep published labels unchanged. Treat review passages as evidence to inspect. Treat an empty result as incomplete coverage and inspect the paper.

```sh
schades pubmed claims --pmid 31915294 --cluster "ISC/EB" --gene Dl
```

## Development

Use Go 1.26 or newer.

```sh
go test ./...
go build .
```

`sh scripts/build-release.sh` writes release binaries, installers, and license files to `dist/`. Pushing a stable tag such as `v0.13.0` runs the GitHub Actions tests, then publishes those assets to this repository.

Older downloads remain in the [legacy releases repository](https://github.com/6namdang/schades-releases/releases).

## License

scHades is released under the [MIT License](LICENSE).
