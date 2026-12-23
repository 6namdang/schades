# schades

`schades` is a standalone CLI for coding agents and people to search PubMed, retrieve FlyRNAi marker lists, and pull files directly from NCBI GEO.

# Install


## Ubuntu and macOS


```sh
curl -fsSL https://github.com/6namdang/schades/releases/latest/download/install.sh -o install.sh &&
  sh install.sh && export PATH="$HOME/.local/bin:$PATH" && schades --help
```

[You can add `$HOME/.local/bin` to your shell's `PATH` permanently if it isn't already there.]

### Windows PowerShell
```powershell
curl.exe -fsSL https://github.com/6namdang/schades/releases/latest/download/install.ps1 -o install.ps1
if ($LASTEXITCODE -eq 0) {
    .\install.ps1
    schades --help
}
```

The installer adds `%LOCALAPPDATA%\schades\bin` to your user `PATH`. 

[If PowerShell's `RemoteSigned` policy flags the downloaded script, run `Unblock-File -LiteralPath .\install.ps1`]

Download the matching executable from [Releases](https://github.com/6namdang/schades/releases). Versions before v0.13.0 remain available in the [legacy downloads repository](https://github.com/6namdang/schades-releases/releases).

## Use from an agent

Install `schades` on the agent's runner and put it on `PATH`. No account, source checkout, or MCP server is needed for an agent that can run shell commands. Use `schades pubmed literature` for context-first paper discovery and `schades pubmed claims` for source-verified claims. Treat review passages as evidence for human or model review, and do not infer absence from an empty result.

```sh
schades pubmed claims --pmid 31915294 --cluster "ISC/EB" --gene Dl
```

## Precomputed markers from FlyRNAi (DRscDB)

```sh
schades flyrnai markers --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female --top 10
schades flyrnai markers 127 --cell-type "intestinal stem cell" --top 10
schades flyrnai markers 127 --cluster 29 --all-genes --details
schades flyrnai markers 127 --top 5
```

Search by context with `--species` and `--tissue`. Schades relaxes sex, then stage, if necessary. A dataset with no reported stage remains eligible and has `stage_match: "unknown"`; it is not counted as a confirmed adult sample. `matched_with` describes the filters applied, and `relaxed` lists the ones dropped. Matching Fly Cell Atlas tissue datasets appear in `references` regardless of whether specific studies match, without downloading their marker tables. If no specific study matches the context, Fly Cell Atlas can supply fallback results (`fallback: true`). A label missing from the specific studies yields `available_specific_labels`, not a substitution from the atlas. A dataset ID still looks up one table directly.

Use a [DRscDB dataset ID](https://www.flyrnai.org/tools/single_cell/web/marker_home/), not a PMID or GEO accession. For example, [127](https://www.flyrnai.org/tools/single_cell/web/show_markers/127) is the Fly Cell Atlas gut dataset, while [8](https://www.flyrnai.org/tools/single_cell/web/show_markers/8) is a separate adult midgut study. Cluster IDs are local to the dataset.

`--cell-type` matches the full published cluster or cell type name, ignoring case. `--cluster` selects a DRscDB cluster ID instead. Omit both for all clusters. Schades requests the live index and each selected marker table, never an expression matrix or H5AD. A missing or inconsistent table fails the command rather than silently returning a partial list.

Each `clusters[]` entry includes `genes` in source order, `total` before limiting, and `source_url`. The default is the first 10 rows per cluster. `--top N` limits the output; `--all-genes` returns every row. `--details` adds `markers[]` with the one-based source rank, gene IDs and available statistics as reported strings, preserving precision and omitting blank values.

In the [FCA gut stem cell table](https://www.flyrnai.org/tools/single_cell/web/show_markers_table/127/29/NULL), the first rows have the highest average log fold change against the other clusters combined. This is not a ranking of how well a gene distinguishes two specific cell types. Schades does not rerank genes or assign cell identities.

## Query fields for agents

The agent extracts species, tissue, stage, and sex, then asks Schades to check them:

```sh
schades query --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female --assay "single cell"
```

`query` returns `ready: true` only when species and tissue are present and the species resolves in NCBI Taxonomy. Missing stage or sex produces a warning and `unknown` is allowed. Mixtures such as `--sex "male,female"` are preserved. Conflicting repeated values are rejected.

Then search with the same fields:

```sh
schades geo search "single cell" --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female --include-files
schades pubmed search --keyword "single cell" --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female
```

If that full combination returns zero matches, Schades drops sex, then stage, then tissue, and reports `matched_with` and `relaxed`. If nothing matches, it returns an empty result. The agent should still confirm organism, tissue, age, and sex with `schades geo view ACCESSION --details`.

## Literature search with cited context

```sh
schades pubmed literature --species "Drosophila melanogaster" --tissue gut --stage adult --sex female --keyword "cell atlas"
schades pubmed literature --pmid 31915294 --species "Drosophila melanogaster" --tissue gut --stage adult --sex female --cluster "ISC/EB"
```

`pubmed literature` takes structured fields from any caller and returns versioned JSON (`schema_version: "1"`). It searches PubMed, then checks the context against cited GEO sample metadata and supported study sample/cohort tables. Its match unit is a single sample/channel or a single published cohort row, not a combination of facts from different cohorts. Explicit links to the same unambiguous GSM can be reconciled, with conflicting values reported. Other prose and ambiguous tables stay available for review; a mention in the title or abstract is not verification.

- `attempts` lists the actual PubMed terms, sort order, returned and inspected counts, pagination, warnings and failures. Recognized aliases and indexing variants can widen candidate discovery without changing the context required for a match. `--limit` caps results per attempt (default 5), and `--offset` applies to each attempt. `--title` discovers candidates by title without requiring context terms to be indexed. A bounded search cannot establish that no suitable paper exists.
- `matches` names the PMIDs and cohort IDs verified at the most specific tier reached. When no inspected cohort matches, the workflow drops sex, then age/stage. It never drops species or tissue and never substitutes an atlas. `--pmid` bypasses discovery to check one paper at the same evidence tiers.
- `studies` keeps original citations, linked GEO accessions, update metadata, and the per-field `match`, `mismatch`, `unknown` or `conflicting` evidence. Broad or incomplete metadata does not establish exact equivalence (e.g. `gut` ≠ documented `midgut`, and `RNA-Seq` does not specify scRNA-seq versus snRNA-seq). Recognized age ranges must fully contain the documented sample range to match. For mixtures, partial overlap is not an exact match.
- `--evidence` embeds the paper's marker packet. `--cluster` filters its typed evidence by the exact published label and implies `--evidence`. Local `--article` and `--supplement` inputs require `--pmid`; any sample/cohort metadata found in them is marked review-only, since the files are user supplied. Citation links and source statuses remain available when an attachment is blocked.

This workflow never fetches GEO expression files, assigns cell types, or calls an LLM. Use the existing `pubmed search` for bibliographic queries where cited sample matching is not needed.

## Paper body

```sh
schades pubmed body --pmid 31915294
```

`pubmed body` returns the public full text for one PubMed ID. It uses PMC XML when the body is available, and the public PMC page when the publisher withholds XML full text. If no public body exists, `available` is false and `body_error` says why. This command does not fetch supplements or extract marker genes.

## Published marker evidence

```sh
schades pubmed markers --pmid 31915294 --cluster "ISC/EB"
schades pubmed markers --pmid 31915294 --cluster "ISC/EB" --article article.html \
  --supplement pnas.1916820117.sd02.xlsx --supplement pnas.1916820117.sd07.xlsx
```

`pubmed markers` returns a paper's evidence in one JSON response. It reads the PubMed abstract, structured PMC article text and inline tables, or public PMC HTML passages when structured full text is missing. It reads eligible attachments from [PMC's programmatic distribution services](https://pmc.ncbi.nlm.nih.gov/tools/developers/) and checks the linked [EMBL-EBI BioStudies](https://www.ebi.ac.uk/biostudies/) submission when PMC Cloud lacks readable tables. GEO accessions are pointers only: it does not fetch GEO files or known expression matrices.

- `passages` contains text with section paths, paragraph numbers and anchors where available. Phrases such as “and so forth” flag a passage as `partial`. Prose is kept for interpretation, not classified into marker lists by proximity.
- `clusters` separates explicitly labeled `identification_markers`, `enriched_genes`, and `statistical_markers`. Computed lists without gene-level statistics are separate. The original cells, sheet/table, row, column, and statistic strings are preserved. `--cluster` matches the whole published label, including case: `ISC/EB`, `ISC`, `EB`, and `ISCEB` are not merged. Contexts and sources stay separate.
- `review` contains tables without a supported, explicit label/marker schema. For example, a workbook sheet named `ISCEB` is available for inspection but is not assumed to be a result for `ISC/EB`. Use `--review-rows N` to change the preview size per table (default 200, or `0` for inventory only). This does not limit typed marker rows.
- `sources` lists what was read, unavailable, blocked, unsupported, or limited, with source URLs or local paths and SHA-256 digests of retrieved payloads. Missing sources or empty groups are not evidence that the paper lacks markers. `coverage: "partial"` means the packet is for evidence review, not an exhaustive marker extraction.

Supported supplements are XLSX, CSV and TSV, including those in table ZIPs. For files not distributed by PMC, repeat `--supplement PATH` with copies obtained from the publisher. Use `--article PATH` to replace the remote body with local JATS XML, saved PMC HTML, or UTF-8 text. All local files are marked `user_supplied` and are not independently verified against the PMID; embedded article IDs that conflict are rejected. PDFs are reported but not parsed.

## Source-verified marker claims

```sh
schades pubmed claims --pmid 31915294 --cluster "ISC/EB" --gene Dl
schades pubmed claims --pmid 35239393 --cluster "enteroendocrine cell" --kind curator_annotation_support
schades pubmed claims --pmid 37319212 --cluster "indirect flight muscle" --kind expression_change
```

`pubmed claims` returns a compact, versioned JSON index of individual claims across up to ten `--pmid` arguments. It reads supported sources without uploading prompts or downloading expression matrices. Filters for `--cluster` and `--gene` match the exact published label and symbol or recorded gene ID; `--tissue` only matches explicitly documented context. Use `--limit` (default 100, max 5000) and `--offset` to page through matching claims.

- Explicitly scoped source tables provide `identification_marker`, `enriched_gene`, `statistical_marker`, and `computed_marker` claims. Assignment and enrichment are never inferred from rank. Each claim provides a stable ID for the same source content and locator, plus a URL, source digest, and table cell, article passage, or JSON field.
- Versioned source bindings add reviewed coverage: Hung et al.'s Dataset S7 workbook binds its published labels to the correct tabs (e.g. `ISCEB` → `ISC/EB`); an unreviewed workbook version is not interpreted. Fly Cell Atlas ASAP gut records provide `curator_annotation_support` for the reviewed enteroendocrine category in both atlas variants; they are not publisher Table S2 or computed DRscDB ranks. The Aging Fly Cell Atlas binding verifies the two adjacent indirect-flight-muscle sentences before emitting the illustrative `expression_change` claims.
- When a cluster, gene or `--review-text` phrase is given, `studies[].review_passages` can return up to five cited passages matching all supplied terms. `--review-text` affects these passages only. This is literal matching, not verification of the claim, tissue, or comparison in the paragraph. Passages are never counted as claims.
- Coverage is deliberately partial. Unbound prose and worksheets remain inspectable through `pubmed markers`; an empty result is not proof of no evidence. The index does not discover, merge, or assign new cell identities.

## NCBI PubMed

```sh
schades pubmed search --name "Claire Hu" --limit 10
schades pubmed search --pmid 31915294
schades pubmed search --name "Claire Hu" --affiliation Harvard --limit 10
```

`pubmed search` looks up papers by author name, title, keyword, PubMed ID, abstract, journal, affiliation, MeSH term, DOI, or year. Combine flags to narrow the search. A multi-paper result includes the abstract, authors, journal, publication date, DOI, linked GEO accessions, and file URLs. `--limit` is 1–50 (default 10). Pass the returned `next_offset` as `--offset` to fetch the next page.

Title and keyword searches require their search terms in the title or PubMed text-word field, respectively, without requiring the terms to be adjacent. Common connective stopwords are omitted from multiword searches; keyword searches preserve capitalized terms. `entrez_term` and `query_translation` show what Schades sent and how PubMed interpreted it.

`pubmed search --pmid` is the one-paper lookup. It also returns the paper body, GEO sample details, and the contents of small metadata files such as metadata tables, the codebook, Series Matrix, and SOFT. Large data files such as count matrices stay as URLs. Nothing is saved to disk. A paper with no GEO deposit still returns its publication details and an empty `datasets` array.

## NCBI GEO

```sh
schades geo search "breast cancer" --organism "Homo sapiens" --limit 5
schades geo view GSE2034
schades geo files GSE2034
schades geo download GSE2034 --out data/GSE2034
```

- `search` discovers public GEO records by keyword, phrase, or [Entrez query](https://www.ncbi.nlm.nih.gov/geo/info/qqtutorial.html) and returns accessions and brief metadata. It searches Series (`GSE`) by default; `--type` can select `series`, `dataset`, `sample`, `platform`, or `all`. `--limit` is 1–50 (default 20). Pass the returned `next_offset` as `--offset` to fetch the next page. Search matches study metadata, not values inside expression matrices.
- `view` looks up an exact `GSE` (series), `GSM` (sample), `GPL` (platform), or `GDS` (curated dataset) accession using [NCBI GEO's Entrez interface](https://www.ncbi.nlm.nih.gov/geo/info/geo_paccess.html). For a Series, `--details` adds submitted study design, sample sources and characteristics, platforms, related database links, GEO lifecycle dates, and PubMed citations when available.
- `files` lists the published [GEO downloads](https://www.ncbi.nlm.nih.gov/geo/info/download.html) for the accession, with each filename, kind, and direct URL. Use `--file NAME` to inspect one exact file. For single-cell data, the actual counts, barcodes, and features may be supplementary files rather than the Series Matrix.
- `download` selects the Series Matrix when there is exactly one. Pass `--file NAME` once for one file, repeat it to select several, or pass `--all` for every file listed for that accession. `--all` does not follow linked sample or SRA records or extract archives. Files are saved as published, to a folder named after the accession unless `--out DIR` is supplied. A successful download can replace an older copy of the same file.

Each command writes one JSON object to stdout. Single-file downloads report `path` and `bytes`; batches report a `downloads` array. If a batch fails, it exits nonzero and keeps the files already completed. No login is needed for public records. Optional `NCBI_EMAIL` and `NCBI_API_KEY` environment variables are forwarded to NCBI only for metadata lookups. Run `schades --help` for command syntax.

### One-call discovery for agents

Use `--include-files` on `search` to get study metadata, exact filenames, file kinds, and direct URLs in one JSON response. If the accession is already known, use the same flag on `view`:

```sh
schades geo search "adult midgut single cell atlas" --organism "Drosophila melanogaster" --limit 3 --include-files
schades geo view GSE120537 --include-files
```

Look under `results[].files` for search, or top-level `files` for view. `files: []` means no public files were listed; `files_error` means the file lookup failed but the study metadata was returned. Use a small `--limit` to keep searches quick: each result needs its own file lookup. This flag returns links without transferring files or guessing which ones are counts. To save files locally, pass their exact names to `geo download --file NAME`, repeating `--file` for each one.

Single-cell example: GEO Series `GSE138266` has 22 samples, a Series Matrix, and a supplementary archive. To avoid downloading the full archive, choose any sample accession from the view and list or download just its files:

```sh
schades geo view GSE138266 --details
schades geo files GSE138266
schades geo files GSE138266 --file GSE138266_RAW.tar
schades geo download GSE138266 --file filelist.txt --out data/GSE138266
schades geo download GSM4104122 --all --out data/GSM4104122
schades geo download GSE138266 --all --out data/GSE138266
```

## Development and releases

Use Go 1.26 or newer. Run `go test ./...` to test the CLI and the installer for your platform. Run `go build .` to build for your machine.

Pushing a stable tag like `v0.13.0` runs the GitHub Actions tests on Ubuntu, macOS, and Windows. After they pass, the release job uses GitHub's built-in token to publish the installers, x64 and ARM64 binaries, and license notices to this repository's Releases.

`sh scripts/build-release.sh` builds the same assets locally in `dist/`. For a pinned release or a mirror, set `SCHADES_RELEASE_URL` to the base URL serving the binaries, such as `https://github.com/6namdang/schades/releases/download/v0.13.0`.

scHades is released under the [MIT License](LICENSE).
