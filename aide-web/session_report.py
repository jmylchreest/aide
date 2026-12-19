"""Build an offline report of recent local root conversations for one project."""
import argparse
from datetime import datetime
import json
from pathlib import Path
import sqlite3
import sys

from session_steps import counts, open_v2, output_size, price, request, tool


def records(file):
    with file.open(encoding="utf8") as stream:
        for line in stream:
            try:
                yield json.loads(line)
            except json.JSONDecodeError:
                # A live writer may still be appending its last record.
                continue


def ms(row):
    return int(datetime.fromisoformat(row["timestamp"].replace("Z", "+00:00")).timestamp() * 1000)


def new(start, prompt=""):
    return dict(start=start, end=None, calls=0, tools=[], replies=0, prompt=prompt, answer="", usage=None, failures=0)


def record_tool(turn, name):
    turn["calls"] += 1
    if isinstance(name, str) and name:
        turn["tools"].append(name)


def add(turn, counters):
    if any(type(n) is not int or n < 0 for n in counters):
        return
    turn["usage"] = [a+b for a, b in zip(turn["usage"] or [0]*4, counters)]


def codex(rows, text, session=None):
    calls, effort = {}, {}
    turns, seen = {}, set()
    active = None
    for row in rows:
        p = row.get("payload") or {}
        kind = p.get("type")
        if row["type"] == "event_msg" and kind == "task_started":
            active = p.get("turn_id")
            if active:
                turns.setdefault(active, new(ms(row)))
        owner = p.get("turn_id") or active
        turn = turns.get(owner)
        if row["type"] == "token_usage_record":
            key = p.get("response_id")
            if key in seen:
                continue
            if key:
                seen.add(key)
            # Even an unusable response supersedes the previous thread total.
            if session is not None:
                session.pop("snapshot", None)
            if not turn or not key or not p.get("turn_id"):
                if turn:
                    turn["incomplete"] = True
                continue
            total = (p.get("thread_token_usage") or {}).get("total_tokens")
            if session is not None and counts([total]):
                session["snapshot"] = dict(total=total)
            u = p.get("usage") or {}
            cached = u.get("cached_input_tokens", 0)
            written = u.get("cache_write_input_tokens", 0)
            if not counts([cached, written, u.get("input_tokens"), u.get("output_tokens")]):
                turn["incomplete"] = True
                continue
            request(turn, [cached, u["input_tokens"]-cached-written, written, u["output_tokens"]],
                    p.get("model"), u.get("reasoning_output_tokens"), effort=effort.get(owner))
            continue
        if not turn:
            continue
        if row["type"] == "turn_context" and p.get("effort"):
            effort[owner] = p["effort"]
        elif kind == "configuration_update" and isinstance(p.get("reasoning"), dict):
            effort[owner] = p["reasoning"].get("effort")
        elif row["type"] == "response_item":
            if kind in ("function_call", "custom_tool_call"):
                record_tool(turn, p.get("name"))
                call = tool(turn, p.get("name"), p.get("arguments") or p.get("input"), text)
                if p.get("call_id"):
                    calls[p["call_id"]] = call
            if kind in ("function_call_output", "custom_tool_call_output"):
                call = calls.pop(p.get("call_id"), None)
                if call is not None:
                    output_size(call, p.get("output"))
            if kind == "message" and p.get("role") == "assistant":
                turn["replies"] += 1
        elif row["type"] == "event_msg":
            item = p.get("item") or {}
            if kind == "item_completed" and item.get("type") in ("CommandExecution", "McpToolCall"):
                if item.get("exit_code") not in (None, 0) or item.get("status") in ("failed", "Failed"):
                    turn["failures"] += 1
            if text and kind == "item_completed" and item.get("type") == "UserMessage":
                turn["prompt"] = " ".join(c.get("text", "") for c in item.get("content", []))
            if kind == "user_message" and text:
                turn["prompt"] = p.get("message") or ""
            if kind in ("task_complete", "turn_aborted"):
                turn["end"] = ms(row)
                turn["aborted"] = kind == "turn_aborted"
                if text:
                    turn["answer"] = p.get("last_agent_message") or ""
                if p.get("turn_id") == active:
                    active = None
    return list(turns.values())


def claude(rows, text):
    ancestry, turns, replies = {}, {}, {}
    for row in rows:
        if row.get("isSidechain") or not row.get("uuid"):
            continue
        owner = ancestry.get(row.get("parentUuid"))
        m = row.get("message") or {}
        content = m.get("content", [])
        if isinstance(content, str):
            content = [{"type":"text","text":content}]
        if row["type"] == "user" and not row.get("isMeta") and not any(
            c["type"] == "tool_result" for c in content
        ) and any(c["type"] == "text" for c in content):
            owner = row.get("promptId") or row["uuid"]
            prompt = " ".join(c["text"] for c in content if c["type"] == "text") if text else ""
            turns.setdefault(owner, new(ms(row), prompt))
        ancestry[row["uuid"]] = owner
        if owner and row["type"] == "user":
            turns[owner]["failures"] += sum(
                c["type"] == "tool_result" and bool(c.get("is_error")) for c in content
            )
        if not owner or row["type"] != "assistant" or not m.get("id"):
            continue
        t = turns[owner]
        for block in content:
            if block["type"] == "tool_use":
                record_tool(t, block.get("name"))
        if text:
            for c in content:
                if c["type"] == "text":
                    t["answer"] = c["text"]
        # A model response may have several content blocks with the same usage.
        if m.get("usage"):
            replies[m["id"]] = owner, m["usage"]
    for owner, u in replies.values():
        t = turns[owner]
        t["replies"] += 1
        add(t, [u.get("cache_read_input_tokens", 0), u.get("input_tokens"),
                u.get("cache_creation_input_tokens", 0), u.get("output_tokens")])
    return list(turns.values())


