package provider

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/apollo-cli/apollo/internal/config"
)

// Deadlines apply to reads, not SSE events: comment heartbeats count as activity.
type idleConn struct {
	net.Conn
	idle time.Duration
}

func (c *idleConn) Read(p []byte) (int, error) {
	if err := c.SetReadDeadline(time.Now().Add(c.idle)); err != nil {
		return 0, err
	}
	return c.Conn.Read(p)
}

func newHTTPClient(cfg config.Provider) *http.Client {
	seconds := func(n, fallback int) time.Duration {
		if n <= 0 {
			n = fallback
		}
		return time.Duration(n) * time.Second
	}
	dialer := &net.Dialer{Timeout: seconds(cfg.ConnectTimeoutSec, 10), KeepAlive: 30 * time.Second}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = seconds(cfg.HeaderTimeoutSec, 30)
	transport.TLSHandshakeTimeout = seconds(cfg.ConnectTimeoutSec, 10)
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &idleConn{Conn: conn, idle: seconds(cfg.IdleTimeoutSec, 60)}, nil
	}
	// Connection read deadlines must not be shared by multiplexed streams.
	transport.ForceAttemptHTTP2 = false
	return &http.Client{Transport: transport, Timeout: seconds(cfg.RequestTimeoutSec, 600)}
}

type attemptBudget struct {
	mu        sync.Mutex
	remaining int
}
type attemptBudgetKey struct{}

// WithAttemptBudget bounds HTTP attempts across safe stream recovery calls.
func WithAttemptBudget(ctx context.Context, attempts int) context.Context {
	return context.WithValue(ctx, attemptBudgetKey{}, &attemptBudget{remaining: attempts})
}

func takeAttempt(ctx context.Context) error {
	b, _ := ctx.Value(attemptBudgetKey{}).(*attemptBudget)
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.remaining <= 0 {
		return fmt.Errorf("provider attempt budget exhausted")
	}
	b.remaining--
	return nil
}
