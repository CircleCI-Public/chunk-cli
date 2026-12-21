package sidecar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/gitremote"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
)

// syncFanOutConcurrency caps concurrent sidecar syncs during pool sync, so a
// large pool does not open an SSH proxy and walk the tree for every sidecar at
// once.
const syncFanOutConcurrency = 8

// PoolEntry is a single ready-to-use sidecar checked out from a Pool.
type PoolEntry struct {
	ID       string
	RepoPath string
	Client   *circleci.Client
}

// poolSync syncs the local tree to one pool member. It is a variable so pool
// tests can stand in for rsync, which cannot run against the fake SSH server.
var poolSync = rsyncPoolSidecar

// Pool manages sidecars up to a fixed capacity as a work queue for concurrent tasks.
type Pool struct {
	free     chan *PoolEntry
	updates  chan struct{}
	ids      []string
	entries  []*PoolEntry
	client   *circleci.Client
	workDir  string
	orgID    string
	image    poolImage
	name     string
	repoPath string
	pinned   bool
	announce bool

	// statePath is where the pool's state is kept; legacyStatePath, when set,
	// is read when it has nothing.
	statePath       string
	legacyStatePath string

	mu             sync.Mutex
	stateMu        sync.Mutex
	pendingSyncs   int
	pendingCreates int
	checkedOut     int
	closed         bool
	syncErr        error
	createCancel   context.CancelFunc
	createDone     chan struct{}
	syncDone       chan struct{}
}

type poolState struct {
	SidecarIDs []string `json:"sidecar_ids"`
	RepoPath   string   `json:"repo_path"`
	OrgID      string   `json:"org_id,omitempty"`
	Image      string   `json:"image,omitempty"`
}

// PoolOptions describes the resources and persisted identity of a pool.
type PoolOptions struct {
	Size  int
	Name  string
	OrgID string
	Image string
	// WorkDir is the tree synced to every member.
	WorkDir string
	// StateDir is the project whose data directory keys the pool's state, when
	// that is not WorkDir: for a pool synced from a checkout of the project's
	// tree. When empty, WorkDir keys it.
	StateDir string
	// StatePath is the pool's state file, for a pool that belongs to
	// something other than a project. When empty, state is keyed by StateDir.
	StatePath   string
	RepoPath    string
	ExistingIDs []string
	FreshIDs    []string
	// Pinned means the caller named the existing sidecars: one that is gone or
	// out of date fails the pool instead of being replaced.
	Pinned bool
	// ResolveImage picks the image when Image is empty, the first time a sidecar
	// has to be created. When set, the image remembered in pool state is not used.
	ResolveImage func(ctx context.Context) string
	// AnnounceCreation reports, before any sidecar is created, how many the pool
	// creates, from which image, and which existing ones it keeps or replaces.
	AnnounceCreation bool
}

// memberOptions is how a pool treats members that are missing or gone.
type memberOptions struct {
	pinned       bool
	announce     bool
	resolveImage func(context.Context) string
}

// ImageLabel names image in a message; "" is the API's default image.
func ImageLabel(image string) string {
	if image == "" {
		return "the default image"
	}
	return "image " + image
}

// creationMessage says what a pool is about to create, from which image, and
// what becomes of the sidecars it already had.
func creationMessage(kept int, replaced []string, added int, image string) string {
	var msg string
	if kept > 0 {
		msg = fmt.Sprintf("keeping %s; ", sidecarCount(kept))
	}
	switch len(replaced) {
	case 0:
	case 1:
		msg += fmt.Sprintf("replacing %s with a new one", replaced[0])
	default:
		msg += fmt.Sprintf("replacing %s with %d new ones", strings.Join(replaced, ", "), len(replaced))
	}
	if added > 0 {
		if len(replaced) > 0 {
			msg += " and "
		}
		if kept > 0 || len(replaced) > 0 {
			msg += fmt.Sprintf("creating %d more", added)
		} else {
			msg += "creating " + sidecarCount(added)
		}
	}
	return msg + " from " + ImageLabel(image)
}

func sidecarCount(n int) string {
	if n == 1 {
		return "1 sidecar"
	}
	return fmt.Sprintf("%d sidecars", n)
}

// poolImage is the image a pool's new members boot. When resolve is set and no
// image is, the image is picked the first time a member needs it, and once
// however many members ask.
type poolImage struct {
	mu       sync.Mutex
	value    string
	resolve  func(context.Context) string
	resolved bool
}

