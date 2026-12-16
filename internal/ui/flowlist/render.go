package flowlist

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/planstate"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/theme"
)

// minPreview is the narrowest preview pane worth drawing. Below it the list
// takes the whole screen; Enter still opens the workspace.
const minPreview = 30

// Content draws the flow list, its footer included, within the last
// WindowSizeMsg. The host draws the header above it.
func (m Model) Content() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}
	footer := m.footerLines()
	listWidth, rightWidth, contentHeight := m.layout(len(footer))
	if contentHeight < 1 {
		return strings.Join(fit(footer, m.width, min(len(footer), m.height)), "\n")
	}
	h := contentHeight + 2
	if m.showKeys {
		h := theme.Help(m.styles, m.width-2)
		h.ShowAll = true
		lines := strings.Split(h.View(m.keys()), "\n")
		body := m.styles.Pane(true, m.width, contentHeight+2, m.styles.Emphasis.Render("keys"),
			strings.Join(fit(lines, m.width-2, contentHeight), "\n"))
		rows := append(strings.Split(body, "\n"), footer...)
		return strings.Join(fit(rows, m.width, m.height), "\n")
	}
	left := m.styles.Pane(true, listWidth+2, h, m.styles.Emphasis.Render("flows"),
		strings.Join(fit(m.listLines(listWidth, contentHeight), listWidth, contentHeight), "\n"))
	body := left
	if rightWidth > 0 {
		lines := fit(m.previewLines(rightWidth, contentHeight), rightWidth, contentHeight)
		for i, l := range lines {
			lines[i] = " " + l
		}
		title := m.styles.VDim.Render("preview")
		if m.id != "" {
			title += m.styles.VDim.Render(" · " + oneLine(m.id))
		}
		body = lipgloss.JoinHorizontal(lipgloss.Top, left,
			m.styles.Pane(false, m.width-listWidth-2, h, title, strings.Join(lines, "\n")))
	}
	rows := append(strings.Split(body, "\n"), footer...)
	return strings.Join(fit(rows, m.width, m.height), "\n")
}

// layout is the list's text width, the preview's (0 when none shows) and the
// panes' text height, for a footer of footer lines.
func (m Model) layout(footer int) (listWidth, rightWidth, contentHeight int) {
	listWidth = m.width - 2
	rightWidth = m.previewWidth()
	if rightWidth > 0 {
		listWidth = theme.ListWidth
	}
	// The panes' top and bottom edges take two rows.
	return listWidth, rightWidth, m.height - footer - 2
}

// Panes is the columns [from, to) of the list and preview panes, the preview's empty when none shows,
// and the rows the panes take at the top of Content.
func (m Model) Panes() (list, preview [2]int, rows int) {
	listWidth, rightWidth, contentHeight := m.layout(len(m.footerLines()))
	list = [2]int{0, listWidth + 2}
	if rightWidth > 0 {
		preview = [2]int{listWidth + 2, m.width}
	}
	if contentHeight < 1 {
		return list, preview, 0
	}
	return list, preview, contentHeight + 2
}

// footerLines is the help bar, then the host's note and a list error, each
// on a line of its own. What resuming does is the host's to show: ResumeLine.
func (m Model) footerLines() []string {
	bar := theme.Help(m.styles, m.width-2).View(m.keys())
	rows := []string{"  " + bar}
	if m.ask != "" {
		rows[0] = "  " + m.styles.Emphasis.Render("Delete this plan, its comments and its flow? ") + "y / n"
	}
	if m.note != "" {
		rows = append(rows, "  "+m.styles.Muted.Render(m.note))
	}
	if m.listErr != nil {
		note := "flows unavailable"
		if m.loaded {
			note += " (stale)"
		}
		rows = append(rows, "  "+m.styles.Error.Render(note+": "+oneLine(m.listErr.Error())))
	}
	if m.parentsErr != nil {
		rows = append(rows, "  "+m.styles.Warning.Render("sub-plans unavailable: "+oneLine(m.parentsErr.Error())))
	}
	return rows
}

