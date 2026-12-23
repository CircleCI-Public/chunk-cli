package flowlist_test

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/planstate"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/flowlist"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/plan"
	"github.com/CircleCI-Public/chunk-cli/internal/ui/theme"
)

// driver runs the component's commands, timers included, and hands back the
// messages they return. Each test runs in a synctest bubble, so the poll's
// timer fires as soon as everything else is blocked.
type driver struct {
	t      *testing.T
	m      flowlist.Model
	ctx    context.Context
	cancel context.CancelFunc
	events chan tea.Msg
	wg     sync.WaitGroup
}

func newDriver(t *testing.T, list func(context.Context) ([]circleci.Flow, error), preview func(context.Context, string) (plan.Structure, []circleci.PlanComment, error), opts ...func(flowlist.Model) flowlist.Model) *driver {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	d := &driver{t: t, ctx: ctx, cancel: cancel, events: make(chan tea.Msg, 100)}
	d.m = flowlist.New(ctx, list, preview)
	for _, o := range opts {
		d.m = o(d.m)
	}
	t.Cleanup(func() { cancel(); d.wg.Wait() })
	return d
}

func (d *driver) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, next := range batch {
				d.run(next)
			}
			return
		}
		if msg != nil {
			select {
			case d.events <- msg:
			case <-d.ctx.Done():
			}
		}
	}()
}

func (d *driver) send(msg tea.Msg) {
	var cmd tea.Cmd
	d.m, cmd = d.m.Update(msg)
	d.run(cmd)
}

func (d *driver) next() tea.Msg { return <-d.events }

func (d *driver) step() { d.send(d.next()) }

func (d *driver) load() {
	d.send(d.m.Init()())
	d.step() // List response starts the first preview and poll timer.
	d.step() // Preview response.
}

func (d *driver) refresh() {
	d.send(d.m.Refresh()())
	d.step()
}

func (d *driver) content() string { return ansi.Strip(d.m.Content()) }

func press(code rune) tea.KeyPressMsg {
	msg := tea.KeyPressMsg{Code: code}
	if code >= ' ' && code <= '~' {
		msg.Text = string(code)
	}
	return msg
}

func fixed(flows ...circleci.Flow) func(context.Context) ([]circleci.Flow, error) {
	return func(context.Context) ([]circleci.Flow, error) { return flows, nil }
}

func parents(m map[string]string) func(flowlist.Model) flowlist.Model {
	return func(fm flowlist.Model) flowlist.Model {
		return fm.WithParents(func(context.Context) (map[string]string, error) { return m, nil })
	}
}

func blockers(m map[string][]planstate.Blocker, err error) func(flowlist.Model) flowlist.Model {
	return func(fm flowlist.Model) flowlist.Model {
		return fm.WithBlockers(func(_ context.Context, id string) ([]planstate.Blocker, error) {
			return m[id], err
		})
	}
}

// waitHuman and waitAgent are the next of a flow that waits on the
// developer and on a session.
var (
	waitHuman = []circleci.Transition{{Actor: "human", Event: circleci.AddressComments}}
	waitAgent = []circleci.Transition{{Actor: "session", TaskCategory: "build-unit", IsDispatched: true}}
)

// subPlans are flows with sub-plans in one sub-group and across two, and
// subPlanParents their parents.
var (
	subPlans = []circleci.Flow{
		{ID: "docs", Title: "retry-docs", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"},
		{ID: "other", Title: "other", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"},
		{ID: "p1", Title: "retry-policy", State: "build", Next: waitAgent, WaitingOn: "session"},
		{ID: "cfg", Title: "retry-config", State: "build", Next: waitAgent, WaitingOn: "session"},
		{ID: "cfg2", Title: "retry-backoff", State: "build", Next: waitAgent, WaitingOn: "session"},
		{ID: "deep", Title: "retry-jitter", State: "build", Next: waitAgent, WaitingOn: "session"},
		{ID: "orphan", Title: "orphan", State: "build", Next: waitAgent, WaitingOn: "session"},
		{ID: "skip", Title: "retry-docs-site", State: "build", Next: waitAgent, WaitingOn: "session"},
	}
	subPlanParents = map[string]string{"docs": "p1", "cfg": "p1", "cfg2": "p1", "deep": "cfg", "orphan": "gone", "skip": "docs"}
)

func preview(_ context.Context, id string) (plan.Structure, []circleci.PlanComment, error) {
	return doc("Preview " + id), nil, nil
}

// titleRows is the list's rows as listRows has them, but with only the
// pane's border and the selection marker cut, so a title keeps its indent.
func titleRows(d *driver) []string {
	d.t.Helper()
	d.send(tea.WindowSizeMsg{Width: 50, Height: 60})
	var rows []string
	for _, line := range strings.Split(d.content(), "\n") {
		line = strings.TrimRight(strings.TrimPrefix(line, "│"), "│ ")
		switch {
		case strings.HasPrefix(line, "▶ "):
			line = strings.TrimPrefix(line, "▶ ")
		case strings.HasPrefix(line, "  "):
			line = line[2:]
		}
		rows = append(rows, line)
	}
	return rows
}

// listRows is the list's rows at a size that shows every one, without the
// pane's border and the rows' indent.
func listRows(d *driver) []string {
	d.t.Helper()
	d.send(tea.WindowSizeMsg{Width: 50, Height: 70})
	var rows []string
	for _, line := range strings.Split(d.content(), "\n") {
		rows = append(rows, strings.Trim(line, "│ "))
	}
	return rows
}

func count(rows []string, row string) int {
	n := 0
	for _, r := range rows {
		if r == row {
			n++
		}
	}
	return n
}

func open(d *driver, id string) {
	d.t.Helper()
	d.send(press(tea.KeyEnter))
	msg, ok := d.next().(flowlist.OpenMsg)
	assert.Assert(d.t, ok, "enter did not emit OpenMsg")
	assert.Equal(d.t, msg.ID, id)
}

func TestNavigation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDriver(t, fixed(
			circleci.Flow{ID: "a1", Title: "Fix parser", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"},
			circleci.Flow{ID: "b2", Title: "Cache café\x1b[31m\x00", State: "Review - Agent", Next: waitAgent, WaitingOn: "session"},
			// Listed in reverse phase order: Planning shows before Building.
			circleci.Flow{ID: "c3", Title: "Build it", State: "build", Next: waitHuman, WaitingOn: "human"},
			circleci.Flow{ID: "d4", Title: "Plan it", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"},
		), preview)
		d.load()
		text := d.content()
		assert.Check(t, cmp.Contains(text, "▶ Fix parser"))
		assert.Check(t, cmp.Contains(text, "Cache café"))
		assert.Check(t, !strings.Contains(text, "\x00"), "control characters reached the screen")
		assert.Check(t, !strings.Contains(text, "\x1b"), "escape sequences reached the screen")
		// There is no search: / neither filters nor takes the letters after it.
		d.send(press('/'))
		d.send(press('j'))
		d.step()
		open(d, "d4")
		d.send(press('j'))
		d.step()
		open(d, "c3")
		d.send(press('j'))
		d.step()
		open(d, "b2")
		text = d.content()
		assert.Check(t, cmp.Contains(text, "Fix parser"))
		assert.Check(t, cmp.Contains(text, "▶ Cache café"))
		d.send(press('k'))
		d.step()
		open(d, "c3")
		d.send(press(tea.KeyDown))
		d.step()
		open(d, "b2")
	})
	t.Run("sub-plans", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var calls atomic.Int32
			// The second read drops retry-config and its sub-plan's parents.
			later := map[string]string{"docs": "p1", "cfg2": "p1", "orphan": "gone", "skip": "docs"}
			d := newDriver(t, fixed(subPlans...), preview, func(m flowlist.Model) flowlist.Model {
				return m.WithParents(func(context.Context) (map[string]string, error) {
					if calls.Add(1) == 1 {
						return subPlanParents, nil
					}
					return later, nil
				})
			})
			d.load()
			d.m = d.m.Select("p1")
			d.send(nil)
			d.step()
			d.send(press('j'))
			d.step()
			open(d, "cfg")
			d.send(press('j'))
			d.step()
			d.send(press(tea.KeyEnter))
			assert.Check(t, cmp.DeepEqual(d.next(), flowlist.OpenMsg{ID: "deep", Title: "retry-jitter"}))
			assert.Check(t, cmp.Contains(titleRows(d), "    retry-jitter"))
			d.refresh()
			d.step()
			open(d, "deep")
			rows := titleRows(d)
			assert.Check(t, cmp.Contains(rows, "retry-jitter"), "rows:\n%s", strings.Join(rows, "\n"))
			assert.Check(t, cmp.Contains(d.content(), "▶ retry-jitter"))
		})
	})
}

func TestMovementKeys(t *testing.T) {
	var flows []circleci.Flow
	for i := range 20 {
		flows = append(flows, circleci.Flow{ID: fmt.Sprintf("f%02d", i), Title: fmt.Sprintf("Plan %02d", i), State: "refine-proposal", Next: waitHuman, WaitingOn: "human"})
	}
	ctrl := func(c rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: c, Mod: tea.ModCtrl} }
	// Height 14 leaves a page of 5 flows and half a page of 2.
	for _, tc := range []struct {
		name string
		keys []tea.KeyPressMsg
		want string
	}{
		{
			name: "g",
			keys: []tea.KeyPressMsg{press('G'), press('g')},
			want: "f00",
		},
		{
			name: "home",
			keys: []tea.KeyPressMsg{press('G'), press(tea.KeyHome)},
			want: "f00",
		},
		{
			name: "G",
			keys: []tea.KeyPressMsg{press('G')},
			want: "f19",
		},
		{
			name: "end",
			keys: []tea.KeyPressMsg{press(tea.KeyEnd)},
			want: "f19",
		},
		{
			name: "pgdown",
			keys: []tea.KeyPressMsg{press(tea.KeyPgDown)},
			want: "f05",
		},
		{
			name: "pgup",
			keys: []tea.KeyPressMsg{press('G'), press(tea.KeyPgUp)},
			want: "f14",
		},
		{
			name: "ctrl+d",
			keys: []tea.KeyPressMsg{ctrl('d')},
			want: "f02",
		},
		{
			name: "ctrl+u",
			keys: []tea.KeyPressMsg{press('G'), ctrl('u')},
			want: "f17",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newDriver(t, fixed(flows...), preview)
				d.send(tea.WindowSizeMsg{Width: 100, Height: 14})
				d.load()
				for _, k := range tc.keys {
					d.send(k)
					d.step()
				}
				open(d, tc.want)
			})
		})
	}
	t.Run("empty list", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newDriver(t, fixed(), preview)
			d.send(tea.WindowSizeMsg{Width: 100, Height: 14})
			d.load()
			for _, k := range []tea.KeyPressMsg{press('g'), press('G'), press(tea.KeyHome), press(tea.KeyEnd), press(tea.KeyPgUp), press(tea.KeyPgDown), ctrl('u'), ctrl('d'), press('j'), press('k')} {
				m, cmd := d.m.Update(k)
				d.m = m
				assert.Check(t, cmd == nil, "%q did something", k.String())
			}
		})
	})
}

