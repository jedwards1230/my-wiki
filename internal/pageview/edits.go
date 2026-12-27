package pageview

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jedwards1230/my-wiki/internal/service"
	"github.com/jedwards1230/my-wiki/internal/vault"
)

// Edits is what one or more edits changed on a page, ready to draw.
type Edits struct {
	// Path is where the page is stored, without the .md extension.
	Path  string `json:"path"`
	Title string `json:"title"`
	// Receipt is that of the latest edit. An undo sends it along, so that it is
	// refused when the page has changed since.
	Receipt string `json:"receipt"`
	// Same holds the source between the changes, as in service.Changes. With it
	// the app can work out the edit that undoes any of them.
	Same    []string `json:"same"`
	Changes []Change `json:"changes"`
}

// Change is one passage that differs.
type Change struct {
	Kind string `json:"kind"` // added, removed or changed
	// Section is the heading the change is under, empty above the first one.
	Section string `json:"section,omitempty"`
	// Whole is true when the section itself was added or removed.
	Whole bool `json:"whole,omitempty"`
	// Details is true when only the frontmatter differs.
	Details bool `json:"details,omitempty"`
	// Nodes show the change: the parts of the page it touches, with "was" and
	// "now" elements around the text that went and came.
	Nodes []Node `json:"nodes"`
	// Before and After are the markdown source.
	Before string `json:"before"`
	After  string `json:"after"`
}

// ShowEdits returns what edits did to the page at relPath, as data and as text.
// See service.PageService.Changes for what it accepts.
func (s *Service) ShowEdits(relPath string, edits []service.PastEdit) (*Edits, string, error) {
	changes, err := s.pages.Changes(relPath, edits)
	if err != nil {
		return nil, "", err
	}
	slugs, err := s.vault.BuildSlugIndex()
	if err != nil {
		return nil, "", fmt.Errorf("build slug index: %w", err)
	}
	now := changes.Text(func(int) bool { return false })
	page, err := s.page(changes.Path, now, slugs)
	if err != nil {
		return nil, "", err
	}

	out := &Edits{
		Path: page.Path, Title: page.Title,
		Receipt: edits[len(edits)-1].Receipt,
		Same:    changes.Same,
		Changes: []Change{},
	}
	var text strings.Builder
	if len(changes.List) == 0 {
		fmt.Fprintf(&text, "%s is the same as before.\n", page.Path)
	} else {
		fmt.Fprintf(&text, "%d change(s) to %s\n", len(changes.List), page.Path)
	}
	for i, c := range changes.List {
		was := changes.Text(func(n int) bool { return n == i })
		earlier, err := s.page(changes.Path, was, slugs)
		if err != nil {
			return nil, "", err
		}
		change := Change{Kind: "changed", Before: c.Before, After: c.After}
		switch {
		case c.Before == "":
			change.Kind = "added"
		case c.After == "":
			change.Kind = "removed"
		}
		change.compare(earlier, page, was, now)
		out.Changes = append(out.Changes, change)

		fmt.Fprintf(&text, "\n%d. %s\n", i+1, change.label())
		for _, l := range diffLines(was, now) {
			if l.old != l.new {
				fmt.Fprintf(&text, "%c %s\n", map[bool]byte{true: '-', false: '+'}[l.old], l.text)
			}
		}
	}
	return out, text.String(), nil
}

func (c *Change) label() string {
	kind := strings.ToUpper(c.Kind[:1]) + c.Kind[1:]
	switch {
	case c.Details:
		return "Changed the page details"
	case c.Section == "":
		return kind + " at the top of the page"
	}
	return fmt.Sprintf("%s: %s", kind, c.Section)
}

// compare fills in what the change looks like on the page.
func (c *Change) compare(earlier, page *Page, was, now string) {
	details := diffDetails(was, now)
	a, b := flatten(earlier), flatten(page)
	steps := matchBlocks(a, b)
	first := slices.IndexFunc(steps, func(s step) bool { return !s.same })
	if first < 0 {
		c.Nodes = details
		if c.Details = len(details) > 0; !c.Details {
			// Nothing on the page looks different: a comment, say, or spacing.
			c.Nodes = []Node{sourceDiff(was, now)}
		}
		return
	}
	last := first
	for i, s := range steps {
		if !s.same {
			last = i
		}
	}

	var old, fresh []Node
	for _, s := range steps[first : last+1] {
		if s.a >= 0 {
			old = append(old, a[s.a].node)
		}
		if s.b >= 0 {
			fresh = append(fresh, b[s.b].node)
		}
	}
	c.Nodes = append(details, diffBlocks(old, fresh)...)

	block := b[max(steps[first].b, 0)]
	if steps[first].b < 0 {
		block = a[steps[first].a]
	}
	c.Section = block.section
	c.Whole = block.heading && ((c.Kind == "removed" && len(fresh) == 0) || (c.Kind == "added" && len(old) == 0))
}

// block is one top-level part of a page and the section it is in.
type block struct {
	node    Node
	section string
	heading bool
}

func flatten(p *Page) []block {
	var out []block
	add := func(nodes []Node, section string) {
		for _, n := range nodes {
			out = append(out, block{node: bare(n), section: section})
		}
	}
	add(p.Intro, "")
	for _, s := range p.Sections {
		h := Node{Element: Element{Tag: "h2", Kids: []Node{{Text: s.Title}}}}
		out = append(out, block{node: h, section: s.Title, heading: true})
		add(s.Nodes, s.Title)
	}
	return out
}

// bare drops what depends on the rest of the page or is of no use in a list of
// changes: anchors, and the edit that ticks a task.
func bare(n Node) Node {
	n.ID, n.Find, n.Replace = "", "", ""
	n.Kids = slices.Clone(n.Kids)
	for i, k := range n.Kids {
		n.Kids[i] = bare(k)
	}
	return n
}

func matchBlocks(a, b []block) []step {
	keys := func(blocks []block) []string {
		out := make([]string, len(blocks))
		for i, x := range blocks {
			out[i] = key(x.node)
		}
		return out
	}
	return match(keys(a), keys(b))
}

// diffDetails compares the frontmatter, one paragraph per field that differs.
func diffDetails(was, now string) []Node {
	a, _ := vault.ParseFrontmatterString(was)
	b, _ := vault.ParseFrontmatterString(now)
	var names []string
	for _, fields := range []map[string]string{a, b} {
		for name := range fields {
			if a[name] != b[name] && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	var out []Node
	for _, name := range names {
		label := strings.NewReplacer("_", " ", "-", " ").Replace(name)
		if label != "" {
			label = strings.ToUpper(label[:1]) + label[1:]
		}
		kids := []Node{{Element: Element{Tag: "strong", Kids: []Node{{Text: label}}}}, {Text: " "}}
		value := func(s string) []Node {
			if s == "" {
				return nil
			}
			return []Node{{Text: strings.ReplaceAll(s, ",", ", ")}}
		}
		out = append(out, Node{Element: Element{Tag: "p", Kids: append(kids, diffInline(value(a[name]), value(b[name]))...)}})
	}
	return out
}
