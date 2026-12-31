# scHades

scHades is a CLI tool for single-cell marker gene list curation. Search PubMed and GEO, retrieve published marker evidence, fetch FlyRNAi marker tables, and query FlyBase. Every command prints JSON.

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

## Curate a cluster against its peers

Start with a UTF-8 CSV containing cluster, gene, rank (1 is best), pct_in and pct_out (0 to 100). Include all comparable clusters from one experiment even when reviewing just one. Extra columns are ignored.

```sh
schades curate --markers markers.csv --cluster C7
schades pubmed claims --pmid 31915294 > study.json
schades curate --markers markers.csv --cluster C7 --claims study.json
```

### Adult fly brain reference

For adult *Drosophila melanogaster* brain samples, add `--fly-brain`. This offline reference includes all 12 groups and 80 gene-to-group associations from [Davie et al., Figure 1E](https://konstantinides-lab.com/wp-content/uploads/2021/10/14_Davie.pdf#page=3). The authors selected representative Seurat markers. The figure covers a subset of cell types and omits the full differential expression statistics. It cannot identify every cell in a whole head.

```sh
schades curate --markers head.csv --cluster C7 --fly-brain
schades curate --markers head.csv --cluster C7 --fly-brain --panel-label Mi1
```

Review `label_overlap` before selecting a published label. For example, Tk occurs in multiple panels. Check Mmp2 and sosie as additional support for Mi1. Never split a combined published label without additional evidence. The reference is a reviewed transcription of this figure, not a general PDF extractor. Each match retains its source label, region, PMID, PDF digest and figure locator. The CLI does not infer species or tissue from filenames.

### Retrieve more evidence

To fetch all claims from up to ten selected papers in one run, repeat `--pmid`. Choose papers for the correct species and tissue. Inspect `studies` for incomplete coverage. For a reviewer-selected exact published name, request a shortlist with the same spelling.

```sh
schades curate --markers markers.csv --cluster C7 --pmid 31915294 --panel-label "ISC/EB"
```

`candidate_markers` contains at most ten distinct input genes with higher detection inside the cluster, a source URL and digest, plus matching claim IDs and PMIDs. Follow each ID into `claims_by_label_then_gene`. More distinct PMIDs rank first, then genes outside peer lists, then within-group review order. The CLI checks supplied SHA-256 claim IDs for content changes and skips common nonpositive log fold changes. It cannot authenticate files or verify every source's direction, species, label or study independence. Use trusted unmodified claim bundles. Fewer than three candidates triggers a warning. The shortlist is for evidence review, never automatic assignment.

Use repeated `--claims` options for saved pages. Omit `--cluster` to review all clusters or omit `--pmid` for an offline run.

- Check `shared_with_peers` for lineage evidence. The three nearest clusters are ranked by Jaccard similarity.
- Inspect `outside_peer_lists` for possible subtype markers. A gene missing from a ranked list may fall below its cutoff.
- Compare the leading identities against their published evidence. A large marker table can dominate `label_overlap`. Check the strongest competing identity before naming a subtype.
- Keep the primary name separate from uncertainty and alternatives. Include a location only when it defines the supported identity.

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

### 6. Query one gene or a gene list in DRscDB

`schades drscdb` reads the same database as `flyrnai markers`. It covers fly, human, mouse, zebrafish, and mosquito, and returns every row DRscDB has.

See where a gene is expressed:

```sh
schades drscdb gene esg --species Drosophila --tissue midgut
schades drscdb gene FBgn0000463 --dataset 8
```

`GENE` is a symbol with `--species`, an Entrez ID, or an FBgn or Ensembl ID. Retired NCBI records are ignored. A symbol that still names several genes, such as `Dl`, fails and lists the Entrez IDs to choose from. For a fly gene, `gene.flybase` has its current FlyBase IDs and GO terms. The rows keep the FBgn DRscDB uses, which can be older. Each dataset has two separate lists:

- `expression`: every cluster, with average expression and `pct_exp`, the percent of cells expressing the gene (0 to 100)
- `marker_statistics`: published fold changes and p-values. `direction: "down"` means the gene is depleted in that cluster

Compare `avg_exp` only within one dataset, because studies use different scales. Leave out `--tissue` and `--dataset` to get every dataset. That can be more than 1,000 rows, so save it to a file.

Find cell types whose markers match your gene list:

```sh
schades drscdb enrich --species Drosophila --tissue midgut --gene esg --gene Dl --gene zfh2
schades drscdb enrich --species human --genes-file genes.txt
```

The result has every marker set that shares a gene with your list, including the weaker ones the DRscDB page hides. Check two fields before using the p-values:

- `without_overlap`: genes found in no set. DRscDB still counts them, even misspelled ones, which weakens the p-values
- `case_changed`: DRscDB ignores case, so `dl` can match `Dl`, a different gene. For fly, pass the `entrez_id` values from `schades flybase genes` with `--id-type entrez` to avoid this. FBgn IDs are less safe, because DRscDB still uses old ones and misses genes whose ID has changed

Two fields describe problems in DRscDB's own cluster names:

- `cluster_name_may_be_cut`: DRscDB stores 64 characters, so the end of this name may be missing
- `drscdb_cluster_name`: the damaged name DRscDB returned, when scHades shows the one from the study's marker table instead. This covers three clusters in `Abdomen_dm_33107824_Ghosh`

List studies, dataset IDs, stages, platforms, and accessions:

```sh
schades drscdb datasets --species Drosophila --tissue midgut
```

DRscDB's ortholog search and mosquito enrichment were returning server errors in December 2026. For orthologs, use `schades flybase call get_orthologs`, then pass the result to `drscdb gene`.

### 7. Look up genes in FlyBase

`schades flybase` calls the official [FlyBase MCP server](https://github.com/FlyBase/flybase-mcp). It covers gene reports, expression, orthologs, stocks, alleles, interactions, ontology terms, sequences, and BLAST.

Link your gene names and IDs first. You can mix symbols, synonyms, CG numbers, current or old FBgn IDs, and Entrez IDs:

```sh
schades flybase genes esg FBgn0001981 CG3758 34903 Dl
schades flybase genes --genes-file genes.txt
```

The first four are the same gene, so they return the same record: current FBgn, symbol, full name, CG number, Entrez ID, and Gene Ontology terms.

- `status: "updated"` means you gave an old name or ID, and the record shows the current one
- `status: "ambiguous"` lists `candidates`. `Dl` matches both Delta and dl, so rerun with the FBgn of the gene you mean
- `negated: true` on a GO term means the gene does **not** have that role
- `experimental: false` means no experiment supports the term, only prediction or other indirect evidence
- `--details` adds synonyms and the evidence and reference for each GO term

For anything else in FlyBase, call its tools directly:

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

### 8. Find and download GEO files

```sh
schades geo search "adult midgut single cell atlas" --organism "Drosophila melanogaster" --limit 3 --include-files
schades geo view GSE120537 --details --include-files
schades geo files GSE120537
schades geo download GSE120537 --file GSE120537_metadata.csv.gz --out data/GSE120537
```

`--include-files` returns filenames and URLs without downloading them. `geo download` saves files locally. Use `--file NAME` for one file, repeat `--file` for several, or `--all` for every file GEO lists for that accession.

## Command guide

Run `schades --help` for the full syntax. Commands write JSON to stdout and errors to stderr.

| Exit status | Meaning |
|---|---|
| 0 | Success |
| 1 | The lookup failed |
| 2 | Wrong arguments |
| 3 | The site is down. scHades already tried three times, so skip this source and use others |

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
| See one gene across DRscDB | `schades drscdb gene GENE --species NAME` |
| Match a gene list to cell types | `schades drscdb enrich --species NAME --genes-file PATH` |
| List DRscDB studies | `schades drscdb datasets --species NAME --tissue NAME` |
| Link fly gene names, IDs, and GO terms | `schades flybase genes GENE ...` |
| List FlyBase tools | `schades flybase tools` |
| Query FlyBase | `schades flybase call TOOL --arg NAME=VALUE` |
| Search GEO | `schades geo search QUERY --include-files` |
| Inspect a GEO record | `schades geo view ACCESSION --details --include-files` |
| Download GEO files | `schades geo download ACCESSION --file NAME --out DIR` |

Optional environment variables:

- `NCBI_EMAIL` and `NCBI_API_KEY` are sent only with NCBI metadata lookups. NCBI allows 3 requests a second without a key and 10 with one. scHades waits and retries when it goes over, so a key mostly helps when you run many commands at once
- `SCHADES_RELEASE_URL` points the installer at a pinned release or mirror, for example `https://github.com/6namdang/schades/releases/download/v0.13.0`

## Use from an agent

Install `schades` on the agent runner and put it on `PATH`. The agent can call the CLI directly. No MCP server is required.

A practical order:

1. `schades query` to check extracted species, tissue, stage, and sex
2. `schades pubmed literature` to find papers with cited sample support
3. `schades pubmed claims` for source-verified gene claims
4. `schades pubmed markers` when a claim is missing or a table needs review
5. `schades flyrnai markers` for *Drosophila* ranked lists
6. `schades drscdb gene` and `schades drscdb enrich` to check genes across published datasets
7. `schades flybase genes` to link *Drosophila* gene names, IDs, and GO terms, and `schades flybase call` for other gene details
8. `schades geo view` and `schades geo download` when the agent needs the public data files

If a command exits with status 3, the site is down. Do not wait for it. Continue with the other sources and say which one was missing.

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

`sh scripts/build-release.sh` writes six binaries, two installers and three license files to `dist/release/`. Pushing a stable tag such as `v0.15.0` runs the GitHub Actions tests and publishes those eleven files.

Older downloads remain in the [legacy releases repository](https://github.com/6namdang/schades-releases/releases).

## License

scHades is released under the [MIT License](LICENSE).
