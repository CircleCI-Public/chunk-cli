package watch

import (
	"context"
	"fmt"
	"image"
	"reflect"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/chunkd"
	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/chat"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/flowlist"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/plan"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/textsel"
)

var (
	ctrlO = tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl}
	esc   = tea.KeyPressMsg{Code: tea.KeyEscape}
	enter = tea.KeyPressMsg{Code: tea.KeyEnter}
)

// fakeChat stands in for the daemon's chat session: it records what
// is sent, with its context, and each send shows in the conversation.
type fakeChat struct {
	mu      sync.Mutex
	sent    [][2]string
	afters  []int
	entries []chat.Entry
}

func (f *fakeChat) send(_ context.Context, text, context string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, [2]string{text, context})
	f.entries = append(f.entries, chat.Entry{Message: text})
	return nil
}

func (f *fakeChat) poll(_ context.Context, after int) (chat.Update, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.afters = append(f.afters, after)
	after = min(after, len(f.entries))
	return chat.Update{LogID: "log-1", Next: len(f.entries), Entries: append([]chat.Entry(nil), f.entries[after:]...)}, nil
}

// calls is how many sends and polls there have been.
func (f *fakeChat) calls() (sends, polls int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent), len(f.afters)
}

func (f *fakeChat) lastContext(t *testing.T) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	assert.Assert(t, len(f.sent) > 0, "nothing was sent")
	return f.sent[len(f.sent)-1][1]
}

// chatModel is a dashboard opened in /src/chunk-cli on a list of
// flows, whose ctrl+o opens a chat with c, read from the list.
func chatModel(t *testing.T, p *fakePlans, c *fakeChat, flows ...circleci.Flow) Model {
	t.Helper()
	m := New().WithConnection(chunkd.Connection{}).
		WithPlans(t.Context(), "/src/chunk-cli", p.planner).WithFlowList(flowList(t, flows...)).
		WithChat(func() chat.Model { return chat.New(t.Context(), c.send, c.poll) })
	m = sized(m)
	if len(flows) > 0 {
		m = deliverThen(t, m, m.flows.Init(), 1)
	}
	return m
}

// openFlow opens flow id's screen, as enter on the list does.
func openFlow(t *testing.T, m Model, id, title string) Model {
	t.Helper()
	next, cmd := m.Update(flowlist.OpenMsg{ID: id, Title: title})
	return deliver(t, next.(Model), cmd)
}

// openChat presses ctrl+o and delivers the first poll.
func openChat(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := pressKey(m, ctrlO)
	assert.Assert(t, m.chatShown && m.chatFocused, "ctrl+o did not show the chat with the keyboard")
	if cmd == nil {
		return m
	}
	return deliver(t, m, cmd)
}

// resized is m after the terminal reports w columns and 40 rows.
func resized(m Model, w int) Model {
	next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: 40})
	return next.(Model)
}

// assertRuleAt checks every one of the screen's 40 rows has the sidebar's
// rule at display column col.
func assertRuleAt(t *testing.T, m Model, col int) {
	t.Helper()
	rows := strings.Split(screen(m), "\n")
	assert.Assert(t, cmp.Len(rows, 40))
	for i, row := range rows {
		assert.Check(t, cmp.Equal(ansi.Cut(row, col, col+1), "│"), "row %d: %q", i, row)
	}
}

// ruleRows is how many of the screen's rows have a rule at column col.
func ruleRows(m Model, col int) int {
	n := 0
	for _, row := range strings.Split(screen(m), "\n") {
		if ansi.Cut(row, col, col+1) == "│" {
			n++
		}
	}
	return n
}

// say sends text from the open chat.
func say(t *testing.T, m Model, text string) Model {
	t.Helper()
	m = typeInto(m, text)
	m, cmd := pressKey(m, enter)
	return deliver(t, m, cmd)
}

var twoFlows = []circleci.Flow{
	{ID: "a1", Title: "Alpha", State: "Review - Human"},
	{ID: "b2", Title: "Retry\nuploads", State: "refine-proposal"},
}

func TestCtrlOShowsAndHidesTheChatOnEachScreen(t *testing.T) {
	t.Run("Flows", func(t *testing.T) {
		m := chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...)
		m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyDown})
		before := screen(m)
		assert.Assert(t, cmp.Contains(before, "▶ Retry uploads"))

		m = openChat(t, m)
		assert.Check(t, cmp.Contains(screen(m), "▶ Retry uploads"))
		assert.Check(t, cmp.Contains(screen(m), "chat · "))
		assert.Check(t, cmp.Equal(m.View().WindowTitle, "chunk — flows"))
		m, _ = pressKey(m, esc)
		assert.Check(t, m.chatShown, "esc hid the chat beside the screen")
		assert.Check(t, cmp.Equal(m.View().WindowTitle, "chunk — flows"))

		m, _ = pressKey(m, ctrlO)
		assert.Check(t, m.chatShown && m.chatFocused)
		m, _ = pressKey(m, ctrlO)
		assert.Check(t, !m.chatShown && !m.chatFocused && m.flowsOpen)
		assert.Check(t, cmp.Equal(screen(m), before))
	})
	t.Run("a plan screen", func(t *testing.T) {
		m := chatModel(t, &fakePlans{plan: "# Retry uploads"}, &fakeChat{})
		m = openFlow(t, m, "p1", "Retry uploads")
		key := m.planKey
		before := screen(m)

		m = openChat(t, m)
		assert.Check(t, cmp.Contains(screen(m), "chat · "))
		m, _ = pressKey(m, ctrlO)
		assert.Check(t, !m.chatShown && m.planOpen)
		assert.Check(t, cmp.Equal(m.planKey, key))
		assert.Check(t, cmp.Equal(screen(m), before))
	})
}

func TestTheChatSitsBesideTheScreen(t *testing.T) {
	m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
	m, _ = pressKey(m, esc)
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyDown})
	assertRuleAt(t, m, 73)
	var left, right strings.Builder
	for _, row := range strings.Split(screen(m), "\n") {
		left.WriteString(ansi.Cut(row, 0, 73) + "\n")
		right.WriteString(ansi.Cut(row, 74, 110) + "\n")
	}
	assert.Check(t, cmp.Contains(left.String(), "▶ Retry uploads"))
	assert.Check(t, cmp.Contains(right.String(), "chat · Flows"))

	m = resized(m, 100)
	assertRuleAt(t, m, 63)
}

// G on Flows selects the last flow, as it does on every list.
func TestGGoesToTheLastFlow(t *testing.T) {
	m := chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...)
	assert.Assert(t, cmp.Contains(screen(m), "▶ Alpha"))
	m, _ = pressKey(m, tea.KeyPressMsg{Code: 'G', Text: "G"})
	assert.Check(t, cmp.Contains(screen(m), "▶ Retry uploads"))
	assert.Check(t, !strings.Contains(screen(m), "▶ Alpha"))
}

func TestEscGivesTheScreenTheKeyboardAndLeavesTheChat(t *testing.T) {
	m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
	m, _ = pressKey(m, esc)
	assert.Check(t, m.chatShown && !m.chatFocused)
	assert.Check(t, cmp.Contains(screen(m), "chat · "))

	assert.Check(t, !strings.Contains(screen(m), "▶ Retry uploads"))
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyDown})
	assert.Check(t, cmp.Contains(screen(m), "▶ Retry uploads"), "↓ did not reach the flow list")

	m, _ = pressKey(m, ctrlO)
	assert.Check(t, m.chatShown && m.chatFocused)
	m = typeInto(m, "qn")
	assert.Check(t, cmp.Contains(screen(m), "qn"), "the letters were not typed into the chat:\n%s", screen(m))

	m, _ = pressKey(m, ctrlO)
	assert.Check(t, !m.chatShown && !m.chatFocused)
}

