#!/usr/bin/env python3
"""Debounced, non-blocking wiki-capture Stop hook.

Registered with `async: true`, so it runs in the background after the turn has
already ended: it adds no latency and cannot block or continue the turn (Claude
Code ignores `decision` from async hooks). At most once per debounce window it
asks a small model whether the session produced a fact that clears the wiki's
capture threshold (`meta/schema` > Inclusion Criteria: portable, durable,
non-redundant). If so, it returns ONE `additionalContext` note for the whole
session, which Claude Code hands to Claude on the next turn.

Gates, cheapest first (every gate exits 0 with no output):
  1. WIKI_CAPTURE_DISABLE set, or we are the evaluator's own child session.
  2. stop_hook_active: this stop is already a continuation caused by a Stop hook.
  3. Already suggested once this session.
  4. Inside the debounce window (WIKI_CAPTURE_INTERVAL).
  5. Background work in flight: the Stop input's `background_tasks` is
     non-empty (or, on Claude Code versions without that field, an async agent
     or background command in the transcript has no <task-notification> yet).
     Pending is not missing, so the window is left open for a later stop.
  6. The agent wrote to the wiki during the window: it is already capturing.
  7. The window is too short to hold anything worth a page.
  8. The evaluator says ok, errors, times out, or returns something unparseable.

Pages written to the wiki earlier in the session are passed to the evaluator as
already captured, so a later window never re-flags them.

Tunables (env):
  WIKI_CAPTURE_DISABLE    any non-empty value disables the hook
  WIKI_CAPTURE_INTERVAL   debounce window in seconds (default 600)
  WIKI_CAPTURE_MODEL      evaluator model (default claude-haiku-5-5)
  WIKI_CAPTURE_EFFORT     evaluator effort level (default low)
  WIKI_CAPTURE_TIMEOUT    evaluator timeout in seconds (default 45)
  WIKI_CAPTURE_STATE_DIR  where per-session state lives (default:
                          $CLAUDE_PLUGIN_DATA/wiki-capture, else the temp dir)

Run with --dry-run to print the gate trace to stderr without saving state.
"""

import json
import os
import re
import subprocess
import sys
import tempfile
import time
from datetime import datetime

MODEL = os.environ.get("WIKI_CAPTURE_MODEL", "claude-haiku-5-5")
EFFORT = os.environ.get("WIKI_CAPTURE_EFFORT", "low")
MAX_WINDOW_CHARS = 8000
MIN_WINDOW_CHARS = 300
MAX_WRITTEN_PAGES = 20


def _int_env(name, default):
    try:
        return int(os.environ.get(name, default))
    except ValueError:
        return default


INTERVAL = _int_env("WIKI_CAPTURE_INTERVAL", 600)
EVAL_TIMEOUT_S = _int_env("WIKI_CAPTURE_TIMEOUT", 45)

WIKI_MUTATIONS = ("write", "edit", "move")


def is_wiki_write(tool_name):
    """True for wiki MCP tools that change pages.

    Covers the gateway form (mcp__homelab-gw__wiki-write), a directly
    configured server (mcp__my-wiki__write) and this plugin's own server
    (mcp__plugin_my-wiki_my-wiki__edit).
    """
    if not tool_name.startswith("mcp__") or "__" not in tool_name[5:]:
        return False
    server, tool = tool_name[5:].rsplit("__", 1)
    if tool.startswith("wiki-"):
        return tool[5:] in WIKI_MUTATIONS
    return tool in WIKI_MUTATIONS and "wiki" in server


# Tool results that mean "this is now running in the background".
BACKGROUND_LAUNCH = re.compile(
    r"Async agent launched|running in background|Resuming agent", re.IGNORECASE
)
TASK_DONE = re.compile(r"<tool-use-id>(toolu_[A-Za-z0-9]+)</tool-use-id>")

EVAL_PROMPT = """\
You review an excerpt of a Claude Code session and decide whether it produced \
a fact that belongs in a shared wiki. The wiki is a curated knowledge base read \
by people and agents on other machines, who have no access to this session, \
repo or tool, so most session facts do not belong there.

A fact qualifies only if it passes all three tests of the wiki's capture \
threshold:
1. Portable: it means something to a reader with no access to the originating \
repo, working tree, machine or tool. Local lore fails this test however durable \
it is: build or run commands, CLI or tool flags, library, framework, plugin or \
editor idioms, linter quirks, local file paths, dependency versions. Those \
belong in the repo's docs or in the agent's local memory.
2. Durable: it stays true beyond the current task: a decision, a stable fact \
about the household, infrastructure, a person or a project, a recurring gotcha, \
or synthesized research.
3. Non-redundant: it is not already captured. The pages listed under \
<already_written> were written to the wiki in this session; treat whatever they \
cover as captured, and do not ask for them to be re-read, re-verified or \
rewritten.

Only settled facts count. A fact that depends on work still in flight (a \
background agent or task that has not reported, an open or unmerged pull \
request, a deploy or rollout not yet confirmed) is pending, not missing: answer \
ok, and it can be captured after it settles.

Reply with one JSON object and nothing else:
- {"ok": true} for routine, exploratory or conversational excerpts, pending \
work, local lore, or anything already captured. This is the usual answer.
- {"ok": false, "fact": "<the fact, one sentence>"} only for a settled fact \
that clearly passes all three tests.
If you are unsure, answer {"ok": true}.

<already_written>
{written}
</already_written>

<excerpt>
{window}
</excerpt>
"""

