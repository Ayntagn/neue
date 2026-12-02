package ui

import (
	"fmt"
	"html"
	"path"
	"strings"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const sourceFilePreviewMessage = "Source file - no rendered preview"

func sourceFileBadge(filename, fallback string) string {
	if extension := strings.TrimPrefix(path.Ext(filename), "."); extension != "" {
		return strings.ToUpper(extension)
	}
	return fallback
}

func sourceFileCodeLanguage(kind documentType, filename string) string {
	if kind != documentCode {
		return ""
	}
	if extension := strings.TrimPrefix(path.Ext(filename), "."); extension != "" {
		return extension
	}
	if language := editor.LanguageFor(filename); language != nil && language.Tokenizer != nil {
		return language.Name
	}
	return "text"
}

func sourceFilePreview(source, badge string, dark bool, language string) string {
	class := "source-file-preview"
	if dark {
		class += " source-file-dark"
	}
	var markup previewMarkup
	fmt.Fprintf(&markup.out, `<section class="%s"><header><span class="source-file-badge">%s</span><span class="source-file-note">%s</span></header>`,
		class, html.EscapeString(badge), sourceFilePreviewMessage)
	if language == "" {
		fmt.Fprintf(&markup.out, "<pre>%s</pre>", html.EscapeString(source))
	} else {
		markup.codeTheme = zedCodeTheme
		if !markup.writeHighlightedCode(language, "", source) {
			markup.openCodePre("")
			fmt.Fprintf(&markup.out, "<code>%s</code></pre>", html.EscapeString(source))
		}
	}
	markup.out.WriteString("</section>")
	return markup.out.String()
}

func drawSourceFilePreview(c *mygoui.Context, label, text, badge string, zoom int, language string) {
	scroll := mygoui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Label(label).Padding(20)
	scroll.Children(func() {
		mygoui.Row(c).Gap(8).AlignItems(mygoui.Center).Children(func() {
			mygoui.Text(c, badge).FontSize(12).FontWeight(500)
			mygoui.Text(c, sourceFilePreviewMessage).FontSize(13).TextColor(c.Theme().TextMuted)
		})
		if language == "" || c.Preferences().HighContrast {
			mygoui.Text(c, text).Selectable().Font("monospace").FontSize(13*float32(zoom)/100).
				LineHeight(1.5).FillWidth().Padding(16).Margin(16, 0, 0, 0).Background(c.Theme().Surface).Radius(6)
			return
		}
		type sourceCodePreview struct {
			source, language string
			spans            []mygoui.Span
		}
		cache := mygoui.Local(scroll, "source file syntax", func() sourceCodePreview { return sourceCodePreview{} })
		if cache.language != language || cache.source != text {
			*cache = sourceCodePreview{source: text, language: language, spans: sourceFileCodeSpans(language, text)}
		}
		mygoui.RichText(c, cache.spans...).Selectable().Font("monospace").FontSize(13*float32(zoom)/100).
			LineHeight(1.5).FillWidth().Padding(16).Margin(16, 0, 0, 0).Background(zedCodeTheme.Background).Radius(6)
	})
}

func sourceFileCodeSpans(language, source string) []mygoui.Span {
	var spans []mygoui.Span
	add := func(text string, kind editor.TokenKind) {
		spans = append(spans, mygoui.Span{Text: text, Color: zedCodeTheme.TokenColor(kind)})
	}
	if lexer := nativeFenceTokenizer(language); lexer != nil {
		walkNativeCode(source, lexer, add)
	} else if lexer := additionalFenceLexer(language); lexer != nil {
		start := 0
		for _, token := range tokenizeAdditionalFence(lexer, source) {
			add(source[start:token.End], token.Kind)
			start = token.End
		}
	}
	if len(spans) == 0 {
		add(source, editor.TokenText)
	}
	return spans
}

const sourceFilePreviewCSS = `
main:has(> .source-file-preview) { max-width: none; padding: 20px; }
.source-file-preview {
  font: 16px/normal -apple-system, sans-serif;
  color: #333333;
  --source-file-fill: rgba(0,0,0,.03);
  --source-file-border: rgba(0,0,0,.1);
}
.source-file-preview.source-file-dark {
  color: #e0e0e0;
  --source-file-fill: rgba(255,255,255,.05);
  --source-file-border: rgba(255,255,255,.1);
}
.source-file-preview header { display: flex; align-items: center; gap: 8px; margin-bottom: 16px;
  padding-bottom: 12px; border-bottom: 1px solid var(--source-file-border); }
.source-file-badge { padding: 4px 10px; border-radius: 4px; font-size: 12px; font-weight: 500; }
.source-file-note { font-size: 13px; opacity: .7; }
.source-file-preview pre, .source-file-badge { border: 1px solid var(--source-file-border); }
.source-file-badge, html[data-preview-theme] .source-file-preview pre:not([data-code-fence]), .source-file-preview pre:not([data-code-fence]) {
  background: var(--source-file-fill);
}
.source-file-preview pre { margin: 0; padding: 16px; border-radius: 6px; overflow-x: auto;
  font: 13px/1.5 'SF Mono', Menlo, Monaco, monospace; }
html .source-file-preview pre[data-code-fence] > code { font: inherit; }
`
