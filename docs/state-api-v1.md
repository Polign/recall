# Recall State API, version 1

Recall keeps two things for an agent. **Memory** is what the agent knows: statements about the world, folded into current beliefs, with the record of how they changed. The [Memory API](memory-api-v1.md) is that contract. **State** is where the agent is: one record set per `agent_id`, fenced by a lease so that one process acts for the agent at a time, holding its working state, its turns, its stored outputs, pointers to its work, and the actions it began. This document is the State API contract: the operations, what each carries, how the lease works across transports, and what a backend has to provide.

Before Recall 0.24.0 this contract was section 6 of the Memory API document, under the name Resume API. The tools, their arguments and the records they write are unchanged; the name and the HTTP transport (section 4) are new in 0.24.0.

The MCP tool definitions served by `recall mcp -agent` and `recall serve` are the authoritative form. The tables in this document are checked against them, and against the HTTP routes, by a test in `cmd/recall`, so a tool cannot change without this document changing.

Status: **Beta**. The tools and arguments here may change in a minor release, listed in the changelog as a breaking change with a migration note; the records they write are stable. See [STABILITY.md](../STABILITY.md).

## 1. The model in one paragraph

An agent's state is a set of records under its `agent_id`. The **working state** is the agent's note to its next instance: goal, plan, progress, focus, decisions, open questions, notes. Each update supersedes it whole and the earlier versions are kept. **Turns** are the messages of the run, appended verbatim. **Outputs** are large tool results stored whole, referenced from turns instead of carried in context. **Pointers** are named references to where the work lives: a git ref, an object, an environment, an external id, a process. **Actions** are one record per tool call that touches the world, begun before the call and ended after it, so a crash between the two is visible. Reading the set back is a **resume**: the server rebuilds the context the agent should start from, within a token budget, and renders it as a briefing for the model. A **lease** on the `agent_id` makes writes safe: one holder at a time, each grant with an epoch that only grows, and a write under an older epoch refused.

## 2. Tools

Gated: the tools are served when the backend has leases (section 6) and the server has the agent tools on, which is the default for `recall serve` and `-agent` for `recall mcp`. A client checks for `agent_resume` in the tool list (`agent_enabled` in Python) before relying on them. Over HTTP a server without them answers `501 unsupported`.

| Tool | HTTP verb | Required arguments | Read-only |
| --- | --- | --- | --- |
| agent_resume | resume | agent_id | no |
| agent_acquire | acquire | agent_id | no |
| agent_renew | renew | agent_id | no |
| agent_release | release | agent_id | no |
| update_working_state | update_working_state | agent_id | no |
| agent_milestone | milestone | agent_id, name | no |
| record_turn | record_turn | agent_id, role, content | no |
| recent_turns | recent_turns | agent_id | yes |
| store_output | store_output | agent_id, content | no |
| fetch_output | fetch_output | agent_id, ref | yes |
| set_pointer | set_pointer | agent_id, name, type, fields | no |
| remove_pointer | remove_pointer | agent_id, name | no |
| list_pointers | list_pointers | agent_id | yes |
| working_state_history | working_state_history | agent_id | yes |
| begin_action | begin_action | agent_id, tool, class | no |
| end_action | end_action | agent_id, seq, status | no |
| pending_actions | pending_actions | agent_id | yes |
| agent_context | context | agent_id | yes |
| agent_since | since | agent_id, at | yes |

The HTTP verb is the path under `/v1/agent/` (section 4). The tool names are the MCP names and do not change; the verbs drop the `agent_` prefix where there is one.

Semantics: `agent_resume` takes the agent's lease and rebuilds its context (working state, pointers, relevant memories, recent turns, unfinished actions) within a token budget. It is also how an agent starts for the first time; `fresh` is then true. Its answer carries `epoch`, the lease epoch (section 3). Writes fail while the lease is not held. With `defer_lease`, `agent_resume` returns the context at once without the lease, even while a crashed process's lease is live; writes then fail with `lease_not_held` until `agent_acquire` succeeds, which returns the epoch. Once `agent_acquire` has taken the lease, only its holder is answered again. `agent_renew` says the holder is still working (section 3). `agent_release` hands the lease over at once, so the next process need not wait out the TTL. `agent_id` is 1 to 128 characters from letters, digits, `.`, `_`, `-`.

