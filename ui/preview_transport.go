package ui

import (
	"crypto/sha256"
	"strconv"
	"strings"
)

const (
	previewResyncScheme      = "cyberwriter-preview-resync://frame/"
	previewSourceLine        = ` data-source-line="`
	previewCopyPrefix        = `<a class="preview-code-copy" href="cyberwriter-copy-code://block/`
	minPreviewTransportBytes = 64 << 10
	maxPreviewTransportBytes = 8 << 20
)

func previewTransportResyncURL(document uint64) string {
	return previewResyncScheme + strconv.FormatUint(document, 10)
}

func sha256String(s string) [sha256.Size]byte {
	if len(s) <= 1024 {
		var buf [1024]byte
		n := copy(buf[:], s)
		return sha256.Sum256(buf[:n])
	}
	h := sha256.New()
	var buf [1024]byte
	for len(s) > 0 {
		n := copy(buf[:], s)
		_, _ = h.Write(buf[:n])
		s = s[n:]
	}
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return sum
}

func stripPreviewCopyAddresses(markup string) (string, int) {
	first := strings.Index(markup, previewCopyPrefix)
	if first < 0 {
		return markup, 0
	}
	var out strings.Builder
	out.Grow(len(markup))
	written, count := 0, 0
	for pos := first; pos >= 0; {
		numStart := pos + len(previewCopyPrefix)
		i := numStart
		for i < len(markup) && markup[i] >= '0' && markup[i] <= '9' {
			i++
		}
		if i > numStart && i < len(markup) && markup[i] == '/' {
			j := i + 1
			for j < len(markup) && markup[j] >= '0' && markup[j] <= '9' {
				j++
			}
			if j > i+1 && j < len(markup) && markup[j] == '"' {
				out.WriteString(markup[written:numStart])
				out.WriteByte('"')
				written = j + 1
				count++
				next := strings.Index(markup[written:], previewCopyPrefix)
				if next < 0 {
					break
				}
				pos = written + next
				continue
			}
		}
		next := strings.Index(markup[numStart:], previewCopyPrefix)
		if next < 0 {
			break
		}
		pos = numStart + next
	}
	if count == 0 {
		return markup, 0
	}
	out.WriteString(markup[written:])
	return out.String(), count
}

// Each block represents exactly one top-level node. Rendering code supplies
// nil for documents whose content could cross the block boundaries.
type previewTransportBlock struct {
	previewBlockRevision
	html         string
	renderedLine int
	copies       int
	fence        *previewHighlightedFence
}

// A highlighted fence can share its body across frames. The small HTML prefix
// still contains this frame's source anchor, line numbers and clipboard link.
type previewHighlightedFence struct {
	cacheKey previewFenceKey
	tail     string
	key      [sha256.Size]byte
}

// Keep only the previous block fingerprints and line numbers after sending a
// frame. Highlighted HTML can be much larger than the source note.
type previewBlockRevision struct {
	key  [sha256.Size]byte
	line int
}

func makePreviewTransportBlock(html string) previewTransportBlock {
	block := previewTransportBlock{html: html}
	key := rewritePreviewSourceLines(html, func(line int) int {
		if block.line == 0 {
			block.line = line
		}
		return line - block.line
	})
	block.renderedLine = block.line
	if strings.Contains(key, previewCodeCopyScheme) {
		key, block.copies = stripPreviewCopyAddresses(key)
	}
	block.key = sha256String(key)
	return block
}

func (block *previewTransportBlock) attachFence(fence *previewHighlightedFence) {
	if fence == nil {
		return
	}
	block.fence = fence
	var normalized [sha256.Size * 2]byte
	copy(normalized[:sha256.Size], block.key[:])
	copy(normalized[sha256.Size:], fence.key[:])
	block.key = sha256.Sum256(normalized[:])
}

// withLine relocates an unchanged block. Only a full or inserted block
// needs its serialized HTML rewritten; retained nodes get an offset in JS.
func (block previewTransportBlock) withLine(line int) previewTransportBlock {
	if block.renderedLine != 0 {
		block.line = line
	}
	return block
}

func (block previewTransportBlock) markup() string {
	if block.fence == nil && block.renderedLine == block.line {
		return block.html
	}
	var out strings.Builder
	out.Grow(block.size())
	block.writeMarkup(&out)
	return out.String()
}

