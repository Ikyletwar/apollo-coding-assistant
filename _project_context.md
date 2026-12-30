# Project Context: Apollo

Berikut adalah struktur direktori dan isi lengkap kode sumber proyek ini. Gunakan bagian Directory Structure untuk memahami arsitektur proyek, dan jadikan konten di dalam tag `<file>` sebagai sumber referensi utama.

## Directory Structure
```text
Apollo/
├── .opencode
│   └── skills
│       └── browser-control
│           └── SKILL.md
├── assets
│   └── screenshots
├── cmd
│   └── apollo
│       ├── main.go
│       └── main_test.go
├── internal
│   ├── agent
│   │   ├── agent_test.go
│   │   ├── context_manager.go
│   │   ├── loop.go
│   │   └── queue.go
│   ├── config
│   │   ├── config.go
│   │   └── config_test.go
│   ├── db
│   │   ├── db.go
│   │   └── db_test.go
│   ├── mcp
│   │   ├── client.go
│   │   ├── mcp_test.go
│   │   └── types.go
│   ├── prompt
│   │   ├── init.go
│   │   ├── prompt.go
│   │   ├── prompt_test.go
│   │   └── skills.go
│   ├── provider
│   │   ├── anthropic.go
│   │   ├── normalize.go
│   │   ├── openai.go
│   │   ├── provider_test.go
│   │   ├── registry.go
│   │   ├── retry.go
│   │   ├── tokens.go
│   │   └── types.go
│   ├── tools
│   │   ├── bash.go
│   │   ├── boundary.go
│   │   ├── edit_file.go
│   │   ├── load_skill.go
│   │   ├── read_file.go
│   │   ├── search.go
│   │   ├── task.go
│   │   ├── task_test.go
│   │   ├── tools_test.go
│   │   ├── types.go
│   │   └── write_file.go
│   └── tui
│       ├── autocomplete.go
│       ├── commands.go
│       ├── commands_test.go
│       ├── input_test.go
│       ├── model.go
│       ├── runner.go
│       ├── runner_test.go
│       ├── styles.go
│       ├── tui_test.go
│       └── types.go
├── .gitignore
├── ARCHITECTURE.md
├── BUILD_PROGRESS.md
├── go.mod
├── go.sum
├── Makefile
├── Plan.md
├── Plan_v1.1.md
└── README.md
```

## Codebase Files

<file path=".gitignore">
# Go build artifacts
/apollo
/bin/
/dist/

# Environment and secrets
.env
.env.*
!.env.example

# Go and test outputs
*.test
*.out
coverage*

# Editors and operating systems
.idea/
.vscode/
.DS_Store

# Python tooling/cache (if used by scripts)
__pycache__/
*.py[cod]

# Node tooling/cache (if used by scripts)
node_modules/

# Local application data
*.db
*.db-shm
*.db-wal

</file>

<file path="ARCHITECTURE.md">
# Arsitektur Apollo — Kondisi Aktual Kode

Coding agent berbasis terminal (Go, `CGO_ENABLED=0`) dengan paket library `internal/...` dan binary siap pakai `cmd/apollo`. **Fase 1–10 selesai**: seluruh lapisan backend, TUI, slash command, dan entrypoint CLI/headless sudah terangkai dan teruji. Binary terpasang di `~/.local/bin/apollo`.

## Struktur Paket

- `cmd/apollo` — entrypoint CLI/headless + wiring aplikasi. Flag: `-p <instruksi>` (headless one-shot), `--continue` (sesi SQLite terbaru), `--session <id>` (sesi spesifik), `--version`, `--help` (juga menerima positional prompt). Prompt pipe stdin (`cat file | apollo -p "analisa"`) di gabung sebagai konteks. `run(ctx, args, stdin, stdinTTY, stdout, stderr)` terpisah dari `main` untuk pengujian. Wiring: `~/.config/apollo/config.json` + `~/.config/apollo/sessions.db` (mode `0600`), `provider.BuildFromConfig`, `tools.NewDefaultPhase6Registry` (dengan `providerSubagentRunner` provider-backed), `prompt.DiscoverSkills` + `prompt.Build`, `agent.NewContextManager` dengan `providerCompactionCompleter`, `tui.NewModel`/`tui.LoadSession`/`tui.Run`; headless memakai `agent.Run` + `cliApprovalFunc` (`/dev/tty`, deny aman bila non-interaktif). Sinyal SIGINT/SIGTERM → `context.WithCancel`.
- `internal/config` — `Config{Provider, Model, CompactModel, SubagentModel, Providers, Models}`, `Provider{Type, BaseURL, APIKey}`, `ThinkingProfile{ThinkingLevels, ReasoningEffort, BudgetTokens}`; `Load`/`LoadFile` membuat `~/.config/apollo/config.json` mode `0600` saat pertama kali, ekspansi env di memori. Belum ada field `self_source_dir`.
- `internal/db` — `Store` SQLite (`modernc.org/sqlite`) dengan tabel `sessions`, `messages`, `pins`, `file_snapshots`; API: `CreateSession`, `GetSession`, `ListSessions`, `DeleteSession`, `AddMessage`, `Messages`, `AddPin`, `Pins`, `DeletePin`, `SaveSnapshot`, `Snapshots`, `DeleteSnapshots`, `SnapshotTurns`. Rollback `/undo` dieksekusi di `internal/tui/commands.go` (restore via `tools.AtomicWriteFile` / remove, lalu `DeleteSnapshots`).
- `internal/prompt` — `LoadInstructions` memuat `~/.config/apollo/AGENT.md` dan instruksi proyek (`AGENT.md` → `CLAUDE.md` → `CRUSH.md`, menelusuri direktori induk); `Build` menghasilkan `SystemPrompt{CacheablePrefix, DynamicSuffix, Full, Instructions}` dengan blok otoritas tertinggi, core identity, indeks skill, `ExtraSystem`, dan `/pin` di suffix dinamis; `DiscoverSkills`/`LoadSkill` memindai global dan `.apollo/skills`; `ScanProject`/`RenderSummary`/`GenerateInit` memakai `InitCompleter` (implementasi konkret untuk `/init` ada di `internal/tui/commands.go` melalui `agent.Agent.Complete` atau provider dari config).
- `internal/provider` — interface `Provider{Name, Vendor, ChatStream}`; `OpenAIProvider` (`/chat/completions` & `/responses`), `AnthropicProvider` (`/messages`, extended thinking, `cache_control`), `NormalizeMessagesForVendor`, `DetectThinkingCapabilities`/`ResolveThinking`, `RetryPolicy`/`doWithRetry`, `EstimateTokens`/`EstimateRequestTokens`/`HybridTokenCounter`, `BuildFromConfig` (default `openai`/`openrouter`/`anthropic`/`ollama` + provider kustom). Belum ada adapter non-streaming konkret; one-shot completion memakai `ChatStream` yang dikumpulkan.
- `internal/tools` — interface `Tool{Spec, Execute}`; `Registry` (thread-safe `sync.RWMutex`, `Register`/`Get`/`Specs`); `Boundary` (project-root/symlink containment, `AuthorizeRead`/`AuthorizeWrite`, `RecordSnapshot`, `AtomicWriteFile`); `FileLockMap`; `SessionContext` (mode, approval, snapshot recorder, cache dedup baca); `PermissionMode` (`Plan`, `Normal`, `YOLO`, `Admin`), `ApprovalFunc`, `SnapshotRecorder`; tool: `read_file`, `write_file`, `edit_file`, `grep`, `glob`, `load_skill`, `bash`, `task` (runner konkret diinjeksi CLI). Factory: `NewDefaultPhase4Registry`, `NewDefaultPhase5Registry`, `NewDefaultPhase6Registry`. Belum ada tool `mcp`, plugin eksternal, atau lifecycle hook.
- `internal/mcp` — interface `Client`, `DefaultClient` (stdio & HTTP JSON-RPC, koneksi lazy, `ListTools`/`CallTool`/`Close`, `StripSchema`, `QualifyToolName`); belum didaftarkan ke `tools.Registry` atau dipanggil agent.
- `internal/agent` — `Agent` (`Run`, `CompactNow`, `Complete`, `NewSession`, `RestoreSession`, `SetPermissionMode`, `SetSystemPrompt`, `SetModel`, `SetThinkingLevel`, `SetProvider`, `SetApprovalFunc`, `SetPins`, `Pins`, `SessionID`, `Messages`, `ContextUsed`, `UsageTotals`), `PromptQueue` (FIFO thread-safe + `PopLast`), `ContextManager` (prune output tool pada umur giliran `>= 6`, compaction 5 bagian dengan mempertahankan 2 giliran terakhir + pin, auto-compact threshold `0.80`, `CompactionCompleter` diinjeksi CLI), eksekusi tool paralel via goroutine, pembatalan `context.WithCancel`, injeksi antrean setelah giliran assistant/tool. `Config.Approve` diteruskan ke `SessionContext`; `cfg.Provider` dibaca di bawah `mu` sehingga swap provider aman terhadap run aktif. `Complete` menjalankan satu panggilan streaming provider untuk kebutuhan command seperti `/init`.
- `internal/tui` — `Model` Bubble Tea (`Init`/`Update`/`View`), `Options` (termasuk `GlobalConfigDir`), `ChatBlock`, picker `Mode`/`Model`/`Thinking`/`Sessions`/`Approval`, autocomplete `@file` & `/command`, shortcut `Ctrl+O`/`Shift+Tab`/`Ctrl+P`/`Alt+T`/`Esc`/double `Ctrl+C` (catatan: terminal mengirim Enter sebagai Ctrl+M, sehingga picker model memakai `Ctrl+P`, bukan `Ctrl+M`), visual `[Queued]` + `Up` pop last, antrean approval, picker yang dapat di-scroll dengan jendela baris sesuai tinggi terminal dan kursor awal pada model aktif, autocomplete Enter menjalankan slash command exact-match. Saat agent berjalan, chat menampilkan indikator loading ber-spinner dengan nama model aktif dan elapsed time; blok thinking dapat di-expand/collapse dengan `Ctrl+O` (selama streaming maupun setelah selesai); label balasan assistant memakai nama model aktif, bukan "Apollo". Composer/prompt box tetap ringkas 3 baris di bawah dan viewport chat mengisi seluruh ruang vertikal yang tersisa; status bar mengisi lebar terminal. `/think` membuka picker interaktif berisi level thinking hasil auto-detect kemampuan model aktif (memperhatikan override `models` di config), `Alt+T` memutar level yang tersedia, dan `/think <level>` memvalidasi level terhadap kemampuan model. Markdown dirender dengan `glamour.WithStandardStyle("dark")` (bukan `WithAutoStyle`) agar tidak mengirim query OSC 11 ke terminal yang balasannya bocor ke input prompt dan mengganggu `Ctrl+C`. Runner `Run(ctx, *Model, ...tea.ProgramOption)` menjalankan `tea.NewProgram` dengan `WithAltScreen`/`WithContext`, menginstal `program.Send` sebagai `SetEventSender`, dan mengikat `SetRunContext`. `submitInput` meluncurkan `Agent.Run` lewat `StartAgentRun`; approval tool dirutekan via `MakeApprovalFunc`; `[Queued]` yang di-drain agent dipromosikan menjadi blok user; sisa antrean setelah run memicu follow-up run. `SetModel` TUI lewat picker membangun provider baru via `provider.BuildFromConfig` secara atomik. `Model.LoadSession(id)` mengekspos pemuatan sesi SQLite untuk `--continue`/`--session`.
- `internal/tui/commands.go` — `NewDefaultSlashHandler()` konkret (default dipasang oleh `NewModel` bila handler tidak diberikan) untuk `/mode`, `/model`, `/think`, `/compact`, `/usage`, `/undo` (`list`, `<turn>`, default terbaru), `/pin` (`<note>`, `list`, `clear`), `/init`, `/skills` (daftar / `<name>`), `/setup`, `/sessions` (picker SQLite / `<id>`), `/new` & `/clear` (buat sesi SQLite baru + reset agent), `/export`, `/help`. Handler mengembalikan `SlashActionOutcome` (termasuk `ReplacePins`/`Pins`). `switchSession`/`LoadSession` memuat `messages` + `pins` SQLite ke agent dan blok chat. `Model` melacak usage per model dari `agent.EventUsage` dan menampilkan rincian input/output/reasoning/cache_read/cache_write di `/usage`. `/init` memakai `prompt.GenerateInit` dengan completer provider-backed; `/undo` memulihkan snapshot per giliran secara atomik lalu menghapus snapshot; `/export` menulis transkrip Markdown.

## Alur Kerja yang Ada di Kode

1. **Agent loop (`internal/agent/loop.go`)** — `Agent.Run` menambah pesan user → cek auto-compaction → prune tool output lama → `Provider.ChatStream` → kumpulkan event teks/thinking/tool call/usage → tambah pesan assistant → jika ada tool call, jalankan paralel lewat `Registry` + `SessionContext` dan tambah pesan tool → `drainQueuedPrompts` menyuntikkan pesan antrean sebagai user message lalu lanjut loop → selesai. Pesan persisten disimpan ke `Store` bila `Config.Store`/`SessionID` diisi. `NewSession`/`RestoreSession` mengganti ikatan sesi, riwayat, pin, dan counter untuk `/new` & `/sessions`.
2. **Eksekusi tool (`internal/tools`)** — `Boundary.Resolve` → `AuthorizeRead`/`AuthorizeWrite` sesuai mode → `FileLockMap.Lock` → snapshot pra-ubah (write/edit) → atomic write / `bash` process group (`Setpgid`, timeout 30s maks 120s, head+tail >300 baris) → diff/read-dedup. Approval memakai `SessionContext.Approve`; `Agent.buildSessionContext` meneruskan `Config.Approve` yang diisi TUI lewat `MakeApprovalFunc` atau CLI headless lewat `cliApprovalFunc`.
3. **TUI (`internal/tui/model.go`, `runner.go`, `commands.go`)** — `tui.Run` menjalankan program alternate screen dan memasang `program.Send` sebagai pengirim event; `submitInput` memanggil `StartAgentRun` (mengikat context program + approval bridge) sehingga event agent masuk `Update`; input saat agent berjalan masuk `PromptQueue`; `Update` menangani shortcut, picker, autocomplete, approval queue, promosi `[Queued]` pasca-drain, follow-up run sisa antrean, serta routing slash command lewat `DefaultSlashHandler`. `View` merender header, viewport/modal, input, dan status bar; `tea.NewProgram` tidak dipanggil di luar `tui.Run`.
4. **Slash command (`internal/tui/commands.go`)** — `executeSlashCommand` memanggil handler lalu menerapkan outcome (clear chat, sesi baru, mode/model/thinking, pin, picker, usage, notice). `/sessions`/picker memuat ulang riwayat + pin dari SQLite ke agent (`RestoreSession`); `/new` membuat baris `sessions` baru dan memanggil `Agent.NewSession`; `/undo` memulihkan file snapshot giliran; `/pin` menyinkronkan `Model.pins`, `Agent` pin, dan tabel `pins`; `/export` menulis transkrip Markdown; `/init` menulis `AGENT.md` lewat scanner + 1 completion.
5. **CLI (`cmd/apollo/main.go`)** — `run` memuat config, me-resolve provider/model aktif (auto-pilih bila tunggal), membuka `sessions.db`, me-resolve sesi (`--session`/`--continue`/baru), menyusun system prompt + skill, merangkai tool registry + compaction completer + subagent runner provider-backed, lalu: mode headless mencetak output akhir ke stdout; mode interaktif menjalankan `tui.Run` (sesi dilanjutkan lewat `Model.LoadSession`). Prompt headless dapat berasal dari `-p`, stdin pipa, atau gabungan keduanya.
6. **MCP (`internal/mcp`)** — `DefaultClient` berdiri sendiri (lazy connect, `StripSchema`); belum ada jembatan ke tool registry atau agent.

## Belum Diimplementasikan (Sisi Kode)

- Tool `mcp` yang membungkus `internal/mcp.Client` ke `tools.Registry`.
- Dynamic external plugins, lifecycle hooks (`before_bash`, `after_edit`), Markdown custom commands, `/reload` (Fase 11 / `Plan_v1.1.md`).
- `self_source_dir`, `/rebuild` test-gated, atomic swap + `syscall.Exec` hot-restart (Fase 12 / `Plan_v1.1.md`).

## Build & Verifikasi

```bash
CGO_ENABLED=0 go build ./...
go vet ./...
CGO_ENABLED=0 go test -count=1 ./...
go test -race -count=1 ./internal/agent/ ./internal/tui/
make install   # memasang binary ke ~/.local/bin/apollo
```

</file>

<file path="BUILD_PROGRESS.md">
# Build Progress — Apollo

Status berdasarkan audit kode saat ini (2026-12-29). Seluruh paket lolos `CGO_ENABLED=0 go build ./...`, `go vet ./...`, `CGO_ENABLED=0 go test -count=1 ./...`, dan `go test -race -count=1 ./internal/agent/ ./internal/tui/` (race bersih). Binary `apollo` v1.0.0 terpasang di `~/.local/bin/apollo`.

- **Fase 1 (`internal/config`, `internal/db`, `cmd/apollo`) — DONE.** Config `0600` + ekspansi env di memori, `compact_model`, `subagent_model`, provider/thinking profile, serta SQLite (`sessions`, `messages`, `pins`, `file_snapshots`) dengan unit test.
- **Fase 2 (`internal/prompt`) — DONE.** Instruksi global/proyek (`AGENT.md`/`CLAUDE.md`/`CRUSH.md`), `CacheablePrefix` & `DynamicSuffix` (`/pin`), progressive disclosure `SKILL.md`, `ScanProject`, dan `GenerateInit` dengan `InitCompleter` + unit test. Implementasi konkret `InitCompleter` untuk `/init` ada di `internal/tui/commands.go`.
- **Fase 3 (`internal/provider`) — DONE.** Adapter streaming OpenAI (`/chat/completions` & `/responses`) dan Anthropic (`/messages`, extended thinking, prompt caching), normalisasi thinking lintas vendor, auto-detect/override thinking, `HybridTokenCounter`, retry backoff, `BuildFromConfig`, dan unit test. One-shot completion memakai `ChatStream` yang dikumpulkan.
- **Fase 4 (`internal/tools`) — DONE.** `read_file`, `write_file`, `edit_file` (exact single-match + unified diff + atomic write + per-file mutex + snapshot), `grep`/`glob` (`rg` + fallback Go, `.gitignore`), `load_skill`, `Boundary`, `Registry` (`sync.RWMutex`), fondasi 4-mode permission, snapshot per-turn, dan unit test.
- **Fase 5 (`internal/tools/bash.go`) — DONE.** `bash` dengan process group (`Setpgid`), timeout default 30s/maks 120s, head+tail truncation >300 baris, guardrail 4 mode, blokir perintah fatal, dan unit test.
- **Fase 6 (`internal/mcp`, `internal/tools/task.go`) — DONE (paket).** MCP client lazy stdio & HTTP + `StripSchema` + unit test; `task` sub-agent (`MaxDepth = 1`, anti-rekursi, maks 10 iterasi, `explore`/`worker`, eksekusi tool paralel, `subagent_model`) + unit test. Runner konkret `providerSubagentRunner` kini diinjeksi oleh `cmd/apollo`. Catatan: MCP client belum dibungkus sebagai tool `mcp` di `tools.Registry` dan belum dipanggil agent.
- **Fase 7 (`internal/agent`) — DONE.** Agentic loop, eksekusi tool paralel, `PromptQueue` + injeksi antar-turn, pembatalan `context.WithCancel`, prune output tool lama (`>= 6` giliran), compaction 5 bagian (pertahankan 2 giliran terakhir + `/pin`, auto-compact 80%), penyimpanan pesan ke `Store`, dan unit test. Completer compaction provider-backed kini diinjeksi oleh `cmd/apollo` (fallback 5 bagian tetap ada).
- **Fase 8 (`internal/tui`) — DONE.** TUI lengkap: `Model`/`View`/shortcut/picker/queue, runner `tui.Run`, pengiriman event via `program.Send`, approval tool via `MakeApprovalFunc`, konfirmasi Admin, `Alt+T`/`/think`, pergantian model/provider atomik, `[Queued]` promote, follow-up run, ID blok monoton unik.
- **Fase 9 (`internal/tui` slash commands) — DONE.** `NewDefaultSlashHandler()` menangani `/mode`, `/model`, `/think`, `/compact`, `/usage`, `/undo`, `/pin`, `/init`, `/skills`, `/setup`, `/sessions`, `/new` & `/clear`, `/export`, `/help`, lengkap dengan sesi SQLite, snapshot rollback, pin sync, dan usage per model.
- **Fase 10 (`cmd/apollo`) — DONE.** Entrypoint CLI lengkap: flag `-p` (headless one-shot), `--continue` (sesi SQLite terbaru), `--session <id>` (sesi spesifik), `--version`, `--help`, positional prompt, dan pembacaan stdin pipa sebagai konteks tambahan. Wiring: `config.LoadFile` (`~/.config/apollo/config.json`), `sessions.db` mode `0600`, `provider.BuildFromConfig` (auto-pilih provider/model tunggal), `tools.NewDefaultPhase6Registry` + `providerSubagentRunner`, `prompt.DiscoverSkills`/`prompt.Build`, `agent.ContextManager` + `providerCompactionCompleter`, load/restore riwayat + pin SQLite, `tui.NewModel` + `tui.LoadSession` + `tui.Run`, serta `cliApprovalFunc` (`/dev/tty`, deny aman non-interaktif) dan penanganan sinyal. Binary terpasang via `make install` ke `~/.local/bin/apollo` (v1.0.0, terverifikasi `apollo --version`).
- **Perbaikan UX TUI (2026-12-29) — DONE.** Memperbaiki konflik `tea.KeyCtrlM` yang identik dengan `tea.KeyEnter` (Enter sebelumnya membuka model picker sehingga `/mode`, `/model`, dan pengiriman chat tidak berjalan); shortcut picker model dipindah ke `Ctrl+P`. Autocomplete slash command exact-match kini dieksekusi langsung oleh Enter, textarea hanya menampilkan satu penanda `› ` pada baris pertama (bukan di setiap baris), dan picker model dapat di-scroll dengan jendela baris yang muat di terminal, kursor awal pada model aktif, serta dukungan PgUp/PgDown/Home/End. `buildModelOptions` kini mengurutkan semua model alfabetis. Test regresi ditambahkan di `internal/tui/input_test.go` dan `cmd/apollo/main_test.go`; binary `~/.local/bin/apollo` sudah di-install ulang.
- **Perbaikan UX TUI lanjutan (2026-12-29) — DONE.** Menghapus `glamour.WithAutoStyle()` (query OSC 11 yang menyebabkan respons terminal `]11;rgb:...` masuk ke prompt dan memblokir `Ctrl+C`) dan menggantinya dengan `WithStandardStyle("dark")`; menambah indikator loading ber-spinner + elapsed time saat menunggu model; blok thinking running/complete bisa di-expand/collapse via `Ctrl+O` dengan hint; label assistant memakai nama model aktif; prompt box tetap ringkas 3 baris dengan viewport chat mengisi ruang vertikal; status bar penuh selebar terminal; `/think` membuka picker thinking interaktif hasil auto-detect level model aktif (plus validasi `/think <level>` dan siklus `Alt+T` sesuai level tersedia). Test regresi ditambahkan di `internal/tui/input_test.go`; binary `~/.local/bin/apollo` di-install ulang.
- **Fase 11–12 (`Plan_v1.1.md`) — BELUM.** Belum ada dynamic plugin, lifecycle hook, Markdown custom command, `/reload`, `self_source_dir`, atau `/rebuild`. Satu komponen yang sudah ada: `tools.Registry` sudah memakai `sync.RWMutex`.

## File per Fase

- Fase 1: `cmd/apollo/main.go`, `internal/config/config.go`, `internal/config/config_test.go`, `internal/db/db.go`, `internal/db/db_test.go`, `go.mod`, `go.sum`, `Makefile`, `.gitignore`.
- Fase 2: `internal/prompt/prompt.go`, `internal/prompt/skills.go`, `internal/prompt/init.go`, `internal/prompt/prompt_test.go`.
- Fase 3: `internal/provider/{types,registry,openai,anthropic,normalize,retry,tokens}.go`, `internal/provider/provider_test.go`.
- Fase 4: `internal/tools/{types,boundary,read_file,write_file,edit_file,search,load_skill}.go`, `internal/tools/tools_test.go`.
- Fase 5: `internal/tools/bash.go`.
- Fase 6: `internal/mcp/{types,client}.go`, `internal/mcp/mcp_test.go`, `internal/tools/task.go`, `internal/tools/task_test.go`.
- Fase 7: `internal/agent/{loop,queue,context_manager}.go`, `internal/agent/agent_test.go`.
- Fase 8: `internal/tui/{types,styles,autocomplete,model,runner}.go`, `internal/tui/tui_test.go`, `internal/tui/runner_test.go`; penyesuaian `internal/agent/loop.go`.
- Fase 9: `internal/tui/commands.go`, `internal/tui/commands_test.go`; perubahan `internal/tui/model.go`, `internal/tui/types.go`, `internal/agent/loop.go`.
- Fase 10: `cmd/apollo/main.go` (implementasi penuh), `cmd/apollo/main_test.go` (baru; headless/pipe, `--continue`, `--session`, validasi flag, adapter provider-backed), `internal/tui/commands.go` (tambah `Model.LoadSession` untuk resume sesi dari CLI).
- Perbaikan UX TUI: `internal/tui/model.go` (fix Enter vs Ctrl+M, Ctrl+P, autocomplete exact-match, textarea prompt tunggal, picker scrollable + kursor model aktif + PgUp/PgDown/Home/End, spinner loading, label model, thinking expand/collapse, layout prompt/status penuh), `internal/tui/styles.go` (fixed dark glamour style, LoadingStyle), `internal/tui/commands.go` (`/help` Ctrl+P, label model saat load session), `internal/tui/types.go` (komentar + spinnerTickMsg), `internal/tui/input_test.go` (baru), `internal/tui/tui_test.go`, `internal/tui/runner_test.go`, `internal/tui/commands_test.go`, `cmd/apollo/main.go` (`buildModelOptions` terurut), `cmd/apollo/main_test.go`.

## Catatan

- Verifikasi penutupan Fase 10: `CGO_ENABLED=0 go build ./...` exit 0, `go vet ./...` exit 0, `CGO_ENABLED=0 go test -count=1 ./...` lulus semua paket (termasuk test entrypoint CLI baru), `go test -race -count=1 ./internal/agent/ ./internal/tui/` lulus tanpa race. `make install` membangun dan memasang `~/.local/bin/apollo`; `apollo --version` → `apollo 1.0.0`.
- `ARCHITECTURE.md` sudah diperbarui sesuai kondisi Fase 10 selesai.
- Catatan lingkungan: cache Go di `~/.cache/go-build` pernah dibersihkan karena disk `/home` penuh; verifikasi bisa memakai `GOCACHE=/tmp/apollo-gocache` bila perlu.
- Langkah berikutnya sesuai `Plan_v1.1.md`: Fase 11 (dynamic plugin, lifecycle hook, Markdown custom command, `/reload`). Pastikan safety checkpoint v1.0 (commit git baseline) sebelum mulai.

## Handoff Prompt Fase 11

```text
Baca @ARCHITECTURE.md, @BUILD_PROGRESS.md, dan @Plan_v1.1.md. Proyek v1.0 (Fase 1–10) sudah stabil dan binary apollo terpasang di ~/.local/bin/apollo. Kerjakan FASE 11 sampai tuntas sesuai seluruh aturan di @Plan_v1.1.md (dynamic external plugins, lifecycle hooks, Markdown custom commands, /reload), verifikasi `CGO_ENABLED=0 go build ./...`, `go vet ./...`, dan `CGO_ENABLED=0 go test -count=1 ./...`, lalu perbarui @ARCHITECTURE.md dan @BUILD_PROGRESS.md. Jangan kerjakan Fase 12.
```

</file>

<file path="go.mod">
module github.com/apollo-cli/apollo

go 1.24.4

require (
	github.com/charmbracelet/bubbles v1.0.1
	github.com/charmbracelet/bubbletea v1.3.11
	github.com/charmbracelet/glamour v1.0.1
	github.com/charmbracelet/lipgloss v1.1.1
	github.com/pmezard/go-difflib v1.0.0
	modernc.org/sqlite v1.36.3
)

require (
	github.com/alecthomas/chroma/v2 v2.20.0 // indirect
	github.com/atotto/clipboard v0.1.4 // indirect
	github.com/aymanbagabas/go-osc52/v2 v2.0.1 // indirect
	github.com/aymerick/douceur v0.2.0 // indirect
	github.com/charmbracelet/colorprofile v0.4.1 // indirect
	github.com/charmbracelet/x/ansi v0.11.6 // indirect
	github.com/charmbracelet/x/cellbuf v0.0.15 // indirect
	github.com/charmbracelet/x/exp/slice v0.0.0-20250327172914-2fdc97757edf // indirect
	github.com/charmbracelet/x/term v0.2.2 // indirect
	github.com/clipperhouse/displaywidth v0.9.0 // indirect
	github.com/clipperhouse/stringish v0.1.1 // indirect
	github.com/clipperhouse/uax29/v2 v2.5.0 // indirect
	github.com/dlclark/regexp2 v1.11.5 // indirect
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/erikgeiser/coninput v0.0.0-20211004153227-1c3628e74d0f // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/gorilla/css v1.0.1 // indirect
	github.com/lucasb-eyer/go-colorful v1.3.0 // indirect
	github.com/mattn/go-isatty v0.0.20 // indirect
	github.com/mattn/go-localereader v0.0.1 // indirect
	github.com/mattn/go-runewidth v0.0.19 // indirect
	github.com/microcosm-cc/bluemonday v1.0.27 // indirect
	github.com/muesli/ansi v0.0.0-20230316100256-276c6243b2f6 // indirect
	github.com/muesli/cancelreader v0.2.2 // indirect
	github.com/muesli/reflow v0.3.0 // indirect
	github.com/muesli/termenv v0.16.0 // indirect
	github.com/ncruces/go-strftime v0.1.9 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/xo/terminfo v0.0.0-20220910002029-abceb7e1c41e // indirect
	github.com/yuin/goldmark v1.7.13 // indirect
	github.com/yuin/goldmark-emoji v1.0.6 // indirect
	golang.org/x/exp v0.0.0-20231006140011-7918f672742d // indirect
	golang.org/x/net v0.38.0 // indirect
	golang.org/x/sys v0.38.0 // indirect
	golang.org/x/term v0.36.0 // indirect
	golang.org/x/text v0.30.0 // indirect
	modernc.org/libc v1.61.13 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.8.2 // indirect
)

</file>

<file path="go.sum">
github.com/MakeNowJust/heredoc v1.0.0 h1:cXCdzVdstXyiTqTvfqk9SDHpKNjxuom+DOlyEeQ4pzQ=
github.com/MakeNowJust/heredoc v1.0.0/go.mod h1:mG5amYoWBHf8vpLOuehzbGGw0EHxpZZ6lCpQ4fNJ8LE=
github.com/alecthomas/assert/v2 v2.11.0 h1:2Q9r3ki8+JYXvGsDyBXwH3LcJ+WK5D0gc5E8vS6K3D0=
github.com/alecthomas/assert/v2 v2.11.0/go.mod h1:Bze95FyfUr7x34QZrjL+XP+0qgp/zg8yS+TtBj1WA3k=
github.com/alecthomas/chroma/v2 v2.20.0 h1:sfIHpxPyR07/Oylvmcai3X/exDlE8+FA820NTz+9sGw=
github.com/alecthomas/chroma/v2 v2.20.0/go.mod h1:e7tViK0xh/Nf4BYHl00ycY6rV7b8iXBksI9E359yNmA=
github.com/alecthomas/repr v0.5.1 h1:E3G4t2QbHTSNpPKBgMTln5KLkZHLOcU7r37J4pXBuIg=
github.com/alecthomas/repr v0.5.1/go.mod h1:Fr0507jx4eOXV7AlPV6AVZLYrLIuIeSOWtW57eE/O/4=
github.com/atotto/clipboard v0.1.4 h1:EH0zSVneZPSuFR11BlR9YppQTVDbh5+16AmcJi4g1z4=
github.com/atotto/clipboard v0.1.4/go.mod h1:ZY9tmq7sm5xIbd9bOK4onWV4S6X0u6GY7Vn0Yu86PYI=
github.com/aymanbagabas/go-osc52/v2 v2.0.1 h1:HwpRHbFMcZLEVr42D4p7XBqjyuxQH5SMiErDT4WkJ2k=
github.com/aymanbagabas/go-osc52/v2 v2.0.1/go.mod h1:uYgXzlJ7ZpABp8OJ+exZzJJhRNQ2ASbcXHWsFqH8hp8=
github.com/aymanbagabas/go-udiff v0.3.1 h1:LV+qyBQ2pqe0u42ZsUEtPiCaUoqgA9gYRDs3vj1nolY=
github.com/aymanbagabas/go-udiff v0.3.1/go.mod h1:G0fsKmG+P6ylD0r6N/KgQD/nWzgfnl8ZBcNLgcbrw8E=
github.com/aymerick/douceur v0.2.0 h1:Mv+mAeH1Q+n9Fr+oyamOlAkUNPWPlA8PPGR0QAaYuPk=
github.com/aymerick/douceur v0.2.0/go.mod h1:wlT5vV2O3h55X9m7iVYN0TBM0NH/MmbLnd30/FjWUq4=
github.com/charmbracelet/bubbles v1.0.1 h1:qs8FBY+RDyVk8jjBpRrgD/nHByC4H/zmMKjYA2zmrSw=
github.com/charmbracelet/bubbles v1.0.1/go.mod h1:frF1RaGf3Mz2DyR4s/oORhQ9ifUyAmglYkSF0JtV5Jc=
github.com/charmbracelet/bubbletea v1.3.11 h1:WwUn0joW0ZisQUYyXsBHcl2LJTOzq9vSevGgDLe0KXk=
github.com/charmbracelet/bubbletea v1.3.11/go.mod h1:TiVTK59qKm3OEDVl4ZlLSU5wPe+y/7qLi0b++1R95jk=
github.com/charmbracelet/colorprofile v0.4.1 h1:a1lO03qTrSIRaK8c3JRxJDZOvhvIeSco3ej+ngLk1kk=
github.com/charmbracelet/colorprofile v0.4.1/go.mod h1:U1d9Dljmdf9DLegaJ0nGZNJvoXAhayhmidOdcBwAvKk=
github.com/charmbracelet/glamour v1.0.1 h1:iPSdXMW5ZX0+prEz1z/j9p43RZJ6XQgtwdbksULDbuw=
github.com/charmbracelet/glamour v1.0.1/go.mod h1:7ylh17rYWnLUxl4dkJA2GJ1n20FujlNy3oZgWV4DJDs=
github.com/charmbracelet/lipgloss v1.1.1 h1:VIoGs3r434Pg4i5ce7w4HwUponuyIPuTNwQz9J5tC+A=
github.com/charmbracelet/lipgloss v1.1.1/go.mod h1:0nOWKgJ7Z/lEEavTZvkdAYjDpKTlbkqRv8zerAqtye8=
github.com/charmbracelet/x/ansi v0.11.6 h1:GhV21SiDz/45W9AnV2R61xZMRri5NlLnl6CVF7ihZW8=
github.com/charmbracelet/x/ansi v0.11.6/go.mod h1:2JNYLgQUsyqaiLovhU2Rv/pb8r6ydXKS3NIttu3VGZQ=
github.com/charmbracelet/x/cellbuf v0.0.15 h1:ur3pZy0o6z/R7EylET877CBxaiE1Sp1GMxoFPAIztPI=
github.com/charmbracelet/x/cellbuf v0.0.15/go.mod h1:J1YVbR7MUuEGIFPCaaZ96KDl5NoS0DAWkskup+mOY+Q=
github.com/charmbracelet/x/exp/golden v0.0.0-20241011142426-46044092ad91 h1:payRxjMjKgx2PaCWLZ4p3ro9y97+TVLZNaRZgJwSVDQ=
github.com/charmbracelet/x/exp/golden v0.0.0-20241011142426-46044092ad91/go.mod h1:wDlXFlCrmJ8J+swcL/MnGUuYnqgQdW9rhSD61oNMb6U=
github.com/charmbracelet/x/exp/slice v0.0.0-20250327172914-2fdc97757edf h1:rLG0Yb6MQSDKdB52aGX55JT1oi0P0Kuaj7wi1bLUpnI=
github.com/charmbracelet/x/exp/slice v0.0.0-20250327172914-2fdc97757edf/go.mod h1:B3UgsnsBZS/eX42BlaNiJkD1pPOUa+oF1IYC6Yd2CEU=
github.com/charmbracelet/x/term v0.2.2 h1:xVRT/S2ZcKdhhOuSP4t5cLi5o+JxklsoEObBSgfgZRk=
github.com/charmbracelet/x/term v0.2.2/go.mod h1:kF8CY5RddLWrsgVwpw4kAa6TESp6EB5y3uxGLeCqzAI=
github.com/clipperhouse/displaywidth v0.9.0 h1:Qb4KOhYwRiN3viMv1v/3cTBlz3AcAZX3+y9OLhMtAtA=
github.com/clipperhouse/displaywidth v0.9.0/go.mod h1:aCAAqTlh4GIVkhQnJpbL0T/WfcrJXHcj8C0yjYcjOZA=
github.com/clipperhouse/stringish v0.1.1 h1:+NSqMOr3GR6k1FdRhhnXrLfztGzuG+VuFDfatpWHKCs=
github.com/clipperhouse/stringish v0.1.1/go.mod h1:v/WhFtE1q0ovMta2+m+UbpZ+2/HEXNWYXQgCt4hdOzA=
github.com/clipperhouse/uax29/v2 v2.5.0 h1:x7T0T4eTHDONxFJsL94uKNKPHrclyFI0lm7+w94cO8U=
github.com/clipperhouse/uax29/v2 v2.5.0/go.mod h1:Wn1g7MK6OoeDT0vL+Q0SQLDz/KpfsVRgg6W7ihQeh4g=
github.com/dlclark/regexp2 v1.11.5 h1:Q/sSnsKerHeCkc/jSTNq1oCm7KiVgUMZRDUoRu0JQZQ=
github.com/dlclark/regexp2 v1.11.5/go.mod h1:DHkYz0B9wPfa6wondMfaivmHpzrQ3v9q8cnmRbL6yW8=
github.com/dustin/go-humanize v1.0.1 h1:GzkhY7T5VNhEkwH0PVJgjz+fX1rhBrR7pRT3mDkpeCY=
github.com/dustin/go-humanize v1.0.1/go.mod h1:Mu1zIs6XwVuF/gI1OepvI0qD18qycQx+mFykh5fBlto=
github.com/erikgeiser/coninput v0.0.0-20211004153227-1c3628e74d0f h1:Y/CXytFA4m6baUTXGLOoWe4PQhGxaX0KpnayAqC48p4=
github.com/erikgeiser/coninput v0.0.0-20211004153227-1c3628e74d0f/go.mod h1:vw97MGsxSvLiUE2X8qFplwetxpGLQrlU1Q9AUEIzCaM=
github.com/google/pprof v0.0.0-20250317173921-a4b03ec1a45e h1:ijClszYn+mADRFY17kjQEVQ1XRhq2/JR1M3sGqeJoxs=
github.com/google/pprof v0.0.0-20250317173921-a4b03ec1a45e/go.mod h1:boTsfXsheKC2y+lKOCMpSfarhxDeIzfZG1jqGcPl3cA=
github.com/google/uuid v1.6.0 h1:NIvaJDMOsjHA8n1jAhLSgzrAzy1Hgr+hNrb57e+94F0=
github.com/google/uuid v1.6.0/go.mod h1:TIyPZe4MgqvfeYDBFedMoGGpEw/LqOeaOT+nhxU+yHo=
github.com/gorilla/css v1.0.1 h1:ntNaBIghp6JmvWnxbZKANoLyuXTPZ4cAMlo6RyhlbO8=
github.com/gorilla/css v1.0.1/go.mod h1:BvnYkspnSzMmwRK+b8/xgNPLiIuNZr6vbZBTPQ2A3b0=
github.com/hexops/gotextdiff v1.0.3 h1:gitA9+qJrrTCsiCl7+kh75nPqQt1cx4ZkudSTLoUqJM=
github.com/hexops/gotextdiff v1.0.3/go.mod h1:pSWU5MAI3yDq+fZBTazCSJysOMbxWL1BSow5/V2vxeg=
github.com/lucasb-eyer/go-colorful v1.3.0 h1:2/yBRLdWBZKrf7gB40FoiKfAWYQ0lqNcbuQwVHXptag=
github.com/lucasb-eyer/go-colorful v1.3.0/go.mod h1:R4dSotOR9KMtayYi1e77YzuveK+i7ruzyGqttikkLy0=
github.com/mattn/go-isatty v0.0.20 h1:xfD0iDuEKnDkl03q4limB+vH+GxLEtL/jb4xVJSWWEY=
github.com/mattn/go-isatty v0.0.20/go.mod h1:W+V8PltTTMOvKvAeJH7IuucS94S2C6jfK/D7dTCTo3Y=
github.com/mattn/go-localereader v0.0.1 h1:ygSAOl7ZXTx4RdPYinUpg6W99U8jWvWi9Ye2JC/oIi4=
github.com/mattn/go-localereader v0.0.1/go.mod h1:8fBrzywKY7BI3czFoHkuzRoWE9C+EiG4R1k4Cjx5p88=
github.com/mattn/go-runewidth v0.0.12/go.mod h1:RAqKPSqVFrSLVXbA8x7dzmKdmGzieGRCM46jaSJTDAk=
github.com/mattn/go-runewidth v0.0.19 h1:v++JhqYnZuu5jSKrk9RbgF5v4CGUjqRfBm05byFGLdw=
github.com/mattn/go-runewidth v0.0.19/go.mod h1:XBkDxAl56ILZc9knddidhrOlY5R/pDhgLpndooCuJAs=
github.com/microcosm-cc/bluemonday v1.0.27 h1:MpEUotklkwCSLeH+Qdx1VJgNqLlpY2KXwXFM08ygZfk=
github.com/microcosm-cc/bluemonday v1.0.27/go.mod h1:jFi9vgW+H7c3V0lb6nR74Ib/DIB5OBs92Dimizgw2cA=
github.com/muesli/ansi v0.0.0-20230316100256-276c6243b2f6 h1:ZK8zHtRHOkbHy6Mmr5D264iyp3TiX5OmNcI5cIARiQI=
github.com/muesli/ansi v0.0.0-20230316100256-276c6243b2f6/go.mod h1:CJlz5H+gyd6CUWT45Oy4q24RdLyn7Md9Vj2/ldJBSIo=
github.com/muesli/cancelreader v0.2.2 h1:3I4Kt4BQjOR54NavqnDogx/MIoWBFa0StPA8ELUXHmA=
github.com/muesli/cancelreader v0.2.2/go.mod h1:3XuTXfFS2VjM+HTLZY9Ak0l6eUKfijIfMUZ4EgX0QYo=
github.com/muesli/reflow v0.3.0 h1:IFsN6K9NfGtjeggFP+68I4chLZV2yIKsXJFNZ+eWh6s=
github.com/muesli/reflow v0.3.0/go.mod h1:pbwTDkVPibjO2kyvBQRBxTWEEGDGq0FlB1BIKtnHY/8=
github.com/muesli/termenv v0.16.0 h1:S5AlUN9dENB57rsbnkPyfdGuWIlkmzJjbFf0Tf5FWUc=
github.com/muesli/termenv v0.16.0/go.mod h1:ZRfOIKPFDYQoDFF4Olj7/QJbW60Ol/kL1pU3VfY/Cnk=
github.com/ncruces/go-strftime v0.1.9 h1:bY0MQC28UADQmHmaF5dgpLmImcShSi2kHU9XLdhx/f4=
github.com/ncruces/go-strftime v0.1.9/go.mod h1:Fwc5htZGVVkseilnfgOVb9mKy6w1naJmn9CehxcKcls=
github.com/pmezard/go-difflib v1.0.0 h1:4DBwDE0NGyQoBHbLQYPwSUPoCMWR5BEzIk/f1lZbAQM=
github.com/pmezard/go-difflib v1.0.0/go.mod h1:iKH77koFhYxTK1pcRnkKkqfTogsbg7gZNVY4sRDYZ/4=
github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec h1:W09IVJc94icq4NjY3clb7Lk8O1qJ8BdBEF8z0ibU0rE=
github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec/go.mod h1:qqbHyh8v60DhA7CoWK5oRCqLrMHRGoxYCSS9EjAz6Eo=
github.com/rivo/uniseg v0.1.0/go.mod h1:J6wj4VEh+S6ZtnVlnTBMWIodfgj8LQOQFoIToxlJtxc=
github.com/rivo/uniseg v0.2.0/go.mod h1:J6wj4VEh+S6ZtnVlnTBMWIodfgj8LQOQFoIToxlJtxc=
github.com/rivo/uniseg v0.4.7 h1:WUdvkW8uEhrYfLC4ZzdpI2ztxP1I582+49Oc5Mq64VQ=
github.com/rivo/uniseg v0.4.7/go.mod h1:FN3SvrM+Zdj16jyLfmOkMNblXMcoc8DfTHruCPUcx88=
github.com/xo/terminfo v0.0.0-20220910002029-abceb7e1c41e h1:JVG44RsyaB9T2KIHavMF/ppJZNG9ZpyihvCd0w101no=
github.com/xo/terminfo v0.0.0-20220910002029-abceb7e1c41e/go.mod h1:RbqR21r5mrJuqunuUZ/Dhy/avygyECGrLceyNeo4LiM=
github.com/yuin/goldmark v1.7.13 h1:GPddIs617DnBLFFVJFgpo1aBfe/4xcvMc3SB5t/D0pA=
github.com/yuin/goldmark v1.7.13/go.mod h1:ip/1k0VRfGynBgxOz0yCqHrbZXhcjxyuS66Brc7iBKg=
github.com/yuin/goldmark-emoji v1.0.6 h1:QWfF2FYaXwL74tfGOW5izeiZepUDroDJfWubQI9HTHs=
github.com/yuin/goldmark-emoji v1.0.6/go.mod h1:ukxJDKFpdFb5x0a5HqbdlcKtebh086iJpI31LTKmWuA=
golang.org/x/exp v0.0.0-20231006140011-7918f672742d h1:jtJma62tbqLibJ5sFQz8bKtEM8rJBtfilJ2qTU199MI=
golang.org/x/exp v0.0.0-20231006140011-7918f672742d/go.mod h1:ldy0pHrwJyGW56pPQzzkH36rKxoZW1tw7ZJpeKx+hdo=
golang.org/x/mod v0.28.0 h1:gQBtGhjxykdjY9YhZpSlZIsbnaE2+PgjfLWUQTnoZ1U=
golang.org/x/mod v0.28.0/go.mod h1:yfB/L0NOf/kmEbXjzCPOx1iK1fRutOydrCMsqRhEBxI=
golang.org/x/net v0.38.0 h1:vRMAPTMaeGqVhG5QyLJHqNDwecKTomGeqbnfZyKlBI8=
golang.org/x/net v0.38.0/go.mod h1:ivrbrMbzFq5J41QOQh0siUuly180yBYtLp+CKbEaFx8=
golang.org/x/sync v0.17.0 h1:l60nONMj9l5drqw6jlhIELNv9I0A4OFgRsG9k2oT9Ug=
golang.org/x/sync v0.17.0/go.mod h1:9KTHXmSnoGruLpwFjVSX0lNNA75CykiMECbovNTZqGI=
golang.org/x/sys v0.0.0-20210809222454-d867a43fc93e/go.mod h1:oPkhp1MJrh7nUepCBck5+mAzfO9JrbApNNgaTdGDITg=
golang.org/x/sys v0.6.0/go.mod h1:oPkhp1MJrh7nUepCBck5+mAzfO9JrbApNNgaTdGDITg=
golang.org/x/sys v0.38.0 h1:3yZWxaJjBmCWXqhN1qh02AkOnCQ1poK6oF+a7xWL6Gc=
golang.org/x/sys v0.38.0/go.mod h1:OgkHotnGiDImocRcuBABYBEXf8A9a87e/uXjp9XT3ks=
golang.org/x/term v0.36.0 h1:zMPR+aF8gfksFprF/Nc/rd1wRS1EI6nDBGyWAvDzx2Q=
golang.org/x/term v0.36.0/go.mod h1:Qu394IJq6V6dCBRgwqshf3mPF85AqzYEzofzRdZkWss=
golang.org/x/text v0.30.0 h1:yznKA/E9zq54KzlzBEAWn1NXSQ8DIp/NYMy88xJjl4k=
golang.org/x/text v0.30.0/go.mod h1:yDdHFIX9t+tORqspjENWgzaCVXgk0yYnYuSZ8UzzBVM=
golang.org/x/tools v0.37.0 h1:DVSRzp7FwePZW356yEAChSdNcQo6Nsp+fex1SUW09lE=
golang.org/x/tools v0.37.0/go.mod h1:MBN5QPQtLMHVdvsbtarmTNukZDdgwdwlO5qGacAzF0w=
modernc.org/cc/v4 v4.24.4 h1:TFkx1s6dCkQpd6dKurBNmpo+G8Zl4Sq/ztJ+2+DEsh0=
modernc.org/cc/v4 v4.24.4/go.mod h1:uVtb5OGqUKpoLWhqwNQo/8LwvoiEBLvZXIQ/SmO6mL0=
modernc.org/ccgo/v4 v4.23.16 h1:Z2N+kk38b7SfySC1ZkpGLN2vthNJP1+ZzGZIlH7uBxo=
modernc.org/ccgo/v4 v4.23.16/go.mod h1:nNma8goMTY7aQZQNTyN9AIoJfxav4nvTnvKThAeMDdo=
modernc.org/fileutil v1.3.0 h1:gQ5SIzK3H9kdfai/5x41oQiKValumqNTDXMvKo62HvE=
modernc.org/fileutil v1.3.0/go.mod h1:XatxS8fZi3pS8/hKG2GH/ArUogfxjpEKs3Ku3aK4JyQ=
modernc.org/gc/v2 v2.6.3 h1:aJVhcqAte49LF+mGveZ5KPlsp4tdGdAOT4sipJXADjw=
modernc.org/gc/v2 v2.6.3/go.mod h1:YgIahr1ypgfe7chRuJi2gD7DBQiKSLMPgBQe9oIiito=
modernc.org/libc v1.61.13 h1:3LRd6ZO1ezsFiX1y+bHd1ipyEHIJKvuprv0sLTBwLW8=
modernc.org/libc v1.61.13/go.mod h1:8F/uJWL/3nNil0Lgt1Dpz+GgkApWh04N3el3hxJcA6E=
modernc.org/mathutil v1.7.1 h1:GCZVGXdaN8gTqB1Mf/usp1Y/hSqgI2vAGGP4jZMCxOU=
modernc.org/mathutil v1.7.1/go.mod h1:4p5IwJITfppl0G4sUEDtCr4DthTaT47/N3aT6MhfgJg=
modernc.org/memory v1.8.2 h1:cL9L4bcoAObu4NkxOlKWBWtNHIsnnACGF/TbqQ6sbcI=
modernc.org/memory v1.8.2/go.mod h1:ZbjSvMO5NQ1A2i3bWeDiVMxIorXwdClKE/0SZ+BMotU=
modernc.org/opt v0.1.4 h1:2kNGMRiUjrp4LcaPuLY2PzUfqM/w9N23quVwhKt5Qm8=
modernc.org/opt v0.1.4/go.mod h1:03fq9lsNfvkYSfxrfUhZCWPk1lm4cq4N+Bh//bEtgns=
modernc.org/sortutil v1.2.1 h1:+xyoGf15mM3NMlPDnFqrteY07klSFxLElE2PVuWIJ7w=
modernc.org/sortutil v1.2.1/go.mod h1:7ZI3a3REbai7gzCLcotuw9AC4VZVpYMjDzETGsSMqJE=
modernc.org/sqlite v1.36.3 h1:qYMYlFR+rtLDUzuXoST1SDIdEPbX8xzuhdF90WsX1ss=
modernc.org/sqlite v1.36.3/go.mod h1:ADySlx7K4FdY5MaJcEv86hTJ0PjedAloTUuif0YS3ws=
modernc.org/strutil v1.2.1 h1:UneZBkQA+DX2Rp35KcM69cSsNES9ly8mQWD71HKlOA0=
modernc.org/strutil v1.2.1/go.mod h1:EHkiggD70koQxjVdSBM3JKM7k6L0FbGE5eymy9i3B9A=
modernc.org/token v1.1.0 h1:Xl7Ap9dKaEs5kLoOQeQmPWevfnk/DM5qcLcYlA8ys6Y=
modernc.org/token v1.1.0/go.mod h1:UGzOrNV1mAFSEB63lOFHIpNRUVMvYTc6yu1SMY/XTDM=

</file>

<file path="Makefile">
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin

.PHONY: build test vet install

build:
	CGO_ENABLED=0 go build -o apollo ./cmd/apollo

test:
	CGO_ENABLED=0 go test ./...

vet:
	CGO_ENABLED=0 go vet ./...

install:
	install -d "$(DESTDIR)$(BINDIR)"
	CGO_ENABLED=0 go build -o "$(DESTDIR)$(BINDIR)/apollo" ./cmd/apollo

</file>

<file path="Plan.md">
# MASTER PLAN: `apollo` — Ultra-Lightweight, Token-Efficient AI Coding Agent Harness (10-Phase Stateful Handoff)

Bangun aplikasi CLI AI Agent Harness siap produksi (*production-ready*) bernama **`apollo`** menggunakan **Go (Golang 1.24+)**, dioptimalkan khusus untuk **Linux (POSIX shell, ringan dijalankan di distro ringan seperti antiX Linux)** sebagai satu file *binary* native tanpa CGO (`CGO_ENABLED=0`).

---

## ATURAN KERJA WAJIB (STATEFUL 10-PHASE HANDOFF)
1. **Kerjakan HANYA SATU FASE per sesi.** Jangan melompat ke fase berikutnya dalam sesi yang sama.
2. **Jangan menebak atau meninggalkan stub kosong.** Semua kode pada fase aktif harus lengkap, bersih, tanpa `// TODO` fiktif atau placeholder kosong.
3. **Syarat Sah Selesai ("Definition of Done") tiap fase:**
   - Seluruh file pada fase aktif berhasil dikompilasi (`CGO_ENABLED=0 go build ./...` exit code 0).
   - Unit test untuk logika kritis pada fase tersebut lulus (`CGO_ENABLED=0 go test -count=1 ./...` exit code 0).
   - Tidak ada *unused import* atau *compile warning* (`go vet ./...` bersih).
4. **Protokol Penutupan Fase (Wajib sebelum mengakhiri respons):**
   - Perbarui **`ARCHITECTURE.md`** (ringkas & padat: daftar paket, *struct* utama, *interface* publik, dan kontrak antar-modul agar sesi berikutnya tidak perlu membaca ulang seluruh file Go).
   - Perbarui **`BUILD_PROGRESS.md`** berisi:
     - Status Fase yang baru selesai (`DONE` + hasil `go build`/`go test`).
     - Daftar file yang dibuat/diubah pada fase tersebut.
     - **Handoff Prompt Fase Berikutnya** yang siap dipanggil dengan `@BUILD_PROGRESS.md` pada sesi baru.
   - Beri tahu user secara jelas bahwa fase selesai dan mereka bisa membuka **sesi baru** untuk melanjutkan ke fase berikutnya.

---

## SPESIFIKASI ARSITEKTUR TERKUNCI (`apollo`)

### 1. Runtime, TUI, & Interaksi Pengguna
- **OS & Build:** Linux-first (POSIX shell), Go 1.24+ murni tanpa CGO (`CGO_ENABLED=0`), instalasi bersih via `Makefile` (`make install` ke `~/.local/bin/apollo`).
- **Full-Screen TUI (Alternate Screen):** Menggunakan Charm `bubbletea`, `lipgloss`, `bubbles`, dan `glamour` (Markdown + syntax highlighting). Area chat *scrollable* di atas, kotak input *multi-line* (*bracketed paste* + autocomplete `@namafile` & `/command`), dan *status bar* tetap di bawah.
- **Collapsible Thinking & Tool Blocks:** Proses *thinking/reasoning* dan eksekusi *tool* secara default tampil ringkas dalam 1 baris (`▶ Thinking (3.8s)...` atau `✓ Edited internal/agent/loop.go (+14 -4)`), dan dapat di-expand/collapse menggunakan shortcut (`Ctrl+O`) untuk melihat isi *thinking* atau *unified diff* lengkap.
- **Status Bar & Usage Tracking:**
  - Status bar wajib menampilkan: `[Model Aktif] | [Mode: Plan/Normal/YOLO/Admin] | [Think: Level] | [Used/Max Context (%)]` (dengan warna badge khusus saat mode `Plan` atau `Admin`).
  - Perintah `/usage` menampilkan rincian lengkap token sesi (`input`, `output`, `reasoning`, `cache_read`, dan rincian per model).
- **Keyboard Shortcuts & Interactive Pickers:**
  - `Shift+Tab` atau `/mode` (interactive picker / `/mode <nama>`): Mengganti mode operasi (`Plan` → `Normal` → `YOLO` secara siklus via `Shift+Tab`, serta pemilihan interaktif seluruh 4 mode termasuk `Admin` via `/mode`).
  - `Ctrl+M` atau `/model`: Membuka *interactive picker* untuk mengganti model atau provider secara *seamless* di tengah sesi.
  - `Alt+T` atau `/think <level>`: Mengubah level *thinking / reasoning effort* (`none` → `low` → `medium` → `high` → `xhigh` → `max`).
  - `/new` (alias `/clear`): Memulai sesi baru yang bersih di dalam TUI tanpa keluar aplikasi.
  - `/sessions`: Membuka *interactive picker* untuk memilih & memuat ulang sesi tersimpan dari SQLite.
- **OpenCode-Style Prompt Queue (Mid-Stream Steering):**
  - Kotak input TUI tetap aktif (*non-blocking*) saat agen sedang *streaming* atau mengeksekusi *tool*.
  - Jika user menekan `Enter` saat agen masih berjalan: masukkan pesan ke *thread-safe FIFO Queue*, tampilkan secara visual di area chat dengan badge `[Queued]`, dan jangan memutus *tool* yang sedang aktif menulis file.
  - **Titik Injeksi:** Di dalam *agentic loop* (`internal/agent`), tepat setelah *tool execution* atau *assistant turn* selesai (sebelum iterasi LLM berikutnya dimulai), periksa antrean; jika ada pesan, keluarkan dari antrean (*dequeue*), ubah status tampilan menjadi pesan user normal, lalu langsung lanjutkan *loop* dengan konteks baru tersebut.
  - Sediakan mekanisme *pop/edit* (tekan `Up` saat input kosong) untuk menarik kembali pesan terakhir dari antrean ke kotak input jika user ingin mengubahnya sebelum terkirim.
- **Kontrol Sesi & Headless Mode:**
  - `Esc` membatalkan *stream* atau proses *tool* aktif seketika (`context.WithCancel`) tanpa menutup aplikasi.
  - `Ctrl+C` pertama membersihkan input (dengan hint keluar); *double `Ctrl+C`* keluar bersih dari aplikasi.
  - Mode *headless/pipe*: `apollo -p "instruksi"` atau `cat error.log | apollo -p "analisa"` berjalan tanpa TUI dan mencetak output akhir ke `stdout`, serta `--continue` untuk melanjutkan sesi terakhir.

### 2. Dual Provider Adapter, Thinking Router, & Auto-Retry
- **Konfigurasi (`~/.config/apollo/config.json`):** Zero-config *first run* (otomatis membuat template rapi dengan izin file `0600` jika belum ada), mendukung referensi environment variable (`"$OPENROUTER_API_KEY"`), banyak *custom provider*, `compact_model`, dan `subagent_model`.
- **Dual Protocol:**
  - **OpenAI-Compatible** (`/v1/chat/completions` & `/v1/responses`) untuk OpenRouter, DeepSeek, Ollama, LM Studio, proxy kustom, dsb.
  - **Anthropic Messages API** (`/v1/messages`) dengan dukungan penuh *Extended Thinking* dan *Prompt Caching* (`cache_control`).
- **Seamless Model Switching (`/model` & `Ctrl+M`):** Bisa ganti model atau provider di tengah sesi tanpa menghapus riwayat percakapan (otomatis menormalisasi *thinking blocks* lintas vendor agar tidak memicu API error).
- **Dynamic Thinking / Effort:** Auto-detect kemampuan *reasoning* dari nama/ID model + *override* eksplisit per model di `config.json` (`thinking_levels`: `["none", "low", "medium", "high", "xhigh", "max"]`, `reasoning_effort`, `budget_tokens`), bisa diubah instan via `Alt+T` atau `/think <level>`.
- **Auto-Retry:** *Exponential backoff retry* otomatis untuk error jaringan sementara dan HTTP `429` / `502` / `503` / `529`.

### 3. Sistem Hemat Token, Instruksi Proyek (`AGENT.md`), & Agent Skills (`SKILL.md`)
- **Hierarki Instruksi Proyek Tertinggi (`AGENT.md`):**
  - Membaca `~/.config/apollo/AGENT.md` (global) dan `AGENT.md` (fallback ke `CLAUDE.md` / `CRUSH.md`) di root proyek.
  - Ditempatkan di posisi **otoritas tertinggi** pada bagian paling atas *system prompt* (dengan directive eksplisit bahwa aturan ini mengungguli kebiasaan default agen) serta diaktifkan *prompt caching*.
  - Perintah `/init` menjalankan *deterministic project scanner* (maks kedalaman 3 level + baca file manifes kunci) lalu melakukan 1 kali panggilan LLM untuk men-generate `AGENT.md`.
- **Agent Skills (`SKILL.md` — Progressive Disclosure):**
  - Memindai `~/.config/apollo/skills/*/SKILL.md` dan `.apollo/skills/*/SKILL.md`.
  - Parse YAML frontmatter (`name`, `description`) dan menyuntikkan hanya daftar ringkas `name: description` ke *system prompt* agar super hemat token.
  - Menyediakan tool `load_skill` dan slash command `/skills` untuk memuat instruksi lengkap `SKILL.md` hanya saat relevan dengan tugas aktif.
- **Hybrid Token Counter:** Menggunakan *actual API `usage`* sebagai *ground truth* + *local fast estimator* (`~3.5 chars/token` untuk kode) tanpa embed kamus raksasa.
- **Auto-Dedup File Reads:** Melacak hash/mtime file yang sudah dibaca dalam sesi; jika belum berubah pada rentang baris yang sama, kembalikan pesan hemat token alih-alih mengirim ulang isi file.
- **Tool Output Pruning:** Memadatkan *tool output* lama (> 6 giliran) menjadi ringkasan satu baris (`[Pruned output of <tool_name> (<N> lines) to save context tokens]`).
- **Smart Compaction (`/compact` & Auto-Trigger 80%):**
  - Menggunakan `compact_model` (fallback ke model aktif) untuk merangkum riwayat lama menjadi **5 bagian terstruktur**: *(1) Tujuan & Scope User, (2) Arsitektur & Keputusan Teknis, (3) Daftar File & Perubahan Spesifik, (4) Error/Kendala Terakhir, (5) Langkah Selanjutnya*.
  - Mempertahankan **2 giliran percakapan terakhir secara utuh** dan selalu menjaga catatan `/pin` agar tidak pernah terhapus.

### 4. Core Tools, Surgical Edit, Sub-Agent, MCP, & 4-Mode Permission Engine
- **Core Tools (Parallel Execution via Goroutines):**
  - `read_file`: `offset` & `limit`, nomor baris (`1 | ...`), *smart truncation* (> 500 baris).
  - `edit_file`: **Surgical search-and-replace** (`old_string` -> `new_string`), validasi *exact single match* (`strings.Count == 1`), *unified diff* (`github.com/pmezard/go-difflib`), **Atomic Write** (`temp file + os.Rename`), dan **Per-File Mutex Lock** agar paralel tetap aman.
  - `write_file`: *Atomic write* + *per-file mutex* + snapshot untuk `/undo`.
  - `bash`: *Default timeout* 30s (maks 120s), *process group kill* (`Setpgid`) agar anak proses mati bersih, dan *output truncation* (*Head + Tail* > 300 baris).
  - `grep` & `glob`: Membungkus `ripgrep` (`rg`) dengan fallback Go `filepath.WalkDir`, menghormati `.gitignore` + *default ignore list* (`.git`, `node_modules`, `vendor`, `dist`, binary).
  - `task` (**Sub-Agent**): *Single-level isolated sub-agent* (`MaxDepth = 1`, anti-rekursi, batas 10 iterasi, `subagent_model` opsional), dapat dipanggil paralel banyak sekaligus, mendukung `mode: "explore"` (default *read-only*) dan `mode: "worker"` (menggunakan *mutex* & snapshot yang sama, mengikuti aturan *permission* mode aktif).
  - `load_skill`: Memuat instruksi lengkap dari `SKILL.md` secara *on-demand*.
- **MCP Client (`stdio` & `http`):** *Lazy / on-demand loading* dengan *stripped schema* agar hemat token.
- **4-Mode Permission Engine (`Plan`, `Normal`, `YOLO`, `Admin`):**
  - **`Plan` Mode (Read-Only Planning ala OpenCode):** Tools baca (`read_file`, `grep`, `glob`, `load_skill`) berjalan otomatis; `edit_file` dan `write_file` diblokir (kecuali menulis file rencana `.apollo/plan.md` jika diizinkan); `bash` hanya mengizinkan perintah *read-only* aman (`git status`, `git diff`, `git log`, `ls`, `pwd`, `cat`, `head`, `tail`, `which`) dan memblokir perintah yang mengubah state. Agen fokus menyusun rencana matang sebelum eksekusi.
  - **`Normal` Mode (Default Terbatas & Aman):** Tools baca di dalam folder proyek otomatis jalan; setiap `edit_file`, `write_file`, dan perintah `bash` wajib meminta konfirmasi user (`[y/N]`); akses luar proyek wajib izin; perintah destruktif fatal (`rm -rf /`, `mkfs`, `dd`, `sudo`, akses `~/.ssh`) diblokir.
  - **`YOLO` Mode (Auto-Execute + Delete Guard):** `edit_file`, `write_file`, dan `bash` di dalam folder proyek berjalan otomatis tanpa meminta izin, **kecuali** jika mendeteksi operasi penghapusan file/direktori (`rm`, `rmdir`, `unlink`, `shred`, `git rm`, `git clean`, `find ... -delete`, atau perintah destruktif sistem) yang wajib tetap meminta izin user (`[y/N]`).
  - **`Admin` Mode (Unrestricted High-Risk):** Tanpa batasan mutlak (bisa akses luar folder proyek, menjalankan perintah sistem, dan menghapus file tanpa konfirmasi per langkah). Mengaktifkan mode ini (via `/mode admin` atau memilih `Admin` di `/mode` picker) wajib menampilkan dialog peringatan risiko tinggi satu kali (`[y/N]`) dan menampilkan indikator merah mencolok di *status bar*.
- **Per-Turn Atomic `/undo`:** SQLite (`modernc.org/sqlite`) menyimpan `file_snapshots` per-turn sehingga `/undo` membatalkan seluruh perubahan file dalam 1 giliran secara atomik, plus `/undo list` untuk memilih titik mundur.
- **Slash Commands Lengkap:** `/mode`, `/model`, `/think`, `/compact`, `/usage`, `/undo`, `/pin`, `/init`, `/skills`, `/setup`, `/sessions`, `/new` (alias `/clear`), `/export`, `/help`.

---

## PETA 10 FASE EKSEKUSI

**Status audit kode saat ini (2026-12-29):** `[DONE]` = implementasi paket dan unit test tersedia; `[SEBAGIAN]` = sebagian komponen tersedia; `[BELUM]` = belum ada implementasi. Build, vet, dan seluruh unit test yang ada lulus.

- **FASE 1 — Fondasi Proyek, Config, & SQLite Store [DONE]:** Inisialisasi `go.mod`, `Makefile`, struktur direktori (`cmd/apollo`, `internal/...`), `internal/config` (zero-config first run `0600`, `$ENV_VAR` expansion, custom providers, model thinking profiles, `compact_model`, `subagent_model`), dan `internal/db` (SQLite schema: sessions, messages, pins, file_snapshots per-turn) + unit test. *(Catatan: `cmd/apollo/main.go` masih stub.)*
- **FASE 2 — System Prompt Hierarchy (`AGENT.md`), `SKILL.md` Loader, & `/init` Scanner [DONE]:** Implementasi `internal/prompt` (memuat global & proyek `AGENT.md` / `CLAUDE.md` / `CRUSH.md` sebagai otoritas tertinggi + `/pin`), parser *progressive disclosure* `SKILL.md` (`name` + `description` frontmatter), deterministic project scanner + single-call `/init` generator, dan unit test. *(Catatan: `InitCompleter` baru interface; belum ada implementasi konkret/handler `/init`.)*
- **FASE 3 — Dual Provider Adapters (OpenAI & Anthropic) + Thinking & Retry [DONE]:** Implementasi `internal/provider` (`Provider` interface, streaming `ChatStream`, OpenAI `/chat/completions` & `/responses` + Anthropic `/messages` adapters, thinking auto-detect + override, thinking block normalization lintas vendor, hybrid token counter, dan exponential backoff auto-retry) + unit test. *(Catatan: belum ada adapter non-streaming konkret untuk `InitCompleter`/`CompactionCompleter`/`SubagentRunner`.)*
- **FASE 4 — Core File & Search Tools + Surgical Edit + Atomic Snapshot [DONE]:** Implementasi `internal/tools` untuk `read_file`, `write_file`, `edit_file` (surgical exact single-match + unified diff), `grep`, `glob` (`rg` + fallback), dan `load_skill`, lengkap dengan per-file mutex, atomic write (`temp + rename`), fondasi *4-Mode Permission Engine* (`Plan`, `Normal`, `YOLO`, `Admin`), dan snapshot per-turn + unit test.
- **FASE 5 — Bash Execution Tool (`PGID` + Timeout + Head/Tail) & 4-Mode Guardrails [DONE]:** Implementasi `bash` tool di `internal/tools` dengan *process group* (`Setpgid`), *timeout* 30s (maks 120s), *head+tail* output truncation, penegakan aturan *4-Mode Permission* (*read-only* di `Plan`, konfirmasi tiap perintah di `Normal`, *auto-allow* kecuali penghapusan file di `YOLO`, *unrestricted* di `Admin`), dan *project-root boundary* + unit test.
- **FASE 6 — MCP Client (`stdio` & `http`) & Sub-Agent (`task` Tool) [DONE]:** Implementasi `internal/mcp` (lazy loading + stripped schema) dan `task` tool (`MaxDepth = 1`, parallel execution, `explore` & `worker` modes, isolated context, `subagent_model`) + unit test. *(Catatan: MCP client belum dibungkus tool `mcp` di `tools.Registry` dan belum dipanggil agent; `SubagentRunner` belum ada implementasi konkret.)*
- **FASE 7 — Agentic Loop, Prompt Queue, Auto-Dedup, Pruning, & Smart Compaction [DONE]:** Implementasi `internal/agent` (parallel tool calling via goroutines, thread-safe FIFO Prompt Queue injeksi antar-turn, `context.WithCancel` stop, auto-dedup file reads, tool output pruning > 6 turns, `/compact` + auto-compact 80% dengan 5-section structured summary + keep last 2 turns + `/pin` preservation) + unit test. *(Catatan: auto-dedup ada di `internal/tools/read_file.go` via `SessionContext`; prune memakai `age >= 6`; compaction memakai fallback summary bila `Completer` tidak diset; `Agent` belum punya wiring `ApprovalFunc`.)*
- **FASE 8 — Full-Screen TUI (Bubble Tea + Lip Gloss + Glamour) [SEBAGIAN]:** Implementasi `internal/tui` (alternate screen, collapsible thinking/tool blocks via `Ctrl+O`, non-blocking input + visual `[Queued]` badge + `Up` dequeue edit, status bar `[Model | Mode: Plan/Normal/YOLO/Admin | Think | Context%]`, `@file` & `/` autocomplete, `Shift+Tab` mode cycle, `Ctrl+M` model picker, `Alt+T` thinking cycle, `Esc` stop, double `Ctrl+C` exit). *(Catatan: komponen `Model`/`View`/shortcut/picker/queue sudah ada dan teruji; runner `tea.NewProgram`/alternate screen belum ada dan belum terhubung ke entrypoint.)*
- **FASE 9 — Slash Commands (`/mode`, `/model`, `/think`, `/compact`, `/usage`, `/init`, `/skills`, `/undo`, `/pin`, `/export`, `/setup`, `/sessions`, `/new`) [BELUM]:** Integrasi seluruh *slash command* & *interactive pickers/wizards* (termasuk `/mode` picker dengan peringatan konfirmasi `Admin`, `/model` picker, `/sessions` picker, dan `/new` sesi baru) ke TUI dan backend + unit test. *(Catatan: hanya fallback `/new`, `/clear`, `/model`, `/mode`, `/think` di TUI; `SlashHandler` belum ada implementasi konkret; `/new` belum membuat sesi SQLite baru dan `/sessions` belum memuat ulang riwayat.)*
- **FASE 10 — Entrypoint CLI (`--continue`, Headless `-p` / Pipe Mode) & Production Hardening [BELUM]:** Finalisasi `cmd/apollo/main.go`, mode *one-shot/pipe* (`-p` / `stdin`), `--continue`, verifikasi menyeluruh `CGO_ENABLED=0 go build ./...`, `go vet ./...`, `CGO_ENABLED=0 go test -count=1 ./...`, dan `make install` ke `~/.local/bin/apollo`. *(Catatan: `main.go` masih stub `exit 1`; belum ada flag/headless/pipe; binary belum terpasang di `~/.local/bin/apollo`.)*

**Status Fase 11–12 (`Plan_v1.1.md`):** BELUM dikerjakan — belum ada dynamic external plugins, lifecycle hooks, Markdown custom commands, `/reload`, `self_source_dir`, `--session`, maupun `/rebuild`; satu komponen yang sudah ada adalah `tools.Registry` yang sudah memakai `sync.RWMutex`.

</file>

<file path="Plan_v1.1.md">
# EXPANSION PLAN v1.1: `apollo` — Self-Hosting Dynamic Plugins & Test-Gated Self-Rebuild (Fase 11 & 12)

Dokumen ini adalah rencana ekspansi **v1.1** untuk `apollo` setelah **FASE 1 – FASE 10** (v1.0) selesai, teruji stabil, dan terinstal di `~/.local/bin/apollo`.
Ekspansi ini dirancang agar dapat dieksekusi langsung menggunakan **`apollo` itu sendiri (*self-hosting / bootstrapping*)** di dalam direktori `/home/nihongo/Dokumen/Apollo`.

---

## SYARAT WAJIB SEBELUM MEMULAI v1.1 (SAFETY CHECKPOINT)
Sebelum menjalankan Fase 11, pastikan titik aman v1.0 sudah terkunci:
1. Pastikan seluruh **Fase 1 – Fase 10** berstatus `DONE` di `BUILD_PROGRESS.md` dan binary `apollo` sudah terinstal di `~/.local/bin/apollo`.
2. Buat Git checkpoint v1.0 di root proyek (`/home/nihongo/Dokumen/Apollo`):
   ```bash
   git init && git add . && git commit -m "chore: v1.0 stable baseline before v1.1 expansion"
   ```
   *(Jika eksperimen gagal, kamu selalu bisa kembali ke kondisi stabil dengan `git reset --hard HEAD`)*

---

## ATURAN KERJA WAJIB (STATEFUL HANDOFF)
1. **Kerjakan HANYA SATU FASE per sesi.**
2. **Syarat Sah Selesai ("Definition of Done"):**
   - `CGO_ENABLED=0 go build ./...` lulus tanpa error (exit code 0).
   - `go vet ./...` bersih tanpa warning.
   - `CGO_ENABLED=0 go test -count=1 ./...` lulus 100% termasuk unit test baru untuk fitur Fase 11 / Fase 12.
3. **Protokol Penutupan Fase:** Perbarui `ARCHITECTURE.md` dan `BUILD_PROGRESS.md` sebelum menutup sesi.

---

## FASE 11 — Dynamic External Plugins, Lifecycle Hooks, & Markdown Custom Commands

**Tujuan:** Memberikan kemampuan ekstensi *live* tanpa kompilasi ulang maupun *restart* aplikasi, dengan tetap menjaga keamanan *concurrency* dan efisiensi token.

### Spesifikasi Teknis Fase 11:
1. **Thread-Safe `ToolRegistry` (`sync.RWMutex`):**
   - Bungkus pendaftaran dan eksekusi *tool* dengan `sync.RWMutex` agar proses `/reload` tidak pernah bertabrakan (*race condition*) dengan *goroutine* yang sedang menjalankan *parallel tool calling*.
2. **Dynamic Executable Tool Plugins (`~/.config/apollo/plugins/<nama>/`):**
   - Setiap folder plugin berisi `plugin.json` (`name`, `description`, `command`, `args`, `parameters` JSON Schema, `timeout_sec`) dan skrip/binary executable (Bash, Python, Go, dll.).
   - Komunikasi menggunakan **JSON over `stdin` / `stdout`** (mengirim argumen JSON ke `stdin`, membaca hasil teks/JSON dari `stdout`).
   - Output plugin wajib melewati *smart truncation* dan batas *timeout* yang sama seperti `bash` agar tidak membanjiri *context window*.
   - Hanya mendaftarkan ringkasan skema minimalis (*stripped schema*) ke LLM untuk menghemat token.
3. **Lifecycle Hooks (`~/.config/apollo/hooks.json`):**
   - Mendukung eksekusi skrip otomatis pada event:
     - `before_bash`: Menerima perintah `bash` yang akan dijalankan; jika skrip hook mengembalikan exit code non-zero, blokir perintah dan kirim pesan alasan ke agen.
     - `after_edit`: Dijalankan otomatis setelah `edit_file` atau `write_file` sukses (contoh: menjalankan `gofmt -w <file>`).
4. **Markdown Custom Commands (`~/.config/apollo/commands/<nama>.md`):**
   - Memindai file `.md` di direktori `commands/` (dan `.apollo/commands/` per proyek).
   - Otomatis mendaftarkannya sebagai slash command `/<nama>` di autocomplete TUI; saat dipanggil, isi file `.md` disuntikkan sebagai *prompt template* (mendukung variabel `$ARGUMENTS`).
5. **Hot-Reload (`/reload`):**
   - Menambahkan perintah `/reload` (yang juga dapat dipicu setelah agen membuat plugin/command baru) untuk memuat ulang seluruh *plugins*, *hooks*, *skills*, dan *custom commands* secara *live* tanpa *restart*.

### Prompt Siap Pakai untuk Memulai Fase 11 (Jalankan di dalam `apollo`):
```text
Baca @ARCHITECTURE.md, @BUILD_PROGRESS.md, dan @Plan_v1.1.md. Proyek v1.0 sudah stabil. Kerjakan FASE 11 sampai tuntas sesuai seluruh aturan di @Plan_v1.1.md, verifikasi `CGO_ENABLED=0 go build ./...`, `go vet ./...`, dan `CGO_ENABLED=0 go test -count=1 ./...`, lalu perbarui @ARCHITECTURE.md dan @BUILD_PROGRESS.md.
```

---

## FASE 12 — Test-Gated Self-Rebuild & Hot-Restart (`syscall.Exec`)

**Tujuan:** Mengizinkan `apollo` memodifikasi kode sumber Go miliknya sendiri secara aman dengan gerbang validasi tes otomatis sebelum menimpa *binary* aktif.

### Spesifikasi Teknis Fase 12:
1. **Konfigurasi `self_source_dir`:**
   - Tambahkan field opsional `"self_source_dir"` di `~/.config/apollo/config.json` (contoh: `"/home/nihongo/Dokumen/Apollo"`). Jika kosong, perintah `/rebuild` dinonaktifkan dengan pesan petunjuk jelas.
2. **Session Resume Flag (`--session <id>`):**
   - Tambahkan dukungan flag CLI `--session <id>` pada `cmd/apollo/main.go` agar TUI dapat langsung membuka kembali sesi SQLite spesifik saat *hot-restart*.
3. **Test-Gated Atomic Rebuild (`/rebuild`):**
   - Meminta konfirmasi eksplisit user (`[y/N]`) di TUI sebelum memulai proses *rebuild*.
   - Menjalankan pipeline validasi berurutan di dalam `self_source_dir`:
     1. `go vet ./...`
     2. `CGO_ENABLED=0 go test -count=1 ./...`
     3. `CGO_ENABLED=0 go build -ldflags="-s -w" -o ~/.local/bin/apollo.new ./cmd/apollo`
   - **Self-Bricking Protection:** Jika salah satu langkah di atas gagal, hentikan proses segera, hapus `apollo.new` jika ada, tampilkan log error kompilasi/tes kepada agen agar dapat diperbaiki, dan **pertahankan binary lama tetap utuh 100%**.
   - **Atomic Swap & Hot-Restart:** Jika semua langkah lulus, ganti `~/.local/bin/apollo` dengan `apollo.new` secara atomik (`os.Rename`), tutup koneksi database SQLite dengan bersih, lalu jalankan `syscall.Exec` untuk mengganti proses saat ini dengan `apollo --session <current_session_id>` sehingga percakapan berlanjut mulus dengan versi baru.

### Prompt Siap Pakai untuk Memulai Fase 12 (Jalankan di sesi baru setelah Fase 11 selesai):
```text
Baca @ARCHITECTURE.md, @BUILD_PROGRESS.md, dan @Plan_v1.1.md. Kerjakan FASE 12 sampai tuntas sesuai seluruh aturan di @Plan_v1.1.md, verifikasi `CGO_ENABLED=0 go build ./...`, `go vet ./...`, dan `CGO_ENABLED=0 go test -count=1 ./...`, lalu perbarui @ARCHITECTURE.md dan @BUILD_PROGRESS.md.
```

</file>

<file path="README.md">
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

</file>

<file path=".opencode/skills/browser-control/SKILL.md">
---
name: browser-control
description: Read or organize open browser tabs, open URLs, search recent history, or find text in a page.
---

# Browser Control

## Trigger & Purpose
ALWAYS use this skill when a task requires reading or organizing the user's open browser tabs, opening a URL, checking recent history, or finding text in a page. Use only the listed browser-control tools; they expose no click, typing, navigation-in-tab, or DOM-selector actions.

## Core Workflow (Strict Loop)
1. **Identify:** Call `get-list-of-open-tabs`; use `offset`/`limit` when needed. For history tasks, call `get-recent-browser-history` instead.
2. **Select/open:** Choose the matching `tabId`, or call `open-browser-tab` with the requested URL.
3. **Read minimally:** Call `get-tab-web-content` for page text and links. Use `offset` only after truncation and only if more content is needed.
4. **Act:** Use `find-highlight-in-browser-tab` for locating existing text; use tab organization tools only when requested. These tools cannot interact with page controls.
5. **Verify:** Re-read tab content or the tab list after changes. Screenshot only when visual state is essential.

## Tool Reference Cheat-Sheet

| Tool Name | Required Args | When to use |
|---|---|---|
| `capture-tab-screenshot` | `tabId: number`; optional `format?: "jpeg"\|"png"`, `quality?: number`, `scale?: number` | Inspect visual state; requires per-tab authorization |
| `close-browser-tabs` | `tabIds: number[]` | Close explicitly requested tabs |
| `find-highlight-in-browser-tab` | `tabId: number`, `queryPhrase: string` | Find and highlight existing page text |
| `get-list-of-open-tabs` | none; optional `offset?: number`, `limit?: number` | Identify tabs and IDs |
| `get-recent-browser-history` | none; optional `searchQuery?: string` | Retrieve or search recent history |
| `get-tab-web-content` | `tabId: number`; optional `offset?: number` | Read page text and links |
| `group-browser-tabs` | `tabIds: number[]`; optional `isCollapsed?: boolean`, `groupColor?: "grey"\|"blue"\|"red"\|"yellow"\|"green"\|"pink"\|"purple"\|"cyan"\|"orange"`, `groupTitle?: string` | Group requested tabs |
| `open-browser-tab` | `url: string` | Open a requested website |
| `reorder-browser-tabs` | `tabOrder: number[]` | Reorder tabs as requested |

## Token-Saving Rules (CRITICAL)
- NEVER dump raw HTML; no tool provides it.
- NEVER capture full-page screenshots unless strictly necessary. Screenshot is visible-area only; default JPEG is smaller.
- ALWAYS use `get-tab-web-content` as the lightest page-reading method; request later offsets only when truncated and necessary.
- Use targeted `queryPhrase` with `find-highlight-in-browser-tab`; avoid screenshots for text lookup.
- Limit tab-list pagination to the range needed. Do not repeat calls when existing output answers the task.

## Error Recovery & Edge Cases
- **Element/control not found:** Page controls cannot be clicked or selected with these tools. Read page text/links, try a precise existing-text phrase, or state the limitation; do not invent tool calls.
- **Page/tab unavailable or timeout:** Re-fetch the open-tab list, confirm the `tabId`, then retry once. Open the requested URL in a new tab if appropriate.
- **Modal blocks interaction:** No interaction tool is available. Use the authorized screenshot to inspect if needed; report the blocker or ask the user to dismiss it.
- **Screenshot authorization error:** Ask the user to authorize that tab via the extension toolbar while it is open, then retry; authorization ends on navigation or close.
- **Content truncated:** Continue with `get-tab-web-content` using the returned next offset only when needed.

## Few-Shot Execution Example
**Goal:** Find “Billing” in an open tab → **Tool Call 1:** `get-list-of-open-tabs({})` → **Tool Call 2:** `find-highlight-in-browser-tab({tabId: 12, queryPhrase: "Billing"})` → **Done:** Report the result.

</file>

<file path="cmd/apollo/main.go">
// Command apollo is the terminal coding-agent entrypoint. It wires together
// configuration, SQLite session storage, providers, tools, the system prompt,
// and the full-screen TUI, and also supports one-shot headless/pipe execution.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/prompt"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	"github.com/apollo-cli/apollo/internal/tui"
)

const (
	version                  = "1.0.0"
	defaultMaxContextTokens  = 128000
	sessionIDTitleMaxRunes   = 60
	headlessStdinBannerStart = "Piped input:"
)

var cliSessionSeq atomic.Uint64

const usageText = `Apollo — token-efficient terminal AI coding agent

Usage:
  apollo                         Launch the full-screen TUI
  apollo -p "instruction"        Run headless one-shot mode, print answer to stdout
  cat file | apollo -p "analyze" Run headless with piped stdin as extra context
  apollo --continue              Continue the most recent saved session
  apollo --session <id>          Resume a specific saved SQLite session
  apollo --version               Print version
  apollo --help                  Show this help

Environment:
  XDG_CONFIG_HOME / HOME determine where ~/.config/apollo/config.json and
  ~/.config/apollo/sessions.db live.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	code := run(ctx, os.Args[1:], os.Stdin, isTerminalFile(os.Stdin), os.Stdout, os.Stderr)
	if code != 0 {
		os.Exit(code)
	}
}

type cliOptions struct {
	prompt          string
	continueSession bool
	sessionID       string
	showVersion     bool
}

func parseFlags(args []string, stderr io.Writer) (cliOptions, error) {
	fs := flag.NewFlagSet("apollo", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprint(stderr, usageText)
	}

	var opts cliOptions
	fs.StringVar(&opts.prompt, "p", "", "Run a one-shot headless prompt and print the final answer to stdout")
	fs.BoolVar(&opts.continueSession, "continue", false, "Continue the most recent saved session")
	fs.StringVar(&opts.sessionID, "session", "", "Resume a specific saved SQLite session ID")
	fs.BoolVar(&opts.showVersion, "version", false, "Print version and exit")

	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if strings.TrimSpace(opts.prompt) == "" && fs.NArg() > 0 {
		opts.prompt = strings.Join(fs.Args(), " ")
	}
	if opts.continueSession && strings.TrimSpace(opts.sessionID) != "" {
		return opts, fmt.Errorf("--continue and --session cannot be used together")
	}
	return opts, nil
}

// run executes the CLI and returns a process exit code. It is separated from
// main so flag parsing, headless/pipe behavior, and session resume can be tested
// without spawning a subprocess or the full-screen Bubble Tea renderer.
func run(ctx context.Context, args []string, stdin io.Reader, stdinTTY bool, stdout, stderr io.Writer) int {
	if ctx == nil {
		ctx = context.Background()
	}

	opts, err := parseFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 2
	}
	if opts.showVersion {
		fmt.Fprintf(stdout, "apollo %s\n", version)
		return 0
	}

	headless := strings.TrimSpace(opts.prompt) != "" || !stdinTTY
	var promptText string
	if headless {
		promptText, err = buildHeadlessPrompt(opts.prompt, stdin, stdinTTY)
		if err != nil {
			fmt.Fprintf(stderr, "apollo: %v\n", err)
			return 1
		}
	}

	globalDir, err := resolveGlobalConfigDir()
	if err != nil {
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
	}
	configPath := filepath.Join(globalDir, "config.json")
	cfg, err := config.LoadFile(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
	}

	providerName, model, err := resolveActiveModel(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: %v (config: %s)\n", err, configPath)
		return 1
	}
	prov, err := provider.BuildFromConfig(cfg, providerName, nil)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: build provider %q: %v\n", providerName, err)
		return 1
	}

	projectRoot, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "apollo: resolve working directory: %v\n", err)
		return 1
	}
	projectRoot, err = resolveProjectRoot(projectRoot)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: resolve project root: %v\n", err)
		return 1
	}

	if err := os.MkdirAll(globalDir, 0700); err != nil {
		fmt.Fprintf(stderr, "apollo: create config directory: %v\n", err)
		return 1
	}
	storePath := filepath.Join(globalDir, "sessions.db")
	store, err := db.Open(storePath)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: open session store: %v\n", err)
		return 1
	}
	defer store.Close()
	_ = os.Chmod(storePath, 0600)

	sess, resumed, err := resolveSession(store, opts, headless, promptText)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
	}

	boundary, err := tools.NewBoundary(projectRoot)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
	}
	locks := tools.NewFileLockMap()
	runner := &providerSubagentRunner{prov: prov, defaultModel: model}
	registry, err := tools.NewDefaultPhase6Registry(
		boundary,
		locks,
		globalDir,
		runner,
		model,
		cfg.SubagentModel,
	)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: register tools: %v\n", err)
		return 1
	}

	skills, err := prompt.DiscoverSkills(globalDir, projectRoot)
	if err != nil {
		fmt.Fprintf(stderr, "apollo: discover skills: %v\n", err)
		return 1
	}
	sysPrompt, err := prompt.Build(prompt.BuildOptions{
		ProjectRoot:     projectRoot,
		GlobalConfigDir: globalDir,
		Skills:          skills,
	})
	if err != nil {
		fmt.Fprintf(stderr, "apollo: build system prompt: %v\n", err)
		return 1
	}

	contextManager := agent.NewContextManager(agent.ContextConfig{
		MaxContextTokens: defaultMaxContextTokens,
		CompactModel:     cfg.CompactModel,
		DefaultModel:     model,
		Completer: providerCompactionCompleter{
			prov:         prov,
			defaultModel: model,
		},
	})
	queue := agent.NewPromptQueue()

	ag := agent.New(agent.Config{
		Provider:         prov,
		Registry:         registry,
		Boundary:         boundary,
		Locks:            locks,
		Queue:            queue,
		ContextManager:   contextManager,
		Store:            store,
		SessionID:        sess.ID,
		ActiveModel:      model,
		MaxContextTokens: defaultMaxContextTokens,
		AppConfig:        cfg,
		PermissionMode:   tools.ModeNormal,
		SystemPrefix:     sysPrompt.CacheablePrefix,
		SystemSuffix:     sysPrompt.DynamicSuffix,
		ThinkingLevel:    provider.ThinkingNone,
	})

	var pins []string
	if resumed {
		history, loadedPins, nextTurn, loadErr := loadSessionState(store, sess.ID)
		if loadErr != nil {
			fmt.Fprintf(stderr, "apollo: load session %s: %v\n", sess.ID, loadErr)
			return 1
		}
		ag.RestoreSession(sess.ID, history, loadedPins, nextTurn)
		pins = loadedPins
	} else {
		ag.NewSession(sess.ID)
		ag.SetPins(nil)
	}

	if headless {
		ag.SetApprovalFunc(cliApprovalFunc(stderr))
		return runHeadless(ctx, ag, promptText, stdout, stderr)
	}

	return runTUI(ctx, tui.Options{
		Agent:            ag,
		Queue:            queue,
		Store:            store,
		Config:           cfg,
		ProjectRoot:      projectRoot,
		GlobalConfigDir:  globalDir,
		SessionID:        sess.ID,
		SessionTitle:     sess.Title,
		ActiveProvider:   providerName,
		ActiveModel:      model,
		Models:           buildModelOptionsWithFetched(cfg, providerName, model, fetchProviderModels(ctx, providerName, cfg.Providers[providerName])),
		PermissionMode:   tools.ModeNormal,
		ThinkingLevel:    provider.ThinkingNone,
		MaxContextTokens: defaultMaxContextTokens,
		UsedContext:      ag.ContextUsed(),
		InitialPins:      pins,
	}, sess, resumed, stderr)
}

func isTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func resolveGlobalConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(dir, "apollo"), nil
}

func resolveProjectRoot(wd string) (string, error) {
	if strings.TrimSpace(wd) == "" {
		return "", fmt.Errorf("working directory is empty")
	}
	abs, err := filepath.Abs(wd)
	if err != nil {
		return "", err
	}
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		return eval, nil
	}
	return abs, nil
}

// resolveActiveModel validates the configured provider/model pair. When a
// single provider or model is configured, it is selected automatically.
func resolveActiveModel(cfg config.Config) (string, string, error) {
	providerName := strings.TrimSpace(cfg.Provider)
	if providerName == "" && len(cfg.Providers) == 1 {
		for name := range cfg.Providers {
			providerName = strings.TrimSpace(name)
		}
	}
	if providerName == "" {
		return "", "", fmt.Errorf("no provider configured; set \"provider\" (or configure exactly one provider) in config.json")
	}

	model := strings.TrimSpace(cfg.Model)
	if model == "" && len(cfg.Models) == 1 {
		for name := range cfg.Models {
			model = strings.TrimSpace(name)
		}
	}
	if model == "" {
		return "", "", fmt.Errorf("no model configured; set \"model\" in config.json")
	}
	return providerName, model, nil
}

func fetchProviderModels(ctx context.Context, providerName string, p config.Provider) []string {
	if strings.TrimSpace(p.BaseURL) == "" {
		providerType := strings.ToLower(strings.TrimSpace(p.Type))
		if providerType == "" {
			providerType = strings.ToLower(strings.TrimSpace(providerName))
		}
		switch providerType {
		case "openai":
			p.BaseURL = "https://api.openai.com/v1"
		case "openrouter":
			p.BaseURL = "https://openrouter.ai/api/v1"
		case "anthropic":
			p.BaseURL = "https://api.anthropic.com/v1"
		case "ollama":
			p.BaseURL = "http://localhost:11434/v1"
		}
	}
	if strings.TrimSpace(p.BaseURL) == "" {
		return nil
	}
	base := strings.TrimRight(p.BaseURL, "/")
	if strings.HasSuffix(base, "/v1") {
		base += "/models"
	} else {
		base += "/v1/models"
	}
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		},
	}
	req, err := http.NewRequestWithContext(c, http.MethodGet, base, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&body) != nil {
		return nil
	}
	out := make([]string, 0, len(body.Data))
	for _, m := range body.Data {
		if strings.TrimSpace(m.ID) != "" {
			out = append(out, m.ID)
		}
	}
	return out
}

func buildModelOptions(cfg config.Config, activeProvider, activeModel string) []tui.ModelOption {
	return buildModelOptionsWithFetched(cfg, activeProvider, activeModel, nil)
}

func buildModelOptionsWithFetched(cfg config.Config, activeProvider, activeModel string, fetched []string) []tui.ModelOption {
	modelSet := make(map[string]bool)
	var models []string
	addModel := func(m string) {
		m = strings.TrimSpace(m)
		if m == "" || modelSet[m] {
			return
		}
		modelSet[m] = true
		models = append(models, m)
	}
	if len(fetched) > 0 {
		for _, name := range fetched {
			addModel(name)
		}
	} else {
		for name := range cfg.Models {
			addModel(name)
		}
	}
	addModel(activeModel)
	sort.Strings(models)

	providerSet := make(map[string]bool)
	var providers []string
	addProvider := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || providerSet[p] {
			return
		}
		providerSet[p] = true
		providers = append(providers, p)
	}
	addProvider(activeProvider)
	for name := range cfg.Providers {
		addProvider(name)
	}
	sort.Strings(providers)

	seen := make(map[string]bool)
	options := make([]tui.ModelOption, 0, len(providers)*len(models))
	for _, prov := range providers {
		for _, m := range models {
			key := prov + "\x00" + m
			if seen[key] {
				continue
			}
			seen[key] = true
			options = append(options, tui.ModelOption{
				Provider: prov,
				Model:    m,
				Label:    m,
			})
		}
	}
	return options
}

func buildHeadlessPrompt(instruction string, stdin io.Reader, stdinTTY bool) (string, error) {
	instruction = strings.TrimSpace(instruction)
	var piped string
	if !stdinTTY && stdin != nil {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", fmt.Errorf("read stdin: %w", err)
		}
		piped = strings.TrimSpace(string(data))
	}

	switch {
	case instruction != "" && piped != "":
		return instruction + "\n\n" + headlessStdinBannerStart + "\n" + piped, nil
	case instruction != "":
		return instruction, nil
	case piped != "":
		return piped, nil
	default:
		return "", fmt.Errorf("no prompt provided; use -p \"instruction\" or pipe input on stdin")
	}
}

func generateSessionID(now time.Time) string {
	seq := cliSessionSeq.Add(1)
	var suffix string
	buf := make([]byte, 3)
	if _, err := rand.Read(buf); err == nil {
		suffix = hex.EncodeToString(buf)
	}
	if suffix == "" {
		suffix = fmt.Sprintf("%06x", seq)
	}
	return fmt.Sprintf("sess-%s-%s-%d", now.UTC().Format("20060102-150405"), suffix, seq)
}

func deriveSessionTitle(promptText string) string {
	for _, line := range strings.Split(promptText, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		title := strings.Join(fields, " ")
		runes := []rune(title)
		if len(runes) > sessionIDTitleMaxRunes {
			title = string(runes[:sessionIDTitleMaxRunes-1]) + "…"
		}
		if title != "" {
			return title
		}
	}
	return "New session"
}

func resolveSession(store *db.Store, opts cliOptions, headless bool, promptText string) (db.Session, bool, error) {
	if id := strings.TrimSpace(opts.sessionID); id != "" {
		sess, err := store.GetSession(id)
		if err != nil {
			return db.Session{}, false, fmt.Errorf("session %q not found or unreadable: %w", id, err)
		}
		return sess, true, nil
	}
	if opts.continueSession {
		sessions, err := store.ListSessions()
		if err != nil {
			return db.Session{}, false, fmt.Errorf("list sessions: %w", err)
		}
		if len(sessions) > 0 {
			return sessions[0], true, nil
		}
	}

	id := generateSessionID(time.Now())
	title := "New session"
	if headless {
		title = deriveSessionTitle(promptText)
	}
	if err := store.CreateSession(id, title); err != nil {
		return db.Session{}, false, fmt.Errorf("create session: %w", err)
	}
	return db.Session{ID: id, Title: title}, false, nil
}

func loadSessionState(store *db.Store, sessionID string) ([]provider.Message, []string, int64, error) {
	records, err := store.Messages(sessionID)
	if err != nil {
		return nil, nil, 0, err
	}
	history := make([]provider.Message, 0, len(records))
	var maxTurn int64
	for _, rec := range records {
		if rec.Turn > maxTurn {
			maxTurn = rec.Turn
		}
		switch provider.Role(rec.Role) {
		case provider.RoleUser:
			history = append(history, provider.Message{Role: provider.RoleUser, Content: rec.Content})
		case provider.RoleAssistant:
			history = append(history, provider.Message{Role: provider.RoleAssistant, Content: rec.Content})
		}
	}
	pinRecords, err := store.Pins(sessionID)
	if err != nil {
		return nil, nil, 0, err
	}
	pins := make([]string, 0, len(pinRecords))
	for _, p := range pinRecords {
		if text := strings.TrimSpace(p.Content); text != "" {
			pins = append(pins, text)
		}
	}
	return history, pins, maxTurn, nil
}

func runHeadless(ctx context.Context, ag *agent.Agent, promptText string, stdout, stderr io.Writer) int {
	if strings.TrimSpace(promptText) == "" {
		fmt.Fprintln(stderr, "apollo: no prompt provided; use -p \"instruction\" or pipe input on stdin")
		return 1
	}
	finalText, err := ag.Run(ctx, promptText, nil)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			fmt.Fprintln(stderr, "apollo: canceled")
			return 130
		}
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
	}
	if strings.TrimSpace(finalText) != "" {
		fmt.Fprintln(stdout, strings.TrimRight(finalText, "\n"))
	}
	return 0
}

func runTUI(
	ctx context.Context,
	options tui.Options,
	sess db.Session,
	resumed bool,
	stderr io.Writer,
) int {
	model := tui.NewModel(options)
	if resumed {
		if err := model.LoadSession(sess.ID); err != nil {
			fmt.Fprintf(stderr, "apollo: load session %s: %v\n", sess.ID, err)
			return 1
		}
	}
	if err := tui.Run(ctx, model); err != nil {
		if ctx.Err() != nil {
			return 130
		}
		fmt.Fprintf(stderr, "apollo: %v\n", err)
		return 1
	}
	if ctx.Err() != nil {
		return 130
	}
	return 0
}

// cliApprovalFunc implements interactive [y/N] approval for headless mode.
// When no controlling terminal is available (for example piped non-interactive
// execution), risky actions are denied safely.
func cliApprovalFunc(stderr io.Writer) tools.ApprovalFunc {
	return func(ctx context.Context, req tools.ApprovalRequest) (bool, error) {
		summary := strings.TrimSpace(req.Summary)
		if summary == "" {
			summary = fmt.Sprintf("Allow %s on %s?", req.ToolName, req.Path)
		}
		tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			fmt.Fprintf(stderr, "apollo: approval required but no interactive terminal is available: %s\n", summary)
			return false, nil
		}
		defer tty.Close()

		fmt.Fprintf(tty, "\n%s [y/N]: ", summary)
		type result struct {
			line string
			err  error
		}
		ch := make(chan result, 1)
		go func() {
			line, readErr := bufio.NewReader(tty).ReadString('\n')
			ch <- result{line: line, err: readErr}
		}()
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case res := <-ch:
			if res.err != nil && strings.TrimSpace(res.line) == "" {
				return false, nil
			}
			answer := strings.ToLower(strings.TrimSpace(res.line))
			return answer == "y" || answer == "yes", nil
		}
	}
}

// providerCompactionCompleter uses the active provider one-shot streaming call
// to generate the structured 5-section compaction summary.
type providerCompactionCompleter struct {
	prov         provider.Provider
	defaultModel string
}

func (c providerCompactionCompleter) CompleteCompaction(ctx context.Context, model, systemPrompt, transcript string) (string, error) {
	if strings.TrimSpace(model) == "" {
		model = c.defaultModel
	}
	return collectCompletion(ctx, c.prov, provider.ChatRequest{
		Model:         model,
		SystemPrefix:  systemPrompt,
		Messages:      []provider.Message{{Role: provider.RoleUser, Content: transcript}},
		ThinkingLevel: provider.ThinkingNone,
	})
}

// providerSubagentRunner executes one isolated sub-agent model turn using the
// active provider and the requested subagent/default model.
type providerSubagentRunner struct {
	prov         provider.Provider
	defaultModel string
}

func (r *providerSubagentRunner) RunTurn(ctx context.Context, req tools.SubagentTurnRequest) (tools.SubagentTurnResponse, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = r.defaultModel
	}
	if r.prov == nil {
		return tools.SubagentTurnResponse{}, fmt.Errorf("provider is not configured")
	}
	stream, err := r.prov.ChatStream(ctx, provider.ChatRequest{
		Model:         model,
		SystemPrefix:  req.SystemPrompt,
		Messages:      req.Messages,
		Tools:         req.Tools,
		ThinkingLevel: provider.ThinkingNone,
	})
	if err != nil {
		return tools.SubagentTurnResponse{}, err
	}
	var text strings.Builder
	var calls []provider.ToolCall
	for ev := range stream {
		if ctx != nil && ctx.Err() != nil {
			return tools.SubagentTurnResponse{}, ctx.Err()
		}
		switch ev.Type {
		case provider.EventTextDelta:
			text.WriteString(ev.Delta)
		case provider.EventToolCall:
			if ev.ToolCall != nil {
				calls = append(calls, *ev.ToolCall)
			}
		case provider.EventError:
			if ev.Err != nil {
				return tools.SubagentTurnResponse{}, ev.Err
			}
		}
	}
	if ctx != nil && ctx.Err() != nil {
		return tools.SubagentTurnResponse{}, ctx.Err()
	}
	return tools.SubagentTurnResponse{
		Text:      text.String(),
		ToolCalls: calls,
	}, nil
}

func collectCompletion(ctx context.Context, prov provider.Provider, req provider.ChatRequest) (string, error) {
	if prov == nil {
		return "", fmt.Errorf("provider is not configured")
	}
	stream, err := prov.ChatStream(ctx, req)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for ev := range stream {
		if ctx != nil && ctx.Err() != nil {
			return out.String(), ctx.Err()
		}
		switch ev.Type {
		case provider.EventTextDelta:
			out.WriteString(ev.Delta)
		case provider.EventError:
			if ev.Err != nil {
				return out.String(), ev.Err
			}
		}
	}
	if ctx != nil && ctx.Err() != nil {
		return out.String(), ctx.Err()
	}
	return out.String(), nil
}

</file>

<file path="cmd/apollo/main_test.go">
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
)

type recordedRequest struct {
	Model    string `json:"model"`
	Messages []struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	} `json:"messages"`
}

func (r recordedRequest) allContent() string {
	var b strings.Builder
	for _, m := range r.Messages {
		switch v := m.Content.(type) {
		case string:
			b.WriteString(v)
			b.WriteString("\n")
		}
	}
	return b.String()
}

type mockProviderServer struct {
	mu     sync.Mutex
	reqs   []recordedRequest
	reply  string
	server *httptest.Server
}

func newMockProviderServer(t *testing.T, reply string) *mockProviderServer {
	t.Helper()
	m := &mockProviderServer{reply: reply}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req recordedRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		m.mu.Lock()
		m.reqs = append(m.reqs, req)
		m.mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			fmt.Sprintf(`{"choices":[{"delta":{"content":%q}}]}`, reply),
			`{"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":3}}`,
		}
		for _, chunk := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", chunk)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockProviderServer) requests() []recordedRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]recordedRequest, len(m.reqs))
	copy(out, m.reqs)
	return out
}

func setupTestConfig(t *testing.T, serverURL string) string {
	t.Helper()
	configHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configHome)
	dir := filepath.Join(configHome, "apollo")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{
  "provider": "mock",
  "model": "mock-model",
  "providers": {
    "mock": {"type": "openai", "base_url": %q, "api_key": "test-key"}
  }
}`, serverURL)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	return configHome
}

func TestHeadlessPromptPrintsFinalAnswerAndPersistsSession(t *testing.T) {
	srv := newMockProviderServer(t, "Hello world")
	configHome := setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"-p", "hello"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "Hello world" {
		t.Fatalf("stdout = %q", stdout.String())
	}
	reqs := srv.requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	if reqs[0].Model != "mock-model" {
		t.Fatalf("model = %q", reqs[0].Model)
	}
	if !strings.Contains(reqs[0].allContent(), "hello") {
		t.Fatalf("prompt missing from request: %q", reqs[0].allContent())
	}

	store, err := db.Open(filepath.Join(configHome, "apollo", "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sessions, err := store.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 persisted session, got %d", len(sessions))
	}
	msgs, err := store.Messages(sessions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	var sawUser, sawAssistant bool
	for _, msg := range msgs {
		if msg.Role == "user" && strings.Contains(msg.Content, "hello") {
			sawUser = true
		}
		if msg.Role == "assistant" && strings.Contains(msg.Content, "Hello world") {
			sawAssistant = true
		}
	}
	if !sawUser || !sawAssistant {
		t.Fatalf("expected persisted user/assistant messages, got %+v", msgs)
	}
}

func TestHeadlessPipeCombinesInstructionAndStdin(t *testing.T) {
	srv := newMockProviderServer(t, "analysis done")
	_ = setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"-p", "analyze this error"},
		strings.NewReader("line1: boom\nline2: stack trace\n"), false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
	}
	reqs := srv.requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	content := reqs[0].allContent()
	for _, want := range []string{"analyze this error", "Piped input:", "line1: boom", "line2: stack trace"} {
		if !strings.Contains(content, want) {
			t.Fatalf("request content missing %q: %q", want, content)
		}
	}
}

func TestHeadlessReadsPromptFromStdinWhenNoFlag(t *testing.T) {
	srv := newMockProviderServer(t, "ok")
	_ = setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), nil, strings.NewReader("explain this file\n"), false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
	}
	reqs := srv.requests()
	if len(reqs) != 1 || !strings.Contains(reqs[0].allContent(), "explain this file") {
		t.Fatalf("unexpected requests: %+v", reqs)
	}
}

func TestContinueResumesLatestSessionHistory(t *testing.T) {
	srv := newMockProviderServer(t, "reply")
	configHome := setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"-p", "first turn"}, strings.NewReader(""), false, &stdout, &stderr); code != 0 {
		t.Fatalf("first run failed: %s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"--continue", "-p", "second turn"}, strings.NewReader(""), false, &stdout, &stderr); code != 0 {
		t.Fatalf("continue run failed: %s", stderr.String())
	}

	reqs := srv.requests()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(reqs))
	}
	second := reqs[1].allContent()
	for _, want := range []string{"first turn", "reply", "second turn"} {
		if !strings.Contains(second, want) {
			t.Fatalf("continued request missing %q: %q", want, second)
		}
	}

	store, err := db.Open(filepath.Join(configHome, "apollo", "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sessions, err := store.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected --continue to reuse 1 session, got %d", len(sessions))
	}
	msgs, err := store.Messages(sessions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) < 4 {
		t.Fatalf("expected 4 messages across 2 turns, got %+v", msgs)
	}
}

func TestSessionFlagResumesSpecificSession(t *testing.T) {
	srv := newMockProviderServer(t, "reply")
	configHome := setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"-p", "alpha turn"}, strings.NewReader(""), false, &stdout, &stderr); code != 0 {
		t.Fatalf("alpha run failed: %s", stderr.String())
	}
	if code := run(context.Background(), []string{"-p", "beta turn"}, strings.NewReader(""), false, &stdout, &stderr); code != 0 {
		t.Fatalf("beta run failed: %s", stderr.String())
	}

	store, err := db.Open(filepath.Join(configHome, "apollo", "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := store.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	var alphaID string
	for _, sess := range sessions {
		msgs, mErr := store.Messages(sess.ID)
		if mErr != nil {
			t.Fatal(mErr)
		}
		for _, msg := range msgs {
			if strings.Contains(msg.Content, "alpha turn") {
				alphaID = sess.ID
			}
		}
	}
	_ = store.Close()
	if alphaID == "" {
		t.Fatal("alpha session not found")
	}

	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"--session", alphaID, "-p", "gamma turn"}, strings.NewReader(""), false, &stdout, &stderr); code != 0 {
		t.Fatalf("session run failed: %s", stderr.String())
	}
	reqs := srv.requests()
	last := reqs[len(reqs)-1].allContent()
	for _, want := range []string{"alpha turn", "gamma turn"} {
		if !strings.Contains(last, want) {
			t.Fatalf("resumed session request missing %q: %q", want, last)
		}
	}
	if strings.Contains(last, "beta turn") {
		t.Fatalf("resumed session leaked other session history: %q", last)
	}
}

func TestCLIValidationErrors(t *testing.T) {
	srv := newMockProviderServer(t, "unused")
	_ = setupTestConfig(t, srv.server.URL)

	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"--continue", "--session", "abc"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "cannot be used together") {
		t.Fatalf("expected conflict error, code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	code = run(context.Background(), []string{"--session", "missing-id", "-p", "hi"}, strings.NewReader(""), false, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "not found") {
		t.Fatalf("expected missing session error, code=%d stderr=%q", code, stderr.String())
	}

	stderr.Reset()
	code = run(context.Background(), nil, strings.NewReader(""), false, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "no prompt") {
		t.Fatalf("expected missing prompt error, code=%d stderr=%q", code, stderr.String())
	}
}

func TestVersionAndHelpExitZero(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--version"}, strings.NewReader(""), true, &stdout, &stderr); code != 0 {
		t.Fatalf("version exit code %d", code)
	}
	if !strings.Contains(stdout.String(), "apollo "+version) {
		t.Fatalf("version output = %q", stdout.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"--help"}, strings.NewReader(""), true, &stdout, &stderr); code != 0 {
		t.Fatalf("help exit code %d", code)
	}
	if !strings.Contains(stderr.String(), "Usage:") {
		t.Fatalf("help output missing usage: %q", stderr.String())
	}
}

func TestResolveActiveModelAutoSelectsSingleProviderAndModel(t *testing.T) {
	cfg := config.Default()
	cfg.Providers["only"] = config.Provider{Type: "openai"}
	cfg.Models["only-model"] = config.ThinkingProfile{}
	pName, model, err := resolveActiveModel(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if pName != "only" || model != "only-model" {
		t.Fatalf("got provider=%q model=%q", pName, model)
	}

	cfg = config.Default()
	if _, _, err := resolveActiveModel(cfg); err == nil {
		t.Fatal("expected error for empty config")
	}
}

func TestFetchProviderModels(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected request: %s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"remote-model"}]}`))
	}))
	defer s.Close()
	got := fetchProviderModels(context.Background(), "", config.Provider{BaseURL: s.URL + "/v1", APIKey: "secret"})
	if len(got) != 1 || got[0] != "remote-model" {
		t.Fatalf("models=%v", got)
	}
}

func TestBuildModelOptionsSortedAndIncludesActive(t *testing.T) {
	cfg := config.Default()
	cfg.Providers["tokenrouter"] = config.Provider{Type: "openai"}
	cfg.Models["stale-model"] = config.ThinkingProfile{}
	cfg.Models["cached-model"] = config.ThinkingProfile{}

	options := buildModelOptionsWithFetched(cfg, "tokenrouter", "active-model", []string{"remote-model", "remote-model"})
	want := []string{"active-model", "remote-model"}
	if len(options) != len(want) {
		t.Fatalf("expected %d live model options, got %d: %+v", len(want), len(options), options)
	}
	for i, model := range want {
		if options[i].Model != model {
			t.Fatalf("option %d = %q, want %q", i, options[i].Model, model)
		}
	}

	options = buildModelOptionsWithFetched(cfg, "tokenrouter", "active-model", nil)
	want = []string{"active-model", "cached-model", "stale-model"}
	if len(options) != len(want) {
		t.Fatalf("expected %d fallback model options, got %d: %+v", len(want), len(options), options)
	}
	for i, model := range want {
		if options[i].Model != model {
			t.Fatalf("fallback option %d = %q, want %q", i, options[i].Model, model)
		}
	}
}

func TestBuildHeadlessPromptAndTitle(t *testing.T) {
	got, err := buildHeadlessPrompt("analyze", strings.NewReader("stack"), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "analyze") || !strings.Contains(got, "stack") || !strings.Contains(got, "Piped input:") {
		t.Fatalf("prompt = %q", got)
	}
	if _, err := buildHeadlessPrompt("", strings.NewReader(""), false); err == nil {
		t.Fatal("expected error for empty prompt")
	}
	title := deriveSessionTitle("  \n  first   line   title\nsecond line")
	if title != "first line title" {
		t.Fatalf("title = %q", title)
	}
	long := deriveSessionTitle(strings.Repeat("x", 100))
	if len([]rune(long)) != sessionIDTitleMaxRunes {
		t.Fatalf("expected truncated rune length %d, got %d", sessionIDTitleMaxRunes, len([]rune(long)))
	}
}

type fakeTurnProvider struct {
	mu       sync.Mutex
	requests []provider.ChatRequest
	text     string
	calls    []provider.ToolCall
}

func (p *fakeTurnProvider) Name() string            { return "fake" }
func (p *fakeTurnProvider) Vendor() provider.Vendor { return provider.VendorOpenAI }
func (p *fakeTurnProvider) ChatStream(_ context.Context, req provider.ChatRequest) (<-chan provider.StreamEvent, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.mu.Unlock()
	ch := make(chan provider.StreamEvent, 4)
	if p.text != "" {
		ch <- provider.StreamEvent{Type: provider.EventTextDelta, Delta: p.text}
	}
	for i := range p.calls {
		call := p.calls[i]
		ch <- provider.StreamEvent{Type: provider.EventToolCall, ToolCall: &call}
	}
	close(ch)
	return ch, nil
}

func TestProviderBackedCompactionAndSubagentAdapters(t *testing.T) {
	fp := &fakeTurnProvider{
		text:  "summary text",
		calls: []provider.ToolCall{{ID: "c1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}},
	}

	comp := providerCompactionCompleter{prov: fp, defaultModel: "default-model"}
	summary, err := comp.CompleteCompaction(context.Background(), "", "sys", "transcript")
	if err != nil {
		t.Fatal(err)
	}
	if summary != "summary text" {
		t.Fatalf("summary = %q", summary)
	}
	fp.mu.Lock()
	req := fp.requests[len(fp.requests)-1]
	fp.mu.Unlock()
	if req.Model != "default-model" || req.SystemPrefix != "sys" {
		t.Fatalf("unexpected compaction request: %+v", req)
	}

	runner := &providerSubagentRunner{prov: fp, defaultModel: "main-model"}
	resp, err := runner.RunTurn(context.Background(), tools.SubagentTurnRequest{
		Model:        "sub-model",
		SystemPrompt: "sub sys",
		Messages:     []provider.Message{{Role: provider.RoleUser, Content: "inspect"}},
		Tools:        []provider.ToolSpec{{Name: "read_file"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "summary text" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "read_file" {
		t.Fatalf("unexpected subagent response: %+v", resp)
	}
	fp.mu.Lock()
	subReq := fp.requests[len(fp.requests)-1]
	fp.mu.Unlock()
	if subReq.Model != "sub-model" || subReq.SystemPrefix != "sub sys" || len(subReq.Tools) != 1 {
		t.Fatalf("unexpected subagent request: %+v", subReq)
	}
}

</file>

<file path="internal/agent/agent_test.go">
package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
)

type scriptedProvider struct {
	name string
	fn   func(ctx context.Context, callNum int, req provider.ChatRequest) ([]provider.StreamEvent, error)
	mu   sync.Mutex
	seen []provider.ChatRequest
}

func (p *scriptedProvider) Name() string {
	if p.name != "" {
		return p.name
	}
	return "scripted"
}

func (p *scriptedProvider) Vendor() provider.Vendor {
	return provider.VendorOpenAI
}

func (p *scriptedProvider) ChatStream(ctx context.Context, req provider.ChatRequest) (<-chan provider.StreamEvent, error) {
	p.mu.Lock()
	p.seen = append(p.seen, req)
	callNum := len(p.seen)
	p.mu.Unlock()

	events, err := p.fn(ctx, callNum, req)
	if err != nil {
		return nil, err
	}
	ch := make(chan provider.StreamEvent, len(events)+1)
	for _, ev := range events {
		ch <- ev
	}
	close(ch)
	return ch, nil
}

type fakeCompactor struct {
	mu         sync.Mutex
	calls      int
	lastModel  string
	lastScript string
}

func (c *fakeCompactor) CompleteCompaction(_ context.Context, model, _ string, transcript string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.lastModel = model
	c.lastScript = transcript
	return `1. Tujuan & Scope User
- Menyelesaikan integrasi agent loop Apollo.

2. Arsitektur & Keputusan Teknis
- Menggunakan FIFO queue, pruning > 6 giliran, dan compaction 5 bagian.

3. Daftar File & Perubahan Spesifik
- internal/agent/loop.go, internal/agent/context_manager.go

4. Error/Kendala Terakhir
- Tidak ada kendala kritis.

5. Langkah Selanjutnya
- Lanjutkan ke fase berikutnya.`, nil
}

type gatedBashTool struct {
	inner       tools.Tool
	started     chan struct{}
	release     <-chan struct{}
	startedOnce sync.Once
}

func (g *gatedBashTool) Spec() provider.ToolSpec {
	return g.inner.Spec()
}

func (g *gatedBashTool) Execute(ctx context.Context, sess *tools.SessionContext, args json.RawMessage) (tools.ExecResult, error) {
	g.startedOnce.Do(func() {
		close(g.started)
	})
	select {
	case <-ctx.Done():
		return tools.ExecResult{IsError: true, Output: ctx.Err().Error()}, nil
	case <-g.release:
	}
	return g.inner.Execute(ctx, sess, args)
}

func TestPromptQueuePopAndMidStreamInjection(t *testing.T) {
	q := NewPromptQueue()
	if !q.Enqueue("1", "first") || !q.Enqueue("2", "second") || !q.Enqueue("3", "third") {
		t.Fatal("expected enqueue to succeed")
	}
	popped, ok := q.PopLast()
	if !ok || popped.ID != "3" || popped.Content != "third" {
		t.Fatalf("unexpected PopLast result: %+v ok=%v", popped, ok)
	}
	if q.Len() != 2 {
		t.Fatalf("expected queue len 2 after PopLast, got %d", q.Len())
	}

	root := t.TempDir()
	boundary, err := tools.NewBoundary(root)
	if err != nil {
		t.Fatal(err)
	}
	locks := tools.NewFileLockMap()
	reg, err := tools.NewDefaultPhase5Registry(boundary, locks, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	origBash, ok := reg.Get("bash")
	if !ok {
		t.Fatal("expected bash tool in registry")
	}
	toolStarted := make(chan struct{})
	releaseTool := make(chan struct{})
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			close(releaseTool)
		})
	}

	if err := reg.Register(&gatedBashTool{
		inner:   origBash,
		started: toolStarted,
		release: releaseTool,
	}); err != nil {
		t.Fatal(err)
	}

	var injectedSaw bool
	prov := &scriptedProvider{
		fn: func(_ context.Context, callNum int, req provider.ChatRequest) ([]provider.StreamEvent, error) {
			switch callNum {
			case 1:
				go func() {
					<-toolStarted
					q.Enqueue("q-steer", "Also check README status")
					release()
				}()
				args, _ := json.Marshal(map[string]string{
					"command": "echo tool_done",
				})
				return []provider.StreamEvent{
					{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{ID: "tc1", Name: "bash", Arguments: args}},
					{Type: provider.EventDone},
				}, nil
			case 2:
				for _, m := range req.Messages {
					if m.Role == provider.RoleUser && strings.Contains(m.Content, "Also check README status") {
						injectedSaw = true
					}
				}
				return []provider.StreamEvent{
					{Type: provider.EventTextDelta, Delta: "Handled queued steer!"},
					{Type: provider.EventDone},
				}, nil
			default:
				return []provider.StreamEvent{{Type: provider.EventDone}}, nil
			}
		},
	}

	_ = os.WriteFile(filepath.Join(root, "README.md"), []byte("# Apollo\n"), 0644)

	ag := New(Config{
		Provider:    prov,
		Registry:    reg,
		Boundary:    boundary,
		Locks:       locks,
		Queue:       q,
		ActiveModel: "gpt-4o",
		SessionID:   "sess-q",
	})

	out, err := ag.Run(context.Background(), "Initial task", nil)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if !strings.Contains(out, "Handled queued steer!") {
		t.Fatalf("unexpected output: %q", out)
	}
	if !injectedSaw {
		t.Fatal("expected queued prompt to be injected before second LLM call")
	}
}

func TestPruningAndCompactionKeepLastTwoTurnsAndPins(t *testing.T) {
	comp := &fakeCompactor{}
	cm := NewContextManager(ContextConfig{
		PruneTurnAge:     6,
		KeepRecentTurns:  2,
		CompactThreshold: 0.80,
		MaxContextTokens: 1000,
		CompactModel:     "compact-mini",
		DefaultModel:     "main-model",
		Completer:        comp,
	})

	if cm.ShouldAutoCompact(799, 1000) {
		t.Fatal("should not auto-compact at 79.9%")
	}
	if !cm.ShouldAutoCompact(800, 1000) {
		t.Fatal("should auto-compact at 80%")
	}

	var msgs []provider.Message
	for turn := 1; turn <= 8; turn++ {
		msgs = append(msgs, provider.Message{
			Role:    provider.RoleUser,
			Content: "User prompt " + string(rune('0'+turn)),
		})
		msgs = append(msgs, provider.Message{
			Role:    provider.RoleAssistant,
			Content: "Assistant reply " + string(rune('0'+turn)),
			ToolCalls: []provider.ToolCall{
				{ID: "id_" + string(rune('0'+turn)), Name: "read_file"},
			},
		})
		verbose := strings.Repeat("line content here\n", 20)
		msgs = append(msgs, provider.Message{
			Role: provider.RoleTool,
			ToolResults: []provider.ToolResult{
				{ToolCallID: "id_" + string(rune('0'+turn)), Name: "read_file", Content: verbose},
			},
		})
	}

	pruned := cm.PruneOldToolOutputs(msgs, 8)
	if !strings.Contains(pruned[2].ToolResults[0].Content, "[Pruned output of read_file (21 lines) to save context tokens]") {
		t.Fatalf("expected old tool output pruned, got: %q", pruned[2].ToolResults[0].Content)
	}
	if len(pruned[len(pruned)-1].ToolResults[0].Content) < 200 {
		t.Fatalf("expected recent tool output preserved, got: %q", pruned[len(pruned)-1].ToolResults[0].Content)
	}

	pins := []string{"Always keep CGO_ENABLED=0", "Target antiX Linux"}
	compacted, summary, err := cm.Compact(context.Background(), msgs, pins, "main-model", "")
	if err != nil {
		t.Fatalf("Compact failed: %v", err)
	}
	if comp.calls != 1 || comp.lastModel != "compact-mini" {
		t.Fatalf("expected compact_model used once, calls=%d model=%q", comp.calls, comp.lastModel)
	}
	for _, sec := range []string{
		"1. Tujuan & Scope User",
		"2. Arsitektur & Keputusan Teknis",
		"3. Daftar File & Perubahan Spesifik",
		"4. Error/Kendala Terakhir",
		"5. Langkah Selanjutnya",
	} {
		if !strings.Contains(summary, sec) {
			t.Fatalf("missing section %q in summary:\n%s", sec, summary)
		}
	}

	if !strings.Contains(compacted[0].Content, "Always keep CGO_ENABLED=0") ||
		!strings.Contains(compacted[0].Content, "Target antiX Linux") {
		t.Fatalf("expected pins preserved in compacted history, got:\n%s", compacted[0].Content)
	}

	tailJoined := ""
	for _, m := range compacted[2:] {
		tailJoined += m.Content + "\n"
	}
	if !strings.Contains(tailJoined, "User prompt 7") || !strings.Contains(tailJoined, "User prompt 8") {
		t.Fatalf("expected last 2 turns preserved at tail, got:\n%s", tailJoined)
	}
}

func TestAgentCancelAndAutoCompactWithStore(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateSession("s-agent", "Agent Test"); err != nil {
		t.Fatal(err)
	}

	comp := &fakeCompactor{}
	ctxMgr := NewContextManager(ContextConfig{
		CompactThreshold: 0.80,
		MaxContextTokens: 100,
		CompactModel:     "compact-model",
		Completer:        comp,
	})

	var calls atomic.Int32
	prov := &scriptedProvider{
		fn: func(_ context.Context, _ int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			n := calls.Add(1)
			switch n {
			case 1:
				return []provider.StreamEvent{
					{Type: provider.EventTextDelta, Delta: "Reply 1"},
					{Type: provider.EventDone},
				}, nil
			case 2:
				return []provider.StreamEvent{
					{Type: provider.EventTextDelta, Delta: "Reply 2"},
					{Type: provider.EventUsage, Usage: &provider.Usage{InputTokens: 85, OutputTokens: 10}},
					{Type: provider.EventDone},
				}, nil
			default:
				return []provider.StreamEvent{
					{Type: provider.EventTextDelta, Delta: "After auto-compact"},
					{Type: provider.EventDone},
				}, nil
			}
		},
	}

	ag := New(Config{
		Provider:         prov,
		ContextManager:   ctxMgr,
		Store:            store,
		SessionID:        "s-agent",
		ActiveModel:      "main-model",
		MaxContextTokens: 100,
		AppConfig:        config.Config{CompactModel: "compact-model"},
	})
	ag.SetPins([]string{"Pin invariant"})

	if _, err := ag.Run(context.Background(), "Turn 1", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.Run(context.Background(), "Turn 2", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := ag.Run(context.Background(), "Turn 3", nil); err != nil {
		t.Fatal(err)
	}
	if comp.calls != 1 {
		t.Fatalf("expected auto-compact triggered on turn 3, calls=%d", comp.calls)
	}

	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	var canceledSeen bool
	_, cErr := ag.Run(cancelCtx, "Should cancel", func(ev Event) {
		if ev.Type == EventCanceled {
			canceledSeen = true
		}
	})
	if cErr == nil || !canceledSeen {
		t.Fatalf("expected cancellation error and EventCanceled, err=%v seen=%v", cErr, canceledSeen)
	}
	_ = time.Now()
}

</file>

<file path="internal/agent/context_manager.go">
package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/apollo-cli/apollo/internal/provider"
)

const defaultCompactPrompt = `Summarize the conversation history below into these exact 5 sections:
1. Tujuan & Scope User
2. Arsitektur & Keputusan Teknis
3. Daftar File & Perubahan Spesifik
4. Error/Kendala Terakhir
5. Langkah Selanjutnya

Be concise, factual, and preserve all file paths, symbols, commands, and constraints.`

type CompactionCompleter interface {
	CompleteCompaction(ctx context.Context, model, systemPrompt, transcript string) (string, error)
}

type ContextConfig struct {
	PruneTurnAge     int
	KeepRecentTurns  int
	CompactThreshold float64
	MaxContextTokens int
	CompactModel     string
	DefaultModel     string
	Completer        CompactionCompleter
}

type ContextManager struct {
	cfg ContextConfig
}

func NewContextManager(cfg ContextConfig) *ContextManager {
	if cfg.PruneTurnAge <= 0 {
		cfg.PruneTurnAge = 6
	}
	if cfg.KeepRecentTurns <= 0 {
		cfg.KeepRecentTurns = 2
	}
	if cfg.CompactThreshold <= 0 {
		cfg.CompactThreshold = 0.80
	}
	return &ContextManager{cfg: cfg}
}

func (cm *ContextManager) ShouldAutoCompact(usedTokens, maxTokens int) bool {
	limit := maxTokens
	if limit <= 0 {
		limit = cm.cfg.MaxContextTokens
	}
	if limit <= 0 {
		return false
	}
	return float64(usedTokens)/float64(limit) >= cm.cfg.CompactThreshold
}

func inferMessageTurn(msgs []provider.Message) []int {
	turns := make([]int, len(msgs))
	turn := 0
	inUserTurn := false

	for i, m := range msgs {
		switch m.Role {
		case provider.RoleUser:
			if inUserTurn {
				turn++
			}
			turns[i] = turn
			inUserTurn = true
		case provider.RoleAssistant, provider.RoleTool:
			turns[i] = turn
		default:
			turns[i] = turn
		}
	}

	return turns
}

func (cm *ContextManager) PruneOldToolOutputs(msgs []provider.Message, currentTurn int) []provider.Message {
	if len(msgs) == 0 {
		return nil
	}
	turns := inferMessageTurn(msgs)
	maxTurn := currentTurn
	if len(turns) > 0 && turns[len(turns)-1] > maxTurn {
		maxTurn = turns[len(turns)-1]
	}

	out := make([]provider.Message, len(msgs))
	for i, m := range msgs {
		cp := m
		if len(m.Thinking) > 0 {
			cp.Thinking = append([]provider.ThinkingBlock(nil), m.Thinking...)
		}
		if len(m.ToolCalls) > 0 {
			cp.ToolCalls = append([]provider.ToolCall(nil), m.ToolCalls...)
		}
		if m.Role == provider.RoleTool && len(m.ToolResults) > 0 {
			age := maxTurn - turns[i]
			prunedResults := make([]provider.ToolResult, len(m.ToolResults))
			for j, tr := range m.ToolResults {
				if age >= cm.cfg.PruneTurnAge {
					lineCount := countLines(tr.Content)
					name := tr.Name
					if name == "" {
						name = "tool"
					}
					prunedResults[j] = provider.ToolResult{
						ToolCallID: tr.ToolCallID,
						Name:       tr.Name,
						IsError:    tr.IsError,
						Content:    fmt.Sprintf("[Pruned output of %s (%d lines) to save context tokens]", name, lineCount),
					}
				} else {
					prunedResults[j] = tr
				}
			}
			cp.ToolResults = prunedResults
		}
		out[i] = cp
	}
	return out
}

func (cm *ContextManager) Compact(
	ctx context.Context,
	msgs []provider.Message,
	pins []string,
	activeModel string,
	systemPrefix string,
) ([]provider.Message, string, error) {
	model := strings.TrimSpace(cm.cfg.CompactModel)
	if model == "" {
		model = strings.TrimSpace(activeModel)
	}
	if model == "" {
		model = strings.TrimSpace(cm.cfg.DefaultModel)
	}

	turns := inferMessageTurn(msgs)
	totalTurns := 0
	if len(turns) > 0 {
		totalTurns = turns[len(turns)-1] + 1
	}

	keepFromIdx := len(msgs)
	if totalTurns > cm.cfg.KeepRecentTurns && len(msgs) > 0 {
		cutoffTurn := totalTurns - cm.cfg.KeepRecentTurns
		for i, t := range turns {
			if t >= cutoffTurn {
				keepFromIdx = i
				break
			}
		}
	}

	older := msgs[:keepFromIdx]
	recent := cloneMessageSlice(msgs[keepFromIdx:])

	transcript := formatTranscript(older)
	var summary string
	var err error
	if cm.cfg.Completer != nil && strings.TrimSpace(transcript) != "" {
		sys := defaultCompactPrompt
		if strings.TrimSpace(systemPrefix) != "" {
			sys = defaultCompactPrompt + "\n\nContext:\n" + strings.TrimSpace(systemPrefix)
		}
		summary, err = cm.cfg.Completer.CompleteCompaction(ctx, model, sys, transcript)
		if err != nil {
			return nil, "", err
		}
	}
	if strings.TrimSpace(summary) == "" {
		summary = fallbackFiveSectionSummary(older)
	}

	var cleanPins []string
	for _, p := range pins {
		if t := strings.TrimSpace(p); t != "" {
			cleanPins = append(cleanPins, t)
		}
	}

	var b strings.Builder
	if len(cleanPins) > 0 {
		b.WriteString("# Pinned Notes\n")
		for _, p := range cleanPins {
			fmt.Fprintf(&b, "- %s\n", p)
		}
		b.WriteString("\n")
	}
	b.WriteString("# Compacted History Summary\n")
	b.WriteString(strings.TrimSpace(summary))

	compacted := make([]provider.Message, 0, 2+len(recent))
	compacted = append(compacted,
		provider.Message{
			Role:    provider.RoleUser,
			Content: strings.TrimSpace(b.String()),
		},
		provider.Message{
			Role:    provider.RoleAssistant,
			Content: "Compacted history and pinned notes received.",
		},
	)
	compacted = append(compacted, recent...)

	return compacted, strings.TrimSpace(summary), nil
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	norm := strings.ReplaceAll(s, "\r\n", "\n")
	return len(strings.Split(norm, "\n"))
}

func formatTranscript(msgs []provider.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		switch m.Role {
		case provider.RoleUser:
			if strings.TrimSpace(m.Content) != "" {
				fmt.Fprintf(&b, "User: %s\n", strings.TrimSpace(m.Content))
			}
		case provider.RoleAssistant:
			if strings.TrimSpace(m.Content) != "" {
				fmt.Fprintf(&b, "Assistant: %s\n", strings.TrimSpace(m.Content))
			}
			for _, tc := range m.ToolCalls {
				fmt.Fprintf(&b, "ToolCall[%s]: %s\n", tc.Name, string(tc.Arguments))
			}
		case provider.RoleTool:
			for _, tr := range m.ToolResults {
				fmt.Fprintf(&b, "ToolResult[%s]: %s\n", tr.Name, strings.TrimSpace(tr.Content))
			}
		}
	}
	return b.String()
}

func fallbackFiveSectionSummary(older []provider.Message) string {
	var userHints []string
	for _, m := range older {
		if m.Role == provider.RoleUser && strings.TrimSpace(m.Content) != "" {
			userHints = append(userHints, strings.TrimSpace(m.Content))
		}
	}
	goal := "Melanjutkan pekerjaan sesi sebelumnya."
	if len(userHints) > 0 {
		goal = strings.Join(userHints, "; ")
	}
	return fmt.Sprintf(`1. Tujuan & Scope User
- %s

2. Arsitektur & Keputusan Teknis
- Riwayat lama diringkas agar konteks tetap hemat token.

3. Daftar File & Perubahan Spesifik
- Mengacu pada riwayat sesi sebelumnya.

4. Error/Kendala Terakhir
- Tidak tercatat.

5. Langkah Selanjutnya
- Lanjutkan eksekusi berdasarkan konteks terbaru.`, goal)
}

func cloneMessageSlice(in []provider.Message) []provider.Message {
	out := make([]provider.Message, len(in))
	for i, m := range in {
		cp := m
		if len(m.Thinking) > 0 {
			cp.Thinking = append([]provider.ThinkingBlock(nil), m.Thinking...)
		}
		if len(m.ToolCalls) > 0 {
			cp.ToolCalls = append([]provider.ToolCall(nil), m.ToolCalls...)
		}
		if len(m.ToolResults) > 0 {
			cp.ToolResults = append([]provider.ToolResult(nil), m.ToolResults...)
		}
		out[i] = cp
	}
	return out
}

</file>

<file path="internal/agent/loop.go">
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
)

type Config struct {
	Provider         provider.Provider
	Registry         *tools.Registry
	Boundary         *tools.Boundary
	Locks            *tools.FileLockMap
	Queue            *PromptQueue
	ContextManager   *ContextManager
	Store            *db.Store
	SessionID        string
	ActiveModel      string
	MaxContextTokens int
	AppConfig        config.Config
	PermissionMode   tools.PermissionMode
	Approve          tools.ApprovalFunc
	SystemPrefix     string
	SystemSuffix     string
	ThinkingLevel    provider.ThinkingLevel
	MaxTokens        int
}

type EventType string

const (
	EventTextDelta     EventType = "text_delta"
	EventThinkingDelta EventType = "thinking_delta"
	EventThinkingDone  EventType = "thinking_done"
	EventToolStart     EventType = "tool_start"
	EventToolEnd       EventType = "tool_end"
	EventUsage         EventType = "usage"
	EventCompact       EventType = "compact"
	EventCanceled      EventType = "canceled"
	EventError         EventType = "error"
)

type Event struct {
	Type     EventType
	Delta    string
	Thinking *provider.ThinkingBlock
	ToolCall *provider.ToolCall
	Result   *tools.ExecResult
	Usage    *provider.Usage
	Summary  string
	Err      error
}

type Agent struct {
	cfg            Config
	permissionMode tools.PermissionMode
	systemPrefix   string
	systemSuffix   string
	pins           []string
	messages       []provider.Message
	tokenCounter   provider.HybridTokenCounter
	turnCounter    int64
	mu             sync.Mutex
}

func New(cfg Config) *Agent {
	mode := cfg.PermissionMode
	if mode == "" {
		mode = tools.ModeNormal
	}
	if cfg.Queue == nil {
		cfg.Queue = NewPromptQueue()
	}
	if cfg.ContextManager == nil {
		cfg.ContextManager = NewContextManager(ContextConfig{
			MaxContextTokens: cfg.MaxContextTokens,
			CompactModel:     cfg.AppConfig.CompactModel,
			DefaultModel:     cfg.ActiveModel,
		})
	}
	return &Agent{
		cfg:            cfg,
		permissionMode: mode,
		systemPrefix:   cfg.SystemPrefix,
		systemSuffix:   cfg.SystemSuffix,
	}
}

func (a *Agent) SetPermissionMode(mode tools.PermissionMode) {
	if mode == "" {
		return
	}
	a.mu.Lock()
	a.permissionMode = mode
	a.mu.Unlock()
}

func (a *Agent) currentPermissionMode() tools.PermissionMode {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.permissionMode != "" {
		return a.permissionMode
	}
	return tools.ModeNormal
}

func (a *Agent) SetSystemPrompt(prefix, suffix string) {
	a.mu.Lock()
	a.systemPrefix = prefix
	a.systemSuffix = suffix
	a.mu.Unlock()
}

func (a *Agent) SetModel(model string) {
	a.mu.Lock()
	a.cfg.ActiveModel = strings.TrimSpace(model)
	a.mu.Unlock()
}

// SetThinkingLevel updates the reasoning/thinking level for subsequent turns.
// An empty level normalizes to ThinkingNone.
func (a *Agent) SetThinkingLevel(level provider.ThinkingLevel) {
	if level == "" {
		level = provider.ThinkingNone
	}
	a.mu.Lock()
	a.cfg.ThinkingLevel = level
	a.mu.Unlock()
}

// SetProvider swaps the active provider adapter for subsequent turns without
// clearing conversation history. A nil provider is ignored so a failed
// provider switch can never leave the agent without an adapter.
func (a *Agent) SetProvider(p provider.Provider) {
	if p == nil {
		return
	}
	a.mu.Lock()
	a.cfg.Provider = p
	a.mu.Unlock()
}

// SetApprovalFunc installs the approval handler passed to tool sessions.
// A nil handler keeps the default-deny safety behavior.
func (a *Agent) SetApprovalFunc(fn tools.ApprovalFunc) {
	a.mu.Lock()
	a.cfg.Approve = fn
	a.mu.Unlock()
}

func (a *Agent) SetPins(pins []string) {
	a.mu.Lock()
	a.pins = append([]string(nil), pins...)
	a.mu.Unlock()
}

// Pins returns a snapshot of the current pinned session notes.
func (a *Agent) Pins() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.pins...)
}

// SessionID returns the SQLite session ID currently bound to the agent.
func (a *Agent) SessionID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.SessionID
}

// NewSession resets conversation history, counters, and pins and binds the
// agent to sessionID for subsequent persistence.
func (a *Agent) NewSession(sessionID string) {
	a.mu.Lock()
	a.cfg.SessionID = strings.TrimSpace(sessionID)
	a.messages = nil
	a.pins = nil
	a.turnCounter = 0
	a.tokenCounter = provider.HybridTokenCounter{}
	a.mu.Unlock()
}

// RestoreSession replaces the agent's in-memory conversation with persisted
// history, binds it to sessionID, restores pinned notes, and resumes turn
// numbering after nextTurn.
func (a *Agent) RestoreSession(sessionID string, messages []provider.Message, pins []string, nextTurn int64) {
	a.mu.Lock()
	a.cfg.SessionID = strings.TrimSpace(sessionID)
	a.messages = cloneMessageSlice(messages)
	a.pins = append([]string(nil), pins...)
	a.turnCounter = nextTurn
	a.tokenCounter = provider.HybridTokenCounter{}
	a.mu.Unlock()
}

// ContextUsed reports the latest context-window token estimate tracked by the
// agent (ground-truth usage when available, otherwise local estimation).
func (a *Agent) ContextUsed() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.tokenCounter.LastContextUsed
}

// UsageTotals returns aggregate token usage recorded across the current
// session by the agent's hybrid token counter.
func (a *Agent) UsageTotals() provider.Usage {
	a.mu.Lock()
	defer a.mu.Unlock()
	return provider.Usage{
		InputTokens:      a.tokenCounter.TotalInput,
		OutputTokens:     a.tokenCounter.TotalOutput,
		ReasoningTokens:  a.tokenCounter.TotalReasoning,
		CacheReadTokens:  a.tokenCounter.TotalCacheRead,
		CacheWriteTokens: a.tokenCounter.TotalCacheWrite,
	}
}

// Complete performs a one-shot completion with the active provider and model,
// returning the concatenated assistant text. It is used by commands such as
// /init that need a single non-conversational LLM call.
func (a *Agent) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	a.mu.Lock()
	prov := a.cfg.Provider
	model := a.cfg.ActiveModel
	thinkLvl := a.cfg.ThinkingLevel
	maxTok := a.cfg.MaxTokens
	prof := a.cfg.AppConfig.Models[model]
	a.mu.Unlock()

	if prov == nil {
		return "", fmt.Errorf("provider is not configured")
	}
	req := provider.ChatRequest{
		Model:           model,
		SystemPrefix:    systemPrompt,
		Messages:        []provider.Message{{Role: provider.RoleUser, Content: userPrompt}},
		ThinkingLevel:   thinkLvl,
		ThinkingProfile: prof,
		MaxTokens:       maxTok,
	}
	stream, err := prov.ChatStream(ctx, req)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for ev := range stream {
		if ctx.Err() != nil {
			return out.String(), ctx.Err()
		}
		switch ev.Type {
		case provider.EventTextDelta:
			out.WriteString(ev.Delta)
		case provider.EventError:
			if ev.Err != nil {
				return out.String(), ev.Err
			}
		}
	}
	if ctx.Err() != nil {
		return out.String(), ctx.Err()
	}
	return out.String(), nil
}

func (a *Agent) Messages() []provider.Message {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]provider.Message, len(a.messages))
	for i, m := range a.messages {
		cp := m
		if len(m.Thinking) > 0 {
			cp.Thinking = append([]provider.ThinkingBlock(nil), m.Thinking...)
		}
		if len(m.ToolCalls) > 0 {
			cp.ToolCalls = append([]provider.ToolCall(nil), m.ToolCalls...)
		}
		if len(m.ToolResults) > 0 {
			cp.ToolResults = append([]provider.ToolResult(nil), m.ToolResults...)
		}
		out[i] = cp
	}
	return out
}

func (a *Agent) buildSessionContext(turn int64) *tools.SessionContext {
	a.mu.Lock()
	approve := a.cfg.Approve
	a.mu.Unlock()
	return tools.NewSessionContext(
		a.cfg.SessionID,
		turn,
		a.currentPermissionMode(),
		approve,
		a.cfg.Store,
	)
}

func formatSuffix(baseSuffix string, pins []string) string {
	base := strings.TrimSpace(baseSuffix)
	if len(pins) == 0 {
		return base
	}
	var b strings.Builder
	if base != "" {
		b.WriteString(base)
		b.WriteString("\n\n")
	}
	b.WriteString("# Pinned Session Context\n")
	for i, p := range pins {
		if t := strings.TrimSpace(p); t != "" {
			fmt.Fprintf(&b, "%d. %s\n", i+1, t)
		}
	}
	return strings.TrimSpace(b.String())
}

func (a *Agent) effectiveSuffix() string {
	a.mu.Lock()
	base := a.systemSuffix
	pins := append([]string(nil), a.pins...)
	a.mu.Unlock()
	return formatSuffix(base, pins)
}

func (a *Agent) persistMessage(turn int64, role, content string) {
	if a.cfg.Store == nil || a.cfg.SessionID == "" {
		return
	}
	_, _ = a.cfg.Store.AddMessage(a.cfg.SessionID, turn, role, content)
}

func (a *Agent) CompactNow(ctx context.Context) (string, error) {
	a.mu.Lock()
	msgs := append([]provider.Message(nil), a.messages...)
	pins := append([]string(nil), a.pins...)
	model := a.cfg.ActiveModel
	sysPrefix := a.systemPrefix
	sysSuffix := a.systemSuffix
	cm := a.cfg.ContextManager
	a.mu.Unlock()

	if cm == nil {
		return "", fmt.Errorf("context manager is not configured")
	}
	compacted, summary, err := cm.Compact(ctx, msgs, pins, model, sysPrefix)
	if err != nil {
		return "", err
	}
	estTokens := provider.EstimateRequestTokens(provider.ChatRequest{
		SystemPrefix: sysPrefix,
		SystemSuffix: formatSuffix(sysSuffix, pins),
		Messages:     compacted,
	})
	a.mu.Lock()
	a.messages = compacted
	a.tokenCounter.LastContextUsed = estTokens
	a.mu.Unlock()
	return summary, nil
}

func (a *Agent) Run(ctx context.Context, userPrompt string, onEvent func(Event)) (string, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	emit := func(ev Event) {
		if onEvent != nil {
			onEvent(ev)
		}
	}

	if runCtx.Err() != nil {
		emit(Event{Type: EventCanceled, Err: runCtx.Err()})
		return "", runCtx.Err()
	}

	a.mu.Lock()
	prov := a.cfg.Provider
	a.mu.Unlock()
	if prov == nil {
		err := fmt.Errorf("provider is not configured")
		emit(Event{Type: EventError, Err: err})
		return "", err
	}

	a.mu.Lock()
	a.turnCounter++
	turn := a.turnCounter
	if strings.TrimSpace(userPrompt) != "" {
		msg := provider.Message{Role: provider.RoleUser, Content: userPrompt}
		a.messages = append(a.messages, msg)
		a.mu.Unlock()
		a.persistMessage(turn, string(provider.RoleUser), userPrompt)
	} else {
		a.mu.Unlock()
	}

	var finalText strings.Builder

	for {
		if runCtx.Err() != nil {
			emit(Event{Type: EventCanceled, Err: runCtx.Err()})
			return finalText.String(), runCtx.Err()
		}

		a.mu.Lock()
		prov = a.cfg.Provider
		model := a.cfg.ActiveModel
		maxCtx := a.cfg.MaxContextTokens
		sysPrefix := a.systemPrefix
		thinkLvl := a.cfg.ThinkingLevel
		maxTok := a.cfg.MaxTokens
		lastUsed := a.tokenCounter.LastContextUsed
		cm := a.cfg.ContextManager
		a.mu.Unlock()

		if cm != nil && cm.ShouldAutoCompact(lastUsed, maxCtx) {
			summary, cErr := a.CompactNow(runCtx)
			if cErr == nil && summary != "" {
				emit(Event{Type: EventCompact, Summary: summary})
			}
		}

		a.mu.Lock()
		currentMsgs := append([]provider.Message(nil), a.messages...)
		a.mu.Unlock()

		if cm != nil {
			msgTurns := inferMessageTurn(currentMsgs)
			maxTurn := 0
			if len(msgTurns) > 0 {
				maxTurn = msgTurns[len(msgTurns)-1]
			}
			currentMsgs = cm.PruneOldToolOutputs(currentMsgs, maxTurn)
		}

		var specs []provider.ToolSpec
		if a.cfg.Registry != nil {
			specs = a.cfg.Registry.Specs()
		}

		var prof config.ThinkingProfile
		if model != "" {
			prof = a.cfg.AppConfig.Models[model]
		}

		req := provider.ChatRequest{
			Model:           model,
			SystemPrefix:    sysPrefix,
			SystemSuffix:    a.effectiveSuffix(),
			Messages:        currentMsgs,
			Tools:           specs,
			ThinkingLevel:   thinkLvl,
			ThinkingProfile: prof,
			MaxTokens:       maxTok,
		}

		stream, err := prov.ChatStream(runCtx, req)
		if err != nil {
			if runCtx.Err() != nil {
				emit(Event{Type: EventCanceled, Err: runCtx.Err()})
				return finalText.String(), runCtx.Err()
			}
			emit(Event{Type: EventError, Err: err})
			return finalText.String(), err
		}

		var stepText strings.Builder
		var stepThinking strings.Builder
		var thinkingBlocks []provider.ThinkingBlock
		var toolCalls []provider.ToolCall
		var actualUsage *provider.Usage
		var streamErr error

		for ev := range stream {
			if runCtx.Err() != nil {
				streamErr = runCtx.Err()
				break
			}
			switch ev.Type {
			case provider.EventTextDelta:
				stepText.WriteString(ev.Delta)
				emit(Event{Type: EventTextDelta, Delta: ev.Delta})
			case provider.EventThinkingDelta:
				stepThinking.WriteString(ev.Delta)
				emit(Event{Type: EventThinkingDelta, Delta: ev.Delta})
			case provider.EventThinkingDone:
				if ev.ThinkingBlock != nil {
					thinkingBlocks = append(thinkingBlocks, *ev.ThinkingBlock)
					emit(Event{Type: EventThinkingDone, Thinking: ev.ThinkingBlock})
				}
			case provider.EventToolCall:
				if ev.ToolCall != nil {
					toolCalls = append(toolCalls, *ev.ToolCall)
				}
			case provider.EventUsage:
				if ev.Usage != nil {
					cp := *ev.Usage
					actualUsage = &cp
				}
			case provider.EventError:
				if ev.Err != nil {
					streamErr = ev.Err
				}
			}
		}

		if runCtx.Err() != nil || streamErr == context.Canceled {
			emit(Event{Type: EventCanceled, Err: context.Canceled})
			return finalText.String(), context.Canceled
		}
		if streamErr != nil {
			emit(Event{Type: EventError, Err: streamErr})
			return finalText.String(), streamErr
		}

		assistantMsg := provider.Message{
			Role:      provider.RoleAssistant,
			Content:   stepText.String(),
			Thinking:  thinkingBlocks,
			ToolCalls: toolCalls,
		}

		a.mu.Lock()
		a.messages = append(a.messages, assistantMsg)
		recUsage := a.tokenCounter.Record(req, stepText.String(), stepThinking.String(), actualUsage)
		a.mu.Unlock()

		emit(Event{Type: EventUsage, Usage: &recUsage})
		if stepText.String() != "" {
			a.persistMessage(turn, string(provider.RoleAssistant), stepText.String())
		}

		if len(toolCalls) > 0 {
			sess := a.buildSessionContext(turn)
			results := a.executeToolCallsParallel(runCtx, sess, toolCalls, emit)
			if runCtx.Err() != nil {
				emit(Event{Type: EventCanceled, Err: runCtx.Err()})
				return finalText.String(), runCtx.Err()
			}
			toolMsg := provider.Message{
				Role:        provider.RoleTool,
				ToolResults: results,
			}
			a.mu.Lock()
			a.messages = append(a.messages, toolMsg)
			a.mu.Unlock()

			var toolSummary []string
			for _, tr := range results {
				prefix := "ok"
				if tr.IsError {
					prefix = "err"
				}
				toolSummary = append(toolSummary, fmt.Sprintf("[%s:%s] %s", tr.Name, prefix, tr.Content))
			}
			a.persistMessage(turn, string(provider.RoleTool), strings.Join(toolSummary, "\n"))
		}

		injected := a.drainQueuedPrompts(turn)
		if len(injected) > 0 {
			if stepText.String() != "" {
				if finalText.Len() > 0 {
					finalText.WriteString("\n\n")
				}
				finalText.WriteString(stepText.String())
			}
			continue
		}

		if len(toolCalls) > 0 {
			continue
		}

		if stepText.String() != "" {
			if finalText.Len() > 0 {
				finalText.WriteString("\n\n")
			}
			finalText.WriteString(stepText.String())
		}
		return finalText.String(), nil
	}
}

func (a *Agent) executeToolCallsParallel(
	ctx context.Context,
	sess *tools.SessionContext,
	calls []provider.ToolCall,
	emit func(Event),
) []provider.ToolResult {
	results := make([]provider.ToolResult, len(calls))
	var wg sync.WaitGroup

	for i, tc := range calls {
		wg.Add(1)
		go func(idx int, call provider.ToolCall) {
			defer wg.Done()
			emit(Event{Type: EventToolStart, ToolCall: &call})

			if ctx.Err() != nil {
				res := tools.ExecResult{IsError: true, Output: ctx.Err().Error()}
				results[idx] = provider.ToolResult{
					ToolCallID: call.ID,
					Name:       call.Name,
					Content:    res.Output,
					IsError:    true,
				}
				emit(Event{Type: EventToolEnd, ToolCall: &call, Result: &res})
				return
			}

			if a.cfg.Registry == nil {
				res := tools.ExecResult{IsError: true, Output: "tool registry is not configured"}
				results[idx] = provider.ToolResult{
					ToolCallID: call.ID,
					Name:       call.Name,
					Content:    res.Output,
					IsError:    true,
				}
				emit(Event{Type: EventToolEnd, ToolCall: &call, Result: &res})
				return
			}

			toolImpl, ok := a.cfg.Registry.Get(call.Name)
			if !ok {
				res := tools.ExecResult{IsError: true, Output: fmt.Sprintf("unknown tool %q", call.Name)}
				results[idx] = provider.ToolResult{
					ToolCallID: call.ID,
					Name:       call.Name,
					Content:    res.Output,
					IsError:    true,
				}
				emit(Event{Type: EventToolEnd, ToolCall: &call, Result: &res})
				return
			}

			rawArgs := call.Arguments
			if len(rawArgs) == 0 {
				rawArgs = json.RawMessage(`{}`)
			}
			res, err := toolImpl.Execute(ctx, sess, rawArgs)
			if err != nil {
				res = tools.ExecResult{IsError: true, Output: err.Error()}
			}
			results[idx] = provider.ToolResult{
				ToolCallID: call.ID,
				Name:       call.Name,
				Content:    res.Output,
				IsError:    res.IsError,
			}
			emit(Event{Type: EventToolEnd, ToolCall: &call, Result: &res})
		}(i, tc)
	}

	wg.Wait()
	return results
}

func (a *Agent) drainQueuedPrompts(turn int64) []QueuedPrompt {
	if a.cfg.Queue == nil {
		return nil
	}
	items := a.cfg.Queue.DequeueAll()
	if len(items) == 0 {
		return nil
	}
	a.mu.Lock()
	for _, it := range items {
		a.messages = append(a.messages, provider.Message{
			Role:    provider.RoleUser,
			Content: it.Content,
		})
	}
	a.mu.Unlock()
	for _, it := range items {
		a.persistMessage(turn, string(provider.RoleUser), it.Content)
	}
	return items
}

</file>

<file path="internal/agent/queue.go">
package agent

import "sync"

// QueuedPrompt represents a user message injected while an agent turn or tool
// execution is already in progress.
type QueuedPrompt struct {
	ID      string
	Content string
}

// PromptQueue is a concurrency-safe FIFO queue supporting mid-stream prompt
// injection without interrupting active tool calls, plus popping the most
// recently queued item back into the user input box.
type PromptQueue struct {
	mu    sync.Mutex
	items []QueuedPrompt
}

// NewPromptQueue constructs an empty thread-safe prompt queue.
func NewPromptQueue() *PromptQueue {
	return &PromptQueue{}
}

// Enqueue appends a prompt to the back of the FIFO queue. Empty or
// whitespace-only prompts are ignored.
func (q *PromptQueue) Enqueue(id, content string) bool {
	if q == nil || content == "" {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = append(q.items, QueuedPrompt{
		ID:      id,
		Content: content,
	})
	return true
}

// DequeueAll removes and returns all queued prompts in FIFO order.
func (q *PromptQueue) DequeueAll() []QueuedPrompt {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return nil
	}
	out := make([]QueuedPrompt, len(q.items))
	copy(out, q.items)
	q.items = nil
	return out
}

// PopLast removes and returns the most recently queued prompt (LIFO pop from
// tail) so the user can pull a queued message back into the editor.
func (q *PromptQueue) PopLast() (QueuedPrompt, bool) {
	if q == nil {
		return QueuedPrompt{}, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	n := len(q.items)
	if n == 0 {
		return QueuedPrompt{}, false
	}
	last := q.items[n-1]
	q.items = q.items[:n-1]
	return last, true
}

// Snapshot returns a copy of currently queued prompts in FIFO order.
func (q *PromptQueue) Snapshot() []QueuedPrompt {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return nil
	}
	out := make([]QueuedPrompt, len(q.items))
	copy(out, q.items)
	return out
}

// Len returns the number of prompts currently waiting in the queue.
func (q *PromptQueue) Len() int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

</file>

<file path="internal/config/config.go">
// Package config loads Apollo's user configuration.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Config contains provider selection and optional model overrides.
type Config struct {
	Provider      string                     `json:"provider,omitempty"`
	Model         string                     `json:"model,omitempty"`
	CompactModel  string                     `json:"compact_model,omitempty"`
	SubagentModel string                     `json:"subagent_model,omitempty"`
	Providers     map[string]Provider        `json:"providers,omitempty"`
	Models        map[string]ThinkingProfile `json:"models,omitempty"`
}

// Provider describes a built-in or custom API endpoint. Type is the adapter
// family (for example, "openai" or "anthropic").
type Provider struct {
	Type    string `json:"type,omitempty"`
	BaseURL string `json:"base_url,omitempty"`
	APIKey  string `json:"api_key,omitempty"`
}

// ThinkingProfile overrides reasoning capabilities for a model ID.
type ThinkingProfile struct {
	ThinkingLevels  []string `json:"thinking_levels,omitempty"`
	ReasoningEffort string   `json:"reasoning_effort,omitempty"`
	BudgetTokens    int      `json:"budget_tokens,omitempty"`
}

// Default returns an empty, usable configuration without embedded credentials.
func Default() Config {
	return Config{Providers: map[string]Provider{}, Models: map[string]ThinkingProfile{}}
}

// Load loads $XDG_CONFIG_HOME/apollo/config.json, or ~/.config/apollo/config.json.
// A missing file is created with mode 0600, without replacing an existing file.
func Load() (Config, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return Config{}, fmt.Errorf("find configuration directory: %w", err)
	}
	return LoadFile(filepath.Join(dir, "apollo", "config.json"))
}

// LoadFile loads path, creating a secure default on first use. Environment
// variables in string values use os.ExpandEnv semantics; missing variables
// expand to an empty string. Expansion is in memory only.
func LoadFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return Config{}, fmt.Errorf("create configuration directory: %w", err)
		}
		f, createErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if createErr == nil {
			_, writeErr := f.WriteString("{}\n")
			closeErr := f.Close()
			if writeErr != nil {
				return Config{}, fmt.Errorf("write configuration: %w", writeErr)
			}
			if closeErr != nil {
				return Config{}, fmt.Errorf("close configuration: %w", closeErr)
			}
			return Default(), nil
		}
		if !os.IsExist(createErr) {
			return Config{}, fmt.Errorf("create configuration: %w", createErr)
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return Config{}, fmt.Errorf("read configuration: %w", err)
	}
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return Config{}, fmt.Errorf("parse configuration: %w", err)
	}
	if _, ok := raw.(map[string]any); !ok {
		return Config{}, fmt.Errorf("parse configuration: expected JSON object")
	}
	data, err = json.Marshal(expand(raw))
	if err != nil {
		return Config{}, fmt.Errorf("expand configuration: %w", err)
	}
	cfg := Default()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse configuration: %w", err)
	}
	return cfg, nil
}

func expand(value any) any {
	switch v := value.(type) {
	case string:
		return os.ExpandEnv(v)
	case []any:
		for i := range v {
			v[i] = expand(v[i])
		}
	case map[string]any:
		for key, item := range v {
			v[key] = expand(item)
		}
	}
	return value
}

</file>

<file path="internal/config/config_test.go">
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadCreatesSecureDefault(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Providers == nil || cfg.Models == nil {
		t.Fatal("default maps are nil")
	}
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "apollo", "config.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
}

func TestLoadCustomConfiguration(t *testing.T) {
	t.Setenv("APOLLO_TEST_KEY", "secret")
	t.Setenv("APOLLO_TEST_MODEL", "model-a")
	path := filepath.Join(t.TempDir(), "config.json")
	input := `{"provider":"custom","model":"${APOLLO_TEST_MODEL}","compact_model":"small","subagent_model":"worker","providers":{"custom":{"type":"openai","base_url":"https://example.test/v1","api_key":"$APOLLO_TEST_KEY"}},"models":{"model-a":{"thinking_levels":["low","high"],"reasoning_effort":"high","budget_tokens":1024}}}`
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != "custom" || cfg.Model != "model-a" || cfg.CompactModel != "small" || cfg.SubagentModel != "worker" {
		t.Fatalf("config = %+v", cfg)
	}
	if p := cfg.Providers["custom"]; p.Type != "openai" || p.APIKey != "secret" || p.BaseURL != "https://example.test/v1" {
		t.Fatalf("provider = %+v", p)
	}
	if p := cfg.Models["model-a"]; len(p.ThinkingLevels) != 2 || p.ReasoningEffort != "high" || p.BudgetTokens != 1024 {
		t.Fatalf("profile = %+v", p)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != input || strings.Contains(string(data), "secret") {
		t.Fatal("configuration was modified or secret persisted")
	}
}

func TestLoadRejectsInvalidConfiguration(t *testing.T) {
	for _, input := range []string{`{`, `null`, `[]`, `{"models":{"x":{"budget_tokens":"bad"}}}`} {
		t.Run(input, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(input), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadFile(path); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

</file>

<file path="internal/db/db.go">
// Package db persists sessions, conversation history, pins, and pre-edit snapshots.
package db

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

// Store owns a SQLite connection. Close it when no longer needed.
type Store struct{ db *sql.DB }

type Session struct {
	ID        string
	Title     string
	CreatedAt string
}
type Message struct {
	ID        int64
	SessionID string
	Turn      int64
	Role      string
	Content   string
	CreatedAt string
}
type Pin struct {
	ID        int64
	SessionID string
	Content   string
	CreatedAt string
}

// Snapshot stores the state before the first modification of a path in a turn.
// Exists distinguishes an absent file from an existing empty file. Mode is its
// original os.FileMode permission bits; Content is the original file data.
type Snapshot struct {
	SessionID string
	Turn      int64
	Path      string
	Exists    bool
	Mode      uint32
	Content   []byte
}

// Open opens or creates a store at path. Use ":memory:" for an in-memory store.
// A single connection keeps foreign key enforcement and in-memory databases consistent.
func Open(path string) (*Store, error) {
	d, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	d.SetMaxOpenConns(1)
	const schema = `PRAGMA foreign_keys = ON;
 PRAGMA busy_timeout = 5000;
 CREATE TABLE IF NOT EXISTS sessions (id TEXT PRIMARY KEY NOT NULL, title TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
 CREATE TABLE IF NOT EXISTS messages (id INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, turn INTEGER NOT NULL CHECK(turn >= 0), role TEXT NOT NULL, content TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
 CREATE INDEX IF NOT EXISTS messages_session ON messages(session_id,id);
 CREATE TABLE IF NOT EXISTS pins (id INTEGER PRIMARY KEY AUTOINCREMENT, session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, content TEXT NOT NULL, created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')));
 CREATE INDEX IF NOT EXISTS pins_session ON pins(session_id,id);
 CREATE TABLE IF NOT EXISTS file_snapshots (session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, turn INTEGER NOT NULL CHECK(turn >= 0), path TEXT NOT NULL, file_exists INTEGER NOT NULL CHECK(file_exists IN (0,1)), mode INTEGER NOT NULL, content BLOB NOT NULL, PRIMARY KEY(session_id,turn,path));`
	if _, err = d.Exec(schema); err != nil {
		d.Close()
		return nil, fmt.Errorf("initialize database: %w", err)
	}
	return &Store{db: d}, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) CreateSession(id, title string) error {
	_, err := s.db.Exec(`INSERT INTO sessions(id,title) VALUES (?,?)`, id, title)
	return err
}
func (s *Store) GetSession(id string) (Session, error) {
	var v Session
	err := s.db.QueryRow(`SELECT id,title,created_at FROM sessions WHERE id=?`, id).Scan(&v.ID, &v.Title, &v.CreatedAt)
	return v, err
}
func (s *Store) ListSessions() ([]Session, error) {
	rows, err := s.db.Query(`SELECT id,title,created_at FROM sessions ORDER BY created_at DESC, rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var v Session
		if err = rows.Scan(&v.ID, &v.Title, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) DeleteSession(id string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE id=?`, id)
	return err
}
func (s *Store) AddMessage(sessionID string, turn int64, role, content string) (int64, error) {
	r, err := s.db.Exec(`INSERT INTO messages(session_id,turn,role,content) VALUES (?,?,?,?)`, sessionID, turn, role, content)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}
func (s *Store) Messages(sessionID string) ([]Message, error) {
	rows, err := s.db.Query(`SELECT id,session_id,turn,role,content,created_at FROM messages WHERE session_id=? ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var v Message
		if err = rows.Scan(&v.ID, &v.SessionID, &v.Turn, &v.Role, &v.Content, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) AddPin(sessionID, content string) (int64, error) {
	r, err := s.db.Exec(`INSERT INTO pins(session_id,content) VALUES (?,?)`, sessionID, content)
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}
func (s *Store) Pins(sessionID string) ([]Pin, error) {
	rows, err := s.db.Query(`SELECT id,session_id,content,created_at FROM pins WHERE session_id=? ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Pin
	for rows.Next() {
		var v Pin
		if err = rows.Scan(&v.ID, &v.SessionID, &v.Content, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) DeletePin(sessionID string, id int64) error {
	_, err := s.db.Exec(`DELETE FROM pins WHERE session_id=? AND id=?`, sessionID, id)
	return err
}

// SaveSnapshot retains the first snapshot for a path in a turn, even if saved again.
func (s *Store) SaveSnapshot(v Snapshot) error {
	content := v.Content
	if content == nil {
		content = []byte{}
	}
	_, err := s.db.Exec(`INSERT INTO file_snapshots(session_id,turn,path,file_exists,mode,content) VALUES (?,?,?,?,?,?) ON CONFLICT(session_id,turn,path) DO NOTHING`, v.SessionID, v.Turn, v.Path, v.Exists, v.Mode, content)
	return err
}

// Snapshots returns all original file states for one turn, ordered by path.
func (s *Store) Snapshots(sessionID string, turn int64) ([]Snapshot, error) {
	rows, err := s.db.Query(`SELECT session_id,turn,path,file_exists,mode,content FROM file_snapshots WHERE session_id=? AND turn=? ORDER BY path`, sessionID, turn)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Snapshot
	for rows.Next() {
		var v Snapshot
		if err = rows.Scan(&v.SessionID, &v.Turn, &v.Path, &v.Exists, &v.Mode, &v.Content); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// DeleteSnapshots removes a turn's snapshots after a successful rollback.
func (s *Store) DeleteSnapshots(sessionID string, turn int64) error {
	_, err := s.db.Exec(`DELETE FROM file_snapshots WHERE session_id=? AND turn=?`, sessionID, turn)
	return err
}

// SnapshotTurns lists undoable turns from newest to oldest.
func (s *Store) SnapshotTurns(sessionID string) ([]int64, error) {
	rows, err := s.db.Query(`SELECT DISTINCT turn FROM file_snapshots WHERE session_id=? ORDER BY turn DESC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var turn int64
		if err = rows.Scan(&turn); err != nil {
			return nil, err
		}
		out = append(out, turn)
	}
	return out, rows.Err()
}

</file>

<file path="internal/db/db_test.go">
package db

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func TestStorePersistenceAndIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apollo.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if err = s.CreateSession(id, "title "+id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.AddMessage("missing", 1, "user", "bad"); err == nil {
		t.Fatal("foreign key accepted missing session")
	}
	if _, err = s.AddMessage("a", 1, "user", "first"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AddMessage("a", 1, "assistant", "second"); err != nil {
		t.Fatal(err)
	}
	pin, err := s.AddPin("a", "remember")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeletePin("b", pin); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveSnapshot(Snapshot{SessionID: "a", Turn: 1, Path: "x", Exists: true, Mode: 0600, Content: []byte("original")}); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveSnapshot(Snapshot{SessionID: "a", Turn: 1, Path: "x", Exists: true, Content: []byte("changed")}); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveSnapshot(Snapshot{SessionID: "a", Turn: 2, Path: "new", Exists: false}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	session, err := s.GetSession("a")
	if err != nil || session.Title != "title a" || session.CreatedAt == "" {
		t.Fatalf("session: %+v %v", session, err)
	}
	sessions, err := s.ListSessions()
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions: %+v %v", sessions, err)
	}
	messages, err := s.Messages("a")
	if err != nil || len(messages) != 2 || messages[0].Content != "first" || messages[1].Content != "second" {
		t.Fatalf("messages: %+v %v", messages, err)
	}
	pins, err := s.Pins("a")
	if err != nil || len(pins) != 1 || pins[0].ID != pin {
		t.Fatalf("pins: %+v %v", pins, err)
	}
	snaps, err := s.Snapshots("a", 1)
	if err != nil || len(snaps) != 1 || string(snaps[0].Content) != "original" || snaps[0].Mode != 0600 || !snaps[0].Exists {
		t.Fatalf("snapshots: %+v %v", snaps, err)
	}
	snaps, err = s.Snapshots("a", 2)
	if err != nil || len(snaps) != 1 || snaps[0].Exists || len(snaps[0].Content) != 0 {
		t.Fatalf("absent snapshot: %+v %v", snaps, err)
	}
	turns, err := s.SnapshotTurns("a")
	if err != nil || !reflect.DeepEqual(turns, []int64{2, 1}) {
		t.Fatalf("turns: %v %v", turns, err)
	}
	if err = s.DeleteSnapshots("a", 1); err != nil {
		t.Fatal(err)
	}
	turns, err = s.SnapshotTurns("a")
	if err != nil || !reflect.DeepEqual(turns, []int64{2}) {
		t.Fatalf("remaining turns: %v %v", turns, err)
	}
	if err = s.DeleteSession("a"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetSession("a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted session: %v", err)
	}
	messages, err = s.Messages("a")
	if err != nil || len(messages) != 0 {
		t.Fatalf("cascade messages: %v %v", messages, err)
	}
	pins, err = s.Pins("a")
	if err != nil || len(pins) != 0 {
		t.Fatalf("cascade pins: %v %v", pins, err)
	}
	snaps, err = s.Snapshots("a", 2)
	if err != nil || len(snaps) != 0 {
		t.Fatalf("cascade snapshots: %v %v", snaps, err)
	}
}

func TestMemoryStoreConstraints(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.CreateSession("s", ""); err != nil {
		t.Fatal(err)
	}
	if err = s.CreateSession("s", ""); err == nil {
		t.Fatal("duplicate session accepted")
	}
	if _, err = s.AddMessage("s", -1, "user", "x"); err == nil {
		t.Fatal("negative turn accepted")
	}
	if err = s.SaveSnapshot(Snapshot{SessionID: "missing", Path: "x"}); err == nil {
		t.Fatal("orphan snapshot accepted")
	}
	pin, err := s.AddPin("s", "x")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeletePin("s", pin); err != nil {
		t.Fatal(err)
	}
	pins, err := s.Pins("s")
	if err != nil || len(pins) != 0 {
		t.Fatalf("delete pin: %v %v", pins, err)
	}
}

</file>

<file path="internal/mcp/client.go">
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	defaultMCPProtocolVersion = "2024-11-05"
	maxMCPResponseBytes         = 4 * 1024 * 1024
)

// DefaultClient implements Client with per-server lazy initialization,
// concurrency-safe JSON-RPC framing over stdio or HTTP, and schema stripping
// to minimize prompt token overhead.
type DefaultClient struct {
	mu         sync.RWMutex
	configs    map[string]ServerConfig
	order      []string
	sessions   map[string]*serverSession
	httpClient *http.Client
}

// NewClient constructs a lazy MCP client from server configurations.
// No subprocesses are started or network calls made until ListTools or CallTool.
func NewClient(configs []ServerConfig, httpClient *http.Client) *DefaultClient {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	c := &DefaultClient{
		configs:    make(map[string]ServerConfig, len(configs)),
		sessions:   make(map[string]*serverSession, len(configs)),
		httpClient: httpClient,
	}
	for _, cfg := range configs {
		name := strings.TrimSpace(cfg.Name)
		if name == "" || cfg.Disabled {
			continue
		}
		cfg.Name = name
		if cfg.Transport == "" {
			if strings.TrimSpace(cfg.Command) != "" {
				cfg.Transport = TransportStdio
			} else if strings.TrimSpace(cfg.URL) != "" {
				cfg.Transport = TransportHTTP
			}
		}
		if _, exists := c.configs[name]; !exists {
			c.order = append(c.order, name)
		}
		c.configs[name] = cfg
	}
	return c
}

// QualifyToolName formats a canonical namespace for an MCP tool.
func QualifyToolName(serverName, toolName string) string {
	return "mcp__" + sanitizeIdent(serverName) + "__" + sanitizeIdent(toolName)
}

func sanitizeIdent(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.TrimSpace(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "item"
	}
	return out
}

// ListTools lazily connects and fetches tool summaries from enabled servers.
func (c *DefaultClient) ListTools(ctx context.Context, serverName string) ([]ToolSummary, error) {
	targets, err := c.selectServers(serverName)
	if err != nil {
		return nil, err
	}

	var all []ToolSummary
	for _, cfg := range targets {
		sess, err := c.ensureSession(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("mcp server %q: %w", cfg.Name, err)
		}
		summaries, err := sess.listTools(ctx)
		if err != nil {
			return nil, fmt.Errorf("mcp server %q list tools: %w", cfg.Name, err)
		}
		all = append(all, summaries...)
	}
	return all, nil
}

// CallTool lazily connects to serverName and invokes toolName with arguments.
func (c *DefaultClient) CallTool(ctx context.Context, serverName, toolName string, arguments json.RawMessage) (CallResult, error) {
	name := strings.TrimSpace(serverName)
	if name == "" {
		return CallResult{}, fmt.Errorf("mcp server name is required")
	}
	tName := strings.TrimSpace(toolName)
	if tName == "" {
		return CallResult{}, fmt.Errorf("mcp tool name is required")
	}

	c.mu.RLock()
	cfg, ok := c.configs[name]
	c.mu.RUnlock()
	if !ok {
		return CallResult{}, fmt.Errorf("mcp server %q is not configured or disabled", name)
	}

	sess, err := c.ensureSession(ctx, cfg)
	if err != nil {
		return CallResult{}, fmt.Errorf("mcp server %q: %w", name, err)
	}
	return sess.callTool(ctx, tName, arguments)
}

// Close closes all active MCP server sessions cleanly.
func (c *DefaultClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	var firstErr error
	for name, sess := range c.sessions {
		if err := sess.close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("close mcp %q: %w", name, err)
		}
		delete(c.sessions, name)
	}
	return firstErr
}

func (c *DefaultClient) selectServers(serverName string) ([]ServerConfig, error) {
	target := strings.TrimSpace(serverName)
	c.mu.RLock()
	defer c.mu.RUnlock()

	if target != "" {
		cfg, ok := c.configs[target]
		if !ok {
			return nil, fmt.Errorf("mcp server %q is not configured or disabled", target)
		}
		return []ServerConfig{cfg}, nil
	}

	out := make([]ServerConfig, 0, len(c.order))
	for _, k := range c.order {
		if cfg, ok := c.configs[k]; ok {
			out = append(out, cfg)
		}
	}
	return out, nil
}

func (c *DefaultClient) ensureSession(ctx context.Context, cfg ServerConfig) (*serverSession, error) {
	c.mu.RLock()
	if existing, ok := c.sessions[cfg.Name]; ok {
		c.mu.RUnlock()
		if err := existing.ensureInitialized(ctx); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c.mu.RUnlock()

	c.mu.Lock()
	if existing, ok := c.sessions[cfg.Name]; ok {
		c.mu.Unlock()
		if err := existing.ensureInitialized(ctx); err != nil {
			return nil, err
		}
		return existing, nil
	}
	sess := newServerSession(cfg, c.httpClient)
	c.sessions[cfg.Name] = sess
	c.mu.Unlock()

	if err := sess.ensureInitialized(ctx); err != nil {
		return nil, err
	}
	return sess, nil
}

type serverSession struct {
	cfg        ServerConfig
	httpClient *http.Client

	initOnce sync.Once
	initErr  error

	ioMu       sync.Mutex
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	stdoutLine *bufio.Reader
	nextID     atomic.Int64
	sessionID  string // HTTP MCP session header if provided

	toolsMu     sync.Mutex
	cachedTools []ToolSummary
}

func newServerSession(cfg ServerConfig, httpClient *http.Client) *serverSession {
	return &serverSession{
		cfg:        cfg,
		httpClient: httpClient,
	}
}

func (s *serverSession) ensureInitialized(ctx context.Context) error {
	s.initOnce.Do(func() {
		s.initErr = s.initialize(ctx)
	})
	return s.initErr
}

func (s *serverSession) initialize(ctx context.Context) error {
	switch s.cfg.Transport {
	case TransportStdio:
		if strings.TrimSpace(s.cfg.Command) == "" {
			return fmt.Errorf("stdio transport requires command")
		}
		cmd := exec.Command(s.cfg.Command, s.cfg.Args...)
		if strings.TrimSpace(s.cfg.Dir) != "" {
			cmd.Dir = s.cfg.Dir
		}
		if len(s.cfg.Env) > 0 {
			env := os.Environ()
			for k, v := range s.cfg.Env {
				env = append(env, k+"="+v)
			}
			cmd.Env = env
		}
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return fmt.Errorf("stdin pipe: %w", err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			_ = stdin.Close()
			return fmt.Errorf("stdout pipe: %w", err)
		}
		cmd.Stderr = io.Discard

		if err := cmd.Start(); err != nil {
			_ = stdin.Close()
			_ = stdout.Close()
			return fmt.Errorf("start stdio server: %w", err)
		}

		s.ioMu.Lock()
		s.cmd = cmd
		s.stdin = stdin
		s.stdoutLine = bufio.NewReader(stdout)
		s.ioMu.Unlock()

	case TransportHTTP:
		if strings.TrimSpace(s.cfg.URL) == "" {
			return fmt.Errorf("http transport requires url")
		}
	default:
		return fmt.Errorf("unsupported mcp transport %q", s.cfg.Transport)
	}

	initParams := map[string]any{
		"protocolVersion": defaultMCPProtocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo": map[string]any{
			"name":    "apollo",
			"version": "1.0.0",
		},
	}
	if _, err := s.rpcCall(ctx, "initialize", initParams); err != nil {
		_ = s.close()
		return fmt.Errorf("initialize handshake: %w", err)
	}
	// Best-effort initialized notification (ignored if server rejects notifications).
	_ = s.rpcNotify(ctx, "notifications/initialized", map[string]any{})
	return nil
}

func (s *serverSession) listTools(ctx context.Context) ([]ToolSummary, error) {
	s.toolsMu.Lock()
	if s.cachedTools != nil {
		out := append([]ToolSummary(nil), s.cachedTools...)
		s.toolsMu.Unlock()
		return out, nil
	}
	s.toolsMu.Unlock()

	rawResult, err := s.rpcCall(ctx, "tools/list", map[string]any{})
	if err != nil {
		return nil, err
	}

	var payload struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(rawResult, &payload); err != nil {
		return nil, fmt.Errorf("decode tools/list result: %w", err)
	}

	maxDesc := s.cfg.effectiveMaxDesc()
	summaries := make([]ToolSummary, 0, len(payload.Tools))
	for _, t := range payload.Tools {
		tName := strings.TrimSpace(t.Name)
		if tName == "" {
			continue
		}
		summaries = append(summaries, ToolSummary{
			Server:         s.cfg.Name,
			Name:           tName,
			QualifiedName:  QualifyToolName(s.cfg.Name, tName),
			Description:    truncateDescription(t.Description, maxDesc),
			StrippedSchema: StripSchema(t.InputSchema),
		})
	}

	s.toolsMu.Lock()
	s.cachedTools = append([]ToolSummary(nil), summaries...)
	s.toolsMu.Unlock()

	return summaries, nil
}

func (s *serverSession) callTool(ctx context.Context, toolName string, arguments json.RawMessage) (CallResult, error) {
	argsAny := map[string]any{}
	if len(bytes.TrimSpace(arguments)) > 0 {
		if err := json.Unmarshal(arguments, &argsAny); err != nil {
			return CallResult{}, fmt.Errorf("invalid tool arguments JSON: %w", err)
		}
	}

	rawResult, err := s.rpcCall(ctx, "tools/call", map[string]any{
		"name":      toolName,
		"arguments": argsAny,
	})
	if err != nil {
		return CallResult{}, err
	}

	var parsed struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
			URI  string `json:"uri"`
			Data string `json:"data"`
		} `json:"content"`
	}
	if err := json.Unmarshal(rawResult, &parsed); err != nil {
		// Fallback to raw JSON string if server returns non-array content.
		return CallResult{
			Content: string(rawResult),
		}, nil
	}

	var parts []string
	for _, item := range parsed.Content {
		switch {
		case item.Text != "":
			parts = append(parts, item.Text)
		case item.URI != "":
			parts = append(parts, fmt.Sprintf("[%s] %s", item.Type, item.URI))
		case item.Data != "":
			parts = append(parts, fmt.Sprintf("[%s data: %d bytes]", item.Type, len(item.Data)))
		}
	}
	text := strings.TrimSpace(strings.Join(parts, "\n"))
	if text == "" {
		text = "(empty MCP response)"
	}
	return CallResult{
		Content: text,
		IsError: parsed.IsError,
	}, nil
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("JSON-RPC error %d: %s", e.Code, e.Message)
}

func (s *serverSession) rpcCall(ctx context.Context, method string, params any) (json.RawMessage, error) {
	callCtx, cancel := context.WithTimeout(ctx, s.cfg.effectiveTimeout())
	defer cancel()

	id := s.nextID.Add(1)
	reqObj := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}

	switch s.cfg.Transport {
	case TransportStdio:
		return s.rpcStdio(callCtx, id, reqObj)
	case TransportHTTP:
		return s.rpcHTTP(callCtx, reqObj)
	default:
		return nil, fmt.Errorf("unsupported transport %q", s.cfg.Transport)
	}
}

func (s *serverSession) rpcNotify(ctx context.Context, method string, params any) error {
	reqObj := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	}
	switch s.cfg.Transport {
	case TransportStdio:
		s.ioMu.Lock()
		defer s.ioMu.Unlock()
		if s.stdin == nil {
			return nil
		}
		line, err := json.Marshal(reqObj)
		if err != nil {
			return err
		}
		_, err = s.stdin.Write(append(line, '\n'))
		return err
	case TransportHTTP:
		_, _ = s.rpcHTTP(ctx, reqObj)
		return nil
	default:
		return nil
	}
}

func (s *serverSession) rpcStdio(ctx context.Context, expectedID int64, reqObj map[string]any) (json.RawMessage, error) {
	line, err := json.Marshal(reqObj)
	if err != nil {
		return nil, err
	}

	s.ioMu.Lock()
	defer s.ioMu.Unlock()

	if s.stdin == nil || s.stdoutLine == nil {
		return nil, fmt.Errorf("stdio session not open")
	}
	if _, err := s.stdin.Write(append(line, '\n')); err != nil {
		return nil, fmt.Errorf("write stdio request: %w", err)
	}

	type readOutcome struct {
		line string
		err  error
	}

	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		ch := make(chan readOutcome, 1)
		go func() {
			rawLine, readErr := s.stdoutLine.ReadString('\n')
			ch <- readOutcome{line: rawLine, err: readErr}
		}()

		var outcome readOutcome
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case outcome = <-ch:
		}

		if outcome.err != nil {
			return nil, fmt.Errorf("read stdio response: %w", outcome.err)
		}
		trimmed := strings.TrimSpace(outcome.line)
		if trimmed == "" {
			continue
		}

		var msg struct {
			ID     *int64          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *rpcError       `json:"error"`
		}
		if err := json.Unmarshal([]byte(trimmed), &msg); err != nil {
			// Skip non-JSON diagnostic lines if any.
			continue
		}
		// Skip server-initiated notifications (no id).
		if msg.ID == nil {
			continue
		}
		if *msg.ID != expectedID {
			continue
		}
		if msg.Error != nil {
			return nil, msg.Error
		}
		return msg.Result, nil
	}
}

func (s *serverSession) rpcHTTP(ctx context.Context, reqObj map[string]any) (json.RawMessage, error) {
	bodyBytes, err := json.Marshal(reqObj)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.URL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range s.cfg.Headers {
		httpReq.Header.Set(k, v)
	}

	s.ioMu.Lock()
	sid := s.sessionID
	s.ioMu.Unlock()
	if sid != "" {
		httpReq.Header.Set("Mcp-Session-Id", sid)
	}

	resp, err := s.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if newSID := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")); newSID != "" {
		s.ioMu.Lock()
		s.sessionID = newSID
		s.ioMu.Unlock()
	}

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxMCPResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read http response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	payload := extractJSONPayload(respBytes)
	if len(payload) == 0 {
		return nil, nil
	}

	var rpcResp struct {
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(payload, &rpcResp); err != nil {
		return nil, fmt.Errorf("decode mcp HTTP JSON: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, rpcResp.Error
	}
	return rpcResp.Result, nil
}

// extractJSONPayload handles both plain JSON and SSE "data: {...}" responses
// that Streamable HTTP MCP servers may return.
func extractJSONPayload(raw []byte) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '{' || trimmed[0] == '[' {
		return trimmed
	}
	for _, line := range bytes.Split(trimmed, []byte("\n")) {
		l := bytes.TrimSpace(line)
		if bytes.HasPrefix(l, []byte("data:")) {
			data := bytes.TrimSpace(bytes.TrimPrefix(l, []byte("data:")))
			if len(data) > 0 && !bytes.Equal(data, []byte("[DONE]")) {
				return data
			}
		}
	}
	return trimmed
}

func (s *serverSession) close() error {
	s.ioMu.Lock()
	defer s.ioMu.Unlock()

	var firstErr error
	if s.stdin != nil {
		if err := s.stdin.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.stdin = nil
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
		if err := s.cmd.Wait(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.cmd = nil
	}
	return firstErr
}

// StripSchema removes verbose documentation/metadata keys from a JSON Schema
// while preserving structural types, required fields, enums, and property types
// so tool declarations consume minimal context tokens.
func StripSchema(raw json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(raw)) == 0 {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	var node any
	if err := json.Unmarshal(raw, &node); err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	stripped := stripNode(node)
	if stripped == nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	out, err := json.Marshal(stripped)
	if err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return json.RawMessage(out)
}

var droppedSchemaKeys = map[string]bool{
	"description":  true,
	"title":        true,
	"examples":     true,
	"default":      true,
	"$schema":      true,
	"$id":          true,
	"$comment":     true,
	"deprecated":   true,
	"readOnly":     true,
	"writeOnly":    true,
	"minLength":    true,
	"maxLength":    true,
	"pattern":      true,
	"format":       true,
	"minimum":      true,
	"maximum":      true,
	"minItems":     true,
	"maxItems":     true,
	"uniqueItems":  true,
	"additionalProperties": true,
}

func stripNode(node any) any {
	switch v := node.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		keys := make([]string, 0, len(v))
		for k := range v {
			if !droppedSchemaKeys[k] {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			val := v[k]
			if k == "properties" {
				if propMap, ok := val.(map[string]any); ok {
					cleanProps := make(map[string]any, len(propMap))
					pKeys := make([]string, 0, len(propMap))
					for pk := range propMap {
						pKeys = append(pKeys, pk)
					}
					sort.Strings(pKeys)
					for _, pk := range pKeys {
						cleanProps[pk] = stripNode(propMap[pk])
					}
					out[k] = cleanProps
					continue
				}
			}
			out[k] = stripNode(val)
		}
		return out
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, stripNode(item))
		}
		return out
	default:
		return v
	}
}

func truncateDescription(desc string, maxChars int) string {
	clean := strings.Join(strings.Fields(strings.TrimSpace(desc)), " ")
	if clean == "" {
		return "MCP tool"
	}
	if maxChars <= 3 || len(clean) <= maxChars {
		return clean
	}
	return clean[:maxChars-3] + "..."
}

</file>

<file path="internal/mcp/mcp_test.go">
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

// TestStdioMCPHelperProcess acts as a minimal JSON-RPC 2.0 MCP server when
// invoked with APOLLO_MCP_HELPER=1 during unit tests.
func TestStdioMCPHelperProcess(t *testing.T) {
	if os.Getenv("APOLLO_MCP_HELPER") != "1" {
		return
	}

	reader := bufio.NewReader(os.Stdin)
	writer := bufio.NewWriter(os.Stdout)

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			os.Exit(0)
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
			continue
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}

		var resp map[string]any
		switch req.Method {
		case "initialize":
			resp = map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"protocolVersion": "2024-11-05",
					"serverInfo":    map[string]any{"name": "mock-stdio", "version": "0.1"},
				},
			}
		case "tools/list":
			resp = map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"tools": []map[string]any{
						{
							"name":        "query_db",
							"description": "Execute a read-only SQL query against the analytics warehouse with strict row limits and verbose documentation.",
							"inputSchema": map[string]any{
								"$schema":     "https://json-schema.org/draft/2020-12/schema",
								"title":       "QueryDBInput",
								"type":        "object",
								"description": "Verbose outer description",
								"properties": map[string]any{
									"sql": map[string]any{
										"type":        "string",
										"description": "Long SQL documentation that wastes context tokens",
										"minLength":   1,
										"maxLength":   5000,
										"examples":    []string{"SELECT 1"},
									},
									"limit": map[string]any{
										"type":    "integer",
										"default": 100,
										"minimum": 1,
										"maximum": 1000,
									},
								},
								"required": []string{"sql"},
							},
						},
					},
				},
			}
		case "tools/call":
			resp = map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"result": map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": `{"rows":42}`},
					},
				},
			}
		default:
			resp = map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(req.ID),
				"error":   map[string]any{"code": -32601, "message": "method not found"},
			}
		}

		encoded, _ := json.Marshal(resp)
		_, _ = writer.Write(append(encoded, '\n'))
		_ = writer.Flush()
	}
}

func TestMCPLazyLoadingAndStrippedSchemaStdio(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	client := NewClient([]ServerConfig{
		{
			Name:       "warehouse",
			Transport:  TransportStdio,
			Command:    exe,
			Args:       []string{"-test.run=TestStdioMCPHelperProcess", "-test.v=false"},
			Env:        map[string]string{"APOLLO_MCP_HELPER": "1"},
			MaxDescLen: 40,
		},
	}, nil)
	defer func() { _ = client.Close() }()

	// Lazy loading: no session created prior to ListTools/CallTool.
	client.mu.RLock()
	activeSessions := len(client.sessions)
	client.mu.RUnlock()
	if activeSessions != 0 {
		t.Fatalf("expected 0 active sessions before first call, got %d", activeSessions)
	}

	tools, err := client.ListTools(context.Background(), "warehouse")
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(tools))
	}

	got := tools[0]
	if got.QualifiedName != "mcp__warehouse__query_db" {
		t.Fatalf("unexpected qualified name: %q", got.QualifiedName)
	}
	if len(got.Description) > 40 || !strings.HasSuffix(got.Description, "...") {
		t.Fatalf("expected truncated description <= 40 chars, got %q", got.Description)
	}

	schemaStr := string(got.StrippedSchema)
	for _, forbidden := range []string{"description", "title", "examples", "default", "$schema", "minLength", "maximum"} {
		if strings.Contains(schemaStr, `"`+forbidden+`"`) {
			t.Fatalf("stripped schema still contains %q: %s", forbidden, schemaStr)
		}
	}
	if !strings.Contains(schemaStr, `"required":["sql"]`) || !strings.Contains(schemaStr, `"type":"integer"`) {
		t.Fatalf("stripped schema lost structural constraints: %s", schemaStr)
	}

	callRes, err := client.CallTool(context.Background(), "warehouse", "query_db", json.RawMessage(`{"sql":"SELECT 1"}`))
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	if callRes.IsError || callRes.Content != `{"rows":42}` {
		t.Fatalf("unexpected CallTool result: %+v", callRes)
	}
}

func TestMCPHTTPTransportAndSSEPayload(t *testing.T) {
	var rpcCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-test" {
			t.Errorf("missing auth header: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Mcp-Session-Id", "sess-http-1")

		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		rpcCalls.Add(1)

		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2024-11-05"}
		case "tools/list":
			result = map[string]any{
				"tools": []map[string]any{
					{
						"name":        "ping_remote",
						"description": "Check remote health",
						"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"host": map[string]any{"type": "string", "description": "target host"}}},
					},
				},
			}
		case "tools/call":
			// Return SSE-formatted data line to test Streamable HTTP extraction.
			w.Header().Set("Content-Type", "text/event-stream")
			payload, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"content": []map[string]any{{"type": "text", "text": "pong from http"}},
				},
			})
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(payload))
			return
		}

		resp, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  result,
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(resp)
	}))
	defer srv.Close()

	client := NewClient([]ServerConfig{
		{
			Name:      "remote",
			Transport: TransportHTTP,
			URL:       srv.URL,
			Headers:   map[string]string{"Authorization": "Bearer tok-test"},
		},
	}, srv.Client())
	defer func() { _ = client.Close() }()

	list, err := client.ListTools(context.Background(), "remote")
	if err != nil || len(list) != 1 || list[0].QualifiedName != "mcp__remote__ping_remote" {
		t.Fatalf("unexpected HTTP ListTools: list=%+v err=%v", list, err)
	}

	call, err := client.CallTool(context.Background(), "remote", "ping_remote", json.RawMessage(`{"host":"localhost"}`))
	if err != nil || call.IsError || call.Content != "pong from http" {
		t.Fatalf("unexpected HTTP CallTool: call=%+v err=%v", call, err)
	}
	if rpcCalls.Load() < 3 {
		t.Fatalf("expected initialize + tools/list + tools/call RPCs, got %d", rpcCalls.Load())
	}
}

</file>

<file path="internal/mcp/types.go">
// Package mcp implements a token-efficient Model Context Protocol (MCP) client
// supporting stdio and HTTP transports with lazy connection/loading and
// stripped JSON schemas.
package mcp

import (
	"context"
	"encoding/json"
	"time"
)

// Transport identifies how Apollo communicates with an MCP server.
type Transport string

const (
	TransportStdio Transport = "stdio"
	TransportHTTP  Transport = "http"
)

// ServerConfig defines a single external MCP server. Nothing is spawned or
// dialed until on-demand discovery or tool execution is requested.
type ServerConfig struct {
	Name        string            `json:"name"`
	Transport   Transport         `json:"transport"`
	Command     string            `json:"command,omitempty"`      // stdio: executable path or name
	Args        []string          `json:"args,omitempty"`         // stdio: command arguments
	Env         map[string]string `json:"env,omitempty"`          // stdio: extra environment variables
	Dir         string            `json:"dir,omitempty"`          // stdio: optional working directory
	URL         string            `json:"url,omitempty"`          // http: MCP endpoint URL
	Headers     map[string]string `json:"headers,omitempty"`      // http: static headers (e.g. Authorization)
	TimeoutSec  int               `json:"timeout_sec,omitempty"`  // per-call timeout (default 30s)
	Disabled    bool              `json:"disabled,omitempty"`     // skip server when true
	MaxDescLen  int               `json:"max_desc_len,omitempty"` // stripped description cap (default 160)
}

func (c ServerConfig) effectiveTimeout() time.Duration {
	if c.TimeoutSec > 0 {
		return time.Duration(c.TimeoutSec) * time.Second
	}
	return 30 * time.Second
}

func (c ServerConfig) effectiveMaxDesc() int {
	if c.MaxDescLen > 0 {
		return c.MaxDescLen
	}
	return 160
}

// ToolSummary holds token-lean metadata and a stripped parameter schema for an
// MCP tool. Full schema parsing is deferred until execution or explicit load.
type ToolSummary struct {
	Server         string          `json:"server"`
	Name           string          `json:"name"`
	QualifiedName  string          `json:"qualified_name"` // e.g. "mcp__<server>__<tool>"
	Description    string          `json:"description"`
	StrippedSchema json.RawMessage `json:"stripped_schema"`
}

// CallResult represents normalized output returned by an MCP tool call.
type CallResult struct {
	Content string `json:"content"`
	IsError bool   `json:"is_error,omitempty"`
}

// Client abstracts lazy discovery and execution across configured MCP servers.
type Client interface {
	// ListTools lazily initializes/discovers tools from all enabled servers (or a
	// single server if serverName is non-empty) using stripped schemas.
	ListTools(ctx context.Context, serverName string) ([]ToolSummary, error)

	// CallTool lazily connects to the target server if needed and executes toolName.
	CallTool(ctx context.Context, serverName, toolName string, arguments json.RawMessage) (CallResult, error)

	// Close terminates all active stdio subprocesses and releases resources.
	Close() error
}

</file>

<file path="internal/prompt/init.go">
package prompt

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxScanDepth      = 3
	maxManifestBytes  = 4096
	maxTotalScanBytes = 24576
)

// InitCompleter abstracts a single LLM completion call used by /init.
type InitCompleter interface {
	CompleteInit(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// ScanResult holds the deterministic structure and key manifests of a project.
type ScanResult struct {
	Root      string
	Tree      []string
	Manifests map[string]string
}

var defaultIgnoredDirs = map[string]bool{
	".git":         true,
	".apollo":      true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	"target":       true,
	".next":        true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
}

var keyManifestFiles = map[string]bool{
	"go.mod":             true,
	"package.json":       true,
	"Cargo.toml":         true,
	"pyproject.toml":     true,
	"requirements.txt":   true,
	"Makefile":           true,
	"CMakeLists.txt":     true,
	"Dockerfile":         true,
	"docker-compose.yml": true,
	"README.md":          true,
	"AGENT.md":           true,
	"CLAUDE.md":          true,
	"CRUSH.md":           true,
}

// ScanProject deterministically scans root up to 3 directory levels deep and
// reads key project manifests with strict byte caps to preserve context tokens.
func ScanProject(root string) (ScanResult, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return ScanResult{}, fmt.Errorf("resolve project root: %w", err)
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return ScanResult{}, fmt.Errorf("stat project root: %w", err)
	}
	if !info.IsDir() {
		return ScanResult{}, fmt.Errorf("project root %s is not a directory", absRoot)
	}

	res := ScanResult{
		Root:      absRoot,
		Manifests: make(map[string]string),
	}

	totalManifestBytes := 0
	var manifestCandidates []string

	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == absRoot {
			return nil
		}

		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			return err
		}
		parts := strings.Split(rel, string(filepath.Separator))
		depth := len(parts)

		if d.IsDir() {
			if defaultIgnoredDirs[d.Name()] || (strings.HasPrefix(d.Name(), ".") && d.Name() != ".github") {
				return filepath.SkipDir
			}
			if depth > maxScanDepth {
				return filepath.SkipDir
			}
			res.Tree = append(res.Tree, filepath.ToSlash(rel)+"/")
			return nil
		}

		// Allow files inside depth-3 directories (e.g. a/b/c/file.go), prune deeper.
		if depth > maxScanDepth+1 {
			return nil
		}

		slashRel := filepath.ToSlash(rel)
		res.Tree = append(res.Tree, slashRel)

		if depth == 1 && keyManifestFiles[d.Name()] {
			manifestCandidates = append(manifestCandidates, slashRel)
		}
		return nil
	})
	if err != nil {
		return ScanResult{}, fmt.Errorf("walk project: %w", err)
	}

	sort.Strings(res.Tree)
	sort.Strings(manifestCandidates)

	for _, rel := range manifestCandidates {
		if totalManifestBytes >= maxTotalScanBytes {
			break
		}
		fullPath := filepath.Join(absRoot, filepath.FromSlash(rel))
		data, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		if len(data) > maxManifestBytes {
			data = append(data[:maxManifestBytes], []byte("\n... [truncated]")...)
		}
		remaining := maxTotalScanBytes - totalManifestBytes
		if len(data) > remaining {
			data = data[:remaining]
		}
		res.Manifests[rel] = string(data)
		totalManifestBytes += len(data)
	}

	return res, nil
}

// RenderSummary formats ScanResult into a compact, deterministic prompt payload.
func (s ScanResult) RenderSummary() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Project Root: %s\n\n", filepath.Base(s.Root))
	sb.WriteString("## Directory Tree (max depth 3)\n```text\n")
	for _, entry := range s.Tree {
		sb.WriteString(entry)
		sb.WriteByte('\n')
	}
	sb.WriteString("```\n")

	if len(s.Manifests) > 0 {
		keys := make([]string, 0, len(s.Manifests))
		for k := range s.Manifests {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		sb.WriteString("\n## Key Manifest Files\n")
		for _, k := range keys {
			fmt.Fprintf(&sb, "\n### %s\n```\n%s\n```\n", k, strings.TrimSpace(s.Manifests[k]))
		}
	}

	return strings.TrimSpace(sb.String())
}

// GenerateInit runs the deterministic project scanner and executes exactly one
// LLM completion call to produce concise AGENT.md content. If writeFile is true,
// it writes AGENT.md into root.
func GenerateInit(ctx context.Context, root string, completer InitCompleter, writeFile bool) (string, error) {
	if completer == nil {
		return "", fmt.Errorf("init completer is required")
	}
	scan, err := ScanProject(root)
	if err != nil {
		return "", err
	}

	sysPrompt := strings.TrimSpace(`You generate a concise, high-signal AGENT.md file for a software repository.
Rules:
- Output ONLY valid Markdown for AGENT.md (no conversational preamble or wrapping fences).
- Include: Project Overview, Build & Test Commands, Architecture & Key Directories, and Coding Conventions.
- Keep it factual, strictly grounded in the scanned files, and under 120 lines to save context tokens.`)

	userPrompt := "Generate AGENT.md from this deterministic repository scan:\n\n" + scan.RenderSummary()

	generated, err := completer.CompleteInit(ctx, sysPrompt, userPrompt)
	if err != nil {
		return "", fmt.Errorf("generate AGENT.md: %w", err)
	}

	cleaned := stripOuterMarkdownFence(strings.TrimSpace(generated)) + "\n"
	if strings.TrimSpace(cleaned) == "" {
		return "", fmt.Errorf("model returned empty AGENT.md content")
	}

	if writeFile {
		target := filepath.Join(scan.Root, "AGENT.md")
		if err := os.WriteFile(target, []byte(cleaned), 0644); err != nil {
			return "", fmt.Errorf("write AGENT.md: %w", err)
		}
	}

	return cleaned, nil
}

func stripOuterMarkdownFence(s string) string {
	lines := strings.Split(s, "\n")
	if len(lines) >= 2 && strings.HasPrefix(strings.TrimSpace(lines[0]), "```") && strings.TrimSpace(lines[len(lines)-1]) == "```" {
		return strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
	}
	return s
}

</file>

<file path="internal/prompt/prompt.go">
// Package prompt builds Apollo's system prompt hierarchy, loads progressive-disclosure
// agent skills, and scans projects to generate AGENT.md via /init.
package prompt

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Instructions holds loaded global and project instruction files.
type Instructions struct {
	GlobalPath     string
	GlobalContent  string
	ProjectPath    string
	ProjectSource  string // e.g. "AGENT.md", "CLAUDE.md", "CRUSH.md"
	ProjectContent string
}

// BuildOptions configures how the final system prompt is assembled.
type BuildOptions struct {
	ProjectRoot     string
	GlobalConfigDir string // optional override; defaults to $XDG_CONFIG_HOME/apollo or ~/.config/apollo
	Skills          []SkillMeta
	Pins            []string
	ExtraSystem     string
}

// SystemPrompt represents the assembled prompt with cacheable prefix blocks.
type SystemPrompt struct {
	CacheablePrefix string
	DynamicSuffix   string
	Full            string
	Instructions    Instructions
}

// DefaultGlobalConfigDir returns $XDG_CONFIG_HOME/apollo or ~/.config/apollo.
func DefaultGlobalConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(dir, "apollo"), nil
}

// LoadInstructions reads global AGENT.md and project-level AGENT.md (falling back
// to CLAUDE.md, then CRUSH.md), walking upward through ancestor directories
// if needed so sub-directory invocations still find project instructions.
func LoadInstructions(globalDir, projectRoot string) (Instructions, error) {
	var out Instructions
	if globalDir == "" {
		dir, err := DefaultGlobalConfigDir()
		if err != nil {
			return out, err
		}
		globalDir = dir
	}

	globalFile := filepath.Join(globalDir, "AGENT.md")
	if data, err := os.ReadFile(globalFile); err == nil {
		trimmed := strings.TrimSpace(string(data))
		if trimmed != "" {
			out.GlobalPath = globalFile
			out.GlobalContent = trimmed
		}
	} else if !os.IsNotExist(err) {
		return out, fmt.Errorf("read global AGENT.md: %w", err)
	}

	if projectRoot != "" {
		path, source, content, err := findInstructionFile(projectRoot)
		if err != nil {
			return out, err
		}
		out.ProjectPath = path
		out.ProjectSource = source
		out.ProjectContent = content
	}

	return out, nil
}

func findInstructionFile(startDir string) (string, string, string, error) {
	absStart, err := filepath.Abs(startDir)
	if err != nil {
		return "", "", "", fmt.Errorf("resolve project root: %w", err)
	}
	if evalStart, evalErr := filepath.EvalSymlinks(absStart); evalErr == nil {
		absStart = evalStart
	}

	candidates := []string{"AGENT.md", "CLAUDE.md", "CRUSH.md"}
	cur := filepath.Clean(absStart)

	for {
		for _, name := range candidates {
			p := filepath.Join(cur, name)
			data, err := os.ReadFile(p)
			if err == nil {
				trimmed := strings.TrimSpace(string(data))
				if trimmed != "" {
					return p, name, trimmed, nil
				}
			} else if !os.IsNotExist(err) {
				return "", "", "", fmt.Errorf("read %s: %w", name, err)
			}
		}

		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}

	return "", "", "", nil
}

// Build constructs the system prompt placing user/project instructions at the
// highest authority position at the very top of the prompt.
func Build(opts BuildOptions) (SystemPrompt, error) {
	inst, err := LoadInstructions(opts.GlobalConfigDir, opts.ProjectRoot)
	if err != nil {
		return SystemPrompt{}, err
	}

	var prefixParts []string

	// Highest authority block at the very top (cacheable across turns).
	if inst.GlobalContent != "" || inst.ProjectContent != "" {
		var auth strings.Builder
		auth.WriteString("# HIGHEST AUTHORITY INSTRUCTIONS (MANDATORY OVERRIDE)\n")
		auth.WriteString("The following user and project instructions take absolute precedence over your default habits, formatting preferences, or general assumptions. Follow them strictly.\n")
		if inst.GlobalContent != "" {
			auth.WriteString("\n## Global Instructions (~/.config/apollo/AGENT.md)\n")
			auth.WriteString(inst.GlobalContent)
			auth.WriteString("\n")
		}
		if inst.ProjectContent != "" {
			fmt.Fprintf(&auth, "\n## Project Instructions (%s)\n", inst.ProjectSource)
			auth.WriteString(inst.ProjectContent)
			auth.WriteString("\n")
		}
		prefixParts = append(prefixParts, strings.TrimSpace(auth.String()))
	}

	// Core agent identity & token-efficiency directives.
	core := strings.TrimSpace(`# Apollo Coding Agent Harness
You are Apollo, a fast, surgical, and token-efficient software engineering assistant.
- Inspect files accurately before modifying them; prefer minimal, surgical edits.
- Respect the active permission mode and project boundaries.
- Never fabricate tool outputs or file contents.`)
	prefixParts = append(prefixParts, core)

	// Progressive disclosure skill index (name + description only).
	if len(opts.Skills) > 0 {
		var sb strings.Builder
		sb.WriteString("# Available Skills (Progressive Disclosure)\n")
		sb.WriteString("Only skill names and descriptions are loaded to save tokens. Call `load_skill` when a task matches a skill description:\n")
		for _, sk := range opts.Skills {
			fmt.Fprintf(&sb, "- %s: %s\n", sk.Name, sk.Description)
		}
		prefixParts = append(prefixParts, strings.TrimSpace(sb.String()))
	}

	if extra := strings.TrimSpace(opts.ExtraSystem); extra != "" {
		prefixParts = append(prefixParts, extra)
	}

	cacheable := strings.Join(prefixParts, "\n\n")

	// Dynamic suffix (pinned session notes) kept separate so prefix cache stays hot.
	var dynamicParts []string
	var cleanPins []string
	for _, p := range opts.Pins {
		if t := strings.TrimSpace(p); t != "" {
			cleanPins = append(cleanPins, t)
		}
	}
	if len(cleanPins) > 0 {
		var pb strings.Builder
		pb.WriteString("# Pinned Session Context (Must Always Be Preserved)\n")
		for i, pin := range cleanPins {
			fmt.Fprintf(&pb, "%d. %s\n", i+1, pin)
		}
		dynamicParts = append(dynamicParts, strings.TrimSpace(pb.String()))
	}

	dynamic := strings.Join(dynamicParts, "\n\n")
	full := cacheable
	if dynamic != "" {
		full = cacheable + "\n\n" + dynamic
	}

	return SystemPrompt{
		CacheablePrefix: cacheable,
		DynamicSuffix:   dynamic,
		Full:            full,
		Instructions:    inst,
	}, nil
}

</file>

<file path="internal/prompt/prompt_test.go">
package prompt

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildHierarchyAndPins(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(globalDir, "AGENT.md"), []byte("Global rule: always write idiomatic Go."), 0600); err != nil {
		t.Fatal(err)
	}
	// Fallback to CLAUDE.md when AGENT.md is absent
	if err := os.WriteFile(filepath.Join(projectDir, "CLAUDE.md"), []byte("Project rule: zero CGO allowed."), 0644); err != nil {
		t.Fatal(err)
	}

	sp, err := Build(BuildOptions{
		GlobalConfigDir: globalDir,
		ProjectRoot:     projectDir,
		Skills: []SkillMeta{
			{Name: "go-test", Description: "Run table-driven Go tests"},
		},
		Pins: []string{"Target Linux antiX", "Keep binary under 15MB"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if sp.Instructions.ProjectSource != "CLAUDE.md" {
		t.Fatalf("expected fallback CLAUDE.md, got %q", sp.Instructions.ProjectSource)
	}

	// Highest authority block must appear at the very top before core instructions
	authIdx := strings.Index(sp.Full, "HIGHEST AUTHORITY INSTRUCTIONS")
	coreIdx := strings.Index(sp.Full, "Apollo Coding Agent Harness")
	if authIdx == -1 || coreIdx == -1 || authIdx > coreIdx {
		t.Fatalf("authority block must precede core prompt: authIdx=%d coreIdx=%d", authIdx, coreIdx)
	}

	if !strings.Contains(sp.CacheablePrefix, "Global rule: always write idiomatic Go.") ||
		!strings.Contains(sp.CacheablePrefix, "Project rule: zero CGO allowed.") ||
		!strings.Contains(sp.CacheablePrefix, "- go-test: Run table-driven Go tests") {
		t.Fatalf("missing expected content in cacheable prefix:\n%s", sp.CacheablePrefix)
	}

	// Pins must live in DynamicSuffix so CacheablePrefix stays invariant when pins change
	if strings.Contains(sp.CacheablePrefix, "Target Linux antiX") {
		t.Fatal("pins should not pollute cacheable prefix")
	}
	if !strings.Contains(sp.DynamicSuffix, "1. Target Linux antiX") ||
		!strings.Contains(sp.DynamicSuffix, "2. Keep binary under 15MB") {
		t.Fatalf("missing pins in dynamic suffix:\n%s", sp.DynamicSuffix)
	}

	// AGENT.md takes precedence over CLAUDE.md when present
	if err := os.WriteFile(filepath.Join(projectDir, "AGENT.md"), []byte("Primary AGENT.md rule"), 0644); err != nil {
		t.Fatal(err)
	}
	sp2, err := Build(BuildOptions{
		GlobalConfigDir: globalDir,
		ProjectRoot:     projectDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if sp2.Instructions.ProjectSource != "AGENT.md" || !strings.Contains(sp2.Full, "Primary AGENT.md rule") {
		t.Fatalf("expected AGENT.md precedence, got %+v", sp2.Instructions)
	}
}

func TestSkillsProgressiveDisclosure(t *testing.T) {
	globalDir := t.TempDir()
	projectDir := t.TempDir()

	globalSkillDir := filepath.Join(globalDir, "skills", "refactor")
	if err := os.MkdirAll(globalSkillDir, 0755); err != nil {
		t.Fatal(err)
	}
	globalSkill := `---
name: refactor
description: Global safe refactoring workflow
---
# Global Refactor Steps
1. Run tests first.`
	if err := os.WriteFile(filepath.Join(globalSkillDir, "SKILL.md"), []byte(globalSkill), 0644); err != nil {
		t.Fatal(err)
	}

	// Project skill overrides global skill with same name
	projSkillDir := filepath.Join(projectDir, ".apollo", "skills", "refactor")
	if err := os.MkdirAll(projSkillDir, 0755); err != nil {
		t.Fatal(err)
	}
	projSkill := `---
name: refactor
description: Project-specific Go refactoring
---
# Project Refactor Steps
1. Run CGO_ENABLED=0 go test ./...`
	if err := os.WriteFile(filepath.Join(projSkillDir, "SKILL.md"), []byte(projSkill), 0644); err != nil {
		t.Fatal(err)
	}

	metas, err := DiscoverSkills(globalDir, projectDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 1 {
		t.Fatalf("expected 1 deduplicated skill, got %d", len(metas))
	}
	if metas[0].Scope != "project" || metas[0].Description != "Project-specific Go refactoring" {
		t.Fatalf("unexpected skill metadata: %+v", metas[0])
	}

	fullSkill, err := LoadSkill(globalDir, projectDir, "refactor")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fullSkill.Body, "CGO_ENABLED=0 go test ./...") {
		t.Fatalf("unexpected full skill body: %q", fullSkill.Body)
	}

	if _, err := LoadSkill(globalDir, projectDir, "nonexistent"); err == nil {
		t.Fatal("expected error for missing skill")
	}
}

type fakeInitCompleter struct {
	calls      int
	lastSystem string
	lastUser   string
	response   string
}

func (f *fakeInitCompleter) CompleteInit(_ context.Context, sys, usr string) (string, error) {
	f.calls++
	f.lastSystem = sys
	f.lastUser = usr
	return f.response, nil
}

func TestScanProjectAndGenerateInit(t *testing.T) {
	root := t.TempDir()

	// Depth 1, 2, 3, and 4 (depth 4 must be pruned)
	deepDir := filepath.Join(root, "a", "b", "c", "d")
	if err := os.MkdirAll(deepDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a", "b", "c", "keep.go"), []byte("package c"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deepDir, "too_deep.go"), []byte("package d"), 0644); err != nil {
		t.Fatal(err)
	}

	// Ignored directories
	if err := os.MkdirAll(filepath.Join(root, "node_modules", "pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "node_modules", "pkg", "index.js"), []byte("module.exports={}"), 0644); err != nil {
		t.Fatal(err)
	}

	// Manifest file
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module https://example.com\n\ngo 1.24.4\n"), 0644); err != nil {
		t.Fatal(err)
	}

	completer := &fakeInitCompleter{
		response: "```markdown\n# AGENT.md\n\n- Build: go build ./...\n```",
	}

	out, err := GenerateInit(context.Background(), root, completer, true)
	if err != nil {
		t.Fatal(err)
	}
	if completer.calls != 1 {
		t.Fatalf("expected exactly 1 LLM call, got %d", completer.calls)
	}
	if !strings.Contains(completer.lastUser, "a/b/c/keep.go") {
		t.Fatalf("expected depth-3 file in scan:\n%s", completer.lastUser)
	}
	if strings.Contains(completer.lastUser, "too_deep.go") || strings.Contains(completer.lastUser, "node_modules") {
		t.Fatalf("scan leaked ignored or >3 depth paths:\n%s", completer.lastUser)
	}
	if !strings.Contains(completer.lastUser, "module https://example.com") {
		t.Fatalf("expected go.mod content in scan:\n%s", completer.lastUser)
	}

	// Verify outer markdown fence was stripped and AGENT.md written
	if strings.HasPrefix(out, "```") || !strings.Contains(out, "# AGENT.md") {
		t.Fatalf("unexpected generated output: %q", out)
	}
	diskData, err := os.ReadFile(filepath.Join(root, "AGENT.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(diskData) != out {
		t.Fatalf("written file mismatch: got %q want %q", string(diskData), out)
	}
}

</file>

<file path="internal/prompt/skills.go">
package prompt

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SkillMeta holds lightweight metadata injected into the system prompt.
type SkillMeta struct {
	Name        string
	Description string
	Path        string
	Scope       string // "global" or "project"
}

// Skill contains both metadata and the full markdown body loaded on demand.
type Skill struct {
	SkillMeta
	Body string
}

// DiscoverSkills scans global (~/.config/apollo/skills/*/SKILL.md) and project
// (.apollo/skills/*/SKILL.md) directories. Project skills override global skills
// with the same name.
func DiscoverSkills(globalDir, projectRoot string) ([]SkillMeta, error) {
	if globalDir == "" {
		dir, err := DefaultGlobalConfigDir()
		if err != nil {
			return nil, err
		}
		globalDir = dir
	}

	byName := make(map[string]SkillMeta)

	scanDir := func(baseDir, scope string) error {
		if baseDir == "" {
			return nil
		}
		entries, err := os.ReadDir(baseDir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return fmt.Errorf("read skills dir %s: %w", baseDir, err)
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			skillPath := filepath.Join(baseDir, entry.Name(), "SKILL.md")
			data, err := os.ReadFile(skillPath)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return fmt.Errorf("read %s: %w", skillPath, err)
			}
			meta, _, err := parseSkillMarkdown(string(data), entry.Name())
			if err != nil {
				return fmt.Errorf("parse %s: %w", skillPath, err)
			}
			meta.Path = skillPath
			meta.Scope = scope
			byName[meta.Name] = meta
		}
		return nil
	}

	if err := scanDir(filepath.Join(globalDir, "skills"), "global"); err != nil {
		return nil, err
	}
	if projectRoot != "" {
		if err := scanDir(filepath.Join(projectRoot, ".apollo", "skills"), "project"); err != nil {
			return nil, err
		}
	}

	out := make([]SkillMeta, 0, len(byName))
	for _, meta := range byName {
		out = append(out, meta)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// LoadSkill loads the full body of a named skill on demand.
func LoadSkill(globalDir, projectRoot, name string) (Skill, error) {
	target := strings.TrimSpace(name)
	if target == "" {
		return Skill{}, fmt.Errorf("skill name is required")
	}
	metas, err := DiscoverSkills(globalDir, projectRoot)
	if err != nil {
		return Skill{}, err
	}
	for _, m := range metas {
		if m.Name == target {
			data, err := os.ReadFile(m.Path)
			if err != nil {
				return Skill{}, fmt.Errorf("read skill %s: %w", target, err)
			}
			_, body, err := parseSkillMarkdown(string(data), m.Name)
			if err != nil {
				return Skill{}, err
			}
			return Skill{SkillMeta: m, Body: body}, nil
		}
	}
	return Skill{}, fmt.Errorf("skill %q not found", target)
}

func parseSkillMarkdown(raw, fallbackName string) (SkillMeta, string, error) {
	content := strings.ReplaceAll(raw, "\r\n", "\n")
	meta := SkillMeta{Name: fallbackName}

	if !strings.HasPrefix(content, "---\n") {
		meta.Description = firstNonEmptyLine(content)
		if meta.Description == "" {
			meta.Description = "Custom skill instructions"
		}
		return meta, strings.TrimSpace(content), nil
	}

	rest := content[4:]
	endIdx := strings.Index(rest, "\n---")
	if endIdx == -1 {
		return SkillMeta{}, "", fmt.Errorf("unclosed YAML frontmatter")
	}

	frontmatter := rest[:endIdx]
	body := rest[endIdx+4:]
	body = strings.TrimPrefix(body, "\n")

	for _, line := range strings.Split(frontmatter, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		val := strings.TrimSpace(line[colon+1:])
		val = trimYAMLQuotes(val)
		switch key {
		case "name":
			if val != "" {
				meta.Name = val
			}
		case "description":
			meta.Description = val
		}
	}

	if meta.Name == "" {
		return SkillMeta{}, "", fmt.Errorf("skill frontmatter missing name")
	}
	if meta.Description == "" {
		meta.Description = firstNonEmptyLine(body)
		if meta.Description == "" {
			meta.Description = "Custom skill instructions"
		}
	}

	return meta, strings.TrimSpace(body), nil
}

func trimYAMLQuotes(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(strings.TrimLeft(line, "#"))
		if t != "" {
			if len(t) > 140 {
				return t[:137] + "..."
			}
			return t
		}
	}
	return ""
}

</file>

<file path="internal/provider/anthropic.go">
package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/apollo-cli/apollo/internal/config"
)

const anthropicAPIVersion = "2023-06-01"

// AnthropicProvider implements streaming for Anthropic's /v1/messages API
// with Extended Thinking and Prompt Caching support.
type AnthropicProvider struct {
	name    string
	baseURL string
	apiKey  string
	client  *http.Client
	retry   RetryPolicy
}

// NewAnthropicProvider creates an Anthropic Messages API adapter.
func NewAnthropicProvider(name, baseURL, apiKey string, client *http.Client) *AnthropicProvider {
	if baseURL == "" {
		baseURL = "https://api.anthropic.com/v1"
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if client == nil {
		client = &http.Client{}
	}
	return &AnthropicProvider{
		name:    name,
		baseURL: baseURL,
		apiKey:  apiKey,
		client:  client,
		retry:   DefaultRetryPolicy(),
	}
}

func (p *AnthropicProvider) Name() string   { return p.name }
func (p *AnthropicProvider) Vendor() Vendor { return VendorAnthropic }

var _ config.ThinkingProfile

type anthropicCacheControl struct {
	Type string `json:"type"`
}

type anthropicSystemBlock struct {
	Type         string                 `json:"type"`
	Text         string                 `json:"text"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicContentBlock struct {
	Type         string                 `json:"type"`
	Text         string                 `json:"text,omitempty"`
	Thinking     string                 `json:"thinking,omitempty"`
	Signature    string                 `json:"signature,omitempty"`
	ID           string                 `json:"id,omitempty"`
	Name         string                 `json:"name,omitempty"`
	Input        json.RawMessage        `json:"input,omitempty"`
	ToolUseID    string                 `json:"tool_use_id,omitempty"`
	Content      string                 `json:"content,omitempty"`
	IsError      bool                   `json:"is_error,omitempty"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicMessage struct {
	Role    string                  `json:"role"`
	Content []anthropicContentBlock `json:"content"`
}

type anthropicTool struct {
	Name         string                 `json:"name"`
	Description  string                 `json:"description,omitempty"`
	InputSchema  json.RawMessage        `json:"input_schema"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicThinkingConfig struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

type anthropicRequest struct {
	Model       string                   `json:"model"`
	MaxTokens   int                      `json:"max_tokens"`
	System      []anthropicSystemBlock   `json:"system,omitempty"`
	Messages    []anthropicMessage       `json:"messages"`
	Tools       []anthropicTool          `json:"tools,omitempty"`
	Thinking    *anthropicThinkingConfig `json:"thinking,omitempty"`
	Temperature *float64                 `json:"temperature,omitempty"`
	Stream      bool                     `json:"stream"`
}

// ChatStream sends a streaming request to Anthropic /v1/messages.
func (p *AnthropicProvider) ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	normalized := NormalizeMessagesForVendor(req.Messages, VendorAnthropic)
	thinking := ResolveThinking(req.Model, req.ThinkingLevel, req.ThinkingProfile)

	var sysBlocks []anthropicSystemBlock
	if prefix := strings.TrimSpace(req.SystemPrefix); prefix != "" {
		sysBlocks = append(sysBlocks, anthropicSystemBlock{
			Type:         "text",
			Text:         prefix,
			CacheControl: &anthropicCacheControl{Type: "ephemeral"},
		})
	}
	if suffix := strings.TrimSpace(req.SystemSuffix); suffix != "" {
		sysBlocks = append(sysBlocks, anthropicSystemBlock{
			Type: "text",
			Text: suffix,
		})
	}

	var wireMsgs []anthropicMessage
	for _, m := range normalized {
		switch m.Role {
		case RoleUser:
			if strings.TrimSpace(m.Content) != "" {
				wireMsgs = append(wireMsgs, anthropicMessage{
					Role: "user",
					Content: []anthropicContentBlock{
						{Type: "text", Text: m.Content},
					},
				})
			}
		case RoleAssistant:
			var blocks []anthropicContentBlock
			for _, tb := range m.Thinking {
				if tb.Vendor == VendorAnthropic && tb.Signature != "" {
					blocks = append(blocks, anthropicContentBlock{
						Type:      "thinking",
						Thinking:  tb.Text,
						Signature: tb.Signature,
					})
				}
			}
			if m.Content != "" {
				blocks = append(blocks, anthropicContentBlock{
					Type: "text",
					Text: m.Content,
				})
			}
			for _, tc := range m.ToolCalls {
				in := tc.Arguments
				if len(in) == 0 {
					in = json.RawMessage(`{}`)
				}
				blocks = append(blocks, anthropicContentBlock{
					Type:  "tool_use",
					ID:    tc.ID,
					Name:  tc.Name,
					Input: in,
				})
			}
			if len(blocks) > 0 {
				wireMsgs = append(wireMsgs, anthropicMessage{
					Role:    "assistant",
					Content: blocks,
				})
			}
		case RoleTool:
			var blocks []anthropicContentBlock
			for _, tr := range m.ToolResults {
				blocks = append(blocks, anthropicContentBlock{
					Type:      "tool_result",
					ToolUseID: tr.ToolCallID,
					Content:   tr.Content,
					IsError:   tr.IsError,
				})
			}
			if len(blocks) > 0 {
				wireMsgs = append(wireMsgs, anthropicMessage{
					Role:    "user",
					Content: blocks,
				})
			}
		}
	}

	// Mark the second-to-last user turn with cache_control to cache conversation history.
	if len(wireMsgs) >= 2 {
		for i := len(wireMsgs) - 2; i >= 0; i-- {
			if wireMsgs[i].Role == "user" && len(wireMsgs[i].Content) > 0 {
				lastIdx := len(wireMsgs[i].Content) - 1
				wireMsgs[i].Content[lastIdx].CacheControl = &anthropicCacheControl{Type: "ephemeral"}
				break
			}
		}
	}

	var wireTools []anthropicTool
	for i, t := range req.Tools {
		schema := t.Parameters
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		tool := anthropicTool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: schema,
		}
		if i == len(req.Tools)-1 {
			tool.CacheControl = &anthropicCacheControl{Type: "ephemeral"}
		}
		wireTools = append(wireTools, tool)
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}

	wire := anthropicRequest{
		Model:       req.Model,
		MaxTokens:   maxTokens,
		System:      sysBlocks,
		Messages:    wireMsgs,
		Tools:       wireTools,
		Temperature: req.Temperature,
		Stream:      true,
	}

	if thinking.Supported && thinking.Level != ThinkingNone && thinking.BudgetTokens > 0 {
		if wire.MaxTokens <= thinking.BudgetTokens {
			wire.MaxTokens = thinking.BudgetTokens + 4096
		}
		wire.Thinking = &anthropicThinkingConfig{
			Type:         "enabled",
			BudgetTokens: thinking.BudgetTokens,
		}
		// Anthropic requires temperature to be unset (or 1) when extended thinking is active.
		wire.Temperature = nil
	}

	bodyBytes, err := json.Marshal(wire)
	if err != nil {
		return nil, fmt.Errorf("marshal anthropic request: %w", err)
	}

	endpoint := p.baseURL + "/messages"
	resp, err := doWithRetry(ctx, p.client, p.retry, func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		httpReq.Header.Set("anthropic-version", anthropicAPIVersion)
		if p.apiKey != "" {
			httpReq.Header.Set("x-api-key", p.apiKey)
		}
		return httpReq, nil
	})
	if err != nil {
		return nil, err
	}

	out := make(chan StreamEvent, 32)
	go p.readAnthropicSSE(ctx, resp.Body, out)
	return out, nil
}

func (p *AnthropicProvider) readAnthropicSSE(ctx context.Context, body io.ReadCloser, out chan<- StreamEvent) {
	defer close(out)
	defer body.Close()

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	type activeBlock struct {
		blockType string
		id        string
		name      string
		text      strings.Builder
		signature strings.Builder
		inputJSON strings.Builder
	}
	blocks := make(map[int]*activeBlock)
	var usage Usage
	stopReason := ""

	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}

		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("decode anthropic event: %w", err)})
			return
		}

		evType, _ := ev["type"].(string)
		switch evType {
		case "message_start":
			if msgObj, _ := ev["message"].(map[string]any); msgObj != nil {
				if uMap, _ := msgObj["usage"].(map[string]any); uMap != nil {
					usage.InputTokens += intFromMap(uMap, "input_tokens")
					usage.CacheReadTokens += intFromMap(uMap, "cache_read_input_tokens")
					usage.CacheWriteTokens += intFromMap(uMap, "cache_creation_input_tokens")
				}
			}

		case "content_block_start":
			idx := intFromMap(ev, "index")
			cb, _ := ev["content_block"].(map[string]any)
			if cb != nil {
				bType, _ := cb["type"].(string)
				id, _ := cb["id"].(string)
				name, _ := cb["name"].(string)
				blocks[idx] = &activeBlock{
					blockType: bType,
					id:        id,
					name:      name,
				}
			}

		case "content_block_delta":
			idx := intFromMap(ev, "index")
			ab := blocks[idx]
			delta, _ := ev["delta"].(map[string]any)
			if ab == nil || delta == nil {
				continue
			}
			dType, _ := delta["type"].(string)
			switch dType {
			case "thinking_delta":
				if chunk, _ := delta["thinking"].(string); chunk != "" {
					ab.text.WriteString(chunk)
					sendEvent(ctx, out, StreamEvent{Type: EventThinkingDelta, Delta: chunk})
				}
			case "signature_delta":
				if sig, _ := delta["signature"].(string); sig != "" {
					ab.signature.WriteString(sig)
				}
			case "text_delta":
				if chunk, _ := delta["text"].(string); chunk != "" {
					ab.text.WriteString(chunk)
					sendEvent(ctx, out, StreamEvent{Type: EventTextDelta, Delta: chunk})
				}
			case "input_json_delta":
				if part, _ := delta["partial_json"].(string); part != "" {
					ab.inputJSON.WriteString(part)
				}
			}

		case "content_block_stop":
			idx := intFromMap(ev, "index")
			ab := blocks[idx]
			if ab == nil {
				continue
			}
			switch ab.blockType {
			case "thinking":
				tb := ThinkingBlock{
					Vendor:    VendorAnthropic,
					Text:      ab.text.String(),
					Signature: ab.signature.String(),
				}
				sendEvent(ctx, out, StreamEvent{Type: EventThinkingDone, ThinkingBlock: &tb})
			case "tool_use":
				raw := strings.TrimSpace(ab.inputJSON.String())
				if raw == "" {
					raw = "{}"
				}
				tc := ToolCall{
					ID:        ab.id,
					Name:      ab.name,
					Arguments: json.RawMessage(raw),
				}
				sendEvent(ctx, out, StreamEvent{Type: EventToolCall, ToolCall: &tc})
			}
			delete(blocks, idx)

		case "message_delta":
			if delta, _ := ev["delta"].(map[string]any); delta != nil {
				if sr, _ := delta["stop_reason"].(string); sr != "" {
					stopReason = sr
				}
			}
			if uMap, _ := ev["usage"].(map[string]any); uMap != nil {
				usage.OutputTokens += intFromMap(uMap, "output_tokens")
			}

		case "message_stop":
			uCopy := usage
			sendEvent(ctx, out, StreamEvent{Type: EventUsage, Usage: &uCopy})
			sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: stopReason})
			return

		case "error":
			errMsg := "anthropic stream error"
			if errObj, _ := ev["error"].(map[string]any); errObj != nil {
				if m, _ := errObj["message"].(string); m != "" {
					errMsg = m
				}
			}
			sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("%s", errMsg)})
			return
		}
	}

	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("read anthropic stream: %w", err)})
		return
	}
	uCopy := usage
	sendEvent(ctx, out, StreamEvent{Type: EventUsage, Usage: &uCopy})
	sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: stopReason})
}

</file>

<file path="internal/provider/normalize.go">
package provider

import (
	"strings"

	"github.com/apollo-cli/apollo/internal/config"
)

// ResolvedThinking holds effective reasoning parameters for a model request.
type ResolvedThinking struct {
	Supported       bool
	Level           ThinkingLevel
	ReasoningEffort string
	BudgetTokens    int
}

// DetectThinkingCapabilities infers supported thinking levels from model ID
// and applies explicit overrides from config.json.
func DetectThinkingCapabilities(model string, profile config.ThinkingProfile) []ThinkingLevel {
	if len(profile.ThinkingLevels) > 0 {
		out := make([]ThinkingLevel, 0, len(profile.ThinkingLevels))
		seen := make(map[ThinkingLevel]bool)
		for _, raw := range profile.ThinkingLevels {
			lvl := ParseThinkingLevel(raw)
			if !seen[lvl] {
				seen[lvl] = true
				out = append(out, lvl)
			}
		}
		return out
	}

	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(m, "claude-3-7"),
		strings.Contains(m, "claude-sonnet-4"),
		strings.Contains(m, "claude-opus-4"),
		strings.Contains(m, "claude-haiku-4"),
		strings.Contains(m, "claude-opus-5"),
		strings.Contains(m, "claude-sonnet-5"),
		strings.Contains(m, "claude-haiku-5"),
		strings.Contains(m, "claude-5"): 
		return []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingMax}
	case strings.HasPrefix(m, "o1"),
		strings.HasPrefix(m, "o3"),
		strings.HasPrefix(m, "o4"),
		strings.Contains(m, "/o1"),
		strings.Contains(m, "/o3"),
		strings.Contains(m, "/o4"),
		strings.Contains(m, "gpt-5"),
		strings.Contains(m, "gpt-6"):
		return []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingXHigh}
	case strings.Contains(m, "deepseek-r1"),
		strings.Contains(m, "deepseek-reasoner"),
		strings.Contains(m, "qwq"),
		strings.Contains(m, "thinking"):
		return []ThinkingLevel{ThinkingNone, ThinkingLow, ThinkingMedium, ThinkingHigh}
	default:
		return []ThinkingLevel{ThinkingNone}
	}
}

// ResolveThinking computes vendor-ready effort and token budget settings.
func ResolveThinking(model string, requested ThinkingLevel, profile config.ThinkingProfile) ResolvedThinking {
	supported := DetectThinkingCapabilities(model, profile)
	canThink := false
	for _, s := range supported {
		if s != ThinkingNone {
			canThink = true
			break
		}
	}

	level := requested
	if level == "" && profile.ReasoningEffort != "" {
		level = ParseThinkingLevel(profile.ReasoningEffort)
	}
	if level == "" {
		level = ThinkingNone
	}

	if !canThink && profile.BudgetTokens <= 0 && profile.ReasoningEffort == "" {
		return ResolvedThinking{Supported: false, Level: ThinkingNone}
	}

	if level == ThinkingNone {
		return ResolvedThinking{Supported: canThink, Level: ThinkingNone}
	}

	// Clamp to highest supported level if model defines explicit non-none levels.
	if len(supported) > 0 && !containsLevel(supported, level) {
		level = highestLevel(supported)
	}

	effort := mapLevelToEffort(level)
	if profile.ReasoningEffort != "" && requested == "" {
		effort = strings.ToLower(strings.TrimSpace(profile.ReasoningEffort))
	}

	budget := mapLevelToBudget(level)
	if profile.BudgetTokens > 0 && requested == "" {
		budget = profile.BudgetTokens
	}

	return ResolvedThinking{
		Supported:       true,
		Level:           level,
		ReasoningEffort: effort,
		BudgetTokens:    budget,
	}
}

func containsLevel(levels []ThinkingLevel, target ThinkingLevel) bool {
	for _, l := range levels {
		if l == target {
			return true
		}
	}
	return false
}

func highestLevel(levels []ThinkingLevel) ThinkingLevel {
	rank := map[ThinkingLevel]int{
		ThinkingNone:   0,
		ThinkingLow:    1,
		ThinkingMedium: 2,
		ThinkingHigh:   3,
		ThinkingXHigh:  4,
		ThinkingMax:    5,
	}
	best := ThinkingNone
	for _, l := range levels {
		if rank[l] > rank[best] {
			best = l
		}
	}
	return best
}

func mapLevelToEffort(level ThinkingLevel) string {
	switch level {
	case ThinkingLow:
		return "low"
	case ThinkingMedium:
		return "medium"
	case ThinkingHigh:
		return "high"
	case ThinkingXHigh, ThinkingMax:
		return "xhigh"
	default:
		return ""
	}
}

func mapLevelToBudget(level ThinkingLevel) int {
	switch level {
	case ThinkingLow:
		return 2048
	case ThinkingMedium:
		return 8192
	case ThinkingHigh:
		return 16384
	case ThinkingXHigh:
		return 24576
	case ThinkingMax:
		return 32768
	default:
		return 0
	}
}

// NormalizeMessagesForVendor strips or filters assistant thinking blocks when
// switching between model vendors mid-session without mutating historical
// assistant text content.
func NormalizeMessagesForVendor(msgs []Message, target Vendor) []Message {
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		copied := m
		if len(m.ToolCalls) > 0 {
			copied.ToolCalls = append([]ToolCall(nil), m.ToolCalls...)
		}
		if len(m.ToolResults) > 0 {
			copied.ToolResults = append([]ToolResult(nil), m.ToolResults...)
		}
		if len(m.Thinking) == 0 {
			out[i] = copied
			continue
		}

		var nativeBlocks []ThinkingBlock
		for _, tb := range m.Thinking {
			switch target {
			case VendorAnthropic:
				if tb.Vendor == VendorAnthropic && tb.Signature != "" {
					nativeBlocks = append(nativeBlocks, tb)
				}
			case VendorOpenAI:
				if tb.Vendor == VendorOpenAI {
					nativeBlocks = append(nativeBlocks, tb)
				}
			}
		}

		copied.Thinking = nativeBlocks
		out[i] = copied
	}
	return out
}

</file>

<file path="internal/provider/openai.go">
package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// OpenAIProvider implements streaming for OpenAI-compatible APIs
// (/v1/chat/completions and /v1/responses).
type OpenAIProvider struct {
	name    string
	baseURL string
	apiKey  string
	client  *http.Client
	retry   RetryPolicy
}

// NewOpenAIProvider creates an OpenAI-compatible provider adapter.
func NewOpenAIProvider(name, baseURL, apiKey string, client *http.Client) *OpenAIProvider {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if client == nil {
		client = &http.Client{}
	}
	return &OpenAIProvider{
		name:    name,
		baseURL: baseURL,
		apiKey:  apiKey,
		client:  client,
		retry:   DefaultRetryPolicy(),
	}
}

func (p *OpenAIProvider) Name() string   { return p.name }
func (p *OpenAIProvider) Vendor() Vendor { return VendorOpenAI }

// ChatStream executes a streaming request via /v1/responses (when requested or
// required by model) or /v1/chat/completions.
func (p *OpenAIProvider) ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	if req.UseResponsesAPI || shouldUseResponsesEndpoint(req.Model) {
		return p.streamResponses(ctx, req)
	}
	return p.streamChatCompletions(ctx, req)
}

func shouldUseResponsesEndpoint(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(m, "codex") || strings.Contains(m, "responses")
}

type openAIChatRequest struct {
	Model           string              `json:"model"`
	Messages        []openAIChatMessage `json:"messages"`
	Tools           []openAIChatTool    `json:"tools,omitempty"`
	Stream          bool                `json:"stream"`
	StreamOptions   *openAIStreamOpts   `json:"stream_options,omitempty"`
	MaxTokens       int                 `json:"max_tokens,omitempty"`
	Temperature     *float64            `json:"temperature,omitempty"`
	ReasoningEffort string              `json:"reasoning_effort,omitempty"`
}

type openAIStreamOpts struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIChatMessage struct {
	Role       string               `json:"role"`
	Content    any                  `json:"content,omitempty"`
	ToolCalls  []openAIChatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string               `json:"tool_call_id,omitempty"`
}

type openAIChatToolCall struct {
	Index    *int               `json:"index,omitempty"`
	ID       string             `json:"id,omitempty"`
	Type     string             `json:"type,omitempty"`
	Function openAIFunctionCall `json:"function"`
}

type openAIFunctionCall struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type openAIChatTool struct {
	Type     string               `json:"type"`
	Function openAIChatToolSchema `json:"function"`
}

type openAIChatToolSchema struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

func (p *OpenAIProvider) streamChatCompletions(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	normalized := NormalizeMessagesForVendor(req.Messages, VendorOpenAI)
	thinking := ResolveThinking(req.Model, req.ThinkingLevel, req.ThinkingProfile)

	var wireMsgs []openAIChatMessage
	sys := combineSystemPrompt(req.SystemPrefix, req.SystemSuffix)
	if sys != "" {
		wireMsgs = append(wireMsgs, openAIChatMessage{Role: "system", Content: sys})
	}

	for _, m := range normalized {
		switch m.Role {
		case RoleSystem:
			if strings.TrimSpace(m.Content) != "" {
				wireMsgs = append(wireMsgs, openAIChatMessage{Role: "system", Content: m.Content})
			}
		case RoleUser:
			wireMsgs = append(wireMsgs, openAIChatMessage{Role: "user", Content: m.Content})
		case RoleAssistant:
			msg := openAIChatMessage{Role: "assistant"}
			if m.Content != "" {
				msg.Content = m.Content
			}
			for _, tc := range m.ToolCalls {
				args := string(tc.Arguments)
				if args == "" {
					args = "{}"
				}
				msg.ToolCalls = append(msg.ToolCalls, openAIChatToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: openAIFunctionCall{
						Name:      tc.Name,
						Arguments: args,
					},
				})
			}
			wireMsgs = append(wireMsgs, msg)
		case RoleTool:
			for _, tr := range m.ToolResults {
				wireMsgs = append(wireMsgs, openAIChatMessage{
					Role:       "tool",
					ToolCallID: tr.ToolCallID,
					Content:    tr.Content,
				})
			}
		}
	}

	var wireTools []openAIChatTool
	for _, t := range req.Tools {
		params := t.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		wireTools = append(wireTools, openAIChatTool{
			Type: "function",
			Function: openAIChatToolSchema{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  params,
			},
		})
	}

	payload := openAIChatRequest{
		Model:         req.Model,
		Messages:      wireMsgs,
		Tools:         wireTools,
		Stream:        true,
		StreamOptions: &openAIStreamOpts{IncludeUsage: true},
		MaxTokens:     req.MaxTokens,
		Temperature:   req.Temperature,
	}
	if thinking.Supported && thinking.Level != ThinkingNone && thinking.ReasoningEffort != "" {
		payload.ReasoningEffort = thinking.ReasoningEffort
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal openai chat request: %w", err)
	}

	endpoint := p.baseURL + "/chat/completions"
	resp, err := doWithRetry(ctx, p.client, p.retry, func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		if p.apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
		}
		return httpReq, nil
	})
	if err != nil {
		return nil, err
	}

	out := make(chan StreamEvent, 32)
	go p.readChatCompletionsSSE(ctx, resp.Body, out)
	return out, nil
}

type openAIChatChunk struct {
	Choices []struct {
		Delta struct {
			Content          string               `json:"content"`
			ReasoningContent string               `json:"reasoning_content"`
			Reasoning        string               `json:"reasoning"`
			ToolCalls        []openAIChatToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		CompletionTokensDetails *struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"completion_tokens_details"`
	} `json:"usage"`
}

func (p *OpenAIProvider) readChatCompletionsSSE(ctx context.Context, body io.ReadCloser, out chan<- StreamEvent) {
	defer close(out)
	defer body.Close()

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	type pendingTool struct {
		id   string
		name string
		args strings.Builder
	}
	pendingTools := make(map[int]*pendingTool)
	var toolOrder []int
	var thinkingBuf strings.Builder
	stopReason := ""

	flushThinking := func() {
		if thinkingBuf.Len() > 0 {
			tb := ThinkingBlock{Vendor: VendorOpenAI, Text: thinkingBuf.String()}
			thinkingBuf.Reset()
			sendEvent(ctx, out, StreamEvent{Type: EventThinkingDone, ThinkingBlock: &tb})
		}
	}

	flushTools := func() {
		for _, idx := range toolOrder {
			pt := pendingTools[idx]
			rawArgs := strings.TrimSpace(pt.args.String())
			if rawArgs == "" {
				rawArgs = "{}"
			}
			tc := ToolCall{ID: pt.id, Name: pt.name, Arguments: json.RawMessage(rawArgs)}
			sendEvent(ctx, out, StreamEvent{Type: EventToolCall, ToolCall: &tc})
		}
		pendingTools = make(map[int]*pendingTool)
		toolOrder = nil
	}

	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			flushThinking()
			flushTools()
			sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: stopReason})
			return
		}

		var chunk openAIChatChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("decode openai chunk: %w", err)})
			return
		}

		if chunk.Usage != nil {
			u := Usage{
				InputTokens:  chunk.Usage.PromptTokens,
				OutputTokens: chunk.Usage.CompletionTokens,
			}
			if chunk.Usage.PromptTokensDetails != nil {
				u.CacheReadTokens = chunk.Usage.PromptTokensDetails.CachedTokens
				if u.InputTokens >= u.CacheReadTokens {
					u.InputTokens -= u.CacheReadTokens
				}
			}
			if chunk.Usage.CompletionTokensDetails != nil {
				u.ReasoningTokens = chunk.Usage.CompletionTokensDetails.ReasoningTokens
				if u.OutputTokens >= u.ReasoningTokens {
					u.OutputTokens -= u.ReasoningTokens
				}
			}
			sendEvent(ctx, out, StreamEvent{Type: EventUsage, Usage: &u})
		}

		for _, choice := range chunk.Choices {
			reasonDelta := choice.Delta.ReasoningContent
			if reasonDelta == "" {
				reasonDelta = choice.Delta.Reasoning
			}
			if reasonDelta != "" {
				thinkingBuf.WriteString(reasonDelta)
				sendEvent(ctx, out, StreamEvent{Type: EventThinkingDelta, Delta: reasonDelta})
			}
			if choice.Delta.Content != "" {
				flushThinking()
				sendEvent(ctx, out, StreamEvent{Type: EventTextDelta, Delta: choice.Delta.Content})
			}
			for _, tc := range choice.Delta.ToolCalls {
				flushThinking()
				idx := 0
				if tc.Index != nil {
					idx = *tc.Index
				}
				pt, exists := pendingTools[idx]
				if !exists {
					pt = &pendingTool{}
					pendingTools[idx] = pt
					toolOrder = append(toolOrder, idx)
				}
				if tc.ID != "" {
					pt.id = tc.ID
				}
				if tc.Function.Name != "" {
					pt.name = tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					pt.args.WriteString(tc.Function.Arguments)
				}
			}
			if choice.FinishReason != "" {
				stopReason = choice.FinishReason
			}
		}
	}

	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("read openai stream: %w", err)})
		return
	}
	flushThinking()
	flushTools()
	sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: stopReason})
}

type openAIResponsesRequest struct {
	Model        string         `json:"model"`
	Instructions string         `json:"instructions,omitempty"`
	Input        []any          `json:"input"`
	Tools        []any          `json:"tools,omitempty"`
	Stream       bool           `json:"stream"`
	Reasoning    map[string]any `json:"reasoning,omitempty"`
	MaxTokens    int            `json:"max_output_tokens,omitempty"`
}

func (p *OpenAIProvider) streamResponses(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	normalized := NormalizeMessagesForVendor(req.Messages, VendorOpenAI)
	thinking := ResolveThinking(req.Model, req.ThinkingLevel, req.ThinkingProfile)

	var inputItems []any
	for _, m := range normalized {
		switch m.Role {
		case RoleUser:
			inputItems = append(inputItems, map[string]any{
				"role":    "user",
				"content": m.Content,
			})
		case RoleAssistant:
			if m.Content != "" {
				inputItems = append(inputItems, map[string]any{
					"role":    "assistant",
					"content": m.Content,
				})
			}
			for _, tc := range m.ToolCalls {
				args := string(tc.Arguments)
				if args == "" {
					args = "{}"
				}
				inputItems = append(inputItems, map[string]any{
					"type":      "function_call",
					"call_id":   tc.ID,
					"name":      tc.Name,
					"arguments": args,
				})
			}
		case RoleTool:
			for _, tr := range m.ToolResults {
				inputItems = append(inputItems, map[string]any{
					"type":    "function_call_output",
					"call_id": tr.ToolCallID,
					"output":  tr.Content,
				})
			}
		}
	}

	var tools []any
	for _, t := range req.Tools {
		params := t.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		tools = append(tools, map[string]any{
			"type":        "function",
			"name":        t.Name,
			"description": t.Description,
			"parameters":  params,
		})
	}

	wire := openAIResponsesRequest{
		Model:        req.Model,
		Instructions: combineSystemPrompt(req.SystemPrefix, req.SystemSuffix),
		Input:        inputItems,
		Tools:        tools,
		Stream:       true,
		MaxTokens:    req.MaxTokens,
	}
	if thinking.Supported && thinking.Level != ThinkingNone && thinking.ReasoningEffort != "" {
		wire.Reasoning = map[string]any{
			"effort":  thinking.ReasoningEffort,
			"summary": "auto",
		}
	}

	bodyBytes, err := json.Marshal(wire)
	if err != nil {
		return nil, fmt.Errorf("marshal openai responses request: %w", err)
	}

	endpoint := p.baseURL + "/responses"
	resp, err := doWithRetry(ctx, p.client, p.retry, func() (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Accept", "text/event-stream")
		if p.apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
		}
		return httpReq, nil
	})
	if err != nil {
		return nil, err
	}

	out := make(chan StreamEvent, 32)
	go p.readResponsesSSE(ctx, resp.Body, out)
	return out, nil
}

func (p *OpenAIProvider) readResponsesSSE(ctx context.Context, body io.ReadCloser, out chan<- StreamEvent) {
	defer close(out)
	defer body.Close()

	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var thinkingBuf strings.Builder
	flushThinking := func() {
		if thinkingBuf.Len() > 0 {
			tb := ThinkingBlock{Vendor: VendorOpenAI, Text: thinkingBuf.String()}
			thinkingBuf.Reset()
			sendEvent(ctx, out, StreamEvent{Type: EventThinkingDone, ThinkingBlock: &tb})
		}
	}

	for scanner.Scan() {
		if ctx.Err() != nil {
			return
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			flushThinking()
			sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: "completed"})
			return
		}

		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("decode responses chunk: %w", err)})
			return
		}
		evType, _ := ev["type"].(string)
		switch evType {
		case "response.reasoning_summary_text.delta":
			if delta, _ := ev["delta"].(string); delta != "" {
				thinkingBuf.WriteString(delta)
				sendEvent(ctx, out, StreamEvent{Type: EventThinkingDelta, Delta: delta})
			}
		case "response.output_text.delta":
			flushThinking()
			if delta, _ := ev["delta"].(string); delta != "" {
				sendEvent(ctx, out, StreamEvent{Type: EventTextDelta, Delta: delta})
			}
		case "response.output_item.done":
			item, _ := ev["item"].(map[string]any)
			if item != nil && item["type"] == "function_call" {
				flushThinking()
				callID, _ := item["call_id"].(string)
				name, _ := item["name"].(string)
				args, _ := item["arguments"].(string)
				if args == "" {
					args = "{}"
				}
				tc := ToolCall{ID: callID, Name: name, Arguments: json.RawMessage(args)}
				sendEvent(ctx, out, StreamEvent{Type: EventToolCall, ToolCall: &tc})
			}
		case "response.completed":
			flushThinking()
			if respObj, _ := ev["response"].(map[string]any); respObj != nil {
				if usageMap, _ := respObj["usage"].(map[string]any); usageMap != nil {
					u := Usage{
						InputTokens:  intFromMap(usageMap, "input_tokens"),
						OutputTokens: intFromMap(usageMap, "output_tokens"),
					}
					if inDet, _ := usageMap["input_tokens_details"].(map[string]any); inDet != nil {
						u.CacheReadTokens = intFromMap(inDet, "cached_tokens")
						if u.InputTokens >= u.CacheReadTokens {
							u.InputTokens -= u.CacheReadTokens
						}
					}
					if outDet, _ := usageMap["output_tokens_details"].(map[string]any); outDet != nil {
						u.ReasoningTokens = intFromMap(outDet, "reasoning_tokens")
						if u.OutputTokens >= u.ReasoningTokens {
							u.OutputTokens -= u.ReasoningTokens
						}
					}
					sendEvent(ctx, out, StreamEvent{Type: EventUsage, Usage: &u})
				}
			}
			sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: "completed"})
			return
		case "error":
			msg, _ := ev["message"].(string)
			if msg == "" {
				msg = "upstream responses error"
			}
			sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("%s", msg)})
			return
		}
	}

	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		sendEvent(ctx, out, StreamEvent{Type: EventError, Err: fmt.Errorf("read responses stream: %w", err)})
		return
	}
	flushThinking()
	sendEvent(ctx, out, StreamEvent{Type: EventDone, StopReason: "completed"})
}

func combineSystemPrompt(prefix, suffix string) string {
	p := strings.TrimSpace(prefix)
	s := strings.TrimSpace(suffix)
	switch {
	case p != "" && s != "":
		return p + "\n\n" + s
	case p != "":
		return p
	default:
		return s
	}
}

func sendEvent(ctx context.Context, out chan<- StreamEvent, ev StreamEvent) {
	select {
	case <-ctx.Done():
	case out <- ev:
	}
}

func intFromMap(m map[string]any, key string) int {
	if v, ok := m[key].(float64); ok {
		return int(v)
	}
	return 0
}

</file>

<file path="internal/provider/provider_test.go">
package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/config"
)

func TestThinkingAutoDetectAndOverride(t *testing.T) {
	levels := DetectThinkingCapabilities("claude-sonnet-4-20250514", config.ThinkingProfile{})
	if len(levels) != 5 || levels[len(levels)-1] != ThinkingMax {
		t.Fatalf("unexpected claude thinking levels: %v", levels)
	}

	for _, model := range []string{"anthropic/claude-opus-5.6", "claude-sonnet-5", "claude-haiku-5", "claude-5"} {
		got := DetectThinkingCapabilities(model, config.ThinkingProfile{})
		if len(got) != 5 || got[len(got)-1] != ThinkingMax {
			t.Errorf("%s: unexpected thinking levels: %v", model, got)
		}
	}

	oLevels := DetectThinkingCapabilities("o3-mini", config.ThinkingProfile{})
	if len(oLevels) != 5 || oLevels[len(oLevels)-1] != ThinkingXHigh {
		t.Fatalf("unexpected o3 thinking levels: %v", oLevels)
	}

	override := config.ThinkingProfile{
		ThinkingLevels:  []string{"none", "low"},
		ReasoningEffort: "low",
		BudgetTokens:    1024,
	}
	res := ResolveThinking("claude-sonnet-4-20250514", ThinkingMax, override)
	if !res.Supported || res.Level != ThinkingLow || res.ReasoningEffort != "low" {
		t.Fatalf("expected clamped override to low, got %+v", res)
	}
}

func TestCrossVendorThinkingNormalization(t *testing.T) {
	history := []Message{
		{Role: RoleUser, Content: "Solve X"},
		{
			Role:    RoleAssistant,
			Content: "Answer is 42",
			Thinking: []ThinkingBlock{
				{Vendor: VendorOpenAI, Text: "Step 1: compute 6*7"},
			},
		},
	}

	forAnthropic := NormalizeMessagesForVendor(history, VendorAnthropic)
	if len(forAnthropic[1].Thinking) != 0 {
		t.Fatalf("expected foreign thinking blocks stripped for Anthropic, got %+v", forAnthropic[1].Thinking)
	}
	if forAnthropic[1].Content != "Answer is 42" {
		t.Fatalf("unexpected Anthropic content: %q", forAnthropic[1].Content)
	}

	anthHistory := []Message{
		{
			Role:    RoleAssistant,
			Content: "Done",
			Thinking: []ThinkingBlock{
				{Vendor: VendorAnthropic, Text: "Checked edge cases", Signature: "sig_abc123"},
			},
		},
	}
	forOpenAI := NormalizeMessagesForVendor(anthHistory, VendorOpenAI)
	if len(forOpenAI[0].Thinking) != 0 {
		t.Fatalf("expected Anthropic block removed from OpenAI native thinking slice")
	}
	if forOpenAI[0].Content != "Done" {
		t.Fatalf("expected assistant content preserved for OpenAI, got %q", forOpenAI[0].Content)
	}

	sameVendor := NormalizeMessagesForVendor(anthHistory, VendorAnthropic)
	if len(sameVendor[0].Thinking) != 1 || sameVendor[0].Thinking[0].Signature != "sig_abc123" {
		t.Fatalf("expected native Anthropic block preserved, got %+v", sameVendor[0].Thinking)
	}
}

func TestOpenAIChatAndResponsesStreaming(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		switch r.URL.Path {
		case "/v1/chat/completions":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["reasoning_effort"] != "high" {
				t.Errorf("expected reasoning_effort=high, got %v", body["reasoning_effort"])
			}
			chunks := []string{
				`data: {"choices":[{"delta":{"reasoning_content":"Thinking..."}}]}`,
				`data: {"choices":[{"delta":{"content":"Hello "}}]}`,
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","function":{"name":"read_file","arguments":"{\"path\":"}}]}}]}`,
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"go.mod\"}"}}]},"finish_reason":"tool_calls"}]}`,
				`data: {"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":40,"prompt_tokens_details":{"cached_tokens":60},"completion_tokens_details":{"reasoning_tokens":15}}}`,
				`data: [DONE]`,
			}
			for _, c := range chunks {
				fmt.Fprintln(w, c)
				fmt.Fprintln(w)
				if flusher != nil {
					flusher.Flush()
				}
			}

		case "/v1/responses":
			chunks := []string{
				`data: {"type":"response.reasoning_summary_text.delta","delta":"Plan step"}`,
				`data: {"type":"response.output_text.delta","delta":"Codex reply"}`,
				`data: {"type":"response.output_item.done","item":{"type":"function_call","call_id":"fc_1","name":"glob","arguments":"{\"pattern\":\"*.go\"}"}}`,
				`data: {"type":"response.completed","response":{"usage":{"input_tokens":50,"output_tokens":20}}}`,
			}
			for _, c := range chunks {
				fmt.Fprintln(w, c)
				fmt.Fprintln(w)
				if flusher != nil {
					flusher.Flush()
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	p := NewOpenAIProvider("openai", srv.URL+"/v1", "test-key", srv.Client())

	ch, err := p.ChatStream(context.Background(), ChatRequest{
		Model:         "o3",
		SystemPrefix:  "System rules",
		Messages:      []Message{{Role: RoleUser, Content: "Hi"}},
		ThinkingLevel: ThinkingHigh,
	})
	if err != nil {
		t.Fatal(err)
	}

	var gotText strings.Builder
	var gotTool *ToolCall
	var gotUsage *Usage
	for ev := range ch {
		switch ev.Type {
		case EventError:
			t.Fatalf("unexpected stream error: %v", ev.Err)
		case EventTextDelta:
			gotText.WriteString(ev.Delta)
		case EventToolCall:
			gotTool = ev.ToolCall
		case EventUsage:
			gotUsage = ev.Usage
		}
	}
	if gotText.String() != "Hello " {
		t.Fatalf("got text %q", gotText.String())
	}
	if gotTool == nil || gotTool.ID != "call_1" || gotTool.Name != "read_file" || string(gotTool.Arguments) != `{"path":"go.mod"}` {
		t.Fatalf("unexpected tool call: %+v", gotTool)
	}
	if gotUsage == nil || gotUsage.InputTokens != 40 || gotUsage.CacheReadTokens != 60 || gotUsage.OutputTokens != 25 || gotUsage.ReasoningTokens != 15 {
		t.Fatalf("unexpected usage normalization: %+v", gotUsage)
	}

	ch2, err := p.ChatStream(context.Background(), ChatRequest{
		Model:         "gpt-5-codex",
		Messages:      []Message{{Role: RoleUser, Content: "List go files"}},
		ThinkingLevel: ThinkingMedium,
	})
	if err != nil {
		t.Fatal(err)
	}
	var respText string
	var respTool *ToolCall
	for ev := range ch2 {
		if ev.Type == EventError {
			t.Fatalf("responses error: %v", ev.Err)
		}
		if ev.Type == EventTextDelta {
			respText += ev.Delta
		}
		if ev.Type == EventToolCall {
			respTool = ev.ToolCall
		}
	}
	if respText != "Codex reply" || respTool == nil || respTool.Name != "glob" {
		t.Fatalf("unexpected responses result: text=%q tool=%+v", respText, respTool)
	}
}

func TestAnthropicExtendedThinkingAndPromptCaching(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "anth-key" || r.Header.Get("anthropic-version") != anthropicAPIVersion {
			t.Errorf("missing anthropic auth/version headers")
		}
		var wire map[string]any
		if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
			t.Fatal(err)
		}
		sys, _ := wire["system"].([]any)
		if len(sys) != 2 {
			t.Fatalf("expected 2 system blocks (prefix+suffix), got %d", len(sys))
		}
		firstSys := sys[0].(map[string]any)
		if firstSys["cache_control"] == nil {
			t.Fatalf("expected cache_control on static system prefix")
		}
		secondSys := sys[1].(map[string]any)
		if secondSys["cache_control"] != nil {
			t.Fatalf("dynamic suffix must not have cache_control")
		}
		thinkingCfg, _ := wire["thinking"].(map[string]any)
		if thinkingCfg == nil || thinkingCfg["type"] != "enabled" {
			t.Fatalf("expected extended thinking enabled, got %v", wire["thinking"])
		}

		w.Header().Set("Content-Type", "text/event-stream")
		events := []string{
			`data: {"type":"message_start","message":{"usage":{"input_tokens":120,"cache_read_input_tokens":800,"cache_creation_input_tokens":50}}}`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking"}}`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Deep thought"}}`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig_xyz"}}`,
			`data: {"type":"content_block_stop","index":0}`,
			`data: {"type":"content_block_start","index":1,"content_block":{"type":"text"}}`,
			`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Final answer"}}`,
			`data: {"type":"content_block_stop","index":1}`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":35}}`,
			`data: {"type":"message_stop"}`,
		}
		for _, e := range events {
			fmt.Fprintln(w, e)
			fmt.Fprintln(w)
		}
	}))
	defer srv.Close()

	p := NewAnthropicProvider("anthropic", srv.URL+"/v1", "anth-key", srv.Client())
	ch, err := p.ChatStream(context.Background(), ChatRequest{
		Model:         "claude-sonnet-4-20250514",
		SystemPrefix:  "Static AGENT.md instructions",
		SystemSuffix:  "Pinned note 1",
		Messages:      []Message{{Role: RoleUser, Content: "Explain"}},
		ThinkingLevel: ThinkingMedium,
	})
	if err != nil {
		t.Fatal(err)
	}

	var gotBlock *ThinkingBlock
	var gotText string
	var gotUsage *Usage
	for ev := range ch {
		switch ev.Type {
		case EventError:
			t.Fatalf("unexpected error: %v", ev.Err)
		case EventThinkingDone:
			gotBlock = ev.ThinkingBlock
		case EventTextDelta:
			gotText += ev.Delta
		case EventUsage:
			gotUsage = ev.Usage
		}
	}

	if gotBlock == nil || gotBlock.Text != "Deep thought" || gotBlock.Signature != "sig_xyz" || gotBlock.Vendor != VendorAnthropic {
		t.Fatalf("unexpected thinking block: %+v", gotBlock)
	}
	if gotText != "Final answer" {
		t.Fatalf("got text %q", gotText)
	}
	if gotUsage == nil || gotUsage.InputTokens != 120 || gotUsage.CacheReadTokens != 800 || gotUsage.CacheWriteTokens != 50 || gotUsage.OutputTokens != 35 {
		t.Fatalf("unexpected anthropic usage: %+v", gotUsage)
	}
}

func TestExponentialBackoffRetryAndHybridTokens(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n <= 2 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"Recovered!"}}]}`)
		fmt.Fprintln(w)
		fmt.Fprintln(w, `data: [DONE]`)
		fmt.Fprintln(w)
	}))
	defer srv.Close()

	p := NewOpenAIProvider("openai", srv.URL+"/v1", "k", srv.Client())
	p.retry = RetryPolicy{MaxRetries: 3, BaseDelay: 5 * time.Millisecond, MaxDelay: 20 * time.Millisecond}

	req := ChatRequest{
		Model:        "gpt-4o",
		SystemPrefix: "Be concise",
		Messages:     []Message{{Role: RoleUser, Content: "Ping"}},
	}
	ch, err := p.ChatStream(context.Background(), req)
	if err != nil {
		t.Fatalf("expected retry recovery, got err: %v", err)
	}
	var out string
	for ev := range ch {
		if ev.Type == EventTextDelta {
			out += ev.Delta
		}
	}
	if out != "Recovered!" || attempts.Load() != 3 {
		t.Fatalf("unexpected retry outcome: attempts=%d out=%q", attempts.Load(), out)
	}

	var counter HybridTokenCounter
	u := counter.Record(req, out, "", nil)
	if !u.Estimated || u.InputTokens <= 0 || u.OutputTokens <= 0 {
		t.Fatalf("expected estimated token fallback, got %+v", u)
	}
}

</file>

<file path="internal/provider/registry.go">
package provider

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/apollo-cli/apollo/internal/config"
)

// BuildFromConfig instantiates a Provider adapter by name from Apollo's config.
func BuildFromConfig(cfg config.Config, providerName string, client *http.Client) (Provider, error) {
	name := strings.TrimSpace(providerName)
	if name == "" {
		name = strings.TrimSpace(cfg.Provider)
	}
	if name == "" {
		return nil, fmt.Errorf("no provider configured")
	}

	pCfg, ok := cfg.Providers[name]
	if !ok {
		switch strings.ToLower(name) {
		case "openai":
			pCfg = config.Provider{Type: "openai", BaseURL: "https://api.openai.com/v1"}
		case "openrouter":
			pCfg = config.Provider{Type: "openai", BaseURL: "https://openrouter.ai/api/v1"}
		case "anthropic":
			pCfg = config.Provider{Type: "anthropic", BaseURL: "https://api.anthropic.com/v1"}
		case "ollama":
			pCfg = config.Provider{Type: "openai", BaseURL: "http://localhost:11434/v1"}
		default:
			return nil, fmt.Errorf("provider %q not found in configuration", name)
		}
	}

	family := strings.ToLower(strings.TrimSpace(pCfg.Type))
	if family == "" {
		if strings.Contains(strings.ToLower(name), "anthropic") || strings.Contains(strings.ToLower(pCfg.BaseURL), "anthropic") {
			family = "anthropic"
		} else {
			family = "openai"
		}
	}

	switch family {
	case "openai":
		return NewOpenAIProvider(name, pCfg.BaseURL, pCfg.APIKey, client), nil
	case "anthropic":
		return NewAnthropicProvider(name, pCfg.BaseURL, pCfg.APIKey, client), nil
	default:
		return nil, fmt.Errorf("unsupported provider type %q for %q", pCfg.Type, name)
	}
}

</file>

<file path="internal/provider/retry.go">
package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"strconv"
	"time"
)

// RetryPolicy configures exponential backoff for transient provider failures.
type RetryPolicy struct {
	MaxRetries int
	BaseDelay  time.Duration
	MaxDelay   time.Duration
}

// DefaultRetryPolicy returns production retry defaults (up to 3 retries).
func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxRetries: 3,
		BaseDelay:  500 * time.Millisecond,
		MaxDelay:   8 * time.Second,
	}
}

// HTTPStatusError represents a non-2xx HTTP response from an upstream API.
type HTTPStatusError struct {
	StatusCode int
	Body       string
	RetryAfter time.Duration
}

func (e *HTTPStatusError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("provider HTTP %d: %s", e.StatusCode, e.Body)
	}
	return fmt.Sprintf("provider HTTP %d", e.StatusCode)
}

// IsRetryable reports whether an error warrants automatic exponential backoff.
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var httpErr *HTTPStatusError
	if errors.As(err, &httpErr) {
		switch httpErr.StatusCode {
		case http.StatusTooManyRequests, // 429
			http.StatusBadGateway,         // 502
			http.StatusServiceUnavailable, // 503
			529:                           // Anthropic Overloaded
			return true
		default:
			return false
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return netErr.Timeout()
	}
	return false
}

func parseRetryAfter(header string) time.Duration {
	if header == "" {
		return 0
	}
	if secs, err := strconv.Atoi(header); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(header); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func doWithRetry(ctx context.Context, client *http.Client, policy RetryPolicy, buildReq func() (*http.Request, error)) (*http.Response, error) {
	if policy.MaxRetries < 0 {
		policy.MaxRetries = 0
	}
	if policy.BaseDelay <= 0 {
		policy.BaseDelay = 500 * time.Millisecond
	}
	if policy.MaxDelay <= 0 {
		policy.MaxDelay = 8 * time.Second
	}

	var lastErr error
	for attempt := 0; attempt <= policy.MaxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req, err := buildReq()
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp, nil
		}

		if err == nil {
			bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			lastErr = &HTTPStatusError{
				StatusCode: resp.StatusCode,
				Body:       string(bodyBytes),
				RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
			}
		} else {
			lastErr = err
		}

		if attempt == policy.MaxRetries || !IsRetryable(lastErr) {
			break
		}

		delay := policy.BaseDelay << attempt
		if delay > policy.MaxDelay {
			delay = policy.MaxDelay
		}
		var httpErr *HTTPStatusError
		if errors.As(lastErr, &httpErr) && httpErr.RetryAfter > 0 && httpErr.RetryAfter <= policy.MaxDelay {
			delay = httpErr.RetryAfter
		}
		jitter := time.Duration(rand.Int63n(int64(delay/5 + 1)))
		timer := time.NewTimer(delay + jitter)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, lastErr
}

</file>

<file path="internal/provider/tokens.go">
package provider

import (
	"math"
	"strings"
)

const charsPerCodeToken = 3.5

// EstimateTokens provides a fast, zero-dependency token estimate (~3.5 chars/token
// tuned for code + mixed English/Indonesian prose).
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	// Count runes rather than raw bytes so multi-byte UTF-8 isn't over-penalized.
	runeCount := 0
	for range text {
		runeCount++
	}
	est := int(math.Ceil(float64(runeCount) / charsPerCodeToken))
	if est < 1 {
		return 1
	}
	return est
}

// EstimateRequestTokens computes local fallback input tokens for a ChatRequest
// when an upstream provider omits usage metadata.
func EstimateRequestTokens(req ChatRequest) int {
	total := 0
	if req.SystemPrefix != "" {
		total += EstimateTokens(req.SystemPrefix) + 4
	}
	if req.SystemSuffix != "" {
		total += EstimateTokens(req.SystemSuffix) + 4
	}
	for _, t := range req.Tools {
		total += EstimateTokens(t.Name) + EstimateTokens(t.Description) + EstimateTokens(string(t.Parameters)) + 8
	}
	for _, m := range req.Messages {
		total += 4 // per-message framing overhead
		total += EstimateTokens(m.Content)
		for _, tb := range m.Thinking {
			total += EstimateTokens(tb.Text)
		}
		for _, tc := range m.ToolCalls {
			total += EstimateTokens(tc.Name) + EstimateTokens(string(tc.Arguments)) + 6
		}
		for _, tr := range m.ToolResults {
			total += EstimateTokens(tr.Content) + 6
		}
	}
	return total
}

// HybridTokenCounter reconciles ground-truth upstream API usage with local
// estimation when partial or missing usage fields occur.
type HybridTokenCounter struct {
	TotalInput      int
	TotalOutput     int
	TotalReasoning  int
	TotalCacheRead  int
	TotalCacheWrite int
	LastContextUsed int
}

// Record merges actual API usage (when available) or falls back to local
// estimation for missing counters.
func (c *HybridTokenCounter) Record(req ChatRequest, assistantOutput string, thinkingOutput string, actual *Usage) Usage {
	var u Usage
	if actual != nil && (actual.InputTokens > 0 || actual.OutputTokens > 0 || actual.ReasoningTokens > 0 || actual.CacheReadTokens > 0) {
		u = *actual
		if u.InputTokens == 0 {
			u.InputTokens = EstimateRequestTokens(req)
			u.Estimated = true
		}
		if u.OutputTokens == 0 && strings.TrimSpace(assistantOutput) != "" {
			u.OutputTokens = EstimateTokens(assistantOutput)
			u.Estimated = true
		}
		if u.ReasoningTokens == 0 && strings.TrimSpace(thinkingOutput) != "" {
			u.ReasoningTokens = EstimateTokens(thinkingOutput)
			u.Estimated = true
		}
	} else {
		u = Usage{
			InputTokens:     EstimateRequestTokens(req),
			OutputTokens:    EstimateTokens(assistantOutput),
			ReasoningTokens: EstimateTokens(thinkingOutput),
			Estimated:       true,
		}
	}

	c.TotalInput += u.InputTokens
	c.TotalOutput += u.OutputTokens
	c.TotalReasoning += u.ReasoningTokens
	c.TotalCacheRead += u.CacheReadTokens
	c.TotalCacheWrite += u.CacheWriteTokens
	c.LastContextUsed = u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.OutputTokens + u.ReasoningTokens
	return u
}

</file>

<file path="internal/provider/types.go">
// Package provider implements dual OpenAI and Anthropic streaming adapters,
// cross-vendor thinking normalization, hybrid token estimation, and retry logic.
package provider

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/apollo-cli/apollo/internal/config"
)

// Vendor identifies the wire protocol family of a provider.
type Vendor string

const (
	VendorOpenAI    Vendor = "openai"
	VendorAnthropic Vendor = "anthropic"
)

// Role identifies the author of a conversation message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ThinkingLevel controls reasoning budget/effort across vendors.
type ThinkingLevel string

const (
	ThinkingNone   ThinkingLevel = "none"
	ThinkingLow    ThinkingLevel = "low"
	ThinkingMedium ThinkingLevel = "medium"
	ThinkingHigh   ThinkingLevel = "high"
	ThinkingXHigh  ThinkingLevel = "xhigh"
	ThinkingMax    ThinkingLevel = "max"
)

// ThinkingBlock stores reasoning output alongside vendor provenance so
// cross-vendor model switching never sends invalid signatures upstream.
type ThinkingBlock struct {
	Vendor    Vendor `json:"vendor,omitempty"`
	Text      string `json:"text,omitempty"`
	Signature string `json:"signature,omitempty"`
	Redacted  bool   `json:"redacted,omitempty"`
}

// ToolCall represents a model request to execute a tool.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ToolResult represents the output returned to the model after executing a tool.
type ToolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name,omitempty"`
	Content    string `json:"content"`
	IsError    bool   `json:"is_error,omitempty"`
}

// ToolSpec defines a tool schema exposed to the LLM.
type ToolSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

// Message is the vendor-neutral conversation unit exchanged with providers.
type Message struct {
	Role        Role            `json:"role"`
	Content     string          `json:"content,omitempty"`
	Thinking    []ThinkingBlock `json:"thinking,omitempty"`
	ToolCalls   []ToolCall      `json:"tool_calls,omitempty"`
	ToolResults []ToolResult    `json:"tool_results,omitempty"`
}

// Usage captures ground-truth token accounting returned by upstream APIs.
type Usage struct {
	InputTokens      int  `json:"input_tokens"`
	OutputTokens     int  `json:"output_tokens"`
	ReasoningTokens  int  `json:"reasoning_tokens"`
	CacheReadTokens  int  `json:"cache_read_tokens"`
	CacheWriteTokens int  `json:"cache_write_tokens"`
	Estimated        bool `json:"estimated,omitempty"`
}

// Total returns combined input, output, and reasoning tokens.
func (u Usage) Total() int {
	return u.InputTokens + u.OutputTokens + u.ReasoningTokens
}

// ChatRequest configures a single streaming inference call.
type ChatRequest struct {
	Model           string
	SystemPrefix    string // Cacheable static system prompt prefix
	SystemSuffix    string // Dynamic system prompt suffix (e.g., /pin context)
	Messages        []Message
	Tools           []ToolSpec
	ThinkingLevel   ThinkingLevel
	ThinkingProfile config.ThinkingProfile
	MaxTokens       int
	Temperature     *float64
	UseResponsesAPI bool // Optional explicit override for OpenAI /v1/responses
}

// StreamEventType discriminates incremental events emitted by ChatStream.
type StreamEventType string

const (
	EventThinkingDelta StreamEventType = "thinking_delta"
	EventThinkingDone  StreamEventType = "thinking_done"
	EventTextDelta     StreamEventType = "text_delta"
	EventToolCall      StreamEventType = "tool_call"
	EventUsage         StreamEventType = "usage"
	EventDone          StreamEventType = "done"
	EventError         StreamEventType = "error"
)

// StreamEvent is a single normalized chunk emitted on the stream channel.
type StreamEvent struct {
	Type          StreamEventType
	Delta         string
	ThinkingBlock *ThinkingBlock
	ToolCall      *ToolCall
	Usage         *Usage
	StopReason    string
	Err           error
}

// Provider abstracts a streaming LLM backend.
type Provider interface {
	Name() string
	Vendor() Vendor
	ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error)
}

// ParseThinkingLevel normalizes user/config strings into a valid ThinkingLevel.
func ParseThinkingLevel(raw string) ThinkingLevel {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "none", "off", "0":
		return ThinkingNone
	case "low":
		return ThinkingLow
	case "medium", "med":
		return ThinkingMedium
	case "high":
		return ThinkingHigh
	case "xhigh", "extra_high", "extra-high":
		return ThinkingXHigh
	case "max", "maximum":
		return ThinkingMax
	default:
		return ThinkingNone
	}
}

</file>

<file path="internal/tools/bash.go">
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/apollo-cli/apollo/internal/provider"
)

const (
	defaultBashTimeoutSec = 30
	maxBashTimeoutSec     = 120
	maxBashOutputLines    = 300
	bashHeadLines         = 150
	bashTailLines         = 150
	maxBashLineChars      = 2000
	maxBashRawBytes       = 2 * 1024 * 1024
)

// BashTool executes shell commands inside a dedicated process group with
// timeout bounds, head+tail output truncation, boundary checks, and 4-mode
// permission enforcement.
type BashTool struct {
	boundary *Boundary
}

// NewBashTool creates a BashTool constrained by boundary.
func NewBashTool(boundary *Boundary) *BashTool {
	return &BashTool{boundary: boundary}
}

func (t *BashTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "bash",
		Description: "Execute a POSIX shell command with process-group cleanup, default 30s timeout (max 120s), head+tail output truncation above 300 lines, and 4-mode permission guardrails.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"command": {"type": "string", "description": "Shell command to execute"},
				"timeout_sec": {"type": "integer", "description": "Command timeout in seconds (default 30, max 120)"},
				"workdir": {"type": "string", "description": "Working directory relative to project root or absolute path (default: project root)"}
			},
			"required": ["command"]
		}`),
	}
}

type bashArgs struct {
	Command    string `json:"command"`
	TimeoutSec int    `json:"timeout_sec"`
	Workdir    string `json:"workdir"`
}

func (t *BashTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in bashArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for bash: %v", err)}, nil
	}
	cmdStr := strings.TrimSpace(in.Command)
	if cmdStr == "" {
		return ExecResult{IsError: true, Output: "command must not be empty"}, nil
	}

	workdirArg := strings.TrimSpace(in.Workdir)
	if workdirArg == "" {
		workdirArg = "."
	}
	canonicalDir, relDir, inside, err := t.boundary.Resolve(workdirArg)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	if err := t.authorizeCommand(ctx, sess, cmdStr, canonicalDir, relDir, inside); err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	timeoutSec := in.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = defaultBashTimeoutSec
	} else if timeoutSec > maxBashTimeoutSec {
		timeoutSec = maxBashTimeoutSec
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmd := exec.Command("sh", "-c", cmdStr)
	cmd.Dir = canonicalDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var outBuf cappedBuffer
	outBuf.maxBytes = maxBashRawBytes
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf

	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("start bash command: %v", err)}, nil
	}

	pgid := cmd.Process.Pid
	go func() {
		done <- cmd.Wait()
	}()

	var runErr error
	timedOut := false
	canceled := false

	select {
	case runErr = <-done:
	case <-runCtx.Done():
		killProcessGroup(pgid)
		runErr = <-done
		if errors.Is(ctx.Err(), context.Canceled) {
			canceled = true
		} else {
			timedOut = true
		}
	}

	formatted := formatBashOutput(outBuf.String())
	summary := summarizeCommand(cmdStr, relDir)

	if canceled {
		msg := fmt.Sprintf("Command canceled: %s", cmdStr)
		if formatted != "" {
			msg += "\n\n" + formatted
		}
		return ExecResult{IsError: true, Output: msg, Summary: "Canceled " + summary}, nil
	}
	if timedOut {
		msg := fmt.Sprintf("Command timed out after %ds: %s", timeoutSec, cmdStr)
		if formatted != "" {
			msg += "\n\n" + formatted
		}
		return ExecResult{IsError: true, Output: msg, Summary: "Timed out " + summary}, nil
	}
	if runErr != nil {
		exitCode := -1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
		msg := fmt.Sprintf("Command failed (exit %d): %s", exitCode, cmdStr)
		if formatted != "" {
			msg += "\n\n" + formatted
		} else {
			msg += "\n" + runErr.Error()
		}
		return ExecResult{IsError: true, Output: msg, Summary: fmt.Sprintf("Failed (exit %d) %s", exitCode, summary)}, nil
	}

	if formatted == "" {
		formatted = "(no output)"
	}
	return ExecResult{
		Output:  formatted,
		Summary: "Ran " + summary,
	}, nil
}

func killProcessGroup(pgid int) {
	if pgid <= 0 {
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
}

func (t *BashTool) authorizeCommand(ctx context.Context, sess *SessionContext, cmdStr, canonicalDir, relDir string, inside bool) error {
	mode := sess.getMode()
	if mode == ModeAdmin {
		return nil
	}

	if isFatalDestructiveCommand(cmdStr) {
		return fmt.Errorf("blocked fatal destructive command in %s mode: %s", mode, cmdStr)
	}

	isDelete := isDeleteCommand(cmdStr)

	switch mode {
	case ModePlan:
		if !inside {
			return fmt.Errorf("bash outside project root is blocked in plan mode (%s)", canonicalDir)
		}
		if !isSafeReadOnlyCommand(cmdStr) {
			return fmt.Errorf("command blocked in plan mode (only safe read-only commands allowed): %s", cmdStr)
		}
		return nil

	case ModeYOLO:
		if !inside {
			return requestApproval(ctx, sess, ApprovalRequest{
				Mode:        mode,
				ToolName:    "bash",
				Path:        canonicalDir,
				Summary:     fmt.Sprintf("Run bash outside project root (%s): %s", canonicalDir, cmdStr),
				Destructive: isDelete,
			})
		}
		if isDelete {
			return requestApproval(ctx, sess, ApprovalRequest{
				Mode:        mode,
				ToolName:    "bash",
				Path:        canonicalDir,
				Summary:     fmt.Sprintf("Delete files/directories in %s: %s", relDir, cmdStr),
				Destructive: true,
			})
		}
		return nil

	default: // ModeNormal
		outsideNote := ""
		if !inside {
			outsideNote = " [OUTSIDE PROJECT ROOT]"
		}
		return requestApproval(ctx, sess, ApprovalRequest{
			Mode:        ModeNormal,
			ToolName:    "bash",
			Path:        canonicalDir,
			Summary:     fmt.Sprintf("Execute bash in %s%s: %s", canonicalDir, outsideNote, cmdStr),
			Destructive: isDelete,
		})
	}
}

var (
	fatalRMRootRe   = regexp.MustCompile(`(^|[;&|\s])rm\s+-[a-zA-Z]*r[a-zA-Z]*f?[a-zA-Z]*\s+(/(\*|etc|usr|var|boot|dev|proc|sys|home|root)?(\s|$|;|\|))`)
	fatalMkfsRe     = regexp.MustCompile(`(^|[;&|\s])mkfs(\.[a-z0-9]+)?(\s|$)`)
	fatalDDRe       = regexp.MustCompile(`(^|[;&|\s])dd\s+.*\bof=/dev/`)
	fatalSudoRe     = regexp.MustCompile(`(^|[;&|\s])sudo(\s|$)`)
	sensitiveSSHRe  = regexp.MustCompile(`(~|\$HOME|/root|/home/[^/\s]+)/\.ssh`)
	deleteCmdRe     = regexp.MustCompile(`(^|[;&|\s])(rm|rmdir|unlink|shred)(\s|$)`)
	gitDeleteCmdRe  = regexp.MustCompile(`(^|[;&|\s])git\s+(rm|clean)(\s|$)`)
	findDeleteCmdRe = regexp.MustCompile(`(^|[;&|\s])find(\s+[^\n;|&]*)?\s+-delete(?:\s|$|;|&|\|)`)
	unsafeFindExec  = regexp.MustCompile(`(^|\s)-exec(dir)?(\s|$)`)
)

func isFatalDestructiveCommand(cmd string) bool {
	lower := strings.ToLower(cmd)
	return fatalRMRootRe.MatchString(lower) ||
		fatalMkfsRe.MatchString(lower) ||
		fatalDDRe.MatchString(lower) ||
		fatalSudoRe.MatchString(lower) ||
		sensitiveSSHRe.MatchString(cmd)
}

func isDeleteCommand(cmd string) bool {
	return deleteCmdRe.MatchString(cmd) ||
		gitDeleteCmdRe.MatchString(cmd) ||
		findDeleteCmdRe.MatchString(cmd)
}

var safeReadOnlyPrefixes = []string{
	"git status",
	"git diff",
	"git log",
	"git show",
	"git branch",
	"ls",
	"pwd",
	"cat",
	"head",
	"tail",
	"which",
	"echo",
	"wc",
	"find",
	"grep",
	"rg",
	"go version",
	"go env",
	"go list",
}

func isSafeReadOnlyCommand(cmd string) bool {
	if strings.ContainsAny(cmd, "><`\n\r") || strings.Contains(cmd, "$(") || strings.Contains(cmd, ";") || strings.Contains(cmd, "&&") || strings.Contains(cmd, "||") || strings.Contains(cmd, "|") {
		return false
	}
	trimmed := strings.TrimSpace(cmd)
	if isDeleteCommand(trimmed) || isFatalDestructiveCommand(trimmed) || unsafeFindExec.MatchString(trimmed) {
		return false
	}
	for _, prefix := range safeReadOnlyPrefixes {
		if trimmed == prefix || strings.HasPrefix(trimmed, prefix+" ") || strings.HasPrefix(trimmed, prefix+"\t") {
			return true
		}
	}
	return false
}

func formatBashOutput(raw string) string {
	if raw == "" {
		return ""
	}
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" && strings.HasSuffix(norm, "\n") {
		lines = lines[:len(lines)-1]
	}
	for i := range lines {
		if len(lines[i]) > maxBashLineChars {
			lines[i] = lines[i][:maxBashLineChars] + "... [line truncated]"
		}
	}

	if len(lines) <= maxBashOutputLines {
		return strings.Join(lines, "\n")
	}

	omitted := len(lines) - (bashHeadLines + bashTailLines)
	if omitted < 0 {
		omitted = 0
	}

	var b strings.Builder
	for i := 0; i < bashHeadLines && i < len(lines); i++ {
		b.WriteString(lines[i])
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "\n... [%d lines truncated via head+tail (showing first %d and last %d of %d lines)] ...\n\n",
		omitted, bashHeadLines, bashTailLines, len(lines))
	tailStart := len(lines) - bashTailLines
	if tailStart < 0 {
		tailStart = 0
	}
	for i := tailStart; i < len(lines); i++ {
		b.WriteString(lines[i])
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func summarizeCommand(cmdStr, relDir string) string {
	shortCmd := strings.Join(strings.Fields(cmdStr), " ")
	if len(shortCmd) > 60 {
		shortCmd = shortCmd[:57] + "..."
	}
	if relDir == "" || relDir == "." {
		return fmt.Sprintf("`%s`", shortCmd)
	}
	return fmt.Sprintf("`%s` in %s", shortCmd, relDir)
}

type cappedBuffer struct {
	buf      bytes.Buffer
	maxBytes int
	notice   bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if c.maxBytes <= 0 {
		c.maxBytes = maxBashRawBytes
	}
	remaining := c.maxBytes - c.buf.Len()
	if remaining > 0 {
		if len(p) <= remaining {
			_, _ = c.buf.Write(p)
		} else {
			_, _ = c.buf.Write(p[:remaining])
			if !c.notice {
				c.notice = true
				_, _ = c.buf.WriteString("\n... [raw output byte cap reached]\n")
			}
		}
	} else if !c.notice {
		c.notice = true
		_, _ = c.buf.WriteString("\n... [raw output byte cap reached]\n")
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	return c.buf.String()
}

</file>

<file path="internal/tools/boundary.go">
package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/apollo-cli/apollo/internal/db"
)

// Boundary enforces project-root containment and provides safe atomic writes
// and pre-mutation snapshots for a project workspace.
type Boundary struct {
	root string
}

// NewBoundary resolves and validates the canonical project root path.
func NewBoundary(root string) (*Boundary, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("project root is required")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve project root: %w", err)
	}
	evalRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, fmt.Errorf("evaluate project root symlinks: %w", err)
	}
	info, err := os.Stat(evalRoot)
	if err != nil {
		return nil, fmt.Errorf("stat project root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("project root %q is not a directory", evalRoot)
	}
	return &Boundary{root: filepath.Clean(evalRoot)}, nil
}

// Root returns the canonical project root directory.
func (b *Boundary) Root() string {
	return b.root
}

// Resolve resolves targetPath against project root and reports whether the
// canonical target lies strictly inside or at the project root.
func (b *Boundary) Resolve(targetPath string) (canonicalPath string, relSlash string, inside bool, err error) {
	p := strings.TrimSpace(targetPath)
	if p == "" {
		return "", "", false, fmt.Errorf("path is required")
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(b.root, p)
	}
	absPath, err := filepath.Abs(p)
	if err != nil {
		return "", "", false, fmt.Errorf("resolve path: %w", err)
	}

	resolved, err := resolveWithExistingAncestor(absPath)
	if err != nil {
		return "", "", false, err
	}
	resolved = filepath.Clean(resolved)

	sep := string(filepath.Separator)
	inRoot := resolved == b.root || strings.HasPrefix(resolved, b.root+sep)
	if inRoot {
		rel, relErr := filepath.Rel(b.root, resolved)
		if relErr != nil {
			return "", "", false, fmt.Errorf("compute relative path: %w", relErr)
		}
		relSlash = filepath.ToSlash(rel)
	} else {
		relSlash = filepath.ToSlash(resolved)
	}
	return resolved, relSlash, inRoot, nil
}

func resolveWithExistingAncestor(target string) (string, error) {
	if eval, err := filepath.EvalSymlinks(target); err == nil {
		return eval, nil
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("evaluate symlinks for %q: %w", target, err)
	}

	cur := target
	var suffix []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("no existing ancestor for %q", target)
		}
		suffix = append(suffix, filepath.Base(cur))
		if evalParent, err := filepath.EvalSymlinks(parent); err == nil {
			parts := append([]string{evalParent}, reverseStrings(suffix)...)
			return filepath.Join(parts...), nil
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("evaluate ancestor symlinks for %q: %w", parent, err)
		}
		cur = parent
	}
}

func reverseStrings(items []string) []string {
	out := make([]string, len(items))
	for i := range items {
		out[i] = items[len(items)-1-i]
	}
	return out
}

// AuthorizeRead checks whether reading canonicalPath is allowed under the active mode.
func (b *Boundary) AuthorizeRead(ctx context.Context, sess *SessionContext, canonicalPath string, inside bool) error {
	mode := sess.getMode()
	if inside || mode == ModeAdmin {
		return nil
	}
	if mode == ModePlan {
		return fmt.Errorf("read outside project root blocked in plan mode: %s", canonicalPath)
	}
	return requestApproval(ctx, sess, ApprovalRequest{
		Mode:     mode,
		ToolName: "read_file",
		Path:     canonicalPath,
		Summary:  fmt.Sprintf("Read file outside project root: %s", canonicalPath),
	})
}

// AuthorizeWrite checks whether mutating canonicalPath (edit_file or write_file)
// is permitted under the active mode and obtains confirmation when required.
func (b *Boundary) AuthorizeWrite(ctx context.Context, sess *SessionContext, toolName, canonicalPath, relSlash string, inside bool) error {
	mode := sess.getMode()
	switch mode {
	case ModePlan:
		// Allow writing/editing a planning artifact inside .apollo/plan.md if desired.
		if inside && relSlash == ".apollo/plan.md" {
			return nil
		}
		return fmt.Errorf("%s is read-only in plan mode (target: %s)", toolName, canonicalPath)

	case ModeAdmin:
		return nil

	case ModeYOLO:
		if !inside {
			return requestApproval(ctx, sess, ApprovalRequest{
				Mode:     mode,
				ToolName: toolName,
				Path:     canonicalPath,
				Summary:  fmt.Sprintf("Modify file outside project root in YOLO mode: %s", canonicalPath),
			})
		}
		return nil

	default: // ModeNormal
		outsideNote := ""
		if !inside {
			outsideNote = " [OUTSIDE PROJECT ROOT]"
		}
		return requestApproval(ctx, sess, ApprovalRequest{
			Mode:     ModeNormal,
			ToolName: toolName,
			Path:     canonicalPath,
			Summary:  fmt.Sprintf("Execute %s on %s%s", toolName, canonicalPath, outsideNote),
		})
	}
}

func requestApproval(ctx context.Context, sess *SessionContext, req ApprovalRequest) error {
	if sess == nil || sess.Approve == nil {
		return fmt.Errorf("approval required for %s (%s), but no approval handler is configured", req.ToolName, req.Path)
	}
	ok, err := sess.Approve(ctx, req)
	if err != nil {
		return fmt.Errorf("approval prompt failed: %w", err)
	}
	if !ok {
		return fmt.Errorf("operation denied by user for %s (%s)", req.ToolName, req.Path)
	}
	return nil
}

// RecordSnapshot captures the pre-modification state of canonicalPath for the
// current session turn so /undo can restore it atomically.
func (b *Boundary) RecordSnapshot(sess *SessionContext, canonicalPath string) error {
	if sess == nil || sess.Snapshots == nil || sess.SessionID == "" {
		return nil
	}
	snapPath := canonicalPath
	if rel, err := filepath.Rel(b.root, canonicalPath); err == nil && rel != "." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".." {
		snapPath = filepath.ToSlash(rel)
	}

	snap := db.Snapshot{
		SessionID: sess.SessionID,
		Turn:      sess.Turn,
		Path:      snapPath,
	}

	info, err := os.Stat(canonicalPath)
	if os.IsNotExist(err) {
		snap.Exists = false
		snap.Mode = 0644
		snap.Content = []byte{}
		return sess.Snapshots.SaveSnapshot(snap)
	}
	if err != nil {
		return fmt.Errorf("stat before snapshot: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("cannot snapshot directory %q", canonicalPath)
	}

	data, err := os.ReadFile(canonicalPath)
	if err != nil {
		return fmt.Errorf("read before snapshot: %w", err)
	}
	snap.Exists = true
	snap.Mode = uint32(info.Mode().Perm())
	snap.Content = data
	return sess.Snapshots.SaveSnapshot(snap)
}

// AtomicWriteFile writes data to canonicalPath using a temp file in the same
// directory followed by os.Rename so partial writes never corrupt target files.
func AtomicWriteFile(canonicalPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(canonicalPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("create parent directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".apollo-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, canonicalPath); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("rename temp file into place: %w", err)
	}
	return nil
}

</file>

<file path="internal/tools/edit_file.go">
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/pmezard/go-difflib/difflib"
)

// EditFileTool performs a surgical exact single-match search-and-replace
// inside an existing file with per-file locking, pre-edit snapshot capture,
// unified diff generation, and atomic temp-file rename writes.
type EditFileTool struct {
	boundary *Boundary
	locks    *FileLockMap
}

// NewEditFileTool creates an EditFileTool bound to boundary and locks.
func NewEditFileTool(boundary *Boundary, locks *FileLockMap) *EditFileTool {
	return &EditFileTool{
		boundary: boundary,
		locks:    locks,
	}
}

func (t *EditFileTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "edit_file",
		Description: "Surgically replace an exact, unique occurrence of old_string with new_string in an existing file using atomic write and per-turn snapshot rollback.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"path": {"type": "string", "description": "Target file path relative to project root or absolute path"},
				"old_string": {"type": "string", "description": "Exact existing text to replace (must match uniquely once)"},
				"new_string": {"type": "string", "description": "Replacement text"}
			},
			"required": ["path", "old_string", "new_string"]
		}`),
	}
}

type editFileArgs struct {
	Path      string `json:"path"`
	OldString string `json:"old_string"`
	NewString string `json:"new_string"`
}

func (t *EditFileTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in editFileArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for edit_file: %v", err)}, nil
	}
	if in.OldString == "" {
		return ExecResult{IsError: true, Output: "old_string must not be empty"}, nil
	}
	if in.OldString == in.NewString {
		return ExecResult{IsError: true, Output: "old_string and new_string are identical; no edit needed"}, nil
	}

	canonical, relSlash, inside, err := t.boundary.Resolve(in.Path)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}
	if err := t.boundary.AuthorizeWrite(ctx, sess, "edit_file", canonical, relSlash, inside); err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	unlock := t.locks.Lock(canonical)
	defer unlock()

	info, err := os.Stat(canonical)
	if err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("stat %s: %v", relSlash, err)}, nil
	}
	if info.IsDir() {
		return ExecResult{IsError: true, Output: fmt.Sprintf("cannot edit directory %s", relSlash)}, nil
	}

	rawBytes, err := os.ReadFile(canonical)
	if err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("read %s: %v", relSlash, err)}, nil
	}

	crlf := bytes.Contains(rawBytes, []byte("\r\n"))
	oldText := string(bytes.ReplaceAll(rawBytes, []byte("\r\n"), []byte("\n")))
	needle := strings.ReplaceAll(in.OldString, "\r\n", "\n")
	replacement := strings.ReplaceAll(in.NewString, "\r\n", "\n")

	matches := strings.Count(oldText, needle)
	if matches == 0 {
		return ExecResult{
			IsError: true,
			Output:  fmt.Sprintf("old_string not found in %s", relSlash),
		}, nil
	}
	if matches > 1 {
		return ExecResult{
			IsError: true,
			Output:  fmt.Sprintf("old_string matched %d times in %s; provide more surrounding context so it matches uniquely once", matches, relSlash),
		}, nil
	}

	if err := t.boundary.RecordSnapshot(sess, canonical); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("record snapshot for %s: %v", relSlash, err)}, nil
	}

	newText := strings.Replace(oldText, needle, replacement, 1)
	outBytes := []byte(newText)
	if crlf {
		outBytes = bytes.ReplaceAll(outBytes, []byte("\n"), []byte("\r\n"))
	}

	if err := AtomicWriteFile(canonical, outBytes, info.Mode().Perm()); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("write edited %s: %v", relSlash, err)}, nil
	}

	sess.invalidatePath(canonical)

	diffText, added, removed := buildUnifiedDiff(relSlash, oldText, newText)
	summary := fmt.Sprintf("Edited %s (+%d -%d)", relSlash, added, removed)
	output := summary
	if diffText != "" {
		output = summary + "\n\n" + diffText
	}

	return ExecResult{
		Output:      output,
		Summary:     summary,
		Diff:        diffText,
		MutatedPath: canonical,
	}, nil
}

func buildUnifiedDiff(path, oldText, newText string) (string, int, int) {
	diff := difflib.UnifiedDiff{
		A:        difflib.SplitLines(oldText),
		B:        difflib.SplitLines(newText),
		FromFile: "a/" + path,
		ToFile:   "b/" + path,
		Context:  3,
	}
	rendered, err := difflib.GetUnifiedDiffString(diff)
	if err != nil {
		rendered = ""
	}
	rendered = strings.TrimRight(rendered, "\n")

	var added, removed int
	for _, line := range strings.Split(rendered, "\n") {
		if strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") || strings.HasPrefix(line, "@@") {
			continue
		}
		if strings.HasPrefix(line, "+") {
			added++
		} else if strings.HasPrefix(line, "-") {
			removed++
		}
	}

	return rendered, added, removed
}

</file>

<file path="internal/tools/load_skill.go">
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/apollo-cli/apollo/internal/prompt"
	"github.com/apollo-cli/apollo/internal/provider"
)

// LoadSkillTool loads the full instructions of a discovered SKILL.md on demand.
type LoadSkillTool struct {
	globalDir   string
	projectRoot string
}

// NewLoadSkillTool creates a LoadSkillTool resolving global (~/.config/apollo/skills)
// and project (.apollo/skills) skills.
func NewLoadSkillTool(globalDir, projectRoot string) *LoadSkillTool {
	return &LoadSkillTool{
		globalDir:   globalDir,
		projectRoot: projectRoot,
	}
}

func (t *LoadSkillTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "load_skill",
		Description: "Load the complete instructions of a named skill (SKILL.md) on demand when a task matches its description.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"name": {"type": "string", "description": "Exact skill name from the Available Skills list"}
			},
			"required": ["name"]
		}`),
	}
}

type loadSkillArgs struct {
	Name string `json:"name"`
}

func (t *LoadSkillTool) Execute(_ context.Context, _ *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in loadSkillArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for load_skill: %v", err)}, nil
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return ExecResult{IsError: true, Output: "skill name must not be empty"}, nil
	}

	sk, err := prompt.LoadSkill(t.globalDir, t.projectRoot, name)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	out := fmt.Sprintf("# Skill: %s (%s)\n\n%s", sk.Name, sk.Scope, strings.TrimSpace(sk.Body))
	return ExecResult{
		Output:  out,
		Summary: fmt.Sprintf("Loaded skill %q (%s)", sk.Name, sk.Scope),
	}, nil
}

// Registry stores named tools safely for lookup and schema export.
type Registry struct {
	mu    sync.RWMutex
	order []string
	tools map[string]Tool
}

// NewRegistry creates an empty tool registry.
func NewRegistry() *Registry {
	return &Registry{
		tools: make(map[string]Tool),
	}
}

// Register adds or replaces a tool by its Spec().Name.
func (r *Registry) Register(t Tool) error {
	if t == nil {
		return fmt.Errorf("tool must not be nil")
	}
	spec := t.Spec()
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		return fmt.Errorf("tool name must not be empty")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.tools[name]; !exists {
		r.order = append(r.order, name)
	}
	r.tools[name] = t
	return nil
}

// Get returns a tool by name if registered.
func (r *Registry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

// Specs returns all registered tool specifications in registration order.
func (r *Registry) Specs() []provider.ToolSpec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]provider.ToolSpec, 0, len(r.order))
	for _, name := range r.order {
		if t, ok := r.tools[name]; ok {
			out = append(out, t.Spec())
		}
	}
	return out
}

// NewDefaultPhase4Registry builds a Registry pre-populated with read_file,
// write_file, edit_file, grep, glob, and load_skill.
func NewDefaultPhase4Registry(boundary *Boundary, locks *FileLockMap, globalDir string) (*Registry, error) {
	if boundary == nil {
		return nil, fmt.Errorf("boundary is required")
	}
	if locks == nil {
		locks = NewFileLockMap()
	}

	reg := NewRegistry()
	for _, t := range []Tool{
		NewReadFileTool(boundary, locks),
		NewWriteFileTool(boundary, locks),
		NewEditFileTool(boundary, locks),
		NewGrepTool(boundary),
		NewGlobTool(boundary),
		NewLoadSkillTool(globalDir, boundary.Root()),
	} {
		if err := reg.Register(t); err != nil {
			return nil, err
		}
	}
	return reg, nil
}

// NewDefaultPhase5Registry builds a Registry pre-populated with the Phase 4
// tools plus the bash execution tool.
func NewDefaultPhase5Registry(boundary *Boundary, locks *FileLockMap, globalDir string) (*Registry, error) {
	reg, err := NewDefaultPhase4Registry(boundary, locks, globalDir)
	if err != nil {
		return nil, err
	}
	if err := reg.Register(NewBashTool(boundary)); err != nil {
		return nil, err
	}
	return reg, nil
}

// NewDefaultPhase6Registry builds a Registry pre-populated with Phase 5 tools
// plus the single-level sub-agent task tool.
func NewDefaultPhase6Registry(
	boundary *Boundary,
	locks *FileLockMap,
	globalDir string,
	runner SubagentRunner,
	defaultModel string,
	subagentModel string,
) (*Registry, error) {
	reg, err := NewDefaultPhase5Registry(boundary, locks, globalDir)
	if err != nil {
		return nil, err
	}
	taskTool := NewTaskTool(TaskToolConfig{
		Registry:      reg,
		Runner:        runner,
		DefaultModel:  defaultModel,
		SubagentModel: subagentModel,
	})
	if err := reg.Register(taskTool); err != nil {
		return nil, err
	}
	return reg, nil
}

</file>

<file path="internal/tools/read_file.go">
package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/apollo-cli/apollo/internal/provider"
)

const (
	defaultReadLimit = 500
	maxReadLines     = 500
	maxLineChars     = 2000
)

// ReadFileTool reads file contents with line numbers, smart truncation,
// project boundary checks, and session-level deduplication for unchanged reads.
type ReadFileTool struct {
	boundary *Boundary
	locks    *FileLockMap
}

// NewReadFileTool constructs a ReadFileTool bound to boundary and locks.
func NewReadFileTool(boundary *Boundary, locks *FileLockMap) *ReadFileTool {
	return &ReadFileTool{
		boundary: boundary,
		locks:    locks,
	}
}

func (t *ReadFileTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "read_file",
		Description: "Read a file with 1-based line numbers, optional offset and limit, automatic deduplication of unchanged repeated reads, and smart truncation above 500 lines.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"path": {"type": "string", "description": "File path relative to project root or absolute path"},
				"offset": {"type": "integer", "description": "1-based starting line number (default 1)"},
				"limit": {"type": "integer", "description": "Maximum number of lines to return (default 500, max 500)"}
			},
			"required": ["path"]
		}`),
	}
}

type readFileArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func (t *ReadFileTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in readFileArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for read_file: %v", err)}, nil
	}

	canonical, relSlash, inside, err := t.boundary.Resolve(in.Path)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}
	if err := t.boundary.AuthorizeRead(ctx, sess, canonical, inside); err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	unlock := t.locks.Lock(canonical)
	defer unlock()

	info, err := os.Stat(canonical)
	if err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("stat %s: %v", relSlash, err)}, nil
	}
	if info.IsDir() {
		return ExecResult{IsError: true, Output: fmt.Sprintf("%s is a directory, not a file", relSlash)}, nil
	}

	data, err := os.ReadFile(canonical)
	if err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("read %s: %v", relSlash, err)}, nil
	}

	offset := in.Offset
	if offset <= 0 {
		offset = 1
	}
	limit := in.Limit
	if limit <= 0 || limit > maxReadLines {
		limit = defaultReadLimit
	}

	digest := sha256.Sum256(data)
	modNano := info.ModTime().UnixNano()
	size := info.Size()
	cacheKey := fmt.Sprintf("%s\x00%d\x00%d", canonical, offset, limit)

	if prev, ok := sess.getReadState(cacheKey); ok &&
		prev.Digest == digest &&
		prev.Size == size &&
		prev.ModTimeNano == modNano {
		msg := fmt.Sprintf("[Deduplicated read: %s lines %d-%d (%d total lines) unchanged since earlier read in this session.]",
			relSlash, offset, minInt(offset+prev.LineCount-1, prev.LineCount), prev.LineCount)
		return ExecResult{
			Output:  msg,
			Summary: fmt.Sprintf("Deduped %s (L%d)", relSlash, offset),
		}, nil
	}

	normalized := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	var lines []string
	if len(normalized) > 0 {
		lines = strings.Split(string(normalized), "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" && bytes.HasSuffix(normalized, []byte("\n")) {
			lines = lines[:len(lines)-1]
		}
	}

	totalLines := len(lines)
	if totalLines == 0 {
		sess.setReadState(cacheKey, FileReadState{
			ModTimeNano: modNano,
			Size:        size,
			Digest:      digest,
			Offset:      offset,
			Limit:       limit,
			LineCount:   0,
		})
		return ExecResult{
			Output:  fmt.Sprintf("%s (empty file, 0 lines)", relSlash),
			Summary: fmt.Sprintf("Read %s (0 lines)", relSlash),
		}, nil
	}

	if offset > totalLines {
		return ExecResult{
			IsError: true,
			Output:  fmt.Sprintf("offset %d exceeds total line count (%d) in %s", offset, totalLines, relSlash),
		}, nil
	}

	startIdx := offset - 1
	endIdx := startIdx + limit
	truncated := false
	if endIdx > totalLines {
		endIdx = totalLines
	}
	if endIdx-startIdx > maxReadLines {
		endIdx = startIdx + maxReadLines
		truncated = true
	}
	if endIdx < totalLines {
		truncated = true
	}

	var b strings.Builder
	for i := startIdx; i < endIdx; i++ {
		lineNum := i + 1
		lineText := lines[i]
		if len(lineText) > maxLineChars {
			lineText = lineText[:maxLineChars] + "... [line truncated]"
		}
		fmt.Fprintf(&b, "%d | %s\n", lineNum, lineText)
	}

	if truncated {
		nextOffset := endIdx + 1
		remaining := totalLines - endIdx
		fmt.Fprintf(&b, "\n... [Smart truncation: showing lines %d-%d of %d in %s (%d lines remaining). Pass offset=%d to continue reading.]",
			offset, endIdx, totalLines, relSlash, remaining, nextOffset)
	}

	sess.setReadState(cacheKey, FileReadState{
		ModTimeNano: modNano,
		Size:        size,
		Digest:      digest,
		Offset:      offset,
		Limit:       limit,
		LineCount:   totalLines,
	})

	return ExecResult{
		Output:  strings.TrimRight(b.String(), "\n"),
		Summary: fmt.Sprintf("Read %s (L%d-%d/%d)", relSlash, offset, endIdx, totalLines),
	}, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

</file>

<file path="internal/tools/search.go">
package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/apollo-cli/apollo/internal/provider"
)

const (
	maxGrepMatches = 200
	maxGlobMatches = 300
	maxSearchBytes = 2 * 1024 * 1024
)

var defaultIgnoredNames = map[string]bool{
	".git":         true,
	".apollo":      true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	"target":       true,
	".next":        true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
}

type gitignoreRule struct {
	negate  bool
	dirOnly bool
	pattern string
}

type ignoreMatcher struct {
	root       string
	rules      []gitignoreRule
	exactNames map[string]bool
}

func newIgnoreMatcher(root string) *ignoreMatcher {
	m := &ignoreMatcher{
		root:       root,
		exactNames: make(map[string]bool),
	}
	for k, v := range defaultIgnoredNames {
		if v {
			m.exactNames[k] = true
		}
	}
	giPath := filepath.Join(root, ".gitignore")
	if data, err := os.ReadFile(giPath); err == nil {
		for _, rawLine := range strings.Split(string(data), "\n") {
			line := strings.TrimSpace(rawLine)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			negate := false
			if strings.HasPrefix(line, "!") {
				negate = true
				line = strings.TrimSpace(strings.TrimPrefix(line, "!"))
			}
			if line == "" {
				continue
			}
			dirOnly := strings.HasSuffix(line, "/")
			line = strings.TrimPrefix(line, "/")
			line = strings.TrimSuffix(line, "/")
			if line == "" {
				continue
			}
			m.rules = append(m.rules, gitignoreRule{
				negate:  negate,
				dirOnly: dirOnly,
				pattern: line,
			})
		}
	}
	return m
}

func (m *ignoreMatcher) isIgnored(relSlash string, isDir bool) bool {
	if relSlash == "" || relSlash == "." {
		return false
	}
	parts := strings.Split(relSlash, "/")
	for _, part := range parts {
		if m.exactNames[part] {
			return true
		}
	}
	base := parts[len(parts)-1]
	ignored := false
	for _, rule := range m.rules {
		if rule.dirOnly && !isDir {
			continue
		}
		if matchGitignorePattern(rule.pattern, relSlash, base) {
			ignored = !rule.negate
		}
	}
	return ignored
}

func matchGitignorePattern(pattern, relSlash, base string) bool {
	if !strings.Contains(pattern, "/") {
		return matchGlobPattern(pattern, base, base) || matchGlobPattern(pattern, relSlash, base)
	}
	return matchGlobPattern(pattern, relSlash, base)
}

func isBinaryBytes(sample []byte) bool {
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	return bytes.IndexByte(sample, 0) >= 0
}

// GrepTool searches file contents using ripgrep (rg) when available, with a
// pure-Go fallback honoring .gitignore and default ignore directories.
type GrepTool struct {
	boundary *Boundary
}

// NewGrepTool creates a GrepTool bound to boundary.
func NewGrepTool(boundary *Boundary) *GrepTool {
	return &GrepTool{boundary: boundary}
}

func (t *GrepTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "grep",
		Description: "Search text or regex patterns across project files (uses ripgrep when available with a Go fallback), respecting .gitignore and default ignore lists.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"pattern": {"type": "string", "description": "Search pattern (regular expression or literal text)"},
				"path": {"type": "string", "description": "Optional subdirectory or file path within the project (default: project root)"},
				"glob": {"type": "string", "description": "Optional file glob filter, e.g. *.go"},
				"case_insensitive": {"type": "boolean", "description": "Case-insensitive matching (default false)"}
			},
			"required": ["pattern"]
		}`),
	}
}

type grepArgs struct {
	Pattern         string `json:"pattern"`
	Path            string `json:"path"`
	Glob            string `json:"glob"`
	CaseInsensitive bool   `json:"case_insensitive"`
}

func (t *GrepTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in grepArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for grep: %v", err)}, nil
	}
	if strings.TrimSpace(in.Pattern) == "" {
		return ExecResult{IsError: true, Output: "pattern must not be empty"}, nil
	}

	targetArg := in.Path
	if strings.TrimSpace(targetArg) == "" {
		targetArg = "."
	}
	canonical, relSlash, inside, err := t.boundary.Resolve(targetArg)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}
	if err := t.boundary.AuthorizeRead(ctx, sess, canonical, inside); err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	if inside && sess.getMode() != ModeAdmin {
		if rgPath, lookErr := exec.LookPath("rg"); lookErr == nil {
			out, truncated, rgErr := t.runRipgrep(ctx, rgPath, canonical, in)
			if rgErr == nil {
				return formatGrepResult(out, truncated, in.Pattern, relSlash), nil
			}
		}
	}

	matches, truncated, walkErr := t.walkGrep(ctx, canonical, in)
	if walkErr != nil {
		return ExecResult{IsError: true, Output: walkErr.Error()}, nil
	}
	return formatGrepResult(matches, truncated, in.Pattern, relSlash), nil
}

func (t *GrepTool) runRipgrep(ctx context.Context, rgPath, searchRoot string, in grepArgs) ([]string, bool, error) {
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmdArgs := []string{
		"--line-number",
		"--no-heading",
		"--color=never",
		"--max-count", "50",
	}
	if in.CaseInsensitive {
		cmdArgs = append(cmdArgs, "-i")
	}
	for ign := range defaultIgnoredNames {
		cmdArgs = append(cmdArgs, "--glob", "!"+ign, "--glob", "!"+ign+"/**")
	}
	if strings.TrimSpace(in.Glob) != "" {
		cmdArgs = append(cmdArgs, "--glob", strings.TrimSpace(in.Glob))
	}
	cmdArgs = append(cmdArgs, "--", in.Pattern, searchRoot)

	cmd := exec.CommandContext(runCtx, rgPath, cmdArgs...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return nil, false, nil
		}
		return nil, false, err
	}

	var lines []string
	truncated := false
	scanner := bufio.NewScanner(&stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, searchRoot+string(filepath.Separator)) {
			line = filepath.ToSlash(strings.TrimPrefix(line, searchRoot+string(filepath.Separator)))
		}
		if len(lines) >= maxGrepMatches {
			truncated = true
			break
		}
		lines = append(lines, line)
	}
	return lines, truncated, scanner.Err()
}

func (t *GrepTool) walkGrep(ctx context.Context, searchRoot string, in grepArgs) ([]string, bool, error) {
	expr := in.Pattern
	if in.CaseInsensitive {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, false, fmt.Errorf("invalid regex pattern: %w", err)
	}

	matcher := newIgnoreMatcher(t.boundary.Root())
	globFilter := strings.TrimSpace(in.Glob)
	var matches []string
	truncated := false

	walkErr := filepath.WalkDir(searchRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if truncated {
			return filepath.SkipAll
		}
		if p == searchRoot {
			return nil
		}

		relFromBoundary, err := filepath.Rel(t.boundary.Root(), p)
		relSlash := filepath.ToSlash(relFromBoundary)
		if err != nil || strings.HasPrefix(relSlash, "..") {
			relSlash = filepath.ToSlash(filepath.Base(p))
		}

		if d.IsDir() {
			if matcher.isIgnored(relSlash, true) {
				return filepath.SkipDir
			}
			return nil
		}
		if matcher.isIgnored(relSlash, false) {
			return nil
		}
		if globFilter != "" {
			if !matchGlobPattern(globFilter, relSlash, d.Name()) {
				return nil
			}
		}

		info, err := d.Info()
		if err != nil || info.Size() > maxSearchBytes {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil || isBinaryBytes(data) {
			return nil
		}

		relDisplay := relSlash
		if relTarget, rErr := filepath.Rel(searchRoot, p); rErr == nil && !strings.HasPrefix(filepath.ToSlash(relTarget), "..") {
			relDisplay = filepath.ToSlash(relTarget)
		}

		lines := strings.Split(string(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))), "\n")
		for idx, line := range lines {
			if re.MatchString(line) {
				if len(matches) >= maxGrepMatches {
					truncated = true
					return filepath.SkipAll
				}
				if len(line) > 500 {
					line = line[:497] + "..."
				}
				matches = append(matches, fmt.Sprintf("%s:%d:%s", relDisplay, idx+1, line))
			}
		}
		return nil
	})
	if walkErr != nil {
		return nil, false, walkErr
	}
	sort.Strings(matches)
	return matches, truncated, nil
}

func formatGrepResult(matches []string, truncated bool, pattern, scope string) ExecResult {
	if len(matches) == 0 {
		return ExecResult{
			Output:  fmt.Sprintf("No matches found for %q in %s", pattern, scope),
			Summary: fmt.Sprintf("Grep %q (0 matches)", pattern),
		}
	}
	var b strings.Builder
	for _, m := range matches {
		b.WriteString(m)
		b.WriteByte('\n')
	}
	if truncated {
		fmt.Fprintf(&b, "... [Results capped at %d matches; narrow path or glob to see more.]\n", maxGrepMatches)
	}
	return ExecResult{
		Output:  strings.TrimRight(b.String(), "\n"),
		Summary: fmt.Sprintf("Grep %q (%d matches)", pattern, len(matches)),
	}
}

// GlobTool finds matching files in the project while honoring .gitignore and
// default ignore directories.
type GlobTool struct {
	boundary *Boundary
}

// NewGlobTool creates a GlobTool bound to boundary.
func NewGlobTool(boundary *Boundary) *GlobTool {
	return &GlobTool{boundary: boundary}
}

func (t *GlobTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "glob",
		Description: "Find files matching a glob pattern (e.g. **/*.go or *.md) within the project, respecting .gitignore and default ignore lists.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"pattern": {"type": "string", "description": "Glob pattern such as *.go, internal/**/*.go, or **/*.test.ts"},
				"path": {"type": "string", "description": "Optional starting subdirectory within the project (default: project root)"}
			},
			"required": ["pattern"]
		}`),
	}
}

type globArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func (t *GlobTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in globArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for glob: %v", err)}, nil
	}
	pattern := strings.TrimSpace(in.Pattern)
	if pattern == "" {
		return ExecResult{IsError: true, Output: "pattern must not be empty"}, nil
	}

	startArg := in.Path
	if strings.TrimSpace(startArg) == "" {
		startArg = "."
	}
	canonical, relSlash, inside, err := t.boundary.Resolve(startArg)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}
	if err := t.boundary.AuthorizeRead(ctx, sess, canonical, inside); err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	matcher := newIgnoreMatcher(t.boundary.Root())
	normPat := strings.TrimPrefix(filepath.ToSlash(pattern), "./")

	var found []string
	truncated := false

	walkErr := filepath.WalkDir(canonical, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if truncated {
			return filepath.SkipAll
		}
		if p == canonical {
			return nil
		}

		relBoundary, err := filepath.Rel(t.boundary.Root(), p)
		relBoundarySlash := filepath.ToSlash(relBoundary)
		if err != nil || strings.HasPrefix(relBoundarySlash, "..") {
			relBoundarySlash = filepath.ToSlash(filepath.Base(p))
		}

		if d.IsDir() {
			if matcher.isIgnored(relBoundarySlash, true) {
				return filepath.SkipDir
			}
			return nil
		}
		if matcher.isIgnored(relBoundarySlash, false) {
			return nil
		}

		relStart, err := filepath.Rel(canonical, p)
		candidate := filepath.ToSlash(relStart)
		if err != nil || strings.HasPrefix(candidate, "..") {
			candidate = relBoundarySlash
		}

		if matchGlobPattern(normPat, candidate, d.Name()) {
			if len(found) >= maxGlobMatches {
				truncated = true
				return filepath.SkipAll
			}
			found = append(found, candidate)
		}
		return nil
	})
	if walkErr != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("glob %s: %v", pattern, walkErr)}, nil
	}

	sort.Strings(found)
	if len(found) == 0 {
		return ExecResult{
			Output:  fmt.Sprintf("No files matched %q in %s", pattern, relSlash),
			Summary: fmt.Sprintf("Glob %q (0 files)", pattern),
		}, nil
	}

	var b strings.Builder
	for _, f := range found {
		b.WriteString(f)
		b.WriteByte('\n')
	}
	if truncated {
		fmt.Fprintf(&b, "... [Results capped at %d files; refine pattern or path.]\n", maxGlobMatches)
	}
	return ExecResult{
		Output:  strings.TrimRight(b.String(), "\n"),
		Summary: fmt.Sprintf("Glob %q (%d files)", pattern, len(found)),
	}, nil
}

func matchGlobPattern(pattern, relPath, baseName string) bool {
	pattern = strings.TrimPrefix(filepath.ToSlash(pattern), "./")
	relPath = strings.TrimPrefix(filepath.ToSlash(relPath), "./")

	if !strings.Contains(pattern, "/") {
		ok, err := path.Match(pattern, baseName)
		return err == nil && ok
	}

	if strings.Contains(pattern, "**") {
		if strings.HasPrefix(pattern, "**/") {
			suffix := strings.TrimPrefix(pattern, "**/")
			if matchGlobPattern(suffix, relPath, baseName) {
				return true
			}
			parts := strings.Split(relPath, "/")
			for i := 1; i < len(parts); i++ {
				sub := strings.Join(parts[i:], "/")
				if matchGlobPattern(suffix, sub, baseName) {
					return true
				}
			}
			return false
		}

		if idx := strings.Index(pattern, "/**/"); idx >= 0 {
			prefix := pattern[:idx]
			suffix := pattern[idx+4:]
			pathParts := strings.Split(relPath, "/")
			for split := 1; split <= len(pathParts); split++ {
				left := strings.Join(pathParts[:split], "/")
				right := strings.Join(pathParts[split:], "/")
				if right == "" {
					continue
				}
				if matchGlobPattern(prefix, left, pathParts[split-1]) && matchGlobPattern(suffix, right, baseName) {
					return true
				}
			}
			return false
		}
	}

	ok, err := path.Match(pattern, relPath)
	return err == nil && ok
}

</file>

<file path="internal/tools/task.go">
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/apollo-cli/apollo/internal/provider"
)

const (
	// MaxSubagentDepth restricts sub-agents to a single level (no nested task calls).
	MaxSubagentDepth = 1
	// MaxSubagentIterations caps reasoning+tool loop iterations per sub-agent run.
	MaxSubagentIterations = 10
)

// SubagentMode defines the capability profile of a spawned sub-agent.
type SubagentMode string

const (
	SubagentExplore SubagentMode = "explore"
	SubagentWorker  SubagentMode = "worker"
)

func parseSubagentMode(raw string) (SubagentMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "explore":
		return SubagentExplore, nil
	case "worker":
		return SubagentWorker, nil
	default:
		return "", fmt.Errorf("invalid subagent mode %q: expected \"explore\" or \"worker\"", raw)
	}
}

// SubagentTurnRequest represents one model inference step inside a sub-agent.
type SubagentTurnRequest struct {
	Model        string
	SystemPrompt string
	Messages     []provider.Message
	Tools        []provider.ToolSpec
}

// SubagentTurnResponse contains the model's output for a single sub-agent step.
type SubagentTurnResponse struct {
	Text      string
	ToolCalls []provider.ToolCall
}

// SubagentRunner executes a single model turn for a sub-agent, optionally
// targeting a dedicated subagent_model.
type SubagentRunner interface {
	RunTurn(ctx context.Context, req SubagentTurnRequest) (SubagentTurnResponse, error)
}

// TaskToolConfig configures the isolated single-level sub-agent tool.
type TaskToolConfig struct {
	Registry      *Registry
	Runner        SubagentRunner
	DefaultModel  string
	SubagentModel string
}

// TaskTool spawns an isolated sub-agent (MaxDepth = 1, anti-recursion, max 10
// iterations) supporting parallel invocations and "explore" or "worker" modes.
type TaskTool struct {
	registry      *Registry
	runner        SubagentRunner
	defaultModel  string
	subagentModel string
}

// NewTaskTool constructs a TaskTool with safe defaults.
func NewTaskTool(cfg TaskToolConfig) *TaskTool {
	return &TaskTool{
		registry:      cfg.Registry,
		runner:        cfg.Runner,
		defaultModel:  strings.TrimSpace(cfg.DefaultModel),
		subagentModel: strings.TrimSpace(cfg.SubagentModel),
	}
}

func (t *TaskTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "task",
		Description: "Launch an isolated single-level sub-agent (max depth 1, anti-recursion, max 10 iterations) in \"explore\" (read-only) or \"worker\" (mutating with shared locks/snapshots/mode permissions) mode. Can be called in parallel for independent subtasks.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"prompt": {"type": "string", "description": "Focused task instructions for the sub-agent"},
				"mode": {"type": "string", "enum": ["explore", "worker"], "description": "Sub-agent mode: \"explore\" (read-only, default) or \"worker\" (allows edits/commands per active permission mode)"},
				"model": {"type": "string", "description": "Optional model override for this sub-agent"}
			},
			"required": ["prompt"]
		}`),
	}
}

type taskArgs struct {
	Prompt string `json:"prompt"`
	Mode   string `json:"mode"`
	Model  string `json:"model"`
}

func (t *TaskTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	if sess != nil && sess.Depth >= MaxSubagentDepth {
		return ExecResult{
			IsError: true,
			Output:  fmt.Sprintf("sub-agent recursion blocked: current depth %d reached MaxDepth %d", sess.Depth, MaxSubagentDepth),
		}, nil
	}

	var in taskArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for task: %v", err)}, nil
	}
	promptText := strings.TrimSpace(in.Prompt)
	if promptText == "" {
		return ExecResult{IsError: true, Output: "prompt must not be empty"}, nil
	}

	subMode, err := parseSubagentMode(in.Mode)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	if t.runner == nil {
		return ExecResult{IsError: true, Output: "sub-agent runner is not configured"}, nil
	}
	if t.registry == nil {
		return ExecResult{IsError: true, Output: "tool registry is not configured"}, nil
	}

	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = t.subagentModel
	}
	if model == "" {
		model = t.defaultModel
	}

	childSess := newChildSubagentContext(sess)
	allowedTools, allowedMap := t.selectSubagentTools(subMode)
	sysPrompt := buildSubagentSystemPrompt(subMode, sess)

	// Isolated conversation history per sub-agent invocation.
	msgs := []provider.Message{
		{Role: provider.RoleUser, Content: promptText},
	}

	for iter := 1; iter <= MaxSubagentIterations; iter++ {
		if err := ctx.Err(); err != nil {
			return ExecResult{
				IsError: true,
				Output:  fmt.Sprintf("sub-agent canceled at iteration %d: %v", iter, err),
				Summary: fmt.Sprintf("Task (%s) canceled", subMode),
			}, nil
		}

		resp, err := t.runner.RunTurn(ctx, SubagentTurnRequest{
			Model:        model,
			SystemPrompt: sysPrompt,
			Messages:     cloneMessages(msgs),
			Tools:        allowedTools,
		})
		if err != nil {
			return ExecResult{
				IsError: true,
				Output:  fmt.Sprintf("sub-agent failed at iteration %d: %v", iter, err),
				Summary: fmt.Sprintf("Task (%s) error", subMode),
			}, nil
		}

		if len(resp.ToolCalls) == 0 {
			finalText := strings.TrimSpace(resp.Text)
			if finalText == "" {
				finalText = "(sub-agent completed with no text output)"
			}
			return ExecResult{
				Output:  finalText,
				Summary: fmt.Sprintf("Task (%s, %d/%d iters)", subMode, iter, MaxSubagentIterations),
			}, nil
		}

		msgs = append(msgs, provider.Message{
			Role:      provider.RoleAssistant,
			Content:   resp.Text,
			ToolCalls: append([]provider.ToolCall(nil), resp.ToolCalls...),
		})

		results := t.executeToolCallsParallel(ctx, childSess, resp.ToolCalls, allowedMap)
		msgs = append(msgs, provider.Message{
			Role:        provider.RoleTool,
			ToolResults: results,
		})
	}

	return ExecResult{
		IsError: true,
		Output:  fmt.Sprintf("sub-agent reached maximum iteration limit (%d) without a final response", MaxSubagentIterations),
		Summary: fmt.Sprintf("Task (%s) max %d iters", subMode, MaxSubagentIterations),
	}, nil
}

func newChildSubagentContext(parent *SessionContext) *SessionContext {
	if parent == nil {
		return &SessionContext{
			Mode:   ModeNormal,
			Depth:  MaxSubagentDepth,
			reads:  make(map[string]FileReadState),
		}
	}
	return &SessionContext{
		SessionID: parent.SessionID,
		Turn:      parent.Turn,
		Mode:      parent.getMode(),
		Approve:   parent.Approve,
		Snapshots: parent.Snapshots,
		Depth:     parent.Depth + 1,
		reads:     make(map[string]FileReadState),
	}
}

func (t *TaskTool) selectSubagentTools(mode SubagentMode) ([]provider.ToolSpec, map[string]Tool) {
	specs := t.registry.Specs()
	allowed := make([]provider.ToolSpec, 0, len(specs))
	allowedMap := make(map[string]Tool, len(specs))

	for _, sp := range specs {
		// Anti-recursion: sub-agents can never invoke task.
		if sp.Name == "task" {
			continue
		}
		if mode == SubagentExplore && !isExploreAllowedTool(sp.Name) {
			continue
		}
		toolImpl, ok := t.registry.Get(sp.Name)
		if !ok {
			continue
		}
		allowed = append(allowed, sp)
		allowedMap[sp.Name] = toolImpl
	}
	return allowed, allowedMap
}

func isExploreAllowedTool(name string) bool {
	switch name {
	case "read_file", "grep", "glob", "load_skill":
		return true
	default:
		return false
	}
}

func buildSubagentSystemPrompt(mode SubagentMode, parent *SessionContext) string {
	activeMode := ModeNormal
	if parent != nil {
		activeMode = parent.getMode()
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "You are an isolated Apollo sub-agent running in %q mode (depth %d/%d, max %d iterations).\n",
		mode, MaxSubagentDepth, MaxSubagentDepth, MaxSubagentIterations)
	sb.WriteString("- You cannot spawn further sub-agents.\n")
	sb.WriteString("- Be concise, factual, and report exact file paths, findings, or edits.\n")
	if mode == SubagentExplore {
		sb.WriteString("- Explore mode is strictly read-only: inspect files/search and synthesize findings without modifying files or running mutating commands.\n")
	} else {
		fmt.Fprintf(&sb, "- Worker mode inherits parent permission mode %q; respect all path boundaries and approval rules.\n", activeMode)
	}
	return strings.TrimSpace(sb.String())
}

func (t *TaskTool) executeToolCallsParallel(
	ctx context.Context,
	childSess *SessionContext,
	calls []provider.ToolCall,
	allowedMap map[string]Tool,
) []provider.ToolResult {
	results := make([]provider.ToolResult, len(calls))
	var wg sync.WaitGroup

	for i, tc := range calls {
		wg.Add(1)
		go func(idx int, call provider.ToolCall) {
			defer wg.Done()
			if call.Name == "task" {
				results[idx] = provider.ToolResult{
					ToolCallID: call.ID,
					Name:       call.Name,
					Content:    "nested task calls are forbidden",
					IsError:    true,
				}
				return
			}
			toolImpl, ok := allowedMap[call.Name]
			if !ok {
				results[idx] = provider.ToolResult{
					ToolCallID: call.ID,
					Name:       call.Name,
					Content:    fmt.Sprintf("tool %q is not available in this sub-agent mode", call.Name),
					IsError:    true,
				}
				return
			}
			res, err := toolImpl.Execute(ctx, childSess, call.Arguments)
			if err != nil {
				results[idx] = provider.ToolResult{
					ToolCallID: call.ID,
					Name:       call.Name,
					Content:    fmt.Sprintf("tool error: %v", err),
					IsError:    true,
				}
				return
			}
			results[idx] = provider.ToolResult{
				ToolCallID: call.ID,
				Name:       call.Name,
				Content:    res.Output,
				IsError:    res.IsError,
			}
		}(i, tc)
	}

	wg.Wait()
	return results
}

func cloneMessages(in []provider.Message) []provider.Message {
	out := make([]provider.Message, len(in))
	for i, m := range in {
		cp := m
		if len(m.Thinking) > 0 {
			cp.Thinking = append([]provider.ThinkingBlock(nil), m.Thinking...)
		}
		if len(m.ToolCalls) > 0 {
			cp.ToolCalls = append([]provider.ToolCall(nil), m.ToolCalls...)
		}
		if len(m.ToolResults) > 0 {
			cp.ToolResults = append([]provider.ToolResult(nil), m.ToolResults...)
		}
		out[i] = cp
	}
	return out
}

</file>

<file path="internal/tools/task_test.go">
package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/apollo-cli/apollo/internal/provider"
)

type scriptedSubagentRunner struct {
	mu      sync.Mutex
	models  []string
	stepFn  func(ctx context.Context, callIndex int, req SubagentTurnRequest) (SubagentTurnResponse, error)
	counter int
}

func (r *scriptedSubagentRunner) RunTurn(ctx context.Context, req SubagentTurnRequest) (SubagentTurnResponse, error) {
	r.mu.Lock()
	r.counter++
	idx := r.counter
	r.models = append(r.models, req.Model)
	r.mu.Unlock()

	if r.stepFn == nil {
		return SubagentTurnResponse{Text: "done"}, nil
	}
	return r.stepFn(ctx, idx, req)
}

func TestSubagentExploreVsWorkerAndSharedLocksSnapshots(t *testing.T) {
	root, boundary, locks, store, sess := setupWorkspace(t)
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("initial line\n"), 0644); err != nil {
		t.Fatal(err)
	}

	runner := &scriptedSubagentRunner{
		stepFn: func(_ context.Context, idx int, req SubagentTurnRequest) (SubagentTurnResponse, error) {
			if idx == 1 {
				// Explore mode attempts a write_file call which must be filtered/blocked.
				return SubagentTurnResponse{
					ToolCalls: []provider.ToolCall{
						{
							ID:        "tc_1",
							Name:      "read_file",
							Arguments: json.RawMessage(`{"path":"note.txt"}`),
						},
						{
							ID:        "tc_2",
							Name:      "write_file",
							Arguments: json.RawMessage(`{"path":"blocked.txt","content":"nope"}`),
						},
					},
				}, nil
			}
			for _, m := range req.Messages {
				if m.Role == provider.RoleTool {
					for _, tr := range m.ToolResults {
						if tr.ToolCallID == "tc_2" && !tr.IsError {
							t.Errorf("expected write_file to be blocked in explore mode, got %+v", tr)
						}
					}
				}
			}
			return SubagentTurnResponse{Text: "explored note.txt read-only"}, nil
		},
	}

	reg, err := NewDefaultPhase5Registry(boundary, locks, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	taskTool := NewTaskTool(TaskToolConfig{
		Registry:      reg,
		Runner:        runner,
		DefaultModel:  "main-model",
		SubagentModel: "fast-subagent-model",
	})

	res, err := taskTool.Execute(context.Background(), sess, json.RawMessage(`{"prompt":"Inspect note.txt","mode":"explore"}`))
	if err != nil || res.IsError || !strings.Contains(res.Output, "explored note.txt read-only") {
		t.Fatalf("explore sub-agent failed: err=%v res=%+v", err, res)
	}
	if _, statErr := os.Stat(filepath.Join(root, "blocked.txt")); !os.IsNotExist(statErr) {
		t.Fatal("explore mode created blocked.txt on disk")
	}
	if len(runner.models) == 0 || runner.models[0] != "fast-subagent-model" {
		t.Fatalf("expected subagent_model used by default, got models=%v", runner.models)
	}

	// Worker mode edits note.txt and records a pre-edit snapshot in SQLite.
	workerRunner := &scriptedSubagentRunner{
		stepFn: func(_ context.Context, idx int, _ SubagentTurnRequest) (SubagentTurnResponse, error) {
			if idx == 1 {
				return SubagentTurnResponse{
					ToolCalls: []provider.ToolCall{
						{
							ID:        "w_1",
							Name:      "edit_file",
							Arguments: json.RawMessage(`{"path":"note.txt","old_string":"initial line","new_string":"updated by worker"}`),
						},
					},
				}, nil
			}
			return SubagentTurnResponse{Text: "worker updated note.txt"}, nil
		},
	}
	taskTool.runner = workerRunner

	wRes, err := taskTool.Execute(context.Background(), sess, json.RawMessage(`{"prompt":"Update note.txt","mode":"worker","model":"explicit-worker-model"}`))
	if err != nil || wRes.IsError {
		t.Fatalf("worker sub-agent failed: err=%v res=%+v", err, wRes)
	}
	updated, err := os.ReadFile(filepath.Join(root, "note.txt"))
	if err != nil || string(updated) != "updated by worker\n" {
		t.Fatalf("unexpected note.txt content: %q err=%v", string(updated), err)
	}
	snaps, err := store.Snapshots("s1", 1)
	if err != nil || len(snaps) != 1 || string(snaps[0].Content) != "initial line\n" {
		t.Fatalf("expected pre-edit snapshot saved for turn 1, got snaps=%+v err=%v", snaps, err)
	}
	if workerRunner.models[0] != "explicit-worker-model" {
		t.Fatalf("expected explicit model override in worker call, got %v", workerRunner.models)
	}
}

func TestSubagentAntiRecursionMaxIterationsAndParallelTasks(t *testing.T) {
	_, boundary, locks, _, sess := setupWorkspace(t)
	reg, err := NewDefaultPhase5Registry(boundary, locks, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// 1. Anti-recursion: session at MaxSubagentDepth must reject nested task call.
	deepSess := NewSessionContext("s1", 1, ModeYOLO, nil, nil)
	deepSess.Depth = MaxSubagentDepth
	runner := &scriptedSubagentRunner{}
	taskTool := NewTaskTool(TaskToolConfig{Registry: reg, Runner: runner, DefaultModel: "m1"})
	if err := reg.Register(taskTool); err != nil {
		t.Fatal(err)
	}

	recRes, err := taskTool.Execute(context.Background(), deepSess, json.RawMessage(`{"prompt":"nested"}`))
	if err != nil || !recRes.IsError || !strings.Contains(recRes.Output, "recursion blocked") {
		t.Fatalf("expected recursion blocked, got err=%v res=%+v", err, recRes)
	}

	// 2. Max iterations cap (10): runner always requests a read_file call.
	var iterCalls atomic.Int32
	loopRunner := &scriptedSubagentRunner{
		stepFn: func(_ context.Context, _ int, _ SubagentTurnRequest) (SubagentTurnResponse, error) {
			iterCalls.Add(1)
			return SubagentTurnResponse{
				ToolCalls: []provider.ToolCall{
					{ID: "c1", Name: "glob", Arguments: json.RawMessage(`{"pattern":"*.go"}`)},
				},
			}, nil
		},
	}
	taskTool.runner = loopRunner
	maxRes, err := taskTool.Execute(context.Background(), sess, json.RawMessage(`{"prompt":"loop forever"}`))
	if err != nil || !maxRes.IsError || !strings.Contains(maxRes.Output, "maximum iteration limit (10)") {
		t.Fatalf("expected max 10 iteration failure, got err=%v res=%+v", err, maxRes)
	}
	if iterCalls.Load() != MaxSubagentIterations {
		t.Fatalf("expected exactly %d runner calls, got %d", MaxSubagentIterations, iterCalls.Load())
	}

	// 3. Parallel invocation of multiple sub-agents concurrently.
	parallelRunner := &scriptedSubagentRunner{
		stepFn: func(_ context.Context, _ int, req SubagentTurnRequest) (SubagentTurnResponse, error) {
			return SubagentTurnResponse{Text: "echo:" + req.Messages[0].Content}, nil
		},
	}
	taskTool.runner = parallelRunner

	var wg sync.WaitGroup
	outCh := make(chan ExecResult, 4)
	for i := 1; i <= 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res, _ := taskTool.Execute(context.Background(), sess, json.RawMessage(`{"prompt":"job"}`))
			outCh <- res
		}(i)
	}
	wg.Wait()
	close(outCh)

	for r := range outCh {
		if r.IsError || r.Output != "echo:job" {
			t.Fatalf("parallel sub-agent failed: %+v", r)
		}
	}
}

</file>

<file path="internal/tools/tools_test.go">
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/db"
)

func setupWorkspace(t *testing.T) (string, *Boundary, *FileLockMap, *db.Store, *SessionContext) {
	t.Helper()
	root := t.TempDir()
	boundary, err := NewBoundary(root)
	if err != nil {
		t.Fatal(err)
	}
	locks := NewFileLockMap()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.CreateSession("s1", "test"); err != nil {
		t.Fatal(err)
	}
	sess := NewSessionContext("s1", 1, ModeYOLO, nil, store)
	return root, boundary, locks, store, sess
}

func TestReadFileTruncationAndDedup(t *testing.T) {
	root, boundary, locks, _, sess := setupWorkspace(t)
	var b strings.Builder
	for i := 1; i <= 520; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	target := filepath.Join(root, "big.txt")
	if err := os.WriteFile(target, []byte(b.String()), 0644); err != nil {
		t.Fatal(err)
	}

	tool := NewReadFileTool(boundary, locks)
	res, err := tool.Execute(context.Background(), sess, json.RawMessage(`{"path":"big.txt"}`))
	if err != nil || res.IsError {
		t.Fatalf("unexpected error: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Output, "1 | line 1") ||
		!strings.Contains(res.Output, "500 | line 500") ||
		!strings.Contains(res.Output, "Smart truncation") ||
		strings.Contains(res.Output, "501 | line 501") {
		t.Fatalf("unexpected truncated output:\n%s", res.Output)
	}

	// Identical repeated read must be deduplicated
	res2, err := tool.Execute(context.Background(), sess, json.RawMessage(`{"path":"big.txt"}`))
	if err != nil || res2.IsError {
		t.Fatalf("unexpected error on second read: err=%v res=%+v", err, res2)
	}
	if !strings.Contains(res2.Output, "Deduplicated read") {
		t.Fatalf("expected deduplicated read notice, got: %s", res2.Output)
	}

	// Offset beyond 500 reads remaining lines
	res3, err := tool.Execute(context.Background(), sess, json.RawMessage(`{"path":"big.txt","offset":501,"limit":50}`))
	if err != nil || res3.IsError {
		t.Fatalf("unexpected error on offset read: err=%v res=%+v", err, res3)
	}
	if !strings.Contains(res3.Output, "501 | line 501") || !strings.Contains(res3.Output, "520 | line 520") {
		t.Fatalf("unexpected tail lines:\n%s", res3.Output)
	}
}

func TestWriteAndEditFileWithSnapshotAndDiff(t *testing.T) {
	root, boundary, locks, store, sess := setupWorkspace(t)
	writeTool := NewWriteFileTool(boundary, locks)
	editTool := NewEditFileTool(boundary, locks)

	// Write new file (snapshot records Exists=false)
	wRes, err := writeTool.Execute(context.Background(), sess, json.RawMessage(`{"path":"app.go","content":"package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"}`))
	if err != nil || wRes.IsError {
		t.Fatalf("write failed: err=%v res=%+v", err, wRes)
	}

	// Edit with non-unique match must fail
	if err := os.WriteFile(filepath.Join(root, "dup.txt"), []byte("foo\nbar\nfoo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	dupRes, err := editTool.Execute(context.Background(), sess, json.RawMessage(`{"path":"dup.txt","old_string":"foo","new_string":"baz"}`))
	if err != nil || !dupRes.IsError || !strings.Contains(dupRes.Output, "matched 2 times") {
		t.Fatalf("expected unique match failure, got err=%v res=%+v", err, dupRes)
	}

	// Edit app.go uniquely
	eRes, err := editTool.Execute(context.Background(), sess, json.RawMessage(`{"path":"app.go","old_string":"println(\"hi\")","new_string":"println(\"apollo\")"}`))
	if err != nil || eRes.IsError {
		t.Fatalf("edit failed: err=%v res=%+v", err, eRes)
	}
	if !strings.Contains(eRes.Diff, "--- a/app.go") ||
		!strings.Contains(eRes.Diff, "+++ b/app.go") ||
		!strings.Contains(eRes.Diff, "-	println(\"hi\")") ||
		!strings.Contains(eRes.Diff, "+	println(\"apollo\")") {
		t.Fatalf("unexpected unified diff:\n%s", eRes.Diff)
	}

	// First snapshot for turn 1 must remain Exists=false (original pre-write state)
	snaps, err := store.Snapshots("s1", 1)
	if err != nil || len(snaps) != 1 || snaps[0].Path != "app.go" || snaps[0].Exists {
		t.Fatalf("unexpected snapshots: %+v err=%v", snaps, err)
	}
}

func TestConcurrentEditsWithPerFileMutex(t *testing.T) {
	root, boundary, locks, _, sess := setupWorkspace(t)
	var content strings.Builder
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&content, "TOKEN_%d\n", i)
	}
	target := filepath.Join(root, "concurrent.txt")
	if err := os.WriteFile(target, []byte(content.String()), 0644); err != nil {
		t.Fatal(err)
	}

	editTool := NewEditFileTool(boundary, locks)
	var wg sync.WaitGroup
	errs := make(chan string, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			args := fmt.Sprintf(`{"path":"concurrent.txt","old_string":"TOKEN_%d","new_string":"DONE_%d"}`, idx, idx)
			res, err := editTool.Execute(context.Background(), sess, json.RawMessage(args))
			if err != nil {
				errs <- err.Error()
			} else if res.IsError {
				errs <- res.Output
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("concurrent edit failed: %s", e)
	}

	finalData, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		if !strings.Contains(string(finalData), fmt.Sprintf("DONE_%d", i)) {
			t.Fatalf("missing DONE_%d in concurrent output:\n%s", i, string(finalData))
		}
	}
}

func TestPermissionModesAndBoundary(t *testing.T) {
	root, boundary, locks, _, _ := setupWorkspace(t)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("outside"), 0644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(root, "escape.txt")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Fatal(err)
	}

	writeTool := NewWriteFileTool(boundary, locks)

	// Plan mode blocks normal files but allows .apollo/plan.md
	planSess := NewSessionContext("s1", 1, ModePlan, nil, nil)
	if res, _ := writeTool.Execute(context.Background(), planSess, json.RawMessage(`{"path":"main.go","content":"x"}`)); !res.IsError {
		t.Fatal("plan mode must block writing main.go")
	}
	if res, _ := writeTool.Execute(context.Background(), planSess, json.RawMessage(`{"path":".apollo/plan.md","content":"# Plan"}`)); res.IsError {
		t.Fatalf("plan mode should allow .apollo/plan.md, got %s", res.Output)
	}

	// Normal mode requires approval
	var asked bool
	normalSess := NewSessionContext("s1", 1, ModeNormal, func(_ context.Context, req ApprovalRequest) (bool, error) {
		asked = true
		return false, nil
	}, nil)
	if res, _ := writeTool.Execute(context.Background(), normalSess, json.RawMessage(`{"path":"a.txt","content":"1"}`)); !res.IsError || !asked {
		t.Fatalf("normal mode must request approval and honor denial: asked=%v res=%+v", asked, res)
	}

	// YOLO mode blocks symlink escaping outside project root without approval
	yoloSess := NewSessionContext("s1", 1, ModeYOLO, nil, nil)
	if res, _ := writeTool.Execute(context.Background(), yoloSess, json.RawMessage(`{"path":"escape.txt","content":"bad"}`)); !res.IsError {
		t.Fatal("YOLO mode must require approval for symlink outside project root")
	}

	// Admin mode allows writing outside project root
	adminSess := NewSessionContext("s1", 1, ModeAdmin, nil, nil)
	if res, _ := writeTool.Execute(context.Background(), adminSess, json.RawMessage(`{"path":"escape.txt","content":"ok"}`)); res.IsError {
		t.Fatalf("admin mode should permit outside write, got %s", res.Output)
	}
}

func TestGrepGlobAndLoadSkill(t *testing.T) {
	root, boundary, locks, _, sess := setupWorkspace(t)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored.log\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "node_modules", "pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "node_modules", "pkg", "a.js"), []byte("NEEDLE"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ignored.log"), []byte("NEEDLE"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin.dat"), []byte{0, 1, 2, 'N', 'E', 'E', 'D', 'L', 'E'}, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pkg", "service.go"), []byte("package pkg\n// NEEDLE here\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Test fallback glob
	globTool := NewGlobTool(boundary)
	gRes, err := globTool.Execute(context.Background(), sess, json.RawMessage(`{"pattern":"**/*.go"}`))
	if err != nil || gRes.IsError || !strings.Contains(gRes.Output, "pkg/service.go") {
		t.Fatalf("unexpected glob result: err=%v res=%+v", err, gRes)
	}

	// Test grep pure-Go walk ignores node_modules, .gitignore, and binary files
	grepTool := NewGrepTool(boundary)
	matches, _, err := grepTool.walkGrep(context.Background(), boundary.Root(), grepArgs{Pattern: "NEEDLE"})
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || !strings.Contains(matches[0], "pkg/service.go:2:") {
		t.Fatalf("unexpected grep matches: %v", matches)
	}

	// Test load_skill
	globalDir := t.TempDir()
	skillDir := filepath.Join(globalDir, "skills", "deploy")
	if err := os.MkdirAll(skillDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: deploy\ndescription: Deploy guide\n---\nRun make install."), 0644); err != nil {
		t.Fatal(err)
	}

	reg, err := NewDefaultPhase4Registry(boundary, locks, globalDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.Specs()) != 6 {
		t.Fatalf("expected 6 phase 4 tools registered, got %d", len(reg.Specs()))
	}
	skTool, ok := reg.Get("load_skill")
	if !ok {
		t.Fatal("load_skill not registered")
	}
	skRes, err := skTool.Execute(context.Background(), sess, json.RawMessage(`{"name":"deploy"}`))
	if err != nil || skRes.IsError || !strings.Contains(skRes.Output, "Run make install.") {
		t.Fatalf("unexpected load_skill result: err=%v res=%+v", err, skRes)
	}
}

func TestBashTruncationTimeoutAndProcessGroup(t *testing.T) {
	_, boundary, locks, _, sess := setupWorkspace(t)
	bashTool := NewBashTool(boundary)

	// Head+tail truncation when output > 300 lines
	cmdArgs := `{"command":"i=1; while [ $i -le 360 ]; do echo LINE_$i; i=$((i+1)); done"}`
	res, err := bashTool.Execute(context.Background(), sess, json.RawMessage(cmdArgs))
	if err != nil || res.IsError {
		t.Fatalf("bash output test failed: err=%v res=%+v", err, res)
	}
	if !strings.Contains(res.Output, "LINE_1") ||
		!strings.Contains(res.Output, "LINE_150") ||
		!strings.Contains(res.Output, "LINE_211") ||
		!strings.Contains(res.Output, "LINE_360") ||
		!strings.Contains(res.Output, "60 lines truncated via head+tail") {
		t.Fatalf("unexpected head+tail truncation output:\n%s", res.Output)
	}
	if strings.Contains(res.Output, "LINE_180") {
		t.Fatalf("middle line should have been truncated:\n%s", res.Output)
	}

	// Timeout + process group cleanup so background child process does not hang
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	rawReq, err := json.Marshal(bashArgs{
		Command:    fmt.Sprintf("(sleep 30 & echo $! > %q; wait)", pidFile),
		TimeoutSec: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	tRes, err := bashTool.Execute(context.Background(), sess, rawReq)
	elapsed := time.Since(start)
	if err != nil || !tRes.IsError || !strings.Contains(tRes.Output, "timed out after 1s") {
		t.Fatalf("expected timeout error, got err=%v res=%+v", err, tRes)
	}
	if elapsed > 4*time.Second {
		t.Fatalf("timeout took too long (%v); process group may not have been killed", elapsed)
	}

	// Verify child PID is dead after process group SIGKILL
	pidBytes, readErr := os.ReadFile(pidFile)
	if readErr == nil {
		var childPID int
		if _, scanErr := fmt.Sscanf(strings.TrimSpace(string(pidBytes)), "%d", &childPID); scanErr == nil && childPID > 1 {
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if _, statErr := os.Stat(fmt.Sprintf("/proc/%d", childPID)); os.IsNotExist(statErr) {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if _, statErr := os.Stat(fmt.Sprintf("/proc/%d", childPID)); !os.IsNotExist(statErr) {
				t.Fatalf("background child process %d survived process group kill", childPID)
			}
		}
	}

	// Verify Phase 5 default registry registers 7 tools including bash
	reg5, err := NewDefaultPhase5Registry(boundary, locks, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(reg5.Specs()) != 7 {
		t.Fatalf("expected 7 phase 5 tools, got %d", len(reg5.Specs()))
	}
}

func TestBashFourModeGuardrails(t *testing.T) {
	_, boundary, _, _, _ := setupWorkspace(t)
	outsideDir := t.TempDir()
	bashTool := NewBashTool(boundary)

	// Plan mode: safe read-only allowed, mutating or outside blocked
	planSess := NewSessionContext("s1", 1, ModePlan, nil, nil)
	if res, _ := bashTool.Execute(context.Background(), planSess, json.RawMessage(`{"command":"pwd"}`)); res.IsError {
		t.Fatalf("expected read-only command allowed in plan mode, got %s", res.Output)
	}
	if res, _ := bashTool.Execute(context.Background(), planSess, json.RawMessage(`{"command":"touch newfile.txt"}`)); !res.IsError {
		t.Fatal("expected mutating command blocked in plan mode")
	}
	if res, _ := bashTool.Execute(context.Background(), planSess, json.RawMessage(fmt.Sprintf(`{"command":"ls","workdir":%q}`, outsideDir))); !res.IsError {
		t.Fatal("expected outside workdir blocked in plan mode")
	}

	// Normal mode: prompts every command
	var normalPrompts int
	normalSess := NewSessionContext("s1", 1, ModeNormal, func(_ context.Context, req ApprovalRequest) (bool, error) {
		normalPrompts++
		return true, nil
	}, nil)
	if res, _ := bashTool.Execute(context.Background(), normalSess, json.RawMessage(`{"command":"echo ok"}`)); res.IsError || normalPrompts != 1 {
		t.Fatalf("expected normal mode to prompt once and succeed, prompts=%d res=%+v", normalPrompts, res)
	}

	// YOLO mode: auto-allows normal commands in project, prompts on delete or outside workdir, blocks fatal commands
	var yoloPrompts int
	var lastDestructive bool
	yoloSess := NewSessionContext("s1", 1, ModeYOLO, func(_ context.Context, req ApprovalRequest) (bool, error) {
		yoloPrompts++
		lastDestructive = req.Destructive
		return false, nil
	}, nil)
	if res, _ := bashTool.Execute(context.Background(), yoloSess, json.RawMessage(`{"command":"echo yolo"}`)); res.IsError || yoloPrompts != 0 {
		t.Fatalf("expected non-destructive command auto-allowed in YOLO, prompts=%d res=%+v", yoloPrompts, res)
	}
	if res, _ := bashTool.Execute(context.Background(), yoloSess, json.RawMessage(`{"command":"rm -f temp.txt"}`)); !res.IsError || yoloPrompts != 1 || !lastDestructive {
		t.Fatalf("expected delete command in YOLO to prompt with Destructive=true, prompts=%d dest=%v res=%+v", yoloPrompts, lastDestructive, res)
	}
	if res, _ := bashTool.Execute(context.Background(), yoloSess, json.RawMessage(`{"command":"find . -name 'tmp*' -type f -delete   "}`)); !res.IsError || yoloPrompts != 2 || !lastDestructive {
		t.Fatalf("expected find -delete command in YOLO to prompt with Destructive=true, prompts=%d dest=%v res=%+v", yoloPrompts, lastDestructive, res)
	}
	if res, _ := bashTool.Execute(context.Background(), yoloSess, json.RawMessage(`{"command":"sudo ls"}`)); !res.IsError {
		t.Fatal("expected fatal command blocked in YOLO mode")
	}
	if res, _ := bashTool.Execute(context.Background(), yoloSess, json.RawMessage(fmt.Sprintf(`{"command":"pwd","workdir":%q}`, outsideDir))); !res.IsError || yoloPrompts != 3 {
		t.Fatalf("expected outside workdir in YOLO to prompt, prompts=%d res=%+v", yoloPrompts, res)
	}

	// Admin mode: bypasses outside workdir & delete confirmation
	adminSess := NewSessionContext("s1", 1, ModeAdmin, nil, nil)
	if res, _ := bashTool.Execute(context.Background(), adminSess, json.RawMessage(fmt.Sprintf(`{"command":"pwd","workdir":%q}`, outsideDir))); res.IsError {
		t.Fatalf("expected admin mode to allow outside workdir, got %s", res.Output)
	}
}

</file>

<file path="internal/tools/types.go">
// Package tools implements Apollo's file, search, skill, execution, and
// sub-agent tools along with project-root boundary checks, per-file locking,
// and mode permissions.
package tools

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
)

// PermissionMode controls how tools execute and when user confirmation is required.
type PermissionMode string

const (
	ModePlan   PermissionMode = "plan"
	ModeNormal PermissionMode = "normal"
	ModeYOLO   PermissionMode = "yolo"
	ModeAdmin  PermissionMode = "admin"
)

// ParsePermissionMode normalizes user input into a valid PermissionMode.
func ParsePermissionMode(raw string) (PermissionMode, bool) {
	switch raw {
	case "plan", "Plan", "PLAN":
		return ModePlan, true
	case "normal", "Normal", "NORMAL":
		return ModeNormal, true
	case "yolo", "Yolo", "YOLO":
		return ModeYOLO, true
	case "admin", "Admin", "ADMIN":
		return ModeAdmin, true
	default:
		return "", false
	}
}

// ApprovalRequest describes an action that requires explicit user confirmation.
type ApprovalRequest struct {
	Mode        PermissionMode
	ToolName    string
	Path        string
	Summary     string
	Destructive bool
}

// ApprovalFunc prompts the user (for example in TUI or CLI) and returns true
// when the operation is approved. A nil ApprovalFunc defaults to denial for safety.
type ApprovalFunc func(ctx context.Context, req ApprovalRequest) (bool, error)

// SnapshotRecorder records pre-modification file state for a session turn so
// /undo can roll back all file mutations in that turn atomically.
type SnapshotRecorder interface {
	SaveSnapshot(snap db.Snapshot) error
}

// FileReadState tracks the last-read fingerprint of a file range so repeated
// identical reads within a session can return a compact deduplicated notice.
type FileReadState struct {
	ModTimeNano int64
	Size        int64
	Digest      [32]byte
	Offset      int
	Limit       int
	LineCount   int
}

// SessionContext holds per-session execution state shared across tool calls.
type SessionContext struct {
	SessionID string
	Turn      int64
	Mode      PermissionMode
	Approve   ApprovalFunc
	Snapshots SnapshotRecorder
	Depth     int

	mu    sync.RWMutex
	reads map[string]FileReadState
}

// NewSessionContext initializes a thread-safe per-session tool context.
func NewSessionContext(sessionID string, turn int64, mode PermissionMode, approve ApprovalFunc, snapshots SnapshotRecorder) *SessionContext {
	if mode == "" {
		mode = ModeNormal
	}
	return &SessionContext{
		SessionID: sessionID,
		Turn:      turn,
		Mode:      mode,
		Approve:   approve,
		Snapshots: snapshots,
		Depth:     0,
		reads:     make(map[string]FileReadState),
	}
}

func (s *SessionContext) getMode() PermissionMode {
	if s == nil {
		return ModeNormal
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Mode == "" {
		return ModeNormal
	}
	return s.Mode
}

// SetMode updates the active permission mode safely.
func (s *SessionContext) SetMode(mode PermissionMode) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.Mode = mode
	s.mu.Unlock()
}

func (s *SessionContext) getReadState(key string) (FileReadState, bool) {
	if s == nil {
		return FileReadState{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	st, ok := s.reads[key]
	return st, ok
}

func (s *SessionContext) setReadState(key string, st FileReadState) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.reads[key] = st
	s.mu.Unlock()
}

func (s *SessionContext) invalidatePath(canonicalPath string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := canonicalPath + "\x00"
	for k := range s.reads {
		if k == canonicalPath || len(k) > len(prefix) && k[:len(prefix)] == prefix {
			delete(s.reads, k)
		}
	}
}

// FileLockMap provides per-path mutexes so concurrent tool calls touching the
// same file are serialized cleanly without blocking unrelated files.
type FileLockMap struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// NewFileLockMap creates an empty per-file lock registry.
func NewFileLockMap() *FileLockMap {
	return &FileLockMap{locks: make(map[string]*sync.Mutex)}
}

// Lock acquires the mutex for canonicalPath and returns an unlock function.
func (m *FileLockMap) Lock(canonicalPath string) func() {
	m.mu.Lock()
	lk, ok := m.locks[canonicalPath]
	if !ok {
		lk = &sync.Mutex{}
		m.locks[canonicalPath] = lk
	}
	m.mu.Unlock()

	lk.Lock()
	return lk.Unlock
}

// Tool defines an executable tool exposed to the agent and TUI.
type Tool interface {
	Spec() provider.ToolSpec
	Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error)
}

// ExecResult contains structured output for the model and human/TUI display.
type ExecResult struct {
	Output      string
	Summary     string
	Diff        string
	IsError     bool
	MutatedPath string
}

</file>

<file path="internal/tools/write_file.go">
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/apollo-cli/apollo/internal/provider"
)

// WriteFileTool creates or overwrites a file atomically while recording a
// pre-mutation snapshot for /undo and enforcing permission modes.
type WriteFileTool struct {
	boundary *Boundary
	locks    *FileLockMap
}

// NewWriteFileTool creates a WriteFileTool bound to boundary and locks.
func NewWriteFileTool(boundary *Boundary, locks *FileLockMap) *WriteFileTool {
	return &WriteFileTool{
		boundary: boundary,
		locks:    locks,
	}
}

func (t *WriteFileTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "write_file",
		Description: "Write full content to a file atomically (temp file + rename), recording a pre-edit snapshot in SQLite for /undo.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"path": {"type": "string", "description": "Target file path relative to project root or absolute path"},
				"content": {"type": "string", "description": "Complete content to write to the file"}
			},
			"required": ["path", "content"]
		}`),
	}
}

type writeFileArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (t *WriteFileTool) Execute(ctx context.Context, sess *SessionContext, args json.RawMessage) (ExecResult, error) {
	var in writeFileArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("invalid arguments for write_file: %v", err)}, nil
	}

	canonical, relSlash, inside, err := t.boundary.Resolve(in.Path)
	if err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}
	if err := t.boundary.AuthorizeWrite(ctx, sess, "write_file", canonical, relSlash, inside); err != nil {
		return ExecResult{IsError: true, Output: err.Error()}, nil
	}

	unlock := t.locks.Lock(canonical)
	defer unlock()

	perm := os.FileMode(0644)
	if info, statErr := os.Stat(canonical); statErr == nil {
		if info.IsDir() {
			return ExecResult{IsError: true, Output: fmt.Sprintf("cannot overwrite directory %s with write_file", relSlash)}, nil
		}
		perm = info.Mode().Perm()
	} else if !os.IsNotExist(statErr) {
		return ExecResult{IsError: true, Output: fmt.Sprintf("stat %s: %v", relSlash, statErr)}, nil
	}

	if err := t.boundary.RecordSnapshot(sess, canonical); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("record snapshot for %s: %v", relSlash, err)}, nil
	}

	data := []byte(in.Content)
	if err := AtomicWriteFile(canonical, data, perm); err != nil {
		return ExecResult{IsError: true, Output: fmt.Sprintf("write_file %s: %v", relSlash, err)}, nil
	}

	sess.invalidatePath(canonical)

	return ExecResult{
		Output:      fmt.Sprintf("Wrote %d bytes to %s", len(data), relSlash),
		Summary:     fmt.Sprintf("Wrote %s (%dB)", relSlash, len(data)),
		MutatedPath: canonical,
	}, nil
}

</file>

<file path="internal/tui/autocomplete.go">
package tui

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

var tuiIgnoredDirs = map[string]bool{
	".git":         true,
	".apollo":      true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	"target":       true,
	".next":        true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
}

// DefaultSlashCommands returns the built-in slash commands for / autocomplete.
func DefaultSlashCommands() []SlashCommandMeta {
	return []SlashCommandMeta{
		{Name: "/mode", Usage: "/mode [plan|normal|yolo|admin]", Description: "Switch or pick permission mode"},
		{Name: "/model", Usage: "/model", Description: "Pick active provider and model"},
		{Name: "/think", Usage: "/think [level]", Description: "Pick or set auto-detected thinking level"},
		{Name: "/compact", Usage: "/compact", Description: "Compact conversation context now"},
		{Name: "/usage", Usage: "/usage", Description: "Show session token usage breakdown"},
		{Name: "/undo", Usage: "/undo [list|<turn>]", Description: "Undo file edits from a turn"},
		{Name: "/pin", Usage: "/pin <note> | /pin list | /pin clear", Description: "Manage pinned session instructions"},
		{Name: "/init", Usage: "/init", Description: "Generate project AGENT.md"},
		{Name: "/skills", Usage: "/skills", Description: "List available SKILL.md skills"},
		{Name: "/setup", Usage: "/setup", Description: "Configure provider and API settings"},
		{Name: "/sessions", Usage: "/sessions", Description: "Resume a saved SQLite session"},
		{Name: "/new", Usage: "/new", Description: "Start a fresh session (alias /clear)"},
		{Name: "/clear", Usage: "/clear", Description: "Start a fresh session (alias /new)"},
		{Name: "/export", Usage: "/export [path]", Description: "Export session transcript"},
		{Name: "/help", Usage: "/help", Description: "Show keyboard shortcuts and commands"},
	}
}

// CollectProjectFiles walks projectRoot deterministically up to 3 directory
// levels (skipping ignored/hidden dirs) for fast @file autocomplete.
func CollectProjectFiles(projectRoot string, maxFiles int) []string {
	root := strings.TrimSpace(projectRoot)
	if root == "" {
		return nil
	}
	if maxFiles <= 0 {
		maxFiles = 200
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil
	}
	if evalRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = evalRoot
	}

	var files []string
	_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == absRoot {
			return nil
		}
		if len(files) >= maxFiles {
			return filepath.SkipAll
		}

		rel, err := filepath.Rel(absRoot, p)
		if err != nil {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		depth := len(parts)

		if d.IsDir() {
			if tuiIgnoredDirs[d.Name()] || (strings.HasPrefix(d.Name(), ".") && d.Name() != ".github") {
				return filepath.SkipDir
			}
			if depth > 3 {
				return filepath.SkipDir
			}
			return nil
		}
		if depth > 4 {
			return nil
		}

		files = append(files, filepath.ToSlash(rel))
		return nil
	})

	sort.Strings(files)
	return files
}

// DetectAutocomplete inspects the current input text and cursor byte offset to
// determine if @file or /command completion should appear, along with the token
// span to replace when accepted.
func DetectAutocomplete(input string, cursorPos int, files []string, commands []SlashCommandMeta, limit int) (
	kind AutocompleteKind,
	candidates []AutocompleteCandidate,
	replaceStart int,
	replaceEnd int,
) {
	if limit <= 0 {
		limit = 8
	}
	if cursorPos < 0 {
		cursorPos = 0
	}
	if cursorPos > len(input) {
		cursorPos = len(input)
	}

	prefix := input[:cursorPos]

	// Check slash command at start of input (or after newline).
	lineStart := strings.LastIndexByte(prefix, '\n')
	if lineStart < 0 {
		lineStart = 0
	} else {
		lineStart++
	}
	linePrefix := prefix[lineStart:]
	trimmedLine := strings.TrimLeft(linePrefix, " \t")
	leadingSpaces := len(linePrefix) - len(trimmedLine)

	if strings.HasPrefix(trimmedLine, "/") && !strings.ContainsAny(trimmedLine, " \t") {
		query := strings.ToLower(trimmedLine)
		var matches []AutocompleteCandidate
		for _, cmd := range commands {
			nameLower := strings.ToLower(cmd.Name)
			if query == "/" || strings.HasPrefix(nameLower, query) || strings.Contains(nameLower, strings.TrimPrefix(query, "/")) {
				matches = append(matches, AutocompleteCandidate{
					Kind:        AutocompleteCommand,
					Value:       cmd.Name,
					Display:     cmd.Name,
					Description: cmd.Description,
				})
				if len(matches) >= limit {
					break
				}
			}
		}
		if len(matches) > 0 {
			return AutocompleteCommand, matches, lineStart + leadingSpaces, cursorPos
		}
		return AutocompleteNone, nil, 0, 0
	}

	// Check @file token immediately before cursor.
	tokenStart := cursorPos
	for tokenStart > 0 {
		ch := prefix[tokenStart-1]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			break
		}
		tokenStart--
	}
	token := prefix[tokenStart:cursorPos]
	if strings.HasPrefix(token, "@") {
		query := strings.ToLower(strings.TrimPrefix(token, "@"))
		var prefixMatches, substringMatches []AutocompleteCandidate
		for _, f := range files {
			fLower := strings.ToLower(f)
			baseLower := strings.ToLower(filepath.Base(f))
			cand := AutocompleteCandidate{
				Kind:        AutocompleteFile,
				Value:       f,
				Display:     "@" + f,
				Description: "project file",
			}
			switch {
			case query == "" || strings.HasPrefix(fLower, query) || strings.HasPrefix(baseLower, query):
				prefixMatches = append(prefixMatches, cand)
			case strings.Contains(fLower, query):
				substringMatches = append(substringMatches, cand)
			}
		}
		combined := append(prefixMatches, substringMatches...)
		if len(combined) > limit {
			combined = combined[:limit]
		}
		if len(combined) > 0 {
			return AutocompleteFile, combined, tokenStart, cursorPos
		}
	}

	return AutocompleteNone, nil, 0, 0
}

// ApplyAutocomplete replaces [start:end] in input with the selected candidate
// and returns the updated text and new cursor position.
func ApplyAutocomplete(input string, start, end int, cand AutocompleteCandidate) (string, int) {
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if end > len(input) {
		end = len(input)
	}

	var insertion string
	switch cand.Kind {
	case AutocompleteCommand:
		insertion = cand.Value + " "
	case AutocompleteFile:
		insertion = "@" + cand.Value + " "
	default:
		insertion = cand.Value
	}

	updated := input[:start] + insertion + input[end:]
	return updated, start + len(insertion)
}

</file>

<file path="internal/tui/commands.go">
package tui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/prompt"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
)

var sessionIDSeq atomic.Uint64

// NewDefaultSlashHandler returns the concrete slash-command router wired into
// every TUI model by default.
func NewDefaultSlashHandler() SlashHandler {
	return handleSlashCommand
}

// handleSlashCommand executes all built-in Apollo slash commands and returns a
// state-synchronization outcome for the TUI model.
func handleSlashCommand(ctx context.Context, raw string, m *Model) (SlashActionOutcome, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if m == nil {
		return SlashActionOutcome{IsError: true, Notice: "No TUI model available."}, nil
	}
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "/") {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Not a slash command: " + trimmed}, nil
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return SlashActionOutcome{Handled: true}, nil
	}
	cmdName := strings.ToLower(fields[0])
	rest := strings.TrimSpace(trimmed[len(fields[0]):])

	switch cmdName {
	case "/new", "/clear":
		return cmdNewSession(m), nil
	case "/mode":
		return cmdMode(m, rest), nil
	case "/model":
		return cmdModel(m, rest)
	case "/think":
		return cmdThink(m, rest), nil
	case "/compact":
		return cmdCompact(ctx, m)
	case "/usage":
		return SlashActionOutcome{Handled: true, Notice: m.formatUsageReport()}, nil
	case "/undo":
		return cmdUndo(m, rest)
	case "/pin":
		return cmdPin(m, rest)
	case "/init":
		return cmdInit(ctx, m)
	case "/skills":
		return cmdSkills(m, rest)
	case "/setup":
		return SlashActionOutcome{Handled: true, Notice: m.formatSetupReport()}, nil
	case "/sessions":
		return cmdSessions(m, rest)
	case "/export":
		return cmdExport(m, rest)
	case "/help":
		return SlashActionOutcome{Handled: true, Notice: m.formatHelp()}, nil
	default:
		return SlashActionOutcome{
			Handled: true,
			IsError: true,
			Notice:  fmt.Sprintf("Unknown slash command %s. Use /help to list commands.", cmdName),
		}, nil
	}
}

func cmdNewSession(m *Model) SlashActionOutcome {
	if m.IsRunning() {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot start a new session while the agent is running. Press Esc first."}
	}
	id := generateSessionID(m.now())
	title := "New session"
	if m.opts.Store != nil {
		if err := m.opts.Store.CreateSession(id, title); err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to create session: " + err.Error()}
		}
	}
	if m.opts.Agent != nil {
		m.opts.Agent.NewSession(id)
	}
	m.setPins(nil)
	return SlashActionOutcome{
		Handled:      true,
		ClearChat:    true,
		NewSessionID: id,
		NewTitle:     title,
		UsedTokens:   0,
		ReplacePins:  true,
		Pins:         nil,
		Notice:       fmt.Sprintf("Started new session %s.", id),
	}
}

func generateSessionID(now time.Time) string {
	seq := sessionIDSeq.Add(1)
	var suffix string
	buf := make([]byte, 3)
	if _, err := rand.Read(buf); err == nil {
		suffix = hex.EncodeToString(buf)
	}
	if suffix == "" {
		suffix = fmt.Sprintf("%06x", seq)
	}
	return fmt.Sprintf("sess-%s-%s-%d", now.UTC().Format("20060102-150405"), suffix, seq)
}

func modePickerItems() []PickerItem {
	return []PickerItem{
		{ID: "mode-plan", Label: "Plan", Detail: "Read-only planning", Mode: tools.ModePlan},
		{ID: "mode-normal", Label: "Normal", Detail: "Prompt before mutations", Mode: tools.ModeNormal},
		{ID: "mode-yolo", Label: "YOLO", Detail: "Auto-allow project edits; guard deletes", Mode: tools.ModeYOLO},
		{ID: "mode-admin", Label: "Admin", Detail: "Unrestricted access", Mode: tools.ModeAdmin},
	}
}

func cmdMode(m *Model, rest string) SlashActionOutcome {
	if strings.TrimSpace(rest) == "" {
		return SlashActionOutcome{Handled: true, OpenPicker: PickerMode, PickerItems: modePickerItems()}
	}
	name := strings.Fields(rest)[0]
	parsed, ok := tools.ParsePermissionMode(name)
	if !ok {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Unknown mode: " + name + " (use plan|normal|yolo|admin)"}
	}
	if parsed == tools.ModeAdmin && m.Mode() != tools.ModeAdmin {
		// Admin mode always requires explicit one-time confirmation.
		m.requestPermissionMode(parsed)
		return SlashActionOutcome{Handled: true}
	}
	return SlashActionOutcome{
		Handled: true,
		NewMode: parsed,
		Notice:  "Permission mode set to " + FormatModeLabel(parsed),
	}
}

func modelPickerItems(m *Model) []PickerItem {
	var items []PickerItem
	for i, opt := range m.opts.Models {
		lbl := opt.Label
		if lbl == "" {
			lbl = opt.Model
		}
		detail := opt.Provider
		if opt.Model != "" && lbl != opt.Model {
			detail = opt.Provider + " • " + opt.Model
		}
		items = append(items, PickerItem{
			ID:       fmt.Sprintf("m-%d", i),
			Label:    lbl,
			Detail:   detail,
			Provider: opt.Provider,
			Model:    opt.Model,
		})
	}
	if len(items) == 0 && m.activeModel != "" {
		items = append(items, PickerItem{
			ID:       "m-cur",
			Label:    m.activeModel,
			Detail:   m.activeProvider,
			Provider: m.activeProvider,
			Model:    m.activeModel,
		})
	}
	return items
}

func cmdModel(m *Model, rest string) (SlashActionOutcome, error) {
	if strings.TrimSpace(rest) == "" {
		return SlashActionOutcome{Handled: true, OpenPicker: PickerModel, PickerItems: modelPickerItems(m)}, nil
	}
	query := strings.TrimSpace(rest)
	chosenProvider, chosenModel := "", ""
	for _, opt := range m.opts.Models {
		if strings.EqualFold(opt.Model, query) ||
			strings.EqualFold(opt.Label, query) ||
			strings.EqualFold(opt.Provider+"/"+opt.Model, query) {
			chosenProvider = opt.Provider
			chosenModel = opt.Model
			break
		}
	}
	if chosenModel == "" {
		// Allow directly naming a model for the active provider.
		chosenProvider = m.activeProvider
		chosenModel = query
	}
	if err := m.selectModel(chosenProvider, chosenModel); err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Model switch failed: " + err.Error()}, nil
	}
	return SlashActionOutcome{
		Handled:     true,
		NewProvider: m.activeProvider,
		NewModel:    m.activeModel,
		Notice:      fmt.Sprintf("Switched model to %s (%s)", m.activeModel, nonEmptyOr(m.activeProvider, "default")),
	}, nil
}

var thinkingCanonicalOrder = []provider.ThinkingLevel{
	provider.ThinkingNone,
	provider.ThinkingLow,
	provider.ThinkingMedium,
	provider.ThinkingHigh,
	provider.ThinkingXHigh,
	provider.ThinkingMax,
}

func (m *Model) modelThinkingProfile() config.ThinkingProfile {
	if m == nil || m.opts.Config.Models == nil {
		return config.ThinkingProfile{}
	}
	return m.opts.Config.Models[m.activeModel]
}

// availableThinkingLevels returns the thinking levels auto-detected for the
// active model, honoring per-model overrides in config.json. Levels are
// normalized to canonical display order.
func (m *Model) availableThinkingLevels() []provider.ThinkingLevel {
	detected := provider.DetectThinkingCapabilities(m.activeModel, m.modelThinkingProfile())
	seen := make(map[provider.ThinkingLevel]bool, len(detected))
	for _, lvl := range detected {
		seen[lvl] = true
	}
	levels := make([]provider.ThinkingLevel, 0, len(detected))
	for _, lvl := range thinkingCanonicalOrder {
		if seen[lvl] {
			levels = append(levels, lvl)
			delete(seen, lvl)
		}
	}
	for _, lvl := range detected {
		if seen[lvl] {
			levels = append(levels, lvl)
			delete(seen, lvl)
		}
	}
	if len(levels) == 0 {
		levels = []provider.ThinkingLevel{provider.ThinkingNone}
	}
	return levels
}

func (m *Model) thinkingLevelAvailable(level provider.ThinkingLevel) bool {
	if level == "" {
		level = provider.ThinkingNone
	}
	for _, lvl := range m.availableThinkingLevels() {
		if lvl == level {
			return true
		}
	}
	return false
}

func thinkingDisplayLabel(level provider.ThinkingLevel) string {
	switch level {
	case provider.ThinkingNone, "":
		return "None"
	case provider.ThinkingLow:
		return "Low"
	case provider.ThinkingMedium:
		return "Medium"
	case provider.ThinkingHigh:
		return "High"
	case provider.ThinkingXHigh:
		return "XHigh"
	case provider.ThinkingMax:
		return "Max"
	default:
		return FormatThinkLabel(level)
	}
}

func thinkingLevelDetail(level provider.ThinkingLevel) string {
	switch level {
	case provider.ThinkingNone, "":
		return "No reasoning"
	case provider.ThinkingLow:
		return "Light reasoning"
	case provider.ThinkingMedium:
		return "Moderate reasoning"
	case provider.ThinkingHigh:
		return "Deep reasoning"
	case provider.ThinkingXHigh:
		return "Extra-high reasoning"
	case provider.ThinkingMax:
		return "Maximum reasoning budget"
	default:
		return ""
	}
}

func thinkingPickerItems(m *Model) []PickerItem {
	levels := m.availableThinkingLevels()
	active := m.ActiveThinkingLevel()
	if active == "" {
		active = provider.ThinkingNone
	}
	items := make([]PickerItem, 0, len(levels))
	for _, lvl := range levels {
		detail := thinkingLevelDetail(lvl)
		if lvl == active {
			detail += " • current"
		}
		items = append(items, PickerItem{
			ID:       "think-" + FormatThinkLabel(lvl),
			Label:    thinkingDisplayLabel(lvl),
			Detail:   detail,
			Thinking: lvl,
		})
	}
	return items
}

func parseThinkingArg(raw string) (provider.ThinkingLevel, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "none", "off", "0":
		return provider.ThinkingNone, true
	case "low":
		return provider.ThinkingLow, true
	case "medium", "med":
		return provider.ThinkingMedium, true
	case "high":
		return provider.ThinkingHigh, true
	case "xhigh", "extra_high", "extra-high":
		return provider.ThinkingXHigh, true
	case "max", "maximum":
		return provider.ThinkingMax, true
	default:
		return provider.ThinkingNone, false
	}
}

func cmdThink(m *Model, rest string) SlashActionOutcome {
	if strings.TrimSpace(rest) == "" {
		items := thinkingPickerItems(m)
		return SlashActionOutcome{
			Handled:     true,
			OpenPicker:  PickerThinking,
			PickerItems: items,
		}
	}
	level, ok := parseThinkingArg(strings.Fields(rest)[0])
	if !ok {
		return SlashActionOutcome{
			Handled: true,
			IsError: true,
			Notice:  fmt.Sprintf("Unknown thinking level %q. Use /think to choose from detected levels.", strings.Fields(rest)[0]),
		}
	}
	if !m.thinkingLevelAvailable(level) {
		available := make([]string, 0, len(m.availableThinkingLevels()))
		for _, lvl := range m.availableThinkingLevels() {
			available = append(available, FormatThinkLabel(lvl))
		}
		return SlashActionOutcome{
			Handled: true,
			IsError: true,
			Notice: fmt.Sprintf(
				"Thinking level %s is not available for %s (available: %s)",
				FormatThinkLabel(level),
				nonEmptyOr(m.activeModel, "active model"),
				strings.Join(available, ", "),
			),
		}
	}
	return SlashActionOutcome{
		Handled:     true,
		NewThinking: level,
		Notice:      "Thinking level set to " + FormatThinkLabel(level),
	}
}

func cmdCompact(ctx context.Context, m *Model) (SlashActionOutcome, error) {
	if m.IsRunning() {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot compact while the agent is running. Press Esc first."}, nil
	}
	if m.opts.Agent == nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "No agent is configured for this session."}, nil
	}
	if len(m.opts.Agent.Messages()) == 0 {
		return SlashActionOutcome{Handled: true, Notice: "Nothing to compact."}, nil
	}
	summary, err := m.opts.Agent.CompactNow(ctx)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Compaction failed: " + err.Error()}, nil
	}
	notice := "Context compacted."
	if strings.TrimSpace(summary) != "" {
		notice += "\n" + strings.TrimSpace(summary)
	}
	out := SlashActionOutcome{Handled: true, Notice: notice}
	if used := m.opts.Agent.ContextUsed(); used > 0 {
		out.UsedTokens = used
	}
	return out, nil
}

func cmdPin(m *Model, rest string) (SlashActionOutcome, error) {
	rest = strings.TrimSpace(rest)
	if rest == "" || strings.EqualFold(rest, "list") {
		if len(m.pins) == 0 {
			return SlashActionOutcome{Handled: true, Notice: "No pinned notes."}, nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Pinned notes (%d):\n", len(m.pins))
		for i, p := range m.pins {
			fmt.Fprintf(&b, "%d. %s\n", i+1, p)
		}
		return SlashActionOutcome{Handled: true, Notice: strings.TrimSpace(b.String())}, nil
	}
	if strings.EqualFold(rest, "clear") {
		if m.opts.Store != nil && m.sessionID != "" {
			pins, err := m.opts.Store.Pins(m.sessionID)
			if err != nil {
				return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to read pinned notes: " + err.Error()}, nil
			}
			for _, p := range pins {
				if err := m.opts.Store.DeletePin(m.sessionID, p.ID); err != nil {
					return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to clear pinned notes: " + err.Error()}, nil
				}
			}
		}
		m.setPins(nil)
		return SlashActionOutcome{Handled: true, ReplacePins: true, Pins: nil, Notice: "Cleared all pinned notes."}, nil
	}

	note := rest
	pins := append(append([]string(nil), m.pins...), note)
	if m.opts.Store != nil && m.sessionID != "" {
		if _, err := m.opts.Store.AddPin(m.sessionID, note); err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to persist pinned note: " + err.Error()}, nil
		}
	}
	m.setPins(pins)
	return SlashActionOutcome{
		Handled:     true,
		ReplacePins: true,
		Pins:        pins,
		Notice:      fmt.Sprintf("Pinned note #%d: %s", len(pins), note),
	}, nil
}

func cmdUndo(m *Model, rest string) (SlashActionOutcome, error) {
	if m.opts.Store == nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Session store is not configured; /undo is unavailable."}, nil
	}
	if strings.TrimSpace(m.sessionID) == "" {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "No active session to undo."}, nil
	}
	turns, err := m.opts.Store.SnapshotTurns(m.sessionID)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to list undo snapshots: " + err.Error()}, nil
	}
	args := strings.Fields(rest)
	if len(args) > 0 && strings.EqualFold(args[0], "list") {
		if len(turns) == 0 {
			return SlashActionOutcome{Handled: true, Notice: "No undo snapshots available for this session."}, nil
		}
		var b strings.Builder
		b.WriteString("Undoable turns (newest first):\n")
		for _, turn := range turns {
			snaps, err := m.opts.Store.Snapshots(m.sessionID, turn)
			if err != nil {
				return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to read turn snapshots: " + err.Error()}, nil
			}
			paths := make([]string, 0, len(snaps))
			for _, snap := range snaps {
				paths = append(paths, snap.Path)
			}
			fmt.Fprintf(&b, "- turn %d: %d file(s), %s\n", turn, len(snaps), strings.Join(paths, ", "))
		}
		b.WriteString("Use /undo <turn> or /undo (latest) to roll back a turn.")
		return SlashActionOutcome{Handled: true, Notice: strings.TrimSpace(b.String())}, nil
	}

	var target int64
	if len(args) == 0 {
		if len(turns) == 0 {
			return SlashActionOutcome{Handled: true, Notice: "Nothing to undo."}, nil
		}
		target = turns[0]
	} else {
		parsed, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil || parsed <= 0 {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Usage: /undo [list|<turn>]"}, nil
		}
		target = parsed
	}

	snaps, err := m.opts.Store.Snapshots(m.sessionID, target)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to read snapshots: " + err.Error()}, nil
	}
	if len(snaps) == 0 {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: fmt.Sprintf("No snapshots found for turn %d.", target)}, nil
	}
	root := strings.TrimSpace(m.opts.ProjectRoot)
	if root == "" {
		if wd, wdErr := os.Getwd(); wdErr == nil {
			root = wd
		}
	}
	restored, err := restoreTurnSnapshots(root, snaps)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: fmt.Sprintf("Undo turn %d failed: %v", target, err)}, nil
	}
	if err := m.opts.Store.DeleteSnapshots(m.sessionID, target); err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Files restored but failed to clear snapshots: " + err.Error()}, nil
	}
	return SlashActionOutcome{
		Handled: true,
		Notice:  fmt.Sprintf("Undid turn %d: restored %d file(s) (%s).", target, len(restored), strings.Join(restored, ", ")),
	}, nil
}

func restoreTurnSnapshots(root string, snaps []db.Snapshot) ([]string, error) {
	restored := make([]string, 0, len(snaps))
	for _, snap := range snaps {
		target, err := snapshotTargetPath(root, snap.Path)
		if err != nil {
			return restored, err
		}
		if snap.Exists {
			mode := os.FileMode(snap.Mode)
			if mode == 0 {
				mode = 0644
			}
			if err := tools.AtomicWriteFile(target, snap.Content, mode); err != nil {
				return restored, fmt.Errorf("restore %s: %w", snap.Path, err)
			}
		} else {
			if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
				return restored, fmt.Errorf("remove %s: %w", snap.Path, err)
			}
		}
		restored = append(restored, snap.Path)
	}
	return restored, nil
}

func snapshotTargetPath(root, snapPath string) (string, error) {
	p := strings.TrimSpace(snapPath)
	if p == "" {
		return "", fmt.Errorf("snapshot path is empty")
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	clean := filepath.Clean(filepath.FromSlash(p))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("unsafe snapshot path %q", snapPath)
	}
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("project root is required to restore %q", snapPath)
	}
	return filepath.Join(root, clean), nil
}

type agentInitCompleter struct {
	ag *agent.Agent
}

func (c agentInitCompleter) CompleteInit(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	return c.ag.Complete(ctx, systemPrompt, userPrompt)
}

type providerInitCompleter struct {
	prov     provider.Provider
	model    string
	thinking provider.ThinkingLevel
	profile  config.ThinkingProfile
}

func (c providerInitCompleter) CompleteInit(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	req := provider.ChatRequest{
		Model:           c.model,
		SystemPrefix:    systemPrompt,
		Messages:        []provider.Message{{Role: provider.RoleUser, Content: userPrompt}},
		ThinkingLevel:   c.thinking,
		ThinkingProfile: c.profile,
	}
	return collectCompletion(ctx, c.prov, req)
}

func collectCompletion(ctx context.Context, prov provider.Provider, req provider.ChatRequest) (string, error) {
	if prov == nil {
		return "", fmt.Errorf("provider is not configured")
	}
	stream, err := prov.ChatStream(ctx, req)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for ev := range stream {
		if ctx.Err() != nil {
			return out.String(), ctx.Err()
		}
		switch ev.Type {
		case provider.EventTextDelta:
			out.WriteString(ev.Delta)
		case provider.EventError:
			if ev.Err != nil {
				return out.String(), ev.Err
			}
		}
	}
	if ctx.Err() != nil {
		return out.String(), ctx.Err()
	}
	return out.String(), nil
}

func cmdInit(ctx context.Context, m *Model) (SlashActionOutcome, error) {
	root := strings.TrimSpace(m.opts.ProjectRoot)
	if root == "" {
		wd, err := os.Getwd()
		if err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot determine project root: " + err.Error()}, nil
		}
		root = wd
	}
	var completer prompt.InitCompleter
	if m.opts.Agent != nil {
		completer = agentInitCompleter{ag: m.opts.Agent}
	} else {
		provName := nonEmptyOr(m.activeProvider, m.opts.Config.Provider)
		prov, err := provider.BuildFromConfig(m.opts.Config, provName, nil)
		if err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot initialize provider for /init: " + err.Error()}, nil
		}
		model := nonEmptyOr(m.activeModel, m.opts.Config.Model)
		completer = providerInitCompleter{
			prov:     prov,
			model:    model,
			thinking: m.thinkingLevel,
			profile:  m.opts.Config.Models[model],
		}
	}
	generated, err := prompt.GenerateInit(ctx, root, completer, true)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Init failed: " + err.Error()}, nil
	}
	return SlashActionOutcome{
		Handled: true,
		Notice:  fmt.Sprintf("Generated AGENT.md in %s (%d bytes).", root, len(generated)),
	}, nil
}

func cmdSkills(m *Model, rest string) (SlashActionOutcome, error) {
	globalDir := strings.TrimSpace(m.opts.GlobalConfigDir)
	if globalDir == "" {
		dir, err := prompt.DefaultGlobalConfigDir()
		if err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot resolve global config dir: " + err.Error()}, nil
		}
		globalDir = dir
	}
	projectRoot := strings.TrimSpace(m.opts.ProjectRoot)
	name := strings.TrimSpace(rest)
	if name != "" {
		skill, err := prompt.LoadSkill(globalDir, projectRoot, strings.Fields(name)[0])
		if err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: err.Error()}, nil
		}
		header := fmt.Sprintf("# Skill: %s (%s)\n%s", skill.Name, nonEmptyOr(skill.Scope, "global"), skill.Description)
		if strings.TrimSpace(skill.Body) != "" {
			header += "\n\n" + strings.TrimSpace(skill.Body)
		}
		return SlashActionOutcome{Handled: true, Notice: header}, nil
	}

	metas, err := prompt.DiscoverSkills(globalDir, projectRoot)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to discover skills: " + err.Error()}, nil
	}
	if len(metas) == 0 {
		return SlashActionOutcome{Handled: true, Notice: "No skills found. Add SKILL.md under ~/.config/apollo/skills/<name>/ or .apollo/skills/<name>/."}, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Available skills (%d):\n", len(metas))
	for _, meta := range metas {
		fmt.Fprintf(&b, "- %s [%s]: %s\n", meta.Name, meta.Scope, meta.Description)
	}
	b.WriteString("Use /skills <name> to load a skill's full instructions.")
	return SlashActionOutcome{Handled: true, Notice: strings.TrimSpace(b.String())}, nil
}

func configFilePath() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "apollo", "config.json")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".config", "apollo", "config.json")
	}
	return filepath.Join(".config", "apollo", "config.json")
}

func (m *Model) formatSetupReport() string {
	var b strings.Builder
	b.WriteString("Apollo setup\n")
	fmt.Fprintf(&b, "Config file: %s (created with mode 0600 on first run)\n", configFilePath())
	fmt.Fprintf(&b, "Active provider: %s\n", nonEmptyOr(m.activeProvider, nonEmptyOr(m.opts.Config.Provider, "(not configured)")))
	fmt.Fprintf(&b, "Active model: %s\n", nonEmptyOr(m.activeModel, nonEmptyOr(m.opts.Config.Model, "(not configured)")))
	if m.opts.Config.CompactModel != "" {
		fmt.Fprintf(&b, "Compact model: %s\n", m.opts.Config.CompactModel)
	}
	if m.opts.Config.SubagentModel != "" {
		fmt.Fprintf(&b, "Subagent model: %s\n", m.opts.Config.SubagentModel)
	}

	if len(m.opts.Config.Providers) > 0 {
		names := make([]string, 0, len(m.opts.Config.Providers))
		for name := range m.opts.Config.Providers {
			names = append(names, name)
		}
		sort.Strings(names)
		b.WriteString("Configured providers:\n")
		for _, name := range names {
			p := m.opts.Config.Providers[name]
			keyState := "API key missing"
			if strings.TrimSpace(p.APIKey) != "" {
				keyState = "API key set"
			}
			fmt.Fprintf(&b, "  - %s: type=%s base_url=%s (%s)\n",
				name, nonEmptyOr(p.Type, "auto"), nonEmptyOr(p.BaseURL, "default"), keyState)
		}
	} else {
		b.WriteString("Configured providers: (none; built-in: openai, openrouter, anthropic, ollama)\n")
	}
	if len(m.opts.Config.Models) > 0 {
		modelNames := make([]string, 0, len(m.opts.Config.Models))
		for name := range m.opts.Config.Models {
			modelNames = append(modelNames, name)
		}
		sort.Strings(modelNames)
		fmt.Fprintf(&b, "Model thinking profiles: %s\n", strings.Join(modelNames, ", "))
	}
	b.WriteString("Config values may reference environment variables such as \"$OPENROUTER_API_KEY\"; they are expanded in memory at load time.\n")
	b.WriteString("Edit the config file to add providers/models, then use /model to switch seamlessly.")
	return b.String()
}

func cmdSessions(m *Model, rest string) (SlashActionOutcome, error) {
	if m.opts.Store == nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Session store is not configured."}, nil
	}
	sessions, err := m.opts.Store.ListSessions()
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to load sessions: " + err.Error()}, nil
	}
	if len(sessions) == 0 {
		return SlashActionOutcome{Handled: true, Notice: "No saved sessions found."}, nil
	}
	if id := strings.TrimSpace(rest); id != "" {
		if err := m.switchSession(id); err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to load session: " + err.Error()}, nil
		}
		return SlashActionOutcome{
			Handled: true,
			Notice:  fmt.Sprintf("Loaded session %s (%s).", m.sessionID, nonEmptyOr(m.sessionTitle, "untitled")),
		}, nil
	}
	return SlashActionOutcome{
		Handled:     true,
		OpenPicker:  PickerSessions,
		PickerItems: sessionPickerItems(sessions),
	}, nil
}

func sessionPickerItems(sessions []db.Session) []PickerItem {
	items := make([]PickerItem, 0, len(sessions))
	for _, s := range sessions {
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = "(untitled)"
		}
		items = append(items, PickerItem{
			ID:     s.ID,
			Label:  s.ID,
			Detail: title,
		})
	}
	return items
}

// LoadSession restores a persisted SQLite session (metadata, conversation
// history, and pinned notes) into both the TUI model and its agent. It is used
// by the CLI entrypoint for --continue and --session startup.
func (m *Model) LoadSession(id string) error {
	return m.switchSession(id)
}

func (m *Model) switchSession(id string) error {
	if m.IsRunning() {
		return fmt.Errorf("cannot switch sessions while the agent is running; press Esc first")
	}
	if m.opts.Store == nil {
		return fmt.Errorf("session store is not configured")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("session id is required")
	}
	sess, err := m.opts.Store.GetSession(id)
	if err != nil {
		return fmt.Errorf("session %s: %w", id, err)
	}
	records, err := m.opts.Store.Messages(id)
	if err != nil {
		return fmt.Errorf("load messages: %w", err)
	}
	pins, err := m.opts.Store.Pins(id)
	if err != nil {
		return fmt.Errorf("load pins: %w", err)
	}

	history := make([]provider.Message, 0, len(records))
	blocks := make([]ChatBlock, 0, len(records))
	var maxTurn int64
	for _, rec := range records {
		if rec.Turn > maxTurn {
			maxTurn = rec.Turn
		}
		switch provider.Role(rec.Role) {
		case provider.RoleUser:
			history = append(history, provider.Message{Role: provider.RoleUser, Content: rec.Content})
			blocks = append(blocks, ChatBlock{
				ID:        m.newBlockID("u"),
				Kind:      BlockUser,
				Title:     "You",
				Content:   rec.Content,
				StartedAt: m.now(),
			})
		case provider.RoleAssistant:
			history = append(history, provider.Message{Role: provider.RoleAssistant, Content: rec.Content})
			blocks = append(blocks, ChatBlock{
				ID:        m.newBlockID("as"),
				Kind:      BlockAssistant,
				Title:     m.assistantLabel(),
				Content:   rec.Content,
				StartedAt: m.now(),
			})
		default:
			// Persisted tool summaries are shown for transcript context; they
			// are not replayed as raw tool-call frames to the provider.
			blocks = append(blocks, ChatBlock{
				ID:        m.newBlockID("n"),
				Kind:      BlockInfo,
				Content:   fmt.Sprintf("[%s] %s", rec.Role, rec.Content),
				StartedAt: m.now(),
			})
		}
	}
	pinStrings := make([]string, 0, len(pins))
	for _, p := range pins {
		if t := strings.TrimSpace(p.Content); t != "" {
			pinStrings = append(pinStrings, t)
		}
	}

	if m.opts.Agent != nil {
		m.opts.Agent.RestoreSession(sess.ID, history, pinStrings, maxTurn)
	}
	m.sessionID = sess.ID
	m.sessionTitle = sess.Title
	m.setPins(pinStrings)
	m.blocks = blocks
	m.rebuildBlockIndexes()
	m.activeStreamID = ""
	m.activeThinkID = ""
	m.usedContext = 0
	m.resetUsageTracking()
	m.clearAutocomplete()
	return nil
}

func cmdExport(m *Model, rest string) (SlashActionOutcome, error) {
	target := strings.TrimSpace(rest)
	if target == "" {
		id := strings.TrimSpace(m.sessionID)
		if id == "" {
			id = m.now().Format("20060102-150405")
		}
		id = strings.NewReplacer("/", "-", "\\", "-", " ", "-").Replace(id)
		target = "apollo-session-" + id + ".md"
	}
	target = strings.Trim(target, "\"'")
	if !filepath.IsAbs(target) {
		root := strings.TrimSpace(m.opts.ProjectRoot)
		if root != "" {
			target = filepath.Join(root, filepath.FromSlash(target))
		}
	}
	if dir := filepath.Dir(target); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to create export directory: " + err.Error()}, nil
		}
	}
	transcript := m.buildTranscript()
	if err := os.WriteFile(target, []byte(transcript), 0644); err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Export failed: " + err.Error()}, nil
	}
	absPath, err := filepath.Abs(target)
	if err != nil {
		absPath = target
	}
	return SlashActionOutcome{
		Handled: true,
		Notice:  fmt.Sprintf("Exported session transcript to %s (%d bytes).", absPath, len(transcript)),
	}, nil
}

func (m *Model) buildTranscript() string {
	var b strings.Builder
	b.WriteString("# Apollo Session Transcript\n\n")
	if m.sessionID != "" {
		fmt.Fprintf(&b, "- Session: %s\n", m.sessionID)
	}
	if m.sessionTitle != "" {
		fmt.Fprintf(&b, "- Title: %s\n", m.sessionTitle)
	}
	fmt.Fprintf(&b, "- Exported: %s\n", m.now().UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- Model: %s\n", nonEmptyOr(m.activeModel, "unknown"))
	fmt.Fprintf(&b, "- Mode: %s\n\n", FormatModeLabel(m.permissionMode))

	if len(m.blocks) > 0 {
		for _, blk := range m.blocks {
			switch blk.Kind {
			case BlockUser:
				b.WriteString("## You\n\n")
				b.WriteString(blk.Content)
				b.WriteString("\n\n")
			case BlockAssistant:
				b.WriteString("## Apollo\n\n")
				b.WriteString(blk.Content)
				b.WriteString("\n\n")
			case BlockThinking:
				if strings.TrimSpace(blk.Content) != "" {
					b.WriteString("### Thinking\n\n")
					b.WriteString(blk.Content)
					b.WriteString("\n\n")
				}
			case BlockTool:
				title := nonEmptyOr(blk.Title, "tool")
				fmt.Fprintf(&b, "### Tool: %s\n\n", title)
				if strings.TrimSpace(blk.Summary) != "" {
					b.WriteString(blk.Summary)
					b.WriteString("\n\n")
				}
				detail := strings.TrimSpace(blk.Diff)
				if detail == "" {
					detail = strings.TrimSpace(blk.Content)
				}
				if detail != "" {
					b.WriteString("```\n")
					b.WriteString(detail)
					b.WriteString("\n```\n\n")
				}
			case BlockQueued:
				b.WriteString("### Queued\n\n")
				b.WriteString(blk.Content)
				b.WriteString("\n\n")
			case BlockError:
				b.WriteString("**Error:** ")
				b.WriteString(blk.Content)
				b.WriteString("\n\n")
			default:
				if strings.TrimSpace(blk.Content) != "" {
					b.WriteString("_")
					b.WriteString(blk.Content)
					b.WriteString("_\n\n")
				}
			}
		}
		return b.String()
	}

	if m.opts.Store != nil && strings.TrimSpace(m.sessionID) != "" {
		if msgs, err := m.opts.Store.Messages(m.sessionID); err == nil && len(msgs) > 0 {
			for _, msg := range msgs {
				switch provider.Role(msg.Role) {
				case provider.RoleUser:
					b.WriteString("## You\n\n")
				case provider.RoleAssistant:
					b.WriteString("## Apollo\n\n")
				default:
					fmt.Fprintf(&b, "### %s\n\n", msg.Role)
				}
				b.WriteString(msg.Content)
				b.WriteString("\n\n")
			}
			return b.String()
		}
	}
	b.WriteString("_Empty session._\n")
	return b.String()
}

func (m *Model) formatHelp() string {
	cmds := m.commands
	if len(cmds) == 0 {
		cmds = DefaultSlashCommands()
	}
	var b strings.Builder
	b.WriteString("Apollo slash commands:\n")
	for _, c := range cmds {
		usage := c.Usage
		if usage == "" {
			usage = c.Name
		}
		fmt.Fprintf(&b, "  %-38s %s\n", usage, c.Description)
	}
	b.WriteString("\nKeyboard shortcuts:\n")
	b.WriteString("  Enter            Send prompt (queues while agent is running)\n")
	b.WriteString("  Shift+Tab        Cycle permission mode (Plan -> Normal -> YOLO)\n")
	b.WriteString("  Ctrl+P           Open model/provider picker\n")
	b.WriteString("  Alt+T            Cycle auto-detected thinking level\n")
	b.WriteString("  Ctrl+O           Expand/collapse latest thinking or tool block\n")
	b.WriteString("  Esc              Cancel active stream/tool\n")
	b.WriteString("  Up (empty input) Pop latest queued prompt back into input\n")
	b.WriteString("  Ctrl+C           Clear input; press twice within 2s to exit")
	return b.String()
}

func (m *Model) setPins(pins []string) {
	clean := make([]string, 0, len(pins))
	for _, p := range pins {
		if t := strings.TrimSpace(p); t != "" {
			clean = append(clean, t)
		}
	}
	m.pins = clean
	if m.opts.Agent != nil {
		m.opts.Agent.SetPins(clean)
	}
}

func (m *Model) recordModelUsage(modelName string, u provider.Usage) {
	name := strings.TrimSpace(modelName)
	if name == "" {
		name = "unknown"
	}
	if m.usageByModel == nil {
		m.usageByModel = make(map[string]usageTotals)
	}
	if _, exists := m.usageByModel[name]; !exists {
		m.usageModelOrder = append(m.usageModelOrder, name)
	}
	cur := m.usageByModel[name]
	cur.addUsage(u)
	m.usageByModel[name] = cur
}

func (m *Model) resetUsageTracking() {
	m.usageByModel = make(map[string]usageTotals)
	m.usageModelOrder = nil
}

func (m *Model) formatUsageReport() string {
	if len(m.usageByModel) == 0 && m.opts.Agent != nil {
		totals := m.opts.Agent.UsageTotals()
		if totals.InputTokens > 0 || totals.OutputTokens > 0 || totals.ReasoningTokens > 0 ||
			totals.CacheReadTokens > 0 || totals.CacheWriteTokens > 0 {
			m.recordModelUsage(m.activeModel, totals)
		}
	}

	var grand usageTotals
	for _, u := range m.usageByModel {
		grand.InputTokens += u.InputTokens
		grand.OutputTokens += u.OutputTokens
		grand.ReasoningTokens += u.ReasoningTokens
		grand.CacheReadTokens += u.CacheReadTokens
		grand.CacheWriteTokens += u.CacheWriteTokens
	}

	var b strings.Builder
	b.WriteString("Session token usage\n")
	fmt.Fprintf(&b, "Model: %s\n", nonEmptyOr(m.activeModel, "unknown"))
	fmt.Fprintf(&b, "Input: %d\n", grand.InputTokens)
	fmt.Fprintf(&b, "Output: %d\n", grand.OutputTokens)
	fmt.Fprintf(&b, "Reasoning: %d\n", grand.ReasoningTokens)
	fmt.Fprintf(&b, "Cache read: %d (cache_read)\n", grand.CacheReadTokens)
	fmt.Fprintf(&b, "Cache write: %d (cache_write)\n", grand.CacheWriteTokens)
	fmt.Fprintf(&b, "Total: %d\n", grand.total())
	fmt.Fprintf(&b, "Context: %d/%d (%s)\n", m.usedContext, m.maxContext, FormatContextPercent(m.usedContext, m.maxContext))

	b.WriteString("\nPer model:\n")
	if len(m.usageByModel) == 0 {
		b.WriteString("  (no model usage recorded yet)\n")
	} else {
		seen := make(map[string]bool, len(m.usageByModel))
		order := make([]string, 0, len(m.usageByModel))
		for _, name := range m.usageModelOrder {
			if _, ok := m.usageByModel[name]; ok && !seen[name] {
				order = append(order, name)
				seen[name] = true
			}
		}
		var extra []string
		for name := range m.usageByModel {
			if !seen[name] {
				extra = append(extra, name)
			}
		}
		sort.Strings(extra)
		order = append(order, extra...)
		for _, name := range order {
			u := m.usageByModel[name]
			fmt.Fprintf(&b, "  - %s: input=%d output=%d reasoning=%d cache_read=%d cache_write=%d total=%d\n",
				name, u.InputTokens, u.OutputTokens, u.ReasoningTokens, u.CacheReadTokens, u.CacheWriteTokens, u.total())
		}
	}
	return strings.TrimSpace(b.String())
}

</file>

<file path="internal/tui/commands_test.go">
package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	tea "github.com/charmbracelet/bubbletea"
)

func lastNoticeText(m *Model) string {
	blocks := m.Blocks()
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].Kind == BlockInfo || blocks[i].Kind == BlockError {
			return blocks[i].Content
		}
	}
	return ""
}

func TestSlashNewCreatesSQLiteSessionAndResetsAgent(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateSession("old-sess", "Old session"); err != nil {
		t.Fatal(err)
	}
	fp := &captureProvider{}
	ag := agent.New(agent.Config{
		Provider:         fp,
		Queue:            agent.NewPromptQueue(),
		Store:            store,
		SessionID:        "old-sess",
		ActiveModel:      "fake-1",
		MaxContextTokens: 8000,
		AppConfig:        config.Default(),
	})
	if _, err := ag.Run(context.Background(), "old prompt", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddPin("old-sess", "old pin"); err != nil {
		t.Fatal(err)
	}
	ag.SetPins([]string{"old pin"})

	m := NewModel(Options{
		Agent:          ag,
		Queue:          agent.NewPromptQueue(),
		Store:          store,
		SessionID:      "old-sess",
		SessionTitle:   "Old session",
		ActiveModel:    "fake-1",
		ActiveProvider: "capture",
		InitialPins:    []string{"old pin"},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	typeText(m, "/new")
	m.submitInput()

	if m.sessionID == "" || m.sessionID == "old-sess" {
		t.Fatalf("expected new session id, got %q", m.sessionID)
	}
	if m.sessionTitle != "New session" {
		t.Fatalf("expected New session title, got %q", m.sessionTitle)
	}
	if len(ag.Messages()) != 0 {
		t.Fatalf("expected agent history reset, got %d messages", len(ag.Messages()))
	}
	if len(ag.Pins()) != 0 || len(m.pins) != 0 {
		t.Fatalf("expected pins cleared, agent=%v model=%v", ag.Pins(), m.pins)
	}
	if m.usedContext != 0 {
		t.Fatalf("expected context usage reset, got %d", m.usedContext)
	}
	if !strings.Contains(lastNoticeText(m), "Started new session") {
		t.Fatalf("expected new session notice, got %q", lastNoticeText(m))
	}
	sess, err := store.GetSession(m.sessionID)
	if err != nil {
		t.Fatalf("new session not persisted in SQLite: %v", err)
	}
	if sess.Title != "New session" {
		t.Fatalf("unexpected persisted title %q", sess.Title)
	}

	// A subsequent turn persists under the new session only.
	msgsCh := make(chan tea.Msg, 64)
	m.SetEventSender(func(msg tea.Msg) { msgsCh <- msg })
	m.SetRunContext(context.Background())
	typeText(m, "fresh prompt")
	m.submitInput()
	waitForRunDone(t, m, msgsCh)
	newMsgs, err := store.Messages(m.sessionID)
	if err != nil {
		t.Fatal(err)
	}
	var sawFresh bool
	for _, msg := range newMsgs {
		if msg.Role == "user" && msg.Content == "fresh prompt" {
			sawFresh = true
		}
	}
	if !sawFresh {
		t.Fatalf("expected fresh prompt persisted under new session, got %+v", newMsgs)
	}
	oldMsgs, err := store.Messages("old-sess")
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range oldMsgs {
		if strings.Contains(msg.Content, "fresh prompt") {
			t.Fatalf("new session message leaked into old session: %+v", oldMsgs)
		}
	}
}

func TestSlashSessionsReloadsHistoryAndPinsFromSQLite(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateSession("sess-alpha", "Alpha"); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession("sess-beta", "Beta"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("sess-alpha", 1, "user", "hello alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("sess-alpha", 1, "assistant", "hi alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("sess-alpha", 2, "user", "second turn"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddPin("sess-alpha", "alpha invariant"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("sess-beta", 1, "user", "beta prompt"); err != nil {
		t.Fatal(err)
	}

	fp := &captureProvider{}
	ag := newTestAgent(fp)
	ag.NewSession("sess-beta")
	m := NewModel(Options{
		Agent:          ag,
		Queue:          agent.NewPromptQueue(),
		Store:          store,
		SessionID:      "sess-beta",
		SessionTitle:   "Beta",
		ActiveModel:    "fake-1",
		ActiveProvider: "capture",
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	// /sessions opens a picker populated from SQLite.
	typeText(m, "/sessions")
	m.submitInput()
	if m.ActivePicker() != PickerSessions {
		t.Fatalf("expected PickerSessions, got %s", m.ActivePicker())
	}
	if len(m.pickerItems) != 2 {
		t.Fatalf("expected 2 session picker items, got %d", len(m.pickerItems))
	}

	// Select sess-alpha regardless of list order.
	foundIdx := -1
	for i, it := range m.pickerItems {
		if it.ID == "sess-alpha" {
			foundIdx = i
			break
		}
	}
	if foundIdx < 0 {
		t.Fatalf("sess-alpha missing from picker items: %+v", m.pickerItems)
	}
	for m.pickerCursor < foundIdx {
		sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})

	if m.ActivePicker() != PickerNone {
		t.Fatalf("expected picker closed after selection, got %s", m.ActivePicker())
	}
	if m.sessionID != "sess-alpha" || m.sessionTitle != "Alpha" {
		t.Fatalf("session metadata not reloaded: id=%q title=%q", m.sessionID, m.sessionTitle)
	}
	hist := ag.Messages()
	if len(hist) != 3 {
		t.Fatalf("expected 3 history messages loaded into agent, got %d: %+v", len(hist), hist)
	}
	if hist[0].Role != provider.RoleUser || hist[0].Content != "hello alpha" ||
		hist[1].Role != provider.RoleAssistant || hist[1].Content != "hi alpha" {
		t.Fatalf("unexpected reloaded history: %+v", hist)
	}
	if ag.SessionID() != "sess-alpha" {
		t.Fatalf("expected agent bound to sess-alpha, got %q", ag.SessionID())
	}
	if len(ag.Pins()) != 1 || ag.Pins()[0] != "alpha invariant" {
		t.Fatalf("expected pins loaded into agent, got %v", ag.Pins())
	}
	if len(m.pins) != 1 || m.pins[0] != "alpha invariant" {
		t.Fatalf("expected pins loaded into TUI, got %v", m.pins)
	}
	var sawUserBlock, sawAssistantBlock bool
	for _, b := range m.blocks {
		if b.Kind == BlockUser && b.Content == "hello alpha" {
			sawUserBlock = true
		}
		if b.Kind == BlockAssistant && b.Content == "hi alpha" {
			sawAssistantBlock = true
		}
	}
	if !sawUserBlock || !sawAssistantBlock {
		t.Fatalf("expected reloaded chat blocks, got %+v", m.blocks)
	}

	// Direct /sessions <id> also reloads.
	typeText(m, "/sessions sess-beta")
	m.submitInput()
	if m.sessionID != "sess-beta" || ag.SessionID() != "sess-beta" {
		t.Fatalf("direct /sessions failed: model=%q agent=%q", m.sessionID, ag.SessionID())
	}
	if len(ag.Messages()) != 1 || ag.Messages()[0].Content != "beta prompt" {
		t.Fatalf("unexpected direct reload history: %+v", ag.Messages())
	}
	if len(ag.Pins()) != 0 || len(m.pins) != 0 {
		t.Fatalf("expected pins cleared for beta, agent=%v model=%v", ag.Pins(), m.pins)
	}
}

func TestSlashPinUndoUsageAndExport(t *testing.T) {
	root := t.TempDir()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateSession("s1", "Session One"); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("modified a"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("created new"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("created b"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSnapshot(db.Snapshot{SessionID: "s1", Turn: 1, Path: "a.txt", Exists: true, Mode: 0644, Content: []byte("original a")}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSnapshot(db.Snapshot{SessionID: "s1", Turn: 1, Path: "new.txt", Exists: false, Mode: 0644, Content: []byte{}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSnapshot(db.Snapshot{SessionID: "s1", Turn: 2, Path: "b.txt", Exists: false, Mode: 0644, Content: []byte{}}); err != nil {
		t.Fatal(err)
	}

	fp := &captureProvider{}
	ag := newTestAgent(fp)
	ag.NewSession("s1")
	m := NewModel(Options{
		Agent:          ag,
		Queue:          agent.NewPromptQueue(),
		Store:          store,
		ProjectRoot:    root,
		SessionID:      "s1",
		ActiveModel:    "model-a",
		ActiveProvider: "capture",
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 120, Height: 40})

	// /pin lifecycle with SQLite persistence and agent sync.
	typeText(m, "/pin keep CGO_ENABLED=0")
	m.submitInput()
	if len(m.pins) != 1 || m.pins[0] != "keep CGO_ENABLED=0" {
		t.Fatalf("pin not added in model: %v", m.pins)
	}
	if len(ag.Pins()) != 1 || ag.Pins()[0] != "keep CGO_ENABLED=0" {
		t.Fatalf("pin not synced to agent: %v", ag.Pins())
	}
	dbPins, err := store.Pins("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(dbPins) != 1 || dbPins[0].Content != "keep CGO_ENABLED=0" {
		t.Fatalf("pin not persisted: %+v", dbPins)
	}
	typeText(m, "/pin list")
	m.submitInput()
	if !strings.Contains(lastNoticeText(m), "keep CGO_ENABLED=0") {
		t.Fatalf("pin list missing note: %q", lastNoticeText(m))
	}
	typeText(m, "/pin clear")
	m.submitInput()
	if len(m.pins) != 0 || len(ag.Pins()) != 0 {
		t.Fatalf("pins not cleared: model=%v agent=%v", m.pins, ag.Pins())
	}
	dbPins, err = store.Pins("s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(dbPins) != 0 {
		t.Fatalf("pins not cleared from SQLite: %+v", dbPins)
	}

	// /undo list, /undo <turn>, and default latest /undo.
	typeText(m, "/undo list")
	m.submitInput()
	listNotice := lastNoticeText(m)
	if !strings.Contains(listNotice, "turn 1") || !strings.Contains(listNotice, "turn 2") || !strings.Contains(listNotice, "a.txt") {
		t.Fatalf("unexpected /undo list output: %q", listNotice)
	}

	typeText(m, "/undo 1")
	m.submitInput()
	aData, err := os.ReadFile(filepath.Join(root, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(aData) != "original a" {
		t.Fatalf("turn 1 rollback failed: %q", aData)
	}
	if _, err := os.Stat(filepath.Join(root, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected new.txt removed by undo, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "b.txt")); err != nil {
		t.Fatalf("turn 2 file should remain after undoing turn 1: %v", err)
	}
	remaining, err := store.Snapshots("s1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 0 {
		t.Fatalf("expected turn 1 snapshots deleted, got %d", len(remaining))
	}

	typeText(m, "/undo")
	m.submitInput()
	if _, err := os.Stat(filepath.Join(root, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected b.txt removed by latest undo, err=%v", err)
	}
	typeText(m, "/undo")
	m.submitInput()
	if !strings.Contains(lastNoticeText(m), "Nothing to undo") {
		t.Fatalf("expected Nothing to undo, got %q", lastNoticeText(m))
	}

	// /usage aggregates totals and per-model breakdown from agent events.
	m.activeModel = "model-a"
	sendMsg(m, AgentEventMsg{Event: agent.Event{
		Type:  agent.EventUsage,
		Usage: &provider.Usage{InputTokens: 10, OutputTokens: 5, ReasoningTokens: 2, CacheReadTokens: 1, CacheWriteTokens: 1},
	}})
	m.activeModel = "model-b"
	sendMsg(m, AgentEventMsg{Event: agent.Event{
		Type:  agent.EventUsage,
		Usage: &provider.Usage{InputTokens: 20, OutputTokens: 7, ReasoningTokens: 0, CacheReadTokens: 3, CacheWriteTokens: 0},
	}})
	typeText(m, "/usage")
	m.submitInput()
	usageNotice := lastNoticeText(m)
	for _, want := range []string{"Input: 30", "Output: 12", "Reasoning: 2", "Cache read: 4", "cache_read", "Total: 49", "model-a", "model-b"} {
		if !strings.Contains(usageNotice, want) {
			t.Fatalf("/usage output missing %q:\n%s", want, usageNotice)
		}
	}

	// /export writes the transcript relative to the project root.
	m.appendUserBlock("export me")
	sendMsg(m, AgentEventMsg{Event: agent.Event{Type: agent.EventTextDelta, Delta: "exported answer"}})
	typeText(m, "/export out/transcript.md")
	m.submitInput()
	exported, err := os.ReadFile(filepath.Join(root, "out", "transcript.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(exported)
	for _, want := range []string{"# Apollo Session Transcript", "export me", "exported answer"} {
		if !strings.Contains(text, want) {
			t.Fatalf("exported transcript missing %q:\n%s", want, text)
		}
	}
	if !strings.Contains(lastNoticeText(m), "Exported session transcript") {
		t.Fatalf("unexpected export notice: %q", lastNoticeText(m))
	}
}

func TestSlashCompactInitSkillsSetupHelp(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\n\ngo 1.24\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	globalDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(globalDir, "skills", "alpha"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(globalDir, "skills", "alpha", "SKILL.md"),
		[]byte("---\nname: alpha\ndescription: Alpha skill\n---\n\nALPHA BODY\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".apollo", "skills", "beta"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".apollo", "skills", "beta", "SKILL.md"),
		[]byte("---\nname: beta\ndescription: Beta skill\n---\n\nBETA BODY\n"), 0644); err != nil {
		t.Fatal(err)
	}

	fp := &captureProvider{}
	ag := newTestAgent(fp)
	for i := 1; i <= 3; i++ {
		if _, err := ag.Run(context.Background(), fmt.Sprintf("turn %d", i), nil); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.Providers["custom"] = config.Provider{Type: "openai", BaseURL: "http://localhost:1234/v1", APIKey: "super-secret-value"}
	cfg.Models["fake-1"] = config.ThinkingProfile{ThinkingLevels: []string{"none", "high"}}

	m := NewModel(Options{
		Agent:           ag,
		Queue:           agent.NewPromptQueue(),
		Config:          cfg,
		ProjectRoot:     root,
		GlobalConfigDir: globalDir,
		ActiveModel:     "fake-1",
		ActiveProvider:  "custom",
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 120, Height: 40})

	typeText(m, "/compact")
	m.submitInput()
	compactNotice := lastNoticeText(m)
	if !strings.Contains(compactNotice, "Context compacted") || !strings.Contains(compactNotice, "Tujuan & Scope User") {
		t.Fatalf("unexpected /compact notice:\n%s", compactNotice)
	}
	if len(ag.Messages()) == 0 {
		t.Fatal("expected compacted agent history to remain non-empty")
	}

	typeText(m, "/init")
	m.submitInput()
	initNotice := lastNoticeText(m)
	if !strings.Contains(initNotice, "Generated AGENT.md") {
		t.Fatalf("unexpected /init notice: %q", initNotice)
	}
	agentMD, err := os.ReadFile(filepath.Join(root, "AGENT.md"))
	if err != nil {
		t.Fatalf("AGENT.md not generated: %v", err)
	}
	if !strings.Contains(string(agentMD), "Hello from fake provider.") {
		t.Fatalf("AGENT.md missing generated content: %q", agentMD)
	}

	typeText(m, "/skills")
	m.submitInput()
	skillsNotice := lastNoticeText(m)
	for _, want := range []string{"alpha", "Alpha skill", "beta", "Beta skill"} {
		if !strings.Contains(skillsNotice, want) {
			t.Fatalf("/skills output missing %q:\n%s", want, skillsNotice)
		}
	}
	typeText(m, "/skills beta")
	m.submitInput()
	if !strings.Contains(lastNoticeText(m), "BETA BODY") {
		t.Fatalf("/skills <name> did not load body: %q", lastNoticeText(m))
	}

	typeText(m, "/setup")
	m.submitInput()
	setupNotice := lastNoticeText(m)
	for _, want := range []string{"Config file:", "custom", "http://localhost:1234/v1", "API key set", "fake-1"} {
		if !strings.Contains(setupNotice, want) {
			t.Fatalf("/setup output missing %q:\n%s", want, setupNotice)
		}
	}
	if strings.Contains(setupNotice, "super-secret-value") {
		t.Fatalf("/setup leaked API key:\n%s", setupNotice)
	}

	typeText(m, "/help")
	m.submitInput()
	helpNotice := lastNoticeText(m)
	for _, want := range []string{"/undo", "/pin", "/sessions", "/export", "Ctrl+O", "Shift+Tab", "Ctrl+P"} {
		if !strings.Contains(helpNotice, want) {
			t.Fatalf("/help output missing %q:\n%s", want, helpNotice)
		}
	}
}

func TestSlashModeModelThinkHandlers(t *testing.T) {
	fp := &captureProvider{}
	ag := newTestAgent(fp)
	cfg := config.Default()
	cfg.Models["model-b"] = config.ThinkingProfile{ThinkingLevels: []string{"none", "low", "medium", "high", "xhigh", "max"}}
	m := NewModel(Options{
		Agent:          ag,
		Queue:          agent.NewPromptQueue(),
		ActiveModel:    "model-a",
		ActiveProvider: "capture",
		PermissionMode: tools.ModeNormal,
		Config:         cfg,
		Models: []ModelOption{
			{Provider: "capture", Model: "model-a", Label: "Model A"},
			{Provider: "capture", Model: "model-b", Label: "Model B"},
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	typeText(m, "/mode")
	m.submitInput()
	if m.ActivePicker() != PickerMode {
		t.Fatalf("expected PickerMode, got %s", m.ActivePicker())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	typeText(m, "/mode plan")
	m.submitInput()
	if m.Mode() != tools.ModePlan {
		t.Fatalf("expected Plan mode, got %s", m.Mode())
	}

	typeText(m, "/model")
	m.submitInput()
	if m.ActivePicker() != PickerModel || len(m.pickerItems) != 2 {
		t.Fatalf("expected PickerModel with 2 items, picker=%s items=%d", m.ActivePicker(), len(m.pickerItems))
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	typeText(m, "/model model-b")
	m.submitInput()
	if m.ActiveModelName() != "model-b" {
		t.Fatalf("expected model-b after /model model-b, got %s", m.ActiveModelName())
	}

	typeText(m, "/think")
	m.submitInput()
	if m.ActivePicker() != PickerThinking {
		t.Fatalf("expected PickerThinking from /think, got %s", m.ActivePicker())
	}
	if len(m.pickerItems) != 6 {
		t.Fatalf("expected 6 auto-detected thinking levels, got %d", len(m.pickerItems))
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	typeText(m, "/think high")
	m.submitInput()
	if m.ActiveThinkingLevel() != provider.ThinkingHigh {
		t.Fatalf("expected high thinking, got %s", m.ActiveThinkingLevel())
	}

	typeText(m, "/does-not-exist")
	m.submitInput()
	if !strings.Contains(lastNoticeText(m), "Unknown slash command") {
		t.Fatalf("expected unknown command notice, got %q", lastNoticeText(m))
	}
}

</file>

<file path="internal/tui/input_test.go">
package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func typeRunes(m *Model, text string) {
	for _, r := range text {
		sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func TestEnterSubmitsMessageInsteadOfOpeningModelPicker(t *testing.T) {
	q := agent.NewPromptQueue()
	m := NewModel(Options{
		Queue:          q,
		ActiveProvider: "tokenrouter",
		ActiveModel:    "openai/gpt-6-luna",
		Models: []ModelOption{
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna", Label: "openai/gpt-6-luna"},
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna-alt", Label: "openai/gpt-6-luna-alt"},
		},
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingNone,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.agentRunning = true

	typeRunes(m, "hello world")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})

	if m.ActivePicker() != PickerNone {
		t.Fatalf("Enter must submit input, not open picker %q", m.ActivePicker())
	}
	if q.Len() != 1 {
		t.Fatalf("expected message queued on Enter, queue len=%d", q.Len())
	}
	if m.InputValue() != "" {
		t.Fatalf("expected input cleared after Enter, got %q", m.InputValue())
	}
}

func TestTypedSlashCommandsExecuteOnEnter(t *testing.T) {
	m := NewModel(Options{
		ActiveProvider: "tokenrouter",
		ActiveModel:    "openai/gpt-6-luna",
		Models: []ModelOption{
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna", Label: "openai/gpt-6-luna"},
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna-alt", Label: "openai/gpt-6-luna-alt"},
		},
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingNone,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	// Typing "/mode" keeps autocomplete active, but Enter must execute the
	// exact command instead of accepting completion or opening the model picker.
	typeRunes(m, "/mode")
	if kind, _, _ := m.AutocompleteState(); kind != AutocompleteCommand {
		t.Fatalf("expected slash autocomplete active, got %q", kind)
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActivePicker() != PickerMode {
		t.Fatalf("expected PickerMode after Enter, got %q", m.ActivePicker())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	// Typing a partial command + Enter still accepts the completion.
	typeRunes(m, "/mo")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.InputValue() != "/mode " {
		t.Fatalf("expected partial autocomplete acceptance, got %q", m.InputValue())
	}
	typeText(m, "")

	// "/model" opens the model picker and starts on the active model.
	typeRunes(m, "/model")
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActivePicker() != PickerModel {
		t.Fatalf("expected PickerModel after Enter, got %q", m.ActivePicker())
	}
	if m.pickerCursor != 0 || m.pickerItems[0].Model != "openai/gpt-6-luna" {
		t.Fatalf("expected active model selected, cursor=%d items=%+v", m.pickerCursor, m.pickerItems)
	}
}

func TestCtrlPOpensModelPicker(t *testing.T) {
	m := NewModel(Options{
		ActiveProvider: "tokenrouter",
		ActiveModel:    "openai/gpt-6-luna",
		Models: []ModelOption{
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna", Label: "openai/gpt-6-luna"},
			{Provider: "tokenrouter", Model: "openai/gpt-6-luna-alt", Label: "openai/gpt-6-luna-alt"},
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.ActivePicker() != PickerModel {
		t.Fatalf("expected PickerModel from Ctrl+P, got %q", m.ActivePicker())
	}
}

func TestTextareaShowsSinglePromptMarkerForWrappedInput(t *testing.T) {
	m := NewModel(Options{ActiveModel: "openai/gpt-6-luna"})
	sendMsg(m, tea.WindowSizeMsg{Width: 36, Height: 20})
	typeRunes(m, strings.Repeat("long wrapped prompt text ", 8))
	view := m.input.View()
	if count := strings.Count(view, "›"); count != 1 {
		t.Fatalf("expected exactly one prompt marker, got %d:\n%s", count, view)
	}
}

func TestAssistantUsesModelNameAndShowsLoadingSpinner(t *testing.T) {
	now := time.Unix(1700000000, 0)
	m := NewModel(Options{
		ActiveModel:    "openai/gpt-6-luna",
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingNone,
		Now:            func() time.Time { return now },
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	m.agentRunning = true
	m.runStartedAt = now
	m.refreshViewport(true)
	loading := m.View()
	if !strings.Contains(loading, spinnerFrames[0]) ||
		!strings.Contains(loading, "openai/gpt-6-luna is thinking...") ||
		!strings.Contains(loading, "[Esc to cancel]") {
		t.Fatalf("expected loading indicator while waiting for model:\n%s", loading)
	}

	// Spinner ticks advance the animation frame.
	sendMsg(m, spinnerTickMsg{})
	if m.spinnerFrame != 1 {
		t.Fatalf("expected spinner frame 1 after tick, got %d", m.spinnerFrame)
	}
	if !strings.Contains(m.View(), spinnerFrames[1]) {
		t.Fatalf("expected updated spinner frame in view:\n%s", m.View())
	}

	// First streamed text replaces the loading line and labels the response
	// with the actual model name instead of the generic app name.
	sendMsg(m, AgentEventMsg{Event: agent.Event{Type: agent.EventTextDelta, Delta: "Hello!"}})
	view := m.View()
	if strings.Contains(view, "is thinking...") {
		t.Fatalf("loading indicator should disappear once text streams:\n%s", view)
	}
	if strings.Contains(view, "Apollo:") {
		t.Fatalf("assistant response should use model label, not Apollo:\n%s", view)
	}
	if !strings.Contains(view, "openai/gpt-6-luna:") || !strings.Contains(view, "Hello") {
		t.Fatalf("expected model name and response in view:\n%s", view)
	}
	for _, blk := range m.Blocks() {
		if blk.Kind == BlockAssistant && (blk.Title != "openai/gpt-6-luna" || blk.Content != "Hello!") {
			t.Fatalf("expected assistant block titled with model and streamed content, got %+v", blk)
		}
	}

	m.finishRunningBlocks()
	m.agentRunning = false
}

func TestThinkingBlockCanExpandAndCollapseWhileRunning(t *testing.T) {
	m := NewModel(Options{ActiveModel: "openai/gpt-6-luna"})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.agentRunning = true
	m.runStartedAt = m.now()

	sendMsg(m, AgentEventMsg{Event: agent.Event{Type: agent.EventThinkingDelta, Delta: "reasoning secret"}})
	view := m.View()
	if !strings.Contains(view, "Thinking...") || strings.Contains(view, "reasoning secret") {
		t.Fatalf("expected collapsed running thinking block:\n%s", view)
	}
	if !strings.Contains(view, "[Ctrl+O to expand]") {
		t.Fatalf("expected expand hint on thinking block:\n%s", view)
	}

	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	view = m.View()
	if !strings.Contains(view, "reasoning secret") || !strings.Contains(view, "[Ctrl+O to collapse]") {
		t.Fatalf("expected expanded thinking content:\n%s", view)
	}

	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	view = m.View()
	if strings.Contains(view, "reasoning secret") {
		t.Fatalf("expected thinking content collapsed again:\n%s", view)
	}

	m.finishRunningBlocks()
	m.agentRunning = false
}

func TestStatusBarAndPromptLayoutStayCompact(t *testing.T) {
	m := NewModel(Options{ActiveModel: "openai/gpt-6-luna"})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	view := m.View()
	if got := lipgloss.Height(view); got > 30 {
		t.Fatalf("view overflows 30-row terminal: height=%d", got)
	}
	lines := strings.Split(view, "\n")
	status := lines[len(lines)-1]
	if got := lipgloss.Width(status); got != 100 {
		t.Fatalf("status bar should span terminal width 100, got %d", got)
	}
	if inputH := m.input.Height(); inputH != 3 {
		t.Fatalf("prompt composer must stay compact at 3 rows, got %d", inputH)
	}
	if vpH := m.viewport.Height; vpH < 20 {
		t.Fatalf("chat viewport should absorb the unused terminal rows, height=%d", vpH)
	}
	if got := lipgloss.Width(m.View()); got > 100 {
		t.Fatalf("view overflows 100-column terminal: width=%d", got)
	}

	for i := 0; i < 60; i++ {
		m.appendNotice("conversation line", false)
	}
	m.refreshViewport(true)
	if inputH := m.input.Height(); inputH != 3 {
		t.Fatalf("prompt should stay 3 rows with a full chat log, got %d", inputH)
	}
	if got := lipgloss.Height(m.View()); got > 30 {
		t.Fatalf("view overflows with full chat log: height=%d", got)
	}
}

func TestThinkCommandOpensAutoDetectedPicker(t *testing.T) {
	cfg := config.Default()
	cfg.Models["fake-1"] = config.ThinkingProfile{ThinkingLevels: []string{"none", "low", "high"}}
	m := NewModel(Options{
		ActiveModel:    "fake-1",
		ActiveProvider: "capture",
		ThinkingLevel:  provider.ThinkingNone,
		Config:         cfg,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	typeText(m, "/think")
	m.submitInput()
	if m.ActivePicker() != PickerThinking {
		t.Fatalf("expected PickerThinking from /think, got %s", m.ActivePicker())
	}
	if len(m.pickerItems) != 3 {
		t.Fatalf("expected 3 auto-detected thinking levels, got %d: %+v", len(m.pickerItems), m.pickerItems)
	}
	if m.pickerItems[0].Thinking != provider.ThinkingNone ||
		m.pickerItems[1].Thinking != provider.ThinkingLow ||
		m.pickerItems[2].Thinking != provider.ThinkingHigh {
		t.Fatalf("unexpected thinking picker order: %+v", m.pickerItems)
	}
	if m.pickerCursor != 0 {
		t.Fatalf("expected cursor on active level none, got %d", m.pickerCursor)
	}

	// Navigate and select interactively without typing a level argument.
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActiveThinkingLevel() != provider.ThinkingHigh || m.ActivePicker() != PickerNone {
		t.Fatalf("expected high selected and picker closed, level=%s picker=%s", m.ActiveThinkingLevel(), m.ActivePicker())
	}

	// Re-opening starts on the newly active level.
	typeText(m, "/think")
	m.submitInput()
	if m.ActivePicker() != PickerThinking || m.pickerCursor != 2 {
		t.Fatalf("expected picker cursor on current high, picker=%s cursor=%d", m.ActivePicker(), m.pickerCursor)
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})

	// Unsupported direct level is rejected instead of silently drifting.
	typeText(m, "/think high")
	m.submitInput()
	if m.ActiveThinkingLevel() != provider.ThinkingHigh {
		t.Fatalf("expected direct supported /think high to stay high, got %s", m.ActiveThinkingLevel())
	}
	typeText(m, "/think max")
	m.submitInput()
	if m.ActiveThinkingLevel() != provider.ThinkingHigh || !strings.Contains(lastNoticeText(m), "not available") {
		t.Fatalf("expected /think max rejected, level=%s notice=%q", m.ActiveThinkingLevel(), lastNoticeText(m))
	}
}

func TestThinkPickerHonorsConfigLimitedModel(t *testing.T) {
	cfg := config.Default()
	cfg.Models["openai/gpt-6-luna"] = config.ThinkingProfile{ThinkingLevels: []string{"none"}}
	m := NewModel(Options{
		ActiveModel:    "openai/gpt-6-luna",
		ActiveProvider: "tokenrouter",
		Config:         cfg,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	typeText(m, "/think")
	m.submitInput()
	if m.ActivePicker() != PickerThinking || len(m.pickerItems) != 1 || m.pickerItems[0].Thinking != provider.ThinkingNone {
		t.Fatalf("expected only configured none level, picker=%s items=%+v", m.ActivePicker(), m.pickerItems)
	}
}

func TestRenderMarkdownDoesNotLeakTerminalQueryResponses(t *testing.T) {
	out := RenderMarkdown("# Hello\n\nSome **bold** text.", 60)
	if strings.Contains(out, "]11;") || strings.Contains(out, ";rgb:") {
		t.Fatalf("markdown rendering leaked terminal response bytes: %q", out)
	}
}

func TestModelPickerScrollsAndFitsTerminal(t *testing.T) {
	const total = 45
	models := make([]ModelOption, 0, total)
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("model-%02d", i)
		models = append(models, ModelOption{Provider: "tokenrouter", Model: id, Label: id})
	}
	active := "model-30"
	m := NewModel(Options{
		ActiveProvider: "tokenrouter",
		ActiveModel:    active,
		Models:         models,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 20})
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.ActivePicker() != PickerModel {
		t.Fatalf("expected PickerModel, got %q", m.ActivePicker())
	}
	if m.pickerCursor != 30 {
		t.Fatalf("expected cursor on active model 30, got %d", m.pickerCursor)
	}

	view := m.View()
	if got := lipgloss.Height(view); got > 20 {
		t.Fatalf("picker view overflows terminal: height=%d:\n%s", got, view)
	}
	if !strings.Contains(view, "model-30") || !strings.Contains(view, "31/45") {
		t.Fatalf("selected model not visible in picker:\n%s", view)
	}

	// Scrolling up must move the cursor and keep the selection in view.
	sendKey(m, tea.KeyMsg{Type: tea.KeyUp})
	if m.pickerCursor != 29 {
		t.Fatalf("expected cursor 29 after Up, got %d", m.pickerCursor)
	}
	if view = m.View(); !strings.Contains(view, "model-29") || strings.Contains(view, "model-30") {
		// model-30 may still be in the window if centered; only require model-29.
		if !strings.Contains(view, "model-29") {
			t.Fatalf("cursor row not visible after Up:\n%s", view)
		}
	}

	sendKey(m, tea.KeyMsg{Type: tea.KeyEnd})
	if m.pickerCursor != total-1 {
		t.Fatalf("expected cursor %d after End, got %d", total-1, m.pickerCursor)
	}
	if view = m.View(); !strings.Contains(view, "model-44") || !strings.Contains(view, "45/45") {
		t.Fatalf("last model not visible after End:\n%s", view)
	}
	if got := lipgloss.Height(view); got > 20 {
		t.Fatalf("picker view overflows after End: height=%d", got)
	}

	sendKey(m, tea.KeyMsg{Type: tea.KeyHome})
	if m.pickerCursor != 0 {
		t.Fatalf("expected cursor 0 after Home, got %d", m.pickerCursor)
	}
	if view = m.View(); !strings.Contains(view, "model-00") || !strings.Contains(view, "1/45") {
		t.Fatalf("first model not visible after Home:\n%s", view)
	}
}

</file>

<file path="internal/tui/model.go">
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const doubleCtrlCWindow = 2 * time.Second

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// SlashActionOutcome allows an external command router (wired in later phases)
// to execute or hand off a slash command while keeping TUI state synchronized.
type SlashActionOutcome struct {
	Handled       bool
	Notice        string
	IsError       bool
	ClearChat     bool
	NewSessionID  string
	NewTitle      string
	NewMode       tools.PermissionMode
	NewProvider   string
	NewModel      string
	NewThinking   provider.ThinkingLevel
	UsedTokens    int
	MaxTokens     int
	OpenPicker    PickerKind
	PickerItems   []PickerItem
	PendingAdmin  bool
	ReplacePins   bool
	Pins          []string
	Quit          bool
	ForwardPrompt string
}

// SlashHandler processes slash commands entered in the TUI input box.
type SlashHandler func(ctx context.Context, raw string, model *Model) (SlashActionOutcome, error)

// Model is the full-screen Bubble Tea TUI model for Apollo.
type Model struct {
	opts   Options
	styles Styles

	width  int
	height int
	ready  bool

	viewport viewport.Model
	input    textarea.Model

	blocks         []ChatBlock
	activeStreamID string
	activeThinkID  string
	toolBlockByID  map[string]int
	queuedBlockBy  map[string]int

	agentRunning bool
	cancelRun    context.CancelFunc
	runSeq       int
	runStartedAt time.Time
	spinnerFrame int

	activeProvider  string
	activeModel     string
	permissionMode  tools.PermissionMode
	thinkingLevel   provider.ThinkingLevel
	usedContext     int
	maxContext      int
	pins            []string
	sessionID       string
	sessionTitle    string
	usageByModel    map[string]usageTotals
	usageModelOrder []string

	pickerKind   PickerKind
	pickerItems  []PickerItem
	pickerCursor int
	pendingAdmin bool

	approvalQueue []ApprovalPrompt

	projectFiles []string
	commands     []SlashCommandMeta
	acKind       AutocompleteKind
	acCandidates []AutocompleteCandidate
	acCursor     int
	acStart      int
	acEnd        int

	slashHandler SlashHandler
	eventSender  func(tea.Msg)
	runCtx       context.Context
	nextBlockID  int
	lastCtrlC    time.Time
	now          func() time.Time
	quitting     bool
}

// NewModel initializes the TUI model with alternate-screen components.
func NewModel(opts Options, slashHandler ...SlashHandler) *Model {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	mode := opts.PermissionMode
	if mode == "" {
		mode = tools.ModeNormal
	}
	think := opts.ThinkingLevel
	if think == "" {
		think = provider.ThinkingNone
	}

	cmds := opts.Commands
	if len(cmds) == 0 {
		cmds = DefaultSlashCommands()
	}

	maxCtx := opts.MaxContextTokens
	if maxCtx <= 0 {
		maxCtx = 128000
	}

	ta := textarea.New()
	ta.Placeholder = "Ask Apollo... (@file, /command; Enter send/queue, Shift+Tab mode, Ctrl+P model, Alt+T think, Ctrl+O expand)"
	ta.Prompt = "› "
	// Show the prompt marker only on the first visual line; continuation and
	// wrapped lines are indented to align with the text.
	ta.SetPromptFunc(2, func(lineIdx int) string {
		if lineIdx == 0 {
			return "› "
		}
		return "  "
	})
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.SetHeight(3)
	ta.Focus()

	vp := viewport.New(80, 20)

	var handler SlashHandler
	if len(slashHandler) > 0 {
		handler = slashHandler[0]
	} else {
		handler = NewDefaultSlashHandler()
	}

	m := &Model{
		opts:           opts,
		styles:         DefaultStyles(),
		width:          80,
		height:         24,
		viewport:       vp,
		input:          ta,
		toolBlockByID:  make(map[string]int),
		queuedBlockBy:  make(map[string]int),
		activeProvider: strings.TrimSpace(opts.ActiveProvider),
		activeModel:    strings.TrimSpace(opts.ActiveModel),
		permissionMode: mode,
		thinkingLevel:  think,
		usedContext:    opts.UsedContext,
		maxContext:     maxCtx,
		pins:           append([]string(nil), opts.InitialPins...),
		sessionID:      strings.TrimSpace(opts.SessionID),
		sessionTitle:   strings.TrimSpace(opts.SessionTitle),
		usageByModel:   make(map[string]usageTotals),
		commands:       cmds,
		slashHandler:   handler,
		runCtx:         context.Background(),
		now:            nowFn,
	}

	if m.activeModel == "" {
		m.activeModel = strings.TrimSpace(opts.Config.Model)
	}
	if m.activeProvider == "" {
		m.activeProvider = strings.TrimSpace(opts.Config.Provider)
	}
	if opts.Agent != nil {
		// The model's initial mode and thinking level are authoritative for the
		// agent so the status bar and request parameters never drift apart.
		opts.Agent.SetPermissionMode(mode)
		opts.Agent.SetThinkingLevel(think)
		opts.Agent.SetPins(m.pins)
	}

	m.syncPromptQueueVisuals()
	m.refreshViewport(true)
	return m
}

// Init starts initial background file scan for @file autocomplete.
func (m *Model) Init() tea.Cmd {
	root := m.opts.ProjectRoot
	return tea.Batch(
		textarea.Blink,
		func() tea.Msg {
			return ProjectFilesLoadedMsg{Files: CollectProjectFiles(root, 300)}
		},
	)
}

// SetProjectFiles updates cached project files used by @file autocomplete.
func (m *Model) SetProjectFiles(files []string) {
	m.projectFiles = append([]string(nil), files...)
	m.updateAutocomplete()
}

// SetConfig updates runtime config reference.
func (m *Model) SetConfig(cfg config.Config) {
	m.opts.Config = cfg
}

// SetEventSender installs the sink used to deliver asynchronous agent events
// back into the Bubble Tea event loop. The runner installs program.Send.
func (m *Model) SetEventSender(send func(tea.Msg)) {
	m.eventSender = send
}

// SetRunContext sets the parent context for agent runs started from this
// model. The runner binds it to the Bubble Tea program lifecycle.
func (m *Model) SetRunContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.runCtx = ctx
}

func (m *Model) parentContext() context.Context {
	if m.runCtx == nil {
		return context.Background()
	}
	return m.runCtx
}

func (m *Model) newBlockID(prefix string) string {
	m.nextBlockID++
	return fmt.Sprintf("%s-%d", prefix, m.nextBlockID)
}

// Mode returns the current permission mode.
func (m *Model) Mode() tools.PermissionMode {
	return m.permissionMode
}

// ActiveModelName returns the currently selected model ID.
func (m *Model) ActiveModelName() string {
	return m.activeModel
}

// ActiveThinkingLevel returns the currently selected thinking level.
func (m *Model) ActiveThinkingLevel() provider.ThinkingLevel {
	return m.thinkingLevel
}

// Blocks returns a snapshot of chat blocks (useful for tests and inspection).
func (m *Model) Blocks() []ChatBlock {
	out := make([]ChatBlock, len(m.blocks))
	copy(out, m.blocks)
	return out
}

// IsRunning reports whether an agent turn is currently executing.
func (m *Model) IsRunning() bool {
	return m.agentRunning
}

// InputValue returns current text inside the input box.
func (m *Model) InputValue() string {
	return m.input.Value()
}

// ActivePicker returns the currently open modal picker kind.
func (m *Model) ActivePicker() PickerKind {
	return m.pickerKind
}

// AutocompleteState returns active autocomplete kind and candidate count.
func (m *Model) AutocompleteState() (AutocompleteKind, []AutocompleteCandidate, int) {
	return m.acKind, m.acCandidates, m.acCursor
}

// MakeApprovalFunc returns an ApprovalFunc that routes tool permission prompts
// into the TUI's modal approval queue safely.
func (m *Model) MakeApprovalFunc(send func(tea.Msg)) tools.ApprovalFunc {
	return func(ctx context.Context, req tools.ApprovalRequest) (bool, error) {
		replyCh := make(chan bool, 1)
		msg := ApprovalRequestMsg{
			Ctx:     ctx,
			Request: req,
			ReplyCh: replyCh,
		}
		if send != nil {
			send(msg)
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case approved := <-replyCh:
			return approved, nil
		}
	}
}

// Update handles Bubble Tea messages, keyboard shortcuts, pickers, and streaming events.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch ev := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = maxInt(ev.Width, 20)
		m.height = maxInt(ev.Height, 8)
		m.ready = true
		m.refreshViewport(false)
		return m, nil

	case ProjectFilesLoadedMsg:
		m.SetProjectFiles(ev.Files)
		return m, nil

	case SessionsLoadedMsg:
		if ev.Err != nil {
			m.appendNotice("Failed to load sessions: "+ev.Err.Error(), true)
			m.refreshViewport(true)
			return m, nil
		}
		m.openPicker(PickerSessions, sessionPickerItems(ev.Sessions), false)
		return m, nil

	case StatusNoticeMsg:
		m.appendNotice(ev.Text, ev.IsError)
		m.refreshViewport(true)
		return m, nil

	case SessionSwitchedMsg:
		m.sessionID = ev.SessionID
		m.sessionTitle = ev.Title
		if ev.ClearLog {
			m.blocks = nil
			m.toolBlockByID = make(map[string]int)
			m.queuedBlockBy = make(map[string]int)
			m.activeStreamID = ""
			m.activeThinkID = ""
			m.usedContext = 0
		}
		m.refreshViewport(true)
		return m, nil

	case ApprovalRequestMsg:
		if ev.Ctx != nil && ev.Ctx.Err() != nil {
			select {
			case ev.ReplyCh <- false:
			default:
			}
			return m, nil
		}
		m.approvalQueue = append(m.approvalQueue, ApprovalPrompt{
			Request: ev.Request,
			ReplyCh: ev.ReplyCh,
		})
		if m.pickerKind != PickerApproval {
			m.presentNextApproval()
		}
		return m, nil

	case AgentEventMsg:
		m.promoteDrainedQueued()
		m.handleAgentEvent(ev.Event)
		m.refreshViewport(true)
		return m, nil

	case AgentRunDoneMsg:
		m.agentRunning = false
		m.cancelRun = nil
		m.runStartedAt = time.Time{}
		m.finishRunningBlocks()
		m.promoteDrainedQueued()
		m.syncPromptQueueVisuals()
		if ev.Err != nil && ev.Err != context.Canceled {
			m.appendNotice("Agent error: "+ev.Err.Error(), true)
		}
		startedFollowUp := false
		if ev.Err == nil {
			startedFollowUp = m.flushQueuedAfterRun()
		}
		m.refreshViewport(true)
		if startedFollowUp {
			return m, m.spinnerTickCmd()
		}
		return m, nil

	case spinnerTickMsg:
		if !m.agentRunning {
			return m, nil
		}
		m.spinnerFrame = (m.spinnerFrame + 1) % len(spinnerFrames)
		m.refreshViewport(false)
		return m, m.spinnerTickCmd()

	case tea.KeyMsg:
		return m.handleKeyMsg(ev)
	}

	var cmd tea.Cmd
	if m.pickerKind == PickerNone {
		m.input, cmd = m.input.Update(msg)
		m.updateAutocomplete()
	}
	return m, cmd
}

func (m *Model) handleKeyMsg(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Double Ctrl+C always exits cleanly from any state.
	if key.Type == tea.KeyCtrlC || key.String() == "ctrl+c" {
		now := m.now()
		if !m.lastCtrlC.IsZero() && now.Sub(m.lastCtrlC) <= doubleCtrlCWindow {
			m.cancelActiveRun()
			m.resolvePendingApprovals(false)
			m.quitting = true
			return m, tea.Quit
		}
		m.lastCtrlC = now
		if m.pickerKind != PickerNone {
			m.closeActivePicker(false)
			m.appendNotice("Press Ctrl+C again within 2s to exit Apollo.", false)
			m.refreshViewport(true)
			return m, nil
		}
		if strings.TrimSpace(m.input.Value()) != "" {
			m.input.Reset()
			m.clearAutocomplete()
		}
		m.appendNotice("Input cleared. Press Ctrl+C again within 2s to exit.", false)
		m.refreshViewport(true)
		return m, nil
	}

	// Reset double-Ctrl+C timer on any other key.
	m.lastCtrlC = time.Time{}

	// Handle active modal picker first.
	if m.pickerKind != PickerNone {
		return m.handlePickerKey(key)
	}

	// Global shortcuts.
	switch {
	case key.Type == tea.KeyEsc || key.String() == "esc":
		if m.acKind != AutocompleteNone {
			m.clearAutocomplete()
			return m, nil
		}
		if m.agentRunning {
			m.cancelActiveRun()
			m.appendNotice("Stopping active stream/tool...", false)
			m.refreshViewport(true)
		}
		return m, nil

	case key.String() == "shift+tab":
		m.cyclePermissionMode()
		m.refreshViewport(false)
		return m, nil

	// Note: KeyCtrlM is an alias for KeyEnter (carriage return) in terminals,
	// so it must never be used as a shortcut. Use Ctrl+P for the model picker.
	case key.Type == tea.KeyCtrlP || key.String() == "ctrl+p":
		m.openModelPicker()
		return m, nil

	case key.String() == "alt+t" || key.String() == "alt+T":
		m.cycleThinkingLevel()
		m.refreshViewport(false)
		return m, nil

	case key.Type == tea.KeyCtrlO || key.String() == "ctrl+o":
		m.toggleLatestCollapsible()
		m.refreshViewport(true)
		return m, nil

	case key.Type == tea.KeyUp || key.String() == "up":
		if m.acKind != AutocompleteNone {
			if m.acCursor > 0 {
				m.acCursor--
			}
			return m, nil
		}
		if strings.TrimSpace(m.input.Value()) == "" {
			if m.popLastQueuedToInput() {
				m.refreshViewport(true)
				return m, nil
			}
		}

	case key.Type == tea.KeyDown || key.String() == "down":
		if m.acKind != AutocompleteNone {
			if m.acCursor < len(m.acCandidates)-1 {
				m.acCursor++
			}
			return m, nil
		}

	case key.Type == tea.KeyTab || key.String() == "tab":
		if m.acKind != AutocompleteNone && len(m.acCandidates) > 0 {
			m.acceptAutocomplete(m.acCandidates[m.acCursor])
			return m, nil
		}

	case (key.Type == tea.KeyEnter || key.String() == "enter") && !key.Alt:
		// If the user already typed a complete slash command (for example
		// "/mode" even though "/model" also shares that prefix), Enter should
		// execute it instead of only completing it. Partial input still
		// accepts the highlighted autocomplete candidate.
		if m.acKind == AutocompleteCommand && m.hasExactSlashAutocomplete() {
			m.clearAutocomplete()
			return m.submitInput()
		}
		if m.acKind != AutocompleteNone && len(m.acCandidates) > 0 {
			m.acceptAutocomplete(m.acCandidates[m.acCursor])
			return m, nil
		}
		return m.submitInput()
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(key)
	m.updateAutocomplete()
	return m, cmd
}

func (m *Model) handlePickerKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.pickerKind == PickerApproval {
		switch strings.ToLower(key.String()) {
		case "y":
			m.closeActivePicker(true)
			return m, nil
		case "n", "esc":
			m.closeActivePicker(false)
			return m, nil
		case "up", "k":
			if m.pickerCursor > 0 {
				m.pickerCursor--
			}
			return m, nil
		case "down", "j":
			if m.pickerCursor < len(m.pickerItems)-1 {
				m.pickerCursor++
			}
			return m, nil
		case "enter":
			if len(m.pickerItems) > 0 && m.pickerCursor >= 0 && m.pickerCursor < len(m.pickerItems) {
				chosen := m.pickerItems[m.pickerCursor]
				m.closeActivePicker(chosen.ID == "approve" || chosen.ID == "confirm-admin")
			}
			return m, nil
		}
		return m, nil
	}

	switch {
	case key.Type == tea.KeyEsc || key.String() == "esc":
		m.closeActivePicker(false)
		return m, nil

	case key.Type == tea.KeyUp || key.String() == "up" || key.String() == "k":
		if m.pickerCursor > 0 {
			m.pickerCursor--
		}
		return m, nil

	case key.Type == tea.KeyDown || key.String() == "down" || key.String() == "j":
		if m.pickerCursor < len(m.pickerItems)-1 {
			m.pickerCursor++
		}
		return m, nil

	case key.Type == tea.KeyPgUp || key.String() == "pgup":
		m.pickerCursor = maxInt(m.pickerCursor-m.pickerPageSize(), 0)
		return m, nil

	case key.Type == tea.KeyPgDown || key.String() == "pgdown":
		if n := len(m.pickerItems); n > 0 {
			m.pickerCursor = minInt(m.pickerCursor+m.pickerPageSize(), n-1)
		}
		return m, nil

	case key.Type == tea.KeyHome || key.String() == "home":
		m.pickerCursor = 0
		return m, nil

	case key.Type == tea.KeyEnd || key.String() == "end":
		if n := len(m.pickerItems); n > 0 {
			m.pickerCursor = n - 1
		}
		return m, nil

	case key.Type == tea.KeyEnter || key.String() == "enter":
		if len(m.pickerItems) > 0 && m.pickerCursor >= 0 && m.pickerCursor < len(m.pickerItems) {
			chosen := m.pickerItems[m.pickerCursor]
			m.applyPickerSelection(chosen)
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) openPicker(kind PickerKind, items []PickerItem, pendingAdmin bool) {
	m.pickerKind = kind
	m.pickerItems = items
	m.pickerCursor = 0
	m.pendingAdmin = pendingAdmin
}

func (m *Model) closeActivePicker(approved bool) {
	kind := m.pickerKind
	wasAdmin := m.pendingAdmin
	m.pickerKind = PickerNone
	m.pickerItems = nil
	m.pickerCursor = 0
	m.pendingAdmin = false

	if kind == PickerApproval && len(m.approvalQueue) > 0 {
		cur := m.approvalQueue[0]
		m.approvalQueue = m.approvalQueue[1:]
		select {
		case cur.ReplyCh <- approved:
		default:
		}
		if len(m.approvalQueue) > 0 {
			m.presentNextApproval()
		}
		m.refreshViewport(true)
		return
	}

	if wasAdmin {
		if approved {
			m.setPermissionMode(tools.ModeAdmin)
			m.appendNotice("Admin mode enabled (unrestricted access active).", true)
		} else {
			m.appendNotice("Admin mode activation canceled.", false)
		}
		m.refreshViewport(true)
	}
}

func (m *Model) presentNextApproval() {
	if len(m.approvalQueue) == 0 {
		return
	}
	next := m.approvalQueue[0]
	label := next.Request.Summary
	if strings.TrimSpace(label) == "" {
		label = fmt.Sprintf("Allow %s on %s?", next.Request.ToolName, next.Request.Path)
	}
	m.pickerKind = PickerApproval
	m.pickerItems = []PickerItem{
		{ID: "approve", Label: "[y] Approve", Detail: label},
		{ID: "deny", Label: "[n] Deny", Detail: "Block tool execution"},
	}
	m.pickerCursor = 0
}

func (m *Model) resolvePendingApprovals(approved bool) {
	for _, ap := range m.approvalQueue {
		select {
		case ap.ReplyCh <- approved:
		default:
		}
	}
	m.approvalQueue = nil
}

func (m *Model) openModelPicker() {
	items := modelPickerItems(m)
	m.openPicker(PickerModel, items, false)
	for i, item := range items {
		if item.Model == m.activeModel &&
			(item.Provider == "" || m.activeProvider == "" || item.Provider == m.activeProvider) {
			m.pickerCursor = i
			break
		}
	}
}

func (m *Model) applyPickerSelection(item PickerItem) {
	kind := m.pickerKind
	m.pickerKind = PickerNone
	m.pickerItems = nil
	m.pickerCursor = 0
	m.pendingAdmin = false

	switch kind {
	case PickerModel:
		if item.Model != "" {
			if err := m.selectModel(item.Provider, item.Model); err != nil {
				m.appendNotice("Model switch failed: "+err.Error(), true)
			} else {
				m.appendNotice(fmt.Sprintf("Switched model to %s (%s)", m.activeModel, nonEmptyOr(m.activeProvider, "default")), false)
			}
		}
	case PickerThinking:
		m.setThinkingLevel(item.Thinking)
		m.appendNotice(fmt.Sprintf("Thinking level set to %s", FormatThinkLabel(m.thinkingLevel)), false)
	case PickerMode:
		mode := item.Mode
		if mode == "" {
			if parsed, ok := tools.ParsePermissionMode(strings.TrimPrefix(item.ID, "mode-")); ok {
				mode = parsed
			}
		}
		if mode != "" {
			m.requestPermissionMode(mode)
		}
	case PickerSessions:
		if err := m.switchSession(item.ID); err != nil {
			m.appendNotice("Failed to load session: "+err.Error(), true)
		} else {
			m.appendNotice(fmt.Sprintf("Loaded session %s", item.ID), false)
		}
	}
	m.refreshViewport(true)
}

// requestPermissionMode switches permission mode, requiring explicit user
// confirmation before entering Admin mode from any other mode.
func (m *Model) requestPermissionMode(mode tools.PermissionMode) {
	if mode == tools.ModeAdmin && m.permissionMode != tools.ModeAdmin {
		m.openPicker(PickerApproval, []PickerItem{
			{ID: "confirm-admin", Label: "[y] Enable Admin Mode", Detail: "Bypasses project boundary & confirmation prompts"},
			{ID: "cancel-admin", Label: "[n] Keep Current Mode", Detail: "Cancel Admin mode"},
		}, true)
		return
	}
	m.setPermissionMode(mode)
	m.appendNotice("Permission mode set to "+FormatModeLabel(mode), false)
}

func (m *Model) setThinkingLevel(level provider.ThinkingLevel) {
	if level == "" {
		level = provider.ThinkingNone
	}
	m.thinkingLevel = level
	if m.opts.Agent != nil {
		m.opts.Agent.SetThinkingLevel(level)
	}
}

// selectModel switches the active provider adapter (when it changes) and model
// ID without discarding conversation history. It is atomic: a provider build
// failure leaves the current provider and model untouched.
func (m *Model) selectModel(providerName, model string) error {
	model = strings.TrimSpace(model)
	providerName = strings.TrimSpace(providerName)
	if model == "" {
		return nil
	}
	if providerName != "" && providerName != m.activeProvider {
		p, err := provider.BuildFromConfig(m.opts.Config, providerName, nil)
		if err != nil {
			return err
		}
		if m.opts.Agent != nil {
			m.opts.Agent.SetProvider(p)
		}
	}
	m.activeModel = model
	if providerName != "" {
		m.activeProvider = providerName
	}
	if m.opts.Agent != nil {
		m.opts.Agent.SetModel(model)
	}
	// Keep the selected thinking level valid for the new model's detected
	// capabilities instead of leaving a level the model cannot honor.
	if !m.thinkingLevelAvailable(m.thinkingLevel) {
		m.setThinkingLevel(m.availableThinkingLevels()[0])
	}
	return nil
}

// cyclePermissionMode rotates Plan -> Normal -> YOLO (Shift+Tab).
func (m *Model) cyclePermissionMode() {
	var next tools.PermissionMode
	switch m.permissionMode {
	case tools.ModePlan:
		next = tools.ModeNormal
	case tools.ModeNormal:
		next = tools.ModeYOLO
	case tools.ModeYOLO:
		next = tools.ModePlan
	case tools.ModeAdmin:
		next = tools.ModePlan
	default:
		next = tools.ModeNormal
	}
	m.setPermissionMode(next)
}

func (m *Model) setPermissionMode(mode tools.PermissionMode) {
	m.permissionMode = mode
	if m.opts.Agent != nil {
		m.opts.Agent.SetPermissionMode(mode)
	}
}

// cycleThinkingLevel rotates through the levels auto-detected for the active
// model (Alt+T).
func (m *Model) cycleThinkingLevel() {
	levels := m.availableThinkingLevels()
	if len(levels) == 0 {
		return
	}
	nextIdx := 0
	for i, lvl := range levels {
		if lvl == m.thinkingLevel {
			nextIdx = (i + 1) % len(levels)
			break
		}
	}
	m.setThinkingLevel(levels[nextIdx])
}

// openThinkingPicker opens the interactive thinking-level selector populated
// from the active model's auto-detected capabilities, with the cursor starting
// on the current level.
func (m *Model) openThinkingPicker() {
	items := thinkingPickerItems(m)
	m.openPicker(PickerThinking, items, false)
	for i, item := range items {
		if item.Thinking == m.thinkingLevel {
			m.pickerCursor = i
			break
		}
	}
}

// toggleLatestCollapsible toggles expand/collapse on the most recent thinking
// or tool block (Ctrl+O).
func (m *Model) toggleLatestCollapsible() {
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if m.blocks[i].Kind == BlockThinking || m.blocks[i].Kind == BlockTool {
			m.blocks[i].Expanded = !m.blocks[i].Expanded
			return
		}
	}
}

func (m *Model) submitInput() (tea.Model, tea.Cmd) {
	raw := strings.TrimSpace(m.input.Value())
	if raw == "" {
		return m, nil
	}
	m.input.Reset()
	m.clearAutocomplete()

	if strings.HasPrefix(raw, "/") {
		return m.executeSlashCommand(raw)
	}

	if m.agentRunning {
		if q := m.effectiveQueue(); q != nil {
			m.runSeq++
			id := fmt.Sprintf("q-%d", m.runSeq)
			if q.Enqueue(id, raw) {
				m.blocks = append(m.blocks, ChatBlock{
					ID:        "blk-" + id,
					Kind:      BlockQueued,
					Title:     "Queued",
					Content:   raw,
					QueuedID:  id,
					StartedAt: m.now(),
				})
				m.queuedBlockBy[id] = len(m.blocks) - 1
				// The agent may have drained this prompt in the meantime; in
				// that case show it immediately as a normal user message.
				m.promoteDrainedQueued()
				m.refreshViewport(true)
			}
		}
		return m, nil
	}

	if m.opts.Agent == nil {
		m.appendNotice("No agent is configured for this session.", true)
		m.refreshViewport(true)
		return m, nil
	}
	if m.eventSender == nil {
		// Standalone component use without a runner: echo the prompt without
		// launching a run whose events could never reach the UI.
		m.appendUserBlock(raw)
		m.refreshViewport(true)
		return m, nil
	}
	m.StartAgentRun(m.parentContext(), raw, m.eventSender)
	return m, m.spinnerTickCmd()
}

// assistantLabel returns the name shown on assistant responses and loading
// indicators. The actual active model is displayed instead of a generic app
// name so users can always see which model answered.
func (m *Model) assistantLabel() string {
	return nonEmptyOr(strings.TrimSpace(m.activeModel), "Assistant")
}

func (m *Model) spinnerTickCmd() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(time.Time) tea.Msg {
		return spinnerTickMsg{}
	})
}

func (m *Model) appendUserBlock(content string) {
	m.blocks = append(m.blocks, ChatBlock{
		ID:        m.newBlockID("u"),
		Kind:      BlockUser,
		Title:     "You",
		Content:   content,
		StartedAt: m.now(),
	})
}

func (m *Model) executeSlashCommand(raw string) (tea.Model, tea.Cmd) {
	if m.slashHandler != nil {
		out, err := m.slashHandler(m.parentContext(), raw, m)
		if err != nil {
			m.appendNotice("Command error: "+err.Error(), true)
			m.refreshViewport(true)
			return m, nil
		}
		if out.ClearChat {
			m.blocks = nil
			m.toolBlockByID = make(map[string]int)
			m.queuedBlockBy = make(map[string]int)
			m.activeStreamID = ""
			m.activeThinkID = ""
			m.resetUsageTracking()
		}
		if out.NewSessionID != "" {
			m.sessionID = out.NewSessionID
			if out.NewTitle != "" {
				m.sessionTitle = out.NewTitle
			}
		}
		if out.ReplacePins {
			m.setPins(out.Pins)
		}
		if out.NewMode != "" {
			m.setPermissionMode(out.NewMode)
		}
		if out.NewProvider != "" {
			m.activeProvider = out.NewProvider
		}
		if out.NewModel != "" {
			m.activeModel = out.NewModel
			if m.opts.Agent != nil {
				m.opts.Agent.SetModel(out.NewModel)
			}
		}
		if out.NewThinking != "" {
			m.setThinkingLevel(out.NewThinking)
		}
		if out.MaxTokens > 0 {
			m.maxContext = out.MaxTokens
		}
		if out.UsedTokens > 0 || out.ClearChat {
			m.usedContext = out.UsedTokens
		}
		if out.Notice != "" {
			m.appendNotice(out.Notice, out.IsError)
		}
		if out.OpenPicker != PickerNone {
			m.openPicker(out.OpenPicker, out.PickerItems, out.PendingAdmin)
			switch out.OpenPicker {
			case PickerThinking:
				for i, item := range out.PickerItems {
					if item.Thinking == m.thinkingLevel {
						m.pickerCursor = i
						break
					}
				}
			case PickerModel:
				for i, item := range out.PickerItems {
					if item.Model == m.activeModel &&
						(item.Provider == "" || m.activeProvider == "" || item.Provider == m.activeProvider) {
						m.pickerCursor = i
						break
					}
				}
			}
		}
		m.refreshViewport(true)
		if out.Quit {
			m.quitting = true
			return m, tea.Quit
		}
		return m, nil
	}

	parts := strings.Fields(raw)
	cmdName := strings.ToLower(parts[0])
	switch cmdName {
	case "/new", "/clear":
		m.blocks = nil
		m.toolBlockByID = make(map[string]int)
		m.queuedBlockBy = make(map[string]int)
		m.activeStreamID = ""
		m.activeThinkID = ""
		m.usedContext = 0
		m.appendNotice("Started a new session.", false)
	case "/model":
		m.openModelPicker()
	case "/mode":
		if len(parts) > 1 {
			if parsed, ok := tools.ParsePermissionMode(parts[1]); ok {
				m.requestPermissionMode(parsed)
			} else {
				m.appendNotice("Unknown mode: "+parts[1]+" (use plan|normal|yolo|admin)", true)
			}
		} else {
			m.openPicker(PickerMode, []PickerItem{
				{ID: "mode-plan", Label: "Plan", Detail: "Read-only planning", Mode: tools.ModePlan},
				{ID: "mode-normal", Label: "Normal", Detail: "Prompt before mutations", Mode: tools.ModeNormal},
				{ID: "mode-yolo", Label: "YOLO", Detail: "Auto-allow project edits; guard deletes", Mode: tools.ModeYOLO},
				{ID: "mode-admin", Label: "Admin", Detail: "Unrestricted access", Mode: tools.ModeAdmin},
			}, false)
		}
	case "/think":
		rest := strings.TrimSpace(strings.TrimPrefix(raw, parts[0]))
		if rest == "" {
			m.openThinkingPicker()
			break
		}
		level, ok := parseThinkingArg(rest)
		if !ok {
			m.appendNotice(fmt.Sprintf("Unknown thinking level %q. Use /think to choose from detected levels.", rest), true)
		} else if !m.thinkingLevelAvailable(level) {
			m.appendNotice(fmt.Sprintf("Thinking level %s is not available for %s.", FormatThinkLabel(level), nonEmptyOr(m.activeModel, "active model")), true)
		} else {
			m.setThinkingLevel(level)
			m.appendNotice("Thinking level set to "+FormatThinkLabel(m.thinkingLevel), false)
		}
	default:
		m.appendNotice("Slash command "+raw+" queued for handler.", false)
	}
	m.refreshViewport(true)
	return m, nil
}

func (m *Model) effectiveQueue() *agent.PromptQueue {
	if m.opts.Queue != nil {
		return m.opts.Queue
	}
	return nil
}

func (m *Model) popLastQueuedToInput() bool {
	q := m.effectiveQueue()
	if q == nil {
		return false
	}
	popped, ok := q.PopLast()
	if !ok {
		return false
	}
	m.input.SetValue(popped.Content)
	m.input.CursorEnd()
	m.syncPromptQueueVisuals()
	m.updateAutocomplete()
	return true
}

// syncPromptQueueVisuals reconciles [Queued] badges in the chat log with the
// current PromptQueue snapshot without disturbing completed blocks.
func (m *Model) syncPromptQueueVisuals() {
	var snap []agent.QueuedPrompt
	if q := m.effectiveQueue(); q != nil {
		snap = q.Snapshot()
	}

	activeIDs := make(map[string]bool, len(snap))
	for _, qp := range snap {
		activeIDs[qp.ID] = true
		if idx, exists := m.queuedBlockBy[qp.ID]; exists && idx < len(m.blocks) {
			m.blocks[idx].Content = qp.Content
			m.blocks[idx].Kind = BlockQueued
			continue
		}
		b := ChatBlock{
			ID:        "blk-" + qp.ID,
			Kind:      BlockQueued,
			Title:     "Queued",
			Content:   qp.Content,
			QueuedID:  qp.ID,
			StartedAt: m.now(),
		}
		m.blocks = append(m.blocks, b)
		m.queuedBlockBy[qp.ID] = len(m.blocks) - 1
	}

	// Remove blocks whose queued items were dequeued or popped.
	filtered := make([]ChatBlock, 0, len(m.blocks))
	for _, b := range m.blocks {
		if b.Kind == BlockQueued && !activeIDs[b.QueuedID] {
			continue
		}
		filtered = append(filtered, b)
	}
	if len(filtered) != len(m.blocks) {
		m.blocks = filtered
		m.rebuildBlockIndexes()
	}
}

func (m *Model) rebuildBlockIndexes() {
	m.toolBlockByID = make(map[string]int)
	m.queuedBlockBy = make(map[string]int)
	for i, b := range m.blocks {
		if b.ToolCallID != "" {
			m.toolBlockByID[b.ToolCallID] = i
		}
		if b.QueuedID != "" {
			m.queuedBlockBy[b.QueuedID] = i
		}
	}
}

func (m *Model) handleAgentEvent(ev agent.Event) {
	now := m.now()
	switch ev.Type {
	case agent.EventThinkingDelta:
		if m.activeThinkID == "" {
			m.activeThinkID = m.newBlockID("th")
			m.blocks = append(m.blocks, ChatBlock{
				ID:        m.activeThinkID,
				Kind:      BlockThinking,
				Title:     "Thinking",
				Expanded:  false,
				Running:   true,
				StartedAt: now,
			})
		}
		idx := m.findBlockIndex(m.activeThinkID)
		if idx >= 0 {
			m.blocks[idx].Content += ev.Delta
			m.blocks[idx].Elapsed = now.Sub(m.blocks[idx].StartedAt)
		}

	case agent.EventThinkingDone:
		if m.activeThinkID != "" {
			idx := m.findBlockIndex(m.activeThinkID)
			if idx >= 0 {
				if ev.Thinking != nil && ev.Thinking.Text != "" {
					m.blocks[idx].Content = ev.Thinking.Text
				}
				m.blocks[idx].Running = false
				m.blocks[idx].Elapsed = now.Sub(m.blocks[idx].StartedAt)
			}
			m.activeThinkID = ""
		}

	case agent.EventTextDelta:
		// Finalize any open thinking block when assistant text starts.
		if m.activeThinkID != "" {
			tIdx := m.findBlockIndex(m.activeThinkID)
			if tIdx >= 0 {
				m.blocks[tIdx].Running = false
				m.blocks[tIdx].Elapsed = now.Sub(m.blocks[tIdx].StartedAt)
			}
			m.activeThinkID = ""
		}
		if m.activeStreamID == "" {
			m.activeStreamID = m.newBlockID("as")
			m.blocks = append(m.blocks, ChatBlock{
				ID:        m.activeStreamID,
				Kind:      BlockAssistant,
				Title:     m.assistantLabel(),
				Running:   true,
				StartedAt: now,
			})
		}
		idx := m.findBlockIndex(m.activeStreamID)
		if idx >= 0 {
			m.blocks[idx].Content += ev.Delta
		}

	case agent.EventToolStart:
		if m.activeStreamID != "" {
			if idx := m.findBlockIndex(m.activeStreamID); idx >= 0 {
				m.blocks[idx].Running = false
				if !m.blocks[idx].StartedAt.IsZero() {
					m.blocks[idx].Elapsed = now.Sub(m.blocks[idx].StartedAt)
				}
			}
		}
		m.activeStreamID = ""
		if ev.ToolCall != nil {
			id := ev.ToolCall.ID
			if id == "" {
				id = m.newBlockID("tc")
			}
			b := ChatBlock{
				ID:         "tool-" + id,
				Kind:       BlockTool,
				Title:      ev.ToolCall.Name,
				Content:    string(ev.ToolCall.Arguments),
				Expanded:   false,
				Running:    true,
				StartedAt:  now,
				ToolCallID: id,
			}
			m.blocks = append(m.blocks, b)
			m.toolBlockByID[id] = len(m.blocks) - 1
		}

	case agent.EventToolEnd:
		if ev.ToolCall != nil {
			idx, ok := m.toolBlockByID[ev.ToolCall.ID]
			if !ok {
				idx = m.findBlockIndex("tool-" + ev.ToolCall.ID)
			}
			if idx >= 0 {
				m.blocks[idx].Running = false
				m.blocks[idx].Elapsed = now.Sub(m.blocks[idx].StartedAt)
				if ev.Result != nil {
					m.blocks[idx].IsError = ev.Result.IsError
					m.blocks[idx].Summary = ev.Result.Summary
					m.blocks[idx].Diff = ev.Result.Diff
					m.blocks[idx].Content = ev.Result.Output
				}
			}
		}

	case agent.EventUsage:
		if ev.Usage != nil {
			u := *ev.Usage
			m.recordModelUsage(m.activeModel, u)
			used := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.OutputTokens + u.ReasoningTokens
			if used > 0 {
				m.usedContext = used
			}
		}

	case agent.EventCompact:
		m.appendNotice("Context compacted.", false)

	case agent.EventCanceled:
		m.finishRunningBlocks()
		m.appendNotice("Operation canceled.", false)

	case agent.EventError:
		m.finishRunningBlocks()
		if ev.Err != nil {
			m.appendNotice("Error: "+ev.Err.Error(), true)
		}
	}
}

func (m *Model) finishRunningBlocks() {
	now := m.now()
	for i := range m.blocks {
		if m.blocks[i].Running {
			m.blocks[i].Running = false
			if !m.blocks[i].StartedAt.IsZero() {
				m.blocks[i].Elapsed = now.Sub(m.blocks[i].StartedAt)
			}
		}
	}
	m.activeStreamID = ""
	m.activeThinkID = ""
}

func (m *Model) appendNotice(text string, isError bool) {
	kind := BlockInfo
	if isError {
		kind = BlockError
	}
	m.blocks = append(m.blocks, ChatBlock{
		ID:        m.newBlockID("n"),
		Kind:      kind,
		Content:   text,
		IsError:   isError,
		StartedAt: m.now(),
	})
}

func (m *Model) findBlockIndex(id string) int {
	for i := range m.blocks {
		if m.blocks[i].ID == id {
			return i
		}
	}
	return -1
}

// StartAgentRun launches agent.Run asynchronously and bridges events into
// Bubble Tea through send. It is a no-op when no agent or event sender is
// configured, the prompt is empty, or a run is already active.
func (m *Model) StartAgentRun(ctx context.Context, prompt string, send func(tea.Msg)) {
	if m.opts.Agent == nil || send == nil || strings.TrimSpace(prompt) == "" || m.agentRunning {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ag := m.opts.Agent
	runCtx, cancel := context.WithCancel(ctx)
	m.cancelRun = cancel
	m.agentRunning = true
	m.runStartedAt = m.now()
	m.spinnerFrame = 0
	// Route tool permission requests through the TUI approval queue.
	ag.SetApprovalFunc(m.MakeApprovalFunc(send))

	m.appendUserBlock(prompt)
	m.refreshViewport(true)

	go func() {
		defer cancel()
		finalText, err := ag.Run(runCtx, prompt, func(ev agent.Event) {
			send(AgentEventMsg{Event: ev})
		})
		send(AgentRunDoneMsg{FinalText: finalText, Err: err})
	}()
}

// promoteDrainedQueued converts [Queued] blocks that the agent drained for
// mid-stream steering into regular user blocks. Blocks removed by Up-pop are
// already deleted by syncPromptQueueVisuals and never reach this path.
func (m *Model) promoteDrainedQueued() {
	q := m.effectiveQueue()
	if q == nil {
		return
	}
	live := make(map[string]bool)
	for _, qp := range q.Snapshot() {
		live[qp.ID] = true
	}
	changed := false
	for i := range m.blocks {
		b := &m.blocks[i]
		if b.Kind == BlockQueued && b.QueuedID != "" && !live[b.QueuedID] {
			b.Kind = BlockUser
			b.Title = "You"
			b.QueuedID = ""
			changed = true
		}
	}
	if changed {
		m.rebuildBlockIndexes()
	}
}

// flushQueuedAfterRun starts a follow-up run for steering prompts enqueued
// after the agent's final queue check, so they are never stranded. It reports
// whether a new run was started.
func (m *Model) flushQueuedAfterRun() bool {
	q := m.effectiveQueue()
	if q == nil || q.Len() == 0 || m.opts.Agent == nil || m.eventSender == nil {
		return false
	}
	items := q.DequeueAll()
	if len(items) == 0 {
		return false
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		if text := strings.TrimSpace(it.Content); text != "" {
			parts = append(parts, text)
		}
	}
	combined := strings.Join(parts, "\n\n")
	m.syncPromptQueueVisuals()
	if combined == "" {
		return false
	}
	before := m.agentRunning
	m.StartAgentRun(m.parentContext(), combined, m.eventSender)
	return !before && m.agentRunning
}

func (m *Model) cancelActiveRun() {
	if m.cancelRun != nil {
		m.cancelRun()
	}
}

func (m *Model) updateAutocomplete() {
	val := m.input.Value()
	cursor := byteOffsetFromLineCol(val, m.input.Line(), m.input.LineInfo().ColumnOffset)
	kind, cands, start, end := DetectAutocomplete(val, cursor, m.projectFiles, m.commands, 8)
	m.acKind = kind
	m.acCandidates = cands
	m.acStart = start
	m.acEnd = end
	if m.acCursor >= len(m.acCandidates) {
		m.acCursor = 0
	}
}

func (m *Model) hasExactSlashAutocomplete() bool {
	if m.acKind != AutocompleteCommand || len(m.acCandidates) == 0 {
		return false
	}
	typed := strings.TrimSpace(m.input.Value())
	if typed == "" {
		return false
	}
	for _, cand := range m.acCandidates {
		if strings.EqualFold(strings.TrimSpace(cand.Value), typed) {
			return true
		}
	}
	return false
}

func (m *Model) acceptAutocomplete(cand AutocompleteCandidate) {
	val := m.input.Value()
	updated, _ := ApplyAutocomplete(val, m.acStart, m.acEnd, cand)
	m.input.SetValue(updated)
	m.input.CursorEnd()
	m.clearAutocomplete()
}

func (m *Model) clearAutocomplete() {
	m.acKind = AutocompleteNone
	m.acCandidates = nil
	m.acCursor = 0
	m.acStart = 0
	m.acEnd = 0
}

func byteOffsetFromLineCol(s string, targetLine, targetCol int) int {
	lines := strings.Split(s, "\n")
	if targetLine < 0 {
		return 0
	}
	if targetLine >= len(lines) {
		return len(s)
	}
	offset := 0
	for i := 0; i < targetLine; i++ {
		offset += len(lines[i]) + 1
	}
	lineStr := lines[targetLine]
	if targetCol <= 0 {
		return offset
	}
	colCount := 0
	for idx, r := range lineStr {
		if colCount >= targetCol {
			return offset + idx
		}
		colCount++
		_ = r
	}
	return offset + len(lineStr)
}

func (m *Model) layoutComponents() string {
	innerW := maxInt(m.width-4, 16)
	statusH := 1
	headerH := 1
	acH := 0
	if m.acKind != AutocompleteNone && len(m.acCandidates) > 0 {
		acH = minInt(len(m.acCandidates), 6) + 2
	}

	m.viewport.Width = innerW
	m.input.SetWidth(innerW)
	content := m.renderChatLog()
	// Keep the prompt composer compact at the bottom and give all remaining
	// vertical space to the chat viewport. The input box border consumes 2 rows
	// and one spare row avoids wrapping the layout at the terminal edge.
	const inputH = 3
	vpH := maxInt(m.height-headerH-statusH-acH-(inputH+2)-1, 3)

	m.viewport.Height = vpH
	m.input.SetHeight(inputH)
	return content
}

func (m *Model) refreshViewport(scrollToBottom bool) {
	content := m.layoutComponents()
	m.viewport.SetContent(content)
	if scrollToBottom {
		m.viewport.GotoBottom()
	}
}

func (m *Model) renderChatLog() string {
	var b strings.Builder
	if len(m.blocks) == 0 {
		b.WriteString(m.styles.InfoStyle.Render("Ready. Type a message, @file, or /command."))
	} else {
		for i, blk := range m.blocks {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(m.renderBlock(blk))
		}
	}
	if m.agentRunning && !m.hasRunningBlock() {
		b.WriteByte('\n')
		b.WriteString(m.renderLoadingLine())
	}
	return b.String()
}

func (m *Model) hasRunningBlock() bool {
	for i := range m.blocks {
		if m.blocks[i].Running {
			return true
		}
	}
	return false
}

func (m *Model) renderLoadingLine() string {
	frame := spinnerFrames[m.spinnerFrame%len(spinnerFrames)]
	secs := 0.0
	if !m.runStartedAt.IsZero() {
		secs = m.now().Sub(m.runStartedAt).Seconds()
		if secs < 0 {
			secs = 0
		}
	}
	return m.styles.LoadingStyle.Render(fmt.Sprintf(
		"%s %s is thinking... (%.1fs) [Esc to cancel]",
		frame,
		m.assistantLabel(),
		secs,
	))
}

func (m *Model) assistantBlockLabel(blk ChatBlock) string {
	label := strings.TrimSpace(blk.Title)
	if label == "" || label == "Apollo" {
		label = m.assistantLabel()
	}
	return label
}

func (m *Model) renderBlock(blk ChatBlock) string {
	switch blk.Kind {
	case BlockUser:
		return m.styles.UserLabel.Render("You: ") + blk.Content

	case BlockAssistant:
		label := m.assistantBlockLabel(blk)
		if strings.TrimSpace(blk.Content) == "" && blk.Running {
			frame := spinnerFrames[m.spinnerFrame%len(spinnerFrames)]
			return m.styles.LoadingStyle.Render(fmt.Sprintf("%s %s is thinking...", frame, label))
		}
		rendered := RenderMarkdown(blk.Content, m.viewport.Width-2)
		if rendered == "" {
			rendered = blk.Content
		}
		return m.styles.AssistantLbl.Render(label+": ") + rendered

	case BlockThinking:
		secs := blk.Elapsed.Seconds()
		if blk.Running && !blk.StartedAt.IsZero() {
			secs = m.now().Sub(blk.StartedAt).Seconds()
		}
		if secs < 0 {
			secs = 0
		}
		frame := spinnerFrames[m.spinnerFrame%len(spinnerFrames)]
		if blk.Running {
			icon := "▸"
			hint := "[Ctrl+O to expand]"
			if blk.Expanded {
				icon = "▾"
				hint = "[Ctrl+O to collapse]"
			}
			line := fmt.Sprintf("%s %s Thinking... (%.1fs) %s", frame, icon, secs, hint)
			if blk.Expanded {
				body := blk.Content
				if body == "" {
					body = "(empty reasoning)"
				}
				line += "\n" + body
			}
			return m.styles.ThinkingStyle.Render(line)
		}
		if blk.Expanded {
			body := blk.Content
			if body == "" {
				body = "(empty reasoning)"
			}
			return m.styles.ThinkingStyle.Render(fmt.Sprintf("▾ Thinking (%.1fs) [Ctrl+O to collapse]\n%s", secs, body))
		}
		return m.styles.ThinkingStyle.Render(fmt.Sprintf("▸ Thinking (%.1fs) [Ctrl+O to expand]", secs))

	case BlockTool:
		summary := strings.TrimSpace(blk.Summary)
		if summary == "" {
			if blk.Running {
				summary = fmt.Sprintf("Running %s...", blk.Title)
			} else if blk.IsError {
				summary = fmt.Sprintf("Failed %s", blk.Title)
			} else {
				summary = fmt.Sprintf("Completed %s", blk.Title)
			}
		}
		style := m.styles.ToolStyle
		if blk.IsError {
			style = m.styles.ToolErrStyle
		}
		if blk.Running {
			return style.Render("▸ " + summary)
		}
		if blk.Expanded {
			detail := blk.Diff
			if strings.TrimSpace(detail) == "" {
				detail = blk.Content
			}
			if strings.TrimSpace(detail) == "" {
				detail = "(no details)"
			}
			return style.Render("▾ " + summary + "\n" + detail)
		}
		return style.Render("✓ " + summary + " [Ctrl+O]")

	case BlockQueued:
		badge := m.styles.QueuedBadge.Render("[Queued]")
		return badge + " " + m.styles.QueuedBox.Render(blk.Content)

	case BlockError:
		return m.styles.ErrorStyle.Render("! " + blk.Content)

	default:
		return m.styles.InfoStyle.Render("• " + blk.Content)
	}
}

// View renders the full-screen alternate-screen UI.
func (m *Model) View() string {
	if m.quitting {
		return ""
	}

	title := "Apollo"
	if m.sessionID != "" {
		title += " • " + m.sessionID
	}
	if m.sessionTitle != "" {
		title += " (" + m.sessionTitle + ")"
	}
	header := m.styles.Header.Render(title)

	var body string
	if m.pickerKind != PickerNone {
		body = m.renderPickerModal()
	} else {
		var parts []string
		parts = append(parts, m.viewport.View())
		if m.acKind != AutocompleteNone && len(m.acCandidates) > 0 {
			parts = append(parts, m.renderAutocompleteBox())
		}
		parts = append(parts, m.styles.InputBox.Render(m.input.View()))
		body = lipgloss.JoinVertical(lipgloss.Left, parts...)
	}

	statusBase := m.styles.StatusBase.Width(m.width)
	status := statusBase.Render(
		fmt.Sprintf("%s | Mode: %s | Think: %s | %s",
			nonEmptyOr(m.activeModel, "no-model"),
			FormatModeLabel(m.permissionMode),
			FormatThinkLabel(m.thinkingLevel),
			FormatContextPercent(m.usedContext, m.maxContext),
		),
	)
	if m.permissionMode == tools.ModePlan {
		status = statusBase.Render(
			fmt.Sprintf("%s | %s | Think: %s | %s",
				nonEmptyOr(m.activeModel, "no-model"),
				m.styles.ModePlanBadge.Render("Mode: Plan"),
				FormatThinkLabel(m.thinkingLevel),
				FormatContextPercent(m.usedContext, m.maxContext),
			),
		)
	} else if m.permissionMode == tools.ModeAdmin {
		status = statusBase.Render(
			fmt.Sprintf("%s | %s | Think: %s | %s",
				nonEmptyOr(m.activeModel, "no-model"),
				m.styles.ModeAdmnBadge.Render("Mode: Admin [UNRESTRICTED]"),
				FormatThinkLabel(m.thinkingLevel),
				FormatContextPercent(m.usedContext, m.maxContext),
			),
		)
	}

	return lipgloss.JoinVertical(lipgloss.Left, header, body, status)
}

func (m *Model) renderAutocompleteBox() string {
	var lines []string
	for i, c := range m.acCandidates {
		row := fmt.Sprintf("%-26s %s", c.Display, c.Description)
		if i == m.acCursor {
			lines = append(lines, m.styles.AutoSelected.Render(row))
		} else {
			lines = append(lines, row)
		}
	}
	return m.styles.Autocomplete.Render(strings.Join(lines, "\n"))
}

// pickerPageSize returns the number of picker rows that fit in the terminal
// without overflowing the modal. Header, status, modal border/padding, and the
// two-line picker heading account for 8 lines.
func (m *Model) pickerPageSize() int {
	rows := m.height - 8
	if rows < 1 {
		rows = 1
	}
	return rows
}

func (m *Model) renderPickerModal() string {
	total := len(m.pickerItems)
	cursor := m.pickerCursor
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= total && total > 0 {
		cursor = total - 1
	}

	pageSize := m.pickerPageSize()
	start, end := 0, total
	if total > pageSize {
		// Center the selected row when possible so adjacent models are visible.
		start = cursor - pageSize/2
		if start < 0 {
			start = 0
		}
		if start+pageSize > total {
			start = total - pageSize
		}
		end = start + pageSize
	}

	var heading string
	switch m.pickerKind {
	case PickerMode:
		heading = "Select Permission Mode (Enter to apply, Esc to cancel)"
	case PickerModel:
		heading = fmt.Sprintf("Select Model (%d/%d) — ↑↓ scroll, Enter apply, Esc cancel", cursor+1, total)
	case PickerThinking:
		heading = fmt.Sprintf("Select Thinking Level for %s — auto-detected (Enter apply, Esc cancel)",
			nonEmptyOr(m.activeModel, "active model"))
	case PickerSessions:
		heading = "Select Saved Session (Enter to load, Esc to cancel)"
	case PickerApproval:
		heading = "Permission Required (y = approve, n/Esc = deny)"
	}
	if start > 0 || end < total {
		if total > 0 {
			heading = fmt.Sprintf("%s  [%d–%d/%d]", heading, start+1, end, total)
		}
	}

	var b strings.Builder
	b.WriteString(m.styles.Header.Render(heading))
	b.WriteString("\n\n")
	for i := start; i < end; i++ {
		it := m.pickerItems[i]
		rowCursor := "  "
		if i == cursor {
			rowCursor = "› "
		}
		line := rowCursor + it.Label
		if it.Detail != "" {
			line += " — " + it.Detail
		}
		if i == cursor {
			b.WriteString(m.styles.AutoSelected.Render(line))
		} else {
			b.WriteString(line)
		}
		if i < end-1 {
			b.WriteByte('\n')
		}
	}
	return m.styles.ModalBox.Render(b.String())
}

func nonEmptyOr(val, fallback string) string {
	if strings.TrimSpace(val) == "" {
		return fallback
	}
	return strings.TrimSpace(val)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}


</file>

<file path="internal/tui/runner.go">
package tui

import (
	"context"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
)

// Run starts Apollo's full-screen alternate-screen Bubble Tea program for m
// and blocks until the user exits or ctx is canceled.
//
// Asynchronous agent runs launched from the model are bound to ctx and deliver
// their events back into the event loop through program.Send. Extra Bubble Tea
// options are appended after the defaults so callers and tests can override
// input/output behavior.
func Run(ctx context.Context, m *Model, opts ...tea.ProgramOption) error {
	if m == nil {
		return fmt.Errorf("tui: nil model")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	programOpts := make([]tea.ProgramOption, 0, len(opts)+2)
	programOpts = append(programOpts, tea.WithAltScreen(), tea.WithContext(ctx))
	programOpts = append(programOpts, opts...)

	p := tea.NewProgram(m, programOpts...)
	m.SetRunContext(ctx)
	m.SetEventSender(p.Send)

	_, err := p.Run()
	m.cancelActiveRun()

	if err == nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

</file>

<file path="internal/tui/runner_test.go">
package tui

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	tea "github.com/charmbracelet/bubbletea"
)

// captureProvider is a scripted one-shot streaming provider used to verify the
// full TUI -> agent -> event bridge loop without network access.
type captureProvider struct {
	mu   sync.Mutex
	reqs []provider.ChatRequest
}

func (p *captureProvider) Name() string            { return "capture" }
func (p *captureProvider) Vendor() provider.Vendor { return provider.VendorOpenAI }
func (p *captureProvider) streamText() string      { return "Hello from fake provider." }
func (p *captureProvider) requestCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.reqs)
}

func (p *captureProvider) lastRequest() provider.ChatRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.reqs) == 0 {
		return provider.ChatRequest{}
	}
	return p.reqs[len(p.reqs)-1]
}

func (p *captureProvider) ChatStream(_ context.Context, req provider.ChatRequest) (<-chan provider.StreamEvent, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()

	ch := make(chan provider.StreamEvent, 4)
	ch <- provider.StreamEvent{Type: provider.EventTextDelta, Delta: "Hello from "}
	ch <- provider.StreamEvent{Type: provider.EventTextDelta, Delta: "fake provider."}
	ch <- provider.StreamEvent{Type: provider.EventUsage, Usage: &provider.Usage{InputTokens: 12, OutputTokens: 6}}
	close(ch)
	return ch, nil
}

func newTestAgent(fp provider.Provider) *agent.Agent {
	return agent.New(agent.Config{
		Provider:         fp,
		Queue:            agent.NewPromptQueue(),
		ActiveModel:      "fake-1",
		MaxContextTokens: 8000,
		AppConfig:        config.Default(),
	})
}

// waitForRunDone pumps emitted Bubble Tea messages into the model until the
// asynchronous agent run reports completion.
func waitForRunDone(t *testing.T, m *Model, msgs <-chan tea.Msg) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case msg := <-msgs:
			sendMsg(m, msg)
			if _, ok := msg.(AgentRunDoneMsg); ok {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for AgentRunDoneMsg")
		}
	}
}

func TestSubmitLaunchesAgentRunWithSenderAndThinkingPropagation(t *testing.T) {
	fp := &captureProvider{}
	cfg := config.Default()
	cfg.Models["fake-1"] = config.ThinkingProfile{ThinkingLevels: []string{"none", "low", "high"}}
	m := NewModel(Options{
		Agent:            newTestAgent(fp),
		Queue:            agent.NewPromptQueue(),
		Config:           cfg,
		ActiveModel:      "fake-1",
		ActiveProvider:   "capture",
		PermissionMode:   tools.ModeNormal,
		ThinkingLevel:    provider.ThinkingNone,
		MaxContextTokens: 8000,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	msgs := make(chan tea.Msg, 64)
	m.SetEventSender(func(msg tea.Msg) { msgs <- msg })
	m.SetRunContext(context.Background())

	// Alt+T cycles none -> low and must reach the agent's next request.
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}, Alt: true})
	if m.ActiveThinkingLevel() != provider.ThinkingLow {
		t.Fatalf("expected ThinkingLow after Alt+T, got %s", m.ActiveThinkingLevel())
	}

	typeText(m, "hello agent")
	if _, cmd := m.submitInput(); cmd == nil {
		t.Fatal("expected a spinner tick command while the agent run is active")
	}
	if !m.IsRunning() {
		t.Fatal("expected agent run to be active after submit")
	}

	waitForRunDone(t, m, msgs)
	if m.IsRunning() {
		t.Fatal("expected agent run to finish")
	}

	if fp.requestCount() != 1 {
		t.Fatalf("expected exactly one provider request, got %d", fp.requestCount())
	}
	req := fp.lastRequest()
	if req.ThinkingLevel != provider.ThinkingLow {
		t.Fatalf("expected ThinkingLevel low in request, got %q", req.ThinkingLevel)
	}
	if req.Model != "fake-1" {
		t.Fatalf("expected model fake-1, got %q", req.Model)
	}

	var userCount int
	var assistantText string
	for _, b := range m.Blocks() {
		if b.Kind == BlockUser && b.Content == "hello agent" {
			userCount++
		}
		if b.Kind == BlockAssistant {
			assistantText += b.Content
		}
	}
	if userCount != 1 {
		t.Fatalf("expected exactly one user block for the submitted prompt, got %d", userCount)
	}
	if !strings.Contains(assistantText, "Hello from fake provider.") {
		t.Fatalf("expected streamed assistant text in blocks, got %q", assistantText)
	}
}

func TestQueuedSteeringIsPromotedAfterAgentDrain(t *testing.T) {
	q := agent.NewPromptQueue()
	m := NewModel(Options{
		Queue:          q,
		ActiveModel:    "m",
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingNone,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	m.agentRunning = true
	typeText(m, "steer now")
	m.submitInput()
	if q.Len() != 1 {
		t.Fatalf("expected one queued prompt, got %d", q.Len())
	}
	if !strings.Contains(m.View(), "[Queued]") {
		t.Fatalf("expected [Queued] badge before drain:\n%s", m.View())
	}

	// The agent loop drains the queue between turns.
	if items := q.DequeueAll(); len(items) != 1 || items[0].Content != "steer now" {
		t.Fatalf("unexpected DequeueAll result: %+v", items)
	}
	// The next agent event reconciles the visual state.
	sendMsg(m, AgentEventMsg{Event: agent.Event{Type: agent.EventTextDelta, Delta: "continuing"}})

	var found bool
	for _, b := range m.Blocks() {
		if b.Content == "steer now" {
			found = true
			if b.Kind != BlockUser {
				t.Fatalf("expected drained prompt to render as user block, got kind %q", b.Kind)
			}
		}
	}
	if !found {
		t.Fatal("expected drained steering prompt to remain visible as a user block")
	}
	if strings.Contains(m.View(), "[Queued]") {
		t.Fatalf("expected no [Queued] badge after drain:\n%s", m.View())
	}
}

func TestLeftoverQueuedPromptStartsFollowUpRun(t *testing.T) {
	fp := &captureProvider{}
	m := NewModel(Options{
		Agent:          newTestAgent(fp),
		Queue:          agent.NewPromptQueue(),
		ActiveModel:    "fake-1",
		ActiveProvider: "capture",
		ThinkingLevel:  provider.ThinkingNone,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	msgs := make(chan tea.Msg, 64)
	m.SetEventSender(func(msg tea.Msg) { msgs <- msg })
	m.SetRunContext(context.Background())

	// Simulate a prompt that arrived while a previous run was finishing.
	m.agentRunning = true
	typeText(m, "leftover steer")
	m.submitInput()
	if m.opts.Queue.Len() != 1 {
		t.Fatalf("expected one queued prompt, got %d", m.opts.Queue.Len())
	}

	sendMsg(m, AgentRunDoneMsg{FinalText: "", Err: nil})
	if !m.IsRunning() {
		t.Fatal("expected leftover queued prompt to start a follow-up run")
	}
	if m.opts.Queue.Len() != 0 {
		t.Fatalf("expected queue to be drained by the follow-up run, got %d", m.opts.Queue.Len())
	}

	waitForRunDone(t, m, msgs)

	var sawUser, sawAssistant bool
	for _, b := range m.Blocks() {
		if b.Kind == BlockUser && b.Content == "leftover steer" {
			sawUser = true
		}
		if b.Kind == BlockAssistant && strings.Contains(b.Content, "Hello from fake provider.") {
			sawAssistant = true
		}
	}
	if !sawUser || !sawAssistant {
		t.Fatalf("expected user and assistant blocks after follow-up run, sawUser=%v sawAssistant=%v", sawUser, sawAssistant)
	}
}

func TestModePickerAdminConfirmationFlow(t *testing.T) {
	m := NewModel(Options{
		ActiveModel:    "m",
		PermissionMode: tools.ModeNormal,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	typeText(m, "/mode")
	m.submitInput()
	if m.ActivePicker() != PickerMode {
		t.Fatalf("expected PickerMode, got %s", m.ActivePicker())
	}

	// Move from Plan (index 0) to Admin (index 3) and select it.
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActivePicker() != PickerApproval {
		t.Fatalf("expected Admin confirmation picker, got %s", m.ActivePicker())
	}
	if m.Mode() != tools.ModeNormal {
		t.Fatalf("Admin must not activate before confirmation, got %s", m.Mode())
	}

	// Deny keeps the current mode.
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if m.Mode() != tools.ModeNormal || m.ActivePicker() != PickerNone {
		t.Fatalf("expected denial to keep Normal mode, mode=%s picker=%s", m.Mode(), m.ActivePicker())
	}

	// Direct command also requires confirmation; approve with y.
	typeText(m, "/mode admin")
	m.submitInput()
	if m.ActivePicker() != PickerApproval || m.Mode() == tools.ModeAdmin {
		t.Fatalf("expected Admin confirmation before activation, picker=%s mode=%s", m.ActivePicker(), m.Mode())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if m.Mode() != tools.ModeAdmin {
		t.Fatalf("expected Admin after confirmation, got %s", m.Mode())
	}
	if !strings.Contains(m.View(), "Mode: Admin") {
		t.Fatalf("expected Admin badge in status bar:\n%s", m.View())
	}

	// Non-admin modes apply immediately without a confirmation picker.
	typeText(m, "/mode plan")
	m.submitInput()
	if m.Mode() != tools.ModePlan || m.ActivePicker() != PickerNone {
		t.Fatalf("expected immediate Plan switch, mode=%s picker=%s", m.Mode(), m.ActivePicker())
	}
}

func TestModelPickerProviderSwitchIsAtomic(t *testing.T) {
	cfg := config.Default()
	cfg.Provider = "custom"
	cfg.Providers["custom"] = config.Provider{Type: "openai", BaseURL: "http://127.0.0.1:1/v1", APIKey: "test"}

	m := NewModel(Options{
		Config:         cfg,
		ActiveProvider: "custom",
		ActiveModel:    "model-a",
		PermissionMode: tools.ModeNormal,
		Models: []ModelOption{
			{Provider: "custom", Model: "model-a", Label: "Model A"},
			{Provider: "ghost", Model: "model-b", Label: "Model B"},
			{Provider: "custom", Model: "model-c", Label: "Model C"},
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	// Selecting a model from an unknown provider fails atomically.
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActiveModelName() != "model-a" {
		t.Fatalf("expected failed switch to keep model-a, got %s", m.ActiveModelName())
	}
	if !strings.Contains(m.View(), "Model switch failed") {
		t.Fatalf("expected visible switch failure notice:\n%s", m.View())
	}

	// Selecting another model from the configured provider succeeds.
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActiveModelName() != "model-c" {
		t.Fatalf("expected model-c after switch, got %s", m.ActiveModelName())
	}
	if m.ActivePicker() != PickerNone {
		t.Fatalf("expected picker closed after selection, got %s", m.ActivePicker())
	}
}

// scriptedToolProvider emits one tool call on the first request and a final
// text answer once the tool result has been fed back.
type scriptedToolProvider struct {
	mu    sync.Mutex
	reqs  []provider.ChatRequest
	calls int
}

func (p *scriptedToolProvider) Name() string            { return "scripted" }
func (p *scriptedToolProvider) Vendor() provider.Vendor { return provider.VendorOpenAI }

func (p *scriptedToolProvider) lastRequest() provider.ChatRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.reqs) == 0 {
		return provider.ChatRequest{}
	}
	return p.reqs[len(p.reqs)-1]
}

func (p *scriptedToolProvider) ChatStream(_ context.Context, req provider.ChatRequest) (<-chan provider.StreamEvent, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.calls++
	call := p.calls
	p.mu.Unlock()

	ch := make(chan provider.StreamEvent, 2)
	if call == 1 {
		ch <- provider.StreamEvent{
			Type:     provider.EventToolCall,
			ToolCall: &provider.ToolCall{ID: "call-1", Name: "needs_approval", Arguments: json.RawMessage(`{}`)},
		}
	} else {
		ch <- provider.StreamEvent{Type: provider.EventTextDelta, Delta: "Tool result accepted."}
	}
	close(ch)
	return ch, nil
}

type approvalProbeTool struct{}

func (approvalProbeTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "needs_approval",
		Description: "approval probe tool",
		Parameters:  json.RawMessage(`{"type":"object"}`),
	}
}

func (approvalProbeTool) Execute(ctx context.Context, sess *tools.SessionContext, _ json.RawMessage) (tools.ExecResult, error) {
	ok, err := sess.Approve(ctx, tools.ApprovalRequest{
		Mode:     sess.Mode,
		ToolName: "needs_approval",
		Summary:  "Approve approval probe?",
	})
	if err != nil {
		return tools.ExecResult{IsError: true, Output: err.Error()}, nil
	}
	if !ok {
		return tools.ExecResult{IsError: true, Output: "denied by user"}, nil
	}
	return tools.ExecResult{Output: "approved ok"}, nil
}

func TestApprovalRequestsRouteThroughTUIPicker(t *testing.T) {
	reg := tools.NewRegistry()
	if err := reg.Register(approvalProbeTool{}); err != nil {
		t.Fatal(err)
	}
	fp := &scriptedToolProvider{}
	a := agent.New(agent.Config{
		Provider:         fp,
		Registry:         reg,
		Queue:            agent.NewPromptQueue(),
		ActiveModel:      "fake-1",
		MaxContextTokens: 8000,
		AppConfig:        config.Default(),
	})
	m := NewModel(Options{
		Agent:            a,
		Queue:            agent.NewPromptQueue(),
		ActiveModel:      "fake-1",
		ActiveProvider:   "scripted",
		PermissionMode:   tools.ModeNormal,
		ThinkingLevel:    provider.ThinkingNone,
		MaxContextTokens: 8000,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	msgs := make(chan tea.Msg, 64)
	m.SetEventSender(func(msg tea.Msg) { msgs <- msg })
	m.SetRunContext(context.Background())

	typeText(m, "run tool")
	m.submitInput()
	if !m.IsRunning() {
		t.Fatal("expected agent run to be active after submit")
	}

	deadline := time.After(3 * time.Second)
	approved := false
	for done := false; !done; {
		select {
		case msg := <-msgs:
			sendMsg(m, msg)
			if _, ok := msg.(ApprovalRequestMsg); ok {
				if m.ActivePicker() != PickerApproval {
					t.Fatalf("expected PickerApproval for tool request, got %s", m.ActivePicker())
				}
				sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
				approved = true
			}
			if _, ok := msg.(AgentRunDoneMsg); ok {
				done = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for approval-driven run")
		}
	}
	if !approved {
		t.Fatal("expected an approval prompt during the run")
	}
	if m.ActivePicker() != PickerNone {
		t.Fatalf("expected approval picker closed after decision, got %s", m.ActivePicker())
	}

	var assistantText string
	for _, b := range m.Blocks() {
		if b.Kind == BlockAssistant {
			assistantText += b.Content
		}
	}
	if !strings.Contains(assistantText, "Tool result accepted.") {
		t.Fatalf("expected final assistant text after approval, got %q", assistantText)
	}

	req := fp.lastRequest()
	foundApproved := false
	for _, msg := range req.Messages {
		for _, tr := range msg.ToolResults {
			if tr.ToolCallID == "call-1" && strings.Contains(tr.Content, "approved ok") {
				foundApproved = true
			}
		}
	}
	if !foundApproved {
		t.Fatalf("expected approved tool output in follow-up request, got %+v", req.Messages)
	}
}

func TestRunValidatesModelAndHonorsCanceledContext(t *testing.T) {
	if err := Run(context.Background(), nil); err == nil {
		t.Fatal("expected error for nil model")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := NewModel(Options{ActiveModel: "m"})
	err := Run(ctx, m,
		tea.WithInput(strings.NewReader("")),
		tea.WithOutput(io.Discard),
		tea.WithoutRenderer(),
		tea.WithoutSignalHandler(),
	)
	if err == nil {
		t.Fatal("expected canceled context error from Run")
	}
}

</file>

<file path="internal/tui/styles.go">
package tui

import (
	"fmt"
	"strings"

	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
)

// Styles holds Lip Gloss styling primitives and a Markdown renderer for the TUI.
type Styles struct {
	AppBase       lipgloss.Style
	Header        lipgloss.Style
	UserLabel     lipgloss.Style
	AssistantLbl  lipgloss.Style
	ThinkingStyle lipgloss.Style
	ToolStyle     lipgloss.Style
	ToolErrStyle  lipgloss.Style
	QueuedBadge   lipgloss.Style
	QueuedBox     lipgloss.Style
	InfoStyle     lipgloss.Style
	ErrorStyle    lipgloss.Style
	LoadingStyle  lipgloss.Style
	InputBox      lipgloss.Style
	Autocomplete  lipgloss.Style
	AutoSelected  lipgloss.Style
	ModalBox      lipgloss.Style
	StatusBase    lipgloss.Style
	ModePlanBadge lipgloss.Style
	ModeNormBadge lipgloss.Style
	ModeYoloBadge lipgloss.Style
	ModeAdmnBadge lipgloss.Style
}

// DefaultStyles builds the visual palette for Apollo's alternate-screen TUI.
func DefaultStyles() Styles {
	return Styles{
		AppBase: lipgloss.NewStyle(),
		Header: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("117")),
		UserLabel: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("81")),
		AssistantLbl: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("120")),
		ThinkingStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("245")).
			Italic(true),
		ToolStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("109")),
		ToolErrStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("203")).
			Bold(true),
		QueuedBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("230")).
			Background(lipgloss.Color("136")).
			Padding(0, 1),
		QueuedBox: lipgloss.NewStyle().
			Foreground(lipgloss.Color("222")),
		InfoStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("248")),
		ErrorStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("203")).
			Bold(true),
		LoadingStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("117")).
			Bold(true),
		InputBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("63")).
			Padding(0, 1),
		Autocomplete: lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color("240")).
			Padding(0, 1),
		AutoSelected: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("15")).
			Background(lipgloss.Color("62")),
		ModalBox: lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(lipgloss.Color("203")).
			Padding(1, 2),
		StatusBase: lipgloss.NewStyle().
			Foreground(lipgloss.Color("252")).
			Background(lipgloss.Color("236")).
			Padding(0, 1),
		ModePlanBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("16")).
			Background(lipgloss.Color("111")).
			Padding(0, 1),
		ModeNormBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("252")).
			Background(lipgloss.Color("240")).
			Padding(0, 1),
		ModeYoloBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("16")).
			Background(lipgloss.Color("220")).
			Padding(0, 1),
		ModeAdmnBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("15")).
			Background(lipgloss.Color("196")).
			Padding(0, 1),
	}
}

// RenderMarkdown formats assistant Markdown with Glamour when width allows,
// falling back cleanly to raw text on error or narrow terminals.
func RenderMarkdown(content string, width int) string {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return ""
	}
	if width < 20 {
		return content
	}
	// Use a fixed built-in style instead of WithAutoStyle: AutoStyle probes the
	// terminal with an OSC 11 background-color query, and the terminal's reply
	// (e.g. "]11;rgb:...") gets read back by Bubble Tea as keyboard input,
	// polluting the prompt and blocking Ctrl+C. A fixed dark style renders
	// Markdown without writing any terminal queries.
	r, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle("dark"),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return content
	}
	out, err := r.Render(content)
	if err != nil {
		return content
	}
	lines := strings.Split(out, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// FormatModeLabel returns a consistent display label for a permission mode.
func FormatModeLabel(mode tools.PermissionMode) string {
	switch mode {
	case tools.ModePlan:
		return "Plan"
	case tools.ModeYOLO:
		return "YOLO"
	case tools.ModeAdmin:
		return "Admin"
	default:
		return "Normal"
	}
}

// FormatThinkLabel returns a consistent display label for a thinking level.
func FormatThinkLabel(lvl provider.ThinkingLevel) string {
	switch lvl {
	case "", provider.ThinkingNone:
		return "none"
	case provider.ThinkingLow:
		return "low"
	case provider.ThinkingMedium:
		return "medium"
	case provider.ThinkingHigh:
		return "high"
	case provider.ThinkingXHigh:
		return "xhigh"
	case provider.ThinkingMax:
		return "max"
	default:
		return string(lvl)
	}
}

// FormatContextPercent computes integer context usage percentage (clamped 0..100).
func FormatContextPercent(used, maxTokens int) string {
	if maxTokens <= 0 {
		return "0%"
	}
	if used < 0 {
		used = 0
	}
	pct := (used * 100) / maxTokens
	if pct > 100 {
		pct = 100
	}
	return fmt.Sprintf("%d%%", pct)
}

// RenderStatusBar formats the fixed bottom status bar:
// [Model | Mode: Plan/Normal/YOLO/Admin | Think | Context%]
func (s Styles) RenderStatusBar(model string, mode tools.PermissionMode, think provider.ThinkingLevel, usedCtx, maxCtx, width int) string {
	mLabel := strings.TrimSpace(model)
	if mLabel == "" {
		mLabel = "no-model"
	}
	modeName := FormatModeLabel(mode)
	thinkName := FormatThinkLabel(think)
	ctxPct := FormatContextPercent(usedCtx, maxCtx)

	var modeBadge string
	switch mode {
	case tools.ModePlan:
		modeBadge = s.ModePlanBadge.Render("Mode: " + modeName)
	case tools.ModeYOLO:
		modeBadge = s.ModeYoloBadge.Render("Mode: " + modeName)
	case tools.ModeAdmin:
		modeBadge = s.ModeAdmnBadge.Render("Mode: " + modeName)
	default:
		modeBadge = s.ModeNormBadge.Render("Mode: " + modeName)
	}

	leftPart := fmt.Sprintf("[%s | ", mLabel)
	midPart := fmt.Sprintf(" | Think: %s | Ctx: %s]", thinkName, ctxPct)
	line := leftPart + modeBadge + midPart

	if width > 0 {
		return s.StatusBase.Width(width).Render(line)
	}
	return s.StatusBase.Render(line)
}

</file>

<file path="internal/tui/tui_test.go">
package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	tea "github.com/charmbracelet/bubbletea"
)

func sendKey(m *Model, key tea.KeyMsg) {
	next, _ := m.Update(key)
	if typed, ok := next.(*Model); ok {
		*m = *typed
	}
}

func sendMsg(m *Model, msg tea.Msg) {
	next, _ := m.Update(msg)
	if typed, ok := next.(*Model); ok {
		*m = *typed
	}
}

func typeText(m *Model, text string) {
	m.input.Focus()
	m.input.SetValue(text)
	m.input.CursorEnd()
}

func TestPromptQueueQueuedBadgeAndUpPopLast(t *testing.T) {
	q := agent.NewPromptQueue()
	m := NewModel(Options{
		Queue:          q,
		ActiveModel:    "gpt-4o",
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingMedium,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.agentRunning = true

	// Submit first message while agent is running -> queued with [Queued] badge.
	m.input.Focus()
	m.input.SetValue("first steer message")
	m.input.CursorEnd()
	if m.InputValue() != "first steer message" {
		t.Fatalf("expected input text before Enter, got %q", m.InputValue())
	}
	if _, cmd := m.submitInput(); cmd != nil {
		_ = cmd()
	}
	if q.Len() != 1 {
		t.Fatalf("expected queue len 1, got %d", q.Len())
	}
	if !strings.Contains(m.View(), "[Queued]") || !strings.Contains(m.View(), "first steer message") {
		t.Fatalf("expected [Queued] badge in view:\n%s", m.View())
	}

	// Submit second message while agent is running.
	typeText(m, "second steer message")
	if _, cmd := m.submitInput(); cmd != nil {
		_ = cmd()
	}
	if q.Len() != 2 {
		t.Fatalf("expected queue len 2, got %d", q.Len())
	}

	// Empty input + Up pops the latest queued item back into editor.
	m.input.Reset()
	m.input.Focus()
	sendKey(m, tea.KeyMsg{Type: tea.KeyUp})
	if m.InputValue() != "second steer message" {
		t.Fatalf("expected popped text in input, got %q", m.InputValue())
	}
	if q.Len() != 1 {
		t.Fatalf("expected queue len 1 after first PopLast, got %d", q.Len())
	}
	view := m.View()
	if strings.Contains(view, "[Queued]  second steer message") {
		t.Fatalf("expected popped message removed from [Queued] queue:\n%s", view)
	}

	// Empty input + Up again pops the remaining queued item.
	m.input.Reset()
	m.input.Focus()
	sendKey(m, tea.KeyMsg{Type: tea.KeyUp})
	if m.InputValue() != "first steer message" {
		t.Fatalf("expected first steer message popped, got %q", m.InputValue())
	}
	if q.Len() != 0 {
		t.Fatalf("expected queue len 0 after second PopLast, got %d", q.Len())
	}
}

func TestCollapsibleThinkingAndToolCtrlO(t *testing.T) {
	m := NewModel(Options{
		ActiveModel:    "claude-sonnet-4",
		PermissionMode: tools.ModePlan,
		ThinkingLevel:  provider.ThinkingHigh,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	sendMsg(m, AgentEventMsg{Event: agent.Event{
		Type:  agent.EventThinkingDelta,
		Delta: "Secret internal reasoning trace",
	}})
	sendMsg(m, AgentEventMsg{Event: agent.Event{
		Type:     agent.EventThinkingDone,
		Thinking: &provider.ThinkingBlock{Vendor: provider.VendorAnthropic, Text: "Secret internal reasoning trace"},
	}})

	// Collapsed by default.
	if strings.Contains(m.View(), "Secret internal reasoning trace") {
		t.Fatalf("expected thinking block collapsed by default:\n%s", m.View())
	}

	// Ctrl+O expands latest collapsible block (thinking).
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	if !strings.Contains(m.View(), "Secret internal reasoning trace") {
		t.Fatalf("expected thinking block expanded after Ctrl+O:\n%s", m.View())
	}

	// Add tool block with unified diff, collapsed by default, expanded on Ctrl+O.
	tc := &provider.ToolCall{ID: "t1", Name: "edit_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}
	sendMsg(m, AgentEventMsg{Event: agent.Event{Type: agent.EventToolStart, ToolCall: tc}})
	sendMsg(m, AgentEventMsg{Event: agent.Event{
		Type:     agent.EventToolEnd,
		ToolCall: tc,
		Result: &tools.ExecResult{
			Summary: "Edited a.go (+1 -1)",
			Diff:    "--- a/a.go\n+++ b/a.go\n-old\n+new",
		},
	}})

	if strings.Contains(m.View(), "-old") {
		t.Fatalf("expected diff collapsed by default:\n%s", m.View())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlO})
	if !strings.Contains(m.View(), "-old") || !strings.Contains(m.View(), "+new") {
		t.Fatalf("expected diff expanded after Ctrl+O:\n%s", m.View())
	}
}

func TestShortcutsStatusBarAutocompleteEscAndDoubleCtrlC(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal", "tui"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "internal", "tui", "model.go"), []byte("package tui"), 0644); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1700000000, 0)
	m := NewModel(Options{
		ProjectRoot:      root,
		ActiveModel:      "gpt-5",
		PermissionMode:   tools.ModePlan,
		ThinkingLevel:    provider.ThinkingNone,
		MaxContextTokens: 1000,
		UsedContext:      250,
		Models: []ModelOption{
			{Provider: "openai", Model: "gpt-5", Label: "GPT-5"},
			{Provider: "anthropic", Model: "claude-sonnet-4", Label: "Claude Sonnet 4"},
		},
		Now: func() time.Time { return now },
	})
	m.SetProjectFiles(CollectProjectFiles(root, 50))
	sendMsg(m, tea.WindowSizeMsg{Width: 110, Height: 30})

	// Status bar check: [Model | Mode | Think | Context%]
	view := m.View()
	if !strings.Contains(view, "gpt-5") ||
		!strings.Contains(view, "Mode: Plan") ||
		!strings.Contains(view, "Think: none") ||
		!strings.Contains(view, "25%") {
		t.Fatalf("unexpected status bar output:\n%s", view)
	}

	// Shift+Tab cycles Plan -> Normal -> YOLO.
	sendKey(m, tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.Mode() != tools.ModeNormal {
		t.Fatalf("expected ModeNormal after Shift+Tab, got %s", m.Mode())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.Mode() != tools.ModeYOLO {
		t.Fatalf("expected ModeYOLO after second Shift+Tab, got %s", m.Mode())
	}

	// Alt+T cycles thinking level.
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}, Alt: true})
	if m.ActiveThinkingLevel() != provider.ThinkingLow {
		t.Fatalf("expected ThinkingLow after Alt+T, got %s", m.ActiveThinkingLevel())
	}

	// Ctrl+P opens model picker and Enter selects second model.
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.ActivePicker() != PickerModel {
		t.Fatalf("expected PickerModel open, got %s", m.ActivePicker())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActiveModelName() != "claude-sonnet-4" || m.ActivePicker() != PickerNone {
		t.Fatalf("expected claude-sonnet-4 selected, model=%s picker=%s", m.ActiveModelName(), m.ActivePicker())
	}

	// @file autocomplete + Tab acceptance.
	typeText(m, "inspect @model.go")
	m.updateAutocomplete()
	kind, cands, _ := m.AutocompleteState()
	if kind != AutocompleteFile || len(cands) == 0 {
		t.Fatalf("expected @file autocomplete candidates, kind=%s len=%d", kind, len(cands))
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyTab})
	if !strings.Contains(m.InputValue(), "@internal/tui/model.go") {
		t.Fatalf("expected @file completion applied, got %q", m.InputValue())
	}

	// /command autocomplete.
	typeText(m, "/mo")
	m.updateAutocomplete()
	ckind, ccands, _ := m.AutocompleteState()
	if ckind != AutocompleteCommand || len(ccands) == 0 {
		t.Fatalf("expected /command autocomplete candidates, kind=%s len=%d", ckind, len(ccands))
	}

	// Clear autocomplete state before testing Esc cancellation of active run.
	typeText(m, "")
	m.clearAutocomplete()

	var canceled atomic.Bool
	_, cancel := context.WithCancel(context.Background())
	m.agentRunning = true
	m.cancelRun = func() {
		canceled.Store(true)
		cancel()
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !canceled.Load() {
		t.Fatal("expected Esc to cancel active run")
	}

	// First Ctrl+C does not quit; double Ctrl+C within window quits.
	_, cmd1 := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd1 != nil {
		t.Fatal("first Ctrl+C should not immediately quit")
	}
	now = now.Add(500 * time.Millisecond)
	nextM, cmd2 := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd2 == nil {
		t.Fatal("expected tea.Quit command on second Ctrl+C within window")
	}
	if typed, ok := nextM.(*Model); ok && !typed.quitting {
		t.Fatal("expected model quitting flag set")
	}
	var _ sync.Mutex
}

</file>

<file path="internal/tui/types.go">
// Package tui implements Apollo's full-screen terminal user interface using
// Bubble Tea, Lip Gloss, Bubbles, and Glamour.
package tui

import (
	"context"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
)

// ModelOption describes an entry available in the Ctrl+P / /model picker.
type ModelOption struct {
	Provider string
	Model    string
	Label    string
}

// SlashCommandMeta describes a slash command shown in / autocomplete.
type SlashCommandMeta struct {
	Name        string
	Description string
	Usage       string
}

// Options configures the Bubble Tea TUI model for a session.
type Options struct {
	Agent            *agent.Agent
	Queue            *agent.PromptQueue
	Store            *db.Store
	Config           config.Config
	ProjectRoot      string
	GlobalConfigDir  string
	SessionID        string
	SessionTitle     string
	ActiveProvider   string
	ActiveModel      string
	Models           []ModelOption
	PermissionMode   tools.PermissionMode
	ThinkingLevel    provider.ThinkingLevel
	MaxContextTokens int
	UsedContext      int
	InitialPins      []string
	Commands         []SlashCommandMeta
	Now              func() time.Time
}

// usageTotals tracks token counters for a model within the current session.
type usageTotals struct {
	InputTokens      int
	OutputTokens     int
	ReasoningTokens  int
	CacheReadTokens  int
	CacheWriteTokens int
}

func (u usageTotals) total() int {
	return u.InputTokens + u.OutputTokens + u.ReasoningTokens + u.CacheReadTokens + u.CacheWriteTokens
}

func (u *usageTotals) addUsage(in provider.Usage) {
	u.InputTokens += in.InputTokens
	u.OutputTokens += in.OutputTokens
	u.ReasoningTokens += in.ReasoningTokens
	u.CacheReadTokens += in.CacheReadTokens
	u.CacheWriteTokens += in.CacheWriteTokens
}

// BlockKind identifies the visual type of an item in the scrollable chat log.
type BlockKind string

const (
	BlockUser      BlockKind = "user"
	BlockAssistant BlockKind = "assistant"
	BlockThinking  BlockKind = "thinking"
	BlockTool      BlockKind = "tool"
	BlockQueued    BlockKind = "queued"
	BlockInfo      BlockKind = "info"
	BlockError     BlockKind = "error"
)

// ChatBlock represents a single rendered block in the chat viewport.
type ChatBlock struct {
	ID          string
	Kind        BlockKind
	Title       string
	Content     string
	Diff        string
	Summary     string
	Expanded    bool
	Running     bool
	IsError     bool
	StartedAt   time.Time
	Elapsed     time.Duration
	ToolCallID  string
	QueuedID    string
	SessionTurn int64
}

// PickerKind identifies which interactive overlay/picker is currently open.
type PickerKind string

const (
	PickerNone     PickerKind = ""
	PickerMode     PickerKind = "mode"
	PickerModel    PickerKind = "model"
	PickerThinking PickerKind = "thinking"
	PickerSessions PickerKind = "sessions"
	PickerApproval PickerKind = "approval"
)

// PickerItem represents a selectable option inside a modal picker.
type PickerItem struct {
	ID       string
	Label    string
	Detail   string
	Provider string
	Model    string
	Thinking provider.ThinkingLevel
	Mode     tools.PermissionMode
}

// ApprovalPrompt holds an in-flight tool permission request from SessionContext.
type ApprovalPrompt struct {
	Request tools.ApprovalRequest
	ReplyCh chan<- bool
}

// AutocompleteKind identifies whether the user is completing a @file or /command.
type AutocompleteKind string

const (
	AutocompleteNone    AutocompleteKind = ""
	AutocompleteFile    AutocompleteKind = "file"
	AutocompleteCommand AutocompleteKind = "command"
)

// AutocompleteCandidate is a single suggestion shown above the input box.
type AutocompleteCandidate struct {
	Kind        AutocompleteKind
	Value       string // e.g. "internal/tui/model.go" or "/model"
	Display     string // e.g. "@internal/tui/model.go" or "/model"
	Description string
}

// --- Bubble Tea Messages (tea.Msg) ---

// AgentEventMsg wraps a streaming or lifecycle event emitted by agent.Agent.Run.
type AgentEventMsg struct {
	Event agent.Event
}

// AgentRunDoneMsg signals that an active agent.Run invocation has finished.
type AgentRunDoneMsg struct {
	FinalText string
	Err       error
}

// ApprovalRequestMsg asks the TUI to present an approval prompt to the user.
type ApprovalRequestMsg struct {
	Ctx     context.Context
	Request tools.ApprovalRequest
	ReplyCh chan<- bool
}

// SessionsLoadedMsg carries stored SQLite sessions for the /sessions picker.
type SessionsLoadedMsg struct {
	Sessions []db.Session
	Err      error
}

// ProjectFilesLoadedMsg carries candidate project file paths for @file autocomplete.
type ProjectFilesLoadedMsg struct {
	Files []string
}

// StatusNoticeMsg displays a transient or informational status message in the chat log.
type StatusNoticeMsg struct {
	Text    string
	IsError bool
}

// spinnerTickMsg advances the loading/thinking animation while an agent run is
// active.
type spinnerTickMsg struct{}

// SessionSwitchedMsg updates active session metadata after /new or /sessions.
type SessionSwitchedMsg struct {
	SessionID string
	Title     string
	ClearLog  bool
}

</file>
