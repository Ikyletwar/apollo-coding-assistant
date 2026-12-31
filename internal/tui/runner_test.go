package tui

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	tea "github.com/charmbracelet/bubbletea"
)

// captureProvider is a scripted one-shot streaming provider used to verify the
// full TUI -> agent -> event bridge loop without network access.
type captureProvider struct {
	mu   sync.Mutex
	reqs []provider.ChatRequest
}

func (p *captureProvider) Name() string            { return "capture" }
func (p *captureProvider) Vendor() provider.Vendor { return provider.VendorOpenAI }
func (p *captureProvider) streamText() string      { return "Hello from fake provider." }
func (p *captureProvider) requestCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.reqs)
}

func (p *captureProvider) lastRequest() provider.ChatRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.reqs) == 0 {
		return provider.ChatRequest{}
	}
	return p.reqs[len(p.reqs)-1]
}

func (p *captureProvider) ChatStream(_ context.Context, req provider.ChatRequest) (<-chan provider.StreamEvent, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.mu.Unlock()

	ch := make(chan provider.StreamEvent, 4)
	ch <- provider.StreamEvent{Type: provider.EventTextDelta, Delta: "Hello from "}
	ch <- provider.StreamEvent{Type: provider.EventTextDelta, Delta: "fake provider."}
	ch <- provider.StreamEvent{Type: provider.EventUsage, Usage: &provider.Usage{InputTokens: 12, OutputTokens: 6}}
	close(ch)
	return ch, nil
}

func newTestAgent(fp provider.Provider) *agent.Agent {
	return agent.New(agent.Config{
		Provider:         fp,
		Queue:            agent.NewPromptQueue(),
		ActiveModel:      "fake-1",
		MaxContextTokens: 8000,
		AppConfig:        config.Default(),
	})
}

// waitForRunDone pumps emitted Bubble Tea messages into the model until the
// asynchronous agent run reports completion.
func waitForRunDone(t *testing.T, m *Model, msgs <-chan tea.Msg) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case msg := <-msgs:
			sendMsg(m, msg)
			if _, ok := msg.(AgentRunDoneMsg); ok {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for AgentRunDoneMsg")
		}
	}
}

func TestSubmitLaunchesAgentRunWithSenderAndThinkingPropagation(t *testing.T) {
	fp := &captureProvider{}
	cfg := config.Default()
	cfg.Models["fake-1"] = config.ThinkingProfile{ThinkingLevels: []string{"none", "low", "high"}}
	m := NewModel(Options{
		Agent:            newTestAgent(fp),
		Queue:            agent.NewPromptQueue(),
		Config:           cfg,
		ActiveModel:      "fake-1",
		ActiveProvider:   "capture",
		PermissionMode:   tools.ModeNormal,
		ThinkingLevel:    provider.ThinkingNone,
		MaxContextTokens: 8000,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	msgs := make(chan tea.Msg, 64)
	m.SetEventSender(func(msg tea.Msg) { msgs <- msg })
	m.SetRunContext(context.Background())

	// Alt+T cycles none -> low and must reach the agent's next request.
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}, Alt: true})
	if m.ActiveThinkingLevel() != provider.ThinkingLow {
		t.Fatalf("expected ThinkingLow after Alt+T, got %s", m.ActiveThinkingLevel())
	}

	typeText(m, "hello agent")
	if _, cmd := m.submitInput(); cmd == nil {
		t.Fatal("expected a spinner tick command while the agent run is active")
	}
	if !m.IsRunning() {
		t.Fatal("expected agent run to be active after submit")
	}

	waitForRunDone(t, m, msgs)
	if m.IsRunning() {
		t.Fatal("expected agent run to finish")
	}

	if fp.requestCount() != 1 {
		t.Fatalf("expected exactly one provider request, got %d", fp.requestCount())
	}
	req := fp.lastRequest()
	if req.ThinkingLevel != provider.ThinkingLow {
		t.Fatalf("expected ThinkingLevel low in request, got %q", req.ThinkingLevel)
	}
	if req.Model != "fake-1" {
		t.Fatalf("expected model fake-1, got %q", req.Model)
	}

	var userCount int
	var assistantText string
	for _, b := range m.Blocks() {
		if b.Kind == BlockUser && b.Content == "hello agent" {
			userCount++
		}
		if b.Kind == BlockAssistant {
			assistantText += b.Content
		}
	}
	if userCount != 1 {
		t.Fatalf("expected exactly one user block for the submitted prompt, got %d", userCount)
	}
	if !strings.Contains(assistantText, "Hello from fake provider.") {
		t.Fatalf("expected streamed assistant text in blocks, got %q", assistantText)
	}
}

