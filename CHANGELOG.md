# Changelog

All notable changes to Clerk are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- `CONTRIBUTING.md`, `CHANGELOG.md`, `SECURITY.md`, `LICENSE` (MIT).
- Dependabot config covering Go modules and GitHub Actions.
- CI workflow (`go vet`, `golangci-lint`, `go test -race`, `go build`) running on push and PR.
- CodeQL workflow (`security-and-quality` query pack) running on push, PR, and a weekly schedule.
- GoReleaser-based release workflow producing archives for linux/darwin (amd64 + arm64) and windows/amd64 on tag push.
- Keyless cosign signing of `checksums.txt` on every release.
- SLSA v1.0 build provenance attestation for every release artifact.
- `make tag` target that creates and pushes the next patch version tag.
- `--verbose` prints the resolved AWS identity (account, caller ARN, region, backend, credential source) to stderr (#34).
- Browse title bar shows the account, region, backend and the role or user you are acting as (#58, #79).
- `put` without a value asks for it at the terminal without echo (#49).
- CI runs for pull requests targeting any branch, scans dependencies with `govulncheck`, and runs the moto integration suite (#45, #60, #61); CodeQL also scans pull requests targeting any branch (#86).

### Fixed
- Review 01: verified plaintext transfers, create-only destinations, explicit overwrite permission, self-transfer rejection, protection metadata/tag preservation, partial failure reporting, and byte-preserving file/stdin inputs.
- Review 02: AWS context precedence and explicit default-profile selection; configuration duration decoding, bounds validation, and atomic saves; clipboard ownership cleanup, fixed masking, escaped terminal output, and corrected IAM examples.
- Review 03: atomic cache transactions, tag freshness/completeness, partial inventory tracking, consistent glob matching, metadata-only inventory, and `list --tags` output.
- Review 04: stale asynchronous detail results, history/terminal bounds, tree navigation, editor terminal handoff, refresh lifecycle/status, mutation reconciliation, and lazy paginated history.
- AWS context: a saved profile keeps supplying region and settings when credentials come from the environment, instead of falling back to the default profile or failing with "AWS region is not configured" (#30). Environment web-identity credentials also take precedence over a saved profile (#69).
- Browse: an undecrypted SecureString is never displayed or copied as its value (#28); editing no longer appends the editor's trailing newline to the value (#33); label and tag dialogs accept the letter `q` (#31) and pasted or multi-byte input (#40); a partial move or copy is reported as such and both parameters stay listed (#36, #63); a successful refresh of an empty account is not shown as offline, and offline mode is shown only when a refresh fails with cached data (#38, #54); a failed detail load no longer stays on "Loading" (#39); AWS errors show the actual code, action and resource instead of a generic credentials hint (#53); the clipboard is cleared on every exit path, including SIGHUP (#56); the SSM type filter is disabled for the `secretsmanager` backend (#57); removing a tag submits the highlighted tag, inline errors clear, and Ctrl+C cancels confirm dialogs (#65, #66); status wording for label and tag actions (#42).
- `put --help` no longer shows a file path passed as a positional value (#27); `put` keeps cached tags when updating a parameter (#71).
- `refresh` reports cache validity from the configured `cache_ttl` and does not present a truncated inventory as valid (#29, #64).
- `get --backend secretsmanager` accepts secret names containing `@` (#43).
- `delete` starts its AWS deadline after the confirmation, and requires `--force` with JSON output or without a terminal (#70).
- `cp`/`mv`: the destination tier is compared using parameter metadata (#37); parameter metadata lookups page through all results (#47); the transfer result carries the destination's tags and the cache entry is built from it (#62, #74).
- An unsupported `--backend` is rejected before contacting AWS (#51).
- The cache refuses to build a path without an account ID and region (#72); a repeated refresh in one process picks up new parameter versions (#59).
- Integration `make` targets never reuse cached test results (#73); `make test-integration-large` runs the scale specs instead of nothing (#88).
- Browse: views are exactly as tall as the terminal, so the title bar is no longer pushed off the top (#78); a refresh whose tag phase was interrupted shows the refreshed list and says that tags are incomplete, instead of failing (#80); refresh progress names its phase ("parameters found", then "tags X of Y") (#81); the tree selection stays in range while filtering (#82); failed delete, move, copy, edit, label and tag actions show the AWS error code, action and resource (#83); a long AWS error is wrapped to the terminal width and stays until the next key press (#85).
- Browse: Ctrl+C leaves the search field instead of doing nothing (#90); on a first load the parameters appear as soon as the inventory is saved, before all tags are fetched (#91); the help line fits the terminal width and always keeps `q:quit` (#92); no view is ever taller than the terminal: lists, panels, dialogs and suggestion lists shrink, long values scroll by wrapped line, and below a minimum size a "Terminal too small" message is shown (#93).
- Integration `make` targets stop the moto container when the tests fail or are interrupted (#95).

### Changed
- Browse detail starts masked; reveal/copy retrieves plaintext explicitly.
- `put` positional input is literal. Use `--file` or `--stdin` for exact file/input bytes; implicit filename detection and whitespace trimming are removed.
- `get --value` emits exact bytes without an added newline.
- Copy/move create destinations unless `--overwrite` is supplied; `--force` bypasses move confirmation independently of output format.
- The local `make release` target was removed; release archives are now produced exclusively by GoReleaser in CI.
- **Breaking:** region and profile precedence is now command-line flag, then environment (`AWS_REGION`/`AWS_DEFAULT_REGION`, `AWS_PROFILE`), then the value saved in Clerk's config, then AWS shared-config defaults. Previously a saved value overrode the environment (#32).
- **Breaking:** `put` asks for confirmation before replacing an existing parameter. `--overwrite` skips the question and is required without a terminal, with `--stdin` and with `--output json` (#48).
- `list --tags` fetches stale tags concurrently and writes the cache once (#35); `list <pattern>` filters by name prefix on the server where that cannot change results (#44).
- `refresh` saves the parameter inventory before fetching tags and uses a fixed pool of tag workers; an interrupted tag phase keeps the inventory, reports the partial result and exits non-zero (#59).
- `get` no longer calls STS; with invalid credentials the error now comes from the parameter read (#55).
- Browse: sorting uses the standard library (#46), only wheel events are requested from the mouse (#50), and only the selected version is decrypted (#52).
- The `describe_version_batch_size` setting is removed. A config file that still contains it loads, and the next save drops it; `config get` and `config set` no longer know the key (#52, #84).
- Unused internal code was removed and the tests share one fake AWS endpoint (#77, #84, #87).

### Security
- Every GitHub Action pinned to a full commit SHA (with the major version in a trailing comment); Dependabot will keep the SHAs current.
- Built with Go 1.26.12, which fixes standard-library vulnerabilities reachable from Clerk under the previously pinned 1.26.7 (#67).
- Decrypted edit buffers are kept in a private per-user directory (`$XDG_RUNTIME_DIR/clerk` or `~/.clerk/tmp`, mode 0700); leftovers and editor side files older than 24 hours are removed (#41, #68).

[Unreleased]: https://github.com/yachiko/clerk/compare/HEAD...HEAD
