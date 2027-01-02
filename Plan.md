# MASTER PLAN: `apollo` — Ultra-Lightweight, Token-Efficient AI Coding Agent Harness (10-Phase Stateful Handoff)

> **Status historis:** Dokumen ini adalah rencana awal v1.0 (Fase 1–10). Seluruh Fase 1–10 sudah selesai, dan hardening produksi P0–P2 ditambahkan setelahnya (lihat `ROADMAP-PROGRESS.md`). Untuk perilaku aktual yang berlaku dan teruji, gunakan `README.md` dan `ARCHITECTURE.md`; detail di bawah dipertahankan sebagai catatan historis dengan koreksi yang ditandai.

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
  - `Ctrl+P` atau `/model`: Membuka *interactive picker* untuk mengganti model atau provider secara *seamless* di tengah sesi. (Terminal mengirim Enter sebagai `Ctrl+M`, jadi picker model tidak memakai `Ctrl+M`.)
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
- **Konfigurasi (`~/.config/apollo/config.json`):** Zero-config *first run* (otomatis membuat file `{}` dengan izin file `0600` dan direktori `0700` jika belum ada), mendukung referensi environment variable (`"$OPENROUTER_API_KEY"`), banyak *custom provider*, `compact_model`, dan `subagent_model`.
- **Dual Protocol:**
  - **OpenAI-Compatible** (`/v1/chat/completions` & `/v1/responses`) untuk OpenRouter, DeepSeek, Ollama, LM Studio, proxy kustom, dsb.
  - **Anthropic Messages API** (`/v1/messages`) dengan dukungan penuh *Extended Thinking* dan *Prompt Caching* (`cache_control`).
- **Seamless Model Switching (`/model` & `Ctrl+P`):** Bisa ganti model atau provider di tengah sesi tanpa menghapus riwayat percakapan (otomatis menormalisasi *thinking blocks* lintas vendor agar tidak memicu API error).
- **Dynamic Thinking / Effort:** Auto-detect kemampuan *reasoning* dari nama/ID model + *override* eksplisit per model di `config.json` (`thinking_levels`: `["none", "low", "medium", "high", "xhigh", "max"]`, `reasoning_effort`, `budget_tokens`), bisa diubah instan via `Alt+T` atau `/think <level>`.
- **Auto-Retry:** *Exponential backoff retry* terbatas untuk error jaringan sementara dan HTTP `429` / `502` / `503` / `504` / `529`, dengan cap delay, `Retry-After`, shared attempt budget (default 4 attempt), dan timeout `connect_timeout_sec`/`header_timeout_sec`/`idle_timeout_sec`/`request_timeout_sec` yang dapat dikonfigurasi per provider.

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
- **Auto-Dedup File Reads:** Melacak digest/size/mtime file yang sudah dibaca selama satu sesi (lintas turn); jika belum berubah untuk path+offset+limit yang sama, kembalikan pesan hemat token alih-alih mengirim ulang isi file. Cache diinvalidasi oleh write/edit dan dibersihkan saat sesi baru/restore.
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
  - **`Plan` Mode (Read-Only Planning ala OpenCode):** Tools baca (`read_file`, `grep`, `glob`, `load_skill`) berjalan otomatis di dalam proyek; `edit_file` dan `write_file` diblokir kecuali `.apollo/plan.md`; `bash` dinonaktifkan total di Plan (tidak ada allowlist read-only) dan `mcp call_tool` ditolak; akses luar proyek ditolak.
  - **`Normal` Mode (Default Terbatas & Aman):** Tools baca di dalam folder proyek otomatis jalan; setiap `edit_file`, `write_file`, perintah `bash`, dan `mcp call_tool` wajib meminta konfirmasi user (`[y/N]`); akses luar proyek wajib izin; perintah destruktif fatal (`rm -rf /`, `mkfs`, `dd of=/dev/...`, `sudo`, akses `~/.ssh`) diblokir.
  - **`YOLO` Mode (Auto-Execute + Guard):** `edit_file`/`write_file` di dalam folder proyek berjalan otomatis; akses tulis di luar proyek tetap butuh izin. `bash` **selalu** butuh konfirmasi di YOLO (dengan penanda destructive untuk operasi hapus); `mcp` hanya auto-approve tool yang operator-trusted atau read-only, side-effect untrusted tetap butuh izin.
  - **`Admin` Mode (Unrestricted High-Risk):** Tanpa approval per langkah (termasuk akses luar folder proyek dan shell); perintah fatal tetap diblokir pada jalur eksekusi non-Admin, sedangkan Admin adalah mode unrestricted. Mengaktifkan mode ini (via `/mode admin` atau memilih `Admin` di `/mode` picker) meminta konfirmasi risiko tinggi (`[y/N]`) dan menampilkan indikator merah di *status bar*.
- **Per-Turn Atomic `/undo`:** SQLite (`modernc.org/sqlite`) menyimpan `file_snapshots` per-turn; `/undo` memvalidasi target, memakai lock kanonik bersama, membuat backup sebelum restore, rollback/laporan partial saat gagal, dan menghapus snapshot hanya setelah sukses. Scope hanya file yang dimutasi lewat `write_file`/`edit_file`; perubahan `bash`, MCP, atau di luar Apollo tidak di-undo (pesan scope ditampilkan). Tersedia `/undo list` dan `/undo <turn>`.
- **Slash Commands Lengkap:** `/mode`, `/model`, `/think`, `/compact`, `/usage`, `/undo`, `/pin`, `/init`, `/skills`, `/setup`, `/sessions`, `/new` (alias `/clear`), `/export`, `/help`.

---

## PETA 10 FASE EKSEKUSI

