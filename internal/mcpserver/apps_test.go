package mcpserver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jedwards1230/my-wiki/internal/mcpserver/views"
	"github.com/jedwards1230/my-wiki/internal/vault"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// connectTo returns a client session with a server for v.
func connectTo(t *testing.T, v *vault.Vault, opts ...Option) *mcp.ClientSession {
	t.Helper()
	serverEnd, clientEnd := mcp.NewInMemoryTransports()
	server, err := New(v, nil, opts...).Connect(t.Context(), serverEnd, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(t.Context(), clientEnd, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func call(t *testing.T, s *mcp.ClientSession, tool string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	return res
}

// TestAppToolsLinkToTheirResource follows the path a client takes: from a tool's
// metadata to the resource, checking what it needs to draw the app at each step.
func TestAppToolsLinkToTheirResource(t *testing.T) {
	session := connectTo(t, setupTestVault(t))
	want := map[string]string{
		"wiki_show":       "ui://my-wiki/read",
		"wiki_show_edits": "ui://my-wiki/review",
		"wiki_show_links": "ui://my-wiki/links",
	}

	tools, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		ui, _ := tool.Meta["ui"].(map[string]any)
		uri, _ := ui["resourceUri"].(string)
		if uri != want[tool.Name] {
			t.Errorf("%s opens the app %q, want %q", tool.Name, uri, want[tool.Name])
		}
		if uri == "" {
			continue
		}
		res, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			t.Errorf("%s: %v", uri, err)
			continue
		}
		got := res.Contents[0]
		if got.URI != uri || got.MIMEType != views.MIMEType || !strings.HasPrefix(got.Text, "<!doctype html>") {
			t.Errorf("%s: got %s, %s, %.20q", uri, got.URI, got.MIMEType, got.Text)
		}
		if meta, _ := got.Meta["ui"].(map[string]any); meta == nil || meta["csp"] != nil {
			t.Errorf("%s: meta = %v, want ui settings and no extra domains", uri, got.Meta)
		}
	}
}

func TestViewsDirReplacesTheEmbeddedApp(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "read.html"), []byte("dev build"), 0o600); err != nil {
		t.Fatal(err)
	}
	session := connectTo(t, setupTestVault(t), WithViewsDir(dir))
	res, err := session.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: readApp.uri()})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Contents[0].Text; got != "dev build" {
		t.Errorf("served %.40q, want the build in the folder", got)
	}
}