func (i *poolImage) get(ctx context.Context) string {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.value == "" && i.resolve != nil && !i.resolved {
		i.value = i.resolve(ctx)
		i.resolved = true
	}
	return i.value
}

// saved is the image to record in the pool's state, and whether it was picked
// by resolve: a picked "" is the default image, not an unknown one.
func (i *poolImage) saved() (image string, resolved bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.value, i.resolved
}

func poolStatePath(stateDir, name string) (string, error) {
	dataDir, err := config.ProjectDataDir(stateDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(dataDir, "pools", name+".json"), nil
}

// legacyPoolStatePath is where pool state lived inside the synced tree. It is
// read when the new path has nothing.
func legacyPoolStatePath(stateDir, name string) string {
	return filepath.Join(stateDir, ".chunk", name+"-pool.json")
}

func loadPoolState(path, legacy string) (*poolState, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && legacy != "" {
		data, err = os.ReadFile(legacy)
	}
	if err != nil {
		return nil, err
	}
	var state poolState
	return &state, json.Unmarshal(data, &state)
}

func savePoolState(path string, state *poolState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("marshal pool state: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create pool state directory: %w", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write pool state: %w", err)
	}
	return nil
}

// clearPoolState also removes the legacy file, or the next load would fall
// back to it and resurrect sidecars that were just deleted.
func clearPoolState(path, legacy string) {
	_ = os.Remove(path)
	if legacy != "" {
		_ = os.Remove(legacy)
	}
}

func NewPool(
	ctx context.Context,
	client *circleci.Client,
	opts PoolOptions,
	status iostream.StatusFunc,
) (*Pool, error) {
	if opts.Size < 1 {
		return nil, errors.New("pool size must be positive")
	}
	statePath, legacyStatePath := opts.StatePath, ""
	if statePath == "" {
		stateDir := opts.StateDir
		if stateDir == "" {
			stateDir = opts.WorkDir
		}
		var err error
		if statePath, err = poolStatePath(stateDir, opts.Name); err != nil {
			return nil, fmt.Errorf("pool: resolve state path: %w", err)
		}
		legacyStatePath = legacyPoolStatePath(stateDir, opts.Name)
	}
	state, _ := loadPoolState(statePath, legacyStatePath)
	repoPath := opts.RepoPath
	if repoPath == "" && state != nil {
		repoPath = state.RepoPath
	}
	if repoPath == "" {
		repo, err := gitremote.RepoName(ctx, opts.WorkDir)
		if err != nil {
			return nil, fmt.Errorf("pool: detect repo: %w", err)
		}
		repoPath = DefaultWorkspace(repo)
	}
	image := opts.Image
	if image == "" && opts.ResolveImage == nil && state != nil {
		image = state.Image
	}

	existingIDs := append([]string(nil), opts.ExistingIDs...)
	if state != nil && len(state.SidecarIDs) > 0 && len(existingIDs) == 0 {
		existingIDs = append(existingIDs, state.SidecarIDs...)
	}
	if len(existingIDs) > opts.Size {
		// Surplus sidecars from the pool's own state would drop out of state
		// untracked, so delete them. Caller-supplied IDs belong to the caller.
		if len(opts.ExistingIDs) == 0 {
			surplus := existingIDs[opts.Size:]
			status(iostream.LevelInfo, fmt.Sprintf("deleting %d surplus pool sidecar(s)...", len(surplus)))
			for _, id := range deleteSidecarsConcurrently(context.WithoutCancel(ctx), client, surplus) {
				status(iostream.LevelWarn, fmt.Sprintf("could not delete surplus sidecar %s", id))
			}
		}
		existingIDs = existingIDs[:opts.Size]
	}

	freshIDs := make(map[string]bool, len(opts.FreshIDs))
	for _, id := range opts.FreshIDs {
		freshIDs[id] = true
	}
	return assemblePool(ctx, client, opts.Size, opts.Name, opts.OrgID, image, repoPath, opts.WorkDir, statePath, legacyStatePath, existingIDs, freshIDs, memberOptions{pinned: opts.Pinned, announce: opts.AnnounceCreation, resolveImage: opts.ResolveImage}, status)
}

func assemblePool(
	ctx context.Context,
	client *circleci.Client,
	n int,
	name, orgID, image, repoPath, workDir, statePath, legacyStatePath string,
	existingIDs []string,
	freshIDs map[string]bool,
	members memberOptions,
	status iostream.StatusFunc,
) (*Pool, error) {
	aliveExisting := existingIDs[:0:0]
	var staleIDs []string
	staleFlags := make([]bool, len(existingIDs))
	var swg sync.WaitGroup
	for i, id := range existingIDs {
		// A pinned member is never replaced, so there is nothing to learn from
		// probing it: its own sync reports what is wrong with it.
		if freshIDs[id] || members.pinned {
			continue
		}
		swg.Add(1)
		go func(i int, id string) {
			defer swg.Done()
			staleFlags[i] = IsDefinitelyStale(ctx, client, id)
		}(i, id)
	}
	swg.Wait()

	for i, id := range existingIDs {
		if staleFlags[i] {
			staleIDs = append(staleIDs, id)
			continue
		}
		aliveExisting = append(aliveExisting, id)
	}

	newCount := n - len(aliveExisting)
	pool := &Pool{
		free:            make(chan *PoolEntry, n),
		updates:         make(chan struct{}, 1),
		client:          client,
		workDir:         workDir,
		statePath:       statePath,
		legacyStatePath: legacyStatePath,
		orgID:           orgID,
		image:           poolImage{value: image, resolve: members.resolveImage},
		name:            name,
		repoPath:        repoPath,
		pinned:          members.pinned,
		announce:        members.announce,
	}

	if newCount > 0 && members.announce {
		status(iostream.LevelInfo, creationMessage(len(aliveExisting), staleIDs, newCount-len(staleIDs), pool.image.get(ctx)))
	}

	cleanCtx := context.Background()
	if len(staleIDs) > 0 {
		var delWg sync.WaitGroup
		for _, id := range staleIDs {
			delWg.Add(1)
			go func(id string) {
				defer delWg.Done()
				if !members.announce {
					status(iostream.LevelInfo, fmt.Sprintf("sidecar %s is stale, creating replacement...", id))
				}
				_ = client.DeleteSidecar(cleanCtx, id)
			}(id)
		}
		delWg.Wait()
	}

	goodNew := make([]string, 0, n-len(aliveExisting))
	var cloneSnapshotID, cloneSeedID string
	if newCount > 0 {
		seedIdx := len(aliveExisting)
		seed, err := Create(ctx, client, orgID, fmt.Sprintf("%s-%d", name, seedIdx), pool.image.get(ctx), "")
		if err != nil {
			return nil, fmt.Errorf("create sidecar %d: %w", seedIdx, err)
		}
		status(iostream.LevelInfo, fmt.Sprintf("created sidecar %d (%s)", seedIdx, seed.ID))

		if err := poolSync(ctx, client, seed.ID, true, repoPath, workDir, status); err != nil {
			_ = client.DeleteSidecar(cleanCtx, seed.ID)
			return nil, fmt.Errorf("pool seed sync: %w", err)
		}

		if newCount == 1 {
			goodNew = append(goodNew, seed.ID)
		} else {
			snap, err := client.CreateSnapshot(ctx, seed.ID, fmt.Sprintf("%s-seed-%d", name, time.Now().UTC().UnixNano()))
			if err != nil {
				_ = client.DeleteSidecar(cleanCtx, seed.ID)
				return nil, fmt.Errorf("pool snapshot: %w", err)
			}
			status(iostream.LevelInfo, fmt.Sprintf("created seed snapshot %s", snap.ID))
			cloneSnapshotID = snap.ID
			cloneSeedID = seed.ID
		}
	}

	if len(aliveExisting) > 0 {
		status(iostream.LevelInfo, fmt.Sprintf("syncing to %d sidecars...", len(aliveExisting)))
	}
	if cloneSnapshotID == "" && len(goodNew) > 0 && len(staleIDs) > 0 {
		if err := replaceActiveSidecars(context.WithoutCancel(ctx), map[string]string{staleIDs[0]: goodNew[0]}); err != nil {
			deleteSidecars(client, goodNew)
			return nil, fmt.Errorf("update active pool after replacement: %w", err)
		}
		staleIDs = staleIDs[1:]
	}

	allIDs := make([]string, 0, len(aliveExisting)+len(goodNew))
	allIDs = append(allIDs, aliveExisting...)
	allIDs = append(allIDs, goodNew...)
	pendingCreates := 0
	if cloneSnapshotID != "" {
		pendingCreates = newCount
	}

	entries := make([]*PoolEntry, len(allIDs))
	for i, id := range allIDs {
		entries[i] = &PoolEntry{ID: id, RepoPath: repoPath, Client: client}
	}

	for _, entry := range entries[len(aliveExisting):] {
		pool.free <- entry
	}
	pool.ids = allIDs
	pool.entries = entries
	pool.pendingSyncs = len(aliveExisting)
	pool.pendingCreates = pendingCreates

	// A pinned member may turn out to be unusable, and then the state must not
	// name it.
	if !members.pinned {
		if err := pool.persistState(); err != nil {
			deleteSidecars(client, goodNew)
			if cloneSeedID != "" {
				_ = client.DeleteSidecar(cleanCtx, cloneSeedID)
			}
			return nil, fmt.Errorf("pool state: %w", err)
		}
	}
	if cloneSnapshotID != "" {
		pool.startCloneCreation(ctx, cloneSnapshotID, cloneSeedID, newCount, staleIDs, status)
	}
	if len(aliveExisting) > 0 {
		pool.startBackgroundSync(ctx, aliveExisting, freshIDs, status)
	}

	return pool, nil
}

func deleteSidecars(client *circleci.Client, ids []string) {
	ctx := context.Background()
	for _, id := range ids {
		_ = client.DeleteSidecar(ctx, id)
	}
}

// Replace removes a checked-out, unusable entry and makes a freshly synced
// replacement available to future Acquire calls.
func (p *Pool) Replace(ctx context.Context, dead *PoolEntry, status iostream.StatusFunc) error {
	cleanupCtx := context.WithoutCancel(ctx)
	_ = p.client.DeleteSidecar(cleanupCtx, dead.ID)

	sc, err := Create(ctx, p.client, p.orgID, fmt.Sprintf("%s-rebuilt-%d", p.name, time.Now().UTC().UnixNano()), p.image.get(ctx), "")
	if err != nil {
		err = fmt.Errorf("replace: create sidecar: %w", err)
		p.retire(dead, err)
		return err
	}

	if err := poolSync(ctx, p.client, sc.ID, true, dead.RepoPath, p.dir(), status); err != nil {
		_ = p.client.DeleteSidecar(cleanupCtx, sc.ID)
		err = fmt.Errorf("replace: sync sidecar: %w", err)
		p.retire(dead, err)
		return err
	}

	replacement := &PoolEntry{ID: sc.ID, RepoPath: dead.RepoPath, Client: p.client}
	if err := replaceActiveSidecars(context.WithoutCancel(ctx), map[string]string{dead.ID: replacement.ID}); err != nil {
		_ = p.client.DeleteSidecar(context.Background(), replacement.ID)
		err = fmt.Errorf("replace: update active state: %w", err)
		p.retire(dead, err)
		return err
	}

	p.mu.Lock()
	index := slices.IndexFunc(p.entries, func(entry *PoolEntry) bool { return entry.ID == dead.ID })
	if index < 0 {
		p.mu.Unlock()
		_ = p.client.DeleteSidecar(context.Background(), replacement.ID)
		err = fmt.Errorf("replace: sidecar %s is not a pool member", dead.ID)
		p.retire(dead, err)
		return err
	}
	p.entries[index] = replacement
	p.ids[index] = replacement.ID
	if p.checkedOut > 0 {
		p.checkedOut--
	}
	p.free <- replacement
	p.mu.Unlock()
	p.notifyUpdate()

	if err := p.persistState(); err != nil {
		clearPoolState(p.statePath, p.legacyStatePath)
		status(iostream.LevelWarn, fmt.Sprintf("could not save pool state: %v", err))
	}
	status(iostream.LevelInfo, fmt.Sprintf("replacement sidecar: %s", replacement.ID))
	return nil
}

func (p *Pool) retire(dead *PoolEntry, cause error) {
	p.mu.Lock()
	index := slices.IndexFunc(p.entries, func(entry *PoolEntry) bool { return entry.ID == dead.ID })
	if index >= 0 {
		p.entries = slices.Delete(p.entries, index, index+1)
		p.ids = slices.Delete(p.ids, index, index+1)
	}
	if p.checkedOut > 0 {
		p.checkedOut--
	}
	p.syncErr = errors.Join(p.syncErr, cause)
	p.mu.Unlock()
	_ = p.persistState()
	p.notifyUpdate()
}

type cloneResult struct {
	id  string
	err error
}

func (p *Pool) startCloneCreation(
	ctx context.Context,
	snapshotID, seedID string,
	count int,
	staleIDs []string,
	status iostream.StatusFunc,
) {
	createCtx, cancel := context.WithCancel(ctx)
	cleanupCtx := context.WithoutCancel(ctx)
	results := make(chan cloneResult, count)
	done := make(chan struct{})
	p.mu.Lock()
	p.createCancel = cancel
	p.createDone = done
	p.mu.Unlock()

	baseIndex := len(p.entries)
	for i := range count {
		go func(i int) {
			index := baseIndex + i
			sc, err := Create(createCtx, p.client, p.orgID, fmt.Sprintf("%s-%d", p.name, index), snapshotID, "")
			if err != nil {
				results <- cloneResult{err: fmt.Errorf("create sidecar %d from snapshot: %w", index, err)}
				return
			}
			status(iostream.LevelInfo, fmt.Sprintf("created sidecar %d (%s)", index, sc.ID))
			results <- cloneResult{id: sc.ID}
		}(i)
	}

	go func() {
		defer close(done)
		defer cancel()
		defer func() { _ = p.client.DeleteSidecar(cleanupCtx, seedID) }()
		replacementIndex := 0
		for range count {
			result := <-results
			if result.err != nil {
				status(iostream.LevelWarn, result.err.Error())
				p.finishCreate(nil, result.err, status)
				continue
			}

			if replacementIndex < len(staleIDs) {
				staleID := staleIDs[replacementIndex]
				if err := replaceActiveSidecars(context.WithoutCancel(ctx), map[string]string{staleID: result.id}); err != nil {
					_ = p.client.DeleteSidecar(cleanupCtx, result.id)
					err = fmt.Errorf("replace active sidecar %s: %w", staleID, err)
					status(iostream.LevelWarn, err.Error())
					p.finishCreate(nil, err, status)
					continue
				}
				replacementIndex++
				status(iostream.LevelInfo, fmt.Sprintf("replacement sidecar: %s", result.id))
			}

			p.finishCreate(&PoolEntry{ID: result.id, RepoPath: p.repoPath, Client: p.client}, nil, status)
		}

		for _, staleID := range staleIDs[replacementIndex:] {
			if _, err := RemoveActiveSidecar(context.WithoutCancel(ctx), staleID); err != nil {
				status(iostream.LevelWarn, fmt.Sprintf("could not remove failed sidecar %s from active pool: %v", staleID, err))
			}
		}
	}()
}

func (p *Pool) finishCreate(entry *PoolEntry, err error, status iostream.StatusFunc) {
	p.mu.Lock()
	if p.pendingCreates > 0 {
		p.pendingCreates--
	}
	if err != nil {
		p.syncErr = errors.Join(p.syncErr, err)
	}
	closed := p.closed
	if entry != nil && !closed {
		p.ids = append(p.ids, entry.ID)
		p.entries = append(p.entries, entry)
		p.free <- entry
	}
	p.mu.Unlock()

	if entry != nil && closed {
		_ = p.client.DeleteSidecar(context.Background(), entry.ID)
	} else if entry != nil {
		if err := p.persistState(); err != nil {
			status(iostream.LevelWarn, fmt.Sprintf("could not save pool state: %v", err))
		}
	}
	p.notifyUpdate()
}

func (p *Pool) persistState() error {
	p.stateMu.Lock()
	defer p.stateMu.Unlock()

	image, imageResolved := p.image.saved()
	p.mu.Lock()
	state := &poolState{
		SidecarIDs: slices.Clone(p.ids),
		RepoPath:   p.repoPath,
		OrgID:      p.orgID,
		Image:      image,
	}
	p.mu.Unlock()

	stored, err := loadPoolState(p.statePath, p.legacyStatePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if stored != nil {
		if state.RepoPath == "" {
			state.RepoPath = stored.RepoPath
		}
		if state.OrgID == "" {
			state.OrgID = stored.OrgID
		}
		if state.Image == "" && !imageResolved {
			state.Image = stored.Image
		}
	}
	return savePoolState(p.statePath, state)
}

// SetWorkDir makes dir the tree a member the pool makes from now on is synced
// from, such as a replacement for one that died: for a pool made from one
// tree and handed to work in another.
func (p *Pool) SetWorkDir(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.workDir = dir
}

// dir is the tree members are synced from.
func (p *Pool) dir() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.workDir
}

func (p *Pool) Acquire(ctx context.Context) (*PoolEntry, error) {
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, errors.New("pool is destroyed")
		}
		if p.pendingSyncs == 0 && p.pendingCreates == 0 && len(p.free) == 0 && p.checkedOut == 0 && p.syncErr != nil {
			err := p.syncErr
			p.mu.Unlock()
			return nil, err
		}
		select {
		case entry := <-p.free:
			p.checkedOut++
			p.mu.Unlock()
			return entry, nil
		default:
			p.mu.Unlock()
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-p.updates:
		}
	}
}

