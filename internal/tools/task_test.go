package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/apollo-cli/apollo/internal/provider"
)

type scriptedSubagentRunner struct {
	mu      sync.Mutex
	models  []string
	stepFn  func(ctx context.Context, callIndex int, req SubagentTurnRequest) (SubagentTurnResponse, error)
	counter int
}

func (r *scriptedSubagentRunner) RunTurn(ctx context.Context, req SubagentTurnRequest) (SubagentTurnResponse, error) {
	r.mu.Lock()
	r.counter++
	idx := r.counter
	r.models = append(r.models, req.Model)
	r.mu.Unlock()

	if r.stepFn == nil {
		return SubagentTurnResponse{Text: "done"}, nil
	}
	return r.stepFn(ctx, idx, req)
}

func TestSubagentExploreVsWorkerAndSharedLocksSnapshots(t *testing.T) {
	root, boundary, locks, store, sess := setupWorkspace(t)
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("initial line\n"), 0644); err != nil {
		t.Fatal(err)
	}

	runner := &scriptedSubagentRunner{
		stepFn: func(_ context.Context, idx int, req SubagentTurnRequest) (SubagentTurnResponse, error) {
			if idx == 1 {
				// Explore mode attempts a write_file call which must be filtered/blocked.
				return SubagentTurnResponse{
					ToolCalls: []provider.ToolCall{
						{
							ID:        "tc_1",
							Name:      "read_file",
							Arguments: json.RawMessage(`{"path":"note.txt"}`),
						},
						{
							ID:        "tc_2",
							Name:      "write_file",
							Arguments: json.RawMessage(`{"path":"blocked.txt","content":"nope"}`),
						},
					},
				}, nil
			}
			for _, m := range req.Messages {
				if m.Role == provider.RoleTool {
					for _, tr := range m.ToolResults {
						if tr.ToolCallID == "tc_2" && !tr.IsError {
							t.Errorf("expected write_file to be blocked in explore mode, got %+v", tr)
						}
					}
				}
			}
			return SubagentTurnResponse{Text: "explored note.txt read-only"}, nil
		},
	}

	reg, err := NewDefaultPhase5Registry(boundary, locks, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	taskTool := NewTaskTool(TaskToolConfig{
		Registry:      reg,
		Runner:        runner,
		DefaultModel:  "main-model",
		SubagentModel: "fast-subagent-model",
	})

	res, err := taskTool.Execute(context.Background(), sess, json.RawMessage(`{"prompt":"Inspect note.txt","mode":"explore"}`))
	if err != nil || res.IsError || !strings.Contains(res.Output, "explored note.txt read-only") {
		t.Fatalf("explore sub-agent failed: err=%v res=%+v", err, res)
	}
	if res.Mutated {
		t.Fatalf("explore sub-agent must not be marked mutated: %+v", res)
	}
	if _, statErr := os.Stat(filepath.Join(root, "blocked.txt")); !os.IsNotExist(statErr) {
		t.Fatal("explore mode created blocked.txt on disk")
	}
	if len(runner.models) == 0 || runner.models[0] != "fast-subagent-model" {
		t.Fatalf("expected subagent_model used by default, got models=%v", runner.models)
	}

	// Worker mode edits note.txt and records a pre-edit snapshot in SQLite.
	workerRunner := &scriptedSubagentRunner{
		stepFn: func(_ context.Context, idx int, _ SubagentTurnRequest) (SubagentTurnResponse, error) {
			if idx == 1 {
				return SubagentTurnResponse{
					ToolCalls: []provider.ToolCall{
						{
							ID:        "w_1",
							Name:      "edit_file",
							Arguments: json.RawMessage(`{"path":"note.txt","old_string":"initial line","new_string":"updated by worker"}`),
						},
					},
				}, nil
			}
			return SubagentTurnResponse{Text: "worker updated note.txt"}, nil
		},
	}
	taskTool.runner = workerRunner

	wRes, err := taskTool.Execute(context.Background(), sess, json.RawMessage(`{"prompt":"Update note.txt","mode":"worker","model":"explicit-worker-model"}`))
	if err != nil || wRes.IsError {
		t.Fatalf("worker sub-agent failed: err=%v res=%+v", err, wRes)
	}
	updated, err := os.ReadFile(filepath.Join(root, "note.txt"))
	if err != nil || string(updated) != "updated by worker\n" {
		t.Fatalf("unexpected note.txt content: %q err=%v", string(updated), err)
	}
	snaps, err := store.Snapshots("s1", 1)
	if err != nil || len(snaps) != 1 || string(snaps[0].Content) != "initial line\n" {
		t.Fatalf("expected pre-edit snapshot saved for turn 1, got snaps=%+v err=%v", snaps, err)
	}
	if workerRunner.models[0] != "explicit-worker-model" {
		t.Fatalf("expected explicit model override in worker call, got %v", workerRunner.models)
	}
}