Actions: a harness calls `begin_action` before each tool call that touches the world and `end_action` after it. `class` is `pure` (reads only), `idempotent` (repeating with the returned `key` does nothing more) or `external` (could happen twice). A crash between the two leaves the action open. On resume, open pure actions are closed as `abandoned`, open external actions are marked `unknown`, and open idempotent actions wait to be run again with the same key; every action still open is listed in `pending_actions` and at the top of the briefing until `end_action` closes it. Repeating `end_action` with the outcome already recorded returns the action; a different outcome is an error, since the first one stands. `agent_context` rebuilds the briefing after a harness has settled them. A person can close one from a terminal with `recall agent settle`, which also records the outcome as a tool turn. Recall never runs a tool itself. `begin_action` with `call_id`, the harness's id for the tool call, returns the action already begun under that id, in whatever status it is, instead of beginning another: a harness restored from an earlier snapshot sees `done` and skips the call. `record_turn` with a `message_id` already recorded returns the recorded turn and writes nothing.

**Ids must be unique for the agent.** A repeat is answered from the record only when it is the same: the same `tool`, `class` and `args` for a `call_id`, the same `role`, `name` and `content` for a `message_id`. An id used for anything else is refused with `id_conflict`, and nothing is written. Do not take the recorded result for the new call; give it an id of its own. An id reused with the very same content cannot be told from a retry, so a harness whose model numbers its calls from zero each turn has to make the ids unique itself.

Lists are objects, with the list under a name: `recent_turns` answers `{"turns": [...]}`, `list_pointers` `{"pointers": [...]}`, `pending_actions` `{"actions": [...]}` and `working_state_history` `{"states": [...]}`. Each also has `position`, and fields may be added.

Argument conventions are the Memory API's: instants are RFC 3339 strings, and unknown arguments, and calls without a required one, are rejected (over HTTP, `epoch` is the one field this document adds, section 4). `at` is a position (section 3.1).

## 3. The lease

Every agent has one lease, named by its `agent_id`, in the backend. Taking it returns an **epoch**, a number that only grows: each grant is a higher epoch than the last, and a holder presenting an old one has been superseded. Renewal may advance the epoch too; what a caller holds is the epoch the server issued to it, and the server keeps that association for as long as it holds the agent. On a backend with the Fence capability (section 6) the backend checks the holder's epoch on every write, so a process that stalled past its lease is refused even when its own clock says the lease is fresh; elsewhere the client checks it before each write.

Who holds the lease depends on the transport:

- **In process** (Go, Python over stdio, MCP over stdio): the `Agent` holds it, renews it in the background, and releases it on `Release`, on `agent_release`, or when the session ends. Nothing is carried per call.
- **HTTP** (`recall serve`, both `/mcp` and `/v1/agent/*`): requests have no session of their own, so the server holds the resumed agent, and its lease, in the caller's namespace for the life of the process. `agent_resume` returns the epoch; a caller presents it on every write, and the server refuses an epoch it did not issue for the agent it holds with `409 lease_lost`. A second `agent_resume` for an agent the server already holds answers `409 already_resumed`; `agent_release` with the epoch hands it over, and the next `agent_resume` issues a new epoch. The server renews the lease itself, so only the holder's calls show that it is still there. An agent whose holder makes no call for `-agent-idle` (default 5 minutes) is released, and the next `agent_resume` takes it. The server looks every quarter of that time, so a crashed caller's agent is free within about 6 minutes at the default. `agent_resume`, `agent_acquire` and `agent_renew` answer `idle_seconds`, the time allowed; a holder running a tool for longer calls `agent_renew` meanwhile, every third of it or so. A holder's call is one that carries its epoch, and over `/mcp` also any write; a read without the epoch and a refused resume do not count. While an agent is deferred no one holds it, and any call on it counts. `agent_acquire` completes a deferred resume and gives its epoch to one caller. After that it answers only a caller that presents the epoch, and refuses others with `already_resumed`. A caller that lost the answer to `agent_resume` or `agent_acquire` waits for the release. If the server restarts, the agents it held are gone and their leases lapse at their TTL: a write then answers `409 not_resumed`, and the caller resumes again.
- **Bound credentials** (Kubernetes mode, section 5, and Agent Substrate actors): the credential is bound to one `agent_id`, so the server holds the lease for it and a write need not carry the epoch; one that is carried is not checked, because the server may have resumed the agent since it issued it. A call for an agent the server does not hold resumes it in place and leaves its unfinished actions alone, since they may still be running, so a server restart is invisible to the caller. Only `agent_resume` settles them, and `agent_resume` for an agent already held rebuilds its context and answers instead of `already_resumed`. An agent with no call for `-agent-idle` is released here too, and its next call takes the lease again. In Kubernetes mode the key also names the pod as its session: a new pod carrying a key for the same agent takes the agent over from the pod it replaced, and the old pod's writes are refused.

