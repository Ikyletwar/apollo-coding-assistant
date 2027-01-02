# Apollo

Apollo is a terminal-based AI coding assistant written in Go. It combines an interactive Bubble Tea TUI, a headless prompt mode, provider integrations, project-aware tools, and persistent SQLite sessions.

## Tech stack

- Go 1.24.4
- Bubble Tea, Bubbles, and Lipgloss for the terminal UI
- Glamour for Markdown rendering
- SQLite (modernc.org/sqlite) for local persistence
- Anthropic and OpenAI-compatible provider integrations (Chat Completions and Responses APIs)

## Features

- Full-screen TUI with collapsible thinking/tool blocks, prompt queue, model/thinking/session pickers, and redacted approvals; headless mode via `-p`, positional prompt, or piped stdin
- Dynamic model routing for main, compaction, subagent, and `/init` calls, including per-provider/model overrides
- Project tools: `read_file`, `write_file`, `edit_file`, `grep`, `glob`, `load_skill`, `bash`, `task` sub-agent, and a `mcp` tool for configured MCP servers
- Four permission modes (`Plan`, `Normal`, `YOLO`, `Admin`). Shell commands are disabled in Plan, require approval in Normal and YOLO (including in YOLO, where shell is never auto-approved), and run without confirmation only in Admin. MCP calls require approval for untrusted side-effecting tools even in YOLO unless the server/tool is configured as trusted or read-only.
- Context efficiency: bounded system prompt with explicit untrusted-content framing, skill progressive disclosure, session-scoped read deduplication, old tool-output pruning, and 5-section compaction at 80% context with pins preserved
- Optional post-mutation verification (`verify_commands`) with bounded repair attempts (`verify_repair_attempts`, default 0, max 5); failures return a `VerificationError`
- Per-turn atomic `/undo` for file changes made through `write_file`/`edit_file`. Shell/bash, MCP, and external edits are not undone.
- Structured diagnostics: provider error classes, request/generation/attempt/token/truncation/approval/duration fields, redacted JSON-lines debug log via `--debug-log` or `APOLLO_DEBUG_LOG`, and headless `--json` output
- Bounded network behavior: per-provider connect/header/idle/request timeouts (`connect_timeout_sec`, `header_timeout_sec`, `idle_timeout_sec`, `request_timeout_sec`), bounded retry backoff, `Retry-After` handling, and a shared attempt budget across HTTP/stream retries

## UI screenshots

| Apollo terminal interface | Apollo interface |
|---|---|
| ![Apollo screenshot 1](assets/screenshots/Screenshot%202026-12-30%20at%2007.06.30.png) | ![Apollo screenshot 2](assets/screenshots/Screenshot%202026-12-30%20at%2007.06.34.png) |
| ![Apollo screenshot 3](assets/screenshots/Screenshot%202026-12-30%20at%2007.06.46.png) | ![Apollo screenshot 4](assets/screenshots/Screenshot%202026-12-30%20at%2007.07.00.png) |

## Installation

Requirements: Go 1.24.4 or newer and a POSIX-compatible shell.

```sh
git clone https://github.com/Ikyletwar/apollo-coding-assistant.git
cd apollo
make build
```

The executable is generated as `./apollo`. To install it to `~/.local/bin`:

```sh
make install
```

## Usage

Run the interactive application:

```sh
./apollo
```

Run a one-shot headless prompt and print the final answer to stdout:

```sh
./apollo -p "Explain this project"
./apollo --continue -p "Continue where we left off"
./apollo --session <session-id> -p "Summarize this session"
```

Headless flags: `-p <prompt>`, positional prompt, piped stdin context, `--continue`, `--session <id>`, `--mode plan|normal|yolo|admin`, `--json`, `--debug-log <path>`, `--version`, `--help`. Interactive input uses `Ctrl+P` for the model picker (Enter is Ctrl+M in terminals and cannot be distinguished reliably).

## Configuration

Apollo reads `~/.config/apollo/config.json` (or `$XDG_CONFIG_HOME/apollo/config.json`). The configuration directory is created or tightened to mode `0700` (existing directories included); a missing config is created with mode `0600` and contents `{}`; the model catalog cache is written atomically with mode `0600`; `db.Open` creates/restricts the SQLite database file to `0600` before use. Environment references such as `"$OPENAI_API_KEY"` are expanded in memory only.

Main config sections/fields:

- Active selection and routing: `provider`, `model`, `compact_model`, `subagent_model` (string `model` or `provider/model`, or `{provider, model}` map for auxiliary models)
- `providers.<name>`: `type` (`openai` or `anthropic`), `base_url`, `api_key`, plus `connect_timeout_sec`, `header_timeout_sec`, `idle_timeout_sec`, `request_timeout_sec`
- `models.<model-id>`: `thinking_levels`, `reasoning_effort`, `budget_tokens`, `context_window`, `max_output_tokens`, `api` (`responses`/`chat`/vendor), `max_tokens_field`, `supports_tools`, `supports_streaming`
- `mcp_servers.<name>`: `type` (`stdio`/`http`), `command`/`args`/`env`/`pass_env`/`dir` or `url`/`headers`, `timeout_sec`, `connect_timeout_sec`, `disabled`, `max_desc_len`, `max_tools`, `max_schema_bytes`, `trusted`, `allowed_tools`
- Runtime limits and safety: `max_iterations`, `max_tool_calls`, `max_parallel_tool_calls`, `max_output_tokens`, `context_window`, `run_timeout_sec`, `token_budget`, `permission_mode`, `verify_commands`, `verify_repair_attempts`

MCP stdio servers receive a minimal environment (no provider API keys/secrets unless explicitly passed via `pass_env`/`env`); stderr is bounded, UTF-8 safe, and redacted; tool schemas/descriptions/tool counts are capped; `notifications/tools/list_changed` invalidates the tool cache on stdio and in HTTP SSE responses (standalone HTTP push notifications are not received, so the HTTP cache TTL is 5 minutes).

## Verification and tests

```sh
make test
make vet
make build

# Standard verification (also used by the roadmap)
GOCACHE=/tmp/opencode/apollo-gocache GOTMPDIR=/tmp/opencode CGO_ENABLED=0 go test -count=1 ./...
go vet ./...
GOCACHE=/tmp/opencode/apollo-gocache-race GOTMPDIR=/tmp/opencode CGO_ENABLED=1 go test -race -count=1 ./internal/agent/ ./internal/tui/
```

`make test`/`make vet`/`make build` set `CGO_ENABLED=0`. Package-specific race tests are recommended for any changed concurrent package (`internal/provider`, `internal/tools`, `internal/mcp`, `internal/agent`, `internal/tui`, `internal/config`).
