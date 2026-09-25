# Changelog

All notable changes to chatwoot-cli are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- `chatwoot hc upload <file> ...` uploads images and MP4 videos for help center articles and prints the Markdown for each one. It supports `-o json`, `-o csv` and `-q` (URLs only). ([#46](https://github.com/chatwoot/cli/issues/46))
- Multiple accounts. `auth login` registers every account you belong to on an instance, named after the account (`acme`, `globex-inc`); log in once per instance. Names that clash across instances get the host added (`chatwoot-staging`), and a second user on the same instance gets their name added.
- `@name` as the first word (or `-a name`, or `CHATWOOT_ACCOUNT`) picks the account for a command; unique prefixes work. `chatwoot use <name>` changes the saved default.
- Paste a Chatwoot dashboard link in place of the noun and id: `chatwoot <conversation link> reply "hi"`. Conversation, contact, and inbox links are supported, and the link's account is used. A link to an instance you haven't logged in to offers to log in first.
- `chatwoot accounts` (with `--refresh` and `rename`) and `chatwoot auth logout <url>` for a single instance. An unknown `@name` refreshes accounts once before failing.
- Writes to a non-default account print `→ <name>` to stderr before running, and a rejected token (401) explains how to log in again.

### Changed

- Help text is rewritten in plain language, with examples for the most-used commands. `chatwoot --help` explains how commands read and groups them by topic (conversations, contacts and team, help center, accounts and login), and lists subcommands under each command's own help. Help has a cleaner layout (flush-left entries, a blank line under each header) and muted colors in a terminal; `--no-color`, `NO_COLOR`, and piped output stay plain.
- `auth login` takes an optional URL (a bare host or any dashboard link) and no longer asks for an account ID, except on Chatwoot versions whose profile doesn't list accounts.
- `-a` takes an account name; a number still means that account ID on the default account's instance.
- The config file moves to a versioned format with one entry per account, and help center defaults are saved per account. Existing configs and keyring tokens are upgraded automatically on first run with no prompt; the old config is kept as `config.yaml.bak`, and the old keyring entry is left in place.
- Conversation locks are scoped per account, so the same conversation ID on two accounts no longer blocks.

### Fixed

- Global flags with values (`-a acme`, `-o json`) before the noun no longer break the id-first grammar (`chatwoot -a acme conv 123 reply "hi"`).
- `-a <id>` works with keyring logins, not only with `CHATWOOT_API_KEY`.
- Detail views align values when a key is as long as the longest one.

## [0.8.0] - 2026-12-23

### Added

- `conv <id> reply` has `--to`, `--cc` and `--bcc` to choose who an email reply goes to. The flags replace everyone on the thread. ([#58](https://github.com/chatwoot/cli/issues/58))
- `conv <id> reply --dry-run` shows who a reply would be emailed to, without sending it. It supports `-o json`.

### Changed

- **`conv <id> reply` on an email inbox now emails everyone on the thread, like the dashboard.** Before, it emailed only the conversation's contact. Use `--to` to email specific people. The output lists the recipients. ([#58](https://github.com/chatwoot/cli/issues/58))

### Fixed

- Email replies no longer drop people in CC or go to the contact when someone else sent the last email. ([#58](https://github.com/chatwoot/cli/issues/58))
- `-o json` now works on commands that change a conversation (`reply`, `resolve`, `open`, `pending`, `snooze`, `assign`, `unassign`, `label`, `priority`). They printed plain text before, so a pipe to `jq` failed after the change was already made. ([#61](https://github.com/chatwoot/cli/issues/61))
- `conv <id> assign --agent X --team Y` now sets both. Chatwoot ignored the team when both were sent in one request, but the CLI said both were assigned.
- `conv <id> assign --agent <id>` now fails when the agent does not exist. Chatwoot removes the current assignee in that case, but the CLI said the agent was assigned.
## [0.7.0] - 2026-09-25

### Added

- Per-conversation lock for all mutating `conv` verbs (`reply`, `resolve`, `open`, `pending`, `snooze`, `assign`, `unassign`, `label`, `priority`): concurrent mutations of the same conversation from separate terminals now fail fast instead of both running. Locks live in `~/.chatwoot/locks/` and are released automatically by the OS if the process dies.

### Fixed

- Send the auth header as `api-access-token` so proxies that drop underscore headers (e.g. Caddy 2.6.4+) no longer cause `401`s. ([#41](https://github.com/chatwoot/cli/issues/41))

## [0.6.1] - 2026-06-03

### Fixed

- Release workflow wrote the extracted release notes into the working tree, leaving git dirty and causing GoReleaser to abort with a "dirty state" error. The notes are now written to the runner temp directory, and `release_notes.md` is gitignored as a safety net for local dry runs.

## [0.6.0] - 2026-06-03

### Added

- Help center commands for managing portals and articles ([#15](https://github.com/chatwoot/cli/pull/15)).

### Changed

- Reworked the authentication flow ([#19](https://github.com/chatwoot/cli/pull/19)).
- Updated bundled usage examples.
- Bumped `github.com/getkin/kin-openapi` from 0.138.0 to 0.139.0 ([#18](https://github.com/chatwoot/cli/pull/18)).
- Bumped `actions/upload-artifact` from 4 to 7 ([#17](https://github.com/chatwoot/cli/pull/17)).

### Fixed

- Hardened the install script and credential cleanup ([#14](https://github.com/chatwoot/cli/pull/14)).

## [0.5.0] - 2026-05-13

Adds a raw API escape hatch for cases where the CLI does not yet have a first-class command. There are no breaking changes.

### Added

- **`chatwoot api` raw API command** — make authenticated Chatwoot API requests directly from the CLI ([#13](https://github.com/chatwoot/cli/pull/13)). Account-relative paths such as `/conversations/123` are expanded automatically under `/api/v1/accounts/<account_id>`; use `--exact` to target absolute paths like `/api/v1/profile`. Supports custom methods (`-X`), JSON request bodies, file/stdin bodies (`--data`), and additional headers. JSON responses are pretty-printed; non-JSON responses are passed through as-is.

  ```bash
  chatwoot api /conversations/123
  chatwoot api -X PATCH /conversations/123 --data '{"status":"open"}'
  chatwoot api --exact /api/v1/profile
  ```

### Changed

- Updated the bundled agent skill with stronger raw API guidance: prefer first-class commands, consult the Chatwoot Swagger before raw calls, and treat all writes (including non-GET raw API calls) as privileged actions requiring explicit user confirmation.
- Simplified the README to focus on core setup and usage, delegating full command details to the docs site.

## [0.4.0] - 2026-05-11

### Added

- **`chatwoot conv contact` command** — fetch the contact attached to a conversation directly from the conversation id, without a separate contacts lookup ([#10](https://github.com/chatwoot/cli/pull/10)).
- **Version check** — the CLI now checks for newer releases so users know when an update is available.
- **Smarter install script** — detects an existing install, skips the completion prompt on rerun, and uses the `install` command when available ([#11](https://github.com/chatwoot/cli/pull/11)).

### Changed

- Improved CI and tooling: added `govulncheck`, a `go mod tidy` diff check, a coverage task with a sticky PR coverage comment (gated to same-repo PRs), and dependency review for PRs. Bumped GitHub Actions versions and updated the Go toolchain ([#9](https://github.com/chatwoot/cli/pull/9)).
- Removed the bundled `.claude` directory.
- Bumped `github.com/alecthomas/kong` from 1.14.0 to 1.15.0 ([#4](https://github.com/chatwoot/cli/pull/4)).
- Bumped `github.com/getkin/kin-openapi` from 0.133.0 to 0.138.0 ([#8](https://github.com/chatwoot/cli/pull/8)).
- Bumped `golang.org/x/term` from 0.31.0 to 0.43.0 ([#6](https://github.com/chatwoot/cli/pull/6)).

## [0.3.0] - 2026-05-11

### Added

- **Agent skills** — bundled skill definitions for driving the CLI from agent workflows.
- Pinned GoReleaser for reproducible release builds.

### Fixed

- Avoid caching the user id when authenticating from an environment token.
- Prevent account override from persisting across invocations.
- Redact tokens in verbose logs.
- Sanitize untrusted output fields.
- Validate `smoke.sh` base URL against URL userinfo bypass.
- Pin the zsh completion source to the install path.
- Null-delimit the find loop in the mise agents task.
- Drop the project `bin/` from the mise `PATH`.
- Fixed the docs link, spellcheck errors, the Go version, and skill label usage.

## [0.2.0] - 2026-05-08

### Added

- **`version` command** to report the installed CLI version.
- **`whoami` command**, unified with `me` / `auth status`.
- Better shell completions.
- Better install script.
- CI for tests.

### Fixed

- Clean exit when changing directory.
- Handle output writer errors to satisfy `errcheck`.

## [0.1.0] - 2026-05-08

First release. A CLI for Chatwoot that reads and writes the same Chatwoot API your dashboard uses.

### Added

- List conversations, view details, reply, change status, assign, label, and set priority.
- Noun-grammar CLI with id-first verb dispatch and a custom Kong help printer.
- SDK services for conversations, contacts, inboxes, agents, and profile, including conversation writes and subresources.
- Mentions support in private notes, including team mentions.
- Message rendering with pagination and autofetch.
- API keys stored in the OS keyring; hardened auth input and storage.
- Shell completion support.
- Release pipeline and smoke test.
- Pre-built binaries for macOS, Linux (x86_64 + arm64), and Windows.

Install with `curl -fsSL https://chwt.app/install-cli | sh`, then `chatwoot auth login`.

[Unreleased]: https://github.com/chatwoot/cli/compare/v0.8.0...HEAD
[0.8.0]: https://github.com/chatwoot/cli/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/chatwoot/cli/compare/v0.6.1...v0.7.0
[0.6.1]: https://github.com/chatwoot/cli/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/chatwoot/cli/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/chatwoot/cli/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/chatwoot/cli/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/chatwoot/cli/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/chatwoot/cli/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/chatwoot/cli/releases/tag/v0.1.0
