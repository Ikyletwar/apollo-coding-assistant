package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/apollo-cli/apollo/internal/provider"
)

const defaultCompactPrompt = `Summarize the conversation history below into these exact 5 sections:
1. Tujuan & Scope User
2. Arsitektur & Keputusan Teknis
3. Daftar File & Perubahan Spesifik
4. Error/Kendala Terakhir
5. Langkah Selanjutnya

Be concise, factual, and preserve all file paths, symbols, commands, and constraints.`

type CompactionCompleter interface {
	CompleteCompaction(ctx context.Context, model, systemPrompt, transcript string) (string, error)
}

type ContextConfig struct {
	PruneTurnAge     int
	KeepRecentTurns  int
	CompactThreshold float64
	MaxContextTokens int
	CompactModel     string
	DefaultModel     string
	Completer        CompactionCompleter
}

type ContextManager struct {
	cfg ContextConfig
}

func NewContextManager(cfg ContextConfig) *ContextManager {
	if cfg.PruneTurnAge <= 0 {
		cfg.PruneTurnAge = 6
	}
	if cfg.KeepRecentTurns <= 0 {
		cfg.KeepRecentTurns = 2
	}
	if cfg.CompactThreshold <= 0 {
		cfg.CompactThreshold = 0.80
	}
	return &ContextManager{cfg: cfg}
}

func (cm *ContextManager) ShouldAutoCompact(usedTokens, maxTokens int) bool {
	limit := maxTokens
	if limit <= 0 {
		limit = cm.cfg.MaxContextTokens
	}
	if limit <= 0 {
		return false
	}
	return float64(usedTokens)/float64(limit) >= cm.cfg.CompactThreshold
}

func inferMessageTurn(msgs []provider.Message) []int {
	turns := make([]int, len(msgs))
	turn := 0
	inUserTurn := false

	for i, m := range msgs {
		switch m.Role {
		case provider.RoleUser:
			if inUserTurn {
				turn++
			}
			turns[i] = turn
			inUserTurn = true
		case provider.RoleAssistant, provider.RoleTool:
			turns[i] = turn
		default:
			turns[i] = turn
		}
	}

	return turns
}

func (cm *ContextManager) PruneOldToolOutputs(msgs []provider.Message, currentTurn int) []provider.Message {
	if len(msgs) == 0 {
		return nil
	}
	turns := inferMessageTurn(msgs)
	maxTurn := currentTurn
	if len(turns) > 0 && turns[len(turns)-1] > maxTurn {
		maxTurn = turns[len(turns)-1]
	}

	out := make([]provider.Message, len(msgs))
	for i, m := range msgs {
		cp := m
		if len(m.Thinking) > 0 {
			cp.Thinking = append([]provider.ThinkingBlock(nil), m.Thinking...)
		}
		if len(m.ToolCalls) > 0 {
			cp.ToolCalls = append([]provider.ToolCall(nil), m.ToolCalls...)
		}
		if m.Role == provider.RoleTool && len(m.ToolResults) > 0 {
			age := maxTurn - turns[i]
			prunedResults := make([]provider.ToolResult, len(m.ToolResults))
			for j, tr := range m.ToolResults {
				if age >= cm.cfg.PruneTurnAge {
					lineCount := countLines(tr.Content)
					name := tr.Name
					if name == "" {
						name = "tool"
					}
					prunedResults[j] = provider.ToolResult{
						ToolCallID: tr.ToolCallID,
						Name:       tr.Name,
						IsError:    tr.IsError,
						Content:    fmt.Sprintf("[Pruned output of %s (%d lines) to save context tokens]", name, lineCount),
					}
				} else {
					prunedResults[j] = tr
				}
			}
			cp.ToolResults = prunedResults
		}
		out[i] = cp
	}
	return out
}

