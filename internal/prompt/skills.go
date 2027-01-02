package prompt

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// MaxSkillBodyBytes bounds the body returned by LoadSkill.
	MaxSkillBodyBytes = 128 * 1024
	// MaxSkillResourceBytes bounds a single resource loaded via LoadSkillResource.
	MaxSkillResourceBytes = 64 * 1024
	// MaxSkillDefinitionBytes bounds each SKILL.md read before parsing so giant
	// skill files cannot cause unbounded memory or I/O.
	MaxSkillDefinitionBytes = 256 * 1024
	// MaxSkillIndexBytes bounds each optional SKILLS.md manifest read.
	MaxSkillIndexBytes   = 256 * 1024
	maxSkillResources    = 50
	maxSkillIndexEntries = 500
)

// SkillResource describes a progressive-disclosure file bundled beside SKILL.md.
type SkillResource struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// SkillMeta holds lightweight metadata injected into the system prompt.
type SkillMeta struct {
	Name         string            `json:"name"`
	Description  string            `json:"description"`
	Path         string            `json:"path,omitempty"`
	Scope        string            `json:"scope"` // "global" or "project"
	BaseDir      string            `json:"-"`
	Resources    []SkillResource   `json:"resources,omitempty"`
	License      string            `json:"license,omitempty"`
	AllowedTools []string          `json:"allowed_tools,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

// Skill contains both metadata and the full markdown body loaded on demand.
type Skill struct {
	SkillMeta
	Body          string
	BodyTruncated bool
}

// SkillDiscoveryReport contains discovered skills plus non-fatal diagnostics
// for malformed or unsafe skill entries that were skipped.
type SkillDiscoveryReport struct {
	Skills   []SkillMeta
	Warnings []string
}

// DiscoverSkills scans global (~/.config/apollo/skills/*/SKILL.md), project
// (.apollo/skills/*/SKILL.md), and optional SKILLS.md indexes. Project entries
// override global skills with the same name. Malformed individual skills are
// skipped with a warning instead of aborting discovery.
func DiscoverSkills(globalDir, projectRoot string) ([]SkillMeta, error) {
	report, err := DiscoverSkillsReport(globalDir, projectRoot)
	if err != nil {
		return nil, err
	}
	return report.Skills, nil
}

// DiscoverSkillsReport is DiscoverSkills plus non-fatal warnings.
func DiscoverSkillsReport(globalDir, projectRoot string) (SkillDiscoveryReport, error) {
	var report SkillDiscoveryReport
	if globalDir == "" {
		dir, err := DefaultGlobalConfigDir()
		if err != nil {
			return report, err
		}
		globalDir = dir
	}

	byName := make(map[string]SkillMeta)
	register := func(meta SkillMeta) {
		byName[meta.Name] = meta
	}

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
		baseCanon, ok := canonicalDir(baseDir)
		if !ok {
			report.Warnings = append(report.Warnings, fmt.Sprintf("skills dir %s could not be resolved safely; skipped", baseDir))
			return nil
		}
		for _, entry := range entries {
			name := entry.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			skillDir := filepath.Join(baseCanon, name)
			info, err := os.Stat(skillDir)
			if err != nil || !info.IsDir() {
				continue
			}
			// Traversal-safe containment check before reading.
			dirCanon, ok := canonicalPath(skillDir)
			if !ok || !isPathWithin(baseCanon, dirCanon) {
				report.Warnings = append(report.Warnings, fmt.Sprintf("skipped skill directory outside base: %s", skillDir))
				continue
			}
			skillPath := filepath.Join(dirCanon, "SKILL.md")
			fileCanon, ok := canonicalPath(skillPath)
			if !ok || !isPathWithin(dirCanon, fileCanon) {
				report.Warnings = append(report.Warnings, fmt.Sprintf("skipped unsafe skill path: %s", skillPath))
				continue
			}
			raw, _, err := readFileBounded(fileCanon, MaxSkillDefinitionBytes)
			if err != nil {
				if !os.IsNotExist(err) {
					report.Warnings = append(report.Warnings, fmt.Sprintf("skipped unreadable skill %s: %v", skillPath, err))
				}
				continue
			}
			meta, _, err := parseSkillMarkdown(raw, name)
			if err != nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("skipped malformed skill %s: %v", skillPath, err))
				continue
			}
			if err := validateSkillName(meta.Name); err != nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("skipped invalid skill name in %s: %v", skillPath, err))
				continue
			}
			meta.Path = fileCanon
			meta.BaseDir = dirCanon
			meta.Scope = scope
			meta.Resources = collectResources(dirCanon)
			register(meta)
		}
		return nil
	}

	if err := scanDir(filepath.Join(globalDir, "skills"), "global"); err != nil {
		return report, err
	}
	if projectRoot != "" {
		if err := scanDir(filepath.Join(projectRoot, ".apollo", "skills"), "project"); err != nil {
			return report, err
		}
	}

	// Optional SKILLS.md manifests. They may enrich existing skills or point to
	// SKILL.md files at custom paths within the same scope.
	type indexSpec struct {
		path  string
		root  string
		scope string
	}
	var indexes []indexSpec
	indexes = append(indexes,
		indexSpec{path: filepath.Join(globalDir, "SKILLS.md"), root: globalDir, scope: "global"},
		indexSpec{path: filepath.Join(globalDir, "skills", "SKILLS.md"), root: filepath.Join(globalDir, "skills"), scope: "global"},
	)
	if projectRoot != "" {
		indexes = append(indexes,
			indexSpec{path: filepath.Join(projectRoot, "SKILLS.md"), root: projectRoot, scope: "project"},
			indexSpec{path: filepath.Join(projectRoot, ".apollo", "SKILLS.md"), root: filepath.Join(projectRoot, ".apollo"), scope: "project"},
			indexSpec{path: filepath.Join(projectRoot, ".apollo", "skills", "SKILLS.md"), root: filepath.Join(projectRoot, ".apollo", "skills"), scope: "project"},
		)
	}
	for _, idx := range indexes {
		rawIndex, _, err := readFileBounded(idx.path, MaxSkillIndexBytes)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			report.Warnings = append(report.Warnings, fmt.Sprintf("skipped unreadable skill index %s: %v", idx.path, err))
			continue
		}
		entries := parseSkillsIndex(rawIndex)
		for _, ent := range entries {
			if err := validateSkillName(ent.Name); err != nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("%s: invalid skill entry %q: %v", idx.path, ent.Name, err))
				continue
			}
			meta, found := byName[ent.Name]
			if ent.Target != "" {
				candidate := ent.Target
				if !filepath.IsAbs(candidate) {
					candidate = filepath.Join(idx.root, filepath.FromSlash(candidate))
				}
				if st, statErr := os.Stat(candidate); statErr == nil && st.IsDir() {
					candidate = filepath.Join(candidate, "SKILL.md")
				}
				// Accept paths relative to skills/ for convenience.
				if _, statErr := os.Stat(candidate); os.IsNotExist(statErr) {
					alt := filepath.Join(idx.root, "skills", filepath.FromSlash(ent.Target))
					if st, err := os.Stat(alt); err == nil && st.IsDir() {
						alt = filepath.Join(alt, "SKILL.md")
					}
					if _, err := os.Stat(alt); err == nil {
						candidate = alt
					}
				}
				rootCanon, ok := canonicalDir(idx.root)
				fileCanon, ok2 := canonicalPath(candidate)
				if !ok || !ok2 || !isPathWithin(rootCanon, fileCanon) {
					report.Warnings = append(report.Warnings, fmt.Sprintf("%s: skipped skill path outside scope: %s", idx.path, ent.Target))
					continue
				}
				raw, _, readErr := readFileBounded(fileCanon, MaxSkillDefinitionBytes)
				if readErr != nil {
					report.Warnings = append(report.Warnings, fmt.Sprintf("%s: skipped unreadable skill %s: %v", idx.path, ent.Target, readErr))
					continue
				}
				parsed, _, parseErr := parseSkillMarkdown(raw, ent.Name)
				if parseErr != nil {
					report.Warnings = append(report.Warnings, fmt.Sprintf("%s: skipped malformed skill %s: %v", idx.path, ent.Target, parseErr))
					continue
				}
				if err := validateSkillName(parsed.Name); err != nil {
					report.Warnings = append(report.Warnings, fmt.Sprintf("%s: skipped invalid skill name in %s: %v", idx.path, ent.Target, err))
					continue
				}
				if parsed.Name != ent.Name {
					// The manifest key is authoritative for addressing.
					parsed.Name = ent.Name
				}
				if ent.Description != "" {
					parsed.Description = truncateRunes(strings.Join(strings.Fields(ent.Description), " "), maxSkillDescriptionChars)
				}
				parsed.Path = fileCanon
				parsed.BaseDir = filepath.Dir(fileCanon)
				parsed.Scope = idx.scope
				parsed.Resources = collectResources(parsed.BaseDir)
				register(parsed)
				continue
			}
			if found {
				if ent.Description != "" {
					meta.Description = truncateRunes(strings.Join(strings.Fields(ent.Description), " "), maxSkillDescriptionChars)
				}
				register(meta)
				continue
			}
			// No explicit path: look in the standard skills directory for this
			// scope before deciding the manifest entry is stale.
			skillDir := filepath.Join(idx.root, "skills", ent.Name)
			candidate := filepath.Join(skillDir, "SKILL.md")
			dirCanon, dirOK := canonicalDir(skillDir)
			fileCanon, fileOK := canonicalPath(candidate)
			if !dirOK || !fileOK || !isPathWithin(dirCanon, fileCanon) {
				report.Warnings = append(report.Warnings, fmt.Sprintf("%s: skipped unsafe or unresolved skill entry %q", idx.path, ent.Name))
				continue
			}
			raw, _, readErr := readFileBounded(fileCanon, MaxSkillDefinitionBytes)
			if readErr != nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("%s: skipped unresolved skill entry %q", idx.path, ent.Name))
				continue
			}
			parsed, _, parseErr := parseSkillMarkdown(raw, ent.Name)
			if parseErr != nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("%s: skipped malformed skill %s: %v", idx.path, candidate, parseErr))
				continue
			}
			if parsed.Description == "" || ent.Description != "" {
				if ent.Description != "" {
					parsed.Description = truncateRunes(strings.Join(strings.Fields(ent.Description), " "), maxSkillDescriptionChars)
				}
			}
			parsed.Name = ent.Name
			parsed.Path = fileCanon
			parsed.BaseDir = dirCanon
			parsed.Scope = idx.scope
			parsed.Resources = collectResources(dirCanon)
			register(parsed)
		}
	}

	out := make([]SkillMeta, 0, len(byName))
	for _, meta := range byName {
		out = append(out, meta)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	report.Skills = out
	return report, nil
}

type skillIndexEntry struct {
	Name        string
	Description string
	Target      string
}

func parseSkillsIndex(raw string) []skillIndexEntry {
	var out []skillIndexEntry
	content := strings.ReplaceAll(raw, "\r\n", "\n")
	content = strings.TrimPrefix(content, "\ufeff")
	inFence := false
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
			continue
		}
		if inFence || line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "<!--") {
			continue
		}
		line = trimListPrefix(line)
		if line == "" {
			continue
		}
		ent := skillIndexEntry{}
		if strings.HasPrefix(line, "[") {
			if closeIdx := strings.Index(line, "]("); closeIdx > 1 {
				label := strings.TrimSpace(line[1:closeIdx])
				rest := line[closeIdx+2:]
				if end := strings.Index(rest, ")"); end >= 0 {
					target := strings.Trim(strings.TrimSpace(rest[:end]), "<>")
					ent.Name = cleanIndexToken(label)
					ent.Target = target
					desc := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(rest[end+1:]), ":-—"))
					ent.Description = desc
				}
			}
		}
		if ent.Name == "" {
			// Support "- name: description" and "- name — description".
			sepIdx := -1
			sepLen := 0
			if i := strings.Index(line, ":"); i > 0 {
				sepIdx, sepLen = i, 1
			} else if i := strings.Index(line, " — "); i > 0 {
				sepIdx, sepLen = i, len(" — ")
			} else if i := strings.Index(line, " - "); i > 0 {
				sepIdx, sepLen = i, len(" - ")
			}
			if sepIdx > 0 {
				ent.Name = cleanIndexToken(line[:sepIdx])
				ent.Description = strings.TrimSpace(line[sepIdx+sepLen:])
			} else {
				ent.Name = cleanIndexToken(line)
			}
		}
		if ent.Name != "" {
			out = append(out, ent)
			if len(out) >= maxSkillIndexEntries {
				break
			}
		}
	}
	return out
}

func trimListPrefix(line string) string {
	for _, prefix := range []string{"- ", "* ", "+ "} {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(line[len(prefix):])
		}
	}
	// Numbered list "1. "
	i := 0
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(line) && (line[i] == '.' || line[i] == ')') && line[i+1] == ' ' {
		return strings.TrimSpace(line[i+2:])
	}
	return line
}

func cleanIndexToken(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "`*_")
	s = strings.TrimSpace(s)
	return s
}