func TestScreenDrawsOnlyTheANSIPalette(t *testing.T) {
	nonANSI := regexp.MustCompile(`\x1b\[(?:[0-9]+;)*[34]8;[25];`)
	synctest.Test(t, func(t *testing.T) {
		for _, bg := range []color.Color{color.Black, color.White} {
			d := newDriver(t, fixed(circleci.Flow{ID: "a", Title: "A"}), preview)
			d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
			d.load()
			d.send(tea.BackgroundColorMsg{Color: bg})
			raw := d.m.Content()
			assert.Check(t, !nonANSI.MatchString(raw), "bg=%v: a 256-colour or truecolour sequence is drawn: %q", bg, nonANSI.FindString(raw))
		}
	})
}

func TestHostMessages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDriver(t, fixed(), preview)
		// There is no other screen to switch to, and esc never quits.
		for _, key := range []tea.KeyPressMsg{press('2'), press(tea.KeyTab), press(tea.KeyEscape)} {
			_, cmd := d.m.Update(key)
			assert.Check(t, cmd == nil, "%s did something", key.String())
		}
		d.send(press('n'))
		assert.Check(t, cmp.DeepEqual(d.next(), flowlist.NewMsg{}), "n did not emit NewMsg")
		for _, key := range []tea.KeyPressMsg{press('q'), {Code: 'c', Mod: tea.ModCtrl}} {
			d.send(key)
			assert.Check(t, cmp.DeepEqual(d.next(), flowlist.QuitMsg{}), "%s must ask the host to quit, not tea.Quit", key.String())
		}
	})
}

// resumeLines are every line ResumeLine can say, so a test can check the
// list itself shows none: the host shows it, in its header. The preview's
// own "Waiting on" names factory's actor, as waiting_on serves it.
var resumeLines = []string{
	"No worker holds", "Claimed by", "Worker ", "chunk can't resume",
	"Waiting on you", "Waiting on factory", "Waiting on blockers", "Waiting on sub-plans", "Waiting on Retry config",
}

// noResumeLine checks the list's own view says nothing about resuming.
func noResumeLine(t *testing.T, got string) {
	t.Helper()
	for _, l := range resumeLines {
		assert.Check(t, !strings.Contains(got, l), "the list says %q:\n%s", l, got)
	}
}

// deleteMsgs runs cmd, and every command it batches, and returns the
// DeleteMsgs they produce.
func deleteMsgs(cmd tea.Cmd) []flowlist.DeleteMsg {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case flowlist.DeleteMsg:
		return []flowlist.DeleteMsg{msg}
	case tea.BatchMsg:
		var out []flowlist.DeleteMsg
		for _, c := range msg {
			out = append(out, deleteMsgs(c)...)
		}
		return out
	}
	return nil
}

func TestDelete(t *testing.T) {
	const asking = "Delete this plan, its comments and its flow?"
	alpha := circleci.Flow{ID: "a", Title: "Alpha", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"}
	beta := circleci.Flow{ID: "b", Title: "Beta", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"}
	chat := func(m flowlist.Model) flowlist.Model { return m.WithChatKey() }
	loaded := func(t *testing.T, list func(context.Context) ([]circleci.Flow, error)) *driver {
		d := newDriver(t, list, preview, chat)
		d.send(tea.WindowSizeMsg{Width: 140, Height: 30})
		d.load()
		return d
	}

	t.Run("y deletes the asked flow", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := loaded(t, fixed(alpha, beta))
			assert.Check(t, cmp.Contains(d.content(), "X delete plan"))
			d.send(press('X'))
			got := d.content()
			assert.Check(t, cmp.Contains(got, asking))
			assert.Check(t, cmp.Contains(got, "y/[n]"))
			assert.Check(t, !strings.Contains(got, "X delete plan"), "help bar shown while asking:\n%s", got)
			d.send(press('y'))
			assert.Check(t, cmp.DeepEqual(d.next(), flowlist.DeleteMsg{ID: "a", Title: "Alpha"}))
			assert.Check(t, !strings.Contains(d.content(), asking))
		})
	})

	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{
			name: "n",
			key:  press('n'),
		},
		{
			name: "q",
			key:  press('q'),
		},
		{
			name: "esc",
			key:  press(tea.KeyEscape),
		},
		{
			name: "x",
			key:  press('x'),
		},
		{
			name: "?",
			key:  press('?'),
		},
		{
			name: "ctrl+c",
			key:  tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl},
		},
		{
			name: "R",
			key:  press('R'),
		},
		{
			name: "enter",
			key:  press(tea.KeyEnter),
		},
		{
			name: "down",
			key:  press(tea.KeyDown),
		},
		{
			name: "g",
			key:  press('g'),
		},
		{
			name: "G",
			key:  press('G'),
		},
		{
			name: "home",
			key:  press(tea.KeyHome),
		},
		{
			name: "end",
			key:  press(tea.KeyEnd),
		},
	} {
		t.Run("cancelled by "+tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := loaded(t, fixed(alpha, beta))
				d.send(press('X'))
				m, cmd := d.m.Update(tc.key)
				d.m = m
				assert.Check(t, cmd == nil, "the key did something")
				got := d.content()
				assert.Check(t, !strings.Contains(got, asking), "still asking:\n%s", got)
				assert.Check(t, cmp.Contains(got, "X delete plan"))
				assert.Check(t, !strings.Contains(got, "first/last"), "key list shown:\n%s", got)
				// The selection did not move: X asks about Alpha again.
				d.send(press('X'))
				d.send(press('y'))
				assert.Check(t, cmp.DeepEqual(d.next(), flowlist.DeleteMsg{ID: "a", Title: "Alpha"}))
			})
		})
	}

	t.Run("a claimed flow does not offer X", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			claimed := alpha
			claimed.SessionID = "s1"
			d := loaded(t, fixed(claimed))
			assert.Check(t, !strings.Contains(d.content(), "X delete plan"))
			d.send(press('X'))
			assert.Check(t, !strings.Contains(d.content(), asking))
		})
	})

	t.Run("a flow only a worker claims does not offer X", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			claimed := alpha
			claimed.WorkerID = "w-1"
			d := loaded(t, fixed(claimed))
			got := d.content()
			assert.Check(t, cmp.Contains(got, "claimed"))
			assert.Check(t, !strings.Contains(got, "X delete plan"))
			d.send(press('X'))
			assert.Check(t, !strings.Contains(d.content(), asking))
		})
	})

	t.Run("an empty list does not offer X", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newDriver(t, fixed(), preview, chat)
			d.send(tea.WindowSizeMsg{Width: 140, Height: 30})
			d.send(d.m.Init()())
			d.step()
			assert.Check(t, !strings.Contains(d.content(), "X delete plan"))
			d.send(press('X'))
			assert.Check(t, !strings.Contains(d.content(), asking))
		})
	})

	t.Run("a flow being deleted does not offer X", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := loaded(t, fixed(alpha, beta))
			d.m = d.m.WithDeleting("a")
			assert.Check(t, !strings.Contains(d.content(), "X delete plan"))
			d.send(press('X'))
			assert.Check(t, !strings.Contains(d.content(), asking))
			d.send(press(tea.KeyDown))
			assert.Check(t, cmp.Contains(d.content(), "X delete plan"))
		})
	})

	t.Run("a refresh moves the asked flow", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			flows := []circleci.Flow{alpha, beta}
			d := loaded(t, func(context.Context) ([]circleci.Flow, error) { return flows, nil })
			d.send(press('X'))
			flows = []circleci.Flow{beta, alpha}
			d.refresh()
			assert.Check(t, cmp.Contains(d.content(), asking))
			m, cmd := d.m.Update(press('y'))
			d.m = m
			assert.Check(t, cmp.DeepEqual(deleteMsgs(cmd), []flowlist.DeleteMsg{{ID: "a", Title: "Alpha"}}))
		})
	})

	t.Run("a refresh drops the asked flow", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			flows := []circleci.Flow{alpha, beta}
			d := loaded(t, func(context.Context) ([]circleci.Flow, error) { return flows, nil })
			d.send(press('X'))
			flows = []circleci.Flow{beta}
			d.refresh()
			assert.Check(t, !strings.Contains(d.content(), asking))
			m, cmd := d.m.Update(press('y'))
			d.m = m
			assert.Check(t, cmp.Len(deleteMsgs(cmd), 0))
		})
	})

	t.Run("help bar order", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := loaded(t, fixed(alpha))
			got := d.content()
			at, del, quit := strings.Index(got, "ctrl+o chat"), strings.Index(got, "X delete plan"), strings.Index(got, "q quit")
			assert.Check(t, at >= 0 && at < del && del < quit, "help bar:\n%s", got)
		})
	})
}

