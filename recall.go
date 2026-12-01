package recall

import (
	"context"
	"time"

	"github.com/Polign/recall/internal/engine"
)

// The public package keeps the supported import path. Implementation and its
// tests live in internal/engine; aliases retain the underlying method sets.

// Backend is the context-aware storage contract used by Client. Implementations
// must be safe for concurrent calls. List must obey VectorDB's exact totals,
// internal pagination, and stable ordered-prefix contract.
type Backend = engine.Backend

// Embedder supplies compatible document and query vectors. Implementations must
// honor cancellation and be safe for concurrent calls.
type Embedder = engine.Embedder

// EmbedFunc adapts a function to Embedder.
type EmbedFunc = engine.EmbedFunc

// ErrEmbedderRequired means an operation needs vectors but no embedder was configured.
var ErrEmbedderRequired = engine.ErrEmbedderRequired

// Config configures an immutable Client. Embedder is optional for exact reads,
// histories, and exports; writes and semantic recall require it.
type Config = engine.Config

// Client is a context-aware memory client. Configuration is immutable, and
// operations have independent request state. Concurrent writes still follow the
// backend's consistency guarantees; Client does not promise serializable writes.
type Client = engine.Client

// NewClient validates configuration and copies the registry.
func NewClient(cfg Config) (*Client, error) {
	return engine.NewClient(cfg)
}

// RememberRequest records a typed value: a string, float64, or bool. An enum,
// a date, and a ref are given as strings. Kind defaults
// to fact and Source to user_stated. Nil Confidence defaults to 1; a pointer to
// zero records zero confidence rather than selecting the default.
type RememberRequest = engine.RememberRequest

// ForgetRequest selects exactly one typed Value or All=true. False and numeric
// zero are values; an omitted value never implicitly withdraws everything.
type ForgetRequest = engine.ForgetRequest

// PromoteRequest files a note under a typed predicate. Note is the note's
// value exactly as recall returned it; the remaining fields are the typed
// statement it becomes, with RememberRequest's defaults.
type PromoteRequest = engine.PromoteRequest

// NotePredicate is where a statement goes when no registered predicate fits
// it. Every client and store registers it, so "nothing matched" always has a
// place to be written instead of being dropped. A note is multi-valued free
// text: it never supersedes anything, and recall ranks it after typed beliefs.
const NotePredicate = engine.NotePredicate

// StoredVector is one record as the database returns it.
type StoredVector = engine.StoredVector

// Hit is one search result.
type Hit = engine.Hit

// VectorDB is the database surface the store needs. Keeping it an interface
// is what lets the memory layer live outside the database it usually runs
// against, and lets tests exercise the semantics without one.
type VectorDB = engine.VectorDB

// MaxHistoryEvents bounds a complete subject-and-predicate history. Histories
// beyond this bound fail explicitly; a partial fold could revive a retraction.
const MaxHistoryEvents = engine.MaxHistoryEvents

// ErrIncompleteHistory means the backend could not supply a complete exact log.
// No belief or write may be derived from such a log.
var ErrIncompleteHistory = engine.ErrIncompleteHistory

// Store turns writes into durable, typed events and reads into beliefs. It
// derives each answer from the log returned by its backend at read time.
// Consistency across concurrent operations depends on that backend.
type Store = engine.Store

// NewStore returns a store over one collection.
//
// An invalid registry is recorded rather than returned, because this
// constructor has never had an error to return. Every operation reports it, so
// a bad cardinality surfaces at the first call instead of silently folding a
// multi-valued predicate as single-valued and appearing much later as a
// malformed audit.
func NewStore(db VectorDB, collection string, registry Registry, embed func(string) []float32) *Store {
	return engine.NewStore(db, collection, registry, embed)
}

// RememberResult is what a write reports back: the assertion stored or found,
// whether it already held, and anything it displaced.
type RememberResult = engine.RememberResult

// Query is one read. With Text set the read is semantic (the text is embedded
// and searched); without it it is an exact filtered read. Both modes answer
// with beliefs folded from the same log, so semantic recall can never return
// something exact recall would say is no longer believed.
type Query = engine.Query

