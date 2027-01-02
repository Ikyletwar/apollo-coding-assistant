# Apollo Efficiency Baselines

Baseline fixtures live alongside the code as Go benchmarks and bound assertions.
They are deterministic, run offline, and guard prompt/compaction/MCP schema
budgets against regressions.

Run them with:

```sh
GOCACHE=/tmp/opencode/apollo-gocache GOTMPDIR=/tmp/opencode CGO_ENABLED=0 \
  go test -run '^$' -bench 'BenchmarkBuildPrompt|BenchmarkCompact|BenchmarkStripSchema' -benchmem \
  ./internal/prompt/ ./internal/agent/ ./internal/mcp/
```

Measured on 2027-01-02 (Linux amd64, Intel i3-1005G1):

| Fixture | Result |
|---|---|
| `BenchmarkBuildPromptTypical` | ~161 µs/op, ~100.7 KB/op, 303 allocs/op |
| `BenchmarkBuildPromptCappedWorstCase` | ~252 µs/op, ~176.8 KB/op, 305 allocs/op |
| `BenchmarkCompactTypical12Turns` | ~108 µs/op, ~152.9 KB/op, 91 allocs/op |
| `BenchmarkStripSchemaTypicalMCPTool` | ~62 µs/op, ~16.4 KB/op, ~73 MB/s, 356 allocs/op |

Bounded fixture snapshots (`go test -run Test... -v`):

- Typical prompt fixture (20 skills, 8 resources each, project/global
  instructions): 13,692 bytes, 57.0% of the 24,000-character cap.
- 12-turn compaction fixture: 36 messages -> compacted 8 messages; transcript
  8,523 estimated tokens against the 12,000-token transcript cap; summary 254
  bytes. Pinned notes remain only in the dynamic suffix.
- MCP schema fixture: 4,573 raw bytes -> 299 stripped bytes (-93.5%), within
  the 8 KB stripped-schema budget and the default schema byte cap.
- Skill metadata caps: 400-char descriptions, 20 listed resources per skill,
  160-char resource paths, 8,000-char total skill index; `load_skill` output
  lists at most 20 resources with 160-char paths and is bounded at 72 KB.
