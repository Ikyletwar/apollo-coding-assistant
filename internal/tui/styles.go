package tui

import (
	"fmt"
	"strings"

	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
)

// Styles holds Lip Gloss styling primitives and a Markdown renderer for the TUI.
type Styles struct {
	AppBase       lipgloss.Style
	Header        lipgloss.Style
	UserLabel     lipgloss.Style
	AssistantLbl  lipgloss.Style
	ThinkingStyle lipgloss.Style
	ToolStyle     lipgloss.Style
	ToolErrStyle  lipgloss.Style
	QueuedBadge   lipgloss.Style
	QueuedBox     lipgloss.Style
	InfoStyle     lipgloss.Style
	ErrorStyle    lipgloss.Style
	LoadingStyle  lipgloss.Style
	InputBox      lipgloss.Style
	Autocomplete  lipgloss.Style
	AutoSelected  lipgloss.Style
	ModalBox      lipgloss.Style
	StatusBase    lipgloss.Style
	ModePlanBadge lipgloss.Style
	ModeNormBadge lipgloss.Style
	ModeYoloBadge lipgloss.Style
	ModeAdmnBadge lipgloss.Style
}

// DefaultStyles builds the visual palette for Apollo's alternate-screen TUI.
func DefaultStyles() Styles {
	return Styles{
		AppBase: lipgloss.NewStyle(),
		Header: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("117")),
		UserLabel: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("81")),
		AssistantLbl: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("120")),
		ThinkingStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("245")).
			Italic(true),
		ToolStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("109")),
		ToolErrStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("203")).
			Bold(true),
		QueuedBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("230")).
			Background(lipgloss.Color("136")).
			Padding(0, 1),
		QueuedBox: lipgloss.NewStyle().
			Foreground(lipgloss.Color("222")),
		InfoStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("248")),
		ErrorStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("203")).
			Bold(true),
		LoadingStyle: lipgloss.NewStyle().
			Foreground(lipgloss.Color("117")).
			Bold(true),
		InputBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("63")).
			Padding(0, 1),
		Autocomplete: lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color("240")).
			Padding(0, 1),
		AutoSelected: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("15")).
			Background(lipgloss.Color("62")),
		ModalBox: lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(lipgloss.Color("203")).
			Padding(1, 2),
		StatusBase: lipgloss.NewStyle().
			Foreground(lipgloss.Color("252")).
			Background(lipgloss.Color("236")).
			Padding(0, 1),
		ModePlanBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("16")).
			Background(lipgloss.Color("111")).
			Padding(0, 1),
		ModeNormBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("252")).
			Background(lipgloss.Color("240")).
			Padding(0, 1),
		ModeYoloBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("16")).
			Background(lipgloss.Color("220")).
			Padding(0, 1),
		ModeAdmnBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("15")).
			Background(lipgloss.Color("196")).
			Padding(0, 1),
	}
}

// RenderMarkdown formats assistant Markdown with Glamour when width allows,
// falling back cleanly to raw text on error or narrow terminals.
func RenderMarkdown(content string, width int) string {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return ""
	}
	if width < 20 {
		return content
	}
	// Use a fixed built-in style instead of WithAutoStyle: AutoStyle probes the
	// terminal with an OSC 11 background-color query, and the terminal's reply
	// (e.g. "]11;rgb:...") gets read back by Bubble Tea as keyboard input,
	// polluting the prompt and blocking Ctrl+C. A fixed dark style renders
	// Markdown without writing any terminal queries.
	r, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle("dark"),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return content
	}
	out, err := r.Render(content)
	if err != nil {
		return content
	}
	lines := strings.Split(out, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// FormatModeLabel returns a consistent display label for a permission mode.
func FormatModeLabel(mode tools.PermissionMode) string {
	switch mode {
	case tools.ModePlan:
		return "Plan"
	case tools.ModeYOLO:
		return "YOLO"
	case tools.ModeAdmin:
		return "Admin"
	default:
		return "Normal"
	}
}

// FormatThinkLabel returns a consistent display label for a thinking level.
func FormatThinkLabel(lvl provider.ThinkingLevel) string {
	switch lvl {
	case "", provider.ThinkingNone:
		return "none"
	case provider.ThinkingLow:
		return "low"
	case provider.ThinkingMedium:
		return "medium"
	case provider.ThinkingHigh:
		return "high"
	case provider.ThinkingXHigh:
		return "xhigh"
	case provider.ThinkingMax:
		return "max"
	default:
		return string(lvl)
	}
}

// FormatContextPercent computes integer context usage percentage (clamped 0..100).
func FormatContextPercent(used, maxTokens int) string {
	if maxTokens <= 0 {
		return "0%"
	}
	if used < 0 {
		used = 0
	}
	pct := (used * 100) / maxTokens
	if pct > 100 {
		pct = 100
	}
	return fmt.Sprintf("%d%%", pct)
}

// RenderStatusBar formats the fixed bottom status bar:
// [Model | Mode: Plan/Normal/YOLO/Admin | Think | Context%]
func (s Styles) RenderStatusBar(model string, mode tools.PermissionMode, think provider.ThinkingLevel, usedCtx, maxCtx, width int) string {
	mLabel := strings.TrimSpace(model)
	if mLabel == "" {
		mLabel = "no-model"
	}
	modeName := FormatModeLabel(mode)
	thinkName := FormatThinkLabel(think)
	ctxPct := FormatContextPercent(usedCtx, maxCtx)

	var modeBadge string
	switch mode {
	case tools.ModePlan:
		modeBadge = s.ModePlanBadge.Render("Mode: " + modeName)
	case tools.ModeYOLO:
		modeBadge = s.ModeYoloBadge.Render("Mode: " + modeName)
	case tools.ModeAdmin:
		modeBadge = s.ModeAdmnBadge.Render("Mode: " + modeName)
	default:
		modeBadge = s.ModeNormBadge.Render("Mode: " + modeName)
	}

	leftPart := fmt.Sprintf("[%s | ", mLabel)
	midPart := fmt.Sprintf(" | Think: %s | Ctx: %s]", thinkName, ctxPct)
	line := leftPart + modeBadge + midPart

	if width > 0 {
		return s.StatusBase.Width(width).Render(line)
	}
	return s.StatusBase.Render(line)
}