// Esc, ctrl+o and a click give the keyboard back to the control that had it.
func TestEscRestoresThePlanControlThatHadTheKeyboard(t *testing.T) {
	f := &fakePlans{plan: "# Retry uploads\n\n## 1. Outcome\n\nRetry transient failures.\n\n## 2. Design\n\nBackoff."}
	m := chatModel(t, f, &fakeChat{})
	m = openFlow(t, m, "p1", "Retry uploads")
	m = deliver(t, m, workspaceCmd(m.planKey, m.planScreen.Poll()))
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyTab}) // Plan to Overview
	m, _ = pressKey(m, ctrlO)
	assert.Assert(t, m.chatFocused)
	m = typeInto(m, "draft")
	m, _ = pressKey(m, esc)
	assert.Assert(t, !m.chatFocused)
	before := screen(m)
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyDown})
	assert.Check(t, screen(m) != before, "down did not move the plan's highlight")
	m, _ = pressKey(m, ctrlO)
	assert.Check(t, m.chatFocused)
	assert.Check(t, cmp.Contains(screen(m), "draft"), "the chat's draft was lost")
}

func TestChatHeaderNamesThePlace(t *testing.T) {
	m := chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...)
	m = openChat(t, m)
	assert.Check(t, cmp.Contains(screen(m), "chat · Flows"))
	m, _ = pressKey(m, esc)

	// The place follows the screen beside the chat, without reopening it.
	m = openFlow(t, m, "p1", "Retry uploads")
	assert.Check(t, cmp.Contains(screen(m), "chat · Retry uploads"))
	m, _ = pressKey(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	assert.Check(t, m.flowsOpen)
	assert.Check(t, cmp.Contains(screen(m), "chat · Flows"))
}

func TestANarrowTerminalCoversTheScreenWithTheChat(t *testing.T) {
	t.Run("covering", func(t *testing.T) {
		m := resized(chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...), 90)
		m = openChat(t, m)
		assert.Check(t, cmp.Contains(screen(m), "chat · Flows"))
		assert.Check(t, !strings.Contains(screen(m), "Retry uploads"), screen(m))
		assert.Check(t, cmp.Equal(m.View().WindowTitle, "chunk — chat"))
		m, _ = pressKey(m, esc)
		assert.Check(t, !m.chatShown && !m.chatFocused)
	})
	t.Run("covering a new plan: esc gives Request back", func(t *testing.T) {
		m := resized(chatModel(t, &fakePlans{newID: "plan-1"}, &fakeChat{}, twoFlows...), 90)
		m = openPlanScreen(t, m)
		m = typeInto(m, "Faster CI")
		m, _ = pressKey(m, enter)
		m = typeInto(m, "Cache deps")
		m = openChat(t, m)
		before := screen(m)
		for _, k := range []tea.KeyPressMsg{{Code: tea.KeyTab}, {Code: tea.KeyTab, Mod: tea.ModShift}} {
			m, _ = pressKey(m, k)
			assert.Check(t, m.chatShown && m.chatFocused, "%s left a covering chat", k.String())
			assert.Check(t, cmp.Equal(screen(m), before), "%s changed the screen", k.String())
		}
		m, _ = pressKey(m, esc)
		assert.Check(t, !m.chatShown)
		m = typeInto(m, "!")
		assert.Check(t, cmp.Contains(screen(m), "Cache deps!"))
		assert.Check(t, cmp.Contains(screen(m), "Faster CI"))
	})
	t.Run("covering, the mouse", func(t *testing.T) {
		m := openChat(t, resized(chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...), 90))
		next, _ := m.Update(tea.MouseClickMsg{X: 0, Y: 5, Button: tea.MouseLeft})
		m = next.(Model)
		assert.Check(t, m.chatFocused)
		assert.Check(t, cmp.Equal(m.drag, dragChat))
	})
	t.Run("resized across the threshold", func(t *testing.T) {
		m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
		m, _ = pressKey(m, esc)
		assert.Assert(t, !m.chatFocused)
		m = resized(m, 90)
		assert.Check(t, m.chatShown && m.chatFocused, "the chat covers the screen without the keyboard")
		m = resized(m, 110)
		assert.Check(t, m.chatShown && m.chatFocused)
		assertRuleAt(t, m, 73)
	})
	for _, tc := range []struct {
		width   int
		beside  bool
		ruleCol int
	}{
		{
			width: 99,
		},
		{
			width:   100,
			beside:  true,
			ruleCol: 63,
		},
	} {
		t.Run(fmt.Sprintf("%d wide", tc.width), func(t *testing.T) {
			m := resized(chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...), tc.width)
			m = openChat(t, m)
			assert.Check(t, cmp.Contains(screen(m), "chat · Flows"))
			if !tc.beside {
				assert.Check(t, !strings.Contains(screen(m), "▶ Alpha"), screen(m))
				assert.Check(t, ruleRows(m, 63) < 40, "a rule beside a chat that covers the screen")
				return
			}
			assertRuleAt(t, m, tc.ruleCol)
			assert.Check(t, cmp.Contains(screen(m), "▶ Alpha"))
		})
	}
}

func TestChatContextFromEachScreen(t *testing.T) {
	t.Run("a plan screen", func(t *testing.T) {
		c := &fakeChat{}
		m := chatModel(t, &fakePlans{plan: "# Title"}, c)
		m = openFlow(t, m, "p1", "Title")

		// Before the screen has polled, it has no flow to tell.
		m = say(t, openChat(t, m), "hi")
		assert.Check(t, cmp.Equal(c.lastContext(t), "[plan] p1 Title"))
		m, _ = pressKey(m, esc)

		// A status read while the chat shows is in its next message.
		m = deliver(t, m, workspaceCmd(m.planKey, m.planScreen.Poll()))
		flow := m.planScreen.FlowText()
		assert.Assert(t, flow != "", "the poll read no flow")
		m, _ = pressKey(m, ctrlO)
		assert.Assert(t, m.chatFocused)
		m = say(t, m, "hi")
		assert.Check(t, cmp.Equal(c.lastContext(t), "[plan] p1 Title\n[flow] "+flow))
	})
	t.Run("Flows", func(t *testing.T) {
		c := &fakeChat{}
		m := chatModel(t, &fakePlans{}, c, twoFlows...)
		say(t, openChat(t, m), "hi")
		assert.Check(t, cmp.Equal(c.lastContext(t), "[flows]\na1 Review - Human Alpha\nb2 refine-proposal Retry uploads"))
	})
	t.Run("Flows with none read", func(t *testing.T) {
		c := &fakeChat{}
		m := chatModel(t, &fakePlans{}, c)
		say(t, openChat(t, m), "hi")
		assert.Check(t, cmp.Equal(c.lastContext(t), ""))
	})
	t.Run("a new plan's screen", func(t *testing.T) {
		c := &fakeChat{}
		m := openPlanScreen(t, chatModel(t, &fakePlans{}, c))
		assert.Assert(t, m.planOpen && m.planScreen.ID() == "")
		m = openChat(t, m)
		assert.Check(t, cmp.Contains(screen(m), "chat · New plan"))
		say(t, m, "hi")
		assert.Check(t, cmp.Equal(c.lastContext(t), ""))
	})
}

func TestCtrlOKeepsWhatIsBeingTyped(t *testing.T) {
	p := &fakePlans{plan: "# Retry uploads\n\n## 1. Outcome\n\nRetry transient failures."}
	m := chatModel(t, p, &fakeChat{})
	m = openFlow(t, m, "p1", "Retry uploads")
	m = deliver(t, m, workspaceCmd(m.planKey, m.planScreen.Poll()))
	m, _ = pressKey(m, tea.KeyPressMsg{Code: 'c', Text: "c"})
	m = typeInto(m, "half a comment")
	before := screen(m)
	assert.Assert(t, cmp.Contains(before, "half a comment"))

	m = openChat(t, m)
	m = typeInto(m, "a question")
	m, _ = pressKey(m, ctrlO)
	assert.Check(t, !m.chatShown && m.planOpen)
	assert.Check(t, cmp.Equal(screen(m), before))
	assert.Check(t, cmp.Equal(m.planScreen.Unsent(), "1 unsent comment"))
	assert.Check(t, len(p.created) == 0 && !p.sent, "the chat reached the plan")
}

