// spec: FEAT-001 / EV-OBSIDIAN-001. Reading view language tags, syntax and copying.
package ui

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"testing"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestReadingPreviewCodeFences(t *testing.T) {
	const shellHeredoc = "<<'END'\n# literal UTF-8 中文\nif test = note\nEND"
	colors := regexp.MustCompile(`style="color:#[0-9a-f]{6}([0-9a-f]{2})?"`)
	spanTags := regexp.MustCompile(`</?span(?: [^>]*)?>`)
	colorSpans := regexp.MustCompile(`<span style="color:#[0-9a-f]{6}([0-9a-f]{2})?">[^<]*</span>`)
	grammarTokens := map[string]struct {
		text string
		kind editor.TokenKind
	}{
		"jsx":  {"article", editor.TokenTag},
		"tsx":  {"data-kind", editor.TokenAttribute},
		"objc": {"@interface", editor.TokenKeyword},
		"scss": {"$accent", editor.TokenVariable},
		"bash": {shellHeredoc, editor.TokenString},
	}
	for _, fixture := range []struct {
		language   string
		source     string
		classified bool
	}{
		{"Go", "package example\nconst greeting = \"hello\"\n", true},
		{"py", "def greet(name):\n    return \"hi\" + name\n", true},
		{"js", "const answer = 42 // comment\n", true},
		{"ts", "const answer: number = 42\n", true},
		{"jsx", "const badge = <article title=\"note\" />\n", true},
		{"tsx", "const badge: JSX.Element = <article data-kind=\"note\" />\n", true},
		{"objc", "@interface Note : NSObject\n@end\n", true},
		{"dotnet", "var message = \"note\"; // comment\n", true},
		{"html", "<p class=\"example\">中文</p>\n", true},
		{"scss", "$accent: #79a;\narticle { color: $accent; }\n", true},
		{"bash", "cat " + shellHeredoc + "\nprintf '%s' \"$HOME\"\n", true},
		{"json", "{\"greeting\": 42, \"enabled\": true}\n", true},
		{"yaml", "name: \"hello\"\nenabled: true\n", true},
		{"sql", "SELECT name FROM notes WHERE id = 42;\n", true},
		{"powershell", "$notes = Get-ChildItem -Path \"$HOME\" # note\n", true},
		{"pwsh", "$notes = Get-ChildItem -Path \"$HOME\" # note\n", true},
		{"ps1", "$notes = Get-ChildItem -Path \"$HOME\" # note\n", true},
		{"tex", "\\textbf{Note} % comment\n", true},
		{"latex", "\\textbf{Note} % comment\n", true},
		{"markup", "<strong class=\"note\">原文 & code</strong>\n", true},
		{"mathml", "<math><mi>β</mi><mn>42</mn></math>\n", true},
		{"shell-session", "$ printf '%s' \"$HOME\"\nHello\n", true},
		{"shellsession", "$ printf '%s' \"$HOME\"\nHello\n", true},
		{"jinja2", "{% if note %}{{ note }}{% endif %}\n", true},
		{"diff", "-old value\n+new value\n", true},
		{"plaintext", "const word = 42\n", false},
		{"custom-lang", "<p>原样复制</p>\n", false},
	} {
		t.Run(fixture.language, func(t *testing.T) {
			copies := previewCodeCopies{revision: 12}
			palette := *zedCodeTheme
			// A grammar assertion must distinguish its token kind even if
			// the current theme gives that kind the ordinary text color.
			if token, ok := grammarTokens[fixture.language]; ok && palette.TokenColor(token.kind) == palette.Text {
				palette.Tokens[token.kind].Color = mygoui.Hex("#56aa76")
			}
			markup := previewMarkup{doc: parser.New(webPreviewExtensions), charts: true,
				codeTheme: &palette, codeCopies: &copies}
			source := "\x60\x60\x60" + fixture.language + " metadata\n" + fixture.source + "\x60\x60\x60\n"
			body, _ := markup.render(source, "", true)
			href := "cyberwriter-copy-code://block/12/1"
			visible := fmt.Sprintf(`href="%s" aria-label="Copy %s code" title="Copy code"><span aria-live="polite">%s</span>`,
				href, fixture.language, fixture.language)
			if !strings.Contains(body, visible) || !strings.Contains(body, `data-source-line="1"`) {
				t.Fatalf("preview lost the language tag or scroll anchor: %s", body)
			}
			if got, ok := copies.codeForURL(href); !ok || got != fixture.source {
				t.Fatalf("clipboard source = %q, want %q", got, fixture.source)
			}
			if _, ok := copies.codeForURL("cyberwriter-copy-code://block/11/1"); ok {
				t.Fatal("copy accepted a link from a previous render")
			}
			_, code, _ := strings.Cut(body, "<code")
			_, code, _ = strings.Cut(code, ">")
			inside, _, _ := strings.Cut(code, "</code>")
			baseColor := `style="color:` + previewCodeColor(palette.Text) + `"`
			distinct := make(map[string]bool)
			for _, color := range colors.FindAllString(inside, -1) {
				if color == baseColor {
					t.Fatal("ordinary code text should inherit its color without a span")
				}
				distinct[color] = true
			}
			if fixture.classified && colorSpans.ReplaceAllString(inside, "") != "" {
				distinct[baseColor] = true
			}
			if fixture.classified && len(distinct) < 2 || !fixture.classified && len(distinct) != 0 {
				t.Fatalf("unexpected syntax colors for %s in %s", fixture.language, body)
			}
			if token, ok := grammarTokens[fixture.language]; ok {
				color := markup.codeTheme.TokenColor(token.kind)
				span := fmt.Sprintf(`<span style="color:%s">%s</span>`, previewCodeColor(color), html.EscapeString(token.text))
				if !strings.Contains(body, span) {
					t.Fatalf("%s lost the syntax category for %q: %s", fixture.language, token.text, body)
				}
			}
			inside = html.UnescapeString(spanTags.ReplaceAllString(inside, ""))
			want := fixture.source
			if fixture.classified {
				want = strings.TrimSuffix(want, "\n")
			}
			if inside != want {
				t.Fatalf("rendered code = %q, want %q", inside, want)
			}
		})
	}
}

