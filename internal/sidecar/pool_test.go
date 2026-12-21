package sidecar

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakes"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/gitrepo"
)

func projectPoolStatePath(t *testing.T, stateDir, name string) string {
	t.Helper()
	path, err := poolStatePath(stateDir, name)
	assert.NilError(t, err)
	return path
}

func TestPoolStatePath(t *testing.T) {
	t.Setenv(config.EnvXDGDataHome, t.TempDir())
	dataDir, err := config.ProjectDataDir("/my/project")
	assert.NilError(t, err)

	got, err := poolStatePath("/my/project", "validate")
	assert.NilError(t, err)
	assert.Equal(t, got, filepath.Join(dataDir, "pools", "validate.json"))
}

func TestPoolStateRoundTrip(t *testing.T) {
	t.Setenv(config.EnvXDGDataHome, t.TempDir())
	dir := t.TempDir()

	want := &poolState{
		SidecarIDs: []string{"sb-1", "sb-2", "sb-3"},
		RepoPath:   "/home/user/myrepo",
		Image:      "snapshot-1",
	}
	path := projectPoolStatePath(t, dir, "validate")
	assert.NilError(t, savePoolState(path, want))

	got, err := loadPoolState(path, "")
	assert.NilError(t, err)
	assert.DeepEqual(t, got.SidecarIDs, want.SidecarIDs)
	assert.Equal(t, got.RepoPath, want.RepoPath)
	assert.Equal(t, got.Image, want.Image)
}

func TestLoadPoolStateFallsBackToLegacyPath(t *testing.T) {
	t.Setenv(config.EnvXDGDataHome, t.TempDir())
	dir := t.TempDir()
	legacy := legacyPoolStatePath(dir, "validate")
	assert.NilError(t, os.MkdirAll(filepath.Dir(legacy), 0o700))
	assert.NilError(t, os.WriteFile(legacy, []byte(`{"sidecar_ids":["sb-old"]}`), 0o600))

	path := projectPoolStatePath(t, dir, "validate")
	got, err := loadPoolState(path, legacy)
	assert.NilError(t, err)
	assert.DeepEqual(t, got.SidecarIDs, []string{"sb-old"})

	// The new path wins once written, and the legacy file is left alone.
	assert.NilError(t, savePoolState(path, &poolState{SidecarIDs: []string{"sb-new"}}))
	got, err = loadPoolState(path, legacy)
	assert.NilError(t, err)
	assert.DeepEqual(t, got.SidecarIDs, []string{"sb-new"})
	_, err = os.Stat(legacy)
	assert.NilError(t, err)

	// Clearing removes both, so the legacy state cannot come back.
	clearPoolState(path, legacy)
	_, err = loadPoolState(path, legacy)
	assert.Assert(t, errors.Is(err, os.ErrNotExist))
}

func TestSavePoolStateReturnsWriteError(t *testing.T) {
	t.Setenv(config.EnvXDGDataHome, t.TempDir())
	dir := t.TempDir()
	dataDir, err := config.ProjectDataDir(dir)
	assert.NilError(t, err)
	assert.NilError(t, os.MkdirAll(dataDir, 0o700))
	assert.NilError(t, os.WriteFile(filepath.Join(dataDir, "pools"), nil, 0o600))

	err = savePoolState(projectPoolStatePath(t, dir, "validate"), &poolState{SidecarIDs: []string{"sb-1"}})
	assert.Assert(t, err != nil)
}

func TestPoolAcquireRelease(t *testing.T) {
	entries := []*PoolEntry{{ID: "sb-1"}, {ID: "sb-2"}}
	free := make(chan *PoolEntry, len(entries))
	for _, entry := range entries {
		free <- entry
	}
	pool := &Pool{free: free, ids: []string{"sb-1", "sb-2"}, entries: entries}

	a, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	b, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	assert.Assert(t, a.ID != b.ID)

	pool.Release(a)
	pool.Release(b)
	assert.Equal(t, len(pool.free), 2)
}

