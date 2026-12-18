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
