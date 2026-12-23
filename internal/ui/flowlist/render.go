package flowlist

import (
	"fmt"
	"image"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/planstate"
	"github.com/CircleCI-Public/chunk-cli/internal/ui"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/theme"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/zoom"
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
	if m.zoomed {
		view := m.zoomView.View()
		if zoom.Rows(m.height) > 0 {
			view += "\n" + zoom.Hint(m.styles, m.width)
		}
		return view
	}
	footer := m.footerLines()
	list, preview := m.layout(len(footer))
	if list.Empty() {
		return strings.Join(fit(footer, m.width, min(len(footer), m.height)), "\n")
	}
	textW, textH := list.Dx()-2, list.Dy()-2
	if m.showKeys {
		h := theme.Help(m.styles, m.width-2)
		h.ShowAll = true
		lines := strings.Split(h.View(m.keys()), "\n")
		body := m.styles.Pane(!m.away, list.Dx(), list.Dy(), m.styles.Emphasis.Render("keys"),
			strings.Join(fit(lines, textW, textH), "\n"))
		rows := append(strings.Split(body, "\n"), footer...)
		return strings.Join(fit(rows, m.width, m.height), "\n")
	}
	left := m.styles.Pane(!m.away, list.Dx(), list.Dy(), m.styles.Emphasis.Render("flows"),
		strings.Join(fit(m.listLines(textW, textH), textW, textH), "\n"))
	body := left
	if !preview.Empty() {
		// The preview's text is inside its border and a leading space.
		w, h := preview.Dx()-3, preview.Dy()-2
		lines := fit(m.previewLines(w, h), w, h)
		for i, l := range lines {
			lines[i] = " " + l
		}
		title := m.styles.VDim.Render("preview")
		if m.id != "" {
			title += m.styles.VDim.Render(" · " + oneLine(m.id))
		}
		body = lipgloss.JoinHorizontal(lipgloss.Top, left,
			m.styles.Pane(false, preview.Dx(), preview.Dy(), title, strings.Join(lines, "\n")))
	}
	rows := append(strings.Split(body, "\n"), footer...)
	return strings.Join(fit(rows, m.width, m.height), "\n")
}

// layout is where Content draws the list and preview panes, borders
// included, in the flow list's own cells, for a footer of footer lines. A
// pane that does not show is empty: both are, with no row for content;
// the preview is, when too narrow; and the keys view is one pane, list.
func (m Model) layout(footer int) (list, preview image.Rectangle) {
	// The panes' top and bottom edges take two rows.
	h := m.height - footer
	if h < 3 || m.width < 1 {
		return image.Rectangle{}, image.Rectangle{}
	}
	if m.showKeys || m.previewWidth() == 0 {
		return image.Rect(0, 0, m.width, h), image.Rectangle{}
	}
	left := theme.ListWidth + 2
	return image.Rect(0, 0, left, h), image.Rect(left, 0, m.width, h)
}

// Panes is the rectangles of the list and preview panes in the flow list's
// own cells, as Content draws them; the keys view's one pane is the list and
// the preview is empty.
func (m Model) Panes() (list, preview image.Rectangle) {
	return m.layout(len(m.footerLines()))
}

// footerLines is the help bar, then each line of the host's note, then a list error, each
// on a row of its own. What resuming does is the host's to show: ResumeLine.
func (m Model) footerLines() []string {
	bar := theme.Help(m.styles, m.width-2).View(m.keys())
	rows := []string{"  " + bar}
	if m.ask != "" {
		rows[0] = "  " + m.styles.Emphasis.Render("Delete this plan, its comments and its flow? ") + ui.ConfirmHint(false)
	}
	if m.note != "" {
		for _, line := range strings.Split(m.note, "\n") {
			rows = append(rows, "  "+m.styles.Muted.Render(line))
		}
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
