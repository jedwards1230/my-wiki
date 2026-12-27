package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jedwards1230/my-wiki/internal/search"
	"github.com/jedwards1230/my-wiki/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestInitializeCapabilities drives a real MCP initialize handshake (over an
// in-memory transport pair) against the server New builds, and asserts the
// capabilities the SDK derives are ContextForge-federation-safe: truthy/
// non-empty resources and tools objects, never an explicit-but-empty `{}`.
//
// This locks in the ContextForge capability-parity requirement: leaving
// mcp.ServerOptions.Capabilities nil (server.go) makes the SDK auto-derive
// resources:{listChanged:true} from the registered resources and
// tools:{listChanged:true} from the registered tools —
// both serialize as truthy objects, which is what ContextForge's
// `if capabilities.get("resources"):` gate requires. Hand-setting an empty
// *mcp.ResourceCapabilities{} would reintroduce the falsy-`{}` trap.
func TestInitializeCapabilities(t *testing.T) {
	v := setupTestVault(t)
	srv := New(v, nil)

	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	serverSession, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	defer func() { _ = serverSession.Close() }()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer func() { _ = clientSession.Close() }()

	result := clientSession.InitializeResult()
	if result == nil {
		t.Fatal("expected a non-nil InitializeResult after the handshake")
	}

	// The negotiated revision is part of the contract, not incidental — assert
	// it rather than discarding it. mcp.Client.Connect probes server/discover
	// at the latest revision first and only falls back to the legacy
	// initialize handshake (capped at 2025-11-25) if the server can't serve
	// it, so anything other than protocolRevision here means the handshake
	// silently downgraded. See TestDiscoverAdvertisesNewProtocolOverHTTP for
	// the HTTP-transport equivalent, which is the one that catches a lost
	// StreamableHTTPOptions{Stateless: true}.
	if result.ProtocolVersion != protocolRevision {
		t.Errorf("negotiated protocolVersion = %q, want %q", result.ProtocolVersion, protocolRevision)
	}

	capsJSON, err := json.MarshalIndent(result.Capabilities, "", "  ")
	if err != nil {
		t.Fatalf("marshal capabilities: %v", err)
	}
	// Captured verbatim for the migration digest — see the PR description /
	// hand-off notes for the exact bytes produced by this assertion.
	t.Logf("initialize capabilities:\n%s", capsJSON)

	var caps map[string]any
	if err := json.Unmarshal(capsJSON, &caps); err != nil {
		t.Fatalf("unmarshal capabilities: %v", err)
	}

	resources, ok := caps["resources"].(map[string]any)
	if !ok || len(resources) == 0 {
		t.Fatalf("expected a truthy, non-empty resources capability, got: %#v", caps["resources"])
	}
	if lc, ok := resources["listChanged"].(bool); !ok || !lc {
		t.Errorf("expected resources.listChanged=true, got %v", resources["listChanged"])
	}

	tools, ok := caps["tools"].(map[string]any)
	if !ok || len(tools) == 0 {
		t.Fatalf("expected a truthy, non-empty tools capability, got: %#v", caps["tools"])
	}
	if lc, ok := tools["listChanged"].(bool); !ok || !lc {
		t.Errorf("expected tools.listChanged=true, got %v", tools["listChanged"])
	}
}