// Event is one durable statement about a subject, or the retraction of one.
// Events are immutable once written: a correction is a later event, never an
// edit of an earlier one.
type Event = engine.Event

// Belief is a statement that holds at some instant: the result of folding a
// log, not a stored row.
type Belief = engine.Belief

// PriorValue is a value a belief displaced, listed in Belief.Replaced.
type PriorValue = engine.PriorValue

// Cardinality decides what a second value for the same subject and predicate
// means.
type Cardinality = engine.Cardinality

// Single means a newer value replaces the older one: an agent has one
// preferred editor.
const Single = engine.Single

// Multi means values accumulate: an agent may like many languages.
const Multi = engine.Multi

// Fold reduces one subject-and-predicate's events to the beliefs that hold at
// asOf. A zero asOf means now.
//
// Events may arrive in any order and may repeat; the fold is defined by the
// log's content alone, so a partially applied write, a retried write, or a
// clock that stepped backwards changes the answer only in so far as it
// changed the log.
func Fold(events []Event, card Cardinality, asOf time.Time) []Belief {
	return engine.Fold(events, card, asOf)
}

// ValueKey renders a value in the canonical form used to tell two values
// apart. Strings fold case, so "Neovim" stated twice with different capitals
// is one belief rather than two; the event keeps whatever form was written,
// and only identity is case-insensitive. Numbers render without exponent
// drift so that 8000 and 8000.0 are one value rather than two.
func ValueKey(v any) string {
	return engine.ValueKey(v)
}

// Predicate is one registry entry. Cardinality decides what a second value
// for the same subject means: "single" makes a newer value supersede the old
// one, "multi" makes it an additional fact. ValueType decides what a value
// IS: a string, a number, a boolean, an enum (one of Allowed), a date, or a
// ref to another subject. Values are stored with that type, so a number
// compares numerically in recall filters instead of lexically. Aliases are
// names the predicate used to have.
type Predicate = engine.Predicate

// Registry is the closed set of predicates the store accepts. A write with an
// unregistered predicate is rejected, so an agent cannot invent near-duplicate
// predicates ("editor_preference" beside "prefers_editor") and split one fact
// across two names that never meet.
type Registry = engine.Registry

// LoadRegistry parses and validates a registry document.
func LoadRegistry(raw []byte) (Registry, error) {
	return engine.LoadRegistry(raw)
}

// DefaultRegistry returns an independent starter vocabulary, the one for
// coding agents. Applications may extend the returned map before constructing
// a Client. StarterRegistry has the others.
func DefaultRegistry() Registry {
	return engine.DefaultRegistry()
}

// Starter registries, by the kind of agent each is written for.
const (
	StarterCoding   = engine.StarterCoding
	StarterSupport  = engine.StarterSupport
	StarterSales    = engine.StarterSales
	StarterVoice    = engine.StarterVoice
	StarterPersonal = engine.StarterPersonal
)

// StarterRegistry returns an independent copy of a starter vocabulary: a
// registry that is useful for one kind of agent before anyone has written
// their own. It is a starting point, to be extended or trimmed, and it always
// includes the note predicate.
func StarterRegistry(name string) (Registry, error) {
	return engine.StarterRegistry(name)
}

// StarterNames lists the starter registries StarterRegistry knows.
func StarterNames() []string {
	return engine.StarterNames()
}

// The registry's own history lives in the log it governs: each change is an
// event about RegistrySubject under RegistryPredicate. Reads leave these
// events out unless a query names them.
const (
	RegistrySubject   = engine.RegistrySubject
	RegistryPredicate = engine.RegistryPredicate
)

// RegistryChange is one recorded definition of a predicate: what it was from
// At until the next change to the same name. Client.RegistryLog returns them,
// and Client.SyncRegistry records them.
type RegistryChange = engine.RegistryChange

// ErrRegistryMismatch means this client's configured registry disagrees with
// the registry recorded in the store, or asks for a change that would make
// stored values unreadable. Client.SyncRegistry records an intended change.
var ErrRegistryMismatch = engine.ErrRegistryMismatch