func (p *Pool) Release(entry *PoolEntry) {
	p.mu.Lock()
	if p.checkedOut > 0 {
		p.checkedOut--
	}
	closed := p.closed
	if !closed {
		p.free <- entry
	}
	p.mu.Unlock()
	if closed {
		_ = p.client.DeleteSidecar(context.Background(), entry.ID)
	}
	p.notifyUpdate()
}

// IDs returns the sidecar IDs currently backing the pool. A sidecar still
// being created in the background is not yet included.
func (p *Pool) IDs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.ids)
}

// Close keeps the pool's sidecars for reuse. It lets in-flight creates finish
// so their sidecars are recorded in pool state: a cancelled create may still
// be provisioned server-side under an ID the client never learns. Creates
// still pending when ctx ends are cancelled.
func (p *Pool) Close(ctx context.Context) {
	if !p.waitForBackground(ctx) {
		p.cancelCreates()
	}
}

// Destroy deletes every pool sidecar and clears pool state. Sidecars that
// could not be deleted stay in pool state so a later run can retry them.
func (p *Pool) Destroy(ctx context.Context) error {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.cancelCreates()
	// The creation collector deletes the seed and any clone that lands after
	// closing, so wait for it before the process can exit.
	p.waitForBackground(ctx)

	p.mu.Lock()
	ids := slices.Clone(p.ids)
	p.mu.Unlock()
	failed := deleteSidecarsConcurrently(ctx, p.client, ids)
	p.notifyUpdate()
	if len(failed) == 0 {
		clearPoolState(p.statePath, p.legacyStatePath)
		return nil
	}

	p.mu.Lock()
	p.ids = failed
	p.mu.Unlock()
	if err := p.persistState(); err != nil {
		return fmt.Errorf("delete %d sidecar(s) %v; save pool state: %w", len(failed), failed, err)
	}
	return fmt.Errorf("delete %d sidecar(s): %v", len(failed), failed)
}

