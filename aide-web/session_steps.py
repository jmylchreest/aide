"""Normalize transcript measurements without copying output or private reasoning."""
import json
import math
from pathlib import Path


def price(value):
    return type(value) in (int, float) and math.isfinite(value) and value >= 0


def counts(values):
    return all(type(n) is int and n >= 0 for n in values)


def request(turn, usage, model=None, reasoning=None, cost=None, effort=None):
    if not counts(usage):
        turn["incomplete"] = True
        turn.pop("cost", None)
        return
    step = dict(usage=usage)
    if isinstance(model, str) and model:
        step["model"] = model
        if turn.get("model", model) != model:
            model = "Multiple models"
        turn["model"] = model
    if type(reasoning) is int and reasoning >= 0:
        step["reasoning"] = reasoning
    if isinstance(effort, str) and effort in ("none", "minimal", "low", "medium", "high", "xhigh", "max"):
        step["effort"] = effort
    if price(cost):
        step["cost"] = cost
    steps = turn.setdefault("requests", [])
    if not turn.get("incomplete") and price(cost) and (not steps or "cost" in turn):
        turn["cost"] = turn.get("cost", 0) + cost
    else:
        turn.pop("cost", None)
    steps.append(step)
    turn["usage"] = [a+b for a, b in zip(turn["usage"] or [0]*4, usage)]


def output_size(call, output):
    if isinstance(output, str):
        output = [dict(text=output)]
    if isinstance(output, list):
        parts = [part["text"] for part in output if isinstance(part, dict)
                 and isinstance(part.get("text"), str)]
        if parts:
            call["bytes"] = sum(len(part.encode("utf8")) for part in parts)


def tool(turn, name, args, text):
    call = {"name": name or "Tool"}
    if text and args:
        if isinstance(args, dict):
            path = args.get("path") or args.get("filePath")
            args = args.get("command") or " · ".join(
                str(x) for x in (args.get("pattern"), Path(path).name if isinstance(path, str) else None) if x)
        if isinstance(args, str) and args:
            call["input"] = args.strip()[:500]
    turn.setdefault("results", []).append(call)
    return call


def token_mix(tokens):
    cache = tokens.get("cache") or {}
    return [cache.get("read"), tokens.get("input"), cache.get("write"), tokens.get("output")]


def open_v2(db, sid, text, new_turn):
    # Root CLI sessions are sequential. Never carry ownership across idle or
    # compaction boundaries. Keep session overhead out of individual turns.
    turns, current = [], None
    parts = {}
    for mid, kind, raw in db.execute(
        "SELECT message_id,type,data FROM session_part WHERE session_id=? "
        "AND type IN ('tool','text') ORDER BY message_id,ordinal", (sid,)
    ):
        if text or kind == "tool":
            parts.setdefault(mid, []).append(json.loads(raw))
    for mid, kind, start, raw in db.execute(
        "SELECT id,type,time_created,data FROM session_message WHERE session_id=? ORDER BY seq", (sid,)
    ):
        data = json.loads(raw)
        if kind == "user":
            current = new_turn(start, data.get("text", "") if text else "")
            turns.append(current)
        elif kind in ("idle", "compaction"):
            if current and start >= current["start"]:
                current["end"] = start
            current = None
        elif kind == "assistant":
            if current is None:
                current = new_turn(start)
                current["kind"] = "unlinked"
                turns.append(current)
            current["replies"] += 1
            model = data.get("model") or {}
            tokens = data.get("tokens") or {}
            request(current, token_mix(tokens), "/".join(filter(None, [
                model.get("providerID"), model.get("id")])), tokens.get("reasoning"), data.get("cost"))
            answer = []
            for part in parts.get(mid, []):
                if part["type"] == "text" and text:
                    answer.append(part.get("text", ""))
                elif part["type"] == "tool":
                    state = part.get("state") or {}
                    name = part.get("name") or "Tool"
                    current["calls"] += 1
                    current["tools"].append(name)
                    current["failures"] += state.get("status") == "error"
                    call = tool(current, name, state.get("input"), text)
                    output_size(call, state.get("content"))
            if answer:
                current["answer"] = "\n".join(answer)
    return turns