func (block previewTransportBlock) size() int {
	size := len(block.html)
	if block.fence != nil {
		size += len(block.fence.tail)
		if block.copies > 0 {
			size += len("</div>")
		}
	}
	return size
}

func (block previewTransportBlock) writeMarkup(out *strings.Builder) {
	head := block.html
	if block.renderedLine != block.line {
		delta := block.line - block.renderedLine
		head = rewritePreviewSourceLines(head, func(line int) int { return line + delta })
	}
	out.WriteString(head)
	if block.fence != nil {
		out.WriteString(block.fence.tail)
		if block.copies > 0 {
			out.WriteString("</div>")
		}
	}
}

func rewritePreviewSourceLines(markup string, change func(int) int) string {
	var out strings.Builder
	start, written := 0, 0
	for {
		from := strings.Index(markup[start:], previewSourceLine)
		if from < 0 {
			break
		}
		from += start + len(previewSourceLine)
		end := strings.IndexByte(markup[from:], '"')
		if end < 0 {
			break
		}
		end += from
		start = end + 1
		line, err := strconv.Atoi(markup[from:end])
		if err != nil || line <= 0 {
			continue
		}
		out.WriteString(markup[written:from])
		out.WriteString(strconv.Itoa(change(line)))
		written = end
	}
	if written == 0 {
		return markup
	}
	out.WriteString(markup[written:])
	return out.String()
}

type previewLineShift struct {
	Start int `json:"start"`
	Count int `json:"count"`
	Delta int `json:"delta"`
}

type previewBodyPatch struct {
	BaseRevision uint64             `json:"baseRevision"`
	Before       int                `json:"before"`
	Start        int                `json:"start"`
	Delete       int                `json:"delete"`
	Insert       int                `json:"insert"`
	HTML         string             `json:"html,omitempty"`
	Shifts       []previewLineShift `json:"shifts,omitempty"`
	Copies       int                `json:"copies,omitempty"`
}

type previewTransport struct {
	document, revision uint64
	blocks             []previewBlockRevision
}

func previewTransportEligible(blocks []previewTransportBlock) bool {
	size := 0
	for _, block := range blocks {
		if block.html == "" {
			return false
		}
		size += block.size()
		if size > maxPreviewTransportBytes {
			return false
		}
	}
	return size >= minPreviewTransportBytes
}

func (s *previewTransport) commit(document, revision uint64, blocks []previewTransportBlock) {
	if !previewTransportEligible(blocks) {
		*s = previewTransport{}
		return
	}
	s.document, s.revision = document, revision
	s.blocks = s.blocks[:0]
	for _, block := range blocks {
		s.blocks = append(s.blocks, block.previewBlockRevision)
	}
}

func (s previewTransport) patch(document, revision uint64, blocks []previewTransportBlock) *previewBodyPatch {
	if s.revision == 0 || revision <= s.revision || document != s.document || !previewTransportEligible(blocks) {
		return nil
	}
	first, oldEnd, newEnd := 0, len(s.blocks), len(blocks)
	for first < oldEnd && first < newEnd && s.blocks[first].key == blocks[first].key {
		first++
	}
	for first < oldEnd && first < newEnd && s.blocks[oldEnd-1].key == blocks[newEnd-1].key {
		oldEnd--
		newEnd--
	}
	if first == 0 && oldEnd == len(s.blocks) {
		return nil // every block would be removed anyway
	}
	patch := &previewBodyPatch{BaseRevision: s.revision, Before: len(s.blocks), Start: first,
		Delete: oldEnd - first, Insert: newEnd - first}
	for index, block := range blocks {
		patch.Copies += block.copies
		switch {
		case index < first:
			patch.addLineShift(index, block.line-s.blocks[index].line)
		case index >= newEnd:
			oldIndex := index - newEnd + oldEnd
			patch.addLineShift(oldIndex, block.line-s.blocks[oldIndex].line)
		}
	}
	var html strings.Builder
	for _, block := range blocks[first:newEnd] {
		block.writeMarkup(&html)
	}
	patch.HTML = html.String()
	return patch
}

func (p *previewBodyPatch) addLineShift(index, delta int) {
	if delta == 0 {
		return
	}
	if count := len(p.Shifts); count > 0 {
		previous := &p.Shifts[count-1]
		if previous.Start+previous.Count == index && previous.Delta == delta {
			previous.Count++
			return
		}
	}
	p.Shifts = append(p.Shifts, previewLineShift{Start: index, Count: 1, Delta: delta})
}
