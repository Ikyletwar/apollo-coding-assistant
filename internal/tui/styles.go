package tui

import (
	"fmt"
	"strings"

	"github.com/apollo-cli/apollo/internal/provider"
	"github.com/apollo-cli/apollo/internal/tools"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
)

// Palette used by Apollo's dark, minimal alternate-screen interface. The
// colors are ANSI-256 indexes so they remain legible on terminals without
// truecolor support.
var (
	colAccent  = lipgloss.Color("141")
	colCyan    = lipgloss.Color("80")
	colText    = lipgloss.Color("252")
	colMuted   = lipgloss.Color("245")
	colDim     = lipgloss.Color("240")
	colBorder  = lipgloss.Color("239")
	colSurface = lipgloss.Color("235")
	colSuccess = lipgloss.Color("114")
	colWarning = lipgloss.Color("215")
	colError   = lipgloss.Color("203")
	colPlan    = lipgloss.Color("111")
	colNormal  = lipgloss.Color("240")
	colYolo    = lipgloss.Color("215")
	colAdmin   = lipgloss.Color("196")
)

var surfaceSpace = lipgloss.NewStyle().Background(colSurface)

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

	// Header and status chrome.
	HeaderBar    lipgloss.Style
	BrandBadge   lipgloss.Style
	SessionTitle lipgloss.Style
	SessionMeta  lipgloss.Style
	HeaderReady  lipgloss.Style
	HeaderBusy   lipgloss.Style

	// Conversation blocks.
	UserBar        lipgloss.Style
	UserText       lipgloss.Style
	AssistantMark  lipgloss.Style
	ThinkingMark   lipgloss.Style
	ToolMark       lipgloss.Style
	EmptyMark      lipgloss.Style
	EmptyTitle     lipgloss.Style
	EmptySubtitle  lipgloss.Style
	EmptyHint      lipgloss.Style
	EmptyKey       lipgloss.Style
	QueuedBoxStyle lipgloss.Style

	// Input states.
	InputBoxBusy lipgloss.Style

	// Status bar pieces. Every piece carries the bar background explicitly so
	// nested ANSI resets never punch holes in the bar.
	StatusModel         lipgloss.Style
	StatusMuted         lipgloss.Style
	StatusValue         lipgloss.Style
	StatusSep           lipgloss.Style
	StatusContext       lipgloss.Style
	StatusContextWarn   lipgloss.Style
	StatusContextDanger lipgloss.Style
	StatusToken         lipgloss.Style
	StatusTokenDetail   lipgloss.Style

	// Pickers and modals.
	ModalDanger  lipgloss.Style
	ModalHeading lipgloss.Style
	ModalHint    lipgloss.Style
	PickerRow    lipgloss.Style
	PickerSelect lipgloss.Style
	PickerGroup  lipgloss.Style
}