**Status aktual (2027-01-02):** Seluruh Fase 1–10 **DONE** dan seluruh hardening produksi P0–P2 **DONE**; P3 (polish/dokumentasi) ditutup di sesi ini. Catatan "belum" pada daftar di bawah adalah status historis saat rencana awal ditulis dan sudah dikoreksi oleh `README.md`/`ARCHITECTURE.md`/`ROADMAP-PROGRESS.md`. Verifikasi standar lulus: build, vet, full test, race package terdampak, dan `make install`.

- **FASE 1 — Fondasi Proyek, Config, & SQLite Store [DONE]:** `go.mod`, `Makefile`, `cmd/apollo`, `internal/config` (zero-config first run `0600`, direktori `0700`, `$ENV_VAR` expansion, custom providers, thinking profiles, `compact_model`, `subagent_model` string/map), `internal/db` (sessions, messages + metadata, pins, file_snapshots, session_state compaction), dan unit test.
- **FASE 2 — System Prompt Hierarchy (`AGENT.md`), `SKILL.md` Loader, & `/init` Scanner [DONE]:** `internal/prompt` (global + proyek `AGENT.md`/`CLAUDE.md`/`CRUSH.md` dengan batas baca/budget/token cap default, `/pin` di suffix dinamis, progressive disclosure `SKILL.md`, scanner + generator `/init`). Handler `/init` konkret ada di `internal/tui/commands.go`.
- **FASE 3 — Dual Provider Adapters (OpenAI & Anthropic) + Thinking & Retry [DONE]:** `internal/provider` (streaming `ChatStream`, OpenAI `/chat/completions` & `/responses`, Anthropic `/messages` + extended thinking + prompt caching, normalisasi lintas vendor, thinking auto-detect/override dengan metadata catalog, hybrid token counter, retry + timeout + shared attempt budget, router model dinamis, ledger usage/budget). One-shot completion memakai `ChatStream` yang dikumpulkan.
- **FASE 4 — Core File & Search Tools + Surgical Edit + Atomic Snapshot [DONE]:** `internal/tools` (`read_file` dengan dedup session-scoped + truncation, `write_file`, `edit_file` exact single-match + unified diff, `grep`, `glob`, `load_skill`, per-file mutex kanonik, atomic write, snapshot per-turn, 4-mode permission, boundary/symlink containment, approval preview ter-redaksi).
- **FASE 5 — Bash Execution Tool (`PGID` + Timeout + Head/Tail) & 4-Mode Guardrails [DONE]:** `bash` dengan process group + `WaitDelay` + bounded shutdown, timeout 30s/maks 120s, head+tail 300 baris, batas output mentah, environment tersanitasi, blokir perintah fatal. Kebijakan aktual: Plan menolak bash, Normal/YOLO selalu minta approval, Admin tanpa approval (lihat `ARCHITECTURE.md`).
- **FASE 6 — MCP Client (`stdio` & `http`) & Sub-Agent (`task` Tool) [DONE]:** `internal/mcp` (lazy stdio/HTTP, stripped schema, caps, approval/trust, redacted bounded stderr, process-group cleanup, list-changed invalidation) + tool `mcp` terdaftar di registry via `NewDefaultPhase6WithMCPRegistry`, `/mcp` di TUI; `task` sub-agent (`MaxDepth = 1`, bounded iterasi/token/context, `explore`/`worker`, router provider/model, mutation reporting) dengan runner konkret di CLI.
- **FASE 7 — Agentic Loop, Prompt Queue, Auto-Dedup, Pruning, & Smart Compaction [DONE]:** `internal/agent` (parallel tool calling + scheduler konflik kanonik, FIFO prompt queue injeksi antar-turn, cancellation, read dedup session-scoped di `SessionContext` via `ForkForCall`, pruning output lama, compaction 5 bagian + keep last 2 turns + `/pin`, auto-compact 80%, checkpoint SQLite, usage ledger, verification opsional + repair terbatas, diagnostics terstruktur, approval wiring).
- **FASE 8 — Full-Screen TUI (Bubble Tea + Lip Gloss + Glamour) [DONE]:** `internal/tui` (alternate screen via `tui.Run`, collapsible thinking/tool blocks, non-blocking input + `[Queued]` + `Up` pop, status bar, autocomplete, `Shift+Tab` mode cycle, `Ctrl+P` model picker, `Alt+T` thinking cycle, `Esc` stop, double `Ctrl+C` exit, approval queue, spinner/loading, fixed dark glamour style).
- **FASE 9 — Slash Commands [DONE]:** `/mode`, `/model`, `/think`, `/compact`, `/usage`, `/undo` (atomic/locked, scope notice), `/pin`, `/init`, `/skills`, `/setup`, `/sessions`, `/new` & `/clear`, `/export`, `/mcp`, `/help` dengan integrasi SQLite/session/usage/approval.
- **FASE 10 — Entrypoint CLI (`--continue`, Headless `-p` / Pipe Mode) & Production Hardening [DONE]:** `cmd/apollo` lengkap: `-p`/positional/stdin, `--continue`, `--session`, `--mode`, `--json`, `--debug-log`, `--version`, `--help`; wiring provider/router/MCP/tools/prompt/agent/TUI/headless; verifikasi standar + `make install` ke `~/.local/bin/apollo`.

**Status Fase 11–12 (`Plan_v1.1.md`):** BELUM dikerjakan — belum ada dynamic external plugins, lifecycle hooks, Markdown custom commands, `/reload`, `self_source_dir`, maupun `/rebuild`; `tools.Registry` sudah `sync.RWMutex` dan flag `--session` sudah tersedia di CLI.
