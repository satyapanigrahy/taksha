"""`tak agent`: a read-only agent loop (port of internal/loop). The model only
thinks; tak runs every tool, behind guardrails: a plan the person approves,
tools limited to the plan, a step and prompt budget, and an audit log."""
import json
import time
from dataclasses import dataclass, field
from typing import Callable, Optional

from . import audit


class Stopped(Exception):
    """The person stopped the run."""


@dataclass
class Tool:
    name: str
    desc: str
    run: Callable
    cloud: str = ""


@dataclass
class Session:
    root: str
    asker: object
    cloud: str = ""  # set only by choose_cloud, from the person's answer


def _clip(s: str, n: int) -> str:
    return s[:n] + "...(cut)" if len(s) > n else s


def _compact(a) -> str:
    return json.dumps(a) if a else ""


def _parse(raw: str) -> dict:
    i, j = raw.find("{"), raw.rfind("}")
    if i < 0 or j < i:
        raise ValueError("the model did not answer with JSON: " + _clip(raw, 200))
    try:
        return json.loads(raw[i:j + 1])
    except ValueError as e:
        raise ValueError(f"could not read the model's answer: {e}")


def _prompt(goal, tools, plan, steps, planning) -> str:
    b = ["You are the planning brain of tak, a tool that connects existing services to existing cloud resources. "
         "You have no tools of your own; reply with ONE JSON object and nothing else.\n",
         f"Goal: {goal}\n\nTools you may ask tak to run (read-only):\n"]
    b += [f"- {t.name}: {t.desc}\n" for t in tools]
    b.append("\nRules: never assume which cloud; call choose_cloud before any cloud tool. If a resource is missing or "
             "an answer is unclear, use ask_user. You cannot change anything; end by saying what the person should do next.\n")
    if planning:
        b.append('Reply now with the plan: {"plan":["step", ...],"tools":["tool names you expect to use"]}\n')
        return "".join(b)
    b.append("Approved plan: " + " | ".join(plan) + "\n")
    if steps:
        b.append("\nSo far:\n")
        b += [f"{n}. {s[0]} {_compact(s[1])} => {_clip(s[2], 2000)}\n" for n, s in enumerate(steps, 1)]
    b.append('Reply with {"tool":"name","args":{"k":"v"},"why":"short reason"} for the next step, '
             'or {"done":"summary and what to do next"} when finished.\n')
    return "".join(b)


def _log(root, kind, tool, args, note, ok):
    d = _dir(root)
    with open(d / "agent-log.jsonl", "a", encoding="utf-8") as f:
        f.write(json.dumps({"time": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "by": audit.user(),
                            "kind": kind, "tool": tool, "args": args, "note": note, "ok": ok}, separators=(",", ":")) + "\n")


def _dir(root):
    from pathlib import Path
    d = Path(root) / ".taksha"
    d.mkdir(parents=True, exist_ok=True)
    return d


def run(goal, root, brain, asker, tools, out=lambda s: None, max_steps=15, max_chars=200000) -> str:
    s = Session(root, asker)
    by_name = {t.name: t for t in tools}
    sent = 0

    def think(prompt):
        nonlocal sent
        sent += len(prompt)
        return _parse(brain(prompt))

    plan = think(_prompt(goal, tools, None, None, True))
    if not plan.get("plan"):
        raise RuntimeError("the model did not give a plan, so nothing was run")
    out("Plan:")
    for i, p in enumerate(plan["plan"], 1):
        out(f"  {i}. {p}")
    out("Tools it wants: " + ", ".join(plan.get("tools") or []))
    ok = asker.confirm("Approve this plan? (it can only look, never change anything)")
    _log(root, "plan", "", None, " | ".join(plan["plan"]), ok)
    if not ok:
        raise Stopped("stopped by you")
    approved = {"ask_user", "choose_cloud", *(plan.get("tools") or [])}

    steps, limit, n = [], max_steps, 0
    while True:
        if n >= limit or sent >= max_chars:
            why = "used the prompt budget" if sent >= max_chars else f"reached {n} steps"
            _log(root, "limit", "", None, why, False)
            if not asker.confirm(f"The agent {why}. Allow 5 more steps?"):
                raise RuntimeError(f"stopped: the agent {why}")
            limit += 5
            max_chars += max_chars // 4
        r = think(_prompt(goal, tools, plan["plan"], steps, False))
        if r.get("done"):
            _log(root, "done", "", None, r["done"], True)
            return r["done"]
        name, args = r.get("tool", ""), r.get("args") or {}
        t = by_name.get(name)
        if t is None:
            res = f"refused: no such tool {name}. Use one from the list."
        elif name not in approved and not asker.confirm(
                f"The agent wants {name}, which is not in the approved plan ({r.get('why', '')}). Allow?"):
            res = f"refused: the person did not allow {name}"
        else:
            approved.add(name)
            if t.cloud and not s.cloud:
                res = "refused: the cloud is not chosen. Call choose_cloud first; never assume one."
            elif t.cloud and t.cloud != s.cloud:
                res = f"refused: this tool is for {t.cloud} but the person chose {s.cloud}"
            else:
                out(f"-> {name} {_compact(args)}")
                try:
                    res = t.run(s, args)
                except Exception as e:
                    res = "error: " + str(e)
        if res.startswith("refused"):
            out("   " + res)
        _log(root, "tool", name, args, _clip(res.split("\n")[0], 200), not res.startswith("refused"))
        steps.append((name, args, res))
        n += 1
