package pageview

import (
	"encoding/json"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/jedwards1230/my-wiki/internal/service"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Node is a run of text or one allow-listed element. Text marshals as a plain
// JSON string, an element as an object.
type Node struct {
	Text string
	Element
}

// Element is a Node that isn't text. Tag is one of plainTags or one of the kinds
// this package makes up: "a", "note" (a callout or an embedded page), "file" (an
// image or other media the app can't load), "task" (a checkbox), and "was" and
// "now" (text an edit removed and added, see diff.go).
type Element struct {
	Tag  string `json:"t"`
	Kids []Node `json:"c,omitempty"`
	// ID is an anchor that links on the page can point to.
	ID string `json:"id,omitempty"`

	// A link has one of: Page (a wiki page that exists), Href (an address outside
	// the page, always http, https or mailto) or Missing (a page nobody has
	// written). Hash alone points within the page. A file may have an Href too.
	Page    string `json:"page,omitempty"`
	Hash    string `json:"hash,omitempty"`
	Href    string `json:"href,omitempty"`
	Missing bool   `json:"missing,omitempty"`

	// Name and Kind describe a file: its name, and image, video, audio or file.
	// Name is also a note's title.
	Name string `json:"name,omitempty"`
	Kind string `json:"kind,omitempty"`

	Align string `json:"align,omitempty"` // table cells: left, center, right
	Start int    `json:"start,omitempty"` // ol: first number when it isn't 1

	Checked bool `json:"checked,omitempty"`
	// Find and Replace are the wiki_edit operation that toggles a task.
	Find    string `json:"find,omitempty"`
	Replace string `json:"replace,omitempty"`

	embed bool // a note that is another page, embedded in this one
}

// MarshalJSON implements json.Marshaler.
func (n Node) MarshalJSON() ([]byte, error) {
	if n.Tag == "" {
		return json.Marshal(n.Text)
	}
	return json.Marshal(n.Element)
}

// plainTags are kept as they are, without attributes. An element that is in
// neither list and has no case in convert is replaced by its children.
var plainTags = set("p h1 h2 h3 h4 h5 h6 ul ol li dl dt dd blockquote hr br pre code " +
	"strong b em i u s del ins mark small sub sup kbd abbr table thead tbody tfoot tr th td details summary")

// droppedTags are removed along with everything inside them.
var droppedTags = set("script style template noscript svg math object applet embed head title link meta base " +
	"textarea select option button frame frameset noframes noembed xmp plaintext canvas")

// inlineTags sit in a line of text. Whitespace next to anything else is only
// source formatting.
var inlineTags = set("a code strong b em i u s del ins mark small sub sup kbd abbr span img input br")

func set(names string) map[string]bool {
	out := map[string]bool{}
	for _, n := range strings.Fields(names) {
		out[n] = true
	}
	return out
}

// maxPageBytes roughly bounds the JSON for one page. Hosts limit a tool result
// to a few megabytes, and the markdown source is sent next to the tree.
const maxPageBytes = 1_500_000

// builder converts one page's HTML.
type builder struct {
	links linkResolver
	tasks []task
	// size is the approximate JSON size so far.
	size int
	// checkboxes counts the page's own checkboxes, in the order of tasks.
	checkboxes int
	embedded   int // depth inside embedded pages
}

// build fills in the page's intro and sections.
func (b *builder) build(page *Page, source string) error {
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	top, err := html.ParseFragment(strings.NewReader(source), body)
	if err != nil {
		return err
	}
	// Raw HTML in the page can hold checkboxes of its own. The count then doesn't
	// match and there is no telling which is which, so none can be ticked.
	if countCheckboxes(top) != len(b.tasks) {
		b.tasks = nil
	}

	level := sectionLevel(top, page.Title)
	page.Intro, page.Sections = []Node{}, []Section{}
	seenHeading := false
	for _, n := range top {
		if b.full() {
			page.Truncated = true
			break
		}
		depth := headingLevel(n)
		if depth > 0 && !seenHeading {
			seenHeading = true
			if depth == 1 && level != 1 && sameText(textOf(n), page.Title) {
				continue // the title is already at the top of the card
			}
		}
		switch {
		case depth > 0 && depth == level:
			sec := Section{ID: attr(n, "id"), Title: strings.Join(strings.Fields(textOf(n)), " "), Nodes: []Node{}}
			if hasLink(n) {
				// The app draws a section title as a button, which can't hold a link.
				sec.Nodes = append(sec.Nodes, Node{Element: Element{Tag: "p", Kids: b.kids(n, false)}})
			}
			b.size += len(sec.Title) + 40
			page.Sections = append(page.Sections, sec)
		case hasClass(n, "footnotes"):
			notes := b.convert(n, false)
			if len(notes) > 0 && notes[0].Tag == "hr" {
				notes = notes[1:]
			}
			page.Sections = append(page.Sections, Section{Title: "Footnotes", Nodes: notes})
		case len(page.Sections) > 0:
			sec := &page.Sections[len(page.Sections)-1]
			sec.Nodes = join(sec.Nodes, b.convert(n, false))
		default:
			page.Intro = join(page.Intro, b.convert(n, false))
		}
	}
	page.Truncated = page.Truncated || b.full()
	return nil
}

func (b *builder) full() bool { return b.size >= maxPageBytes }

// sectionLevel picks the heading level that splits the page: the highest one
// used, not counting a first h1 that repeats the page title. 0 means no headings.
func sectionLevel(top []*html.Node, title string) int {
	level, first := 0, true
	for _, n := range top {
		l := headingLevel(n)
		if l == 0 {
			continue
		}
		if first && l == 1 && sameText(textOf(n), title) {
			first = false
			continue
		}
		first = false
		if level == 0 || l < level {
			level = l
		}
	}
	return level
}

// convert returns the allow-listed form of n. pre is true inside preformatted text.
func (b *builder) convert(n *html.Node, pre bool) []Node {
	if b.full() {
		return nil
	}
	switch n.Type {
	case html.TextNode:
		if !pre && strings.TrimSpace(n.Data) == "" && (!inline(n.PrevSibling) || !inline(n.NextSibling)) {
			return nil
		}
		return b.text(n.Data)
	case html.ElementNode:
	default:
		return nil // comments and the like
	}
	if n.Namespace != "" || droppedTags[n.Data] {
		return nil
	}

	switch n.Data {
	case "a":
		return b.link(n)
	case "img", "video", "audio", "iframe":
		return b.file(n)
	case "input":
		return b.checkbox(n)
	case "div", "span":
		switch {
		case hasClass(n, "transclude") && n.Data == "div":
			b.embedded++
			kids := b.kids(n, false)
			b.embedded--
			return b.element(n, Element{Tag: "note", Kids: kids, embed: true})
		case hasClass(n, "callout") && n.Data == "div":
			e := Element{Tag: "note"}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if hasClass(c, "callout-title") {
					e.Name = strings.TrimSpace(textOf(c))
				} else {
					e.Kids = join(e.Kids, b.convert(c, false))
				}
			}
			b.size += len(e.Name)
			return b.element(n, e)
		case hasClass(n, "math-inline"):
			return b.element(n, Element{Tag: "code", Kids: b.text(strings.Trim(textOf(n), "$"))})
		case hasClass(n, "math-display"):
			code := Node{Element: Element{Tag: "code", Kids: b.text(strings.Trim(textOf(n), "$"))}}
			return b.element(n, Element{Tag: "pre", Kids: []Node{code}})
		}
		return b.kids(n, pre)
	}
	if !plainTags[n.Data] {
		return b.kids(n, pre)
	}
	e := Element{Tag: n.Data, Kids: b.kids(n, pre || n.Data == "pre")}
	switch n.Data {
	case "p":
		if len(e.Kids) == 0 {
			return nil // left behind when a page is embedded in a paragraph
		}
	case "ol":
		if start, err := strconv.Atoi(attr(n, "start")); err == nil && start != 1 {
			e.Start = start
		}
	case "td", "th":
		e.Align = align(n)
	}
	return b.element(n, e)
}

