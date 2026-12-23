scHades is now [open source under the MIT License](https://github.com/6namdang/schades/blob/main/LICENSE). This release is the first published directly from the source repository.

- `pubmed literature` searches by biological context and reports which fields are supported by cited cohort evidence.
- `pubmed markers` retrieves article passages and supplement evidence with source coverage.
- `pubmed claims` returns source-verified gene claims in versioned JSON, keeping assignment, statistical evidence, and review passages separate.
- Grouped FlyRNAi searches retain candidates with unknown stage and list matching Fly Cell Atlas references separately.

Install `schades` with `curl` and your system shell. No package manager, GitHub account, or administrator access is required.

### Ubuntu and macOS
```sh
curl -fsSL https://github.com/6namdang/schades/releases/latest/download/install.sh -o install.sh &&
  sh install.sh && export PATH="$HOME/.local/bin:$PATH" && schades --help
```

Add `$HOME/.local/bin` to your shell's `PATH` permanently if it isn't already there.

### Windows PowerShell
```powershell
curl.exe -fsSL https://github.com/6namdang/schades/releases/latest/download/install.ps1 -o install.ps1
if ($LASTEXITCODE -eq 0) {
    .\install.ps1
    schades --help
}
```

The installer adds `%LOCALAPPDATA%\schades\bin` to your user `PATH`. If PowerShell's `RemoteSigned` policy flags the downloaded script, review it and run `Unblock-File -LiteralPath .\install.ps1` before retrying.

You can also download the executable for your platform directly from the assets below. `darwin` means macOS; `amd64` means x64.

### Agent smoke test
```sh
schades pubmed claims --pmid 31915294 --cluster "ISC/EB" --gene Dl
```

See the [README](https://github.com/6namdang/schades#use-from-an-agent) for more examples. Older releases remain available in the [legacy downloads repository](https://github.com/6namdang/schades-releases/releases).

### Check extracted sample fields
```sh
schades query --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female
schades geo search "single cell" --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female --include-files
```

New in v0.9.0: `query` checks agent-extracted species, tissue, stage, and sex. GEO and PubMed search accept the same fields. If the full combination returns zero matches, search drops sex, then stage, then tissue, and reports what it used.

### Read a paper body
```sh
schades pubmed body --pmid 31915294
```

New in v0.10.0: `pubmed body` returns the public full text for one PMID. The abstract alone is not treated as the paper body.

New in v0.11.0: `pubmed search --pmid` returns the paper body, GEO sample details, and small metadata file contents in one result. Multi-paper searches stay abstract plus GEO file URLs.

### Retrieve FlyRNAi marker lists
```sh
schades flyrnai markers --species "Drosophila melanogaster" --tissue midgut --stage adult --sex female --cell-type ISC/EB --top 10
schades flyrnai markers 127 --cell-type "intestinal stem cell" --top 10
```

New in v0.12.0: `flyrnai markers` returns precomputed DRscDB marker tables. Search by species and tissue, drop sex then stage, and fall back to the Fly Cell Atlas only for Drosophila when no specific study remains.

### Search NCBI PubMed
```sh
schades pubmed search --name "Claire Hu" --limit 10
schades pubmed search --pmid 31915294
```

New in v0.8.0: `pubmed search` returns complete paper records, including abstract, authors, journal, date, linked GEO accessions, and file lists. Use `--limit` and `--offset` to page through matches.

### Pull NCBI GEO data
```sh
schades geo search "adult midgut single cell atlas" --limit 3 --include-files
schades geo search "breast cancer" --organism "Homo sapiens" --limit 5
schades geo view GSE2034
schades geo files GSE2034
schades geo download GSE2034 --out data/GSE2034
```

New in v0.7.0: add `--include-files` to `geo search` or `geo view` to get study metadata, exact filenames, and direct URLs in one JSON response. A file lookup failure is reported as `files_error` without dropping the study. Use `geo download` to save files locally.

Each command returns JSON. Use `next_offset` from a search result as `--offset` to fetch the next page. Use `--file NAME` to download a specific file listed by `geo files`, including submitter-provided single-cell matrices.

For a single-cell Series like `GSE138266`, use `geo view GSE138266 --details` for cohort design, sample sources, platforms, and citations. Repeat `--file NAME` to download selected files, or use `geo download GSE138266 --all` for all files GEO lists for that Series. Use a `GSM` accession for one sample's files.
