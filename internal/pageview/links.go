package pageview

import (
	"cmp"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jedwards1230/my-wiki/internal/render"
	"github.com/jedwards1230/my-wiki/internal/service"
	"github.com/jedwards1230/my-wiki/internal/slug"
	"github.com/jedwards1230/my-wiki/internal/vault"
)

// Links is how a page connects to the rest of the wiki, ready to draw.
type Links struct {
	// Path is the vault path without the .md extension.
	Path        string `json:"path"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	// From are the pages that link here, To the pages this one links to.
	From []Link `json:"from"`
	To   []Link `json:"to"`
}

// Link is a page at the other end, and the sentence the link is in. That
// sentence is Before + Words + After, with Words the link itself.
type Link struct {
	// Path is empty when nobody has written the page.
	Path   string `json:"path,omitempty"`
	Title  string `json:"title"`
	Before string `json:"before,omitempty"`
	Words  string `json:"words,omitempty"`
	After  string `json:"after,omitempty"`
	// Embed is true when the page isn't linked from a sentence but shown whole.
	Embed bool `json:"embed,omitempty"`
}

// maxListed bounds each list in the text result, which the model reads.
const maxListed = 100

// ShowLinks returns the links to and from the page at relPath, as data and as
// text. Links are found on the drawn page, so code blocks, comments and the
// contents of embedded pages don't count. Neither do the pages the wiki writes
// itself, the folder lists and the activity log: they link to every page, so they
// say nothing about this one. Every page is read through PageService.Read, like
// the page itself.
func (s *Service) ShowLinks(relPath string) (*Links, string, error) {
	content, err := s.pages.Read(relPath)
	if err != nil {
		return nil, "", err
	}
	slugs, err := s.vault.BuildSlugIndex()
	if err != nil {
		return nil, "", fmt.Errorf("build slug index: %w", err)
	}
	page, err := s.page(relPath, content, slugs)
	if err != nil {
		return nil, "", err
	}
	renderer, err := render.NewRenderer(slugs)
	if err != nil {
		return nil, "", fmt.Errorf("new renderer: %w", err)
	}
	fm, _ := vault.ParseFrontmatterString(content) // a page can do without
	out := &Links{Path: page.Path, Title: page.Title, Description: fm["description"], From: []Link{}, To: []Link{}}

	for _, m := range mentions(page) {
		link := m.Link
		if link.Path != "" {
			if strings.EqualFold(link.Path, page.Path) {
				continue
			}
			link.Title = s.title(link.Path, renderer)
		}
		out.To = append(out.To, link)
	}

	paths, err := s.vault.FindWikiPages()
	if err != nil {
		return nil, "", fmt.Errorf("list pages: %w", err)
	}
	mayLink := linkFilter(page.Path)
	for _, p := range paths {
		name := strings.TrimSuffix(p, ".md")
		if strings.EqualFold(name, page.Path) || service.IsActivityLog(p) {
			continue
		}
		content, err := s.pages.Read(p)
		if err != nil || !mayLink(content) || isGenerated(content) {
			continue // unreadable pages don't stop the rest
		}
		from, err := s.page(p, content, slugs)
		if err != nil {
			continue
		}
		for _, m := range mentions(from) {
			if strings.EqualFold(m.Path, page.Path) {
				link := m.Link
				link.Path, link.Title = from.Path, from.Title
				out.From = append(out.From, link)
			}
		}
	}
	slices.SortFunc(out.From, func(a, b Link) int {
		// A folder's index lists everything in it, so it says the least.
		return cmp.Or(cmp.Compare(isIndex(a.Path), isIndex(b.Path)),
			cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)), cmp.Compare(a.Path, b.Path))
	})
	return out, out.text(), nil
}

// isGenerated reports whether a page is a folder list DirectoryService wrote.
func isGenerated(content string) bool {
	fm, _ := vault.ParseFrontmatterString(content)
	return fm["generated"] == "true"
}

func isIndex(name string) int {
	if path.Base(name) == "index" {
		return 1
	}
	return 0
}

func (s *Service) title(name string, r *render.Renderer) string {
	content, err := s.pages.Read(name)
	if err != nil {
		return path.Base(name)
	}
	parsed, _, _ := r.ParsePage(name+".md", []byte(content))
	return parsed.Title
}

// linkFilter returns a quick check that rules out most pages, which then don't
// have to be rendered: a link has the name of the page it goes to in it. A
// folder's index can be reached as the folder, or as "." and "..", so for one of
// those any link will do.
func linkFilter(name string) func(content string) bool {
	base := strings.ToLower(path.Base(name))
	if base == "index" {
		return func(content string) bool { return strings.ContainsAny(content, "[<") }
	}
	names := []string{base, strings.ToLower(url.PathEscape(base)), strings.ReplaceAll(base, " ", "%20")}
	return func(content string) bool {
		content = strings.ToLower(content)
		return slices.ContainsFunc(names, func(n string) bool { return strings.Contains(content, n) })
	}
}

// How good a passage is for showing why one page links to another; lower is
// better.
const (
	inSentence = iota
	inTable
	alone // nothing around the link
	embedded
)

type mention struct {
	Link
	rank int
}

// mentions returns the pages that page links to, in the order they first come
// up, each with the best passage. Path is empty for a page nobody has written.
func mentions(page *Page) []mention {
	var out []mention
	at := map[string]int{}
	add := func(m mention) {
		key := "page " + strings.ToLower(m.Path)
		if m.Path == "" {
			// [[some-page]] and [[some-page|some page]] are the same page.
			key = "missing " + slug.Make(m.Title)
		}
		if i, seen := at[key]; !seen {
			at[key] = len(out)
			out = append(out, m)
		} else if m.rank < out[i].rank {
			out[i] = m
		}
	}
	collect(page.Intro, add)
	for _, s := range page.Sections {
		collect(s.Nodes, add)
	}
	return out
}

func collect(nodes []Node, add func(mention)) {
	for _, p := range split(nodes) {
		n := p[0]
		switch {
		case p.inline():
			var r run
			r.write(p)
			r.mentions(inSentence, add)
		case n.embed:
			if link, ok := firstLink(n.Kids); ok {
				add(mention{Link{Path: link.Page, Embed: true}, embedded})
			}
		case n.Tag == "tr":
			var r run
			for i, cell := range n.Kids {
				if i > 0 {
					r.text(" · ")
				}
				r.write(cell.Kids)
			}
			r.mentions(inTable, add)
		default:
			collect(n.Kids, add)
		}
	}
}

func firstLink(nodes []Node) (Element, bool) {
	for _, n := range nodes {
		if n.Tag == "a" && n.Page != "" {
			return n.Element, true
		}
		if e, ok := firstLink(n.Kids); ok {
			return e, true
		}
	}
	return Element{}, false
}

// run is a line of text with the links in it.
type run struct {
	sb    strings.Builder
	links []linkSpan
}

type linkSpan struct {
	start, end int
	Element
}

// text appends s with every stretch of whitespace as one space.
func (r *run) text(s string) {
	for _, c := range s {
		if unicode.IsSpace(c) {
			if so := r.sb.String(); so == "" || so[len(so)-1] == ' ' {
				continue
			}
			c = ' '
		}
		r.sb.WriteRune(c)
	}
}

func (r *run) write(nodes []Node) {
	for _, n := range nodes {
		switch n.Tag {
		case "":
			r.text(n.Text)
		case "br":
			r.text(" ")
		case "a":
			start := r.sb.Len()
			r.write(n.Kids)
			if n.Page != "" || n.Missing {
				r.links = append(r.links, linkSpan{start, r.sb.Len(), n.Element})
			}
		default:
			r.write(n.Kids)
		}
	}
}

func (r *run) mentions(rank int, add func(mention)) {
	line := r.sb.String()
	for _, l := range r.links {
		start, end := 0, len(line)
		if rank == inSentence {
			start, end = sentence(line, l.start, l.end)
		}
		m := mention{Link{
			Path:   l.Page,
			Before: clipStart(strings.TrimLeft(line[start:l.start], " ")),
			Words:  line[l.start:l.end],
			After:  clipEnd(strings.TrimRight(line[l.end:end], " ")),
		}, rank}
		if !strings.ContainsFunc(m.Before+m.After, func(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }) {
			m.rank = alone
		}
		if l.Missing {
			m.Title = strings.TrimSpace(strings.Trim(m.Words, "[]")) // an embed of a missing page is drawn as [[name]]
			if m.Title == "" {
				continue
			}
		}
		add(m)
	}
}

// sentence widens a link at start:end to the sentence around it.
func sentence(line string, start, end int) (int, int) {
	from, to := 0, len(line)
	for i, c := range line {
		if !strings.ContainsRune(".!?…", c) {
			continue
		}
		stop := i + utf8.RuneLen(c)
		rest := strings.TrimLeft(line[stop:], `.!?…"'”’)`)
		stop = len(line) - len(rest)
		next := strings.TrimLeft(rest, " ")
		if first, _ := utf8.DecodeRuneInString(next); len(next) == len(rest) || unicode.IsLower(first) {
			continue // inside a name or number, or after an abbreviation
		}
		if stop <= start {
			from = stop
		} else if stop >= end {
			return from, stop
		}
	}
	return from, to
}

