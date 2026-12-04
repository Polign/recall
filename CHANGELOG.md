# Changelog

## [0.28.0] - 2026-12-04

What to do when upgrading from 0.27 is in [docs/upgrading.md](docs/upgrading.md).

### Breaking

- The configuration names deprecated in 0.23.0 are gone. Where 0.27 would
  have used one, `recall` now stops with an error naming its replacement,
  because ignoring it would open a different database and memory would look
  lost. An old name that a flag, a new name or a saved setup overrides is
  ignored, so setting both names is fine.

  | Removed | Set instead |
  |---|---|
  | `POLIGN_URL`, `DATABASE_URL`, `MONGODB_URI`, `QDRANT_URL` | `RECALL_BACKEND_URL`, with `RECALL_BACKEND` naming the backend |
  | `POLIGN_API_KEY`, `MONGODB_PASSWORD`, `QDRANT_API_KEY` | `RECALL_BACKEND_KEY` |
  | `POLIGN_COLLECTION`, `POLIGN_PREDICATES`, `POLIGN_EMBED_MODEL`, `POLIGN_EMBED_URL`, `POLIGN_EXTRACT_MODEL` | The same name under `RECALL_` |
  | `POLIGN_RECALL_HOME` | `RECALL_HOME`, with the same directory |

- **A polign_db at `http://localhost:23000` is no longer used unless you name
  it.** If nothing names a backend and no setup is saved, memory is now kept
  in the local database. There is no old variable to warn about here: if you
  rely on that address, set `RECALL_BACKEND=polign` before you upgrade.
  Nothing in that database changes, and setting it later finds it again.
- pgvector: Recall no longer reads `PGPASSWORD` itself. The PostgreSQL driver
  still does, when no other password is given. A password in the URL or the
  saved setup now wins over it; before, `PGPASSWORD` won.
- Go: `BackendDriver.URLEnv` and `BackendDriver.KeyEnv`, deprecated in
  0.23.0, are removed. Delete them from a driver that sets them.
- Memory API: when the database or the embedding service cannot answer,
  `/v1/remember`, `/v1/recall` and the other memory routes answer
  `503 backend_unavailable`. They answered `400 tool_error`, as for a request
  the server refused, so a caller could not tell an outage it should retry
  from a request it should fix. Over MCP the message is unchanged, and
  `structuredContent` carries the code. Other failures keep their codes.
  Repeating `remember` or `forget` after a 503 is safe.

State API, the last breaking changes planned before 1.0. Stored records do
not change. Upgrade the Python client (`polign-recall`) before a server it
reaches over HTTP: 0.28 reads both the old and the new answers, and earlier
clients cannot read the new lists.

- **`recall serve` releases an agent whose holder goes quiet.** With a plain
  key, the server kept a crashed caller's agent until it restarted. Now an
  agent is released after `-agent-idle` (default 5 minutes) with no call from
  its holder. For a tool that runs longer, call the new `agent_renew`
  (`POST /v1/agent/renew`), about every third of the `idle_seconds` that
  `agent_resume`, `agent_acquire` and `agent_renew` answer. The Python client
  does this for you. `-agent-idle 0` keeps agents held as before.
- `agent_acquire` gives a deferred agent's epoch to one caller. After that, a
  call over HTTP with a plain key must present the epoch, or it gets
  `409 already_resumed`. Before, anyone with the key got the holder's epoch,
  and the holder's running actions were settled under it.
- A `call_id` or `message_id` already used for something else is refused with
  `409 id_conflict`. Before, the new call got the other call's result and the
  new message was dropped. Make ids unique for the agent.
- Agent Substrate: `set_pointer`, `remove_pointer` and `store_output` take
  `at`, and an actor must send it on them. Every write over `/mcp` needs it
  too, as over `/v1/agent/`.
- `recent_turns`, `list_pointers`, `pending_actions` and
  `working_state_history` answer an object with the list under `turns`,
  `pointers`, `actions` or `states`, and `position`. The Python methods still
  return lists.
- Errors: a value a field does not take is `invalid_argument`, a missing
  action or output is `404 not_found`, and ending an action again with
  another outcome is `409 action_conflict`. All were `tool_error`. Over MCP,
  a State API error now starts with its code, and `structuredContent` has the
  code and positions. Read the code, not the message.
- When the database or the embedding service cannot answer, the State API
  answers `503 backend_unavailable`, and `500 internal` for other failures.
  Both were `400 tool_error`, which the State API no longer uses. A 503 does
  not say that a write failed: repeat it with the same ids (State API,
  section 8).
- The agent tools refuse unknown arguments, as documented, and calls without
  a required one. A misspelled `message_id` used to be dropped.
- Go: `StoreOutput`, `SetPointer` and `RemovePointer` take write options.
  Calls compile unchanged; an interface that names these methods does not.

A setup saved by any earlier release is still read, and
`~/.config/polign/recall` is still the home when it holds one.

### Changed

- The State API is stable: `STABILITY.md` lists it under Stable, with the
  memory API, from this release. `STABILITY.md` also says what 1.0 promises;
  writing a backend of your own and text extraction stay beta in 1.0.
- MongoDB: on a replica set, every write commits together with its
  collection's revision. Before, a memory write and its revision were two
  steps, and a crash between them could leave a running reader's cached
  answer stale for up to 30 seconds or until the next write. Writers to one
  collection now conflict and retry on a replica set instead of queuing; on
  a laptop, 32 writers at once still made 360 to 510 writes a second.
- MongoDB: an agent record's body is no longer copied into the filter fields
  and their index. A 500 KB tool output was stored twice and indexed. Records
  written by earlier releases are read as before.
- The MongoDB backend's storage layout is stable and part of the 1.0 promise,
  as are the other backends'.
- A prerelease tag (`v1.0.0-rc.1`) is published to PyPI too, as `1.0.0rc1`,
  which pip installs only with `--pre`. The MCP Registry and the Homebrew
  cask stay on the last stable release.
- Releases run the whole CI on the tagged commit, and stop on an open
  Dependabot alert, before anything is published. The container image is
  published by the release itself: it was meant to start when the GitHub
  release appeared, but a release made by the workflow's own token starts no
  other workflow.

### Added

- The MCP Registry entry is installable. `server.json` names the
  `polign-recall` PyPI package, so a client that reads the registry can start
  the server itself, and each release publishes the entry. The package gains
  a `polign-recall` command that runs the bundled `recall` binary with the
  same arguments, which is what `uvx polign-recall mcp -write` needs.
- PostgreSQL and MongoDB record a storage format for each collection, and
  refuse a collection in a newer format than they know, naming it and saying
  to upgrade. A collection made before 0.28.0 is format 1. On PostgreSQL the
  first 0.28 process adds a `format` column to `recall_collections`; a role
  that may not alter the table reads every collection as format 1. Releases
  before 0.28.0 do not check the format.
- Go: `recall.Unavailable` says whether an error is an outage, and a backend
  can add what its driver knows with the optional `AvailabilityBackend`. The
  polign, pgvector and MongoDB backends do.
- Go: `Agent.Renew`, `Agent.EditWorkingState`, `At` on pointers and outputs,
  and `ErrIDConflict`, `ErrActionEnded`, `ErrNotFound` and
  `ErrInvalidArgument`.

### Fixed

- A caller bound to its agent (a Kubernetes key, an Agent Substrate actor) is
  resumed in place when it still sends the epoch it was first given, as the
  Python client does. It was refused with `not_resumed` or `lease_lost`.
- Resuming in place no longer settles the actions the caller is running. A
  read-only one was abandoned, and its `end_action` then failed.
- `recall serve` answers `503 backend_unavailable` when a stored key cannot be
  checked because the database is down. It answered 401, as for a bad key, so
  callers dropped good keys. Creating, renewing, listing and revoking keys
  say so too; revoking answered 404, as if there were no such key.
- Repeating a write that was made though its answer was lost moves the agent
  past it. The next write was refused with `position_ahead`, "the backend
  lost writes", when none were.
- Working state updates made at the same time no longer lose each other's
  fields.
- A repeated `message_id` is recognized however old it is, and after a
  deferred resume also when the previous holder recorded it.
- An outcome settled after a crash is recorded as a turn before its action
  ends. A second crash between the two no longer loses it.
- A refresh during a write no longer moves the agent's counters back.
- When settling actions fails during a resume or acquire over HTTP, the agent
  can be resumed or acquired again at once, instead of staying held with an
  epoch no one was given.

## [0.27.0] - 2026-12-01

### Added

- `recall agent list`, `show` and `settle`: look at agents from a terminal.
  `list` prints every agent with a working state or an open tool call, `show`
  prints where one stands and its open calls (`-briefing` for what its next
  process would start from), and `settle` closes an open call with what
  happened to it and records the outcome as a tool turn. `list` and `show`
  take no lease; `settle` is refused while the agent's process holds it. In
  Go these are `Client.Agents` and `Agent.Settle`.

### Fixed