// LexicalEmbedder is a dependency-free signed feature-hashing fallback. It
// retrieves overlapping words, not semantic synonyms. Use a dedicated collection
// for this versioned 256-dimensional space; never mix it with model embeddings.
// GetBackend is an optional Backend capability: reading records by id, which
// Client.Events uses to follow a belief's EvidenceID to its text.
type GetBackend = engine.GetBackend

// ErrGetUnsupported reports a backend that cannot read records by id.
var ErrGetUnsupported = engine.ErrGetUnsupported

// MaxGetEvents bounds one Client.Events call.
const MaxGetEvents = engine.MaxGetEvents

// MaxEvidenceBytes bounds the excerpt a statement keeps as its evidence.
const MaxEvidenceBytes = engine.MaxEvidenceBytes

// TextSearchBackend is an optional Backend capability: a lexical (BM25)
// search over the TextField metadata key of each event. When the backend has
// it, semantic recall fuses it with the vector search.
type TextSearchBackend = engine.TextSearchBackend

// TextSearcher is the VectorDB form of TextSearchBackend, for NewStore.
type TextSearcher = engine.TextSearcher

// ErrTextSearchUnsupported is what a text search returns when the collection
// has no lexical index yet; recall then uses the vector search alone.
var ErrTextSearchUnsupported = engine.ErrTextSearchUnsupported

// TextField is the metadata key that holds each event's searchable text.
const TextField = engine.TextField

// MaxObservationSkew is how far past the writer's clock
// RememberRequest.ObservedAt may be before Remember refuses it.
const MaxObservationSkew = engine.MaxObservationSkew

type LexicalEmbedder = engine.LexicalEmbedder

const LexicalSpace = engine.LexicalSpace

// Proposal is an untrusted model suggestion, never a belief until Remember
// validates and folds it. Evidence must be an exact excerpt from the input.
type Proposal = engine.Proposal

type Extractor = engine.Extractor

type ExtractionResult = engine.ExtractionResult

// ObservedAt is when the text an extractor is reading was said, as given to
// RememberTextAt. Zero means now. An extractor uses it to resolve relative
// dates such as "last week".
func ObservedAt(ctx context.Context) time.Time {
	return engine.ObservedAt(ctx)
}

// OpenVocabulary reports whether the client asking for an extraction has an
// open vocabulary (Config.Open), so an extractor may coin predicates instead
// of choosing only from the registry it is given.
func OpenVocabulary(ctx context.Context) bool {
	return engine.OpenVocabulary(ctx)
}

// Held returns the beliefs memory held when the extractor was asked: the
// ones the text is about first, then the newest, so it can file a statement
// that updates one of them under that fact's predicate, or name it in
// Proposal.Replaces. Notes are left out.
func Held(ctx context.Context) []Belief {
	return engine.Held(ctx)
}

// WithHeld returns a context on which Held reports held, for testing an
// extractor without a store.
func WithHeld(ctx context.Context, held []Belief) context.Context {
	return engine.WithHeld(ctx, held)
}

// BeliefRef names a belief of a statement's own subject by its predicate and
// value, for RememberRequest.Replaces and Proposal.Replaces.
type BeliefRef = engine.BeliefRef

// Memory is one belief told as a sentence, as Client.Ask returns it.
type Memory = engine.Memory

// AskRequest is a read in words: a question, a profile, or what changed since a time.
type AskRequest = engine.AskRequest

// Message is one turn of a conversation to remember.
type Message = engine.Message

// Transcript writes a conversation as User: and Assistant: lines for an extractor.
func Transcript(messages []Message) (string, error) { return engine.Transcript(messages) }

// Earlier is a value a Memory replaced.
type Earlier = engine.Earlier

// Sentence tells one statement in words, the way Client.Ask does.
func Sentence(subject, predicate string, value any) string {
	return engine.Sentence(subject, predicate, value)
}

// Explanation says why one belief is held, as Client.Explain returns it.
type Explanation = engine.Explanation

// Rule is one recorded predicate definition in an Explanation.
type Rule = engine.Rule

// Timeline is one subject and predicate's history told as changes, as
// Client.Timeline returns it.
type Timeline = engine.Timeline

// Step is one statement in a Timeline, with the beliefs it began and ended.
type Step = engine.Step

