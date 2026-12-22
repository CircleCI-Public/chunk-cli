package fakes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// FactoryWorkerID is the worker ClaimFactoryPlan claims plans for.
const FactoryWorkerID = "fake-worker"

// factoryPlan is a plan the fake holds, with its comments in the order they
// were made, as conductor keeps them. Its state is its flow's.
type factoryPlan struct {
	id, title, state, branch, text string
	// factory is the ID of the factory the create named, "" for none.
	factory              string
	createdAt, updatedAt time.Time
	// noFlow is whether DropFactoryFlow took the plan's flow away, as a plan
	// made before conductor gave every plan one has none.
	noFlow bool
	// worker is the factory worker claiming the plan, "" when none does.
	worker string
	events []string
	// reasons are the reasons sent with events, parallel to them: an
	// end's reason, "" for any other event.
	reasons []string
	// inputs are the values input events set, parallel to events: true, or
	// the comment IDs as []string; nil for end.
	inputs []any
	// applicable are the human events the flow serves in next, as a test
	// sets them with SetFactoryApplicableEvents.
	applicable []string
	// required are the human events the flow serves in next with
	// is_required, as a test sets them with SetFactoryRequiredEvents.
	required []string
	// units replace the units its structured content parses from text; nil
	// until SetFactoryPlanUnits.
	units []FactoryUnit
	// openQuestions are the questions its structured content serves as
	// items.open_questions; nil until SetFactoryPlanOpenQuestionObjects.
	openQuestions []string
	// noStructured is whether FailFactoryStructuredContent has the plan's
	// structured content answer 404.
	noStructured bool
	// taskID and taskCategory are the task the flow has out, as a test sets
	// it with SetFactoryTask; "" when none is. taskIDOnly serves its
	// reference as an older factory did, with no attributes.
	taskID, taskCategory string
	taskIDOnly           bool
	comments             []factoryComment
	// parent is the plan this one is a sub-plan of, "" for none, as a test
	// sets it with SetFactoryParent.
	parent string
	// status is the flow's status fields, as a test sets them with
	// SetFactoryFlowStatus.
	status FactoryFlowStatus
	// blockedBy are the plans blocking this one, in the order blocked.
	blockedBy []factoryBlock
	// repos are the GitHub repositories the plan was created with, as
	// owner/name.
	repos []string
	// seq orders plans by creation, as created_at and id order conductor's.
	seq int
}

// factoryBlock is plan id blocking another until it reaches until.
type factoryBlock struct{ id, until string }

type factoryComment struct {
	id, quotedText, body string
	createdAt            time.Time
	resolvedAt           *time.Time
}

// registerFactory serves the factory plan, comment, flow and event routes of
// the V3 API.
func (f *FakeCircleCI) registerFactory(r *gin.Engine) {
	r.POST("/api/v3/factory/plans", f.handleCreatePlan)
	r.GET("/api/v3/factory/factories", f.handleListFactories)
	r.POST("/api/v3/factory/environments", f.handleCreateEnvironment)
	r.GET("/api/v3/factory/environments", f.handleListEnvironments)
	r.GET("/api/v3/factory/environments/:id", f.handleGetEnvironment)
	r.PUT("/api/v3/factory/environments/:id", f.handleReplaceEnvironment)
	r.DELETE("/api/v3/factory/environments/:id", f.handleDeleteEnvironment)
	r.GET("/api/v3/factory/plans", f.handleListPlans)
	r.GET("/api/v3/factory/plans/:id", f.handleGetPlan)
	r.DELETE("/api/v3/factory/plans/:id", f.handleDeletePlan)
	r.GET("/api/v3/factory/plans/:id/text", f.handleGetPlanText)
	r.PUT("/api/v3/factory/plans/:id/text", f.handlePutPlanText)
	r.GET("/api/v3/factory/plans/:id/structured-content", f.handleGetPlanStructuredContent)
	r.POST("/api/v3/factory/comments", f.handleCreateComment)
	r.GET("/api/v3/factory/comments", f.handleListComments)
	r.PUT("/api/v3/factory/comments/:id/body", f.handlePutCommentBody)
	r.POST("/api/v3/factory/comments/:id/resolve", f.handleResolveComment)
	r.DELETE("/api/v3/factory/comments/:id", f.handleDeleteComment)
	r.GET("/api/v3/factory/flows", f.handleListFlows)
	r.GET("/api/v3/factory/flows/:id", f.handleGetFlow)
	r.GET("/api/v3/factory/flows/:id/blockers", f.handleListFlowBlockers)
	r.POST("/api/v3/factory/check-runs", f.handleCreateCheckRun)
	r.GET("/api/v3/factory/check-runs", f.handleListCheckRuns)
	r.POST("/api/v3/factory/events", f.handleCreateEvent)
	r.POST("/api/v3/factory/flows/:id/release", f.handleReleaseFlow)
	r.POST("/api/v3/factory/flows/:id/claim", f.handleClaimFlow)
	r.GET("/api/v3/factory/workers", f.handleListWorkers)
	r.GET("/api/v3/factory/workers/:id/sessions", f.handleGetWorkerSessions)
}

// factoryEvents are the events a client may send a flow: input for every
// human action that has one, and end.
var factoryEvents = []string{"input", "end"}

// endReasons are the reasons an end takes, and only an end
// (api/conductorapi/events.go in circleci/factory).
var endReasons = []string{"completed", "canceled", "wont-do", "duplicate"}

// boolInputs and commentInputs are the inputs the fake accepts on an input
// event: a bool one takes only true, a comment one the IDs of comments
// unresolved on the flow's plan.
var (
	boolInputs    = []string{"prioritize", "approve-for-units", "approve-for-building"}
	commentInputs = []string{"address-comments", "answer-open-questions"}
)

// factoryEnds are the states a plan ends in (conductor.Ends in
// circleci/factory).
var factoryEnds = []string{"ended"}

// FactoryPlan is a plan as the fake holds it, for a test to inspect.
type FactoryPlan struct {
	ID, Title, State, Text string
	Comments               int
	// Session is the session the fake's worker's sessions list the plan
	// under, "" when none does.
	Session string
	// Worker is the factory worker claiming the plan, "" when none does.
	Worker string
	// Events are the events sent the plan's flow, in order. The fake
	// stores them without applying them: conductor applies them at the
	// plan's next poll, which a test stands in for with
	// SetFactoryPlanState.
	Events []string
	// Reasons are the reasons sent with Events, parallel to them: an
	// end's reason, "" for any other event.
	Reasons []string
	// Inputs are the value each input event set, parallel to Events: true, or
	// the comment IDs as []string; nil for end.
	Inputs []any
	// Repos are the GitHub repositories the plan was created with, as
	// owner/name; nil when none.
	Repos []string
	// Factory is the ID of the factory the plan was created in, "" when it named none.
	Factory string
}

// FactoryPlan returns plan id as the fake holds it, and false when there is
// no such plan.
func (f *FakeCircleCI) FactoryPlan(id string) (FactoryPlan, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	p := f.factoryPlans[id]
	if p == nil {
		return FactoryPlan{}, false
	}
	session := ""
	for _, s := range f.factoryWorkers[FactoryWorkerID] {
		if slices.Contains(s.FlowIDs, p.id) {
			session = s.ID
			break
		}
	}
	return FactoryPlan{
		ID: p.id, Title: p.title, State: p.state, Text: p.text, Comments: len(p.comments),
		Session: session, Worker: p.worker, Events: slices.Clone(p.events), Reasons: slices.Clone(p.reasons),
		Inputs:  slices.Clone(p.inputs),
		Repos:   slices.Clone(p.repos),
		Factory: p.factory,
	}, true
}