func (m Model) listLines(width, height int) []string {
	st := m.styles
	var rows []string
	selected, lastGroup, lastPhase := 0, -1, ""
	flows, depth := m.visible()
	counts := make([]int, 4)
	for _, f := range flows {
		counts[group(f)]++
	}
	for _, f := range flows {
		g := group(f)
		if g != lastGroup {
			if lastGroup != -1 {
				rows = append(rows, "")
			}
			rows = append(rows, sectionHeading(st, g, counts[g]))
			lastGroup, lastPhase = g, ""
		}
		// A sub-heading is spelled as the first flow in it spells its phase.
		if p := phase(f); p != "" && !samePhase(p, lastPhase) {
			rows = append(rows, " "+st.Dim.Render(capitalize(oneLine(p))))
			lastPhase = p
		}
		title := oneLine(f.Title)
		if title == "" {
			title = "Untitled plan"
		}
		indent := strings.Repeat("  ", depth[f.ID])
		title = ansi.Truncate(title, max(width-2-len(indent), 1), "…")
		if f.ID == m.id {
			selected = len(rows)
			rows = append(rows, st.Success.Render("▶ ")+indent+st.Emphasis.Render(title))
		} else {
			rows = append(rows, "  "+indent+title)
		}
		var detail []string
		// Only Other's heading does not say the state.
		if g == 3 {
			detail = append(detail, st.VDim.Render(stateText(f)))
		}
		if p := m.parentTitle(f.ID); p != "" {
			detail = append(detail, st.VDim.Render("↳ "+p))
		}
		if s := progressText(f); s != "" {
			detail = append(detail, st.VDim.Render(s))
		} else if f.Task != nil && f.Task.Category != "" {
			detail = append(detail, st.VDim.Render(oneLine(f.Task.Category)))
		}
		if u := unitCount(f.Progress); u != "" {
			detail = append(detail, st.VDim.Render(u))
		}
		if f.Claimed() {
			detail = append(detail, st.VDim.Render("claimed"))
		}
		if !f.UpdatedAt.IsZero() {
			detail = append(detail, st.VDim.Render(ago(f.UpdatedAt)))
		}
		// A flow with no details keeps its blank second row, so the scroll
		// below can count on two rows a flow.
		rows = append(rows, "  "+indent+strings.Join(detail, st.VDim.Render(" · ")))
	}
	if len(rows) == 0 {
		message := []string{"  " + st.Dim.Render("no open flows"), "  " + st.Dim.Render("n starts one")}
		switch {
		case !m.loaded && m.listErr != nil:
			message = []string{"  " + st.Dim.Render("retrying…")}
		case !m.loaded:
			message = []string{"  " + st.Dim.Render("loading flows…")}
		}
		rows = message
	}
	// The rows scroll to keep the selected flow's title and state line in
	// view. A phase sub-heading is above the title, so may scroll off.
	start := max(0, selected+2-height)
	start = min(start, max(len(rows)-height, 0))
	return rows[start:]
}

// sectionHeading is section g's label, coloured by who its flows wait on,
// and how many flows it holds.
func sectionHeading(st theme.Styles, g, n int) string {
	labels := []string{"Needs your review", "With agent", "Not started", "Other"}
	style := st.Emphasis
	switch g {
	case 0:
		style = st.Warning.Bold(true)
	case 1:
		style = st.Brand.Bold(true)
	}
	return style.Render(labels[g]) + "  " + st.VDim.Render(strconv.Itoa(n))
}

// stateText is the state of a flow no heading names, for the Other
// section.
func stateText(f circleci.Flow) string {
	if o := strings.ToLower(oneLine(f.Outcome)); f.Phase == circleci.PhaseEnded && o != "" && o != "merged" {
		return capitalize(o)
	}
	step := planstate.Step(oneLine(f.State))
	if step == "" {
		return "Unknown"
	}
	return capitalize(strings.ToLower(step))
}

