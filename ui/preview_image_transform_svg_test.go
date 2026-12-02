// spec: EV-MYGO-360
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestPreviewPreservesDeferredSVGTransforms(t *testing.T) {
	const asset = "状态图.svg"
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 160 120"><rect width="160" height="120"/></svg>`
	const transform = " <!-- object-na-image: scale=1.25 rotate=90 -->"
	const source = "![普通图](" + asset + " \"原说明\")" + transform + "\n\n" +
		"![[" + asset + "|Wiki 图]]" + transform + "\n\n" +
		"![[" + asset + "|定宽高|120x80]]" + transform + "\n"
	const marker = `data-cw-svg-transform="1.25 90"`
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, asset), []byte(svg), 0o600); err != nil {
		t.Fatal(err)
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	origin := previewResourceOrigin{vault: vault, note: "Note.md"}

	for _, mode := range []string{"short", "long"} {
		t.Run(mode, func(t *testing.T) {
			frame := &previewImageFrame{}
			resources := origin.resources()
			resources.fileImages = frame
			text := source
			if mode == "long" {
				text += "\n" + strings.Repeat("长稿段落。\n\n", longPreviewBytes/len("长稿段落。\n\n")+1)
			}
			figures := &figureRender{numbered: true}
			markup := previewMarkup{doc: parser.New(webPreviewExtensions), resources: resources, relative: origin.note, figures: figures}
			body := markup.renderLive(text, "SVG", &previewRenderCache{}, false).fullHTML()
			if strings.Count(body, marker) != 2 || strings.Count(body, `src="`+previewImageOrigin+"/") != 3 ||
				!strings.Contains(body, `title="原说明"`) || strings.Count(body, `rotate(90deg)`) != 1 {
				t.Fatal("expected two authorized deferred figures and one explicit frame")
			}
			for _, caption := range []string{`Figure 1.</span> 普通图`, `Figure 2.</span> Wiki 图`, `Figure 3.</span> 定宽高`} {
				if !strings.Contains(body, caption) {
					t.Errorf("expected caption %q in the source order", caption)
				}
			}
		})
	}
	document := exportDocument{kind: documentMarkdown, source: source, origin: origin}
	exported, err := renderExportHTML(document, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(exported, marker) || !strings.Contains(exported, `<img src="data:image/svg+xml;base64,`) ||
		!strings.Contains(exported, `<script>const script = document.createElement("script")`) {
		t.Fatal("standalone HTML lacks either the passive image fallback or its SVG transform bootstrap")
	}
	document.source = "![普通图](" + asset + ")"
	exported, err = renderExportHTML(document, nil)
	if err != nil || strings.Contains(exported, "<script>") {
		t.Fatalf("an ordinary SVG should not add a standalone script: %v", err)
	}
}
