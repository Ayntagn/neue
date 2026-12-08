package markdown

import (
	"bytes"
	"strings"
	"testing"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
)

func collectInlineMarks(t *testing.T, snap *doc.Snapshot) map[string][]doc.MarkKind {
	t.Helper()
	got := map[string][]doc.MarkKind{}
	p := snap.Root().Slot(0).Child(0)
	p.Slot(0).Content().Each(func(_ int, it doc.Item) bool {
		if it.Node != nil {
			return true
		}
		var ks []doc.MarkKind
		if it.Marks != nil {
			for _, m := range it.Marks.Marks() {
				ks = append(ks, m.Kind)
			}
		}
		got[it.Text] = ks
		return true
	})
	return got
}

func hasKind(ks []doc.MarkKind, want doc.MarkKind) bool {
	for _, k := range ks {
		if k == want {
			return true
		}
	}
	return false
}

func TestWavyUnderlineParseAndSerialize(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantText string
		wantDoc  string
	}{
		{
			name:     "canonical class wavy",
			input:    "Read <u class=\"wavy\">carefully</u> now.\n",
			wantText: "carefully",
			wantDoc:  "Read <u class=\"wavy\">carefully</u> now.",
		},
		{
			name:     "style text-decoration-style wavy",
			input:    "Read <u style=\"text-decoration-style:wavy\">carefully</u> now.\n",
			wantText: "carefully",
			wantDoc:  "Read <u class=\"wavy\">carefully</u> now.",
		},
		{
			name:     "case-insensitive single quotes and spaces",
			input:    "Read <U STYLE=' TEXT-DECORATION-STYLE : WAVY ; '>carefully</U> now.\n",
			wantText: "carefully",
			wantDoc:  "Read <u class=\"wavy\">carefully</u> now.",
		},
		{
			name:     "case-insensitive class attribute",
			input:    "Read <U CLASS='Wavy'>carefully</U> now.\n",
			wantText: "carefully",
			wantDoc:  "Read <u class=\"wavy\">carefully</u> now.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := ParseDocument([]byte(tc.input))
			if err != nil {
				t.Fatalf("ParseDocument: %v", err)
			}
			marks := collectInlineMarks(t, parsed.Snapshot)
			if !hasKind(marks[tc.wantText], profile.MarkWavy) {
				t.Fatalf("text %q marks = %v, want MarkWavy", tc.wantText, marks)
			}
			// Untouched round-trip preserves exact bytes.
			rt, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
			if err != nil {
				t.Fatalf("SerializeRoundTrip: %v", err)
			}
			if !bytes.Equal(rt, []byte(tc.input)) {
				t.Fatalf("untouched round-trip mismatch:\ngot:  %q\nwant: %q", string(rt), tc.input)
			}
			// Canonical markdown.Document emits <u class="wavy">...</u>.
			if got := Document(parsed.Snapshot.Root(), nil); got != tc.wantDoc+"\n" {
				t.Fatalf("Document = %q, want %q", got, tc.wantDoc+"\n")
			}
			// Editing the paragraph serializes canonically to <u class="wavy">...</u>.
			pNode := parsed.Snapshot.Root().Slot(0).Child(0)
			textLen := pNode.Slot(0).Content().Len()
			tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
			if err := tx.Apply(doc.EditText{
				At:    doc.SlotRef{Node: pNode.ID(), Slot: 0},
				From:  textLen,
				To:    textLen,
				Items: []doc.Item{doc.TextItem("!", nil)},
			}); err != nil {
				t.Fatalf("EditText: %v", err)
			}
			edited, err := tx.Commit()
			if err != nil {
				t.Fatalf("Commit: %v", err)
			}
			editedBytes, err := SerializeRoundTrip(edited, parsed.SourceMap, Options{})
			if err != nil {
				t.Fatalf("edited SerializeRoundTrip: %v", err)
			}
			editedOut := string(editedBytes)
			wantEdited := tc.wantDoc + "!\n"
			if editedOut != wantEdited {
				t.Fatalf("edited SerializeRoundTrip = %q, want %q", editedOut, wantEdited)
			}
		})
	}
}

