package engine

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// What an operator needs outside the agent's own process: which agents have
// records, which of their tool calls are open, and a way to close one that
// only a person can confirm.

// maxAgentsListed bounds one listing of agents.
const maxAgentsListed = 1000

// AgentSummary is one agent as its records show it, read without its lease.
type AgentSummary struct {
	AgentID string `json:"agent_id"`
	// Goal, Progress and LastMilestone come from the working state, and are
	// empty for an agent that has not written one.
	Goal          string `json:"goal,omitempty"`
	Progress      string `json:"progress,omitempty"`
	LastMilestone string `json:"last_milestone,omitempty"`
	// StateVersion is the working state's version; zero when there is none.
	StateVersion int64     `json:"state_version,omitempty"`
	UpdatedAt    time.Time `json:"updated_at,omitzero"`
	// Open are the tool calls begun and not ended, or ended unknown, oldest
	// first.
	Open []Action `json:"open,omitempty"`
}

// AgentList is the agents found in one collection.
type AgentList struct {
	Collection string         `json:"collection"`
	Agents     []AgentSummary `json:"agents"`
	// Truncated means the collection holds more than one listing reads, so
	// some agents or open calls are missing.
	Truncated bool `json:"truncated,omitempty"`
}

// Agents lists the agents with records in collection: each one that has
// written a working state or has an open tool call. An agent that has only
// recorded turns is not listed; Resume it by id to read it. An empty
// collection means the memory collection's name with "_agents" appended, as
// in Resume. It reads only and takes no lease.
func (c *Client) Agents(ctx context.Context, collection string) (AgentList, error) {
	if ctx == nil {
		return AgentList{}, fmt.Errorf("recall: context must not be nil")
	}
	collection = strings.TrimSpace(collection)
	if collection == "" {
		collection = c.collection + "_agents"
	}
	out := AgentList{Collection: collection}
	byID := map[string]*AgentSummary{}
	summary := func(r StoredVector) *AgentSummary {
		id, _ := r.Metadata["recall_agent"].(string)
		if id == "" {
			return nil
		}
		if byID[id] == nil {
			byID[id] = &AgentSummary{AgentID: id}
		}
		return byID[id]
	}
	list := func(filter map[string]any) ([]StoredVector, error) {
		rows, total, err := c.backend.List(ctx, collection, filter, maxAgentsListed)
		if err != nil && isMissingCollection(err) {
			return nil, nil
		}
		if total > len(rows) {
			out.Truncated = true
		}
		return rows, err
	}

	heads, err := list(map[string]any{"record": recWorkingHead})
	if err != nil {
		return AgentList{}, err
	}
	for _, r := range heads {
		s := summary(r)
		if s == nil {
			continue
		}
		var ws WorkingState
		if err := decodeBody(r, &ws); err != nil {
			return AgentList{}, err
		}
		s.Goal, s.Progress, s.LastMilestone = ws.Goal, ws.Progress, ws.LastMilestone
		s.StateVersion, s.UpdatedAt = ws.Version, ws.UpdatedAt
	}
	for _, st := range []ActionStatus{ActionStarted, ActionUnknown} {
		rows, err := list(map[string]any{"record": recAction, "status": string(st)})
		if err != nil {
			return AgentList{}, err
		}
		for _, r := range rows {
			s := summary(r)
			if s == nil {
				continue
			}
			var act Action
			if err := decodeBody(r, &act); err != nil {
				return AgentList{}, err
			}
			// As in PendingActions: the listing can lag the record.
			if act.Status.open() {
				s.Open = append(s.Open, act)
			}
		}
	}
	for _, s := range byID {
		sort.Slice(s.Open, func(i, j int) bool { return s.Open[i].Seq < s.Open[j].Seq })
		out.Agents = append(out.Agents, *s)
	}
	sort.Slice(out.Agents, func(i, j int) bool { return out.Agents[i].AgentID < out.Agents[j].AgentID })
	return out, nil
}

// Settle closes an open action with an outcome learned outside the agent's
// run: a person checked whether the email went out, or a resolver looked the
// charge up. It is EndAction, plus the tool turn Reconcile writes for a done
// or failed outcome, so the model reads what happened in its history and
// does not make the call again. The action must be open, and end must be
// done, failed or abandoned.
//
// The turn moves the agent's position. A process restored from before the
// settle is then told its records moved on, and reads the outcome when it
// catches up.
func (a *Agent) Settle(ctx context.Context, seq int64, end ActionEnd) (Action, error) {
	if end.Status == ActionUnknown || !validEnds[end.Status] {
		return Action{}, fmt.Errorf(`recall: an action is settled "done", "failed" or "abandoned", got %q`, end.Status)
	}
	a.mu.Lock()
	err := a.writable(ctx)
	var act Action
	if err == nil {
		act, err = a.action(ctx, seq)
	}
	a.mu.Unlock()
	if err != nil {
		return Action{}, err
	}
	if !act.Status.open() {
		return Action{}, fmt.Errorf("recall: action %d (%s) already ended %s", seq, act.Tool, act.Status)
	}
	closed, err := a.EndAction(ctx, seq, end)
	if err != nil {
		return Action{}, err
	}
	if err := a.recordSettled(ctx, closed); err != nil {
		return Action{}, err
	}
	return closed, nil
}