// DiffRequest names two instants for Client.Diff to compare.
type DiffRequest = engine.DiffRequest

// PairChange is how one subject and predicate's beliefs differ between the
// two instants of a Client.Diff.
type PairChange = engine.PairChange

// Selector picks which remembered statements a request in words is about,
// for Client.ForgetText.
type Selector = engine.Selector

// ForgetTextResult reports what Client.ForgetText withdrew.
type ForgetTextResult = engine.ForgetTextResult

// ExtractionSubject and ExtractionPredicate name the reserved events that
// record what each model extraction proposed, so that remembering the same
// text again replays them. Answers leave them out.
const (
	ExtractionSubject   = engine.ExtractionSubject
	ExtractionPredicate = engine.ExtractionPredicate
)

// DefaultSubject is who a note is about when the text yielded no proposal to
// take a subject from.
const DefaultSubject = engine.DefaultSubject

// ProposedStatements adapts proposals made by the calling agent. This lets an
// MCP host use its own model for extraction without another model service.
// RememberText still treats every proposal as untrusted and validates the batch.
type ProposedStatements = engine.ProposedStatements

// WatermarkBackend optionally supplies an opaque revision of the complete
// collection visible to this reader. It must change on every visible mutation,
// including overwritten IDs, deletes, late arrivals, restores, and route changes.
// It is not an observation timestamp or a maximum event ID. Equality is the only
// meaningful operation; replicas need not expose the same revision.
//
// A revision must never be reused once it has changed. A counter that resets on
// restart lets a revision repeat, and a repeat silently revalidates a cached
// fold that the log has since moved past. Entries also expire after
// 30 seconds so that a backend which under-reports bounds, rather than
// keeps, the staleness it causes.
type WatermarkBackend = engine.WatermarkBackend

var ErrWatermarkUnsupported = engine.ErrWatermarkUnsupported

// Materialization is a bounded, process-local derived belief view owned by one
// client. The durable event log remains authoritative. Restart rebuilds the view.
type Materialization = engine.Materialization

// Export selects part of the log for audit. An empty field means "every one of
// these": zero Export exports everything the store holds.
type Export = engine.Export

// MaxExport bounds an unbounded export, so that asking for everything cannot
// turn into an unbounded scan by accident.
const MaxExport = engine.MaxExport

// SortEvents orders a log oldest first, breaking ties on id so that two
// exports of the same events are byte-identical.
func SortEvents(events []Event) {
	engine.SortEvents(events)
}

// Digest is the legacy stable checksum over a log. It uses case-insensitive
// value identity, so it does not detect changes only to string capitalization.
// Use DigestV2 for exact typed values or ExportAudit for reproducible bundles.
//
// A separately trusted digest lets two parties compare logs without exchanging
// them. A checksum alone does not authenticate an exporter or prove completeness.
// The input is each event's canonical fields in a fixed order, so the digest
// depends on the content of the log and not on how it was serialised, paged,
// or which node answered.
func Digest(events []Event) string {
	return engine.Digest(events)
}

// AuditVersion identifies the bundle envelope and its canonical checksum.
const AuditVersion = engine.AuditVersion

// EventVersion identifies the typed Event fields recorded in a bundle.
const EventVersion = engine.EventVersion

// FoldVersion identifies observation-time ordering and the current single
// and multi-value fold rules. Incompatible changes need a new replay path.
//
// v2 orders a retraction after the assertion it withdraws when the two
// share an instant. v1 ordered that tie on the event id, so the same log
// can fold differently under the two, and a v1 bundle must not be replayed
// here as though nothing had changed.
const FoldVersion = engine.FoldVersion

// ErrInvalidAudit marks unsupported versions or invalid bundle inputs.
var ErrInvalidAudit = engine.ErrInvalidAudit

// ErrDigestMismatch means validated content differs from its checksum.
var ErrDigestMismatch = engine.ErrDigestMismatch

// AuditScope selects complete histories. Empty fields match all subjects or
// predicates. Unlike Export, this scope cannot request a truncated event subset.
type AuditScope = engine.AuditScope