func TestPlainUnderlinePreservedAsRawHTML(t *testing.T) {
	inputs := []string{
		"Keep <u>plain underline</u> intact.\n",
		"Keep <u class=\"other\">other class</u> intact.\n",
		"Keep <u title=\"class='wavy'\">quoted decoy</u> intact.\n",
		"Keep <u class=\"wavy\">unclosed wavy intact.\n",
	}
	for _, in := range inputs {
		parsed, err := ParseDocument([]byte(in))
		if err != nil {
			t.Fatalf("ParseDocument(%q): %v", in, err)
		}
		marks := collectInlineMarks(t, parsed.Snapshot)
		for txt, ks := range marks {
			if hasKind(ks, profile.MarkWavy) {
				t.Fatalf("input %q unexpectedly applied MarkWavy to %q", in, txt)
			}
		}
		// Untouched byte-for-byte round-trip.
		rtBytes, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
		if err != nil {
			t.Fatalf("SerializeRoundTrip: %v", err)
		}
		if rt := string(rtBytes); rt != in {
			t.Fatalf("untouched round-trip = %q, want %q", rt, in)
		}
		// Edit sibling text and verify raw inline HTML tag is spliced back intact.
		pNode := parsed.Snapshot.Root().Slot(0).Child(0)
		textLen := pNode.Slot(0).Content().Len()
		tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
		if err := tx.Apply(doc.EditText{
			At:    doc.SlotRef{Node: pNode.ID(), Slot: 0},
			From:  textLen,
			To:    textLen,
			Items: []doc.Item{doc.TextItem(" More.", nil)},
		}); err != nil {
			t.Fatalf("EditText: %v", err)
		}
		edited, err := tx.Commit()
		if err != nil {
			t.Fatalf("Commit: %v", err)
		}
		editedBytes, err := SerializeRoundTrip(edited, parsed.SourceMap, Options{})
		if err != nil {
			t.Fatalf("edited SerializeRoundTrip: %v", err)
		}
		editedOut := string(editedBytes)
		want := strings.TrimSuffix(in, "\n") + " More.\n"
		if editedOut != want {
			t.Fatalf("edited round-trip = %q, want %q", editedOut, want)
		}
	}
}

func TestCombinedHighlightAndWavyRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
	}{
		{"highlight outside wavy", "Note ==<u class=\"wavy\">both marks</u>== here.\n"},
		{"wavy outside highlight", "Note <u class=\"wavy\">==both marks==</u> here.\n"},
		{"style wavy with highlight", "Note ==<u style=\"text-decoration-style:wavy\">both marks</u>== here.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := ParseDocument([]byte(tc.input))
			if err != nil {
				t.Fatalf("ParseDocument: %v", err)
			}
			marks := collectInlineMarks(t, parsed.Snapshot)
			got := marks["both marks"]
			if !hasKind(got, profile.MarkHighlight) || !hasKind(got, profile.MarkWavy) {
				t.Fatalf("marks on \"both marks\" = %v, want both MarkHighlight and MarkWavy", got)
			}
			// Untouched round-trip is byte-identical.
			rtBytes, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
			if err != nil {
				t.Fatalf("SerializeRoundTrip: %v", err)
			}
			if rt := string(rtBytes); rt != tc.input {
				t.Fatalf("untouched round-trip = %q, want %q", rt, tc.input)
			}
			// Canonical serialization round-trips semantically.
			canonical := Document(parsed.Snapshot.Root(), nil)
			if canonical != "Note ==<u class=\"wavy\">both marks</u>== here.\n" {
				t.Fatalf("Document = %q", canonical)
			}
			reparsed, err := ParseDocument([]byte(canonical))
			if err != nil {
				t.Fatalf("reparse: %v", err)
			}
			got2 := collectInlineMarks(t, reparsed.Snapshot)["both marks"]
			if !hasKind(got2, profile.MarkHighlight) || !hasKind(got2, profile.MarkWavy) {
				t.Fatalf("reparsed marks = %v, want both MarkHighlight and MarkWavy", got2)
			}
		})
	}
}

