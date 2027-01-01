<p align="center">
  <img src="logo.png" alt="Clerk logo" width="170" />
</p>

<h1 align="center">Clerk</h1>
<table align="center"><tr><td>
<strong>clerk</strong> · <em>from Late Latin <em>clericus</em></em><br>
a man of the Church, and so, for centuries, the one who could read and write and kept the records.
</td></tr></table>
<p align="center"><strong>Tool for managing secrets in AWS Parameter Store with an interactive terminal UI</strong></p>

<p align="center">
  <a href="https://github.com/yachiko/clerk/actions/workflows/ci.yml"><img src="https://github.com/yachiko/clerk/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/yachiko/clerk/releases"><img src="https://img.shields.io/github/v/release/yachiko/clerk" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/yachiko/clerk" alt="License"></a>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/yachiko/clerk" alt="Go version"></a>
</p>

--- 

## Features

- **Put**: Create or update secrets with tags and encryption
- **Get**: Retrieve secrets with version support and masking
- **Delete**: Remove secrets with confirmation
- **List**: List secrets with glob pattern filtering and sorting
- **Copy/Move**: Duplicate or relocate secrets
- **Browse**: Interactive k9s-style terminal UI for exploring and managing secrets
- **Cache**: Local caching for fast browsing and searching
- **Config**: Configuration management for profiles and preferences

## Installation

### Homebrew (macOS / Linux)

```sh
brew install --cask yachiko/tap/clerk
```

### Using Go

```sh
go install github.com/yachiko/clerk/cmd/clerk@latest
```

### From Binary

