package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/tui"
)

const modelCatalogCacheVersion = 1

type modelCatalogCache struct {
	Version   int                               `json:"version"`
	Providers map[string]modelCatalogCacheEntry `json:"providers,omitempty"`
}

type modelCatalogCacheEntry struct {
	Models    []fetchedProviderModel `json:"models"`
	UpdatedAt time.Time              `json:"updated_at,omitempty"`
}

func modelCatalogCachePath(globalDir string) string {
	return filepath.Join(globalDir, "models-cache.json")
}

func emptyModelCatalogCache() modelCatalogCache {
	return modelCatalogCache{
		Version:   modelCatalogCacheVersion,
		Providers: make(map[string]modelCatalogCacheEntry),
	}
}

func loadModelCatalogCache(path string) modelCatalogCache {
	cache := emptyModelCatalogCache()
	data, err := os.ReadFile(path)
	if err != nil {
		return cache
	}
	var parsed modelCatalogCache
	if json.Unmarshal(data, &parsed) != nil {
		return cache
	}
	cache.Version = modelCatalogCacheVersion
	if len(parsed.Providers) > 0 {
		for provider, entry := range parsed.Providers {
			provider = strings.TrimSpace(provider)
			models := normalizeFetchedModels(entry.Models)
			if provider == "" || len(models) == 0 {
				continue
			}
			cache.Providers[provider] = modelCatalogCacheEntry{
				Models:    models,
				UpdatedAt: entry.UpdatedAt,
			}
		}
	}
	return cache
}