// SetFactoryPlanState puts plan id in state, as factory's daemon moving it
// would.
func (f *FakeCircleCI) SetFactoryPlanState(id, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.factoryPlans[id]; p != nil {
		p.state = state
		p.updatedAt = time.Now().UTC()
	}
}

// SetFactoryApplicableEvents has plan id's flow serve events as human events
// of its next that factory applies now but does not require, after any
// required ones, as conductor serves an approval it would accept early, or
// end.
func (f *FakeCircleCI) SetFactoryApplicableEvents(id string, events ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.factoryPlans[id]; p != nil {
		p.applicable = slices.Clone(events)
	}
}

// SetFactoryRequiredEvents has plan id's flow serve events as required human
// entries of its next, after its task entry and in the order given.
func (f *FakeCircleCI) SetFactoryRequiredEvents(id string, events ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.factoryPlans[id]; p != nil {
		p.required = slices.Clone(events)
	}
}

// FactoryUnit is a unit the fake serves in a plan's structured content.
type FactoryUnit struct {
	Name string
	Done bool
	Body string
}

// SetFactoryPlanUnits has plan id's structured content serve units as
// items.units in place of the units parsed from its text: [] when called
// with none. Each unit's name is its Name without " (done)" and "Unit N: ",
// its text its Body, and its blocks parsed from that. Until it is called,
// units are parsed from the text, null when it has no 5. Units.
func (f *FakeCircleCI) SetFactoryPlanUnits(id string, units ...FactoryUnit) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.factoryPlans[id]; p != nil {
		p.units = append([]FactoryUnit{}, units...)
	}
}

// SetFactoryPlanOpenQuestionObjects has plan id's structured content serve
// items.open_questions as {text: "", questions: [{text, blocks}]}, one question
// per string with the blocks goldmark parses from it, questions [] when called
// with none. It overrides the questions the handler parses from the plan's
// text.
func (f *FakeCircleCI) SetFactoryPlanOpenQuestionObjects(id string, questions ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.factoryPlans[id]; p != nil {
		p.openQuestions = append([]string{}, questions...)
	}
}

// FailFactoryStructuredContent has plan id's structured content answer 404.
func (f *FakeCircleCI) FailFactoryStructuredContent(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.factoryPlans[id]; p != nil {
		p.noStructured = true
	}
}

// SetFactoryTask has plan id's flow have a task of category out, as factory
// handing one out would, or none when category is "".
func (f *FakeCircleCI) SetFactoryTask(id, category string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.factoryPlans[id]
	if p == nil {
		return
	}
	p.taskID, p.taskCategory, p.taskIDOnly = "", "", false
	if category != "" {
		p.taskID, p.taskCategory = uuid.NewString(), category
	}
}

// SetFactoryTaskIDOnly has plan id's flow have a task out that it references
// by ID alone, as factory did before its flows carried the task's attributes.
func (f *FakeCircleCI) SetFactoryTaskIDOnly(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.factoryPlans[id]; p != nil {
		p.taskID, p.taskCategory, p.taskIDOnly = uuid.NewString(), "", true
	}
}

// FactoryTransition is a transition as conductor serves it in a flow's next.
type FactoryTransition struct {
	Actor, Event, TaskCategory, Action string
	// Input is served as the entry's input when set, beside any Event.
	Input        string
	IsDispatched bool

	// IsRequired is whether the entry is one of those one of which must
	// happen for the flow to move on.
	IsRequired bool
}

// FactoryFlowStatus is the part of a flow a test sets beyond its state.
type FactoryFlowStatus struct {
	Outcome, PR string
	Deviations  []string
	// Next, when not nil, is served as the flow's next in place of the one
	// the fake makes from its task, state and applicable events.
	Next []FactoryTransition
	// WaitingOn, when not "", is served as the flow's waiting_on; "" serves
	// none, as an older conductor.
	WaitingOn string
	// WaitingOnWhy, when not "", is served as the flow's waiting_on_why.
	WaitingOnWhy string
	// Progress, when not nil, is served as the flow's progress as it is, so
	// a test can leave any count out; nil serves none, as an older conductor
	// or an ended flow.
	Progress map[string]any
	// TaskUnit is served on the flow's task reference, when it has one.
	TaskUnit string
}

// SetFactoryParent makes plan id a sub-plan of plan parent, or of none when
// parent is "", as factory's plan init --parent would.
func (f *FakeCircleCI) SetFactoryParent(id, parent string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.factoryPlans[id]; p != nil {
		p.parent = parent
	}
}

// SetFactoryFlowStatus has plan id's flow serve s, as conductor would for
// where its flow is.
func (f *FakeCircleCI) SetFactoryFlowStatus(id string, s FactoryFlowStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.factoryPlans[id]; p != nil {
		s.Deviations = slices.Clone(s.Deviations)
		s.Next = slices.Clone(s.Next)
		p.status = s
	}
}

// BlockFactoryPlan has the plans by block plan id, after any already
// blocking it, until each has ended, as factory's plan block would.
func (f *FakeCircleCI) BlockFactoryPlan(id string, by ...string) {
	f.BlockFactoryPlanUntil(id, "ended", by...)
}

// BlockFactoryPlanUntil has each of by block plan id until it reaches
// until (build, integrate or ended), as factory plan block --until does.
func (f *FakeCircleCI) BlockFactoryPlanUntil(id, until string, by ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.factoryPlans[id]
	if p == nil {
		return
	}
	for _, b := range by {
		p.blockedBy = append(p.blockedBy, factoryBlock{id: b, until: until})
	}
}

// ClaimFactoryPlan has the fake's worker claim plan id and list it under
// session sessionID in the worker's sessions; "" lists it under none.
func (f *FakeCircleCI) ClaimFactoryPlan(id, sessionID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.factoryPlans[id]
	if p == nil {
		return
	}
	f.unlistFactoryPlan(p)
	p.worker = FactoryWorkerID
	if f.factoryWorkers == nil {
		f.factoryWorkers = map[string][]FactoryWorkerSession{}
	}
	sessions := f.factoryWorkers[FactoryWorkerID]
	if sessionID != "" {
		n := slices.IndexFunc(sessions, func(s FactoryWorkerSession) bool { return s.ID == sessionID })
		if n < 0 {
			sessions = append(sessions, FactoryWorkerSession{ID: sessionID})
			n = len(sessions) - 1
		}
		sessions[n].FlowIDs = append(slices.Clone(sessions[n].FlowIDs), id)
	}
	f.factoryWorkers[FactoryWorkerID] = sessions
}

// ReleaseFactoryPlan frees plan id's claim, dropping it from its worker's
// sessions; the plan keeps its flow.
func (f *FakeCircleCI) ReleaseFactoryPlan(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.factoryPlans[id]; p != nil {
		f.unlistFactoryPlan(p)
		p.worker = ""
	}
}

// FactoryWorkerSession is a session a worker lists, as GET
// /api/v3/factory/workers/:id/sessions serves it.
type FactoryWorkerSession struct {
	ID, Dir, Kind string
	FlowIDs       []string
}

