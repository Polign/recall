# Upgrading

## From 0.27 to 0.28

0.28 is the last release planned to break anything before 1.0, and 1.0 will
need no change from it. Stored data needs no migration: memory and agents
written by any earlier release are read as they were, on every backend. The
[CHANGELOG](../CHANGELOG.md) has the full list; this page is what to do.

### Everyone

**Settings.** The names deprecated in 0.23.0 are gone. If `recall` stops with
an error naming a variable, set the new name it gives and drop the old one:

| Old | New |
|---|---|
| `POLIGN_URL`, `DATABASE_URL`, `MONGODB_URI`, `QDRANT_URL` | `RECALL_BACKEND_URL`, with `RECALL_BACKEND` naming the backend |
| `POLIGN_API_KEY`, `MONGODB_PASSWORD`, `QDRANT_API_KEY` | `RECALL_BACKEND_KEY` |
| `POLIGN_COLLECTION`, `POLIGN_PREDICATES`, `POLIGN_EMBED_MODEL`, `POLIGN_EMBED_URL`, `POLIGN_EXTRACT_MODEL` | the same name under `RECALL_` |
| `POLIGN_RECALL_HOME` | `RECALL_HOME`, with the same directory |

A setup saved by `recall setup` keeps working; nothing in it needs changing.

**A polign_db at `localhost:23000`.** If you ran Recall with nothing
configured and relied on it finding a polign_db at `http://localhost:23000`,
set `RECALL_BACKEND=polign` before you upgrade. Without it, 0.28 keeps memory
in the local database, and the old memory looks lost until you set it.

**PostgreSQL password.** Recall no longer reads `PGPASSWORD` itself. The
driver still does when nothing else gives a password, but a password in the
URL, in `RECALL_BACKEND_KEY` or in the saved setup now wins over it.

**PostgreSQL role.** The first 0.28 process adds a `format` column to
`recall_collections`, which needs the table owner's privilege. A role without
it still works; it reads every collection as format 1, which is what every
collection written so far is.

**MongoDB.** Nothing to do. Run a replica set (a single node is enough) if you
do not already: writes then commit together with the revision cached reads
check, and fenced agent writes are transactions.

### Callers of the Memory API over HTTP

An outage of the database or the embedding service is now
`503 backend_unavailable`, not `400 tool_error`. Retry it. Repeating
`remember` or `forget` is safe: each reads what is held first, so one that
landed is not written twice. Other failures keep their codes.

### Callers of the State API

Upgrade the Python client (`polign-recall`) before the server it reaches over
HTTP. The 0.28 client works with a 0.27 server; older clients cannot read 0.28
list answers. Release recall-langgraph and recall-openai-agents to the
versions that come with 0.28 at the same time: older ones do not handle the id
rules below.

**Idle agents are released.** `recall serve` now releases an agent whose
holder makes no call for `-agent-idle` (default 5 minutes). The Python client
renews held agents in the background. Another HTTP caller running a tool for
longer than that calls `agent_renew` (`POST /v1/agent/renew`) about every
third of the `idle_seconds` that `agent_resume`, `agent_acquire` and
`agent_renew` answer. `-agent-idle 0` turns the release off.

**Ids must be unique for the agent.** A `call_id` or `message_id` already used
for something else is refused with `409 id_conflict`, where it used to return
the other call's result or drop the new turn. Make ids unique per agent: a
harness whose model numbers calls from zero each turn has to add something,
such as the turn's position or a hash of the call.

**`agent_acquire` gives the epoch to one caller.** After a deferred resume,
the caller that acquired the agent gets its epoch, and other plain-key HTTP
callers must present it, or they get `409 already_resumed`.

**Lists are objects.** `recent_turns`, `list_pointers`, `pending_actions` and
`working_state_history` answer `{"turns": [...]}`, `{"pointers": [...]}`,
`{"actions": [...]}` and `{"states": [...]}`, each with `position`. The Python
methods still return lists.

**Errors have codes.** Read the code, not the message:

| Before | 0.28 |
|---|---|
| `400 tool_error` for a bad value or a missing argument | `400 invalid_argument` |
| `400 tool_error` for a missing action or output | `404 not_found` |
| `400 tool_error` for ending an action again differently | `409 action_conflict` |
| `400 tool_error` when the database is down | `503 backend_unavailable`: retry with the same ids and the same `at` |
| `400 tool_error` otherwise | `500 internal` |

Over MCP a State API error's text starts with its code, and
`structuredContent.error.code` has it. Unknown arguments, and calls missing a
required one, are refused.

**Agent Substrate actors** send `at` on `set_pointer`, `remove_pointer` and
`store_output`, and on every write over `/mcp`.

### Go

- `BackendDriver.URLEnv` and `BackendDriver.KeyEnv` are removed. Delete them
  from a driver that sets them.
- `Agent.StoreOutput`, `SetPointer` and `RemovePointer` take write options.
  Calls compile unchanged; an interface that names these methods needs the
  new signatures.

### Going back

Returning to 0.27 after 0.28 has written to a store is not tested. If you may
need to, back the database up before you upgrade.