func TestResume(t *testing.T) {
	const claim = "No worker holds this plan · R claims it for a worker"
	building := circleci.Flow{ID: "a", Title: "Alpha", State: "build", Next: waitAgent, WaitingOn: "session"}
	for _, tc := range []struct {
		name     string
		flow     circleci.Flow
		blockers map[string][]planstate.Blocker
		err      error
		// claims is whether R asks the host to have a worker claim the flow.
		claims bool
		line   string
	}{
		{
			name:   "building, unclaimed",
			flow:   building,
			claims: true,
			line:   claim,
		},
		{
			name: "planning",
			flow: circleci.Flow{
				ID:        "a",
				Title:     "Alpha",
				State:     "refine-proposal",
				Next:      []circleci.Transition{{Actor: "session", TaskCategory: "write-units"}},
				WaitingOn: "session",
			},
			claims: true,
			line:   claim,
		},
		{
			name: "claimed",
			flow: circleci.Flow{
				ID:        "a",
				Title:     "Alpha",
				State:     "build",
				Next:      waitAgent,
				WaitingOn: "session",
				SessionID: "bb5a623b-0000",
			},
			line: "Claimed by session bb5a623b",
		},
		{
			name: "claimed, planning",
			flow: circleci.Flow{
				ID:        "a",
				Title:     "Alpha",
				State:     "refine-proposal",
				Next:      []circleci.Transition{{Actor: "session", TaskCategory: "write-units"}},
				WaitingOn: "session",
				SessionID: "1be8ec19-0000",
			},
			line: "Claimed by session 1be8ec19",
		},
		{
			name: "claimed by a session and a worker",
			flow: circleci.Flow{
				ID:        "a",
				Title:     "Alpha",
				State:     "refine-proposal",
				Next:      []circleci.Transition{{Actor: "session", TaskCategory: "write-units"}},
				WaitingOn: "session",
				SessionID: "1be8ec19-0000",
				WorkerID:  "w-1",
			},
			line: "Claimed by session 1be8ec19",
		},
		{
			name: "claimed by a worker, not read",
			flow: circleci.Flow{
				ID:        "a",
				Title:     "Alpha",
				State:     "refine-proposal",
				Next:      []circleci.Transition{{Actor: "session", TaskCategory: "write-units"}},
				WaitingOn: "session",
				WorkerID:  "w-1",
			},
			line: "Claimed by worker w-1",
		},
		{
			name:   "waiting on you",
			flow:   circleci.Flow{ID: "a", Title: "Alpha", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"},
			claims: true,
			line:   "Waiting on you · R claims it for a worker",
		},
		{
			name:   "waiting on factory",
			flow:   circleci.Flow{ID: "a", Title: "Alpha", State: "build", WaitingOn: "daemon"},
			claims: true,
			line:   "Waiting on factory · R claims it for a worker",
		},
		{
			name:     "blocked",
			flow:     building,
			blockers: map[string][]planstate.Blocker{"a": {{Title: "Retry config", State: "build", Active: true}}},
			line:     "Waiting on Retry config",
		},
		{
			name:     "blockers done",
			flow:     building,
			blockers: map[string][]planstate.Blocker{"a": {{Title: "Retry config", State: "ended"}, {Title: "Docs", State: "ended", Outcome: "merged"}}},
			claims:   true,
			line:     claim,
		},
		{
			name: "blockers fail to load",
			flow: building,
			err:  errors.New("factory is down"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newDriver(t, fixed(tc.flow), preview, blockers(tc.blockers, tc.err))
				d.load()
				got := d.content()
				assert.Check(t, cmp.Contains(got, "Preview a"), "the preview has not loaded:\n%s", got)
				assert.Check(t, cmp.Equal(strings.Contains(got, "R claim"), tc.claims), "help bar:\n%s", got)
				assert.Check(t, cmp.Equal(d.m.ResumeLine(), tc.line))
				noResumeLine(t, got)
				if !tc.claims {
					_, cmd := d.m.Update(press('R'))
					assert.Check(t, cmd == nil, "R did something")
					return
				}
				d.send(press('R'))
				assert.Check(t, cmp.DeepEqual(d.next(), flowlist.ResumeMsg{ID: "a", Title: "Alpha"}))
			})
		})
	}
	t.Run("without blockers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// A host that reads no blockers still offers a claim.
			d := newDriver(t, fixed(building), preview)
			d.load()
			assert.Check(t, cmp.Contains(d.content(), "R claim"))
			d.send(press('R'))
			assert.Check(t, cmp.DeepEqual(d.next(), flowlist.ResumeMsg{ID: "a", Title: "Alpha"}))
		})
	})
	t.Run("before the preview loads", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			slow := func(ctx context.Context, id string) (plan.Structure, []circleci.PlanComment, error) {
				select {
				case <-release:
				case <-ctx.Done():
				}
				return preview(ctx, id)
			}
			d := newDriver(t, fixed(building), slow, blockers(nil, nil))
			d.send(d.m.Init()())
			d.step() // List response starts the preview, which waits.
			got := d.content()
			assert.Check(t, !strings.Contains(got, "R claim"), "help bar:\n%s", got)
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), ""))
			_, cmd := d.m.Update(press('R'))
			assert.Check(t, cmd == nil, "R did something before the blockers loaded")
			close(release)
			d.step()
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), claim))
			noResumeLine(t, d.content())
		})
	})
	t.Run("a session claim with a human wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			claimed := circleci.Flow{ID: "b", Title: "Beta", State: "refine-units", Next: waitHuman, WaitingOn: "human", SessionID: "c7045f9f-1868"}
			d := newDriver(t, fixed(claimed), preview, blockers(nil, nil))
			d.load()
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Waiting on you · claimed by session c7045f9f"))
		})
	})
	t.Run("selection moves", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			claimed := circleci.Flow{ID: "b", Title: "Beta", State: "build", Next: waitAgent, WaitingOn: "session", SessionID: "cc6b734c-1111"}
			d := newDriver(t, fixed(building, claimed), preview, blockers(nil, nil))
			d.load()
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), claim))
			d.send(press('j'))
			d.step() // Beta's preview, and its blockers.
			got := d.content()
			assert.Check(t, cmp.Contains(got, "▶ Beta"))
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Claimed by session cc6b734c"))
			noResumeLine(t, got)
			assert.Check(t, !strings.Contains(got, "R claim"), "help bar:\n%s", got)
		})
	})
}

// A flow a worker claims shows the worker's line, read once for the selected
// flow's claim, and never another claim's worker.
func TestWorkerLine(t *testing.T) {
	building := func(worker string) circleci.Flow {
		return circleci.Flow{
			ID: "a", Title: "Alpha", State: "build", Next: waitAgent, WaitingOn: "session",
			WorkerID: worker,
		}
	}
	running := func(id, host string) *plan.Worker {
		return &plan.Worker{
			ID: id, Hostname: host, Live: true,
			Headless: []plan.Headless{{Role: "architect", State: "running", Health: "ok"}},
		}
	}
	// host is a fake worker read: it answers from workers by flow ID, fails
	// every read with err when set, and records the flow ID of each read.
	type host struct {
		mu      sync.Mutex
		workers map[string]*plan.Worker
		err     error
		reads   []string
	}
	count := func(h *host) int {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.reads)
	}
	read := func(h *host) func(flowlist.Model) flowlist.Model {
		return func(fm flowlist.Model) flowlist.Model {
			return fm.WithWorkers(func(_ context.Context, flowID string) (*plan.Worker, error) {
				h.mu.Lock()
				defer h.mu.Unlock()
				h.reads = append(h.reads, flowID)
				if h.err != nil {
					return nil, h.err
				}
				return h.workers[flowID], nil
			})
		}
	}

	t.Run("a live worker", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := &host{workers: map[string]*plan.Worker{"a": running("w1", "scotts-mbp")}}
			d := newDriver(t, fixed(building("w1")), preview, blockers(nil, nil), read(h))
			d.load()
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Worker scotts-mbp · architect running"))
			assert.Check(t, cmp.Equal(count(h), 1))
			noResumeLine(t, d.content())
			_, cmd := d.m.Update(press('R'))
			assert.Check(t, cmd == nil, "R claimed a plan a worker holds")
		})
	})

	t.Run("a worker that is not live", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := running("w1", "scotts-mbp")
			w.Live = false
			h := &host{workers: map[string]*plan.Worker{"a": w}}
			d := newDriver(t, fixed(building("w1")), preview, blockers(nil, nil), read(h))
			d.load()
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Worker scotts-mbp · not live"))
		})
	})

	for _, tc := range []struct {
		name    string
		workers map[string]*plan.Worker
		err     error
	}{
		{name: "a read that fails", err: errors.New("factory is down")},
		{name: "a read that returns nothing"},
		{name: "a worker that can't be read", workers: map[string]*plan.Worker{"a": {ID: "w1", Unread: "no such worker"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := &host{workers: tc.workers, err: tc.err}
				d := newDriver(t, fixed(building("w1")), preview, blockers(nil, nil), read(h))
				d.load()
				assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Worker w1 can't be read"))
				assert.Check(t, !strings.Contains(d.content(), "scotts-mbp"))
			})
		})
	}

	t.Run("an unreadable worker shows no hostname from another flow's read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			other := building("w2")
			other.ID, other.Title = "b", "Beta"
			h := &host{workers: map[string]*plan.Worker{"a": running("w1", "scotts-mbp")}}
			d := newDriver(t, fixed(building("w1"), other), preview, blockers(nil, nil), read(h))
			d.load()
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Worker scotts-mbp · architect running"))
			d.send(press('j'))
			d.step() // Beta's preview and its worker read, which returns nothing.
			assert.Check(t, cmp.Contains(d.content(), "▶ Beta"))
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Worker w2 can't be read"))
			assert.Check(t, !strings.Contains(d.content(), "scotts-mbp"))
		})
	})

	t.Run("the worker changes between refreshes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var worker atomic.Value
			worker.Store("w1")
			h := &host{workers: map[string]*plan.Worker{"a": running("w1", "scotts-mbp")}}
			list := func(context.Context) ([]circleci.Flow, error) {
				return []circleci.Flow{building(worker.Load().(string))}, nil
			}
			d := newDriver(t, list, preview, blockers(nil, nil), read(h))
			d.load()
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Worker scotts-mbp · architect running"))
			reads := count(h)

			// Another worker takes the claim, and the read now finds it.
			h.mu.Lock()
			h.workers["a"] = running("w2", "ci-box")
			h.mu.Unlock()
			worker.Store("w2")
			d.refresh()
			// The list lands first, still naming no more than the new worker's ID.
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Claimed by worker w2"))
			d.step()
			assert.Check(t, count(h) > reads, "the worker was not read again for the new claim")
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Worker ci-box · architect running"))
			assert.Check(t, !strings.Contains(d.content(), "scotts-mbp"))
		})
	})

	t.Run("the claim is released", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var worker atomic.Value
			worker.Store("w1")
			h := &host{workers: map[string]*plan.Worker{"a": running("w1", "scotts-mbp")}}
			list := func(context.Context) ([]circleci.Flow, error) {
				return []circleci.Flow{building(worker.Load().(string))}, nil
			}
			d := newDriver(t, list, preview, blockers(nil, nil), read(h))
			d.load()
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Worker scotts-mbp · architect running"))

			worker.Store("")
			d.refresh()
			d.step()
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "No worker holds this plan · R claims it for a worker"))
			assert.Check(t, !strings.Contains(d.content(), "scotts-mbp"))
			assert.Check(t, cmp.Contains(d.content(), "R claim"))
		})
	})

	t.Run("a flow without a worker is not read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := &host{workers: map[string]*plan.Worker{"a": running("w1", "scotts-mbp")}}
			d := newDriver(t, fixed(building("")), preview, blockers(nil, nil), read(h))
			d.load()
			assert.Check(t, cmp.Equal(d.m.ResumeLine(), "No worker holds this plan · R claims it for a worker"))
			assert.Check(t, cmp.Equal(count(h), 0))
		})
	})
}