func TestPoolAcquireCancelledContext(t *testing.T) {
	pool := &Pool{free: make(chan *PoolEntry, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := pool.Acquire(ctx)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestPoolAcquireReadyEntryWinsOverSyncError(t *testing.T) {
	entry := &PoolEntry{ID: "sb-1"}
	free := make(chan *PoolEntry, 1)
	free <- entry
	pool := &Pool{
		free:    free,
		updates: make(chan struct{}, 1),
		syncErr: errors.New("background sync failed"),
	}

	got, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	assert.Equal(t, got, entry)
}

func TestPoolAcquireTerminalSyncErrorWhenNothingAvailable(t *testing.T) {
	pool := &Pool{
		free:    make(chan *PoolEntry, 1),
		updates: make(chan struct{}, 1),
		syncErr: errors.New("background sync failed"),
	}

	_, err := pool.Acquire(context.Background())
	assert.Error(t, err, "background sync failed")
}

func TestPoolStateMarshalFormat(t *testing.T) {
	t.Setenv(config.EnvXDGDataHome, t.TempDir())
	dir := t.TempDir()

	path := projectPoolStatePath(t, dir, "validate")
	assert.NilError(t, savePoolState(path, &poolState{
		SidecarIDs: []string{"sb-1"},
		RepoPath:   "/home/user/repo",
	}))

	raw, err := os.ReadFile(path)
	assert.NilError(t, err)

	var m map[string]json.RawMessage
	assert.NilError(t, json.Unmarshal(raw, &m))
	assert.Assert(t, m["sidecar_ids"] != nil)
	assert.Assert(t, m["repo_path"] != nil)
}

func TestPoolPersistStatePreservesStoredMetadata(t *testing.T) {
	t.Setenv(config.EnvXDGDataHome, t.TempDir())
	path := projectPoolStatePath(t, t.TempDir(), "validate")
	assert.NilError(t, savePoolState(path, &poolState{
		SidecarIDs: []string{"old"},
		RepoPath:   "/workspace/repo",
		Image:      "snapshot-1",
	}))
	pool := &Pool{
		ids:       []string{"new"},
		workDir:   t.TempDir(),
		statePath: path,
		name:      "validate",
	}

	// State is kept in the state directory, not in the tree that is synced.
	assert.NilError(t, pool.persistState())
	state, err := loadPoolState(path, "")
	assert.NilError(t, err)
	assert.DeepEqual(t, state.SidecarIDs, []string{"new"})
	assert.Equal(t, state.RepoPath, "/workspace/repo")
	assert.Equal(t, state.Image, "snapshot-1")
}

type poolTestEnv struct {
	cl        *circleci.Client
	cci       *fakes.FakeCircleCI
	workDir   string
	statePath string
}

// TestMain stands in for rsync, which cannot run against the fake SSH server:
// pool tests open the session (which is what retryOn404 and add-key behaviour
// hang off) and stop there. Set once rather than per test: background sync
// goroutines can outlive a test, so restoring the variable in a cleanup would
// race with them.
func TestMain(m *testing.M) {
	poolSync = func(ctx context.Context, client *circleci.Client, sidecarID string, retryOn404 bool, _, _ string, _ iostream.StatusFunc) error {
		_, err := OpenSession(ctx, client, sidecarID, retryOn404)
		return err
	}
	// Pool state lives in the project data dir, which XDG_DATA_HOME overrides
	// ahead of HOME. Pin it for the whole run, not per test, so neither a test
	// that only isolates HOME nor a background sync that outlives its test
	// writes into the developer's real data dir.
	dataHome, err := os.MkdirTemp("", "chunk-pool-test-")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv(config.EnvXDGDataHome, dataHome)
	code := m.Run()
	_ = os.RemoveAll(dataHome)
	os.Exit(code)
}

func setupPoolTest(t *testing.T) poolTestEnv {
	t.Helper()
	homeDir := t.TempDir()
	t.Setenv(config.EnvHome, homeDir)
	pubKey := fakes.GenerateSSHKeypairAt(t, filepath.Join(homeDir, ".ssh", "chunk_ai"))
	sshSrv := fakes.NewSSHServer(t, pubKey)
	sshSrv.SetResult("", 0)

	cci := fakes.NewFakeCircleCI()
	cci.AddKeyURL = sshSrv.Addr()
	srv := httptest.NewServer(cci)
	t.Cleanup(srv.Close)

	cl, err := circleci.NewClient(circleci.Config{Token: "fake-token", BaseURL: srv.URL})
	assert.NilError(t, err)

	workDir := gitrepo.SetupGitRepo(t, "my-org", "my-repo")
	return poolTestEnv{cl: cl, cci: cci, workDir: workDir, statePath: filepath.Join(t.TempDir(), "pool.json")}
}

func countPoolRequests(cci *fakes.FakeCircleCI, method, path string) int {
	n := 0
	for _, r := range cci.Recorder.AllRequests() {
		if r.Method == method && r.URL.Path == path {
			n++
		}
	}
	return n
}

func countPoolDeletes(cci *fakes.FakeCircleCI) int {
	n := 0
	for _, r := range cci.Recorder.AllRequests() {
		if r.Method == "DELETE" {
			n++
		}
	}
	return n
}

func waitForPoolTest(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for pool state")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

const createSidecarPath = "/api/v3/sidecar/instances"
const createSnapshotPath = "/api/v3/sidecar/snapshots"

func TestAssemblePool_CreatesAndSyncsAll(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)

	pool, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)

	a, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	b, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	assert.Assert(t, a.ID != b.ID)
	pool.Release(a)
	pool.Release(b)

	assert.Equal(t, countPoolRequests(env.cci, "POST", createSidecarPath), 3)
	assert.Equal(t, countPoolRequests(env.cci, "POST", createSnapshotPath), 1)
	waitForPoolTest(t, func() bool { return countPoolDeletes(env.cci) == 1 })
}

// TestPoolIDs_ReflectsClonedMembersOnceAcquirable confirms IDs() reports every
// member a caller can actually reach via Acquire, including ones grown by
// cloning rather than reused from an existing sidecar. This is what a caller
// persisting pool membership (e.g. validate's active-sidecar state) relies on.
func TestPoolIDs_ReflectsClonedMembersOnceAcquirable(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)

	pool, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)

	a, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	b, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	pool.Release(a)
	pool.Release(b)

	ids := pool.IDs()
	assert.Equal(t, len(ids), 2)
	assert.Assert(t, slices.Contains(ids, a.ID))
	assert.Assert(t, slices.Contains(ids, b.ID))
}

