# Apollo Roadmap Progress

Last updated: 2027-01-02
Repo baseline: `master` @ `0b76cc5` (working tree clean)
Source audit: `/home/nihongo/.opencode/plan/apollo-production-audit-roadmap.md`

## Aturan wajib untuk AI (hemat token)

1. **Baca file ini dulu.** Jangan baca ulang seluruh audit roadmap kecuali detail
   sebuah task kurang; baru buka section `APO-P*` terkait di file source audit.
2. **Satu sesi chat = satu fase aktif.** Kerjakan hanya item di bagian
   `Active Phase`. Jangan mulai fase berikutnya di sesi yang sama.
3. **Urutan kerja:** ambil item `[ ]` pertama di Active Phase, ubah ke `[~]`,
   implementasi + test, lalu ubah ke `[x]` dengan tanggal + commit hash + catatan
   1 baris. Jika sesi berakhir sebelum selesai, biarkan `[~]` dan tulis sisa
   pekerjaan secara spesifik di `Handoff for next session`.
4. **Saat semua item Active Phase sudah `[x]`:** tandai fase itu `DONE`, pindahkan
   `Active Phase` ke fase berikutnya di file ini, lalu **berhenti** (jangan
   implementasi fase baru di sesi ini). Sesi berikutnya akan mulai dari fase itu.
5. **Token discipline:** gunakan `grep`/`sed`/`read` terarah, jangan dump file
   besar; jalankan test package terkait saat iterasi, full test sekali sebelum
   commit; ringkasan akhir singkat; jangan tempel output test panjang.
6. **Definition of done tiap task:** kode minimal sesuai pola repo, regression
   test, tidak ada perubahan tak terkait, update file ini, commit + push ke
   `origin master`. Jalankan `make install` jika perubahan menyentuh CLI/TUI.
7. **Verifikasi standar:**
   - `GOCACHE=/tmp/opencode/apollo-gocache GOTMPDIR=/tmp/opencode CGO_ENABLED=0 go test -count=1 ./...`
   - `go vet ./...`
   - race test untuk package yang berubah jika ada concurrency:
     `CGO_ENABLED=1 GOCACHE=/tmp/opencode/apollo-gocache-race GOTMPDIR=/tmp/opencode go test -race -count=1 ./internal/<pkg>/`

## Status fase

| Fase | Status | Progress | Catatan |
|---|---|---|---|
| P0 — Production safety/correctness blockers | DONE | 6/6 | Selesai di `4983438`; lanjut hardening `/connect` + live catalog |
| P1 — Production hardening | DONE | 8/8 | Selesai di `f7282cc`/`43eda86`; lanjut P2 |
| P2 — Quality, efficiency, operational robustness | DONE | 5/5 | APO-P2-05 selesai di `0a14855`; `/think` catalog metadata fix di `1d8ca0f` |
| P3 — Polish and documentation | DONE | 2/2 | APO-P3-02 selesai di `38226a4`; seluruh P0–P3 selesai |

## Completed Phase: P1 — Production hardening

- [x] **APO-P1-01 — Dynamic model router (main, compaction, subagent, `/init`)** — 2027-01-02; `5e262aa`; runtime router resolves main/compaction/subagent/init calls, supports provider/model overrides, and atomically switches TUI model state.
  - Scope: `ModelRef{Provider,Model}` + runtime router resolve saat call; adapters compaction/subagent/init pakai router; `SubagentTurnRequest` bawa provider/model & return usage; TUI `selectModel` update router atomik; dukung `compact_model`/`subagent_model` format `provider/model` atau map config; model unqualified tetap resolve ke active provider.
  - Accept: switch provider A→B membuat call compaction/subagent/init berikutnya ke adapter B; failed switch mempertahankan state lama; kompatibilitas model ID unqualified.
  - Test: fake provider A/B perekam request, TUI switch, compaction/subagent.
