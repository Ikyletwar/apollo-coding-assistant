package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/apollo-cli/apollo/internal/config"
)

func TestModelCatalogRefreshCachesAndFallsBackOffline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer secret" {
			t.Errorf("missing auth header")
		}
		_, _ = w.Write([]byte(`{"data":[
			{"id":"anthropic/claude-opus-5.6","context_length":1000000},
			{"id":"openai/gpt-6-luna","context_length":1000000},
			{"id":"fresh/model","context_length":64000}
		]}`))
	}))
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Providers["test"] = config.Provider{Type: "openai", BaseURL: srv.URL + "/v1", APIKey: "secret"}
	cfg.Models["configured/model"] = config.ThinkingProfile{}

	refresh := newModelCatalogRefresher(dir)
	options, windows, err := refresh(context.Background(), cfg, "test", "anthropic/claude-opus-5.6")
	if err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	if windows["anthropic/claude-opus-5.6"] != 1_000_000 || windows["fresh/model"] != 64_000 {
		t.Fatalf("detected context windows = %+v", windows)
	}
	foundOpus, foundConfigured := false, false
	for _, opt := range options {
		if opt.Provider != "test" {
			continue
		}
		if opt.Model == "anthropic/claude-opus-5.6" {
			foundOpus = true
			if opt.ContextWindow != 1_000_000 {
				t.Errorf("opus context = %d", opt.ContextWindow)
			}
		}
		if opt.Model == "configured/model" {
			foundConfigured = true
		}
	}
	if !foundOpus {
		t.Fatalf("options missing live model opus: %+v", options)
	}
	if foundConfigured {
		t.Fatalf("live catalog is authoritative and must drop stale configured model: %+v", options)
	}

	cachePath := modelCatalogCachePath(dir)
	info, err := os.Stat(cachePath)
	if err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("cache mode = %o, want 0600", info.Mode().Perm())
	}
	data, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "anthropic/claude-opus-5.6") {
		t.Fatalf("cache missing opus: %s", data)
	}

	// A live catalog that no longer contains a model removes it immediately.
	srv.Close()
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"anthropic/claude-opus-5.6","context_length":1000000}]}`))
	}))
	cfg.Providers["test"] = config.Provider{Type: "openai", BaseURL: srv.URL + "/v1", APIKey: "secret"}
	options, _, err = refresh(context.Background(), cfg, "test", "anthropic/claude-opus-5.6")
	if err != nil {
		t.Fatalf("second refresh failed: %v", err)
	}
	for _, opt := range options {
		if opt.Model == "fresh/model" {
			t.Fatalf("removed model still present after live refresh: %+v", options)
		}
	}

	// Simulate an offline relaunch: live fetch fails, but cached models stay
	// available and the error signals that the refresh used stale data.
	srv.Close()
	options, windows, err = refresh(context.Background(), cfg, "test", "anthropic/claude-opus-5.6")
	if err == nil {
		t.Fatal("expected offline refresh to report an error")
	}
	if windows["anthropic/claude-opus-5.6"] != 1_000_000 {
		t.Fatalf("cached context windows lost offline: %+v", windows)
	}
	foundOpus = false
	for _, opt := range options {
		if opt.Provider == "test" && opt.Model == "anthropic/claude-opus-5.6" {
			foundOpus = true
		}
	}
	if !foundOpus {
		t.Fatalf("offline cached catalog lost opus: %+v", options)
	}
}

func TestLoadModelCatalogCacheIgnoresCorruptFile(t *testing.T) {
	dir := t.TempDir()
	path := modelCatalogCachePath(dir)
	if err := os.WriteFile(path, []byte("{not-json"), 0600); err != nil {
		t.Fatal(err)
	}
	cache := loadModelCatalogCache(path)
	if len(cache.Providers) != 0 {
		t.Fatalf("corrupt cache should load empty, got %+v", cache)
	}
	if err := saveModelCatalogCache(path, cache); err != nil {
		t.Fatal(err)
	}
	var parsed modelCatalogCache
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("saved cache invalid JSON: %v", err)
	}
}