func TestOpenChatTakesTheKeyboard(t *testing.T) {
	m := chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...)
	m = openChat(t, m)
	for _, k := range []tea.KeyPressMsg{
		{Code: 'q', Text: "q"}, {Code: 'p', Mod: tea.ModCtrl}, {Code: 'n', Text: "n"},
	} {
		m, _ = pressKey(m, k)
		assert.Check(t, m.chatShown && m.chatFocused, "%s took the keyboard from the chat", k.String())
		assert.Check(t, m.flowsOpen && !m.planOpen && !m.planOpening && !m.HasPlan(), "%s left Flows", k.String())
	}
	assert.Check(t, cmp.Contains(screen(m), "qn"), "the letters were not typed into the chat:\n%s", screen(m))

	_, cmd := pressKey(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	assert.Assert(t, cmd != nil, "ctrl+c did nothing")
	_, quits := cmd().(tea.QuitMsg)
	assert.Check(t, quits, "ctrl+c did not quit")

	// Tab leaves a chat that sits beside the screen, for the list, and back.
	m = openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
	m = typeInto(m, "draft")
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyTab})
	assert.Check(t, m.chatShown && !m.chatFocused, "tab did not leave the chat")
	assert.Check(t, m.flowsOpen && !m.planOpen, "tab left Flows")
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyTab})
	assert.Check(t, m.chatFocused, "tab from the list did not reach the chat")
	assert.Check(t, cmp.Contains(screen(m), "draft"), "the chat's draft was lost")
	m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	assert.Check(t, !m.chatFocused, "shift+tab did not leave the chat")

	// A chat that covers the screen is the only control: tab does nothing.
	m = openChat(t, resized(chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...), 90))
	m = typeInto(m, "draft")
	for _, k := range []tea.KeyPressMsg{{Code: tea.KeyTab}, {Code: tea.KeyTab, Mod: tea.ModShift}} {
		m, _ = pressKey(m, k)
		assert.Check(t, m.chatShown && m.chatFocused, "%s took the keyboard from a covering chat", k.String())
		assert.Check(t, cmp.Contains(screen(m), "draft"), "%s changed the draft", k.String())
		assert.Check(t, cmp.Equal(strings.Count(screen(m), "draft"), 1))
	}
}

// shownChat is a dashboard whose chat with c was just shown, with its first
// poll delivered, and what the chat asked for next.
func shownChat(t *testing.T, c *fakeChat) (Model, []tea.Cmd) {
	t.Helper()
	m := chatModel(t, &fakePlans{}, c)
	_, polls := c.calls()
	assert.Assert(t, cmp.Equal(polls, 0), "polled before it was shown")

	m, open := pressKey(m, ctrlO)
	batch, ok := open().(tea.BatchMsg)
	assert.Assert(t, ok)
	var follows []tea.Cmd
	for _, cmd := range batch {
		next, follow := m.Update(cmd())
		m = next.(Model)
		follows = append(follows, follow)
	}
	_, polls = c.calls()
	assert.Assert(t, cmp.Equal(polls, 1))
	return m, follows
}

func TestChatPollsOnlyWhileShown(t *testing.T) {
	t.Run("hidden", func(t *testing.T) {
		c := &fakeChat{}
		m, follows := shownChat(t, c)
		m, _ = pressKey(m, ctrlO)
		assert.Assert(t, !m.chatShown)
		// The ticks the shown chat asked for arrive after it was hidden.
		for _, follow := range follows {
			if follow == nil {
				continue
			}
			next, cmd := m.Update(follow())
			m = next.(Model)
			assert.Check(t, cmd == nil, "a stale tick did something")
		}
		_, polls := c.calls()
		assert.Check(t, cmp.Equal(polls, 1), "it polled while hidden")
	})
	t.Run("beside the screen without the keyboard", func(t *testing.T) {
		c := &fakeChat{}
		m, follows := shownChat(t, c)
		m, _ = pressKey(m, esc)
		assert.Assert(t, m.chatShown && !m.chatFocused)
		for _, follow := range follows {
			if follow == nil {
				continue
			}
			next, cmd := m.Update(follow())
			m = next.(Model)
			if cmd != nil {
				m = deliver(t, m, cmd)
			}
		}
		_, polls := c.calls()
		assert.Check(t, polls > 1, "an unfocused sidebar stopped polling")
	})
}

// withUnsentComment is a dashboard on plan p1's screen, with a comment
// typed and not sent.
func withUnsentComment(t *testing.T, c *fakeChat) Model {
	t.Helper()
	p := &fakePlans{plan: "# Retry uploads\n\n## 1. Outcome\n\nRetry transient failures."}
	m := chatModel(t, p, c)
	m = openFlow(t, m, "p1", "Retry uploads")
	m = deliver(t, m, workspaceCmd(m.planKey, m.planScreen.Poll()))
	m, _ = pressKey(m, tea.KeyPressMsg{Code: 'c', Text: "c"})
	m = typeInto(m, "half a comment")
	assert.Assert(t, cmp.Equal(m.planScreen.Unsent(), "1 unsent comment"))
	return m
}

