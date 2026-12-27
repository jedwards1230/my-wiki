package pageview

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jedwards1230/my-wiki/internal/service"
	"github.com/jedwards1230/my-wiki/internal/vault"
)

const front = "---\ntitle: %T\ntags:\n  - test\ndate: 2026-03-14\n---\n\n"

// newService writes files into a throwaway vault. A page without frontmatter
// gets a title taken from its filename.
func newService(t *testing.T, files map[string]string) (*Service, *service.PageService) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if !strings.HasPrefix(content, "---\n") {
			title := strings.TrimSuffix(filepath.Base(name), ".md")
			content = strings.Replace(front, "%T", title, 1) + content
		}
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	v := vault.New(dir)
	pages := service.NewPageService(v.Storage)
	return New(v, pages, "https://wiki.example.com/"), pages
}

func show(t *testing.T, s *Service, path string) *Page {
	t.Helper()
	page, _, err := s.Show(path)
	if err != nil {
		t.Fatalf("Show(%q): %v", path, err)
	}
	return page
}

// asJSON is what the app receives, with <, > and & left readable.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	var sb strings.Builder
	if err := json.NewEncoder(&sb).Encode(v); err != nil {
		t.Fatal(err)
	}
	return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(strings.TrimSpace(sb.String()))
}

// walk calls fn for every element on the page.
func walk(page *Page, fn func(Node)) {
	var visit func([]Node)
	visit = func(nodes []Node) {
		for _, n := range nodes {
			if n.Tag != "" {
				fn(n)
				visit(n.Kids)
			}
		}
	}
	visit(page.Intro)
	for _, s := range page.Sections {
		visit(s.Nodes)
	}
}

func find(page *Page, tag string) []Node {
	var out []Node
	walk(page, func(n Node) {
		if n.Tag == tag {
			out = append(out, n)
		}
	})
	return out
}

func TestShowSplitsPageIntoSections(t *testing.T) {
	s, _ := newService(t, map[string]string{
		"net/router.md": "# router\n\nIntro.\n\n## First\n\nOne.\n\n### Detail\n\nTwo.\n\n## See [[nas]]\n\nThree.\n",
		"net/nas.md":    "The box.\n",
	})
	page := show(t, s, "net/router.md")

	if page.Path != "net/router" || page.Title != "router" || page.Date != "2026-03-14" {
		t.Errorf("page = %q %q %q", page.Path, page.Title, page.Date)
	}
	if got, want := asJSON(t, page.Intro), `[{"t":"p","c":["Intro."]}]`; got != want {
		t.Errorf("intro = %s, want %s (the h1 repeats the title)", got, want)
	}
	want := `[{"id":"first","title":"First","nodes":[{"t":"p","c":["One."]},{"t":"h3","c":["Detail"],"id":"detail"},{"t":"p","c":["Two."]}]},` +
		`{"id":"see-nasnas","title":"See nas","nodes":[{"t":"p","c":["See ",{"t":"a","c":["nas"],"page":"net/nas"}]},{"t":"p","c":["Three."]}]}]`
	got := regexp.MustCompile(`"id":"see-[^"]*"`).ReplaceAllString(asJSON(t, page.Sections), `"id":"see-nasnas"`)
	if got != want {
		t.Errorf("sections =\n%s\nwant\n%s", got, want)
	}
}