func TestStableRefreshAndSelect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var call atomic.Int32
		a := circleci.Flow{ID: "a", Title: "Alpha", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"}
		b := circleci.Flow{ID: "b", Title: "Beta", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"}
		c := circleci.Flow{ID: "c", Title: "Gamma", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"}
		zeta := circleci.Flow{ID: "z", Title: "Zeta plan", State: "Zeta - Human", Next: waitHuman, WaitingOn: "human"}
		alphaPhase := circleci.Flow{ID: "al", Title: "Alpha plan", State: "Alpha - Human", Next: waitHuman, WaitingOn: "human"}
		zetaToo := circleci.Flow{ID: "z2", Title: "Zeta too", State: " zeta - Human", Next: waitHuman, WaitingOn: "human"}
		d := newDriver(t, func(context.Context) ([]circleci.Flow, error) {
			if call.Add(1) == 1 {
				return []circleci.Flow{a, b, zeta, alphaPhase}, nil
			}
			return []circleci.Flow{c, b, a, alphaPhase, zeta, zetaToo}, nil
		}, preview)
		d.load()
		d.send(press('j'))
		d.step()
		d.refresh()
		d.step()
		text := d.content()
		assert.Check(t, cmp.Contains(text, "▶ Beta"))
		alpha, beta, gamma := strings.Index(text, "Alpha"), strings.Index(text, "Beta"), strings.Index(text, "Gamma")
		assert.Assert(t, alpha < beta && beta < gamma, "refresh reordered existing rows:\n%s", text)
		// Unknown phases keep the order the list first saw them in, and a
		// phase spelled differently joins its sub-group.
		rows := listRows(d)
		zetaRow, zetaTooRow, alphaRow := slices.Index(rows, "Zeta plan"), slices.Index(rows, "Zeta too"), slices.Index(rows, "Alpha plan")
		assert.Check(t, zetaRow >= 0 && zetaTooRow == zetaRow+2 && alphaRow == zetaTooRow+3, "wrong phase order:\n%s", strings.Join(rows, "\n"))
		assert.Check(t, cmp.Equal(count(rows, "Zeta - Human"), 1), "want one Zeta sub-heading:\n%s", strings.Join(rows, "\n"))
		assert.Check(t, cmp.Equal(rows[zetaRow-1], "Zeta - Human"))
		assert.Check(t, cmp.Equal(rows[alphaRow-1], "Alpha - Human"))
		open(d, "b")
		d.m = d.m.Select("c")
		d.send(nil)
		d.step()
		open(d, "c")
		d.m = d.m.Select("missing")
		open(d, "c")
		d.m = d.m.Select("b")
		d.send(nil)
		d.step()
		text = d.content()
		assert.Check(t, cmp.Contains(text, "▶ Beta"))
		assert.Check(t, cmp.Contains(text, "Gamma"))
	})
}

func TestLatePreviewCannotOverwriteSelection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		releaseA := make(chan struct{})
		d := newDriver(t, fixed(
			circleci.Flow{ID: "a", Title: "Alpha"}, circleci.Flow{ID: "b", Title: "Beta"},
		), func(ctx context.Context, id string) (plan.Structure, []circleci.PlanComment, error) {
			if id == "a" {
				select {
				case <-releaseA:
				case <-ctx.Done():
					return plan.Structure{}, nil, ctx.Err()
				}
			}
			return doc("UNIQUE PREVIEW " + id), nil, nil
		})
		d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
		d.send(d.m.Init()())
		d.step()
		d.send(press('j'))
		d.step()
		assert.Check(t, cmp.Contains(d.content(), "UNIQUE PREVIEW b"))
		close(releaseA)
		d.step()
		text := d.content()
		assert.Check(t, cmp.Contains(text, "UNIQUE PREVIEW b"))
		assert.Check(t, !strings.Contains(text, "UNIQUE PREVIEW a"), "a late preview replaced the selected flow's:\n%s", text)
	})
}

func TestLatePreviewForSameIDCannotOverwriteNewRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		started := make(chan struct{})
		var calls atomic.Int32
		d := newDriver(t, fixed(
			circleci.Flow{ID: "a", Title: "Alpha"}, circleci.Flow{ID: "b", Title: "Beta"},
		), func(ctx context.Context, id string) (plan.Structure, []circleci.PlanComment, error) {
			if id == "a" && calls.Add(1) == 1 {
				close(started)
				select {
				case <-release:
					return doc("OBSOLETE CONTENT"), nil, nil
				case <-ctx.Done():
					return plan.Structure{}, nil, ctx.Err()
				}
			}
			return doc("CURRENT CONTENT " + id), nil, nil
		})
		d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
		d.send(d.m.Init()())
		d.step()
		<-started
		d.send(press('j'))
		d.step()
		d.send(press('k'))
		d.step()
		assert.Check(t, cmp.Contains(d.content(), "CURRENT CONTENT a"))
		close(release)
		d.step()
		text := d.content()
		assert.Check(t, cmp.Contains(text, "CURRENT CONTENT a"))
		assert.Check(t, !strings.Contains(text, "OBSOLETE CONTENT"), "an obsolete preview replaced the current one:\n%s", text)
	})
}

func TestEmptyErrorsAndStaleData(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newDriver(t, fixed(), preview)
			d.send(d.m.Init()())
			d.step()
			text := d.content()
			assert.Check(t, cmp.Contains(text, "no open flows"))
			assert.Check(t, cmp.Contains(text, "n starts one"))
		})
	})
	t.Run("loading", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newDriver(t, fixed(), preview)
			assert.Check(t, cmp.Contains(d.content(), "loading flows…"))
		})
	})
	t.Run("initial error recovers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var calls atomic.Int32
			d := newDriver(t, func(context.Context) ([]circleci.Flow, error) {
				if calls.Add(1) == 1 {
					return nil, errors.New("offline")
				}
				return []circleci.Flow{{ID: "a", Title: "Retained"}}, nil
			}, preview)
			d.send(d.m.Init()())
			d.step()
			text := d.content()
			for _, want := range []string{"offline", "flows unavailable", "retrying"} {
				assert.Check(t, cmp.Contains(text, want))
			}
			d.refresh()
			d.step()
			text = d.content()
			assert.Check(t, cmp.Contains(text, "Retained"))
			assert.Check(t, !strings.Contains(text, "offline"), "the error outlived a successful list:\n%s", text)
		})
	})
	t.Run("parents error recovers", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var calls atomic.Int32
			d := newDriver(t, fixed(subPlans...), preview, func(m flowlist.Model) flowlist.Model {
				return m.WithParents(func(context.Context) (map[string]string, error) {
					if calls.Add(1) == 1 {
						return nil, errors.New("plans\noffline")
					}
					return subPlanParents, nil
				})
			})
			d.load()
			d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
			lines := strings.Split(d.content(), "\n")
			assert.Check(t, cmp.Contains(lines[len(lines)-1], "sub-plans unavailable: plans offline"))
			assert.Check(t, !strings.Contains(d.content(), "↳"), "a hint shows without parents:\n%s", d.content())
			d.refresh()
			d.step()
			text := d.content()
			assert.Check(t, !strings.Contains(text, "sub-plans unavailable"), "the error outlived a successful read:\n%s", text)
			assert.Check(t, cmp.Contains(text, "↳ retry-policy"))
		})
	})
	t.Run("list error skips parents", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var calls atomic.Int32
			d := newDriver(t, func(context.Context) ([]circleci.Flow, error) {
				return nil, errors.New("offline")
			}, preview, func(m flowlist.Model) flowlist.Model {
				return m.WithParents(func(context.Context) (map[string]string, error) {
					calls.Add(1)
					return subPlanParents, nil
				})
			})
			d.send(d.m.Init()())
			d.step()
			assert.Check(t, cmp.Equal(calls.Load(), int32(0)))
			text := d.content()
			assert.Check(t, cmp.Contains(text, "flows unavailable"))
			assert.Check(t, !strings.Contains(text, "sub-plans unavailable"), "footer:\n%s", text)
		})
	})
	t.Run("list and preview retain success", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var lists, previews atomic.Int32
			d := newDriver(t, func(context.Context) ([]circleci.Flow, error) {
				if lists.Add(1) == 2 {
					return nil, errors.New("list offline")
				}
				return []circleci.Flow{{ID: "a", Title: "Retained"}}, nil
			}, func(context.Context, string) (plan.Structure, []circleci.PlanComment, error) {
				if previews.Add(1) > 1 {
					return plan.Structure{}, nil, errors.New("preview offline")
				}
				return doc("Retained preview"), nil, nil
			})
			d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
			d.load()
			d.refresh()
			text := d.content()
			for _, want := range []string{"Retained", "Retained preview", "list offline", "stale"} {
				assert.Check(t, cmp.Contains(text, want))
			}
			d.refresh()
			d.step()
			text = d.content()
			for _, want := range []string{"Retained preview", "preview offline", "stale"} {
				assert.Check(t, cmp.Contains(text, want))
			}
		})
	})
	t.Run("revisit keeps stale cache", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newDriver(t, fixed(circleci.Flow{ID: "a", Title: "Alpha"}, circleci.Flow{ID: "b", Title: "Beta"}), replies(map[string][]reply{
				"a": {{text: "Preview a"}, {err: errors.New("preview offline")}},
			}))
			d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
			d.load()
			d.send(press('j'))
			d.step()
			d.send(press('k'))
			d.step()
			text := d.content()
			for _, want := range []string{"Preview a", "Preview error (stale)", "preview offline"} {
				assert.Check(t, cmp.Contains(text, want))
			}
		})
	})
}

// reply is one answer of a fake preview.
type reply struct {
	text     string
	comments []circleci.PlanComment
	err      error
}

// replies is a preview that answers each flow's calls in turn from byID,
// repeating the last answer, or a plan of "Preview <id>" for a flow it has none for.
func replies(byID map[string][]reply) func(context.Context, string) (plan.Structure, []circleci.PlanComment, error) {
	var mu sync.Mutex
	return func(_ context.Context, id string) (plan.Structure, []circleci.PlanComment, error) {
		mu.Lock()
		defer mu.Unlock()
		rs := byID[id]
		if len(rs) == 0 {
			return doc("Preview " + id), nil, nil
		}
		if len(rs) > 1 {
			byID[id] = rs[1:]
		}
		return doc(rs[0].text), rs[0].comments, rs[0].err
	}
}

// renderCall is the width and style of one render.
type renderCall struct {
	width int
	dark  bool
}

// counting has m render with a fake that waits for gate to close, when it
// is not nil, records each call in calls, and renders its plan as one line
// naming the width and style it was given.
func counting(mu *sync.Mutex, calls *[]renderCall, gate <-chan struct{}) func(flowlist.Model) flowlist.Model {
	return func(m flowlist.Model) flowlist.Model {
		return flowlist.WithRender(m, func(s plan.Structure, width int, dark bool) []string {
			if gate != nil {
				<-gate
			}
			mu.Lock()
			defer mu.Unlock()
			*calls = append(*calls, renderCall{width, dark})
			return []string{fmt.Sprintf("%s (w=%d dark=%t)", textOf(s), width, dark)}
		})
	}
}

