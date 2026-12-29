package prompt

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxScanDepth      = 3
	maxManifestBytes  = 4096
	maxTotalScanBytes = 24576
)

// InitCompleter abstracts a single LLM completion call used by /init.
type InitCompleter interface {
	CompleteInit(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// ScanResult holds the deterministic structure and key manifests of a project.
type ScanResult struct {
	Root      string
	Tree      []string
	Manifests map[string]string
}

var defaultIgnoredDirs = map[string]bool{
	".git":         true,
	".apollo":      true,
	"node_modules": true,
	"vendor":       true,
	"dist":         true,
	"build":        true,
	"target":       true,
	".next":        true,
	"__pycache__":  true,
	".venv":        true,
	"venv":         true,
}

var keyManifestFiles = map[string]bool{
	"go.mod":             true,
	"package.json":       true,
	"Cargo.toml":         true,
	"pyproject.toml":     true,
	"requirements.txt":   true,
	"Makefile":           true,
	"CMakeLists.txt":     true,
	"Dockerfile":         true,
	"docker-compose.yml": true,
	"README.md":          true,
	"AGENT.md":           true,
	"CLAUDE.md":          true,
	"CRUSH.md":           true,
}

// ScanProject deterministically scans root up to 3 directory levels deep and
// reads key project manifests with strict byte caps to preserve context tokens.
func ScanProject(root string) (ScanResult, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return ScanResult{}, fmt.Errorf("resolve project root: %w", err)
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return ScanResult{}, fmt.Errorf("stat project root: %w", err)
	}
	if !info.IsDir() {
		return ScanResult{}, fmt.Errorf("project root %s is not a directory", absRoot)
	}

	res := ScanResult{
		Root:      absRoot,
		Manifests: make(map[string]string),
	}

	totalManifestBytes := 0
	var manifestCandidates []string

	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == absRoot {
			return nil
		}

		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			return err
		}
		parts := strings.Split(rel, string(filepath.Separator))
		depth := len(parts)

		if d.IsDir() {
			if defaultIgnoredDirs[d.Name()] || (strings.HasPrefix(d.Name(), ".") && d.Name() != ".github") {
				return filepath.SkipDir
			}
			if depth > maxScanDepth {
				return filepath.SkipDir
			}
			res.Tree = append(res.Tree, filepath.ToSlash(rel)+"/")
			return nil
		}

		// Allow files inside depth-3 directories (e.g. a/b/c/file.go), prune deeper.
		if depth > maxScanDepth+1 {
			return nil
		}

		slashRel := filepath.ToSlash(rel)
		res.Tree = append(res.Tree, slashRel)

		if depth == 1 && keyManifestFiles[d.Name()] {
			manifestCandidates = append(manifestCandidates, slashRel)
		}
		return nil
	})
	if err != nil {
		return ScanResult{}, fmt.Errorf("walk project: %w", err)
	}

	sort.Strings(res.Tree)
	sort.Strings(manifestCandidates)

	for _, rel := range manifestCandidates {
		if totalManifestBytes >= maxTotalScanBytes {
			break
		}
		fullPath := filepath.Join(absRoot, filepath.FromSlash(rel))
		data, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		if len(data) > maxManifestBytes {
			data = append(data[:maxManifestBytes], []byte("\n... [truncated]")...)
		}
		remaining := maxTotalScanBytes - totalManifestBytes
		if len(data) > remaining {
			data = data[:remaining]
		}
		res.Manifests[rel] = string(data)
		totalManifestBytes += len(data)
	}

	return res, nil
}

// RenderSummary formats ScanResult into a compact, deterministic prompt payload.
func (s ScanResult) RenderSummary() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Project Root: %s\n\n", filepath.Base(s.Root))
	sb.WriteString("## Directory Tree (max depth 3)\n```text\n")
	for _, entry := range s.Tree {
		sb.WriteString(entry)
		sb.WriteByte('\n')
	}
	sb.WriteString("```\n")

	if len(s.Manifests) > 0 {
		keys := make([]string, 0, len(s.Manifests))
		for k := range s.Manifests {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		sb.WriteString("\n## Key Manifest Files\n")
		for _, k := range keys {
			fmt.Fprintf(&sb, "\n### %s\n```\n%s\n```\n", k, strings.TrimSpace(s.Manifests[k]))
		}
	}

	return strings.TrimSpace(sb.String())
}

// GenerateInit runs the deterministic project scanner and executes exactly one
// LLM completion call to produce concise AGENT.md content. If writeFile is true,
// it writes AGENT.md into root.
func GenerateInit(ctx context.Context, root string, completer InitCompleter, writeFile bool) (string, error) {
	if completer == nil {
		return "", fmt.Errorf("init completer is required")
	}
	scan, err := ScanProject(root)
	if err != nil {
		return "", err
	}

	sysPrompt := strings.TrimSpace(`You generate a concise, high-signal AGENT.md file for a software repository.
Rules:
- Output ONLY valid Markdown for AGENT.md (no conversational preamble or wrapping fences).
- Include: Project Overview, Build & Test Commands, Architecture & Key Directories, and Coding Conventions.
- Keep it factual, strictly grounded in the scanned files, and under 120 lines to save context tokens.`)

	userPrompt := "Generate AGENT.md from this deterministic repository scan:\n\n" + scan.RenderSummary()

	generated, err := completer.CompleteInit(ctx, sysPrompt, userPrompt)
	if err != nil {
		return "", fmt.Errorf("generate AGENT.md: %w", err)
	}

	cleaned := stripOuterMarkdownFence(strings.TrimSpace(generated)) + "\n"
	if strings.TrimSpace(cleaned) == "" {
		return "", fmt.Errorf("model returned empty AGENT.md content")
	}

	if writeFile {
		target := filepath.Join(scan.Root, "AGENT.md")
		if err := os.WriteFile(target, []byte(cleaned), 0644); err != nil {
			return "", fmt.Errorf("write AGENT.md: %w", err)
		}
	}

	return cleaned, nil
}

func stripOuterMarkdownFence(s string) string {
	lines := strings.Split(s, "\n")
	if len(lines) >= 2 && strings.HasPrefix(strings.TrimSpace(lines[0]), "```") && strings.TrimSpace(lines[len(lines)-1]) == "```" {
		return strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n"))
	}
	return s
}