func (p *Pool) cancelCreates() {
	p.mu.Lock()
	cancel := p.createCancel
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// WaitSynced waits for clone creation and background sync to finish, including
// the status they report on completion, and returns the error of any member
// that failed. Acquire can hand out a member as soon as its own sync ends,
// before the pool reports that every sync has; callers that want that report
// to precede their own output, or want a failed member to stop them before
// they start, wait here first.
func (p *Pool) WaitSynced(ctx context.Context) error {
	if !p.waitForBackground(ctx) {
		return ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.syncErr
}

// waitForBackground waits for clone creation and background sync to finish.
// It reports false if ctx ended first.
func (p *Pool) waitForBackground(ctx context.Context) bool {
	p.mu.Lock()
	createDone := p.createDone
	syncDone := p.syncDone
	p.mu.Unlock()
	for _, done := range []chan struct{}{createDone, syncDone} {
		if done == nil {
			continue
		}
		select {
		case <-done:
		case <-ctx.Done():
			return false
		}
	}
	return true
}

func deleteSidecarsConcurrently(ctx context.Context, client *circleci.Client, ids []string) []string {
	var mu sync.Mutex
	var failed []string
	sem := make(chan struct{}, syncFanOutConcurrency)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if err := client.DeleteSidecar(ctx, id); err != nil && !circleci.SidecarGone(err) {
				mu.Lock()
				failed = append(failed, id)
				mu.Unlock()
			}
		}(id)
	}
	wg.Wait()
	slices.Sort(failed)
	return failed
}

