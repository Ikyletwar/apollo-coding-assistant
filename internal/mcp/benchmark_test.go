package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func mcpBenchmarkSchema() json.RawMessage {
	props := map[string]any{}
	for i := 0; i < 8; i++ {
		props[fmt.Sprintf("field_%02d", i)] = map[string]any{
			"type":        "string",
			"description": strings.Repeat("Verbose field documentation. ", 8),
			"title":       "Verbose title",
			"examples":    []string{"example-one", "example-two"},
			"default":     "default-value",
			"minLength":   1,
			"maxLength":   500,
			"pattern":     "^[a-z0-9-]+$",
		}
	}
	raw, _ := json.Marshal(map[string]any{
		"$schema":     "https://json-schema.org/draft/2020-12/schema",
		"type":        "object",
		"description": strings.Repeat("Verbose tool description. ", 40),
		"properties":  props,
		"required":    []string{"field_00", "field_01"},
	})
	return raw
}

func BenchmarkStripSchemaTypicalMCPTool(b *testing.B) {
	raw := mcpBenchmarkSchema()
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		stripped := StripSchema(raw)
		if len(stripped) == 0 {
			b.Fatal("empty schema")
		}
	}
}

func TestMCPSchemaBaselineFixtureBounded(t *testing.T) {
	raw := mcpBenchmarkSchema()
	stripped := StripSchema(raw)
	if !json.Valid(stripped) {
		t.Fatal("stripped schema is not valid JSON")
	}
	if len(stripped) >= len(raw) {
		t.Fatalf("strip did not reduce schema: raw=%d stripped=%d", len(raw), len(stripped))
	}
	if len(stripped) > 8*1024 {
		t.Fatalf("stripped schema exceeds default budget: %d", len(stripped))
	}
	t.Logf("MCP fixture schema: raw=%d bytes stripped=%d bytes (-%.1f%%)", len(raw), len(stripped), 100*(1-float64(len(stripped))/float64(len(raw))))
}
