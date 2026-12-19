# schades

`schades` prints `Hello, world!` and exits.

## Install

You need only `curl` and your system shell. No package manager, GitHub account, or administrator access is required.

### Ubuntu and macOS
```sh
curl -fsSL https://github.com/6namdang/schades-releases/releases/latest/download/install.sh -o install.sh &&
  sh install.sh && export PATH="$HOME/.local/bin:$PATH" && schades
```

Add `$HOME/.local/bin` to your shell's `PATH` permanently if it isn't already there.

### Windows PowerShell
```powershell
curl.exe -fsSL https://github.com/6namdang/schades-releases/releases/latest/download/install.ps1 -o install.ps1
if ($LASTEXITCODE -eq 0) {
    .\install.ps1
    schades
}
```

The installer adds `%LOCALAPPDATA%\schades\bin` to your user `PATH`. If PowerShell's `RemoteSigned` policy flags the downloaded script, review it and run `Unblock-File -LiteralPath .\install.ps1` before retrying.

You can also download the matching executable from [Releases](https://github.com/6namdang/schades-releases/releases). The `darwin` downloads are for macOS; `amd64` means x64.

## Development and releases

Use Go 1.26 or newer. Run `go test ./...` to test the CLI and the installer for your platform. Run `go build .` to build for your machine.

Pushing a stable version tag like `v0.3.1` runs the GitHub Actions tests on Ubuntu, macOS, and Windows, then publishes the installers and x64 and ARM64 binaries to `6namdang/schades-releases`. The public repository holds release downloads only; the source stays private.

For automated releases, set `SCHADES_RELEASE_TOKEN` in the private repository's Actions secrets. Use a fine-grained token with Contents read/write access to the downloads repository only. `sh scripts/build-release.sh` builds the same assets locally in `dist/`. For a mirror, set `SCHADES_RELEASE_URL` to the base URL that serves the binaries.