func (p *Pool) startBackgroundSync(ctx context.Context, sidecarIDs []string, freshIDs map[string]bool, status iostream.StatusFunc) {
	done := make(chan struct{})
	p.mu.Lock()
	p.syncDone = done
	// Existing sidecars occupy the leading entries; snapshot them before clone
	// creation can append to or retirement can shift p.entries.
	entries := slices.Clone(p.entries[:len(sidecarIDs)])
	p.mu.Unlock()

	parallelism := len(sidecarIDs)
	if parallelism > syncFanOutConcurrency {
		parallelism = syncFanOutConcurrency
	}

	sem := make(chan struct{}, parallelism)
	var wg sync.WaitGroup
	for i, id := range sidecarIDs {
		wg.Add(1)
		go func(id string, entry *PoolEntry) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			err := poolSync(ctx, p.client, id, freshIDs[id], entry.RepoPath, p.dir(), status)
			if isStaleSyncError(err) && !p.pinned {
				stale := entry
				entry, err = p.replaceStaleEntry(ctx, stale, status)
				if err == nil {
					p.mu.Lock()
					index := slices.IndexFunc(p.entries, func(e *PoolEntry) bool { return e.ID == stale.ID })
					if index >= 0 {
						p.entries[index] = entry
						p.ids[index] = entry.ID
					}
					p.mu.Unlock()
					if index < 0 {
						_ = p.client.DeleteSidecar(context.WithoutCancel(ctx), entry.ID)
						entry, err = stale, fmt.Errorf("replace stale sidecar: %s is not a pool member", stale.ID)
					}
				}
			}
			p.finishSync(entry, err)
		}(id, entries[i])
	}

	go func() {
		defer close(done)
		wg.Wait()
		p.mu.Lock()
		doneWithoutError := p.pendingSyncs == 0 && p.syncErr == nil && !p.closed
		p.mu.Unlock()
		if doneWithoutError {
			if err := p.persistState(); err != nil {
				status(iostream.LevelWarn, fmt.Sprintf("could not save pool state: %v", err))
			}
			status(iostream.LevelDone, fmt.Sprintf("Synced %d sidecars", len(sidecarIDs)))
		}
		p.notifyUpdate()
	}()
}