// TestSearchToolDescriptionsFavorIndexEngine locks in the wording change that
// stops steering callers into the slow substring/all path: the "wiki_search" tool
// description must not tell callers to use engine='all', and the "engine"
// parameter description must document 'index' — not 'substring' — as the
// default.
func TestSearchToolDescriptionsFavorIndexEngine(t *testing.T) {
	v := setupTestVault(t)
	searchSvc := service.NewSearchService(search.NewSubstringSearcher(v))
	srv := New(v, searchSvc)

	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	serverSession, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	defer func() { _ = serverSession.Close() }()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer func() { _ = clientSession.Close() }()

	res, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	var searchTool *mcp.Tool
	for _, tool := range res.Tools {
		if tool.Name == "wiki_search" {
			searchTool = tool
			break
		}
	}
	if searchTool == nil {
		t.Fatal("expected a \"wiki_search\" tool to be registered")
	}

	if strings.Contains(searchTool.Description, "engine='all'") {
		t.Errorf("search tool description should not steer callers to engine='all', got: %q", searchTool.Description)
	}

	// From the client, InputSchema is the raw JSON-marshaled schema
	// (map[string]any) rather than the server's *jsonschema.Schema type —
	// see the Tool.InputSchema doc comment in the SDK.
	inputSchema, ok := searchTool.InputSchema.(map[string]any)
	if !ok {
		t.Fatalf("expected InputSchema to be map[string]any, got %T", searchTool.InputSchema)
	}
	properties, ok := inputSchema["properties"].(map[string]any)
	if !ok {
		t.Fatal("expected input schema to have a properties object")
	}
	engineSchema, ok := properties["engine"].(map[string]any)
	if !ok {
		t.Fatal("expected an \"engine\" input schema property")
	}
	engineDesc, _ := engineSchema["description"].(string)
	if !strings.Contains(engineDesc, "'index' (default)") {
		t.Errorf("engine description should document 'index' as the default, got: %q", engineDesc)
	}
	if strings.Contains(engineDesc, "'substring' (default") {
		t.Errorf("engine description should no longer document 'substring' as the default, got: %q", engineDesc)
	}
}

// toolAccess is how a tool is annotated: what a client or gateway may assume
// before letting an agent call it.
type toolAccess struct{ readOnly, destructive bool }

// wantTools is every tool the server registers and its access class. A gateway
// in front of this server usually allow-lists tools by name, so a new or
// renamed tool has to be a deliberate change here.
var wantTools = map[string]toolAccess{
	"wiki_activity":   {readOnly: false, destructive: false},
	"wiki_delete":     {readOnly: false, destructive: true},
	"wiki_edit":       {readOnly: false, destructive: true},
	"wiki_lint":       {readOnly: true, destructive: false},
	"wiki_list":       {readOnly: true, destructive: false},
	"wiki_move":       {readOnly: false, destructive: true},
	"wiki_read":       {readOnly: true, destructive: false},
	"wiki_search":     {readOnly: true, destructive: false},
	"wiki_show":       {readOnly: true, destructive: false},
	"wiki_show_edits": {readOnly: true, destructive: false},
	"wiki_show_links": {readOnly: true, destructive: false},
	"wiki_tags":       {readOnly: true, destructive: false},
	"wiki_whoami":     {readOnly: true, destructive: false},
	"wiki_write":      {readOnly: false, destructive: true},
}

// TestToolNamesAndAccess fails when a registered tool has no entry in
// wantTools, when an entry has no tool, when the access annotations differ, or
// when a name lacks the wiki_ prefix that keeps it unique behind a gateway that
// serves several MCP servers from one URL.
func TestToolNamesAndAccess(t *testing.T) {
	v := setupTestVault(t)
	srv := New(v, service.NewSearchService(search.NewSubstringSearcher(v)))

	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	serverSession, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	defer func() { _ = serverSession.Close() }()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer func() { _ = clientSession.Close() }()

	res, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	got := make(map[string]bool, len(res.Tools))
	for _, tool := range res.Tools {
		got[tool.Name] = true
		if !strings.HasPrefix(tool.Name, "wiki_") {
			t.Errorf("tool %q: name must start with \"wiki_\"", tool.Name)
		}
		want, ok := wantTools[tool.Name]
		if !ok {
			t.Errorf("tool %q is registered but has no entry in wantTools", tool.Name)
			continue
		}
		if tool.Annotations == nil || tool.Annotations.DestructiveHint == nil {
			t.Errorf("tool %q: readOnlyHint and destructiveHint must be set explicitly", tool.Name)
			continue
		}
		access := toolAccess{readOnly: tool.Annotations.ReadOnlyHint, destructive: *tool.Annotations.DestructiveHint}
		if access != want {
			t.Errorf("tool %q: access = %+v, want %+v", tool.Name, access, want)
		}
	}
	for name := range wantTools {
		if !got[name] {
			t.Errorf("tool %q is in wantTools but not registered", name)
		}
	}
}
