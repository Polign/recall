import json
import os
import subprocess
from pathlib import Path
import sys
import tempfile
import time
import unittest
import unittest.mock

from datetime import datetime, timezone

from polign_recall import (ActionEnd, Change, Client, Earlier, Memory, Position, PriorValue, RecallError, Remembered, ResumeContext,
                           RolledBack, Step, TextResult, Timeline, WorkingState)


FAKE = r'''
import json, sys, time
for line in sys.stdin:
    request = json.loads(line)
    if "id" not in request:
        continue
    result = {}
    if request["method"] == "tools/call":
        args = request["params"]["arguments"]
        if args.get("subject") == "timeout":
            time.sleep(30)
        if args.get("subject") == "partial":
            result = {"isError": True, "content": [{"type":"text", "text":json.dumps({"error":"failed", "partial":{"results":[1]}})}]}
        elif request["params"]["name"] == "remember":
            belief = dict(subject=args["subject"], predicate=args["predicate"], value=args["value"], confidence=args.get("confidence",1), source="user_stated", kind="fact", observed_at="2026-09-12T00:00:00Z", event_id="a")
            if args["subject"] == "future":
                belief["field_from_a_newer_server"] = True
            result = {"content": [{"type":"text", "text":json.dumps({"stored":belief})}]}
        elif request["params"]["name"] == "forget":
            result = {"content": [{"type":"text", "text":json.dumps({"withdrawn": 1 if args.get("value") is False or args.get("value") == 0 else 0})}]}
        else:
            result = {"content": [{"type":"text", "text":"[]"}]}
    print(json.dumps({"jsonrpc":"2.0","id":request["id"],"result":result}),flush=True)
'''


class TransportTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        script = Path(self.directory.name) / "fake.py"
        script.write_text(FAKE)
        self.command = [sys.executable, "-u", str(script)]

    def test_false_zero_and_cleanup(self):
        with Client(command=self.command, typed=True) as memory:
            result = memory.remember("user", "enabled", False, confidence=0)
            self.assertIs(result.stored.value, False)
            self.assertEqual(result.stored.confidence, 0)
            self.assertEqual(memory.forget("user", "enabled", False), 1)
            self.assertEqual(memory.forget("project", "port", 0), 1)
            with self.assertRaises(ValueError):
                memory.forget("user", "enabled")
            with self.assertRaises(ValueError):
                memory.forget("user", "enabled", None)
            with self.assertRaises(ValueError):
                memory.remember("user", "score", float("nan"))
        self.assertIsNotNone(memory._process.poll())
        with self.assertRaises(RecallError):
            memory.predicates()

    def test_observed_at_is_sent_as_an_instant(self):
        from datetime import datetime, timezone
        with Client(command=self.command, typed=True) as memory:
            sent = []
            real = memory._tool
            memory._tool = lambda name, args: (sent.append(args), real(name, args))[1]
            memory.remember("user", "prefers_editor", "vim", observed_at=datetime(2023, 3, 1, 9, tzinfo=timezone.utc))
            memory.remember("user", "prefers_editor", "vim", observed_at="2023-03-01T09:00:00Z")
            memory.remember("user", "prefers_editor", "vim")
            self.assertEqual([a.get("observed_at") for a in sent],
                             ["2023-03-01T09:00:00+00:00", "2023-03-01T09:00:00Z", None])
            with self.assertRaises(ValueError):
                memory.remember("user", "prefers_editor", "vim", observed_at=datetime(2023, 3, 1))

    def test_text_alone_leaves_statements_to_the_server(self):
        with Client(command=self.command, typed=True) as memory:
            sent = []
            memory._tool = lambda name, args: (sent.append(args), {"proposals": [], "results": []})[1]
            memory.remember(text="I use emacs now.")
            memory.remember(text="I use emacs now.", statements=[])
            self.assertEqual(sent, [{"text": "I use emacs now."}, {"text": "I use emacs now.", "statements": []}])
        with self.assertRaises(ValueError):
            Client(command=self.command, extract_model="anthropic")

    def test_unknown_fields_from_a_newer_server_are_ignored(self):
        with Client(command=self.command, typed=True) as memory:
            result = memory.remember("future", "prefers_editor", "vim")
            self.assertEqual(result.stored.value, "vim")
            self.assertEqual(result.stored.evidence, "")

    def test_replaced_values_decode(self):
        from polign_recall.client import _belief
        b = _belief({"subject": "4812", "predicate": "refund_exception", "value": "revoked",
                     "replaced": [{"value": "approved", "source": "user_stated",
                                   "observed_at": "2026-09-12T00:00:00Z", "event_id": "e1", "later": 1}]})
        self.assertEqual(b.replaced, (PriorValue("approved", "user_stated", "2026-09-12T00:00:00Z", "e1"),))
        self.assertEqual(_belief({"subject": "4812"}).replaced, ())

    def test_partial_results_are_preserved(self):
        with Client(command=self.command, typed=True) as memory:
            with self.assertRaises(RecallError) as failure:
                memory.remember("partial", "p", "v")
            self.assertEqual(failure.exception.partial, {"results": [1]})

    def test_timeout_closes_without_retry(self):
        with Client(command=self.command, typed=True, timeout=0.2) as memory:
            with self.assertRaises(RecallError) as failure:
                memory.recall("timeout")
            self.assertEqual(failure.exception.code, "timeout")
            self.assertIsNotNone(memory._process.poll())


@unittest.skipUnless(os.environ.get("RECALL_TEST_POLIGN") and os.environ.get("RECALL_BACKEND_URL"),
                     "set RECALL_TEST_POLIGN, RECALL_BACKEND=polign and RECALL_BACKEND_URL for integration")
