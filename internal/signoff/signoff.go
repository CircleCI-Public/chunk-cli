// Package signoff runs a project's validation commands and reports each as a
// check run, so the result can be found again by the content it was run on.
package signoff

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/commandutil"
	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/sidecar"
	"github.com/CircleCI-Public/chunk-cli/internal/validate"
)

// The outcomes a command is posted with.
const (
	Succeeded = "succeeded"
	Failed    = "failed"
	TimedOut  = "timed_out"
)

// ExecFunc runs a shell script and returns its output and exit
// code. An error means the result is unknown: the script may or may not have
// run, and how it ended is not known.
type ExecFunc func(ctx context.Context, script string) (stdout, stderr string, exitCode int, err error)

// Shard is how one run of a parallel command ended.
type Shard struct {
	ExitCode int
	TimedOut bool
	// Err is set when the run's result is unknown.
	Err error
	// Started and Ended bound the run; both are zero when it never started.
	Started, Ended time.Time
}

type Options struct {
	// Commands are reported in order: each in Reused is printed as from an
	// earlier run; every other is run and posted once.
	Commands []config.Command
	// Reused names the commands an earlier run signed off: each is printed, not
	// run or posted, and counted as passed.
	Reused map[string]bool
	Key    string
	// Exec is not called for a reused command, so it may be nil when every
	// command is reused.
	Exec ExecFunc
	// RunShards runs a command with Parallelism of 2 or more once per index
	// and returns one Shard per run, in index order. It is not called for a
	// reused command.
	RunShards func(ctx context.Context, c config.Command) []Shard
	// Dir is the directory the commands run in.
	Dir  string
	Post func(ctx context.Context, run circleci.CheckRun) error
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// Status receives what is worth saying besides each command's line; it may
	// be nil.
	Status iostream.StatusFunc
	// Streams receives one line per command on Out.
	Streams iostream.Streams
}

type Result struct {
	Total int
	// Passed is how many succeeded; Failed how many failed or timed out.
	Passed, Failed int
	Posted         int
	// Reused is how many of Passed came from an earlier run.
	Reused int
}

// Reusable names the commands whose newest run in runs succeeded. runs is
// newest first, as ListCheckRuns returns it; a run of a name not in commands
// is ignored.
func Reusable(commands []config.Command, runs []circleci.CheckRun) map[string]bool {
	newest := map[string]string{}
	for _, r := range runs {
		if _, seen := newest[r.Name]; !seen {
			newest[r.Name] = r.Outcome
		}
	}
	out := map[string]bool{}
	for _, c := range commands {
		if newest[c.Name] == Succeeded {
			out[c.Name] = true
		}
	}
	return out
}

// RunShard runs shard index of c with exec in dir: c.Run with
// CIRCLE_PARALLEL_TOTAL and CIRCLE_PARALLEL_INDEX exported first, and c's
// timeout applied to this shard alone.
func RunShard(ctx context.Context, exec ExecFunc, dir string, c config.Command, index int) Shard {
	shardCtx, cancel := ctx, context.CancelFunc(func() {})
	if c.Timeout > 0 {
		shardCtx, cancel = context.WithTimeout(ctx, time.Duration(c.Timeout)*time.Second)
	}
	defer cancel()
	// Exported first, so they override whatever the environment already has.
	script := fmt.Sprintf("export %s=%d %s=%d && cd %s && %s",
		validate.EnvParallelTotal, c.Parallelism, validate.EnvParallelIndex, index,
		sidecar.ShellEscape(dir), c.Run)
	s := Shard{Started: time.Now()}
	_, _, exitCode, err := exec(shardCtx, script)
	s.Ended = time.Now()
	switch {
	case shardCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil:
		s.TimedOut = true
	case err != nil:
		s.Err = err
	default:
		s.ExitCode = exitCode
	}
	return s
}

// shardLabel names shard i of n, as in "test [1/3]".
func shardLabel(name string, i, n int) string {
	return fmt.Sprintf("%s [%d/%d]", name, i+1, n)
}

// shardOutcome is the outcome one shard alone came to.
func shardOutcome(s Shard) string {
	switch {
	case s.TimedOut:
		return TimedOut
	case s.ExitCode == 0:
		return Succeeded
	default:
		return Failed
	}
}

// shardsOutcome is the one outcome a parallel command's shards come to, or
// an error when any shard's result is unknown.
func shardsOutcome(name string, shards []Shard) (string, error) {
	if len(shards) == 0 {
		return "", fmt.Errorf("run %s: no shards ran", name)
	}
	var errs []error
	for i, s := range shards {
		if s.Err != nil {
			errs = append(errs, fmt.Errorf("run %s: %w", shardLabel(name, i, len(shards)), s.Err))
		}
	}
	if len(errs) > 0 {
		return "", errors.Join(errs...)
	}
	outcome := Succeeded
	for _, s := range shards {
		switch shardOutcome(s) {
		case TimedOut:
			return TimedOut, nil
		case Failed:
			outcome = Failed
		}
	}
	return outcome, nil
}

