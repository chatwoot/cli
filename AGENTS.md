# chatwoot-cli

CLI for the Chatwoot API, written in Go with [Kong](https://github.com/alecthomas/kong).

```bash
go build ./cmd/chatwoot/    # build ./chatwoot, uses the production login
mise run dev                # rebuild ./bin/chatwoot on changes, uses a separate dev login
go test -race ./...
mise run lint
```

Test with Go tests and mock HTTP servers. A production build acts on real conversations.

## Structure

- `cmd/chatwoot/main.go`: entry point and id-first grammar
- `internal/cmd`: commands. The command tree is in `cli.go`
- `internal/sdk`: API client, with one service per resource
- `internal/config`: config file, and API key in the OS keyring
- `internal/lock`: lock per conversation
- `internal/output`: text, JSON, CSV and quiet output

## Conventions

- Each command is a struct with `Run(app *App) error`.
- A plural noun lists (`convs`). A singular noun takes an ID and a verb (`conv 123 reply "hi"`). A leading `@name` (or `-a name`, or `CHATWOOT_ACCOUNT`) picks the account; a pasted dashboard link picks the account, noun, and ID.
- Kong needs the verb before the ID, so `main.go` swaps them. Add new ID verbs to the verb lists and `helpVerbSwap` there.
- Run commands that change a conversation inside `withConvLock(app, id, ...)`, which scopes the lock per account, and print their result with `printWriteResult`.
- Config is versioned (`version: 2`) and holds multiple accounts; version 1 files migrate in memory and save with a `.bak` copy. Use `loadConfig()` in commands that read config themselves.
- Put the ID in the first table column, because `-q` prints only that column.
- Never write the API key to the config file.
- When a command changes, update `README.md`, `skills/chatwoot-cli/SKILL.md` and `CHANGELOG.md`.
- Use conventional commits without a scope.

## API quirks

- Send the token as `api-access-token`. Some proxies drop headers with underscores.
- `/api/v1/profile` is not under an account. Use `GetRaw` for it.
- The contacts list returns `meta.current_page` as a string. The messages list can return `meta.agent_last_seen_at` as a string.
- A single contact is wrapped in `payload`. The agents list is a bare array.
- `ReplyRecipients` is a port of `getRecipients` in chatwoot/utils. Keep the two in sync.

To release, follow [RELEASE.md](RELEASE.md).
