package plan

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

const sampleDiff = `diff --git a/internal/retry/retry.go b/internal/retry/retry.go
index 1111111..2222222 100644
--- a/internal/retry/retry.go
+++ b/internal/retry/retry.go
@@ -12,6 +12,9 @@ func Do(ctx context.Context, f func() error) error {
 	for i := 0; i < max; i++ {
-		return f()
+		if err := f(); err == nil {
+			return nil
+		}
 	}
`

// selectRow presses the Overview's down key until the cursor's row is of kind.
func selectRow(t *testing.T, m Model, kind overviewKind) Model {
	t.Helper()
	assert.Assert(t, cmp.Equal(m.focus, paneOverview))
	for range len(m.overviewRows()) + 1 {
		if r, ok := m.cursorRow(); ok && r.kind == kind {
			return m
		}
		m = drive(t, m, press("down"))
	}
	t.Fatalf("no row of kind %v among %+v", kind, m.overviewRows())
	return m
}

// openDiff selects the Pull request row and presses enter.
func openDiff(t *testing.T, m Model) Model {
	t.Helper()
	m = selectRow(t, m, rowPR)
	return drive(t, m, press("enter"))
}

// diffModel is a screen at the merge step whose diff view is open on text.
func diffModel(t *testing.T, text string) (Model, *fakeStore, *fakePullRequests) {
	t.Helper()
	m, st := planModel(t)
	m = drive(t, m, tea.WindowSizeMsg{Width: 240, Height: 40})
	atMergeStep(st)
	st.FlowV.PR = prURL
	prs := &fakePullRequests{pr: readyPR("a1b2c3d4e5f6"), diff: text}
	m = refreshed(t, m.WithPullRequests(prs))
	return openDiff(t, m), st, prs
}

func stripped(m Model) string { return ansi.Strip(m.Content()) }

func TestOverviewPullRequestRow(t *testing.T) {
	t.Parallel()
	count := func(m Model) (n, at int) {
		at = -1
		for i, r := range m.overviewRows() {
			if r.kind == rowPR {
				n++
				at = i
			}
		}
		return n, at
	}
	t.Run("shown", func(t *testing.T) {
		t.Parallel()
		m, _, _ := mergeModel(t)
		n, at := count(m)
		assert.Check(t, cmp.Equal(n, 1))
		for i, r := range m.overviewRows() {
			if r.kind == rowStage {
				assert.Check(t, i < at, "a stage row after the Pull request row")
			}
		}
		m = selectRow(t, m, rowPR)
		k := m.keys()
		assert.Check(t, k.Open.Enabled())
		assert.Check(t, cmp.Equal(k.Open.Help().Desc, "view diff"))
		assert.Check(t, cmp.Contains(ansi.Strip(m.Content()), "▶ "))
	})
	t.Run("no GitHub", func(t *testing.T) {
		t.Parallel()
		m, st := planModel(t)
		atMergeStep(st)
		st.FlowV.PR = prURL
		m = refreshed(t, m)
		n, _ := count(m)
		assert.Check(t, cmp.Equal(n, 0))
	})
	t.Run("no PR", func(t *testing.T) {
		t.Parallel()
		m, st := planModel(t)
		atMergeStep(st)
		m = refreshed(t, m.WithPullRequests(&fakePullRequests{pr: readyPR("a1b2c3d")}))
		n, _ := count(m)
		assert.Check(t, cmp.Equal(n, 0))
	})
	t.Run("unparseable URL", func(t *testing.T) {
		t.Parallel()
		m, st := planModel(t)
		atMergeStep(st)
		st.FlowV.PR = "https://example.com/nope"
		m = refreshed(t, m.WithPullRequests(&fakePullRequests{unparseable: true}))
		assert.Check(t, cmp.ErrorIs(m.prErr, ErrBadURL))
		n, _ := count(m)
		assert.Check(t, cmp.Equal(n, 0))
	})
}

func TestDiffViewShowsHeaderAndLines(t *testing.T) {
	t.Parallel()
	m, _, _ := diffModel(t, sampleDiff)
	view := stripped(m)
	assert.Check(t, cmp.Contains(view, "#991  main ← factory/add-retries · a1b2c3d"))
	assert.Check(t, !contains(view, "a1b2c3d4"))
	assert.Check(t, cmp.Contains(view, "+        if err := f(); err == nil {"))
	assert.Check(t, cmp.Contains(view, "esc close"))
	assert.Check(t, cmp.Contains(view, "ctrl+s merge PR"))
	assert.Check(t, cmp.Contains(view, "scroll"))
}