func TestReadingPreviewDistinguishesPropertiesFromValues(t *testing.T) {
	// Use palettes with different colors for these categories, including
	// those intentionally given the same color in the active code theme.
	for _, fixture := range []struct {
		language, code string
		roles          []string
	}{
		{"html", `<p class="note">Example</p>`, []string{"class", `"note"`}},
		{"css", `article { width: 12px; }`, []string{"article", "width", "12px"}},
		{"json", `{"count": 42}`, []string{`"count"`, "42"}},
	} {
		for _, mode := range []struct {
			name string
			dark bool
		}{{"light", false}, {"dark", true}} {
			t.Run(fixture.language+"/"+mode.name, func(t *testing.T) {
				markup := previewMarkup{doc: parser.New(webPreviewExtensions), codeTheme: nativeDocumentCodeTheme(mode.dark)}
				body, _ := markup.render("```"+fixture.language+"\n"+fixture.code+"\n```\n", "", true)
				colors := make(map[string]string, len(fixture.roles))
				for _, role := range fixture.roles {
					pattern := `style="color:(#[0-9a-f]{6})">` + regexp.QuoteMeta(html.EscapeString(role)) + `</span>`
					match := regexp.MustCompile(pattern).FindStringSubmatch(body)
					if len(match) != 2 {
						t.Fatalf("missing token for %q in %s", role, body)
					}
					if previous, exists := colors[match[1]]; exists {
						t.Fatalf("%q and %q both render in %s", previous, role, match[1])
					}
					colors[match[1]] = role
				}
			})
		}
	}
}