class IntegrationTests(unittest.TestCase):
    def connect(self):
        return Client(command=[os.environ["RECALL_TEST_POLIGN"], "mcp", "-memory-only", "-write", "-typed"])

    def test_sessions_extraction_history_and_retraction(self):
        subject = "python-integration"
        with self.connect() as memory:
            self.assertIn("note", {p["predicate"] for p in memory.predicates()})
            first = memory.remember(subject, "prefers_editor", "vim")
            text = "I now prefer neovim."
            extraction = memory.remember(text=text, statements=[{
                "subject": subject, "predicate": "prefers_editor", "value": "neovim", "evidence": text
            }])
            self.assertEqual(extraction.results[0].stored.value, "neovim")
            self.assertEqual(memory.recall(subject, "prefers_editor")[0].value, "neovim")
            self.assertEqual(memory.recall(subject, "prefers_editor", as_of=first.stored.observed_at)[0].value, "vim")
            with self.assertRaises(RecallError):
                memory.remember(text="valid text", statements=[{
                    "subject": subject, "predicate": "name", "value": "made up", "evidence": "fabricated"
                }])
            # An imported conversation, written out of order: the date decides.
            dated = subject + "-dated"
            memory.remember(text="I use emacs now.", statements=[{
                "subject": dated, "predicate": "prefers_editor", "value": "emacs", "evidence": "I use emacs now."
            }], observed_at="2023-05-01T09:00:00Z")
            memory.remember(dated, "prefers_editor", "vim", observed_at="2023-03-01T09:00:00Z")
            self.assertEqual(memory.recall(dated, "prefers_editor")[0].value, "emacs")
            self.assertEqual(memory.recall(dated, "prefers_editor", as_of="2023-04-01T00:00:00Z")[0].value, "vim")
            # A fact remembered from text keeps the text it came from.
            sourced = subject + "-sourced"
            said = "I bought it on sale for $24, down from $30."
            extraction = memory.remember(text=said, statements=[{
                "subject": sourced, "predicate": "prefers_editor", "value": "helix", "evidence": "on sale for $24"
            }])
            self.assertIsNotNone(extraction.episode)
            plain = memory.recall(sourced, "prefers_editor")[0]
            self.assertEqual((plain.evidence, plain.source_text), ("", ""))
            full = memory.recall(sourced, "prefers_editor", with_sources=True)[0]
            self.assertEqual(full.evidence, "on sale for $24")
            self.assertEqual(full.source_text, said)
            self.assertEqual(full.evidence_id, extraction.episode.stored.event_id)
            self.assertEqual(full.source, "agent_inferred")
        with self.connect() as memory:
            self.assertEqual(memory.recall(subject, "prefers_editor")[0].value, "neovim")
            self.assertEqual(memory.forget(subject, "prefers_editor", "neovim"), 1)
            self.assertEqual(memory.recall(subject, "prefers_editor"), [])
            self.assertGreaterEqual(len(memory.history(subject, "prefers_editor")), 3)

    def test_unregistered_proposals_are_kept_as_notes(self):
        subject = "python-notes"
        text = "I use fish as my shell."
        proposal = {"subject": subject, "predicate": "prefers_shell",
                    "value": "fish", "evidence": text}
        with self.connect() as memory:
            result = memory.remember(text=text, statements=[proposal])
            self.assertEqual(result.unfiled, (proposal,))
            self.assertEqual(result.results[0].stored.predicate, "note")
            self.assertEqual(result.results[0].stored.value, text)
        with self.connect() as memory:
            self.assertEqual(memory.recall(subject, "note")[0].value, text)
            self.assertEqual(memory.forget(subject, "note", text), 1)
            self.assertEqual(memory.recall(subject, "note"), [])


@unittest.skipUnless(os.environ.get("RECALL_TEST_POLIGN") and os.environ.get("RECALL_BACKEND_URL"),
                     "set RECALL_TEST_POLIGN, RECALL_BACKEND=polign and RECALL_BACKEND_URL for integration")