- Python: writes made by several threads through one `ResumedAgent` no longer
  fail with `RolledBack` when nothing was rolled back. Each sent the position
  from before the others, so all but the first were refused. Parallel durable
  tool calls in recall-langgraph failed this way.
- Python: a process restored from an earlier snapshot is told it was rolled
  back even when it first reads, or repeats a write the ids answer. The client
  took its position from every answer, so either one moved it past records it
  had not seen and its next write was accepted. It now moves only to the next
  record a write of its own returns. `refresh()` no longer moves it either;
  after `RolledBack`, call `catch_up()`.
- State API callers over HTTP should keep their own position instead of
  taking it from every answer, as the 0.26.0 notes said to. `Recall-Position`
  is where the records stand, so copying it after a read or a repeated write
  hides a rollback the same way. Section 3.1 of
  [the State API](docs/state-api-v1.md) has the rule, and the Agent Substrate
  demo actor follows it. The server's answers have not changed.
- The Agent Substrate demo actor no longer sends its invoice for a call that
  was already open when it began it.

## [0.26.0] - 2026-11-20

### Added

- Anonymous usage statistics, on by default in release builds. `recall mcp`
  and `recall serve` send a heartbeat a few seconds after they start, every
  hour, and as they exit; `recall setup` sends one when it finishes. A
  heartbeat holds the version, the platform, a random install ID, the
  backend's name, the embedding and extraction providers, the MCP client's
  name, counts of successful tool calls, and counts of State API writes
  refused as rolled back (`position_behind`) or answered from what was
  already recorded (a repeated message id, call id or outcome). It never
  holds memory text, subjects, predicates, collection names, addresses,
  keys or model names.
  `recall telemetry` prints exactly what is sent. Turn it off with
  `recall telemetry off`, `RECALL_TELEMETRY=0` or `DO_NOT_TRACK=1`; it is
  also off in CI and in builds from source. See [TELEMETRY.md](TELEMETRY.md).
- Agents restored from an earlier process snapshot (a Substrate revert, a
  lost node, a retried write) no longer overwrite or repeat later records.
  In Go:
  - `Agent.Position()` returns the turn count, the action count and the
    working state version.
  - `recall.At(p)` on `RecordTurn`, `BeginAction`, `EndAction` or
    `UpdateWorkingState` refuses a write made from an earlier position with
    `ErrPositionBehind`, or a later one with `ErrPositionAhead`.
  - `Agent.Since(ctx, p, budget)` reports the turns, actions and working
    state written after `p`, with a briefing that tells the model not to
    repeat them.
  - A turn whose `MessageID` is already recorded returns the recorded turn.
    `recall.CallID(id)` on `BeginAction` returns the action already begun for
    that tool call, in whatever status it is.
  - Turns, action begins, working state versions and the outputs they store
    are written create-only on a backend that implements the new
    `recall.CreateBackend` (polign_db 0.16.0 and later, pgvector, MongoDB). A
    process holding the agent in memory that comes back behind its records
    gets `ErrPositionBehind` and continues after the newest record, instead
    of replacing the later ones.
  - The lease guard also reads the wall clock, so a process whose monotonic
    clock missed a suspend renews before it writes.
- The same over MCP and HTTP. Every State API answer carries `position`, and
  over HTTP the `Recall-Position` header. `record_turn`, `begin_action`,
  `end_action`, `update_working_state` and `agent_milestone` take `at` (or
  the `If-Position: turns.actions.state` header) and answer
  `409 position_behind` with the records' position when they have moved
  past it, or `409 position_ahead`. The new `agent_since` tool (HTTP
  `POST /v1/agent/since`) reports what was recorded after a position.
  `begin_action` takes `call_id`. See section 3.1 of
  [the State API](docs/state-api-v1.md).
- Python: `ResumedAgent.position` is the position of the last answer, and
  every write sends it. A write refused because the records moved on raises
  `RolledBack`; `agent.catch_up()` returns a `SinceReport` with what
  happened after, and carries on from the records' position.
  `begin_action(call_id=...)` returns the action already begun for that
  call.
- The Agent Substrate demo actor (`deploy/agent-substrate`) is a harness
  that passes message and call ids, sends `If-Position`, and catches up
  after `position_behind`.
- `recall serve -agent-idle` (default 5m) releases an agent held for a
  credential bound to it (a Kubernetes key, an Agent Substrate actor) after
  that long without a call.

### Changed

- **Breaking, Agent Substrate:** an actor's State API writes over HTTP must
  carry `at` or `If-Position`; without it they answer `400 invalid_argument`.
  An actor can be reverted to an earlier snapshot at any time, and the
  position is how its writes say where it believes the records stand. Take
  the position from the last answer.
- A credential bound to the agent (Kubernetes key, Substrate actor) no
  longer manages the lease: a call for an agent the server does not hold
  resumes it in place, so `not_resumed` after a server restart is gone, and
  `agent_resume` for an agent already held rebuilds its context and answers
  instead of `409 already_resumed`.
- `end_action` (and `Agent.EndAction`) repeated with the outcome already
  recorded returns the action instead of an error. A different outcome is
  still refused.
- The local backend downloads polign_db v0.16.0.

## [0.25.0] - 2026-11-09

### Added

- `recall serve -substrate-issuer https://idp.ate-system.svc`
  (`RECALL_SUBSTRATE_ISSUER`): accepts an Agent Substrate actor JWT as the
  bearer on every request. The actor's egress policy has the gateway put the
  token in the `Authorization` header, so the actor holds no Recall key and
  none is written into its snapshots. The server checks the token against the
  issuer's discovery document and key set (ES256 or RS256), its audience
  (`-substrate-audience`, default `recall`), its expiry, and that the subject
  is `actor/<atespace>/<name>`; `worker-for-actor` tokens are refused. The
  namespace is `<atespace>:<name>` and the agent is the actor's name, so an
  actor deleted and created again under the same name reaches the same
  memory. `-substrate-scope atespace` gives the actors of one atespace one
  shared namespace instead. `-substrate-ca-file` names the CA bundle for the
  issuer's certificate. For the State API the token fixes the agent to the
  actor's name: an actor resumes only itself, and its writes need no lease
  epoch. The token carries no session, so an actor created again under a
  deleted actor's name gets `409 already_resumed` on `agent_resume`, calls
  `agent_release`, and resumes with the working state the old actor left.
- Python: `Client(inherit_env=False)` starts the `recall` process, and the
  `recall setup -local` it may run for an older binary, with only what the
  binary needs from the calling process: `PATH`, the home and temporary
  directories, the `RECALL_*` and `POLIGN_*` variables, and whatever `env=`
  passes. Nothing else in the host's environment, such as another service's
  API key or a bot token, reaches the binary. The default is unchanged: the
  process inherits the whole environment. `inherit_env` goes with a local
  process and is refused with `url=`.
- `deploy/agent-substrate`: Recall beside an Agent Substrate install, with a
  demo actor and a script that runs it on kind and checks that an actor
  reaches only its own memory and state, and that both outlive a suspend and
  a deleted actor.

### Changed

- Dependencies: the Anthropic SDK 1.78.0 to 1.84.0, pgx 5.11.0 to 5.12.0,
  hugot 0.8.3 to 0.8.5, and the MongoDB driver 2.4.2 to 2.9.3.

## [0.24.0] - 2026-10-29

### Added

- The State API, the second half of Recall beside the Memory API. It is the
  agent tools as they were (`agent_resume`, `update_working_state`,
  `record_turn`, `begin_action`, ... ; nothing is renamed), now with their
  own contract in `docs/state-api-v1.md`, which takes over section 6 of the
  Memory API document and the Kubernetes workload identity section, and
  served over HTTP by `recall serve` at `POST /v1/agent/<verb>` (`resume`,
  `acquire`, `release`, `context`, `milestone`, and the other tools under
  their own names). The server holds the resumed agent between requests;
  `agent_resume` returns the lease `epoch`, and every write carries it as
  `If-Lease: <agent_id>:<epoch>` or an `epoch` body field. An epoch the
  server did not issue for the agent it holds is `409 lease_lost`; a key
  bound to the agent, as Kubernetes mode mints, may omit it. The same header
  is checked on `/mcp` when given. Without a lease-capable backend the routes
  answer `501 unsupported`. Python: `ResumedAgent.epoch`, sent as `If-Lease`
  on every call over HTTP. `STABILITY.md` names the beta row "State API".
- `examples/vercel-ai-sdk`: a Next.js chat on the Vercel AI SDK whose memory is
  a self-hosted `recall serve`, reached as an MCP client over streamable HTTP.
  Claude gets the five memory tools; a correction comes back with what it
  replaced. Deploys to Vercel with one click.