func TestPreviewRenderCache(t *testing.T) {
	for _, tc := range []struct {
		name      string
		act       func(d *driver)
		wantCalls int
		wantLast  renderCall
	}{
		{
			name: "redraws reuse the render",
			act: func(d *driver) {
				for range 3 {
					d.content()
				}
				d.refresh()
				d.step()           // Same preview text again.
				d.send(press('k')) // Already on the first row.
			},
			wantCalls: 1,
			wantLast:  renderCall{width: 120 - theme.ListWidth - 9, dark: true},
		},
		{
			name: "resize re-renders",
			act: func(d *driver) {
				d.send(tea.WindowSizeMsg{Width: 160, Height: 35})
				d.step() // The render.
			},
			wantCalls: 2,
			wantLast:  renderCall{width: 160 - theme.ListWidth - 9, dark: true},
		},
		{
			name: "background re-renders",
			act: func(d *driver) {
				d.send(tea.BackgroundColorMsg{Color: color.White})
				d.step() // The render.
			},
			wantCalls: 2,
			wantLast:  renderCall{width: 120 - theme.ListWidth - 9},
		},
		{
			name: "revisit at same size does not render",
			act: func(d *driver) {
				d.send(press('j'))
				d.step()
				d.send(press('k'))
				d.step() // a's refetch, with the same text.
			},
			wantCalls: 2,
			wantLast:  renderCall{width: 120 - theme.ListWidth - 9, dark: true},
		},
		{
			name: "revisit after resize renders once",
			act: func(d *driver) {
				d.send(press('j'))
				d.step()
				d.send(tea.WindowSizeMsg{Width: 160, Height: 35})
				d.step() // b's render at 160.
				d.send(press('k'))
				d.step() // a's render at 160 and its refetch, in either order.
				d.step()
			},
			wantCalls: 4,
			wantLast:  renderCall{width: 160 - theme.ListWidth - 9, dark: true},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				var calls []renderCall
				d := newDriver(t, fixed(circleci.Flow{ID: "a", Title: "Alpha"}, circleci.Flow{ID: "b", Title: "Beta"}), preview, counting(&mu, &calls, nil))
				d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
				d.load()
				tc.act(d)
				mu.Lock()
				defer mu.Unlock()
				assert.Check(t, cmp.Len(calls, tc.wantCalls))
				if len(calls) > 0 {
					assert.Check(t, cmp.Equal(calls[len(calls)-1], tc.wantLast))
				}
			})
		})
	}
	// A render for an old size or style must not reach the screen.
	for _, tc := range []struct {
		name   string
		change tea.Msg
		want   string
	}{
		{
			name:   "stale async render dropped on resize",
			change: tea.WindowSizeMsg{Width: 160, Height: 35},
			want:   fmt.Sprintf("w=%d dark=true", 160-theme.ListWidth-9),
		},
		{
			name:   "stale async render dropped on background",
			change: tea.BackgroundColorMsg{Color: color.White},
			want:   fmt.Sprintf("w=%d dark=false", 120-theme.ListWidth-9),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				old := fmt.Sprintf("w=%d dark=true", 120-theme.ListWidth-9)
				release := make(chan struct{})
				var mu sync.Mutex
				var calls []renderCall
				d := newDriver(t, fixed(circleci.Flow{ID: "a", Title: "Alpha"}), preview, counting(&mu, &calls, release))
				d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
				d.send(d.m.Init()())
				d.step()        // The list starts a's fetch, which renders and blocks.
				synctest.Wait() // a's render has started.
				d.send(tc.change)
				close(release)
				d.step() // The fetch, rendered for the old pane.
				text := d.content()
				assert.Check(t, !strings.Contains(text, old), "a render for the old pane shows:\n%s", text)
				d.step() // The render for the new pane.
				text = d.content()
				assert.Check(t, cmp.Contains(text, "Preview a ("+tc.want+")"))
				assert.Check(t, !strings.Contains(text, old), "a render for the old pane shows:\n%s", text)
				mu.Lock()
				defer mu.Unlock()
				assert.Check(t, cmp.Len(calls, 2))
			})
		})
	}
}

func TestPreviewCache(t *testing.T) {
	ab := fixed(circleci.Flow{ID: "a", Title: "Alpha"}, circleci.Flow{ID: "b", Title: "Beta"})
	t.Run("revisit shows cache on same frame", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newDriver(t, ab, preview)
			d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
			d.load()
			d.send(press('j'))
			d.step()
			d.send(press('k'))
			text := d.content()
			assert.Check(t, cmp.Contains(text, "Preview a"))
			assert.Check(t, !strings.Contains(text, "Loading preview…"), "a revisit waits for its fetch:\n%s", text)
		})
	})
	t.Run("refetch replaces changed text", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newDriver(t, ab, replies(map[string][]reply{"a": {{text: "Preview a"}, {text: "Preview a v2"}}}))
			d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
			d.load()
			d.send(press('j'))
			d.step()
			d.send(press('k'))
			d.step()
			assert.Check(t, cmp.Contains(d.content(), "a v2"))
		})
	})
	t.Run("refetch replaces changed comments", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newDriver(t, ab, replies(map[string][]reply{"a": {
				{text: "Preview a"},
				{text: "Preview a", comments: []circleci.PlanComment{{Body: "Fresh note"}}},
			}}))
			d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
			d.load()
			text := d.content()
			assert.Check(t, !strings.Contains(text, "Open comments"), "content:\n%s", text)
			d.send(press('j'))
			d.step()
			d.send(press('k'))
			d.step()
			text = d.content()
			assert.Check(t, cmp.Contains(text, "Open comments"))
			assert.Check(t, cmp.Contains(text, "Fresh note"))
		})
	})
	t.Run("new flow shows loading", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			d := newDriver(t, ab, func(ctx context.Context, id string) (plan.Structure, []circleci.PlanComment, error) {
				if id == "b" {
					<-ctx.Done()
					return plan.Structure{}, nil, ctx.Err()
				}
				return preview(ctx, id)
			})
			d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
			d.load()
			d.send(press('j'))
			text := d.content()
			assert.Check(t, cmp.Contains(text, "Loading preview…"))
			assert.Check(t, !strings.Contains(text, "Preview a"), "the previous flow's preview shows:\n%s", text)
		})
	})
	t.Run("pruned on list", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			a, b := circleci.Flow{ID: "a", Title: "Alpha"}, circleci.Flow{ID: "b", Title: "Beta"}
			var lists atomic.Int32
			d := newDriver(t, func(context.Context) ([]circleci.Flow, error) {
				if lists.Add(1) == 2 {
					return []circleci.Flow{a}, nil
				}
				return []circleci.Flow{a, b}, nil
			}, replies(map[string][]reply{"b": {{text: "Old b"}, {text: "New b"}}}))
			d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
			d.load()
			d.send(press('j'))
			d.step()
			assert.Check(t, cmp.Contains(d.content(), "Old b"))
			d.refresh() // b leaves the list, so a is selected again.
			d.step()
			d.refresh() // b comes back.
			d.step()
			d.send(press('j'))
			text := d.content()
			assert.Check(t, cmp.Contains(text, "Loading preview…"))
			assert.Check(t, !strings.Contains(text, "Old b"), "a pruned flow's preview shows:\n%s", text)
			d.step()
			assert.Check(t, cmp.Contains(d.content(), "New b"))
		})
	})
	t.Run("empty text", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var mu sync.Mutex
			var calls []renderCall
			d := newDriver(t, ab, replies(map[string][]reply{"a": {{text: " \n"}}, "b": {{text: ""}}}), counting(&mu, &calls, nil))
			d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
			d.load()
			assert.Check(t, cmp.Contains(d.content(), "No plan text yet."))
			d.send(press('j'))
			d.step()
			d.send(press('k'))
			assert.Check(t, cmp.Contains(d.content(), "No plan text yet."))
			d.step()
			assert.Check(t, cmp.Contains(d.content(), "No plan text yet."))
			mu.Lock()
			defer mu.Unlock()
			assert.Check(t, cmp.Len(calls, 0))
		})
	})
}

func TestPhase(t *testing.T) {
	human := []circleci.Transition{{Actor: "human", Event: circleci.AddressComments}}
	review := []circleci.Transition{{Actor: "session", TaskCategory: "review-plan", IsDispatched: true}}
	for _, tc := range []struct {
		name string
		flow circleci.Flow
		want string
	}{
		{
			name: "bare word",
			flow: circleci.Flow{State: "Planning"},
			want: "",
		},
		{
			name: "an old name, as given",
			flow: circleci.Flow{State: "planning - human", Next: human, WaitingOn: "human"},
			want: "planning - human",
		},
		{
			name: "empty",
			flow: circleci.Flow{State: "", Next: human, WaitingOn: "human"},
			want: "",
		},
		{
			name: "integrate",
			flow: circleci.Flow{State: "integrate", Next: review, WaitingOn: "session"},
			want: "Integrating",
		},
		{
			name: "refine-units",
			flow: circleci.Flow{State: "refine-units", Next: review, WaitingOn: "daemon"},
			want: "Planning",
		},
		{
			name: "waiting on blockers",
			flow: circleci.Flow{State: "build", WaitingOn: "blockers"},
			want: "",
		},
		{
			name: "not started",
			flow: circleci.Flow{State: "init", Next: review, WaitingOn: "session"},
			want: "",
		},
		{
			name: "init, waiting on you to start it",
			flow: circleci.Flow{State: "init", Next: human, WaitingOn: "human"},
			want: "Not started",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Check(t, cmp.Equal(flowlist.Phase(tc.flow), tc.want))
		})
	}
}

func TestCapitalize(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty",
		},
		{
			name: "lower word",
			in:   "planning",
			want: "Planning",
		},
		{
			name: "hyphenated",
			in:   "stand-by",
			want: "Stand-by",
		},
		{
			name: "later words keep case",
			in:   "custom phase",
			want: "Custom phase",
		},
		{
			name: "already capitalized",
			in:   "Not Started",
			want: "Not Started",
		},
		{
			name: "digit first",
			in:   "2nd pass",
			want: "2nd pass",
		},
		{
			name: "punctuation first",
			in:   "-x",
			want: "-x",
		},
		{
			name: "uncased script",
			in:   "界",
			want: "界",
		},
		{
			name: "multi-byte letter",
			in:   "école",
			want: "École",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Check(t, cmp.Equal(flowlist.Capitalize(tc.in), tc.want))
		})
	}
}

func TestGroupsAndRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now()
		human := []circleci.Transition{{Actor: "human", Event: circleci.AddressComments, IsRequired: true}}
		session := func(task string) []circleci.Transition {
			return []circleci.Transition{{Actor: "session", TaskCategory: task, IsDispatched: true, IsRequired: true}}
		}
		flows := []circleci.Flow{
			// No waiting_on: Other, whatever the state.
			{ID: "other", Title: "Other plan", State: "Custom exact state"},
			{ID: "bot", Title: "Bot plan", State: "Reviewing - Bot"},
			// Not started: init, not waiting on you.
			{ID: "new", Title: "New plan", State: "init", WaitingOn: "session", Next: session("early-plan")},
			{ID: "agent", Title: "Agent plan", State: "refine-proposal", WaitingOn: "session", Next: session("review-plan")},
			{ID: "untitled", State: "build", WaitingOn: "session", Next: session("build-unit")},
			{ID: "built", Title: "Built", State: "build", WaitingOn: "human", Task: &circleci.FlowTask{ID: "t"}, Next: human},
			{
				ID: "human", Title: "Planned", State: "refine-proposal", WaitingOn: "human", UpdatedAt: now,
				SessionID: "s1", Task: &circleci.FlowTask{ID: "t1", Category: "build-unit"},
				ApplicableEvents: []circleci.FlowEvent{circleci.AddressComments},
				Next:             human,
			},
			// Old names wait on you too, each a sub-group of its own after
			// Planning and Building.
			{ID: "zeta", Title: "Zeta", State: "Zeta - Human", WaitingOn: "human", Next: human},
			{ID: "alpha", Title: "Alpha", State: "Alpha - Human", WaitingOn: "human", Next: human},
			{ID: "old", Title: "Old name", State: "Planning - Human", WaitingOn: "human", Next: human},
			{ID: "long-state", Title: "Long state", State: "Custom " + strings.Repeat("state ", 20)},
			{ID: "blank-state", Title: "Blank state", State: ""},
			{ID: "refined", Title: "Refined", State: "refine-units", WaitingOn: "human", Next: human},
			{ID: "building", Title: "Building new", State: "build", WaitingOn: "daemon"},
			{ID: "held", Title: "Held", State: "build", WaitingOn: "blockers"},
			{ID: "parent", Title: "Parent", State: "build", WaitingOn: "sub-plans"},
			{ID: "ended", Title: "Ended", State: "ended", Phase: circleci.PhaseEnded, Outcome: "canceled"},
			{ID: "merging", Title: "Merging", State: "integrate", WaitingOn: "human", Next: []circleci.Transition{{Actor: "human", Action: "merge-pr", IsRequired: true}}},
			{ID: "merged", Title: "Merged", State: "ended", Phase: circleci.PhaseEnded, Outcome: "merged"},
			// A plan that needs ctrl+s to start is found under Needs your
			// review, not Not started.
			{ID: "start", Title: "Start me", State: "init", WaitingOn: "human", Next: []circleci.Transition{{Actor: "human", Event: circleci.Prioritize, IsRequired: true}}},
			{ID: "unknown-actor", Title: "Unknown actor", State: "build", WaitingOn: "someone"},
		}
		d := newDriver(t, fixed(flows...), func(context.Context, string) (plan.Structure, []circleci.PlanComment, error) {
			prose := plan.Structure{Sections: []plan.Section{{Heading: "1. Outcome", Blocks: []plan.Block{
				{Type: "heading", Text: "# Markdown heading"},
				{Type: "paragraph", Text: "**Plan prose**"},
				{Type: "paragraph", Text: strings.Repeat("界", 150)},
			}}}}
			return prose, []circleci.PlanComment{
				{Body: "Please clarify", QuotedText: "Plan prose"},
				{Body: "RESOLVED SECRET", ResolvedAt: &now},
			}, nil
		})
		d.load()
		rows := listRows(d)
		all := strings.Join(rows, "\n")
		for _, want := range []string{"flows", "Needs your review  8", "With agent  3", "Not started  1", "Other  9", "Custom exact state", "Reviewing - bot", "Untitled plan"} {
			assert.Check(t, cmp.Contains(all, want))
		}
		index := func(row string) int {
			t.Helper()
			for i := len(rows) - 1; i >= 0; i-- {
				// The last match, so a title is not taken for the
				// sub-heading of the same name above it.
				if strings.TrimPrefix(rows[i], "▶ ") == row {
					return i
				}
			}
			t.Fatalf("no row %q:\n%s", row, all)
			return -1
		}
		order := []string{"Planned", "Built", "Zeta", "Alpha", "Agent plan", "New plan", "Other plan", "Bot plan"}
		for i := 1; i < len(order); i++ {
			assert.Check(t, index(order[i-1]) < index(order[i]), "%q is not before %q:\n%s", order[i-1], order[i], all)
		}
		// One sub-heading a step: refine-proposal and refine-units are
		// both Planning.
		planned := index("Planned")
		assert.Check(t, cmp.Equal(rows[planned+2], "Refined"), "rows:\n%s", all)
		review := rows[index("Needs your review  8"):index("With agent  3")]
		assert.Check(t, cmp.Equal(count(review, "Planning"), 1), "want one Planning sub-heading:\n%s", all)
		assert.Check(t, cmp.Equal(count(review, "Building"), 1), "want one Building sub-heading:\n%s", all)
		// Waiting on you is Needs your review whatever the state: an
		// action such as merge-pr, and an init plan waiting on you to
		// start it.
		for _, title := range []string{"Refined", "Merging", "Start me", "Old name"} {
			assert.Check(t, slices.Contains(review, title), "%q is not under Needs your review:\n%s", title, all)
		}
		// A session or factory is With agent.
		agent := rows[index("With agent  3"):index("Not started  1")]
		for _, title := range []string{"Agent plan", "Untitled plan", "Building new"} {
			assert.Check(t, slices.Contains(agent, title), "%q is not under With agent:\n%s", title, all)
		}
		// Blockers, sub-plans, nobody and an actor chunk does not know are
		// Other, labelled by step and by outcome, with who they wait on.
		for _, title := range []string{"Held", "Parent", "Ended", "Merged", "Unknown actor", "Other plan"} {
			assert.Check(t, index(title) > index("Other  9"), "%q is not under Other:\n%s", title, all)
		}
		assert.Check(t, cmp.Equal(rows[index("Held")+1], "Building · waiting on blockers"), "rows:\n%s", all)
		assert.Check(t, cmp.Equal(rows[index("Parent")+1], "Building · waiting on sub-plans"), "rows:\n%s", all)
		assert.Check(t, cmp.Equal(rows[index("Unknown actor")+1], "Building"), "rows:\n%s", all)
		assert.Check(t, cmp.Equal(rows[index("Ended")+1], "Canceled"), "rows:\n%s", all)
		assert.Check(t, cmp.Equal(rows[index("Merged")+1], "Done"), "rows:\n%s", all)
		// Each sub-heading is directly above its first title. An old name
		// is a sub-group of its own, after Planning and Building.
		for title, heading := range map[string]string{
			"Planned": "Planning", "Built": "Building", "Zeta": "Zeta - Human", "Alpha": "Alpha - Human",
			"Old name": "Planning - Human", "Merging": "Integrating", "Start me": "Not started",
		} {
			assert.Check(t, cmp.Equal(rows[index(title)-1], heading), "rows:\n%s", all)
		}
		assert.Check(t, index("Built") < index("Old name"), "rows:\n%s", all)
		// Not started and Other have no sub-headings: only titles and details.
		// Only Other names the state, since no heading does; an empty one is unknown.
		other := index("Other  9")
		assert.Check(t, cmp.DeepEqual(rows[other+1:other+5], []string{"Other plan", "Custom exact state", "Bot plan", "Reviewing - bot"}), "rows:\n%s", all)
		assert.Check(t, cmp.Equal(rows[index("Blank state")+1], "Unknown"), "rows:\n%s", all)
		longState := rows[index("Long state")+1]
		assert.Check(t, strings.HasPrefix(longState, "Custom state state"), "rows:\n%s", all)
		assert.Check(t, strings.HasSuffix(longState, "…"), "a long state is not truncated:\n%s", all)
		notStarted := index("Not started  1")
		assert.Check(t, cmp.DeepEqual(rows[notStarted+1:notStarted+3], []string{"New plan", ""}), "rows:\n%s", all)
		// The row details: task category, claimed and updated-ago, each only
		// when there is one.
		// The details start the row; only the sub-heading above says the phase.
		assert.Check(t, strings.HasPrefix(rows[planned+1], "build-unit"), "rows:\n%s", all)
		assert.Check(t, cmp.Contains(rows[planned+1], "build-unit"))
		assert.Check(t, cmp.Contains(rows[planned+1], "claimed"))
		assert.Check(t, cmp.Contains(rows[planned+1], "just now"))
		assert.Check(t, cmp.Equal(rows[index("Built")+1], ""), "a flow with no details keeps a blank second row:\n%s", all)
		assert.Check(t, !strings.Contains(all, "ago"), "a zero UpdatedAt shows an age:\n%s", all)

		for _, size := range []tea.WindowSizeMsg{{Width: 50, Height: 20}, {Width: 80, Height: 24}, {Width: 120, Height: 35}, {Width: 1, Height: 1}, {Width: 100, Height: 2}} {
			for _, bg := range []color.Color{color.White, color.Black} {
				d.send(size)
				d.send(tea.BackgroundColorMsg{Color: bg})
				d.m = d.m.WithNote("Unsent draft: " + strings.Repeat("界", 200) + "\nunsafe\x1b[2J")
				text := d.content()
				lines := strings.Split(text, "\n")
				assert.Assert(t, len(lines) <= size.Height, "height %d exceeds %d", len(lines), size.Height)
				for _, line := range lines {
					assert.Assert(t, ansi.StringWidth(line) <= size.Width, "width %d exceeds %d: %q", ansi.StringWidth(line), size.Width, line)
				}
				// The help bar, then the host's note under it; why the
				// claimed flow can't be resumed is the host's to show.
				noResumeLine(t, text)
				assert.Check(t, cmp.Equal(d.m.ResumeLine(), "Waiting on you · claimed by session s1"))
				if size.Width == 50 {
					for _, not := range []string{"preview", "Markdown heading", "Please clarify"} {
						assert.Check(t, !strings.Contains(text, not), "%q shows at width 50:\n%s", not, text)
					}
					assert.Check(t, cmp.Contains(lines[len(lines)-3], "n new plan"))
					assert.Check(t, !strings.Contains(text, "runs"), "the help names runs:\n%s", text)
				}
				if size.Width >= 80 && size.Height > 2 {
					for _, want := range []string{"preview · human", "Open comments (not plan text)", "> Please clarify", "Markdown heading", "Plan prose"} {
						assert.Check(t, cmp.Contains(text, want))
					}
					for _, not := range []string{"RESOLVED SECRET", "# Markdown", "**Plan prose**"} {
						assert.Check(t, !strings.Contains(text, not), "%q shows in the preview:\n%s", not, text)
					}
					assert.Check(t, cmp.Contains(lines[len(lines)-3], "q quit"))
				}
				if size.Width == 50 || (size.Width >= 80 && size.Height > 2) {
					assert.Check(t, cmp.Contains(lines[len(lines)-2], "Unsent draft"))
					assert.Check(t, cmp.Contains(lines[len(lines)-1], "unsafe"))
					assert.Check(t, !strings.Contains(lines[len(lines)-1], "\x1b[2J"))
				}
				if size.Width >= 80 && size.Height > 2 {
					d.m = d.m.WithNote("a\n\n b ")
					lines := strings.Split(d.content(), "\n")
					assert.Check(t, cmp.Equal(strings.TrimSpace(lines[len(lines)-2]), "a"))
					assert.Check(t, cmp.Equal(strings.TrimSpace(lines[len(lines)-1]), "b"))
					assert.Check(t, cmp.Contains(lines[len(lines)-3], "q quit"))
				}
			}
		}
	})
}