// EV-CODE-TREE-001: adjacent box-drawing rows need a compact line box.
func TestReadingPreviewDirectoryTreeKeepsLiteralCode(t *testing.T) {
	const fence = "\x60\x60\x60"
	const tree = "myapp/\n├── go.mod\n├── cmd/\n│   └── main.go  # 中文 & <注释>\n└── internal/\n"
	const plain = "one │ two\nordinary code\n"
	copies := previewCodeCopies{revision: 12}
	markup := previewMarkup{doc: parser.New(webPreviewExtensions), codeTheme: zedCodeTheme, codeCopies: &copies}
	source := fence + "text\n" + tree + fence + "\n\n" + fence + "text\n" + plain + fence + "\n"
	body, _ := markup.render(source, "", true)
	_, firstPre, _ := strings.Cut(body, "<pre")
	tag, content, _ := strings.Cut(firstPre, ">")
	if strings.Count(body, " data-code-tree") != 1 ||
		!strings.Contains(tag, " data-code-tree") ||
		!strings.HasPrefix(content, "<code>"+html.EscapeString(tree)+"</code></pre>") {
		t.Fatalf("tree must use continuous drawing rows and keep its literal text: %s", body)
	}
	if got, ok := copies.codeForURL("cyberwriter-copy-code://block/12/1"); !ok || got != tree {
		t.Fatalf("copied tree = %q, want %q", got, tree)
	}
}

// spec: FEAT-001 / EV-ARCMD-013. Live fences number blank rows and retain the full source.
func TestReadingPreviewCompactsLongFences(t *testing.T) {
	const fence = "```"
	const shortCode = "package example\n\nvar ok = true\n"
	const tail = "last < & 中文"
	longCode := "first\n\n" + strings.Repeat("line of code\n", 40) + tail + "\n"
	source := fence + "go\n" + shortCode + fence + "\n\n" + fence + "\n" + longCode + fence + "\n"
	copies := previewCodeCopies{revision: 3}
	markup := previewMarkup{doc: parser.New(livePreviewExtensions), codeTheme: zedCodeTheme, codeCopies: &copies}
	live := markup.renderLive(source, "Code", nil, false)
	body := live.fullHTML()
	const toggle = `<button type="button" class="preview-code-toggle" aria-expanded="false">Expand code</button>`
	if strings.Count(body, toggle) != 1 || !strings.Contains(body, `<pre data-source-line="7" tabindex="0"`) ||
		!strings.Contains(body, `<code>`+html.EscapeString(longCode)+`</code>`) {
		t.Fatalf("expected one expandable code block with its source anchor and full text: %s", body)
	}
	gutters := regexp.MustCompile(` data-code-lines="([^"]+)"`).FindAllStringSubmatch(body, -1)
	if len(gutters) != 2 || gutters[0][1] != "1\n2\n3" || !strings.HasPrefix(gutters[1][1], "1\n2\n3\n") ||
		!strings.HasSuffix(gutters[1][1], "\n43") || strings.Count(gutters[1][1], "\n") != 42 {
		t.Fatalf("each live fence must number its logical rows including blanks, got %q", gutters)
	}
	if got, ok := copies.codeForURL("cyberwriter-copy-code://block/3/2"); !ok || got != longCode {
		t.Fatalf("copying the compact block returned %q", got)
	}
	doc := exportDocument{source: source, kind: documentMarkdown}
	standalone, err := renderStandaloneHTML(doc, htmlResponsive, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, printable := renderPDFHTML(doc)
	for target, body := range map[string]string{"standalone": standalone, "printable": printable} {
		if strings.Contains(body, "preview-code-toggle") || strings.Contains(body, ` data-code-lines="`) ||
			!strings.Contains(body, html.EscapeString(tail)) {
			t.Errorf("%s did not render the complete fence without the interactive control", target)
		}
	}
}
