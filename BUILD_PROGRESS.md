# Build Progress — Apollo

Status aktual: **v1.0 (Fase 1–10) selesai**, hardening produksi **P0–P2 selesai**, dan polish **P3 selesai** (lihat `ROADMAP-PROGRESS.md` untuk checklist, commit hash, dan handoff). Semua verifikasi standar: `CGO_ENABLED=0 go build ./...`, `go vet ./...`, `CGO_ENABLED=0 go test -count=1 ./...`, dan race test package terdampak lulus. Binary `apollo` terpasang via `make install` ke `~/.local/bin/apollo`.

## Status Fase Saat Ini

- **Fase 1–10 (v1.0) — DONE (historis, dipertahankan).** Fondasi config/SQLite, prompt hierarchy + skills, dual provider streaming, core file/search tools, bash PGID, MCP client + sub-agent, agent loop/compaction, TUI, slash commands, dan CLI/headless sudah lengkap dan teruji.
- **P0 — Production safety/correctness blockers — DONE (6/6).** Detail dan commit ada di `ROADMAP-PROGRESS.md`.
- **P1 — Production hardening — DONE (8/8).** Dynamic model router, shared usage/budget ledger, subagent bounds/mutation, timeout/retry de-amplification, bounded subprocess shutdown (bash + MCP), MCP safety/caps/approval transparency, provider wire compatibility/usage, prompt trust/caps/secret isolation.
- **P2 — Quality, efficiency, operational robustness — DONE (5/5).** Session-lifetime read dedup, canonical parallel conflict keys, atomic/locked undo with rollback and scope notice, prompt/compaction efficiency + benchmarks (`BENCHMARKS.md`), structured diagnostics + redacted debug log + provider error classes.
- **P3 — Polish and documentation — DONE (2/2).** APO-P3-01 reconciled docs with actual code/tests; APO-P3-02 fixed UTF-8-safe truncation (tools/MCP/SSE notifications), actual read-dedup range reporting, config directory/DB file permissions, and added fuzz tests for truncators/parsers.
- **Fase 11–12 (`Plan_v1.1.md`) — BELUM.** Dynamic external plugins, lifecycle hooks, Markdown custom commands, `/reload`, `self_source_dir`, dan `/rebuild` belum diimplementasikan. `Plan.md`/`Plan_v1.1.md` adalah dokumen historis/rencana; perilaku aktual didokumentasikan di `ARCHITECTURE.md` dan `README.md`.

## Catatan Historis v1.0 (fase 1–10)

Catatan berikut mendokumentasikan penyelesaian awal v1.0. Beberapa catatan "belum" di versi lama sudah usang dan telah dikoreksi di bawah:

- **Fase 1** — `internal/config`, `internal/db`, `cmd/apollo`: config `0600` + direktori `0700`, ekspansi env di memori, `compact_model`/`subagent_model` (string atau map `provider/model`), provider/thinking profile, SQLite (`sessions`, `messages`, `pins`, `file_snapshots`, `session_state`).
- **Fase 2** — `internal/prompt`: instruksi global/proyek (`AGENT.md`/`CLAUDE.md`/`CRUSH.md`), prompt cacheable/dynamic suffix + `/pin`, skill progressive disclosure, project scanner + `/init`.
- **Fase 3** — `internal/provider`: streaming OpenAI (`/chat/completions` & `/responses`) + Anthropic (`/messages`, extended thinking, prompt caching), normalisasi lintas vendor, thinking detect/override, token counter, retry/backoff, `BuildFromConfig`, router dan ledger (ditambahkan di P1).
- **Fase 4–5** — `internal/tools`: read/write/edit (exact single-match, unified diff, atomic write, per-file mutex, snapshot), grep/glob (rg + fallback), load_skill, bash process group + timeout 30s/maks 120s + head/tail 300 baris, permission engine 4 mode. (Kebijakan shell aktual: Plan menolak bash, Normal/YOLO selalu minta approval, Admin tanpa approval; lihat `ARCHITECTURE.md`.)
- **Fase 6** — `internal/mcp` + `task`: MCP client lazy stdio/HTTP, schema stripping, dan sub-agent. (Catatan lama "MCP belum didaftarkan" sudah tidak berlaku: tool `mcp` terdaftar lewat `tools.NewDefaultPhase6WithMCPRegistry` di CLI dan bisa diperiksa dengan `/mcp`.)
- **Fase 7** — `internal/agent`: agentic loop, eksekusi tool paralel, prompt queue, pembatalan, pruning, compaction 5 bagian + pin, auto-compact 80%, persistensi SQLite. Read dedup kini session-scoped lintas turn (P2-01) dan verification/limits/diagnostics ditambahkan di P1–P2.
- **Fase 8–9** — `internal/tui`: TUI alternate screen, picker, shortcut (`Ctrl+P` untuk model picker karena Enter = `Ctrl+M`), approval queue, prompt queue, slash commands lengkap termasuk `/mcp`, `/usage`, `/undo`, `/think`, `/sessions`, `/new`, `/export`.
- **Fase 10** — `cmd/apollo`: flag `-p`, positional prompt, stdin pipe, `--continue`, `--session`, `--mode`, `--json`, `--debug-log`, `--version`, `--help`; wiring provider/router/MCP/tools/prompt/agent/TUI/headless.

## Verifikasi

Lihat `ROADMAP-PROGRESS.md` bagian "Verifikasi standar". Ringkasnya:

```bash
GOCACHE=/tmp/opencode/apollo-gocache GOTMPDIR=/tmp/opencode CGO_ENABLED=0 go test -count=1 ./...
go vet ./...
GOCACHE=/tmp/opencode/apollo-gocache-race GOTMPDIR=/tmp/opencode CGO_ENABLED=1 go test -race -count=1 ./internal/<pkg>/
make install   # bila perubahan menyentuh CLI/TUI
```

## Handoff

Gunakan `ROADMAP-PROGRESS.md` sebagai sumber utama status task/commit. Jangan mulai Fase 11/12 sebelum P3 selesai dan roadmap menandai fase berikutnya.
