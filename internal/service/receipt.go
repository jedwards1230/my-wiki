package service

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jedwards1230/my-wiki/internal/slug"
)

// ErrPageChanged is returned when a caller depends on a page being exactly as an
// earlier edit left it, and it no longer is.
var ErrPageChanged = errors.New("the page has changed since this edit")

// ErrReceipt is returned when operations and a receipt don't belong together.
var ErrReceipt = errors.New("the operations don't match the receipt")

// digest identifies a page's exact text.
type digest [12]byte

func digestOf(content string) digest {
	sum := sha256.Sum256([]byte(content))
	return digest(sum[:len(digest{})])
}

// receipt describes one edit: the page before and after it, and where in the
// text each operation applied. The server keeps no history, so this is what lets
// it rebuild the earlier text later, from the operations and the current page,
// and prove the result is right.
type receipt struct {
	before, after digest
	at            []int
}

func (r receipt) String() string {
	at := make([]string, len(r.at))
	for i, n := range r.at {
		at[i] = strconv.Itoa(n)
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(r.before[:]) + "." + enc.EncodeToString(r.after[:]) + "." + strings.Join(at, "-")
}

func parseReceipt(s string) (receipt, error) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) != 3 {
		return receipt{}, fmt.Errorf("%w: not a receipt from an edit", ErrReceipt)
	}
	var r receipt
	for i, d := range []*digest{&r.before, &r.after} {
		b, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil || len(b) != len(d) {
			return receipt{}, fmt.Errorf("%w: not a receipt from an edit", ErrReceipt)
		}
		copy(d[:], b)
	}
	for _, n := range strings.Split(parts[2], "-") {
		at, err := strconv.Atoi(n)
		if err != nil {
			return receipt{}, fmt.Errorf("%w: not a receipt from an edit", ErrReceipt)
		}
		r.at = append(r.at, at)
	}
	return r, nil
}

// PastEdit is an edit that was made earlier: the operations as they were sent,
// and the receipt that came back.
type PastEdit struct {
	Operations []PatchOp `json:"operations"`
	Receipt    string    `json:"receipt"`
}

// Changes is what one or more edits did to a page. The page now is
// Same[0] + List[0].After + Same[1] + ... + Same[len(List)], and with Before in
// place of After it is the page as it was. Changes never overlap, so any of them
// can be undone without the others.
type Changes struct {
	Path string // where the page is stored
	Same []string
	List []Change
}

// Change is one passage that differs. Either side can be empty.
type Change struct{ Before, After string }

// Text returns the page with each change in place, or undone where undone says so.
func (c *Changes) Text(undone func(i int) bool) string {
	var sb strings.Builder
	for i, same := range c.Same {
		sb.WriteString(same)
		if i == len(c.List) {
			break
		}
		if undone(i) {
			sb.WriteString(c.List[i].Before)
		} else {
			sb.WriteString(c.List[i].After)
		}
	}
	return sb.String()
}

