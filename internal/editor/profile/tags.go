package profile

import (
	"strings"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/text/tags"
)

// TagSpelling opens a tag written in text.
const TagSpelling Spelling = "#"

// Tag is a tag written in text: its extent, its "#" included, and its
// name, the text after the "#".
type Tag struct {
	From, To int
	Name     string
}

// TagsIn reads the tags written in in[from:to), in order, using the canonical
// Markdown tag scanner in internal/text/tags. Text marked as code and inline
// objects hold no tag and end one.
func TagsIn(in *doc.Inline, from, to int) []Tag {
	if in == nil || from >= to {
		return nil
	}
	// The range's text, code and objects blanked to a control byte no tag
	// holds or starts after, so offsets stay the slot's.
	var b strings.Builder
	in.Each(func(at int, it doc.Item) bool {
		lo, hi := max(at, from), min(at+it.Len(), to)
		if lo >= hi {
			return at < to
		}
		if it.Node != nil || Schema().Literal(it.Marks) {
			b.WriteString(strings.Repeat("\x00", hi-lo))
		} else {
			b.WriteString(it.Text[lo-at : hi-at])
		}
		return true
	})
	spans := tags.ScanLine(b.String())
	if len(spans) == 0 {
		return nil
	}
	out := make([]Tag, 0, len(spans))
	for _, sp := range spans {
		out = append(out, Tag{
			From: from + sp.Start,
			To:   from + sp.End,
			Name: strings.TrimPrefix(sp.Raw, "#"),
		})
	}
	return out
}

// TagNamed reports whether name is a whole inline tag's name: what "#"
// followed by it writes.
func TagNamed(name string) bool {
	if name == "" || strings.HasPrefix(name, "#") || strings.HasSuffix(name, "/") {
		return false
	}
	_, ok := tags.CanonInline(name)
	return ok
}

// TagKey is the canonical identity of a tag's name: NFC-normalized and
// per-rune simple-lowercased so names that differ only in case or Unicode
// composition are one tag.
func TagKey(name string) string {
	if k, ok := tags.Canon(name); ok {
		return k
	}
	return tags.FoldKey(strings.TrimPrefix(name, "#"))
}
