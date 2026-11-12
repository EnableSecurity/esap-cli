# ESAP CLI

`esap` is a Go CLI for the Enable Security Attack Platform (ESAP) API.

## Install

```bash
go install github.com/EnableSecurity/esap-cli/cmd/esap@latest
```

## Build

```bash
go build -o esap ./cmd/esap
```

## Authentication

Authenticate with a project-scoped bearer token set through environment variables:

```bash
export ESAP_BASE_URL="https://www.attackplatform.io"
export ESAP_TOKEN="esap_your_token"
export ESAP_MEMBER="MEMBER"
export ESAP_PROJECT="PROJECT"
```

You can also pass credentials and project scope as flags:

```bash
esap --token esap_your_token --member MEMBER --project PROJECT projects
```

Check that the required settings are present and accepted by the configured project:

```bash
esap auth
```

The command prints setup instructions when settings are missing or the authentication check fails.

## Examples

```bash
esap version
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

The download is authenticated with `ESAP_TOKEN` and scoped by `ESAP_MEMBER` and `ESAP_PROJECT`. Every run downloads and installs the latest online skill. The CLI validates the archive and refuses to replace an unrelated directory.

## License and Contributions

Copyright 2026 Enable Security GmbH. All rights reserved.

The source is available under the [PolyForm Internal Use License 1.0.0](LICENSE). It may be used and modified for internal business purposes, but it may not be distributed.

This repository is published for source availability. External contributions and pull requests are not accepted.
