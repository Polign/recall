# Polign Recall

[![Polign/recall MCP server](https://glama.ai/mcp/servers/Polign/recall/badges/score.svg)](https://glama.ai/mcp/servers/Polign/recall)

Memory and state for AI agents, kept in a database you run.

Most agents forget everything when the conversation ends. The ones that
remember usually keep a pile of notes: when a user changes their mind, the old
fact and the new one sit side by side and the agent picks one. When the
process crashes, the work in progress is gone, and nobody can say whether the
email it was sending went out. Recall gives an agent memory and state that
survive the conversation and the process.

- **Facts with corrections**: what a user stated, where a new statement
  replaces the old one by a rule you can read, and the old one is kept
- **History**: what the agent believed on any date, how each belief changed,
  and what changed between two dates
- **Sources**: the message every fact came from, quoted word for word
- **Working state**: the agent's goal, plan, progress and notes to its next
  instance
- **Tool calls in flight**: each call recorded before it runs, so a crash is
  visible and the call is not repeated blindly
- **Shared memory**: many agents and processes on one memory, each inside its
  own namespace

Memory is what the agent knows. State is where the agent is. Recall is a Go
library, a `recall` binary that serves the same operations as
[MCP](https://modelcontextprotocol.io/) tools and as HTTP, and a Python
client. It stores everything in a database you run: polign_db, PostgreSQL,
MongoDB or Qdrant. Apache 2.0.

![Recall, mem0 and Zep answering questions about a user whose facts changed over nine months](docs/demo.gif)

One user over nine months, three homes, three employers, three work emails,
six questions, Claude Opus 5.5 extracting, answering and judging for all three
systems: Recall 18/18, mem0 18/18, Zep 12/18. Tokens to save one message:
Recall 3.0k, mem0 12.7k, Zep 14.7k.

Questions, bug reports and feature requests:
[GitHub issues](https://github.com/Polign/recall/issues).

## Table of contents

- [Getting started](#getting-started)
- [First use](#first-use)
- [Features](#features)
  - [Corrections](#corrections)
  - [History, as-of and diff](#history-as-of-and-diff)
  - [Sources](#sources)
  - [Forgetting](#forgetting)
  - [Vocabulary](#vocabulary)
  - [Search](#search)
  - [Agent state and resume](#agent-state-and-resume)
  - [Tool calls that survive a crash](#tool-calls-that-survive-a-crash)
  - [Looking at agents from outside](#looking-at-agents-from-outside)
  - [Serving many agents](#serving-many-agents)
  - [Audit bundles](#audit-bundles)
- [Architecture](#architecture)
- [Scenario: two agents, one customer, one revoked promise](#scenario-two-agents-one-customer-one-revoked-promise)
- [Guarantees](#guarantees)
- [Backends](#backends)
- [Benchmark](#benchmark)
- [Integrations](#integrations)
- [Stability](#stability)
- [Documentation](#documentation)
- [Usage statistics](#usage-statistics)

## Getting started

### Prerequisites

- One of pip (Python 3.10 or later), Homebrew, or Go.
- An agent host that speaks MCP, such as Claude Code, Cursor or VS Code, if
  you want an agent to use the memory. The Python client and the Go library
  need no host.

That is all. No account, no model and no API key are needed to start, and the
database is included.

### Install

```sh
pip install polign-recall          # the Python client, the recall binary, and the database it runs
brew install polign/tap/recall     # the same for Homebrew
go install github.com/Polign/recall/cmd/recall@latest   # the binary alone; it fetches the database on first use
```

### Connect an agent

```sh
claude mcp add recall -- recall mcp -write      # Claude Code
```

[Add to Cursor](https://cursor.com/en/install-mcp?name=recall&config=eyJjb21tYW5kIjoicmVjYWxsIiwiYXJncyI6WyJtY3AiLCItd3JpdGUiXX0%3D) ·
[Add to VS Code](https://vscode.dev/redirect/mcp/install?name=recall&config=%7B%22command%22%3A%22recall%22%2C%22args%22%3A%5B%22mcp%22%2C%22-write%22%5D%7D) ·
any other MCP host: command `recall`, arguments `mcp -write` ([details](docs/mcp.md)).
Without installing anything first, `uvx polign-recall mcp -write` runs the
same server, which is also how the
[MCP Registry](https://registry.modelcontextprotocol.io) entry
`io.github.Polign/recall` starts it.

### Where memory lives

With nothing configured, memory lives in a local database in
`~/.local/share/recall`, started on first use and shared by every agent on the
machine. The memories stay there after the agent exits. To keep memory in a
database you already run, see [Backends](#backends).

### Add a model (optional)

With a model configured, the agent passes plain text and Recall works out the
facts in it:

```sh
recall setup -extract-model anthropic:claude-haiku-5-5
```

Without one, the agent that calls Recall proposes the facts itself, or the
text is kept as written.

## First use

### From an agent

The agent discovers the tools through MCP. With a model configured, a first
exchange looks like this:

```text
You:   "I switched from helix to zed last week."
Agent: remember("I switched from helix to zed last week")
```

Later, in a different session, the agent asks before assuming:

```text
You:   "Open the config in my editor."
Agent: recall("which editor do I use?")
→ "user prefers editor: zed" (before: helix)
```

The answer carries the correction with it: zed, and that it replaced helix.
When you want something gone:

```text
You:   "Forget which editor I use."
Agent: forget("my editor")
```

### From a terminal

The same memory reads back from a shell, without the agent:

```text
$ recall history "which editor do I use"
user preferred editor
  believed now: user preferred editor: zed
  2026-09-01 10:00  stated, user_stated
      + user preferred editor: vim
  2026-09-20 10:00  replaced, user_stated
      - user preferred editor: vim
      + user preferred editor: emacs
  2026-10-05 10:00  replaced, user_stated
      - user preferred editor: emacs
      + user preferred editor: zed

$ recall ask -as-of 2026-09-25 "which editor do I use"
Believed as of 2026-09-25 00:00:
user preferred editor: emacs  (since 2026-09-20)
  replaced: vim  (since 2026-09-01)

$ recall diff -from 2026-09-15 -to 2026-10-31
Changed between 2026-09-15 00:00 and 2026-10-31 00:00:
- user home city: Lisbon
+ user home city: Porto
- user preferred editor: vim
+ user preferred editor: zed
```

### From Python

Python 3.10 or later, no model. Save a preference, then correct it:

```sh
pip install polign-recall
python - <<'PY'
from polign_recall import Client

with Client(local_dir="./recall-data", typed=True) as memory:
    memory.remember("user", "prefers_editor", "vim")
    memory.remember("user", "prefers_editor", "neovim")
PY
```

A second process reads the current value, the history, and what was believed
before the correction:

```sh
python - <<'PY'
from polign_recall import Client

with Client(local_dir="./recall-data", typed=True) as memory:
    print(memory.recall("user", "prefers_editor")[0].value)   # neovim

    events = memory.history("user", "prefers_editor")
    print([e.value for e in events])                           # ['vim', 'neovim']

    before = memory.recall("user", "prefers_editor", as_of=events[0].observed_at)
    print(before[0].value)                                      # vim
PY
```

The first client to open `./recall-data` starts a local database for it and
later clients share it. A bare `Client()` uses `~/.local/share/recall`, the
memory every agent on the machine shares. The
[Python client guide](python/README.md) covers the rest: plain-text memory
with a model, forgetting, history, and resuming an agent.

## Features

### Corrections

People change their minds, move house and switch jobs. A memory that only
adds ends up holding the old fact and the new one, and the agent answers from
whichever the search ranks first.

In Recall a memory is a **subject**, a **predicate** and a **typed value**:
`user`, `prefers_editor`, `neovim`. Each predicate says whether it holds one
value or many. A single-valued predicate replaces its value when a new
statement arrives; a multi-valued one accumulates. The old statement is kept,
and every read delivers the correction with the answer: an agent asking for
`prefers_editor` gets neovim and learns in the same call that it replaced vim,
and when.

Corrections also cross predicates. Disliking mangoes ends liking them, and
giving the car away ends owning it. The registry lists which predicates
exclude which, and a statement can name what it replaces. No model reconciles
memory on its own: Recall applies the rules, shows the agent what may
conflict, and records every correction with the statement that made it.

### History, as-of and diff

Because nothing is overwritten, any moment is readable. `history` tells how a
belief changed, statement by statement. `as_of` answers what was believed at
an earlier instant, which is the question a dispute or an incident review
asks. `diff` lists what began and stopped being believed between two instants,
which is how a reviewer sees what a week changed.

All three are MCP tools for the agent and the CLI commands shown in
[First use](#from-a-terminal) for people.

### Sources

When a fact is remembered from text, Recall keeps the whole text and stores
each fact with the excerpt it was drawn from. The excerpt has to appear in the
text word for word, or the write is refused. `recall explain` then shows, for
any answer, the message it came from, the rule that decided it, and its
history. An agent can ask for sources with its answer when the exact wording
matters.

### Forgetting

Forgetting records a withdrawal. The fact leaves every later answer, and the
history still shows that it was once believed and when it was withdrawn, so
forgetting on Wednesday does not change what was believed on Tuesday.
Withdrawing one value of a multi-valued predicate leaves the others in place.

### Vocabulary

The predicates live in a registry that you can read and change. Recall ships
[starter registries](docs/reference.md#starter-registries) for coding,
personal assistant, support, sales and voice agents, and you can
[change a registry later](docs/reference.md#changing-the-registry) without
touching what was already remembered.

You do not have to define predicates. With an
[open vocabulary](docs/reference.md#open-vocabulary) the first use of a
predicate defines it, and with a model configured the MCP tools take plain
text and no predicates appear anywhere. The model decides how each statement
is filed. Once filed, replacement follows the predicate's rule, every filing
is recorded, and a wrong filing is corrected with one event that every later
answer follows. `recall mcp -typed` serves the typed tools
(`remember(subject, predicate, value)`) instead. The
[developer reference](docs/reference.md) has the details and the
[Memory API](docs/memory-api-v1.md) is the contract.

### Search

A question is matched by words out of the box, and by meaning when an
embedder is configured. Recall has a built-in embedding model that runs
locally, and takes OpenAI, Ollama and Voyage models as well. Search results
are folded before they are returned, so a value that was replaced cannot come
back as an answer however well it matches the question.

### Agent state and resume

The second half of Recall, with its own contract,
[docs/state-api-v1.md](docs/state-api-v1.md). An agent writes down where it is
as it works, and a new process resumes from those records instead of from a
snapshot:

- **Working state**: goal, plan, progress, focus, decisions, open questions.
- **Turns**, verbatim, and large tool **outputs** stored by reference.
- **Pointers** to where the work lives: a branch, an object key, a process.
- **Actions**: each tool call that touches the world.

`Resume` takes a lease on the agent id, so one process acts for an agent at a
time, rebuilds the context within a token budget, and renders it as one
briefing for the model:

```go
agent, err := client.Resume(ctx, recall.ResumeRequest{AgentID: "coder-1", TokenBudget: 8000})
if err != nil {
    return err
}
defer agent.Release(context.Background())

briefing := agent.Resumed().Briefing // hand this to the model
```

In Python, an agent remembers a fact and records where it is, the process is
killed, and a new process resumes from the records:

```python
import os, signal
from polign_recall import Client

with Client(local_dir="./recall-data", agent=True, typed=True) as client:
    client.remember("user", "project_constraint", "deploy only on weekdays after 18:00 UTC")
    with client.resume("coder-1") as agent:
        agent.update_working_state(goal="Move billing to the v2 API",
                                   plan=["find call sites", "migrate them", "run the tests"])
        agent.record_turn("user", "Start with the charge endpoint.")
        agent.milestone("call sites found", progress="12 call sites listed")
        os.kill(os.getpid(), signal.SIGKILL)   # dies here, lease unreleased
```

```python
import time
from polign_recall import Client

with Client(local_dir="./recall-data", agent=True, typed=True) as client:
    agent = client.resume("coder-1", token_budget=8000, defer_lease=True)
    print(agent.context.briefing)   # at once: the goal, plan, milestone, turn, and constraint
    while not agent.acquire():      # False until the dead process's lease expires
        time.sleep(1)
    agent.record_turn("assistant", "Picking up at the charge endpoint.")
```

Without `defer_lease=True`, `resume` raises `lease_held` until the crashed
process's lease expires ([Python client guide](python/README.md#resuming-an-agent)).
The [resume example](examples/resume) kills an agent mid-task and continues it
in a new process.

### Tool calls that survive a crash

An agent that dies between sending an email and writing down that it sent it
will, on restart, either send it again or never know. Recall records each
action before it runs and closes it with its result. A crash between the two
leaves the call open, and the next resume lists it as unconfirmed instead of
repeating it.

The same operations are MCP tools (`agent_resume`, `update_working_state`,
`record_turn`, `begin_action`, ...) and, on `recall serve`, HTTP routes at
`POST /v1/agent/<verb>`. Over HTTP the server holds the lease between
requests: `resume` returns an epoch and every write carries it, so a stale
process cannot write over its successor. An agent whose holder makes no call
for five minutes is released, so a crashed caller does not hold it until the
server restarts; the Python client renews held agents by itself. Errors carry
codes (`invalid_argument`, `not_found`, `id_conflict`, `backend_unavailable`,
...) and a `503` is safe to repeat with the same ids.

### Looking at agents from outside

`recall agent` reads agent records from a terminal, without the agent's
process and without taking its lease:

```text
$ recall agent list
AGENT             OPEN CALLS  STATE  WRITTEN           GOAL
billing-migrator  -           v2     2026-12-01 18:19  Move billing to the v2 API
mailer            1           -      -                 -

$ recall agent show mailer
mailer
  position: 1.1.0 (turns.calls.state)
  working state: none
  open calls: 1
    #1 send_email (external), started, begun 2026-12-01 18:19
        call id: call_1
        args: {"subject": "Your car is ready", "to": "maria@example.com"}
```

An open call is one a crash interrupted. When it could have happened twice
and nothing can tell whether it happened once, Recall holds it and does not
run it again. A person who has checked closes it:

```text
$ recall agent settle mailer 1 -status done -result "sent 14:02" -note "found in the sent folder"
Call #1 (send_email) of mailer is done.
```

The outcome is recorded as a tool turn, so the agent reads it when it next
resumes or catches up. `settle` is a write: it takes the agent's lease and is
refused while the agent's own process holds it. `show -briefing` prints what
the agent's next process would start from.

### Serving many agents

`recall mcp` is one agent, one process. `recall serve` is the same memory and
state for many agents over HTTP, each inside the namespace its key names. The
server holds the database credentials; agents hold Recall keys.

```sh
recall serve -backend polign -url http://polign:23000 -bootstrap-key-file admin.key
recall key create -backend polign -url http://polign:23000 -namespace acme:agent-7 -expires 168h
```

Each namespace gets its own collection, so nothing a caller sends can reach
another namespace's records. `POST /mcp` is MCP over streamable HTTP;
`POST /v1/<tool>` takes a memory tool's arguments as the body, and
`POST /v1/agent/<verb>` a state tool's. Any stdio MCP client reaches the
server through `recall connect` with `RECALL_URL` and `RECALL_API_KEY` set.

On Kubernetes a pod needs no key at all. With `recall serve -kubernetes`, it
posts its projected service account token and gets a short-lived key fixed to
its own agent id, which `recall connect` and the Python client obtain and
renew by themselves. The Helm chart is `charts/recall` in
[Polign/polign](https://github.com/Polign/polign); the
[agent-sandbox demo](deploy/agent-sandbox) runs it on kind.

On [Agent Substrate](https://github.com/agent-substrate/substrate) an actor
needs no key either. With `recall serve -substrate-issuer`, the actor's egress
policy has Substrate's gateway put a short-lived token for that actor in the
`Authorization` header, and the server gives each actor its own memory. The
[agent-substrate example](deploy/agent-substrate) runs it on kind.

### Audit bundles

An audit bundle is a file that holds the complete history for a subject, the
registry used to read it, and an as-of time. Anyone holding the file can
replay it and get the exact beliefs of that moment, with no database, no
embedder and no access to your server. `recall-audit` verifies a bundle
offline. See [docs/audit.md](docs/audit.md).

## Architecture

Recall is a library with a small core. Memory is an append-only log of
statements. Reading folds the log: the newest statement of a single-valued
predicate is the belief, the statements of a multi-valued one accumulate, a
withdrawal removes, and a statement can name other beliefs it replaces.
"What is believed now" and "what was believed on Tuesday" are the same read
with a different ceiling.

Each design choice is there for one capability:

| Design choice | What it provides |
| --- | --- |
| Append-only event log | Nothing is deleted, so every earlier moment stays readable |
| Beliefs folded from the log on read | `as_of`, `history` and `diff` always agree with each other and with the current answer |
| Predicate registry | Replacement follows a written rule, the same way every time, with no model in the loop |
| Evidence on every text-derived fact | Each answer traces to the words it came from |
| Lease with an epoch per agent | One process acts for an agent at a time, and a stale one cannot write over its successor |
| Actions recorded before they run | A crash mid-call is visible instead of silently repeated or lost |
| Backend interface | Memory lives in a database you already run and back up |
| Audit bundles with a checksum | A history can be verified offline by someone who does not trust your server |

The `recall` binary puts three faces on the library: `recall mcp` for one
agent over stdio, `recall serve` for many agents over HTTP, and the CLI for
people (`history`, `ask`, `diff`, `explain`, `agent`). Two documents are the
contracts: the [Memory API](docs/memory-api-v1.md) and the
[State API](docs/state-api-v1.md). The
[developer reference](docs/reference.md) covers the Go library, the registry
and the fold in detail.

## Scenario: two agents, one customer, one revoked promise

A support team runs a chat agent and a voice agent. Each has its own process
and its own conversations, and both share one Recall memory. The steps and
output below are condensed from the [amend example](examples/amend), which
runs with no model.

**September 12: the chat agent records a promise**

A rep approves a refund exception for customer 4812 in chat. The chat agent
remembers the turn and the facts in it, each with the words it came from:

```text
Chat agent:
  remember(
    text="[chat, account 4812] Dana (support): I've approved a refund exception
          for your annual Pro plan. You can use it past the 30-day window.",
    statements=[
      {subject: "customer-4812", predicate: "refund_exception", value: "approved",
       evidence: "I've approved a refund exception for your annual Pro plan"},
      {subject: "customer-4812", predicate: "plan", value: "Pro annual",
       evidence: "your annual Pro plan"}])
```

**September 20: the voice agent picks it up**

The customer calls to use the exception. The voice agent was not in the chat,
and reads what the chat agent recorded:

```text
Voice agent:
  recall(subject="customer-4812", predicate="refund_exception")
  → approved (since Sep 12)

  remember(subject="customer-4812", predicate="open_issue",
    value="refund requested under the 9/12 exception")
```

**October 4: a support lead revokes the exception**

The chat agent records the revocation once. The voice agent answers from it
on its next call, with no sync step between them:

```text
Chat agent:
  remember(subject="customer-4812", predicate="refund_exception", value="revoked")

Voice agent:
  recall(subject="customer-4812", predicate="refund_exception")
  → revoked (since Oct 4)

History of refund_exception for customer-4812:
  2026-09-12 17:04  asserted  approved
  2026-10-04 04:19  asserted  revoked
```

The old fact was not deleted. It was retired, with a timestamp.

**Later: the customer disputes the refund they asked for on September 20**

The question is what the agents believed on the day of the call, and why:

```text
Voice agent:
  recall(subject="customer-4812", predicate="refund_exception",
    as_of="2026-09-20T15:30:00Z", with_sources=true)

  As of 2026-09-20 15:30 UTC, the agents believed: refund_exception = approved
  True since:  2026-09-12 17:04 UTC
  Quote:       "I've approved a refund exception for your annual Pro plan"
  Whole turn:  [chat, account 4812] Dana (support): I've approved a refund exception for your annual Pro plan. You can use it past the 30-day window.

  Today the agents believe: refund_exception = revoked (since 2026-10-04 04:19 UTC)
```

The request was made while the exception stood, so the company honors it. For
the dispute file, the team exports what was believed about the customer on
September 20 as a bundle that anyone can check without their server:

```text
4 events, digest sha256:audit-v1:55455516ae429f390170aca005ab0b0b721b9afcb2a1b3518f3fdc18db234bf4
Written to amend-audit.json

Replayed from the file alone as of 2026-09-20 15:30 UTC, digest verified:
  open_issue        refund requested under the 9/12 exception
  plan              Pro annual
  refund_exception  approved
```

**What happened**: two agents worked from one memory across three weeks. A
correction made once reached both. The answer to "what did you know, and when"
came from the record, with the sentence it rested on, and left the building
as a file a third party can verify.

## Guarantees

- **Nothing is deleted.** A correction and a withdrawal are new records. The
  statement they replaced stays in the history.
- **A replaced value does not come back.** Search results are folded before
  they are returned, whatever ranked first.
- **Evidence is verbatim.** A fact proposed from text is refused unless its
  excerpt appears in the text, and an invalid proposal rejects the whole batch
  before any write.
- **Namespaces are enforced by the credential.** A request that names another
  namespace is rejected, never narrowed silently.
- **One writer per agent.** The lease and its epoch stop a stale process from
  writing over its successor.
- **A call in doubt is held.** An action interrupted by a crash is listed as
  unconfirmed and is not run again until someone settles it.
- **Retries are safe.** A `503` can be repeated with the same ids.
- **Old stores keep working.** A store written by any release is read by every
  later one, with no migration.

## Backends

| | local (default) | polign_db | PostgreSQL + pgvector | MongoDB | Qdrant |
| --- | --- | --- | --- | --- | --- |
| `RECALL_BACKEND` | `local` | `polign` | `pgvector` | `mongodb` | `qdrant` |
| `RECALL_BACKEND_URL` | a directory | `http://host:23000` | `postgres://user:pw@host/db` | `mongodb://user:pw@host/db` | `http://host:6333` |
| Memory, history, as-of | yes | yes | yes | yes | yes |
| Keyword search | yes | yes | yes | yes | no |
| Cached reads | yes | yes | yes | yes | no |
| State API (leases) | yes | yes | yes | yes | no |

```sh
export RECALL_BACKEND=pgvector RECALL_BACKEND_URL=postgres://user:password@localhost:5432/mydb
recall mcp -write
```

Three settings name the database for every command: `-backend`, `-url` and
`-key`, or the variables above. Everything else, including what each backend
needs and how to add one, is in [docs/backends.md](docs/backends.md). On
MongoDB, run a replica set (a single node is enough, and Atlas always is): each
write then commits together with the revision that cached reads check.

## Benchmark

LongMemEval user-facts subset, 267 questions about a user's own facts,
preferences, updates and dates, with Claude Sonnet 5.5 as reader and judge
and the upstream prompts:

| What the reader is given | Score |
| --- | --- |
| Nothing | 6.0 |
| The full chat history | 88.0 |
| BM25 over sessions, top 10 | 89.9 |
| Recall, built-in word search | 88.8 |
| Recall with a model embedder (OpenAI text-embedding-3-small, 512 dims) | 92.9 |
| Only the sessions that hold the answer | 96.6 |

With word search Recall is even with BM25 overall and behind it on preference
questions (70.0 against 83.3); a model embedder puts it ahead. Recall handed
the reader about 28k tokens per question, against 44k for BM25 and 168k for
the full history. The harness is in [`eval/longmemeval`](eval/longmemeval).

## Integrations

| | |
| --- | --- |
| **Python** | `pip install polign-recall`, then the [client guide](python/README.md). |
| **Go** | `go get github.com/Polign/recall`, then the [Go library guide](docs/reference.md#go-library). |
| **MCP** | [Connect any agent](docs/mcp.md) to remember, recall and forget. |
| **Claude Code** | The [Recall plugin](https://github.com/Polign/polign/tree/main/plugins/recall): memory across coding sessions. |
| **LangGraph** | `pip install recall-langgraph` to [resume LangGraph agents](https://github.com/Polign/polign/tree/main/python/recall-langgraph). |
| **OpenAI Agents SDK** | `pip install recall-openai-agents` for [sessions kept in Recall](https://github.com/Polign/polign/tree/main/python/recall-openai-agents). |
| **Hermes Agent** | The [Hermes memory provider](https://github.com/Polign/polign/tree/main/plugins/hermes): corrections and history across Hermes sessions. |
| **LiveKit**, **Vapi** | `recall-livekit` and `recall-vapi` for [caller memory in voice agents](https://github.com/Polign/polign/tree/main/python). |
| **Pydantic AI** | `pip install recall-pydantic-ai` for [memory tools in Pydantic AI agents](https://github.com/Polign/polign/tree/main/python/recall-pydantic-ai). |
| **Vercel AI SDK** | The [Next.js chat example](examples/vercel-ai-sdk), one click to deploy. |
| **OpenClaw** | `@polign/openclaw-recall` on npm, the [OpenClaw plugin](https://github.com/Polign/polign/tree/main/plugins/openclaw). |

## Stability

The Memory API, the State API and every backend's storage layout are stable.
A store written by any release is read by every later one, with no migration,
and from 1.0 no 1.x release removes, renames or changes the meaning of a
stable surface. [STABILITY.md](STABILITY.md) lists what is stable and what
stays beta (writing your own backend, text extraction, the integrations). Each release that asks something of you has a
section in [docs/upgrading.md](docs/upgrading.md), and CI upgrades a store
written by earlier releases on every backend before a release ships.

## Documentation

| Document | Description |
| --- | --- |
| [Developer reference](docs/reference.md) | The Go library, memory records and corrections, the registry, embeddings |
| [Python client guide](python/README.md) | Memory, plain-text memory with a model, history, resuming an agent |
| [Memory API contract](docs/memory-api-v1.md) | The tools, their arguments, the response fields a client may rely on |
| [State API contract](docs/state-api-v1.md) | Resume, leases, working state, turns, actions, error codes |
| [Connecting through MCP](docs/mcp.md) | Host configuration and the environment variables |
| [Backends](docs/backends.md) | What each database needs and how to add one |
| [Caching memory reads](docs/materialization.md) | How cached reads stay correct |
| [Exporting and replaying history](docs/audit.md) | Audit bundles and the offline verifier |
| [Upgrading](docs/upgrading.md) | What each release asks of you |
| [What is stable and what is beta](STABILITY.md) | The surfaces you can build on |
| [Development guide](docs/development.md) | Building and testing Recall |
| [Usage statistics](TELEMETRY.md) | Every field the heartbeat sends |

## Usage statistics

Release builds send an anonymous heartbeat: version, platform, a random
install ID, and counts of memory operations. Nothing that is remembered is
ever sent. `recall telemetry` prints exactly what is sent, and
`recall telemetry off`, `RECALL_TELEMETRY=0` or `DO_NOT_TRACK=1` turns it
off. [TELEMETRY.md](TELEMETRY.md) lists every field.

## Support the project

If Recall kept your agent from acting on a stale fact, a star on this
repository helps other people find it. Bugs, questions and ideas go in
[issues](https://github.com/Polign/recall/issues).

Scan for this repository:

<img src="docs/qr-code.png" alt="QR code for https://github.com/Polign/recall" width="160">

## License

[Apache 2.0](LICENSE).
