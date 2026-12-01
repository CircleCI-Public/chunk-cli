package signoff_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/signoff"
)

// recorder is a Post that keeps the runs it is given, and an exec function
// that keeps the commands it was asked to run and answers each by name.
type recorder struct {
	mu     sync.Mutex
	posted []circleci.CheckRun
	ran    []string
	// exec answers a command by its name; nil means exit 0.
	exec func(name string) (exitCode int, err error)
	// shardsRan names each command RunShards was called for.
	shardsRan []string
	// shards answers a parallel command by its name.
	shards func(ctx context.Context, name string) []signoff.Shard
}

func (r *recorder) runShards(ctx context.Context, c config.Command) []signoff.Shard {
	r.mu.Lock()
	r.shardsRan = append(r.shardsRan, c.Name)
	answer := r.shards
	r.mu.Unlock()
	return answer(ctx, c.Name)
}

func (r *recorder) post(_ context.Context, run circleci.CheckRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.posted = append(r.posted, run)
	return nil
}

// execFn runs a script of the form "cd 'dir' && <name>".
func (r *recorder) execFn(_ context.Context, script string) (string, string, int, error) {
	_, name, _ := strings.Cut(script, " && ")
	r.mu.Lock()
	r.ran = append(r.ran, name)
	answer := r.exec
	r.mu.Unlock()
	if answer == nil {
		return "", "", 0, nil
	}
	exitCode, err := answer(name)
	return "", "", exitCode, err
}

func (r *recorder) names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var names []string
	for _, run := range r.posted {
		names = append(names, run.Name)
	}
	return names
}

func (r *recorder) options(names ...string) signoff.Options {
	var commands []config.Command
	for _, n := range names {
		commands = append(commands, config.Command{Name: n, Run: n})
	}
	return signoff.Options{
		Commands:  commands,
		Key:       "github.com/o/r@tree:abc",
		Exec:      r.execFn,
		RunShards: r.runShards,
		Dir:       "/work",
		Post:      r.post,
		Streams:   iostream.Streams{Out: &strings.Builder{}, Err: &strings.Builder{}},
	}
}

// parallel sets Parallelism to n on the command opts names.
func parallel(opts signoff.Options, name string, n int) signoff.Options {
	commands := append([]config.Command(nil), opts.Commands...)
	for i := range commands {
		if commands[i].Name == name {
			commands[i].Parallelism = n
		}
	}
	opts.Commands = commands
	return opts
}

func TestReusable(t *testing.T) {
	t.Parallel()
	commands := []config.Command{{Name: "lint"}, {Name: "test"}}
	run := func(name, outcome string) circleci.CheckRun {
		return circleci.CheckRun{Name: name, Outcome: outcome}
	}
	for _, tc := range []struct {
		name string
		runs []circleci.CheckRun // newest first
		want map[string]bool
	}{
		{
			name: "no runs",
			want: map[string]bool{},
		},
		{
			name: "a succeeded run is reused",
			runs: []circleci.CheckRun{run("lint", "succeeded")},
			want: map[string]bool{"lint": true},
		},
		{
			name: "the newest run decides: failed after succeeded",
			runs: []circleci.CheckRun{run("lint", "failed"), run("lint", "succeeded")},
			want: map[string]bool{},
		},
		{
			name: "the newest run decides: succeeded after failed",
			runs: []circleci.CheckRun{run("lint", "succeeded"), run("lint", "failed")},
			want: map[string]bool{"lint": true},
		},
		{
			name: "timed_out is not reused",
			runs: []circleci.CheckRun{run("test", "timed_out")},
			want: map[string]bool{},
		},
		{
			name: "a run of no configured command is ignored",
			runs: []circleci.CheckRun{run("gone", "succeeded")},
			want: map[string]bool{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := signoff.Reusable(commands, tc.runs)
			assert.Check(t, cmp.DeepEqual(got, tc.want))
		})
	}
}