// LoadSkill loads the full body of a named skill on demand, bounded to
// MaxSkillBodyBytes, and includes its discovered resource list.
func LoadSkill(globalDir, projectRoot, name string) (Skill, error) {
	target := strings.TrimSpace(name)
	if target == "" {
		return Skill{}, fmt.Errorf("skill name is required")
	}
	if err := validateSkillName(target); err != nil {
		return Skill{}, fmt.Errorf("invalid skill name %q: %w", target, err)
	}
	metas, err := DiscoverSkills(globalDir, projectRoot)
	if err != nil {
		return Skill{}, err
	}
	for _, m := range metas {
		if m.Name != target {
			continue
		}
		if _, ok := canonicalPath(m.Path); !ok {
			return Skill{}, fmt.Errorf("skill %s path is unsafe", target)
		}
		if m.BaseDir != "" {
			baseCanon, okBase := canonicalDir(m.BaseDir)
			fileCanon, okFile := canonicalPath(m.Path)
			if !okBase || !okFile || !isPathWithin(baseCanon, fileCanon) {
				return Skill{}, fmt.Errorf("skill %s path escapes its skill directory", target)
			}
		}
		raw, _, err := readFileBounded(m.Path, MaxSkillDefinitionBytes)
		if err != nil {
			return Skill{}, fmt.Errorf("read skill %s: %w", target, err)
		}
		_, body, err := parseSkillMarkdown(raw, m.Name)
		if err != nil {
			return Skill{}, err
		}
		truncated := false
		body = strings.TrimSpace(body)
		if len(body) > MaxSkillBodyBytes {
			body = truncateUTF8Bytes(body, MaxSkillBodyBytes) + "\n\n[... skill body truncated to fit output budget ...]"
			truncated = true
		}
		if m.Resources == nil && m.BaseDir != "" {
			m.Resources = collectResources(m.BaseDir)
		}
		return Skill{SkillMeta: m, Body: body, BodyTruncated: truncated}, nil
	}
	return Skill{}, fmt.Errorf("skill %q not found", target)
}

