package pageview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jedwards1230/my-wiki/internal/service"
)

func showLinks(t *testing.T, s *Service, path string) *Links {
	t.Helper()
	links, _, err := s.ShowLinks(t.Context(), path)
	if err != nil {
		t.Fatalf("ShowLinks(%q): %v", path, err)
	}
	return links
}

// brief is one line per link: "path: before[words]after".
func brief(links []Link) []string {
	out := []string{}
	for _, l := range links {
		where := l.Path
		if where == "" {
			where = "?" + l.Title
		}
		if l.Embed {
			out = append(out, where+": embed")
			continue
		}
		out = append(out, fmt.Sprintf("%s: %s[%s]%s", where, l.Before, l.Words, l.After))
	}
	return out
}

func wantLinks(t *testing.T, got []Link, want ...string) {
	t.Helper()
	if b := brief(got); !slices.Equal(b, want) {
		t.Errorf("got\n  %s\nwant\n  %s", strings.Join(b, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestShowLinksBothWays(t *testing.T) {
	s, _ := newService(t, map[string]string{
		"net/nas.md": "---\ntitle: The NAS\ntags: [x]\ndate: 2026-01-01\ndescription: Holds our files\n---\n\n" +
			"Next to the [[router]]. Runs from the [[backup-battery|backup battery]].\n\nTest the [[backup-battery]] and see [[nas|this page]] or [a site](https://example.com/router).\n",
		"net/router.md":               "Guests can't reach the [[nas]].\n",
		"a/index.md":                  "- [[net/nas]]\n",
		"a/zebra.md":                  "By [address](../net/nas.md#part).\n",
		"a/nothing.md":                "It says nas, but links to nothing.\n",
		"a/code.md":                   "`[[nas]]`\n\n```\n[[nas]]\n```\n",
		"meta/index.md":               "---\ntitle: Meta\ntags: [x]\ndate: 2026-01-01\ngenerated: true\n---\n\n- [[net/nas]]\n",
		"meta/log.md":                 "## [[nas]] 3 changes\n",
		"meta/activity/2026-01-01.md": "- edited [[nas]]\n",
	})
	got := showLinks(t, s, "net/nas.md")
	if got.Path != "net/nas" || got.Title != "The NAS" || got.Description != "Holds our files" {
		t.Errorf("page = %q %q %q", got.Path, got.Title, got.Description)
	}
	wantLinks(t, got.From,
		"net/router: Guests can't reach the [nas].",
		"a/zebra: By [address].",
		"a/index: [net/nas]",
	)
	wantLinks(t, got.To,
		"net/router: Next to the [router].",
		"?backup battery: Runs from the [backup battery].",
	)
}

func TestShowLinksTellsPagesWithOneNameApart(t *testing.T) {
	s, _ := newService(t, map[string]string{
		"a/nas.md": "x\n",
		"b/nas.md": "x\n",
		"c.md":     "The short name goes to the first [[nas]].\n",
		"d.md":     "This is the [[b/nas]].\n",
	})
	wantLinks(t, showLinks(t, s, "a/nas").From, "c: The short name goes to the first [nas].")
	wantLinks(t, showLinks(t, s, "b/nas").From, "d: This is the [b/nas].")
}

func TestShowLinksPicksTheSentence(t *testing.T) {
	long := strings.Repeat("word ", 60)
	for name, tc := range map[string]struct{ body, want string }{
		"one of several":          {"First one. See the [[nas]] now! Then this.", "See the [nas] now!"},
		"the first":               {"The [[nas]] hums. It is fine.", "The [nas] hums."},
		"quotes":                  {`He said "stop." The [[nas]] did.`, "The [nas] did."},
		"an abbreviation":         {"Boxes, e.g. the [[nas]], hum.", "Boxes, e.g. the [nas], hum."},
		"a number":                {"It needs 2.5 volts at the [[nas]] end.", "It needs 2.5 volts at the [nas] end."},
		"a stop inside the link":  {"Read [[nas|Box. The NAS]] first. Bye.", "Read [Box. The NAS] first."},
		"across lines and markup": {"The **big**\n[[nas]] *box*.", "The big [nas] box."},
		"a list item":             {"- Copies to the [[nas]]\n- Other", "Copies to the [nas]"},
		"a task":                  {"- [ ] Dust the [[nas]]", "Dust the [nas]"},
		"a table row":             {"| Port | What |\n|---|---|\n| 1. One | [[nas]] |", "1. One · [nas]"},
		"prose over a table":      {"| Port | What |\n|---|---|\n| 1 | [[nas]] |\n\nPort one is the [[nas]].", "Port one is the [nas]."},
		"words over a bare link":  {"- [[nas]]\n\nIt is the [[nas]].", "It is the [nas]."},
		"a callout":               {"> [!tip] Hint\n> Ask the [[nas]].", "Ask the [nas]."},
		"a heading":               {"## Using the [[nas]]\n\nText.", "Using the [nas]"},
		"a very long sentence":    {long + "[[nas]] " + long, "… " + strings.TrimSpace(strings.Repeat("word ", 21)) + " [nas] " + strings.TrimSpace(strings.Repeat("word ", 21)) + " …"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := newService(t, map[string]string{"nas.md": "x\n", "a.md": tc.body + "\n"})
			wantLinks(t, showLinks(t, s, "nas").From, "a: "+tc.want)
		})
	}
}

func TestShowLinksCountsAnEmbedButNotItsContents(t *testing.T) {
	s, _ := newService(t, map[string]string{
		"shelf.md":  "![[router]]\n\n![[gone]]\n",
		"router.md": "Next to the [[nas]].\n",
		"nas.md":    "x\n",
	})
	wantLinks(t, showLinks(t, s, "nas").From, "router: Next to the [nas].")
	wantLinks(t, showLinks(t, s, "router").From, "shelf: embed")
	shelf := showLinks(t, s, "shelf")
	if len(shelf.To) != 2 || !shelf.To[0].Embed || shelf.To[1].Path != "" || shelf.To[1].Title != "gone" {
		t.Errorf("shelf links to %+v", shelf.To)
	}
}

func TestShowLinksFindsEveryWayToWriteAnAddress(t *testing.T) {
	s, _ := newService(t, map[string]string{
		"box/My Page.md": "x\n",
		"box/index.md":   "x\n",
		"a.md":           "To [it](box/My%20Page.md).\n",
		"b.md":           "To [it](<box/my page.md>).\n",
		"c.md":           "To [[MY PAGE]].\n",
		"d.md":           "To [the box](/box/).\n",
		"box/e.md":       "Up to [the box](./).\n",
	})
	wantLinks(t, showLinks(t, s, "box/My Page").From, "a: To [it].", "b: To [it].", "c: To [MY PAGE].")
	wantLinks(t, showLinks(t, s, "box/index").From, "d: To [the box].", "box/e: Up to [the box].")
}

func TestShowLinksAppliesTheReadRules(t *testing.T) {
	s, pages := newService(t, map[string]string{
		"nas.md":              "Not for you: [[.obsidian/secret]].\n",
		".obsidian/secret.md": "The [[nas]] password.\n",
	})
	for _, path := range []string{"nope", ".obsidian/secret", "/.obsidian/secret", "../nas"} {
		_, readErr := pages.Read(path)
		_, _, err := s.ShowLinks(t.Context(), path)
		if readErr == nil || err == nil || err.Error() != readErr.Error() {
			t.Errorf("%s: err = %v, Read says %v", path, err, readErr)
		}
	}
	if _, _, err := s.ShowLinks(t.Context(), ".obsidian/secret"); !errors.Is(err, service.ErrPathDenied) {
		t.Errorf("a denied path: %v", err)
	}
	got := showLinks(t, s, "nas")
	wantLinks(t, got.From)
	if data := asJSON(t, got); strings.Contains(data, "password") || strings.Contains(data, `"path":".obsidian`) {
		t.Errorf("a denied page shows: %s", data)
	}
}

func TestShowLinksHostilePage(t *testing.T) {
	s, _ := newService(t, map[string]string{
		"nas.md": "x\n",
		"a.md":   `The <img src=x onerror="PWNED()"> <b onclick="PWNED()">big</b> [[nas]] <a href="javascript:PWNED()">box</a>.<script>PWNED()</script>` + "\n",
	})
	links, text, err := s.ShowLinks(t.Context(), "nas")
	if err != nil {
		t.Fatal(err)
	}
	if out := asJSON(t, links) + text; strings.Contains(out, "PWNED") {
		t.Errorf("code survived: %s", out)
	}
	wantLinks(t, links.From, "a: The big [nas] box.")
}

func TestShowLinksText(t *testing.T) {
	files := map[string]string{"nas.md": "To [[gone]].\n"}
	for i := range maxListed + 5 {
		files[fmt.Sprintf("p%03d.md", i)] = "On the [[nas]].\n"
	}
	s, _ := newService(t, files)
	links, text, err := s.ShowLinks(t.Context(), "nas")
	if err != nil {
		t.Fatal(err)
	}
	if len(links.From) != maxListed+5 {
		t.Errorf("%d links", len(links.From))
	}
	for _, want := range []string{"nas (nas)\n", "Pages that link here: 105\n- p000 (p000): On the nas.\n", "- and 5 more\n", "Pages this links to: 1\n- gone (not written yet): To gone.\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("text has no %q:\n%.400s", want, text)
		}
	}
}

func TestShowLinksSaysWhenAPageIsMissing(t *testing.T) {
	s, _ := newService(t, map[string]string{
		"nas.md":  "x\n",
		"a.md":    "On the [[nas]].\n",
		"huge.md": strings.Repeat("Some words <b>and</b> more.\n\n", 80_000) + "The [[nas]].\n",
	})
	if err := os.Symlink("nowhere", filepath.Join(s.vault.Dir, "broken.md")); err != nil {
		t.Skip(err)
	}
	links, text, err := s.ShowLinks(t.Context(), "nas")
	if err != nil {
		t.Fatal(err)
	}
	wantLinks(t, links.From, "a: On the [nas].")
	if links.Unread != 2 || !strings.Contains(text, "Incomplete: 2 page(s)") {
		t.Errorf("unread = %d, want the broken and the cut one:\n%s", links.Unread, text)
	}
	if links := showLinks(t, s, "huge"); links.Unread != 2 {
		t.Errorf("a page that is itself cut: unread = %d", links.Unread)
	}
}

func TestShowLinksStops(t *testing.T) {
	s, _ := newService(t, map[string]string{"nas.md": "x\n", "a.md": "[[nas]]\n"})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := s.ShowLinks(ctx, "nas"); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// A paragraph full of links must not take the square of its length.
func TestShowLinksLongParagraph(t *testing.T) {
	var body strings.Builder
	for i := range 20_000 {
		fmt.Fprintf(&body, "[[p%d]] and ", i)
	}
	s, _ := newService(t, map[string]string{"nas.md": "x\n", "a.md": body.String() + "the [[nas]]\n"})
	links := showLinks(t, s, "nas")
	if len(links.From) != 1 || !strings.HasSuffix(links.From[0].Before, " and the ") {
		t.Errorf("from = %+v", links.From)
	}
}
