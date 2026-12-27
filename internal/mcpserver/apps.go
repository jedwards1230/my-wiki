package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/jedwards1230/my-wiki/internal/mcpserver/views"
	"github.com/jedwards1230/my-wiki/internal/pageview"
	"github.com/jedwards1230/my-wiki/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// app is an MCP App: a page the client draws inside the chat when a tool linked
// to it is called. The HTML is internal/mcpserver/views/<name>.html, built from
// views/<name>.html.
type app struct{ name, title, description string }

var readApp = app{
	name:        "read",
	title:       "Read a wiki page",
	description: "Shows one wiki page and follows its links in place.",
}

var reviewApp = app{
	name:        "review",
	title:       "See what an edit changed",
	description: "Shows what an edit changed on a wiki page and undoes any of it.",
}

var linksApp = app{
	name:        "links",
	title:       "See what connects to a page",
	description: "Shows which wiki pages link to a page, in which sentence, and where it leads.",
}

func (a app) uri() string { return "ui://my-wiki/" + a.name }

// toolMeta links a tool to the app. Clients without MCP Apps ignore it.
func (a app) toolMeta() mcp.Meta {
	return mcp.Meta{"ui": map[string]any{"resourceUri": a.uri()}}
}

// registerApp serves the app's HTML as a resource. viewsDir overrides the
// embedded build when it isn't empty.
func registerApp(s *mcp.Server, a app, viewsDir string) {
	html, err := views.HTML(a.name, viewsDir)
	if err != nil {
		panic(err) // the build is embedded, so this is a coding error
	}
	// The app draws its own border and loads nothing from the network, so it
	// declares no domains and the host's strict default policy stays in place.
	meta := mcp.Meta{"ui": map[string]any{"prefersBorder": false}}
	s.AddResource(
		&mcp.Resource{
			Name:        "my-wiki " + a.name,
			Title:       a.title,
			Description: a.description,
			URI:         a.uri(),
			MIMEType:    views.MIMEType,
			Meta:        meta,
		},
		func(_ context.Context, _ *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
				{URI: a.uri(), MIMEType: views.MIMEType, Text: html, Meta: meta},
			}}, nil
		},
	)
}

// showHandler returns the same text as wiki_read, plus the page as data for the
// read app.
func showHandler(svc *pageview.Service) mcp.ToolHandler {
	return func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, err := unmarshalArgs(req)
		if err != nil {
			return errorResult(err.Error()), nil
		}
		path := getStringArg(args, "path")
		if path == "" {
			return errorResult("path is required"), nil
		}
		page, markdown, err := svc.Show(path)
		if err != nil {
			return errorResult(err.Error()), nil
		}
		return structuredResult(page, markdown), nil
	}
}

// showEditsHandler returns what earlier edits changed, for the review app.
func showEditsHandler(svc *pageview.Service) mcp.ToolHandler {
	return func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			Path  string             `json:"path"`
			Edits []service.PastEdit `json:"edits"`
		}
		if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
			return errorResult(err.Error()), nil
		}
		if args.Path == "" {
			return errorResult("path is required"), nil
		}
		edits, text, err := svc.ShowEdits(args.Path, args.Edits)
		if err != nil {
			return errorResult(err.Error()), nil
		}
		return structuredResult(edits, text), nil
	}
}

// showLinksHandler returns the links to and from a page, for the links app.
func showLinksHandler(svc *pageview.Service) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, err := unmarshalArgs(req)
		if err != nil {
			return errorResult(err.Error()), nil
		}
		path := getStringArg(args, "path")
		if path == "" {
			return errorResult("path is required"), nil
		}
		links, text, err := svc.ShowLinks(ctx, path)
		if err != nil {
			return errorResult(err.Error()), nil
		}
		return structuredResult(links, text), nil
	}
}
