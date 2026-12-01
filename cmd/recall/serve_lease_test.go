package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Polign/recall"
)

// newIdleServer is newStateServer with the idle release on, and the tenants
// so a test can run the release as if time had passed.
func newIdleServer(t *testing.T, auth authenticator, idle time.Duration) (*httptest.Server, *tenantServers) {
	t.Helper()
	backend, err := recall.OpenBackend("polign", recall.BackendOptions{URL: polignServer(t)})
	if err != nil {
		t.Fatal(err)
	}
	tenants := newTenantServers(serveConfig{backend: backend, registry: recall.DefaultRegistry(), embedder: recall.LexicalEmbedder{}, base: "memories", agents: true, agentIdle: idle})
	t.Cleanup(tenants.releaseAll)
	return newTestServerWith(t, auth, tenants, nil), tenants
}

func runtimeOf(t *testing.T, tenants *tenantServers, ns string) *agentRuntime {
	t.Helper()
	s, err := tenants.get(ns)
	if err != nil {
		t.Fatal(err)
	}
	return s.agents
}

func wantCode(t *testing.T, what string, status int, body string, wantStatus int, code string) {
	t.Helper()
	if status != wantStatus || (code != "" && !strings.Contains(body, `"code":"`+code+`"`)) {
		t.Errorf("%s: %d %s; want %d %s", what, status, body, wantStatus, code)
	}
}

func lease(id string, epoch uint64) map[string]string {
	return map[string]string{"If-Lease": id + ":" + jsonUint(epoch)}
}

// A plain caller that crashed, with its epoch, does not keep its agent. The
// server renews the lease, so only the missing calls show it is gone.
func TestServeReleasesACrashedCallersAgent(t *testing.T) {
	srv, _ := newIdleServer(t, staticAuth{"rcl_a": {Namespace: "acme"}}, 4*time.Second)
	agent := srv.URL + "/v1/agent/"
	status, body := post(t, agent+"resume", "rcl_a", `{"agent_id":"run-1"}`)
	wantCode(t, "resume", status, body, http.StatusOK, "")
	if !strings.Contains(body, `"idle_seconds":4`) {
		t.Errorf("resume does not say how long the caller may be quiet: %s", body)
	}
	old := epochOf(t, body)

	// The next process keeps trying, and reads meanwhile. Neither is the
	// holder calling, so neither keeps the agent held.
	deadline := time.Now().Add(20 * time.Second)
	for {
		status, body = post(t, agent+"resume", "rcl_a", `{"agent_id":"run-1"}`)
		if status == http.StatusOK {
			break
		}
		wantCode(t, "resume while held", status, body, http.StatusConflict, "already_resumed")
		post(t, agent+"recent_turns", "rcl_a", `{"agent_id":"run-1"}`)
		if time.Now().After(deadline) {
			t.Fatal("the crashed caller's agent was never released")
		}
		time.Sleep(200 * time.Millisecond)
	}
	if epochOf(t, body) == old {
		t.Error("the new holder was given the old epoch")
	}
	status, body = postWith(t, agent+"record_turn", "rcl_a", `{"agent_id":"run-1","role":"user","content":"late"}`, lease("run-1", old))
	wantCode(t, "the crashed caller's late write", status, body, http.StatusConflict, "lease_lost")
}

// A deferred agent has no holder and no epoch. Its reader keeps it.
func TestServeReadsKeepADeferredAgent(t *testing.T) {
	srv, tenants := newIdleServer(t, staticAuth{"rcl_a": {Namespace: "acme"}}, time.Hour)
	agent := srv.URL + "/v1/agent/"
	post(t, agent+"resume", "rcl_a", `{"agent_id":"run-1","defer_lease":true}`)
	before := time.Now()
	if status, body := post(t, agent+"recent_turns", "rcl_a", `{"agent_id":"run-1"}`); status != http.StatusOK {
		t.Fatalf("read: %d %s", status, body)
	}
	runtimeOf(t, tenants, "acme").releaseIdle(before)
	if status, body := post(t, agent+"recent_turns", "rcl_a", `{"agent_id":"run-1"}`); status != http.StatusOK {
		t.Fatalf("read of an agent still being read: %d %s", status, body)
	}
}