- [x] **APO-P1-02 — Shared usage/budget ledger termasuk auxiliary calls** — 2027-01-02; `1b1a5aa`; concurrency-safe ledger, atomic reservations, provider metering, and purpose/turn attribution added.
  - Scope: session meter concurrency-safe (`Record`, `Reserve`, `Remaining`) dengan atribusi main/turn/compaction/subagent/init; semua call lewat wrapper; cek budget atomik sebelum call + rekonsiliasi setelah usage aktual; semantics cache/write/reasoning tanpa double count; laporan lengkap di `/usage`/headless; opsi exemption/configurable untuk compaction.
  - Accept: usage child/compaction/init masuk total; budget menghentikan call berikutnya walau spend di subagent; reservasi concurrent tidak race; `/usage` cocok dengan recorded usage.
  - Test: fake provider deterministik multi-call, concurrency, boundary budget, fixture usage Anthropic/OpenAI.
- [x] **APO-P1-03 — Subagent context, quality, mutation correctness** — 2027-01-02; `11dc329` plus budget fixes; bounded child output/context/tokens, explicit empty-response error, router provider/model, and mutation propagation.
  - Scope: child turn lewat context-budget + router (bounded iteration/token cap); return usage; inherit/config thinking + output limit; output kosong jadi error/warning eksplisit; `Mutated` dari hasil tool aktual; pertahankan explore read-only.
  - Accept: usage child terhitung; output besar tidak melewati budget; empty response error eksplisit; explore tidak memicu verification; child cross-provider jalan.
  - Test: fake runner multi-iterasi, budget, empty response, mutation flag, explore, integrasi verification.
- [x] **APO-P1-04 — Network timeouts dan retry de-amplification** — 2027-01-02; shared HTTP attempt budget (4 default), configurable connect/header/idle/request deadlines, capped retry delay, oversized Retry-After stops retries. Full test/vet, provider/agent race, make install lulus. Commit: lihat `fix: bound provider deadlines and shared retry attempts`.
  - Scope: satu pemilik retry (utamakan HTTP provider; agent hanya recovery stream aman tanpa output dengan total attempt budget bersama); timeout connect/header/idle/run configurable dengan default aman; hormati `Retry-After` dan cap delay; jangan retry non-idempotent setelah partial/unknown; SSE idle watchdog.
  - Accept: 503 persisten maksimal sejumlah configured attempts (bukan 12); response hang batal sesuai timeout; `Retry-After` dihormati; cancellation bersih.
  - Test: httptest hitung attempt/hang body, stream retry agent, race.
- [x] **APO-P1-05 — Bounded subprocess shutdown (bash + MCP)** — 2027-01-02; `e415f02` plus regression; WaitDelay, process-group kill, pipe close, bounded teardown.
  - Scope: `Cmd.WaitDelay`, tutup/abaikan pipe saat cancel, process-group kill juga di MCP Close, bounded wait fallback, output timeout best-effort.
  - Accept: `setsid`/background child yang pegang stdout kembali dalam waktu terbatas; tidak ada orphan process group; MCP Close membunuh child; output normal tidak berubah.
  - Test: proses Unix dengan marker/ps (skip OS unsupported), unit test konfigurasi WaitDelay.
- [x] **APO-P1-06 — MCP safety, output bounds, approval transparency** — 2027-01-02; `f7282cc`; token-bounded redacted MCP output, tool/schema/description caps, trust/read-only approval gating, minimal scrubbed env, bounded redacted stderr, list-changed cache invalidation, and process-group Close verified.
  - Scope: truncation token-aware + UTF-8 safe; cap jumlah tool/schema/description bytes; approval tampilkan argumen/preview ter-redaksi; klasifikasi server/tool trusted/untrusted dan approval eksplisit untuk side-effect untrusted walau YOLO (atau allowlist config); env minimal untuk stdio server tanpa provider keys; kill process group saat Close; stderr bounded + redacted; list-changed refresh atau dokumentasikan cache TTL.
  - Accept: response 4MB terpotong sesuai limit; approval redacted + wajib untuk untrusted side-effect; env child tanpa provider key; schema/tool count capped; close kill group; UTF-8 invalid fixed.
  - Test: response besar, non-ASCII, schema malformed, process tree, approval capture.