class AgentIntegrationTests(unittest.TestCase):
    def connect(self):
        return Client(command=[os.environ["RECALL_TEST_POLIGN"], "mcp", "-memory-only", "-write", "-agent", "-typed"],
                      agent=True)

    def test_ids_lists_errors_and_renew(self):
        with self.connect() as client:
            with client.resume(f"contract-{os.getpid()}") as agent:
                agent.renew()
                action = agent.begin_action("lookup", "pure", {"id": 1}, call_id="call_0")
                agent.end_action(action.seq, "done", result="found")
                agent.record_turn("user", "first", message_id="m1")
                agent.set_pointer("wip", "git_ref", {"sha": "abc"})
                agent.update_working_state(goal="check the contract")
                for code, call in {
                    "id_conflict": lambda: agent.begin_action("send_email", "external", call_id="call_0"),
                    "action_conflict": lambda: agent.end_action(action.seq, "failed"),
                    "not_found": lambda: agent.fetch_output("nope"),
                    "invalid_argument": lambda: agent.record_turn("robot", "x"),
                }.items():
                    with self.subTest(code=code), self.assertRaises(RecallError) as caught:
                        call()
                    self.assertEqual(caught.exception.code, code)
                self.assertEqual([t.content for t in agent.recent_turns()], ["first"])
                self.assertEqual([p.name for p in agent.pointers()], ["wip"])
                self.assertEqual(agent.pending_actions(), [])
                self.assertEqual(agent.working_state_history()[0].goal, "check the contract")
                agent._position = Position(0, 0, 0)  # as a restored process has it
                with self.assertRaises(RolledBack) as caught:
                    agent.set_pointer("wip", "git_ref", {"sha": "old"})
                self.assertEqual((caught.exception.at, caught.exception.position), (Position(), Position(1, 1, 1)))
                agent.catch_up()

    def test_resume_writes_records_and_a_second_client_sees_them(self):
        agent_id = "py-agent-" + os.urandom(4).hex()
        with self.connect() as first:
            agent = first.resume(agent_id, lease_ttl=30)
            self.assertTrue(agent.context.fresh)
            self.assertEqual(agent.context.agent_id, agent_id)
            agent.update_working_state(goal="port billing to v2", plan=["find call sites", "migrate"])
            state = agent.update_working_state(progress="call sites listed")
            self.assertEqual(state.goal, "port billing to v2")
            self.assertEqual(state.plan, ("find call sites", "migrate"))
            self.assertEqual(state.version, 2)
            self.assertEqual(agent.milestone("call sites found").last_milestone, "call sites found")
            self.assertEqual(agent.record_turn("user", "please continue", message_id="m-1").message_id, "m-1")
            self.assertEqual(agent.record_turn("assistant", "write(long)", brief="write(...)").brief, "write(...)")
            turn = agent.record_turn("tool", "billing.charge(\n" * 2000, name="grep")
            self.assertTrue(turn.output_ref)
            self.assertEqual(agent.fetch_output(turn.output_ref).content, "billing.charge(\n" * 2000)
            self.assertEqual([t.seq for t in agent.recent_turns()], [1, 2, 3])
            pointer = agent.set_pointer("wip", "git_ref", {"repo": "github.com/acme/billing", "branch": "agent/wip"})
            self.assertEqual(pointer.fields["branch"], "agent/wip")
            agent.set_pointer("scratch", "object", {"uri": "s3://b/scratch.tar"})
            agent.remove_pointer("scratch")
            self.assertEqual([p.name for p in agent.pointers()], ["wip"])
            self.assertGreaterEqual(len(agent.working_state_history()), 2)

            # Another process cannot take the agent while this one holds it.
            with self.connect() as second:
                with self.assertRaises(RecallError) as caught:
                    second.resume(agent_id)
                self.assertEqual(caught.exception.code, "lease_held")
            self.assertTrue(agent.release())
            self.assertFalse(agent.release())

        with self.connect() as later:
            with later.resume(agent_id) as agent:
                context = agent.context
                self.assertIsInstance(context, ResumeContext)
                self.assertFalse(context.fresh)
                self.assertIsInstance(context.working_state, WorkingState)
                self.assertEqual(context.working_state.progress, "call sites listed")
                self.assertEqual(context.turn_seq, 3)
                self.assertEqual([p.name for p in context.pointers], ["wip"])
                self.assertIn("port billing to v2", context.briefing)
                self.assertIn("please continue", context.briefing)
                self.assertEqual(agent.record_turn("assistant", "resumed").seq, 4)

    def test_a_rolled_back_agent_is_told_and_catches_up(self):
        import copy
        agent_id = "py-rollback-" + os.urandom(4).hex()
        with self.connect() as client:
            with client.resume(agent_id, lease_ttl=30) as agent:
                self.assertEqual(str(agent.position), "0.0.0")
                agent.record_turn("user", "send the March invoice", message_id="u-1")
                # The process is snapshotted here.
                snapshot = copy.copy(agent)
                action = agent.begin_action("send_invoice", "external", {"month": "2026-03"}, call_id="call-1")
                agent.end_action(action.seq, "done", "invoice 42 sent")
                self.assertEqual(str(agent.position), "1.1.0")

                # Restored, it replays: the ids give back what was recorded.
                self.assertEqual(snapshot.record_turn("user", "send the March invoice", message_id="u-1").seq, 1)
                replayed = snapshot.begin_action("send_invoice", "external", {"month": "2026-03"}, call_id="call-1")
                self.assertEqual((replayed.seq, replayed.status, replayed.result), (1, "done", "invoice 42 sent"))

                # Anything new from where it was is refused until it catches up.
                stale = copy.copy(agent)
                stale._position = Position(1, 0, 0)
                with self.assertRaises(RolledBack) as caught:
                    stale.record_turn("assistant", "sending the invoice now")
                self.assertEqual((caught.exception.at, caught.exception.position), (Position(1, 0, 0), Position(1, 1, 0)))
                report = stale.catch_up()
                self.assertEqual(report.position, Position(1, 1, 0))
                self.assertEqual([a.tool for a in report.actions], ["send_invoice"])
                self.assertIn("do not do them again", report.briefing)
                self.assertEqual(stale.record_turn("assistant", "the invoice was already sent").seq, 2)

    def test_only_records_the_agent_has_seen_move_its_position(self):
        import copy

        def replay_turn(agent):
            agent.record_turn("assistant", "two", message_id="m-2")

        def replay_begin(agent):
            agent.begin_action("send_invoice", "external", {}, call_id="call-1")

        def replay_end(agent):
            agent.end_action(1, "done", "sent")

        def refused(write):
            # Writing these from an earlier point would put old work back.
            def touch(agent):
                with self.assertRaises(RolledBack):
                    write(agent)
            return touch

        # What a restored process does first, and where that leaves it. A
        # replay that returns the next record is a record it now knows.
        touches = [
            (replay_turn, "2.0.0"),
            (replay_begin, "1.1.0"),
            (replay_end, "1.0.0"),
            (lambda a: a.fetch_output("out-a"), "1.0.0"),
            (refused(lambda a: a.set_pointer("wip", "git_ref", {"repo": "r", "branch": "b"})), "1.0.0"),
            (refused(lambda a: a.store_output("more")), "1.0.0"),
            (lambda a: a.refresh(), "1.0.0"),
            # Not the next turn: turn 2 is still unseen.
            (lambda a: a.record_turn("assistant", "three", message_id="m-3"), "1.0.0"),
        ]
        with self.connect() as client:
            for touch, want in touches:
                with self.subTest(want=want, touch=getattr(touch, "__name__", "")):
                    with client.resume("py-seen-" + os.urandom(4).hex(), lease_ttl=30) as agent:
                        agent.record_turn("user", "one", message_id="m-1")
                        restored = copy.copy(agent)  # the snapshot
                        agent.record_turn("assistant", "two", message_id="m-2")
                        agent.store_output("long", ref="out-a")
                        action = agent.begin_action("send_invoice", "external", {}, call_id="call-1")
                        agent.end_action(action.seq, "done", "sent")
                        agent.record_turn("assistant", "three", message_id="m-3")
                        self.assertEqual(str(agent.position), "3.1.0")

                        touch(restored)
                        self.assertEqual(str(restored.position), want)
                        with self.assertRaises(RolledBack):
                            restored.record_turn("assistant", "another way")
                        report = restored.catch_up()
                        self.assertEqual(str(report.position), "3.1.0")
                        self.assertEqual(restored.record_turn("assistant", "caught up").seq, 4)

    def test_replaying_everything_in_order_catches_up(self):
        import copy
        with self.connect() as client:
            with client.resume("py-replay-" + os.urandom(4).hex(), lease_ttl=30) as agent:
                restored = copy.copy(agent)
                for each in (agent, restored):
                    each.record_turn("user", "one", message_id="m-1")
                    action = each.begin_action("send_invoice", "external", {}, call_id="call-1")
                    each.end_action(action.seq, "done", "sent")
                    self.assertEqual(str(each.position), "1.1.0")
                self.assertEqual(restored.record_turn("assistant", "two").seq, 2)
                self.assertEqual(restored.update_working_state(goal="g").version, 1)
                self.assertEqual(restored.milestone("m").version, 2)
                self.assertEqual(str(restored.position), "2.1.2")

    def test_parallel_writes_are_not_taken_for_a_rollback(self):
        from concurrent.futures import ThreadPoolExecutor
        with self.connect() as client:
            with client.resume("py-parallel-" + os.urandom(4).hex(), lease_ttl=30) as agent:
                def call(i):
                    action = agent.begin_action("lookup", "pure", {"i": i}, call_id=f"call-{i}")
                    agent.record_turn("tool", "ok", "lookup", message_id=f"m-{i}")
                    return agent.end_action(action.seq, "done", "ok").status

                with ThreadPoolExecutor(8) as pool:
                    self.assertEqual(list(pool.map(call, range(40))), ["done"] * 40)
                self.assertEqual(str(agent.position), "40.40.0")

    def test_deferred_resume_reads_at_once_and_writes_after_the_lease(self):
        agent_id = "py-agent-" + os.urandom(4).hex()
        crashed = self.connect()
        crashed.resume(agent_id, lease_ttl=5).update_working_state(goal="rebook the flight")
        # Kill the server process outright: no release, the lease stays live.
        crashed._process.kill()
        crashed.close()
        with self.connect() as client:
            started = time.monotonic()
            agent = client.resume(agent_id, defer_lease=True)
            self.assertLess(time.monotonic() - started, 3)
            self.assertFalse(agent.lease_held)
            self.assertIn("rebook the flight", agent.context.briefing)
            with self.assertRaises(RecallError) as caught:
                agent.record_turn("assistant", "sorry, we got cut off")
            self.assertEqual(caught.exception.code, "lease_not_held")
            self.assertFalse(agent.acquire())
            deadline = time.monotonic() + 15
            while not agent.acquire():
                self.assertLess(time.monotonic(), deadline, "lease never became free")
                time.sleep(0.5)
            self.assertTrue(agent.lease_held)
            self.assertEqual(agent.record_turn("assistant", "sorry, we got cut off").seq, 1)
            agent.release()

    def test_actions_a_crash_left_open_are_reconciled(self):
        agent_id = "py-agent-" + os.urandom(4).hex()
        crashed = self.connect()
        agent = crashed.resume(agent_id, lease_ttl=5)
        done = agent.begin_action("lookup_order", "pure", {"order": "A-17"})
        agent.end_action(done.seq, "done", result={"status": "ready"})
        agent.begin_action("search_parts", "pure", {"q": "rotor"})
        save = agent.begin_action("save_invoice", "idempotent", {"id": "inv-17"})
        mail = agent.begin_action("send_email", "external", {"subject": "Your car is ready"})
        sms = agent.begin_action("send_sms", "external", {"body": "ready"})
        with self.assertRaises(ValueError):
            agent.begin_action("charge_card", "maybe")
        # The process dies with four actions open and its lease still live.
        crashed._process.kill()
        crashed.close()

        with self.connect() as client:
            agent = client.resume(agent_id, defer_lease=True)
            self.assertEqual([a.tool for a in agent.context.pending_actions],
                             ["search_parts", "save_invoice", "send_email", "send_sms"])
            deadline = time.monotonic() + 15
            while not agent.acquire():
                self.assertLess(time.monotonic(), deadline, "lease never became free")
                time.sleep(0.5)
            # Acquiring closed the pure action and marked the external ones unknown.
            pending = {a.tool: a for a in agent.context.pending_actions}
            self.assertEqual(set(pending), {"save_invoice", "send_email", "send_sms"})
            self.assertEqual(pending["save_invoice"].status, "started")
            self.assertEqual(pending["send_email"].status, "unknown")
            self.assertIn("Unfinished actions", agent.context.briefing)

            reran = []

            def resolve(action):
                if action.class_ == "idempotent":
                    reran.append(action.key)
                    return ActionEnd("done", result="saved", resolution="re-run with the same key")
                if action.tool == "send_email":
                    return ActionEnd("done", resolution="found in the sent folder")
                return None  # the SMS gateway keeps no log

            report = agent.reconcile(resolve)
            self.assertEqual(reran, [save.key])
            self.assertEqual(sorted(a.tool for a in report.closed), ["save_invoice", "send_email"])
            self.assertEqual([a.seq for a in report.open], [sms.seq])
            self.assertEqual([a.tool for a in agent.context.pending_actions], ["send_sms"])
            self.assertNotIn("send_email(", agent.context.briefing)
            self.assertIn("send_sms(", agent.context.briefing)
            agent.end_action(sms.seq, "failed", resolution="carrier shows nothing; will resend")
            self.assertEqual(agent.pending_actions(), [])
            self.assertEqual(agent.begin_action("lookup_order", "pure").seq, mail.seq + 2)
            agent.release()

    def test_closing_the_client_hands_the_lease_over(self):
        agent_id = "py-agent-" + os.urandom(4).hex()
        with self.connect() as first:
            first.resume(agent_id, lease_ttl=60).record_turn("user", "hello")
        # No explicit release: closing the client ended the session, and the
        # server released the lease instead of leaving it to expire.
        with self.connect() as second:
            with second.resume(agent_id) as agent:
                self.assertEqual(agent.context.turn_seq, 1)