// ClaimFactoryPlanForWorker has worker workerID claim plan id, as a claim
// through POST /flows/:id/claim would, registering the worker with no
// sessions when the fake has none for it.
func (f *FakeCircleCI) ClaimFactoryPlanForWorker(id, workerID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.factoryPlans[id]
	if p == nil {
		return
	}
	p.worker = workerID
	if f.factoryWorkers == nil {
		f.factoryWorkers = map[string][]FactoryWorkerSession{}
	}
	if _, ok := f.factoryWorkers[workerID]; !ok {
		f.factoryWorkers[workerID] = nil
	}
	if _, ok := f.factoryWorkerEntities[workerID]; !ok {
		if f.factoryWorkerEntities == nil {
			f.factoryWorkerEntities = map[string]FactoryWorker{}
		}
		f.factoryWorkerEntities[workerID] = FactoryWorker{
			ID: workerID, Hostname: "fake-host", Phase: "started", Health: "ok",
		}
	}
}

// FactoryWorker is a worker the fake serves from GET /api/v3/factory/workers.
type FactoryWorker struct {
	ID, Hostname, Phase, Health string
	// Bound is a sidecar's worker, which filter[can_claim] leaves out.
	Bound      bool
	Headless   []FactoryHeadless
	FlowErrors []FactoryFlowError
}

// FactoryHeadless is a headless report the fake serves for flow FlowID.
type FactoryHeadless struct{ FlowID, Role, State, Health, HealthReason string }

// FactoryFlowError is a flow error the fake serves for flow FlowID.
type FactoryFlowError struct{ FlowID, Problem, Fix string }

// PutFactoryWorker registers worker w, replacing one with its ID. The worker
// lists no sessions unless SetFactoryWorkerSessions gave it some.
func (f *FakeCircleCI) PutFactoryWorker(w FactoryWorker) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.factoryWorkerEntities == nil {
		f.factoryWorkerEntities = map[string]FactoryWorker{}
	}
	f.factoryWorkerEntities[w.ID] = w
	if f.factoryWorkers == nil {
		f.factoryWorkers = map[string][]FactoryWorkerSession{}
	}
	if _, ok := f.factoryWorkers[w.ID]; !ok {
		f.factoryWorkers[w.ID] = nil
	}
}

// SetFactoryWorkerSessions sets the sessions worker workerID lists, and
// registers the worker.
func (f *FakeCircleCI) SetFactoryWorkerSessions(workerID string, sessions ...FactoryWorkerSession) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.factoryWorkers == nil {
		f.factoryWorkers = map[string][]FactoryWorkerSession{}
	}
	f.factoryWorkers[workerID] = slices.Clone(sessions)
}

// FactoryWorkerSessions is a copy of the sessions worker workerID lists.
func (f *FakeCircleCI) FactoryWorkerSessions(workerID string) []FactoryWorkerSession {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := slices.Clone(f.factoryWorkers[workerID])
	for i := range out {
		out[i].FlowIDs = slices.Clone(out[i].FlowIDs)
	}
	return out
}

// DropFactoryWorker forgets worker workerID, so its sessions read 404, as
// for a worker deleted between two reads.
func (f *FakeCircleCI) DropFactoryWorker(workerID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.factoryWorkers, workerID)
	delete(f.factoryWorkerEntities, workerID)
}

// FailFactoryRelease has the next releases of plan id's flow answer status.
func (f *FakeCircleCI) FailFactoryRelease(id string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.factoryReleaseFail == nil {
		f.factoryReleaseFail = map[string]int{}
	}
	f.factoryReleaseFail[id] = status
}

// FailFactoryClaim makes the next claim of plan id answer status.
func (f *FakeCircleCI) FailFactoryClaim(id string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.factoryClaimFail == nil {
		f.factoryClaimFail = map[string]int{}
	}
	f.factoryClaimFail[id] = status
}

// DropFactoryFlow takes plan id's flow away, as a plan made before conductor
// gave every plan a flow has none: GET /flows/:id answers 404 and GET /flows
// leaves it out.
func (f *FakeCircleCI) DropFactoryFlow(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.factoryPlans[id]; p != nil {
		p.noFlow = true
	}
}

// DeleteFactoryPlan removes plan id, as conductor's plan delete would: GET
// /plans/:id and GET /flows/:id answer 404 for it afterwards.
func (f *FakeCircleCI) DeleteFactoryPlan(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.factoryPlans, id)
}

// factoryError writes a V3 error, as conductor does.
func factoryError(c *gin.Context, status int, msg string) {
	factoryErrorType(c, status, "", msg)
}

// factoryErrorType writes a V3 error with conductor's type, as the 409s of
// the claim route carry; typ "" leaves the type out.
func factoryErrorType(c *gin.Context, status int, typ, msg string) {
	e := gin.H{"id": "trace-1", "title": msg}
	if typ != "" {
		e["type"] = typ
	}
	c.JSON(status, gin.H{"error": e})
}

// factoryStart checks the token and FactoryStatusCode, answering for the
// handler when either rejects the request.
func (f *FakeCircleCI) factoryStart(c *gin.Context) bool {
	if !f.requireToken(c) {
		return false
	}
	f.mu.RLock()
	status := f.FactoryStatusCode
	f.mu.RUnlock()
	if status != 0 {
		factoryError(c, status, "API error")
		return false
	}
	return true
}

func planEntity(p *factoryPlan) gin.H {
	attrs := planListAttrs(p)
	attrs["branch"] = p.branch
	ent := gin.H{"id": p.id, "attributes": attrs}
	addPlanRefs(ent, p)
	return ent
}

// addPlanRefs adds plan p's parent to ent's references, as conductor serves
// it, when p has one.
func addPlanRefs(ent gin.H, p *factoryPlan) {
	if p.parent != "" {
		ent["references"] = gin.H{"factory_plans": []gin.H{{"id": p.parent, "rel": "parent"}}}
	}
}

// factoryPhase is the phase factory serves for a plan or flow in state.
func factoryPhase(state string) string {
	switch state {
	case "init":
		return "received"
	case "ended":
		return "ended"
	}
	return "started"
}

// endOutcome is how p ended: the outcome a test set with
// SetFactoryFlowStatus, else "merged" once p is ended; "" before it ends.
func endOutcome(p *factoryPlan) string {
	if p.status.Outcome != "" {
		return p.status.Outcome
	}
	if p.state == "ended" {
		return "merged"
	}
	return ""
}

// planListAttrs are a plan's attributes as the plan list serves them, which
// leaves out its branch.
func planListAttrs(p *factoryPlan) gin.H {
	open := 0
	for _, cm := range p.comments {
		if cm.resolvedAt == nil {
			open++
		}
	}
	vcs := make([]gin.H, len(p.repos))
	for i, r := range p.repos {
		vcs[i] = gin.H{"provider": "github", "repo_full_name": r}
	}
	return gin.H{
		"title":      p.title,
		"vcs":        vcs,
		"created_at": p.createdAt.Format(time.RFC3339Nano), "updated_at": p.updatedAt.Format(time.RFC3339Nano),
		"open_comment_count": open,
	}
}

func commentEntity(planID string, cm factoryComment) gin.H {
	return gin.H{
		"id": cm.id,
		"attributes": gin.H{
			"quoted_text": cm.quotedText, "body": cm.body,
			"created_at": cm.createdAt, "resolved_at": cm.resolvedAt,
		},
		"references": gin.H{"user": gin.H{"id": "user-1"}, "factory_plan": gin.H{"id": planID}},
	}
}