- [x] **APO-P1-07 — Provider wire compatibility dan usage correctness** — 2027-01-02; pending commit; config-aware OpenAI max token field, Anthropic thinking ceiling, fixture wire tests.
  - Scope: encoding max token capability/config-aware (`max_completion_tokens` untuk official OpenAI reasoning bila perlu, tetap `max_tokens` untuk compatible provider); clamp thinking budget Anthropic ke min valid dan `max_output - reserved`; wire max_tokens hormati limit model/profile kecuali minimum API terdokumentasi; jangan naikkan diam-diam melebihi configured max tanpa justifikasi; usage sesuai semantics provider (fixture-tested, tanpa double count thinking/cache); replay reasoning item Responses API bila fixture/live butuh; capability fixture + klasifikasi error.
  - Accept: fixture test assert field wire eksak OpenAI chat/responses + Anthropic; thinking max tidak melebihi ceiling; total usage cocok fixture; test provider lama tetap lulus.
  - Test: httptest assert body request, unit budget/usage.
- [x] **APO-P1-08 — Prompt trust boundaries, caps, secret isolation** — 2027-01-02; `f7282cc`; default prompt cap + explicit unlimited opt-out, bounded instruction/skill/index reads, skill metadata caps, untrusted content/tool framing, non-git ancestor boundary, and shell/MCP secret scrubbing with injection regression tests.
  - Scope: terapkan `defaultMaxPromptChars` default (dengan opt-out unlimited eksplisit); cap deskripsi skill/index/resource; bound pembacaan instruction/skill sebelum parsing; trust tag jelas untuk konten repo/skill/tool/MCP; stop ancestor walk di boundary repo/home bila tanpa `.git` (atau configurable); pastikan secret tidak terekspos ke tool/subprocess; dokumentasikan prompt hierarchy bukan enforcement.
  - Accept: prompt default patuh cap; input skill/index/file raksasa bounded; parent non-git tidak memuat file tak terkait; injection test tidak bisa akses secret shell melewati policy.
  - Test: prompt/skill input raksasa, non-git dir, snapshot/token baseline, injection regression.

## Completed Phase: P2 — Quality, efficiency, operational robustness

- [x] **APO-P2-01 — Session-lifetime read deduplication** — 2027-01-02; `e932f10`; session-scoped read cache persists across turns, per-call context forks keep fresh snapshots, writes/edit invalidate, and New/RestoreSession clear cache.
  - Simpan satu session-scoped tool context/read cache di Agent/runtime; snapshot turn/mode/approval tetap per call; invalidate saat write/edit; cek mtime/digest; reset saat session switch/new.
  - Accept: read berulang lintas turn dedup; file berubah fresh; reset bersihkan cache. Test multi-turn fake provider + race.
- [x] **APO-P2-02 — Canonical parallel conflict keys + deterministic ordering** — 2027-01-02; `131883e`; scheduler resolves file paths through Boundary, shares shell policy, preserves submission order for canonical aliases while keeping independent paths parallel.
  - Resolve path via Boundary sebelum conflict key; kirim key kanonik ke scheduler; policy shell bersama; urutan deterministik untuk resource sama.
  - Accept: relative/absolute/symlink alias diserialisasi sesuai urutan submit; path independen tetap paralel. Test scheduler barrier + alias + race.
