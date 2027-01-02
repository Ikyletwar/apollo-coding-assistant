package tui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/apollo-cli/apollo/internal/agent"
	"github.com/apollo-cli/apollo/internal/config"
	"github.com/apollo-cli/apollo/internal/db"
	"github.com/apollo-cli/apollo/internal/prompt"
	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
)

var sessionIDSeq atomic.Uint64

// NewDefaultSlashHandler returns the concrete slash-command router wired into
// every TUI model by default.
func NewDefaultSlashHandler() SlashHandler {
	return handleSlashCommand
}

// handleSlashCommand executes all built-in Apollo slash commands and returns a
// state-synchronization outcome for the TUI model.
func handleSlashCommand(ctx context.Context, raw string, m *Model) (SlashActionOutcome, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if m == nil {
		return SlashActionOutcome{IsError: true, Notice: "No TUI model available."}, nil
	}
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "/") {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Not a slash command: " + trimmed}, nil
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return SlashActionOutcome{Handled: true}, nil
	}
	cmdName := strings.ToLower(fields[0])
	rest := strings.TrimSpace(trimmed[len(fields[0]):])

	switch cmdName {
	case "/new", "/clear":
		return cmdNewSession(m), nil
	case "/mode":
		return cmdMode(m, rest), nil
	case "/model":
		return cmdModel(m, rest)
	case "/think":
		return cmdThink(m, rest), nil
	case "/compact":
		return cmdCompact(ctx, m)
	case "/usage":
		return SlashActionOutcome{Handled: true, Notice: m.formatUsageReport()}, nil
	case "/undo":
		return cmdUndo(m, rest)
	case "/pin":
		return cmdPin(m, rest)
	case "/init":
		return cmdInit(ctx, m)
	case "/skills":
		return cmdSkills(m, rest)
	case "/reload", "/instructions":
		return cmdReload(m), nil
	case "/verify":
		return cmdVerify(ctx, m, rest)
	case "/mcp":
		return cmdMCP(ctx, m, rest)
	case "/connect":
		return cmdConnect(m, rest), nil
	case "/setup":
		return SlashActionOutcome{Handled: true, Notice: m.formatSetupReport()}, nil
	case "/sessions":
		return cmdSessions(m, rest)
	case "/export":
		return cmdExport(m, rest)
	case "/help":
		return SlashActionOutcome{Handled: true, Notice: m.formatHelp()}, nil
	default:
		return SlashActionOutcome{
			Handled: true,
			IsError: true,
			Notice:  fmt.Sprintf("Unknown slash command %s. Use /help to list commands.", cmdName),
		}, nil
	}
}

func cmdNewSession(m *Model) SlashActionOutcome {
	if m.IsRunning() {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot start a new session while the agent is running. Press Esc first."}
	}
	id := generateSessionID(m.now())
	title := "New session"
	if m.opts.Store != nil {
		if err := m.opts.Store.CreateSession(id, title); err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to create session: " + err.Error()}
		}
	}
	if m.opts.Agent != nil {
		m.opts.Agent.NewSession(id)
	}
	m.setPins(nil)
	return SlashActionOutcome{
		Handled:      true,
		ClearChat:    true,
		NewSessionID: id,
		NewTitle:     title,
		UsedTokens:   0,
		ReplacePins:  true,
		Pins:         nil,
		Notice:       fmt.Sprintf("Started new session %s.", id),
	}
}

func generateSessionID(now time.Time) string {
	seq := sessionIDSeq.Add(1)
	var suffix string
	buf := make([]byte, 3)
	if _, err := rand.Read(buf); err == nil {
		suffix = hex.EncodeToString(buf)
	}
	if suffix == "" {
		suffix = fmt.Sprintf("%06x", seq)
	}
	return fmt.Sprintf("sess-%s-%s-%d", now.UTC().Format("20060102-150405"), suffix, seq)
}

func modePickerItems() []PickerItem {
	return []PickerItem{
		{ID: "mode-plan", Label: "Plan", Detail: "Read-only planning", Mode: tools.ModePlan},
		{ID: "mode-normal", Label: "Normal", Detail: "Prompt before mutations", Mode: tools.ModeNormal},
		{ID: "mode-yolo", Label: "YOLO", Detail: "Auto-allow project file edits; shell asks approval", Mode: tools.ModeYOLO},
		{ID: "mode-admin", Label: "Admin", Detail: "Unrestricted access", Mode: tools.ModeAdmin},
	}
}

func cmdMode(m *Model, rest string) SlashActionOutcome {
	if strings.TrimSpace(rest) == "" {
		return SlashActionOutcome{Handled: true, OpenPicker: PickerMode, PickerItems: modePickerItems()}
	}
	name := strings.Fields(rest)[0]
	parsed, ok := tools.ParsePermissionMode(name)
	if !ok {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Unknown mode: " + name + " (use plan|normal|yolo|admin)"}
	}
	if parsed == tools.ModeAdmin && m.Mode() != tools.ModeAdmin {
		// Admin mode always requires explicit one-time confirmation.
		m.requestPermissionMode(parsed)
		return SlashActionOutcome{Handled: true}
	}
	return SlashActionOutcome{
		Handled: true,
		NewMode: parsed,
		Notice:  "Permission mode set to " + FormatModeLabel(parsed),
	}
}

func modelPickerItems(m *Model) []PickerItem {
	if m == nil {
		return nil
	}
	type providerGroup struct {
		items []PickerItem
	}
	var groups []*providerGroup
	byProvider := make(map[string]*providerGroup)
	seen := make(map[string]bool)
	for i, opt := range m.opts.Models {
		key := opt.Provider + "\x00" + opt.Model
		if seen[key] {
			continue
		}
		seen[key] = true
		lbl := opt.Label
		if lbl == "" {
			lbl = opt.Model
		}
		// The provider is rendered as a group heading, so keep row metadata
		// focused on the model identifier and context window.
		var detailParts []string
		if opt.Model != "" && lbl != opt.Model {
			detailParts = append(detailParts, opt.Model)
		}
		ctx := opt.ContextWindow
		if ctx <= 0 {
			ctx = m.opts.Config.EffectiveContextWindow(opt.Model, 0)
		}
		if ctx > 0 {
			detailParts = append(detailParts, FormatTokenCount(ctx)+" ctx")
		}
		providerName := strings.TrimSpace(opt.Provider)
		group := byProvider[providerName]
		if group == nil {
			group = &providerGroup{}
			byProvider[providerName] = group
			groups = append(groups, group)
		}
		group.items = append(group.items, PickerItem{
			ID:       fmt.Sprintf("m-%d", i),
			Label:    lbl,
			Detail:   strings.Join(detailParts, " • "),
			Provider: opt.Provider,
			Model:    opt.Model,
		})
	}
	var items []PickerItem
	for _, group := range groups {
		items = append(items, group.items...)
	}
	if len(items) == 0 && m.activeModel != "" {
		items = append(items, PickerItem{
			ID:       "m-cur",
			Label:    m.activeModel,
			Provider: m.activeProvider,
			Model:    m.activeModel,
		})
	}
	return items
}