func (f *FakeCircleCI) handleCreatePlan(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	var body struct {
		Data struct {
			Attributes struct {
				Title string `json:"title"`
				Text  string `json:"text"`
				VCS   []struct {
					Provider     string `json:"provider"`
					RepoFullName string `json:"repo_full_name"`
				} `json:"vcs"`
			} `json:"attributes"`
			References struct {
				FactoryFactory *struct {
					ID string `json:"id"`
				} `json:"factory_factory"`
			} `json:"references"`
		} `json:"data"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Data.Attributes.Title == "" {
		factoryError(c, http.StatusBadRequest, "a plan needs a title")
		return
	}
	attrs := body.Data.Attributes
	var repos []string
	for i, v := range attrs.VCS {
		if v.Provider != "github" {
			factoryError(c, http.StatusBadRequest, fmt.Sprintf("vcs[%d]: provider is not github", i))
			return
		}
		if v.RepoFullName == "" {
			factoryError(c, http.StatusBadRequest, fmt.Sprintf("vcs[%d]: repo_full_name is required", i))
			return
		}
		repos = append(repos, v.RepoFullName)
	}
	factory := ""
	if r := body.Data.References.FactoryFactory; r != nil {
		factory = r.ID
	}
	text := attrs.Text
	if strings.TrimSpace(text) == "" {
		text = fakeSkeleton(attrs.Title)
	}
	id := uuid.NewString()
	now := time.Now().UTC()
	f.mu.Lock()
	p := &factoryPlan{
		id: id, title: attrs.Title, state: "init",
		branch: "factory/" + id, text: text, repos: repos,
		factory:   factory,
		createdAt: now, updatedAt: now, seq: len(f.factoryPlans),
	}
	if f.factoryPlans == nil {
		f.factoryPlans = map[string]*factoryPlan{}
	}
	f.factoryPlans[id] = p
	ent := planEntity(p)
	f.mu.Unlock()
	c.JSON(http.StatusCreated, gin.H{"data": ent})
}

// fakeSkeleton is the empty plan conductor writes for a plan created with no
// text.
func fakeSkeleton(title string) string {
	var b strings.Builder
	b.WriteString("# " + title + "\n")
	for _, h := range []string{"1. Outcome", "2. Design", "3. Open Questions", "4. Worked example", "5. Units"} {
		b.WriteString("\n## " + h + "\n")
	}
	return b.String()
}

// handleListPlans implements GET /api/v3/factory/plans.
func (f *FakeCircleCI) handleListPlans(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	user := c.Query("filter[user_id]")
	if user == "" {
		factoryError(c, http.StatusBadRequest, "filter[user_id] is required")
		return
	}
	if user != "me" && uuid.Validate(user) != nil {
		factoryError(c, http.StatusBadRequest, "filter[user_id] is not a uuid or me")
		return
	}
	var isEnded *bool
	if v := c.Query("filter[is_ended]"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			factoryError(c, http.StatusBadRequest, "filter[is_ended] is not a boolean")
			return
		}
		isEnded = &b
	}
	after, ok := pageCursor(c)
	if !ok {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	var listed []*factoryPlan
	if user == "me" {
		for _, p := range f.factoryPlans {
			if isEnded == nil || slices.Contains(factoryEnds, p.state) == *isEnded {
				listed = append(listed, p)
			}
		}
	}
	slices.SortFunc(listed, func(a, b *factoryPlan) int { return a.seq - b.seq })
	end := min(after+f.pageSize(), len(listed))
	items := []gin.H{}
	for _, p := range listed[min(after, len(listed)):end] {
		item := gin.H{"id": p.id, "attributes": planListAttrs(p)}
		addPlanRefs(item, p)
		items = append(items, item)
	}
	resp := gin.H{"data": items}
	if end < len(listed) {
		resp["page"] = gin.H{"next": strconv.Itoa(end)}
	}
	c.JSON(http.StatusOK, resp)
}

// pageCursor returns how many items c's page[cursor] says were already
// listed, answering 400 for the handler when it is not one of the fake's.
func pageCursor(c *gin.Context) (int, bool) {
	v := c.Query("page[cursor]")
	if v == "" {
		return 0, true
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		factoryError(c, http.StatusBadRequest, "bad cursor")
		return 0, false
	}
	return n, true
}

// pageSize is FactoryPageSize, or conductor's 20 when it is 0. f.mu must be
// held.
func (f *FakeCircleCI) pageSize() int {
	if f.FactoryPageSize == 0 {
		return 20
	}
	return f.FactoryPageSize
}

// pathID returns c's :id, answering 400 for the handler when it is not a
// UUID, as conductor does.
func pathID(c *gin.Context) (string, bool) {
	id := c.Param("id")
	if uuid.Validate(id) != nil {
		factoryError(c, http.StatusBadRequest, "id is not a uuid")
		return "", false
	}
	return id, true
}

// plan returns the plan c's :id names, answering 400 for the handler when
// :id is not a UUID and 404 when there is no such plan. f.mu must be held.
func (f *FakeCircleCI) plan(c *gin.Context) *factoryPlan {
	id, ok := pathID(c)
	if !ok {
		return nil
	}
	p := f.factoryPlans[id]
	if p == nil {
		factoryError(c, http.StatusNotFound, "plan not found")
	}
	return p
}

func (f *FakeCircleCI) handleGetPlan(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.FactoryPlanStatusCode != 0 {
		factoryError(c, f.FactoryPlanStatusCode, "API error")
		return
	}
	if p := f.plan(c); p != nil {
		c.JSON(http.StatusOK, gin.H{"data": planEntity(p)})
	}
}

// handleDeletePlan deletes plan :id, with its comments and its flow, as
// conductor does. A plan a session claims, or one with sub-plans, is a 409.
func (f *FakeCircleCI) handleDeletePlan(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.plan(c)
	if p == nil {
		return
	}
	if p.worker != "" {
		factoryError(c, http.StatusConflict, "plan is claimed")
		return
	}
	for _, o := range f.factoryPlans {
		if o.parent == p.id {
			factoryError(c, http.StatusConflict, "plan has sub-plans")
			return
		}
	}
	delete(f.factoryPlans, p.id)
	c.Status(http.StatusNoContent)
}

func (f *FakeCircleCI) handleGetPlanText(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	if p := f.plan(c); p != nil {
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"id": p.id, "attributes": gin.H{"text": p.text}}})
	}
}

func (f *FakeCircleCI) handleGetPlanStructuredContent(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	p := f.plan(c)
	if p == nil {
		return
	}
	if p.noStructured {
		factoryError(c, http.StatusNotFound, "not found")
		return
	}
	items := PlanItems(p.text)
	if p.units != nil {
		units := make([]FactoryUnitItem, len(p.units))
		for i, u := range p.units {
			units[i] = unitItem(u.Name, u.Body)
			units[i].Number = i + 1
			units[i].IsDone = units[i].IsDone || u.Done
		}
		items.Units = &units
	}
	if p.openQuestions != nil {
		questions := make([]FactoryQuestion, len(p.openQuestions))
		for i, q := range p.openQuestions {
			questions[i] = FactoryQuestion{Text: q, Blocks: blocksOf(q)}
		}
		items.OpenQuestions = &FactoryOpenQuestions{Questions: questions}
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"id": p.id, "attributes": gin.H{"items": items}}})
}

func (f *FakeCircleCI) handlePutPlanText(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		factoryError(c, http.StatusBadRequest, "bad request")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.plan(c); p != nil {
		p.text = body.Text
		p.updatedAt = time.Now().UTC()
		c.JSON(http.StatusOK, gin.H{"data": gin.H{"id": p.id, "attributes": gin.H{"text": p.text}}})
	}
}

// handleGetFlow serves a plan's flow, which conductor makes with the plan; the
// flow's ID is the plan's.
func (f *FakeCircleCI) handleGetFlow(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	p := f.factoryPlans[id]
	if p == nil || p.noFlow {
		factoryError(c, http.StatusNotFound, "flow not found")
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": flowEntity(p)})
}

// handleListFlows serves every plan's flow, ended ones included, oldest plan
// first and unpaged, as conductor does. The fake has one user, so
// filter[user_id]=me or none lists every flow and any other user's UUID none.
func (f *FakeCircleCI) handleListFlows(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	user := c.Query("filter[user_id]")
	if user != "" && user != "me" && uuid.Validate(user) != nil {
		factoryError(c, http.StatusBadRequest, "filter[user_id] is not a uuid or me")
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	var plans []*factoryPlan
	if user == "" || user == "me" {
		for _, p := range f.factoryPlans {
			if !p.noFlow {
				plans = append(plans, p)
			}
		}
	}
	slices.SortFunc(plans, func(a, b *factoryPlan) int { return a.seq - b.seq })
	items := []gin.H{}
	for _, p := range plans {
		items = append(items, flowEntity(p))
	}
	c.JSON(http.StatusOK, gin.H{"data": items})
}

// flowEntity is plan p's flow as both flow routes serve it.
func flowEntity(p *factoryPlan) gin.H {
	refs := gin.H{"factory_plan": gin.H{"id": p.id}}
	if p.worker != "" {
		refs["factory_worker"] = gin.H{"id": p.worker, "attributes": gin.H{
			"hostname": "fake-host", "phase": "started", "health": "ok",
		}}
	}
	if p.parent != "" {
		refs["factory_plans"] = []gin.H{{"id": p.parent, "rel": "parent"}}
	}
	switch {
	case p.taskIDOnly:
		refs["factory_task"] = gin.H{"id": p.taskID}
	case p.taskCategory != "":
		// The reference carries the task's attributes; the fake serves only
		// its category.
		refs["factory_task"] = gin.H{"id": p.taskID, "attributes": gin.H{
			"category": p.taskCategory, "unit": p.status.TaskUnit,
		}}
	}
	attrs := gin.H{
		"title": p.title, "updated_at": p.updatedAt.Format(time.RFC3339Nano),
		"state": p.state, "phase": factoryPhase(p.state), "next": flowNext(p),
		"pr": p.status.PR, "deviations": p.status.Deviations,
	}
	if p.status.Deviations == nil {
		attrs["deviations"] = []string{}
	}
	if p.status.WaitingOn != "" {
		attrs["waiting_on"] = p.status.WaitingOn
	}
	if p.status.WaitingOnWhy != "" {
		attrs["waiting_on_why"] = p.status.WaitingOnWhy
	}
	if p.status.Progress != nil {
		attrs["progress"] = p.status.Progress
	}
	if o := endOutcome(p); o != "" {
		attrs["outcome"] = o
	}
	return gin.H{"id": p.id, "attributes": attrs, "references": refs}
}

// flowNext is p's flow's next: the one a test set with SetFactoryFlowStatus,
// else one made from its task, state and applicable events.
func flowNext(p *factoryPlan) []gin.H {
	next := []gin.H{}
	if p.status.Next != nil {
		for _, t := range p.status.Next {
			next = append(next, transitionEntity(t))
		}
		return next
	}
	if p.taskCategory != "" {
		next = append(next, gin.H{"actor": "session", "task_category": p.taskCategory, "is_dispatched": true})
	}
	for _, e := range p.required {
		next = append(next, humanEntry(e, true))
	}
	if p.state == "integrate" && p.status.WaitingOn == "human" {
		next = append(next, gin.H{"actor": "human", "action": "merge-pr"})
	}
	for _, e := range p.applicable {
		next = append(next, humanEntry(e, false))
	}
	return next
}

// humanEntry is a human entry of next for event e, which also serves e as its
// input unless it is end.
func humanEntry(e string, required bool) gin.H {
	ent := gin.H{"actor": "human", "event": e}
	if e != "end" {
		ent["input"] = e
	}
	if required {
		ent["is_required"] = true
	}
	return ent
}

// transitionEntity is t as conductor serves it in a flow's next.
func transitionEntity(t FactoryTransition) gin.H {
	ent := gin.H{"actor": t.Actor}
	switch {
	case t.Event != "":
		ent["event"] = t.Event
	case t.TaskCategory != "":
		ent["task_category"] = t.TaskCategory
	case t.Action != "":
		ent["action"] = t.Action
	}
	if t.Input != "" {
		ent["input"] = t.Input
	}
	if t.IsDispatched {
		ent["is_dispatched"] = true
	}
	if t.IsRequired {
		ent["is_required"] = true
	}
	return ent
}

// handleListFlowBlockers serves the plans blocking plan :id, one entry per
// blocker, in the order first blocked. Each hold is in blocks, in the order
// added, and the top-level at, until and is_active are the first hold's. A
// hold is active until its blocker's flow reaches the hold's until in
// fakeStateOrder (a state or until not in it never does), and an ended
// blocker is active unless it merged; a blocker with no flow is active.
func (f *FakeCircleCI) handleListFlowBlockers(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	p := f.factoryPlans[id]
	if p == nil {
		factoryError(c, http.StatusNotFound, "plan not found")
		return
	}
	var order []string
	holds := map[string][]gin.H{}
	for _, blk := range p.blockedBy {
		b := f.factoryPlans[blk.id]
		if b == nil {
			continue
		}
		if _, seen := holds[blk.id]; !seen {
			order = append(order, blk.id)
		}
		holds[blk.id] = append(holds[blk.id], gin.H{
			"at": "build", "until": blk.until, "is_active": blockerActive(b, blk.until),
		})
	}
	items := []gin.H{}
	for _, id := range order {
		b, hs := f.factoryPlans[id], holds[id]
		attrs := gin.H{
			"title": b.title, "state": "", "at": hs[0]["at"], "until": hs[0]["until"],
			"is_active": hs[0]["is_active"], "blocks": hs,
		}
		if !b.noFlow {
			attrs["state"] = b.state
			attrs["phase"] = factoryPhase(b.state)
			if o := endOutcome(b); o != "" {
				attrs["outcome"] = o
			}
		}
		items = append(items, gin.H{"id": b.id, "attributes": attrs})
	}
	c.JSON(http.StatusOK, gin.H{"data": items})
}

// fakeStateOrder is the order a flow passes through its states.
var fakeStateOrder = []string{"init", "ready", "refine-proposal", "refine-units", "record-sub-plans", "stand-by", "build", "integrate", "ended"}

// blockerActive is whether blocker b still holds a plan blocked until
// until, as the blockers route serves is_active.
func blockerActive(b *factoryPlan, until string) bool {
	if b.noFlow {
		return true
	}
	if b.state == "ended" {
		o := endOutcome(b)
		return o != "merged" && o != "completed"
	}
	at, want := slices.Index(fakeStateOrder, b.state), slices.Index(fakeStateOrder, until)
	return at < 0 || want < 0 || at < want
}

// handleReleaseFlow frees whatever claim flow :id has, ignoring the request
// body; the plan keeps its flow. It answers 200 with the flow, 204 when
// nothing claims it, and 404 when the flow is unknown.
func (f *FakeCircleCI) handleReleaseFlow(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.factoryPlans[c.Param("id")]
	if p == nil || p.noFlow {
		factoryError(c, http.StatusNotFound, "flow not found")
		return
	}
	if status := f.factoryReleaseFail[p.id]; status != 0 {
		factoryError(c, status, "API error")
		return
	}
	if p.worker == "" {
		c.Status(http.StatusNoContent)
		return
	}
	f.unlistFactoryPlan(p)
	p.worker = ""
	c.JSON(http.StatusOK, gin.H{"data": flowEntity(p)})
}

// handleClaimFlow implements POST /api/v3/factory/flows/:id/claim: it claims
// a plan's flow for a registered worker.
func (f *FakeCircleCI) handleClaimFlow(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	var body struct {
		WorkerID string `json:"worker_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.WorkerID == "" {
		factoryError(c, http.StatusBadRequest, "worker_id is required")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.factoryPlans[c.Param("id")]
	if p == nil || p.noFlow {
		factoryError(c, http.StatusNotFound, "flow not found")
		return
	}
	if status := f.factoryClaimFail[p.id]; status != 0 {
		delete(f.factoryClaimFail, p.id)
		factoryError(c, status, "API error")
		return
	}
	if _, ok := f.factoryWorkerEntities[body.WorkerID]; !ok {
		factoryError(c, http.StatusNotFound, "worker not found")
		return
	}
	if slices.Contains(factoryEnds, p.state) {
		factoryErrorType(c, http.StatusConflict, "flow_ended", p.id+" has ended")
		return
	}
	if p.worker == body.WorkerID {
		c.Status(http.StatusNoContent)
		return
	}
	if p.worker != "" {
		factoryErrorType(c, http.StatusConflict, "flow_claimed", p.id+" is claimed by another worker")
		return
	}
	p.worker = body.WorkerID
	c.JSON(http.StatusOK, gin.H{"data": flowEntity(p)})
}

// unlistFactoryPlan drops p from every session of the worker claiming it.
// The caller holds f.mu.
func (f *FakeCircleCI) unlistFactoryPlan(p *factoryPlan) {
	for i, s := range f.factoryWorkers[p.worker] {
		ids := slices.Clone(s.FlowIDs)
		f.factoryWorkers[p.worker][i].FlowIDs = slices.DeleteFunc(ids,
			func(id string) bool { return id == p.id })
	}
}

// handleListWorkers implements GET /api/v3/factory/workers.
func (f *FakeCircleCI) handleListWorkers(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	canClaim, flowID := c.Query("filter[can_claim]"), c.Query("filter[flow_id]")
	if canClaim != "" && flowID != "" {
		factoryError(c, http.StatusBadRequest, "filter[can_claim] and filter[flow_id] cannot be used together")
		return
	}
	after, ok := pageCursor(c)
	if !ok {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	var listed []FactoryWorker
	switch {
	case canClaim != "":
		if f.factoryPlans[canClaim] == nil {
			break
		}
		for _, w := range f.factoryWorkerEntities {
			if !w.Bound {
				listed = append(listed, w)
			}
		}
	case flowID != "":
		p := f.factoryPlans[flowID]
		if p == nil || p.worker == "" {
			break
		}
		if w, ok := f.factoryWorkerEntities[p.worker]; ok {
			listed = append(listed, w)
		}
	default:
		for _, w := range f.factoryWorkerEntities {
			listed = append(listed, w)
		}
	}
	slices.SortFunc(listed, func(a, b FactoryWorker) int { return strings.Compare(a.ID, b.ID) })
	end := min(after+f.pageSize(), len(listed))
	items := []gin.H{}
	for _, w := range listed[min(after, len(listed)):end] {
		items = append(items, gin.H{"id": w.ID, "attributes": workerAttrs(w)})
	}
	resp := gin.H{"data": items}
	if end < len(listed) {
		resp["page"] = gin.H{"next": strconv.Itoa(end)}
	}
	c.JSON(http.StatusOK, resp)
}

// workerAttrs is worker w's attributes as conductor serves them: health null
// when empty, last_seen_at null once ended, and headless and flow_errors
// never null.
func workerAttrs(w FactoryWorker) gin.H {
	var health, lastSeen any
	if w.Health != "" {
		health = w.Health
	}
	if w.Phase != "ended" {
		lastSeen = time.Now().UTC().Format(time.RFC3339)
	}
	headless := make([]gin.H, 0, len(w.Headless))
	for _, h := range w.Headless {
		headless = append(headless, gin.H{
			"attributes": gin.H{
				"state": h.State, "health": h.Health, "health_reason": h.HealthReason,
				"reported_at": time.Now().UTC().Format(time.RFC3339), "role": h.Role,
			},
			"references": gin.H{"factory_flow": gin.H{"id": h.FlowID}},
		})
	}
	flowErrors := make([]gin.H, 0, len(w.FlowErrors))
	for _, e := range w.FlowErrors {
		flowErrors = append(flowErrors, gin.H{
			"attributes": gin.H{"problem": e.Problem, "fix": e.Fix},
			"references": gin.H{"factory_flow": gin.H{"id": e.FlowID}},
		})
	}
	return gin.H{
		"hostname": w.Hostname, "version": "1.4.0", "phase": w.Phase, "health": health,
		"last_seen_at": lastSeen, "sessions": []gin.H{},
		"headless": headless, "flow_errors": flowErrors,
	}
}

// handleGetWorkerSessions serves worker :id's sessions, each a minimal entity
// referencing the flows it works, as conductor does; 404 for a worker the
// fake does not know.
func (f *FakeCircleCI) handleGetWorkerSessions(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	id := c.Param("id")
	sessions, ok := f.factoryWorkers[id]
	if !ok {
		factoryError(c, http.StatusNotFound, "worker not found")
		return
	}
	items := make([]gin.H, 0, len(sessions))
	for _, s := range sessions {
		flows := make([]gin.H, 0, len(s.FlowIDs))
		for _, fid := range s.FlowIDs {
			flows = append(flows, gin.H{"id": fid})
		}
		items = append(items, gin.H{
			"id":         s.ID,
			"attributes": gin.H{"dir": s.Dir, "kind": s.Kind},
			"references": gin.H{"factory_flows": flows},
		})
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"id": id, "attributes": gin.H{"sessions": items},
	}})
}