### 3.1 Position

A process can come back behind its own records: its runtime restored it from an earlier snapshot, or it retried a write without knowing whether the first one landed. Recall never rolls the records back. It tells the caller it is behind instead.

The agent's **position** is three numbers: the newest turn seq, the newest action seq and the working state version, written `turns.actions.state` (`41.7.12`) or as an object `{"turns": 41, "actions": 7, "state": 12}`. Every State API answer but that of `agent_release` carries the position after the call, as a `position` field and over HTTP also as the `Recall-Position` header.

`record_turn`, `begin_action`, `end_action`, `update_working_state`, `agent_milestone`, `store_output`, `set_pointer` and `remove_pointer` take an optional `at`, the caller's own position (below), as the body field or the `If-Position` header. When the records are ahead of it the write is refused with `409 position_behind`, and the answer carries the records' `position` and the `at` it refused. The caller calls `agent_since` with its own position: the turns, the actions in every status, and the working state if it changed, with a briefing that tells the model those things happened and are not to be done again. It then continues from the position `agent_since` returns. A position ahead of the records is `409 position_ahead`: the backend lost writes the caller saw acknowledged.

**The caller keeps its own position.** The position in an answer is where the records stand, which can be past records the caller has not seen. A caller that copies it from every answer hides its own rollback: after a restore, one read or one repeated write brings it level with the records, and its next write is accepted. So a caller moves its position only like this:

- `agent_resume`, `agent_acquire` and `agent_since`: take the position in the answer. These are the calls that tell the caller what the records hold. After `agent_acquire`, rebuild the context too (`agent_context`); another holder may have written since the resume.
- `record_turn`: add one to `turns` if the answer's `seq` is the caller's `turns` plus one.
- `begin_action`: add one to `actions` if the answer's `seq` is the caller's `actions` plus one.
- `update_working_state` and `agent_milestone`: add one to `state` if the answer's `version` is the caller's `state` plus one.
- Anything else, including reads, `end_action`, the pointer and output writes, `agent_context`, a repeated write that returns any other record, and every refusal: leave it alone.

A new record is always the next one, so a caller that is up to date moves with each of its writes. Replaying the next record moves it too, since the caller then knows that record. A caller with several writes in flight sends them one at a time: two that carry the same position are refused as a rollback, all but the first. The Python client does all of this.

A write the ids show was already made (a `message_id`, a `call_id`, an `end_action` with the outcome already recorded) returns what was recorded before `at` is checked, so a retry carrying the position from before its first attempt is not refused.

Over HTTP, on `/mcp` as on `/v1/agent/`, all of these writes by an Agent Substrate actor must carry `at`; elsewhere it is optional. Pointers and outputs do not move the position, so a process restored to a point with the same turns, actions and working state is not caught when only they have changed since. A process that holds the agent itself (Go, MCP over stdio) needs no `at`: on a backend with Create (section 6) its turns, action begins and working state versions are create-only, so a restored process that writes a seq it already used is refused with `position_behind` and continues after the newest record.

## 4. HTTP transport

`recall serve` serves every tool in section 2 at `POST /v1/agent/<verb>`, behind the same Recall key as the memory verbs. The body is the tool's arguments as a JSON object; the answer is the tool's result as JSON. The identity envelope of the Memory API applies: a request that names a `namespace`, `agent_id` or `session` the credential does not carry is refused with `403 namespace_mismatch`.

A write carries the lease epoch in one of two places, which must agree when both are given:

- the header `If-Lease: <agent_id>:<epoch>`, the form polign_db's own fence headers use;
- the body field `"epoch": <epoch>`, removed before the tool sees the arguments.

A write without either is refused with `400 invalid_argument`, unless the key is bound to the agent (Kubernetes mode), when the server holds the lease for the key. A read may carry the epoch, and it is checked when it does, which also counts as a call from the holder. `agent_resume` and `agent_acquire` issue the epoch; `agent_acquire` takes it only from a holder asking again.

