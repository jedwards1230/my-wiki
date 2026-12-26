# my-wiki Claude Code plugin

Connects Claude Code to a my-wiki server and nudges the agent, at most once per
session, to save durable knowledge it turns up.

- **MCP server** (`.mcp.json`): the wiki's MCP tools (`wiki_read`,
  `wiki_write`, `wiki_edit`, `wiki_search`, …). Set `MY_WIKI_MCP_URL` to your server's `/mcp` endpoint.
- **Wiki-capture Stop hook** (`hooks/`): described below.

## Wiki-capture hook

After a turn ends, the hook asks a small model whether the session has produced
a fact that clears the wiki's capture threshold: the three tests in the vault's
`meta/schema` page (Inclusion Criteria). A fact must be **portable** (useful
without this repo, machine or tool), **durable** (outlives the current task) and
**non-redundant** (not already in the wiki). If one does, the hook hands Claude a
one-line suggestion on the next turn, and Claude offers it to you. Most sessions
never see a suggestion.

The hook does not read `meta/schema` at run time: the three tests are copied by
hand into the evaluator prompt (`EVAL_PROMPT` in `hooks/wiki-capture.py`). When
the schema's Inclusion Criteria change, update that prompt too.

### It never blocks a turn

The hook is registered with `async: true`. Claude Code starts it after the turn
ends and does not wait for it, so it adds no latency. An async hook cannot block
or continue a turn: Claude Code ignores `decision` from it. Its
`additionalContext` reaches Claude at the start of the next turn.

### When it stays silent

Every check below exits silently, and most cost nothing:

1. `WIKI_CAPTURE_DISABLE` is set, or the hook is running inside its own
   evaluator child.
2. `stop_hook_active` is true.
3. It has already made its one suggestion this session.
4. It already ran within the last `WIKI_CAPTURE_INTERVAL` seconds.
5. **Work is still in flight.** The Stop input's `background_tasks` lists
   running subagents, shells, workflows and similar tasks. Pending work is not
   missing work, so the hook leaves the window open and checks again on a later
   stop. On Claude Code versions without that field, it looks for async-agent or
   background-command launches in the transcript that have no completion
   notification yet. Work that stays pending for longer than
   `WIKI_CAPTURE_PENDING_MAX`, such as a dev server or a long CI watch, stops
   holding the hook back.
6. **The agent already wrote to the wiki in this window.** Any `wiki_write`,
   `wiki_edit` or `wiki_move` call counts, whichever MCP server or gateway serves
   it: `mcp__my-wiki__wiki_edit`, `mcp__<gateway>__wiki_write`, and so on. So do
   the unprefixed names (`mcp__my-wiki__write`) of servers older than the
   `wiki_` prefix.
   Pages written earlier in the session are passed to the evaluator as already
   captured, so a later window never flags them again.
7. The new conversation since the last check is under 300 characters.
8. The evaluator answers `ok`, fails, times out or returns unparseable output.

Concurrent runs for one session share a lock, so only one of them calls the
evaluator per window and at most one ever suggests. The suggested fact is
collapsed to a single line, capped at 300 characters, and handed to Claude as
quoted data, because the excerpt it comes from can contain text fetched from
untrusted pages.

The evaluator is a `claude -p` call with no tools, no MCP servers, hooks
disabled and session persistence off. It is told to treat anything that depends
on an unreported agent, an open PR or an unconfirmed deploy as pending.

### Settings

| Variable | Default | Effect |
|---|---|---|
| `WIKI_CAPTURE_DISABLE` | unset | Any non-empty value turns the hook off. |
| `WIKI_CAPTURE_INTERVAL` | `600` | Minimum seconds between evaluations in one session. |
| `WIKI_CAPTURE_MODEL` | `claude-haiku-5-5` | Evaluator model. |
| `WIKI_CAPTURE_EFFORT` | `low` | Evaluator effort level (`low` … `max`). |
| `WIKI_CAPTURE_TIMEOUT` | `45` | Evaluator timeout, seconds. Claude Code does not time out async hooks, so this is the only limit. |
| `WIKI_CAPTURE_PENDING_MAX` | `7200` | Seconds that background work may keep the hook silent before it evaluates anyway. |
| `WIKI_CAPTURE_STATE_DIR` | `$CLAUDE_PLUGIN_DATA/wiki-capture` | Per-session state (last check time, whether it has suggested). Falls back to the system temp dir. |

Set them in the `env` block of your Claude Code `settings.json`, or export them
in the shell that launches Claude Code.

### Testing and dry runs

```bash
python3 -m unittest discover -s plugins/my-wiki/hooks
```

The tests use a fake evaluator, so they call no model. To see what the real
hook would decide for a transcript, pipe a Stop payload into it with
`--dry-run`. A dry run ignores saved state and the debounce, saves nothing, and
prints each check's outcome to stderr. It does call the evaluator:

```bash
echo '{"session_id":"dry","transcript_path":"/path/to/session.jsonl","background_tasks":[]}' \
  | python3 plugins/my-wiki/hooks/wiki-capture.py --dry-run
```

The hook needs only `python3` (3.9 or later) and the `claude` CLI on `PATH`.
