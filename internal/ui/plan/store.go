package plan

import (
	"context"
	"errors"
)

// ErrNoWorker is Claim's error when no live worker can claim the plan.
var ErrNoWorker = errors.New("no live worker can claim this plan")

// ErrMaybeCreated is Create's error when factory gave no answer, so the plan
// may have been created.
var ErrMaybeCreated = errors.New("factory gave no answer; the plan may have been created")

// Comment is a comment on the plan as factory keeps it.
type Comment struct {
	ID       string
	Quote    string
	Body     string
	Resolved bool
}

// Flow is what the screen reads of the plan's flow in factory.
type Flow struct {
	// State is the flow's state as factory names it, "" before the plan is
	// created or when it has no flow.
	State string
	// Events are the events factory applies to the flow now, by name; one
	// sent at any other time is ignored.
	Events []string
	// Task is the category of the task factory has handed out for the plan
	// and not yet had back, such as "early-plan"; "" when none is out.
	Task string
	// Unit is the unit Task works on, "" when none.
	Unit string
	// Next is every way the flow can move on now, in order.
	Next []Step
	// WaitingOn is who factory waits on to move the flow on, as factory
	// names them; "" from a conductor that does not serve it.
	WaitingOn string
	// WaitingOnWhy is why factory waits on WaitingOn; "" when not served.
	WaitingOnWhy string
	// Progress is how far the flow is along; nil once it ends or from a
	// conductor that does not serve it.
	Progress *Progress
	// PR is the flow's pull request's URL, "" while it has none.
	PR         string
	Deviations []string
	// Ended is whether the flow has ended, and Outcome how, as factory
	// names it.
	Ended   bool
	Outcome string
	// Claimed is whether a factory session claims the plan now.
	Claimed bool
	// Holder is the session claiming the plan, "" when none does.
	Holder string
	// Worker is the worker claiming the plan, nil when none does. It is set
	// whether or not a session works the plan.
	Worker *Worker
}

// Worker is the worker claiming a plan, and what it reports of the plan.
type Worker struct {
	ID, Hostname string
	Live         bool
	// Unread is why the worker could not be read; only ID is set besides it.
	Unread string
	// Headless is the worker's reports for the plan, one per role.
	Headless []Headless
	// Problem and Fix are the worker's error with the plan, "" when none.
	Problem, Fix string
}

// Headless is a worker's report of one headless runner for the plan.
type Headless struct{ Role, State, Health, HealthReason string }

// Progress is how far a flow is along, as factory reports it. A nil count
// does not apply.
type Progress struct {
	Summary, CurrentUnit          string
	Findings, Fixups              int
	Deviations, BindingDeviations *int
}

// Actor is who takes a Step, as factory names them.
type Actor string

const (
	// ActorHuman is the developer.
	ActorHuman Actor = "human"
	// ActorSession is the Claude session that claimed the plan.
	ActorSession Actor = "session"
	// ActorDaemon is the factory daemon.
	ActorDaemon Actor = "daemon"
)

// Step is a way the flow can move on now, and who takes it, as factory
// names them: one of Event, Task and Action is set.
type Step struct {
	Actor               Actor
	Event, Task, Action string
	// Dispatched is whether Task is the flow's outstanding task.
	Dispatched bool
	// Required is whether factory needs this entry, or another required
	// one, to move the flow on.
	Required bool
}

// Relative is a plan related to the screen's: its parent, a sub-plan or a
// blocker. Outcome is how its flow ended, "" until it ends.
type Relative struct {
	ID, Title, State, Outcome string
	// Active is, for a blocker, whether it still holds the plan, as factory
	// says; false for a parent or sub-plan.
	Active bool
}

// Family is the plans related to the screen's plan. Children are its open
// sub-plans only: factory does not list one that has ended.
type Family struct {
	Parent   *Relative
	Children []Relative
	Blockers []Relative
}

