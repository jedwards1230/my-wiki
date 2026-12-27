package pageview

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// This file compares two node trees. The result is a tree too, with a "was"
// element around text that is only in the old one and a "now" element around
// text that is only in the new one. Working on trees rather than on markdown
// keeps the result allow-listed, and a table still a table.

// step is one line of an alignment: an item in the old list, the new list, or
// both. An index of -1 means the item isn't in that list.
type step struct {
	a, b int
	same bool
}

// maxCells bounds the table match works in. Two long lists with nothing in
// common at either end are then shown as all removed and all added.
const maxCells = 4_000_000

// match aligns two lists by their longest common subsequence. Between two
// matches, what was removed comes before what was added.
func match(a, b []string) []step {
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	out := make([]step, 0, max(len(a), len(b)))
	for i := range head {
		out = append(out, step{i, i, true})
	}

	x, y := a[head:len(a)-tail], b[head:len(b)-tail]
	common := make([][]int32, 0)
	if len(x)*len(y) <= maxCells {
		common = make([][]int32, len(x)+1)
		for i := range common {
			common[i] = make([]int32, len(y)+1)
		}
		for i := len(x) - 1; i >= 0; i-- {
			for j := len(y) - 1; j >= 0; j-- {
				if x[i] == y[j] {
					common[i][j] = common[i+1][j+1] + 1
				} else {
					common[i][j] = max(common[i+1][j], common[i][j+1])
				}
			}
		}
	}
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case len(common) > 0 && i < len(x) && j < len(y) && x[i] == y[j]:
			out = append(out, step{head + i, head + j, true})
			i, j = i+1, j+1
		case j == len(y) || (i < len(x) && (len(common) == 0 || common[i+1][j] >= common[i][j+1])):
			out = append(out, step{head + i, -1, false})
			i++
		default:
			out = append(out, step{-1, head + j, false})
			j++
		}
	}
	for t := tail; t > 0; t-- {
		out = append(out, step{len(a) - t, len(b) - t, true})
	}
	return out
}

func key(nodes ...Node) string {
	data, _ := json.Marshal(nodes) // strings, numbers and booleans only
	return string(data)
}

// inlineKinds are the elements that sit in a line of text in a node tree.
var inlineKinds = set("a code strong b em i u s del ins mark small sub sup kbd abbr br file task was now")

func isInline(n Node) bool { return n.Tag == "" || inlineKinds[n.Tag] }

// part is a run of inline nodes, or one block.
type part []Node

func (p part) inline() bool { return isInline(p[0]) }

func split(nodes []Node) []part {
	var out []part
	for _, n := range nodes {
		if last := len(out) - 1; isInline(n) && last >= 0 && out[last].inline() {
			out[last] = append(out[last], n)
			continue
		}
		out = append(out, part{n})
	}
	return out
}

func partKeys(parts []part) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = key(p...)
	}
	return out
}

// diffBlocks compares the content of two elements.
func diffBlocks(a, b []Node) []Node {
	out, _ := diffParts(split(a), split(b), false)
	return out
}

// diffParts compares two lists of parts. With only set, the unchanged parts at
// either end are left out, and skipped is how many of the new ones were.
func diffParts(a, b []part, only bool) (out []Node, skipped int) {
	steps := match(partKeys(a), partKeys(b))
	if only {
		changed := func(s step) bool { return !s.same }
		first := slices.IndexFunc(steps, changed)
		if first < 0 {
			return nil, 0
		}
		skipped = first
		end := len(steps)
		for steps[end-1].same {
			end--
		}
		steps = steps[first:end]
	}
	for i := 0; i < len(steps); {
		if s := steps[i]; s.same {
			out = append(out, b[s.b]...)
			i++
			continue
		}
		var old, fresh []part
		for ; i < len(steps) && !steps[i].same; i++ {
			if steps[i].a >= 0 {
				old = append(old, a[steps[i].a])
			} else {
				fresh = append(fresh, b[steps[i].b])
			}
		}
		out = append(out, diffGap(old, fresh)...)
	}
	return out, skipped
}

// diffGap compares parts that all differ. Each old one is compared in detail with
// the next new one that is like it; the rest are shown whole.
func diffGap(old, fresh []part) []Node {
	var out []Node
	next := 0
	for _, o := range old {
		like := slices.IndexFunc(fresh[next:], func(f part) bool { return alike(o, f) })
		if like < 0 {
			out = append(out, marked(o, "was")...)
			continue
		}
		for _, f := range fresh[next : next+like] {
			out = append(out, marked(f, "now")...)
		}
		out = append(out, diffPair(o, fresh[next+like])...)
		next += like + 1
	}
	for _, f := range fresh[next:] {
		out = append(out, marked(f, "now")...)
	}
	return out
}