func TestQuittingLeavesTheChatRunning(t *testing.T) {
	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	t.Run("with unsent input", func(t *testing.T) {
		m := openChat(t, withUnsentComment(t, &fakeChat{}))
		m, _ = pressKey(m, ctrlC)
		assert.Check(t, m.confirmPlanQuit && m.flowsOpen && m.chatShown && !m.chatFocused)
		assert.Check(t, cmp.Contains(screen(m), "Unsent input"))
	})
	t.Run("with unsent input, narrow", func(t *testing.T) {
		m := openChat(t, resized(withUnsentComment(t, &fakeChat{}), 90))
		m, _ = pressKey(m, ctrlC)
		assert.Check(t, !m.chatShown && m.confirmPlanQuit && m.flowsOpen)
		assert.Check(t, cmp.Contains(screen(m), "Unsent input"))
		assert.Check(t, cmp.Contains(screen(m), "(enter on one opens it)"))
	})
	t.Run("beside the screen", func(t *testing.T) {
		c := &fakeChat{}
		m := say(t, openChat(t, chatModel(t, &fakePlans{}, c)), "hi")
		m, _ = pressKey(m, esc)
		sends, polls := c.calls()
		m, cmd := pressKey(m, tea.KeyPressMsg{Code: 'q', Text: "q"})
		assert.Assert(t, cmd != nil, "q did nothing")
		next, cmd := m.Update(cmd())
		assert.Assert(t, cmd != nil, "the flow list's quit did nothing")
		_, quits := cmd().(tea.QuitMsg)
		assert.Assert(t, quits)
		s, p := c.calls()
		assert.Check(t, cmp.Equal(s, sends))
		assert.Check(t, cmp.Equal(p, polls))
		assert.Check(t, next.(Model).chatView != nil)
	})
	t.Run("while open", func(t *testing.T) {
		c := &fakeChat{}
		m := say(t, openChat(t, chatModel(t, &fakePlans{}, c)), "hi")
		sends, polls := c.calls()
		m, cmd := pressKey(m, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		_, quits := cmd().(tea.QuitMsg)
		assert.Assert(t, quits)
		s, p := c.calls()
		assert.Check(t, cmp.Equal(s, sends))
		assert.Check(t, cmp.Equal(p, polls))
		assert.Check(t, m.chatView != nil)
	})
	t.Run("after hiding it", func(t *testing.T) {
		c := &fakeChat{}
		m := say(t, openChat(t, chatModel(t, &fakePlans{}, c)), "hi")
		m, _ = pressKey(m, ctrlO)
		sends, polls := c.calls()
		next, cmd := m.Update(flowlist.QuitMsg{})
		_, quits := cmd().(tea.QuitMsg)
		assert.Assert(t, quits)
		s, p := c.calls()
		assert.Check(t, cmp.Equal(s, sends))
		assert.Check(t, cmp.Equal(p, polls))
		assert.Check(t, next.(Model).chatView != nil)
	})
}

func TestChatUnavailable(t *testing.T) {
	const reason = "Open chunk ui in a repository to use chat."
	m := New().WithConnection(chunkd.Connection{}).
		WithPlans(t.Context(), "", (&fakePlans{}).planner).WithFlowList(flowList(t)).
		WithChat(func() chat.Model { return chat.Unavailable(reason) })
	m = sized(m)
	m, cmd := pressKey(m, ctrlO)
	assert.Check(t, cmd == nil)
	assert.Assert(t, m.chatShown && m.chatFocused)
	// Wrapped to the sidebar.
	assert.Check(t, cmp.Contains(strings.Join(strings.Fields(ansi.Strip(m.chatView.Content())), " "), reason))
	assert.Check(t, cmp.Contains(screen(m), "chunk ui in a"))
	m = typeInto(m, "hi")
	m, _ = pressKey(m, enter)
	assert.Check(t, !strings.Contains(screen(m), "hi"), screen(m))

	// It does not poll with the keyboard or without it.
	m, cmd = pressKey(m, esc)
	assert.Check(t, cmd == nil)
	assert.Check(t, m.chatShown && !m.chatFocused)
	m, cmd = pressKey(m, ctrlO)
	assert.Check(t, cmd == nil)
	assert.Check(t, m.chatFocused)
}

// The footers offer ctrl+o only where it opens something.
func TestChatKeyHints(t *testing.T) {
	m := chatModel(t, &fakePlans{plan: "# A plan"}, &fakeChat{})
	assert.Check(t, cmp.Contains(screen(m), "ctrl+o chat"))
	m = openFlow(t, m, "p1", "A plan")
	assert.Check(t, cmp.Contains(screen(m), "ctrl+o chat"))

	// Flows names the chat once it is shown beside the list.
	assert.Check(t, !strings.Contains(screen(m), "tab chat"))
	f := chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...)
	assert.Check(t, !strings.Contains(screen(f), "tab chat"), "no chat is shown")
	f, _ = pressKey(openChat(t, f), esc)
	assert.Check(t, cmp.Contains(screen(f), "tab chat"))
	// The ctrl+x hint is the first the footer drops, so it shows only with room to spare.
	assert.Check(t, cmp.Contains(screen(resized(chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...), 140)), "ctrl+x full screen preview"))

	// A plan screen names the chat only at its last control, while it is beside.
	p := resized(chatModel(t, &fakePlans{plan: "# A plan\n\n## 1. Outcome\n\nText."}, &fakeChat{}), 120)
	p = openFlow(t, p, "p1", "A plan")
	p = deliver(t, p, workspaceCmd(p.planKey, p.planScreen.Poll()))
	// An existing plan opens on Plan, the last control.
	assert.Check(t, !strings.Contains(screen(p), "tab chat"), "the chat is not shown")
	p, _ = pressKey(openChat(t, p), esc)
	assert.Check(t, cmp.Contains(screen(p), "tab chat"))
	p, _ = pressKey(p, ctrlO)
	p, _ = pressKey(p, ctrlO) // hides the chat
	assert.Check(t, !p.chatShown)
	assert.Check(t, !strings.Contains(screen(p), "tab chat"))
	assert.Check(t, cmp.Contains(screen(p), "tab overview"))

	plain := openPlanScreen(t, planModel(t, &fakePlans{}))
	assert.Check(t, !strings.Contains(screen(plain), "tab chat"), screen(plain))
	assert.Check(t, !strings.Contains(screen(plain), "ctrl+o"), screen(plain))
	_, cmd := pressKey(plain, ctrlO)
	assert.Check(t, cmd == nil)
}

func TestADragInTheOpenChatSelectsItsText(t *testing.T) {
	// The conversation is there before the chat opens, so its first poll shows it.
	c := &fakeChat{entries: []chat.Entry{{Reply: "One question is open."}}}
	m := openChat(t, chatModel(t, &fakePlans{}, c, twoFlows...))
	y := -1
	for i, l := range strings.Split(screen(m), "\n") {
		if strings.Contains(l, "One question is open.") {
			y = i
		}
	}
	assert.Assert(t, y >= 0, "the message is not shown")
	assert.Assert(t, !strings.Contains(m.View().Content, "\x1b[7m"), "text is selected before the drag")

	next, _ := m.Update(tea.MouseClickMsg{X: m.layout().chat.Min.X, Y: y, Button: tea.MouseLeft})
	next, _ = next.(Model).Update(tea.MouseMotionMsg{X: m.width - 1, Y: y, Button: tea.MouseLeft})

	assert.Check(t, cmp.Contains(next.(Model).View().Content, "\x1b[7m"), "the drag did not select the chat's text")
}

// click is m after a left press and release at x, y.
func click(t *testing.T, m Model, x, y int) Model {
	t.Helper()
	next, _ := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	next, _ = next.(Model).Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	return next.(Model)
}

// rowOf is the screen row showing text.
func rowOf(t *testing.T, m Model, text string) int {
	t.Helper()
	for i, l := range strings.Split(screen(m), "\n") {
		if strings.Contains(l, text) {
			return i
		}
	}
	t.Fatalf("%q is not shown:\n%s", text, screen(m))
	return -1
}

// halves is the screen's columns left of col, and those right of it.
func halves(m Model, col int) (left, right string) {
	var l, r strings.Builder
	for _, row := range strings.Split(screen(m), "\n") {
		l.WriteString(ansi.Cut(row, 0, col) + "\n")
		r.WriteString(ansi.Cut(row, col+1, m.width) + "\n")
	}
	return l.String(), r.String()
}

func TestAClickGivesItsPaneTheKeyboard(t *testing.T) {
	m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
	edge := m.layout().rule.Min.X
	m = click(t, m, edge, 5) // the rule
	assert.Check(t, m.chatFocused, "a click on the rule moved the keyboard")
	m = click(t, m, 5, 5)
	assert.Check(t, !m.chatFocused, "a click on the screen left the chat the keyboard")
	m = click(t, m, edge+5, 5)
	assert.Check(t, m.chatFocused, "a click in the chat did not give it the keyboard")

	// The screen's focus is where it was: Request, with Create plan after it.
	p := resized(chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...), 140)
	p = openPlanScreen(t, p)
	p = typeInto(p, "Faster CI")
	p, _ = pressKey(p, enter) // to Request
	assert.Assert(t, cmp.Contains(screen(p), "tab create"))
	p = openChat(t, p)
	edge = p.layout().rule.Min.X
	p = click(t, p, edge+5, 5)
	assert.Assert(t, p.chatFocused)
	p = click(t, p, 5, 31) // in the Request box
	assert.Check(t, !p.chatFocused)
	assert.Check(t, cmp.Contains(screen(p), "tab create"), "the click moved the screen's focus:\n%s", screen(p))
}

func TestTheLayoutPlacesEachRegion(t *testing.T) {
	tests := []struct {
		name string
		w, h int
		chat bool
		want regions
	}{
		{
			name: "no chat",
			w:    110,
			h:    40,
			want: regions{
				header: image.Rect(0, 0, 110, 1),
				main:   image.Rect(0, 1, 110, 40),
			},
		},
		{
			name: "chat beside",
			w:    120,
			h:    40,
			chat: true,
			want: regions{
				header: image.Rect(0, 0, 79, 1),
				main:   image.Rect(0, 1, 79, 40),
				rule:   image.Rect(79, 0, 80, 40),
				chat:   image.Rect(80, 0, 120, 40),
			},
		},
		{
			name: "the narrowest beside",
			w:    100,
			h:    40,
			chat: true,
			want: regions{
				header: image.Rect(0, 0, 63, 1),
				main:   image.Rect(0, 1, 63, 40),
				rule:   image.Rect(63, 0, 64, 40),
				chat:   image.Rect(64, 0, 100, 40),
			},
		},
		{
			name: "chat covers",
			w:    99,
			h:    40,
			chat: true,
			want: regions{chat: image.Rect(0, 0, 99, 40)},
		},
		{
			name: "before the first size",
		},
		{
			name: "one row",
			w:    110,
			h:    1,
			want: regions{header: image.Rect(0, 0, 110, 1)},
		},
		{
			name: "one row beside the chat",
			w:    120,
			h:    1,
			chat: true,
			want: regions{
				header: image.Rect(0, 0, 79, 1),
				rule:   image.Rect(79, 0, 80, 1),
				chat:   image.Rect(80, 0, 120, 1),
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Model{width: tc.w, height: tc.h, chatShown: tc.chat}.layout()
			// Eq: every empty rectangle is equal.
			assert.Check(t, got.header.Eq(tc.want.header), "header %v, want %v", got.header, tc.want.header)
			assert.Check(t, got.main.Eq(tc.want.main), "main %v, want %v", got.main, tc.want.main)
			assert.Check(t, got.rule.Eq(tc.want.rule), "rule %v, want %v", got.rule, tc.want.rule)
			assert.Check(t, got.chat.Eq(tc.want.chat), "chat %v, want %v", got.chat, tc.want.chat)
			assert.Check(t, got.column().Eq(tc.want.header.Union(tc.want.main)))
		})
	}
}

