package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Polign/recall"
)

// faultyDB is a polign_db behind a proxy that can fail it.
type faultyDB struct {
	backend recall.Backend
	// status, when not zero, answers every request instead of the database.
	status atomic.Int32
	// dropWrites lets that many writes of vectors through and loses the
	// answer to each.
	dropWrites atomic.Int32
	// hangUp closes every connection without an answer.
	hangUp atomic.Bool
}

func newFaultyDB(t *testing.T) *faultyDB {
	t.Helper()
	target, err := url.Parse(polignServer(t))
	if err != nil {
		t.Fatal(err)
	}
	f := &faultyDB{}
	proxy := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch code := int(f.status.Load()); {
		case f.hangUp.Load():
			panic(http.ErrAbortHandler)
		case code != 0:
			http.Error(w, `{"error":"failed on purpose"}`, code)
		case (r.Method == http.MethodPut || r.Method == http.MethodPost) && strings.Contains(r.URL.Path, "/vectors") && f.dropWrites.Add(-1) >= 0:
			proxy.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		default:
			proxy.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	if f.backend, err = recall.OpenBackend("polign", recall.BackendOptions{URL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *faultyDB) serve(t *testing.T, auth authenticator, keys *keyStore) *httptest.Server {
	t.Helper()
	tenants := newTenantServers(serveConfig{backend: f.backend, registry: recall.DefaultRegistry(), embedder: recall.LexicalEmbedder{}, base: "memories", agents: true})
	t.Cleanup(tenants.releaseAll)
	// Cleanups run last first: the database answers again before the agents
	// are released.
	t.Cleanup(func() { f.status.Store(0); f.hangUp.Store(false); f.dropWrites.Store(0) })
	return newTestServerWith(t, auth, tenants, keys)
}

func TestServeStateAPIDuringAnOutage(t *testing.T) {
	db := newFaultyDB(t)
	srv := db.serve(t, staticAuth{"rcl_a": {Namespace: "acme"}}, nil)
	agent := srv.URL + "/v1/agent/"
	_, body := post(t, agent+"resume", "rcl_a", `{"agent_id":"run-1"}`)
	hold := lease("run-1", epochOf(t, body))
	turn := `{"agent_id":"run-1","role":"user","content":"hi","message_id":"m1"}`

	for _, code := range []int32{408, 429, 500, 502, 503, 504} {
		db.status.Store(code)
		status, body := postWith(t, agent+"record_turn", "rcl_a", turn, hold)
		wantCode(t, fmt.Sprintf("write while the database answers %d", code), status, body, http.StatusServiceUnavailable, "backend_unavailable")
	}
	db.status.Store(0)
	db.hangUp.Store(true)
	for verb, args := range map[string]string{"record_turn": turn, "recent_turns": `{"agent_id":"run-1"}`, "resume": `{"agent_id":"run-2"}`} {
		headers := hold
		if verb == "resume" {
			headers = nil
		}
		status, body := postWith(t, agent+verb, "rcl_a", args, headers)
		if verb == "recent_turns" && status == http.StatusOK {
			continue // nothing recorded yet, so nothing to read
		}
		wantCode(t, verb+" with no database", status, body, http.StatusServiceUnavailable, "backend_unavailable")
	}
	if status, body := post(t, srv.URL+"/mcp", "rcl_a", call(3, "pending_actions", `{"agent_id":"run-1"}`)); status != http.StatusOK || !strings.Contains(body, `"code":"backend_unavailable"`) {
		t.Errorf("over /mcp: %d %s", status, body)
	}
	// The caller's own mistakes are still its own.
	status, body := postWith(t, agent+"record_turn", "rcl_a", `{"agent_id":"run-1","role":"robot","content":"x"}`, hold)
	wantCode(t, "a bad role with no database", status, body, http.StatusBadRequest, "invalid_argument")
	db.hangUp.Store(false)

	// A refusal will not pass by itself.
	db.status.Store(http.StatusForbidden)
	status, body = postWith(t, agent+"record_turn", "rcl_a", turn, hold)
	wantCode(t, "write the database forbids", status, body, http.StatusInternalServerError, "internal")
	db.status.Store(0)

	// It works again, with the same lease, and nothing was written twice.
	status, body = postWith(t, agent+"record_turn", "rcl_a", turn, hold)
	if status != http.StatusOK || !strings.Contains(body, `"seq":1`) {
		t.Fatalf("after the outage: %d %s", status, body)
	}
	status, body = post(t, agent+"resume", "rcl_a", `{"agent_id":"run-3","lease_ttl_seconds":1}`)
	wantCode(t, "a lease the database does not allow", status, body, http.StatusBadRequest, "invalid_argument")
}

// The memory routes say outage the same way, and a caller's own mistake is
// still a 400.
func TestServeMemoryAPIDuringAnOutage(t *testing.T) {
	db := newFaultyDB(t)
	srv := db.serve(t, staticAuth{"rcl_a": {Namespace: "acme"}}, nil)
	fact := `{"subject":"user","predicate":"prefers_editor","value":"helix"}`
	for _, code := range []int32{500, 503} {
		db.status.Store(code)
		status, body := post(t, srv.URL+"/v1/remember", "rcl_a", fact)
		wantCode(t, fmt.Sprintf("remember while the database answers %d", code), status, body, http.StatusServiceUnavailable, "backend_unavailable")
	}
	db.status.Store(0)
	db.hangUp.Store(true)
	status, body := post(t, srv.URL+"/v1/recall", "rcl_a", `{"subject":"user","predicate":"prefers_editor"}`)
	wantCode(t, "recall with no database", status, body, http.StatusServiceUnavailable, "backend_unavailable")
	status, body = post(t, srv.URL+"/mcp", "rcl_a", call(3, "remember", fact))
	if status != http.StatusOK || !strings.Contains(body, `"isError":true`) || !strings.Contains(body, `"code":"backend_unavailable"`) {
		t.Errorf("remember over /mcp: %d %s", status, body)
	}
	db.hangUp.Store(false)

	// A refusal that is not an outage keeps its old code.
	status, body = post(t, srv.URL+"/v1/forget", "rcl_a", `{"subject":"user"}`)
	if status != http.StatusBadRequest || !strings.Contains(body, `"code":"`) || strings.Contains(body, "backend_unavailable") {
		t.Errorf("a refused forget: %d %s", status, body)
	}
	status, body = post(t, srv.URL+"/mcp", "rcl_a", call(4, "forget", `{"subject":"user"}`))
	if !strings.Contains(body, `"isError":true`) || strings.Contains(body, "structuredContent") {
		t.Errorf("a refused forget over /mcp carries a code: %d %s", status, body)
	}

	// After an answer is lost, remembering again writes nothing twice.
	fact = `{"subject":"user","predicate":"prefers_editor","value":"zed"}`
	db.dropWrites.Store(1)
	status, body = post(t, srv.URL+"/v1/remember", "rcl_a", fact)
	wantCode(t, "remember whose answer is lost", status, body, http.StatusServiceUnavailable, "backend_unavailable")
	if db.dropWrites.Load() > 0 {
		t.Fatal("remember wrote nothing, so no answer was lost")
	}
	db.dropWrites.Store(0)
	if status, body = post(t, srv.URL+"/v1/remember", "rcl_a", fact); status != http.StatusOK {
		t.Fatalf("remember again: %d %s", status, body)
	}
	_, body = post(t, srv.URL+"/v1/history", "rcl_a", `{"subject":"user","predicate":"prefers_editor"}`)
	if n := strings.Count(body, `"zed"`); n != 1 {
		t.Fatalf("history after the retry has zed %d times: %s", n, body)
	}
}

// A 503 does not say the write failed. Repeating it with the same id finds
// the one that was made.
func TestServeRetryAfterALostAnswerWritesOnce(t *testing.T) {
	db := newFaultyDB(t)
	srv := db.serve(t, staticAuth{"rcl_a": {Namespace: "acme"}}, nil)
	agent := srv.URL + "/v1/agent/"
	_, body := post(t, agent+"resume", "rcl_a", `{"agent_id":"run-1"}`)
	hold := lease("run-1", epochOf(t, body))
	postWith(t, agent+"record_turn", "rcl_a", `{"agent_id":"run-1","role":"user","content":"first"}`, hold)
	for _, tc := range []struct{ verb, args, want string }{
		{"record_turn", `{"agent_id":"run-1","role":"user","content":"hi","message_id":"m1","at":"1.0.0"}`, `"seq":2`},
		{"begin_action", `{"agent_id":"run-1","tool":"send_email","class":"external","call_id":"c1","at":"2.0.0"}`, `"seq":1`},
		{"end_action", `{"agent_id":"run-1","seq":1,"status":"done","result":"sent","at":"2.1.0"}`, `"status":"done"`},
	} {
		db.dropWrites.Store(1)
		status, body := postWith(t, agent+tc.verb, "rcl_a", tc.args, hold)
		wantCode(t, tc.verb+" whose answer is lost", status, body, http.StatusServiceUnavailable, "backend_unavailable")
		if left := db.dropWrites.Load(); left > 0 {
			t.Fatalf("%s wrote nothing, so no answer was lost", tc.verb)
		}
		db.dropWrites.Store(0)
		for range 2 {
			if status, body = postWith(t, agent+tc.verb, "rcl_a", tc.args, hold); status != http.StatusOK || !strings.Contains(body, tc.want) || !strings.Contains(body, `"position"`) {
				t.Fatalf("%s again: %d %s", tc.verb, status, body)
			}
		}
	}
	_, body = postWith(t, agent+"recent_turns", "rcl_a", `{"agent_id":"run-1"}`, hold)
	if strings.Count(body, `"seq":`) != 2 || !strings.Contains(body, `"position":{"turns":2,"actions":1,"state":0}`) {
		t.Fatalf("after the retries: %s", body)
	}
}

// A key that cannot be checked is not a bad key, and one that cannot be read
// is not a missing key.
func TestServeKeysDuringAnOutage(t *testing.T) {
	db := newFaultyDB(t)
	keys := newKeyStore(db.backend, "memories", 0)
	admin, _, err := keys.create(t.Context(), "", "", "", "admin", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	user, rec, err := keys.create(t.Context(), "acme", "", "", "user", false, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	srv := db.serve(t, authChain{staticAuth{"rcl_root": {Admin: true}}, keys}, keys)
	del := func(key string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodDelete, srv.URL+"/v1/keys/"+rec.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode, readAll(t, resp)
	}

	db.hangUp.Store(true)
	for _, key := range []string{user, admin} {
		status, body := post(t, srv.URL+"/v1/agent/resume", key, `{"agent_id":"run-1"}`)
		wantCode(t, "a good key that cannot be checked", status, body, http.StatusServiceUnavailable, "backend_unavailable")
		if strings.Contains(body, "127.0.0.1") {
			t.Errorf("a caller with no identity yet is told where the database is: %s", body)
		}
	}
	status, body := post(t, srv.URL+"/v1/agent/resume", "not-a-key", `{"agent_id":"run-1"}`)
	wantCode(t, "what cannot be a key", status, body, http.StatusUnauthorized, "unauthenticated")
	status, body = del("rcl_root")
	wantCode(t, "revoke with no database", status, body, http.StatusServiceUnavailable, "backend_unavailable")
	status, body = post(t, srv.URL+"/v1/keys", "rcl_root", `{"namespace":"acme"}`)
	wantCode(t, "create with no database", status, body, http.StatusServiceUnavailable, "backend_unavailable")
	db.hangUp.Store(false)

	if status, body = post(t, srv.URL+"/v1/agent/resume", user, `{"agent_id":"run-1"}`); status != http.StatusOK {
		t.Fatalf("the key after the outage: %d %s", status, body)
	}
	if status, body = del("rcl_root"); status != http.StatusNoContent {
		t.Fatalf("revoke after the outage: %d %s", status, body)
	}
	status, body = post(t, srv.URL+"/v1/agent/resume", user, `{"agent_id":"run-1"}`)
	wantCode(t, "the revoked key", status, body, http.StatusUnauthorized, "unauthenticated")
}

func TestRemoteEmbedderOutages(t *testing.T) {
	for code, want := range map[int]bool{429: true, 500: true, 503: true, 400: false, 401: false, 501: false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "<html>a proxy's page</html>", code)
		}))
		_, err := newRemoteEmbedder(srv.URL, 0).Embed(t.Context(), "x")
		srv.Close()
		if err == nil || recall.Unavailable(nil, err) != want {
			t.Errorf("status %d: %v, unavailable want %v", code, err, want)
		}
	}
	var down *unavailableError
	if status, code := dependencyError(errors.New("broken")); status != 500 || code != "internal" || errors.As(errors.New("broken"), &down) {
		t.Errorf("a fault = %d %s", status, code)
	}
}