// LoadSkillResource loads a progressive-disclosure resource file belonging to
// a skill. The path must stay inside the skill directory; output is bounded.
func LoadSkillResource(globalDir, projectRoot, name, resource string, maxBytes int) (string, bool, error) {
	sk, err := LoadSkill(globalDir, projectRoot, name)
	if err != nil {
		return "", false, err
	}
	rel := strings.TrimSpace(resource)
	if rel == "" {
		return "", false, fmt.Errorf("resource path is required")
	}
	rel = filepath.ToSlash(rel)
	if strings.HasPrefix(rel, "/") || strings.Contains(rel, "\x00") {
		return "", false, fmt.Errorf("unsafe resource path %q", resource)
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || filepath.IsAbs(clean) {
		return "", false, fmt.Errorf("resource path escapes skill directory: %q", resource)
	}
	base := sk.BaseDir
	if base == "" {
		base = filepath.Dir(sk.Path)
	}
	baseCanon, ok := canonicalDir(base)
	if !ok {
		return "", false, fmt.Errorf("skill directory is unavailable")
	}
	if strings.EqualFold(filepath.Base(sk.Path), "SKILL.md") && filepath.Clean(clean) == "SKILL.md" {
		return "", false, fmt.Errorf("use load_skill without a resource to load SKILL.md")
	}
	target := filepath.Join(baseCanon, clean)
	fileCanon, ok := canonicalPath(target)
	if !ok || !isPathWithin(baseCanon, fileCanon) {
		return "", false, fmt.Errorf("resource path escapes skill directory: %q", resource)
	}
	info, err := os.Stat(fileCanon)
	if err != nil {
		return "", false, fmt.Errorf("read skill resource %q: %w", resource, err)
	}
	if info.IsDir() {
		return "", false, fmt.Errorf("skill resource %q is a directory", resource)
	}
	if maxBytes <= 0 {
		maxBytes = MaxSkillResourceBytes
	}
	f, err := os.Open(fileCanon)
	if err != nil {
		return "", false, fmt.Errorf("open skill resource %q: %w", resource, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return "", false, fmt.Errorf("read skill resource %q: %w", resource, err)
	}
	truncated := len(data) > maxBytes
	if truncated {
		data = data[:maxBytes]
	}
	out := truncateUTF8Bytes(string(data), maxBytes)
	if truncated {
		out += "\n\n[... skill resource truncated to fit output budget ...]"
	}
	return out, truncated, nil
}

func truncateUTF8Bytes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	cut := s[:max]
	for !utf8.ValidString(cut) && len(cut) > 0 {
		cut = cut[:len(cut)-1]
	}
	return cut
}

func validateSkillName(name string) error {
	if name == "" {
		return fmt.Errorf("name is empty")
	}
	if len(name) > 128 {
		return fmt.Errorf("name is too long")
	}
	if name == "." || name == ".." || strings.Contains(name, "..") {
		return fmt.Errorf("name contains traversal sequence")
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case (r == '-' || r == '_' || r == '.') && i > 0:
		default:
			return fmt.Errorf("name contains invalid character %q", r)
		}
	}
	return nil
}