// alike reports whether two parts are versions of the same thing.
func alike(a, b part) bool {
	if a.inline() != b.inline() {
		return false
	}
	if !a.inline() {
		x, y := a[0], b[0]
		if x.Tag != y.Tag || x.Name != y.Name {
			return false
		}
		if x.Tag == "tr" && len(x.Kids) == len(y.Kids) {
			return slices.ContainsFunc(match(partKeys(split(x.Kids)), partKeys(split(y.Kids))), func(s step) bool { return s.same })
		}
		if x.Tag == "td" || x.Tag == "th" {
			return true
		}
	}
	return shareWords(plainText(a), plainText(b))
}

// shareWords reports whether at least three words in ten are in both texts.
func shareWords(a, b string) bool {
	x, y := strings.Fields(a), strings.Fields(b)
	seen := map[string]int{}
	for _, w := range x {
		seen[w]++
	}
	both := 0
	for _, w := range y {
		if seen[w] > 0 {
			seen[w]--
			both++
		}
	}
	return both*10 >= max(len(x), len(y), 1)*3
}

func plainText(nodes []Node) string {
	var sb strings.Builder
	for _, n := range nodes {
		sb.WriteString(n.Text)
		sb.WriteString(plainText(n.Kids))
		if !isInline(n) {
			sb.WriteByte(' ')
		}
	}
	return sb.String()
}

func diffPair(a, b part) []Node {
	if a.inline() {
		return diffInline(a, b)
	}
	x, y := a[0], b[0]
	switch y.Tag {
	case "pre":
		y.Kids = []Node{codeDiff(plainText(x.Kids), plainText(y.Kids))}
		return []Node{y}
	case "tr":
		if cells := len(y.Kids); len(x.Kids) == cells {
			kids := make([]Node, cells)
			for i := range y.Kids {
				kids[i] = y.Kids[i]
				kids[i].Kids = diffBlocks(x.Kids[i].Kids, y.Kids[i].Kids)
			}
			y.Kids = kids
			return []Node{y}
		}
	}
	long := y.Tag == "tbody" || y.Tag == "ul" || y.Tag == "ol" || y.Tag == "dl"
	kids, skipped := diffParts(split(x.Kids), split(y.Kids), long)
	y.Kids = kids
	if y.Tag == "ol" && skipped > 0 {
		y.Start = max(y.Start, 1) + skipped
	}
	return []Node{y}
}

// marked returns nodes with all their text inside "was" or "now" elements. The
// blocks around it stay, so a removed list item is still a list item.
func marked(p part, tag string) []Node {
	if !p.inline() {
		n := p[0]
		var kids []Node
		for _, k := range split(n.Kids) {
			kids = append(kids, marked(k, tag)...)
		}
		n.Kids = kids
		return []Node{n}
	}
	if strings.TrimSpace(plainText(p)) == "" && !slices.ContainsFunc(p, func(n Node) bool { return n.Tag == "file" }) {
		return p
	}
	if p[0].Tag == "task" { // the app draws a list item with a checkbox first
		return append([]Node{p[0]}, wrap(p[1:], tag)...)
	}
	return wrap(p, tag)
}

func wrap(nodes []Node, tag string) []Node {
	if len(nodes) == 0 {
		return nil
	}
	return []Node{{Element: Element{Tag: tag, Kids: nodes}}}
}

// words cuts inline nodes into the units diffInline compares: words, the
// punctuation after them, spaces, and whole inline elements.
func words(nodes []Node) []Node {
	var out []Node
	for _, n := range nodes {
		if n.Tag != "" {
			out = append(out, n)
			continue
		}
		rest := n.Text
		for rest != "" {
			first, _ := utf8.DecodeRuneInString(rest)
			space := unicode.IsSpace(first)
			end := strings.IndexFunc(rest, func(r rune) bool { return unicode.IsSpace(r) != space })
			if end < 0 {
				end = len(rest)
			}
			word := rest[:end]
			rest = rest[end:]
			if stem := strings.TrimRight(word, ".,;:!?)"); !space && stem != "" && stem != word {
				out = append(out, Node{Text: stem}, Node{Text: word[len(stem):]})
				continue
			}
			out = append(out, Node{Text: word})
		}
	}
	return out
}

