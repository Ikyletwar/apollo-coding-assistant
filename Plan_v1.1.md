# EXPANSION PLAN v1.1: `apollo` — Self-Hosting Dynamic Plugins & Test-Gated Self-Rebuild (Fase 11 & 12)

> **Status historis/rencana:** Fase 11–12 **belum diimplementasikan**. Dokumen ini adalah rencana ekspansi v1.1 yang belum dieksekusi; jangan menganggap fitur-fitur di bawah sudah ada. Perilaku aktual saat ini didokumentasikan di `README.md`, `ARCHITECTURE.md`, dan `ROADMAP-PROGRESS.md` (hardening P0–P2 selesai; P3 polish/dokumentasi). Catatan: flag `--session <id>` dan `tools.Registry` dengan `sync.RWMutex` sudah tersedia lebih awal dari rencana ini.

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
