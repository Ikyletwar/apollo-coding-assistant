package tools

import (
	"context"
	"encoding/json"
	"fmt"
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
