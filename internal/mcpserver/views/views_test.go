package views

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestHTMLReturnsEmbeddedBuild(t *testing.T) {
	html, err := HTML("read", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(html, "<!doctype html>") {
		t.Errorf("read.html starts with %.40q", html)
	}
	if _, err := HTML("no-such-app", ""); err == nil {
		t.Error("an unknown app gave no error")
	}
}

func TestHTMLOverrideDir(t *testing.T) {
	dir := t.TempDir()
	embeddedHTML, err := HTML("read", dir) // the folder has no build yet
	if err != nil || embeddedHTML == "" {
		t.Fatalf("no fallback to the embedded build: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "read.html"), []byte("dev build"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := HTML("read", dir); err != nil || got != "dev build" {
		t.Errorf("HTML = %q, %v; want the override", got, err)
	}
}

// TestBuildsSuitAClientFrame keeps out what a client's frame breaks: files loaded
// from elsewhere, viewport heights, which grow with the frame they size, and
// colours that ignore the client's theme.
func TestBuildsSuitAClientFrame(t *testing.T) {
	external := regexp.MustCompile(`(?i)<(script|link|img)[^>]+(src|href)=`)
	viewportHeight := regexp.MustCompile(`[0-9](vh|svh|lvh|dvh|vmin|vmax|vb)\b`)
	style := regexp.MustCompile(`(?s)<style.*?</style>`)

	files, err := fs.Glob(embedded, "*.html")
	if err != nil || len(files) == 0 {
		t.Fatalf("no embedded apps: %v", err)
	}
	for _, name := range files {
		data, err := embedded.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if m := external.Find(data); m != nil {
			t.Errorf("%s loads a file: %s", name, m)
		}
		css := strings.Join(style.FindAllString(string(data), -1), "")
		if css == "" {
			t.Errorf("%s has no inlined styles", name)
		}
		if m := viewportHeight.FindString(css); m != "" {
			t.Errorf("%s uses a viewport height (%s)", name, m)
		}
		// For older browsers the build rewrites light-dark() into rules that
		// follow the computer's setting, not the theme the client asks for.
		if !strings.Contains(css, "light-dark(") || strings.Contains(css, "lightningcss-light") {
			t.Errorf("%s: light-dark() was rewritten; is cssTarget in views/build.mjs too old?", name)
		}
	}
}