if __name__ == "__main__":
    unittest.main()


# A server that logs over the protocol, and one that stops reading its input.
CHATTY = r'''
import json, sys
for line in sys.stdin:
    request = json.loads(line)
    if "id" not in request:
        continue
    print(json.dumps({"jsonrpc":"2.0","method":"notifications/message","params":{"level":"info","data":"working"}}),flush=True)
    print(json.dumps({"jsonrpc":"2.0","id":request["id"],"result":{"content":[{"type":"text","text":"[]"}]}}),flush=True)
'''

# Answers the handshake (initialize and tools/list), then never reads its
# input again.
DEAF = r'''
import json, sys, time
for _ in range(2):
    request = json.loads(sys.stdin.readline())
    if "id" in request:
        print(json.dumps({"jsonrpc":"2.0","id":request["id"],"result":{"protocolVersion":"2025-06-18"}}),flush=True)
    else:
        request = json.loads(sys.stdin.readline())
        print(json.dumps({"jsonrpc":"2.0","id":request["id"],"result":{}}),flush=True)
time.sleep(60)
'''


class ResilienceTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)

    def _command(self, source):
        script = Path(self.directory.name) / "server.py"
        script.write_text(source)
        return [sys.executable, "-u", str(script)]

    def test_server_notifications_do_not_end_the_session(self):
        with Client(command=self._command(CHATTY), typed=True) as memory:
            self.assertEqual(memory.predicates(), [])
            self.assertEqual(memory.recall("user", "prefers_editor"), [])

    def test_a_server_that_never_reads_times_out_instead_of_hanging(self):
        memory = Client(command=self._command(DEAF), typed=True, timeout=2)
        self.addCleanup(memory.close)
        with self.assertRaises(RecallError) as caught:
            memory.remember("user", "note", "x" * (1 << 20))
        self.assertEqual(caught.exception.code, "timeout")

    def test_a_missing_binary_is_a_recall_error(self):
        with self.assertRaises(RecallError) as caught:
            Client(command=[str(Path(self.directory.name) / "definitely-absent")])
        self.assertEqual(caught.exception.code, "transport_error")