- [x] **APO-P2-03 — Undo atomicity, locking, scope reporting** — 2027-01-02; `527fca6`; shared canonical file locks, backup-before-restore with rollback/exact partial reporting, snapshots retained until success, and explicit bash/outside-project scope notices in `/undo`/docs.
  - Lock file/koordinasi active run; backup-before-restore + rollback saat gagal atau laporan partial eksak; simpan snapshot sampai sukses; jelaskan batasan bash/luar project di `/undo`/docs.
  - Accept: restore multi-file gagal rollback/partial eksak; `/undo` tidak race edit aktif; pesan scope bash jelas. Test fault injection file kedua, concurrent undo/write, mode/deletion/new-file.
- [x] **APO-P2-04 — Prompt/compaction efficiency cleanup** — 2027-01-02; `6d6461d`; pins deduplicated and kept only in dynamic suffix, prompt cap enforced, skill descriptions/resources capped (including `load_skill`), benchmark fixtures and `BENCHMARKS.md` added with measured prompt/compaction/MCP schema baselines.
  - Pins hanya sekali (dynamic suffix atau summary, bukan keduanya); terapkan prompt cap; cap deskripsi/resource per-skill; benchmark fixture prompt/compaction; ukur output schema MCP; optimasi setelah pengukuran.
  - Accept: pins muncul sekali; baseline prompt/tool bounded; benchmark terdokumentasi; constraint pinned tidak hilang. Test pins lintas compaction/resume, prompt cap, benchmark.
- [x] **APO-P2-05 — Observability, diagnostics, operational safeguards** — 2027-01-02; `0a14855` plus `/think` metadata fix `1d8ca0f`; structured request/generation/attempt/token/truncation/approval/duration event fields, redacted JSON-lines debug log via `-debug-log`/`APOLLO_DEBUG_LOG`, provider error classes, bounded redacted MCP stderr, and catalog-backed reasoning detection with alias/fallback handling.
  - Event/field diagnostik terstruktur (request id, generation, attempt, token estimasi/aktual, alasan truncation, sumber approval); optional debug log redacted; klasifikasi error provider; stderr MCP bounded; timing metric; default tanpa secret/konten tool.
  - Accept: diagnostik menjelaskan retry/compaction/truncation tanpa bocorkan secret. Test redaction + snapshot event + smoke manual.

## Completed Phase: P3 — Polish and documentation

- [x] **APO-P3-01 — Documentation/claims reconciliation** — 2027-01-02; `3b17c93`; README/ARCHITECTURE/BUILD_PROGRESS/Plan docs reconciled with actual MCP, shell policy, read-dedup, undo scope, verification, retry/timeout, and test commands; stale notes marked historical.
  - Update `ARCHITECTURE.md`, `BUILD_PROGRESS.md`, `README.md`, `Plan*.md` agar sesuai perilaku aktual: MCP, shell policy, read-dedup, undo scope, verification semantics, retry/timeout config, test commands; hapus/tandai catatan lama sebagai historis.
  - Accept: tidak ada klaim kontradiktif; docs cocok dengan kode/test.
- [x] **APO-P3-02 — Minor correctness/polish backlog** — 2027-01-02; `38226a4`; UTF-8-safe truncation across tools/MCP, SSE notification/response parsing, actual read-dedup range, restricted config-dir/DB permissions, and fuzz coverage.
  - Truncation UTF-8-safe + notifications di MCP; pesan dedup range aktual di `read_file` saat limit < total; summary byte/rune safety di bash; permission dir config existing + file DB restricted; fuzz parser/truncator.
  - Accept: truncation non-ASCII valid UTF-8; tidak ada kejutan path/permission. Test fuzz/unit.

## Active Phase: (none — P0–P3 complete)

Seluruh fase P0–P3 selesai. Fase 11–12 (`Plan_v1.1.md`) belum dimulai dan berada di luar roadmap hardening ini.

## Handoff for next session