func TestANarrowOrEmptyScreenDrawsAndRoutesNothingOutsideTheScreen(t *testing.T) {
	// before the first WindowSizeMsg: no layer, no panic, no event delivered
	m := New().WithConnection(chunkd.Connection{})
	assert.Check(t, cmp.Equal(m.View().Content, ""))
	next, _ := m.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	assert.Check(t, cmp.Equal(next.(Model).drag, dragNone))

	// one row: the header alone, and a click on it starts an unbounded selection
	m = chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...)
	next, _ = m.Update(tea.WindowSizeMsg{Width: 110, Height: 1})
	m = next.(Model)
	assert.Check(t, cmp.Len(strings.Split(screen(m), "\n"), 1))
	m = drag(m, tea.MouseLeft, 0, 20, 0)
	assert.Check(t, cmp.Contains(screen(m), "chunk"))
}

func TestTranslateMovesAMouseEventToAPanesOrigin(t *testing.T) {
	origin := image.Pt(40, 1)

	got := translate(tea.MouseClickMsg{X: 50, Y: 10, Button: tea.MouseLeft}, origin)
	assert.Check(t, cmp.DeepEqual(got, tea.MouseClickMsg{X: 10, Y: 9, Button: tea.MouseLeft}))

	got = translate(tea.MouseWheelMsg{X: 3, Y: 0, Button: tea.MouseWheelUp}, origin)
	assert.Check(t, cmp.DeepEqual(got, tea.MouseWheelMsg{X: 0, Y: 0, Button: tea.MouseWheelUp})) // clamped to 0

	got = translate(tea.PasteMsg{Content: "x"}, origin)
	assert.Check(t, cmp.DeepEqual(got, tea.PasteMsg{Content: "x"}))
}

// clipboardOf is the text a command puts on the clipboard, or "" when it
// puts none.
func clipboardOf(cmd tea.Cmd) string {
	if cmd == nil {
		return ""
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if got := clipboardOf(c); got != "" {
				return got
			}
		}
		return ""
	}
	// The plan screen's commands come back wrapped as its workspace's.
	if ws, ok := msg.(workspaceMsg); ok {
		msg = ws.msg
	}
	// The message is tea's own, of an unexported type that is a string.
	if v := reflect.ValueOf(msg); v.Kind() == reflect.String {
		return v.String()
	}
	return ""
}

func TestADragStaysWithThePaneItBeganIn(t *testing.T) {
	t.Run("from the screen", func(t *testing.T) {
		m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
		edge := m.layout().rule.Min.X
		next, _ := m.Update(tea.MouseClickMsg{X: 5, Y: 5, Button: tea.MouseLeft})
		m = next.(Model)
		assert.Check(t, cmp.Equal(m.drag, dragMain))
		next, _ = m.Update(tea.MouseMotionMsg{X: edge + 10, Y: 5, Button: tea.MouseLeft})
		next, _ = next.(Model).Update(tea.MouseReleaseMsg{X: edge + 10, Y: 5, Button: tea.MouseLeft})
		m = next.(Model)
		assert.Check(t, cmp.Equal(m.drag, dragNone))
		assert.Check(t, !m.chatFocused, "a drag from the screen gave the chat the keyboard")
		assert.Check(t, !strings.Contains(m.chatView.Content(), "\x1b[7m"), "a drag from the screen selected chat text")
	})
	t.Run("from the chat over the screen", func(t *testing.T) {
		c := &fakeChat{entries: []chat.Entry{{Reply: "One question is open."}}}
		m := openChat(t, chatModel(t, &fakePlans{}, c, twoFlows...))
		edge := m.layout().rule.Min.X
		y := rowOf(t, m, "One question is open.")
		next, _ := m.Update(tea.MouseClickMsg{X: edge + 5, Y: y, Button: tea.MouseLeft})
		next, _ = next.(Model).Update(tea.MouseMotionMsg{X: 2, Y: y, Button: tea.MouseLeft})
		next, _ = next.(Model).Update(tea.MouseReleaseMsg{X: 2, Y: y, Button: tea.MouseLeft})
		m = next.(Model)
		assert.Check(t, m.chatFocused)
		assert.Check(t, cmp.Contains(m.View().Content, "\x1b[7m"), "the drag did not select the chat's text")
		assert.Check(t, cmp.Contains(screen(m), "▶ Alpha"), "the drag moved the flow list's selection")
	})
	t.Run("hidden mid-drag", func(t *testing.T) {
		m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
		edge := m.layout().rule.Min.X
		next, _ := m.Update(tea.MouseClickMsg{X: edge + 5, Y: 5, Button: tea.MouseLeft})
		m = next.(Model)
		assert.Check(t, cmp.Equal(m.drag, dragChat))
		m, _ = pressKey(m, ctrlO)
		next, _ = m.Update(tea.MouseReleaseMsg{X: 5, Y: 5, Button: tea.MouseLeft})
		m = next.(Model)
		assert.Check(t, !m.chatShown)
		assert.Check(t, cmp.Equal(m.drag, dragNone))
		assert.Check(t, m.flowsOpen)
	})
	t.Run("ctrl+x mid-drag", func(t *testing.T) {
		c := &fakeChat{entries: []chat.Entry{{Reply: "One question is open."}}}
		m := openChat(t, chatModel(t, &fakePlans{}, c, twoFlows...))
		edge := m.layout().rule.Min.X
		next, _ := m.Update(tea.MouseClickMsg{X: edge + 5, Y: 5, Button: tea.MouseLeft})
		m = next.(Model)
		assert.Assert(t, cmp.Equal(m.drag, dragChat))
		m, _ = pressKey(m, ctrlX)
		assert.Check(t, cmp.Equal(m.drag, dragNone))
		m, _ = pressKey(m, ctrlX)
		before := screen(m)
		next, _ = m.Update(tea.MouseMotionMsg{X: 2, Y: 5, Button: tea.MouseLeft})
		next, _ = next.(Model).Update(tea.MouseReleaseMsg{X: 2, Y: 5, Button: tea.MouseLeft})
		m = next.(Model)
		assert.Check(t, cmp.Equal(m.drag, dragNone))
		assert.Check(t, cmp.Equal(screen(m), before))
		assert.Check(t, !strings.Contains(m.View().Content, "\x1b[7m"), "a selection was made")
	})
	t.Run("resized mid-drag", func(t *testing.T) {
		m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
		edge := m.layout().rule.Min.X
		next, _ := m.Update(tea.MouseClickMsg{X: edge + 5, Y: 5, Button: tea.MouseLeft})
		next, _ = next.(Model).Update(tea.WindowSizeMsg{Width: 150, Height: 40})
		next, _ = next.(Model).Update(tea.MouseReleaseMsg{X: 2, Y: 5, Button: tea.MouseLeft})
		m = next.(Model)
		assert.Check(t, cmp.Equal(m.drag, dragNone))
		assert.Check(t, !strings.Contains(m.chatView.Content(), "\x1b[7m"))
	})
	t.Run("a plan beside the chat", func(t *testing.T) {
		f := &fakePlans{plan: "# Retry uploads\n\n## 1. Outcome\n\nThe flag exists."}
		m := chatModel(t, f, &fakeChat{}, twoFlows...)
		m = openFlow(t, m, "p1", "Retry uploads")
		m = resized(openChat(t, m), 120)
		m = deliver(t, m, workspaceCmd(m.planKey, m.planScreen.Poll()))
		assert.Assert(t, m.planOpen && !m.layout().rule.Empty())
		const line = "The flag exists."
		y := rowOf(t, m, line)
		row := strings.Split(screen(m), "\n")[y]
		before, _, found := strings.Cut(row, line)
		assert.Assert(t, found)
		x := utf8.RuneCountInString(before)
		last := x + utf8.RuneCountInString(line) - 1

		next, _ := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		next, _ = next.(Model).Update(tea.MouseMotionMsg{X: last, Y: y, Button: tea.MouseLeft})
		_, cmd := next.(Model).Update(tea.MouseReleaseMsg{X: last, Y: y, Button: tea.MouseLeft})

		assert.Check(t, cmp.Equal(clipboardOf(cmd), line))
	})
}