# Stands in for the `recall` binary (and, under its old names, the `polign`
# CLI): `setup` writes the two files a managed local database leaves behind,
# and `mcp` answers list_predicates with the connection it was handed, so a
# test can see what the client passed on.
FAKE_POLIGN = r'''#!%s
import json, os, sys
args = sys.argv[1:]
if args[:1] == ["setup"] or args[:2] == ["recall", "setup"]:
    if os.environ.get("POLIGN_URL") or os.environ.get("POLIGN_API_KEY"):
        sys.exit("setup inherited a connection meant for another server")
    directory = args[args.index("-config-dir") + 1]
    if os.path.basename(directory) == "broken":
        sys.exit("local Recall database did not become ready")
    os.makedirs(directory, exist_ok=True)
    json.dump({"url": "http://127.0.0.1:4242", "pid": 1}, open(os.path.join(directory, "runtime.json"), "w"))
    open(os.path.join(directory, "local-key"), "w").write("plgn_local_secret\n")
    sys.exit(0)
for line in sys.stdin:
    request = json.loads(line)
    if "id" not in request:
        continue
    seen = [{"url": os.environ.get("POLIGN_URL"), "key": os.environ.get("POLIGN_API_KEY"), "argv": args}]
    result = {"content": [{"type": "text", "text": json.dumps(seen)}]} if request["method"] == "tools/call" else {}
    if request["method"] == "tools/list":
        names = ["remember", "recall", "forget"] if "-text" in args else ["remember", "recall", "forget", "list_predicates", "memory_history", "explain"]
        result = {"tools": [{"name": n} for n in names]}
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
''' % sys.executable


# A text-surface server: remember files one sentence, recall answers with
# memories, forget withdraws what it was asked to.
TEXT_FAKE = r'''
import json, sys
for line in sys.stdin:
    request = json.loads(line)
    if "id" not in request:
        continue
    result = {}
    if request["method"] == "tools/list":
        result = {"tools": [{"name": n} for n in ("remember", "recall", "forget")]}
    if request["method"] == "tools/call":
        name, args = request["params"]["name"], request["params"]["arguments"]
        if name == "remember":
            body = {"remembered": [{"text": "user prefers editor: zed", "replaces": ["user prefers editor: helix"]}],
                    "kept_as_text": True, "echo": args}
        elif name == "recall":
            body = {"memories": [{"text": "user prefers editor: zed", "since": "2026-10-03", "days_ago": 7,
                                  "before": [{"text": "helix", "since": "2026-09-01"}], "newer_field": 1}], "echo": args}
        elif name == "forget":
            body = {"forgotten": ["user prefers editor: zed"]}
        elif name == "history" and "old" not in args.get("question", ""):
            body = {"history": [{"about": "user prefers editor", "now": ["user prefers editor: zed"], "changes": [
                {"when": "2026-09-01T00:00:00Z", "change": "stated", "began": ["user prefers editor: helix"]},
                {"when": "2026-10-03T00:00:00Z", "change": "replaced", "ended": ["user prefers editor: helix"],
                 "began": ["user prefers editor: zed"], "said": "I switched to zed.", "newer_field": 1}]}], "echo": args}
        elif name == "diff":
            body = {"changes": [{"ended": ["user prefers editor: helix"], "began": ["user prefers editor: zed"]}], "echo": args}
        else:
            result = {"content": [{"type": "text", "text": 'unknown memory tool "%s"' % name}], "isError": True}
            print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
            continue
        result = {"content": [{"type": "text", "text": json.dumps(body)}]}
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
'''


class TextModeTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        path = Path(directory.name) / "text_server.py"
        path.write_text(TEXT_FAKE)
        self.command = [sys.executable, str(path)]
        typed = Path(directory.name) / "typed_server.py"
        typed.write_text(FAKE_POLIGN)
        self.typed_command = [sys.executable, str(typed)]

    def test_remember_ask_and_forget_in_words(self):
        # The text tools are the default; the client follows what the server lists.
        with Client(command=self.command) as memory:
            result = memory.remember(text="I switched to zed.", observed_at="2026-10-03T00:00:00Z")
            self.assertEqual(result, TextResult((Remembered("user prefers editor: zed", ("user prefers editor: helix",)),), True))
            self.assertEqual(memory.ask("which editor?", as_of="2026-10-10T00:00:00Z"),
                             [Memory("user prefers editor: zed", "2026-10-03", 7, (Earlier("helix", "2026-09-01"),))])
            self.assertEqual(memory.forget_text("my editor"), ["user prefers editor: zed"])

    def test_remember_a_conversation(self):
        with Client(command=self.command) as memory:
            sent = []
            tool = memory._tool
            memory._tool = lambda name, args: sent.append((name, args)) or tool(name, args)
            memory.remember(messages=[{"role": "assistant", "content": "Still in Seattle?"},
                                      {"role": "user", "content": "No, Portland."}])
            self.assertEqual(sent, [("remember", {"messages": [{"role": "assistant", "content": "Still in Seattle?"},
                                                               {"role": "user", "content": "No, Portland."}]})])
            with self.assertRaises(ValueError):
                memory.remember(text="x", messages=[{"role": "user", "content": "x"}])
            with self.assertRaises(ValueError):
                memory.remember()

    def test_history_and_diff_in_words(self):
        with Client(command=self.command) as memory:
            sent = []
            tool = memory._tool
            memory._tool = lambda name, args: sent.append((name, args)) or tool(name, args)
            self.assertEqual(memory.history_text("my editor"), [Timeline(
                "user prefers editor", ("user prefers editor: zed",),
                (Step("2026-09-01T00:00:00Z", "stated", (), ("user prefers editor: helix",)),
                 Step("2026-10-03T00:00:00Z", "replaced", ("user prefers editor: helix",), ("user prefers editor: zed",),
                      said="I switched to zed.")))])
            self.assertEqual(memory.diff("2026-09-15T00:00:00Z"),
                             [Change(("user prefers editor: helix",), ("user prefers editor: zed",))])
            memory.diff(datetime(2026, 9, 15, tzinfo=timezone.utc), until="2026-10-15T00:00:00Z")
            self.assertEqual(sent[1:], [("diff", {"from": "2026-09-15T00:00:00Z"}),
                                        ("diff", {"from": "2026-09-15T00:00:00+00:00", "to": "2026-10-15T00:00:00Z"})])

    def test_typed_timeline_and_diff(self):
        with Client(command=self.typed_command) as typed:
            replies = {
                "timeline": {"subject": "user", "predicate": "prefers_editor", "now": ["user prefers editor: zed"], "steps": [
                    {"at": "2026-09-01T00:00:00Z", "change": "stated", "predicate": "prefers_editor",
                     "statement": "user prefers editor: helix", "added": ["user prefers editor: helix"]},
                    {"at": "2026-10-03T00:00:00Z", "change": "replaced", "predicate": "prefers_editor",
                     "statement": "user prefers editor: zed", "evidence": "I switched to zed.",
                     "added": ["user prefers editor: zed"], "removed": ["user prefers editor: helix"]}]},
                "diff": {"changes": [{"subject": "user", "predicate": "prefers_editor",
                                      "before": ["user prefers editor: helix"], "after": ["user prefers editor: zed"],
                                      "added": ["user prefers editor: zed"], "removed": ["user prefers editor: helix"]}]},
            }
            sent = []
            typed._tool = lambda name, args: sent.append((name, args)) or replies[name]
            self.assertEqual(typed.timeline("user", "prefers_editor"), Timeline(
                "user prefers editor", ("user prefers editor: zed",),
                (Step("2026-09-01T00:00:00Z", "stated", (), ("user prefers editor: helix",)),
                 Step("2026-10-03T00:00:00Z", "replaced", ("user prefers editor: helix",), ("user prefers editor: zed",),
                      said="I switched to zed.")),
                "user", "prefers_editor"))
            self.assertEqual(typed.diff("2026-09-15T00:00:00Z", subject="user"), [Change(
                ("user prefers editor: helix",), ("user prefers editor: zed",), "user", "prefers_editor",
                ("user prefers editor: helix",), ("user prefers editor: zed",))])
            self.assertEqual(sent[1], ("diff", {"from": "2026-09-15T00:00:00Z", "subject": "user"}))

    def test_history_on_an_older_server_says_so(self):
        with Client(command=self.command) as memory:
            with self.assertRaises(RecallError) as failure:
                memory.history_text("old")
            self.assertEqual(failure.exception.code, "unsupported")
            self.assertIn("newer than 0.21", str(failure.exception))

    def test_ask_without_a_question_and_since(self):
        # A profile is an ask with no question; since narrows to what changed.
        with Client(command=self.command) as memory:
            sent = []
            tool = memory._tool
            memory._tool = lambda name, args: sent.append((name, args)) or tool(name, args)
            self.assertEqual(len(memory.ask()), 1)
            memory.ask(since="2026-10-01T00:00:00Z")
            memory.ask("which editor?", since="2026-10-01T00:00:00Z")
            self.assertEqual(sent, [("recall", {}),
                                    ("recall", {"since": "2026-10-01T00:00:00Z"}),
                                    ("recall", {"question": "which editor?", "since": "2026-10-01T00:00:00Z"})])

    def test_typed_and_text_calls_do_not_mix(self):
        with Client(command=self.command, text=True) as memory:
            with self.assertRaises(ValueError):
                memory.remember("user", "prefers_editor", "zed")
            with self.assertRaises(ValueError):
                memory.remember(text="x", statements=[])
            for call in (lambda: memory.recall("user", "prefers_editor"), memory.predicates,
                         lambda: memory.timeline("user", "prefers_editor"),
                         lambda: memory.diff("2026-09-15T00:00:00Z", subject="user"),
                         lambda: memory.history("user", "prefers_editor"),
                         lambda: memory.forget("user", "prefers_editor", all=True)):
                with self.assertRaises(ValueError):
                    call()
        with Client(command=self.typed_command) as typed:
            for call in (lambda: typed.history_text("my editor"),):
                with self.assertRaises(ValueError):
                    call()
            with self.assertRaises(ValueError):
                typed.ask("which editor?")
            with self.assertRaises(ValueError):
                typed.forget_text("my editor")

    def test_the_server_surface_must_match_what_was_asked(self):
        with self.assertRaises(ValueError):
            Client(command=self.command, typed=True)
        with self.assertRaises(ValueError):
            Client(command=self.typed_command, text=True)
        with self.assertRaises(ValueError):
            Client(command=self.command, text=True, typed=True)


