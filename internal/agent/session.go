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
	return out, nil
}