// filterModelPickerItems narrows the grouped model list by matching every
// whitespace-separated query term against provider, model ID, label, and row
// metadata. Provider-only queries keep every model in that provider group.
func filterModelPickerItems(items []PickerItem, query string) []PickerItem {
	terms := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(terms) == 0 {
		return items
	}
	filtered := make([]PickerItem, 0, len(items))
	for _, item := range items {
		haystack := strings.ToLower(strings.Join([]string{
			item.Provider, item.Model, item.Label, item.Detail,
		}, " "))
		matched := true
		for _, term := range terms {
			if !strings.Contains(haystack, term) {
				matched = false
				break
			}
		}
		if matched {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func isModelRefreshArg(arg string) bool {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "refresh", "sync", "update", "reload":
		return true
	}
	return false
}

func cmdModel(m *Model, rest string) (SlashActionOutcome, error) {
	if strings.TrimSpace(rest) == "" {
		return SlashActionOutcome{Handled: true, OpenPicker: PickerModel, PickerItems: modelPickerItems(m)}, nil
	}
	if isModelRefreshArg(rest) {
		return SlashActionOutcome{Handled: true, RefreshModels: true}, nil
	}
	query := strings.TrimSpace(rest)
	chosenProvider, chosenModel := "", ""
	for _, opt := range m.opts.Models {
		if strings.EqualFold(opt.Model, query) ||
			strings.EqualFold(opt.Label, query) ||
			strings.EqualFold(opt.Provider+"/"+opt.Model, query) {
			chosenProvider = opt.Provider
			chosenModel = opt.Model
			break
		}
	}
	if chosenModel == "" {
		// Allow directly naming a model for the active provider.
		chosenProvider = m.activeProvider
		chosenModel = query
	}
	if err := m.selectModel(chosenProvider, chosenModel); err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Model switch failed: " + err.Error()}, nil
	}
	return SlashActionOutcome{
		Handled:     true,
		NewProvider: m.activeProvider,
		NewModel:    m.activeModel,
		Notice:      fmt.Sprintf("Switched model to %s (%s)", m.activeModel, nonEmptyOr(m.activeProvider, "default")),
	}, nil
}

var thinkingCanonicalOrder = []provider.ThinkingLevel{
	provider.ThinkingNone,
	provider.ThinkingLow,
	provider.ThinkingMedium,
	provider.ThinkingHigh,
	provider.ThinkingXHigh,
	provider.ThinkingMax,
}

func (m *Model) modelThinkingProfile() config.ThinkingProfile {
	if m == nil || m.opts.Config.Models == nil {
		return config.ThinkingProfile{}
	}
	return m.opts.Config.Models[m.activeModel]
}

// availableThinkingLevels returns the thinking levels auto-detected for the
// active model, honoring per-model overrides in config.json. Levels are
// normalized to canonical display order.
func (m *Model) availableThinkingLevels() []provider.ThinkingLevel {
	detected := provider.DetectThinkingCapabilities(m.activeModel, m.modelThinkingProfile())
	seen := make(map[provider.ThinkingLevel]bool, len(detected))
	for _, lvl := range detected {
		seen[lvl] = true
	}
	levels := make([]provider.ThinkingLevel, 0, len(detected))
	for _, lvl := range thinkingCanonicalOrder {
		if seen[lvl] {
			levels = append(levels, lvl)
			delete(seen, lvl)
		}
	}
	for _, lvl := range detected {
		if seen[lvl] {
			levels = append(levels, lvl)
			delete(seen, lvl)
		}
	}
	if len(levels) == 0 {
		levels = []provider.ThinkingLevel{provider.ThinkingNone}
	}
	return levels
}

func (m *Model) thinkingLevelAvailable(level provider.ThinkingLevel) bool {
	if level == "" {
		level = provider.ThinkingNone
	}
	for _, lvl := range m.availableThinkingLevels() {
		if lvl == level {
			return true
		}
	}
	return false
}

func thinkingDisplayLabel(level provider.ThinkingLevel) string {
	switch level {
	case provider.ThinkingNone, "":
		return "None"
	case provider.ThinkingLow:
		return "Low"
	case provider.ThinkingMedium:
		return "Medium"
	case provider.ThinkingHigh:
		return "High"
	case provider.ThinkingXHigh:
		return "XHigh"
	case provider.ThinkingMax:
		return "Max"
	default:
		return FormatThinkLabel(level)
	}
}

func thinkingLevelDetail(level provider.ThinkingLevel) string {
	switch level {
	case provider.ThinkingNone, "":
		return "No reasoning"
	case provider.ThinkingLow:
		return "Light reasoning"
	case provider.ThinkingMedium:
		return "Moderate reasoning"
	case provider.ThinkingHigh:
		return "Deep reasoning"
	case provider.ThinkingXHigh:
		return "Extra-high reasoning"
	case provider.ThinkingMax:
		return "Maximum reasoning budget"
	default:
		return ""
	}
}

func thinkingPickerItems(m *Model) []PickerItem {
	levels := m.availableThinkingLevels()
	active := m.ActiveThinkingLevel()
	if active == "" {
		active = provider.ThinkingNone
	}
	items := make([]PickerItem, 0, len(levels))
	for _, lvl := range levels {
		detail := thinkingLevelDetail(lvl)
		if lvl == active {
			detail += " • current"
		}
		items = append(items, PickerItem{
			ID:       "think-" + FormatThinkLabel(lvl),
			Label:    thinkingDisplayLabel(lvl),
			Detail:   detail,
			Thinking: lvl,
		})
	}
	return items
}

func parseThinkingArg(raw string) (provider.ThinkingLevel, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "none", "off", "0":
		return provider.ThinkingNone, true
	case "low":
		return provider.ThinkingLow, true
	case "medium", "med":
		return provider.ThinkingMedium, true
	case "high":
		return provider.ThinkingHigh, true
	case "xhigh", "extra_high", "extra-high":
		return provider.ThinkingXHigh, true
	case "max", "maximum":
		return provider.ThinkingMax, true
	default:
		return provider.ThinkingNone, false
	}
}

func cmdThink(m *Model, rest string) SlashActionOutcome {
	if strings.TrimSpace(rest) == "" {
		items := thinkingPickerItems(m)
		return SlashActionOutcome{
			Handled:     true,
			OpenPicker:  PickerThinking,
			PickerItems: items,
		}
	}
	level, ok := parseThinkingArg(strings.Fields(rest)[0])
	if !ok {
		return SlashActionOutcome{
			Handled: true,
			IsError: true,
			Notice:  fmt.Sprintf("Unknown thinking level %q. Use /think to choose from detected levels.", strings.Fields(rest)[0]),
		}
	}
	if !m.thinkingLevelAvailable(level) {
		available := make([]string, 0, len(m.availableThinkingLevels()))
		for _, lvl := range m.availableThinkingLevels() {
			available = append(available, FormatThinkLabel(lvl))
		}
		return SlashActionOutcome{
			Handled: true,
			IsError: true,
			Notice: fmt.Sprintf(
				"Thinking level %s is not available for %s (available: %s)",
				FormatThinkLabel(level),
				nonEmptyOr(m.activeModel, "active model"),
				strings.Join(available, ", "),
			),
		}
	}
	return SlashActionOutcome{
		Handled:     true,
		NewThinking: level,
		Notice:      "Thinking level set to " + FormatThinkLabel(level),
	}
}