Download the latest release from the [releases page](https://github.com/yachiko/clerk/releases).

```sh
# Linux/macOS
tar -xzf clerk-linux-amd64.tar.gz
sudo mv clerk-linux-amd64 /usr/local/bin/clerk
```

### From Source

```sh
git clone https://github.com/yachiko/clerk.git
cd clerk
make install
```

## Quick Start

```bash
# Configure AWS credentials (if not already done)
export AWS_PROFILE=myprofile
export AWS_REGION=us-east-1

# Or use clerk config
clerk config set profile myprofile
clerk config set region us-east-1

# Create a secret
clerk put "/dev/db_password" --stdin --tags "env=dev,team=backend" < ./db-password.txt

# Get a secret
clerk get "/dev/db_password"

# List secrets
clerk list "/dev/*"

# Browse interactively
clerk browse
```

### Backends

Clerk uses AWS Systems Manager Parameter Store by default. Pass
`--backend secretsmanager` to read AWS Secrets Manager secrets with `get`,
`list`, `refresh`, or `browse`. This initial backend is read-only: `put`,
`delete`, `cp`, and `mv` are rejected before any AWS write is attempted.

```bash
clerk get my-secret --backend secretsmanager --stage AWSCURRENT
clerk get my-secret --backend secretsmanager --version-id 1234abcd
clerk list --backend secretsmanager
```

`--stage` and `--version-id` are mutually exclusive. `SecretBinary` values
are emitted as base64 (including `--value`) and are never copied to the
clipboard or opened in an editor. Cache files are separated by backend and
only contain metadata, never secret values.

## Commands

### Data Commands

| Command  | Description                 | Usage                                      |
| -------- | --------------------------- | ------------------------------------------ |
| `put`    | Create or update a secret   | `clerk put <name> [value] [--file path\|--stdin]` |
| `get`    | Retrieve a secret value     | `clerk get <name[@version]> [flags]`     |
| `delete` | Delete a secret             | `clerk delete <name> [flags]`             |
| `list`   | List secrets with filtering | `clerk list [path] [flags]`               |
| `cp`     | Copy a secret to a new path | `clerk cp <src> <dst> [flags]`            |
| `mv`     | Move/rename a secret        | `clerk mv <src> <dst> [flags]`            |
| `browse` | Interactive terminal UI     | `clerk browse [flags]`                    |
| `refresh`| Refresh the local cache     | `clerk refresh [flags]`                   |

### Management Commands

| Command     | Description              | Usage                           |
| ----------- | ------------------------ | ------------------------------- |
| `config`    | Manage configuration     | `clerk config <get\|set\|show>` |
| `completion`| Generate shell completions | `clerk completion <shell>`      |
| `version`   | Show version information | `clerk version`                 |

## Configuration

Configuration is stored in `~/.clerk/config.json`.

### Available Settings

| Option              | Default               | Description                                          |
| ------------------- | --------------------- | ---------------------------------------------------- |
| `region`            | `""` (SDK resolution) | Region when the environment sets none                                       |
| `profile`           | `""` (SDK default)    | Profile when `AWS_PROFILE` is unset; empty uses standard SDK credential chain |
| `cache_ttl`         | `3h`                  | Cache time-to-live                                   |
| `clipboard_timeout` | `60s`                 | Clear clipboard after duration                       |
| `default_type`      | `SecureString`        | Default parameter type                               |
| `default_sort`      | `name`                | Default sort order                                   |
| `parallel_fetches`  | `10`                  | Concurrent API calls for refresh (1–50)               |
| `describe_page_size` | `50`                | Metadata page size (1–50)                             |
| `describe_max_items` | `0`                 | Refresh inventory cap; 0 means unlimited              |
| `describe_version_batch_size` | `10`       | History value batch size                             |
| `decrypt_by_default` | `false`             | Retrieve plaintext automatically in detail view       |
| `browse_auto_refresh` | `true`             | Refresh stale metadata when browse starts             |
| `browse_refresh_cooldown` | `5m`           | Minimum age for startup refresh                       |
| `search_slash_prefix` | `true`             | Start interactive search with `/`                     |

Cache files live under `~/.clerk/cache/<account-id>/`; SSM uses
`<region>.json` and Secrets Manager uses `<region>.secretsmanager.json`.
They are separate per AWS account, region, and backend, so same-named values
cannot collide. The location isn't user-configurable.

Region and profile are each resolved in this order, first match wins:

1. Command-line flag (`--region`, `--profile`)
2. Environment (`AWS_REGION` or `AWS_DEFAULT_REGION`; `AWS_PROFILE`)
3. Value saved in Clerk's config (`region`, `profile`)
4. AWS shared configuration (the region of the selected profile; the `default` profile)

Earlier versions let values saved in Clerk's config override the environment.

Exported credentials (`AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY`, with
`AWS_SESSION_TOKEN` for assumed roles) replace the credentials of the selected
profile, while the region and other settings still come from that profile. The
same applies to web identity (`AWS_WEB_IDENTITY_TOKEN_FILE` with `AWS_ROLE_ARN`),
which is used when no keys are exported. Only `--profile` overrides these.
Container credentials (`AWS_CONTAINER_CREDENTIALS_*`) are used only when the
selected profile has no credentials of its own. With no profile selected, the
standard AWS credential chain applies, including roles. Clerk reports an error
if no region can be resolved. Confirm the resolved account and region before
mutations; `--verbose` prints them to stderr with the caller ARN, backend, and
credential source.

Duration fields accept strings such as `3h` and legacy numeric nanoseconds;
configuration saves use strings. Negative durations and invalid concurrency or
pagination values are rejected. `cache_path` is deprecated and does not change
the account/region cache location.

### Example Config

```json
{
  "region": "us-east-1",
  "profile": "production",
  "cache_ttl": "3h0m0s",
  "clipboard_timeout": "60s",
  "default_type": "SecureString",
  "default_sort": "name",
  "parallel_fetches": 10
}
```

## Browse Mode

The browse mode provides an interactive terminal UI similar to k9s for Kubernetes.

Detail browsing starts masked by default. Reveal or copy explicitly retrieves a
value; older versions are loaded on demand. Closing detail drops retained value
references without promising physical memory erasure. Editors return through the
terminal UI lifecycle, preserve bytes, skip unchanged saves, and reject detected
concurrent updates.

Startup requires online AWS identity resolution. Cached fallback after a refresh
failure is visibly stale; offline startup without verified account identity is
unsupported. Automatic refresh is a startup freshness check, not a periodic monitor.

### Keyboard Shortcuts

| Key            | Action                               |
| -------------- | ------------------------------------ |
| `↑/↓` or `j/k` | Navigate up/down                     |
| `PgUp/PgDn`    | Move page up/down                    |
| `Home/End`     | Jump to first/last                   |
| `d` or `Enter` | Describe secret (show details)       |
| `c`            | Copy value to clipboard              |
| `e`            | Edit in $EDITOR                      |
| `Delete`       | Delete (with confirmation)           |
| `/`            | Search/filter                        |
| `t`            | Toggle tree/flat view                |
| `Space`        | Expand/collapse (tree view)          |
| `x`            | Toggle value masking (describe view) |
| `Esc`          | Back/cancel                          |
| `q`            | Quit                                 |

## Examples

### Create Secrets

```bash
# Create a secret, entering the value at a hidden prompt
clerk put "/app/api_key"

# Create a simple string secret
clerk put "/app/api_key" "sk_live_abc123"

# Create from file content
clerk put "/app/certificate" --file ./certs/cert.pem

# Replace an existing secret without confirmation
clerk put "/app/api_key" "sk_live_def456" --overwrite

# Create with tags
clerk put "/prod/db/password" "pass123" --tags "env=prod,team=backend,criticality=high"

# Create as StringList
clerk put "/app/allowed_hosts" "host1.com,host2.com,host3.com" --type StringList

# Create with specific KMS key
clerk put "/secure/secret" "value" --kms-key-id alias/my-key
```

Positional values are always literal, including text equal to an existing filename.
Use `--file` to read a file or `--stdin` to read standard input; these modes preserve
leading/trailing whitespace and newlines exactly. Missing files fail. This replaces
the old implicit filename detection and trimming behavior.

For secrets, prefer the prompt, `--file` or `--stdin` over a positional value, which
ends up in the shell history and the process list. With only a name, `put` asks for
the value twice at the terminal without showing it. The prompt takes a single line of
up to 1000 bytes; without a terminal, a value, `--file` or `--stdin` is required.

If the parameter already exists, `put` shows its type, version, account and region
and asks before replacing it. Pass `--overwrite` to skip the question. Without a
terminal, with `--stdin` or with `--output json`, `put` cannot ask and fails unless
`--overwrite` is given.

### Retrieve Secrets

```bash
# Get latest version
clerk get "/app/api_key"

# Get specific version
clerk get "/app/api_key@2"

# Get masked value
clerk get "/app/api_key" --mask

# Get only the value (for scripts)
clerk get "/app/api_key" --value

# Get as JSON
clerk get "/app/api_key" --output json
```

`get --value` emits raw bytes without adding a newline, allowing file/stdin
round trips. Raw output can contain terminal controls; redirect it to a file or
pipe when displaying untrusted values. Human detail output escapes unsafe controls;
JSON uses JSON escaping. Masked values use a fixed mask without revealing length
or fragments.

### List and Filter

```bash
# List all secrets
clerk list

# List under specific path
clerk list "/prod/*"

# List nested path
clerk list "/*/database/*"

# List sorted by modification date
clerk list "/dev/*" --sort modified

# List with tags
clerk list --tags
```

Listing and cache matching are case-sensitive. `*` crosses `/`, so
`/*/database/*` matches nested paths; a name without `*` is exact. Use `/dev/*`
for a hierarchy and `/` for all names, including flat parameter names. Character
classes and backslash escapes are unsupported and produce an error. Interactive
search also supports substring matching.

Inventory uses metadata APIs without retrieving values or history. `--tags`
requests tag enrichment and shows unavailable tags separately from an empty set.
A capped refresh is incomplete and preserves previously known unseen entries;
it cannot establish that those parameters have been deleted.

### Copy and Move

```bash
# Copy secret to new location
clerk cp "/dev/api_key" "/staging/api_key"

# Move (rename) secret
clerk mv "/old/path/secret" "/new/path/secret"
```

Transfers create destinations by default. Use `--overwrite` to deliberately replace
an existing target. Moves require confirmation; scripts must pass `--force`,
independently of output format. Copy/move decrypt and verify the destination and
preserve supported type, KMS key, tier, description, allowed pattern, policies, and
tags. Tag updates merge supplied keys; omitted keys remain unchanged.

A transfer copies the current value and supported metadata; it does not copy
labels or version history. A move deletes source history when the source is deleted.
If a step fails after a destination write, Clerk retains the destination and reports
the partial result. Inspect both resources before retrying. A source-delete timeout
may have completed remotely. The source version check reduces concurrent-update
risk but SSM read/check/delete and editor read/check/write are not atomic.

## Shell Completion

Enable auto-completion in your shell:

```bash
# Bash
clerk completion bash > /etc/bash_completion.d/clerk

# Zsh
clerk completion zsh > "${fpath[1]}/_clerk"

# Fish
clerk completion fish > ~/.config/fish/completions/clerk.fish

# Load in current session
source <(clerk completion bash)
```

## Security

- **Secret values are never cached** - Only metadata is cached locally
- **Clipboard cleanup** - Expiry and normal UI shutdown clear the last Clerk-owned value only when clipboard contents still match; ownership checks are best effort and do not clear external clipboard history.
- **Editor files** - Editing uses private temporary storage with restrictive permissions and best-effort cleanup. Abrupt termination, editor-managed backups elsewhere, and physical erasure on SSD/COW filesystems are outside that guarantee.
- **Standard AWS auth** - Uses AWS SDK v2 with standard credential chain
- **Encryption support** - Full support for SecureString parameters with KMS

## Requirements

- AWS credentials configured (environment, config file, or IAM role)
- Appropriate IAM permissions for SSM Parameter Store

### IAM policy examples

Replace the example region `eu-west-1`, account `123456789012`, parameter prefix
`app/`, and KMS key ID with your own scope. These policies are additive: choose
inventory, add the reader policy for values, and add the writer policy for mutations.
Clerk resolves the account with `sts:GetCallerIdentity`; that operation does not
require an identity-policy grant. The examples have not been exercised in a live
account; validate them with your key policy and an intentionally denied resource
before deployment.

Inventory (`DescribeParameters` requires account-wide resource scope):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": "ssm:DescribeParameters",
      "Resource": "*"
    },
    {
      "Effect": "Allow",
      "Action": "ssm:ListTagsForResource",
      "Resource": "arn:aws:ssm:eu-west-1:123456789012:parameter/app/*"
    }
  ]
}
```

Tag lookup is needed for enriched inventory and transfers. Plain metadata listing
does not require it. `DescribeParameters` exposes metadata across the selected
account and region; a parameter prefix in Clerk is a filter, not an IAM boundary.

Value reader (including explicit history access):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["ssm:GetParameter", "ssm:GetParameters", "ssm:GetParameterHistory"],
      "Resource": "arn:aws:ssm:eu-west-1:123456789012:parameter/app/*"
    },
    {
      "Effect": "Allow",
      "Action": "kms:Decrypt",
      "Resource": "arn:aws:kms:eu-west-1:123456789012:key/11111111-2222-3333-4444-555555555555",
      "Condition": {
        "StringEquals": {"kms:ViaService": "ssm.eu-west-1.amazonaws.com"}
      }
    }
  ]
}
```