func TestAWheelScrollsThePaneUnderThePointer(t *testing.T) {
	// A wheel over the main screen is checked only to leave the chat as it
	// was.
	var entries []chat.Entry
	for i := range 60 {
		entries = append(entries, chat.Entry{Reply: fmt.Sprintf("line %d", i)})
	}
	var flows []circleci.Flow
	for i := range 60 {
		flows = append(flows, circleci.Flow{ID: fmt.Sprintf("f%d", i), Title: fmt.Sprintf("Flow %d", i), State: "refine-proposal"})
	}
	m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{entries: entries}, flows...))
	m, _ = pressKey(m, esc)
	edge := m.layout().rule.Min.X
	wheel := func(m Model, x int, b tea.MouseButton) Model {
		for range 5 {
			next, _ := m.Update(tea.MouseWheelMsg{X: x, Y: 10, Button: b})
			m = next.(Model)
		}
		return m
	}

	_, right := halves(m, edge)
	m = wheel(m, 5, tea.MouseWheelDown)
	left, r := halves(m, edge)
	assert.Check(t, cmp.Equal(r, right), "a wheel over the screen scrolled the chat")

	m = wheel(m, edge+5, tea.MouseWheelUp)
	l, r := halves(m, edge)
	assert.Check(t, r != right, "a wheel over the chat did not scroll it")
	assert.Check(t, cmp.Equal(l, left), "a wheel over the chat changed the screen")
	left, right = l, r

	m = wheel(m, edge, tea.MouseWheelUp)
	l, r = halves(m, edge)
	assert.Check(t, cmp.Equal(l, left), "a wheel on the rule changed the screen")
	assert.Check(t, cmp.Equal(r, right), "a wheel on the rule scrolled the chat")
	assert.Check(t, !m.chatFocused, "the wheel gave the chat the keyboard")
}

func TestAPasteGoesToThePaneWithTheKeyboard(t *testing.T) {
	t.Run("while zoomed", func(t *testing.T) {
		m := chatModel(t, &fakePlans{plan: "# A plan"}, &fakeChat{})
		m = openFlow(t, m, "p1", "A plan")
		m, _ = pressKey(m, ctrlX)
		before := screen(m)
		next, _ := m.Update(tea.PasteMsg{Content: "zz"})
		assert.Check(t, cmp.Equal(screen(next.(Model)), before), "a paste reached the zoomed plan")

		m = openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
		m = typeInto(m, "draft")
		m, _ = pressKey(m, ctrlX)
		before = screen(m)
		next, _ = m.Update(tea.PasteMsg{Content: "zz"})
		m = next.(Model)
		assert.Check(t, cmp.Equal(screen(m), before), "a paste reached the zoomed chat")
		m, _ = pressKey(m, ctrlX)
		assert.Check(t, cmp.Contains(screen(m), "draft"))
		assert.Check(t, !strings.Contains(screen(m), "zz"), screen(m))
	})
	t.Run("Flows", func(t *testing.T) {
		m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
		next, _ := m.Update(tea.PasteMsg{Content: "pasted"})
		m = next.(Model)
		assert.Check(t, cmp.Contains(screen(m), "pasted"))
		m, _ = pressKey(m, esc)
		next, _ = m.Update(tea.PasteMsg{Content: "zz"})
		assert.Check(t, !strings.Contains(screen(next.(Model)), "zz"), "a paste reached the chat without the keyboard")
	})
	t.Run("a plan screen", func(t *testing.T) {
		m := openChat(t, openPlanScreen(t, chatModel(t, &fakePlans{}, &fakeChat{})))
		m, _ = pressKey(m, esc)
		next, _ := m.Update(tea.PasteMsg{Content: "zz"})
		m = next.(Model)
		assert.Check(t, cmp.Contains(screen(m), "zz"), "the paste did not reach the new plan's input")
		assert.Check(t, !strings.Contains(m.chatView.Content(), "zz"), "a paste reached the chat without the keyboard")
	})
}

// flowsBesideChat is a dashboard 120 columns wide with the chat beside the
// flow list, and the copy recorded in *copied.
func flowsBesideChat(t *testing.T, copied *string) Model {
	t.Helper()
	c := &fakeChat{entries: []chat.Entry{{Reply: "chat words"}}}
	m := resized(openChat(t, chatModel(t, &fakePlans{}, c, twoFlows...)), 120)
	m.copyText = func(s string) tea.Cmd { *copied = s; return tea.SetClipboard(s) }
	return m
}

// drag is m after a button press at (x0, y), motion to (x1, y) and a release.
func drag(m Model, b tea.MouseButton, x0, x1, y int) Model {
	next, _ := m.Update(tea.MouseClickMsg{X: x0, Y: y, Button: b})
	next, _ = next.(Model).Update(tea.MouseMotionMsg{X: x1, Y: y, Button: b})
	next, _ = next.(Model).Update(tea.MouseReleaseMsg{X: x1, Y: y, Button: b})
	return next.(Model)
}

func TestADragOverTheFlowsBesideTheChatCopiesThem(t *testing.T) {
	var copied string
	m := flowsBesideChat(t, &copied)
	y := rowOf(t, m, twoFlows[0].Title)
	m = drag(m, tea.MouseLeft, 0, m.layout().main.Max.X-1, y)
	assert.Check(t, cmp.Contains(copied, twoFlows[0].Title))
	assert.Check(t, cmp.Contains(screen(m), textsel.Note(copied)))

	t.Run("past the divider copies no chat text", func(t *testing.T) {
		var copied string
		m := flowsBesideChat(t, &copied)
		y := rowOf(t, m, twoFlows[0].Title)
		m = drag(m, tea.MouseLeft, 0, m.width-1, y)
		assert.Check(t, copied != "")
		assert.Check(t, !strings.Contains(copied, "chat"), "copied %q", copied)
	})
	t.Run("from the chat header copies no flows", func(t *testing.T) {
		var copied string
		m := flowsBesideChat(t, &copied)
		drag(m, tea.MouseLeft, m.layout().chat.Min.X+2, 0, 0)
		assert.Check(t, !strings.Contains(copied, twoFlows[0].Title), "copied %q", copied)
	})
	t.Run("a right button copies nothing", func(t *testing.T) {
		var copied string
		m := flowsBesideChat(t, &copied)
		y := rowOf(t, m, twoFlows[0].Title)
		drag(m, tea.MouseRight, 0, m.layout().main.Max.X-1, y)
		assert.Check(t, cmp.Equal(copied, ""))
	})
}

