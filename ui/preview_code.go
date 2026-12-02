package ui

import (
	"encoding/hex"
	"fmt"
	"html"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const (
	previewCodeCopyScheme   = "cyberwriter-copy-code:"
	previewCodeCopiedEvent  = "cyberwriter:code-copied"
	previewCodeCompactLines = 20
)

var previewCodeCopied = mygo.NewEvent[string](previewCodeCopiedEvent)

type previewCodeCopies struct {
	revision uint64
	blocks   []string
}

func (c *previewCodeCopies) register(code string) string {
	c.blocks = append(c.blocks, code)
	return fmt.Sprintf("%s//block/%d/%d", previewCodeCopyScheme, c.revision, len(c.blocks))
}

func (c previewCodeCopies) codeForURL(raw string) (string, bool) {
	prefix := fmt.Sprintf("%s//block/%d/", previewCodeCopyScheme, c.revision)
	suffix, ok := strings.CutPrefix(raw, prefix)
	if !ok {
		return "", false
	}
	index, err := strconv.Atoi(suffix)
	if err != nil || index < 1 || index > len(c.blocks) || strconv.Itoa(index) != suffix {
		return "", false
	}
	return c.blocks[index-1], true
}

func (p *workspacePreview) handleCodeCopyNavigation(app *workspaceWindow, view *previewViewport, target string) bool {
	if !strings.HasPrefix(target, previewCodeCopyScheme) {
		return false
	}
	app.win.Update(func() {
		if p.view != view || view.IsDestroyed() || !p.ready || app.previewDocumentType() != documentMarkdown ||
			p.tab != app.workspaceTab || p.draft != app.draft || p.path != app.document.Path {
			return
		}
		if code, ok := p.codeCopies.codeForURL(target); ok {
			if err := mygo.Clipboard.Write(transfer.TextData(code)); err == nil {
				_ = previewCodeCopied.EmitPage(view.Page(), target)
			}
		}
	})
	return true
}

func previewCodeColor(color mygoui.Color) string {
	var encoded [9]byte
	return string(appendPreviewCodeColor(encoded[:0], color))
}

func appendPreviewCodeColor(dst []byte, color mygoui.Color) []byte {
	rgba := [...]byte{color.R, color.G, color.B, color.A}
	dst = append(dst, '#')
	if color.A == 255 {
		return hex.AppendEncode(dst, rgba[:3])
	}
	return hex.AppendEncode(dst, rgba[:])
}

var darkNativeDocumentCode = func() *editor.Theme {
	palette := *sourceThemeForID("night-owl").palette
	palette.Tokens[editor.TokenProperty].Color = mygoui.Hex("#a9c7ff")
	changes := sourceThemeForID("github-dark").palette
	palette.Tokens[editor.TokenInserted].Color = changes.TokenColor(editor.TokenInserted)
	palette.Tokens[editor.TokenDeleted].Color = changes.TokenColor(editor.TokenDeleted)
	return &palette
}()

var lightNativeDocumentCode = func() *editor.Theme {
	palette := *sourceThemeForID("atom-one-light").palette
	palette.Tokens[editor.TokenAttribute].Color = mygoui.Hex("#7d3d5a")
	palette.Tokens[editor.TokenProperty].Color = mygoui.Hex("#235a96")
	return &palette
}()

func nativeDocumentCodeTheme(dark bool) *editor.Theme {
	if dark {
		return darkNativeDocumentCode
	}
	return lightNativeDocumentCode
}

func walkNativeCode(source string, lexer editor.Tokenizer, visit func(string, editor.TokenKind)) {
	var tokens []editor.Token
	var state uint64
	for {
		line, rest, hasNewline := strings.Cut(source, "\n")
		tokens, state = lexer.Tokenize(line, state, tokens[:0])
		start := 0
		for _, token := range tokens {
			if token.End > start {
				visit(line[start:token.End], token.Kind)
			}
			start = token.End
		}
		if start < len(line) {
			visit(line[start:], editor.TokenText)
		}
		if !hasNewline {
			return
		}
		visit("\n", editor.TokenText)
		source = rest
	}
}

// Only ordinary rendered code sets these variables. Shared document code
// colors also serve inline code, quotations and diagram containers.
func (m *previewMarkup) openCodePre(anchor string) {
	m.out.WriteString("<pre")
	m.out.WriteString(anchor)
	if m.codeTheme != nil {
		m.out.WriteString(` data-code-fence style="--fence-text:`)
		m.out.WriteString(previewCodeColor(m.codeTheme.Text))
		if bg := m.codeTheme.Background; bg.A != 0 {
			m.out.WriteString(";--fence-background:")
			m.out.WriteString(previewCodeColor(bg))
		}
		m.out.WriteByte('"')
	}
	m.out.WriteByte('>')
}

func (m *previewMarkup) writeFencedCode(language, anchor, source string, lines int) {
	compact := m.codeCopies != nil && lines > previewCodeCompactLines
	interactive := m.codeCopies != nil && (language != "" || compact)
	if interactive {
		tag := html.EscapeString(language)
		m.out.WriteString(`<div class="preview-code-block"`)
		if compact {
			fmt.Fprintf(&m.out, ` data-compact-code="%s"`, tag)
			anchor += ` tabindex="0" role="region" aria-label="Code"`
		}
		m.out.WriteString(`><div class="preview-code-header">`)
		if compact {
			m.out.WriteString(`<button type="button" class="preview-code-toggle" aria-expanded="false">Expand code</button>`)
		}
		caption, label := "Copy", "Copy code"
		if language != "" {
			caption, label = tag, "Copy "+tag+" code"
		}
		fmt.Fprintf(&m.out, `<a class="preview-code-copy" href="%s" aria-label="%s" title="Copy code"><span aria-live="polite">%s</span></a></div>`,
			m.codeCopies.register(source), label, caption)
	}
	if m.codeCopies != nil && lines > 0 {
		// Draw all numbers as one decoration so copying and searching code
		// still use its literal text and the block has only one source anchor.
		var numbered strings.Builder
		numbered.Grow(len(anchor) + len(` data-code-lines=""`) + lines*(len(strconv.Itoa(lines))+1))
		numbered.WriteString(anchor)
		numbered.WriteString(` data-code-lines="`)
		var digits [20]byte
		for i := range lines {
			if i > 0 {
				numbered.WriteByte('\n')
			}
			numbered.Write(strconv.AppendInt(digits[:0], int64(i+1), 10))
		}
		numbered.WriteByte('"')
		anchor = numbered.String()
	}
	if m.codeTheme == nil || !m.writeLiveHighlightedFence(language, anchor, source) {
		if hasBoxDrawingRows(source) {
			anchor += " data-code-tree"
		}
		m.openCodePre(anchor)
		fmt.Fprintf(&m.out, "<code>%s</code></pre>", html.EscapeString(source))
	}
	if interactive && m.highlightedFence == nil {
		m.out.WriteString("</div>")
	}
}

// Adjacent rows that begin with Unicode box drawing characters can share
// strokes. An isolated symbol in prose keeps the ordinary code spacing.
func hasBoxDrawingRows(source string) bool {
	var previous bool
	for line := range strings.SplitSeq(source, "\n") {
		first, _ := utf8.DecodeRuneInString(strings.TrimLeft(line, " \t"))
		drawing := first >= '\u2500' && first <= '\u257f'
		if drawing && previous {
			return true
		}
		previous = drawing
	}
	return false
}

const previewCodeCSS = `
  .preview-code-block {
    background: var(--doc-code-background, rgba(127,127,127,.14));
    border-radius: 8px;
    margin: 1em 0;
  }
  .preview-code-header { display: flex; justify-content: flex-end; gap: 6px; padding: 6px 9px 0; }
  .preview-code-block > pre { background: transparent; margin: 0; padding-top: 4px; }
  .preview-code-copy, .preview-code-toggle {
    box-sizing: border-box;
    max-width: 100%;
    min-height: 22px;
    text-overflow: ellipsis;
    overflow: hidden;
    white-space: nowrap;
    padding: 2px 7px;
    border-radius: 5px;
    font: 0.8rem/18px ui-monospace, monospace;
    color: var(--doc-text, CanvasText);
    background: color-mix(in srgb, currentColor 9%, transparent);
    text-decoration: none;
    user-select: none;
  }
  .preview-code-toggle { border: 0; min-height: 24px; cursor: pointer; }
  .preview-code-copy:hover, .preview-code-toggle:hover { background: color-mix(in srgb, currentColor 16%, transparent); }
  .preview-code-copy:focus-visible, .preview-code-toggle:focus-visible { outline: 2px solid currentColor; outline-offset: 2px; }
  .preview-code-block > pre[tabindex]:focus-visible { outline: 2px solid currentColor; outline-offset: -2px; }
  @media screen {
    pre[data-code-lines] {
      display: grid;
      grid-template-columns: max-content minmax(max-content, 1fr);
      column-gap: .85em;
      align-items: start;
    }
    pre[data-code-lines]::before {
      content: attr(data-code-lines);
      content: attr(data-code-lines) / "";
      white-space: pre;
      text-align: end;
      font: .9em ui-monospace, monospace;
      font-variant-numeric: tabular-nums;
      color: var(--doc-quote-text, GrayText);
      user-select: none;
      pointer-events: none;
    }
    html[data-preview-theme] pre[data-code-lines]::before {
      font-family: var(--doc-code-font);
      font-size: .85em;
    }
    html pre[data-code-lines][data-code-tree]::before { font-size: inherit; }
    pre[data-code-lines] > code, pre[data-code-lines]::before {
      line-height: inherit;
      line-height: 1lh;
    }
    .preview-code-block[data-compact-code]:not([data-code-expanded]) > pre {
      max-height: 22em;
      max-height: calc(16lh + 20px);
      overflow: auto;
    }
  }
  @media print {
    .preview-code-header { display: none; }
    .preview-code-block > pre { overflow: visible; white-space: pre-wrap; }
  }
`

const renderedCodeCSS = `
  html pre[data-code-fence] {
    background: var(--fence-background, var(--doc-code-background, #f4f4f5));
  }
  html pre[data-code-fence] > code {
    color: var(--fence-text, var(--doc-code-text, CanvasText));
    background: transparent;
  }
  html pre[data-code-tree] {
    font-size: .85em;
    line-height: 1.2;
  }
  html pre[data-code-tree] > code {
    display: block;
    font-size: inherit;
    line-height: inherit;
    letter-spacing: normal;
  }
`

const previewCodeScript = `
  const previewCompactCode = ".preview-code-block[data-compact-code]";

  function setPreviewCodeExpanded(block, toggle, expanded) {
    block.toggleAttribute("data-code-expanded", expanded);
    toggle.setAttribute("aria-expanded", String(expanded));
    toggle.textContent = expanded ? "Collapse code" : "Expand code";
  }

  document.addEventListener("click", event => {
    const toggle = event.target.closest?.(".preview-code-toggle");
    const block = toggle?.closest(previewCompactCode);
    if (!block) return;
    setPreviewCodeExpanded(block, toggle, !block.hasAttribute("data-code-expanded"));
    releasePreviewSourceScroll();
  });

  function previewCompactCodeKey(block) {
    const code = block.querySelector(":scope > pre > code");
    return code ? block.dataset.compactCode + "\0" + code.textContent : null;
  }

  function rememberPreviewCode(preview, html) {
    if (!html.includes(" data-compact-code=") || !preview.querySelector(previewCompactCode + "[data-code-expanded]")) return null;
    const groups = new Map();
    let budget = maxPreviewPatchLength;
    for (const block of preview.querySelectorAll(previewCompactCode)) {
      const key = previewCompactCodeKey(block);
      if (key === null) continue;
      budget -= key.length;
      if (budget < 0) return null;
      if (!groups.has(key)) groups.set(key, {states: [], next: 0});
      // Match repeated copies of the same fence in their document order.
      groups.get(key).states.push(block.hasAttribute("data-code-expanded"));
    }
    return groups;
  }

  function restorePreviewCode(preview, groups) {
    if (!groups) return;
    for (const block of preview.querySelectorAll(previewCompactCode)) {
      const group = groups.get(previewCompactCodeKey(block));
      if (!group || !group.states[group.next++]) continue;
      const toggle = block.querySelector(":scope > .preview-code-header > .preview-code-toggle");
      if (toggle) setPreviewCodeExpanded(block, toggle, true);
    }
  }

  const copyLabels = new WeakMap();
  window.mygo.on("` + previewCodeCopiedEvent + `", target => {
    const link = Array.from(document.querySelectorAll(".preview-code-copy"))
      .find(node => node.getAttribute("href") === target);
    const label = link?.querySelector("span");
    if (!label) return;
    const prior = copyLabels.get(label);
    const language = prior?.language ?? label.textContent;
    if (prior) clearTimeout(prior.timer);
    label.textContent = "Copied";
    const timer = setTimeout(() => {
      label.textContent = language;
      copyLabels.delete(label);
    }, 1400);
    copyLabels.set(label, {language, timer});
  });
`
