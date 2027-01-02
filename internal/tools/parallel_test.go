package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/provider"
)

func TestParallelBoundedOrderedAndPanic(t *testing.T) {
	calls := make([]provider.ToolCall, 8)
	for i := range calls {
		calls[i] = provider.ToolCall{ID: fmt.Sprint(i), Name: "test"}
	}
	var active, peak atomic.Int32
	out := ExecuteToolCallsParallel(context.Background(), calls, 2, func(_ context.Context, call provider.ToolCall) (ExecResult, error) {
		n := active.Add(1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		defer active.Add(-1)
		time.Sleep(10 * time.Millisecond)
		if call.ID == "3" {
			panic("failure")
		}
		return ExecResult{Output: call.ID}, nil
	}, ParallelHooks{})
	if peak.Load() != 2 {
		t.Fatalf("peak concurrency = %d", peak.Load())
	}
	for i, result := range out {
		if result.Call.ID != fmt.Sprint(i) {
			t.Fatalf("unordered result %d: %+v", i, result)
		}
		if i == 3 && !result.ExecResult.IsError {
			t.Fatal("panic not isolated")
		}
		if i != 3 && result.ExecResult.Output != fmt.Sprint(i) {
			t.Fatalf("unexpected result: %+v", result)
		}
	}
}

func TestParallelCanonicalAliasOrderingAndIndependentConcurrency(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.txt")
	if err := os.WriteFile(target, []byte("old\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "alias.txt")); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}
	boundary, err := NewBoundary(root)
	if err != nil {
		t.Fatal(err)
	}
	makeCall := func(id, path string) provider.ToolCall {
		args, _ := json.Marshal(map[string]string{"path": path})
		return provider.ToolCall{ID: id, Name: "write_file", Arguments: args}
	}
	calls := []provider.ToolCall{
		makeCall("0-relative", "target.txt"),
		makeCall("1-absolute", target),
		makeCall("2-symlink", "alias.txt"),
		makeCall("3-independent", "other.txt"),
	}
	// Relative, absolute, and symlink aliases must share one canonical key.
	wantKey := ToolCallConflictKeysWithBoundary(boundary, calls[0])
	if len(wantKey) != 1 {
		t.Fatalf("unexpected conflict key: %v", wantKey)
	}
	for _, call := range calls[1:3] {
		got := ToolCallConflictKeysWithBoundary(boundary, call)
		if len(got) != 1 || got[0] != wantKey[0] {
			t.Fatalf("alias %s keys = %v, want %v", call.ID, got, wantKey)
		}
	}
	if got := ToolCallConflictKeysWithBoundary(boundary, calls[3]); len(got) != 1 || got[0] == wantKey[0] {
		t.Fatalf("independent key = %v, must differ from %v", got, wantKey)
	}

	started := make(chan string, len(calls))
	release := map[string]chan struct{}{}
	for _, call := range calls {
		release[call.ID] = make(chan struct{})
	}
	var mu sync.Mutex
	var aliasOrder []string
	outCh := make(chan []ParallelCallOutcome, 1)
	go func() {
		outCh <- ExecuteToolCallsParallelWithBoundary(context.Background(), boundary, calls, 4, func(ctx context.Context, call provider.ToolCall) (ExecResult, error) {
			if call.ID[0] != '3' {
				mu.Lock()
				aliasOrder = append(aliasOrder, call.ID)
				mu.Unlock()
			}
			started <- call.ID
			select {
			case <-release[call.ID]:
			case <-ctx.Done():
				return ExecResult{IsError: true, Output: ctx.Err().Error()}, nil
			}
			return ExecResult{Output: call.ID}, nil
		}, ParallelHooks{})
	}()

	waitStarted := func(id string) {
		t.Helper()
		select {
		case got := <-started:
			if got != id {
				t.Fatalf("started %s, want %s", got, id)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for %s to start", id)
		}
	}
	// The independent call must overlap with the blocked alias call. Either
	// order of these two starts is valid.
	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case got := <-started:
			seen[got] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for initial calls, seen=%v", seen)
		}
	}
	if !seen["0-relative"] || !seen["3-independent"] {
		t.Fatalf("expected relative alias + independent call to start, got %v", seen)
	}
	select {
	case got := <-started:
		if got == "1-absolute" || got == "2-symlink" {
			t.Fatalf("alias call %s started before earlier alias completed", got)
		}
	default:
	}
	close(release["0-relative"])
	waitStarted("1-absolute")
	close(release["1-absolute"])
	waitStarted("2-symlink")
	close(release["2-symlink"])
	close(release["3-independent"])

	var out []ParallelCallOutcome
	select {
	case out = <-outCh:
	case <-time.After(5 * time.Second):
		t.Fatal("parallel scheduler did not finish after releasing all calls")
	}
	if len(out) != len(calls) {
		t.Fatalf("outcomes = %d", len(out))
	}

	mu.Lock()
	gotOrder := append([]string(nil), aliasOrder...)
	mu.Unlock()
	wantOrder := []string{"0-relative", "1-absolute", "2-symlink"}
	if fmt.Sprint(gotOrder) != fmt.Sprint(wantOrder) {
		t.Fatalf("alias start order = %v, want %v", gotOrder, wantOrder)
	}
	for i, outcome := range out {
		if outcome.Index != i || outcome.Call.ID != calls[i].ID || outcome.ExecResult.Output != calls[i].ID {
			t.Fatalf("outcome[%d] = %+v", i, outcome)
		}
	}
}

func TestParallelConflictAndCancel(t *testing.T) {
	args := json.RawMessage(`{"path":"same"}`)
	calls := []provider.ToolCall{{Name: "write_file", Arguments: args}, {Name: "read_file", Arguments: args}, {Name: "bash", Arguments: json.RawMessage(`{"command":"touch x"}`)}, {Name: "glob"}}
	var step atomic.Int32
	out := ExecuteToolCallsParallel(context.Background(), calls, 4, func(_ context.Context, call provider.ToolCall) (ExecResult, error) {
		n := step.Add(1)
		time.Sleep(time.Millisecond)
		return ExecResult{Output: fmt.Sprint(n)}, nil
	}, ParallelHooks{})
	for i, result := range out {
		if result.ExecResult.Output != fmt.Sprint(i+1) {
			t.Fatalf("conflict order: %+v", out)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out = ExecuteToolCallsParallel(ctx, calls, 2, func(context.Context, provider.ToolCall) (ExecResult, error) {
		t.Error("executed canceled call")
		return ExecResult{}, nil
	}, ParallelHooks{})
	for _, result := range out {
		if !result.ExecResult.IsError {
			t.Fatal("cancellation not reported")
		}
	}
}
