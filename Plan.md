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
