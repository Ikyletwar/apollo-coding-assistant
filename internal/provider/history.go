package provider

import (
	"encoding/json"
	"fmt"
)

type messageMetadataEnvelope struct {
	Kind    string  `json:"kind"`
	Message Message `json:"message"`
}

// EncodeMessageMetadata serializes a structured provider message for SQLite
// persistence. Content remains stored separately for backward compatibility.
func EncodeMessageMetadata(msg Message) (string, error) {
	raw, err := json.Marshal(messageMetadataEnvelope{Kind: "provider_message", Message: msg})
	if err != nil {
		return "", fmt.Errorf("encode message metadata: %w", err)
	}
	return string(raw), nil
}

// DecodeMessageMetadata parses persisted structured message metadata. It
// returns false when the metadata is empty or from an incompatible format so
// callers can fall back to plain content rows.
func DecodeMessageMetadata(raw string) (Message, bool) {
	if raw == "" {
		return Message{}, false
	}
	var env messageMetadataEnvelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return Message{}, false
	}
	if env.Kind != "provider_message" || env.Message.Role == "" {
		return Message{}, false
	}
	return env.Message, true
}
