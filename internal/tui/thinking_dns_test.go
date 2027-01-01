package tui

import (
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/provider"
	tea "github.com/charmbracelet/bubbletea"
)

func TestThinkingShortcutAfterTool(t *testing.T) {
	m := NewModel(Options{})
	m.blocks = []ChatBlock{{Kind: BlockThinking, Content: "provider summary"}, {Kind: BlockTool}}
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}, Alt: true})
	if !m.blocks[0].Expanded || m.blocks[1].Expanded {
		t.Fatal("Alt+O should expand thinking, not the later tool")
	}
	sendKey(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}, Alt: true})
	if m.blocks[0].Expanded {
		t.Fatal("Alt+O should collapse thinking")
	}
}

func TestDNSRetryNotice(t *testing.T) {
	m := NewModel(Options{})
	err := fmt.Errorf("request failed: %w", &net.DNSError{Name: "example.test", IsTimeout: true})
	m.handleAgentEvent(agent.Event{Type: agent.EventDiagnostic, Kind: "stream_retry", Summary: "retrying stream start (1/3)", Err: err})
	b := m.blocks[len(m.blocks)-1]
	if b.IsError || !strings.Contains(b.Content, "1/3") || !strings.Contains(b.Content, "DNS lookup failed for example.test") {
		t.Fatalf("unexpected retry notice: %+v", b)
	}
}

func TestMissingThinkingNotice(t *testing.T) {
	for _, received := range []bool{false, true} {
		m := NewModel(Options{})
		m.runThinkingRequested = true
		m.runThinkingReceived = received
		m.handleAgentEvent(agent.Event{Type: agent.EventTextDelta, Delta: "Hello"})
		sendMsg(m, AgentRunDoneMsg{})
		found := false
		for _, b := range m.blocks {
			found = found || strings.Contains(b.Content, "Thinking text was not provided")
		}
		if found == received {
			t.Fatalf("received thinking=%v, missing notice=%v", received, found)
		}
	}
}

func TestThinkingDoneWithoutDelta(t *testing.T) {
	m := NewModel(Options{})
	m.handleAgentEvent(agent.Event{Type: agent.EventThinkingDone, Thinking: &provider.ThinkingBlock{Text: "provider summary"}})
	if len(m.blocks) != 1 || m.blocks[0].Content != "provider summary" || m.blocks[0].Running {
		t.Fatalf("thinking block missing: %+v", m.blocks)
	}
}
