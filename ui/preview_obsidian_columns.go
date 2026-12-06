package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
)

type multiColumnMarker uint8

const (
	multiColumnNone multiColumnMarker = iota
	multiColumnStart
	multiColumnBreak
	multiColumnEnd
)

func classifyMultiColumnLine(line string) multiColumnMarker {
	s := strings.ToLower(strings.TrimSpace(line))
	if !strings.HasPrefix(s, "---") {
		return multiColumnNone
	}
	rest := strings.TrimSpace(strings.TrimPrefix(s, "---"))
	switch {
	case strings.HasPrefix(rest, "start-multi-column"):
		return multiColumnStart
	case strings.HasPrefix(rest, "column-break"), strings.HasPrefix(rest, "end-column"):
		return multiColumnBreak
	case strings.HasPrefix(rest, "end-multi-column"):
		return multiColumnEnd
	default:
		return multiColumnNone
	}
}

func (m *previewMarkup) multiColumnMarkerOf(block *parser.Block) multiColumnMarker {
	if block.Kind != parser.Paragraph {
		return multiColumnNone
	}
	raw := strings.TrimSpace(m.doc.Source()[block.Start:block.End])
	if strings.ContainsRune(raw, '\n') {
		return multiColumnNone
	}
	return classifyMultiColumnLine(raw)
}

type multiColumnOptions struct {
	columns int
	border  bool
	shadow  bool
}

func parseMultiColumnSettings(source string) multiColumnOptions {
	opts := multiColumnOptions{columns: 2, border: true, shadow: false}
	for line := range strings.SplitSeq(source, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(key))
		v := strings.ToLower(strings.TrimSpace(val))
		switch k {
		case "number of columns", "columns":
			if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 6 {
				opts.columns = n
			}
		case "border":
			opts.border = v != "off" && v != "false" && v != "disabled"
		case "shadow":
			opts.shadow = v == "on" || v == "true"
		}
	}
	return opts
}

// writeMultiColumnRegion renders blocks from startIdx (at `--- start-multi-column`)
// through the matching `--- end-multi-column` block and returns the next block index.
func (m *previewMarkup) writeMultiColumnRegion(parent, startIdx int) (nextIdx int, ok bool) {
	// Locate matching end marker among siblings before emitting container HTML.
	endIdx := -1
	opts := multiColumnOptions{columns: 0, border: false, shadow: false}
	settingsIdx := -1
	columnCount := 1
	for i := m.doc.Block(startIdx).Next; i < m.doc.Block(parent).Next && i < m.doc.Len(); i = m.doc.Block(i).Next {
		blk := m.doc.Block(i)
		if blk.Parent != parent {
			break
		}
		if blk.Kind == parser.CodeBlock && blk.Fenced && strings.EqualFold(blk.Language(), "column-settings") && settingsIdx < 0 {
			settingsIdx = i
			opts = parseMultiColumnSettings(m.doc.Lines(i))
			continue
		}
		switch m.multiColumnMarkerOf(blk) {
		case multiColumnBreak:
			columnCount++
		case multiColumnEnd:
			endIdx = i
		}
		if endIdx >= 0 {
			break
		}
	}
	if endIdx < 0 {
		return 0, false
	}
	if opts.columns > columnCount {
		columnCount = opts.columns
	}
	if columnCount < 1 {
		columnCount = 1
	}
	classes := "mcm-container"
	if opts.border {
		classes += " mcm-bordered"
	}
	if opts.shadow {
		classes += " mcm-shadow"
	}
	fmt.Fprintf(&m.out, `<div class="mcm-wrapper"><div class="%s" style="--mcm-cols:%d"%s><div class="mcm-column">`,
		classes, columnCount, m.lineAttribute(m.doc.Block(startIdx)))
	var prior int
	for i := m.doc.Block(startIdx).Next; i < endIdx; i = m.doc.Block(i).Next {
		if i == settingsIdx {
			continue
		}
		blk := m.doc.Block(i)
		if m.multiColumnMarkerOf(blk) == multiColumnBreak {
			m.out.WriteString(`</div><div class="mcm-column">`)
			prior = 0
			continue
		}
		m.writeBlock(parent, i, prior)
		prior = i
	}
	m.out.WriteString(`</div></div></div>`)
	return m.doc.Block(endIdx).Next, true
}

const previewMultiColumnCSS = `
  .mcm-wrapper { container-type: inline-size; margin: 1em 0; }
  .mcm-container {
    display: grid;
    grid-template-columns: repeat(var(--mcm-cols, 2), minmax(0, 1fr));
    gap: 1.15rem;
    align-items: stretch;
  }
  .mcm-column { min-width: 0; }
  .mcm-column > :first-child { margin-top: 0; }
  .mcm-column > :last-child { margin-bottom: 0; }
  .mcm-bordered > .mcm-column {
    padding: 0.75rem 0.9rem;
    border: 1px solid color-mix(in srgb, currentColor 18%, transparent);
    border-radius: 6px;
  }
  .mcm-shadow > .mcm-column {
    box-shadow: 0 2px 8px color-mix(in srgb, currentColor 10%, transparent);
  }
  @container (max-width: 580px) {
    .mcm-container { grid-template-columns: 1fr; }
  }
  @media screen and (max-width: 600px) {
    .mcm-container { grid-template-columns: 1fr; }
  }
`
