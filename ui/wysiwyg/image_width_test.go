// spec: FEAT-WYS-IMAGE / EV-MYGO-430. Resizing writes the portable Wiki width
// in one edit and preserves the author's image reference and surrounding note.
package wysiwyg

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/richtext"
)

func TestResizeWikiImageWidthPreservesTheAuthoredEmbed(t *testing.T) {
	for _, fixture := range []struct {
		name, before, after, caption string
	}{
		{"append width", "![[ Images/讲义 图.png | 图注 ]]", "![[ Images/讲义 图.png | 图注 |320]]", "图注"},
		{"replace transformed width", "![[ Images/讲义 图.png | 图注 |  0120  ]] <!-- object-na-image: scale=1.50 rotate=0 -->", "![[ Images/讲义 图.png | 图注 |  320  ]]", "图注"},
		{"keep a caption pipe", "![[ Images/讲义 图.png | 图注| ]]", "![[ Images/讲义 图.png | 图注| |320]]", "图注|"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			const leading, trailing = "开头 _原样_\n\n", "\n\n结尾 **原样**\n"
			before, after := leading+fixture.before+trailing, leading+fixture.after+trailing
			draft := editor.NewBuffer(before)
			session := Open(draft)
			if session.Document == nil {
				t.Fatal("fixture did not open in the visual editor")
			}
			body := session.Document.Text().String()
			at := strings.IndexRune(body, richtext.ObjectReplacement)
			if at < 0 {
				t.Fatal("fixture has no visual attachment")
			}
			offset := utf8.RuneCountInString(body[:at])
			picture, ok := ImageAt(session.Document.Text(), offset)
			if !ok {
				t.Fatal("fixture did not load an image")
			}
			resized, ok := session.ResizeWikiImageWidth(offset, picture, 320)
			if !ok || !session.Sync(draft) || draft.String() != after {
				t.Fatalf("resize wrote %q, want %q", draft.String(), after)
			}
			if _, ok := session.ResizeWikiImageWidth(offset, resized, 320); ok {
				t.Fatal("unchanged width was written again")
			}
			session.Document.Undo()
			if !session.Sync(draft) || draft.String() != before {
				t.Fatalf("one undo restored %q, want %q", draft.String(), before)
			}
			session.Document.Redo()
			if !session.Sync(draft) || draft.String() != after {
				t.Fatalf("redo wrote %q, want %q", draft.String(), after)
			}
			reopened := Open(draft)
			if reopened.Document == nil {
				t.Fatal("resized image did not reopen in the visual editor")
			}
			picture, ok = ImageAt(reopened.Document.Text(), offset)
			if !ok || picture.Source != "Images/讲义 图.png" || picture.Caption != fixture.caption ||
				picture.WikiWidth != 320 || picture.WikiHeight != 0 || picture.HasTransform() {
				t.Fatalf("reopened image = %+v", picture)
			}
		})
	}
}