func TestWavyUnderlinePreservesBoundaryAndWhitespaceOnlySpans(t *testing.T) {
	t.Run("boundary spaces untouched and after neighboring edit", func(t *testing.T) {
		input := "A<u class=\"wavy\"> x </u>B\n"
		parsed, err := ParseDocument([]byte(input))
		if err != nil {
			t.Fatalf("ParseDocument: %v", err)
		}
		marks := collectInlineMarks(t, parsed.Snapshot)
		if !hasKind(marks[" x "], profile.MarkWavy) {
			t.Fatalf("marks = %v, want MarkWavy on \" x \"", marks)
		}
		// Untouched round-trip preserves exact bytes.
		rt, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
		if err != nil {
			t.Fatalf("SerializeRoundTrip: %v", err)
		}
		if string(rt) != input {
			t.Fatalf("untouched round-trip = %q, want %q", string(rt), input)
		}
		// Canonical Document preserves inner boundary whitespace inside <u class="wavy">.
		if got := Document(parsed.Snapshot.Root(), nil); got != input {
			t.Fatalf("Document = %q, want %q", got, input)
		}
		// Editing neighboring text in the same paragraph reserializes without hoisting spaces.
		pNode := parsed.Snapshot.Root().Slot(0).Child(0)
		textLen := pNode.Slot(0).Content().Len()
		tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
		if err := tx.Apply(doc.EditText{
			At:    doc.SlotRef{Node: pNode.ID(), Slot: 0},
			From:  textLen,
			To:    textLen,
			Items: []doc.Item{doc.TextItem("!", nil)},
		}); err != nil {
			t.Fatalf("EditText: %v", err)
		}
		edited, err := tx.Commit()
		if err != nil {
			t.Fatalf("Commit: %v", err)
		}
		editedBytes, err := SerializeRoundTrip(edited, parsed.SourceMap, Options{})
		if err != nil {
			t.Fatalf("edited SerializeRoundTrip: %v", err)
		}
		wantEdited := "A<u class=\"wavy\"> x </u>B!\n"
		if string(editedBytes) != wantEdited {
			t.Fatalf("edited SerializeRoundTrip = %q, want %q", string(editedBytes), wantEdited)
		}
	})

	t.Run("whitespace-only wavy span preserved", func(t *testing.T) {
		input := "<u class=\"wavy\">   </u>\n"
		parsed, err := ParseDocument([]byte(input))
		if err != nil {
			t.Fatalf("ParseDocument: %v", err)
		}
		marks := collectInlineMarks(t, parsed.Snapshot)
		if !hasKind(marks["   "], profile.MarkWavy) {
			t.Fatalf("marks = %v, want MarkWavy on \"   \"", marks)
		}
		rt, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
		if err != nil {
			t.Fatalf("SerializeRoundTrip: %v", err)
		}
		if string(rt) != input {
			t.Fatalf("untouched round-trip = %q, want %q", string(rt), input)
		}
		if got := Document(parsed.Snapshot.Root(), nil); got != input {
			t.Fatalf("Document = %q, want %q", got, input)
		}
		// Editing neighboring text in the same paragraph keeps <u class="wavy">   </u>.
		pNode := parsed.Snapshot.Root().Slot(0).Child(0)
		textLen := pNode.Slot(0).Content().Len()
		tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
		if err := tx.Apply(doc.EditText{
			At:    doc.SlotRef{Node: pNode.ID(), Slot: 0},
			From:  textLen,
			To:    textLen,
			Items: []doc.Item{doc.TextItem("end", nil)},
		}); err != nil {
			t.Fatalf("EditText: %v", err)
		}
		edited, err := tx.Commit()
		if err != nil {
			t.Fatalf("Commit: %v", err)
		}
		editedBytes, err := SerializeRoundTrip(edited, parsed.SourceMap, Options{})
		if err != nil {
			t.Fatalf("edited SerializeRoundTrip: %v", err)
		}
		wantEdited := "<u class=\"wavy\">   </u>end\n"
		if string(editedBytes) != wantEdited {
			t.Fatalf("edited SerializeRoundTrip = %q, want %q", string(editedBytes), wantEdited)
		}
	})

	t.Run("combined flanking strong and wavy keeps spaces inside wavy only", func(t *testing.T) {
		items := []doc.Item{
			doc.TextItem("A", nil),
			doc.TextItem(" x ", marksOf(profile.Strong, profile.MarkWavy)),
			doc.TextItem("B", nil),
		}
		got := formatInlineItems(items)
		want := "A<u class=\"wavy\"> **x** </u>B"
		if got != want {
			t.Fatalf("formatInlineItems = %q, want %q", got, want)
		}
	})
}
