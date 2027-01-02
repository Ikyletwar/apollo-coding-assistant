package provider

import (
	"context"
	"sync"
	"testing"
)

type ledgerProvider struct{}

func (ledgerProvider) Name() string   { return "ledger" }
func (ledgerProvider) Vendor() Vendor { return VendorOpenAI }
func (ledgerProvider) ChatStream(context.Context, ChatRequest) (<-chan StreamEvent, error) {
	ch := make(chan StreamEvent, 2)
	ch <- StreamEvent{Type: EventTextDelta, Delta: "ok"}
	ch <- StreamEvent{Type: EventUsage, Usage: &Usage{InputTokens: 3, OutputTokens: 2}}
	close(ch)
	return ch, nil
}

func TestLedgerMeterRecordsAndAttributes(t *testing.T) {
	l := NewLedger(100)
	p := Meter(ledgerProvider{}, l)
	stream, err := p.ChatStream(context.Background(), ChatRequest{Purpose: "subagent", Turn: 4, Model: "m", MaxTokens: 10})
	if err != nil {
		t.Fatal(err)
	}
	for range stream {
	}
	if got := l.Totals(); got.InputTokens != 3 || got.OutputTokens != 2 {
		t.Fatalf("usage = %+v", got)
	}
	e := l.Entries()
	if len(e) != 1 || e[0].Purpose != "subagent" || e[0].Turn != 4 {
		t.Fatalf("entries = %+v", e)
	}
}

func TestLedgerReservationsAreConcurrent(t *testing.T) {
	l := NewLedger(10)
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = l.Reserve(1) }()
	}
	wg.Wait()
	if got := l.Remaining(); got != 0 {
		t.Fatalf("remaining = %d", got)
	}
}

func TestLedgerAuxiliaryCallsEnforceBudget(t *testing.T) {
	l := NewLedger(20)
	p := Meter(ledgerProvider{}, l)
	for _, purpose := range []string{"main", "compaction", "subagent", "init"} {
		stream, err := p.ChatStream(context.Background(), ChatRequest{Purpose: purpose, MaxTokens: 1})
		if err != nil {
			t.Fatal(err)
		}
		for range stream {
		}
	}
	if l.Totals().Total() != 20 || l.Remaining() != 0 || len(l.Entries()) != 4 {
		t.Fatalf("totals=%+v entries=%+v", l.Totals(), l.Entries())
	}
	if _, err := p.ChatStream(context.Background(), ChatRequest{MaxTokens: 1}); err == nil {
		t.Fatal("exhausted budget allowed call")
	}
}
