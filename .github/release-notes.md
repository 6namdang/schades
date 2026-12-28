### New: FlyBase

`schades flybase` calls the official [FlyBase MCP server](https://github.com/FlyBase/flybase-mcp) from any shell. It covers gene reports, expression, orthologs, stocks, alleles, interactions, ontology terms, sequences, and BLAST. No login, API key, or MCP client is required.

```sh
schades flybase tools
schades flybase call validate_ids --arg ids=esg --arg ids=Dl --arg ids=klu
schades flybase call get_report --arg id=esg --arg sections=flycellatlas
```

- `flybase tools` lists the live tools; `flybase tools NAME` shows one tool's arguments
- `flybase call` encodes `--arg NAME=VALUE` using the tool's own schema; repeat a name to pass a list
- `--args-file PATH` reads arguments from a JSON file, for long gene lists
- Tool errors, including ambiguous gene symbols in a report lookup, exit nonzero with FlyBase's message

Arguments are sent to FlyBase, including any sequence submitted to BLAST.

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

You can also download a binary below. `darwin` means macOS; `amd64` means x64.

See the [README](https://github.com/6namdang/schades#readme) for the tutorial and full command guide.
