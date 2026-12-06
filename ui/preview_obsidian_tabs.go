package ui

import (
	"fmt"
	"html"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
)

type minimalTabPane struct {
	label    string
	markdown string
}

// parseMinimalTabs mirrors Obsidian's minimal-tabs plugin parser:
// top-level `tab: <Label>` lines split panes while ignoring lines inside nested fences.
func parseMinimalTabs(source string) []minimalTabPane {
	var tabs []minimalTabPane
	var current *minimalTabPane
	var fenceChar byte
	fenceLen := 0

	for line := range strings.SplitSeq(source, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		indent := len(line) - len(trimmed)
		if fenceChar == 0 && indent <= 3 && len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			mark := trimmed[0]
			n := 0
			for n < len(trimmed) && trimmed[n] == mark {
				n++
			}
			if n >= 3 {
				fenceChar, fenceLen = mark, n
				if current != nil {
					current.markdown += line + "\n"
				}
				continue
			}
		} else if fenceChar != 0 {
			if indent <= 3 && len(trimmed) >= fenceLen && trimmed[0] == fenceChar {
				n := 0
				for n < len(trimmed) && trimmed[n] == fenceChar {
					n++
				}
				if n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
					fenceChar, fenceLen = 0, 0
				}
			}
			if current != nil {
				current.markdown += line + "\n"
			}
			continue
		}

		s := strings.TrimSpace(line)
		if len(s) >= 4 && strings.EqualFold(s[:4], "tab:") {
			label := strings.TrimSpace(s[4:])
			if current != nil && current.label != "" {
				tabs = append(tabs, *current)
			}
			current = &minimalTabPane{label: label}
		} else if current != nil {
			current.markdown += line + "\n"
		}
	}
	if current != nil && current.label != "" {
		tabs = append(tabs, *current)
	}
	return tabs
}

func (m *previewMarkup) writeMinimalTabsBlock(source, anchor string) bool {
	tabs := parseMinimalTabs(source)
	if len(tabs) == 0 {
		return false
	}
	groupID := fmt.Sprintf("cw-tabs-%d", m.out.Len())
	m.out.WriteString(`<div class="minimal-tabs"`)
	m.out.WriteString(anchor)
	m.out.WriteString(`><div class="minimal-tabs-nav" role="tablist">`)
	for i, tab := range tabs {
		active := ""
		selected := "false"
		tabindex := "-1"
		if i == 0 {
			active = " is-active"
			selected = "true"
			tabindex = "0"
		}
		fmt.Fprintf(&m.out, `<button type="button" id="%s-btn-%d" class="minimal-tabs-item%s" role="tab" tabindex="%s" aria-selected="%s" aria-controls="%s-pane-%d" data-tab-index="%d">%s</button>`,
			groupID, i, active, tabindex, selected, groupID, i, i, html.EscapeString(tab.label))
	}
	m.out.WriteString(`</div>`)
	for i, tab := range tabs {
		hidden := ""
		if i > 0 && m.standalone == htmlInApp {
			hidden = " hidden"
		}
		fmt.Fprintf(&m.out, `<div id="%s-pane-%d" class="minimal-tabs-pane" role="tabpanel" aria-labelledby="%s-btn-%d" data-tab-index="%d"%s>`, groupID, i, groupID, i, i, hidden)
		sub := previewMarkup{
			doc:                parser.New(livePreviewExtensions),
			resources:          m.resources,
			relative:           m.relative,
			embedded:           true,
			embedParent:        m,
			charts:             m.charts,
			figures:            m.figures,
			standalone:         m.standalone,
			preserveSoftBreaks: m.preserveSoftBreaks,
			codeTheme:          m.codeTheme,
			codeCopies:         m.codeCopies,
			calloutStyles:      m.calloutStyles,
			fenceHighlights:    m.fenceHighlights,
		}
		body, _ := sub.render(tab.markdown, "", false)
		m.out.WriteString(body)
		m.out.WriteString(`</div>`)
	}
	m.out.WriteString(`</div>`)
	return true
}

const previewMinimalTabsCSS = `
  .minimal-tabs { margin: 1em 0; }
  .minimal-tabs-nav {
    display: flex; flex-wrap: wrap; align-items: baseline; gap: 2px;
    border-bottom: 1px solid color-mix(in srgb, currentColor 14%, transparent);
    margin-bottom: 6px;
  }
  .minimal-tabs-item {
    appearance: none; background: none; border: none; border-bottom: 2px solid transparent;
    border-radius: 0; margin: 0; padding: 3px 11px 5px; font: inherit; font-size: .88em;
    color: var(--doc-quote-text, GrayText); cursor: pointer; white-space: nowrap;
  }
  .minimal-tabs-item:hover { color: var(--doc-text, CanvasText); }
  .minimal-tabs-item:focus-visible { outline: 2px solid var(--doc-link, LinkText); outline-offset: -2px; border-radius: 3px; }
  .minimal-tabs-item.is-active {
    color: var(--doc-link, LinkText); border-bottom-color: var(--doc-link, LinkText); font-weight: 600;
  }
  .minimal-tabs-pane[hidden] { display: none !important; }
  .minimal-tabs-pane > .preview-code-block { margin: 4px 0 0; }
  .minimal-tabs-pane pre { padding: 10px 12px; overflow-x: auto; scrollbar-width: thin; }
  @media print { .minimal-tabs-pane[hidden] { display: block !important; } }
`

const previewMinimalTabsJS = `
  function activateMinimalTab(container, idx, moveFocus) {
    for (const item of container.querySelectorAll(":scope > .minimal-tabs-nav > .minimal-tabs-item")) {
      const active = item.getAttribute("data-tab-index") === idx;
      item.classList.toggle("is-active", active);
      item.setAttribute("aria-selected", String(active));
      item.setAttribute("tabindex", active ? "0" : "-1");
      if (active && moveFocus) item.focus();
    }
    for (const pane of container.querySelectorAll(":scope > .minimal-tabs-pane")) {
      pane.hidden = pane.getAttribute("data-tab-index") !== idx;
    }
  }
  document.addEventListener("click", event => {
    const btn = event.target?.closest?.(".minimal-tabs-item");
    if (!btn) return;
    const container = btn.closest(".minimal-tabs");
    if (container) activateMinimalTab(container, btn.getAttribute("data-tab-index"), false);
  });
  document.addEventListener("keydown", event => {
    const btn = event.target?.closest?.(".minimal-tabs-item");
    if (!btn || (event.key !== "ArrowLeft" && event.key !== "ArrowRight")) return;
    const container = btn.closest(".minimal-tabs");
    if (!container) return;
    const items = Array.from(container.querySelectorAll(":scope > .minimal-tabs-nav > .minimal-tabs-item"));
    const cur = items.indexOf(btn);
    if (cur < 0 || items.length < 2) return;
    event.preventDefault();
    const next = items[(cur + (event.key === "ArrowRight" ? 1 : items.length - 1)) % items.length];
    activateMinimalTab(container, next.getAttribute("data-tab-index"), true);
  });
`