func TestTheFlowsHighlightClears(t *testing.T) {
	const reverse = "\x1b[7m"
	selected := func(t *testing.T) (Model, int) {
		var copied string
		m := flowsBesideChat(t, &copied)
		y := rowOf(t, m, twoFlows[0].Title)
		m = drag(m, tea.MouseLeft, 0, m.layout().main.Max.X-1, y)
		assert.Assert(t, cmp.Contains(m.View().Content, reverse))
		return m, y
	}
	t.Run("a resize", func(t *testing.T) {
		m, _ := selected(t)
		assert.Check(t, !strings.Contains(resized(m, 120).View().Content, reverse))
	})
	t.Run("closing the chat", func(t *testing.T) {
		m, _ := selected(t)
		m, _ = m.hideChat()
		assert.Check(t, !strings.Contains(m.View().Content, reverse))
	})
	t.Run("a key press", func(t *testing.T) {
		var copied string
		m := flowsBesideChat(t, &copied)
		y := rowOf(t, m, twoFlows[0].Title)
		next, _ := m.Update(tea.MouseClickMsg{X: 0, Y: y, Button: tea.MouseLeft})
		next, _ = next.(Model).Update(tea.MouseMotionMsg{X: 10, Y: y, Button: tea.MouseLeft})
		m = next.(Model)
		assert.Assert(t, cmp.Contains(m.View().Content, reverse))
		m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyDown})
		assert.Check(t, !strings.Contains(m.View().Content, reverse))
	})
	t.Run("opening the plan", func(t *testing.T) {
		m, _ := selected(t)
		m = openFlow(t, m, twoFlows[0].ID, twoFlows[0].Title)
		assert.Check(t, !strings.Contains(m.View().Content, reverse))
		m, _ = pressKey(m, tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
		assert.Check(t, !strings.Contains(m.View().Content, reverse))
	})
}

// previewedFlows is a dashboard with no chat, on a flow list with the first
// flow previewed beside it, and the copy recorded in *copied.
func previewedFlows(t *testing.T, copied *string) Model {
	t.Helper()
	m := chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...)
	m.copyText = func(s string) tea.Cmd { *copied = s; return tea.SetClipboard(s) }
	return m
}

// dragAcross is m after a left press at (x0, y0), motion to (x1, y1) and a release.
func dragAcross(m Model, x0, y0, x1, y1 int) Model {
	next, _ := m.Update(tea.MouseClickMsg{X: x0, Y: y0, Button: tea.MouseLeft})
	next, _ = next.(Model).Update(tea.MouseMotionMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	next, _ = next.(Model).Update(tea.MouseReleaseMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	return next.(Model)
}

func TestADragOverTheFlowListStaysInOnePane(t *testing.T) {
	tests := []struct {
		name string
		// fromPreview is whether the press is in the preview pane, rather than the list.
		fromPreview bool
		// dx and dy are how far the drag goes, in columns and rows.
		dx int
		dy int
		// absent is text of the other pane, which the copy must not hold.
		absent string
		// present is text of the pressed pane, which the copy holds.
		present string
	}{
		{
			name:    "from the list, down and right",
			dx:      60,
			dy:      4,
			absent:  "Loading preview",
			present: twoFlows[0].Title,
		},
		{
			name:        "from the preview, down and left",
			fromPreview: true,
			dx:          -60,
			dy:          4,
			absent:      twoFlows[0].Title,
			present:     "Loading preview",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var copied string
			m := previewedFlows(t, &copied)
			list, preview := m.flows.Panes()
			assert.Assert(t, !preview.Empty(), "no preview shows")
			assert.Assert(t, !list.Empty())
			y := rowOf(t, m, twoFlows[0].Title)
			x := list.Min.X + 1
			if tt.fromPreview {
				x = preview.Min.X + 2
				y = m.layout().main.Min.Y + preview.Min.Y + 1 // the preview's first line
			}
			m = dragAcross(m, x, y, x+tt.dx, y+tt.dy)
			assert.Check(t, copied != "", "nothing was copied")
			assert.Check(t, cmp.Contains(copied, tt.present))
			assert.Check(t, !strings.Contains(copied, tt.absent), "copied %q", copied)
		})
	}
}

func TestADragOverTheKeysPaneCopiesItsWholeWidth(t *testing.T) {
	var copied string
	m := previewedFlows(t, &copied)
	m, _ = pressKey(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	y := rowOf(t, m, "↑/↓")
	m = dragAcross(m, 1, y, m.width-2, y)
	assert.Check(t, cmp.Contains(copied, "q quit"), "copied %q", copied)
}

func TestTheFlowListPanesAreWhereContentDrawsThem(t *testing.T) {
	tests := []struct {
		name          string
		w, h          int
		keys          bool
		list, preview image.Rectangle
	}{
		{
			name:    "list and preview",
			w:       110,
			h:       40,
			list:    image.Rect(0, 0, 34, 38),
			preview: image.Rect(34, 0, 110, 38),
		},
		{
			name: "too narrow for a preview",
			w:    60,
			h:    40,
			list: image.Rect(0, 0, 60, 38),
		},
		{
			name: "the keys view",
			w:    110,
			h:    40,
			keys: true,
			list: image.Rect(0, 0, 110, 38),
		},
		{
			name: "no room for a row",
			w:    110,
			h:    4,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...)
			next, _ := m.Update(tea.WindowSizeMsg{Width: tc.w, Height: tc.h})
			m = next.(Model)
			if tc.keys {
				m, _ = pressKey(m, tea.KeyPressMsg{Code: '?', Text: "?"})
			}
			list, preview := m.flows.Panes()
			assert.Check(t, list.Eq(tc.list), "list = %v, want %v", list, tc.list)
			assert.Check(t, preview.Eq(tc.preview), "preview = %v, want %v", preview, tc.preview)
			if list.Empty() {
				return
			}
			// the panes' top edge is the screen's row 1, under the header
			top := strings.Split(screen(m), "\n")[1]
			assert.Check(t, cmp.Equal(ansi.Cut(top, list.Max.X-1, list.Max.X), "╮"), "row 1 = %q", top)
		})
	}
}

func TestTheFlowListReportsTheMouseWithNoChat(t *testing.T) {
	m := chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...)
	assert.Check(t, m.View().MouseMode == tea.MouseModeCellMotion)
}

var ctrlX = tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}

// besideAt160 is a dashboard 160 columns wide with the chat beside the
// screen, without the keyboard.
func besideAt160(t *testing.T, m Model) Model {
	t.Helper()
	m = resized(m, 160)
	m = openChat(t, m)
	m, _ = pressKey(m, esc)
	assert.Assert(t, m.chatShown && !m.chatFocused)
	return m
}

func widest(s string) int {
	w := 0
	for _, row := range strings.Split(s, "\n") {
		w = max(w, ansi.StringWidth(strings.TrimRight(row, " ")))
	}
	return w
}

func TestCtrlXFullScreensTheCurrentPaneOnEachScreen(t *testing.T) {
	t.Run("Flows", func(t *testing.T) {
		long := strings.Repeat("word ", 30)
		fl := flowlist.New(t.Context(), func(context.Context) ([]circleci.Flow, error) { return twoFlows, nil },
			func(context.Context, string) (plan.Structure, []circleci.PlanComment, error) {
				return plan.Structure{Sections: []plan.Section{{Heading: "1. Outcome", Blocks: []plan.Block{{Type: "paragraph", Text: long}}}}}, nil, nil
			})
		c := &fakeChat{}
		m := New().WithConnection(chunkd.Connection{}).
			WithPlans(t.Context(), "/src/chunk-cli", (&fakePlans{}).planner).WithFlowList(fl).
			WithChat(func() chat.Model { return chat.New(t.Context(), c.send, c.poll) })
		m = deliverThen(t, sized(m), m.flows.Init(), 3)
		m = besideAt160(t, m)
		before := screen(m)
		assert.Assert(t, cmp.Contains(before, "▶ Alpha"))
		for _, row := range strings.Split(before, "\n") {
			assert.Assert(t, ansi.StringWidth(strings.TrimRight(row, " ")) <= 160)
		}
		assert.Check(t, cmp.Equal(m.View().MouseMode, tea.MouseModeCellMotion))

		m, cmd := pressKey(m, ctrlX)
		assert.Assert(t, m.zoomed() && m.screenZoomed())
		m = deliverThen(t, m, cmd, 3) // the preview is drawn again at the new width
		got := screen(m)
		assert.Check(t, !strings.Contains(got, "Alpha"), got)
		assert.Check(t, !strings.Contains(got, "│"), got)
		assert.Check(t, !strings.Contains(got, "chat · "), got)
		assert.Check(t, cmp.Equal(m.View().MouseMode, tea.MouseModeNone))
		assert.Check(t, m.View().AltScreen)
		assert.Check(t, widest(got) > 100, "the preview does not fill the width: %d\n%s", widest(got), got)

		m, cmd = pressKey(m, esc)
		m = deliverThen(t, m, cmd, 3) // the preview is drawn again at the pane's width
		assert.Check(t, !m.zoomed())
		assert.Check(t, cmp.Equal(screen(m), before))
		assert.Check(t, cmp.Equal(m.View().MouseMode, tea.MouseModeCellMotion))
	})
	t.Run("a plan screen", func(t *testing.T) {
		p := &fakePlans{plan: "# Retry uploads\n\n## 1. Outcome\n\nRetry transient failures."}
		m := chatModel(t, p, &fakeChat{})
		m = openFlow(t, m, "p1", "Retry uploads")
		m = deliver(t, m, workspaceCmd(m.planKey, m.planScreen.Poll()))
		m = besideAt160(t, m)
		before := screen(m)

		m, _ = pressKey(m, ctrlX)
		assert.Assert(t, m.zoomed())
		got := screen(m)
		assert.Check(t, cmp.Contains(got, "Retry transient failures."))
		assert.Check(t, !strings.Contains(got, "│"), got)
		assert.Check(t, !strings.Contains(got, "chat · "), got)
		assert.Check(t, cmp.Equal(m.View().MouseMode, tea.MouseModeNone))

		m, _ = pressKey(m, esc)
		assert.Check(t, !m.zoomed())
		assert.Check(t, cmp.Equal(screen(m), before))
		assert.Check(t, cmp.Equal(m.View().MouseMode, tea.MouseModeCellMotion))
	})
}