func TestProgressRows(t *testing.T) {
	five, two, zero := 5, 2, 0
	long := strings.Repeat("Addressing findings ", 10)
	for _, tc := range []struct {
		name        string
		flow        circleci.Flow
		wantRow     string // the second row starts with this
		notInRow    []string
		cut         bool // the second row is cut to one line
		wantPreview []string
		notPreview  []string
		before      [2]string // in the preview, the first comes before the second
	}{
		{
			name: "summary replaces the task category",
			flow: circleci.Flow{
				Task:     &circleci.FlowTask{ID: "t", Category: "build-unit"},
				Progress: &circleci.FlowProgress{Summary: "Building unit 2 of 5", DoneUnits: &two, Units: &five},
			},
			wantRow:  "Building unit 2 of 5 · 2/5 units",
			notInRow: []string{"build-unit"},
		},
		{
			name:    "no summary, waits on blockers",
			flow:    circleci.Flow{WaitingOn: "blockers", Progress: &circleci.FlowProgress{}},
			wantRow: "Building · waiting on blockers",
		},
		{
			name:    "no summary, waits on sub-plans",
			flow:    circleci.Flow{WaitingOn: "sub-plans", Progress: &circleci.FlowProgress{}},
			wantRow: "Building · waiting on sub-plans",
		},
		{
			name: "no summary, waits on session: task category",
			flow: circleci.Flow{
				WaitingOn: "session", Task: &circleci.FlowTask{ID: "t", Category: "build-unit"},
				Progress: &circleci.FlowProgress{},
			},
			wantRow: "build-unit",
		},
		{
			name:     "older conductor: today's row",
			flow:     circleci.Flow{Task: &circleci.FlowTask{ID: "t", Category: "build-unit"}},
			wantRow:  "build-unit",
			notInRow: []string{"units", "waiting on"},
		},
		{
			name:     "no unit count when unit_count is 0",
			flow:     circleci.Flow{Progress: &circleci.FlowProgress{Summary: "Writing units", Units: &zero}},
			wantRow:  "Writing units",
			notInRow: []string{"units ·", "/0"},
		},
		{
			name:    "absent done count counts as 0",
			flow:    circleci.Flow{Progress: &circleci.FlowProgress{Summary: "Building unit 1 of 5", Units: &five}},
			wantRow: "Building unit 1 of 5 · 0/5 units",
		},
		{
			name:    "a long summary is cut to one row",
			flow:    circleci.Flow{Progress: &circleci.FlowProgress{Summary: long, DoneUnits: &two, Units: &five}},
			wantRow: "Addressing findings Addressing",
			cut:     true,
		},
		{
			name:        "preview says who and why",
			flow:        circleci.Flow{WaitingOn: "session", WaitingOnWhy: "the session builds Unit 2: lexer"},
			wantPreview: []string{"Waiting on session", "the session builds Unit 2: lexer"},
			before:      [2]string{"Waiting on session", "Plan"},
		},
		{
			name:        "preview with no why",
			flow:        circleci.Flow{WaitingOn: "human"},
			wantPreview: []string{"Waiting on human"},
		},
		{
			name:       "no waiting_on: no block",
			flow:       circleci.Flow{},
			notPreview: []string{"Waiting on"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := tc.flow
				f.ID, f.Title, f.State = "f", "The flow", "build"
				if f.Next == nil {
					f.Next = waitAgent
				}
				// A row checked for its details waits on a session unless
				// the case says otherwise, so it lists under With agent,
				// whose rows do not say the state.
				if f.WaitingOn == "" && tc.wantRow != "" {
					f.WaitingOn = "session"
				}
				d := newDriver(t, fixed(f), preview)
				d.load()
				rows := listRows(d)
				all := strings.Join(rows, "\n")
				i := slices.IndexFunc(rows, func(r string) bool { return strings.TrimPrefix(r, "▶ ") == "The flow" })
				assert.Assert(t, i >= 0 && i+2 < len(rows), "rows:\n%s", all)
				row := rows[i+1]
				if tc.wantRow != "" {
					assert.Check(t, strings.HasPrefix(row, tc.wantRow), "row %q", row)
				}
				for _, not := range tc.notInRow {
					assert.Check(t, !strings.Contains(row, not), "row %q has %q", row, not)
				}
				if tc.cut {
					assert.Check(t, strings.HasSuffix(row, "…"), "row %q is not cut", row)
					assert.Check(t, cmp.Equal(rows[i+2], ""), "the flow takes more than two rows:\n%s", all)
				}
				d.send(tea.WindowSizeMsg{Width: 120, Height: 40})
				text := d.content()
				for _, w := range tc.wantPreview {
					assert.Check(t, cmp.Contains(text, w))
				}
				for _, not := range tc.notPreview {
					assert.Check(t, !strings.Contains(text, not), "%q shows:\n%s", not, text)
				}
				if tc.before[0] != "" {
					first, second := strings.Index(text, tc.before[0]), strings.Index(text, tc.before[1])
					assert.Check(t, first >= 0 && first < second, "%q is not before %q:\n%s", tc.before[0], tc.before[1], text)
				}
			})
		})
	}
}

func TestSubHeadingCase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDriver(t, fixed(
			circleci.Flow{ID: "p", Title: "Lower planning", State: "planning - human", Next: waitHuman, WaitingOn: "human"},
			circleci.Flow{ID: "p2", Title: "Upper planning", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"},
			circleci.Flow{ID: "s", Title: "Parent", State: "stand-by", Next: waitHuman, WaitingOn: "human"},
			circleci.Flow{ID: "c", Title: "Custom", State: "custom phase - human", Next: waitHuman, WaitingOn: "human"},
			circleci.Flow{ID: "r", Title: "Ready", State: "ready", Next: waitHuman, WaitingOn: "human"},
			circleci.Flow{ID: "n", Title: "Numbered", State: "2nd pass - human", Next: waitHuman, WaitingOn: "human"},
			circleci.Flow{ID: "p3", Title: "Shouted planning", State: "PLANNING - HUMAN", Next: waitHuman, WaitingOn: "human"},
		), preview)
		d.load()
		rows := listRows(d)
		all := strings.Join(rows, "\n")
		// Each sub-heading is directly above its first title, its first
		// letter upper-cased and the rest as that flow spells it. Factory's
		// states are labelled by step; any other state is shown as given.
		for title, heading := range map[string]string{
			"Upper planning": "Planning",
			"Lower planning": "Planning - human",
			"Parent":         "Standing by",
			"Custom":         "Custom phase - human",
			"Numbered":       "2nd pass - human",
		} {
			// The selected flow's row keeps its marker in listRows.
			i := slices.IndexFunc(rows, func(r string) bool { return strings.TrimPrefix(r, "▶ ") == title })
			assert.Assert(t, i > 0, "no row %q:\n%s", title, all)
			assert.Check(t, cmp.Equal(rows[i-1], heading), "rows:\n%s", all)
		}
		// ready is Planning too, under the one sub-heading.
		assert.Check(t, cmp.Equal(count(rows, "Planning"), 1), "rows:\n%s", all)
		// Spellings that differ only in case still share one sub-heading.
		assert.Check(t, cmp.Equal(count(rows, "Planning - human"), 1), "rows:\n%s", all)
		assert.Check(t, cmp.Equal(count(rows, "PLANNING - HUMAN"), 0), "rows:\n%s", all)
	})
}

func TestSubPlanRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDriver(t, fixed(subPlans...), preview, parents(subPlanParents))
		d.load()
		rows, titles := listRows(d), titleRows(d)
		all := strings.Join(rows, "\n")
		agent := slices.Index(rows, "With agent  6")
		assert.Assert(t, agent >= 0 && rows[agent+1] == "Building", "rows:\n%s", all)
		// A sub-plan counts once, in its own section, whether or not its parent is there.
		assert.Check(t, cmp.Equal(count(rows, "Needs your review  2"), 1), "rows:\n%s", all)
		var building []string
		for i := agent + 2; i < len(titles) && titles[i] != ""; i += 2 {
			building = append(building, titles[i])
		}
		// Siblings stay in order, a grandchild is indented twice, and a
		// parent in another sub-group or not listed means no indent.
		assert.Check(t, cmp.DeepEqual(building, []string{"retry-policy", "  retry-config", "    retry-jitter", "  retry-backoff", "orphan", "retry-docs-site"}), "rows:\n%s", strings.Join(titles, "\n"))
		detail := func(title string) string {
			t.Helper()
			i := slices.IndexFunc(rows, func(r string) bool { return strings.TrimPrefix(r, "▶ ") == title })
			assert.Assert(t, i >= 0, "no row %q:\n%s", title, all)
			return rows[i+1]
		}
		assert.Check(t, cmp.Contains(detail("retry-docs-site"), "↳ retry-docs"))
		assert.Check(t, cmp.Contains(detail("retry-docs"), "↳ retry-policy"))
		assert.Check(t, strings.HasPrefix(detail("retry-config"), "↳ retry-policy"), "rows:\n%s", all)
		assert.Check(t, !strings.Contains(detail("orphan"), "↳"), "rows:\n%s", all)
		// A sub-plan stays in its own group, unindented, in stable order.
		planning := slices.Index(rows, "Planning")
		assert.Check(t, cmp.DeepEqual([]string{titles[planning+1], titles[planning+3]}, []string{"retry-docs", "other"}), "rows:\n%s", all)

		plain := newDriver(t, fixed(subPlans...), preview)
		plain.load()
		without := newDriver(t, fixed(subPlans...), preview, parents(nil))
		without.load()
		assert.Check(t, cmp.DeepEqual(listRows(without), listRows(plain)))

		// Indented rows and long hints fit every size.
		long := append(slices.Clone(subPlans), circleci.Flow{ID: "long", Title: strings.Repeat("界", 80), State: "build", Next: waitAgent, WaitingOn: "session"})
		withLong := maps.Clone(subPlanParents)
		withLong["long"] = "deep"
		d = newDriver(t, fixed(long...), preview, parents(withLong))
		d.load()
		for _, size := range []tea.WindowSizeMsg{{Width: 50, Height: 20}, {Width: 80, Height: 24}, {Width: 120, Height: 35}, {Width: 1, Height: 1}, {Width: 100, Height: 2}} {
			for _, bg := range []color.Color{color.White, color.Black} {
				d.send(size)
				d.send(tea.BackgroundColorMsg{Color: bg})
				lines := strings.Split(d.content(), "\n")
				assert.Assert(t, len(lines) <= size.Height, "height %d exceeds %d", len(lines), size.Height)
				for _, line := range lines {
					assert.Assert(t, ansi.StringWidth(line) <= size.Width, "width %d exceeds %d: %q", ansi.StringWidth(line), size.Width, line)
				}
			}
		}
	})
}