// AuditRequest selects histories and the instant at which to replay them.
// A zero AsOf captures the store's current time once, before reading events.
type AuditRequest = engine.AuditRequest

// AuditBundle records the inputs needed to reproduce exact beliefs offline.
// The digest covers every field except Digest itself, independent of event or
// registry iteration order. It is a checksum, not a signature or proof that the
// exporter supplied every event. Retain its digest through a trusted channel.
type AuditBundle = engine.AuditBundle

// DigestV2 hashes exact typed event fields, including case-sensitive strings
// and the IEEE-754 bits of finite numbers (so -0 and +0 differ). Instants are
// canonical UTC timestamps. It rejects invalid events and duplicate IDs. Digest
// remains the legacy, case-insensitive checksum for existing exports.
func DigestV2(events []Event) (string, error) {
	return engine.DigestV2(events)
}

// DigestV3 is DigestV2 that also covers each event's Evidence and EvidenceID.
func DigestV3(events []Event) (string, error) {
	return engine.DigestV3(events)
}

// VerifyDigest verifies either a legacy sha256: digest or a sha256:v2: digest.
// Legacy verification intentionally retains its original identity semantics.
func VerifyDigest(events []Event, expected string) error {
	return engine.VerifyDigest(events, expected)
}

// EventFromMetadata decodes without validation, retaining its legacy behavior.
// Invalid fields become their zero values. Use DecodeEvent before deriving
// beliefs from stored metadata; Store uses that strict decoder internally.
func EventFromMetadata(id string, m map[string]any) Event {
	return engine.EventFromMetadata(id, m)
}

// ErrInvalidEvent means a stored record cannot safely participate in a fold.
var ErrInvalidEvent = engine.ErrInvalidEvent

// DecodeEvent validates typed event metadata before returning it. Store reads
// use this strict decoder so a malformed correction or retraction cannot be
// silently skipped. EventFromMetadata remains available as a permissive decoder.
// Missing retraction denotes a legacy assertion; observed_ms is optional because
// observed_at is the authoritative timestamp.
func DecodeEvent(id string, m map[string]any) (Event, error) {
	return engine.DecodeEvent(id, m)
}

// MaxCandidateEvents bounds event discovery for broad exact queries. A query
// for one explicit subject/predicate uses MaxHistoryEvents instead.
const MaxCandidateEvents = engine.MaxCandidateEvents

// ErrIncompleteCandidates means a broad exact query could not discover enough
// matching beliefs or prove it exhausted the candidate set. No partial answer
// is returned; callers can narrow the query to an explicit subject/predicate.
var ErrIncompleteCandidates = engine.ErrIncompleteCandidates

// MaxRecall bounds the number of beliefs a query can request. Candidate
// discovery and result allocations are bounded independently of caller input.
const MaxRecall = engine.MaxRecall

// --- resuming agents ----------------------------------------------------------

// Agent is a resumed agent: it holds the agent's lease and writes its working
// state, pointers, turns, outputs and actions. Obtain one from Client.Resume.
type Agent = engine.Agent

// ResumeRequest names the agent to resume and how to build its context.
type ResumeRequest = engine.ResumeRequest

// ResumeContext is the context a resumed agent starts from. Its Briefing is
// one message a harness can hand the model as its starting context.
type ResumeContext = engine.ResumeContext

// AgentList is the agents Client.Agents found in one collection.
type AgentList = engine.AgentList

// AgentSummary is one agent as its records show it: its working state in
// brief and its open tool calls. See Client.Agents.
type AgentSummary = engine.AgentSummary

// WorkingState is an agent's handoff note to its next instance.
type WorkingState = engine.WorkingState

// Turn is one message of an agent's run, kept verbatim.
type Turn = engine.Turn

// Output is a large tool result, kept whole and fetched by reference.
type Output = engine.Output

// OutputRef describes a stored output without its content.
type OutputRef = engine.OutputRef

// Pointer is a typed reference to where some of an agent's work lives.
type Pointer = engine.Pointer

// Pointer types.
const (
	PointerGitRef   = engine.PointerGitRef
	PointerObject   = engine.PointerObject
	PointerEnv      = engine.PointerEnv
	PointerExternal = engine.PointerExternal
	PointerProcess  = engine.PointerProcess
)