- The local database no longer needs `polign-server` installed first. When
  `recall` finds none beside itself or on `PATH`, it downloads the polign_db
  release it was tested with (v0.15.0, about 80 MB) from dl.polign.com,
  checks the archive against a SHA-256 built into the binary, keeps
  `polign-server` and its license in `bin/` under Recall's home
  (`~/.local/share/recall`), and starts it. Once per machine; the download is
  reported on stderr. `RECALL_NO_DOWNLOAD=1` refuses it, and the error then
  says how to install polign_db by hand. In 0.23.0 a `recall mcp` with
  nothing configured and no `polign-server` exited before the MCP handshake.
- The files the MCP registry needs: `server.json` at the repository root, the
  `io.modelcontextprotocol.server.name` label on the container image, and the
  `mcp-name` marker in the Python package's README. The README gains
  one-click install links for Cursor and VS Code and the `claude mcp add`
  line for Claude Code.

### Changed

- `STABILITY.md` lists the names deprecated in 0.23.0 in their own section,
  with what replaces each and the earliest release that removes it, and makes
  their removal a condition of 1.0.

## [0.23.0] - 2026-10-24

### Added

- One way to say where memory lives, the same for every backend and every
  command: `-backend` / `RECALL_BACKEND` names the backend (`local`,
  `polign`, `pgvector`, `mongodb`, `qdrant`), `-url` / `RECALL_BACKEND_URL`
  where it is in that backend's own form, and `-key` / `RECALL_BACKEND_KEY`
  the credential when the URL does not carry it. Each resolves as the flag,
  then the variable, then the saved setup, then the default. The flags go
  before the command or after it. A backend's other options are query keys
  on the URL: `?schema=` and `?text_search=` for pgvector, `?distance=` for
  qdrant, `?database=` for mongodb, `?server=` for local. Go: `BackendDriver`
  gains `Params`, the keys it takes, and `OpenBackend` moves them from the
  URL into `BackendOptions.Params`.
- A `local` backend, the default when nothing names a database: a polign_db
  `recall` runs itself in `$RECALL_HOME` (`~/.local/share/recall`), started
  on a free loopback port by the first process that needs it and found by
  the rest. `recall mcp -write` and `recall serve` now work with nothing
  configured, and every agent on the machine shares one memory unless a
  database is named. It is what `recall setup -local` ran before, moved into
  `backend/local` so Go programs can open it too. It needs `polign-server`
  beside `recall`, which pip and Homebrew install.
- `recall setup` saves any backend, not only polign (`recall setup -backend
  qdrant -url http://localhost:6333`), so `recall doctor` and the Claude
  plugin work on every backend. `recall doctor` works without a saved setup
  and says where the database it checks came from.
- `recall serve` logs where memory is on its first line.
- The MCP `initialize` reply's `serverInfo` carries `database`: the backend
  and URL `recall mcp` resolved, and for the local backend the address its
  server listens on, never a key. Python: `Client.database`, a `Database`
  with `backend`, `url` and `server`, or `None` from an older server.
- Python: `Client(backend=, backend_url=, backend_key=)` name the database
  with the same three names; `local_dir=X` stays as the short spelling of
  `backend="local", backend_url=X`. Given none of them, a bare `Client()`
  lets the binary resolve the database, so it works on a fresh machine with
  nothing configured. Against a `recall` binary older than 0.23 the client
  translates the three into the names that binary knows.
- Recall's own settings take the `RECALL_` prefix: `RECALL_COLLECTION`,
  `RECALL_PREDICATES`, `RECALL_EMBED_MODEL`, `RECALL_EMBED_URL`,
  `RECALL_EXTRACT_MODEL`, `RECALL_HOME`.

### Fixed

- A `recall` before anything was ever remembered failed with a polign_db
  404 ("no segments for collection") instead of answering that nothing is
  remembered yet. The polign backend's vector search now reads a missing
  collection as empty, as its reads by id already did.

### Deprecated

- The names each backend had for its URL and key (`POLIGN_URL`,
  `POLIGN_API_KEY`, `DATABASE_URL`, `PGPASSWORD`, `MONGODB_URI`,
  `MONGODB_PASSWORD`, `QDRANT_URL`, `QDRANT_API_KEY`), the `POLIGN_` spelling
  of Recall's settings, and `POLIGN_RECALL_HOME`. All keep working, with one
  line on stderr naming the new name, until 0.25.0 at the earliest. A setup
  saved by an earlier release is read as it is, and the old configuration
  directory `~/.config/polign/recall` stays the home when it holds one.
- With nothing naming a backend, a polign_db answering at
  `http://localhost:23000` is still used, as every release before this one
  did, with a line on stderr. Set `RECALL_BACKEND=polign` to keep that
  without the line, or `RECALL_BACKEND=local` to use the local database.
  Goes away with the names above.

## [0.22.1] - 2026-10-22

### Fixed

- `recall serve` with the local embedder (`local:all-minilm-l6-v2`) failed
  every embedding with "context canceled" after the first request: the model
  session kept the context of the request that loaded it. It now outlives
  that request.

### Security

- Built with Go 1.27.3, which distrusts compromised intermediate
  certificates in `crypto/x509` (GO-2026-6809).

## [0.22.0] - 2026-10-19

### Added

- Corrections can be read as a record. `recall history <question>` (or
  `-subject S -predicate P`) prints how a belief changed: every statement,
  oldest first, as a diff of what it began and ended believing, including
  beliefs since forgotten. `recall ask -as-of T` says what was believed at an
  instant, and `recall diff -from T [-to T]` what began and stopped being
  believed between two. Instants take RFC3339, a date, or a time ago (`7d`).
  Each history step is the log folded just before and just after it, so it
  agrees with a read `as_of` that instant.
- The text MCP tools gain `history` and `diff`, served over HTTP as
  `POST /v1/history` and `POST /v1/diff`. Go: `Client.Timeline`,
  `Client.TimelinesFor`, `Client.Diff`.
- Python: `Client.history_text(question)` returns a `Timeline` of `Step`s
  per thing the question reaches, and `Client.diff(since, until=None)` a
  `Change` per thing believed differently between two instants. Both use the
  text tools; on a server without them they raise `RecallError` with code
  `unsupported`.
- The typed MCP tools gain `timeline` (a subject and predicate's history as
  changes) and `diff` (with an optional `subject`, naming each subject and
  predicate with its beliefs before and after), served over HTTP as
  `POST /v1/timeline` and `POST /v1/diff`. `memory_history` is unchanged.
  Python: `Client.timeline(subject, predicate)`, and `Client.diff` now works
  on either surface.
- `STABILITY.md` says which surfaces are stable within 0.x and carried into
  1.0 unchanged (stored records, audit bundles, the MCP tool contract,
  `recall serve` HTTP, the Python memory calls, the Go memory API,
  configuration), which are beta (agent resume and actions, the backend
  interfaces for implementors, the MongoDB backend's layout, text
  extraction), how changes are made, and what 1.0 needs.
- CI now blocks on `govulncheck` over the source and the built binary, builds
  and smoke-tests the container image on every change, and runs the
  PostgreSQL, Qdrant and MongoDB (on a replica set) backends' conformance
  suites, which now include reading a correction back as history and diff. Dependabot watches the Go
  module, the Python package and the Actions pins.

### Changed

- The briefing's unfinished-actions section now says the task is not
  finished while an action is unconfirmed, and that the final answer must
  name those actions with their keys. Told only to check before repeating,
  Claude Opus 5.5 reported a task done in 9 of 10 kill trials that had left
  an email unconfirmed; 4 of 10 with this wording. Check `pending_actions`
  (Python: `ResumedAgent.pending_actions`, recall-langgraph:
  `RecallResume.open_actions`) rather than the model's reply.

### Fixed

- `recall serve`: a sandbox that resumed an agent and died without releasing
  it no longer locks the agent out. The server keeps each resumed agent for
  the life of the process and renewed its lease, so the claim's next pod got
  "already resumed". The server now records which session (with Kubernetes
  keys, the pod) resumed each agent. A resume from a new session of the same
  agent releases the old hold and takes the agent over, and later calls from
  the old session are refused. Over stdio nothing changes.

### Security

- Release binaries are built with Go 1.27.2. `go.mod` named Go 1.27.0, which
  the release workflow took as an exact version, so every release so far was
  built with 1.27.0 and its standard library vulnerabilities in `net/http`,
  HTTP/2, `crypto/tls` and `net/textproto`. `go.mod` now carries
  `toolchain go1.27.2`.
- The MongoDB driver is 2.4.2 (GSSAPI error handling read out of bounds in
  2.2.2), with `golang.org/x/crypto` 0.56.0 and `klauspost/compress` 1.20.3.
  `govulncheck` finds no vulnerabilities in the source or the release binary,
  and none in a required module that has a fix.

## [0.21.0] - 2026-10-18

### Added