func TestLongListKeepsSelectedRowVisible(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var flows []circleci.Flow
		for i := range 80 {
			flows = append(flows, circleci.Flow{ID: fmt.Sprintf("id-%d", i), Title: fmt.Sprintf("Title-%02d", i), State: "refine-proposal", Next: waitHuman, WaitingOn: "human"})
		}
		d := newDriver(t, fixed(flows...), preview)
		d.load()
		d.m = d.m.Select("id-79")
		d.send(nil)
		d.step()
		for _, size := range []tea.WindowSizeMsg{{Width: 80, Height: 24}, {Width: 120, Height: 35}} {
			d.send(size)
			if size.Width != 80 {
				d.step() // The preview's render at the new width.
			}
			text := d.content()
			assert.Check(t, cmp.Contains(text, "▶ Title-79"))
			assert.Check(t, !strings.Contains(text, "Title-00"), "the list did not scroll to the selected row:\n%s", text)
			open(d, "id-79")
		}
		// The selected flow's blank detail row stays in view, directly above the
		// pane's bottom border.
		d.send(tea.WindowSizeMsg{Width: 50, Height: 24})
		lines := strings.Split(d.content(), "\n")
		i := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "▶ Title-79") })
		assert.Assert(t, i >= 0 && i+2 < len(lines), "lines:\n%s", strings.Join(lines, "\n"))
		assert.Check(t, cmp.Equal(strings.Trim(lines[i+1], "│ "), ""), "lines:\n%s", strings.Join(lines, "\n"))
		assert.Check(t, strings.HasPrefix(lines[i+2], "╰"), "the detail row scrolled off:\n%s", strings.Join(lines, "\n"))
	})
}

func TestRefreshCoalescesAndCancellationStopsRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		started := make(chan struct{})
		d := newDriver(t, func(ctx context.Context) ([]circleci.Flow, error) {
			calls.Add(1)
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}, preview)
		d.send(d.m.Init()())
		<-started
		for range 20 {
			d.send(d.m.Refresh()())
		}
		assert.Equal(t, calls.Load(), int32(1), "overlapping list requests")
		d.cancel()
		assert.Check(t, cmp.Nil(d.m.Refresh()()), "Refresh after cancellation returned a message")
		_, cmd := d.m.Update(press('n'))
		assert.Check(t, cmd == nil, "Update returned a command after cancellation")
	})
}

func TestPollRefreshesAfterFiveSecondsAndStopsOnCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		d := newDriver(t, func(context.Context) ([]circleci.Flow, error) {
			calls.Add(1)
			return nil, nil
		}, preview)
		d.send(d.m.Init()())
		d.step()
		start := time.Now()
		poll := d.next()
		assert.Equal(t, time.Since(start), 5*time.Second, "polled other than five seconds after the list came back")
		d.send(poll)
		d.step()
		assert.Equal(t, calls.Load(), int32(2))
		// The next poll's timer is running: cancelling ends it without
		// waiting it out.
		start = time.Now()
		d.cancel()
		d.wg.Wait()
		assert.Equal(t, time.Since(start), time.Duration(0), "the poll waited out its timer after cancellation")
	})
}

// Flows is the flows the last refresh read, as a copy the caller may change.
func TestFlowsIsTheLastReadCopied(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var call atomic.Int32
		a := circleci.Flow{ID: "a1", Title: "Fix parser", State: "refine-proposal", Next: waitHuman, WaitingOn: "human"}
		b := circleci.Flow{ID: "b2", Title: "Build it", State: "build", Next: waitAgent, WaitingOn: "session"}
		d := newDriver(t, func(context.Context) ([]circleci.Flow, error) {
			if call.Add(1) == 1 {
				return []circleci.Flow{a}, nil
			}
			return []circleci.Flow{a, b}, nil
		}, preview)
		assert.Check(t, cmp.Len(d.m.Flows(), 0))
		d.load()
		d.refresh()
		d.step()

		got := d.m.Flows()
		assert.DeepEqual(t, got, []circleci.Flow{a, b})
		got[0].Title = "changed"
		assert.Check(t, cmp.Equal(d.m.Flows()[0].Title, "Fix parser"))
	})
}

// doc is a plan of an Outcome holding text as a paragraph, or no plan when
// text is blank.
func doc(text string) plan.Structure {
	if strings.TrimSpace(text) == "" {
		return plan.Structure{}
	}
	return plan.Structure{Sections: []plan.Section{{Heading: "1. Outcome", Blocks: []plan.Block{{Type: "paragraph", Text: text}}}}}
}

// textOf is the text of the first block of doc's Outcome.
func textOf(s plan.Structure) string { return s.Sections[0].Blocks[0].Text }

func TestPreviewShowsTheLogoWithNoFlowSelected(t *testing.T) {
	const logoFragment = "|_| |_|\\__,_|"
	const hint = "Select a flow to preview."
	{
		for _, tc := range []struct {
			name string
			w, h int
			logo bool
		}{
			{
				name: "wide and tall",
				w:    120,
				h:    35,
				logo: true,
			},
			{
				name: "pane exactly logo wide",
				w:    67, // pane 30
				h:    35,
				logo: true,
			},
			{
				name: "pane one column narrower",
				w:    66, // pane 29
				h:    35,
				logo: false,
			},
			{
				name: "content exactly 7 rows",
				w:    120,
				h:    10,
				logo: true,
			},
			{
				name: "content 6 rows",
				w:    120,
				h:    9,
				logo: false,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					d := newDriver(t, fixed(), preview)
					d.send(d.m.Init()())
					d.step()
					d.send(tea.WindowSizeMsg{Width: tc.w, Height: tc.h})
					text := d.content()
					assert.Check(t, cmp.Contains(text, hint))
					assert.Check(t, cmp.Equal(strings.Contains(text, logoFragment), tc.logo))
				})
			})
		}

		t.Run("selected flow has no logo", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newDriver(t, fixed(circleci.Flow{ID: "a", Title: "A"}), preview)
				d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
				d.load()
				assert.Check(t, !strings.Contains(d.content(), logoFragment))
			})
		})
		t.Run("while the list loads", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d := newDriver(t, fixed(circleci.Flow{ID: "a", Title: "A"}), preview)
				d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
				text := d.content()
				assert.Check(t, cmp.Contains(text, logoFragment))
				assert.Check(t, cmp.Contains(text, hint))
			})
		})
		t.Run("logo follows the background", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fgSeq := func(c color.Color) string {
					s := lipgloss.NewStyle().Foreground(c).Render("x")
					b, _, _ := strings.Cut(s, "x")
					return b
				}
				d := newDriver(t, fixed(), preview)
				d.send(d.m.Init()())
				d.step()
				d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
				d.send(tea.BackgroundColorMsg{Color: color.Black})
				raw := d.m.Content()
				assert.Check(t, cmp.Contains(raw, fgSeq(theme.Yellow)))
				assert.Check(t, !strings.Contains(raw, fgSeq(theme.Navy)))
				d.send(tea.BackgroundColorMsg{Color: color.White})
				raw = d.m.Content()
				assert.Check(t, cmp.Contains(raw, fgSeq(theme.Navy)))
				assert.Check(t, !strings.Contains(raw, fgSeq(theme.Yellow)))
			})
		})
	}
}

func TestFocusRing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDriver(t, fixed(circleci.Flow{ID: "a", Title: "A"}), preview)
		d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
		d.load()

		// A ring of one: every key press is at the edge, both ways, and tab does nothing here.
		assert.Check(t, d.m.FocusEdge(false))
		assert.Check(t, d.m.FocusEdge(true))
		for _, k := range []tea.KeyPressMsg{press(tea.KeyTab), {Code: tea.KeyTab, Mod: tea.ModShift}} {
			_, cmd := d.m.Update(k)
			assert.Check(t, cmd == nil, "%s did something", k.String())
		}
		assert.Check(t, !strings.Contains(d.content(), "tab chat"), "tab chat is offered with no chat")

		// A modal interaction is never at the edge: the key list, the delete question, full screen.
		d.send(press('?'))
		assert.Check(t, !d.m.FocusEdge(false) && !d.m.FocusEdge(true), "the key list is at the edge")
		d.send(press('?'))
		d.send(press('X'))
		assert.Check(t, !d.m.FocusEdge(false), "the delete question is at the edge")
		d.send(press('n')) // anything but y answers no
		d.send(ctrlX)
		assert.Assert(t, d.m.Zoomed())
		d.step() // render at the full width
		assert.Check(t, !d.m.FocusEdge(false), "full screen is at the edge")
		d.send(ctrlX)
		assert.Check(t, d.m.FocusEdge(false))

		// The hint names the chat once the host says it follows the list.
		d.m = d.m.WithChatKey().WithChatStop(true)
		assert.Check(t, cmp.Contains(d.content(), "tab chat"))
		// The footer drops the ctrl+x hint first, so it shows only with room to spare.
		d.send(tea.WindowSizeMsg{Width: 140, Height: 35})
		assert.Check(t, cmp.Contains(d.content(), "ctrl+x full screen preview"))
		d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
		d.m = d.m.WithChatStop(false)
		assert.Check(t, !strings.Contains(d.content(), "tab chat"))

		// FocusEnd has only one control to give the keyboard to, and moves nothing.
		before := d.content()
		var cmd tea.Cmd
		d.m, cmd = d.m.FocusEnd(false)
		assert.Check(t, cmd == nil)
		assert.Check(t, cmp.Equal(d.content(), before))
	})
}

func TestSetKeyboardOffDrawsNoFocusedPane(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDriver(t, fixed(circleci.Flow{ID: "a", Title: "A"}), preview)
		d.send(tea.WindowSizeMsg{Width: 120, Height: 35})
		d.load()
		on := d.m.Content()
		d.m, _ = d.m.SetKeyboard(false)
		off := d.m.Content()
		assert.Check(t, off != on, "the list pane draws the same without the keyboard")
		// The list's pane border is now the preview's quiet border colour.
		borders := func(s string) []string { // the styling before each │ of a body row
			var out []string
			for _, m := range regexp.MustCompile(`((?:\x1b\[[0-9;:]*m)*)│`).FindAllStringSubmatch(strings.Split(s, "\n")[2], -1) {
				out = append(out, m[1])
			}
			return out
		}
		got, was := borders(off), borders(on)
		assert.Assert(t, len(got) >= 4 && len(was) >= 4, "borders: %q %q", got, was)
		assert.Check(t, got[0] != was[0], "the list border did not change")
		assert.Check(t, cmp.Equal(got[0], got[len(got)-1]), "the list border is not the preview's quiet colour: %q", got)
		d.m, _ = d.m.SetKeyboard(true)
		assert.Check(t, cmp.Equal(d.m.Content(), on))
	})
}