func (cm *ContextManager) Compact(
	ctx context.Context,
	msgs []provider.Message,
	pins []string,
	activeModel string,
	systemPrefix string,
) ([]provider.Message, string, error) {
	model := strings.TrimSpace(cm.cfg.CompactModel)
	if model == "" {
		model = strings.TrimSpace(activeModel)
	}
	if model == "" {
		model = strings.TrimSpace(cm.cfg.DefaultModel)
	}

	turns := inferMessageTurn(msgs)
	totalTurns := 0
	if len(turns) > 0 {
		totalTurns = turns[len(turns)-1] + 1
	}

	keepFromIdx := len(msgs)
	if totalTurns > cm.cfg.KeepRecentTurns && len(msgs) > 0 {
		cutoffTurn := totalTurns - cm.cfg.KeepRecentTurns
		for i, t := range turns {
			if t >= cutoffTurn {
				keepFromIdx = i
				break
			}
		}
	}

	older := msgs[:keepFromIdx]
	recent := cloneMessageSlice(msgs[keepFromIdx:])

	transcript := formatTranscript(older)
	var summary string
	var err error
	if cm.cfg.Completer != nil && strings.TrimSpace(transcript) != "" {
		sys := defaultCompactPrompt
		if strings.TrimSpace(systemPrefix) != "" {
			sys = defaultCompactPrompt + "\n\nContext:\n" + strings.TrimSpace(systemPrefix)
		}
		summary, err = cm.cfg.Completer.CompleteCompaction(ctx, model, sys, transcript)
		if err != nil {
			return nil, "", err
		}
	}
	if strings.TrimSpace(summary) == "" {
		summary = fallbackFiveSectionSummary(older)
	}

	var cleanPins []string
	for _, p := range pins {
		if t := strings.TrimSpace(p); t != "" {
			cleanPins = append(cleanPins, t)
		}
	}

	var b strings.Builder
	if len(cleanPins) > 0 {
		b.WriteString("# Pinned Notes\n")
		for _, p := range cleanPins {
			fmt.Fprintf(&b, "- %s\n", p)
		}
		b.WriteString("\n")
	}
	b.WriteString("# Compacted History Summary\n")
	b.WriteString(strings.TrimSpace(summary))

	compacted := make([]provider.Message, 0, 2+len(recent))
	compacted = append(compacted,
		provider.Message{
			Role:    provider.RoleUser,
			Content: strings.TrimSpace(b.String()),
		},
		provider.Message{
			Role:    provider.RoleAssistant,
			Content: "Compacted history and pinned notes received.",
		},
	)
	compacted = append(compacted, recent...)

	return compacted, strings.TrimSpace(summary), nil
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	norm := strings.ReplaceAll(s, "\r\n", "\n")
	return len(strings.Split(norm, "\n"))
}

func formatTranscript(msgs []provider.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		switch m.Role {
		case provider.RoleUser:
			if strings.TrimSpace(m.Content) != "" {
				fmt.Fprintf(&b, "User: %s\n", strings.TrimSpace(m.Content))
			}
		case provider.RoleAssistant:
			if strings.TrimSpace(m.Content) != "" {
				fmt.Fprintf(&b, "Assistant: %s\n", strings.TrimSpace(m.Content))
			}
			for _, tc := range m.ToolCalls {
				fmt.Fprintf(&b, "ToolCall[%s]: %s\n", tc.Name, string(tc.Arguments))
			}
		case provider.RoleTool:
			for _, tr := range m.ToolResults {
				fmt.Fprintf(&b, "ToolResult[%s]: %s\n", tr.Name, strings.TrimSpace(tr.Content))
			}
		}
	}
	return b.String()
}

func fallbackFiveSectionSummary(older []provider.Message) string {
	var userHints []string
	for _, m := range older {
		if m.Role == provider.RoleUser && strings.TrimSpace(m.Content) != "" {
			userHints = append(userHints, strings.TrimSpace(m.Content))
		}
	}
	goal := "Melanjutkan pekerjaan sesi sebelumnya."
	if len(userHints) > 0 {
		goal = strings.Join(userHints, "; ")
	}
	return fmt.Sprintf(`1. Tujuan & Scope User
- %s

2. Arsitektur & Keputusan Teknis
- Riwayat lama diringkas agar konteks tetap hemat token.

3. Daftar File & Perubahan Spesifik
- Mengacu pada riwayat sesi sebelumnya.

4. Error/Kendala Terakhir
- Tidak tercatat.

5. Langkah Selanjutnya
- Lanjutkan eksekusi berdasarkan konteks terbaru.`, goal)
}

func cloneMessageSlice(in []provider.Message) []provider.Message {
	out := make([]provider.Message, len(in))
	for i, m := range in {
		cp := m
		if len(m.Thinking) > 0 {
			cp.Thinking = append([]provider.ThinkingBlock(nil), m.Thinking...)
		}
		if len(m.ToolCalls) > 0 {
			cp.ToolCalls = append([]provider.ToolCall(nil), m.ToolCalls...)
		}
		if len(m.ToolResults) > 0 {
			cp.ToolResults = append([]provider.ToolResult(nil), m.ToolResults...)
		}
		out[i] = cp
	}
	return out
}