func TestDiffViewColours(t *testing.T) {
	t.Parallel()
	m, _, _ := diffModel(t, sampleDiff)
	line := func(sub string) string {
		for _, l := range strings.Split(m.Content(), "\n") {
			if strings.Contains(ansi.Strip(l), sub) {
				return l
			}
		}
		t.Fatalf("no line with %q", sub)
		return ""
	}
	green, red, dim := fgSeq(m.green()), fgSeq(m.red()), fgSeq(m.dim())
	assert.Check(t, cmp.Contains(line("+        if err"), green))
	assert.Check(t, cmp.Contains(line("-        return f()"), red))
	assert.Check(t, cmp.Contains(line("@@ -12,6"), dim))
	for _, sub := range []string{"+++ b/internal", "--- a/internal", "diff --git", "index 1111111"} {
		l := line(sub)
		assert.Check(t, cmp.Contains(l, dim), sub)
		assert.Check(t, !contains(l, green) && !contains(l, red), sub)
	}
	assert.Check(t, !contains(line("for i := 0"), "\x1b["), "a context line carries a colour")
}

func numberedDiff(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf(" ctx %03d", i)
	}
	return strings.Join(lines, "\n")
}

func diffBodyLines(m Model) []string {
	lines := strings.Split(stripped(m), "\n")
	return lines[diffRows : diffRows+m.diffHeight()]
}

func TestDiffViewScroll(t *testing.T) {
	t.Parallel()
	m, _, _ := diffModel(t, numberedDiff(200))
	h := m.diffHeight()
	assert.Assert(t, h > 10)
	first := func(m Model) string { return strings.TrimRight(diffBodyLines(m)[0], " ") }
	maxTop := 200 - h

	assert.Check(t, cmp.Equal(first(m), " ctx 000"))
	m = drive(t, m, press("up"))
	assert.Check(t, cmp.Equal(first(m), " ctx 000"), "clamps at the top")
	m = drive(t, m, press("j"))
	assert.Check(t, cmp.Equal(first(m), " ctx 001"))
	m = drive(t, m, press("k"))
	assert.Check(t, cmp.Equal(first(m), " ctx 000"))
	m = drive(t, m, press("down"))
	assert.Check(t, cmp.Equal(first(m), " ctx 001"))
	m = drive(t, m, press("pgdown"))
	assert.Check(t, cmp.Equal(first(m), fmt.Sprintf(" ctx %03d", 1+h)))
	m = drive(t, m, press("pgup"))
	assert.Check(t, cmp.Equal(first(m), " ctx 001"))
	m = drive(t, m, press("ctrl+d"))
	assert.Check(t, cmp.Equal(first(m), fmt.Sprintf(" ctx %03d", 1+h/2)))
	m = drive(t, m, press("ctrl+u"))
	assert.Check(t, cmp.Equal(first(m), " ctx 001"))
	m = drive(t, m, press("G"))
	assert.Check(t, cmp.Equal(first(m), fmt.Sprintf(" ctx %03d", maxTop)))
	assert.Check(t, cmp.Equal(strings.TrimRight(diffBodyLines(m)[h-1], " "), " ctx 199"))
	m = drive(t, m, press("j"))
	m = drive(t, m, press("pgdown"))
	assert.Check(t, cmp.Equal(first(m), fmt.Sprintf(" ctx %03d", maxTop)), "clamps at the bottom")
	m = drive(t, m, press("g"))
	assert.Check(t, cmp.Equal(first(m), " ctx 000"))

	t.Run("wide line", func(t *testing.T) {
		t.Parallel()
		text := numberedDiff(100) + "\n+" + strings.Repeat("\tx", 200) + "\n ctx last"
		m, _, _ := diffModel(t, text)
		assert.Check(t, cmp.Equal(strings.Count(m.Content(), "\n")+1, m.height))
		m = drive(t, m, press("G"))
		assert.Check(t, cmp.Equal(strings.Count(m.Content(), "\n")+1, m.height))
		h := m.diffHeight()
		assert.Check(t, cmp.Equal(strings.TrimRight(diffBodyLines(m)[h-1], " "), " ctx last"))
		for _, l := range strings.Split(stripped(m), "\n") {
			assert.Check(t, ansi.StringWidth(l) <= m.width)
		}
	})
}

func TestDiffViewEscCloses(t *testing.T) {
	t.Parallel()
	for _, k := range []string{"esc", "q"} {
		m, _, _ := diffModel(t, sampleDiff)
		assert.Assert(t, m.diff != nil)
		m = drive(t, m, press(k))
		assert.Check(t, m.diff == nil, k)
		view := stripped(m)
		assert.Check(t, cmp.Contains(view, "PULL REQUEST"), k)
		assert.Check(t, !contains(view, "#991  main ←"), k)
	}
}

func TestDiffViewTooLarge(t *testing.T) {
	t.Parallel()
	m, st := planModel(t)
	atMergeStep(st)
	st.FlowV.PR = prURL
	prs := &fakePullRequests{pr: readyPR("a1b2c3d"), diffErr: ErrDiffTooLarge}
	m = refreshed(t, m.WithPullRequests(prs))
	m = openDiff(t, m)
	assert.Check(t, cmp.Contains(stripped(m), "GitHub will not send a diff this large; open https://github.com/o/r/pull/991"))
	m = drive(t, m, press("esc"))
	assert.Check(t, m.diff == nil)
	assert.Check(t, cmp.Contains(stripped(m), "PULL REQUEST"))
}