func TestShowKeepsObsidianFeatures(t *testing.T) {
	s, _ := newService(t, map[string]string{
		"a.md": "> [!tip] Leave it\n> It wipes everything.\n\n==marked== and `code`, $x^2$, %%hidden%% #topic/sub\n\n" +
			"| A | B |\n|---|--:|\n| 1 | 2 |\n\n3. three\n4. four\n\nNote[^1]\n\n[^1]: The note.\n",
	})
	page := show(t, s, "a")
	got := asJSON(t, page)
	for _, want := range []string{
		`{"t":"note","c":[{"t":"p","c":["It wipes everything."]}],"name":"Leave it"}`,
		`{"t":"mark","c":["marked"]}`,
		`{"t":"code","c":["code"]}`,
		`{"t":"code","c":["x^2"]}`,
		`#topic/sub`,
		`{"t":"td","c":["2"],"align":"right"}`,
		`"start":3`,
		`"title":"Footnotes"`,
		`"hash":"fn:1"`,
		`"id":"fn:1"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("page is missing %s\n%s", want, got)
		}
	}
	if strings.Contains(got, "hidden") {
		t.Errorf("an Obsidian comment is visible: %s", got)
	}
}

func TestShowResolvesLinks(t *testing.T) {
	s, _ := newService(t, map[string]string{
		"net/router.md":   "x",
		"net/nas.md":      "x",
		"net/index.md":    "x",
		"home/router.md":  "x",
		"index.md":        "x",
		"raw/manual.md":   "x",
		"net/My Page.md":  "x",
		"other/unique.md": "x",
	})
	tests := []struct {
		markdown string
		want     string
	}{
		{"[[nas]]", `"page":"net/nas"`},
		{"[[nas#Disk Space|disks]]", `"page":"net/nas","hash":"disk-space"`},
		{"[[net/index]]", `"page":"net/index"`},
		{"[x](/)", `"page":"index"`},
		{"[x](/net/)", `"page":"net/index"`},
		{"[x](nas.md)", `"page":"net/nas"`},
		{"[x](../home/router.md#top)", `"page":"home/router","hash":"top"`},
		{"[x](My%20Page.md)", `"page":"net/My Page"`},
		{"[x](unique.md)", `"page":"other/unique"`},
		{"[x](/raw/manual.md)", `"page":"raw/manual"`},
		{"[x](/raw/manual.pdf)", `"href":"https://wiki.example.com/raw/manual.pdf"`},
		{"[x](https://example.org/a?b=c#d)", `"href":"https://example.org/a?b=c#d"`},
		{"[x](mailto:someone@example.org)", `"href":"mailto:someone@example.org"`},
		{"[x](#further-down)", `"hash":"further-down"`},
		{"[[not written]]", `"missing":true`},
		{"[x](nope.md)", `"missing":true`},
	}
	for _, tt := range tests {
		t.Run(tt.markdown, func(t *testing.T) {
			s, pages := s, s.pages
			if err := pages.Write("net/links", strings.Replace(front, "%T", "links", 1)+tt.markdown); err != nil {
				t.Fatal(err)
			}
			links := find(show(t, s, "net/links"), "a")
			if len(links) != 1 {
				t.Fatalf("got %d links, want 1", len(links))
			}
			links[0].Kids = nil
			if got, want := asJSON(t, links[0]), `{"t":"a",`+tt.want+`}`; got != want {
				t.Errorf("link = %s, want %s", got, want)
			}
		})
	}
}

func TestShowWithoutBaseURLHasNoFileLinks(t *testing.T) {
	s, pages := newService(t, map[string]string{"a.md": "[the manual](/raw/manual.pdf) ![[photo.png]]"})
	s = New(s.vault, pages, "")
	got := asJSON(t, show(t, s, "a").Intro)
	want := `[{"t":"p","c":["the manual ",{"t":"file","name":"photo.png","kind":"image"}]}]`
	if got != want {
		t.Errorf("intro = %s, want %s", got, want)
	}
}

func TestShowTurnsMediaIntoFiles(t *testing.T) {
	s, _ := newService(t, map[string]string{
		"a.md": "![[photo.png]]\n\n![A shelf](https://img.example.org/shelf.jpg?w=2)\n\n![[clip.mp4]]\n\n![[tune.mp3]]\n\n![[scan.pdf]]\n\n![](https://youtu.be/abcdefghijk)\n\n![x](data:image/png;base64,AAAA)\n",
	})
	want := []string{
		`{"t":"file","href":"https://wiki.example.com/raw/photo.png","name":"photo.png","kind":"image"}`,
		`{"t":"file","c":["A shelf"],"href":"https://img.example.org/shelf.jpg?w=2","name":"shelf.jpg","kind":"image"}`,
		`{"t":"file","href":"https://wiki.example.com/raw/clip.mp4","name":"clip.mp4","kind":"video"}`,
		`{"t":"file","href":"https://wiki.example.com/raw/tune.mp3","name":"tune.mp3","kind":"audio"}`,
		`{"t":"file","href":"https://wiki.example.com/raw/scan.pdf","name":"scan.pdf","kind":"file"}`,
		`{"t":"file","href":"https://www.youtube-nocookie.com/embed/abcdefghijk","name":"Embedded video","kind":"video"}`,
		`{"t":"file","c":["x"],"kind":"image"}`,
	}
	files := find(show(t, s, "a"), "file")
	if len(files) != len(want) {
		t.Fatalf("got %d files, want %d", len(files), len(want))
	}
	for i, f := range files {
		if got := asJSON(t, f); got != want[i] {
			t.Errorf("file %d = %s, want %s", i, got, want[i])
		}
	}
}

// hostilePage holds script, event handlers and unsafe links in every place a
// page can put them. "PWNED" marks code that must not reach the app at all.
const hostilePage = `<script>PWNED()</script>

<img src=x onerror="PWNED()">
<svg onload="PWNED()"><script>PWNED()</script><a xlink:href="javascript:PWNED()"><text>PWNED</text></a></svg>
<math><mtext><style><img src=x onerror="PWNED()"></style></mtext></math>
<iframe src="javascript:PWNED()" srcdoc="<script>PWNED()</script>"></iframe>
<object data="javascript:PWNED()"></object><embed src="javascript:PWNED()">
<form action="javascript:PWNED()"><button formaction="javascript:PWNED()">PWNED</button><input type="image" src="x" onerror="PWNED()"></form>
<style>@import 'javascript:PWNED()';</style><link rel=stylesheet href="javascript:PWNED()">
<base href="https://evil.example/"><meta http-equiv=refresh content="0;url=javascript:PWNED()">
<noscript><p title="</noscript><img src=x onerror=PWNED()>"></noscript>
<template><script>PWNED()</script></template>
<p onclick="PWNED()" style="background:url(javascript:PWNED())">kept words</p>

[one](javascript:PWNED()) [two](JaVaScRiPt:PWNED()) [three](vbscript:PWNED()) [four](data:text/html,PWNED)
<a href="java&#10;script:PWNED()">five</a> <a href=" &#1;javascript:PWNED()">six</a> <a href="//evil.example/x">seven</a> <a href="javascript://evil.example/%0aPWNED()">seven</a>
<a href="file:///etc/passwd">eight</a> <a href="blob:https://x/PWNED">nine</a> <a href="https:PWNED">ten</a>

![x](javascript:PWNED()) ![[x" onerror="1.png]] [[x" onmouseover="1|eleven]]

<div class="callout"><div class="callout-title">note</div><img src=x onerror=PWNED()></div>

## Heading {onclick="PWNED()" style="x:PWNED"}

> [!tip] <img src=x onerror=1>
> body
`

func TestShowHostilePage(t *testing.T) {
	s, _ := newService(t, map[string]string{"evil.md": hostilePage, "host.md": "![[evil]]\n"})
	known := map[string]bool{"a": true, "note": true, "file": true, "task": true}
	for name := range plainTags {
		known[name] = true
	}
	for _, path := range []string{"evil", "host"} {
		t.Run(path, func(t *testing.T) {
			page := show(t, s, path)
			out := asJSON(t, page)
			if strings.Contains(out, "PWNED") {
				t.Errorf("code survived:\n%s", out)
			}
			walk(page, func(n Node) {
				if !known[n.Tag] {
					t.Errorf("unexpected element %q", n.Tag)
				}
				if n.Href != "" && !regexp.MustCompile(`^(https?://[^/]|mailto:)`).MatchString(n.Href) {
					t.Errorf("unsafe link %q", n.Href)
				}
				if strings.Contains(n.Href, "evil.example") {
					t.Errorf("a link without a scheme left the wiki: %q", n.Href)
				}
			})
			for _, word := range []string{"kept words", "one", "five", "eleven", "Heading"} {
				if !strings.Contains(out, word) {
					t.Errorf("lost the text %q:\n%s", word, out)
				}
			}
			// Markup in a title stays visible as the characters it is.
			if !strings.Contains(out, `"name":"<img src=x onerror=1>"`) {
				t.Errorf("callout title changed:\n%s", out)
			}
		})
	}
}