func cmdCompact(ctx context.Context, m *Model) (SlashActionOutcome, error) {
	if m.IsRunning() {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot compact while the agent or a command is running. Press Esc first."}, nil
	}
	return compactOutcome(ctx, m.opts.Agent), nil
}

func compactOutcome(ctx context.Context, ag *agent.Agent) SlashActionOutcome {
	if ag == nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "No agent is configured for this session."}
	}
	if len(ag.Messages()) == 0 {
		return SlashActionOutcome{Handled: true, Notice: "Nothing to compact."}
	}
	summary, compacted, err := ag.CompactNow(ctx)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Compaction failed: " + err.Error()}
	}
	if !compacted {
		return SlashActionOutcome{Handled: true, Notice: "Nothing to compact: not enough old turns while preserving recent turns."}
	}
	notice := "Context compacted."
	if strings.TrimSpace(summary) != "" {
		notice += "\n" + strings.TrimSpace(summary)
	}
	out := SlashActionOutcome{Handled: true, Notice: notice}
	if used := ag.ContextUsed(); used > 0 {
		out.UsedTokens = used
	}
	return out
}

func cmdPin(m *Model, rest string) (SlashActionOutcome, error) {
	rest = strings.TrimSpace(rest)
	if rest == "" || strings.EqualFold(rest, "list") {
		if len(m.pins) == 0 {
			return SlashActionOutcome{Handled: true, Notice: "No pinned notes."}, nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Pinned notes (%d):\n", len(m.pins))
		for i, p := range m.pins {
			fmt.Fprintf(&b, "%d. %s\n", i+1, p)
		}
		return SlashActionOutcome{Handled: true, Notice: strings.TrimSpace(b.String())}, nil
	}
	if strings.EqualFold(rest, "clear") {
		if m.opts.Store != nil && m.sessionID != "" {
			pins, err := m.opts.Store.Pins(m.sessionID)
			if err != nil {
				return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to read pinned notes: " + err.Error()}, nil
			}
			for _, p := range pins {
				if err := m.opts.Store.DeletePin(m.sessionID, p.ID); err != nil {
					return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to clear pinned notes: " + err.Error()}, nil
				}
			}
		}
		m.setPins(nil)
		return SlashActionOutcome{Handled: true, ReplacePins: true, Pins: nil, Notice: "Cleared all pinned notes."}, nil
	}

	note := rest
	pins := append(append([]string(nil), m.pins...), note)
	if m.opts.Store != nil && m.sessionID != "" {
		if _, err := m.opts.Store.AddPin(m.sessionID, note); err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to persist pinned note: " + err.Error()}, nil
		}
	}
	m.setPins(pins)
	return SlashActionOutcome{
		Handled:     true,
		ReplacePins: true,
		Pins:        pins,
		Notice:      fmt.Sprintf("Pinned note #%d: %s", len(pins), note),
	}, nil
}

func cmdUndo(m *Model, rest string) (SlashActionOutcome, error) {
	if m.IsRunning() {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot undo while the agent or a command is running. Press Esc first."}, nil
	}
	if m.opts.Store == nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Session store is not configured; /undo is unavailable."}, nil
	}
	if strings.TrimSpace(m.sessionID) == "" {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "No active session to undo."}, nil
	}
	turns, err := m.opts.Store.SnapshotTurns(m.sessionID)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to list undo snapshots: " + err.Error()}, nil
	}
	args := strings.Fields(rest)
	if len(args) > 0 && strings.EqualFold(args[0], "list") {
		if len(turns) == 0 {
			return SlashActionOutcome{Handled: true, Notice: "No undo snapshots available for this session."}, nil
		}
		var b strings.Builder
		b.WriteString("Undoable turns (newest first):\n")
		for _, turn := range turns {
			snaps, err := m.opts.Store.Snapshots(m.sessionID, turn)
			if err != nil {
				return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to read turn snapshots: " + err.Error()}, nil
			}
			paths := make([]string, 0, len(snaps))
			for _, snap := range snaps {
				paths = append(paths, snap.Path)
			}
			fmt.Fprintf(&b, "- turn %d: %d file(s), %s\n", turn, len(snaps), strings.Join(paths, ", "))
		}
		b.WriteString("Use /undo <turn> or /undo (latest) to roll back a turn.\n")
		b.WriteString(undoScopeNotice)
		return SlashActionOutcome{Handled: true, Notice: strings.TrimSpace(b.String())}, nil
	}

	var target int64
	if len(args) == 0 {
		if len(turns) == 0 {
			return SlashActionOutcome{Handled: true, Notice: "Nothing to undo."}, nil
		}
		target = turns[0]
	} else {
		parsed, err := strconv.ParseInt(args[0], 10, 64)
		if err != nil || parsed <= 0 {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Usage: /undo [list|<turn>]"}, nil
		}
		target = parsed
	}

	snaps, err := m.opts.Store.Snapshots(m.sessionID, target)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to read snapshots: " + err.Error()}, nil
	}
	if len(snaps) == 0 {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: fmt.Sprintf("No snapshots found for turn %d.", target)}, nil
	}
	root := strings.TrimSpace(m.opts.ProjectRoot)
	if root == "" {
		if wd, wdErr := os.Getwd(); wdErr == nil {
			root = wd
		}
	}
	restored, err := restoreTurnSnapshots(root, snaps, m.opts.Locks)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: fmt.Sprintf("Undo turn %d failed: %v\nSnapshots were kept so you can retry. %s", target, err, undoScopeNotice)}, nil
	}
	if err := m.opts.Store.DeleteSnapshots(m.sessionID, target); err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Files restored but failed to clear snapshots: " + err.Error()}, nil
	}
	return SlashActionOutcome{
		Handled: true,
		Notice:  fmt.Sprintf("Undid turn %d: restored %d file(s) (%s). %s", target, len(restored), strings.Join(restored, ", "), undoScopeNotice),
	}, nil
}

const undoScopeNotice = "Scope: /undo only restores files tracked by Apollo's write_file/edit_file tools. Shell/bash changes, MCP tools, and edits made outside Apollo are not undone."

// restoreWriteFile/restoreRemoveFile are variables so tests can inject faults
// during multi-file restore and assert rollback/partial reporting behavior.
var (
	restoreWriteFile  = tools.AtomicWriteFile
	restoreRemoveFile = os.Remove
)

type restoreBackup struct {
	target  string
	display string
	existed bool
	content []byte
	mode    os.FileMode
}