@unittest.skipIf(sys.platform == "win32", "managed local databases are Unix only")
class LocalDirTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.recall = Path(self.directory.name) / "recall"
        self.recall.write_text(FAKE_POLIGN)
        self.recall.chmod(0o755)
        patcher = unittest.mock.patch("polign_recall.client.recall_bin", return_value=str(self.recall))
        patcher.start()
        self.addCleanup(patcher.stop)

    def test_local_dir_connects_to_the_managed_server(self):
        # A connection aimed at some other server must not leak into either step.
        with unittest.mock.patch.dict(os.environ, {"POLIGN_URL": "http://elsewhere:23000", "POLIGN_API_KEY": "plgn_other"}):
            with Client(local_dir=Path(self.directory.name) / "data", write=False, typed=True) as memory:
                (seen,) = memory.predicates()
        self.assertEqual(seen, {"url": "http://127.0.0.1:4242", "key": "plgn_local_secret",
                                "argv": ["mcp", "-typed"]})

    def test_agent_mode_adds_the_agent_flag(self):
        with Client(local_dir=Path(self.directory.name) / "data", agent=True, typed=True) as memory:
            (seen,) = memory.predicates()
        self.assertEqual(seen["argv"], ["mcp", "-write", "-agent", "-typed"])

    def test_the_text_tools_are_the_default(self):
        with Client(local_dir=Path(self.directory.name) / "data") as memory:
            (seen,) = memory._tool("list_predicates", {})
        self.assertEqual(seen["argv"], ["mcp", "-write", "-text"])
        with Client(local_dir=Path(self.directory.name) / "data", text=True) as memory:
            (seen,) = memory._tool("list_predicates", {})
        self.assertEqual(seen["argv"], ["mcp", "-write", "-text"])

    def test_without_recall_the_old_polign_commands_serve(self):
        with unittest.mock.patch("polign_recall.client.recall_bin", return_value=None), \
             unittest.mock.patch("polign_recall.client.polign_bin", return_value=str(self.recall)):
            # polign mcp predates -typed: no surface flag, and it serves the typed tools.
            with Client(local_dir=Path(self.directory.name) / "data", write=False, typed=True) as memory:
                (seen,) = memory.predicates()
        self.assertEqual(seen["argv"], ["mcp", "-memory-only"])

    def test_a_failed_local_start_is_a_recall_error(self):
        with self.assertRaises(RecallError) as caught:
            Client(local_dir=Path(self.directory.name) / "broken")
        self.assertEqual(caught.exception.code, "transport_error")
        self.assertIn("did not become ready", str(caught.exception))

    def test_local_dir_and_command_are_exclusive(self):
        with self.assertRaises(ValueError):
            Client(local_dir=self.directory.name, command=["polign", "mcp"])


