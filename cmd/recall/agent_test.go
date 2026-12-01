package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"strings"
	"testing"

	"github.com/Polign/recall"
)

// runAgent runs "recall agent ..." against the test server, with nothing
// taken from the caller's environment or saved setup.
func runAgent(t *testing.T, url string, args ...string) (string, error) {
	t.Helper()
	for _, k := range []string{"RECALL_BACKEND", "RECALL_BACKEND_URL", "RECALL_BACKEND_KEY", "RECALL_COLLECTION", "RECALL_EMBED_MODEL", "RECALL_EMBED_URL", "RECALL_PREDICATES", "POLIGN_URL", "POLIGN_API_KEY"} {
		t.Setenv(k, "")
	}
	global := addDatabaseFlags(flag.NewFlagSet("recall", flag.ContinueOnError))
	var out bytes.Buffer
	err := cmdAgent(global, append(args, "-backend", "polign", "-url", url, "-collection", "memory", "-config-dir", t.TempDir()), &out)
	return out.String(), err
}

func TestAgentCommandListsShowsAndSettles(t *testing.T) {
	url := polignServer(t)

	if out, err := runAgent(t, url, "list"); err != nil || !strings.Contains(out, "No agents in memory_agents.") {
		t.Fatalf("empty list = %q, %v", out, err)
	}

	s := newAgentMCP(t, url)
	mustTool(t, s, "agent_resume", map[string]any{"agent_id": "mailer"})
	mustTool(t, s, "update_working_state", map[string]any{"agent_id": "mailer", "goal": "tell every customer their car is ready"})
	mustTool(t, s, "record_turn", map[string]any{"agent_id": "mailer", "role": "user", "content": "Tell Maria."})
	act := mustTool(t, s, "begin_action", map[string]any{"agent_id": "mailer", "tool": "send_email", "class": "external", "args": `{"to":"maria"}`, "call_id": "c1"})
	if act["seq"].(float64) != 1 {
		t.Fatalf("begin = %v", act)
	}

	out, err := runAgent(t, url, "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"AGENT", "mailer", "v1", "tell every customer their car is ready"} {
		if !strings.Contains(out, want) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}

	// show reads while the agent is held, and takes nothing from it.
	out, err = runAgent(t, url, "show", "mailer")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"position: 1.1.1", "goal: tell every customer", "open calls: 1", "#1 send_email (external), started", "call id: c1", `args: {"to":"maria"}`, "recall agent settle mailer"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}
	if out, err = runAgent(t, url, "show", "mailer", "-briefing"); err != nil || !strings.Contains(out, "## Unfinished actions") {
		t.Fatalf("briefing = %q, %v", out, err)
	}
	if out, err = runAgent(t, url, "show", "nobody"); err != nil || !strings.Contains(out, "has no records") {
		t.Fatalf("show of an unknown agent = %q, %v", out, err)
	}

	// The agent is still running: a settle is refused and names the holder.
	if _, err = runAgent(t, url, "settle", "mailer", "1", "-status", "done"); err == nil || !strings.Contains(err.Error(), "is running") {
		t.Fatalf("settle while held = %v", err)
	}
	mustTool(t, s, "agent_release", map[string]any{"agent_id": "mailer"})

	for _, bad := range [][]string{
		{"settle", "mailer", "1"},
		{"settle", "mailer", "1", "-status", "unknown"},
		{"settle", "mailer", "1", "-status", "done", "-error", "x"},
		{"settle", "mailer", "one", "-status", "done"},
		{"settle", "mailer", "7", "-status", "done"},
	} {
		if _, err := runAgent(t, url, bad...); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	out, err = runAgent(t, url, "settle", "mailer", "#1", "-status", "done", "-result", "sent 14:02", "-note", "found in the sent folder", "-json")
	if err != nil {
		t.Fatal(err)
	}
	var closed recall.Action
	if err := json.Unmarshal([]byte(out), &closed); err != nil || closed.Status != recall.ActionDone || closed.Result != "sent 14:02" || closed.Resolution != "settled by an operator: found in the sent folder" {
		t.Fatalf("settled = %s, %v", out, err)
	}
	if _, err = runAgent(t, url, "settle", "mailer", "1", "-status", "failed"); err == nil || !strings.Contains(err.Error(), "already ended done") {
		t.Fatalf("second settle = %v", err)
	}

	if out, err = runAgent(t, url, "show", "mailer"); err != nil || !strings.Contains(out, "open calls: none") || !strings.Contains(out, "position: 2.1.1") {
		t.Fatalf("show after settle = %q, %v", out, err)
	}
	// The settle released the lease: the agent's next process starts at once,
	// with the outcome in its briefing and nothing to settle.
	next := newAgentMCP(t, url)
	rc := mustTool(t, next, "agent_resume", map[string]any{"agent_id": "mailer"})
	briefing, _ := rc["briefing"].(string)
	if rc["pending_actions"] != nil || !strings.Contains(briefing, "settled by an operator: found in the sent folder") || !strings.Contains(briefing, "sent 14:02") {
		t.Fatalf("resume after settle = %v", rc)
	}
}
