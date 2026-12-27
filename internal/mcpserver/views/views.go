// Package views embeds the built MCP Apps, one self-contained HTML file each.
//
// The files are built from the views/ TypeScript project at the repo root (see
// views/README.md) and committed here, so `go build` never needs npm.
package views

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
)

// MIMEType is the type an MCP Apps host requires before it draws a resource. It
// is RESOURCE_MIME_TYPE in @modelcontextprotocol/ext-apps.
const MIMEType = "text/html;profile=mcp-app"

//go:embed *.html
var embedded embed.FS

// HTML returns the built file for the named app. When overrideDir is set and
// holds a build of that app, that file is used instead of the embedded one, so
// a change in views/ shows up without rebuilding the server.
func HTML(name, overrideDir string) (string, error) {
	file := name + ".html"
	if overrideDir != "" {
		if data, err := os.ReadFile(filepath.Join(overrideDir, file)); err == nil {
			return string(data), nil
		}
	}
	data, err := embedded.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("no app named %q: %w", name, err)
	}
	return string(data), nil
}
