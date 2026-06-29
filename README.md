# awsctx

`awsctx` is a Go CLI/TUI for managing AWS terminal contexts across clients, AWS accounts, and AWS CLI profiles.

It stores operational metadata in `~/.awsctx/` and keeps credentials in the official AWS CLI files:

- `~/.aws/config`
- `~/.aws/credentials`

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/alexribeiroio/aws-credentials-manager-cli/main/scripts/install.sh | sh
```

For development:

```bash
go run ./cmd/awsctx --help
```

## Core Commands

```bash
awsctx scan
awsctx import
awsctx clients add acme --name "ACME"
awsctx accounts add --client acme --alias prod --profile acme-prod --auth-type sso --region us-east-1
awsctx login acme prod
eval "$(awsctx use acme prod --shell bash)"
awsctx exec acme prod -- aws sts get-caller-identity
awsctx tui
```

## TUI

The TUI is the recommended day-to-day interface:

```bash
awsctx tui
```

Main actions:

- `enter`: open selected client accounts or selected account actions.
- `c`: create/edit client through a step-by-step flow.
- `a`: create a new AWS account and AWS CLI profile through the account wizard.
- `e`: edit selected metadata through a guided flow.
- `x`: remove selected metadata with typed confirmation.
- `s`: scan AWS CLI files.
- `i`: import existing AWS CLI profiles into a client.
- `p`: show profiles and SSO sessions.
- `d`: run diagnostics.
- `g`: generate agent instructions.
- `r`: refresh account validation status.

Account actions opened with `enter` include opening a connected terminal subshell, printing shell exports for the current shell, validation, SSO login, static key reconfiguration, command execution, metadata edit, and metadata removal. Account validation runs in the background when account lists are opened or refreshed; failed accounts are rendered in red, and pending checks are marked with `...`.

For SSO account creation, the wizard can reuse or create an `sso-session`, trigger AWS SSO login when needed, list visible IAM Identity Center accounts, list roles for the selected account, and then suggest the AWS CLI profile name.

Large lists and command results stay inside the TUI viewport. Use `pgup`, `pgdown`, `home`, and `end` to scroll when content does not fit on screen.

## Agent Instructions

Generate instructions for all supported agents:

```bash
awsctx skill generate --yes
```

Generate for one agent in the current project:

```bash
awsctx skill generate --agent codex --scope project --yes
```

Supported agents: `agents`, `codex`, `claude-code`, `opencode`, `kiro`, `gemini`, and `antigravity`.

## Safety

- SQLite stores metadata only, never AWS secrets.
- Programmatic credentials remain in `~/.aws/credentials`.
- Every write to AWS files creates a backup under `~/.awsctx/backups/aws/`.
- Backups are written with restricted permissions because credentials may contain secrets.
