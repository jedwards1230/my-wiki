package service

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

const receiptFront = "---\ntitle: X\ntags:\n  - test\ndate: 2026-03-14\n---\n\n"

func editService(t *testing.T, body string) *PageService {
	t.Helper()
	storage, _ := setupPagesVault(t)
	svc := NewPageService(storage)
	if err := svc.Write("x.md", receiptFront+body); err != nil {
		t.Fatal(err)
	}
	return svc
}

// patch edits x and returns the edit as a caller would keep it.
func patch(t *testing.T, svc *PageService, pairs ...string) PastEdit {
	t.Helper()
	var ops []PatchOp
	for i := 0; i < len(pairs); i += 2 {
		ops = append(ops, PatchOp{Find: pairs[i], Replace: &pairs[i+1]})
	}
	res, err := svc.Patch("x", ops, "")
	if err != nil {
		t.Fatal(err)
	}
	return PastEdit{Operations: ops, Receipt: res.Receipt}
}

func TestChanges(t *testing.T) {
	const body = "Two 8 TB drives.\n\nCopying takes nine hours.\n\nOpen it weekly.\n"
	for _, tc := range []struct {
		name  string
		edits [][]string // find, replace, find, replace, ...
		want  []Change
	}{
		{"separate places", [][]string{{"8 TB", "16 TB", "nine hours", "a day"}}, []Change{{"8", "16"}, {"nine hours", "a day"}}},
		{"in reverse order", [][]string{{"nine hours", "a day", "8 TB", "16 TB"}}, []Change{{"8", "16"}, {"nine hours", "a day"}}},
		{"removed text", [][]string{{"Open it weekly.\n", ""}}, []Change{{"Open it weekly.\n", ""}}},
		{"added text", [][]string{{"weekly.", "weekly. Or not."}}, []Change{{"", " Or not."}}},
		{"an edit of an edit", [][]string{{"nine hours", "a day"}, {"takes a day", "needs two days"}}, []Change{{"takes nine hours", "needs two days"}}},
		{"put back", [][]string{{"8 TB", "16 TB"}, {"16 TB", "8 TB", "weekly", "daily"}}, []Change{{"weekly", "daily"}}},
		{"part of a word", [][]string{{"8 TB", "18 TB"}}, []Change{{"8", "18"}}},
		{"nothing left", [][]string{{"8 TB", "16 TB"}, {"16 TB", "8 TB"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := editService(t, body)
			var edits []PastEdit
			for _, pairs := range tc.edits {
				edits = append(edits, patch(t, svc, pairs...))
			}
			got, err := svc.Changes("x", edits)
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got.List) != fmt.Sprint(tc.want) {
				t.Errorf("changes = %q, want %q", got.List, tc.want)
			}
			if before := got.Text(func(int) bool { return true }); before != receiptFront+body {
				t.Errorf("undoing everything gives:\n%s", before)
			}
		})
	}
}

// TestChangesRebuildsAnyEdits makes random edits, many of them on top of each
// other, and checks that the changes always join up to both versions of the page.
func TestChangesRebuildsAnyEdits(t *testing.T) {
	for seed := range uint64(300) {
		rng := rand.New(rand.NewPCG(seed, 1))
		letters := func(n int) string {
			var sb strings.Builder
			for range n {
				sb.WriteString([]string{"a", "b", "é", "€", " ", "\n", "\xff"}[rng.IntN(7)])
			}
			return sb.String()
		}
		start := "S" + letters(40) + "end" // S keeps edits clear of the frontmatter
		svc := editService(t, start)
		var edits []PastEdit
		now := receiptFront + start
		for range 1 + rng.IntN(4) {
			var pairs []string
			text := now
			for range 1 + rng.IntN(4) {
				runes := []rune(text[len(receiptFront):])
				if len(runes) < 2 {
					break
				}
				from := 1 + rng.IntN(len(runes)-1)
				find := string(runes[from:min(len(runes), from+1+rng.IntN(6))])
				find = strings.ReplaceAll(find, "\uFFFD", "\xff")
				if strings.Contains(receiptFront, find) {
					continue // keep the frontmatter valid
				}
				replace := letters(rng.IntN(6))
				pairs = append(pairs, find, replace)
				text = strings.Replace(text, find, replace, 1)
			}
			if len(pairs) == 0 {
				continue
			}
			edits = append(edits, patch(t, svc, pairs...))
			now = text
		}
		if len(edits) == 0 {
			continue
		}
		got, err := svc.Changes("x", edits)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if text := got.Text(func(int) bool { return false }); text != now {
			t.Fatalf("seed %d: the page now is %q, got %q", seed, now, text)
		}
		if text := got.Text(func(int) bool { return true }); text != receiptFront+start {
			t.Fatalf("seed %d: the page was %q, got %q", seed, receiptFront+start, text)
		}
	}
}