def opencode(db, sid, text):
    turns = {}
    for mid, start, raw in db.execute(
        "SELECT id,time_created,data FROM message WHERE session_id=? ORDER BY time_created,id", (sid,)
    ):
        m = json.loads(raw)
        user = m["role"] == "user"
        if user:
            turns[mid] = new(start)
            turns[mid]["kind"] = "synthetic"
        t = turns.get(mid if user else m.get("parentID"))
        if not t:
            continue
        if not user:
            t["replies"] += 1
            u = m.get("tokens") or {}
            cache = u.get("cache") or {}
            if u.get("input") or u.get("output") or cache.get("read"):
                add(t, [cache.get("read", 0), u.get("input"), cache.get("write", 0), u.get("output")])
        for (raw_part,) in db.execute(
            "SELECT data FROM part WHERE message_id=? ORDER BY time_created,id", (mid,)
        ):
            part = json.loads(raw_part)
            if part["type"] == "tool":
                record_tool(t, part.get("tool"))
                t["failures"] += (part.get("state") or {}).get("status") == "error"
            if user and part["type"] == "compaction":
                t["kind"] = "compaction"
            if user and part["type"] in ("text", "file") and not part.get("synthetic"):
                t.pop("kind", None)
            if text and part["type"] == "text" and not part.get("synthetic"):
                t["prompt" if user else "answer"] = part.get("text", "")
    return list(turns.values())


def collect(root, limit, text):
    home = Path.home()
    result = []
    for host, folder, pattern in [
        ("Codex", home/".codex/sessions", "**/rollout*.jsonl"),
        ("Claude Code", home/".claude/projects", "*/*.jsonl"),
    ]:
        count = 0
        for f in sorted(folder.glob(pattern), key=lambda p: -p.stat().st_mtime):
            if host == "Claude Code" and f.parent.name != str(root).replace("/", "-").replace(".", "-"):
                continue
            if host == "Codex":
                meta = next(records(f), {}).get("payload", {})
                if meta.get("cwd") != str(root) or isinstance(meta.get("source"), dict) and "subagent" in meta["source"]:
                    continue
                session = {}
                turns = codex(records(f), text, session)
            else:
                if next((r["cwd"] for r in records(f) if "cwd" in r), None) != str(root):
                    continue
                turns = claude(records(f), text)
            if turns:
                result.append(dict(host=host, turns=turns, **(session if host == "Codex" else {})))
                count += 1
            if count >= limit:
                break
    path = home/".local/share/opencode/opencode.db"
    if path.exists():
        db = sqlite3.connect(path.as_uri()+"?mode=ro", uri=True)
        try:
            db.execute("BEGIN")
            tables = {r[0] for r in db.execute("SELECT name FROM sqlite_master WHERE type='table'")}
            if {"session_v2", "session_message", "session_part"} <= tables:
                for sid, cost, *mix in db.execute(
                    "SELECT id,cost,tokens_cache_read,tokens_input,tokens_cache_write,tokens_output "
                    "FROM session_v2 WHERE directory=? AND parent_id IS NULL ORDER BY time_updated DESC LIMIT ?",
                    (str(root), limit)
                ):
                    turns = open_v2(db, sid, text, new)
                    if turns:
                        record = dict(host="OpenCode", turns=turns)
                        if counts(mix):
                            record["snapshot"] = dict(counts=mix, total=sum(mix))
                            if price(cost):
                                record["snapshot"]["cost"] = cost
                        result.append(record)
            if {"session", "message", "part"} <= tables:
                for (sid,) in db.execute(
                    "SELECT id FROM session WHERE directory=? AND parent_id IS NULL ORDER BY time_updated DESC LIMIT ?",
                    (str(root), limit)
                ):
                    turns = opencode(db, sid, text)
                    if turns:
                        result.append(dict(host="OpenCode", turns=turns))
        finally:
            db.close()
    return dict(version=1, project=root.name, sessions=result)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--project", type=Path, default=Path.cwd())
    parser.add_argument("--limit", type=int, default=5, choices=range(1, 51), metavar="1..50")
    parser.add_argument("--include-text", action="store_true", help="Include private prompts, tool inputs and answers without redaction")
    args = parser.parse_args()
    report = collect(args.project.resolve(), args.limit, args.include_text)
    json.dump(report, sys.stdout)
