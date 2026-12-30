# Apollo

Apollo is a terminal-based AI coding assistant written in Go. It brings an interactive, Bubble Tea-powered interface together with provider integrations, project-aware tools, and persistent session support.

## Tech stack

- Go 1.24.4
- Bubble Tea, Bubbles, and Lipgloss for the terminal UI
- Glamour for Markdown rendering
- SQLite (modernc.org/sqlite) for local persistence
- Anthropic and OpenAI-compatible model provider integrations

## Features

- Interactive terminal user interface and headless prompt mode
- Provider abstraction supporting Anthropic and OpenAI-compatible APIs
- Project tools, configuration, and session persistence
- MCP client support

## UI screenshots

| Apollo terminal interface | Apollo interface |
|---|---|
| ![Apollo screenshot 1](assets/screenshots/Screenshot%202026-12-30%20at%2007.06.30.png) | ![Apollo screenshot 2](assets/screenshots/Screenshot%202026-12-30%20at%2007.06.34.png) |
| ![Apollo screenshot 3](assets/screenshots/Screenshot%202026-12-30%20at%2007.06.46.png) | ![Apollo screenshot 4](assets/screenshots/Screenshot%202026-12-30%20at%2007.07.00.png) |

## Installation

Requirements: Go 1.24.4 or newer and a POSIX-compatible shell.

```sh
git clone https://github.com/apollo-cli/apollo.git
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

Run a headless prompt:

```sh
./apollo -p "Explain this project"
```

Run the test suite and static checks:

```sh
make test
make vet
```

Provider credentials and application settings should be configured using Apollo's configuration facilities before requesting model-backed operations.
