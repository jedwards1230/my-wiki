# views

The MCP Apps my-wiki serves: small pages that an MCP client draws inside the
chat when a linked tool is called. Vite and TypeScript, no UI framework.

| App | Tool | What it does |
|---|---|---|
| `read` | `wiki_show` | Shows a page, follows its links in place, ticks its tasks |
| `review` | `wiki_show_edits` | Shows what an edit changed, one change at a time, and undoes any of it |
| `links` | `wiki_show_links` | Shows what links to a page and where it leads, and goes from page to page |

## Build

```bash
cd views
npm ci
npm run build   # type check, then one HTML file per app
npm test
```

The build writes `internal/mcpserver/views/<app>.html`, which the Go server
embeds. Commit it with the change: `go build` never runs npm, and the `Views` CI
job fails when the committed file is not what a fresh build gives.

To try a change without rebuilding the server, run `npm run watch`, start the
server with `WIKI_VIEWS_DIR=$PWD/../internal/mcpserver/views`, and restart it
after each build.

## Layout

- `<app>.html`: an app's entry. The build picks up every one it finds.
- `src/<app>/`: that app.
- `src/shared/`: what the apps have in common. A new app calls `start` from
  `start.ts`, which connects to the client and shows the loading and error
  states. `tree.ts` draws wiki content, and `problem.ts` turns the server's
  errors into sentences for a person.
- `internal/mcpserver/apps.go`: registers the resource and links the tool to it.

## Rules

- **Wiki content is untrusted.** The server sends a tree of allow-listed nodes
  (`internal/pageview`), never HTML. Build the page with `el` from
  `src/shared/dom.ts`, and never use `innerHTML`.
- An address opens only through the client, and only `http`, `https` or `mailto`.
- Hide or disable what the client can't do. `Host` in `src/shared/host.ts` has a
  method only when the client allows it.
- No `vh` or other viewport heights: the frame grows with its content, so they
  feed back on themselves. Some clients cut a frame off at 1000 pixels, so a card
  stops at 900 and scrolls inside.
- Text a person reads has no tool names, field names or paths in it.
- No forms, dialogs, pop-ups, storage or clipboard. Strict clients block them.
