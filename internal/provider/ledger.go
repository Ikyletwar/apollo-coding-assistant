package provider

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

type UsageEntry struct {
	Purpose string
	Turn    int64
	Usage   Usage
}

// Ledger shares reservations and spend across all session calls.
type Ledger struct {
	mu               sync.Mutex
	budget, reserved int
	total            Usage
	entries          []UsageEntry
}

func NewLedger(budget int) *Ledger { return &Ledger{budget: budget} }
func (l *Ledger) Reserve(tokens int) error {
	if tokens < 0 {
		return fmt.Errorf("negative token reservation")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.budget > 0 && tokens > l.budget-l.total.Total()-l.reserved {
		return fmt.Errorf("token budget exceeded: need %d, remaining %d", tokens, max(0, l.budget-l.total.Total()-l.reserved))
	}
	l.reserved += tokens
	return nil
}
func (l *Ledger) Record(reserved int, entry UsageEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reserved -= reserved
	u := entry.Usage
	l.total.InputTokens += u.InputTokens
	l.total.OutputTokens += u.OutputTokens
	l.total.ReasoningTokens += u.ReasoningTokens
	l.total.CacheReadTokens += u.CacheReadTokens
	l.total.CacheWriteTokens += u.CacheWriteTokens
	l.total.Estimated = l.total.Estimated || u.Estimated
	l.entries = append(l.entries, entry)
}
func (l *Ledger) Remaining() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.budget <= 0 {
		return -1
	}
	return max(0, l.budget-l.total.Total()-l.reserved)
}
func (l *Ledger) Totals() Usage { l.mu.Lock(); defer l.mu.Unlock(); return l.total }
func (l *Ledger) Entries() []UsageEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]UsageEntry(nil), l.entries...)
}
func (l *Ledger) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.total = Usage{}
	l.entries = nil
	l.reserved = 0
}

type meteredProvider struct {
	Provider
	ledger *Ledger
}

func Meter(p Provider, ledger *Ledger) Provider {
	if p == nil || ledger == nil {
		return p
	}
	if m, ok := p.(*meteredProvider); ok && m.ledger == ledger {
		return p
	}
	return &meteredProvider{Provider: p, ledger: ledger}
}
func (p *meteredProvider) ChatStream(ctx context.Context, req ChatRequest) (<-chan StreamEvent, error) {
	if req.MaxTokens <= 0 {
		req.MaxTokens = resolvedMaxTokens(req, 8192)
	}
	reserved := EstimateRequestTokens(req) + req.MaxTokens
	if err := p.ledger.Reserve(reserved); err != nil {
		return nil, err
	}
	entry := UsageEntry{Purpose: req.Purpose, Turn: req.Turn}
	if entry.Purpose == "" {
		entry.Purpose = "main"
	}
	stream, err := p.Provider.ChatStream(ctx, req)
	if err != nil {
		p.ledger.Record(reserved, entry)
		return nil, err
	}
	out := make(chan StreamEvent)
	go func() {
		defer close(out)
		var text, thinking strings.Builder
		var actual *Usage
		defer func() {
			counter := HybridTokenCounter{}
			entry.Usage = counter.Record(req, text.String(), thinking.String(), actual)
			p.ledger.Record(reserved, entry)
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-stream:
				if !ok {
					return
				}
				switch ev.Type {
				case EventTextDelta:
					text.WriteString(ev.Delta)
				case EventThinkingDelta:
					thinking.WriteString(ev.Delta)
				case EventUsage:
					if ev.Usage != nil {
						cp := *ev.Usage
						actual = &cp
					}
				}
				select {
				case out <- ev:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}
