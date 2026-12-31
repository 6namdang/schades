### Marker curation and evidence lookup

`schades curate` compares ranked marker lists across clusters and links matching genes to cited claims. Supply a CSV with `cluster,gene,rank,pct_in,pct_out`. Use `--fly-brain` for the bundled adult fly brain reference. The command leaves cell identity and anatomical interpretation to the reviewer.

```sh
schades curate --markers markers.csv --cluster C7 --fly-brain
schades flybase genes esg Dl klu
schades drscdb datasets --species Drosophila --tissue midgut
schades drscdb enrich --species Drosophila --gene esg --gene Dl --gene zfh2
```

- `flybase genes` links fly gene names, identifiers and Gene Ontology terms.
- `drscdb` searches published datasets, looks up single genes and tests gene lists for enrichment.
- Repeated HTTP 503 responses stop after three attempts and return exit status 3. Callers can continue with another source.

The bundled brain review runs offline. Online lookups send query terms to their respective services.

### Install or upgrade

No package manager, GitHub account, or administrator access is required.

**Ubuntu and macOS**

```sh
curl -fsSL https://github.com/6namdang/schades/releases/latest/download/install.sh -o install.sh &&
  sh install.sh && export PATH="$HOME/.local/bin:$PATH" && schades --help
```

**Windows PowerShell**

```powershell
curl.exe -fsSL https://github.com/6namdang/schades/releases/latest/download/install.ps1 -o install.ps1
if ($LASTEXITCODE -eq 0) {
    .\install.ps1
    schades --help
}
```

If PowerShell blocks the downloaded script, review it and run `Unblock-File -LiteralPath .\install.ps1` before retrying.

You can also download a binary below. `darwin` means macOS and `amd64` means x64.

See the [README](https://github.com/6namdang/schades#readme) for the tutorial and full command guide.
