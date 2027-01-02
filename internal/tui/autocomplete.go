package tui

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

var tuiIgnoredDirs = map[string]bool{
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

// DefaultSlashCommands returns the built-in slash commands for / autocomplete.
func DefaultSlashCommands() []SlashCommandMeta {
	return []SlashCommandMeta{
		{Name: "/mode", Usage: "/mode [plan|normal|yolo|admin]", Description: "Switch or pick permission mode"},
		{Name: "/model", Usage: "/model [refresh]", Description: "Pick model, switch directly, or refresh provider catalog"},
		{Name: "/think", Usage: "/think [level]", Description: "Pick or set auto-detected thinking level"},
		{Name: "/compact", Usage: "/compact", Description: "Compact conversation context now"},
		{Name: "/usage", Usage: "/usage", Description: "Show session token usage and context window breakdown"},
		{Name: "/undo", Usage: "/undo [list|<turn>]", Description: "Undo tracked Apollo file edits from a turn (not shell changes)"},
		{Name: "/pin", Usage: "/pin <note> | /pin list | /pin clear", Description: "Manage pinned session instructions"},
		{Name: "/init", Usage: "/init", Description: "Generate project AGENT.md"},
		{Name: "/skills", Usage: "/skills [name]", Description: "List or load SKILL.md skills"},
		{Name: "/reload", Usage: "/reload", Description: "Reload instruction files and skills"},
		{Name: "/verify", Usage: "/verify [command]", Description: "Run configured verification commands"},
		{Name: "/mcp", Usage: "/mcp [list|tools [server]]", Description: "List MCP servers or available tools"},
		{Name: "/connect", Usage: "/connect", Description: "Add a custom OpenAI- or Anthropic-compatible provider"},
		{Name: "/setup", Usage: "/setup", Description: "Configure provider and API settings"},
		{Name: "/sessions", Usage: "/sessions [id|delete <id>|delete-all]", Description: "Resume, delete one, or delete all saved SQLite sessions"},
		{Name: "/new", Usage: "/new", Description: "Start a fresh session (alias /clear)"},
		{Name: "/clear", Usage: "/clear", Description: "Start a fresh session (alias /new)"},
		{Name: "/export", Usage: "/export [path]", Description: "Export session transcript"},
		{Name: "/help", Usage: "/help", Description: "Show keyboard shortcuts and commands"},
	}
}

// CollectProjectFiles walks projectRoot deterministically up to 3 directory
// levels (skipping ignored/hidden dirs) for fast @file autocomplete.
func CollectProjectFiles(projectRoot string, maxFiles int) []string {
	root := strings.TrimSpace(projectRoot)
	if root == "" {
		return nil
	}
	if maxFiles <= 0 {
		maxFiles = 200
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil
	}
	if evalRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
		absRoot = evalRoot
	}

	var files []string
	_ = filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == absRoot {
			return nil
		}
		if len(files) >= maxFiles {
			return filepath.SkipAll
		}

		rel, err := filepath.Rel(absRoot, p)
		if err != nil {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		depth := len(parts)

		if d.IsDir() {
			if tuiIgnoredDirs[d.Name()] || (strings.HasPrefix(d.Name(), ".") && d.Name() != ".github") {
				return filepath.SkipDir
			}
			if depth > 3 {
				return filepath.SkipDir
			}
			return nil
		}
		if depth > 4 {
			return nil
		}

		files = append(files, filepath.ToSlash(rel))
		return nil
	})

	sort.Strings(files)
	return files
}

// DetectAutocomplete inspects the current input text and cursor byte offset to
// determine if @file or /command completion should appear, along with the token
// span to replace when accepted.
func DetectAutocomplete(input string, cursorPos int, files []string, commands []SlashCommandMeta, limit int) (
	kind AutocompleteKind,
	candidates []AutocompleteCandidate,
	replaceStart int,
	replaceEnd int,
) {
	if limit <= 0 {
		limit = 8
	}
	if cursorPos < 0 {
		cursorPos = 0
	}
	if cursorPos > len(input) {
		cursorPos = len(input)
	}

	prefix := input[:cursorPos]

	// Check slash command at start of input (or after newline).
	lineStart := strings.LastIndexByte(prefix, '\n')
	if lineStart < 0 {
		lineStart = 0
	} else {
		lineStart++
	}
	linePrefix := prefix[lineStart:]
	trimmedLine := strings.TrimLeft(linePrefix, " \t")
	leadingSpaces := len(linePrefix) - len(trimmedLine)

	if strings.HasPrefix(trimmedLine, "/") && !strings.ContainsAny(trimmedLine, " \t") {
		query := strings.ToLower(trimmedLine)
		var matches []AutocompleteCandidate
		for _, cmd := range commands {
			nameLower := strings.ToLower(cmd.Name)
			if query == "/" || strings.HasPrefix(nameLower, query) || strings.Contains(nameLower, strings.TrimPrefix(query, "/")) {
				matches = append(matches, AutocompleteCandidate{
					Kind:        AutocompleteCommand,
					Value:       cmd.Name,
					Display:     cmd.Name,
					Description: cmd.Description,
				})
				if len(matches) >= limit {
					break
				}
			}
		}
		if len(matches) > 0 {
			return AutocompleteCommand, matches, lineStart + leadingSpaces, cursorPos
		}
		return AutocompleteNone, nil, 0, 0
	}

	// Check @file token immediately before cursor.
	tokenStart := cursorPos
	for tokenStart > 0 {
		ch := prefix[tokenStart-1]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			break
		}
		tokenStart--
	}
	token := prefix[tokenStart:cursorPos]
	if strings.HasPrefix(token, "@") {
		query := strings.ToLower(strings.TrimPrefix(token, "@"))
		var prefixMatches, substringMatches []AutocompleteCandidate
		for _, f := range files {
			fLower := strings.ToLower(f)
			baseLower := strings.ToLower(filepath.Base(f))
			cand := AutocompleteCandidate{
				Kind:        AutocompleteFile,
				Value:       f,
				Display:     "@" + f,
				Description: "project file",
			}
			switch {
			case query == "" || strings.HasPrefix(fLower, query) || strings.HasPrefix(baseLower, query):
				prefixMatches = append(prefixMatches, cand)
			case strings.Contains(fLower, query):
				substringMatches = append(substringMatches, cand)
			}
		}
		combined := append(prefixMatches, substringMatches...)
		if len(combined) > limit {
			combined = combined[:limit]
		}
		if len(combined) > 0 {
			return AutocompleteFile, combined, tokenStart, cursorPos
		}
	}

	return AutocompleteNone, nil, 0, 0
}

// ApplyAutocomplete replaces [start:end] in input with the selected candidate
// and returns the updated text and new cursor position.
func ApplyAutocomplete(input string, start, end int, cand AutocompleteCandidate) (string, int) {
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if end > len(input) {
		end = len(input)
	}

	var insertion string
	switch cand.Kind {
	case AutocompleteCommand:
		insertion = cand.Value + " "
	case AutocompleteFile:
		insertion = "@" + cand.Value + " "
	default:
		insertion = cand.Value
	}

	updated := input[:start] + insertion + input[end:]
	return updated, start + len(insertion)
}
