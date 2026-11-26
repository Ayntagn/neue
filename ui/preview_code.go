package ui

import (
	"fmt"
	"html"
	"strconv"
	"strings"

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

var darkPreviewCodeTheme = func() *editor.Theme {
	palette := *sourceThemeForID("night-owl").palette
	// Night Owl uses the same cyan for CSS selectors and properties.
	palette.Tokens[editor.TokenProperty].Color = mygoui.Hex("#a9c7ff")
	// Night Owl assigns the same grey to both change kinds.
	changes := sourceThemeForID("github-dark").palette
	palette.Tokens[editor.TokenInserted].Color = changes.TokenColor(editor.TokenInserted)
	palette.Tokens[editor.TokenDeleted].Color = changes.TokenColor(editor.TokenDeleted)
	return &palette
}()

var lightPreviewCodeTheme = func() *editor.Theme {
	palette := *sourceThemeForID("atom-one-light").palette
	// Separate markup attributes from quoted values and property names from numbers.
	palette.Tokens[editor.TokenAttribute].Color = mygoui.Hex("#7d3d5a")
	palette.Tokens[editor.TokenProperty].Color = mygoui.Hex("#235a96")
	return &palette
}()

func previewCodeTheme(dark bool) *editor.Theme {
	if dark {
		return darkPreviewCodeTheme
	}
	return lightPreviewCodeTheme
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
	if m.codeTheme == nil || !m.writeLiveHighlightedFence(language, anchor, source) {
		fmt.Fprintf(&m.out, "<pre%s><code>%s</code></pre>", anchor, html.EscapeString(source))
	}
	if interactive {
		m.out.WriteString("</div>")
	}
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
