"""Upgrade test: stores written by real older releases, read and written by this one.

Each older `recall` binary writes memory and an agent's records into a
collection of its own, over MCP on stdio, the way an installed release would.
Then the new binary opens the same collection and must read everything back
as it was written, continue the agent where it stopped, recognize ids the old
release recorded, and write on top. A second new process then reads what the
first one added.

    python tests/upgrade_e2e.py NEW_RECALL OLD_RECALL [OLD_RECALL ...]

Backends come from the environment, as for the Go tests: polign_db from
POLIGN_SERVER_BIN (started here, in a temporary directory), and
RECALL_PGVECTOR_URL, RECALL_MONGODB_URL and RECALL_QDRANT_URL when set.
Qdrant has no leases, so it runs the memory part only. RECALL_UPGRADE_BACKENDS
(comma separated) limits the run to those backends. No model or API key is
used: memory is typed and embedded by words.
"""
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request

T1, T2, T3 = "2026-01-05T10:00:00Z", "2026-01-06T10:00:00Z", "2026-01-07T10:00:00Z"
BIG = "".join(f"line {i}: {secrets.token_hex(16)}\n" for i in range(600))  # about 30 KB


class Failure(Exception):
    pass


def require(condition, message):
    if not condition:
        raise Failure(message)


class MCP:
    """One `recall mcp` process on stdio."""

    def __init__(self, argv, env, label):
        self.label = label
        self.proc = subprocess.Popen(argv, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                     stderr=subprocess.PIPE, text=True, env=env)
        self.next_id = 0
        self.rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                                "clientInfo": {"name": "upgrade-e2e", "version": "0"}})
        self.send({"jsonrpc": "2.0", "method": "notifications/initialized"})
        self.tools = {t["name"]: set(t.get("inputSchema", {}).get("properties", {}))
                      for t in self.rpc("tools/list")["tools"]}

    def send(self, msg):
        self.proc.stdin.write(json.dumps(msg) + "\n")
        self.proc.stdin.flush()

    def rpc(self, method, params=None):
        self.next_id += 1
        self.send({"jsonrpc": "2.0", "id": self.next_id, "method": method, "params": params or {}})
        while True:
            line = self.proc.stdout.readline()
            if not line:
                self.proc.wait(5)
                raise Failure(f"{self.label}: recall exited during {method}: {self.proc.stderr.read()[-2000:]}")
            msg = json.loads(line)
            if msg.get("id") == self.next_id:
                break
        require("error" not in msg, f"{self.label}: {method}: {msg.get('error')}")
        return msg["result"]

    def call(self, tool, /, **args):
        """Calls a tool with the arguments this release knows; returns
        (is_error, text, structured)."""
        require(tool in self.tools, f"{self.label}: no tool {tool}")
        args = {k: v for k, v in args.items() if k in self.tools[tool] and v is not None}
        result = self.rpc("tools/call", {"name": tool, "arguments": args})
        text = "\n".join(c.get("text", "") for c in result.get("content", []))
        return bool(result.get("isError")), text, result.get("structuredContent")

    def ok(self, tool, /, **args):
        failed, text, _ = self.call(tool, **args)
        require(not failed, f"{self.label}: {tool}({args}) failed: {text[:500]}")
        try:
            return json.loads(text)
        except ValueError:
            return text

    def close(self):
        try:
            self.proc.stdin.close()
            self.proc.wait(15)
        except subprocess.TimeoutExpired:
            self.proc.kill()
            self.proc.wait()


def version(binary, env):
    out = subprocess.run([binary, "-version"], env=env, capture_output=True, text=True, timeout=30)
    return out.stdout.strip() or "dev"


def mcp_argv(binary, env, backend, url, collection, agent):
    """recall mcp for one release: before 0.23 the backend flags were global."""
    helptext = subprocess.run([binary, "mcp", "-help"], env=env, capture_output=True, text=True, timeout=30)
    db = ["-backend", backend, "-url", url]
    tail = ["-write", "-typed", "-collection", collection] + (["-agent"] if agent else [])
    if "-backend" in helptext.stdout + helptext.stderr:
        return [binary, "mcp", *db, *tail]
    return [binary, *db, "mcp", *tail]


def as_list(value, key):
    """A list answer, bare (before 0.28) or under key (0.28 and later)."""
    if isinstance(value, dict):
        value = value.get(key, [])
    return value or []


def beliefs(answer):
    if isinstance(answer, dict):
        for key in ("beliefs", "results"):
            if key in answer:
                return answer[key]
    return as_list(answer, "beliefs")


# --- what an old release writes ------------------------------------------------