func restoreTurnSnapshots(root string, snaps []db.Snapshot, lockMaps ...*tools.FileLockMap) ([]string, error) {
	// Resolve and validate every target before mutating any file so an unsafe
	// path in a later snapshot cannot leave earlier files half-restored.
	targets := make([]string, len(snaps))
	lockKeys := make([]string, len(snaps))
	var boundary *tools.Boundary
	if strings.TrimSpace(root) != "" {
		if b, boundaryErr := tools.NewBoundary(root); boundaryErr == nil {
			boundary = b
		}
	}
	for i, snap := range snaps {
		target, err := snapshotTargetPath(root, snap.Path)
		if err != nil {
			return nil, err
		}
		if boundary != nil {
			// Tools lock and mutate canonical paths; using the same resolution
			// here coordinates /undo with concurrent write_file/edit_file calls
			// and prevents symlink aliases from bypassing file locks.
			canonical, _, _, resolveErr := boundary.Resolve(snap.Path)
			if resolveErr != nil {
				return nil, fmt.Errorf("resolve snapshot path %q: %w", snap.Path, resolveErr)
			}
			target = canonical
		}
		if strings.TrimSpace(root) != "" {
			var rootAbs string
			var absErr error
			if boundary != nil {
				rootAbs = boundary.Root()
			} else {
				rootAbs, absErr = filepath.Abs(root)
			}
			targetAbs, tErr := filepath.Abs(target)
			if absErr == nil && tErr == nil {
				rel, relErr := filepath.Rel(rootAbs, targetAbs)
				if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					// Absolute snapshots outside the project root are only allowed
					// when they were explicitly captured as absolute paths.
					if !filepath.IsAbs(strings.TrimSpace(snap.Path)) {
						return nil, fmt.Errorf("snapshot path escapes project root: %q", snap.Path)
					}
				}
			}
		}
		targets[i] = target
		lockKeys[i] = target
	}

	var lockMap *tools.FileLockMap
	for _, candidate := range lockMaps {
		if candidate != nil {
			lockMap = candidate
			break
		}
	}
	if lockMap != nil {
		unlock := lockMap.LockMany(lockKeys)
		defer unlock()
	}

	// Capture the current state of every target before mutating anything so a
	// mid-restore failure can roll the filesystem back to its exact prior state.
	backups := make([]restoreBackup, len(snaps))
	for i, target := range targets {
		backup := restoreBackup{target: target, display: snaps[i].Path}
		info, statErr := os.Stat(target)
		switch {
		case statErr == nil:
			if info.IsDir() {
				return nil, fmt.Errorf("restore %s: target is a directory", snaps[i].Path)
			}
			content, readErr := os.ReadFile(target)
			if readErr != nil {
				return nil, fmt.Errorf("backup %s before restore: %w", snaps[i].Path, readErr)
			}
			backup.existed = true
			backup.content = content
			backup.mode = info.Mode().Perm()
		case os.IsNotExist(statErr):
			backup.existed = false
		default:
			return nil, fmt.Errorf("backup %s before restore: %w", snaps[i].Path, statErr)
		}
		backups[i] = backup
	}

	restored := make([]string, 0, len(snaps))
	for i, snap := range snaps {
		target := targets[i]
		var applyErr error
		if snap.Exists {
			mode := os.FileMode(snap.Mode)
			if mode == 0 {
				mode = 0644
			}
			applyErr = restoreWriteFile(target, snap.Content, mode)
		} else {
			if err := restoreRemoveFile(target); err != nil && !os.IsNotExist(err) {
				applyErr = err
			}
		}
		if applyErr != nil {
			failures := rollbackRestored(backups[:i])
			if len(failures) == 0 {
				if i > 0 {
					return nil, fmt.Errorf("restore %s: %w (rolled back %d previously restored file(s))", snap.Path, applyErr, i)
				}
				return nil, fmt.Errorf("restore %s: %w", snap.Path, applyErr)
			}
			return nil, fmt.Errorf("partial restore: restore %s failed: %w; rollback succeeded for %d file(s), rollback failed for: %s", snap.Path, applyErr, i-len(failures), strings.Join(failures, "; "))
		}
		restored = append(restored, snap.Path)
	}
	return restored, nil
}

// rollbackRestored restores backups in reverse order and returns descriptions
// of any paths whose rollback failed. Successfully rolled-back paths are
// excluded so callers can report the exact remaining partial state.
func rollbackRestored(backups []restoreBackup) []string {
	var failures []string
	for i := len(backups) - 1; i >= 0; i-- {
		b := backups[i]
		if b.existed {
			mode := b.mode
			if mode == 0 {
				mode = 0644
			}
			if err := restoreWriteFile(b.target, b.content, mode); err != nil {
				failures = append(failures, fmt.Sprintf("%s (%v)", b.display, err))
			}
			continue
		}
		if err := restoreRemoveFile(b.target); err != nil && !os.IsNotExist(err) {
			failures = append(failures, fmt.Sprintf("%s (%v)", b.display, err))
		}
	}
	return failures
}

func snapshotTargetPath(root, snapPath string) (string, error) {
	p := strings.TrimSpace(snapPath)
	if p == "" {
		return "", fmt.Errorf("snapshot path is empty")
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	clean := filepath.Clean(filepath.FromSlash(p))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("unsafe snapshot path %q", snapPath)
	}
	if strings.TrimSpace(root) == "" {
		return "", fmt.Errorf("project root is required to restore %q", snapPath)
	}
	return filepath.Join(root, clean), nil
}

type agentInitCompleter struct {
	ag *agent.Agent
}

func (c agentInitCompleter) CompleteInit(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	return c.ag.Complete(ctx, systemPrompt, userPrompt)
}

type providerInitCompleter struct {
	prov     provider.Provider
	model    string
	thinking provider.ThinkingLevel
	profile  config.ThinkingProfile
}

func (c providerInitCompleter) CompleteInit(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	req := provider.ChatRequest{
		Model:           c.model,
		SystemPrefix:    systemPrompt,
		Messages:        []provider.Message{{Role: provider.RoleUser, Content: userPrompt}},
		ThinkingLevel:   c.thinking,
		ThinkingProfile: c.profile,
	}
	return collectCompletion(ctx, c.prov, req)
}

func collectCompletion(ctx context.Context, prov provider.Provider, req provider.ChatRequest) (string, error) {
	if prov == nil {
		return "", fmt.Errorf("provider is not configured")
	}
	stream, err := prov.ChatStream(ctx, req)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for ev := range stream {
		if ctx.Err() != nil {
			return out.String(), ctx.Err()
		}
		switch ev.Type {
		case provider.EventTextDelta:
			out.WriteString(ev.Delta)
		case provider.EventError:
			if ev.Err != nil {
				return out.String(), ev.Err
			}
		}
	}
	if ctx.Err() != nil {
		return out.String(), ctx.Err()
	}
	return out.String(), nil
}

func cmdInit(ctx context.Context, m *Model) (SlashActionOutcome, error) {
	if m.IsRunning() {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot run /init while the agent or a command is running. Press Esc first."}, nil
	}
	root := strings.TrimSpace(m.opts.ProjectRoot)
	if root == "" {
		wd, err := os.Getwd()
		if err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot determine project root: " + err.Error()}, nil
		}
		root = wd
	}
	return initOutcome(ctx, root, m.opts.Agent, m.opts.Config, m.activeProvider, m.activeModel, m.thinkingLevel)
}