// DefaultStyles builds the visual palette for Apollo's alternate-screen TUI.
func DefaultStyles() Styles {
	return Styles{
		AppBase: lipgloss.NewStyle().Foreground(colText),
		Header: lipgloss.NewStyle().
			Bold(true).
			Foreground(colAccent),
		UserLabel: lipgloss.NewStyle().
			Bold(true).
			Foreground(colCyan),
		AssistantLbl: lipgloss.NewStyle().
			Bold(true).
			Foreground(colAccent),
		ThinkingStyle: lipgloss.NewStyle().
			Foreground(colMuted).
			Italic(true),
		ToolStyle: lipgloss.NewStyle().
			Foreground(colMuted),
		ToolErrStyle: lipgloss.NewStyle().
			Foreground(colError).
			Bold(true),
		QueuedBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("232")).
			Background(colWarning).
			Padding(0, 1),
		QueuedBox: lipgloss.NewStyle().
			Foreground(colWarning),
		InfoStyle: lipgloss.NewStyle().
			Foreground(colMuted),
		ErrorStyle: lipgloss.NewStyle().
			Foreground(colError).
			Bold(true),
		LoadingStyle: lipgloss.NewStyle().
			Foreground(colAccent).
			Bold(true),
		InputBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colAccent).
			Padding(0, 1),
		Autocomplete: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colBorder).
			Padding(0, 1),
		AutoSelected: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("232")).
			Background(colAccent),
		ModalBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colAccent).
			Padding(1, 2),
		StatusBase: lipgloss.NewStyle().
			Foreground(colText).
			Background(colSurface),
		ModePlanBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("16")).
			Background(colPlan),
		ModeNormBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("252")).
			Background(colNormal),
		ModeYoloBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("16")).
			Background(colYolo),
		ModeAdmnBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("255")).
			Background(colAdmin),

		HeaderBar: lipgloss.NewStyle().
			Background(colSurface).
			Foreground(colText),
		BrandBadge: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("232")).
			Background(colAccent),
		SessionTitle: lipgloss.NewStyle().
			Bold(true).
			Foreground(colText).
			Background(colSurface),
		SessionMeta: lipgloss.NewStyle().
			Foreground(colMuted).
			Background(colSurface),
		HeaderReady: lipgloss.NewStyle().
			Foreground(colSuccess).
			Background(colSurface),
		HeaderBusy: lipgloss.NewStyle().
			Foreground(colWarning).
			Background(colSurface),

		UserBar: lipgloss.NewStyle().
			Foreground(colAccent),
		UserText: lipgloss.NewStyle().
			Foreground(colText),
		AssistantMark: lipgloss.NewStyle().
			Foreground(colAccent).
			Bold(true),
		ThinkingMark: lipgloss.NewStyle().
			Foreground(colCyan),
		ToolMark: lipgloss.NewStyle().
			Foreground(colSuccess),
		EmptyMark: lipgloss.NewStyle().
			Foreground(colAccent).
			Bold(true),
		EmptyTitle: lipgloss.NewStyle().
			Foreground(colText).
			Bold(true),
		EmptySubtitle: lipgloss.NewStyle().
			Foreground(colMuted),
		EmptyHint: lipgloss.NewStyle().
			Foreground(colDim),
		EmptyKey: lipgloss.NewStyle().
			Foreground(colCyan),

		InputBoxBusy: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colWarning).
			Padding(0, 1),

		StatusModel: lipgloss.NewStyle().
			Bold(true).
			Foreground(colText).
			Background(colSurface),
		StatusMuted: lipgloss.NewStyle().
			Foreground(colMuted).
			Background(colSurface),
		StatusValue: lipgloss.NewStyle().
			Foreground(colText).
			Background(colSurface),
		StatusSep: lipgloss.NewStyle().
			Foreground(colDim).
			Background(colSurface),
		StatusContext: lipgloss.NewStyle().
			Foreground(colSuccess).
			Background(colSurface),
		StatusContextWarn: lipgloss.NewStyle().
			Foreground(colWarning).
			Background(colSurface),
		StatusContextDanger: lipgloss.NewStyle().
			Foreground(colError).
			Background(colSurface).
			Bold(true),
		StatusToken: lipgloss.NewStyle().
			Foreground(colAccent).
			Background(colSurface).
			Bold(true),
		StatusTokenDetail: lipgloss.NewStyle().
			Foreground(colMuted).
			Background(colSurface),

		ModalDanger: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colError).
			Padding(1, 2),
		ModalHeading: lipgloss.NewStyle().
			Bold(true).
			Foreground(colAccent),
		ModalHint: lipgloss.NewStyle().
			Foreground(colDim),
		PickerRow: lipgloss.NewStyle().
			Foreground(colText),
		PickerSelect: lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("232")).
			Background(colAccent),
		PickerGroup: lipgloss.NewStyle().
			Bold(true).
			Foreground(colCyan),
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