func canonicalDir(path string) (string, bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	eval, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false
	}
	info, err := os.Stat(eval)
	if err != nil || !info.IsDir() {
		return "", false
	}
	return filepath.Clean(eval), true
}

func canonicalPath(path string) (string, bool) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	eval, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", false
	}
	return filepath.Clean(eval), true
}

func isPathWithin(base, target string) bool {
	if base == "" || target == "" {
		return false
	}
	if target == base {
		return true
	}
	sep := string(filepath.Separator)
	return strings.HasPrefix(target, base+sep)
}

func collectResources(skillDir string) []SkillResource {
	baseCanon, ok := canonicalDir(skillDir)
	if !ok {
		return nil
	}
	var out []SkillResource
	_ = filepath.WalkDir(baseCanon, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if len(out) >= maxSkillResources {
			return filepath.SkipAll
		}
		if p == baseCanon {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(d.Name(), "SKILL.md") && filepath.Dir(p) == baseCanon {
			return nil
		}
		canon, ok := canonicalPath(p)
		if !ok || !isPathWithin(baseCanon, canon) {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return nil
		}
		rel, relErr := filepath.Rel(baseCanon, canon)
		if relErr != nil {
			return nil
		}
		out = append(out, SkillResource{Path: filepath.ToSlash(rel), Size: info.Size()})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func parseSkillMarkdown(raw, fallbackName string) (SkillMeta, string, error) {
	content := strings.ReplaceAll(raw, "\r\n", "\n")
	content = strings.TrimPrefix(content, "\ufeff")
	meta := SkillMeta{Name: fallbackName}

	if !strings.HasPrefix(content, "---\n") && content != "---" {
		meta.Description = firstNonEmptyLine(content)
		if meta.Description == "" {
			meta.Description = "Custom skill instructions"
		}
		return meta, strings.TrimSpace(content), nil
	}

	lines := strings.Split(content, "\n")
	// First line must be a frontmatter fence.
	if strings.TrimSpace(lines[0]) != "---" {
		meta.Description = firstNonEmptyLine(content)
		return meta, strings.TrimSpace(content), nil
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "---" || t == "..." {
			end = i
			break
		}
	}
	if end == -1 {
		return SkillMeta{}, "", fmt.Errorf("unclosed YAML frontmatter")
	}
	fmLines := lines[1:end]
	body := strings.TrimSpace(strings.Join(lines[end+1:], "\n"))

	fields, lists, metadata, err := parseFrontmatter(fmLines)
	if err != nil {
		return SkillMeta{}, "", err
	}
	if v := strings.TrimSpace(fields["name"]); v != "" {
		meta.Name = v
	}
	if v := strings.TrimSpace(fields["description"]); v != "" {
		meta.Description = v
	}
	meta.License = strings.TrimSpace(fields["license"])
	if tools := lists["allowed-tools"]; len(tools) > 0 {
		meta.AllowedTools = tools
	} else if rawTools := strings.TrimSpace(fields["allowed-tools"]); rawTools != "" {
		rawTools = strings.TrimPrefix(rawTools, "[")
		rawTools = strings.TrimSuffix(rawTools, "]")
		for _, part := range strings.FieldsFunc(rawTools, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
			if p := trimYAMLQuotes(strings.TrimSpace(part)); p != "" {
				meta.AllowedTools = append(meta.AllowedTools, p)
			}
		}
	}
	if len(metadata) > 0 {
		meta.Metadata = metadata
	}
	if err := validateSkillName(meta.Name); err != nil {
		return SkillMeta{}, "", err
	}
	if meta.Description == "" {
		meta.Description = firstNonEmptyLine(body)
		if meta.Description == "" {
			meta.Description = "Custom skill instructions"
		}
	}
	// Normalize multi-line descriptions for one-line prompt index entries.
	meta.Description = strings.Join(strings.Fields(meta.Description), " ")
	meta.Description = truncateRunes(meta.Description, maxSkillDescriptionChars)
	return meta, body, nil
}

// parseFrontmatter implements the compatible subset of YAML frontmatter used by
// SKILL.md files: scalar key/value pairs, quoted strings, block scalars (|, >),
// simple inline/list values, and a nested metadata mapping.
func parseFrontmatter(lines []string) (map[string]string, map[string][]string, map[string]string, error) {
	fields := make(map[string]string)
	lists := make(map[string][]string)
	metadata := make(map[string]string)

	for i := 0; i < len(lines); i++ {
		raw := lines[i]
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(raw, " ") || strings.HasPrefix(raw, "\t") {
			// Indented lines belong to a preceding key and are consumed there.
			continue
		}
		colon := strings.IndexByte(raw, ':')
		if colon <= 0 {
			return nil, nil, nil, fmt.Errorf("invalid YAML frontmatter line %q", trimmed)
		}
		key := strings.TrimSpace(raw[:colon])
		if key == "" {
			return nil, nil, nil, fmt.Errorf("empty YAML frontmatter key")
		}
		val := strings.TrimSpace(raw[colon+1:])

		// Block scalar.
		if val == "|" || val == "|-" || val == "|+" || val == ">" || val == ">-" || val == ">+" {
			folded := strings.HasPrefix(val, ">")
			var block []string
			minIndent := -1
			for i+1 < len(lines) {
				next := lines[i+1]
				if strings.TrimSpace(next) == "" {
					block = append(block, "")
					i++
					continue
				}
				indent := leadingSpaces(next)
				if indent == 0 {
					break
				}
				if minIndent == -1 || indent < minIndent {
					minIndent = indent
				}
				block = append(block, next)
				i++
			}
			if minIndent < 0 {
				minIndent = 0
			}
			for j := range block {
				if len(block[j]) >= minIndent {
					block[j] = block[j][minIndent:]
				}
			}
			var joined string
			if folded {
				joined = strings.Join(nonEmptyParagraphs(block), " ")
			} else {
				joined = strings.Join(block, "\n")
			}
			joined = strings.TrimRight(joined, "\n")
			fields[key] = joined
			continue
		}

		// Empty value: could be nested mapping or list.
		if val == "" {
			var nested []string
			for i+1 < len(lines) {
				next := lines[i+1]
				if strings.TrimSpace(next) == "" {
					i++
					continue
				}
				if leadingSpaces(next) == 0 {
					break
				}
				nested = append(nested, next)
				i++
			}
			if len(nested) == 0 {
				fields[key] = ""
				continue
			}
			for _, entry := range nested {
				t := strings.TrimSpace(entry)
				if t == "" || strings.HasPrefix(t, "#") {
					continue
				}
				if strings.HasPrefix(t, "- ") {
					item := trimYAMLQuotes(strings.TrimSpace(strings.TrimPrefix(t, "- ")))
					if item != "" {
						lists[key] = append(lists[key], item)
					}
					continue
				}
				if c := strings.IndexByte(t, ':'); c > 0 {
					mk := strings.TrimSpace(t[:c])
					mv := trimYAMLQuotes(strings.TrimSpace(t[c+1:]))
					switch key {
					case "metadata":
						metadata[mk] = mv
					case "allowed-tools", "allowed_tools":
						lists[key] = append(lists[key], mv)
					default:
						// Preserve nested keys with a dotted prefix for diagnostics
						// but keep known scalar fields intact.
						if mv != "" {
							metadata[key+"."+mk] = mv
						}
					}
					continue
				}
				if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
					fields[key] = t
				}
			}
			continue
		}

		if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
			inner := strings.TrimSpace(val[1 : len(val)-1])
			if inner != "" {
				for _, part := range strings.Split(inner, ",") {
					if item := trimYAMLQuotes(strings.TrimSpace(part)); item != "" {
						lists[key] = append(lists[key], item)
					}
				}
			}
			fields[key] = val
			continue
		}
		fields[key] = trimYAMLQuotes(val)
	}
	return fields, lists, metadata, nil
}

func leadingSpaces(s string) int {
	n := 0
	for _, r := range s {
		if r == ' ' {
			n++
		} else if r == '\t' {
			n += 2
		} else {
			break
		}
	}
	return n
}

func nonEmptyParagraphs(lines []string) []string {
	var out []string
	var cur []string
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t == "" {
			if len(cur) > 0 {
				out = append(out, strings.Join(cur, " "))
				cur = nil
			}
			continue
		}
		cur = append(cur, t)
	}
	if len(cur) > 0 {
		out = append(out, strings.Join(cur, " "))
	}
	return out
}

func trimYAMLQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if s[0] == '"' && s[len(s)-1] == '"' {
			if unq, err := strconv.Unquote(s); err == nil {
				return unq
			}
			return s[1 : len(s)-1]
		}
		if s[0] == '\'' && s[len(s)-1] == '\'' {
			return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
		}
	}
	return s
}

func firstNonEmptyLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(strings.TrimLeft(line, "#"))
		if t != "" {
			return truncateRunes(t, 140)
		}
	}
	return ""
}