func TestAssemblePool_CreateFailure_ReturnsError(t *testing.T) {
	env := setupPoolTest(t)
	env.cci.CreateStatusCode = 500

	_, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.Assert(t, err != nil)
	assert.Equal(t, countPoolDeletes(env.cci), 0)
}

func TestAssemblePool_AllCloneCreatesFail(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	env.cci.CreateErrorAfter = 1

	pool, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	_, err = pool.Acquire(context.Background())
	assert.ErrorContains(t, err, "create sidecar")
	waitForPoolTest(t, func() bool { return countPoolDeletes(env.cci) == 1 })
}

func TestAssemblePool_PartialCloneFailureKeepsSuccessfulClone(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	env.cci.CreateErrorAfter = 2

	pool, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	entry, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	pool.Release(entry)

	waitForPoolTest(t, func() bool {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		return pool.pendingCreates == 0
	})
	waitForPoolTest(t, func() bool { return countPoolDeletes(env.cci) == 1 })
	pool.mu.Lock()
	assert.DeepEqual(t, pool.ids, []string{entry.ID})
	pool.mu.Unlock()
}

func TestAssemblePool_CloneIsAvailableBeforeAllCreatesFinish(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	blocked := make(chan struct{})
	env.cci.CreateWait = map[int]<-chan struct{}{2: blocked}
	t.Cleanup(func() {
		select {
		case <-blocked:
		default:
			close(blocked)
		}
	})

	pool, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	t.Cleanup(func() { pool.Close(context.Background()) })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := pool.Acquire(ctx)
	assert.NilError(t, err)
	assert.Equal(t, first.ID, "sidecar-new-3")

	close(blocked)
	second, err := pool.Acquire(ctx)
	assert.NilError(t, err)
	assert.Assert(t, first.ID != second.ID)
	pool.Release(first)
	pool.Release(second)
}

func TestPoolCloseKeepsClonesThatFinishWhileWaiting(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	blocked := make(chan struct{})
	env.cci.CreateWait = map[int]<-chan struct{}{2: blocked, 3: blocked}

	pool, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		pool.Close(ctx)
	}()
	close(blocked)
	<-closed

	assert.NilError(t, ctx.Err())
	assert.Equal(t, countPoolDeletes(env.cci), 1, "only the seed is deleted")
	state, err := loadPoolState(env.statePath, "")
	assert.NilError(t, err)
	assert.Equal(t, len(state.SidecarIDs), 2, "clones are kept for reuse")
}