// shardsSpan is the earliest start and the latest end of the shards.
func shardsSpan(shards []Shard) (started, ended time.Time) {
	for _, s := range shards {
		if !s.Started.IsZero() && (started.IsZero() || s.Started.Before(started)) {
			started = s.Started
		}
		if s.Ended.After(ended) {
			ended = s.Ended
		}
	}
	return started, ended
}

// Run runs each command in order and posts its outcome: exit 0
// is succeeded, a non-zero exit failed, and a command past its timeout
// timed_out. It never stops at a failure, so every command has a run.
//
// A command with Parallelism of 2 or more runs through RunShards and posts
// once for all its shards: timed_out when any shard timed out, else failed when
// any exited non-zero, else succeeded. One shard whose result is unknown makes
// the command's result unknown.
//
// A command whose result is unknown, because exec or the transport failed,
// posts nothing and is returned in the error; later commands still run. A
// cancelled ctx stops Run before the interrupted command is posted and before
// any later one runs, and returns ctx's error. A failed post is likewise
// returned only once every command has run.
//
// A command that failed is not an error: it is in the result's Failed count.
func Run(ctx context.Context, opts Options) (Result, error) {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	status := opts.Status
	if status == nil {
		status = func(iostream.Level, string) {}
	}
	width := commandutil.NameWidth(opts.Commands)
	for _, c := range opts.Commands {
		if c.Parallelism >= 2 && !opts.Reused[c.Name] {
			width = max(width, len(shardLabel(c.Name, c.Parallelism-1, c.Parallelism)))
		}
	}

	res := Result{Total: len(opts.Commands)}
	var errs []error
	// record counts a command that ended with outcome, prints its line and
	// posts it.
	record := func(c config.Command, outcome string, started, ended time.Time) {
		if outcome == Succeeded {
			res.Passed++
		} else {
			res.Failed++
		}
		opts.Streams.Printf("  %-*s  %-9s  %s\n", width, c.Name, outcome, commandutil.FormatElapsed(ended.Sub(started)))

		run := circleci.CheckRun{
			Key: opts.Key, Name: c.Name, Outcome: outcome,
			StartedAt: started, EndedAt: ended,
		}
		if err := opts.Post(ctx, run); err != nil {
			errs = append(errs, fmt.Errorf("post %s: %w", c.Name, err))
			return
		}
		res.Posted++
	}
	for _, c := range opts.Commands {
		if err := ctx.Err(); err != nil {
			return res, errors.Join(append(errs, err)...)
		}
		if opts.Reused[c.Name] {
			res.Passed++
			res.Reused++
			opts.Streams.Printf("  %-*s  %-9s  %s\n", width, c.Name, Succeeded, "earlier run")
			continue
		}
		status(iostream.LevelInfo, "$ "+c.Run)

		if c.Parallelism >= 2 {
			if opts.RunShards == nil {
				errs = append(errs, fmt.Errorf("run %s: no way to run its shards", c.Name))
				continue
			}
			shards := opts.RunShards(ctx, c)
			// Interrupted: see below.
			if err := ctx.Err(); err != nil {
				return res, errors.Join(append(errs, err)...)
			}
			for i, s := range shards {
				label := shardLabel(c.Name, i, len(shards))
				if s.Err != nil {
					status(iostream.LevelError, fmt.Sprintf("%-*s  exec error", width, label))
					continue
				}
				opts.Streams.Printf("  %-*s  %-9s  %s\n", width, label, shardOutcome(s), commandutil.FormatElapsed(s.Ended.Sub(s.Started)))
			}
			outcome, err := shardsOutcome(c.Name, shards)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			started, ended := shardsSpan(shards)
			record(c, outcome, started, ended)
			continue
		}

		cmdCtx, cancel := ctx, context.CancelFunc(func() {})
		if c.Timeout > 0 {
			cmdCtx, cancel = context.WithTimeout(ctx, time.Duration(c.Timeout)*time.Second)
		}
		started := now()
		_, _, exitCode, err := opts.Exec(cmdCtx, "cd "+sidecar.ShellEscape(opts.Dir)+" && "+c.Run)
		ended := now()
		timedOut := cmdCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil
		cancel()

		// Interrupted: the developer stopped signoff, not the command's work,
		// so what it was doing says nothing worth posting.
		if err := ctx.Err(); err != nil {
			return res, errors.Join(append(errs, err)...)
		}

		var outcome string
		switch {
		case timedOut:
			outcome = TimedOut
		case err != nil:
			status(iostream.LevelError, fmt.Sprintf("%-*s  exec error", width, c.Name))
			errs = append(errs, fmt.Errorf("run %s: %w", c.Name, err))
			continue
		case exitCode == 0:
			outcome = Succeeded
		default:
			outcome = Failed
		}
		record(c, outcome, started, ended)
	}
	return res, errors.Join(errs...)
}