func TestServeRenewKeepsAnAgentDuringALongTool(t *testing.T) {
	srv, tenants := newIdleServer(t, staticAuth{"rcl_a": {Namespace: "acme"}}, time.Hour)
	agent := srv.URL + "/v1/agent/"
	_, body := post(t, agent+"resume", "rcl_a", `{"agent_id":"run-1"}`)
	hold := lease("run-1", epochOf(t, body))
	rt := runtimeOf(t, tenants, "acme")
	before := time.Now()

	status, body := post(t, agent+"renew", "rcl_a", `{"agent_id":"run-1"}`)
	wantCode(t, "renew with no epoch", status, body, http.StatusBadRequest, "invalid_argument")
	rt.mu.Lock()
	kept := rt.lastUsed["run-1"].After(before)
	rt.mu.Unlock()
	if kept {
		t.Error("a refused renew counted as the holder calling")
	}
	status, body = postWith(t, agent+"renew", "rcl_a", `{"agent_id":"run-1"}`, hold)
	if status != http.StatusOK || !strings.Contains(body, `"renewed":true`) || !strings.Contains(body, `"idle_seconds":3600`) {
		t.Fatalf("renew: %d %s", status, body)
	}
	rt.releaseIdle(before)
	if status, body = postWith(t, agent+"record_turn", "rcl_a", `{"agent_id":"run-1","role":"tool","content":"ok"}`, hold); status != http.StatusOK {
		t.Fatalf("write after renew: %d %s", status, body)
	}
	rt.releaseIdle(time.Now().Add(time.Minute))
	status, body = postWith(t, agent+"renew", "rcl_a", `{"agent_id":"run-1"}`, hold)
	wantCode(t, "renew after the release", status, body, http.StatusConflict, "not_resumed")
}

