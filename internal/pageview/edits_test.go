package pageview

import (
	"strings"
	"testing"

	"github.com/jedwards1230/my-wiki/internal/service"
)

// showEdits applies find/replace pairs as one edit to a page with this body and
// returns what the app gets.
func showEdits(t *testing.T, body string, pairs ...string) (*Edits, string) {
	t.Helper()
	s, pages := newService(t, map[string]string{"x.md": body, "nas.md": "Two drives."})
	var ops []service.PatchOp
	for i := 0; i < len(pairs); i += 2 {
		ops = append(ops, service.PatchOp{Find: pairs[i], Replace: &pairs[i+1]})
	}
	res, err := pages.Patch("x", ops, "")
	if err != nil {
		t.Fatal(err)
	}
	edits, text, err := s.ShowEdits("x", []service.PastEdit{{Operations: ops, Receipt: res.Receipt}})
	if err != nil {
		t.Fatal(err)
	}
	return edits, text
}

func TestShowEditsMarksWhatChanged(t *testing.T) {
	const table = "## Inside\n\n| Part | Fitted |\n|---|---|\n| Case | Metal |\n| Drives | Two 8 TB, mirrored |\n| Space | 1.1 TB |\n| Network | 1 Gb |\n"
	for _, tc := range []struct {
		name, body, find, replace string
		kind, section             string
		want                      string
	}{
		{
			"words", "Copying takes about nine hours. Then rest.", "about nine hours", "a day",
			"changed", "",
			`[{"t":"p","c":["Copying takes ",{"t":"was","c":["about nine hours"]}," ",{"t":"now","c":["a day"]},". Then rest."]}]`,
		},
		{
			"the punctuation after a word stays", "It holds 8.", "8", "16",
			"changed", "",
			`[{"t":"p","c":["It holds ",{"t":"was","c":["8"]}," ",{"t":"now","c":["16"]},"."]}]`,
		},
		{
			"only the rows that differ", table, "Two 8 TB, mirrored |\n| Space | 1.1", "Two 16 TB, mirrored |\n| Space | 9.2",
			"changed", "Inside",
			`[{"t":"table","c":[{"t":"thead","c":[{"t":"tr","c":[{"t":"th","c":["Part"]},{"t":"th","c":["Fitted"]}]}]},` +
				`{"t":"tbody","c":[{"t":"tr","c":[{"t":"td","c":["Drives"]},{"t":"td","c":["Two ",{"t":"was","c":["8"]}," ",{"t":"now","c":["16"]}," TB, mirrored"]}]},` +
				`{"t":"tr","c":[{"t":"td","c":["Space"]},{"t":"td","c":[{"t":"was","c":["1.1"]}," ",{"t":"now","c":["9.2"]}," TB"]}]}]}]}]`,
		},
		{
			"a new row", table, "| Space | 1.1 TB |\n", "| Space | 1.1 TB |\n| Fan | Quiet |\n",
			"added", "Inside",
			`[{"t":"table","c":[{"t":"thead","c":[{"t":"tr","c":[{"t":"th","c":["Part"]},{"t":"th","c":["Fitted"]}]}]},` +
				`{"t":"tbody","c":[{"t":"tr","c":[{"t":"td","c":[{"t":"now","c":["Fan"]}]},{"t":"td","c":[{"t":"now","c":["Quiet"]}]}]}]}]}]`,
		},
		{
			"a new paragraph", "## A\n\nOne.\n\n## B\n\nTwo.", "One.\n", "One.\n\nAnd a half.\n",
			"added", "A",
			`[{"t":"p","c":[{"t":"now","c":["And a half."]}]}]`,
		},
		{
			"a ticked task", "- [ ] Buy milk\n- [ ] Rest\n", "[ ] Buy", "[x] Buy",
			"changed", "",
			`[{"t":"ul","c":[{"t":"li","c":[{"t":"task","checked":true},{"t":"was","c":["Not done"]}," ",{"t":"now","c":["Done"]}," Buy milk"]}]}]`,
		},
		{
			"a new task", "- [ ] Buy milk\n", "milk\n", "milk\n- [ ] Rest\n",
			"added", "",
			`[{"t":"ul","c":[{"t":"li","c":[{"t":"task"},{"t":"now","c":[" Rest"]}]}]}]`,
		},
		{
			"a numbered list keeps its numbers", "1. a\n2. b\n3. c\n", "c", "d",
			"changed", "",
			`[{"t":"ol","c":[{"t":"li","c":[{"t":"was","c":["c"]}]},{"t":"li","c":[{"t":"now","c":["d"]}]}],"start":3}]`,
		},
		{
			"lines of code", "```\none\ntwo\nthree\nfour\nfive\nsix\nseven\n```\n", "four", "4",
			"changed", "",
			`[{"t":"pre","c":[{"t":"code","c":["two\nthree\n",{"t":"was","c":["four\n"]},{"t":"now","c":["4\n"]},"five\nsix\n"]}]}]`,
		},
		{
			"a link to somewhere else", "See [[nas]].", "[[nas]]", "[[gone]]",
			"changed", "",
			`[{"t":"p","c":["See ",{"t":"was","c":[{"t":"a","c":["nas"],"page":"nas"}]}," ",{"t":"now","c":[{"t":"a","c":["gone"],"missing":true}]},"."]}]`,
		},
		{
			"the page's date", "Text.", "date: 2026-03-14", "date: 2026-04-01",
			"changed", "",
			`[{"t":"p","c":[{"t":"strong","c":["Date"]}," ",{"t":"was","c":["2026-03-14"]}," ",{"t":"now","c":["2026-04-01"]}]}]`,
		},
		{
			"all of the text", "Only this.", "Only this.", "",
			"removed", "",
			`[{"t":"p","c":[{"t":"was","c":["Only this."]}]}]`,
		},
		{
			"the only section", "## Notes\n\nOnly this.\n", "## Notes\n\nOnly this.\n", "",
			"removed", "Notes",
			`[{"t":"h2","c":[{"t":"was","c":["Notes"]}]},{"t":"p","c":[{"t":"was","c":["Only this."]}]}]`,
		},
		{
			"the first text of an empty page", "", "date: 2026-03-14\n---\n", "date: 2026-03-14\n---\n\nNew.\n",
			"added", "",
			`[{"t":"p","c":[{"t":"now","c":["New."]}]}]`,
		},
		{
			"something that can't be seen on the page", "Text.\n\n<!-- a -->\n", "<!-- a -->", "<!-- b -->",
			"changed", "",
			`[{"t":"pre","c":[{"t":"code","c":["Text.\n\n",{"t":"was","c":["<!-- a -->\n"]},{"t":"now","c":["<!-- b -->\n"]},"\n"]}]}]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edits, _ := showEdits(t, tc.body, tc.find, tc.replace)
			if len(edits.Changes) != 1 {
				t.Fatalf("got %d changes", len(edits.Changes))
			}
			c := edits.Changes[0]
			if c.Kind != tc.kind || c.Section != tc.section {
				t.Errorf("%s in %q, want %s in %q", c.Kind, c.Section, tc.kind, tc.section)
			}
			if got := asJSON(t, c.Nodes); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestShowEditsSeveralChanges(t *testing.T) {
	edits, text := showEdits(t, "Top.\n\n## Photo sync\n\nIt stops.\n\n## Upkeep\n\nDust it.\n",
		"## Photo sync\n\nIt stops.\n\n", "", "Dust it.", "Dust it twice.", "date: 2026-03-14", "date: 2026-04-01")
	var got []string
	for _, c := range edits.Changes {
		got = append(got, c.label())
	}
	if want := "Changed the page details|Removed: Photo sync|Added: Upkeep"; strings.Join(got, "|") != want {
		t.Errorf("changes = %v, want %s", got, want)
	}
	if c := edits.Changes[1]; !c.Whole || !edits.Changes[0].Details {
		t.Errorf("a removed section isn't marked whole, or details aren't: %+v", edits.Changes)
	}
	want := `[{"t":"h2","c":[{"t":"was","c":["Photo sync"]}]},{"t":"p","c":[{"t":"was","c":["It stops."]}]}]`
	if got := asJSON(t, edits.Changes[1].Nodes); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	for _, part := range []string{"3 change(s) to x", "- ## Photo sync\n", "- Dust it.\n+ Dust it twice.\n"} {
		if !strings.Contains(text, part) {
			t.Errorf("the text lacks %q:\n%s", part, text)
		}
	}
}

// TestShowEditsHostilePage checks that text an edit brings in goes through the
// same allow-list as the rest of a page.
func TestShowEditsHostilePage(t *testing.T) {
	edits, _ := showEdits(t, "Text.\n", "Text.",
		"Text. <script>PWNED()</script> <img src=x onerror=PWNED()> [go](javascript:PWNED()) <a href=\"data:text/html,PWNED\">x</a>\n\n<iframe srcdoc=PWNED></iframe>\n\n<svg onload=PWNED()></svg>")
	if got := asJSON(t, edits.Changes[0].Nodes); strings.Contains(got, "PWNED") {
		t.Errorf("hostile content got through: %s", got)
	}
}
