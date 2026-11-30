# ESAP CLI for Humans and AI Agents

`esap` is the command-line interface to the Enable Security Attack Platform (ESAP). It lets humans and AI agents use the API and install project-specific Agent Skills.

## Install manually with Go

Use Go 1.27, or Go 1.21+ with automatic toolchain downloads enabled:

```sh
go install github.com/EnableSecurity/esap-cli/cmd/esap@main
esap about
```

Go installs the executable into `GOBIN`, or `$(go env GOPATH)/bin` when `GOBIN` is unset. Add that directory to your PATH if `esap` is not found (`esap.exe` on Windows).

Run `esap update check` to check for a newer commit. If it reports `Update available: true`, rerun `go install github.com/EnableSecurity/esap-cli/cmd/esap@main`, then run `esap about` and `esap update check` again. A failed check reports an error; it does not mean the installed version is current. For SHA/time verification before replacing an installed binary, use the agent workflow below.

## Install or update with an AI coding agent (recommended)

1. Have Go or Docker available (Docker Desktop in Linux-container mode on Windows). No Git checkout is required.
2. Copy the prompt below into your AI coding agent (Claude Code, Codex, Kiro, etc.). Use the same prompt later to check for updates.
3. If the agent cannot write to a directory on your `PATH`, follow its copy/PATH instructions. After installation, run `esap about` to check the installed version.

```text
Install or update esap from github.com/EnableSecurity/esap-cli on this computer.

1. Support Windows, macOS or Linux on amd64 or arm64. Detect the host OS and architecture, not the Docker container's. Stop and explain if unsupported. On Windows use PowerShell paths/commands and the .exe binary.
2. If `esap` is installed, run `esap update check -o json` to compare its ref and timestamp with GitHub's main commit. Only on exit status 0, parse the JSON from stdout; if it says the ref and timestamp match, do nothing. On a nonzero exit, read the error on stderr: stdout is not a JSON result, and the update status is unknown, not current. If the check failed or this is a first install, get the SHA and committer date directly from https://api.github.com/repos/EnableSecurity/esap-cli/commits/main (`sha` and `commit.committer.date`); stop if GitHub cannot provide both. `esap version` reports the API version, not this CLI.
3. With suitable local Go, or the official golang:1.27 Docker image if Go is unavailable or unsuitable, resolve the main branch with:
   go list -m -json github.com/EnableSecurity/esap-cli@main
   Check its Version, Origin.Hash, and Time against the GitHub SHA and committer date. If they differ or cannot be verified, stop: the Go module proxy may not have caught up yet. Do not install an older ref.
4. Build that exact resolved Version into a temporary output directory with:
   go install github.com/EnableSecurity/esap-cli/cmd/esap@VERSION
   Replace VERSION with the resolved version.
   - Local Go: set GOBIN to the temporary directory (allow the Go toolchain to download the required version if needed).
   - Docker: use the official Linux Go image (Docker Desktop must be in Linux-container mode on Windows). Mount only the temporary output directory and do not pass credentials into the container. On macOS/Linux run as the current user; on Windows use Docker Desktop's bind-mount permissions, not Unix uid/gid commands. Set GOPATH to the mount, keep GOMODCACHE and GOCACHE in the container, and set GOOS and GOARCH to the host platform with CGO_ENABLED=0. Leave GOBIN unset: Go puts cross-compiled binaries under $GOPATH/bin/GOOS_GOARCH/ and refuses cross-compilation if GOBIN is set. On Windows the output is esap.exe.
5. Run the built binary and confirm `esap about` reports VERSION. If it does not match exactly, STOP without installing or copying it; `go version -m` is not a substitute for this check. Also confirm its `esap update check -o json` reports the GitHub SHA and timestamp as current. If not, stop.
6. Only then install it into a writable directory already on PATH. Never replace an unrelated binary or use administrator privileges/sudo without asking. If no PATH directory is writable, keep the built file and give me exact copy and user-PATH instructions instead (PowerShell on Windows). Verify that the executable resolved from PATH reports VERSION; on Windows check with `Get-Command esap` and `esap about`.
```

An installed CLI can check without Go or Docker: run `esap update check -o json`. It compares the installed reference and timestamp directly with GitHub `main`, but does not install anything. Exit status 0 produces a JSON result on stdout; a failed check exits nonzero, writes an error to stderr, and produces no JSON result. Treat failure as unknown, not current. Go's module tooling handles source and dependency downloads; no ZIP, Git checkout, Makefile, or vendored dependencies are required.

## Authentication

In Bash or Zsh, create a local `.env` file in an editor with your project credentials:

```bash
export ESAP_TOKEN="esap_your_token"
export ESAP_MEMBER="MEMBER"
export ESAP_PROJECT="PROJECT"
```

The file is ignored by Git but contains a plaintext token. Restrict its permissions and only source files you trust:

```bash
chmod 600 .env
source ./.env
esap auth
```

In PowerShell, set the variables for your current session instead:

```powershell
$env:ESAP_TOKEN = "esap_your_token"
$env:ESAP_MEMBER = "MEMBER"
$env:ESAP_PROJECT = "PROJECT"
esap auth
```

`esap auth` checks your settings and prints setup instructions if authentication fails. For automation, inject `ESAP_TOKEN` from a secret manager rather than storing it in a file.

## Examples

```bash
esap version
esap update check -o json
esap projects -o json
esap --member MEMBER --project PROJECT modules list -o json
esap modules get MODULE_ID -o json
esap modules run MODULE_ID --param target=192.0.2.10 -o json
esap runs peek --decode-data
esap runs watch --decode-data
esap runs list MODULE_ID -o json
esap runs get MODULE_ID RUN_ID -o json
esap schedules add MODULE_ID --schedule '*/15 * * * *' --param target=192.0.2.10 -o json
```

API key management is not exposed by this CLI.

## Project Agent Skill

Customers need only this CLI. Install the latest published Agent Skill for the authenticated project directly from the Enable Security Attack Platform:

```bash
esap agent setup
```

By default, the command installs into `~/.agents/skills`. Set the exact skill installation directory with `--target`, for example `--target ~/.claude/skills`.

The download is authenticated with `ESAP_TOKEN` and scoped by `ESAP_MEMBER` and `ESAP_PROJECT`. Every run downloads and installs the latest online skill. The CLI validates the archive and refuses to replace an unrelated directory. Existing installations without the CLI ownership marker must be removed manually before reinstalling.

## License and Contributions

Copyright 2026 Enable Security GmbH. All rights reserved.

The source is available under the [PolyForm Internal Use License 1.0.0](LICENSE). It may be used and modified for internal business purposes, but it may not be distributed.

This repository is published for source availability. External contributions and pull requests are not accepted.