func TestCtrlXZoomsTheChatAndKeepsTheDraft(t *testing.T) {
	m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
	m = typeInto(m, "hello")
	assert.Assert(t, cmp.Contains(screen(m), "hello"))
	m, _ = pressKey(m, ctrlX)
	assert.Assert(t, m.zoomed())
	assert.Check(t, !strings.Contains(screen(m), "hello"), screen(m))
	assert.Check(t, !strings.Contains(screen(m), "Alpha"), screen(m))
	assert.Check(t, cmp.Equal(m.View().MouseMode, tea.MouseModeNone))
	m = typeInto(m, "zzz")
	assert.Check(t, !strings.Contains(screen(m), "zzz"))

	// Tab does nothing in a full-screen chat, and esc leaves full screen.
	for _, k := range []tea.KeyPressMsg{{Code: tea.KeyTab}, {Code: tea.KeyTab, Mod: tea.ModShift}} {
		m, _ = pressKey(m, k)
		assert.Check(t, m.zoomed() && m.chatFocused, "%s left the full-screen chat", k.String())
	}
	m, _ = pressKey(m, esc)
	assert.Check(t, !m.zoomed() && m.chatFocused)
	assert.Check(t, cmp.Contains(screen(m), "hello"))
	m, _ = pressKey(m, ctrlX)
	assert.Assert(t, m.zoomed())
	m, _ = pressKey(m, ctrlX)
	assert.Check(t, !m.zoomed() && m.chatFocused)
	assert.Check(t, cmp.Contains(screen(m), "hello"))
	assert.Check(t, !strings.Contains(screen(m), "zzz"), screen(m))
}

func TestFullScreenIgnoresCtrlPAndCtrlO(t *testing.T) {
	ctrlP := tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}
	t.Run("plan", func(t *testing.T) {
		p := &fakePlans{plan: "# Retry uploads\n\n## 1. Outcome\n\nRetry transient failures."}
		m := chatModel(t, p, &fakeChat{})
		m = openFlow(t, m, "p1", "Retry uploads")
		m, _ = pressKey(m, ctrlX)
		assert.Assert(t, m.zoomed())
		before := screen(m)
		m, _ = pressKey(m, ctrlP)
		assert.Check(t, m.zoomed() && m.planOpen)
		assert.Check(t, cmp.Equal(screen(m), before))
		m, _ = pressKey(m, ctrlO)
		assert.Check(t, m.zoomed() && !m.chatShown)
		assert.Check(t, cmp.Equal(screen(m), before))
		m, _ = pressKey(m, tea.KeyPressMsg{Code: tea.KeyTab})
		assert.Check(t, m.screenZoomed() && !m.chatShown && !m.chatFocused, "tab left full screen")
	})
	t.Run("chat", func(t *testing.T) {
		m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
		m, _ = pressKey(m, ctrlX)
		before := screen(m)
		m, _ = pressKey(m, ctrlO)
		assert.Check(t, m.zoomed() && m.chatShown)
		assert.Check(t, cmp.Equal(screen(m), before))
	})
}

func TestResizeWhileZoomedThenLeave(t *testing.T) {
	p := &fakePlans{plan: "# Retry uploads\n\n## 1. Outcome\n\nRetry transient failures."}
	m := chatModel(t, p, &fakeChat{})
	m = openFlow(t, m, "p1", "Retry uploads")
	m = deliver(t, m, workspaceCmd(m.planKey, m.planScreen.Poll()))
	m = besideAt160(t, m)
	m, _ = pressKey(m, ctrlX)
	m = resized(m, 80)
	assert.Assert(t, m.screenZoomed(), "resize ended full screen")
	assert.Check(t, !m.chatFocused)
	assert.Check(t, cmp.Contains(screen(m), "Retry transient failures."))
	m, _ = pressKey(m, esc)
	assert.Check(t, !m.zoomed())
	assert.Check(t, m.chatShown && m.chatFocused)
	assert.Check(t, cmp.Contains(screen(m), "chat · "))
	assert.Check(t, !strings.Contains(screen(m), "Retry transient failures."), screen(m))
	assert.Check(t, cmp.Equal(m.View().WindowTitle, "chunk — chat"))
}

func TestClosedWhileZoomedEndsFullScreen(t *testing.T) {
	m := chatModel(t, &fakePlans{plan: "# A plan"}, &fakeChat{}, twoFlows...)
	m = openFlow(t, m, "a1", "Alpha")
	m, _ = pressKey(m, ctrlX)
	assert.Assert(t, m.zoomed())
	next, _ := m.Update(workspaceMsg{key: m.planKey, msg: plan.ClosedMsg{}})
	m = next.(Model)
	assert.Check(t, !m.zoomed() && m.flowsOpen && !m.planOpen)
	assert.Check(t, cmp.Contains(screen(m), "▶ Alpha"))
	assert.Check(t, cmp.Equal(m.View().MouseMode, tea.MouseModeCellMotion)) // the flow list reports the mouse for selection
}

func TestCtrlCInFullScreenAsksAboutUnsentComments(t *testing.T) {
	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	t.Run("a plan with unsent comments", func(t *testing.T) {
		// ctrl+c leaves full screen and then does what it does on the
		// plan screen without it.
		plain := withUnsentComment(t, &fakeChat{})
		plain, _ = pressKey(plain, esc)
		plain, cmd := pressKey(plain, ctrlC)
		if cmd != nil {
			plain = deliver(t, plain, cmd)
		}

		m := withUnsentComment(t, &fakeChat{})
		m, _ = pressKey(m, esc) // out of the comment input
		m, _ = pressKey(m, ctrlX)
		assert.Assert(t, m.zoomed())
		m, cmd = pressKey(m, ctrlC)
		if cmd != nil {
			m = deliver(t, m, cmd)
		}
		assert.Check(t, !m.zoomed())
		assert.Check(t, cmp.Equal(screen(m), screen(plain)))
		assert.Check(t, cmp.Equal(m.planOpen, plain.planOpen))
	})
	t.Run("the chat", func(t *testing.T) {
		m := openChat(t, chatModel(t, &fakePlans{}, &fakeChat{}, twoFlows...))
		m, _ = pressKey(m, ctrlX)
		m, cmd := pressKey(m, ctrlC)
		assert.Check(t, !m.zoomed())
		assert.Assert(t, cmd != nil)
		_, quits := cmd().(tea.QuitMsg)
		assert.Check(t, quits)
	})
}