func (b *builder) kids(n *html.Node, pre bool) []Node {
	var out []Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		out = join(out, b.convert(c, pre))
	}
	return out
}

func (b *builder) text(s string) []Node {
	if s == "" {
		return nil
	}
	b.size += len(s) + 3
	for _, r := range s {
		switch r {
		case '<', '>', '&':
			b.size += 5 // encoding/json writes these as \u003c
		case '"', '\\', '\n', '\t':
			b.size++
		}
	}
	return []Node{{Text: s}}
}

func (b *builder) element(n *html.Node, e Element) []Node {
	if n.Data != "a" {
		e.ID = attr(n, "id")
	}
	b.size += 24 + len(e.ID) + len(e.Page) + len(e.Hash) + len(e.Href) + len(e.Find) + len(e.Replace)
	return []Node{{Element: e}}
}

func (b *builder) link(n *html.Node) []Node {
	kids := b.kids(n, false)
	switch {
	case hasClass(n, "tag-link"):
		return join(b.text("#"), kids)
	case hasClass(n, "transclude-source-link"):
		// The renderer's own line above an embedded page.
		return []Node{{Element: Element{Tag: "p", Kids: b.anchor(n, kids)}}}
	}
	return b.anchor(n, kids)
}

func (b *builder) anchor(n *html.Node, kids []Node) []Node {
	e := Element{Tag: "a", Kids: kids}
	if hasClass(n, "broken") && attr(n, "href") == "" {
		e.Missing = true
	} else if !b.links.resolve(attr(n, "href"), &e) {
		return kids // no safe destination, so keep only the words
	}
	return b.element(n, e)
}