// maxAround bounds the text kept on each side of a link, in characters.
const maxAround = 110

func clipStart(s string) string {
	r := []rune(s)
	if len(r) <= maxAround {
		return s
	}
	s = string(r[len(r)-maxAround:])
	if _, rest, ok := strings.Cut(s, " "); ok && rest != "" {
		s = rest
	}
	return "… " + s
}

func clipEnd(s string) string {
	r := []rune(s)
	if len(r) <= maxAround {
		return s
	}
	s = string(r[:maxAround])
	if i := strings.LastIndexByte(s, ' '); i > 0 {
		s = s[:i]
	}
	return s + " …"
}

func (l *Links) text() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s (%s)\n", l.Title, l.Path)
	list := func(heading string, links []Link) {
		fmt.Fprintf(&sb, "\n%s: %d\n", heading, len(links))
		for i, k := range links {
			if i == maxListed {
				fmt.Fprintf(&sb, "- and %d more\n", len(links)-i)
				break
			}
			where := k.Path
			if where == "" {
				where = "not written yet"
			}
			fmt.Fprintf(&sb, "- %s (%s)", k.Title, where)
			if k.Embed {
				sb.WriteString(": embeds the page")
			} else if s := k.Before + k.Words + k.After; s != "" {
				fmt.Fprintf(&sb, ": %s", s)
			}
			sb.WriteByte('\n')
		}
	}
	list("Pages that link here", l.From)
	list("Pages this links to", l.To)
	return sb.String()
}