// FormatTokenCount renders token counts compactly (e.g. 999, 1.2k, 128k).
func FormatTokenCount(n int) string {
	if n < 0 {
		n = 0
	}
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	if n < 1_000_000 {
		if n%1000 == 0 {
			return fmt.Sprintf("%dk", n/1000)
		}
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	if n%1_000_000 == 0 {
		return fmt.Sprintf("%dm", n/1_000_000)
	}
	return fmt.Sprintf("%.1fm", float64(n)/1_000_000)
}

// FormatContextUsage renders current context occupancy against the model limit.
func FormatContextUsage(used, maxTokens int) string {
	if used < 0 {
		used = 0
	}
	return fmt.Sprintf("%s/%s (%s)", FormatTokenCount(used), FormatTokenCount(maxTokens), FormatContextPercent(used, maxTokens))
}

// FormatUsageBreakdown renders cumulative session token usage for the status bar.
func FormatUsageBreakdown(u usageTotals) string {
	total := u.total()
	if total <= 0 {
		return "Tokens 0"
	}
	return fmt.Sprintf("Tokens %s (↑%s ↓%s)",
		FormatTokenCount(total),
		FormatTokenCount(u.InputTokens),
		FormatTokenCount(u.OutputTokens),
	)
}

func truncateText(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= maxCols {
		return s
	}
	if maxCols == 1 {
		return "…"
	}
	runes := []rune(s)
	var b strings.Builder
	used := 0
	for _, r := range runes {
		w := lipgloss.Width(string(r))
		if used+w > maxCols-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String() + "…"
}

func indentBlock(text, prefix string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = prefix + line
		}
	}
	return strings.Join(lines, "\n")
}

// composeBar places left and right groups on a full-width surface bar while
// keeping the exact requested terminal width.
func composeBar(left, right string, width int, base lipgloss.Style) string {
	if width <= 0 {
		return base.Render(left + "  " + right)
	}
	innerW := width - 2
	if innerW < 0 {
		innerW = 0
	}
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	gap := innerW - lw - rw
	if gap < 0 {
		gap = 0
	}
	line := surfaceSpace.Render(" ") +
		left +
		surfaceSpace.Render(strings.Repeat(" ", gap)) +
		right +
		surfaceSpace.Render(" ")
	return base.Width(width).MaxWidth(width).Render(line)
}

func (s Styles) modeBadge(mode tools.PermissionMode) string {
	switch mode {
	case tools.ModePlan:
		return s.ModePlanBadge.Render("Mode: " + FormatModeLabel(mode))
	case tools.ModeYOLO:
		return s.ModeYoloBadge.Render("Mode: " + FormatModeLabel(mode))
	case tools.ModeAdmin:
		return s.ModeAdmnBadge.Render("Mode: " + FormatModeLabel(mode))
	default:
		return s.ModeNormBadge.Render("Mode: " + FormatModeLabel(mode))
	}
}

// RenderStatusBar formats the fixed bottom status bar using the classic
// signature. Context is explicitly labeled so the percentage is never mistaken
// for token usage.
func (s Styles) RenderStatusBar(model string, mode tools.PermissionMode, think provider.ThinkingLevel, usedCtx, maxCtx, width int) string {
	return s.RenderStatusBarWithUsage(model, mode, think, usedCtx, maxCtx, usageTotals{}, width)
}

