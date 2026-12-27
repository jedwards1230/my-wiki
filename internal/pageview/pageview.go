// Package pageview turns wiki pages into the data the MCP Apps draw.
//
// It renders the page with internal/render, the same engine the website uses,
// then converts the HTML into a small tree of allow-listed nodes (see tree.go).
// The tree is what leaves the server, never HTML: page content is untrusted, and
// a script, event handler or unsafe link has no node to live in.
package pageview

import (
	"bytes"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jedwards1230/my-wiki/internal/render"
	"github.com/jedwards1230/my-wiki/internal/service"
	"github.com/jedwards1230/my-wiki/internal/slug"
	"github.com/jedwards1230/my-wiki/internal/vault"
	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
	"go.abhg.dev/goldmark/wikilink"
)

// Page is one wiki page, ready to draw.
type Page struct {
	// Path is the vault path without the .md extension.
	Path  string `json:"path"`
	Title string `json:"title"`
	// Date is the frontmatter date (YYYY-MM-DD), empty when the page has none.
	Date string `json:"date,omitempty"`
	// Intro is everything above the first section heading.
	Intro    []Node    `json:"intro"`
	Sections []Section `json:"sections"`
	// Truncated is true when the page was too long to include whole.
	Truncated bool `json:"truncated,omitempty"`
}

// Section is a heading and what is under it.
type Section struct {
	ID    string `json:"id,omitempty"`
	Title string `json:"title"`
	Nodes []Node `json:"nodes"`
}

// Service builds Pages. Every page it opens, including one embedded in another,
// goes through PageService.Read, so wiki_show can show exactly what wiki_read
// can read.
type Service struct {
	vault   *vault.Vault
	pages   *service.PageService
	baseURL string
}

// New returns a Service. baseURL is the wiki's own address and may be empty;
// without it, links to files on the wiki are drawn as plain text.
func New(v *vault.Vault, pages *service.PageService, baseURL string) *Service {
	if !strings.HasPrefix(baseURL, "https://") && !strings.HasPrefix(baseURL, "http://") {
		baseURL = ""
	}
	return &Service{vault: v, pages: pages, baseURL: strings.TrimRight(baseURL, "/")}
}

// Show returns the page at relPath and its markdown source.
func (s *Service) Show(relPath string) (*Page, string, error) {
	content, err := s.pages.Read(relPath)
	if err != nil {
		return nil, "", err
	}
	slugs, err := s.vault.BuildSlugIndex()
	if err != nil {
		return nil, "", fmt.Errorf("build slug index: %w", err)
	}
	page, err := s.page(relPath, content, slugs)
	return page, content, err
}

// page renders content as if it were the page at relPath.
func (s *Service) page(relPath, content string, slugs map[string]string) (*Page, error) {
	renderer, err := render.NewRenderer(slugs)
	if err != nil {
		return nil, fmt.Errorf("new renderer: %w", err)
	}

	name := strings.TrimPrefix(path.Clean("/"+filepath.ToSlash(relPath)), "/")
	name = strings.TrimSuffix(name, ".md")
	source := []byte(content)
	parsed, _, _ := renderer.ParsePage(name+".md", source)
	renderer.WithTransclusion(s.embedded(renderer, parsed.Doc, slugs))

	rendered, err := renderer.RenderPage(name+".md", source, time.Time{})
	if err != nil {
		return nil, fmt.Errorf("render %s: %w", name, err)
	}

	page := &Page{Path: name, Title: rendered.Title}
	if !rendered.Created.IsZero() {
		page.Date = rendered.Created.Format("2006-01-02")
	}
	b := &builder{
		links: linkResolver{slugs: slugs, dir: path.Dir(name), baseURL: s.baseURL},
		tasks: findTasks(parsed, content),
	}
	if err := b.build(page, string(rendered.ContentHTML)); err != nil {
		return nil, fmt.Errorf("convert %s: %w", name, err)
	}
	return page, nil
}

// embedded parses the pages that doc pulls in with ![[page]], and the pages
// those pull in, as deep as the renderer follows them. A page that can't be read
// is left out and the renderer marks the embed as missing.
func (s *Service) embedded(r *render.Renderer, doc ast.Node, slugs map[string]string) (map[string]*render.ParsedPage, map[string]string) {
	cache := map[string]*render.ParsedPage{}
	titles := map[string]string{}
	level := []ast.Node{doc}
	for depth := 0; depth < render.MaxTranscludeDepth && len(level) > 0; depth++ {
		var next []ast.Node
		for _, d := range level {
			for _, target := range embedTargets(d) {
				key := strings.ToLower(target)
				canonical, ok := slugs[key]
				if _, seen := cache[key]; seen || !ok {
					continue
				}
				content, err := s.pages.Read(canonical)
				if err != nil {
					continue
				}
				parsed, _, sub := r.ParsePage(canonical+".md", []byte(content))
				cache[key] = parsed
				titles[key] = parsed.Title
				next = append(next, sub)
			}
		}
		level = next
	}
	return cache, titles
}

func embedTargets(doc ast.Node) []string {
	var out []string
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if link, ok := n.(*wikilink.Node); ok && entering && link.Embed && len(link.Target) > 0 {
			out = append(out, string(link.Target))
		}
		return ast.WalkContinue, nil
	})
	return out
}

// task is the wiki_edit operation that ticks or unticks one checkbox. An empty
// find means the checkbox can't be changed from the app.
type task struct{ find, replace string }

// taskLine matches a list item that starts with a checkbox, capturing the text
// before the mark and the mark itself.
var taskLine = regexp.MustCompile(`^([\s>]*(?:[-*+]|\d+[.)])\s+\[)([ xX])\]`)

// maxTaskContext bounds how many lines a find string may span.
const maxTaskContext = 10

// findTasks returns the edit for each checkbox on the page, in document order.
func findTasks(parsed *render.ParsedPage, content string) []task {
	// wiki_edit saves under the normalized filename, so editing a page whose
	// file isn't normalized would write a second copy.
	editable := slug.IsNormalized(parsed.Slug + ".md")
	lines := strings.SplitAfter(content, "\n")
	var out []task
	_ = ast.Walk(parsed.Doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		box, ok := n.(*east.TaskCheckBox)
		if !ok || !entering {
			return ast.WalkContinue, nil
		}
		var t task
		if block := box.Parent(); editable && block != nil && block.Lines().Len() > 0 {
			// ParsePage escapes some pipes, which moves offsets but never lines.
			line := bytes.Count(parsed.Source[:block.Lines().At(0).Start], []byte("\n"))
			t = taskAt(lines, line, content)
		}
		out = append(out, t)
		return ast.WalkContinue, nil
	})
	return out
}

// taskAt builds the edit for the checkbox on lines[at]. wiki_edit replaces the
// first match in the file, so the find string has to occur exactly once: when
// the line alone doesn't, the lines above it are added until it does.
func taskAt(lines []string, at int, content string) task {
	if at >= len(lines) {
		return task{}
	}
	line := strings.TrimRight(lines[at], "\r\n")
	m := taskLine.FindStringSubmatchIndex(line)
	if m == nil {
		return task{}
	}
	mark := "x"
	if line[m[4]:m[5]] != " " {
		mark = " "
	}
	toggled := line[:m[4]] + mark + line[m[5]:]
	above := ""
	for i := at; ; i-- {
		if strings.Count(content, above+line) == 1 {
			return task{find: above + line, replace: above + toggled}
		}
		if i == 0 || at-i >= maxTaskContext {
			return task{}
		}
		above = lines[i-1] + above
	}
}