func saveModelCatalogCache(path string, cache modelCatalogCache) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("empty model cache path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	cache.Version = modelCatalogCacheVersion
	if cache.Providers == nil {
		cache.Providers = make(map[string]modelCatalogCacheEntry)
	}
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".models-cache-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func normalizeFetchedModels(models []fetchedProviderModel) []fetchedProviderModel {
	seen := make(map[string]bool, len(models))
	out := make([]fetchedProviderModel, 0, len(models))
	for _, model := range models {
		id := strings.TrimSpace(model.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, fetchedProviderModel{
			ID:            id,
			ContextWindow: model.ContextWindow,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func catalogsFromModelCache(cache modelCatalogCache) map[string][]fetchedProviderModel {
	catalogs := make(map[string][]fetchedProviderModel, len(cache.Providers))
	for provider, entry := range cache.Providers {
		if models := normalizeFetchedModels(entry.Models); len(models) > 0 {
			catalogs[provider] = models
		}
	}
	return catalogs
}

func flattenCatalogContextWindows(catalogs map[string][]fetchedProviderModel) map[string]int {
	windows := make(map[string]int)
	for _, models := range catalogs {
		for _, model := range models {
			id := strings.TrimSpace(model.ID)
			if id != "" && model.ContextWindow > 0 {
				windows[id] = model.ContextWindow
			}
		}
	}
	return windows
}

func mergeDetectedContextWindows(existing, fresh map[string]int) map[string]int {
	if len(existing) == 0 && len(fresh) == 0 {
		return nil
	}
	merged := make(map[string]int, len(existing)+len(fresh))
	for id, limit := range existing {
		if strings.TrimSpace(id) != "" && limit > 0 {
			merged[id] = limit
		}
	}
	for id, limit := range fresh {
		if strings.TrimSpace(id) != "" && limit > 0 {
			merged[id] = limit
		}
	}
	return merged
}

// buildModelOptionsFromCatalogs merges live/cached provider models with the
// user's configured model list. Configured entries are preserved as a fallback
// for offline or partial provider responses, while discovered models appear
// automatically with their detected context metadata.
func buildModelOptionsFromCatalogs(cfg config.Config, activeProvider, activeModel string, catalogs map[string][]fetchedProviderModel) []tui.ModelOption {
	providerSet := make(map[string]bool)
	var providers []string
	addProvider := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || providerSet[p] {
			return
		}
		providerSet[p] = true
		providers = append(providers, p)
	}
	addProvider(activeProvider)
	for name := range cfg.Providers {
		addProvider(name)
	}
	sort.Strings(providers)

	configuredModels := make([]string, 0, len(cfg.Models))
	for name := range cfg.Models {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			configuredModels = append(configuredModels, trimmed)
		}
	}
	sort.Strings(configuredModels)

	seen := make(map[string]bool)
	var options []tui.ModelOption
	for _, prov := range providers {
		modelSet := make(map[string]bool)
		var models []string
		addModel := func(m string) {
			m = strings.TrimSpace(m)
			if m == "" || modelSet[m] {
				return
			}
			modelSet[m] = true
			models = append(models, m)
		}
		contextByModel := make(map[string]int)
		catalog := catalogs[prov]
		if len(catalog) > 0 {
			// A live/cached provider catalog is authoritative: models that the
			// provider no longer returns disappear from the picker.
			for _, entry := range catalog {
				addModel(entry.ID)
				if entry.ContextWindow > 0 {
					contextByModel[strings.TrimSpace(entry.ID)] = entry.ContextWindow
				}
			}
		} else {
			// Offline/unfetched fallback: keep configured profiles and the
			// active model selectable until a live catalog is available.
			for _, m := range configuredModels {
				addModel(m)
			}
			if prov == activeProvider {
				addModel(activeModel)
			}
		}
		sort.Strings(models)
		for _, model := range models {
			key := prov + "\x00" + model
			if seen[key] {
				continue
			}
			seen[key] = true
			ctx := contextByModel[model]
			if ctx <= 0 {
				ctx = cfg.EffectiveContextWindow(model, 0)
			}
			options = append(options, tui.ModelOption{
				Provider:      prov,
				Model:         model,
				Label:         model,
				ContextWindow: ctx,
			})
		}
	}
	return options
}

// newModelCatalogRefresher builds a callback used by the TUI to refresh all
// configured providers in the background. Successful responses are cached so
// new models remain visible even when a later launch is offline.
func newModelCatalogRefresher(globalDir string) func(ctx context.Context, cfg config.Config, activeProvider, activeModel string) ([]tui.ModelOption, map[string]int, error) {
	cachePath := modelCatalogCachePath(globalDir)
	return func(ctx context.Context, cfg config.Config, activeProvider, activeModel string) ([]tui.ModelOption, map[string]int, error) {
		if ctx == nil {
			ctx = context.Background()
		}
		cache := loadModelCatalogCache(cachePath)
		catalogs := catalogsFromModelCache(cache)
		providers := make(map[string]config.Provider, len(cfg.Providers))
		for name, provider := range cfg.Providers {
			providers[name] = provider
		}
		if len(providers) == 0 {
			options := buildModelOptionsFromCatalogs(cfg, activeProvider, activeModel, catalogs)
			return options, flattenCatalogContextWindows(catalogs), nil
		}

		var wg sync.WaitGroup
		var mu sync.Mutex
		successes := 0
		var firstErr error
		for name, provider := range providers {
			name := name
			provider := provider
			wg.Add(1)
			go func() {
				defer wg.Done()
				models, err := fetchProviderModelDetailsWithError(ctx, name, provider)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					if firstErr == nil {
						firstErr = fmt.Errorf("%s: %w", name, err)
					}
					return
				}
				models = normalizeFetchedModels(models)
				if len(models) == 0 {
					if firstErr == nil {
						firstErr = fmt.Errorf("%s: provider returned no models", name)
					}
					return
				}
				successes++
				catalogs[name] = models
				cache.Providers[name] = modelCatalogCacheEntry{
					Models:    models,
					UpdatedAt: time.Now().UTC(),
				}
			}()
		}
		wg.Wait()

		if successes > 0 {
			_ = saveModelCatalogCache(cachePath, cache)
		}
		options := buildModelOptionsFromCatalogs(cfg, activeProvider, activeModel, catalogs)
		windows := flattenCatalogContextWindows(catalogs)
		if successes == 0 {
			err := firstErr
			if err == nil {
				err = errors.New("no provider models fetched")
			}
			return options, windows, fmt.Errorf("model sync failed: %w", err)
		}
		return options, windows, nil
	}
}