- Tidak ada task aktif di roadmap hardening; semua P0–P3 selesai (`38226a4`).
- 2027-01-02: APO-P2-05 selesai di `0a14855` + `/think` metadata/alias fix `1d8ca0f`. Structured diagnostics, redacted debug log, provider error classes, bounded MCP stderr, catalog reasoning metadata; full test/vet/race/build/`make install`/diff check lulus.
- 2027-01-02: APO-P2-04 selesai di `6d6461d`. Pins single-source/dedup, skill caps, prompt/compaction/MCP benchmarks + `BENCHMARKS.md`; test/race `agent`/`tools`/`prompt`/`mcp` lulus.
- 2027-01-02: APO-P2-03 selesai di `527fca6`. Fault injection rollback/partial report, snapshot retention, concurrent undo/write lock, mode/deletion/recreate + race `tui` lulus.
- 2027-01-02: APO-P2-02 selesai di `131883e`. Canonical alias ordering/independent concurrency + race `tools`/`agent`/`tui` lulus.
- 2027-01-02: APO-P2-01 selesai di `e932f10`. Multi-turn read dedup/fresh/reset test + race `agent`/`tools` lulus.
- 2027-01-02: P1-06/P1-08 selesai di `f7282cc`. Full `go test ./...`, `go vet ./...`, race `mcp/tools/agent/prompt`, build, `make install`, dan `git diff --check` lulus.
- Jangan kerjakan P3 di sesi yang sama dengan P2.
- Setelah tiap task selesai: update checkbox + tulis commit hash + catatan singkat di bawah ini.
- Setelah seluruh P2 selesai: ubah status P2 menjadi `DONE`, set `Active Phase: P3`, lalu berhenti.

## Session log (ringkas, terbaru di atas)

- 2027-01-02 — APO-P3-02 selesai (`38226a4`): truncation UTF-8-safe (read/grep/bash/MCP/stderr), HTTP SSE MCP notifications multi-event, dedup range `read_file` aktual, config dir existing 0700 + DB file 0600, fuzz tests; full test/vet/race tools+mcp/build/make install lulus. P3 DONE 2/2; seluruh P0–P3 selesai.
- 2027-01-02 — APO-P3-01 selesai (`3b17c93`): docs (README/ARCHITECTURE/BUILD_PROGRESS/Plan/Plan_v1.1) direkonsiliasi dengan perilaku aktual; catatan lama ditandai historis. Lanjut APO-P3-02.
- 2027-01-02 — APO-P2-05 selesai (`0a14855`) + `/think` fix (`1d8ca0f`): structured redacted diagnostics/error classes + catalog reasoning metadata & alias matching untuk KENARIID/TokenRouter/Serambi. P2 DONE 5/5; Active Phase dipindah ke P3 (belum dikerjakan).
- 2027-01-02 — APO-P2-04 selesai (`6d6461d`): pins hanya sekali di dynamic suffix, prompt/skill caps, benchmark prompt/compaction/MCP schema terdokumentasi di `BENCHMARKS.md`. Lanjut P2-05.
- 2027-01-02 — APO-P2-03 selesai (`527fca6`): undo locks canonical paths, backup/rollback atomic + exact partial report, snapshots retained until success, scope bash/luar project diumumkan. Lanjut P2-04.
- 2027-01-02 — APO-P2-02 selesai (`131883e`): canonical parallel conflict keys via Boundary + shared shell policy + deterministic alias order. Lanjut P2-03.
- 2027-01-02 — APO-P2-01 selesai (`e932f10`): session-scoped read dedup cache di Agent dengan fork snapshot per call + reset lifecycle. Lanjut P2-02.
- 2027-01-02 — P1 selesai 8/8. P1-06/P1-08 di `f7282cc`; status P1 DONE + Active Phase P2 di `43eda86`; full test/vet/race/build/make install/diff check lulus. Active Phase dipindah ke P2; P2/P3 belum dikerjakan.
- 2026-01-02 — P0 selesai (`4983438`) + `/connect` auto-detect/live catalog + `/model` grouped search (`0b76cc5`). Working tree clean. Next: mulai P1-01.
