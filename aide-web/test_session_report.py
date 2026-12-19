import json
import sqlite3
import unittest

from session_report import claude, codex, opencode


class SessionReportTest(unittest.TestCase):
    def test_codex_counts_once_and_keeps_cache_inside_input(self):
        start = dict(type="event_msg", timestamp="2026-01-01T12:00:00Z",
                     payload=dict(type="task_started", turn_id="a"))
        event = dict(type="token_usage_record", payload=dict(
            turn_id="a", response_id="r",
            usage=dict(input_tokens=90, cached_input_tokens=70, output_tokens=10),
            thread_token_usage=dict(input_tokens=800)))
        prompt = dict(type="event_msg", payload=dict(
            type="item_completed", turn_id="a",
            item=dict(type="UserMessage", content=[dict(text="private")])))
        tool = dict(type="response_item", payload=dict(type="function_call", name="Read", arguments="secret"))
        turn, = codex([start, prompt, tool, event, event], False)
        self.assertEqual(turn["tools"], ["Read"])
        self.assertNotIn("secret", json.dumps(turn))
        self.assertEqual(turn["usage"], [70, 20, 0, 10])
        self.assertEqual(turn["prompt"], "")

    def test_claude_tool_result_continues_its_parent(self):
        prompt = dict(type="user", uuid="u", timestamp="2026-01-01T00:00:00Z",
                      message=dict(content="question"))
        a = dict(type="assistant", uuid="a", parentUuid="u", message=dict(
            id="reply", content=[], usage=dict(input_tokens=20, output_tokens=5,
                                               cache_read_input_tokens=100)))
        result = dict(type="user", uuid="r", parentUuid="a", message=dict(
            content=[dict(type="tool_result", is_error=True)]))
        turn, = claude([prompt, a, result, dict(a, uuid="b", parentUuid="r")], False)
        self.assertEqual(turn["usage"], [100, 20, 0, 5])
        self.assertEqual(turn["failures"], 1)

    def test_opencode_reply_uses_parent_and_keeps_compaction_distinct(self):
        db = sqlite3.connect(":memory:")
        self.addCleanup(db.close)
        db.executescript("""
            CREATE TABLE message(id, session_id, time_created, data);
            CREATE TABLE part(id, message_id, time_created, data);
        """)
        for i, m in enumerate([dict(role="user"), dict(role="user"),
                               dict(role="assistant", parentID=0, tokens=dict(input=3, output=5))]):
            db.execute("insert into message values(?,1,?,?)", (i, i, json.dumps(m)))
        db.execute("insert into part values(0,0,1,?)", (json.dumps(dict(type="text", text="private")),))
        db.execute("insert into part values(1,1,2,?)", (json.dumps(dict(type="compaction")),))
        first, second = opencode(db, 1, False)
        self.assertEqual(first["usage"], [0, 3, 0, 5])
        self.assertEqual(second["kind"], "compaction")
        self.assertNotIn("private", str(first))


class RequestDetailTest(unittest.TestCase):
    def test_codex_tool_output_by_id_and_explicit_effort(self):
        rows = [
            dict(type="event_msg", timestamp="2026-01-01T12:00:00Z", payload=dict(type="task_started", turn_id="a")),
            dict(type="turn_context", payload=dict(turn_id="a", effort="high")),
            dict(type="response_item", payload=dict(type="custom_tool_call", name="exec", input="private", call_id="x")),
            dict(type="response_item", payload=dict(type="custom_tool_call_output", call_id="x", output=[dict(text="é")])),
            dict(type="token_usage_record", payload=dict(turn_id="a", response_id="r", model="demo",
                 usage=dict(input_tokens=100, cached_input_tokens=20, cache_write_input_tokens=5,
                            output_tokens=10, reasoning_output_tokens=4))),
        ]
        turn, = codex(rows, False)
        self.assertEqual(turn["results"], [dict(name="exec", bytes=2)])
        self.assertEqual(turn["requests"], [dict(model="demo", usage=[20,75,5,10], effort="high", reasoning=4)])
        self.assertNotIn("cost", turn)
        self.assertEqual(codex(rows, True)[0]["results"][0]["input"], "private")

    def test_opencode_v2_keeps_prices_and_text_separate(self):
        from session_steps import open_v2
        from session_report import new
        db = sqlite3.connect(":memory:")
        self.addCleanup(db.close)
        db.executescript("""
            CREATE TABLE session_message(id,session_id,type,time_created,data,seq);
            CREATE TABLE session_part(message_id,session_id,type,data,ordinal);
        """)
        tokens = dict(input=4, cache=dict(read=10,write=0), output=3, reasoning=8)
        for i,(kind,data) in enumerate([
            ("user",dict(text="private")), ("assistant",dict(cost=0,tokens=tokens)),
            ("assistant",dict(tokens=tokens)), ("idle",{}), ("assistant",dict(cost=0.01,tokens=tokens))
        ]):
            db.execute("insert into session_message values(?,1,?,?,?,?)",(i,kind,i,json.dumps(data),i))
        db.execute("insert into session_part values(1,1,'tool',?,0)", (json.dumps(dict(
            type="tool",name="read",state=dict(input=dict(path="private"),content=[dict(text="text")]))),))
        a,b = open_v2(db,1,False,new)
        self.assertNotIn("private",str(a))
        self.assertEqual(a["results"], [dict(name="read", bytes=4)])
        self.assertEqual(a["usage"],[20,8,0,6])
        self.assertEqual(a["requests"][0]["cost"],0)
        self.assertNotIn("cost",a)
        self.assertEqual(b["kind"],"unlinked")
        self.assertEqual(open_v2(db,1,True,new)[0]["prompt"],"private")

    def test_codex_replaces_or_clears_snapshot_even_when_new_usage_is_partial(self):
        start = dict(type="event_msg", timestamp="2026-01-01T12:00:00Z",
                     payload=dict(type="task_started", turn_id="a"))
        first = dict(type="token_usage_record", payload=dict(
            turn_id="a", response_id="first", usage=dict(input_tokens=100, output_tokens=5),
            thread_token_usage=dict(total_tokens=105)))
        for total in (310, None):
            with self.subTest(total=total):
                last = dict(type="token_usage_record", payload=dict(
                    turn_id="a", response_id="last", usage=dict(input_tokens=200),
                    thread_token_usage=dict(total_tokens=total)))
                session = {}
                turn, = codex([start, first, last, first], False, session)
                self.assertTrue(turn["incomplete"])
                self.assertEqual(session.get("snapshot"), dict(total=total) if total else None)

    def test_opencode_v2_preserves_ordered_response_parts_only_when_opted_in(self):
        from session_steps import open_v2
        from session_report import new
        db = sqlite3.connect(":memory:")
        self.addCleanup(db.close)
        db.executescript("""
            CREATE TABLE session_message(id,session_id,type,time_created,data,seq);
            CREATE TABLE session_part(message_id,session_id,type,data,ordinal);
            INSERT INTO session_message VALUES(1,1,'user',1,'{}',1),(2,1,'assistant',2,'{}',2);
        """)
        for ordinal, kind, value in [(3,"text","second"), (2,"reasoning","hidden"), (1,"text","first")]:
            db.execute("INSERT INTO session_part VALUES(2,1,?,?,?)",
                       (kind, json.dumps(dict(type=kind, text=value)), ordinal))
        self.assertEqual(open_v2(db, 1, True, new)[0]["answer"], "first\nsecond")
        self.assertEqual(open_v2(db, 1, False, new)[0]["answer"], "")