```sh
R=$(curl -s -X POST $RECALL_URL/v1/agent/resume -H "Authorization: Bearer $KEY" \
  -d '{"agent_id":"billing-migrator"}')
EPOCH=$(echo "$R" | jq .epoch)      # the briefing is in .briefing
curl -s -X POST $RECALL_URL/v1/agent/update_working_state \
  -H "Authorization: Bearer $KEY" -H "If-Lease: billing-migrator:$EPOCH" \
  -d '{"agent_id":"billing-migrator","goal":"move billing to the v2 API"}'
curl -s -X POST $RECALL_URL/v1/agent/begin_action -H "Authorization: Bearer $KEY" \
  -d '{"agent_id":"billing-migrator","tool":"send_email","class":"external","epoch":'$EPOCH'}'
curl -s -X POST $RECALL_URL/v1/agent/release -H "Authorization: Bearer $KEY" \
  -d '{"agent_id":"billing-migrator","epoch":'$EPOCH'}'
```

`POST /mcp` serves the same tools as MCP over streamable HTTP. The MCP contract does not require the epoch, so a write without it is accepted there; an `If-Lease` header or `epoch` field that is given is checked the same way, and a refusal is a tool result, as every tool failure is over MCP. So two callers that share a plain key can write to the same agent over `/mcp`. To keep them apart, use `/v1/agent/`, the Python client, or a key for each agent. The Python client sends `If-Lease` on every call of a resumed agent over HTTP.

## 5. Kubernetes workload identity

On Kubernetes a pod needs no key of its own. With `recall serve -kubernetes`, `POST /v1/auth/kubernetes` with body `{"token": "<projected service account token>"}` is the one route without a bearer key. The server asks the API server to review the token (TokenReview, audience `recall` by default) and mints a short-lived key for the workload. Nothing in the key's identity comes from the client: the tenant is the service account's Kubernetes namespace, or a label on the service account named by `-kubernetes-tenant-label`; the agent is the pod's name, or the pod's label named by `-kubernetes-agent-label`, or with `-kubernetes-sandbox-claims` the SandboxClaim that owns the pod's Sandbox, so an agent keeps its identity across the pods a pool hands out. The key's namespace is `<tenant>:<agent>`, its `agent` the agent and its `session` the pod. A pod can therefore only ever get a key for itself, and with it only ever resume itself: a request that names another `agent_id` is refused with `403 namespace_mismatch`.

Kubernetes-mode keys default to a 15 minute TTL (`-kubernetes-key-ttl`) and are never renewed: `POST /v1/keys/renew` answers `409 renew_with_token`, and the workload exchanges its projected token again, so a key copied out of a pod dies at its TTL and a deleted pod's key cannot be extended. The answer to the exchange carries `key`, `ttl` and `expires_at`.

Clients: `RECALL_TOKEN_FILE` names the projected token (audience `recall`); `recall connect` and the Python client (`Client(url=..., token_file=...)` or `Client.from_env()`, which defaults to `/var/run/secrets/recall/token` when it exists) exchange and re-exchange it by themselves. `RECALL_AGENT` and `RECALL_SESSION` are informational in this mode; the server derives both.

### Agent Substrate actor identity

On Agent Substrate an actor holds no credential at all. With `recall serve -substrate-issuer <issuer>`, the server accepts an actor JWT as the bearer on every request; the actor's egress policy has Substrate's gateway put the token in the `Authorization` header (`actorJwt` with the audience `recall`, or the one `-substrate-audience` names). There is no exchange and no Recall key. The server checks the token against the issuer's discovery document and key set, and refuses `worker-for-actor` tokens. The subject `actor/<atespace>/<name>` gives the namespace `<atespace>:<name>`, or the atespace alone with `-substrate-scope atespace`, and the `agent` is the actor's name: a request that names another `agent_id` is refused with `403 namespace_mismatch`, and a write need not carry the epoch. The token carries no session, so an actor created again under a deleted actor's name reaches the agent the old actor left, resumed in place. An actor can be reverted to an earlier snapshot at any time, so its writes must carry `at` (section 3.1). Added in 0.25; resume in place and the required `at` in 0.26; `at` over `/mcp` and on pointers and outputs in 0.28.

## 6. Backend requirements

The State API needs two capabilities beyond the Memory API's core, from the [backend capability matrix](memory-api-v1.md#7-backend-capability-matrix):

