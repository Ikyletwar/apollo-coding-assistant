package agent

import (
	"context"
	"encoding/json"
	"io"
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
	checkpoint, ckErr := store.LoadCompaction("s-agent")
	if ckErr != nil || strings.TrimSpace(checkpoint.MessagesJSON) == "" || checkpoint.ThroughMessageID <= 0 {
		t.Fatalf("compaction checkpoint not persisted: state=%+v err=%v", checkpoint, ckErr)
	}
	restored, rErr := LoadSessionHistory(store, "s-agent")
	if rErr != nil || len(restored.History) == 0 || !strings.Contains(restored.History[0].Content, "Tujuan") {
		t.Fatalf("resume did not use compaction checkpoint: err=%v history=%+v", rErr, restored.History)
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

func TestStreamRetryPartialAndDiagnostics(t *testing.T) {
	// Retryable stream-start failure followed by success.
	var calls atomic.Int32
	prov := &scriptedProvider{
		fn: func(_ context.Context, callNum int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			calls.Add(1)
			if callNum == 1 {
				return nil, &provider.HTTPStatusError{StatusCode: 503, Body: "busy"}
			}
			return []provider.StreamEvent{
				{Type: provider.EventTextDelta, Delta: "recovered"},
				{Type: provider.EventDone},
			}, nil
		},
	}
	ag := New(Config{Provider: prov, ActiveModel: "m"})
	var retryDiag bool
	out, err := ag.Run(context.Background(), "hello", func(ev Event) {
		if ev.Type == EventDiagnostic && ev.Kind == "stream_retry" {
			retryDiag = true
		}
	})
	if err != nil || out != "recovered" {
		t.Fatalf("run out=%q err=%v", out, err)
	}
	if !retryDiag {
		t.Fatal("expected stream_retry diagnostic")
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 attempts, got %d", calls.Load())
	}

	// Retryable mid-stream error with no output retries; with partial output it
	// must not retry and must mark partial output explicitly.
	var calls2 atomic.Int32
	prov2 := &scriptedProvider{
		fn: func(_ context.Context, callNum int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			calls2.Add(1)
			if callNum == 1 {
				return []provider.StreamEvent{
					{Type: provider.EventError, Err: io.ErrUnexpectedEOF},
				}, nil
			}
			return []provider.StreamEvent{
				{Type: provider.EventTextDelta, Delta: "ok-after-empty-failure"},
				{Type: provider.EventDone},
			}, nil
		},
	}
	ag2 := New(Config{Provider: prov2, ActiveModel: "m"})
	if out, err := ag2.Run(context.Background(), "hi", nil); err != nil || out != "ok-after-empty-failure" {
		t.Fatalf("empty-failure retry out=%q err=%v", out, err)
	}
	if calls2.Load() != 2 {
		t.Fatalf("expected retry after empty stream error, calls=%d", calls2.Load())
	}

	var calls3 atomic.Int32
	prov3 := &scriptedProvider{
		fn: func(_ context.Context, _ int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			calls3.Add(1)
			return []provider.StreamEvent{
				{Type: provider.EventTextDelta, Delta: "partial text"},
				{Type: provider.EventError, Err: io.ErrUnexpectedEOF},
			}, nil
		},
	}
	ag3 := New(Config{Provider: prov3, ActiveModel: "m"})
	var partialDiag bool
	out3, err3 := ag3.Run(context.Background(), "hi", func(ev Event) {
		if ev.Type == EventDiagnostic && ev.Kind == "partial_response" {
			partialDiag = true
		}
	})
	if err3 == nil {
		t.Fatal("expected stream error for partial response")
	}
	if calls3.Load() != 1 {
		t.Fatalf("must not retry after output was streamed, calls=%d", calls3.Load())
	}
	if !strings.Contains(out3, "partial text") || !strings.Contains(out3, "Partial response") {
		t.Fatalf("partial output not preserved/marked: %q", out3)
	}
	if !partialDiag {
		t.Fatal("expected partial_response diagnostic")
	}

	// Empty completed stream retries and then succeeds; persistent emptiness is
	// reported as an explicit error rather than a silent empty answer.
	var emptyCalls atomic.Int32
	emptyProv := &scriptedProvider{
		fn: func(_ context.Context, callNum int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			emptyCalls.Add(1)
			if callNum == 1 {
				return []provider.StreamEvent{{Type: provider.EventDone}}, nil
			}
			return []provider.StreamEvent{
				{Type: provider.EventTextDelta, Delta: "non-empty"},
				{Type: provider.EventDone},
			}, nil
		},
	}
	agEmpty := New(Config{Provider: emptyProv, ActiveModel: "m"})
	outEmpty, errEmpty := agEmpty.Run(context.Background(), "hi", nil)
	if errEmpty != nil || outEmpty != "non-empty" || emptyCalls.Load() != 2 {
		t.Fatalf("empty-response retry failed: out=%q err=%v calls=%d", outEmpty, errEmpty, emptyCalls.Load())
	}

	alwaysEmpty := &scriptedProvider{
		fn: func(_ context.Context, _ int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			return []provider.StreamEvent{{Type: provider.EventDone}}, nil
		},
	}
	agAlwaysEmpty := New(Config{Provider: alwaysEmpty, ActiveModel: "m"})
	if _, err := agAlwaysEmpty.Run(context.Background(), "hi", nil); err == nil || !strings.Contains(err.Error(), "empty response") {
		t.Fatalf("expected explicit empty response error, got %v", err)
	}
}

func TestAgentRuntimeLimitsAndPersistenceDiagnostics(t *testing.T) {
	// MaxIterations with repeated unknown tool calls.
	loopProv := &scriptedProvider{
		fn: func(_ context.Context, _ int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			return []provider.StreamEvent{
				{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{ID: "c1", Name: "missing", Arguments: json.RawMessage(`{}`)}},
				{Type: provider.EventDone},
			}, nil
		},
	}
	ag := New(Config{Provider: loopProv, ActiveModel: "m", MaxIterations: 2})
	if _, err := ag.Run(context.Background(), "loop", nil); err == nil || !strings.Contains(err.Error(), "maximum iterations limit") {
		t.Fatalf("expected max iterations error, got %v", err)
	}

	// MaxToolCalls counts calls before executing.
	multiProv := &scriptedProvider{
		fn: func(_ context.Context, _ int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			return []provider.StreamEvent{
				{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{ID: "a", Name: "missing", Arguments: json.RawMessage(`{}`)}},
				{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{ID: "b", Name: "missing", Arguments: json.RawMessage(`{}`)}},
				{Type: provider.EventDone},
			}, nil
		},
	}
	agLimit := New(Config{Provider: multiProv, ActiveModel: "m", MaxToolCalls: 1})
	if _, err := agLimit.Run(context.Background(), "tools", nil); err == nil || !strings.Contains(err.Error(), "maximum tool calls limit") {
		t.Fatalf("expected max tool calls error, got %v", err)
	}

	// TokenBudget enforced between iterations.
	budgetProv := &scriptedProvider{
		fn: func(_ context.Context, _ int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			return []provider.StreamEvent{
				{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{ID: "t", Name: "missing", Arguments: json.RawMessage(`{}`)}},
				{Type: provider.EventUsage, Usage: &provider.Usage{InputTokens: 80, OutputTokens: 30}},
				{Type: provider.EventDone},
			}, nil
		},
	}
	agBudget := New(Config{Provider: budgetProv, ActiveModel: "m", TokenBudget: 100})
	if _, err := agBudget.Run(context.Background(), "budget", nil); err == nil || !strings.Contains(err.Error(), "token budget exceeded") {
		t.Fatalf("expected token budget error, got %v", err)
	}

	// RunTimeout cancels a blocked provider call.
	blockProv := &scriptedProvider{
		fn: func(ctx context.Context, _ int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	agTimeout := New(Config{Provider: blockProv, ActiveModel: "m", RunTimeout: 30 * time.Millisecond})
	start := time.Now()
	if _, err := agTimeout.Run(context.Background(), "slow", nil); err == nil {
		t.Fatal("expected timeout error")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("timeout took too long: %v", time.Since(start))
	}

	// Persistence errors must be reported as structured diagnostics.
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateSession("s-closed", "closed"); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()
	okProv := &scriptedProvider{
		fn: func(_ context.Context, _ int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			return []provider.StreamEvent{
				{Type: provider.EventTextDelta, Delta: "done"},
				{Type: provider.EventDone},
			}, nil
		},
	}
	agPersist := New(Config{Provider: okProv, Store: store, SessionID: "s-closed", ActiveModel: "m"})
	var sawPersistErr bool
	out, err := agPersist.Run(context.Background(), "persist", func(ev Event) {
		if ev.Type == EventDiagnostic && ev.Kind == "persistence_error" && ev.IsError {
			sawPersistErr = true
		}
	})
	if err != nil || out != "done" {
		t.Fatalf("run with closed store out=%q err=%v", out, err)
	}
	if !sawPersistErr {
		t.Fatal("expected persistence_error diagnostic")
	}
}

func TestAgentVerificationWorkflow(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "input.txt"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	boundary, err := tools.NewBoundary(root)
	if err != nil {
		t.Fatal(err)
	}
	locks := tools.NewFileLockMap()
	reg, err := tools.NewDefaultPhase5Registry(boundary, locks, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Mutating write triggers configured verification command.
	var call int
	prov := &scriptedProvider{
		fn: func(_ context.Context, _ int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			call++
			if call == 1 {
				args, _ := json.Marshal(map[string]string{"path": "out.txt", "content": "written"})
				return []provider.StreamEvent{
					{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{ID: "w1", Name: "write_file", Arguments: args}},
					{Type: provider.EventDone},
				}, nil
			}
			return []provider.StreamEvent{
				{Type: provider.EventTextDelta, Delta: "work complete"},
				{Type: provider.EventDone},
			}, nil
		},
	}
	ag := New(Config{
		Provider:       prov,
		Registry:       reg,
		Boundary:       boundary,
		Locks:          locks,
		ActiveModel:    "m",
		PermissionMode: tools.ModeYOLO,
		VerifyCommands: []string{"printf VERIFY_RAN"},
	})
	var verifyEvents int
	out, err := ag.Run(context.Background(), "write file", func(ev Event) {
		if ev.Type == EventVerify {
			verifyEvents++
			if !strings.Contains(ev.Output, "VERIFY_RAN") {
				t.Errorf("verify output = %q", ev.Output)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if verifyEvents != 1 || !strings.Contains(out, "Verification Results") || !strings.Contains(out, "VERIFY_RAN") {
		t.Fatalf("verification did not run/appended: events=%d out=%q", verifyEvents, out)
	}

	// Read-only run must not trigger verification.
	call = 0
	readProv := &scriptedProvider{
		fn: func(_ context.Context, _ int, _ provider.ChatRequest) ([]provider.StreamEvent, error) {
			call++
			if call == 1 {
				return []provider.StreamEvent{
					{Type: provider.EventToolCall, ToolCall: &provider.ToolCall{ID: "r1", Name: "read_file", Arguments: json.RawMessage(`{"path":"input.txt"}`)}},
					{Type: provider.EventDone},
				}, nil
			}
			return []provider.StreamEvent{
				{Type: provider.EventTextDelta, Delta: "read complete"},
				{Type: provider.EventDone},
			}, nil
		},
	}
	agRead := New(Config{
		Provider:       readProv,
		Registry:       reg,
		Boundary:       boundary,
		Locks:          locks,
		ActiveModel:    "m",
		PermissionMode: tools.ModeYOLO,
		VerifyCommands: []string{"printf SHOULD_NOT_RUN"},
	})
	var readVerify int
	outRead, err := agRead.Run(context.Background(), "read file", func(ev Event) {
		if ev.Type == EventVerify {
			readVerify++
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if readVerify != 0 || strings.Contains(outRead, "SHOULD_NOT_RUN") {
		t.Fatalf("read-only run triggered verification: events=%d out=%q", readVerify, outRead)
	}

	report, failed, err := ag.VerifyNow(context.Background(), []string{"true", "false"})
	if err != nil {
		t.Fatal(err)
	}
	if !failed || !strings.Contains(report, "[ok] true") || !strings.Contains(report, "[failed] false") {
		t.Fatalf("VerifyNow report=%q failed=%v err=%v", report, failed, err)
	}
}

func TestLoadSessionHistoryStructuredCompactionAndWarnings(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateSession("sess-restore", "restore"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMessage("sess-restore", 1, "user", "old user"); err != nil {
		t.Fatal(err)
	}
	through, err := store.MaxMessageID("sess-restore")
	if err != nil {
		t.Fatal(err)
	}
	compacted := []provider.Message{
		{Role: provider.RoleSystem, Content: "compacted summary"},
		{Role: provider.RoleUser, Content: "recent user"},
	}
	payload, _ := json.Marshal(compacted)
	if err := store.SaveCompaction(db.CompactionState{
		SessionID:        "sess-restore",
		Summary:          "summary",
		ThroughMessageID: through,
		MessagesJSON:     string(payload),
	}); err != nil {
		t.Fatal(err)
	}
	// Structured tool-call assistant + tool result after checkpoint.
	assistant := provider.Message{
		Role:    provider.RoleAssistant,
		Content: "calling tool",
		ToolCalls: []provider.ToolCall{{
			ID: "tc-1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.go"}`),
		}},
	}
	meta, _ := provider.EncodeMessageMetadata(assistant)
	if _, err := store.AddStructuredMessage("sess-restore", 2, string(assistant.Role), assistant.Content, meta); err != nil {
		t.Fatal(err)
	}
	toolMsg := provider.Message{
		Role: provider.RoleTool,
		ToolResults: []provider.ToolResult{{
			ToolCallID: "tc-1", Name: "read_file", Content: "ok",
		}},
	}
	toolMeta, _ := provider.EncodeMessageMetadata(toolMsg)
	if _, err := store.AddStructuredMessage("sess-restore", 2, string(toolMsg.Role), "", toolMeta); err != nil {
		t.Fatal(err)
	}
	// Malformed metadata must degrade gracefully with warning.
	if _, err := store.AddStructuredMessage("sess-restore", 3, "user", "after malformed", `{bad json`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddPin("sess-restore", "pin one"); err != nil {
		t.Fatal(err)
	}

	restored, err := LoadSessionHistory(store, "sess-restore")
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.History) != 5 {
		t.Fatalf("history len=%d: %+v", len(restored.History), restored.History)
	}
	if restored.History[0].Content != "compacted summary" {
		t.Fatalf("compaction checkpoint not used: %+v", restored.History)
	}
	if len(restored.History[2].ToolCalls) != 1 || restored.History[2].ToolCalls[0].ID != "tc-1" {
		t.Fatalf("structured assistant tool call lost: %+v", restored.History[2])
	}
	if len(restored.History[3].ToolResults) != 1 || restored.History[3].ToolResults[0].Content != "ok" {
		t.Fatalf("structured tool result lost: %+v", restored.History[3])
	}
	if restored.History[4].Content != "after malformed" || len(restored.Warnings) == 0 {
		t.Fatalf("malformed metadata fallback/warning failed: history=%+v warnings=%v", restored.History, restored.Warnings)
	}
	if len(restored.Pins) != 1 || restored.Pins[0] != "pin one" || restored.NextTurn != 3 {
		t.Fatalf("metadata restore mismatch: pins=%v nextTurn=%d", restored.Pins, restored.NextTurn)
	}

	// Corrupt compaction checkpoint should warn and fall back to raw records.
	if err := store.SaveCompaction(db.CompactionState{
		SessionID:        "sess-restore",
		Summary:          "broken",
		ThroughMessageID: through,
		MessagesJSON:     "{not json",
	}); err != nil {
		t.Fatal(err)
	}
	fallback, err := LoadSessionHistory(store, "sess-restore")
	if err != nil {
		t.Fatal(err)
	}
	if len(fallback.Warnings) == 0 || len(fallback.History) < 4 {
		t.Fatalf("corrupt checkpoint fallback failed: history=%d warnings=%v", len(fallback.History), fallback.Warnings)
	}
}

type capturingSubagentRunner struct {
	mu   sync.Mutex
	reqs []tools.SubagentTurnRequest
	fn   func(idx int, req tools.SubagentTurnRequest) tools.SubagentTurnResponse
}

func (r *capturingSubagentRunner) RunTurn(_ context.Context, req tools.SubagentTurnRequest) (tools.SubagentTurnResponse, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	idx := len(r.reqs)
	fn := r.fn
	r.mu.Unlock()
	if fn != nil {
		return fn(idx, req), nil
	}
	return tools.SubagentTurnResponse{Text: "done"}, nil
}

func (r *capturingSubagentRunner) last() tools.SubagentTurnRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) == 0 {
		return tools.SubagentTurnRequest{}
	}
	return r.reqs[len(r.reqs)-1]
}

func TestAgentSubagentInheritanceAndModelSync(t *testing.T) {
	runner := &capturingSubagentRunner{}
	reg := tools.NewRegistry()
	taskTool := tools.NewTaskTool(tools.TaskToolConfig{Registry: reg, Runner: runner})
	if err := reg.Register(taskTool); err != nil {
		t.Fatal(err)
	}
	ag := New(Config{
		Registry:      reg,
		ActiveModel:   "parent-1",
		SystemPrefix:  "HARNESS-PREFIX",
		SystemSuffix:  "SKILLS-SUFFIX",
		MaxIterations: 2,
		AppConfig:     config.Config{},
	})
	sess := tools.NewSessionContext("s", 1, tools.ModeYOLO, nil, nil)

	res, err := taskTool.Execute(context.Background(), sess, json.RawMessage(`{"prompt":"inspect"}`))
	if err != nil || res.IsError {
		t.Fatalf("task execution failed: err=%v res=%+v", err, res)
	}
	got := runner.last()
	if got.Model != "parent-1" || !strings.Contains(got.SystemPrompt, "HARNESS-PREFIX") || !strings.Contains(got.SystemPrompt, "SKILLS-SUFFIX") {
		t.Fatalf("subagent did not inherit parent context: model=%q prompt=%q", got.Model, got.SystemPrompt)
	}

	ag.SetModel("parent-2")
	ag.UpdateSystemPrompt("HARNESS-V2", "SUFFIX-V2")
	if _, err := taskTool.Execute(context.Background(), sess, json.RawMessage(`{"prompt":"again"}`)); err != nil {
		t.Fatal(err)
	}
	got = runner.last()
	if got.Model != "parent-2" || !strings.Contains(got.SystemPrompt, "HARNESS-V2") || !strings.Contains(got.SystemPrompt, "SUFFIX-V2") {
		t.Fatalf("subagent not synced after model/prompt update: model=%q prompt=%q", got.Model, got.SystemPrompt)
	}

	// MaxIterations configured on the parent flows to the subagent runner.
	runner.mu.Lock()
	runner.fn = func(_ int, _ tools.SubagentTurnRequest) tools.SubagentTurnResponse {
		return tools.SubagentTurnResponse{ToolCalls: []provider.ToolCall{{ID: "c", Name: "glob", Arguments: json.RawMessage(`{"pattern":"*.go"}`)}}}
	}
	runner.reqs = nil
	runner.mu.Unlock()
	loopRes, err := taskTool.Execute(context.Background(), sess, json.RawMessage(`{"prompt":"loop"}`))
	if err != nil || !loopRes.IsError || !strings.Contains(loopRes.Output, "maximum iteration limit (2)") {
		t.Fatalf("expected inherited iteration cap failure, err=%v res=%+v", err, loopRes)
	}
	runner.mu.Lock()
	callCount := len(runner.reqs)
	runner.mu.Unlock()
	if callCount != 2 {
		t.Fatalf("expected 2 subagent iterations, got %d", callCount)
	}
}
