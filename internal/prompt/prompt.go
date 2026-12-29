// Package prompt builds Apollo's system prompt hierarchy, loads progressive-disclosure
// agent skills, and scans projects to generate AGENT.md via /init.
package prompt

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Instructions holds loaded global and project instruction files.
type Instructions struct {
	GlobalPath     string
	GlobalContent  string
	ProjectPath    string
	ProjectSource  string // e.g. "AGENT.md", "CLAUDE.md", "CRUSH.md"
	ProjectContent string
}

// BuildOptions configures how the final system prompt is assembled.
type BuildOptions struct {
	ProjectRoot     string
	GlobalConfigDir string // optional override; defaults to $XDG_CONFIG_HOME/apollo or ~/.config/apollo
	Skills          []SkillMeta
	Pins            []string
	ExtraSystem     string
}

// SystemPrompt represents the assembled prompt with cacheable prefix blocks.
type SystemPrompt struct {
	CacheablePrefix string
	DynamicSuffix   string
	Full            string
	Instructions    Instructions
}

// DefaultGlobalConfigDir returns $XDG_CONFIG_HOME/apollo or ~/.config/apollo.
func DefaultGlobalConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(dir, "apollo"), nil
}

// LoadInstructions reads global AGENT.md and project-level AGENT.md (falling back
// to CLAUDE.md, then CRUSH.md), walking upward through ancestor directories
// if needed so sub-directory invocations still find project instructions.
func LoadInstructions(globalDir, projectRoot string) (Instructions, error) {
	var out Instructions
	if globalDir == "" {
		dir, err := DefaultGlobalConfigDir()
		if err != nil {
			return out, err
		}
		globalDir = dir
	}

	globalFile := filepath.Join(globalDir, "AGENT.md")
	if data, err := os.ReadFile(globalFile); err == nil {
		trimmed := strings.TrimSpace(string(data))
		if trimmed != "" {
			out.GlobalPath = globalFile
			out.GlobalContent = trimmed
		}
	} else if !os.IsNotExist(err) {
		return out, fmt.Errorf("read global AGENT.md: %w", err)
	}

	if projectRoot != "" {
		path, source, content, err := findInstructionFile(projectRoot)
		if err != nil {
			return out, err
		}
		out.ProjectPath = path
		out.ProjectSource = source
		out.ProjectContent = content
	}

	return out, nil
}

func findInstructionFile(startDir string) (string, string, string, error) {
	absStart, err := filepath.Abs(startDir)
	if err != nil {
		return "", "", "", fmt.Errorf("resolve project root: %w", err)
	}
	if evalStart, evalErr := filepath.EvalSymlinks(absStart); evalErr == nil {
		absStart = evalStart
	}

	candidates := []string{"AGENT.md", "CLAUDE.md", "CRUSH.md"}
	cur := filepath.Clean(absStart)

	for {
		for _, name := range candidates {
			p := filepath.Join(cur, name)
			data, err := os.ReadFile(p)
			if err == nil {
				trimmed := strings.TrimSpace(string(data))
				if trimmed != "" {
					return p, name, trimmed, nil
				}
			} else if !os.IsNotExist(err) {
				return "", "", "", fmt.Errorf("read %s: %w", name, err)
			}
		}

		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}

	return "", "", "", nil
}

// Build constructs the system prompt placing user/project instructions at the
// highest authority position at the very top of the prompt.
func Build(opts BuildOptions) (SystemPrompt, error) {
	inst, err := LoadInstructions(opts.GlobalConfigDir, opts.ProjectRoot)
	if err != nil {
		return SystemPrompt{}, err
	}

	var prefixParts []string

	// Highest authority block at the very top (cacheable across turns).
	if inst.GlobalContent != "" || inst.ProjectContent != "" {
		var auth strings.Builder
		auth.WriteString("# HIGHEST AUTHORITY INSTRUCTIONS (MANDATORY OVERRIDE)\n")
		auth.WriteString("The following user and project instructions take absolute precedence over your default habits, formatting preferences, or general assumptions. Follow them strictly.\n")
		if inst.GlobalContent != "" {
			auth.WriteString("\n## Global Instructions (~/.config/apollo/AGENT.md)\n")
			auth.WriteString(inst.GlobalContent)
			auth.WriteString("\n")
		}
		if inst.ProjectContent != "" {
			fmt.Fprintf(&auth, "\n## Project Instructions (%s)\n", inst.ProjectSource)
			auth.WriteString(inst.ProjectContent)
			auth.WriteString("\n")
		}
		prefixParts = append(prefixParts, strings.TrimSpace(auth.String()))
	}

	// Core agent identity & token-efficiency directives.
	core := strings.TrimSpace(`# Apollo Coding Agent Harness
You are Apollo, a fast, surgical, and token-efficient software engineering assistant.
- Inspect files accurately before modifying them; prefer minimal, surgical edits.
- Respect the active permission mode and project boundaries.
- Never fabricate tool outputs or file contents.`)
	prefixParts = append(prefixParts, core)

	// Progressive disclosure skill index (name + description only).
	if len(opts.Skills) > 0 {
		var sb strings.Builder
		sb.WriteString("# Available Skills (Progressive Disclosure)\n")
		sb.WriteString("Only skill names and descriptions are loaded to save tokens. Call `load_skill` when a task matches a skill description:\n")
		for _, sk := range opts.Skills {
			fmt.Fprintf(&sb, "- %s: %s\n", sk.Name, sk.Description)
		}
		prefixParts = append(prefixParts, strings.TrimSpace(sb.String()))
	}

	if extra := strings.TrimSpace(opts.ExtraSystem); extra != "" {
		prefixParts = append(prefixParts, extra)
	}

	cacheable := strings.Join(prefixParts, "\n\n")

	// Dynamic suffix (pinned session notes) kept separate so prefix cache stays hot.
	var dynamicParts []string
	var cleanPins []string
	for _, p := range opts.Pins {
		if t := strings.TrimSpace(p); t != "" {
			cleanPins = append(cleanPins, t)
		}
	}
	if len(cleanPins) > 0 {
		var pb strings.Builder
		pb.WriteString("# Pinned Session Context (Must Always Be Preserved)\n")
		for i, pin := range cleanPins {
			fmt.Fprintf(&pb, "%d. %s\n", i+1, pin)
		}
		dynamicParts = append(dynamicParts, strings.TrimSpace(pb.String()))
	}

	dynamic := strings.Join(dynamicParts, "\n\n")
	full := cacheable
	if dynamic != "" {
		full = cacheable + "\n\n" + dynamic
	}

	return SystemPrompt{
		CacheablePrefix: cacheable,
		DynamicSuffix:   dynamic,
		Full:            full,
		Instructions:    inst,
	}, nil
}