# Stands in for `polign mcp -agent`: agent_resume on the id "busy" fails the
# way the real server does when another process holds the lease.
AGENT_FAKE = r'''
import json, sys
for line in sys.stdin:
    request = json.loads(line)
    if "id" not in request:
        continue
    result = {}
    if request["method"] == "tools/call":
        name, args = request["params"]["name"], request["params"]["arguments"]
        if name == "agent_resume" and args["agent_id"] == "busy":
            text = 'recall: agent lease is held by another process: held by "pod-a" until 2026-09-26T00:00:00Z'
            result = {"isError": True, "content": [{"type": "text", "text": text}]}
        elif name == "agent_resume":
            payload = {"agent_id": args["agent_id"], "fresh": False, "epoch": 3, "future_field": 1,
                       "working_state": {"goal": "g", "plan": ["a"], "version": 4, "extra": True},
                       "memories": [{"subject": "s", "predicate": "p", "value": "v", "confidence": 1,
                                     "source": "user_stated", "kind": "fact", "observed_at": "t", "event_id": "e"}],
                       "recent_turns": [{"seq": 7, "role": "user", "content": "hi", "at": "t"}],
                       "omitted": {"turns": 2}, "turn_seq": 7, "token_budget": 8000, "tokens": 50,
                       "briefing": "B", "args": args, "argv": sys.argv[1:]}
            result = {"content": [{"type": "text", "text": json.dumps(payload)}]}
        elif name == "agent_release":
            result = {"content": [{"type": "text", "text": json.dumps({"released": True})}]}
        else:
            result = {"content": [{"type": "text", "text": json.dumps(args)}]}
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
'''


class AgentTransportTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        script = Path(self.directory.name) / "fake.py"
        script.write_text(AGENT_FAKE)
        self.command = [sys.executable, "-u", str(script)]

    def test_resume_decodes_and_ignores_unknown_fields(self):
        with Client(command=self.command, agent=True) as client:
            self.assertTrue(client.agent_enabled)
            with client.resume("coder-1", token_budget=4000, lease_ttl=2.5, holder="me") as agent:
                context = agent.context
                self.assertEqual(context.epoch, 3)
                self.assertEqual(context.working_state.plan, ("a",))
                self.assertEqual(context.working_state.version, 4)
                self.assertEqual(context.memories[0].value, "v")
                self.assertEqual(context.recent_turns[0].seq, 7)
                self.assertEqual(context.omitted, {"turns": 2, "memories": 0, "outputs": 0})
                # The fake echoes nothing back for these, but the call shapes are checked.
                sent = agent._call("update_working_state", goal="x", plan=None)
                self.assertEqual(sent, {"agent_id": "coder-1", "goal": "x"})

    def test_a_held_lease_has_its_own_code(self):
        with Client(command=self.command, agent=True) as client:
            with self.assertRaises(RecallError) as caught:
                client.resume("busy")
            self.assertEqual(caught.exception.code, "lease_held")

    def test_agent_mode_needs_write_and_resume_needs_agent_mode(self):
        with self.assertRaises(ValueError):
            Client(command=self.command, agent=True, write=False)
        with Client(command=self.command) as client:
            with self.assertRaises(ValueError):
                client.resume("coder-1")

    def test_release_after_close_is_false(self):
        client = Client(command=self.command, agent=True)
        agent = client.resume("coder-1")
        client.close()
        self.assertFalse(agent.release())


FAKE_RECALL = r'''
import json, os, sys
if sys.argv[1:] == ["-version"]:
    print(os.environ.get("FAKE_VERSION", "0.23.0"))
    sys.exit(0)
with open(os.environ["FAKE_ENV_FILE"], "w") as f:
    json.dump({k: v for k, v in os.environ.items() if k.startswith(("RECALL_", "POLIGN_", "DATABASE_", "QDRANT_", "PG", "MONGODB_", "ANTHROPIC_", "TELEGRAM_", "PATH", "HOME"))}, f)
for line in sys.stdin:
    request = json.loads(line)
    if "id" not in request:
        continue
    result = {"tools": []} if request["method"] == "tools/list" else {}
    if request["method"] == "initialize":
        result = {"serverInfo": {"name": "recall", "version": "0.23.0", "database": {"backend": "local", "url": "/m", "server": "http://127.0.0.1:5"}}}
    print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
'''


class DatabaseEnvTests(unittest.TestCase):
    """How the client names the database to the binary, new and old."""

    serve, setup = ["recall", "mcp"], ["recall", "setup"]

    def env(self, version, backend, url, key):
        from polign_recall import client
        with unittest.mock.patch.object(client, "_version", return_value=version):
            return client._database_env(backend, url, key, self.serve, self.setup, 5)

    def test_a_current_binary_gets_the_three_names(self):
        self.assertEqual(self.env((0, 23, 0), "qdrant", "http://q:6333", "k"),
                         {"RECALL_BACKEND": "qdrant", "RECALL_BACKEND_URL": "http://q:6333", "RECALL_BACKEND_KEY": "k"})
        self.assertEqual(self.env((999,), "local", None, None), {"RECALL_BACKEND": "local"})
        self.assertEqual(self.env((1, 0, 0), None, Path("./memory"), None), {"RECALL_BACKEND_URL": "memory"})

    def test_an_older_binary_gets_the_names_it_knows(self):
        self.assertEqual(self.env((0, 22, 1), "polign", "http://h:23000", "plgn_x"),
                         {"RECALL_BACKEND": "polign", "POLIGN_URL": "http://h:23000", "POLIGN_API_KEY": "plgn_x"})
        self.assertEqual(self.env((0, 22, 1), None, "http://h:23000", None),
                         {"RECALL_BACKEND": "polign", "POLIGN_URL": "http://h:23000"})
        self.assertEqual(self.env((0, 22, 1), "pgvector", "postgres://h/db?sslmode=require", "pw"),
                         {"RECALL_BACKEND": "pgvector", "DATABASE_URL": "postgres://h/db?sslmode=require", "PGPASSWORD": "pw"})
        self.assertEqual(self.env((0, 22, 1), "mongodb", "mongodb://h/db", None),
                         {"RECALL_BACKEND": "mongodb", "MONGODB_URI": "mongodb://h/db"})
        with self.assertRaises(RecallError) as caught:
            self.env((0, 22, 1), "qdrant", "http://q:6333?distance=Dot", None)
        self.assertEqual(caught.exception.code, "unsupported")
        with self.assertRaises(RecallError):
            self.env((0, 22, 1), "redis", "redis://h", None)

    def test_an_older_binary_runs_setup_for_a_local_directory(self):
        from polign_recall import client
        with unittest.mock.patch.object(client, "_version", return_value=(0, 22, 1)), \
                unittest.mock.patch.object(client, "_local_server", return_value={"POLIGN_URL": "http://127.0.0.1:1", "POLIGN_API_KEY": "k"}) as local:
            self.assertEqual(client._database_env("local", "./memory", None, self.serve, self.setup, 5),
                             {"POLIGN_URL": "http://127.0.0.1:1", "POLIGN_API_KEY": "k"})
        local.assert_called_once_with(self.setup, "./memory", 5, True)

    def test_setup_for_a_local_directory_gets_the_same_minimal_environment(self):
        from polign_recall import client
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        (Path(directory.name) / "runtime.json").write_text('{"url": "http://127.0.0.1:1"}')
        (Path(directory.name) / "local-key").write_text("k\n")
        seen = {}

        def run(argv, **kwargs):
            seen.update(kwargs["env"])
            return subprocess.CompletedProcess(argv, 0, "", "")

        with unittest.mock.patch.dict(os.environ, {"TELEGRAM_BOT_TOKEN": "t", "ANTHROPIC_API_KEY": "a",
                                                   "POLIGN_URL": "http://stale:23000", "RECALL_COLLECTION": "team"}), \
                unittest.mock.patch.object(client.subprocess, "run", side_effect=run):
            self.assertEqual(client._local_server(self.setup, directory.name, 5, inherit_env=False),
                             {"POLIGN_URL": "http://127.0.0.1:1", "POLIGN_API_KEY": "k"})
        self.assertIn("PATH", seen)
        for absent in ("TELEGRAM_BOT_TOKEN", "ANTHROPIC_API_KEY", "POLIGN_URL", "RECALL_COLLECTION"):
            self.assertNotIn(absent, seen)

    def test_version_parsing(self):
        from polign_recall import client
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        for printed, want in [("0.23.0", (0, 23, 0)), ("v0.22.1", (0, 22, 1)), ("dev", (999,)), ("0.24.0-rc1", (0, 24, 0)), ("what", (0,))]:
            script = Path(directory.name) / f"recall-{printed}"
            script.write_text("#!" + sys.executable + "\n" + f"print({printed!r})\n")
            script.chmod(0o700)
            client._versions.clear()
            self.assertEqual(client._version(str(script)), want, printed)
        client._versions.clear()
        self.assertEqual(client._version(os.path.join(directory.name, "missing")), (0,))
        client._versions.clear()


