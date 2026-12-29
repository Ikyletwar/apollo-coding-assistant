package prompt

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SkillMeta holds lightweight metadata injected into the system prompt.
type SkillMeta struct {
	Name        string
	Description string
	Path        string
	Scope       string // "global" or "project"
}

// Skill contains both metadata and the full markdown body loaded on demand.
type Skill struct {
	SkillMeta
	Body string
}

// DiscoverSkills scans global (~/.config/apollo/skills/*/SKILL.md) and project
// (.apollo/skills/*/SKILL.md) directories. Project skills override global skills
// with the same name.
func DiscoverSkills(globalDir, projectRoot string) ([]SkillMeta, error) {
	if globalDir == "" {
		dir, err := DefaultGlobalConfigDir()
		if err != nil {
			return nil, err
		}
		globalDir = dir
	}

	byName := make(map[string]SkillMeta)

	scanDir := func(baseDir, scope string) error {
		if baseDir == "" {
			return nil
		}
		entries, err := os.ReadDir(baseDir)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return fmt.Errorf("read skills dir %s: %w", baseDir, err)
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			skillPath := filepath.Join(baseDir, entry.Name(), "SKILL.md")
			data, err := os.ReadFile(skillPath)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return fmt.Errorf("read %s: %w", skillPath, err)
			}
			meta, _, err := parseSkillMarkdown(string(data), entry.Name())
			if err != nil {
				return fmt.Errorf("parse %s: %w", skillPath, err)
			}
			meta.Path = skillPath
			meta.Scope = scope
			byName[meta.Name] = meta
		}
		return nil
	}

	if err := scanDir(filepath.Join(globalDir, "skills"), "global"); err != nil {
		return nil, err
	}
	if projectRoot != "" {
		if err := scanDir(filepath.Join(projectRoot, ".apollo", "skills"), "project"); err != nil {
			return nil, err
		}
	}

	out := make([]SkillMeta, 0, len(byName))
	for _, meta := range byName {
		out = append(out, meta)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// LoadSkill loads the full body of a named skill on demand.
func LoadSkill(globalDir, projectRoot, name string) (Skill, error) {
	target := strings.TrimSpace(name)
	if target == "" {
		return Skill{}, fmt.Errorf("skill name is required")
	}
	metas, err := DiscoverSkills(globalDir, projectRoot)
	if err != nil {
		return Skill{}, err
	}
	for _, m := range metas {
		if m.Name == target {
			data, err := os.ReadFile(m.Path)
			if err != nil {
				return Skill{}, fmt.Errorf("read skill %s: %w", target, err)
			}
			_, body, err := parseSkillMarkdown(string(data), m.Name)
			if err != nil {
				return Skill{}, err
			}
			return Skill{SkillMeta: m, Body: body}, nil
		}
	}
	return Skill{}, fmt.Errorf("skill %q not found", target)
}

func parseSkillMarkdown(raw, fallbackName string) (SkillMeta, string, error) {
	content := strings.ReplaceAll(raw, "\r\n", "\n")
	meta := SkillMeta{Name: fallbackName}

	if !strings.HasPrefix(content, "---\n") {
		meta.Description = firstNonEmptyLine(content)
		if meta.Description == "" {
			meta.Description = "Custom skill instructions"
		}
		return meta, strings.TrimSpace(content), nil
	}

	rest := content[4:]
	endIdx := strings.Index(rest, "\n---")
	if endIdx == -1 {
		return SkillMeta{}, "", fmt.Errorf("unclosed YAML frontmatter")
	}

	frontmatter := rest[:endIdx]
	body := rest[endIdx+4:]
	body = strings.TrimPrefix(body, "\n")

	for _, line := range strings.Split(frontmatter, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		val := strings.TrimSpace(line[colon+1:])
		val = trimYAMLQuotes(val)
		switch key {
		case "name":
			if val != "" {
				meta.Name = val
			}
		case "description":
			meta.Description = val
		}
	}

	if meta.Name == "" {
		return SkillMeta{}, "", fmt.Errorf("skill frontmatter missing name")
	}
	if meta.Description == "" {
		meta.Description = firstNonEmptyLine(body)
		if meta.Description == "" {
			meta.Description = "Custom skill instructions"
		}
	}

	return meta, strings.TrimSpace(body), nil
}

func trimYAMLQuotes(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(strings.TrimLeft(line, "#"))
		if t != "" {
			if len(t) > 140 {
				return t[:137] + "..."
			}
			return t
		}
	}
	return ""
}