// TestChangesRefusesWhatItCannotProve covers the rule that the earlier text is
// never a guess: anything but the exact operations, on the exact page, fails.
func TestChangesRefusesWhatItCannotProve(t *testing.T) {
	svc := editService(t, "Two 8 TB drives. Open it weekly.\n")
	first := patch(t, svc, "8 TB", "16 TB")
	second := patch(t, svc, "weekly", "daily")
	other := func(e PastEdit, find, replace string) PastEdit {
		e.Operations = []PatchOp{{Find: find, Replace: &replace}}
		return e
	}
	for name, tc := range map[string]struct {
		edits []PastEdit
		want  error
	}{
		"both":                         {[]PastEdit{first, second}, nil},
		"the latest alone":             {[]PastEdit{second}, nil},
		"an older one alone":           {[]PastEdit{first}, ErrPageChanged},
		"wrong order":                  {[]PastEdit{second, first}, ErrPageChanged},
		"the same edit twice":          {[]PastEdit{second, second}, ErrReceipt},
		"earlier text that is made up": {[]PastEdit{first, other(second, "monthly", "daily")}, ErrReceipt},
		"the same, in a lone edit":     {[]PastEdit{other(second, "monthly", "daily")}, ErrReceipt},
		"new text that is made up":     {[]PastEdit{first, other(second, "weekly", "hourly")}, ErrReceipt},
		"another operation count":      {[]PastEdit{{Operations: append(second.Operations, second.Operations...), Receipt: second.Receipt}}, ErrReceipt},
		"no receipt":                   {[]PastEdit{{Operations: second.Operations}}, ErrReceipt},
		"a position outside the page":  {[]PastEdit{{Operations: second.Operations, Receipt: second.Receipt + "99999"}}, ErrReceipt},
		"a negative position":          {[]PastEdit{{Operations: second.Operations, Receipt: second.Receipt[:strings.LastIndex(second.Receipt, ".")] + ".-1"}}, ErrReceipt},
	} {
		if _, err := svc.Changes("x", tc.edits); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}
	third := patch(t, svc, "Open", "Check")
	if _, err := svc.Changes("x", []PastEdit{first, third}); err == nil || !strings.Contains(err.Error(), "edits 0 and 1 are not consecutive") {
		t.Errorf("an edit left out: %v", err)
	}
	if _, err := svc.Changes("x", nil); err == nil {
		t.Error("no edits: no error")
	}
	if _, err := svc.Changes("/.obsidian/x", []PastEdit{second}); !errors.Is(err, ErrPathDenied) {
		t.Errorf("a denied path: %v", err)
	}

	if err := svc.Write("x.md", receiptFront+"Someone else wrote this.\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Changes("x", []PastEdit{first, second, third}); !errors.Is(err, ErrPageChanged) {
		t.Errorf("after another write: %v", err)
	}
}

func TestPatchUnchangedSince(t *testing.T) {
	svc := editService(t, "Two 8 TB drives. Open it weekly.\n")
	first := patch(t, svc, "8 TB", "16 TB")
	undo := []PatchOp{{Find: "16 TB", Replace: strptr("8 TB")}}

	patch(t, svc, "weekly", "daily") // somewhere else on the page
	now, _ := svc.Read("x")
	if _, err := svc.Patch("x", undo, first.Receipt); !errors.Is(err, ErrPageChanged) {
		t.Errorf("a changed page: err = %v", err)
	}
	if _, err := svc.Patch("x", undo, "nonsense"); !errors.Is(err, ErrReceipt) {
		t.Errorf("a bad receipt: err = %v", err)
	}
	if after, _ := svc.Read("x"); after != now {
		t.Errorf("a refused patch wrote to the page:\n%s", after)
	}

	last := patch(t, svc, "daily", "weekly")
	res, err := svc.Patch("x", undo, last.Receipt)
	if err != nil || !strings.Contains(res.Content, "Two 8 TB") {
		t.Errorf("an unchanged page: %v, %+v", err, res)
	}
}

// A page can have a name on disk that the server would not have given it. An
// edit then saves to a new name, and that is the page its receipt is for.
func TestReceiptFollowsTheSavedName(t *testing.T) {
	storage, _ := setupPagesVault(t)
	if err := storage.WriteFile("My Page.md", []byte(receiptFront+"Two 8 TB drives.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := NewPageService(storage)
	ops := []PatchOp{{Find: "8 TB", Replace: strptr("16 TB")}}
	res, err := svc.Patch("My Page", ops, "")
	if err != nil {
		t.Fatal(err)
	}
	changes, err := svc.Changes("My Page", []PastEdit{{Operations: ops, Receipt: res.Receipt}})
	if err != nil || changes.Path != "my-page.md" {
		t.Fatalf("changes = %+v, %v", changes, err)
	}
	undo := []PatchOp{{Find: "16 TB", Replace: strptr("8 TB")}}
	if _, err := svc.Patch("My Page", undo, res.Receipt); err != nil {
		t.Errorf("undo by the name the edit was given: %v", err)
	}
	if got, _ := svc.Read("my-page"); !strings.Contains(got, "Two 8 TB") {
		t.Errorf("not undone:\n%s", got)
	}
}