func initOutcome(
	ctx context.Context,
	root string,
	ag *agent.Agent,
	cfg config.Config,
	providerName string,
	model string,
	thinking provider.ThinkingLevel,
) (SlashActionOutcome, error) {
	var completer prompt.InitCompleter
	if ag != nil {
		completer = agentInitCompleter{ag: ag}
	} else {
		provName := nonEmptyOr(providerName, cfg.Provider)
		prov, err := provider.BuildFromConfig(cfg, provName, nil)
		if err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot initialize provider for /init: " + err.Error()}, nil
		}
		model = nonEmptyOr(model, cfg.Model)
		completer = providerInitCompleter{
			prov:     prov,
			model:    model,
			thinking: thinking,
			profile:  cfg.Models[model],
		}
	}
	generated, err := prompt.GenerateInit(ctx, root, completer, true)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Init failed: " + err.Error()}, nil
	}
	return SlashActionOutcome{
		Handled: true,
		Notice:  fmt.Sprintf("Generated AGENT.md in %s (%d bytes).", root, len(generated)),
	}, nil
}

func cmdSkills(m *Model, rest string) (SlashActionOutcome, error) {
	globalDir := strings.TrimSpace(m.opts.GlobalConfigDir)
	if globalDir == "" {
		dir, err := prompt.DefaultGlobalConfigDir()
		if err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot resolve global config dir: " + err.Error()}, nil
		}
		globalDir = dir
	}
	projectRoot := strings.TrimSpace(m.opts.ProjectRoot)
	name := strings.TrimSpace(rest)
	if name != "" {
		skill, err := prompt.LoadSkill(globalDir, projectRoot, strings.Fields(name)[0])
		if err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: err.Error()}, nil
		}
		header := fmt.Sprintf("# Skill: %s (%s)\n%s", skill.Name, nonEmptyOr(skill.Scope, "global"), skill.Description)
		if len(skill.Resources) > 0 {
			var rb strings.Builder
			rb.WriteString("\n\nResources:")
			for _, res := range skill.Resources {
				fmt.Fprintf(&rb, "\n- %s", res.Path)
				if res.Size > 0 {
					fmt.Fprintf(&rb, " (%d bytes)", res.Size)
				}
			}
			header += rb.String()
		}
		if strings.TrimSpace(skill.Body) != "" {
			header += "\n\n" + strings.TrimSpace(skill.Body)
		}
		if skill.BodyTruncated {
			header += "\n\n[Skill body truncated to fit output budget.]"
		}
		return SlashActionOutcome{Handled: true, Notice: header}, nil
	}

	report, err := prompt.DiscoverSkillsReport(globalDir, projectRoot)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to discover skills: " + err.Error()}, nil
	}
	if len(report.Skills) == 0 {
		msg := "No skills found. Add SKILL.md under ~/.config/apollo/skills/<name>/ or .apollo/skills/<name>/."
		if len(report.Warnings) > 0 {
			msg += "\nWarnings:\n- " + strings.Join(report.Warnings, "\n- ")
		}
		return SlashActionOutcome{Handled: true, Notice: msg}, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Available skills (%d):\n", len(report.Skills))
	for _, meta := range report.Skills {
		fmt.Fprintf(&b, "- %s [%s]: %s\n", meta.Name, meta.Scope, meta.Description)
		if len(meta.Resources) > 0 {
			paths := make([]string, 0, len(meta.Resources))
			for _, r := range meta.Resources {
				paths = append(paths, r.Path)
			}
			fmt.Fprintf(&b, "  resources: %s\n", strings.Join(paths, ", "))
		}
	}
	if len(report.Warnings) > 0 {
		b.WriteString("Warnings:\n- ")
		b.WriteString(strings.Join(report.Warnings, "\n- "))
		b.WriteString("\n")
	}
	b.WriteString("Use /skills <name> to load a skill's full instructions.")
	return SlashActionOutcome{Handled: true, Notice: strings.TrimSpace(b.String())}, nil
}

func cmdReload(m *Model) SlashActionOutcome {
	globalDir := strings.TrimSpace(m.opts.GlobalConfigDir)
	if globalDir == "" {
		dir, err := prompt.DefaultGlobalConfigDir()
		if err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot resolve global config dir: " + err.Error()}
		}
		globalDir = dir
	}
	projectRoot := strings.TrimSpace(m.opts.ProjectRoot)
	if projectRoot == "" {
		if wd, err := os.Getwd(); err == nil {
			projectRoot = wd
		}
	}
	report, err := prompt.DiscoverSkillsReport(globalDir, projectRoot)
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Reload failed (skills): " + err.Error()}
	}
	sp, err := prompt.Build(prompt.BuildOptions{
		ProjectRoot:     projectRoot,
		GlobalConfigDir: globalDir,
		Skills:          report.Skills,
	})
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Reload failed: " + err.Error()}
	}
	if m.opts.Agent != nil {
		m.opts.Agent.UpdateSystemPrompt(sp.CacheablePrefix, sp.DynamicSuffix)
	}
	var b strings.Builder
	b.WriteString("Reloaded instructions and skills.")
	if src := sp.Instructions.ProjectSource; src != "" {
		fmt.Fprintf(&b, "\nProject instructions: %s (%d file(s))", src, len(sp.Instructions.ProjectFiles))
	}
	fmt.Fprintf(&b, "\nSkills: %d", len(report.Skills))
	if sp.Truncated {
		b.WriteString("\nNote: instruction content was truncated to fit the token budget.")
	}
	warnings := append([]string(nil), sp.Instructions.Warnings...)
	warnings = append(warnings, report.Warnings...)
	if len(warnings) > 0 {
		b.WriteString("\nWarnings:\n- ")
		b.WriteString(strings.Join(warnings, "\n- "))
	}
	return SlashActionOutcome{Handled: true, Notice: b.String()}
}

func cmdVerify(ctx context.Context, m *Model, rest string) (SlashActionOutcome, error) {
	if m.IsRunning() {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Cannot verify while the agent or a command is running. Press Esc first."}, nil
	}
	cmds := verifyCommands(m.opts.Config.VerifyCommands, rest)
	if len(cmds) == 0 {
		return SlashActionOutcome{Handled: true, Notice: "No verification commands configured. Add \"verify_commands\" to config.json or run /verify <command>."}, nil
	}
	// Explicit /verify <command> keeps normal bash approval semantics; the
	// operator-configured command list is trusted and runs without a prompt.
	return verifyOutcome(ctx, m.opts.Agent, cmds, strings.TrimSpace(rest) == "")
}

func verifyCommands(configured []string, rest string) []string {
	if trimmed := strings.TrimSpace(rest); trimmed != "" {
		return []string{trimmed}
	}
	return append([]string(nil), configured...)
}

func verifyOutcome(ctx context.Context, ag *agent.Agent, cmds []string, trusted bool) (SlashActionOutcome, error) {
	if ag == nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "No agent configured."}, nil
	}
	if ctx.Err() != nil {
		return SlashActionOutcome{}, ctx.Err()
	}
	var report agent.VerificationReport
	var err error
	if trusted {
		report, err = ag.VerifyConfigured(ctx, cmds)
	} else {
		report, err = ag.VerifyNow(ctx, cmds)
	}
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Verification error: " + err.Error()}, nil
	}
	if ctx.Err() != nil {
		return SlashActionOutcome{}, ctx.Err()
	}
	summary := report.Summary()
	if !report.Passed && summary != "" {
		summary = "Verification failed.\n" + summary
	}
	return SlashActionOutcome{Handled: true, IsError: !report.Passed, Notice: summary}, nil
}