func isSpace(n Node) bool { return n.Tag == "" && strings.TrimSpace(n.Text) == "" }

// diffInline compares two runs of text word by word.
func diffInline(a, b []Node) []Node {
	x, y := words(a), words(b)
	keys := func(nodes []Node) []string {
		out := make([]string, len(nodes))
		for i, n := range nodes {
			out[i] = key(n)
		}
		return out
	}
	steps := match(keys(x), keys(y))
	var out, was, now []Node
	flush := func() {
		before, was2, after := trimSpaces(was)
		before2, now2, after2 := trimSpaces(now)
		was, now = nil, nil
		if len(was2)+len(now2) == 0 {
			if before2 || after2 {
				out = join(out, []Node{{Text: " "}})
			}
			return
		}
		if before || before2 {
			out = join(out, []Node{{Text: " "}})
		}
		if len(was2) == 1 && len(now2) == 1 && was2[0].Tag == "task" && now2[0].Tag == "task" {
			state := map[bool]string{true: "Done", false: "Not done"}
			out = append(out, now2[0])
			was2, now2 = []Node{{Text: state[was2[0].Checked]}}, []Node{{Text: state[now2[0].Checked]}}
		}
		out = append(out, wrap(was2, "was")...)
		if len(was2) > 0 && len(now2) > 0 {
			out = append(out, Node{Text: " "})
		}
		out = append(out, wrap(now2, "now")...)
		if after || after2 {
			out = join(out, []Node{{Text: " "}})
		}
	}
	for i, s := range steps {
		switch {
		case !s.same && s.a >= 0:
			was = join(was, []Node{x[s.a]})
		case !s.same:
			now = join(now, []Node{y[s.b]})
		case isSpace(y[s.b]) && len(was)+len(now) > 0 && i+1 < len(steps) && !steps[i+1].same:
			// A changed phrase reads better in one piece than word by word.
			was, now = join(was, []Node{y[s.b]}), join(now, []Node{y[s.b]})
		default:
			flush()
			out = join(out, []Node{y[s.b]})
		}
	}
	flush()
	return out
}

// trimSpaces takes the spaces off both ends and reports whether there were any.
func trimSpaces(nodes []Node) (before bool, rest []Node, after bool) {
	rest = slices.Clone(nodes)
	if len(rest) > 0 && rest[0].Tag == "" {
		t := strings.TrimLeftFunc(rest[0].Text, unicode.IsSpace)
		before = t != rest[0].Text
		if rest[0].Text = t; t == "" {
			rest = rest[1:]
		}
	}
	if last := len(rest) - 1; last >= 0 && rest[last].Tag == "" {
		t := strings.TrimRightFunc(rest[last].Text, unicode.IsSpace)
		after = t != rest[last].Text
		if rest[last].Text = t; t == "" {
			rest = rest[:last]
		}
	}
	return before, rest, after
}

// line is a line of source that is in the old text, the new one, or both.
type line struct {
	text     string
	old, new bool
}

func diffLines(a, b string) []line {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	var out []line
	for _, s := range match(x, y) {
		if s.b >= 0 {
			out = append(out, line{y[s.b], s.same, true})
		} else {
			out = append(out, line{x[s.a], true, false})
		}
	}
	return out
}

// codeDiff compares preformatted text line by line and keeps the lines near a
// change.
func codeDiff(a, b string) Node {
	const near = 2
	lines := diffLines(a, b)
	first, last := len(lines), 0
	for i, l := range lines {
		if l.old != l.new {
			first, last = min(first, i), i
		}
	}
	var kids []Node
	for i := max(first-near, 0); i < min(last+near+1, len(lines)); i++ {
		l := lines[i]
		text := []Node{{Text: l.text + "\n"}}
		switch {
		case l.old && l.new:
			kids = join(kids, text)
		case l.old:
			kids = append(kids, wrap(text, "was")...)
		default:
			kids = append(kids, wrap(text, "now")...)
		}
	}
	return Node{Element: Element{Tag: "code", Kids: kids}}
}

// sourceDiff shows two versions of a page as markdown, for a change that can't
// be seen on the page itself.
func sourceDiff(was, now string) Node {
	return Node{Element: Element{Tag: "pre", Kids: []Node{codeDiff(was, now)}}}
}