NUDGE = (
    "Wiki capture candidate from earlier in this session: {fact} If it is still "
    "accurate, offer the user to save it to the wiki, after checking for an "
    "existing page (bar: meta/schema, Inclusion Criteria). This is a one-time "
    "suggestion; if the user is busy with something else, mention it briefly "
    "at a natural stopping point instead of interrupting."
)


class Trace:
    """Collects the gate decisions; printed to stderr under --dry-run."""

    def __init__(self, enabled):
        self.enabled = enabled

    def __call__(self, msg):
        if self.enabled:
            print(f"[wiki-capture] {msg}", file=sys.stderr)


def _iso_to_epoch(ts):
    if not ts:
        return 0.0
    try:
        # Python < 3.11 (macOS system python3) rejects a trailing "Z".
        return datetime.fromisoformat(ts.replace("Z", "+00:00")).timestamp()  # noqa: FURB162
    except ValueError:
        return 0.0


def _text_of(content):
    """Human-readable text from a message's content field."""
    if isinstance(content, str):
        s = content.strip()
        # Hook, command and notification wrappers are not conversation.
        if s.startswith(("<", "[")) or "stop_hook" in s:
            return ""
        return s
    if isinstance(content, list):
        parts = [
            b.get("text", "")
            for b in content
            if isinstance(b, dict) and b.get("type") == "text"
        ]
        return "\n".join(p for p in parts if p).strip()
    return ""


def _result_text(block):
    c = block.get("content")
    if isinstance(c, str):
        return c
    if isinstance(c, list):
        return " ".join(x.get("text", "") for x in c if isinstance(x, dict))
    return ""


def scan_transcript(path, since_epoch):
    """One pass over the session JSONL.

    Returns a dict with:
      window         user/assistant text newer than since_epoch, tail-capped
      pending        tool_use ids of background work with no completion yet
      written_before wiki pages written at or before since_epoch
      written_since  wiki pages written after since_epoch

    The transcript format is not a documented contract, so every lookup is
    defensive and an unreadable file yields an empty scan (which stays silent).
    """
    msgs, pending, done = [], set(), set()
    written_before, written_since = [], []
    try:
        with open(path) as f:
            for line in f:
                if "task-notification" in line:
                    done.update(TASK_DONE.findall(line))
                try:
                    o = json.loads(line)
                except ValueError:
                    continue
                if not isinstance(o, dict) or o.get("type") not in (
                    "user",
                    "assistant",
                ):
                    continue
                newer = _iso_to_epoch(o.get("timestamp")) > since_epoch
                content = (o.get("message") or {}).get("content")
                if isinstance(content, list):
                    for b in content:
                        if not isinstance(b, dict):
                            continue
                        if b.get("type") == "tool_use" and is_wiki_write(
                            b.get("name", "")
                        ):
                            page = (b.get("input") or {}).get("path") or b.get("name")
                            (written_since if newer else written_before).append(page)
                        elif b.get(
                            "type"
                        ) == "tool_result" and BACKGROUND_LAUNCH.search(
                            _result_text(b)
                        ):
                            pending.add(b.get("tool_use_id"))
                if o.get("isMeta") or not newer:
                    continue
                text = _text_of(content)
                if text:
                    msgs.append(f"[{o['type']}] {text}")
    except OSError:
        return {
            "window": "",
            "pending": set(),
            "written_before": [],
            "written_since": [],
        }

    kept, total = [], 0
    for m in reversed(msgs):  # tail-first so the newest content survives the cap
        total += len(m)
        kept.append(m)
        if total >= MAX_WINDOW_CHARS:
            break
    window = "\n\n".join(reversed(kept))[-MAX_WINDOW_CHARS:]
    return {
        "window": window,
        "pending": {p for p in pending if p and p not in done},
        "written_before": written_before,
        "written_since": written_since,
    }


def build_prompt(window, written):
    pages = sorted(set(written))[:MAX_WRITTEN_PAGES]
    listing = "\n".join(f"- {p}" for p in pages) or "(none)"
    return EVAL_PROMPT.replace("{written}", listing).replace("{window}", window)


def evaluate(prompt):
    """Ask the evaluator model. Returns (ok, fact), or None on any failure."""
    env = dict(os.environ)
    env["WIKI_CAPTURE_EVAL"] = "1"  # belt and braces: the child skips this hook
    cmd = [
        "claude",
        "-p",
        prompt,
        "--model",
        MODEL,
        "--effort",
        EFFORT,
        "--output-format",
        "text",
        "--tools",
        "",
        "--strict-mcp-config",
        "--no-session-persistence",
        "--settings",
        '{"disableAllHooks": true}',
    ]
    try:
        proc = subprocess.run(
            cmd,
            check=False,
            capture_output=True,
            text=True,
            timeout=EVAL_TIMEOUT_S,
            env=env,
            stdin=subprocess.DEVNULL,
        )
    except (OSError, subprocess.SubprocessError):
        return None
    if proc.returncode != 0:
        return None
    return parse_verdict(proc.stdout)