func TestPoolCloseCancelsCreatesWhenContextEnds(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	blocked := make(chan struct{})
	env.cci.CreateWait = map[int]<-chan struct{}{2: blocked, 3: blocked}
	t.Cleanup(func() { close(blocked) })

	pool, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pool.Close(ctx)
	waitForPoolTest(t, func() bool { return countPoolDeletes(env.cci) == 1 })

	waitForPoolTest(t, func() bool {
		pool.mu.Lock()
		defer pool.mu.Unlock()
		return pool.pendingCreates == 0
	})
}

func TestPoolDestroyWaitsForCloneCreationBeforeReturning(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	blocked := make(chan struct{})
	env.cci.CreateWait = map[int]<-chan struct{}{3: blocked}
	t.Cleanup(func() { close(blocked) })

	pool, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entry, err := pool.Acquire(ctx)
	assert.NilError(t, err)
	pool.Release(entry)

	assert.NilError(t, pool.Destroy(ctx))

	// The seed and the finished clone are deleted before Destroy returns, so
	// nothing is left behind when the process exits straight afterwards.
	assert.Equal(t, countPoolDeletes(env.cci), 2)
	_, err = loadPoolState(env.statePath, "")
	assert.Assert(t, errors.Is(err, os.ErrNotExist))
}

func TestPoolDestroyKeepsUndeletedSidecarsInState(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)

	pool, err := assemblePool(context.Background(), env.cl, 1, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	env.cci.DeleteStatusCode = 500

	err = pool.Destroy(context.Background())

	assert.ErrorContains(t, err, "delete 1 sidecar(s)")
	state, err := loadPoolState(env.statePath, "")
	assert.NilError(t, err)
	assert.DeepEqual(t, state.SidecarIDs, pool.ids)
}

func TestAssemblePool_SyncFailure_CleansUp(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	env.cci.AddKeyStatusCode = 500

	_, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.Assert(t, err != nil)
	assert.Equal(t, countPoolDeletes(env.cci), 1)
	assert.Equal(t, len(env.cci.Sidecars), 0)
}

func TestAssemblePool_StaleExisting_ReplacedAutomatically(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	env.cci.StaleIDs = map[string]bool{"stale-sb-1": true, "stale-sb-2": true}

	pool, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", []string{"stale-sb-1", "stale-sb-2"}, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	entries := drainPoolEntries(context.Background(), t, pool, 2)
	releasePoolEntries(pool, entries)
	assert.Equal(t, len(pool.ids), 2)
	waitForPoolTest(t, func() bool { return countPoolDeletes(env.cci) == 3 })
}