// agent_acquire hands out the epoch of a deferred agent once. It used to give
// anyone the holder's epoch, and abandon the holder's running actions.
func TestServeAcquireDoesNotGiveAwayTheLease(t *testing.T) {
	srv := newStateServer(t, staticAuth{"rcl_a": {Namespace: "acme"}})
	agent := srv.URL + "/v1/agent/"
	_, body := post(t, agent+"resume", "rcl_a", `{"agent_id":"run-1"}`)
	epoch := epochOf(t, body)
	hold := lease("run-1", epoch)
	if status, body := postWith(t, agent+"begin_action", "rcl_a", `{"agent_id":"run-1","tool":"slow_read","class":"pure"}`, hold); status != http.StatusOK {
		t.Fatalf("begin: %d %s", status, body)
	}
	status, body := post(t, agent+"acquire", "rcl_a", `{"agent_id":"run-1"}`)
	wantCode(t, "acquire by another caller", status, body, http.StatusConflict, "already_resumed")
	if out, isErr := rpc(t, srv, "rcl_a", "agent_acquire", `{"agent_id":"run-1"}`); !isErr || !strings.Contains(out, "already_resumed") {
		t.Errorf("acquire over /mcp: %v %s", isErr, out)
	}
	if status, body = postWith(t, agent+"acquire", "rcl_a", `{"agent_id":"run-1"}`, hold); status != http.StatusOK || epochOf(t, body) != epoch {
		t.Errorf("acquire by the holder: %d %s", status, body)
	}
	if status, body = postWith(t, agent+"end_action", "rcl_a", `{"agent_id":"run-1","seq":1,"status":"done"}`, hold); status != http.StatusOK {
		t.Errorf("the running action was settled under its caller: %d %s", status, body)
	}

	// Of many callers completing one deferred resume, one gets the epoch.
	if status, body = post(t, agent+"resume", "rcl_a", `{"agent_id":"run-2","defer_lease":true}`); status != http.StatusOK {
		t.Fatalf("deferred resume: %d %s", status, body)
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	won := 0
	for range 8 {
		wg.Go(func() {
			status, _ := post(t, agent+"acquire", "rcl_a", `{"agent_id":"run-2"}`)
			mu.Lock()
			defer mu.Unlock()
			if status == http.StatusOK {
				won++
			} else if status != http.StatusConflict {
				t.Errorf("acquire: %d", status)
			}
		})
	}
	wg.Wait()
	if won != 1 {
		t.Errorf("%d callers were given the lease, want 1", won)
	}
}

// A bound caller that still sends the epoch it was first given, as the Python
// client does, is resumed in place, and the action it is running is left
// alone. A server restart takes the same path with a new runtime.
func TestServeInPlaceResumeLeavesRunningActions(t *testing.T) {
	auth := staticAuth{"rcl_pod": {Namespace: "agents:run-1", Agent: "run-1", Session: "pod-a"}}
	backend, err := recall.OpenBackend("polign", recall.BackendOptions{URL: polignServer(t)})
	if err != nil {
		t.Fatal(err)
	}
	start := func() (*httptest.Server, *tenantServers) {
		tenants := newTenantServers(serveConfig{backend: backend, registry: recall.DefaultRegistry(), embedder: recall.LexicalEmbedder{}, base: "memories", agents: true, agentIdle: time.Hour})
		t.Cleanup(tenants.releaseAll)
		return newTestServerWith(t, auth, tenants, nil), tenants
	}
	srv, tenants := start()
	_, body := post(t, srv.URL+"/v1/agent/resume", "rcl_pod", `{"agent_id":"run-1"}`)
	if strings.Contains(body, "idle_seconds") {
		t.Errorf("a bound caller has nothing to renew: %s", body)
	}
	hold := lease("run-1", epochOf(t, body))
	for _, seq := range []string{"1", "2"} {
		if status, body := postWith(t, srv.URL+"/v1/agent/begin_action", "rcl_pod", `{"agent_id":"run-1","tool":"slow_read","class":"pure"}`, hold); status != http.StatusOK {
			t.Fatalf("begin %s: %d %s", seq, status, body)
		}
		if seq == "1" {
			runtimeOf(t, tenants, "agents:run-1").releaseIdle(time.Now().Add(time.Minute))
		} else {
			tenants.releaseAll()
			srv, _ = start()
		}
		status, body := postWith(t, srv.URL+"/v1/agent/end_action", "rcl_pod", `{"agent_id":"run-1","seq":`+seq+`,"status":"done","result":"ok"}`, hold)
		if status != http.StatusOK || !strings.Contains(body, `"status":"done"`) {
			t.Fatalf("end %s after the agent was let go: %d %s", seq, status, body)
		}
	}
}

func TestServeSubstrateWritesCarryAPositionEverywhere(t *testing.T) {
	srv := newStateServer(t, staticAuth{"rcl_actor": {Namespace: "ate:a1", Agent: "a1", Substrate: true}})
	agent := srv.URL + "/v1/agent/"
	writes := map[string]string{
		"record_turn":    `{"agent_id":"a1","role":"user","content":"x"}`,
		"set_pointer":    `{"agent_id":"a1","name":"wip","type":"git_ref","fields":{"sha":"new"}}`,
		"remove_pointer": `{"agent_id":"a1","name":"wip"}`,
		"store_output":   `{"agent_id":"a1","content":"x"}`,
	}
	for tool, args := range writes {
		status, body := post(t, agent+tool, "rcl_actor", args)
		wantCode(t, tool+" with no position", status, body, http.StatusBadRequest, "invalid_argument")
		if out, isErr := rpc(t, srv, "rcl_actor", tool, args); !isErr || !strings.HasPrefix(out, "invalid_argument") {
			t.Errorf("/mcp %s with no position: %v %s", tool, isErr, out)
		}
	}
	at := map[string]string{"If-Position": "0.0.0"}
	for _, tool := range []string{"set_pointer", "record_turn"} {
		if status, body := postWith(t, agent+tool, "rcl_actor", writes[tool], at); status != http.StatusOK {
			t.Fatalf("%s at the records' position: %d %s", tool, status, body)
		}
	}
	for _, tool := range []string{"set_pointer", "remove_pointer", "store_output"} {
		status, body := postWith(t, agent+tool, "rcl_actor", writes[tool], at)
		wantCode(t, tool+" from before the turn", status, body, http.StatusConflict, "position_behind")
	}
}

func TestServeStateAPIErrorsAndAnswers(t *testing.T) {
	srv := newStateServer(t, staticAuth{"rcl_a": {Namespace: "acme"}})
	agent := srv.URL + "/v1/agent/"
	_, body := post(t, agent+"resume", "rcl_a", `{"agent_id":"run-1"}`)
	hold := lease("run-1", epochOf(t, body))
	do := func(verb, args string) (int, string) { return postWith(t, agent+verb, "rcl_a", args, hold) }
	do("begin_action", `{"agent_id":"run-1","tool":"lookup","class":"pure","call_id":"call_0"}`)
	do("end_action", `{"agent_id":"run-1","seq":1,"status":"done"}`)
	do("record_turn", `{"agent_id":"run-1","role":"user","content":"first","message_id":"m1"}`)

	for _, tc := range []struct {
		verb, args string
		status     int
		code       string
	}{
		{"begin_action", `{"agent_id":"run-1","tool":"send_email","class":"external","call_id":"call_0"}`, 409, "id_conflict"},
		{"record_turn", `{"agent_id":"run-1","role":"user","content":"other","message_id":"m1"}`, 409, "id_conflict"},
		{"end_action", `{"agent_id":"run-1","seq":1,"status":"failed"}`, 409, "action_conflict"},
		{"end_action", `{"agent_id":"run-1","seq":99,"status":"done"}`, 404, "not_found"},
		{"fetch_output", `{"agent_id":"run-1","ref":"nope"}`, 404, "not_found"},
		{"record_turn", `{"agent_id":"run-1","role":"robot","content":"x"}`, 400, "invalid_argument"},
		{"record_turn", `{"agent_id":"run-1","role":"user","content":"x","mesage_id":"m2"}`, 400, "invalid_argument"},
		{"record_turn", `{"agent_id":"run-1","role":"user"}`, 400, "invalid_argument"},
		{"record_turn", `{"agent_id":"run-1","role":"user","content":7}`, 400, "invalid_argument"},
		{"update_working_state", `{"agent_id":"run-1","plan":"not a list"}`, 400, "invalid_argument"},
		{"resume", `{"agent_id":"bad id"}`, 400, "invalid_argument"},
	} {
		status, body := do(tc.verb, tc.args)
		if tc.verb == "resume" {
			status, body = post(t, agent+tc.verb, "rcl_a", tc.args)
		}
		wantCode(t, tc.verb+" "+tc.args, status, body, tc.status, tc.code)
	}

	for verb, field := range map[string]string{"recent_turns": "turns", "list_pointers": "pointers", "pending_actions": "actions", "working_state_history": "states"} {
		status, body := do(verb, `{"agent_id":"run-1"}`)
		var got map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &got); err != nil || status != http.StatusOK || !strings.HasPrefix(string(got[field]), "[") || len(got["position"]) == 0 {
			t.Errorf("%s: %d %s; want %s and position", verb, status, body, field)
		}
	}

	// Over MCP the code and the positions are data, not only text.
	status, body := post(t, srv.URL+"/mcp", "rcl_a", call(9, "record_turn", `{"agent_id":"run-1","role":"user","content":"x","at":"0.0.0"}`))
	var resp struct {
		Result struct {
			IsError           bool `json:"isError"`
			StructuredContent struct {
				Error        struct{ Code, Message string }
				Position, At recall.Position
			} `json:"structuredContent"`
		}
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil || status != http.StatusOK {
		t.Fatalf("mcp: %v %d %s", err, status, body)
	}
	sc := resp.Result.StructuredContent
	if !resp.Result.IsError || sc.Error.Code != "position_behind" || sc.Error.Message == "" || sc.Position != (recall.Position{Turns: 1, Actions: 1}) || sc.At != (recall.Position{}) {
		t.Fatalf("mcp error = %s", body)
	}
}

func TestServeConcurrentWorkingStateUpdatesBothLand(t *testing.T) {
	srv := newStateServer(t, staticAuth{"rcl_a": {Namespace: "acme"}})
	agent := srv.URL + "/v1/agent/"
	for i := range 10 {
		id := "run-" + jsonUint(uint64(i))
		_, body := post(t, agent+"resume", "rcl_a", `{"agent_id":"`+id+`"}`)
		hold := lease(id, epochOf(t, body))
		var wg sync.WaitGroup
		for _, field := range []string{"goal", "progress", "focus", "notes"} {
			wg.Go(func() {
				postWith(t, agent+"update_working_state", "rcl_a", `{"agent_id":"`+id+`","`+field+`":"set-`+field+`"}`, hold)
			})
		}
		wg.Wait()
		_, body = post(t, agent+"context", "rcl_a", `{"agent_id":"`+id+`"}`)
		for _, field := range []string{"goal", "progress", "focus", "notes"} {
			if !strings.Contains(body, `"set-`+field+`"`) {
				t.Errorf("%s: %s was lost: %s", id, field, body)
			}
		}
	}
}