// progressText is what the flow is doing now, as factory sums it up, or who
// it waits on when that is its blockers or sub-plans; "" otherwise, so the
// row falls back to its task category.
func progressText(f circleci.Flow) string {
	if f.Progress != nil && oneLine(f.Progress.Summary) != "" {
		return oneLine(f.Progress.Summary)
	}
	switch w := oneLine(f.WaitingOn); w {
	case "blockers", "sub-plans":
		return "waiting on " + w
	}
	return ""
}

// unitCount is "D/N units" for a flow with units; "" when factory serves no
// unit count, or 0.
func unitCount(p *circleci.FlowProgress) string {
	if p == nil || p.Units == nil || *p.Units == 0 {
		return ""
	}
	done := 0
	if p.DoneUnits != nil {
		done = *p.DoneUnits
	}
	return fmt.Sprintf("%d/%d units", done, *p.Units)
}

// ago is how long since t, as the run list says it.
func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// logoRows is the logo's rows, a blank row, and the hint.
var logoRows = strings.Count(theme.Logo, "\n") + 1 + 2

func (m Model) previewLines(width, height int) []string {
	var rows []string
	if m.id == "" {
		if width >= lipgloss.Width(theme.Logo) && height >= logoRows {
			for _, line := range strings.Split(theme.Logo, "\n") {
				rows = append(rows, m.styles.Logo.Render(line))
			}
			rows = append(rows, "")
		}
		return append(rows, m.styles.Dim.Render("Select a flow to preview."))
	}
	// Select may be called between updates. Never display the previous plan's
	// content under the newly selected row while its request is being started.
	if m.previewID != m.id || !m.previewLoaded && m.previewErr == nil {
		return append(rows, m.styles.Dim.Render("Loading preview…"))
	}
	if m.previewErr != nil {
		note := "Preview error"
		if m.previewLoaded {
			note += " (stale)"
		}
		note += ": " + oneLine(m.previewErr.Error())
		rows = append(rows, m.styles.Warning.Render(note))
	}
	// Who the flow waits on comes from the list, not the preview fetch.
	if f, ok := m.selected(); ok && oneLine(f.WaitingOn) != "" {
		rows = append(rows, m.styles.Emphasis.Render("Waiting on "+oneLine(f.WaitingOn)))
		if why := clean(f.WaitingOnWhy); strings.TrimSpace(why) != "" {
			for _, line := range strings.Split(ansi.Hardwrap(why, max(width-2, 1), true), "\n") {
				rows = append(rows, m.styles.Dim.Render(line))
			}
		}
		rows = append(rows, "")
	}
	entry := m.cache[m.id]
	commentsHeading := false
	for _, c := range entry.comments {
		if c.ResolvedAt != nil {
			continue
		}
		if !commentsHeading {
			rows = append(rows, m.styles.Warning.Render("Open comments (not plan text)"))
			commentsHeading = true
		}
		for _, line := range strings.Split(ansi.Hardwrap(clean(c.Body), max(width-2, 1), true), "\n") {
			rows = append(rows, m.styles.Warning.Render("> "+line))
		}
		if c.QuotedText != "" {
			rows = append(rows, m.styles.Dim.Render("  About: "+oneLine(c.QuotedText)))
		}
		rows = append(rows, "")
	}
	rows = append(rows, m.styles.Emphasis.Render("Plan"))
	if m.previewLoaded && noBlocks(entry.structure) {
		return append(rows, m.styles.Dim.Render("No plan text yet."))
	}
	return append(rows, entry.lines...)
}

// previewWidth is the preview pane's width inside its border and leading
// space, as Content draws it, or 0 when the pane is not drawn.
func (m Model) previewWidth() int {
	if m.width-theme.ListWidth-4 < minPreview {
		return 0
	}
	return m.width - theme.ListWidth - 5
}

func oneLine(s string) string { return strings.Join(strings.Fields(clean(s)), " ") }

// capitalize is s with its first letter upper-cased, as the list's
// headings are.
func capitalize(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

func fit(rows []string, width, height int) []string {
	out := make([]string, height)
	for i := range min(len(rows), height) {
		out[i] = ansi.Truncate(rows[i], width, "…")
		// Glamour and lipgloss may append a newline while styling a line.
		out[i] = strings.TrimRight(out[i], "\n")
	}
	return out
}