// TestShowMatchesRead holds wiki_show to wiki_read: the same text for a page it
// may show, and the same refusal for one it may not.
func TestShowMatchesRead(t *testing.T) {
	v := setupTestVault(t)
	secret := filepath.Join(v.Dir, ".obsidian", "secret.md")
	if err := os.WriteFile(secret, []byte("---\ntitle: Secret\n---\nhidden\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	session := connectTo(t, v)

	tests := []struct {
		path string
		ok   bool
	}{
		{"index", true},
		{"index.md", true},
		{"project/alpha", true},
		{"raw/unprocessed", true},
		{"nonexistent", false},
		{".obsidian/secret", false},
		{"/.obsidian/secret", false},
		{"../outside", false},
		{"project/../.obsidian/secret", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			read := call(t, session, "wiki_read", map[string]any{"path": tt.path})
			show := call(t, session, "wiki_show", map[string]any{"path": tt.path})
			if read.IsError == tt.ok || show.IsError == tt.ok {
				t.Fatalf("IsError: wiki_read %v, wiki_show %v, want %v", read.IsError, show.IsError, !tt.ok)
			}
			if got, want := getTextContent(show), getTextContent(read); got != want {
				t.Errorf("wiki_show text:\n%s\nwiki_read text:\n%s", got, want)
			}
			if (show.StructuredContent != nil) != tt.ok {
				t.Errorf("structured content = %v", show.StructuredContent)
			}
		})
	}
}

func TestShowReturnsThePageAsData(t *testing.T) {
	session := connectTo(t, setupTestVault(t))
	res := call(t, session, "wiki_show", map[string]any{"path": "index"})
	got, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"date":"2026-01-01","intro":[{"c":[{"c":["about"],"page":"about","t":"a"}],"t":"p"}],"path":"index","sections":[],"title":"Home"}`
	if string(got) != want {
		t.Errorf("structured content:\n%s\nwant:\n%s", got, want)
	}
}

// TestShowEditsUsesWhatEditReturned follows an agent: it edits a page, then
// passes its operations and the receipt from the result to wiki_show_edits.
func TestShowEditsUsesWhatEditReturned(t *testing.T) {
	session := connectTo(t, setupTestVault(t))
	ops := []any{map[string]any{"find": "Content.", "replace": "Better content."}}
	edited := call(t, session, "wiki_edit", map[string]any{"path": "project/alpha", "operations": ops})
	if edited.IsError {
		t.Fatal(getTextContent(edited))
	}
	// The app and the model both find the receipt at the start of the last block.
	last := edited.Content[len(edited.Content)-1].(*mcp.TextContent).Text
	first, _, _ := strings.Cut(last, "\n")
	receipt, ok := strings.CutPrefix(first, "Receipt: ")
	if !ok || !strings.Contains(getTextContent(edited), "Better content.") {
		t.Fatalf("want the page first and the receipt last, got %q", last)
	}

	show := func() *mcp.CallToolResult {
		return call(t, session, "wiki_show_edits", map[string]any{
			"path": "project/alpha", "edits": []any{map[string]any{"operations": ops, "receipt": receipt}},
		})
	}
	res := show()
	data, _ := json.Marshal(res.StructuredContent)
	if res.IsError || !strings.Contains(string(data), `"t":"now"`) {
		t.Errorf("structured content = %s\n%s", data, getTextContent(res))
	}
	if text := getTextContent(res); !strings.Contains(text, "- Content.\n+ Better content.") {
		t.Errorf("text = %s", text)
	}

	undo := map[string]any{"path": "project/alpha", "operations": []any{map[string]any{"find": "Better content.", "replace": "Content."}}, "unchanged_since": receipt}
	if res := call(t, session, "wiki_edit", undo); res.IsError {
		t.Errorf("undo: %s", getTextContent(res))
	}
	for name, res := range map[string]*mcp.CallToolResult{"undo again": call(t, session, "wiki_edit", undo), "show again": show()} {
		if !res.IsError || getTextContent(res) != "the page has changed since this edit" {
			t.Errorf("%s: %s", name, getTextContent(res))
		}
	}
}

// TestErrorsTheAppsKnow pins the wording views/src/shared/problem.ts looks for
// to choose what a person reads.
func TestErrorsTheAppsKnow(t *testing.T) {
	session := connectTo(t, setupTestVault(t))
	op := func(find, replace string) []any {
		return []any{map[string]any{"find": find, "replace": replace, "unique": true}}
	}
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"wiki_show", map[string]any{"path": "nope/nope"}, "page not found"},
		{"wiki_show_links", map[string]any{"path": "nope/nope"}, "page not found"},
		{"wiki_show", map[string]any{"path": ".obsidian/x"}, "page not found"},
		{"wiki_show", map[string]any{"path": "project"}, "is a directory, not a page"},
		{"wiki_edit", map[string]any{"path": "project/alpha", "operations": op("nope", "x")}, "find string not found"},
		{"wiki_edit", map[string]any{"path": "project/alpha", "operations": op("t", "x")}, "find string occurs"},
		{"wiki_edit", map[string]any{"path": "project/alpha", "operations": op("title:", "x:")}, "frontmatter"},
	} {
		if res := call(t, session, tc.tool, tc.args); !res.IsError || !strings.Contains(getTextContent(res), tc.want) {
			t.Errorf("%s %v: %q, want %q", tc.tool, tc.args, getTextContent(res), tc.want)
		}
	}
}