// RenderStatusBarWithUsage formats the bottom status bar with cumulative token
// usage and a labeled context-window indicator. It preserves the model name
// before trading away token breakdown details on narrower terminals.
func (s Styles) RenderStatusBarWithUsage(model string, mode tools.PermissionMode, think provider.ThinkingLevel, usedCtx, maxCtx int, usage usageTotals, width int) string {
	modelName := strings.TrimSpace(model)
	if modelName == "" {
		modelName = "no-model"
	}
	thinkName := FormatThinkLabel(think)
	ctxPct := FormatContextPercent(usedCtx, maxCtx)
	ctxFull := FormatContextUsage(usedCtx, maxCtx)
	total := usage.total()
	tokValue := FormatTokenCount(total)
	sep := s.StatusSep.Render(" │ ")

	ctxStyle := s.StatusContext
	if maxCtx > 0 {
		pctNum := (usedCtx * 100) / maxCtx
		if pctNum >= 85 {
			ctxStyle = s.StatusContextDanger
		} else if pctNum >= 65 {
			ctxStyle = s.StatusContextWarn
		}
	}
	ctxDot := ctxStyle.Render("● ")

	type cfg struct {
		mode      bool
		think     bool
		tokens    bool
		detail    bool
		ctxLabel  string
		tokenLbl  string
		ctxCounts bool
	}

	candidates := []cfg{
		{mode: true, think: true, tokens: true, detail: total > 0, ctxLabel: "Context", tokenLbl: "Tokens", ctxCounts: true},
		{mode: true, think: true, tokens: true, detail: false, ctxLabel: "Context", tokenLbl: "Tokens", ctxCounts: true},
		{mode: true, think: true, tokens: true, detail: false, ctxLabel: "Context", tokenLbl: "Tokens", ctxCounts: false},
		{mode: true, think: false, tokens: true, detail: false, ctxLabel: "Context", tokenLbl: "Tokens", ctxCounts: false},
		{mode: false, think: false, tokens: true, detail: false, ctxLabel: "Context", tokenLbl: "Tokens", ctxCounts: false},
		{mode: false, think: false, tokens: true, detail: false, ctxLabel: "Ctx", tokenLbl: "Tok", ctxCounts: false},
		{mode: false, think: false, tokens: false, detail: false, ctxLabel: "Ctx", tokenLbl: "Tok", ctxCounts: false},
	}

	buildParts := func(modelText string, c cfg) (string, string) {
		leftParts := []string{s.StatusModel.Render(modelText)}
		if c.mode {
			leftParts = append(leftParts, s.modeBadge(mode))
		}
		if c.think {
			leftParts = append(leftParts, s.StatusMuted.Render("Think: "+thinkName))
		}
		rightParts := make([]string, 0, 2)
		ctxVal := ctxPct
		if c.ctxCounts {
			ctxVal = ctxFull
		}
		ctxSeg := ctxDot + s.StatusMuted.Render(c.ctxLabel+" ") + ctxStyle.Render(ctxVal)
		rightParts = append(rightParts, ctxSeg)
		if c.tokens {
			tok := s.StatusMuted.Render(c.tokenLbl+" ") + s.StatusToken.Render(tokValue)
			if c.detail {
				tok += s.StatusTokenDetail.Render(fmt.Sprintf(" (↑%s ↓%s)",
					FormatTokenCount(usage.InputTokens), FormatTokenCount(usage.OutputTokens)))
			}
			rightParts = append(rightParts, tok)
		}
		return strings.Join(leftParts, sep), strings.Join(rightParts, sep)
	}

	fit := func(modelText string, c cfg) (string, bool) {
		left, right := buildParts(modelText, c)
		if width <= 0 {
			return s.StatusBase.Render(left + "  " + right), true
		}
		contentW := lipgloss.Width(left) + 2 + lipgloss.Width(right)
		innerW := width - 2
		if contentW > innerW-1 {
			return "", false
		}
		return composeBar(left, right, width, s.StatusBase), true
	}

	naturalModel := truncateText(modelName, 36)
	if width <= 0 {
		out, _ := fit(naturalModel, candidates[0])
		return out
	}
	// First pass: preserve the model name and try progressively simpler
	// status layouts (drop token breakdown, compact context, then mode/think).
	for _, c := range candidates {
		if out, ok := fit(naturalModel, c); ok {
			return out
		}
	}
	// Second pass: only truncate the model name if every full-name layout is
	// still too wide for the terminal.
	for _, c := range candidates {
		naturalW := lipgloss.Width(naturalModel)
		for mw := naturalW - 1; mw >= 3; mw-- {
			modelText := truncateText(modelName, mw)
			if out, ok := fit(modelText, c); ok {
				return out
			}
		}
	}
	// Extremely narrow terminal fallback: keep only the model and percentage.
	pctPart := ctxDot + s.StatusValue.Render(ctxPct)
	innerW := maxInt(width-2, 1)
	avail := innerW - 1 - lipgloss.Width(pctPart)
	if avail < 1 {
		avail = 1
	}
	return composeBar(s.StatusModel.Render(truncateText(modelName, avail)), pctPart, width, s.StatusBase)
}