func configFilePath() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "apollo", "config.json")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".config", "apollo", "config.json")
	}
	return filepath.Join(".config", "apollo", "config.json")
}

func (m *Model) formatSetupReport() string {
	var b strings.Builder
	b.WriteString("Apollo setup\n")
	fmt.Fprintf(&b, "Config file: %s (created with mode 0600 on first run)\n", configFilePath())
	fmt.Fprintf(&b, "Active provider: %s\n", nonEmptyOr(m.activeProvider, nonEmptyOr(m.opts.Config.Provider, "(not configured)")))
	fmt.Fprintf(&b, "Active model: %s\n", nonEmptyOr(m.activeModel, nonEmptyOr(m.opts.Config.Model, "(not configured)")))
	if m.opts.Config.CompactModel != "" {
		fmt.Fprintf(&b, "Compact model: %s\n", m.opts.Config.CompactModel)
	}
	if m.opts.Config.SubagentModel != "" {
		fmt.Fprintf(&b, "Subagent model: %s\n", m.opts.Config.SubagentModel)
	}

	if len(m.opts.Config.Providers) > 0 {
		names := make([]string, 0, len(m.opts.Config.Providers))
		for name := range m.opts.Config.Providers {
			names = append(names, name)
		}
		sort.Strings(names)
		b.WriteString("Configured providers:\n")
		for _, name := range names {
			p := m.opts.Config.Providers[name]
			keyState := "API key missing"
			if strings.TrimSpace(p.APIKey) != "" {
				keyState = "API key set"
			}
			fmt.Fprintf(&b, "  - %s: type=%s base_url=%s (%s)\n",
				name, nonEmptyOr(p.Type, "auto"), nonEmptyOr(p.BaseURL, "default"), keyState)
		}
	} else {
		b.WriteString("Configured providers: (none; built-in: openai, openrouter, anthropic, ollama)\n")
	}
	if len(m.opts.Config.Models) > 0 {
		modelNames := make([]string, 0, len(m.opts.Config.Models))
		for name := range m.opts.Config.Models {
			modelNames = append(modelNames, name)
		}
		sort.Strings(modelNames)
		fmt.Fprintf(&b, "Model thinking profiles: %s\n", strings.Join(modelNames, ", "))
	}
	b.WriteString("Config values may reference environment variables such as \"$OPENROUTER_API_KEY\"; they are expanded in memory at load time.\n")
	b.WriteString("Use /connect to add an OpenAI-compatible or Anthropic-compatible provider with its API key, or edit the config file to add providers/models and use /model to switch.")
	return b.String()
}

func cmdSessions(m *Model, rest string) (SlashActionOutcome, error) {
	if m.opts.Store == nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Session store is not configured."}, nil
	}
	rest = strings.TrimSpace(rest)
	if rest != "" {
		fields := strings.Fields(rest)
		action := strings.ToLower(fields[0])
		switch action {
		case "delete", "rm":
			if len(fields) < 2 {
				return SlashActionOutcome{Handled: true, IsError: true, Notice: "Usage: /sessions delete <session-id>"}, nil
			}
			msg, err := m.deleteSavedSession(fields[1])
			if err != nil {
				return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to delete session: " + err.Error()}, nil
			}
			return SlashActionOutcome{Handled: true, Notice: msg}, nil
		case "delete-all", "clear-all":
			msg, err := m.deleteAllSavedSessions()
			if err != nil {
				return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to delete all sessions: " + err.Error()}, nil
			}
			return SlashActionOutcome{Handled: true, Notice: msg}, nil
		}
	}
	sessions, err := m.opts.Store.ListSessions()
	if err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to load sessions: " + err.Error()}, nil
	}
	if len(sessions) == 0 {
		return SlashActionOutcome{Handled: true, Notice: "No saved sessions found."}, nil
	}
	if rest != "" {
		if err := m.switchSession(rest); err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to load session: " + err.Error()}, nil
		}
		return SlashActionOutcome{
			Handled: true,
			Notice:  fmt.Sprintf("Loaded session %s (%s).", m.sessionID, nonEmptyOr(m.sessionTitle, "untitled")),
		}, nil
	}
	return SlashActionOutcome{
		Handled:     true,
		OpenPicker:  PickerSessions,
		PickerItems: sessionPickerItems(sessions, m.opts.Store),
	}, nil
}

// startFreshSessionState creates and binds a new persisted session while
// clearing all visible and in-memory conversation state. It is used when the
// active session (or all sessions) is deleted.
func (m *Model) startFreshSessionState() error {
	id := generateSessionID(m.now())
	title := "New session"
	if m.opts.Store != nil {
		if err := m.opts.Store.CreateSession(id, title); err != nil {
			return err
		}
	}
	if m.opts.Agent != nil {
		m.opts.Agent.NewSession(id)
	}
	m.setPins(nil)
	m.blocks = nil
	m.toolBlockByID = make(map[string]int)
	m.queuedBlockBy = make(map[string]int)
	m.activeStreamID = ""
	m.activeThinkID = ""
	m.usedContext = 0
	m.resetUsageTracking()
	m.clearAutocomplete()
	m.sessionID = id
	m.sessionTitle = title
	return nil
}

func (m *Model) clearSessionStateAfterDeleteFailure() {
	if m.opts.Agent != nil {
		m.opts.Agent.NewSession("")
	}
	m.setPins(nil)
	m.blocks = nil
	m.toolBlockByID = make(map[string]int)
	m.queuedBlockBy = make(map[string]int)
	m.activeStreamID = ""
	m.activeThinkID = ""
	m.usedContext = 0
	m.resetUsageTracking()
	m.clearAutocomplete()
	m.sessionID = ""
	m.sessionTitle = ""
}

func (m *Model) deleteSavedSession(id string) (string, error) {
	if m.IsRunning() {
		return "", fmt.Errorf("cannot delete sessions while the agent is running; press Esc first")
	}
	if m.opts.Store == nil {
		return "", fmt.Errorf("session store is not configured")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return "", fmt.Errorf("session id is required")
	}
	if _, err := m.opts.Store.GetSession(id); err != nil {
		return "", fmt.Errorf("session %s: %w", id, err)
	}
	wasActive := id == m.sessionID
	if err := m.opts.Store.DeleteSession(id); err != nil {
		return "", err
	}
	if !wasActive {
		return fmt.Sprintf("Deleted session %s.", id), nil
	}
	if err := m.startFreshSessionState(); err != nil {
		m.clearSessionStateAfterDeleteFailure()
		return "", fmt.Errorf("deleted session %s but failed to start a new session: %w", id, err)
	}
	return fmt.Sprintf("Deleted active session %s. Started new session %s.", id, m.sessionID), nil
}

func (m *Model) deleteAllSavedSessions() (string, error) {
	if m.IsRunning() {
		return "", fmt.Errorf("cannot delete sessions while the agent is running; press Esc first")
	}
	if m.opts.Store == nil {
		return "", fmt.Errorf("session store is not configured")
	}
	count, err := m.opts.Store.DeleteAllSessions()
	if err != nil {
		return "", err
	}
	if err := m.startFreshSessionState(); err != nil {
		m.clearSessionStateAfterDeleteFailure()
		return "", fmt.Errorf("deleted %d sessions but failed to start a new session: %w", count, err)
	}
	return fmt.Sprintf("Deleted all %d sessions. Started new session %s.", count, m.sessionID), nil
}