func TestShowAppliesTheReadRules(t *testing.T) {
	s, pages := newService(t, map[string]string{
		".obsidian/secret.md": "SECRET\n",
		"a.md":                "![[secret]] ![[.obsidian/secret]] [[.obsidian/secret]] [x](/.obsidian/secret.md) [y](.obsidian/secret)\n",
	})
	for _, path := range []string{".obsidian/secret", ".obsidian/secret.md", "./.obsidian/secret", "a/../.obsidian/secret", "../outside", "missing", "", "/etc/passwd"} {
		_, readErr := pages.Read(path)
		_, _, showErr := s.Show(path)
		if readErr == nil || showErr == nil || readErr.Error() != showErr.Error() {
			t.Errorf("%q: Show error = %v, Read error = %v, want the same", path, showErr, readErr)
		}
	}
	if _, _, err := s.Show(".obsidian/secret"); !errors.Is(err, service.ErrPathDenied) {
		t.Errorf("error = %v, want ErrPathDenied", err)
	}

	page := show(t, s, "a")
	if out := asJSON(t, page); strings.Contains(out, "SECRET") || strings.Contains(out, `"page"`) {
		t.Errorf("a denied page is visible through another page: %s", out)
	}

	// Even with a stale or wrong slug index, a denied page is never a link target.
	r := linkResolver{slugs: map[string]string{"secret": ".obsidian/secret"}, dir: "."}
	if page, ok := r.page("secret"); ok {
		t.Errorf("resolved a denied page: %q", page)
	}
}