| Capability | What it enables | polign_db | Qdrant | Postgres + pgvector | MongoDB |
| --- | --- | --- | --- | --- | --- |
| Leases | the State API | yes | no | yes | yes |
| Fence | the backend refuses an agent write whose epoch the lease no longer backs | yes (lease fence headers) | no | yes (in the write's transaction) | yes (in the write's transaction on a replica set; checked just before the write on a standalone server) |
| Create | the backend writes an agent record only when its id holds none, so a restored in-process holder cannot replace later records | 0.16.0 and later (`If-None-Match: *`) | no | yes (`ON CONFLICT DO NOTHING`) | yes (insert) |

Without leases the tools are not served: `recall serve` logs it at start, `recall mcp -agent` refuses to start, and `POST /v1/agent/*` answers `501 unsupported`. Agent records live in their own collection, the memory collection's name with `_agents` appended.

## 7. Transports

| Transport | Status | Notes |
| --- | --- | --- |
| Go (`github.com/Polign/recall`) | 0.15 | `Client.Resume` returns an `Agent`; its methods are the tools above. [Resuming an agent](reference.md#resuming-an-agent). |
| MCP over stdio (`recall mcp -agent`) | 0.15 | Authoritative tool definitions. The session holds the lease. |
| Python (`polign-recall`) | 0.15 | `Client(agent=True).resume` returns a `ResumedAgent`; see [State](../python/README.md#state). Over stdio and over HTTP; over HTTP it sends `If-Lease`. |
| MCP over streamable HTTP (`recall serve`, `/mcp`) | 0.16 | Same tools; the server holds the lease; `If-Lease` checked when given. |
| HTTP (`recall serve`, `/v1/agent/*`) | 0.24 | Section 4. |
| recall-langgraph | 0.21 | `RecallResume` wraps resume and actions for LangGraph. |

## 8. Errors

Over HTTP these are the status and `error.code`. Over MCP a failed call's `structuredContent` has the same body, `{"error": {"code": ..., "message": ...}}` with `position` and `at` on a position error, and its text starts with the code. Use the codes; the messages may change.

| Code | HTTP | Meaning |
| --- | --- | --- |
| unsupported | 501 | The backend has no leases, or the server was started without the agent tools. |
| lease_held | 409 | Another process holds the agent. Retry, or resume with `defer_lease`. |
| lease_lost | 409 | The epoch presented is not the one the server issued for the agent it holds, or the backend fenced the write: a later resume took the agent over. Resume again. |
| lease_not_held | 409 | A write after a deferred resume, before `agent_acquire` succeeded. |
| not_resumed | 409 | The server holds no such agent; call `agent_resume` first. After a server restart, every held agent is in this state. |
| already_resumed | 409 | `agent_resume` for an agent the server already holds, or `agent_acquire` for one whose lease is taken, with a key not bound to the agent. Its holder carries on with the epoch already issued, or releases it. Anyone else waits for the release (section 3). |
| id_conflict | 409 | The `message_id` or `call_id` is already recorded for something else. Nothing was written; use an id of its own. |
| action_conflict | 409 | The action already ended with another outcome, which stands. |
| not_found | 404 | The agent has no such action or output. |
| position_behind | 409 | The records are ahead of the `at` the write carried: the process was restored from an earlier point, or another writer moved them. Nothing was written. The answer carries `position`; call `agent_since` with your own position. |
| position_ahead | 409 | The `at` the write carried is ahead of the records: the backend lost writes. Nothing was written. |
| namespace_mismatch | 403 | The request names a namespace, agent or session the credential does not carry. |
| invalid_argument | 400 | Unknown or missing field, wrong type, a value the field does not take, bad instant, a write without the epoch, or an Agent Substrate actor's write without `at`. |
| backend_unavailable | 503 | The database or the embedding service could not answer: it is down, failing over, overloaded or out of time. Try again, with a growing delay. Any route that checks a stored key can answer this too. |
| internal | 500 | Another failure, such as a record that cannot be read or a database that refuses Recall's login. Trying again does not help by itself. |

**A 503 does not say that a write failed.** The database may have made it and lost the answer, and the same goes for a 500, a timeout or a dropped connection. Repeat the same call with the same `at` and the same `message_id` or `call_id`; `end_action` needs only the same outcome. If the write was made, the answer is what it recorded, and the next write carries on from there. A write with no id of its own (a turn or action without one, `update_working_state`, `agent_milestone`) answers `position_behind` when the first try was made: call `agent_since` to see it. Repeating `set_pointer`, `remove_pointer` or `store_output` with a `ref` leaves the same result, and `store_output` without one may store a second copy. An external action's tool still runs only after `begin_action` succeeds.