def parse_verdict(text):
    m = re.search(r"\{.*\}", text or "", re.DOTALL)
    if not m:
        return None
    try:
        result = json.loads(m.group(0))
    except ValueError:
        return None
    if not isinstance(result, dict):
        return None
    fact = result.get("fact") or result.get("reason") or ""
    return bool(result.get("ok", True)), str(fact).strip()


def render_output(fact):
    """The hook's stdout JSON for a capture candidate.

    As an async hook, Claude Code delivers additionalContext to Claude on the
    next turn; it never blocks or continues the turn that just ended.
    """
    msg = NUDGE.format(fact=fact.rstrip(".") + ".")
    return {"hookSpecificOutput": {"hookEventName": "Stop", "additionalContext": msg}}


def _state_path(session_id):
    base = os.environ.get("WIKI_CAPTURE_STATE_DIR")
    if not base:
        data = os.environ.get("CLAUDE_PLUGIN_DATA")
        base = (
            os.path.join(data, "wiki-capture")
            if data
            else os.path.join(tempfile.gettempdir(), "my-wiki-capture-hook")
        )
    safe = re.sub(r"[^A-Za-z0-9_.-]", "_", session_id)
    return os.path.join(base, f"{safe}.json")


def _load_state(path):
    try:
        with open(path) as f:
            state = json.load(f)
        if isinstance(state, dict):
            return state
    except (OSError, ValueError):
        pass
    return {"last_eval": 0, "suggested": False}


def _save_state(path, state, dry_run):
    if dry_run:
        return
    try:
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as f:
            json.dump(state, f)
    except OSError:
        pass


def run(payload, now=None, dry_run=False, evaluator=None):
    """Core decision. Returns the stdout dict, or None to stay silent."""
    trace = Trace(dry_run)
    now = time.time() if now is None else now
    evaluator = evaluator or evaluate

    if os.environ.get("WIKI_CAPTURE_DISABLE"):
        trace("disabled via WIKI_CAPTURE_DISABLE")
        return None
    if os.environ.get("WIKI_CAPTURE_EVAL"):
        trace("evaluator child session")
        return None
    if payload.get("stop_hook_active"):
        trace("stop_hook_active: already continuing from a Stop hook")
        return None

    transcript_path = payload.get("transcript_path")
    if not transcript_path or not os.path.exists(transcript_path):
        trace("no transcript")
        return None

    state_path = _state_path(payload.get("session_id") or "unknown")
    state = _load_state(state_path)
    if state.get("suggested"):
        trace("already suggested this session")
        return None
    since = float(state.get("last_eval", 0) or 0)
    if not dry_run and now - since < INTERVAL:
        trace(f"debounced ({int(now - since)}s < {INTERVAL}s)")
        return None

    # Pending is not missing. `background_tasks` is the documented signal; the
    # transcript heuristic only covers Claude Code versions that lack it.
    tasks = payload.get("background_tasks")
    if tasks:
        trace(f"background work in flight: {len(tasks)} task(s)")
        return None
    scan = scan_transcript(transcript_path, since)
    if tasks is None and scan["pending"]:
        trace(f"background work in flight (transcript): {len(scan['pending'])}")
        return None

    # Claim the window before anything slow, so a second async run that starts
    # while the evaluator is thinking sees the debounce and exits.
    state["last_eval"] = now
    _save_state(state_path, state, dry_run)
    if scan["written_since"]:
        trace(f"wiki already written this window: {sorted(set(scan['written_since']))}")
        return None

    # The transcript can lag the turn that just ended; add its final text.
    window = scan["window"]
    last = (payload.get("last_assistant_message") or "").strip()
    if last and last[:200] not in window:
        window = (window + "\n\n[assistant] " + last)[-MAX_WINDOW_CHARS:]
    if len(window) < MIN_WINDOW_CHARS:
        trace(f"window too short ({len(window)} chars)")
        return None

    verdict = evaluator(build_prompt(window, scan["written_before"]))
    if verdict is None:
        trace("evaluator failed; staying silent")
        return None
    ok, fact = verdict
    if ok or not fact:
        trace("evaluator: ok")
        return None

    state["suggested"] = True
    _save_state(state_path, state, dry_run)
    trace(f"capture candidate: {fact}")
    return render_output(fact)


def main():
    dry_run = "--dry-run" in sys.argv[1:]
    try:
        payload = json.load(sys.stdin)
        if not isinstance(payload, dict):
            return
        out = run(payload, dry_run=dry_run)
    except Exception:  # noqa: BLE001 -- fail safe: never break the parent session
        return
    if out:
        print(json.dumps(out))


if __name__ == "__main__":
    main()
    sys.exit(0)