func TestAssemblePool_OutdatedExisting_ReplacedAutomatically(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	t.Setenv(config.EnvXDGDataHome, t.TempDir())
	env.cci.OutdatedIDs = map[string]bool{"outdated-sb-1": true}
	ctx := context.Background()
	assert.NilError(t, SaveActive(ctx, ActiveSidecar{
		SidecarIDs: []string{"outdated-sb-1"},
		Name:       "development",
		OrgID:      "org-1",
		Workspace:  "/workspace/my-repo",
	}))

	pool, err := assemblePool(ctx, env.cl, 1, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", []string{"outdated-sb-1"}, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	entry, err := pool.Acquire(ctx)
	assert.NilError(t, err)
	pool.Release(entry)

	assert.Assert(t, entry.ID != "outdated-sb-1")
	active, err := LoadActive(ctx)
	assert.NilError(t, err)
	assert.DeepEqual(t, active.SidecarIDs, []string{entry.ID})
	assert.Equal(t, active.Name, "development")
	assert.Equal(t, active.OrgID, "org-1")
	assert.Equal(t, active.Workspace, "/workspace/my-repo")
	assert.Equal(t, countPoolRequests(env.cci, "POST", createSidecarPath), 1)
	assert.Equal(t, countPoolDeletes(env.cci), 1)

	second, err := NewPool(ctx, env.cl, PoolOptions{
		Size:        1,
		Name:        "validate",
		OrgID:       active.OrgID,
		Image:       "ubuntu:22.04",
		WorkDir:     env.workDir,
		RepoPath:    DefaultWorkspace("my-repo"),
		ExistingIDs: active.SidecarIDs,
	}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	secondEntry, err := second.Acquire(ctx)
	assert.NilError(t, err)
	second.Release(secondEntry)

	assert.Equal(t, secondEntry.ID, entry.ID)
	assert.Equal(t, countPoolRequests(env.cci, "POST", createSidecarPath), 1)
}

func TestAssemblePool_SidecarGoneDuringSync_ReplacedAutomatically(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	t.Setenv(config.EnvXDGDataHome, t.TempDir())
	env.cci.StaleAfterAddKey = map[string]int{"existing-sb-1": 1}
	assert.NilError(t, SaveActive(context.Background(), ActiveSidecar{
		SidecarIDs: []string{"other-sb", "existing-sb-1"},
		Name:       "development",
	}))

	pool, err := assemblePool(context.Background(), env.cl, 1, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", []string{"existing-sb-1"}, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	entry, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	pool.Release(entry)

	assert.Assert(t, entry.ID != "existing-sb-1")
	assert.Equal(t, pool.ids[0], entry.ID)
	assert.Equal(t, countPoolRequests(env.cci, "POST", createSidecarPath), 1)
	assert.Equal(t, countPoolDeletes(env.cci), 1)
	active, err := LoadActive(context.Background())
	assert.NilError(t, err)
	assert.DeepEqual(t, active.SidecarIDs, []string{"other-sb", entry.ID})
	assert.Equal(t, active.Name, "development")
}

func TestAssemblePool_OrdinaryExistingSyncFailureDoesNotReplace(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	env.cci.AddKeyStatusCode = 500

	pool, err := assemblePool(context.Background(), env.cl, 1, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", []string{"existing-sb-1"}, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	_, err = pool.Acquire(context.Background())
	assert.Assert(t, err != nil)

	assert.Equal(t, countPoolRequests(env.cci, "POST", createSidecarPath), 0)
	assert.Equal(t, countPoolDeletes(env.cci), 0)
}

func TestAssemblePool_ReuseExisting_OnlyCreatesGap(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)

	pool, err := assemblePool(context.Background(), env.cl, 2, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", []string{"existing-sb-1"}, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	assert.Equal(t, len(pool.ids), 2)
	assert.Equal(t, countPoolRequests(env.cci, "POST", createSidecarPath), 1)
	assert.Equal(t, countPoolDeletes(env.cci), 0)
}

func TestAssemblePool_FreshExistingSkipsStaleProbe(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)

	pool, err := assemblePool(context.Background(), env.cl, 1, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", []string{"fresh-sb-1"}, map[string]bool{"fresh-sb-1": true}, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	entry, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	pool.Release(entry)

	assert.Equal(t, countPoolRequests(env.cci, "POST", "/api/v3/sidecar/instances/fresh-sb-1/ssh/add-key"), 1)
}

func TestAssemblePool_FreshExistingRetriesProvisioningLag(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	env.cci.NotFoundBeforeAddKey = map[string]int{"fresh-sb-1": 1}

	pool, err := assemblePool(context.Background(), env.cl, 1, "validate", "org-1", "snapshot-1",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", []string{"fresh-sb-1"}, map[string]bool{"fresh-sb-1": true}, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	t.Cleanup(func() { pool.Close(context.Background()) })
	entry, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	pool.Release(entry)

	assert.Equal(t, entry.ID, "fresh-sb-1")
	assert.Equal(t, countPoolRequests(env.cci, "POST", "/api/v3/sidecar/instances/fresh-sb-1/ssh/add-key"), 2)
	assert.Equal(t, countPoolRequests(env.cci, "POST", createSidecarPath), 0)
	assert.Equal(t, countPoolDeletes(env.cci), 0)
}

func TestNewPoolRestoresCreationContext(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	assert.NilError(t, savePoolState(projectPoolStatePath(t, env.workDir, "validate"), &poolState{
		SidecarIDs: []string{"existing-sb-1"},
		RepoPath:   "/saved/workspace",
		Image:      "snapshot-1",
	}))

	pool, err := NewPool(context.Background(), env.cl, PoolOptions{
		Size:    1,
		Name:    "validate",
		OrgID:   "org-1",
		WorkDir: env.workDir,
	}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	entry, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	pool.Release(entry)

	assert.Equal(t, pool.image.value, "snapshot-1")
	assert.Equal(t, entry.RepoPath, "/saved/workspace")
}

func TestNewPoolKeepsStateAtStatePath(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	assert.NilError(t, savePoolState(env.statePath, &poolState{
		SidecarIDs: []string{"existing-sb-1"},
		Image:      "snapshot-1",
	}))

	pool, err := NewPool(context.Background(), env.cl, PoolOptions{
		Size:      1,
		Name:      "validate",
		OrgID:     "org-1",
		WorkDir:   env.workDir,
		StatePath: env.statePath,
	}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	entry, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	pool.Release(entry)

	assert.Equal(t, pool.image.value, "snapshot-1")
	assert.DeepEqual(t, pool.ids, []string{"existing-sb-1"})
}

// TestNewPoolAtStatePathLeavesTheProjectsStateAlone covers a pool that belongs
// to something other than the project, such as a factory run: a project pool of
// the same name is someone else's, so it must neither be adopted nor cleared.
func TestNewPoolAtStatePathLeavesTheProjectsStateAlone(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	assert.NilError(t, savePoolState(env.statePath, &poolState{SidecarIDs: []string{"existing-sb-1"}}))
	project := projectPoolStatePath(t, env.workDir, "validate")
	legacy := legacyPoolStatePath(env.workDir, "validate")
	for _, path := range []string{project, legacy} {
		assert.NilError(t, savePoolState(path, &poolState{SidecarIDs: []string{"project-sb"}}))
	}

	pool, err := NewPool(context.Background(), env.cl, PoolOptions{
		Size:      1,
		Name:      "validate",
		OrgID:     "org-1",
		WorkDir:   env.workDir,
		StatePath: env.statePath,
	}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	assert.DeepEqual(t, pool.ids, []string{"existing-sb-1"})

	assert.NilError(t, pool.Destroy(context.Background()))
	_, err = os.Stat(env.statePath)
	assert.Assert(t, os.IsNotExist(err), "the pool's own state should be cleared")
	for _, path := range []string{project, legacy} {
		_, err := os.Stat(path)
		assert.NilError(t, err, "%s should survive", path)
	}
}

func TestNewPoolDeletesSurplusSidecarsFromState(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	assert.NilError(t, savePoolState(projectPoolStatePath(t, env.workDir, "mutate"), &poolState{
		SidecarIDs: []string{"existing-sb-1", "existing-sb-2", "existing-sb-3"},
		Image:      "ubuntu:22.04",
	}))

	pool, err := NewPool(context.Background(), env.cl, PoolOptions{
		Size:    1,
		Name:    "mutate",
		OrgID:   "org-1",
		WorkDir: env.workDir,
	}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	t.Cleanup(func() { pool.Close(context.Background()) })

	assert.Equal(t, countPoolRequests(env.cci, "DELETE", createSidecarPath+"/existing-sb-2"), 1)
	assert.Equal(t, countPoolRequests(env.cci, "DELETE", createSidecarPath+"/existing-sb-3"), 1)
	assert.DeepEqual(t, pool.ids, []string{"existing-sb-1"})
}

func TestNewPoolUsesConfiguredRepoPath(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)

	pool, err := NewPool(context.Background(), env.cl, PoolOptions{
		Size:        1,
		Name:        "validate",
		OrgID:       "org-1",
		Image:       "ubuntu:22.04",
		WorkDir:     env.workDir,
		RepoPath:    "/custom/workspace",
		ExistingIDs: []string{"fresh-sb-1"},
		FreshIDs:    []string{"fresh-sb-1"},
	}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	entry, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	pool.Release(entry)

	assert.Equal(t, entry.RepoPath, "/custom/workspace")
}

// A pool names its workspace after the origin's repo on any host, so factory
// and validate work in a repository that is not on GitHub.
func TestNewPoolNamesWorkspaceFromNonGitHubOrigin(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	setURL := exec.Command("git", "remote", "set-url", "origin", "https://gitlab.com/my-org/gitlab-repo.git")
	setURL.Dir = env.workDir
	out, err := setURL.CombinedOutput()
	assert.NilError(t, err, string(out))

	pool, err := NewPool(context.Background(), env.cl, PoolOptions{
		Size:        1,
		Name:        "validate",
		OrgID:       "org-1",
		Image:       "ubuntu:22.04",
		WorkDir:     env.workDir,
		ExistingIDs: []string{"fresh-sb-1"},
		FreshIDs:    []string{"fresh-sb-1"},
	}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	entry, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	pool.Release(entry)

	assert.Equal(t, entry.RepoPath, DefaultWorkspace("gitlab-repo"))
}

func TestPool_Replace(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)

	pool := &Pool{
		client:     env.cl,
		orgID:      "org-1",
		image:      poolImage{value: "ubuntu:22.04"},
		name:       "validate",
		workDir:    env.workDir,
		repoPath:   DefaultWorkspace("my-repo"),
		free:       make(chan *PoolEntry, 1),
		updates:    make(chan struct{}, 1),
		checkedOut: 1,
	}
	dead := &PoolEntry{ID: "dead-sb-1", RepoPath: DefaultWorkspace("my-repo"), Client: env.cl}
	pool.entries = []*PoolEntry{dead}
	pool.ids = []string{dead.ID}

	err := pool.Replace(context.Background(), dead, func(iostream.Level, string) {})
	assert.NilError(t, err)
	entry, err := pool.Acquire(context.Background())
	assert.NilError(t, err)
	assert.Assert(t, entry.ID != dead.ID)
	assert.Assert(t, entry.Client != nil)
	assert.Equal(t, countPoolDeletes(env.cci), 1)
	assert.Equal(t, countPoolRequests(env.cci, "POST", createSidecarPath), 1)
}

func drainPoolEntries(ctx context.Context, t *testing.T, pool *Pool, n int) []*PoolEntry {
	t.Helper()
	entries := make([]*PoolEntry, n)
	for i := range entries {
		entry, err := pool.Acquire(ctx)
		assert.NilError(t, err)
		entries[i] = entry
	}
	return entries
}

func releasePoolEntries(pool *Pool, entries []*PoolEntry) {
	for _, entry := range entries {
		pool.Release(entry)
	}
}

func TestPool_100Sidecars_NoGoroutineLeak(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)

	const n = 100
	ctx := context.Background()
	noopStatus := iostream.StatusFunc(func(_ iostream.Level, _ string) {})

	pool, err := assemblePool(ctx, env.cl, n, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, noopStatus)
	assert.NilError(t, err)
	entries := drainPoolEntries(ctx, t, pool, n)
	assert.Equal(t, len(pool.ids), n)
	releasePoolEntries(pool, entries)

	runtime.GC()
	time.Sleep(100 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	pool2, err := assemblePool(ctx, env.cl, n, "validate", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", pool.ids, nil, memberOptions{}, noopStatus)
	assert.NilError(t, err)
	assert.Equal(t, len(pool2.ids), n)
	releasePoolEntries(pool2, drainPoolEntries(ctx, t, pool2, n))

	runtime.GC()
	time.Sleep(100 * time.Millisecond)
	afterSecond := runtime.NumGoroutine()
	assert.Assert(t, afterSecond <= baseline+5,
		"goroutine accumulation on second pool run: baseline=%d after=%d delta=%d",
		baseline, afterSecond, afterSecond-baseline)
}

// TestPoolWaitSyncedReportsBeforeReturning confirms that once WaitSynced
// returns, the pool has already reported that every member synced, so callers
// can print their own progress after it.
func TestPoolWaitSyncedReportsBeforeReturning(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)

	var mu sync.Mutex
	var msgs []string
	status := func(_ iostream.Level, msg string) {
		mu.Lock()
		defer mu.Unlock()
		msgs = append(msgs, msg)
	}
	pool, err := assemblePool(context.Background(), env.cl, 2, "review", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", []string{"existing-sb-1", "existing-sb-2"}, nil, memberOptions{}, status)
	assert.NilError(t, err)

	a, err := pool.Acquire(t.Context())
	assert.NilError(t, err)
	b, err := pool.Acquire(t.Context())
	assert.NilError(t, err)
	pool.Release(a)
	pool.Release(b)
	assert.NilError(t, pool.WaitSynced(t.Context()))

	mu.Lock()
	defer mu.Unlock()
	assert.Assert(t, slices.Contains(msgs, "Synced 2 sidecars"), "got %q", msgs)
}

func TestPoolWaitSyncedReturnsSyncError(t *testing.T) {
	done := make(chan struct{})
	close(done)
	syncErr := errors.New("background sync failed")
	pool := &Pool{syncDone: done, syncErr: syncErr}
	assert.ErrorIs(t, pool.WaitSynced(t.Context()), syncErr)
}

// TestPoolWaitSyncedReportsPartialFailure pins why callers wait here rather
// than acquiring every member: with one member held, Acquire never reports the
// other member's failure, but WaitSynced does.
func TestPoolWaitSyncedReportsPartialFailure(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	env.cci.CreateErrorAfter = 2

	pool, err := assemblePool(context.Background(), env.cl, 2, "review", "org-1", "ubuntu:22.04",
		DefaultWorkspace("my-repo"), env.workDir, env.statePath, "", nil, nil, memberOptions{}, func(iostream.Level, string) {})
	assert.NilError(t, err)
	t.Cleanup(func() { pool.Close(context.Background()) })

	entry, err := pool.Acquire(t.Context())
	assert.NilError(t, err)
	defer pool.Release(entry)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	assert.Assert(t, pool.WaitSynced(ctx) != nil)
	assert.NilError(t, ctx.Err())
}

func TestPoolWaitSyncedHonoursCanceledContext(t *testing.T) {
	done := make(chan struct{})
	pool := &Pool{syncDone: done}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.ErrorIs(t, pool.WaitSynced(ctx), context.Canceled)
}

// The image is picked once, only when a member has to be replaced, and a picked
// default image is what the state then remembers.
func TestNewPoolResolvesTheImageOnceWhenItReplaces(t *testing.T) {
	env := setupPoolTest(t)
	t.Chdir(env.workDir)
	env.cci.StaleAfterAddKey = map[string]int{"sb-1": 1, "sb-2": 1}
	err := savePoolState(env.statePath, &poolState{Image: "snap-removed"})
	assert.NilError(t, err)
	var picks atomic.Int32
	var msgs messages

	pool, err := NewPool(context.Background(), env.cl, PoolOptions{
		Size:             2,
		Name:             "validate",
		OrgID:            "org-1",
		WorkDir:          env.workDir,
		StatePath:        env.statePath,
		ExistingIDs:      []string{"sb-1", "sb-2"},
		ResolveImage:     func(context.Context) string { picks.Add(1); return "" },
		AnnounceCreation: true,
	}, msgs.status)
	assert.NilError(t, err)
	err = pool.WaitSynced(context.Background())
	assert.NilError(t, err)

	assert.Check(t, cmp.Equal(picks.Load(), int32(1)))
	for _, sc := range env.cci.Sidecars {
		assert.Check(t, cmp.Equal(sc.Image, ""))
	}
	state, err := loadPoolState(env.statePath, "")
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(state.Image, ""))
	for _, id := range []string{"sb-1", "sb-2"} {
		want := "sidecar " + id + " became stale during sync, creating replacement from the default image..."
		assert.Check(t, msgs.contain(want), "want %q in %v", want, msgs.lines)
	}
}

// messages collects the status lines a pool reports, from any goroutine.
type messages struct {
	mu    sync.Mutex
	lines []string
}

func (m *messages) status(_ iostream.Level, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lines = append(m.lines, msg)
}

func (m *messages) contain(want string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Contains(m.lines, want)
}

func TestCreationMessage(t *testing.T) {
	tests := []struct {
		name     string
		kept     int
		replaced []string
		added    int
		image    string
		want     string
	}{
		{
			name:  "new pool of one",
			added: 1,
			image: "snap-1",
			want:  "creating 1 sidecar from image snap-1",
		},
		{
			name:  "new pool",
			added: 3,
			image: "snap-1",
			want:  "creating 3 sidecars from image snap-1",
		},
		{
			name:  "grown",
			kept:  1,
			added: 2,
			image: "snap-1",
			want:  "keeping 1 sidecar; creating 2 more from image snap-1",
		},
		{
			name:     "replaced",
			kept:     2,
			replaced: []string{"a"},
			image:    "snap-1",
			want:     "keeping 2 sidecars; replacing a with a new one from image snap-1",
		},
		{
			name:     "none kept",
			replaced: []string{"a", "b"},
			want:     "replacing a, b with 2 new ones from the default image",
		},
		{
			name:     "replaced and grown",
			kept:     1,
			replaced: []string{"a"},
			added:    1,
			want:     "keeping 1 sidecar; replacing a with a new one and creating 1 more from the default image",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := creationMessage(tt.kept, tt.replaced, tt.added, tt.image)
			assert.Check(t, cmp.Equal(got, tt.want))
		})
	}
}
