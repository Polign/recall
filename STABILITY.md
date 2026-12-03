# Stability

Recall is at 0.x. This file says which parts you can build on today without
being broken by a release, which parts are still moving, and what has to be
true before 1.0.

## Stable

These surfaces do not change in a way that breaks existing users within 0.x,
and 1.0 carries them unchanged. Additions are allowed: new tools, new optional
arguments, new fields, new backends. Removals and renames are not.

| Surface | What is covered |
|---|---|
| Stored records | The event format (`recall-event-v3`), the fold rules (`recall-fold-v4`), and the agent records (working state, turns, pointers, outputs, actions). A store written by any 0.x release is read by every later release. New fields may appear; existing fields keep their meaning. |
| Backend storage layouts | How the polign_db, PostgreSQL, MongoDB, Qdrant and local backends lay records out in their databases. A database written by any 0.x release is read by every later release without a migration. The PostgreSQL and MongoDB backends record a storage format per collection from 0.28.0, and a release that meets a newer format than it knows refuses that collection rather than misread it. |
| Audit bundles | The bundle format and `recall-audit`, which replays a bundle offline. A bundle exported today verifies with every later verifier. |
| MCP tool contract | The tool names, required arguments and read-only marks of the memory tools in [docs/memory-api-v1.md](docs/memory-api-v1.md). A test in the server fails when a served tool and the document disagree. The State API's tools are beta (below). |
| `recall serve` HTTP | `/mcp`, `/v1/remember`, `/v1/recall`, `/v1/forget`, `/v1/history`, `/v1/keys`, `/v1/auth/kubernetes`, and the response contract in the same document and in [docs/state-api-v1.md](docs/state-api-v1.md). The State API routes under `/v1/agent/` are beta (below). |
| Python client | The memory calls of `polign_recall.Client` (`remember`, `recall`, `forget`, `ask`, `history`, and the result types they return), as documented in [python/README.md](python/README.md). |
| Go memory API | The memory methods of `recall.Client` and the types they take and return: remember, recall, forget, history, events, audit export, the registry. |
| Configuration | The `recall` commands `mcp`, `serve`, `setup` and `doctor`, their documented flags, and the three database settings every backend and every command share: `-backend` / `RECALL_BACKEND`, `-url` / `RECALL_BACKEND_URL` and `-key` / `RECALL_BACKEND_KEY`, with a backend's other options as query keys on the URL. Recall's own settings under the `RECALL_` prefix: `RECALL_HOME`, `RECALL_COLLECTION`, `RECALL_PREDICATES`, `RECALL_EMBED_MODEL`, `RECALL_EMBED_URL`, `RECALL_EXTRACT_MODEL`. |

## Beta

These may change in a minor release. Every such change is listed in
[CHANGELOG.md](CHANGELOG.md) under a **Breaking** heading with what to do
about it, and the packages that depend on it (recall-langgraph, recall-livekit
and the rest) are released alongside.

| Surface | Why it is still moving |
|---|---|
| State API | The contract in [docs/state-api-v1.md](docs/state-api-v1.md): `Client.Resume`, the `Agent` methods, the `agent_*`, `begin_action`, `end_action` and `pending_actions` MCP tools, the HTTP routes under `/v1/agent/` and the `If-Lease` epoch they carry, `ResumedAgent` in Python, `RecallResume.durable` in recall-langgraph, and the wording of the briefing. Actions shipped in 0.21.0 and changed twice in their first week from what a real model did with them. The stored agent records are stable (above); the calls around them are not yet. |
| Backend interfaces for implementors | `recall.Backend` (Put, List, Search) is stable. The optional capability interfaces (`GetBackend`, `TextSearchBackend`, `WatermarkBackend`, `LeaseBackend`, `FencedBackend`) may gain methods, new ones may appear, and the conformance suite in `backendtest` may add checks a backend has to pass. Using a backend is stable; writing one is not yet. |
| Text extraction | Which facts the extractor draws from a passage, and the default model behind it, may change as the evaluations improve. What is stored, and how it is read back, does not. |

## Deprecated

Nothing is deprecated. The names deprecated in 0.23.0 were removed in 0.28.0,
and [CHANGELOG.md](CHANGELOG.md) lists what replaces each. Where 0.27 would
have used one, `recall` stops and names its replacement. That check stays in
1.0, so a late upgrade cannot open a different database unnoticed.

A setup file saved by a release before 0.23.0 is still read as it is, and
`~/.config/polign/recall` is still the home when it holds one. If either
changes, it is listed here first.

Removal happens in a minor release, under a **Breaking** heading in
[CHANGELOG.md](CHANGELOG.md) with the change to make.

## How changes are made

- A stable surface is deprecated for at least one minor release before it is
  removed, and never removed within 0.x once 1.0 is announced. After 1.0, a
  removal needs 2.0.
- Deprecating something means: it is listed under Deprecated above in the
  release that deprecates it, with its replacement and the earliest release
  that removes it; it warns once per process on stderr for as long as it is
  kept; and the release that removes it says so under a **Breaking**
  heading. Nothing is removed in a patch release.
- A beta surface may change in a minor release. Patch releases never change
  behavior on purpose; they fix bugs and ship security updates.
- Security fixes to the binaries and their dependencies ship as a patch
  release of the current minor.
- Every release is checked before anything is published: the test suite
  against polign_db, PostgreSQL, MongoDB and Qdrant, an upgrade test in which
  older releases write to every backend and this one carries on from what
  they wrote, `govulncheck` on the source and on the built binary, and a
  build and smoke test of the container image. These run in CI on every
  change, and again on the exact commit a release tag points at; the release
  publishes nothing unless they pass. The release also stops while any
  Dependabot alert is open.

## What 1.0 needs

1.0 is tagged when all of these hold, not on a date:

1. Four weeks with no breaking change to a stable surface above.
2. At least one team outside Polign running Recall for real work has upgraded
   across a release on the stable surfaces without changing their code.
3. The State API, which is part of the 1.0 promise, has gone the same four
   weeks with no breaking change and is listed under Stable.
4. The release checks above have been blocking CI for the whole period.
5. Nothing is listed under Deprecated above, so 1.0 ships one set of names
   and no deprecation warnings.

Until then, the version number says 0.x and this file says what that means.
