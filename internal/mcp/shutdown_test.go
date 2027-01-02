package mcp

import (
	"io"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestTeardownClosesReadPipe(t *testing.T) {
	r, w := io.Pipe()
	defer w.Close()
	s := &serverSession{stdout: r}
	done := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, r); close(done) }()
	s.teardown(nil)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reader not released")
	}
}

func TestTeardownKillsProcessGroup(t *testing.T) {
	cmd := exec.Command("sh", "-c", "sleep 30 & wait")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer killMCPProcess(cmd)
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	s := &serverSession{cmd: cmd, procDone: done}
	s.teardown(nil)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("process not reaped")
	}
}

func TestCloseKillsProcessGroup(t *testing.T) {
	cmd := exec.Command("sh", "-c", "sleep 30 & wait")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer killMCPProcess(cmd)
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	s := &serverSession{cmd: cmd, procDone: done}
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("close did not reap process group")
	}
}