// Structure is what factory parses out of the plan's text: its sections, its
// units and its open questions.
type Structure struct {
	// Sections are the plan's sections that factory found exactly once, in
	// plan order, 5. Units excluded.
	Sections []Section
	// Units is nil when the plan has no 5. Units.
	Units []Unit
	// OpenQuestions are the items of 3. Open Questions, in order.
	OpenQuestions []Question
}

// Question is one item of 3. Open Questions: its text and its blocks, as
// factory parses them.
type Question struct {
	Text   string
	Blocks []Block
}

// Section is one section of the plan: its skeleton heading, such as
// "1. Outcome", and its blocks.
type Section struct {
	Heading string
	Blocks  []Block
}

// Block is one markdown block of the plan, as factory parses it. Text is its
// source as written.
type Block struct {
	Type   string
	Text   string
	Blocks []Block
}

// Unit is one of the plan's units. Name is factory's bare name; Number is
// factory's number for it, its position from 1.
type Unit struct {
	Number int
	Name   string
	Done   bool
	Blocks []Block
}

// Factory is a factory a new plan can be created in.
type Factory struct{ ID, OrgID, Name string }

// Store is where the plan and its comments are kept. Before Create, ID and
// reads are empty and writes fail. An existing plan starts with its ID set.
type Store interface {
	ID() string
	// Create makes the plan in factory, titled title, from the skeleton with
	// request under its Outcome, in the factory factoryID; "" sends no
	// factory, for the default.
	Create(ctx context.Context, title, request, factoryID string) error
	// Factories are the factories the user can view, for the new-plan form.
	Factories(ctx context.Context) ([]Factory, error)
	// Claim has the default worker claim the plan, returning its hostname.
	// ErrNoWorker when no live worker can claim it.
	Claim(ctx context.Context) (string, error)
	// Release frees the plan's claim, whoever holds it.
	Release(ctx context.Context) error
	// Approve sends approve-for-building when factory waits for it.
	Approve(ctx context.Context) error
	// Flow is the plan's flow as factory has it now; empty before the plan
	// is created or has a flow.
	Flow(ctx context.Context) (Flow, error)
	// Family is the plan's parent, open sub-plans and blockers; empty
	// before Create.
	Family(ctx context.Context) (Family, error)
	// Structure is the plan's units and open questions; empty before Create.
	Structure(ctx context.Context) (Structure, error)
	// AddressComments has factory take up the plan's comments, moving it
	// from a Human state to its phase's Agent state. Factory moves it at
	// its next poll, not before AddressComments returns.
	AddressComments(ctx context.Context) error
	// AnswerOpenQuestions has factory take up the plan's comments, as
	// AddressComments does, for a plan whose flow lists answer-open-questions
	// in its place. Factory moves it at its next poll, not before
	// AnswerOpenQuestions returns.
	AnswerOpenQuestions(ctx context.Context) error
	// StartWork has factory start work on the init plan. Factory
	// moves it at its next poll, not before StartWork returns.
	StartWork(ctx context.Context) error
	// End ends the plan without its PR merging, for reason: "completed",
	// "canceled", "wont-do" or "duplicate".
	End(ctx context.Context, reason string) error
	// Delete deletes the plan in factory.
	Delete(ctx context.Context) error
	// ApproveDesign approves the plan's design, moving it from Planning -
	// Human for factory to write its units. Factory moves it at its next
	// poll, not before ApproveDesign returns.
	ApproveDesign(ctx context.Context) error
	Text(ctx context.Context) (string, error)
	// SetText replaces the plan's text with text, which the developer
	// has edited. It is a whole-text write: the caller checks the plan is
	// as it last read it first.
	SetText(ctx context.Context, text string) error
	Comments(ctx context.Context) ([]Comment, error)
	AddComment(ctx context.Context, quote, body string) (Comment, error)
	EditComment(ctx context.Context, id, body string) error
	ResolveComment(ctx context.Context, id string) error
	DeleteComment(ctx context.Context, id string) error
}
