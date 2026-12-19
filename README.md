# schades

`schades` prints `Hello, world!` and exits.

## Install

Requires Node.js 22.13 or newer, Git, and read access to this private GitHub repository.

```sh
npm install --global "git+https://github.com/6namdang/schades.git#v0.2.0"
schades
```

If GitHub authentication isn't configured, use your Git credential helper or run `gh auth login --git-protocol https` and `gh auth setup-git`. On Windows PowerShell, use `npm.cmd` and `schades.cmd` if your execution policy blocks PowerShell shims.

## Development

```sh
npm test
```
