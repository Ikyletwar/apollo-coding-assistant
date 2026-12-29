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
