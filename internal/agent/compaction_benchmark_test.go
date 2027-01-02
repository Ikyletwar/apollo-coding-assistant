package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/apollo-cli/apollo/internal/provider"
)

type benchmarkCompactor struct{}

func (benchmarkCompactor) CompleteCompaction(context.Context, string, string, string) (string, error) {
	return `1. Tujuan & Scope User
- Benchmark fixture goal.

2. Arsitektur & Keputusan Teknis
- Stable benchmark fixture.

3. Daftar File & Perubahan Spesifik
- internal/agent/context_manager.go

4. Error/Kendala Terakhir
- None.

5. Langkah Selanjutnya
- Continue.`, nil
}

func compactionBenchmarkMessages(turns int) []provider.Message {
	msgs := make([]provider.Message, 0, turns*3)
	body := strings.Repeat("Detailed context line for compaction benchmark. ", 20)
	for i := 0; i < turns; i++ {
		msgs = append(msgs,
			provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("Turn %d: %s", i, body)},
			provider.Message{
				Role:    provider.RoleAssistant,
				Content: body,
				ToolCalls: []provider.ToolCall{{
					ID:        fmt.Sprintf("call-%d", i),
					Name:      "read_file",
					Arguments: []byte(`{"path":"internal/agent/loop.go"}`),
				}},
			},
			provider.Message{
				Role: provider.RoleTool,
				ToolResults: []provider.ToolResult{{
					ToolCallID: fmt.Sprintf("call-%d", i),
					Name:       "read_file",
					Content:    body,
				}},
			},
		)
	}
	return msgs
}

func BenchmarkCompactTypical12Turns(b *testing.B) {
	cm := NewContextManager(ContextConfig{
		KeepRecentTurns: 2,
		Completer:       benchmarkCompactor{},
	})
	msgs := compactionBenchmarkMessages(12)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result, err := cm.Compact(context.Background(), msgs, "main-model", "")
		if err != nil {
			b.Fatal(err)
		}
		if !result.Compacted || len(result.Messages) == 0 {
			b.Fatal("expected compaction")
		}
	}
}

func TestCompactionBenchmarkFixtureIsBounded(t *testing.T) {
	cm := NewContextManager(ContextConfig{
		KeepRecentTurns: 2,
		Completer:       benchmarkCompactor{},
	})
	msgs := compactionBenchmarkMessages(12)
	result, err := cm.Compact(context.Background(), msgs, "main-model", "")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Compacted {
		t.Fatal("expected compaction")
	}
	if len(result.Messages) > 8 {
		t.Fatalf("compacted history too large: %d messages", len(result.Messages))
	}
	transcript := formatTranscript(msgs[:len(msgs)-6])
	if provider.EstimateTokens(transcript) > maxCompactionTranscriptTokens+1000 {
		t.Fatalf("fixture transcript unexpectedly huge: %d tokens", provider.EstimateTokens(transcript))
	}
	t.Logf("compaction fixture: input mensajes=%d -> %d; transcript=%d tokens (cap %d); summary=%d bytes", len(msgs), len(result.Messages), provider.EstimateTokens(transcript), maxCompactionTranscriptTokens, len(result.Summary))
}