func TestRun(t *testing.T) {
	t.Parallel()

	t.Run("a reused command is printed, not run or posted", func(t *testing.T) {
		t.Parallel()
		r := &recorder{}
		opts := r.options("a", "b", "c")
		opts.Reused = map[string]bool{"b": true}
		out := &strings.Builder{}
		opts.Streams.Out = out

		res, err := signoff.Run(context.Background(), opts)

		assert.Check(t, err)
		assert.Check(t, cmp.DeepEqual(r.ran, []string{"a", "c"}))
		assert.Check(t, cmp.DeepEqual(r.names(), []string{"a", "c"}))
		assert.Check(t, cmp.Equal(res.Total, 3))
		assert.Check(t, cmp.Equal(res.Passed, 3))
		assert.Check(t, cmp.Equal(res.Reused, 1))
		assert.Check(t, cmp.Regexp(`(?m)^  a .*\n  b +succeeded +earlier run\n  c `, out.String()))
	})

	t.Run("every command reused needs no exec", func(t *testing.T) {
		t.Parallel()
		r := &recorder{}
		opts := r.options("a")
		opts.Reused = map[string]bool{"a": true}
		opts.Exec = nil

		res, err := signoff.Run(context.Background(), opts)

		assert.Check(t, err)
		assert.Check(t, cmp.Len(r.names(), 0))
		assert.Check(t, cmp.Equal(res.Passed, 1))
		assert.Check(t, cmp.Equal(res.Reused, 1))
	})

	t.Run("exec error posts nothing for that command", func(t *testing.T) {
		t.Parallel()
		r := &recorder{exec: func(name string) (int, error) {
			if name == "b" {
				return 0, errors.New("connection reset")
			}
			return 0, nil
		}}

		res, err := signoff.Run(context.Background(), r.options("a", "b", "c"))

		assert.Check(t, cmp.DeepEqual(r.names(), []string{"a", "c"})) // b's exec errored
		assert.Check(t, cmp.DeepEqual(r.ran, []string{"a", "b", "c"}))
		assert.Check(t, err != nil)
		assert.Check(t, cmp.ErrorContains(err, "connection reset"))
		assert.Check(t, cmp.Equal(res.Posted, 2))
		assert.Check(t, cmp.Equal(res.Passed, 2))
	})

	t.Run("cancelled context posts nothing for the interrupted command", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		r := &recorder{}
		// Ctrl-C arrives while b runs; b then reports that it was cut short, as a
		// command killed by the stop would.
		r.exec = func(name string) (int, error) {
			if name == "b" {
				cancel()
				return 130, nil
			}
			return 0, nil
		}

		_, err := signoff.Run(ctx, r.options("a", "b", "c"))

		assert.Check(t, cmp.DeepEqual(r.names(), []string{"a"}))
		assert.Check(t, cmp.DeepEqual(r.ran, []string{"a", "b"}))
		assert.Check(t, cmp.ErrorIs(err, context.Canceled))
	})

	t.Run("cancelled context posts nothing when exec fails", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		r := &recorder{}
		r.exec = func(name string) (int, error) {
			cancel()
			return 0, ctx.Err()
		}

		_, err := signoff.Run(ctx, r.options("a", "b"))

		assert.Check(t, cmp.Len(r.names(), 0))
		assert.Check(t, cmp.DeepEqual(r.ran, []string{"a"}))
		assert.Check(t, cmp.ErrorIs(err, context.Canceled))
	})

	t.Run("a parallel command's shards come to one posted outcome", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
		shard := func(exit int, timedOut bool, err error, from, to int) signoff.Shard {
			return signoff.Shard{ExitCode: exit, TimedOut: timedOut, Err: err,
				Started: t0.Add(time.Duration(from) * time.Second), Ended: t0.Add(time.Duration(to) * time.Second)}
		}
		for _, tc := range []struct {
			name   string
			shards []signoff.Shard
			want   string // "" posts nothing
			errMsg string
		}{
			{
				name:   "every shard exits 0",
				shards: []signoff.Shard{shard(0, false, nil, 1, 4), shard(0, false, nil, 0, 3)},
				want:   "succeeded",
			},
			{
				name:   "a shard exits 1",
				shards: []signoff.Shard{shard(0, false, nil, 0, 1), shard(1, false, nil, 0, 2)},
				want:   "failed",
			},
			{
				name:   "timed_out beats failed",
				shards: []signoff.Shard{shard(1, false, nil, 0, 1), shard(0, true, nil, 0, 2)},
				want:   "timed_out",
			},
			{
				name:   "an unknown shard posts nothing",
				shards: []signoff.Shard{shard(1, false, nil, 0, 1), shard(0, false, errors.New("connection reset"), 0, 2)},
				errMsg: "run t [2/2]: connection reset",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				r := &recorder{shards: func(context.Context, string) []signoff.Shard { return tc.shards }}
				opts := parallel(r.options("t", "after"), "t", 2)

				res, err := signoff.Run(context.Background(), opts)

				// The command after it runs whatever its shards came to.
				assert.Check(t, cmp.DeepEqual(r.ran, []string{"after"}))
				assert.Check(t, cmp.DeepEqual(r.shardsRan, []string{"t"}))
				if tc.want == "" {
					assert.Check(t, cmp.ErrorContains(err, tc.errMsg))
					assert.Check(t, cmp.DeepEqual(r.names(), []string{"after"}))
					return
				}
				assert.Check(t, err)
				assert.Assert(t, cmp.Len(r.posted, 2)) // gate: r.posted[0] below
				assert.Check(t, cmp.Equal(r.posted[0].Name, "t"))
				assert.Check(t, cmp.Equal(r.posted[0].Outcome, tc.want))
				assert.Check(t, cmp.Equal(res.Total, 2))
			})
		}
	})

	t.Run("a parallel command's run spans its first start to its last end", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
		r := &recorder{shards: func(context.Context, string) []signoff.Shard {
			return []signoff.Shard{
				{Started: t0.Add(1 * time.Second), Ended: t0.Add(4 * time.Second)},
				{Started: t0, Ended: t0.Add(3 * time.Second)},
			}
		}}
		opts := parallel(r.options("t"), "t", 2)
		out := &strings.Builder{}
		opts.Streams.Out = out

		_, err := signoff.Run(context.Background(), opts)

		assert.Check(t, err)
		assert.Assert(t, cmp.Len(r.posted, 1)) // gate: r.posted[0] below
		assert.Check(t, cmp.Equal(r.posted[0].StartedAt, t0))
		assert.Check(t, cmp.Equal(r.posted[0].EndedAt, t0.Add(4*time.Second)))
		assert.Check(t, cmp.Regexp(`(?m)^  t \[1/2\] +succeeded +3\.0s\n  t \[2/2\] +succeeded +3\.0s\n  t +succeeded +4\.0s\n`, out.String()))
	})

	t.Run("parallelism below 2 runs once through Exec", func(t *testing.T) {
		t.Parallel()
		r := &recorder{}
		var scripts []string
		opts := parallel(r.options("t"), "t", 1)
		opts.Exec = func(ctx context.Context, script string) (string, string, int, error) {
			scripts = append(scripts, script)
			return r.execFn(ctx, script)
		}

		_, err := signoff.Run(context.Background(), opts)

		assert.Check(t, err)
		assert.Check(t, cmp.DeepEqual(r.ran, []string{"t"}))
		assert.Check(t, cmp.Len(r.shardsRan, 0))
		assert.Assert(t, cmp.Len(scripts, 1)) // gate: scripts[0] below
		assert.Check(t, !strings.Contains(scripts[0], "CIRCLE_PARALLEL"), "script: %s", scripts[0])
	})

	t.Run("a reused parallel command runs no shard", func(t *testing.T) {
		t.Parallel()
		r := &recorder{}
		opts := parallel(r.options("t"), "t", 2)
		opts.Reused = map[string]bool{"t": true}
		opts.RunShards = nil
		opts.Exec = nil

		res, err := signoff.Run(context.Background(), opts)

		assert.Check(t, err)
		assert.Check(t, cmp.Len(r.shardsRan, 0))
		assert.Check(t, cmp.Equal(res.Reused, 1))
		assert.Check(t, cmp.Equal(res.Passed, 1))
	})

	t.Run("cancelled context while shards run posts nothing", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		// Ctrl-C arrives while the shards run; each reports it was cut short, as
		// a killed command does.
		r := &recorder{shards: func(context.Context, string) []signoff.Shard {
			cancel()
			return []signoff.Shard{{ExitCode: 130}, {ExitCode: 130}}
		}}
		opts := parallel(r.options("t", "after"), "t", 2)

		_, err := signoff.Run(ctx, opts)

		assert.Check(t, cmp.ErrorIs(err, context.Canceled))
		assert.Check(t, cmp.Len(r.posted, 0))
		assert.Check(t, cmp.Len(r.ran, 0))
	})

	t.Run("a parallel command with no RunShards is unknown", func(t *testing.T) {
		t.Parallel()
		r := &recorder{}
		opts := parallel(r.options("t", "after"), "t", 2)
		opts.RunShards = nil

		_, err := signoff.Run(context.Background(), opts)

		assert.Check(t, cmp.ErrorContains(err, "run t: no way to run its shards"))
		assert.Check(t, cmp.DeepEqual(r.ran, []string{"after"}))
		assert.Check(t, cmp.DeepEqual(r.names(), []string{"after"}))
	})
}
