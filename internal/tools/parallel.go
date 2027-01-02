package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/apollo-cli/apollo/internal/provider"
)

const (
	// DefaultMaxParallelToolCalls bounds concurrent tool execution when the
	// caller does not configure a limit. It keeps bursts of model tool calls
	// efficient without spawning an unbounded number of goroutines/processes.
	DefaultMaxParallelToolCalls = 8
	// MaxParallelToolCallsLimit prevents pathological configuration values.
	MaxParallelToolCallsLimit = 32
)

// NormalizeMaxParallelToolCalls clamps a configured limit into a safe range.
func NormalizeMaxParallelToolCalls(limit int) int {
	if limit <= 0 {
		return DefaultMaxParallelToolCalls
	}
	if limit > MaxParallelToolCallsLimit {
		return MaxParallelToolCallsLimit
	}
	return limit
}

// ToolCallExecutor performs one tool call for the parallel scheduler. Errors
// are converted into tool error results by the scheduler so every caller gets
// a complete, ordered result slice.
type ToolCallExecutor func(ctx context.Context, call provider.ToolCall) (ExecResult, error)

// ParallelHooks observes execution start/end for UI and diagnostics. Hook
// invocations are serialized by the scheduler.
type ParallelHooks struct {
	OnStart func(index int, call provider.ToolCall)
	OnEnd   func(index int, call provider.ToolCall, result ExecResult)
}

// ParallelCallOutcome pairs a tool call with its normalized result.
type ParallelCallOutcome struct {
	Index      int
	Call       provider.ToolCall
	ExecResult ExecResult
}

// ToolCallConflictKeys returns resource keys that must not overlap with other
// calls in the same batch using raw path cleanup. Callers with a Boundary
// should use ToolCallConflictKeysWithBoundary so relative, absolute, and symlink
// aliases resolve to the same canonical key.
func ToolCallConflictKeys(call provider.ToolCall) []string {
	return ToolCallConflictKeysWithBoundary(nil, call)
}

// ToolCallConflictKeysWithBoundary returns canonical resource keys for a tool
// call. File tool paths are resolved through Boundary (when available) so
// aliases sort into a single serialized resource; shell calls use the shared
// shell execution policy.
func ToolCallConflictKeysWithBoundary(boundary *Boundary, call provider.ToolCall) []string {
	name := strings.ToLower(strings.TrimSpace(call.Name))
	switch name {
	case "read_file", "write_file", "edit_file":
		var args struct {
			Path string `json:"path"`
		}
		if len(call.Arguments) > 0 && json.Unmarshal(call.Arguments, &args) == nil {
			if p := strings.TrimSpace(args.Path); p != "" {
				canonical := filepath.Clean(p)
				if boundary != nil {
					if resolved, _, _, err := boundary.Resolve(p); err == nil {
						canonical = resolved
					}
				}
				return []string{"file:" + canonical}
			}
		}
	case "bash":
		var args struct {
			Command string `json:"command"`
		}
		command := ""
		if len(call.Arguments) > 0 && json.Unmarshal(call.Arguments, &args) == nil {
			command = strings.TrimSpace(args.Command)
		}
		return append([]string(nil), EvaluateShellExecutionPolicy(command).ConflictKeys...)
	}
	return nil
}

func conflictKeysOverlap(a, b []string) bool {
	for _, x := range append(append([]string(nil), a...), b...) {
		if x == "*" {
			return true
		}
	}
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	for _, x := range a {
		if x == "*" {
			return true
		}
		for _, y := range b {
			if y == "*" || x == y {
				return true
			}
		}
	}
	return false
}

// ExecuteToolCallsParallel runs a batch of tool calls with bounded concurrency,
// deterministic result ordering, panic isolation, and resource-conflict
// ordering. Independent calls overlap; calls touching the same file (or a
// mutating shell command) wait for earlier conflicting calls to finish.
func ExecuteToolCallsParallel(
	ctx context.Context,
	calls []provider.ToolCall,
	maxParallel int,
	execute ToolCallExecutor,
	hooks ParallelHooks,
) []ParallelCallOutcome {
	return ExecuteToolCallsParallelWithBoundary(ctx, nil, calls, maxParallel, execute, hooks)
}