func TestShowEmbedsPages(t *testing.T) {
	s, _ := newService(t, map[string]string{
		"a.md":     "![[sub/b]]\n\n![[nope]]\n",
		"sub/b.md": "From b. ![[c]]\n\n- [ ] b's task\n",
		"c.md":     "From c. ![[a]]\n",
	})
	page := show(t, s, "a")
	out := asJSON(t, page)
	for _, want := range []string{"From b.", "From c.", `"page":"sub/b"`, `"missing":true`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in %s", want, out)
		}
	}
	for _, task := range find(page, "task") {
		if task.Find != "" {
			t.Errorf("another page's task can be ticked here: %+v", task)
		}
	}
}

func TestShowTaskEdits(t *testing.T) {
	body := "- [x] Done\n- [ ] Save\n- [ ] Save a copy of [[x|the page]]\n\n" +
		"1. [ ] numbered\n\n> - [ ] quoted\n\n- [ ] again\n\ntext\n\n- [ ] again\n"
	s, pages := newService(t, map[string]string{"x.md": body})
	tasks := find(show(t, s, "x"), "task")
	if len(tasks) != 7 {
		t.Fatalf("got %d tasks, want 7", len(tasks))
	}
	// Apply each edit the way wiki_edit does and check that only that task moved.
	for i, task := range tasks {
		if task.Find == "" {
			t.Errorf("task %d can't be ticked", i)
			continue
		}
		before, err := pages.Read("x")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pages.Patch("x", []service.PatchOp{{Find: task.Find, Replace: &task.Replace, Unique: true}}, ""); err != nil {
			t.Fatalf("task %d: %v", i, err)
		}
		for j, after := range find(show(t, s, "x"), "task") {
			if want := tasks[j].Checked != (i == j); after.Checked != want {
				t.Errorf("after toggling %d, task %d checked = %v, want %v", i, j, after.Checked, want)
			}
		}
		if err := pages.Write("x", before); err != nil {
			t.Fatal(err)
		}
	}
}

func TestShowTasksThatCannotBeTicked(t *testing.T) {
	tests := []struct{ name, file, body string }{
		{"raw checkbox makes the order unknown", "a.md", "<input type=checkbox>\n\n- [ ] real\n"},
		{"wiki_edit would save under another name", "My Page.md", "- [ ] real\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := newService(t, map[string]string{tt.file: tt.body})
			tasks := find(show(t, s, tt.file), "task")
			if len(tasks) == 0 {
				t.Fatal("no tasks")
			}
			for _, task := range tasks {
				if task.Find != "" {
					t.Errorf("task has an edit: %+v", task)
				}
			}
		})
	}
}

func TestShowBoundsHugePages(t *testing.T) {
	var long strings.Builder
	for i := range 25_000 {
		fmt.Fprintf(&long, "## Heading %d\n\nSome words with <b>markup</b> & more.\n\n", i)
	}
	s, _ := newService(t, map[string]string{
		"long.md":  long.String(),
		"table.md": "| a | b |\n|---|---|\n" + strings.Repeat("| 1 | 2 |\n", 60_000),
	})
	for _, path := range []string{"long", "table"} {
		page := show(t, s, path)
		raw, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		if !page.Truncated || len(raw) > 2*maxPageBytes || len(raw) < maxPageBytes/4 {
			t.Errorf("%s: truncated = %v, size = %d", path, page.Truncated, len(raw))
		}
	}
}