// handleCreateEvent stores an event for a flow, as conductor does, answering
// 400 for an event not in factoryEvents or one with no factory_flow
// reference, and 404 for a plan with no flow. As conductor does, it answers
// 400 for an end whose reason is not one of endReasons, and for a reason on
// any other event.
func (f *FakeCircleCI) handleCreateEvent(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	var body struct {
		Data struct {
			Attributes struct {
				Event  string                     `json:"event"`
				Reason string                     `json:"reason"`
				Inputs map[string]json.RawMessage `json:"inputs"`
			} `json:"attributes"`
			References struct {
				FactoryFlow *struct {
					ID string `json:"id"`
				} `json:"factory_flow"`
			} `json:"references"`
		} `json:"data"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || !slices.Contains(factoryEvents, body.Data.Attributes.Event) {
		factoryError(c, http.StatusBadRequest, "event is not one of "+strings.Join(factoryEvents, ", "))
		return
	}
	event, reason := body.Data.Attributes.Event, body.Data.Attributes.Reason
	if event == "end" && !slices.Contains(endReasons, reason) {
		factoryError(c, http.StatusBadRequest, "an end needs a reason: completed, canceled, wont-do or duplicate")
		return
	}
	if event != "end" && reason != "" {
		factoryError(c, http.StatusBadRequest, "only end takes a reason")
		return
	}
	if event != "input" && body.Data.Attributes.Inputs != nil {
		factoryError(c, http.StatusBadRequest, "only input takes inputs")
		return
	}
	var inputName string
	var inputRaw json.RawMessage
	if event == "input" {
		if len(body.Data.Attributes.Inputs) != 1 {
			factoryError(c, http.StatusBadRequest, "an input event sets one input")
			return
		}
		for k, v := range body.Data.Attributes.Inputs {
			inputName, inputRaw = k, v
		}
	}
	if body.Data.References.FactoryFlow == nil {
		factoryError(c, http.StatusBadRequest, "an event needs a factory_flow reference")
		return
	}
	flowID := body.Data.References.FactoryFlow.ID
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.factoryPlans[flowID]
	if p == nil || p.noFlow {
		factoryError(c, http.StatusNotFound, "flow not found")
		return
	}
	var value any
	if event == "input" {
		v, msg := inputValue(p, inputName, inputRaw)
		if msg != "" {
			factoryError(c, http.StatusBadRequest, msg)
			return
		}
		value = v
		p.events = append(p.events, inputName)
	} else {
		p.events = append(p.events, event)
	}
	p.inputs = append(p.inputs, value)
	p.reasons = append(p.reasons, reason)
	attrs := gin.H{"event": event, "created_at": time.Now().UTC()}
	if reason != "" {
		attrs["reason"] = reason
	}
	c.JSON(http.StatusCreated, gin.H{"data": gin.H{
		"id":         uuid.NewString(),
		"attributes": attrs,
		"references": gin.H{"factory_flow": gin.H{"id": p.id}, "user": gin.H{"id": "user-1"}},
	}})
}

// inputValue is the value raw sets input name to on plan p, or the 400's
// message when the factory events API would refuse it. p's lock must be held.
func inputValue(p *factoryPlan, name string, raw json.RawMessage) (any, string) {
	switch {
	case slices.Contains(boolInputs, name):
		var b bool
		if json.Unmarshal(raw, &b) != nil || !b {
			return nil, name + " takes only true"
		}
		return true, ""
	case slices.Contains(commentInputs, name):
		var ids []string
		if json.Unmarshal(raw, &ids) != nil || ids == nil {
			return nil, name + " takes a list of comment IDs"
		}
		for _, id := range ids {
			if !slices.ContainsFunc(p.comments, func(c factoryComment) bool { return c.id == id && c.resolvedAt == nil }) {
				return nil, "comment " + id + " is not an unresolved comment on the plan"
			}
		}
		return ids, ""
	}
	return nil, "input " + name + " is not one of " + strings.Join(slices.Concat(boolInputs, commentInputs), ", ")
}

func (f *FakeCircleCI) handleCreateComment(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	var body struct {
		Data struct {
			Attributes struct {
				QuotedText string `json:"quoted_text"`
				Body       string `json:"body"`
			} `json:"attributes"`
			References struct {
				FactoryPlan *struct {
					ID string `json:"id"`
				} `json:"factory_plan"`
			} `json:"references"`
		} `json:"data"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Data.Attributes.Body == "" {
		factoryError(c, http.StatusBadRequest, "a comment needs a body")
		return
	}
	if body.Data.References.FactoryPlan == nil {
		factoryError(c, http.StatusBadRequest, "a comment needs a factory_plan reference")
		return
	}
	planID := body.Data.References.FactoryPlan.ID
	if uuid.Validate(planID) != nil {
		factoryError(c, http.StatusBadRequest, "factory_plan id is not a uuid")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.factoryPlans[planID]
	if p == nil {
		factoryError(c, http.StatusNotFound, "plan not found")
		return
	}
	cm := factoryComment{
		id:         uuid.NewString(),
		quotedText: body.Data.Attributes.QuotedText, body: body.Data.Attributes.Body,
		createdAt: time.Now().UTC(),
	}
	p.comments = append(p.comments, cm)
	c.JSON(http.StatusCreated, gin.H{"data": commentEntity(planID, cm)})
}

// handleListComments pages through a plan's comments FactoryPageSize at a
// time (default 20, as conductor's). Its cursor is the count of comments
// already listed; conductor's is opaque too, so clients cannot tell. Like
// conductor, it leaves out the page block on the last page.
func (f *FakeCircleCI) handleListComments(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	planID := c.Query("filter[factory_plan_id]")
	if planID == "" {
		factoryError(c, http.StatusBadRequest, "filter[factory_plan_id] is required")
		return
	}
	if uuid.Validate(planID) != nil {
		factoryError(c, http.StatusBadRequest, "filter[factory_plan_id] is not a uuid")
		return
	}
	var resolved *bool
	if v := c.Query("filter[resolved]"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			factoryError(c, http.StatusBadRequest, "filter[resolved] is not a bool")
			return
		}
		resolved = &b
	}
	after, ok := pageCursor(c)
	if !ok {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	p := f.factoryPlans[planID]
	if p == nil {
		factoryError(c, http.StatusNotFound, "plan not found")
		return
	}
	size := f.pageSize()
	var matching []factoryComment
	for _, cm := range p.comments {
		if resolved == nil || (cm.resolvedAt != nil) == *resolved {
			matching = append(matching, cm)
		}
	}
	items := []gin.H{}
	end := min(after+size, len(matching))
	for _, cm := range matching[min(after, len(matching)):end] {
		items = append(items, commentEntity(planID, cm))
	}
	resp := gin.H{"data": items}
	if end < len(matching) {
		resp["page"] = gin.H{"next": strconv.Itoa(end)}
	}
	c.JSON(http.StatusOK, resp)
}

// comment finds the comment c's :id names, answering 400 for the handler
// when :id is not a UUID and 404 when there is no such comment. f.mu must be
// held.
func (f *FakeCircleCI) comment(c *gin.Context) (*factoryPlan, int) {
	id, ok := pathID(c)
	if !ok {
		return nil, -1
	}
	for _, p := range f.factoryPlans {
		for i := range p.comments {
			if p.comments[i].id == id {
				return p, i
			}
		}
	}
	factoryError(c, http.StatusNotFound, "comment not found")
	return nil, -1
}

func (f *FakeCircleCI) handlePutCommentBody(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	var body struct {
		Body string `json:"body"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || body.Body == "" {
		factoryError(c, http.StatusBadRequest, "a comment needs a body")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p, i := f.comment(c)
	if p == nil {
		return
	}
	p.comments[i].body = body.Body
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"id": p.comments[i].id, "attributes": gin.H{"body": body.Body}}})
}

func (f *FakeCircleCI) handleResolveComment(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p, i := f.comment(c)
	if p == nil {
		return
	}
	cm := &p.comments[i]
	if cm.resolvedAt == nil {
		now := time.Now().UTC()
		cm.resolvedAt = &now
	}
	c.JSON(http.StatusOK, gin.H{"data": commentEntity(p.id, *cm)})
}

func (f *FakeCircleCI) handleDeleteComment(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	p, i := f.comment(c)
	if p == nil {
		return
	}
	p.comments = slices.Delete(p.comments, i, i+1)
	c.Status(http.StatusNoContent)
}

// CheckRun is a check run posted to the fake, with the attributes decoded.
type CheckRun struct {
	ID        string
	Key       string
	Name      string
	Outcome   string
	StartedAt time.Time
	EndedAt   time.Time
	// OrgID is references.org's id; Repo is vcs.repo_full_name.
	OrgID string
	Repo  string
	// FlowID is references.factory_flow's id, "" when absent; CommitSHA is
	// attributes.commit_sha, "" when absent.
	FlowID    string
	CommitSHA string
}

// checkOutcomes are the outcomes a check run takes
// (POST /api/v3/factory/check-runs in circleci/factory).
var checkOutcomes = []string{"succeeded", "failed", "cancelled", "skipped", "timed_out"}

// CheckRuns returns the check runs posted to the fake, in post order.
func (f *FakeCircleCI) CheckRuns() []CheckRun {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return slices.Clone(f.checkRuns)
}

// handleCreateCheckRun implements POST /api/v3/factory/check-runs.
func (f *FakeCircleCI) handleCreateCheckRun(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.RLock()
	status := f.CheckRunStatus
	f.mu.RUnlock()
	if status != 0 {
		factoryError(c, status, "API error")
		return
	}
	var body struct {
		Data struct {
			Attributes struct {
				Key       string    `json:"key"`
				Name      string    `json:"name"`
				Outcome   string    `json:"outcome"`
				StartedAt time.Time `json:"started_at"`
				EndedAt   time.Time `json:"ended_at"`
				VCS       struct {
					Provider     string `json:"provider"`
					RepoFullName string `json:"repo_full_name"`
				} `json:"vcs"`
				CommitSHA string `json:"commit_sha"`
			} `json:"attributes"`
			References struct {
				Org struct {
					ID string `json:"id"`
				} `json:"org"`
				FactoryFlow *struct {
					ID string `json:"id"`
				} `json:"factory_flow"`
			} `json:"references"`
		} `json:"data"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		factoryError(c, http.StatusBadRequest, "invalid check run")
		return
	}
	a := body.Data.Attributes
	switch {
	case a.Key == "" || a.Name == "":
		factoryError(c, http.StatusBadRequest, "a check run needs a key and a name")
		return
	case !slices.Contains(checkOutcomes, a.Outcome):
		factoryError(c, http.StatusBadRequest, "outcome is not one of "+strings.Join(checkOutcomes, ", "))
		return
	case a.StartedAt.IsZero() || a.EndedAt.IsZero():
		factoryError(c, http.StatusBadRequest, "started_at and ended_at are required")
		return
	case body.Data.References.Org.ID == "":
		factoryError(c, http.StatusBadRequest, "references.org is required")
		return
	case a.VCS.Provider != "github" || !isRepoFullName(a.VCS.RepoFullName):
		factoryError(c, http.StatusBadRequest, "vcs must be {provider: github, repo_full_name: OWNER/NAME}")
		return
	}
	run := CheckRun{
		ID: uuid.NewString(), Key: a.Key, Name: a.Name, Outcome: a.Outcome,
		StartedAt: a.StartedAt, EndedAt: a.EndedAt,
		OrgID: body.Data.References.Org.ID, Repo: a.VCS.RepoFullName,
		CommitSHA: a.CommitSHA,
	}
	if flow := body.Data.References.FactoryFlow; flow != nil {
		run.FlowID = flow.ID
	}
	f.mu.Lock()
	f.checkRuns = append(f.checkRuns, run)
	f.mu.Unlock()
	c.JSON(http.StatusCreated, gin.H{"data": checkRunEntity(run)})
}

// checkRunEntity is run as the API serves it, from a POST or a list.
func checkRunEntity(run CheckRun) gin.H {
	attrs := gin.H{
		"key": run.Key, "name": run.Name, "outcome": run.Outcome,
		"started_at": run.StartedAt.UTC().Format(time.RFC3339),
		"ended_at":   run.EndedAt.UTC().Format(time.RFC3339),
		"vcs":        gin.H{"provider": "github", "repo_full_name": run.Repo},
	}
	if run.CommitSHA != "" {
		attrs["commit_sha"] = run.CommitSHA
	}
	refs := gin.H{"org": gin.H{"id": run.OrgID}}
	if run.FlowID != "" {
		refs["factory_flow"] = gin.H{"id": run.FlowID}
	}
	return gin.H{"id": run.ID, "attributes": attrs, "references": refs}
}

// AddCheckRun stores run as if it had been posted, making an ID when it has
// none, and returns it. It is for tests that need a run nobody posted through
// signoff, such as a newer failure.
func (f *FakeCircleCI) AddCheckRun(run CheckRun) CheckRun {
	if run.ID == "" {
		run.ID = uuid.NewString()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkRuns = append(f.checkRuns, run)
	return run
}

// handleListCheckRuns implements GET /api/v3/factory/check-runs, newest first.
func (f *FakeCircleCI) handleListCheckRuns(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	f.mu.RLock()
	status := f.CheckRunListStatus
	f.mu.RUnlock()
	if status != 0 {
		factoryError(c, status, "API error")
		return
	}
	orgID := c.Query("filter[org_id]")
	repo := c.Query("filter[repo_full_name]")
	key := c.Query("filter[key]")
	switch {
	case orgID == "":
		factoryError(c, http.StatusBadRequest, "filter[org_id] is required")
		return
	case repo == "":
		factoryError(c, http.StatusBadRequest, "filter[repo_full_name] is required")
		return
	case key == "":
		factoryError(c, http.StatusBadRequest, "filter[key] is required")
		return
	}
	after, ok := pageCursor(c)
	if !ok {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	var matching []CheckRun
	for _, r := range slices.Backward(f.checkRuns) {
		if r.OrgID == orgID && r.Repo == repo && r.Key == key {
			matching = append(matching, r)
		}
	}
	items := []gin.H{}
	end := min(after+f.pageSize(), len(matching))
	for _, r := range matching[min(after, len(matching)):end] {
		items = append(items, checkRunEntity(r))
	}
	resp := gin.H{"data": items}
	if end < len(matching) {
		resp["page"] = gin.H{"next": strconv.Itoa(end)}
	}
	c.JSON(http.StatusOK, resp)
}

// isRepoFullName reports whether s is an OWNER/NAME repository name.
func isRepoFullName(s string) bool {
	owner, name, ok := strings.Cut(s, "/")
	return ok && owner != "" && name != "" && !strings.Contains(name, "/")
}

// FactoryFactory is a factory the fake lists, as GET /api/v3/factory/factories
// serves it.
type FactoryFactory struct{ ID, OrgID, Name string }

// SetFactories replaces the factories the fake lists, in the order given.
func (f *FakeCircleCI) SetFactories(factories ...FactoryFactory) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.factories = slices.Clone(factories)
}

func (f *FakeCircleCI) handleListFactories(c *gin.Context) {
	if !f.factoryStart(c) {
		return
	}
	after, ok := pageCursor(c)
	if !ok {
		return
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	end := min(after+f.pageSize(), len(f.factories))
	items := []gin.H{}
	for _, fa := range f.factories[min(after, len(f.factories)):end] {
		items = append(items, gin.H{
			"id":         fa.ID,
			"attributes": gin.H{"name": fa.Name},
			"references": gin.H{"org": gin.H{"id": fa.OrgID}},
		})
	}
	resp := gin.H{"data": items}
	if end < len(f.factories) {
		resp["page"] = gin.H{"next": strconv.Itoa(end)}
	}
	c.JSON(http.StatusOK, resp)
}