func deriveSessionTitleFromPrompt(prompt string) string {
	for _, line := range strings.Split(prompt, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		title := strings.Join(fields, " ")
		runes := []rune(title)
		if len(runes) > 60 {
			title = string(runes[:59]) + "…"
		}
		return title
	}
	return ""
}

// maybeUpdateSessionTitle replaces the default "New session" title with the
// first meaningful prompt so saved sessions stay distinguishable in /sessions.
func (m *Model) maybeUpdateSessionTitle(prompt string) {
	if m.opts.Store == nil || strings.TrimSpace(m.sessionID) == "" {
		return
	}
	current := strings.TrimSpace(m.sessionTitle)
	if current != "" && !strings.EqualFold(current, "New session") {
		return
	}
	derived := deriveSessionTitleFromPrompt(prompt)
	if derived == "" || strings.EqualFold(derived, "New session") {
		return
	}
	if err := m.opts.Store.UpdateSessionTitle(m.sessionID, derived); err != nil {
		m.appendNotice("Failed to update session title: "+err.Error(), true)
		return
	}
	m.sessionTitle = derived
}

func sessionPickerItems(sessions []db.Session, stores ...*db.Store) []PickerItem {
	var store *db.Store
	if len(stores) > 0 {
		store = stores[0]
	}
	items := make([]PickerItem, 0, len(sessions))
	for _, s := range sessions {
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = "(untitled)"
		}
		detail := title
		if store != nil {
			count, err := store.SessionMessageCount(s.ID)
			if err == nil {
				label := fmt.Sprintf("%d messages", count)
				switch count {
				case 0:
					label = "empty"
				case 1:
					label = "1 message"
				}
				detail = fmt.Sprintf("%s · %s", title, label)
			}
		}
		items = append(items, PickerItem{
			ID:     s.ID,
			Label:  s.ID,
			Detail: detail,
		})
	}
	return items
}

// LoadSession restores a persisted SQLite session (metadata, conversation
// history, and pinned notes) into both the TUI model and its agent. It is used
// by the CLI entrypoint for --continue and --session startup.
func (m *Model) LoadSession(id string) error {
	return m.switchSession(id)
}

func (m *Model) switchSession(id string) error {
	if m.IsRunning() {
		return fmt.Errorf("cannot switch sessions while the agent is running; press Esc first")
	}
	if m.opts.Store == nil {
		return fmt.Errorf("session store is not configured")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("session id is required")
	}
	sess, err := m.opts.Store.GetSession(id)
	if err != nil {
		return fmt.Errorf("session %s: %w", id, err)
	}
	restored, err := agent.LoadSessionHistory(m.opts.Store, id)
	if err != nil {
		return fmt.Errorf("load session history: %w", err)
	}
	blocks := make([]ChatBlock, 0, len(restored.Records))
	for _, rec := range restored.Records {
		switch provider.Role(rec.Role) {
		case provider.RoleUser:
			blocks = append(blocks, ChatBlock{
				ID:        m.newBlockID("u"),
				Kind:      BlockUser,
				Title:     "You",
				Content:   rec.Content,
				StartedAt: m.now(),
			})
		case provider.RoleAssistant:
			blocks = append(blocks, ChatBlock{
				ID:        m.newBlockID("as"),
				Kind:      BlockAssistant,
				Title:     m.assistantLabel(),
				Content:   rec.Content,
				StartedAt: m.now(),
			})
		default:
			// Persisted tool summaries are shown for transcript context; the
			// provider history is reconstructed from structured metadata.
			blocks = append(blocks, ChatBlock{
				ID:        m.newBlockID("n"),
				Kind:      BlockInfo,
				Content:   fmt.Sprintf("[%s] %s", rec.Role, rec.Content),
				StartedAt: m.now(),
			})
		}
	}

	if m.opts.Agent != nil {
		m.opts.Agent.RestoreSession(sess.ID, restored.History, restored.Pins, restored.NextTurn)
	}
	m.sessionID = sess.ID
	m.sessionTitle = sess.Title
	m.setPins(restored.Pins)
	m.blocks = blocks
	for _, warn := range restored.Warnings {
		m.appendNotice("Session warning: "+warn, true)
	}
	m.rebuildBlockIndexes()
	m.activeStreamID = ""
	m.activeThinkID = ""
	m.usedContext = 0
	m.resetUsageTracking()
	m.clearAutocomplete()
	return nil
}

func cmdExport(m *Model, rest string) (SlashActionOutcome, error) {
	target := strings.TrimSpace(rest)
	if target == "" {
		id := strings.TrimSpace(m.sessionID)
		if id == "" {
			id = m.now().Format("20060102-150405")
		}
		id = strings.NewReplacer("/", "-", "\\", "-", " ", "-").Replace(id)
		target = "apollo-session-" + id + ".md"
	}
	target = strings.Trim(target, "\"'")
	if !filepath.IsAbs(target) {
		root := strings.TrimSpace(m.opts.ProjectRoot)
		if root != "" {
			target = filepath.Join(root, filepath.FromSlash(target))
		}
	}
	if dir := filepath.Dir(target); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return SlashActionOutcome{Handled: true, IsError: true, Notice: "Failed to create export directory: " + err.Error()}, nil
		}
	}
	transcript := m.buildTranscript()
	if err := os.WriteFile(target, []byte(transcript), 0644); err != nil {
		return SlashActionOutcome{Handled: true, IsError: true, Notice: "Export failed: " + err.Error()}, nil
	}
	absPath, err := filepath.Abs(target)
	if err != nil {
		absPath = target
	}
	return SlashActionOutcome{
		Handled: true,
		Notice:  fmt.Sprintf("Exported session transcript to %s (%d bytes).", absPath, len(transcript)),
	}, nil
}

