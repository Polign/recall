package engine

import (
	"errors"
	"strings"
	"testing"
)

func TestAgentsListsWorkingStatesAndOpenCalls(t *testing.T) {
	ctx := t.Context()
	b := newLeasingBackend()
	c := newAgentClient(t, b)

	empty, err := c.Agents(ctx, "")
	if err != nil || len(empty.Agents) != 0 || empty.Collection != "memory_agents" {
		t.Fatalf("empty listing = %+v, %v", empty, err)
	}

	// One agent with a working state and nothing open.
	quiet, err := c.Resume(ctx, ResumeRequest{AgentID: "quiet"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := quiet.UpdateWorkingState(ctx, WorkingState{Goal: "move billing to v2", Progress: "1 of 12"}); err != nil {
		t.Fatal(err)
	}
	// One that died mid-call, with no working state at all.
	mailer, err := c.Resume(ctx, ResumeRequest{AgentID: "mailer"})
	if err != nil {
		t.Fatal(err)
	}
	done, _ := mailer.BeginAction(ctx, "list_inbox", ActionPure, `{}`)
	if _, err := mailer.EndAction(ctx, done.Seq, ActionEnd{Status: ActionDone, Result: "3 messages"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mailer.BeginAction(ctx, "send_email", ActionExternal, `{"to":"maria"}`); err != nil {
		t.Fatal(err)
	}
	crash(b, mailer)

	// Both are still held or crashed: the listing takes no lease.
	list, err := c.Agents(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Agents) != 2 || list.Agents[0].AgentID != "mailer" || list.Agents[1].AgentID != "quiet" || list.Truncated {
		t.Fatalf("listing = %+v", list)
	}
	m, q := list.Agents[0], list.Agents[1]
	if len(m.Open) != 1 || m.Open[0].Tool != "send_email" || m.Open[0].Seq != 2 || m.StateVersion != 0 {
		t.Fatalf("mailer = %+v", m)
	}
	if len(q.Open) != 0 || q.Goal != "move billing to v2" || q.Progress != "1 of 12" || q.StateVersion != 1 || q.UpdatedAt.IsZero() {
		t.Fatalf("quiet = %+v", q)
	}
	_ = quiet.Release(ctx)
}

func TestSettleClosesAnOpenCallAndTellsTheModel(t *testing.T) {
	ctx := t.Context()
	b := newLeasingBackend()
	c := newAgentClient(t, b)
	a, err := c.Resume(ctx, ResumeRequest{AgentID: "mailer"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.RecordTurn(ctx, Turn{Role: "user", Content: "Tell Maria her car is ready."}); err != nil {
		t.Fatal(err)
	}
	send, _ := a.BeginAction(ctx, "send_email", ActionExternal, `{"to":"maria"}`)
	other, _ := a.BeginAction(ctx, "post_note", ActionExternal, `{"text":"called"}`)
	before := a.Position()

	// While the agent runs, nobody else can settle for it.
	if _, err := c.Resume(ctx, ResumeRequest{AgentID: "mailer"}); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("resume while held = %v, want ErrLeaseHeld", err)
	}
	crash(b, a)

	op, err := c.Resume(ctx, ResumeRequest{AgentID: "mailer", NoKeepAlive: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := op.Settle(ctx, send.Seq, ActionEnd{Status: ActionUnknown}); err == nil {
		t.Fatal("settled as unknown")
	}
	if _, err := op.Settle(ctx, 9, ActionEnd{Status: ActionDone}); err == nil {
		t.Fatal("settled an action that does not exist")
	}
	closed, err := op.Settle(ctx, send.Seq, ActionEnd{Status: ActionDone, Result: "sent 14:02", Resolution: "settled by an operator: found in the sent folder"})
	if err != nil || closed.Status != ActionDone || closed.EndedAt.IsZero() {
		t.Fatalf("settle = %+v, %v", closed, err)
	}
	// The first outcome stands.
	if _, err := op.Settle(ctx, send.Seq, ActionEnd{Status: ActionFailed, Error: "bounced"}); err == nil || !strings.Contains(err.Error(), "already ended done") {
		t.Fatalf("second settle = %v", err)
	}
	// Abandoned closes the call and writes no turn.
	turnsBefore := op.Position().Turns
	if dropped, err := op.Settle(ctx, other.Seq, ActionEnd{Status: ActionAbandoned}); err != nil || dropped.Status != ActionAbandoned {
		t.Fatalf("abandon = %+v, %v", dropped, err)
	}
	if op.Position().Turns != turnsBefore {
		t.Fatalf("abandoning wrote a turn: %v", op.Position())
	}
	if err := op.Release(ctx); err != nil {
		t.Fatal(err)
	}

	list, err := c.Agents(ctx, "")
	if err != nil || len(list.Agents) != 0 {
		t.Fatalf("listing after settle = %+v, %v", list, err)
	}

	// The next process reads the outcome and has nothing left to settle.
	next, err := c.Resume(ctx, ResumeRequest{AgentID: "mailer"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = next.Release(ctx) }()
	rc := next.Resumed()
	if len(rc.PendingActions) != 0 {
		t.Fatalf("still pending: %+v", rc.PendingActions)
	}
	for _, want := range []string{"[tool send_email", "settled after a crash: done; settled by an operator: found in the sent folder", "sent 14:02"} {
		if !strings.Contains(rc.Briefing, want) {
			t.Errorf("briefing lacks %q:\n%s", want, rc.Briefing)
		}
	}
	if strings.Contains(rc.Briefing, "## Unfinished actions") {
		t.Errorf("briefing still lists unfinished actions:\n%s", rc.Briefing)
	}
	// A process restored from before the settle is told the records moved.
	if _, err := next.RecordTurn(ctx, Turn{Role: "assistant", Content: "sending the email"}, At(before)); !errors.Is(err, ErrPositionBehind) {
		t.Fatalf("write from before the settle = %v, want ErrPositionBehind", err)
	}
}