// ExecuteToolCallsParallelWithBoundary resolves file tool paths through
// boundary into canonical conflict keys before scheduling. Calls touching the
// same canonical resource (relative/absolute/symlink aliases) execute in
// submission order; independent resources remain concurrent.
func ExecuteToolCallsParallelWithBoundary(
	ctx context.Context,
	boundary *Boundary,
	calls []provider.ToolCall,
	maxParallel int,
	execute ToolCallExecutor,
	hooks ParallelHooks,
) []ParallelCallOutcome {
	if ctx == nil {
		ctx = context.Background()
	}
	n := len(calls)
	outcomes := make([]ParallelCallOutcome, n)
	if n == 0 {
		return outcomes
	}
	if execute == nil {
		for i, call := range calls {
			outcomes[i] = ParallelCallOutcome{
				Index: i,
				Call:  call,
				ExecResult: ExecResult{
					IsError: true,
					Output:  "tool executor is not configured",
				},
			}
		}
		return outcomes
	}
	maxParallel = NormalizeMaxParallelToolCalls(maxParallel)

	keys := make([][]string, n)
	for i, call := range calls {
		keys[i] = ToolCallConflictKeysWithBoundary(boundary, call)
		outcomes[i] = ParallelCallOutcome{Index: i, Call: call}
	}
	return executeToolCallsParallelWithKeys(ctx, calls, keys, outcomes, maxParallel, execute, hooks)
}

func executeToolCallsParallelWithKeys(
	ctx context.Context,
	calls []provider.ToolCall,
	keys [][]string,
	outcomes []ParallelCallOutcome,
	maxParallel int,
	execute ToolCallExecutor,
	hooks ParallelHooks,
) []ParallelCallOutcome {
	n := len(calls)
	deps := make([][]int, n)
	for i := 0; i < n; i++ {
		for j := 0; j < i; j++ {
			if conflictKeysOverlap(keys[i], keys[j]) {
				deps[i] = append(deps[i], j)
			}
		}
	}

	done := make([]chan struct{}, n)
	for i := range done {
		done[i] = make(chan struct{})
	}
	sem := make(chan struct{}, maxParallel)
	var hooksMu sync.Mutex
	var wg sync.WaitGroup

	callStart := func(index int, call provider.ToolCall) {
		if hooks.OnStart == nil {
			return
		}
		hooksMu.Lock()
		hooks.OnStart(index, call)
		hooksMu.Unlock()
	}
	callEnd := func(index int, call provider.ToolCall, res ExecResult) {
		if hooks.OnEnd == nil {
			return
		}
		hooksMu.Lock()
		hooks.OnEnd(index, call, res)
		hooksMu.Unlock()
	}

	for i, call := range calls {
		wg.Add(1)
		go func(idx int, tc provider.ToolCall) {
			defer wg.Done()
			defer close(done[idx])

			waitErr := waitForParallelDeps(ctx, done, deps[idx])
			if waitErr == nil {
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					waitErr = ctx.Err()
				}
			}
			if waitErr == nil {
				waitErr = ctx.Err()
			}
			if waitErr != nil {
				res := ExecResult{
					IsError: true,
					Output:  waitErr.Error(),
					Summary: "Canceled " + tc.Name,
				}
				callStart(idx, tc)
				outcomes[idx].ExecResult = res
				callEnd(idx, tc, res)
				return
			}

			callStart(idx, tc)
			res := runParallelToolCall(ctx, tc, execute)
			outcomes[idx].ExecResult = res
			callEnd(idx, tc, res)
		}(i, call)
	}

	wg.Wait()
	return outcomes
}

func waitForParallelDeps(ctx context.Context, done []chan struct{}, deps []int) error {
	for _, dep := range deps {
		select {
		case <-done[dep]:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func runParallelToolCall(ctx context.Context, call provider.ToolCall, execute ToolCallExecutor) (res ExecResult) {
	defer func() {
		if r := recover(); r != nil {
			res = ExecResult{
				IsError: true,
				Output:  fmt.Sprintf("tool %q panicked: %v", call.Name, r),
				Summary: fmt.Sprintf("Panic in %s", call.Name),
			}
		}
	}()
	out, err := execute(ctx, call)
	if err != nil {
		return ExecResult{
			IsError:     true,
			Output:      err.Error(),
			Summary:     fmt.Sprintf("Error in %s", call.Name),
			Mutated:     out.Mutated,
			MutatedPath: out.MutatedPath,
		}
	}
	return out
}
