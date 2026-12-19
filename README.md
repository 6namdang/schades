# schades

Scaffold a Next.js project locally, then push the commits you choose to GitHub. Run `schades` from a terminal or ask Claude Code or Cursor to run it. No MCP setup, hosted service, or npm registry account is required.

## Install

Requires Node.js 22.13 or newer and Git 2.28 or newer. The GitHub CLI (`gh`) is required only to create a remote with `schades push --create`, or if you choose to use it to configure GitHub credentials.

Install directly from GitHub:

```sh
npm install --global "git+https://github.com/6namdang/schades.git#v0.1.0"
schades --help
```

You need read access to the repository. If you have access but HTTPS Git authentication is not yet configured, run `gh auth login --git-protocol https` and `gh auth setup-git` first, or use your existing Git credential helper. On Windows PowerShell, use `npm.cmd` and `schades.cmd` if your execution policy blocks PowerShell shims.

## Start a project

```sh
schades init schades
cd schades
```

`init` creates a new directory, scaffolds a TypeScript Next.js app with the official `create-next-app` CLI, installs its dependencies, and starts an empty local Git repo on `main`. Review or edit the generated files, then commit them:

```sh
git add .
git commit -m "Initial commit"
schades push --create YOUR-GITHUB-OWNER/schades
```

Replace `YOUR-GITHUB-OWNER` with your GitHub user or organization. Use an unused repository name. `--create` requires `gh auth login` and creates a **private** GitHub repo. The example uses `schades` as the local app name; if your account already has a GitHub repo called `schades`, use another unused remote name or owner.

For any existing repo with an `origin` remote, set up Git credentials for that remote and run:

```sh
schades push
```

This pushes the checked-out branch to the same branch name on `origin`, sets its upstream, and never stages, commits, or force-pushes files. If GitHub creation succeeds but the push fails, fix the Git error and rerun `schades push`.

## Use with Claude Code or Cursor

Make sure the agent's terminal can run `schades --help`. Then ask it to run `schades init schades` in the desired parent directory. When ready to push, ask it to run `schades push` from the repository. These commands use the same local tools and credentials as your terminal.

## Development

```sh
npm ci
npm test
```