func (b *builder) file(n *html.Node) []Node {
	src := attr(n, "src")
	for c := n.FirstChild; c != nil && src == ""; c = c.NextSibling {
		if c.Data == "source" {
			src = attr(c, "src")
		}
	}
	e := Element{Tag: "file", Kind: map[string]string{"img": "image", "video": "video", "audio": "audio"}[n.Data]}
	label := strings.TrimSpace(attr(n, "alt"))
	if label == "" {
		label = strings.TrimSpace(attr(n, "title"))
	}
	if e.Kind == "" {
		e.Kind = "file"
		if hasClass(n.Parent, "embed-video") {
			e.Kind = "video"
		}
	}
	if u, err := url.Parse(src); err == nil {
		if u.Scheme != "data" {
			if base := path.Base(u.Path); base != "." && base != "/" {
				e.Name = base
			}
		}
		var target Element
		if b.links.resolve(src, &target) {
			e.Href = target.Href
		}
	}
	if n.Data == "iframe" && label != "" {
		e.Name = label // the last part of an embed address means nothing to a reader
	} else if label != "" && label != e.Name {
		e.Kids = b.text(label)
	}
	b.size += len(e.Name)
	return b.element(n, e)
}

func (b *builder) checkbox(n *html.Node) []Node {
	if !strings.EqualFold(attr(n, "type"), "checkbox") {
		return nil
	}
	e := Element{Tag: "task", Checked: hasAttr(n, "checked")}
	if b.embedded == 0 {
		if b.checkboxes < len(b.tasks) {
			t := b.tasks[b.checkboxes]
			e.Find, e.Replace = t.find, t.replace
		}
		b.checkboxes++
	}
	return b.element(n, e)
}

// countCheckboxes counts the checkboxes convert will meet outside embedded pages.
func countCheckboxes(nodes []*html.Node) int {
	total := 0
	for _, n := range nodes {
		if n.Type != html.ElementNode || n.Namespace != "" || droppedTags[n.Data] || (n.Data == "div" && hasClass(n, "transclude")) {
			continue
		}
		if n.Data == "input" && strings.EqualFold(attr(n, "type"), "checkbox") {
			total++
		}
		total += countCheckboxes(slices.Collect(n.ChildNodes()))
	}
	return total
}

