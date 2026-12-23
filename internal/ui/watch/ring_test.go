package watch

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/ui/flowlist"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/plan"
)

// TestTheWorkedExampleRing walks a new plan's form, the chat and back, both ways.
func TestTheWorkedExampleRing(t *testing.T) {
	f := &fakePlans{plan: "## 1. Outcome\n\nCache deps.", newID: "plan-1",
		factories: []plan.Factory{{ID: "f-1", OrgID: "org-1", Name: "mobile"}}}
	m := resized(chatModel(t, f, &fakeChat{}, twoFlows...), 140)
	m = openPlanScreen(t, m) // n
	assert.Assert(t, cmp.Contains(screen(m), "New plan"))
	// The Factory box is a stop once the factory list has arrived.
	m = deliver(t, m, workspaceCmd(m.planKey, m.planScreen.Init()))

	keys := func(s string) []tea.KeyPressMsg { // text, a key at a time
		var out []tea.KeyPressMsg
		for _, r := range s {
			out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		return out
	}
	tab, back := tea.KeyPressMsg{Code: tea.KeyTab}, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	one := func(k tea.KeyPressMsg) []tea.KeyPressMsg { return []tea.KeyPressMsg{k} }

	for _, s := range []struct {
		name string
		keys []tea.KeyPressMsg
		chat bool   // the chat has the keyboard afterwards
		hint string // the plan screen's footer tab hint
	}{
		{
			name: "type the title",
			keys: keys("Faster CI"),
			hint: "tab factory",
		},
		{
			name: "tab to Factory",
			keys: one(tab),
			hint: "tab request",
		},
		{
			name: "tab to Request",
			keys: one(tab),
			hint: "tab create",
		},
		{
			name: "type the request",
			keys: keys("Cache deps"),
			hint: "tab create",
		},
		{
			name: "ctrl+o",
			keys: one(ctrlO),
			chat: true,
			hint: "tab create",
		},
		{
			name: "ask the chat",
			keys: keys("which runner?"),
			chat: true,
			hint: "tab create",
		},
		{
			name: "esc",
			keys: one(esc),
			hint: "tab create",
		},
		{
			name: "tab to Create plan",
			keys: one(tab),
			hint: "tab plan",
		},
		{
			name: "tab to Plan",
			keys: one(tab),
			hint: "tab chat",
		},
		{
			name: "tab to the chat",
			keys: one(tab),
			chat: true,
			hint: "tab chat",
		},
		{
			name: "tab wraps to Title",
			keys: one(tab),
			hint: "tab factory",
		},
		{
			name: "shift+tab wraps to the chat",
			keys: one(back),
			chat: true,
			hint: "tab factory",
		},
		{
			name: "shift+tab enters at Plan",
			keys: one(back),
			hint: "tab chat",
		},
		{
			name: "ctrl+x",
			keys: one(ctrlX),
		},
		{
			name: "esc leaves full screen",
			keys: one(esc),
			hint: "tab chat",
		},
		{
			name: "shift+tab to Create plan",
			keys: one(back),
			hint: "tab plan",
		},
		{
			name: "shift+tab to Request",
			keys: one(back),
			hint: "tab create",
		},
	} {
		for _, k := range s.keys {
			m, _ = pressKey(m, k)
		}
		assert.Check(t, cmp.Equal(m.chatFocused, s.chat), "%s: chat focus", s.name)
		if s.hint != "" {
			assert.Check(t, cmp.Contains(screen(m), s.hint), "%s: footer", s.name)
		}
		switch s.name {
		case "tab to Factory":
			assert.Check(t, cmp.Contains(screen(m), "> Org default"), "%s", s.name)
			assert.Check(t, cmp.Contains(screen(m), "mobile"), "%s", s.name)
		case "esc":
			assert.Check(t, cmp.Contains(screen(m), "Faster CI"), "%s: the title was lost", s.name)
			assert.Check(t, cmp.Contains(screen(m), "Cache deps"), "%s: the request was lost", s.name)
		case "tab to Create plan":
			assert.Check(t, cmp.Contains(screen(m), "enter create plan  ·  tab plan"), "%s", s.name)
		case "ctrl+x":
			assert.Check(t, m.screenZoomed(), "%s", s.name)
		case "esc leaves full screen":
			assert.Check(t, !m.screenZoomed(), "%s", s.name)
		}
		// The drafts are unsent, and shown, once typed.
		assert.Check(t, cmp.Equal(m.planScreen.Unsent(), "unsent request"), "%s: unsent", s.name)
		if !m.screenZoomed() {
			if s.hint != "tab chat" { // at the Plan stop, at 140 columns, the Plan tab replaces the form
				assert.Check(t, cmp.Contains(screen(m), "Faster CI"), "%s: the title is not shown", s.name)
			}
			if s.name != "type the title" && s.name != "tab to Factory" && s.name != "tab to Request" {
				assert.Check(t, cmp.Contains(screen(m), "Cache deps"), "%s: the request is not shown", s.name)
			}
		}
		// While the chat has the keyboard, the plan screen draws no focus.
		off, _ := m.planScreen.SetKeyboard(false)
		on, _ := m.planScreen.SetKeyboard(true)
		if m.chatFocused {
			assert.Check(t, cmp.Equal(m.planScreen.Content(), off.Content()), "%s: the screen draws a focus while the chat has the keyboard", s.name)
			assert.Check(t, m.planScreen.Content() != on.Content(), s.name)
		} else {
			assert.Check(t, cmp.Equal(m.planScreen.Content(), on.Content()), s.name)
		}
	}

	// enter on Request creates the plan, and the form leaves the ring.
	m, create := pressKey(m, enter)
	m = deliverThen(t, m, create, 2)
	assert.Check(t, cmp.DeepEqual(f.created, []string{"Faster CI | Cache deps"}))
	assert.Check(t, cmp.Contains(screen(m), "tab plan"), "the Overview has the keyboard")

	// Narrower than 100 columns the chat covers the screen and takes the
	// keyboard; tab does nothing, and esc gives it back to the control it had.
	m = resized(m, 90)
	assert.Assert(t, m.chatShown && m.chatFocused, "the covering chat does not have the keyboard")
	before := screen(m)
	for _, k := range []tea.KeyPressMsg{tab, back} {
		m, _ = pressKey(m, k)
		assert.Check(t, m.chatShown && m.chatFocused, "%s left a covering chat", k.String())
		assert.Check(t, cmp.Equal(screen(m), before), "%s changed the screen", k.String())
	}
	m, _ = pressKey(m, esc)
	assert.Check(t, !m.chatShown && !m.chatFocused)
	assert.Check(t, cmp.Contains(screen(m), "tab plan"), "the Overview does not have the keyboard")
}

// Tab from the chat enters an opened plan at its first control, and
// shift+tab at its last; a plan kept behind Flows keeps its stop.
func TestTabFromTheChatEntersAnExistingPlanAtItsEnds(t *testing.T) {
	f := &fakePlans{plan: "# Retry uploads\n\n## 1. Outcome\n\nRetry transient failures."}
	m := resized(chatModel(t, f, &fakeChat{}, twoFlows...), 140)
	m = openFlow(t, m, "p1", "Retry uploads")
	m = deliver(t, m, workspaceCmd(m.planKey, m.planScreen.Poll()))
	tab, back := tea.KeyPressMsg{Code: tea.KeyTab}, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}

	m = openChat(t, m)
	m, _ = pressKey(m, tab)
	assert.Check(t, !m.chatFocused && strings.Contains(screen(m), "tab plan"), "tab from the chat did not enter at Overview")
	m, _ = pressKey(m, tab)
	m, _ = pressKey(m, tab) // Plan, then the chat
	assert.Check(t, m.chatFocused)
	m, _ = pressKey(m, back)
	assert.Check(t, !m.chatFocused && strings.Contains(screen(m), "tab chat"), "shift+tab from the chat did not enter at Plan")

	// The plan keeps its stop behind Flows.
	m, _ = pressKey(m, tab) // Plan to the chat
	m, _ = pressKey(m, back)
	m, _ = pressKey(m, back) // Overview
	assert.Check(t, cmp.Contains(screen(m), "tab plan"))
	m, _ = pressKey(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	assert.Assert(t, m.flowsOpen)
	next, cmd := m.Update(flowlist.OpenMsg{ID: "p1", Title: "Retry uploads"}) // the kept plan opens with nothing to load
	m = next.(Model)
	if cmd != nil {
		m = deliver(t, m, cmd)
	}
	assert.Assert(t, m.planOpen)
	assert.Check(t, cmp.Contains(screen(m), "tab plan"), "the plan lost its stop behind Flows")
}

// The keyboard goes back to the stop that had it: esc and ctrl+o, ctrl+o
// twice, and a click in the chat and one on the screen.
func TestRestoringTheStopThatHadTheKeyboard(t *testing.T) {
	f := &fakePlans{plan: "## 1. Outcome\n\nCache deps.", newID: "plan-1"}
	m := resized(chatModel(t, f, &fakeChat{}, twoFlows...), 140)
	m = openPlanScreen(t, m)
	m = typeInto(m, "Faster CI")
	m, _ = pressKey(m, enter) // Request
	m = typeInto(m, "Cache deps")
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyTab}) // Create plan
	assert.Assert(t, cmp.Contains(screen(m), "enter create plan"))

	m, _ = pressKey(m, ctrlO)
	assert.Assert(t, m.chatFocused)
	m, _ = pressKey(m, esc)
	assert.Check(t, !m.chatFocused && strings.Contains(screen(m), "enter create plan"), "esc did not return to Create plan")

	m, _ = pressKey(m, ctrlO)
	m, _ = pressKey(m, ctrlO) // hides the chat
	assert.Check(t, !m.chatShown && strings.Contains(screen(m), "enter create plan"), "hiding the chat moved the keyboard")

	m = openChat(t, m)
	edge := m.layout().rule.Min.X
	m = click(t, m, edge+5, 5)
	m = click(t, m, 5, 5)
	assert.Check(t, !m.chatFocused)
	assert.Check(t, cmp.Contains(screen(m), "enter create plan"), "the click moved the screen's focus")
}
