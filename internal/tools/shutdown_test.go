package tools

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestBashDetachedPipeBounded(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid unavailable")
	}
	tool := &BashTool{}
	start := time.Now()
	result := tool.runBash(context.Background(), "setsid sh -c 'echo $$; sleep 30' &", t.TempDir(), ".", 5, false)
	for _, word := range strings.Fields(result.Output) {
		if pid, err := strconv.Atoi(word); err == nil && pid > 1 {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("shutdown took %s: %s", elapsed, result.Output)
	}
}