- Actions: a resumed agent knows which tool calls a crash left unfinished.
  A harness records each call that touches the world before it runs
  (`begin_action`) and closes it with its result (`end_action`). Each call
  has a class: `pure` (reads only), `idempotent` (safe to repeat with the
  action's key) or `external` (could happen twice). On resume, interrupted
  pure calls are closed, external ones are marked unknown, and every call
  still open is listed first in the briefing as one to check before
  repeating. `Reconcile` (Python: `reconcile`) settles the rest with a
  resolver you supply: run an idempotent call again with its key, or ask
  the outside system whether an external one happened. A settled outcome is
  written to the history so the model sees it. Recall never runs a tool
  itself. MCP: `begin_action`, `end_action`, `pending_actions`,
  `agent_context`; Go: `Agent.BeginAction`, `EndAction`, `PendingActions`,
  `Reconcile`, `Refresh`; Python: the same on `ResumedAgent`.

- MongoDB backend: `recall -backend mongodb`, with `MONGODB_URI` (and
  `MONGODB_PASSWORD`), on MongoDB 6.0 or later, Atlas or self-hosted. It
  supports everything the pgvector backend does: exact listings, evidence
  links, keyword search through a MongoDB text index, cached reads, agent
  leases and fenced agent writes. Vector search is exact and needs no Atlas
  Search index, which suits agent memory, not collections of millions. On a
  replica set (Atlas always is) a fenced write commits in one transaction
  with a write to the lease, so a takeover cannot slip between the check and
  the write; a standalone server checks the lease just before the write.
  Go: `github.com/Polign/recall/backend/mongodb`.

- Agent writes are fenced on the server where the backend can do it. On
  polign_db (with the lease fence headers) and on Postgres + pgvector (the
  lease row is read in the write's own transaction), a process that stalled
  past its lease is refused even when its own clock says the lease is still
  fresh, and it stops writing. Other backends keep the client-side check.
  New optional capability: `FencedBackend`.

## [0.20.2] - 2026-10-16

### Fixed

- A forgotten fact could come back through `said`: when a diet and an
  allergy came from one sentence and the allergy was forgotten, the diet's
  `said` still quoted "…but no shellfish, I'm allergic." `said` now leaves
  out a sentence that holds a withdrawn statement's words and gives the
  fact's own excerpt instead, or nothing when that excerpt holds them too.

## [0.20.1] - 2026-10-16

### Fixed

- The built-in embedder failed on a text of more than 512 tokens within its
  first 1000 characters, such as pasted terminal output, which stopped
  `recall setup -embed-model local` and `recall reembed` partway. A text the
  model refuses is now cut to 60% and tried again, keeping as much of its
  start as fits; the first cut is 1000 characters instead of 1500.

## [0.20.0] - 2026-10-16

### Added

- Each memory from text `recall` carries `said`: the sentence of the
  original text it was drawn from, so a reader sees how a fact was stated
  and what it was tied to ("Bluefin got acquired by Orca Labs, so I work at
  Orca Labs now, same role."), not only the fact. Read in one batch per
  answer. Python: `Memory.said`; Go: `Memory.Said`.

- Remember a conversation with its roles: text `remember` takes `messages`,
  `{role, content}` turns with role `user` or `assistant`, instead of `text`.
  The extractor reads them as `User:` and `Assistant:` lines and keeps only
  what the user said or agreed to, so an assistant's guess or suggestion is
  not filed as a fact about the user. Python: `remember(messages=[...])`;
  Go: `recall.Transcript(messages)`.

- A profile in one call: text `recall` with no question returns everything
  believed about the user, current values only, each with what it replaced.
  No model and no search. Python: `ask()`; Go: `AskWith(AskRequest{})`.
- What changed since: text `recall` with `since` returns only what was stated
  after that instant, about anyone, newest first, each with what it
  replaced, so an agent starting a session learns what is new since the
  last one. With a question, `since` narrows the search the same way.
  Python: `ask(since=...)`; Go: `AskWith(AskRequest{Since: t})`.

- With a model embedder, `recall(question)` in text mode leaves out facts
  that score under half the best match's similarity, so the reader gets the
  facts that answer the question instead of up to twenty. "Why did Maya
  leave Bluefin?" now returns 3 facts (her employer, her work email, and the
  acquisition) where it returned 12. Similarity is computed by Recall from
  the stored vectors, the same on every backend. Beliefs carry the score as
  `relevance`.

- Memory is searched by meaning whenever the extraction model can embed.
  `recall mcp` with `-extract-model openai:*` embeds with
  `text-embedding-3-small` at 512 dimensions, and with `ollama:*` with
  `nomic-embed-text`. On LongMemEval user-facts (Sonnet 5.5 throughout),
  Recall scored 88.8 with word search and 92.9 with that OpenAI embedder;
  the Ollama, Voyage and built-in embedders have not been measured on it.
- A built-in embedding model, `local:all-minilm-l6-v2`, runs inside the
  recall binary in pure Go (no cgo, no service, no key), so `anthropic:*`
  setups, which have no embedding API, search by meaning too. Its 86 MB of
  weights download once on first use, pinned to one Hugging Face revision
  and checked against SHA-256, into `~/.config/polign/recall/models` (or
  `$RECALL_MODEL_DIR`; copy the files there for machines without internet).
  One embedding takes about 8 ms on an Apple M4 Pro. The binary grows from
  about 11 MB to about 25 MB.
- Model search reads the user's name in a question as "the user", which is
  how statements about the user are stored, so "What can Maya eat?" finds
  her diet rather than every fact that mentions her name.
- `-embed-model provider:model[@dim]` (and `POLIGN_EMBED_MODEL`) names the
  embedder on `recall mcp`, `recall serve` and `recall setup`: `local`,
  `openai`, `ollama`, `voyage` (reads `VOYAGE_API_KEY`), or `lexical` for word search.
  `recall serve` uses only what it is given, because every tenant's
  collection was written with the embedder it started with.
- Each embedder writes its own default collection, such as
  `recall_openai_text_embedding_3_small_512_v1`, and Recall checks a
  collection's stored vectors before using it. An embedder that only
  followed the extraction model gives way to memory already kept with word
  search, so an upgrade never hides what was remembered; a named embedder
  that does not fit the collection is an error that says what to do.
- `recall reembed -embed-model <spec>` copies a collection into a new one
  with a new embedder, keeping every event and its ID, so beliefs, histories
  and `as_of` reads are unchanged. Run against a saved setup, it switches the
  setup to the copy and leaves the old collection in place.
- `recall setup` saves the embedder. A new setup follows the extraction
  model and pulls `nomic-embed-text` into Ollama when it is missing. With an
  `anthropic:*` model it asks at a terminal: word search, a local Ollama
  embedder, or Voyage (offered only when `VOYAGE_API_KEY` is set). Without a
  terminal it uses an Ollama embedder already pulled, else word search.
  Setups saved before this release keep word search until setup runs again
  with a new model or `-embed-model`, which offers to copy the memory.
  `recall setup` and `recall doctor` print one line saying how memory is
  searched and whether text leaves the machine.

- `Client.ImportEvents` writes events exported from another collection or
  backend, embedding each with this client's embedder and keeping its ID, so
  importing twice stores each event once. Moving a log to a model embedder
  this way re-embeds it without running the extractor again.

- The `personal` starter registry, which seeds the text tools, has
  single-valued `email`, `work_email`, `phone` and `diet`, and multi-valued
  `allergic_to`. Before, the extraction
  model coined `email` itself as multi-valued, so a new work address stood
  beside the old ones instead of replacing them.
- Word search drops question words and the user's own name, and matches
  common word endings, in both the hashed vectors and the keyword index.
  "Where does Maya live now?" used to rank Maya's name and every email
  address containing "maya" above where she lives.

- `recall(question)` in text mode tells statements about the user under
  the user's name when one is known ("Maya lives in: Portland"), so a
  reader asked about Maya knows each memory is hers, and leaves the name
  itself out when the question already calls her by it.

### Fixed

- A model sometimes recorded some facts of a text and passed over others
  ("…so I work at Orca Labs now, same role. My email is
  maya@orcalabs.com." came back as the employer alone). After extracting,
  Recall looks for sentences of four or more words that no statement
  quotes and asks once more about just those; what it finds is kept when it
  quotes the text. Nothing extra is asked when every sentence is covered,
  when nothing was found, or for an assistant's lines in a conversation.

- The extraction model sometimes recorded one fact from a sentence that
  states two ("I'm pescatarian now, but no shellfish, I'm allergic" became
  only the diet). The prompt now says each fact in a sentence is its own
  statement, with that sentence as the example.

- Forgetting by description ("forget that Maya is allergic to shellfish")
  withdrew nothing when the user's name statement was not among the
  candidates, because the selector could not tell that statements about
  "user" were about Maya. The request now reaches it with the user's name
  read as "the user".

- `recall setup` with an extraction model failed its own launcher check,
  which required two tools only the typed surface serves. The check now asks
  for the tools the saved setup serves.
- Setup asked its questions whenever stdin was a character device, including
  `/dev/null`. It now asks only at a real terminal, and end of input answers
  no to copying memory.

## [0.19.0] - 2026-10-14

### Added

- A PostgreSQL backend, `backend/pgvector`, chosen with
  `recall -backend pgvector`. It reads the connection string from
  `DATABASE_URL` and a password from `PGPASSWORD`. It supports everything
  polign_db does except `recall setup`: exact histories, evidence reads,
  keyword search through PostgreSQL full-text search, cached reads through a
  per-collection revision, and agent leases, so `recall mcp -agent` works.
  Each collection is a table in a `recall` schema, created on first write.
- The conformance suite in `backendtest` now also checks text search,
  watermarks, leases and agent resume, skipping each on a backend that does
  not offer it. `backendtest.Collection` names a fresh collection per call.

### Changed

- The extraction model sees what memory holds. `Client.RememberText` passes
  the current beliefs (the ones the text is about first, then the newest,
  at most 64, notes left out) to the extractor, which reads them with
  `recall.Held(ctx)`, and the bundled
  extractor lists them in its prompt under one rule: a statement that
  updates one of them is filed under that fact's predicate, or names it in
  `replaces`, which the extraction schema now carries. Before this, "I've
  moved to the UK office" after "works in the Germany office" could land
  under a second predicate and replace nothing. One read per `remember`.
  The prompt also says that paired predicates replace only a word-for-word
  value, so a reversal copies the listed value instead of rewording it, and
  that every listed belief the statement makes untrue goes in `replaces`,
  since one fact can be held under two predicates. Measured on
  `eval/corrections` (68 hand-written cases, Opus 5.5 extracting, same day,
  same model on both builds): corrections made 39/39 against 20/40 without
  this change; traps left alone 27/27 against 27/27; one case on each side
  missed its setup. A second run of the final build scored 37/39 and 27/27,
  and its two misses passed three of three on retry.
- A model proposal that cites no evidence is admitted with the whole text
  as its evidence when the text fits the evidence limit; one whose quote is
  off only by case or surrounding space gets the exact excerpt. Before
  this, both were dropped without a trace, and a fact the text plainly
  stated went unrecorded. A quote the text does not contain still drops the
  proposal.
- `eval/corrections` checks the exact values the setup filed, not a word:
  a correction passes when none of them is still held, a trap when all of
  them are. Its read client asks for the typed tools, which 0.18.0 stopped
  serving by default.
- The Python client runs the `recall` binary named by `RECALL_BIN` before
  the wheel's own. The corrections eval documented the variable; nothing
  read it.
- The predicate table an agent or extractor is shown lists a catch-all
  predicate (`detail`, `note`, or one described as holding what no other
  predicate can) last, and `detail` says so, so a fact with a predicate of
  its own is not filed under it.

## [0.18.0] - 2026-10-13

### Changed

- `recall mcp` and `recall serve` serve the text-only tools by default:
  `remember(text)`, `recall(question)` and `forget(text)`, with writes
  defining predicates as they go. Give `-extract-model` so the server works
  out the facts; without one, text is kept as written and replaces nothing,
  and the server's instructions say so. `-typed` (`RECALL_TYPED=1`) serves
  what every release before this one served: the typed tools over the starter
  registry or `-predicates FILE`, with `-open` letting writes add predicates.
  `-predicates FILE` fixes the vocabulary on either surface. `-text` is
  accepted and does nothing. Setups made by `recall setup` are unchanged: a saved model serves
  the text-only tools, none serves the typed tools with the agent naming
  predicates, and `recall setup -typed` keeps the typed tools with a model
  saved.
  Measured on the LongMemEval user-facts subset (267 questions, gpt-4o-mini
  extraction, gpt-4o reader and judge): the open vocabulary answered 79.4%
  against 81.3% for the hand-tuned registry (p=0.36), retrieved better
  (nDCG@5 80.2 against 75.7) and abstained less (80.0% against 93.3% on 15
  questions: one answer the judge scored differently in the two runs, and one
  fact filed under a predicate whose value dropped who gave the gift).
- `recall setup` at a terminal asks which extraction model to use, listing
  none, a hosted model for each provider key in the environment and every
  local Ollama model that generates text; an empty answer means none. It never
  picks one itself, and a setup that already saved a model, was given
  `-extract-model`, or has no terminal is not asked.

## [0.17.0] - 2026-10-12

### Added

- `-kubernetes-sandbox-claims` (`RECALL_KUBERNETES_SANDBOX_CLAIMS=1`): with
  agent-sandbox, the agent is the name of the SandboxClaim that owns the pod's
  Sandbox, found by following controller owner references pod -> Sandbox ->
  SandboxClaim. Deleting a claim and creating it again under the same name
  gives the new pod the old agent's memory, and no label is needed. A Sandbox
  with no controller falls back to `-kubernetes-agent-label`, then the pod's
  name. A Sandbox still owned by a SandboxWarmPool is refused until it is
  claimed, and each hop checks the referenced UID, so a pod left from a
  deleted claim gets no key. The server needs `get` on pods,
  `sandboxes.agents.x-k8s.io` and `sandboxclaims.extensions.agents.x-k8s.io`.

### Changed

- Keys minted from a Kubernetes workload token are never renewed. `POST
  /v1/keys/renew` answers `409 renew_with_token` and the workload exchanges
  its projected token again, which `recall connect` and the Python client
  already do when a renewal is refused. A key copied out of a pod therefore
  dies at its TTL, and nothing can extend a deleted pod's key. Key views
  carry `renewable`.

### Fixed

- `docker build` from the repository root no longer sends `eval/` as build
  context; a `.dockerignore` keeps the context to the Go source.

## [0.16.0] - 2026-10-11

### Added

- `recall serve`, Recall's own front door: the memory tools over HTTP, for
  many callers at once. Each caller's key names one namespace, each namespace
  has its own collection derived from its name, and the backend's credentials
  stay with the server. `POST /mcp` is MCP over streamable HTTP (one JSON-RPC
  message per request) and `POST /v1/<verb>` takes a tool's arguments as the
  body. A request that names a namespace, session or agent its key does not
  carry is refused with `namespace_mismatch`.
- Recall keys, `rcl_<id>_<secret>`, kept hashed in a control collection beside
  the memory on any backend that reads by id. Records are written once,
  renewal rewrites the expiry, and revocation writes a tombstone that is never
  overwritten, so no compare-and-swap is needed. `recall key create | list |
  revoke` manages them against the backend; an admin key manages them over
  HTTP (`POST`/`GET /v1/keys`, `DELETE /v1/keys/<id>`) and any key renews
  itself with `POST /v1/keys/renew`. `-bootstrap-key-file` registers one admin
  key at start, idempotently. `-auth-cache-ttl` bounds how long a revoked key
  is still accepted; `-keys-file` still adds static keys.
- `recall serve -kubernetes`: a pod exchanges its projected service account
  token (audience `recall`) at `POST /v1/auth/kubernetes` for a short-lived
  key. The server reviews the token with the API server, takes the tenant from
  the service account's namespace (or a label named by
  `-kubernetes-tenant-label`) and the agent and session from the pod name the
  token is bound to, and mints a key for `<tenant>:<pod>` fixed to that agent.
  Nothing in the identity comes from the client, so a pod can only get a key
  for itself and only resume itself. Keys last `-kubernetes-key-ttl` (default
  15 minutes) and the pod renews them. `-kubernetes-agent-label` names a pod
  label that carries the agent's name instead, for pods a pool hands out under
  generated names; the namespace stays `<tenant>:<agent>`.
- `recall connect`: MCP over stdio for the agent, HTTP to a `recall serve` for
  the rest. It forwards every message to the server's `/mcp`, with a key from
  `RECALL_API_KEY` or a projected token from `RECALL_TOKEN_FILE` exchanged at
  start, renewed past half its lifetime, and exchanged again after a 401. A
  workload needs `RECALL_URL` and one credential, nothing else.
- Python: `Client(url=..., api_key=...)` or `Client(url=..., token_file=...)`
  talks to a `recall serve` over HTTP instead of starting a process, with the
  same token exchange and renewal as `recall connect`. `Client.from_env()`
  reads `RECALL_URL` and the credential variables and falls back to a local
  process, so one program runs unchanged on a laptop and in a sandbox. Over
  HTTP the server decides text mode and whether the resume tools exist; the
  client reads that at connect time.
- `docs/memory-api-v1.md`, the versioned Memory API contract: operations,
  identity envelope, response fields, registry rules, the Resume API, the
  backend capability matrix, migration format, transports and credentials. A
  test in `cmd/recall` checks its tool tables against the tools `recall mcp`
  serves, so the document cannot drift from the code.

### Changed

- The same value held under another predicate is reported as `elsewhere`
  everywhere: `Memory.Elsewhere` in Go (was `Also`), `elsewhere` in the MCP
  text `recall` tool and in Python's `Memory` (was `also`), matching
  `Belief.Elsewhere` and the typed `recall` tool.

## [0.15.0] - 2026-10-11

Memory no longer stops at the predicate a fact was filed under. A statement
can end a belief filed elsewhere, reads show the same value wherever it is
held, and nothing is withdrawn by guesswork: every correction is either a
registry rule or an explicit statement, and what cannot be withdrawn is
reported rather than dropped.

No model proposes corrections. Recall applies the registry's rules, shows the
candidates that may conflict, and lets the agent confirm the rest.

```text
remember(user, likes, mangoes)
remember(user, dislikes, mangoes)      -> superseded: [likes: mangoes]
recall(user, goal)                     -> run a marathon   elsewhere: [did: run a marathon]
remember(user, did, "run a marathon", replaces=[goal: "run a marathon", goal: "learn piano"])
                                       -> replaced: [goal: run a marathon]
                                       -> unreplaced: [goal: learn piano]
```

### Added

- Exclusions: a registry entry lists the predicates it contradicts value
  for value under `excludes` (`likes` and `dislikes`, `owns` and `gave_away`).
  A value stated under one replaces the same value under the other; the
  later statement wins, and the displaced value is reported under `replaced`
  and `superseded` with its `predicate`. It is a rule applied when the log is
  read, so it covers statements written before the pairing was declared, and
  no model is asked. `list_predicates` shows what each predicate excludes.
- `historical` on a registry entry marks a predicate that records what
  happened. Its values are never withdrawn by a correction, through an
  exclusion or `Replaces`, only by forgetting. The `personal` starter pairs
  `likes` with `dislikes` and marks `did` historical.
- Explicit corrections: `RememberRequest.Replaces` (and `Proposal.Replaces`)
  name beliefs of the same subject, under any predicate, that a statement
  makes untrue. Each one still believed is withdrawn by a retraction in its
  own history linked to the statement (`Event.ReplacedBy`); the new belief
  lists it under `Replaced` with its `Predicate` (`Event.Replaces` keeps the
  snapshot), and `RememberResult.Superseded` reports it. Beliefs that do not
  hold, notes, later statements, and historical predicates are listed in
  `RememberResult.Unreplaced` instead. Restating a belief with a correction
  writes it again with the correction, which also completes an interrupted
  write.
- `RememberRequest.Related` returns `RememberResult.Related`: the subject's
  current beliefs under other predicates that may conflict, same value
  first, then closest in meaning. The MCP `remember` tool returns them on
  every typed write and accepts `replaces`, so the agent decides and confirms.
  No model proposes corrections.
- Reads across predicates: each belief a client read returns lists under
  `Belief.Elsewhere` the subject's current beliefs under other predicates
  holding the same value, whatever its capitalization. `Ask` and the MCP
  text tools report it as `also`; the MCP `recall` tool returns `elsewhere`.
  Covers the first 10 typed beliefs, runs the lookups side by side, uses the
  materialized cache, and never fails a read. `Query.NoElsewhere` turns it
  off.
- The model extractor files a statement that denies, reverses, or ends
  something under the predicate that contradicts the earlier one, with the
  same value wording, instead of coining a negated predicate.
- `Client.Ask` tells an earlier belief from another predicate whole ("user
  likes: mangoes").
- Events carry a derived `value_key` metadata field (not part of the event or
  its digest); the Qdrant backend indexes it in new collections.
- `eval/corrections`: 40 corrections across predicates and 28 lookalikes,
  run through the product path with any extraction model.
- Python: `remember(..., replaces=[...])`, `RememberResult.related` and
  `unreplaced`, `PriorValue.predicate`, `Belief.elsewhere`, `Memory.also`.

### Changed

- Audit bundles that rely on exclusions are written as `recall-fold-v4`, and
  bundles containing correction links are `recall-event-v3`, checksummed with
  the new `DigestV4`. Others keep their older versions.

## [0.14.0] - 2026-10-10

### Added

- Open vocabulary: with `Config.Open`, a write may name any predicate, and the
  first write that names one defines it in the registry log (snake_case name,
  type from the first value, single-valued unless `RememberRequest.Cardinality`
  says multi). The registry may be empty. `Client.Vocabulary` lists what is
  defined, `RememberText` offers it to the extractor and files predicates a
  proposal coins, and proposals may carry `cardinality` and `description`.
  When two clients define one name at once, the first recorded definition
  wins.
- An open client matches a new predicate name to an existing one before
  defining it, by embedding similarity at `Config.MatchThreshold` (default
  0.9; negative turns it off), only within the same stored type and, when
  the write names one, cardinality. A match is recorded as a merge, events
  keep the name they were written under, and `Client.Split` undoes it.
  `Client.Merge` merges two predicates by hand. `eval/predicate-matching`
  measures the threshold.
- `Client.Redefine` records a retroactive definition that applies to a
  predicate's whole history, so a wrong cardinality is corrected for present
  and as-of answers alike.
- `model` extractors coin predicates for an open client: the prompt lists the
  predicates in use and the schema drops the fixed list. Extractors can tell
  through `recall.OpenVocabulary(ctx)`.
- `RememberText` records what a model extraction proposed beside the episode
  (reserved subject `recall:extraction`, left out of answers and audits) and
  replays it when the same text is remembered again, so a retried write files
  identically and restated text does not cost a model call.
- `Client.ForgetText` withdraws the beliefs a request in words names, chosen
  by a `Selector`; `model.Extractor` is one. It offers kept texts only when no
  fact matches, so forgetting one fact never withdraws a text holding others.
- `recall mcp -text` serves text-only tools, `remember(text)`,
  `recall(question)` and `forget(text)`, with no predicates in any tool,
  instruction or answer; it needs `-extract-model` to file statements and
  implies `-open` unless `-predicates` is given. `recall mcp -open` keeps the
  typed tools with an open vocabulary; `RECALL_OPEN=1` turns it on for clients
  that start the server themselves.
- `recall setup -extract-model` saves a model, and the saved setup then serves
  the text-only tools. New setups get an open vocabulary. Setup never picks a
  model itself; without one it lists the local Ollama models it finds.
- `Client.Ask` answers a question with current beliefs as sentences, leaving
  out texts that statements were filed from. `Client.Explain` and
  `recall explain <question>` (and an `explain` tool on the typed surface) say
  why a belief is held.
- A `personal` starter registry of generic relations (`likes`, `did`, `owns`,
  `relationship`, `plans`, `status`, `amount`, ...). An open server with no
  predicates file starts from the coding and personal starters, and the
  open-vocabulary extraction prompt asks the model to reuse them and to coin
  only short relations with no value in the name.
- `recall skill` explains both tool surfaces and open servers.
- Fold version `recall-fold-v3` for audit bundles whose registry log uses a
  retroactive definition, a merge, or a second automatic definition of one
  name. Other bundles are still written as `recall-fold-v2`, with unchanged
  checksums.

### Changed

- The default (typed) MCP tool list gains a read-only `explain` tool.

## Python client 0.14.0 - 2026-10-10

- `Client(text=True)` uses the text tools (`recall mcp -text`):
  `remember(text=...)` returns a `TextResult`, `ask(question)` returns
  `Memory` sentences with what each replaced, and `forget_text(...)` withdraws
  what a description names. Typed calls raise `ValueError` on a text client.

## [0.13.0] - 2026-10-09

### Added

- A Qdrant backend, `github.com/Polign/recall/backend/qdrant`, over Qdrant's REST API
  with no new module dependencies. Event IDs are stored as UUIDv5 point IDs
  with the original ID in the payload; each collection is created, with
  payload indexes on the fields Recall filters on, at its first write. It
  supports `Get` but not leases, watermarks, or text search; the README lists
  what each gap means. Agent resume works on it only with `Unleased: true`.
- Backends register by name: `recall.RegisterBackend`, `OpenBackend`,
  `LookupBackend` and `Backends`, in the style of `database/sql` drivers. The
  `polign` and `qdrant` packages register themselves when imported, each with
  its default URL and the environment variables it reads.
- `recall -backend <name>` (or `RECALL_BACKEND`) serves memory from any
  registered backend; `-backend qdrant` reads `QDRANT_URL` and
  `QDRANT_API_KEY`. `-agent` is refused on a backend without leases, which
  includes Qdrant.
- `github.com/Polign/recall/backendtest`, a conformance suite any backend can
  run against a live database: exact totals, a stable ordered prefix,
  filters, search, `Get`, and a full `Client` round trip.

## Python client 0.13.0 - 2026-10-09

- The bundled `recall` binary is 0.13.0, which adds `-backend qdrant`.

## [0.12.0] - 2026-10-08

### Added

- The `recall` binary: `recall mcp` serves the memory tools (and, with
  `-agent`, the agent resume tools) over MCP; `recall setup` configures a
  connection or a managed local polign-server and installs the Claude plugin;
  `recall doctor` checks a saved setup; `recall skill` prints the agent guide.
  It is the server that used to ship inside polign_db as `polign mcp
  -memory-only` and `polign recall`, moved here so a Recall change releases
  with a Recall tag alone. It reaches polign_db only through its HTTP API.
- Release archives for Linux, macOS and Windows on amd64 and arm64, with SBOMs
  and a Sigstore-signed checksum manifest, and `brew install polign/tap/recall`.
- One `vX.Y.Z` tag now releases the Go module, the binary and the Python
  package together. The separate `python-vX.Y.Z` tags are retired.
- The `recall` tool takes `observed_after` and `observed_before`, and every
  belief it returns carries `days_ago`, as polign_db 0.13.0's tool did.
- `recall mcp` without `-url` or `POLIGN_URL` serves the connection `recall
  setup` saved, and without one connects to `http://localhost:23000`. An
  explicit `-config-dir` always means the saved connection.

## Python client 0.12.0 - 2026-10-08

- `polign-recall` ships as one wheel per platform with the `recall` binary
  inside, installed next to `python`, plus a pure wheel for every other
  platform. The client runs that `recall`, then one on `PATH`, and without
  either falls back to `polign mcp -memory-only` from polign_db 0.13 or
  earlier. `polign_db` stays a dependency for `polign-server`, which a managed
  local store runs.
- Published from the `vX.Y.Z` release workflow (release.yml) instead of
  python-publish.yml.
- `recall(observed_after=, observed_before=)` keeps only beliefs stated in
  that span.
- `Belief.days_ago`: whole days between when a belief was stated and `as_of`
  (or today). `None` from an older server that does not send it.

## [0.11.0] - 2026-10-08

### Added

- A search that names a time looks there first. "What did I plant two weeks
  ago", "who gave me jewelry last Saturday" and "what did I watch in January"
  now search the span the phrase points at, read relative to `AsOf`, before
  searching everywhere. Matches from that span take the leading ranks and
  nothing is dropped. On the user-fact questions of LongMemEval_S this took
  accuracy from 77.5% to 80.5%, and temporal questions from 68.9% to 76.7%,
  with no change in latency. `Query.NoTimeHint` turns it off.
- `Query.ObservedAfter` and `Query.ObservedBefore` keep only beliefs stated in
  a span, both inclusive.

## Python client 0.10.0 - 2026-10-05

- `Belief.replaced`, a tuple of `PriorValue`: what each belief replaced.
- Requires `polign_db` 0.12.0 or later, the first whose `recall` tool returns
  `replaced`.

## [0.10.0] - 2026-10-05

### Added

- Reads deliver corrections. Every `Belief` now carries `Replaced`, the values
  it displaced when it was asserted, each with its source, the time it was
  stated, and its event id. An agent that asks what is believed gets the
  current value and the correction behind it in one call, without a separate
  `History` read. It goes back one step, a multi-valued predicate never
  replaces anything, and restating the current value keeps the correction it
  made. The MCP `recall` tool returns it as `replaced`.

### Compatibility

- polign-recall 0.5.0 and earlier fail on a field they do not know, so they
  cannot read beliefs from a server built on this release. 0.6.0 and later
  ignore it.

## Python client 0.9.0 - 2026-10-04

The Python client now shares the Go library's version number.

- `remember(text=...)` no longer needs `statements`. Without them, the server's
  extraction model proposes the statements in the text. Statements your agent
  passes are still used as given, and the model is not called.
- `Client(extract_model="provider:model")` names that model, for example
  `"anthropic:claude-opus-5-5"`, `"openai:<model>"`, or `"ollama:<model>"`.
  `POLIGN_EXTRACT_MODEL` in the environment does the same.
- Requires `polign_db` 0.11.0 or later, the first whose `polign mcp` takes
  `-extract-model`.

## [0.9.0] - 2026-10-04

### Added

- Extraction by a language model. The new `model` package is an `Extractor`
  that proposes the statements in a text, so `RememberText` can be given text
  alone. `model.Parse("anthropic:claude-opus-5-5")` and `model.NewExtractor`
  build it. Anthropic models are called through the Anthropic Go SDK; OpenAI,
  Ollama, and other endpoints that speak the OpenAI chat completions API are
  called over HTTP. The model can name only registered predicates and must
  quote its evidence from the text; the registry and the fold decide what is
  stored, as for any other extractor.
- `Registry.AdmitProposals` keeps the proposals `RememberText` would accept and
  drops the rest, reading numbers and booleans written as strings. An extractor
  whose model cannot be asked to correct a refused batch uses it, so one bad
  proposal does not cost the others.
- `ObservedAt(ctx)` gives an extractor the time `RememberTextAt` was given, so
  relative dates such as "last week" resolve against when the text was said.
- Starter registries. `StarterRegistry(name)` returns a ready-made registry for
  `coding`, `support`, `sales`, or `voice` agents, and `StarterNames()` lists
  them. `DefaultRegistry()` is the coding one, unchanged. The same registries
  are in `registries/` as JSON.
- Three value types. `enum` accepts one of the predicate's `allowed` values and
  names them when it refuses another. `date` accepts a day or an RFC3339 time
  and can be filtered with `Query.ValueAfter` and `Query.ValueBefore`. `ref`
  holds the name of another subject.
- Reads across refs. `Query.RefersTo` returns the current beliefs whose ref
  value is a given subject. `Query.FollowRefs` adds what is believed about each
  subject a returned ref names, one step, with `Belief.Via` naming the ref.
- Registry changes are recorded in the log. `Client.SyncRegistry` writes one
  event for each predicate whose definition changed, and `Client.RegistryLog`
  reads them back. A cardinality change applies from the moment it is recorded,
  so `AsOf` reads from before it answer as they did then.
- Renames. A predicate lists its former names in `aliases`. Events under an old
  name fold with the new one, and a write to an old name is stored under the
  new one.
- `ErrRegistryMismatch`. Once a store has a recorded registry, a client whose
  registry disagrees on a predicate's cardinality or value type, or still uses
  a renamed name, is refused until it is corrected or calls `SyncRegistry`.
- Audit bundles carry the recorded registry changes in `registry_log` and
  replay under them. Bundles without one verify and replay as before.

### Changed

- `Predicate` has two new fields, `Allowed` and `Aliases`. Code that builds a
  `Predicate` without field names, or compares two with `==`, no longer
  compiles. Use field names and `reflect.DeepEqual`.
- Each client reads the store's registry events once, then at most every 30
  seconds. This is one extra listing per client, not per call.
- A stored value is checked against its predicate's stored type (text, number,
  or boolean) when read, no longer against the full rule for new writes. This
  keeps a value readable after its enum drops it.

## Python client 0.6.0 - 2026-09-30

- `recall(with_sources=True)` returns each belief's `evidence`, `evidence_id`
  and `source_text`, the excerpt and the whole text it was drawn from;
  `remember(text=...)` returns the episode note as `episode`.
- Beliefs and events ignore fields they do not know, so a newer server cannot
  break decoding.
- Requires `polign_db` 0.10.0 or later, the first whose `recall` tool accepts
  `with_sources`.

## [0.8.0] - 2026-09-30

### Added

- Statements remembered from text keep what they were drawn from.
  `RememberText` first keeps the whole text as a note (the episode, returned as
  `ExtractionResult.Episode`), then writes each statement with its quoted
  excerpt as `Evidence` and the episode as `EvidenceID`. Beliefs carry both.
  The excerpt is part of the statement's searchable text, so a fact is also
  found by the words it came from.
- `Client.Events` reads events by id, through the optional `GetBackend`
  (implemented by the Polign backend with its batch read), so a caller can
  follow a belief's `EvidenceID` to the whole text.
- Audit bundles record events as `recall-event-v2` and checksum them with
  `DigestV3`, which also covers `Evidence` and `EvidenceID`. `recall-event-v1`
  bundles and `sha256:v2:` digests still verify.

### Changed

- `RememberText` always keeps the text as a note about `DefaultSubject`, even
  when every proposal is filed. Before, the text was kept only when nothing
  could be filed. `Results` keep their order and contents.

## Python client 0.5.0 - 2026-09-29

- `remember` takes `observed_at` (an RFC3339 string or an aware `datetime`)
  to record statements made earlier, such as an imported conversation.
- Requires `polign_db` 0.9.0 or later, the first whose `remember` tool
  accepts `observed_at` and whose recall ranks by the query with BM25.

## [0.7.0] - 2026-09-29

### Added

- Semantic recall uses the backend's lexical (BM25) search when it has one,
  through the optional `TextSearchBackend` (or `TextSearcher` for `NewStore`).
  The Polign backend implements it with Polign's segment text index. With the
  built-in lexical embedder, the text ranking leads and vector hits it lacks
  follow; with a model embedder the two rankings are fused evenly. On a
  LongMemEval-S subset, recall over stored conversation turns found an answer
  session in its top ten for 98% of questions, up from 62% with the hashed
  vectors alone.
- `RememberRequest.ObservedAt` and `Client.RememberTextAt` record statements
  made earlier, such as an imported conversation. Observation time decides
  what holds, so statements written out of order still supersede in the order
  they were made, and `AsOf` answers for their period. Times more than a
  minute in the future are refused.
- Every event stores its searchable text under the `text` metadata key
  (`TextField`). Events written before this release have none, so only the
  vector search reaches them.

### Fixed

- Semantic recall ranks beliefs by the query. It used to rank subject and
  predicate pairs, then return each pair's values in the order they were
  written, so a query that reached a multi-valued pair came back with that
  pair's oldest values whatever it asked. Every note shares one pair, which
  made `recall(query=...)` over notes return the same oldest notes for any
  question. A multi-valued pair now returns only the values whose own events
  the search matched, best first. A single-valued pair still answers with its
  current value, ranked by its best-matching event. Naming both subject and
  predicate still returns the whole pair.

## [0.6.1] - 2026-09-26

### Added

- `Turn.Brief`, a shorter form of a turn for the resume briefing. A harness
  that records a tool call can keep the call whole in `Content` and give the
  briefing a form with long arguments elided.

### Changed

- The resume briefing's header is one sentence and no longer tells the agent
  to update its working state. Every model call after a resume carries the
  header, and that standing instruction led agents resumed early in a run to
  record a note after every action, doubling the cost of those runs. When to
  take notes is left to the tool descriptions and the harness's own prompt.

## [0.6.0] - 2026-09-26

### Added

- `Client.Resume` resumes an agent from its own records instead of a
  snapshot. It takes the agent's lease and returns an `Agent` whose
  `Resumed()` context holds the working state, pointers, recent turns,
  relevant memories and stored-output references within a token budget, and
  a `Briefing` to hand the model.
- `Agent` writes those records: `UpdateWorkingState`, `Milestone`,
  `RecordTurn`, `StoreOutput`, `SetPointer` and `RemovePointer`, with
  `WorkingStateHistory`, `RecentTurns`, `FetchOutput` and `Pointers` to read
  them back. Records go in a collection of their own.
- `LeaseBackend`, with `ErrLeaseHeld`, `ErrLeaseLost` and
  `ErrLeaseUnsupported`, keeps one process per agent. The Polign adapter
  implements it over the server's lease API.
- `polign.StatusError.NotFound` reports a 404.
- `Turn.MessageID` keeps a harness's own id for a message, so a harness that
  restores its message history after a resume can tell recorded messages
  from new ones.
- `ResumeRequest.Deferred` returns the context without taking the lease, so
  a process replacing a crashed one can start at once. `Agent.AcquireLease`
  takes the lease later and picks up anything written in between; writes
  before it fail with `ErrLeaseNotHeld`.

Leases need Polign 0.8.0 or later; an older server answers
`ErrLeaseUnsupported`. Everything else works with the servers 0.5.0 did.

## [0.5.0] - 2026-09-25

### Added

- Statements that fit no predicate are kept instead of dropped. Every registry
  now accepts `note`, a multi-valued text predicate, even when the registry
  does not list it. A registry that defines `note` itself must keep it `multi`
  and `string`.
- `RememberText` keeps the whole text as a note, once per subject, when a
  proposal names an unregistered predicate or when there are no proposals (the
  subject is then `user`). Those proposals come back in the new `Unfiled` field.
  Before, an unregistered predicate rejected the whole batch.
- `Client.Promote` files a note under a typed predicate: it writes the typed
  memory, then withdraws the note.
- `recall-audit -notes` prints only the notes in a bundle.

### Changed

- Recall returns typed memories ahead of notes on the same page.
- The error for an unregistered predicate in typed `remember` now says to use
  `note` when nothing fits.
- The Go implementation now lives in `internal/engine`, with public aliases
  preserving the supported API and method sets. Reflection reports the
  internal package as the defining path of those types.

## Python client 0.4.1 - 2026-09-26

- `record_turn(brief=...)` keeps a shorter form of a turn for the resume
  briefing, and `Turn.brief` reads it back.

## Python client 0.4.0 - 2026-09-26

- Requires `polign_db` 0.8.0 or later, the first with `polign mcp -agent`.
- `Client(agent=True)` runs `polign mcp -agent` and adds `resume`, which
  takes an agent's lease and returns a `ResumedAgent` with its rebuilt
  `ResumeContext`. The agent writes its working state, turns, outputs and
  pointers through it, and releases the lease on `release()`, on leaving a
  `with` block, or when the client closes.
- A resume refused because another process holds the agent raises
  `RecallError` with code `"lease_held"`; a write after another process took
  the agent over raises code `"lease_lost"`.
- `resume(defer_lease=True)` returns the context without waiting for a
  crashed process's lease. `ResumedAgent.acquire()` takes it later (False
  while it is still held), and writes before that raise code
  `"lease_not_held"`. `ResumeContext.lease_held` and
  `ResumedAgent.lease_held` say which state the agent is in.
- `record_turn(message_id=...)` keeps the harness's id for a message with
  the turn, and `Turn.message_id` reads it back.
- New types: `ResumeContext`, `ResumedAgent`, `WorkingState`, `Turn`,
  `Output`, `OutputRef`, `Pointer`. `Client.agent_enabled` says whether a
  client can resume.
- Closing a client opened with `agent=True` ends the MCP session by closing
  its input first, so the server hands leases over instead of leaving them to
  expire.

## Python client 0.3.1 - 2026-09-25

- `ExtractionResult.unfiled` lists proposals kept as notes because no
  registered predicate fit them.
- Requires `polign_db>=0.7.2` on supported wheel platforms so an install
  includes the matching note-aware CLI.

## Python client 0.3.0 - 2026-09-20

- `pip install polign-recall` is now the whole install. It depends on the new
  `polign_db` package, which ships the `polign` CLI and `polign-server` as
  platform wheels (Linux, macOS and Windows on x86_64 and arm64). The client
  runs that binary, then falls back to `polign` on `PATH`.
- `Client(local_dir=...)` keeps the database on the same machine: it starts a
  background `polign-server` for the directory through `polign recall setup
  -local`, shares it between processes, and ignores any `POLIGN_URL` or
  `POLIGN_API_KEY` in the environment. Linux and macOS.

## [0.4.0] - 2026-09-13

Correctness release from a full review of 0.3.0. **The fold version is now
`recall-fold-v2`**: a retraction sharing an instant with the assertion it
withdraws now sorts after it, where v1 ordered that tie on the event id. The
same log can fold differently under the two, so `Replay` refuses a v1 bundle
rather than answering from it, and now names which version moved.

### Fixed

- Materialized beliefs no longer fail a read they cannot verify. The revision
  covers the whole collection, so a write to an unrelated pair moved it and
  aborted a correct read with an incomplete-history error. Every problem reading
  the revision, including an unsettled one, an unreadable one and an empty one,
  now degrades to the uncached fold, which is always correct.
- A write invalidates its own pair, so a client reads its own writes back even
  when the backend revision lags or repeats. Cached entries also expire after 30
  seconds, bounding the staleness a revision that under-reports can cause.
- The Polign adapter treats 501, and a 200 carrying no watermark, as "endpoint
  not supported" rather than failing the read.
- `Forget` withdraws a belief whose event is stamped later than the writer's own
  clock. It previously folded at that clock, saw nothing held, reported success
  and wrote nothing, so the belief reappeared as the clock caught up. `Remember`
  deliberately keeps the writer's instant, because observation time decides what
  is believed, but it no longer shares an instant with an existing event.
- Broad recall no longer returns one belief twice when the log holds a subject
  that is not normalized. Audit replay groups on the same normalized pair, so it
  reproduces what the store answers.
- `NewStore` records its registry validation and every operation returns it. An
  invalid cardinality previously folded a multi-valued predicate as single and
  surfaced much later as a malformed audit.
- The cold-collection fallback is back in bounded exports, so a failover node
  reading from S3, GCS or Azure degrades to filtered search instead of failing.
  It is deliberately absent from complete-history reads, which exist to refuse a
  truncated log.
- Python client: a write to a server that has stopped reading is now bounded. It
  could block forever while holding the lock `close()` needs, so no other thread
  could recover the client. Server notifications no longer end the session, and
  a missing binary raises `RecallError` as documented rather than `OSError`.

## [0.3.0] - 2026-09-12

- Default registry with 15 predicates for preferences, identity, and project facts.
- `RememberText` proposal pipeline: the calling agent supplies extracted facts
  and exact evidence quotes; the registry validates the entire batch before the
  fold resolves each write. Partial storage failures report completed results.
- Built-in, versioned lexical feature hashing for memory without an embedding
  service or a second model runtime. Exact typed memory requires no model.
- Optional bounded materialized belief view keyed by a backend-visible log
  watermark, with late-arrival, overwrite, and future-event invalidation.
- Polign HTTP watermark adapter; older servers fall back to uncached reads.
- Python client `polign-recall` v0.1.0 over the existing MCP stdio transport,
  with typed results, timeout handling, and no automatic write retries.
- Claude Code Recall plugin v0.1.0 in `Polign/polign`, using the memory-only
  MCP surface in Polign v0.6.4. That server release also contains complete
  cold-history support.

The Go library's prior v0.1.0, v0.2.0, and v0.2.1 tags are preserved. Python and
the plugin have independent version lines. This release also includes the
context-aware client, public HTTP adapter, and audit bundles previously on main.