func (m *Model) buildTranscript() string {
	var b strings.Builder
	b.WriteString("# Apollo Session Transcript\n\n")
	if m.sessionID != "" {
		fmt.Fprintf(&b, "- Session: %s\n", m.sessionID)
	}
	if m.sessionTitle != "" {
		fmt.Fprintf(&b, "- Title: %s\n", m.sessionTitle)
	}
	fmt.Fprintf(&b, "- Exported: %s\n", m.now().UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- Model: %s\n", nonEmptyOr(m.activeModel, "unknown"))
	fmt.Fprintf(&b, "- Mode: %s\n\n", FormatModeLabel(m.permissionMode))

	if len(m.blocks) > 0 {
		for _, blk := range m.blocks {
			switch blk.Kind {
			case BlockUser:
				b.WriteString("## You\n\n")
				b.WriteString(blk.Content)
				b.WriteString("\n\n")
			case BlockAssistant:
				b.WriteString("## Apollo\n\n")
				b.WriteString(blk.Content)
				b.WriteString("\n\n")
			case BlockThinking:
				if strings.TrimSpace(blk.Content) != "" {
					b.WriteString("### Thinking\n\n")
					b.WriteString(blk.Content)
					b.WriteString("\n\n")
				}
			case BlockTool:
				title := nonEmptyOr(blk.Title, "tool")
				fmt.Fprintf(&b, "### Tool: %s\n\n", title)
				if strings.TrimSpace(blk.Summary) != "" {
					b.WriteString(blk.Summary)
					b.WriteString("\n\n")
				}
				detail := strings.TrimSpace(blk.Diff)
				if detail == "" {
					detail = strings.TrimSpace(blk.Content)
				}
				if detail != "" {
					b.WriteString("```\n")
					b.WriteString(detail)
					b.WriteString("\n```\n\n")
				}
			case BlockQueued:
				b.WriteString("### Queued\n\n")
				b.WriteString(blk.Content)
				b.WriteString("\n\n")
			case BlockError:
				b.WriteString("**Error:** ")
				b.WriteString(blk.Content)
				b.WriteString("\n\n")
			default:
				if strings.TrimSpace(blk.Content) != "" {
					b.WriteString("_")
					b.WriteString(blk.Content)
					b.WriteString("_\n\n")
				}
			}
		}
		return b.String()
	}

	if m.opts.Store != nil && strings.TrimSpace(m.sessionID) != "" {
		if msgs, err := m.opts.Store.Messages(m.sessionID); err == nil && len(msgs) > 0 {
			for _, msg := range msgs {
				switch provider.Role(msg.Role) {
				case provider.RoleUser:
					b.WriteString("## You\n\n")
				case provider.RoleAssistant:
					b.WriteString("## Apollo\n\n")
				default:
					fmt.Fprintf(&b, "### %s\n\n", msg.Role)
				}
				b.WriteString(msg.Content)
				b.WriteString("\n\n")
			}
			return b.String()
		}
	}
	b.WriteString("_Empty session._\n")
	return b.String()
}

func (m *Model) formatHelp() string {
	cmds := m.commands
	if len(cmds) == 0 {
		cmds = DefaultSlashCommands()
	}
	var b strings.Builder
	b.WriteString("Apollo slash commands:\n")
	for _, c := range cmds {
		usage := c.Usage
		if usage == "" {
			usage = c.Name
		}
		fmt.Fprintf(&b, "  %-38s %s\n", usage, c.Description)
	}
	b.WriteString("\nKeyboard shortcuts:\n")
	b.WriteString("  Enter            Send prompt (queues while agent is running)\n")
	b.WriteString("  Shift+Tab        Cycle permission mode (Plan -> Normal -> YOLO)\n")
	b.WriteString("  Ctrl+P           Open model/provider picker\n")
	b.WriteString("  Alt+T            Cycle auto-detected thinking level\n")
	b.WriteString("  Ctrl+O           Expand/collapse latest thinking or tool block\n")
	b.WriteString("  Esc              Cancel active stream/tool\n")
	b.WriteString("  Up (empty input) Pop latest queued prompt back into input\n")
	b.WriteString("  Ctrl+C           Clear input; press twice within 2s to exit\n")
	b.WriteString("\nStatus bar:\n")
	b.WriteString("  Context          current context-window occupancy / model limit (percent)\n")
	b.WriteString("  Tokens           cumulative session tokens (↑ input / ↓ output); /usage for breakdown")
	return b.String()
}

func (m *Model) setPins(pins []string) {
	clean := make([]string, 0, len(pins))
	for _, p := range pins {
		if t := strings.TrimSpace(p); t != "" {
			clean = append(clean, t)
		}
	}
	m.pins = clean
	if m.opts.Agent != nil {
		m.opts.Agent.SetPins(clean)
	}
}

func (m *Model) recordModelUsage(modelName string, u provider.Usage) {
	name := strings.TrimSpace(modelName)
	if name == "" {
		name = "unknown"
	}
	if m.usageByModel == nil {
		m.usageByModel = make(map[string]usageTotals)
	}
	if _, exists := m.usageByModel[name]; !exists {
		m.usageModelOrder = append(m.usageModelOrder, name)
	}
	cur := m.usageByModel[name]
	cur.addUsage(u)
	m.usageByModel[name] = cur
}

func (m *Model) resetUsageTracking() {
	m.usageByModel = make(map[string]usageTotals)
	m.usageModelOrder = nil
}

func (m *Model) formatUsageReport() string {
	if len(m.usageByModel) == 0 && m.opts.Agent != nil {
		totals := m.opts.Agent.UsageTotals()
		if totals.InputTokens > 0 || totals.OutputTokens > 0 || totals.ReasoningTokens > 0 ||
			totals.CacheReadTokens > 0 || totals.CacheWriteTokens > 0 {
			m.recordModelUsage(m.activeModel, totals)
		}
	}

	var grand usageTotals
	for _, u := range m.usageByModel {
		grand.InputTokens += u.InputTokens
		grand.OutputTokens += u.OutputTokens
		grand.ReasoningTokens += u.ReasoningTokens
		grand.CacheReadTokens += u.CacheReadTokens
		grand.CacheWriteTokens += u.CacheWriteTokens
	}

	var b strings.Builder
	b.WriteString("Session token usage\n")
	fmt.Fprintf(&b, "Model: %s\n", nonEmptyOr(m.activeModel, "unknown"))
	fmt.Fprintf(&b, "Input: %d\n", grand.InputTokens)
	fmt.Fprintf(&b, "Output: %d\n", grand.OutputTokens)
	fmt.Fprintf(&b, "Reasoning: %d\n", grand.ReasoningTokens)
	fmt.Fprintf(&b, "Cache read: %d (cache_read)\n", grand.CacheReadTokens)
	fmt.Fprintf(&b, "Cache write: %d (cache_write)\n", grand.CacheWriteTokens)
	fmt.Fprintf(&b, "Total: %d\n", grand.total())
	fmt.Fprintf(&b, "Compact total: %s tokens\n", FormatTokenCount(grand.total()))
	fmt.Fprintf(&b, "Context: %d/%d (%s)\n", m.usedContext, m.maxContext, FormatContextPercent(m.usedContext, m.maxContext))
	fmt.Fprintf(&b, "Context compact: %s — current context window occupancy (not cumulative token usage)\n", FormatContextUsage(m.usedContext, m.maxContext))

	b.WriteString("\nPer model:\n")
	if len(m.usageByModel) == 0 {
		b.WriteString("  (no model usage recorded yet)\n")
	} else {
		seen := make(map[string]bool, len(m.usageByModel))
		order := make([]string, 0, len(m.usageByModel))
		for _, name := range m.usageModelOrder {
			if _, ok := m.usageByModel[name]; ok && !seen[name] {
				order = append(order, name)
				seen[name] = true
			}
		}
		var extra []string
		for name := range m.usageByModel {
			if !seen[name] {
				extra = append(extra, name)
			}
		}
		sort.Strings(extra)
		order = append(order, extra...)
		for _, name := range order {
			u := m.usageByModel[name]
			fmt.Fprintf(&b, "  - %s: input=%d output=%d reasoning=%d cache_read=%d cache_write=%d total=%d\n",
				name, u.InputTokens, u.OutputTokens, u.ReasoningTokens, u.CacheReadTokens, u.CacheWriteTokens, u.total())
		}
	}
	return strings.TrimSpace(b.String())
}