func TestSubagentAntiRecursionMaxIterationsAndParallelTasks(t *testing.T) {
	_, boundary, locks, _, sess := setupWorkspace(t)
	reg, err := NewDefaultPhase5Registry(boundary, locks, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// 1. Anti-recursion: session at MaxSubagentDepth must reject nested task call.
	deepSess := NewSessionContext("s1", 1, ModeYOLO, nil, nil)
	deepSess.Depth = MaxSubagentDepth
	runner := &scriptedSubagentRunner{}
	taskTool := NewTaskTool(TaskToolConfig{Registry: reg, Runner: runner, DefaultModel: "m1"})
	if err := reg.Register(taskTool); err != nil {
		t.Fatal(err)
	}

	recRes, err := taskTool.Execute(context.Background(), deepSess, json.RawMessage(`{"prompt":"nested"}`))
	if err != nil || !recRes.IsError || !strings.Contains(recRes.Output, "recursion blocked") {
		t.Fatalf("expected recursion blocked, got err=%v res=%+v", err, recRes)
	}

	// 2. Max iterations cap (10): runner always requests a read_file call.
	var iterCalls atomic.Int32
	loopRunner := &scriptedSubagentRunner{
		stepFn: func(_ context.Context, _ int, _ SubagentTurnRequest) (SubagentTurnResponse, error) {
			iterCalls.Add(1)
			return SubagentTurnResponse{
				ToolCalls: []provider.ToolCall{
					{ID: "c1", Name: "glob", Arguments: json.RawMessage(`{"pattern":"*.go"}`)},
				},
			}, nil
		},
	}
	taskTool.runner = loopRunner
	maxRes, err := taskTool.Execute(context.Background(), sess, json.RawMessage(`{"prompt":"loop forever"}`))
	if err != nil || !maxRes.IsError || !strings.Contains(maxRes.Output, "maximum iteration limit (10)") {
		t.Fatalf("expected max 10 iteration failure, got err=%v res=%+v", err, maxRes)
	}
	if iterCalls.Load() != MaxSubagentIterations {
		t.Fatalf("expected exactly %d runner calls, got %d", MaxSubagentIterations, iterCalls.Load())
	}

	// 3. Parallel invocation of multiple sub-agents concurrently.
	parallelRunner := &scriptedSubagentRunner{
		stepFn: func(_ context.Context, _ int, req SubagentTurnRequest) (SubagentTurnResponse, error) {
			return SubagentTurnResponse{Text: "echo:" + req.Messages[0].Content}, nil
		},
	}
	taskTool.runner = parallelRunner

	var wg sync.WaitGroup
	outCh := make(chan ExecResult, 4)
	for i := 1; i <= 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res, _ := taskTool.Execute(context.Background(), sess, json.RawMessage(`{"prompt":"job"}`))
			outCh <- res
		}(i)
	}
	wg.Wait()
	close(outCh)

	for r := range outCh {
		if r.IsError || r.Output != "echo:job" {
			t.Fatalf("parallel sub-agent failed: %+v", r)
		}
	}
}
