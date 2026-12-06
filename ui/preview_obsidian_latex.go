package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"cyberwriter/internal/core/workspace"
)

var (
	preambleNewCmdRe    = regexp.MustCompile(`\\(?:re)?newcommand\*?\s*\{?(\\[A-Za-z@]+)\}?(?:\s*\[\s*\d+\s*\])?\s*\{((?:[^{}]|\{[^{}]*\})*)\}`)
	preambleDeclOpRe    = regexp.MustCompile(`\\DeclareMathOperator\*?\s*\{?(\\[A-Za-z@]+)\}?\s*\{((?:[^{}]|\{[^{}]*\})*)\}`)
	preambleUnicodeRe   = regexp.MustCompile(`\\unicode\{x([0-9A-Fa-f]+)\}`)
	validCSSClassNameRe = regexp.MustCompile(`^[A-Za-z_-][A-Za-z0-9_-]*$`)
)

// parseLatexPreamble parses Obsidian Extended MathJax (`preamble.sty`) macros
// into a KaTeX-compatible macros map, translating MathJax's `\unicode{xHHHH}`
// into Unicode text so symbols like `\oiint` render seamlessly in KaTeX.
func parseLatexPreamble(source string) map[string]string {
	macros := make(map[string]string)
	for line := range strings.SplitSeq(source, "\n") {
		// Strip LaTeX comments (unescaped %).
		for i := 0; i < len(line); i++ {
			if line[i] == '%' && (i == 0 || line[i-1] != '\\') {
				line = line[:i]
				break
			}
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		for _, m := range preambleNewCmdRe.FindAllStringSubmatch(line, -1) {
			body := translateMathJaxUnicode(m[2])
			macros[m[1]] = body
		}
		for _, m := range preambleDeclOpRe.FindAllStringSubmatch(line, -1) {
			body := `\operatorname{` + translateMathJaxUnicode(m[2]) + `}`
			macros[m[1]] = body
		}
	}
	if len(macros) == 0 {
		return nil
	}
	return macros
}

func translateMathJaxUnicode(body string) string {
	if !strings.Contains(body, `\unicode{x`) {
		return body
	}
	return preambleUnicodeRe.ReplaceAllStringFunc(body, func(match string) string {
		sub := preambleUnicodeRe.FindStringSubmatch(match)
		if len(sub) != 2 {
			return match
		}
		code, err := strconv.ParseUint(sub[1], 16, 32)
		if err != nil || !utf8.ValidRune(rune(code)) {
			return match
		}
		return `\mathop{` + string(rune(code)) + `}`
	})
}

func loadVaultMathMacros(root string) map[string]string {
	if root == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(root, "preamble.sty"))
	if err != nil || len(data) == 0 {
		return nil
	}
	return parseLatexPreamble(string(data))
}

// extractNoteCSSClasses reads Obsidian `cssclass` / `cssclasses` frontmatter
// properties so per-note styling classes can be applied to the preview root.
func extractNoteCSSClasses(source string) []string {
	prefix, raw, _ := workspace.SplitFrontmatter(source)
	if prefix == "" || raw == "" {
		return nil
	}
	if !strings.Contains(strings.ToLower(raw), "cssclass") {
		return nil
	}
	props, err := workspace.ReadProperties(source)
	if err != nil {
		return nil
	}
	var classes []string
	addToken := func(tok string) {
		for _, field := range strings.FieldsFunc(tok, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' }) {
			if validCSSClassNameRe.MatchString(field) {
				classes = append(classes, field)
			}
		}
	}
	for _, row := range props.Rows {
		k := strings.ToLower(strings.TrimSpace(row.Key))
		if k != "cssclass" && k != "cssclasses" {
			continue
		}
		if row.Kind == workspace.PropertyList {
			for _, item := range row.Items {
				addToken(item.Text)
			}
		} else {
			addToken(row.Text)
		}
	}
	return classes
}

// loadVaultObsidianSnippets reads enabled CSS snippets from
// `<vaultRoot>/.obsidian/appearance.json` and `<vaultRoot>/.obsidian/snippets/*.css`,
// adapting Obsidian's `.markdown-rendered` / `.markdown-preview-view` selectors
// so they also apply to object-N/A's preview `<main>` container.
func loadVaultObsidianSnippets(root string) string {
	if root == "" {
		return ""
	}
	obsDir := filepath.Join(root, ".obsidian")
	appBytes, err := os.ReadFile(filepath.Join(obsDir, "appearance.json"))
	if err != nil {
		return ""
	}
	var appearance struct {
		EnabledCssSnippets []string `json:"enabledCssSnippets"`
	}
	if err := json.Unmarshal(appBytes, &appearance); err != nil || len(appearance.EnabledCssSnippets) == 0 {
		return ""
	}
	var out strings.Builder
	for _, name := range appearance.EnabledCssSnippets {
		clean := filepath.Base(strings.TrimSpace(name))
		if clean == "" || clean == "." || clean == ".." {
			continue
		}
		if !strings.HasSuffix(strings.ToLower(clean), ".css") {
			clean += ".css"
		}
		data, err := os.ReadFile(filepath.Join(obsDir, "snippets", clean))
		if err != nil || !utf8.Valid(data) {
			continue
		}
		if out.Len() > 0 {
			out.WriteString("\n\n")
		}
		out.WriteString("/* obsidian snippet: ")
		out.WriteString(clean)
		out.WriteString(" */\n")
		out.WriteString(adaptObsidianSnippetCSS(string(data)))
	}
	return strings.TrimSpace(out.String())
}