func TestDiffViewError(t *testing.T) {
	t.Parallel()
	m, st := planModel(t)
	atMergeStep(st)
	st.FlowV.PR = prURL
	prs := &fakePullRequests{pr: readyPR("a1b2c3d"), diffErr: errors.New("HTTP 403")}
	m = refreshed(t, m.WithPullRequests(prs))
	m = openDiff(t, m)
	view := stripped(m)
	assert.Check(t, cmp.Contains(view, "HTTP 403"))
	assert.Check(t, cmp.Contains(view, prURL))
	m = drive(t, m, press("esc"))
	assert.Check(t, m.diff == nil)
}

// blockedDiff is a screen at the merge step, its PR read, and a Diff that
// waits for the returned release.
func blockedDiff(t *testing.T) (Model, *fakePullRequests, func()) {
	t.Helper()
	m, _, prs := mergeModel(t)
	block := make(chan struct{})
	prs.mu.Lock()
	prs.diffBlock, prs.diff = block, sampleDiff
	prs.mu.Unlock()
	return selectRow(t, quiet(m), rowPR), prs, func() { close(block) }
}

func runAsync(t *testing.T, cmd tea.Cmd) func() []tea.Msg {
	t.Helper()
	done := make(chan []tea.Msg, 1)
	go func() { done <- run(t, cmd) }()
	return func() []tea.Msg {
		select {
		case msgs := <-done:
			return msgs
		case <-time.After(cmdWait):
			t.Fatal("the command did not finish")
			return nil
		}
	}
}

func TestDiffViewLoading(t *testing.T) {
	t.Parallel()
	t.Run("until released", func(t *testing.T) {
		t.Parallel()
		m, _, release := blockedDiff(t)
		m, cmd := m.Update(press("enter"))
		wait := runAsync(t, cmd)
		assert.Check(t, cmp.Contains(stripped(m), "loading diff…"))
		release()
		for _, msg := range wait() {
			m = drive(t, m, msg)
		}
		view := stripped(m)
		assert.Check(t, !contains(view, "loading diff…"))
		assert.Check(t, cmp.Contains(view, "+        if err := f(); err == nil {"))
	})
	t.Run("closed meanwhile", func(t *testing.T) {
		t.Parallel()
		m, _, release := blockedDiff(t)
		m, cmd := m.Update(press("enter"))
		wait := runAsync(t, cmd)
		m = drive(t, m, press("esc"))
		release()
		for _, msg := range wait() {
			m = drive(t, m, msg)
		}
		assert.Check(t, m.diff == nil)
		assert.Check(t, cmp.Contains(stripped(m), "PULL REQUEST"))
	})
}

func TestDiffViewMergeUsesDiffSHA(t *testing.T) {
	t.Parallel()
	m, _, prs := mergeModel(t)
	prs.mu.Lock()
	prs.diff = sampleDiff
	prs.mu.Unlock()
	m = openDiff(t, m)
	assert.Check(t, cmp.Contains(stripped(m), "· a1b2c3d"))

	prs.setPR(readyPR("d4e5f6a"))
	before := prs.fetchCount()
	m = polls(t, m, 6)
	assert.Assert(t, prs.fetchCount() > before, "no background fetch landed")
	assert.Check(t, cmp.Equal(m.pr.HeadSHA, "d4e5f6a"))
	view := stripped(m)
	assert.Check(t, cmp.Contains(view, "· a1b2c3d"))
	assert.Check(t, !contains(view, "d4e5f6a"))

	m = drive(t, m, press("ctrl+s"))
	assert.Check(t, cmp.Len(prs.mergeCalls(), 0))
	view = stripped(m)
	assert.Check(t, cmp.Contains(view, changedText))
	assert.Check(t, cmp.Equal(prs.diffCount(), 2))
	assert.Check(t, cmp.Contains(view, "· d4e5f6a"))

	m = drive(t, m, press("ctrl+s"))
	merges := prs.mergeCalls()
	assert.Assert(t, cmp.Len(merges, 1))
	assert.Check(t, cmp.Equal(merges[0].HeadSHA, "d4e5f6a"))
	assert.Check(t, m.diff == nil)
}

func TestDiffViewMergeHappyPath(t *testing.T) {
	t.Parallel()
	m, _, prs := diffModel(t, sampleDiff)
	m = drive(t, m, press("ctrl+s"))
	merges := prs.mergeCalls()
	assert.Assert(t, cmp.Len(merges, 1))
	assert.Check(t, cmp.Equal(merges[0].HeadSHA, "a1b2c3d4e5f6"))
	assert.Check(t, m.diff == nil)
	assert.Check(t, cmp.Contains(stripped(m), "merged — waiting for factory to close the plan"))
}