def write_old(m, agent):
    m.ok("remember", subject="user", predicate="prefers_editor", value="vim", observed_at=T1)
    m.ok("remember", subject="user", predicate="prefers_editor", value="helix", observed_at=T2)
    m.ok("remember", subject="user", predicate="uses_technology", value="go", observed_at=T1)
    m.ok("remember", subject="user", predicate="uses_technology", value="python", observed_at=T1)
    m.ok("remember", subject="user", predicate="timezone", value="UTC", observed_at=T1)
    m.ok("forget", subject="user", predicate="timezone")
    if not agent:
        return
    m.ok("agent_resume", agent_id="a1")
    m.ok("update_working_state", agent_id="a1", goal="ship 1.0", plan=["write", "test"], decisions=["keep ids"])
    m.ok("record_turn", agent_id="a1", role="user", content="hello", message_id="m1")
    m.ok("record_turn", agent_id="a1", role="assistant", content="hi there", message_id="m2")
    m.ok("set_pointer", agent_id="a1", name="wip", type="git_ref", fields={"sha": "abc123"})
    m.ok("set_pointer", agent_id="a1", name="gone", type="git_ref", fields={"sha": "def456"})
    m.ok("remove_pointer", agent_id="a1", name="gone")
    m.ok("store_output", agent_id="a1", tool="grep", ref="out1", content=BIG)
    sent = m.ok("begin_action", agent_id="a1", tool="send_email", **{"class": "external"},
                args=json.dumps({"to": "ana@example.com"}), call_id="c1")
    m.ok("end_action", agent_id="a1", seq=sent["seq"], status="done", result="sent")
    m.ok("begin_action", agent_id="a1", tool="deploy", **{"class": "external"}, args=json.dumps({"env": "prod"}), call_id="c2")
    m.ok("agent_release", agent_id="a1")


# --- what the new release must find, and write ---------------------------------

def check_memory(m, label, extra=None):
    editor = beliefs(m.ok("recall", subject="user", predicate="prefers_editor"))
    require([b.get("value") for b in editor] == ["helix"], f"{label}: prefers_editor is {editor}")
    tech = beliefs(m.ok("recall", subject="user", predicate="uses_technology"))
    require(sorted(b.get("value") for b in tech) == sorted(["go", "python"] + (extra or [])),
            f"{label}: uses_technology is {tech}")
    tz = beliefs(m.ok("recall", subject="user", predicate="timezone"))
    require(tz == [], f"{label}: a forgotten timezone came back: {tz}")
    history = json.dumps(m.ok("memory_history", subject="user", predicate="prefers_editor"))
    require('"vim"' in history and '"helix"' in history, f"{label}: history lost a value: {history}")
    before = beliefs(m.ok("recall", subject="user", predicate="prefers_editor", as_of="2026-01-05T12:00:00Z"))
    require([b.get("value") for b in before] == ["vim"], f"{label}: as_of before the change gave {before}")


def continue_new(m, label, old_version):
    check_memory(m, label)
    m.ok("remember", subject="user", predicate="uses_technology", value="rust", observed_at=T3)
    check_memory(m, label, ["rust"])

    resumed = m.ok("agent_resume", agent_id="a1")
    require(resumed.get("fresh") is False, f"{label}: the agent came back fresh: {resumed}")
    require("ship 1.0" in json.dumps(resumed), f"{label}: the briefing lost the goal: {resumed.get('briefing')}")
    turns = as_list(m.ok("recent_turns", agent_id="a1"), "turns")
    require([(t.get("role"), t.get("content")) for t in turns] == [("user", "hello"), ("assistant", "hi there")],
            f"{label}: turns are {turns}")
    pointers = as_list(m.ok("list_pointers", agent_id="a1"), "pointers")
    require([(p.get("name"), p.get("fields")) for p in pointers] == [("wip", {"sha": "abc123"})],
            f"{label}: pointers are {pointers}")
    out = m.ok("fetch_output", agent_id="a1", ref="out1")
    require(isinstance(out, dict) and out.get("content") == BIG, f"{label}: the stored output did not read back whole")

    pending = as_list(m.ok("pending_actions", agent_id="a1"), "actions")
    deploy = [a for a in pending if a.get("tool") == "deploy"]
    require(len(deploy) == 1 and not [a for a in pending if a.get("tool") == "send_email"],
            f"{label}: pending actions are {pending}")
    m.ok("end_action", agent_id="a1", seq=deploy[0]["seq"], status="done", result="deployed")

    # Ids the old release recorded are recognized, not written again.
    again = m.ok("record_turn", agent_id="a1", role="user", content="hello", message_id="m1")
    require(again.get("seq") == 1, f"{label}: a repeated message_id was recorded again: {again}")
    if "call_id" in m.tools["begin_action"] and old_takes_call_id(old_version):
        repeat = m.ok("begin_action", agent_id="a1", tool="send_email", **{"class": "external"},
                      args=json.dumps({"to": "ana@example.com"}), call_id="c1")
        require(repeat.get("status") == "done" and repeat.get("result") == "sent",
                f"{label}: a repeated call_id ran again: {repeat}")
    turn = m.ok("record_turn", agent_id="a1", role="user", content="after the upgrade", message_id="m3")
    require(turn.get("seq") == 3, f"{label}: the next turn is {turn}")
    m.ok("update_working_state", agent_id="a1", progress="upgraded")
    m.ok("agent_release", agent_id="a1")


