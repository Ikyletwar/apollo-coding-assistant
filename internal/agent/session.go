package agent

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/provider"
)

// RestoredSession is the reconstructed provider history and metadata loaded
// from SQLite for session resumption.
type RestoredSession struct {
	History  []provider.Message
	Pins     []string
	NextTurn int64
	Warnings []string
	Records  []db.Message
}

// LoadSessionHistory reconstructs provider-ready history from persisted
// messages, preferring the most recent compaction checkpoint and appending
// messages persisted after it. Malformed metadata or checkpoints degrade
// gracefully with explicit warnings instead of aborting resume.
func LoadSessionHistory(store *db.Store, sessionID string) (RestoredSession, error) {
	var out RestoredSession
	if store == nil {
		return out, fmt.Errorf("session store is not configured")
	}
	records, err := store.Messages(sessionID)
	if err != nil {
		return out, fmt.Errorf("load messages: %w", err)
	}
	out.Records = records
	for _, rec := range records {
		if rec.Turn > out.NextTurn {
			out.NextTurn = rec.Turn
		}
	}
	pinRecords, err := store.Pins(sessionID)
	if err != nil {
		return out, fmt.Errorf("load pins: %w", err)
	}
	for _, p := range pinRecords {
		if text := strings.TrimSpace(p.Content); text != "" {
			out.Pins = append(out.Pins, text)
		}
	}

	var throughID int64
	state, compErr := store.LoadCompaction(sessionID)
	if compErr == nil && strings.TrimSpace(state.MessagesJSON) != "" {
		var compacted []provider.Message
		if decErr := json.Unmarshal([]byte(state.MessagesJSON), &compacted); decErr != nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("compaction checkpoint ignored: %v", decErr))
		} else if len(compacted) == 0 {
			out.Warnings = append(out.Warnings, "compaction checkpoint ignored: empty message list")
		} else {
			out.History = cloneMessageSlice(compacted)
			throughID = state.ThroughMessageID
		}
	} else if compErr != nil && !errors.Is(compErr, sql.ErrNoRows) {
		if !strings.Contains(compErr.Error(), "no rows") {
			out.Warnings = append(out.Warnings, fmt.Sprintf("compaction checkpoint unreadable: %v", compErr))
		}
	}

	for _, rec := range records {
		if throughID > 0 && rec.ID <= throughID {
			continue
		}
		if msg, ok := provider.DecodeMessageMetadata(rec.Metadata); ok {
			out.History = append(out.History, msg)
			continue
		}
		if rec.Metadata != "" {
			out.Warnings = append(out.Warnings, fmt.Sprintf("ignored malformed metadata on message %d", rec.ID))
		}
		switch provider.Role(rec.Role) {
		case provider.RoleUser, provider.RoleAssistant:
			out.History = append(out.History, provider.Message{
				Role:    provider.Role(rec.Role),
				Content: rec.Content,
			})
		case provider.RoleTool:
			// Legacy rows without structured metadata only carry a flattened
			// tool summary; replaying them would create orphan tool messages.
		default:
			out.Warnings = append(out.Warnings, fmt.Sprintf("skipped message %d with unknown role %q", rec.ID, rec.Role))
		}
	}
	out.History, out.Warnings = repairHistory(out.History, out.Warnings)
	return out, nil
}

// repairHistory makes restored provider history protocol-safe: every
// assistant tool call gets a matching tool result (synthesizing explicit error
// results for missing ones), orphan tool results are dropped with a warning,
// and empty tool-result messages are removed. Valid histories are returned
// unchanged.
func repairHistory(history []provider.Message, warnings []string) ([]provider.Message, []string) {
	if len(history) == 0 {
		return history, warnings
	}
	type callRef struct {
		call   provider.ToolCall
		answer *provider.ToolResult
	}
	var repaired []provider.Message
	var pending []callRef
	flushPending := func() {
		if len(pending) == 0 {
			return
		}
		missing := make([]provider.ToolResult, 0)
		for _, ref := range pending {
			if ref.answer == nil {
				warnings = append(warnings, fmt.Sprintf("repaired history: missing tool result for call %q (%s)", ref.call.ID, ref.call.Name))
				missing = append(missing, provider.ToolResult{
					ToolCallID: ref.call.ID,
					Name:       ref.call.Name,
					Content:    "tool result missing from persisted history (repaired)",
					IsError:    true,
				})
			}
		}
		if len(missing) > 0 {
			if n := len(repaired); n > 0 && repaired[n-1].Role == provider.RoleTool {
				repaired[n-1].ToolResults = append(repaired[n-1].ToolResults, missing...)
			} else {
				repaired = append(repaired, provider.Message{Role: provider.RoleTool, ToolResults: missing})
			}
		}
		pending = nil
	}
	for _, msg := range history {
		switch msg.Role {
		case provider.RoleAssistant:
			flushPending()
			if len(msg.ToolCalls) == 0 {
				repaired = append(repaired, msg)
				continue
			}
			repaired = append(repaired, msg)
			pending = make([]callRef, len(msg.ToolCalls))
			for i, tc := range msg.ToolCalls {
				pending[i] = callRef{call: tc}
			}
		case provider.RoleTool:
			if len(pending) == 0 {
				warnings = append(warnings, "repaired history: dropped orphan tool result message")
				continue
			}
			// Match results by ToolCallID. Results for unknown calls are
			// dropped; duplicated results keep the first one.
			matched := make([]provider.ToolResult, 0, len(msg.ToolResults))
			for _, tr := range msg.ToolResults {
				found := false
				for i := range pending {
					if pending[i].call.ID != tr.ToolCallID {
						continue
					}
					found = true
					if pending[i].answer == nil {
						result := tr
						pending[i].answer = &result
						matched = append(matched, tr)
					} else {
						warnings = append(warnings, fmt.Sprintf("repaired history: dropped duplicate tool result for call %q", tr.ToolCallID))
					}
					break
				}
				if !found {
					warnings = append(warnings, fmt.Sprintf("repaired history: dropped orphan tool result for call %q", tr.ToolCallID))
				}
			}
			if len(matched) > 0 {
				repaired = append(repaired, provider.Message{Role: provider.RoleTool, ToolResults: matched})
			}
			allAnswered := true
			for _, ref := range pending {
				if ref.answer == nil {
					allAnswered = false
					break
				}
			}
			if allAnswered {
				pending = nil
			}
		default:
			flushPending()
			repaired = append(repaired, msg)
		}
	}
	flushPending()
	return repaired, warnings
}