Writer (also requires reader permissions for transfer verification and edits):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": [
        "ssm:PutParameter", "ssm:DeleteParameter",
        "ssm:AddTagsToResource", "ssm:RemoveTagsFromResource",
        "ssm:LabelParameterVersion", "ssm:UnlabelParameterVersion"
      ],
      "Resource": "arn:aws:ssm:eu-west-1:123456789012:parameter/app/*"
    },
    {
      "Effect": "Allow",
      "Action": ["kms:Encrypt", "kms:GenerateDataKey"],
      "Resource": "arn:aws:kms:eu-west-1:123456789012:key/11111111-2222-3333-4444-555555555555",
      "Condition": {
        "StringEquals": {"kms:ViaService": "ssm.eu-west-1.amazonaws.com"}
      }
    }
  ]
}
```

Standard secure writes use `kms:Encrypt`; advanced secure writes use
`kms:GenerateDataKey`. Access also depends on the KMS key policy. See
[AWS Parameter Store KMS permissions](https://docs.aws.amazon.com/systems-manager/latest/userguide/secure-string-parameter-kms-encryption.html).
The exact `kms:ViaService` endpoint deliberately uses `StringEquals`; wildcard
patterns require `StringLike`, as documented in
[IAM condition operators](https://docs.aws.amazon.com/IAM/latest/UserGuide/reference_policies_elements_condition_operators.html).

## Building

### Development Build

```bash
make dev
```

### Production Build

```bash
make build
```

### Cross-Compile for Multiple Platforms

```bash
make release
```

This creates binaries for:
- Linux (amd64, arm64)
- macOS (amd64, arm64)
- Windows (amd64, arm64)

## Testing

### Run Unit Tests

```bash
make test-unit
```

### Run with Coverage

```bash
make coverage
```

### Run Integration Tests (requires Docker)

```bash
make test-integration
```

### Run All Tests

```bash
make test-all
```

## Development

### Project Structure

```
clerk/
├── cmd/clerk/          # CLI entry point
├── internal/
│   ├── aws/           # AWS SSM client
│   ├── cache/         # Local caching
│   ├── cli/           # Command implementations
│   ├── config/        # Configuration management
│   ├── testutil/      # Testing utilities
│   ├── ui/            # Terminal UI
│   └── util/          # Helper utilities
├── tasks/             # Task definitions
├── Makefile           # Build automation
└── README.md          # This file
```

### Code Style

Code follows [idiomatic Go](https://go.dev/doc/effective_go) practices and is formatted with `gofmt`.

```bash
# Format code
make fmt

# Check formatting
make fmt-check

# Run linter
make lint
```

## Contributing

Contributions are welcome! Please ensure:

1. Code is properly formatted (`make fmt`)
2. All tests pass (`make test`)
3. Code follows idiomatic Go practices
4. Commit messages are clear and descriptive

## License

MIT License - see [LICENSE](LICENSE) for details.

## Support

For issues, questions, or feature requests, please open a GitHub issue.