def check_after(m, label):
    check_memory(m, label, ["rust"])
    m.ok("agent_resume", agent_id="a1")
    turns = as_list(m.ok("recent_turns", agent_id="a1"), "turns")
    require([t.get("content") for t in turns][-1:] == ["after the upgrade"] and len(turns) == 3,
            f"{label}: turns after the upgrade are {turns}")
    pending = as_list(m.ok("pending_actions", agent_id="a1"), "actions")
    require(pending == [], f"{label}: actions still pending: {pending}")
    state = json.dumps(m.ok("agent_context", agent_id="a1"))
    require("ship 1.0" in state and "upgraded" in state, f"{label}: working state is {state}")
    m.ok("agent_release", agent_id="a1")


def old_takes_call_id(v):
    parts = v.split(".")
    try:
        return (int(parts[0]), int(parts[1])) >= (0, 25)
    except (ValueError, IndexError):
        return True


# --- backends ------------------------------------------------------------------

def free_port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def start_polign(binary, root):
    port = free_port()
    log = open(root / "polign.log", "w")
    proc = subprocess.Popen([binary, "-store", "fs:" + str(root / "polign"), "-http", f"127.0.0.1:{port}",
                             "-grpc", f"127.0.0.1:{free_port()}", "-telemetry=false"],
                            stdout=log, stderr=subprocess.STDOUT)
    url = f"http://127.0.0.1:{port}"
    for _ in range(100):
        try:
            urllib.request.urlopen(url + "/healthz", timeout=1)
            return proc, url
        except Exception:
            if proc.poll() is not None:
                raise Failure(f"polign-server exited: {(root / 'polign.log').read_text()[-2000:]}")
            time.sleep(0.2)
    proc.kill()
    raise Failure("polign-server did not answer")


def main():
    if len(sys.argv) < 3:
        sys.exit(__doc__)
    new = str(Path(sys.argv[1]).resolve())
    olds = [str(Path(p).resolve()) for p in sys.argv[2:]]
    only = {b for b in os.environ.get("RECALL_UPGRADE_BACKENDS", "").split(",") if b}
    with tempfile.TemporaryDirectory(prefix="recall-upgrade-") as tmp:
        root = Path(tmp)
        (root / "home").mkdir()
        env = {k: v for k, v in os.environ.items() if not k.startswith(("POLIGN_", "RECALL_", "DATABASE_", "MONGODB_", "QDRANT_", "PG"))}
        env.update(HOME=str(root / "home"), RECALL_TELEMETRY="0", DO_NOT_TRACK="1", RECALL_NO_DOWNLOAD="1")
        backends, procs = [], []
        try:
            if os.environ.get("POLIGN_SERVER_BIN"):
                proc, url = start_polign(os.environ["POLIGN_SERVER_BIN"], root)
                procs.append(proc)
                backends.append(("polign", url, True))
            for name, var, agent in (("pgvector", "RECALL_PGVECTOR_URL", True), ("mongodb", "RECALL_MONGODB_URL", True),
                                     ("qdrant", "RECALL_QDRANT_URL", False)):
                if os.environ.get(var):
                    backends.append((name, os.environ[var], agent))
            if only:
                backends = [b for b in backends if b[0] in only]
            require(backends, "no backend: set POLIGN_SERVER_BIN or RECALL_PGVECTOR_URL, RECALL_MONGODB_URL, RECALL_QDRANT_URL")
            new_version = version(new, env)
            failures, passed = [], 0
            for old in olds:
                old_version = version(old, env)
                for backend, url, agent in backends:
                    label = f"{old_version} -> {new_version} on {backend}"
                    collection = f"upgrade_{old_version.replace('.', '_')}_{secrets.token_hex(3)}"
                    try:
                        m = MCP(mcp_argv(old, env, backend, url, collection, agent), env, label + " (old)")
                        try:
                            write_old(m, agent)
                        finally:
                            m.close()
                        m = MCP(mcp_argv(new, env, backend, url, collection, agent), env, label)
                        try:
                            if agent:
                                continue_new(m, label, old_version)
                            else:
                                check_memory(m, label)
                                m.ok("remember", subject="user", predicate="uses_technology", value="rust", observed_at=T3)
                        finally:
                            m.close()
                        m = MCP(mcp_argv(new, env, backend, url, collection, agent), env, label + " (again)")
                        try:
                            if agent:
                                check_after(m, label)
                            else:
                                check_memory(m, label, ["rust"])
                        finally:
                            m.close()
                        print(f"ok   {label}", flush=True)
                        passed += 1
                    except Failure as exc:
                        print(f"FAIL {label}: {exc}", flush=True)
                        failures.append(label)
            print(f"{passed} passed, {len(failures)} failed")
            if failures:
                sys.exit(1)
        finally:
            for proc in procs:
                proc.terminate()
                try:
                    proc.wait(20)
                except subprocess.TimeoutExpired:
                    proc.kill()


if __name__ == "__main__":
    main()
