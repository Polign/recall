package engine

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// An id reused for something else is refused: answering a send_email with a
// finished lookup's result would mean the mail is never sent.
func TestReusedIDsForSomethingElseAreRefused(t *testing.T) {
	ctx := t.Context()
	a := resumeAgent(t, newCreatingBackend(), "worker")
	look, err := a.BeginAction(ctx, "lookup", ActionPure, `{"id":1}`, CallID("call_0"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.EndAction(ctx, look.Seq, ActionEnd{Status: ActionDone, Result: "found"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool, args string
		class      ActionClass
	}{{"send_email", `{"id":1}`, ActionPure}, {"lookup", `{"id":2}`, ActionPure}, {"lookup", `{"id":1}`, ActionExternal}} {
		if _, err := a.BeginAction(ctx, tc.tool, tc.class, tc.args, CallID("call_0")); !errors.Is(err, ErrIDConflict) {
			t.Errorf("%+v under a used call id = %v", tc, err)
		}
	}
	if again, err := a.BeginAction(ctx, "lookup", ActionPure, `{"id":1}`, CallID("call_0")); err != nil || again.Status != ActionDone {
		t.Fatalf("exact repeat = %+v, %v", again, err)
	}

	turn := Turn{Role: "user", Content: "hello", MessageID: "m1"}
	if _, err := a.RecordTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	for _, other := range []Turn{{Role: "user", Content: "other", MessageID: "m1"}, {Role: "assistant", Content: "hello", MessageID: "m1"}, {Role: "user", Name: "x", Content: "hello", MessageID: "m1"}} {
		if _, err := a.RecordTurn(ctx, other); !errors.Is(err, ErrIDConflict) {
			t.Errorf("%+v under a used message id = %v", other, err)
		}
	}
	if p := a.Position(); p != (Position{Turns: 1, Actions: 1}) {
		t.Fatalf("position after refusals = %s", p)
	}
}

// Large content is kept as an output, so the whole text is compared, not the
// opening both texts share.
func TestLargeRepeatsAreComparedWhole(t *testing.T) {
	ctx := t.Context()
	a := resumeAgent(t, newCreatingBackend(), "worker")
	big := strings.Repeat("same opening ", 2000)
	for _, text := range []string{big, big} {
		if turn, err := a.RecordTurn(ctx, Turn{Role: "tool", Content: text, MessageID: "big"}); err != nil || turn.Seq != 1 || turn.OutputRef == "" {
			t.Fatalf("large turn = %+v, %v", turn, err)
		}
		if act, err := a.BeginAction(ctx, "write", ActionIdempotent, text, CallID("big")); err != nil || act.Seq != 1 || act.ArgsRef == "" {
			t.Fatalf("large args = %+v, %v", act, err)
		}
	}
	if _, err := a.RecordTurn(ctx, Turn{Role: "tool", Content: big + "end", MessageID: "big"}); !errors.Is(err, ErrIDConflict) {
		t.Errorf("different ending in a turn = %v", err)
	}
	if _, err := a.BeginAction(ctx, "write", ActionIdempotent, big+"end", CallID("big")); !errors.Is(err, ErrIDConflict) {
		t.Errorf("different ending in args = %v", err)
	}
}

func TestOldMessageIDsAreFoundAfterAResume(t *testing.T) {
	ctx := t.Context()
	b := newCreatingBackend()
	a := resumeAgent(t, b, "worker")
	say := func(a *Agent, i int) Turn {
		t.Helper()
		turn, err := a.RecordTurn(ctx, Turn{Role: "user", Content: fmt.Sprint(i), MessageID: fmt.Sprint("m", i)})
		if err != nil {
			t.Fatal(err)
		}
		return turn
	}
	const n = 2*maxRecentTurns + 50
	for i := 1; i <= n; i++ {
		say(a, i)
	}
	if turn := say(a, 1); turn.Seq != 1 {
		t.Fatalf("repeat in the same process = seq %d", turn.Seq)
	}
	if err := a.Release(ctx); err != nil {
		t.Fatal(err)
	}
	next := resumeAgent(t, b, "worker")
	for _, i := range []int{1, n - maxRecentTurns, n} {
		if turn := say(next, i); turn.Seq != int64(i) {
			t.Errorf("repeat of m%d after a resume = seq %d", i, turn.Seq)
		}
	}
}

// What the previous holder recorded between a deferred resume and the lease
// is known by its ids too.
func TestAcquireLearnsThePreviousHoldersMessageIDs(t *testing.T) {
	ctx := t.Context()
	b := newCreatingBackend()
	old := resumeAgent(t, b, "worker")
	next, err := newAgentClient(t, b).Resume(ctx, ResumeRequest{AgentID: "worker", Deferred: true, NoKeepAlive: true})
	if err != nil {
		t.Fatal(err)
	}
	turn := Turn{Role: "user", Content: "late", MessageID: "late"}
	if _, err := old.RecordTurn(ctx, turn); err != nil {
		t.Fatal(err)
	}
	if err := old.Release(ctx); err != nil {
		t.Fatal(err)
	}
	if err := next.AcquireLease(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := next.RecordTurn(ctx, turn); err != nil || got.Seq != 1 {
		t.Fatalf("repeat after acquire = %+v, %v", got, err)
	}
}

func TestConcurrentEditsOfTheWorkingStateAllLand(t *testing.T) {
	ctx := t.Context()
	a := resumeAgent(t, newCreatingBackend(), "worker")
	var wg sync.WaitGroup
	const n = 20
	for i := range n {
		wg.Go(func() {
			if _, err := a.EditWorkingState(ctx, func(ws WorkingState) (WorkingState, error) {
				ws.Plan = append(ws.Plan, fmt.Sprint(i))
				return ws, nil
			}); err != nil {
				t.Error(err)
			}
			if _, err := a.Milestone(ctx, "m", ""); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if ws := a.WorkingState(); len(ws.Plan) != n || ws.LastMilestone != "m" || ws.Version != 2*n {
		t.Fatalf("working state = %+v", ws)
	}
}

func TestAtAppliesToPointersAndOutputs(t *testing.T) {
	ctx := t.Context()
	a := resumeAgent(t, newCreatingBackend(), "worker")
	ptr := func(sha string) Pointer {
		return Pointer{Name: "wip", Type: PointerGitRef, Fields: map[string]string{"sha": sha}}
	}
	if _, err := a.SetPointer(ctx, ptr("new"), At(Position{})); err != nil {
		t.Fatal(err)
	}
	stale := At(Position{})
	record(t, a, "moved on")
	if _, err := a.SetPointer(ctx, ptr("old"), stale); !errors.Is(err, ErrPositionBehind) {
		t.Errorf("set pointer = %v", err)
	}
	if err := a.RemovePointer(ctx, "wip", stale); !errors.Is(err, ErrPositionBehind) {
		t.Errorf("remove pointer = %v", err)
	}
	if _, err := a.StoreOutput(ctx, Output{Ref: "report", Content: "old"}, stale); !errors.Is(err, ErrPositionBehind) {
		t.Errorf("store output = %v", err)
	}
	if ps, err := a.Pointers(ctx); err != nil || len(ps) != 1 || ps[0].Fields["sha"] != "new" {
		t.Fatalf("pointers = %+v, %v", ps, err)
	}
}

// A crash after the outcome is recorded and before the action ends leaves the
// action open. Settling it again ends it and adds no second turn.
func TestSettlingAgainAfterACrashKeepsTheResultOnce(t *testing.T) {
	ctx := t.Context()
	b := newCreatingBackend()
	a := resumeAgent(t, b, "mailer")
	act, err := a.BeginAction(ctx, "send_email", ActionExternal, "{}")
	if err != nil {
		t.Fatal(err)
	}
	b.failEnd = true
	end := ActionEnd{Status: ActionDone, Result: "sent", Resolution: "found in the sent folder"}
	if _, err := a.Settle(ctx, act.Seq, end); err == nil {
		t.Fatal("the failed end was not reported")
	}
	if got := turnBodies(t, a); got != "1:sent" {
		t.Fatalf("turns after the crash = %q; the result must be there before the action closes", got)
	}
	if open, err := a.PendingActions(ctx); err != nil || len(open) != 1 {
		t.Fatalf("pending after the crash = %+v, %v", open, err)
	}
	b.failEnd = false
	if got, err := a.Settle(ctx, act.Seq, end); err != nil || got.Status != ActionDone {
		t.Fatalf("settled again = %+v, %v", got, err)
	}
	if got := turnBodies(t, a); got != "1:sent" {
		t.Fatalf("turns after settling again = %q", got)
	}
}

func TestAgentErrorsCanBeToldApart(t *testing.T) {
	ctx := t.Context()
	a := resumeAgent(t, newCreatingBackend(), "worker")
	act, err := a.BeginAction(ctx, "read", ActionPure, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.EndAction(ctx, act.Seq, ActionEnd{Status: ActionDone}); err != nil {
		t.Fatal(err)
	}
	_, ended := a.EndAction(ctx, act.Seq, ActionEnd{Status: ActionFailed})
	_, noAction := a.EndAction(ctx, 99, ActionEnd{Status: ActionDone})
	_, noOutput := a.FetchOutput(ctx, "nope")
	_, badRole := a.RecordTurn(ctx, Turn{Role: "robot"})
	for _, tc := range []struct{ got, want error }{{ended, ErrActionEnded}, {noAction, ErrNotFound}, {noOutput, ErrNotFound}, {badRole, ErrInvalidArgument}} {
		if !errors.Is(tc.got, tc.want) {
			t.Errorf("%v is not %v", tc.got, tc.want)
		}
	}
}

// A write can be made though the backend reports that it failed. Its repeat
// finds it, and the next write is accepted from there.
func TestRepeatAfterALostAnswerMovesThePosition(t *testing.T) {
	ctx := t.Context()
	for _, long := range []bool{false, true} { // long: message ids are looked up in the records
		b := newCreatingBackend()
		a := resumeAgent(t, b, "worker")
		if long {
			a.msgFloor = 1
		}
		turn := Turn{Role: "user", Content: "hi", MessageID: "m1"}
		b.loseAnswer = true
		if _, err := a.RecordTurn(ctx, turn); err == nil {
			t.Fatal("the lost answer was not reported")
		}
		b.loseAnswer = false
		if got, err := a.RecordTurn(ctx, turn, At(Position{})); err != nil || got.Seq != 1 {
			t.Fatalf("turn again = %+v, %v", got, err)
		}
		b.loseAnswer = true
		if _, err := a.BeginAction(ctx, "send", ActionExternal, "", CallID("c1"), At(Position{Turns: 1})); err == nil {
			t.Fatal("the lost answer was not reported")
		}
		b.loseAnswer = false
		act, err := a.BeginAction(ctx, "send", ActionExternal, "", CallID("c1"), At(Position{Turns: 1}))
		if err != nil || act.Seq != 1 {
			t.Fatalf("begin again = %+v, %v", act, err)
		}
		if _, err := a.EndAction(ctx, 1, ActionEnd{Status: ActionDone}, At(Position{Turns: 1, Actions: 1})); err != nil {
			t.Fatalf("the next write (long %v) = %v", long, err)
		}
	}
}