func adaptObsidianSnippetCSS(css string) string {
	r := strings.NewReplacer(
		".markdown-rendered", "main",
		".markdown-preview-view", "main",
		".markdown-preview-sizer", "main",
	)
	return r.Replace(css)
}

const previewFloatingTOCCSS = `
  .cw-floating-toc {
    position: fixed;
    top: 50%;
    right: 10px;
    transform: translateY(-50%);
    z-index: 40;
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    pointer-events: auto;
  }
  .cw-floating-toc-bars {
    appearance: none; background: transparent; border: none;
    display: flex; flex-direction: column; align-items: flex-end; gap: 6px;
    padding: 8px 6px; cursor: pointer; border-radius: 6px; color: inherit;
  }
  .cw-floating-toc-bars:focus-visible { outline: 2px solid var(--doc-link, #2563eb); outline-offset: 2px; }
  .cw-floating-toc-bar {
    height: 2px; border-radius: 2px;
    background: color-mix(in srgb, currentColor 48%, transparent);
    transition: background .15s ease, width .15s ease;
  }
  .cw-floating-toc-bar.is-active {
    background: var(--doc-link, #2563eb);
  }
  .cw-floating-toc-panel {
    position: absolute;
    right: 0;
    top: 50%;
    transform: translateY(-50%);
    min-width: 190px;
    max-width: 280px;
    max-height: 62vh;
    overflow-y: auto;
    padding: 8px 10px;
    border-radius: 8px;
    background: var(--doc-background, Canvas);
    border: 1px solid color-mix(in srgb, currentColor 16%, transparent);
    box-shadow: 0 6px 20px rgba(0,0,0,.18);
    opacity: 0;
    pointer-events: none;
    transition: opacity .15s ease;
  }
  .cw-floating-toc:hover .cw-floating-toc-panel,
  .cw-floating-toc:focus-within .cw-floating-toc-panel {
    opacity: 1;
    pointer-events: auto;
  }
  .cw-floating-toc-link {
    display: block;
    padding: 3px 6px;
    border-radius: 4px;
    font-size: 12px;
    line-height: 1.35;
    color: var(--doc-quote-text, GrayText);
    text-decoration: none;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .cw-floating-toc-link:hover {
    color: var(--doc-text, CanvasText);
    background: color-mix(in srgb, currentColor 8%, transparent);
  }
  .cw-floating-toc-link.is-active {
    color: var(--doc-link, #2563eb);
    font-weight: 600;
  }
  @media print, (max-width: 520px) { .cw-floating-toc { display: none !important; } }
`

const previewFloatingTOCJS = `
  let floatingTOCElement = null;
  let floatingTOCHeadings = [];
  let floatingTOCRAF = 0;

  function updateFloatingTOC(preview) {
    const headings = Array.from(preview.querySelectorAll("h1[id],h2[id],h3[id],h4[id],h5[id],h6[id]"))
      .filter(h => !h.closest("[hidden]"));
    floatingTOCHeadings = headings;
    if (headings.length < 2) {
      if (floatingTOCElement) { floatingTOCElement.remove(); floatingTOCElement = null; }
      return;
    }
    if (!floatingTOCElement) {
      floatingTOCElement = document.createElement("nav");
      floatingTOCElement.className = "cw-floating-toc";
      floatingTOCElement.setAttribute("aria-label", "Table of Contents");
      floatingTOCElement.addEventListener("keydown", e => {
        if (e.key === "Escape") {
          floatingTOCElement.querySelector(".cw-floating-toc-bars")?.focus();
        }
      });
      document.body.appendChild(floatingTOCElement);
    }
    const minLevel = Math.min(...headings.map(h => Number(h.localName.slice(1))));
    const bars = document.createElement("button");
    bars.type = "button";
    bars.className = "cw-floating-toc-bars";
    bars.setAttribute("aria-label", "Table of Contents");
    const panel = document.createElement("div");
    panel.className = "cw-floating-toc-panel";
    headings.forEach((h, i) => {
      const depth = Math.max(0, Number(h.localName.slice(1)) - minLevel);
      const bar = document.createElement("span");
      bar.className = "cw-floating-toc-bar";
      bar.style.width = Math.max(8, 22 - depth * 4) + "px";
      bar.dataset.tocIndex = String(i);
      bars.appendChild(bar);
      const a = document.createElement("a");
      a.className = "cw-floating-toc-link";
      a.href = "#" + encodeURIComponent(h.id);
      a.textContent = h.textContent.trim();
      a.style.paddingLeft = (6 + depth * 11) + "px";
      a.dataset.tocIndex = String(i);
      panel.appendChild(a);
    });
    floatingTOCElement.replaceChildren(bars, panel);
    highlightActiveFloatingTOC();
  }

  function highlightActiveFloatingTOC() {
    if (!floatingTOCElement || floatingTOCHeadings.length === 0) return;
    let active = 0;
    const threshold = 90;
    for (let i = 0; i < floatingTOCHeadings.length; i++) {
      if (floatingTOCHeadings[i].getBoundingClientRect().top <= threshold) active = i;
      else break;
    }
    for (const el of floatingTOCElement.querySelectorAll("[data-toc-index]")) {
      el.classList.toggle("is-active", Number(el.dataset.tocIndex) === active);
    }
  }

  window.addEventListener("scroll", () => {
    if (!floatingTOCElement || floatingTOCRAF) return;
    floatingTOCRAF = requestAnimationFrame(() => {
      floatingTOCRAF = 0;
      highlightActiveFloatingTOC();
    });
  }, { passive: true });
`