// linkResolver decides where a link in the rendered HTML may lead.
type linkResolver struct {
	slugs   map[string]string // lowercase slug to vault path, from the vault's index
	dir     string            // the page's own folder
	baseURL string
}

// resolve sets e's destination and reports whether the link has one. Only http,
// https and mailto addresses leave the wiki.
func (r linkResolver) resolve(href string, e *Element) bool {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil || href == "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" {
			return false
		}
		e.Href = u.String()
		return true
	case "mailto":
		e.Href = u.String()
		return true
	case "":
	default:
		return false
	}
	if u.Host != "" || u.Opaque != "" {
		return false
	}
	if u.Path == "" {
		e.Hash = u.Fragment
		return e.Hash != ""
	}

	absolute := strings.HasPrefix(u.Path, "/")
	page, ok := "", false
	if !absolute {
		page, ok = r.page(path.Join(r.dir, u.Path))
	}
	if !ok {
		page, ok = r.page(u.Path)
	}
	if ok {
		e.Page, e.Hash = page, u.Fragment
		return true
	}
	ext := path.Ext(u.Path)
	if other := strings.HasPrefix(u.Path, "/tags/") || (ext != "" && ext != ".md"); !other {
		e.Missing = true
		return true
	}
	if absolute && r.baseURL != "" {
		e.Href = r.baseURL + u.EscapedPath() // a file or a tag list on the website
		return true
	}
	return false
}

// page finds the wiki page a site path or relative path points at.
func (r linkResolver) page(p string) (string, bool) {
	key := strings.ToLower(strings.TrimSuffix(strings.Trim(p, "/"), ".md"))
	if key == "" {
		key = "index"
	}
	found := ""
	if c, ok := r.slugs[key]; ok && strings.ToLower(c) == key {
		found = c
	} else if c, ok := r.slugs[key+"/index"]; ok {
		found = c
	} else if c, ok := r.slugs[key]; ok {
		found = c
	}
	return found, found != "" && !service.IsAPIDenied(found)
}

// join appends more to nodes, merging text that ends up side by side.
func join(nodes, more []Node) []Node {
	for _, n := range more {
		if last := len(nodes) - 1; last >= 0 && n.Tag == "" && nodes[last].Tag == "" {
			nodes[last].Text += n.Text
			continue
		}
		nodes = append(nodes, n)
	}
	return nodes
}

func inline(n *html.Node) bool {
	return n != nil && (n.Type == html.TextNode || inlineTags[n.Data])
}

func headingLevel(n *html.Node) int {
	if n.Type == html.ElementNode && len(n.Data) == 2 && n.Data[0] == 'h' && n.Data[1] >= '1' && n.Data[1] <= '6' {
		return int(n.Data[1] - '0')
	}
	return 0
}

func textOf(n *html.Node) string {
	var sb strings.Builder
	if n.Type == html.TextNode {
		sb.WriteString(n.Data)
	}
	for d := range n.Descendants() {
		if d.Type == html.TextNode && !droppedTags[d.Parent.Data] {
			sb.WriteString(d.Data)
		}
	}
	return sb.String()
}

func sameText(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

func hasLink(n *html.Node) bool {
	for d := range n.Descendants() {
		if d.Data == "a" && d.Type == html.ElementNode {
			return true
		}
	}
	return false
}

func align(n *html.Node) string {
	value := attr(n, "align")
	if _, after, ok := strings.Cut(attr(n, "style"), "text-align:"); ok {
		value, _, _ = strings.Cut(after, ";")
	}
	if value = strings.TrimSpace(value); value == "left" || value == "center" || value == "right" {
		return value
	}
	return ""
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key && a.Namespace == "" {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	return slices.ContainsFunc(n.Attr, func(a html.Attribute) bool { return a.Key == key })
}

func hasClass(n *html.Node, class string) bool {
	return n != nil && slices.Contains(strings.Fields(attr(n, "class")), class)
}