func isStaleSyncError(err error) bool {
	return err != nil && (circleci.SidecarGone(err) || circleci.SidecarOutOfDate(err))
}

func (p *Pool) replaceStaleEntry(ctx context.Context, stale *PoolEntry, status iostream.StatusFunc) (*PoolEntry, error) {
	if p.announce {
		image := ImageLabel(p.image.get(ctx))
		status(iostream.LevelInfo, fmt.Sprintf("sidecar %s became stale during sync, creating replacement from %s...", stale.ID, image))
	} else {
		status(iostream.LevelInfo, fmt.Sprintf("sidecar %s became stale during sync, creating replacement...", stale.ID))
	}
	_ = p.client.DeleteSidecar(context.Background(), stale.ID)

	sc, err := Create(ctx, p.client, p.orgID, fmt.Sprintf("%s-rebuilt-%d", p.name, time.Now().UTC().UnixNano()), p.image.get(ctx), "")
	if err != nil {
		return stale, fmt.Errorf("replace stale sidecar: create: %w", err)
	}
	replacement := &PoolEntry{ID: sc.ID, RepoPath: stale.RepoPath, Client: p.client}
	if err := poolSync(ctx, p.client, replacement.ID, true, stale.RepoPath, p.dir(), status); err != nil {
		_ = p.client.DeleteSidecar(context.Background(), replacement.ID)
		return stale, fmt.Errorf("replace stale sidecar: sync: %w", err)
	}
	if err := replaceActiveSidecars(context.WithoutCancel(ctx), map[string]string{stale.ID: replacement.ID}); err != nil {
		_ = p.client.DeleteSidecar(context.Background(), replacement.ID)
		return stale, fmt.Errorf("replace stale sidecar: update active state: %w", err)
	}
	status(iostream.LevelInfo, fmt.Sprintf("replacement sidecar: %s", replacement.ID))
	return replacement, nil
}

func (p *Pool) finishSync(entry *PoolEntry, err error) {
	p.mu.Lock()
	if err != nil {
		p.syncErr = errors.Join(p.syncErr, fmt.Errorf("sidecar %s: %w", entry.ID, err))
	} else if !p.closed {
		p.free <- entry
	}
	closed := p.closed
	if p.pendingSyncs > 0 {
		p.pendingSyncs--
	}
	p.mu.Unlock()
	if err == nil && closed {
		_ = p.client.DeleteSidecar(context.Background(), entry.ID)
	}
	p.notifyUpdate()
}

func (p *Pool) notifyUpdate() {
	select {
	case p.updates <- struct{}{}:
	default:
	}
}