func TestQueuedSteeringIsPromotedAfterAgentDrain(t *testing.T) {
	q := agent.NewPromptQueue()
	m := NewModel(Options{
		Queue:          q,
		ActiveModel:    "m",
		PermissionMode: tools.ModeNormal,
		ThinkingLevel:  provider.ThinkingNone,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	m.agentRunning = true
	typeText(m, "steer now")
	m.submitInput()
	if q.Len() != 1 {
		t.Fatalf("expected one queued prompt, got %d", q.Len())
	}
	if !strings.Contains(m.View(), "[Queued]") {
		t.Fatalf("expected [Queued] badge before drain:\n%s", m.View())
	}

	// The agent loop drains the queue between turns.
	if items := q.DequeueAll(); len(items) != 1 || items[0].Content != "steer now" {
		t.Fatalf("unexpected DequeueAll result: %+v", items)
	}
	// The next agent event reconciles the visual state.
	sendMsg(m, AgentEventMsg{Event: agent.Event{Type: agent.EventTextDelta, Delta: "continuing"}})

	var found bool
	for _, b := range m.Blocks() {
		if b.Content == "steer now" {
			found = true
			if b.Kind != BlockUser {
				t.Fatalf("expected drained prompt to render as user block, got kind %q", b.Kind)
			}
		}
	}
	if !found {
		t.Fatal("expected drained steering prompt to remain visible as a user block")
	}
	if strings.Contains(m.View(), "[Queued]") {
		t.Fatalf("expected no [Queued] badge after drain:\n%s", m.View())
	}
}

func TestLeftoverQueuedPromptStartsFollowUpRun(t *testing.T) {
	fp := &captureProvider{}
	m := NewModel(Options{
		Agent:          newTestAgent(fp),
		Queue:          agent.NewPromptQueue(),
		ActiveModel:    "fake-1",
		ActiveProvider: "capture",
		ThinkingLevel:  provider.ThinkingNone,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	msgs := make(chan tea.Msg, 64)
	m.SetEventSender(func(msg tea.Msg) { msgs <- msg })
	m.SetRunContext(context.Background())

	// Simulate a prompt that arrived while a previous run was finishing.
	m.agentRunning = true
	typeText(m, "leftover steer")
	m.submitInput()
	if m.opts.Queue.Len() != 1 {
		t.Fatalf("expected one queued prompt, got %d", m.opts.Queue.Len())
	}

	sendMsg(m, AgentRunDoneMsg{FinalText: "", Err: nil})
	if !m.IsRunning() {
		t.Fatal("expected leftover queued prompt to start a follow-up run")
	}
	if m.opts.Queue.Len() != 0 {
		t.Fatalf("expected queue to be drained by the follow-up run, got %d", m.opts.Queue.Len())
	}

	waitForRunDone(t, m, msgs)

	var sawUser, sawAssistant bool
	for _, b := range m.Blocks() {
		if b.Kind == BlockUser && b.Content == "leftover steer" {
			sawUser = true
		}
		if b.Kind == BlockAssistant && strings.Contains(b.Content, "Hello from fake provider.") {
			sawAssistant = true
		}
	}
	if !sawUser || !sawAssistant {
		t.Fatalf("expected user and assistant blocks after follow-up run, sawUser=%v sawAssistant=%v", sawUser, sawAssistant)
	}
}

func TestModePickerAdminConfirmationFlow(t *testing.T) {
	m := NewModel(Options{
		ActiveModel:    "m",
		PermissionMode: tools.ModeNormal,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	typeText(m, "/mode")
	m.submitInput()
	if m.ActivePicker() != PickerMode {
		t.Fatalf("expected PickerMode, got %s", m.ActivePicker())
	}

	// Move from Plan (index 0) to Admin (index 3) and select it.
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActivePicker() != PickerApproval {
		t.Fatalf("expected Admin confirmation picker, got %s", m.ActivePicker())
	}
	if m.Mode() != tools.ModeNormal {
		t.Fatalf("Admin must not activate before confirmation, got %s", m.Mode())
	}

	// Deny keeps the current mode.
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if m.Mode() != tools.ModeNormal || m.ActivePicker() != PickerNone {
		t.Fatalf("expected denial to keep Normal mode, mode=%s picker=%s", m.Mode(), m.ActivePicker())
	}

	// Direct command also requires confirmation; approve with y.
	typeText(m, "/mode admin")
	m.submitInput()
	if m.ActivePicker() != PickerApproval || m.Mode() == tools.ModeAdmin {
		t.Fatalf("expected Admin confirmation before activation, picker=%s mode=%s", m.ActivePicker(), m.Mode())
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if m.Mode() != tools.ModeAdmin {
		t.Fatalf("expected Admin after confirmation, got %s", m.Mode())
	}
	if !strings.Contains(m.View(), "Mode: Admin") {
		t.Fatalf("expected Admin badge in status bar:\n%s", m.View())
	}

	// Non-admin modes apply immediately without a confirmation picker.
	typeText(m, "/mode plan")
	m.submitInput()
	if m.Mode() != tools.ModePlan || m.ActivePicker() != PickerNone {
		t.Fatalf("expected immediate Plan switch, mode=%s picker=%s", m.Mode(), m.ActivePicker())
	}
}

func TestModelPickerProviderSwitchIsAtomic(t *testing.T) {
	cfg := config.Default()
	cfg.Provider = "custom"
	cfg.Providers["custom"] = config.Provider{Type: "openai", BaseURL: "http://127.0.0.1:1/v1", APIKey: "test"}

	m := NewModel(Options{
		Config:         cfg,
		ActiveProvider: "custom",
		ActiveModel:    "model-a",
		PermissionMode: tools.ModeNormal,
		Models: []ModelOption{
			{Provider: "custom", Model: "model-a", Label: "Model A"},
			{Provider: "ghost", Model: "model-b", Label: "Model B"},
			{Provider: "custom", Model: "model-c", Label: "Model C"},
		},
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	// Selecting a model from an unknown provider fails atomically.
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActiveModelName() != "model-a" {
		t.Fatalf("expected failed switch to keep model-a, got %s", m.ActiveModelName())
	}
	if !strings.Contains(m.View(), "Model switch failed") {
		t.Fatalf("expected visible switch failure notice:\n%s", m.View())
	}

	// Selecting another model from the configured provider succeeds.
	sendKey(m, tea.KeyMsg{Type: tea.KeyCtrlP})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyDown})
	sendKey(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ActiveModelName() != "model-c" {
		t.Fatalf("expected model-c after switch, got %s", m.ActiveModelName())
	}
	if m.ActivePicker() != PickerNone {
		t.Fatalf("expected picker closed after selection, got %s", m.ActivePicker())
	}
}

// scriptedToolProvider emits one tool call on the first request and a final
// text answer once the tool result has been fed back.
type scriptedToolProvider struct {
	mu    sync.Mutex
	reqs  []provider.ChatRequest
	calls int
}

func (p *scriptedToolProvider) Name() string            { return "scripted" }
func (p *scriptedToolProvider) Vendor() provider.Vendor { return provider.VendorOpenAI }

func (p *scriptedToolProvider) lastRequest() provider.ChatRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.reqs) == 0 {
		return provider.ChatRequest{}
	}
	return p.reqs[len(p.reqs)-1]
}

func (p *scriptedToolProvider) ChatStream(_ context.Context, req provider.ChatRequest) (<-chan provider.StreamEvent, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	p.calls++
	call := p.calls
	p.mu.Unlock()

	ch := make(chan provider.StreamEvent, 2)
	if call == 1 {
		ch <- provider.StreamEvent{
			Type:     provider.EventToolCall,
			ToolCall: &provider.ToolCall{ID: "call-1", Name: "needs_approval", Arguments: json.RawMessage(`{}`)},
		}
	} else {
		ch <- provider.StreamEvent{Type: provider.EventTextDelta, Delta: "Tool result accepted."}
	}
	close(ch)
	return ch, nil
}

type approvalProbeTool struct{}

func (approvalProbeTool) Spec() provider.ToolSpec {
	return provider.ToolSpec{
		Name:        "needs_approval",
		Description: "approval probe tool",
		Parameters:  json.RawMessage(`{"type":"object"}`),
	}
}

func (approvalProbeTool) Execute(ctx context.Context, sess *tools.SessionContext, _ json.RawMessage) (tools.ExecResult, error) {
	ok, err := sess.Approve(ctx, tools.ApprovalRequest{
		Mode:     sess.Mode,
		ToolName: "needs_approval",
		Summary:  "Approve approval probe?",
		Preview:  "Approval probe preview line",
		Diff:     "--- a/probe.txt\n+++ b/probe.txt\n-old\n+new\n",
	})
	if err != nil {
		return tools.ExecResult{IsError: true, Output: err.Error()}, nil
	}
	if !ok {
		return tools.ExecResult{IsError: true, Output: "denied by user"}, nil
	}
	return tools.ExecResult{Output: "approved ok"}, nil
}

func TestApprovalRequestsRouteThroughTUIPicker(t *testing.T) {
	reg := tools.NewRegistry()
	if err := reg.Register(approvalProbeTool{}); err != nil {
		t.Fatal(err)
	}
	fp := &scriptedToolProvider{}
	a := agent.New(agent.Config{
		Provider:         fp,
		Registry:         reg,
		Queue:            agent.NewPromptQueue(),
		ActiveModel:      "fake-1",
		MaxContextTokens: 8000,
		AppConfig:        config.Default(),
	})
	m := NewModel(Options{
		Agent:            a,
		Queue:            agent.NewPromptQueue(),
		ActiveModel:      "fake-1",
		ActiveProvider:   "scripted",
		PermissionMode:   tools.ModeNormal,
		ThinkingLevel:    provider.ThinkingNone,
		MaxContextTokens: 8000,
	})
	sendMsg(m, tea.WindowSizeMsg{Width: 100, Height: 30})

	msgs := make(chan tea.Msg, 64)
	m.SetEventSender(func(msg tea.Msg) { msgs <- msg })
	m.SetRunContext(context.Background())

	typeText(m, "run tool")
	m.submitInput()
	if !m.IsRunning() {
		t.Fatal("expected agent run to be active after submit")
	}

	deadline := time.After(3 * time.Second)
	approved := false
	for done := false; !done; {
		select {
		case msg := <-msgs:
			sendMsg(m, msg)
			if _, ok := msg.(ApprovalRequestMsg); ok {
				if m.ActivePicker() != PickerApproval {
					t.Fatalf("expected PickerApproval for tool request, got %s", m.ActivePicker())
				}
				view := m.View()
				if !strings.Contains(view, "Approval probe preview line") || !strings.Contains(view, "+new") {
					t.Fatalf("approval modal did not render preview/diff:\n%s", view)
				}
				sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
				approved = true
			}
			if _, ok := msg.(AgentRunDoneMsg); ok {
				done = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for approval-driven run")
		}
	}
	if !approved {
		t.Fatal("expected an approval prompt during the run")
	}
	if m.ActivePicker() != PickerNone {
		t.Fatalf("expected approval picker closed after decision, got %s", m.ActivePicker())
	}

	var assistantText string
	for _, b := range m.Blocks() {
		if b.Kind == BlockAssistant {
			assistantText += b.Content
		}
	}
	if !strings.Contains(assistantText, "Tool result accepted.") {
		t.Fatalf("expected final assistant text after approval, got %q", assistantText)
	}

	req := fp.lastRequest()
	foundApproved := false
	for _, msg := range req.Messages {
		for _, tr := range msg.ToolResults {
			if tr.ToolCallID == "call-1" && strings.Contains(tr.Content, "approved ok") {
				foundApproved = true
			}
		}
	}
	if !foundApproved {
		t.Fatalf("expected approved tool output in follow-up request, got %+v", req.Messages)
	}
}

func TestRunValidatesModelAndHonorsCanceledContext(t *testing.T) {
	if err := Run(context.Background(), nil); err == nil {
		t.Fatal("expected error for nil model")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := NewModel(Options{ActiveModel: "m"})
	err := Run(ctx, m,
		tea.WithInput(strings.NewReader("")),
		tea.WithOutput(io.Discard),
		tea.WithoutRenderer(),
		tea.WithoutSignalHandler(),
	)
	if err == nil {
		t.Fatal("expected canceled context error from Run")
	}
}