class ClientDatabaseTests(unittest.TestCase):
    """The database arguments reach the binary, and only they do."""

    def setUp(self):
        from polign_recall import client
        client._versions.clear()
        self.addCleanup(client._versions.clear)
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        script = Path(self.directory.name) / "recall"
        script.write_text("#!" + sys.executable + " -u\n" + FAKE_RECALL)
        script.chmod(0o700)
        self.env_file = Path(self.directory.name) / "env.json"
        patch = unittest.mock.patch.dict(os.environ, {
            "RECALL_BIN": str(script), "FAKE_ENV_FILE": str(self.env_file),
            "POLIGN_URL": "http://stale:23000", "POLIGN_API_KEY": "stale", "RECALL_BACKEND": "mongodb",
            "RECALL_COLLECTION": "team", "DATABASE_URL": "postgres://app/db"})
        patch.start()
        self.addCleanup(patch.stop)

    def seen(self):
        return json.loads(self.env_file.read_text())

    def test_a_named_database_replaces_what_the_environment_says(self):
        with Client(backend="qdrant", backend_url="http://q:6333", backend_key="qk"):
            pass
        seen = self.seen()
        self.assertEqual(seen["RECALL_BACKEND"], "qdrant")
        self.assertEqual(seen["RECALL_BACKEND_URL"], "http://q:6333")
        self.assertEqual(seen["RECALL_BACKEND_KEY"], "qk")
        for stale in ("POLIGN_URL", "POLIGN_API_KEY", "DATABASE_URL"):
            self.assertNotIn(stale, seen)
        self.assertEqual(seen["RECALL_COLLECTION"], "team", "the collection is not about the database and is kept")

    def test_local_dir_is_the_local_backend_and_keeps_no_foreign_collection(self):
        with Client(local_dir=Path(self.directory.name) / "memory"):
            pass
        seen = self.seen()
        self.assertEqual(seen["RECALL_BACKEND"], "local")
        self.assertEqual(seen["RECALL_BACKEND_URL"], os.path.join(self.directory.name, "memory"))
        self.assertNotIn("RECALL_COLLECTION", seen)
        self.assertNotIn("POLIGN_URL", seen)

    def test_inherit_env_false_hands_the_binary_only_what_it_needs(self):
        with unittest.mock.patch.dict(os.environ, {"TELEGRAM_BOT_TOKEN": "t", "ANTHROPIC_API_KEY": "from-the-host"}):
            # The fake binary finds its report file in the environment, so the test passes that through.
            with Client(inherit_env=False, env={"ANTHROPIC_API_KEY": "given", "FAKE_ENV_FILE": str(self.env_file)}):
                pass
        seen = self.seen()
        self.assertNotIn("TELEGRAM_BOT_TOKEN", seen)
        self.assertEqual(seen["ANTHROPIC_API_KEY"], "given", "only what env= passes reaches the binary")
        self.assertIn("PATH", seen)
        self.assertEqual(seen["RECALL_BACKEND"], "mongodb", "Recall's own variables are kept")
        self.assertEqual(seen["RECALL_COLLECTION"], "team")
        with unittest.mock.patch.dict(os.environ, {"TELEGRAM_BOT_TOKEN": "t"}):
            with Client(inherit_env=False, local_dir=Path(self.directory.name) / "memory",
                        env={"FAKE_ENV_FILE": str(self.env_file)}):
                pass
        seen = self.seen()
        self.assertNotIn("TELEGRAM_BOT_TOKEN", seen)
        self.assertEqual(seen["RECALL_BACKEND"], "local")
        self.assertNotIn("RECALL_COLLECTION", seen)

    def test_inherit_env_false_needs_a_local_process(self):
        with self.assertRaises(ValueError):
            Client(url="http://s", api_key="rcl", inherit_env=False)

    def test_nothing_named_leaves_the_environment_to_the_binary(self):
        from polign_recall import Database
        with Client() as client:
            self.assertEqual(client.database, Database("local", "/m", "http://127.0.0.1:5"))
        seen = self.seen()
        self.assertEqual(seen["RECALL_BACKEND"], "mongodb")
        self.assertEqual(seen["POLIGN_URL"], "http://stale:23000")

    def test_an_older_binary_is_told_in_its_own_names(self):
        os.environ["FAKE_VERSION"] = "0.22.1"
        self.addCleanup(os.environ.pop, "FAKE_VERSION", None)
        with Client(backend="polign", backend_url="http://h:23000", backend_key="plgn_x"):
            pass
        seen = self.seen()
        self.assertEqual(seen["POLIGN_URL"], "http://h:23000")
        self.assertEqual(seen["POLIGN_API_KEY"], "plgn_x")
        self.assertNotIn("RECALL_BACKEND_URL", seen)

    def test_the_arguments_exclude_each_other_where_they_must(self):
        with self.assertRaises(ValueError):
            Client(local_dir="./x", backend="qdrant")
        with self.assertRaises(ValueError):
            Client(local_dir="./x", backend_url="./y")
        with self.assertRaises(ValueError):
            Client(command=["x"], backend="local")
        with self.assertRaises(ValueError):
            Client(url="http://recall:8080", api_key="rcl_x", backend_url="./x")