// LeaseBackend optionally grants per-agent leases. Resume requires it unless
// ResumeRequest.Unleased is set.
type LeaseBackend = engine.LeaseBackend

// FencedBackend optionally refuses, on the server, an agent write its lease
// no longer backs. polign_db and pgvector implement it.
type FencedBackend = engine.FencedBackend

// Fence names the lease epoch an agent write is made under.
type Fence = engine.Fence

// CreateBackend optionally writes a record only when its id holds none, so a
// process restored from an earlier snapshot cannot replace later agent
// records. polign_db 0.16.0 and later, pgvector and MongoDB implement it.
type CreateBackend = engine.CreateBackend

// Position is how far an agent's records go: the newest turn and action seqs
// and the working state version. Agent.Position returns it; At makes a write
// conditional on it; Agent.Since reports what came after one.
type Position = engine.Position

// PositionError is ErrPositionBehind or ErrPositionAhead with the positions.
type PositionError = engine.PositionError

// SinceReport is what an agent's records hold after a position.
type SinceReport = engine.SinceReport

// WriteOption adjusts one agent write: At, CallID.
type WriteOption = engine.WriteOption

// At makes an agent write conditional on the records standing at p.
func At(p Position) WriteOption { return engine.At(p) }

// CallID gives BeginAction the harness's id for the tool call; a call already
// begun under it is returned instead of a new action.
func CallID(id string) WriteOption { return engine.CallID(id) }

// ParsePosition reads the turns.actions.state form of a position.
func ParsePosition(s string) (Position, error) { return engine.ParsePosition(s) }

// Action is one tool call recorded around its run, so a resume knows which
// calls a crash left unfinished. See Agent.BeginAction and Agent.Reconcile.
type Action = engine.Action

// ActionClass says what running a tool again would do.
type ActionClass = engine.ActionClass

// ActionStatus is where an action stands.
type ActionStatus = engine.ActionStatus

// ActionEnd is how an action finished.
type ActionEnd = engine.ActionEnd

// Resolver settles an action a crash left open: it runs an idempotent one
// again with its Key, or checks whether an external one happened.
type Resolver = engine.Resolver

// ReconcileReport lists the actions Reconcile closed and those still open.
type ReconcileReport = engine.ReconcileReport

// Action classes and statuses.
const (
	ActionPure       = engine.ActionPure
	ActionIdempotent = engine.ActionIdempotent
	ActionExternal   = engine.ActionExternal

	ActionStarted   = engine.ActionStarted
	ActionDone      = engine.ActionDone
	ActionFailed    = engine.ActionFailed
	ActionAbandoned = engine.ActionAbandoned
	ActionUnknown   = engine.ActionUnknown
)

// AvailabilityBackend optionally says which errors mean the database could
// not answer.
type AvailabilityBackend = engine.AvailabilityBackend

// Unavailable reports whether err means the database or the embedding service
// could not answer, so the same call may succeed later. A write that failed
// this way may still have been made: repeat it with the same message id or
// call id.
func Unavailable(b Backend, err error) bool { return engine.Unavailable(b, err) }

// LeaseGrant is one held lease epoch; the epoch is the fencing token.
type LeaseGrant = engine.LeaseGrant

// LeaseHeldError names who holds a lease that could not be taken.
type LeaseHeldError = engine.LeaseHeldError

var (
	ErrLeaseHeld        = engine.ErrLeaseHeld
	ErrLeaseLost        = engine.ErrLeaseLost
	ErrLeaseUnsupported = engine.ErrLeaseUnsupported
	ErrAgentClosed      = engine.ErrAgentClosed
	ErrLeaseNotHeld     = engine.ErrLeaseNotHeld
	ErrPositionBehind   = engine.ErrPositionBehind
	ErrInvalidArgument  = engine.ErrInvalidArgument
	ErrNotFound         = engine.ErrNotFound
	ErrActionEnded      = engine.ErrActionEnded
	ErrIDConflict       = engine.ErrIDConflict
	ErrPositionAhead    = engine.ErrPositionAhead
	ErrRecordExists     = engine.ErrRecordExists
)