// Changes works out what edits did to a page, oldest first. They must be the
// latest edits to it, with nothing in between: the earlier text is rebuilt by
// taking them back from the current page, and the receipts confirm each step.
func (s *PageService) Changes(relPath string, edits []PastEdit) (*Changes, error) {
	if len(edits) == 0 {
		return nil, errors.New("edits must not be empty")
	}
	// An edit saves under the normalized filename, so that is where to look.
	relPath = slug.NormalizePath(ensureMD(relPath))
	content, err := s.Read(relPath)
	if err != nil {
		return nil, err
	}

	receipts := make([]receipt, len(edits))
	for i, e := range edits {
		if receipts[i], err = parseReceipt(e.Receipt); err != nil {
			return nil, fmt.Errorf("edit %d: %w", i, err)
		}
		if len(receipts[i].at) != len(e.Operations) {
			return nil, fmt.Errorf("edit %d: %w: it is for %d operation(s)", i, ErrReceipt, len(receipts[i].at))
		}
		for j, op := range e.Operations {
			if op.Find == "" || op.Replace == nil {
				return nil, fmt.Errorf("edit %d, operation %d: find and replace are required", i, j)
			}
		}
	}
	if digestOf(content) != receipts[len(edits)-1].after {
		return nil, ErrPageChanged
	}

	before := content
	for i := len(edits) - 1; i >= 0; i-- {
		if digestOf(before) != receipts[i].after {
			return nil, fmt.Errorf("%w: edits %d and %d are not consecutive", ErrReceipt, i, i+1)
		}
		for j := len(edits[i].Operations) - 1; j >= 0; j-- {
			op, at := edits[i].Operations[j], receipts[i].at[j]
			if at < 0 || at > len(before) || !strings.HasPrefix(before[at:], *op.Replace) {
				return nil, fmt.Errorf("edit %d, operation %d: %w", i, j, ErrReceipt)
			}
			before = before[:at] + op.Find + before[at+len(*op.Replace):]
		}
		if digestOf(before) != receipts[i].before {
			return nil, fmt.Errorf("edit %d: %w", i, ErrReceipt)
		}
	}

	var spans []span
	for i, e := range edits {
		for j, op := range e.Operations {
			spans = replaceSpan(spans, receipts[i].at[j], len(op.Find), len(*op.Replace))
		}
	}
	out := &Changes{Path: relPath}
	end := 0
	for _, sp := range spans {
		sp.trim(before, content)
		if sp.b0 == sp.b1 && sp.a0 == sp.a1 {
			continue // a later operation put the text back
		}
		out.Same = append(out.Same, content[end:sp.a0])
		out.List = append(out.List, Change{Before: before[sp.b0:sp.b1], After: content[sp.a0:sp.a1]})
		end = sp.a1
	}
	out.Same = append(out.Same, content[end:])
	return out, nil
}

// span is a passage that differs: where it is in the text before all edits (b)
// and in the text so far (a).
type span struct{ b0, b1, a0, a1 int }

// replaceSpan records that size bytes at position at became newSize bytes. Spans
// it overlaps are merged with it.
func replaceSpan(spans []span, at, size, newSize int) []span {
	var out []span
	i, shift := 0, 0 // shift is how far text here has moved from where it was
	for ; i < len(spans) && spans[i].a1 <= at; i++ {
		out = append(out, spans[i])
		shift = spans[i].a1 - spans[i].b1
	}
	merged := span{b0: at - shift, a0: at, a1: at + size}
	if i < len(spans) && spans[i].a0 < at {
		merged.a0, merged.b0 = spans[i].a0, spans[i].b0
	}
	for ; i < len(spans) && spans[i].a0 < at+size; i++ {
		merged.a1 = max(merged.a1, spans[i].a1)
		shift = spans[i].a1 - spans[i].b1
	}
	merged.b1 = merged.a1 - shift
	merged.a1 += newSize - size
	out = append(out, merged)
	for ; i < len(spans); i++ {
		s := spans[i]
		s.a0 += newSize - size
		s.a1 += newSize - size
		out = append(out, s)
	}
	return out
}

// trim drops the whole words, spaces and punctuation the two sides have in common
// at either end. An operation often repeats the text around a change only to find
// the right place.
func (s *span) trim(before, after string) {
	b, a := before[s.b0:s.b1], after[s.a0:s.a1]
	n := 0 // bytes in common up to the last place that isn't inside a word
	for size := 0; size < len(b); {
		_, w := utf8.DecodeRuneInString(b[size:])
		size += w
		if !strings.HasPrefix(a, b[:size]) {
			break
		}
		if !inWord(b, size) && !inWord(a, size) {
			n = size
		}
	}
	s.b0, s.a0 = s.b0+n, s.a0+n

	b, a = b[n:], a[n:]
	n = 0
	for size := 0; size < len(b); {
		_, w := utf8.DecodeLastRuneInString(b[:len(b)-size])
		size += w
		if !strings.HasSuffix(a, b[len(b)-size:]) {
			break
		}
		if !inWord(b, len(b)-size) && !inWord(a, len(a)-size) {
			n = size
		}
	}
	s.b1, s.a1 = s.b1-n, s.a1-n
}

// inWord reports whether position at in s has a letter or digit on both sides.
func inWord(s string, at int) bool {
	left, _ := utf8.DecodeLastRuneInString(s[:at])
	right, _ := utf8.DecodeRuneInString(s[at:])
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	return word(left) && word(right)
}
