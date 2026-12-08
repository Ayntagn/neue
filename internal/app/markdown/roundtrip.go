package markdown

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// ParsedDoc is the result of ParseDocument: a validated Incipit Snapshot paired
// with a SourceMap for lossless round-trip serialization.
type ParsedDoc struct {
	Snapshot  *doc.Snapshot
	SourceMap *SourceMap
}

// SourceMap records the original formatting and per-block raw byte spans of a
// parsed Markdown file so untouched blocks serialize back byte-for-byte.
type SourceMap struct {
	HasBOM          bool
	LineEnding      string // "\n" or "\r\n"
	TrailingNewline bool
	LeadingPrefix   []byte
	TrailingSuffix  []byte
	FrontmatterRaw  []byte
	WasEmpty        bool
	Blocks          []SourceBlock
	Groups          []SourceGroup
}

// SourceGroup links a single top-level source segment that projected into
// multiple consecutive document nodes (such as adjacent standalone images)
// back to its exact original raw bytes.
type SourceGroup struct {
	BlockStart int
	BlockCount int
	RawBytes   []byte
	AfterSep   []byte
}

// SourceBlock links a parsed top-level block to its exact original raw bytes
// and semantic hash.
type SourceBlock struct {
	NodeID       doc.ID
	Kind         doc.Kind
	RawBytes     []byte
	SemanticHash [32]byte
	AfterSep     []byte

	// Inline HTML preservation metadata for splicing unsupported inline tags
	// back when the containing block is edited.
	OrigSerialized string
	InlineHTML     []InlineHTMLAnchor

	// Disclosure metadata enables minimal open-attribute patching when only the
	// disclosure's open state changed.
	DisclosureBodyHash [32]byte
	DisclosureSummary  string
	DisclosureRawAttrs string
	DisclosureRawSum   string
	DisclosureOpen     bool
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// ParseDocument parses a local Markdown file into an Incipit *doc.Snapshot
// alongside a SourceMap capturing line endings, frontmatter, and per-block
// raw byte spans for lossless round-trip saving.
func ParseDocument(raw []byte) (*ParsedDoc, error) {
	return ParseDocumentWith(raw, Options{})
}

// ParseDocumentWith parses a local Markdown file with custom Options.
func ParseDocumentWith(raw []byte, opt Options) (*ParsedDoc, error) {
	opt.PreserveLinks = true
	opt.PreserveRichImages = true

	sm := &SourceMap{
		LineEnding: "\n",
	}
	body := raw
	if bytes.HasPrefix(body, utf8BOM) {
		sm.HasBOM = true
		body = body[len(utf8BOM):]
	}
	if len(body) > 0 && body[len(body)-1] == '\n' {
		sm.TrailingNewline = true
	}

	lines, eol := splitRawLines(body)
	sm.LineEnding = eol
	segs := segmentTopLevel(lines)
	refs := collectRefDefs(lines, segs)

	marks := doc.NewInterner()
	schema := profile.Schema()

	type pendingBlock struct {
		node           *doc.Node
		rawBytes       []byte
		afterSep       []byte
		origSerialized string
		inlineHTML     []InlineHTMLAnchor
		isFM           bool
	}

	var pending []pendingBlock
	if len(segs) > 0 {
		firstStart := lines[segs[0].startLine].rawStart
		if firstStart > 0 {
			sm.LeadingPrefix = bytes.Clone(body[:firstStart])
		}
		lastEnd := lines[segs[len(segs)-1].endLine].rawEnd
		if lastEnd < len(body) {
			sm.TrailingSuffix = bytes.Clone(body[lastEnd:])
		}
	} else {
		sm.WasEmpty = true
		if len(body) > 0 {
			sm.LeadingPrefix = bytes.Clone(body)
		}
	}

	for idx, seg := range segs {
		rawStart := lines[seg.startLine].rawStart
		rawEnd := lines[seg.endLine].rawEnd
		rawSlice := bytes.Clone(body[rawStart:rawEnd])

		var afterSep []byte
		if idx+1 < len(segs) {
			nextStart := lines[segs[idx+1].startLine].rawStart
			afterSep = bytes.Clone(body[rawEnd:nextStart])
		}

		nodes, origSers, htmlAnchors := parseSegmentWithInlineHTML(lines, seg, schema, marks, opt, refs)
		if len(nodes) == 0 {
			// Never drop content: preserve unparsed segment as KindRawBlock.
			nodes = []*doc.Node{profile.NewRawBlock("raw", sanitizeInlineText(joinLineTexts(lines, seg.startLine, seg.endLine)))}
			origSers = nil
			htmlAnchors = nil
		}
		isFM := seg.hint == hintFrontmatterYAML || seg.hint == hintFrontmatterTOML
		if isFM {
			sm.FrontmatterRaw = bytes.Clone(rawSlice)
		}
		if len(nodes) == 1 {
			var origSer string
			var anchors []InlineHTMLAnchor
			if len(origSers) == 1 {
				origSer = origSers[0]
			}
			if len(htmlAnchors) == 1 {
				anchors = htmlAnchors[0]
			}
			pending = append(pending, pendingBlock{
				node:           nodes[0],
				rawBytes:       rawSlice,
				afterSep:       afterSep,
				origSerialized: origSer,
				inlineHTML:     anchors,
				isFM:           isFM,
			})
		} else {
			groupStart := len(pending)
			for j, nd := range nodes {
				var sep []byte
				if j == len(nodes)-1 {
					sep = afterSep
				}
				var origSer string
				var anchors []InlineHTMLAnchor
				if j < len(origSers) {
					origSer = origSers[j]
				}
				if j < len(htmlAnchors) {
					anchors = htmlAnchors[j]
				}
				pending = append(pending, pendingBlock{
					node:           nd,
					afterSep:       sep,
					origSerialized: origSer,
					inlineHTML:     anchors,
				})
			}
			sm.Groups = append(sm.Groups, SourceGroup{
				BlockStart: groupStart,
				BlockCount: len(nodes),
				RawBytes:   rawSlice,
				AfterSep:   afterSep,
			})
		}
	}

	if len(pending) == 0 {
		pending = append(pending, pendingBlock{node: profile.NewParagraph()})
	}

	nodes := make([]*doc.Node, len(pending))
	for i, p := range pending {
		nodes[i] = p.node
	}

	bare, err := doc.NewSnapshot(schema, marks, doc.NewNodeWithID(1, profile.Page, doc.Attrs{}, "", doc.BlockSlot()), 1)
	if err != nil {
		return nil, fmt.Errorf("markdown: init page: %w", err)
	}
	tx := bare.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.Insert{Parent: 1, Nodes: nodes}); err != nil {
		return nil, fmt.Errorf("markdown: insert blocks: %w", err)
	}
	snap, err := tx.Commit()
	if err != nil {
		return nil, fmt.Errorf("markdown: commit parsed document: %w", err)
	}

	children := snap.Root().Slot(0).Children()
	sm.Blocks = make([]SourceBlock, len(children))
	for i, ch := range children {
		sb := SourceBlock{
			NodeID:       ch.ID(),
			Kind:         ch.Kind(),
			SemanticHash: BlockSemanticHash(ch),
		}
		if i < len(pending) {
			sb.RawBytes = pending[i].rawBytes
			sb.AfterSep = pending[i].afterSep
			sb.OrigSerialized = pending[i].origSerialized
			sb.InlineHTML = pending[i].inlineHTML
		}
		if ch.Kind() == profile.KindDisclosure {
			ds := profile.DisclosureOf(ch)
			sb.DisclosureBodyHash = nodesSemanticHash(ch.Slot(0).Children())
			sb.DisclosureSummary = ds.Summary
			sb.DisclosureRawAttrs = ds.RawAttrs
			sb.DisclosureRawSum = ds.RawSummary
			sb.DisclosureOpen = ds.Open
		}
		sm.Blocks[i] = sb
	}

	return &ParsedDoc{Snapshot: snap, SourceMap: sm}, nil
}

func parseSegmentWithInlineHTML(lines []rawLine, seg rawSegment, schema *doc.Schema, marks *doc.Interner, opt Options, refs *RefDefTable) ([]*doc.Node, []string, [][]InlineHTMLAnchor) {
	if seg.hint != hintAuto {
		return parseSegment(lines, seg, schema, marks, opt, refs), nil, nil
	}
	segText := sanitizeInlineText(joinLineTexts(lines, seg.startLine, seg.endLine))
	return parseRichBlocksWithHTML(segText, schema, marks, opt, refs)
}

func parseSegment(lines []rawLine, seg rawSegment, schema *doc.Schema, marks *doc.Interner, opt Options, refs *RefDefTable) []*doc.Node {
	switch seg.hint {
	case hintFrontmatterYAML, hintFrontmatterTOML:
		format := profile.FrontmatterYAML
		if seg.hint == hintFrontmatterTOML {
			format = profile.FrontmatterTOML
		}
		inner := ""
		if seg.endLine > seg.startLine+1 {
			inner = sanitizeInlineText(joinLineTexts(lines, seg.startLine+1, seg.endLine-1))
		}
		props := parseFrontmatterProps(inner, format)
		return []*doc.Node{profile.NewFrontmatter(format, inner, props)}

	case hintCallout:
		return []*doc.Node{parseCalloutSegment(lines, seg, schema, marks, opt, refs)}

	case hintDisclosure:
		return []*doc.Node{parseDisclosureSegment(lines, seg, schema, marks, opt, refs)}

	case hintFootnote:
		raw := sanitizeInlineText(joinLineTexts(lines, seg.startLine, seg.endLine))
		return []*doc.Node{profile.NewRawBlock("footnote", raw)}

	case hintRefDef:
		raw := sanitizeInlineText(joinLineTexts(lines, seg.startLine, seg.endLine))
		return []*doc.Node{profile.NewRawBlock("refdef", raw)}

	case hintHTMLComment:
		raw := sanitizeInlineText(joinLineTexts(lines, seg.startLine, seg.endLine))
		return []*doc.Node{profile.NewRawBlock("comment", raw)}

	case hintHTMLBlock:
		raw := sanitizeInlineText(joinLineTexts(lines, seg.startLine, seg.endLine))
		return []*doc.Node{profile.NewRawBlock("html", raw)}

	case hintHTMLImage:
		raw := joinLineTexts(lines, seg.startLine, seg.endLine)
		if shape, ok := parseHTMLImageBlock(raw, opt); ok {
			return []*doc.Node{profile.NewFigureWithShape(schema, shape, shape.Alt)}
		}
		return []*doc.Node{profile.NewRawBlock("html", sanitizeInlineText(raw))}

	case hintObsidianEmbed:
		line := lines[seg.startLine].text
		target, extra, ok := parseObsidianEmbed(line)
		if !ok {
			return []*doc.Node{profile.NewRawBlock("obsidian", sanitizeInlineText(line))}
		}
		if !isImageExtension(target) {
			return []*doc.Node{profile.NewRawBlock("obsidian", sanitizeInlineText(line))}
		}
		pic := profile.Picture{Media: sanitizeInlineText(target)}
		alt := ""
		if extra != "" {
			if w, err := strconv.Atoi(extra); err == nil && w > 0 && w <= 1<<16 {
				pic.Width = w
			} else if parts := strings.SplitN(extra, "x", 2); len(parts) == 2 {
				w, err1 := strconv.Atoi(parts[0])
				h, err2 := strconv.Atoi(parts[1])
				if err1 == nil && err2 == nil && w > 0 && h > 0 && w <= 1<<16 && h <= 1<<16 {
					pic.Width = w
					pic.Height = h
				} else {
					alt = sanitizeInlineText(extra)
				}
			} else {
				alt = sanitizeInlineText(extra)
			}
		}
		if opt.Picture != nil {
			if resolved, ok := opt.Picture(target); ok && resolved.Media != "" {
				if pic.Width > 0 && resolved.Width == 0 {
					resolved.Width = pic.Width
				}
				if pic.Height > 0 && resolved.Height == 0 {
					resolved.Height = pic.Height
				}
				pic = resolved
			}
		}
		return []*doc.Node{profile.NewFigure(schema, pic, alt)}
	}

	// Default: parse with rich goldmark (GFM + math + highlight + wikilinks).
	segText := sanitizeInlineText(joinLineTexts(lines, seg.startLine, seg.endLine))
	return parseRichBlocks(segText, schema, marks, opt, refs)
}

func parseCalloutSegment(lines []rawLine, seg rawSegment, schema *doc.Schema, marks *doc.Interner, opt Options, refs *RefDefTable) *doc.Node {
	first := strings.TrimLeft(lines[seg.startLine].text, " ")
	m := calloutHeaderRe.FindStringSubmatch(first)
	rawType := "note"
	foldMark := ""
	title := ""
	if len(m) >= 4 {
		rawType = m[1]
		foldMark = m[2]
		title = sanitizeInlineText(strings.TrimSpace(m[3]))
	}
	tone := profile.NormalizeCalloutTone(rawType)
	spec := profile.CalloutSpec{
		Tone:      tone,
		Title:     title,
		Foldable:  foldMark == "+" || foldMark == "-",
		Collapsed: foldMark == "-",
	}
	if strings.ToLower(rawType) != string(tone) {
		spec.RawType = rawType
	} else if rawType != string(tone) {
		spec.RawType = rawType
	}

	var bodyLines []string
	for j := seg.startLine + 1; j <= seg.endLine; j++ {
		bodyLines = append(bodyLines, stripQuotePrefix(lines[j].text))
	}
	var children []*doc.Node
	if bodyText := strings.Join(bodyLines, "\n"); strings.TrimSpace(bodyText) != "" {
		children = parseNestedMarkdownBlocks(bodyText, schema, marks, opt, refs)
	}
	return profile.NewCallout(spec, children...)
}

func stripQuotePrefix(line string) string {
	s := strings.TrimLeft(line, " ")
	if strings.HasPrefix(s, "> ") {
		return s[2:]
	}
	if strings.HasPrefix(s, ">\t") {
		return s[2:]
	}
	if strings.HasPrefix(s, ">") {
		return s[1:]
	}
	return line
}

func parseDisclosureSegment(lines []rawLine, seg rawSegment, schema *doc.Schema, marks *doc.Interner, opt Options, refs *RefDefTable) *doc.Node {
	open, rawAttrs, _ := extractDetailsOpenTag(lines[seg.startLine].text)
	full := joinLineTexts(lines, seg.startLine, seg.endLine)

	// Extract everything strictly inside `<details ...>` and the final `</details>`,
	// using quote-aware tag closing and ASCII case-insensitive matching directly on
	// original byte offsets so multi-byte Unicode (e.g. İ) never shifts indices.
	tagStart := indexASCIICaseInsensitive(full, "<details")
	openGT := -1
	if tagStart >= 0 {
		openGT = findTagCloseQuoteAware(full, tagStart)
	}
	inner := ""
	if openGT >= 0 && openGT+1 < len(full) {
		inner = full[openGT+1:]
	}
	if closeIdx := lastIndexASCIICaseInsensitive(inner, "</details>"); closeIdx >= 0 {
		inner = inner[:closeIdx]
	}

	var rawSummary, summary string
	if sumStart := indexASCIICaseInsensitive(inner, "<summary"); sumStart >= 0 {
		if sumEnd := indexASCIICaseInsensitive(inner[sumStart:], "</summary>"); sumEnd >= 0 {
			endPos := sumStart + sumEnd + len("</summary>")
			rawSummary = sanitizeInlineText(strings.TrimSpace(inner[sumStart:endPos]))
			summary = sanitizeInlineText(stripHTMLTags(rawSummary))
			inner = inner[:sumStart] + inner[endPos:]
		}
	}

	var children []*doc.Node
	if strings.TrimSpace(inner) != "" {
		children = parseNestedMarkdownBlocks(strings.Trim(inner, "\n"), schema, marks, opt, refs)
	}
	return profile.NewDisclosure(profile.DisclosureSpec{
		Summary:    summary,
		Open:       open,
		RawAttrs:   sanitizeInlineText(rawAttrs),
		RawSummary: rawSummary,
	}, children...)
}

func parseNestedMarkdownBlocks(md string, schema *doc.Schema, marks *doc.Interner, opt Options, refs *RefDefTable) []*doc.Node {
	subLines, _ := splitRawLines([]byte(md))
	subSegs := segmentTopLevel(subLines)
	// Merge any nested refdefs with document-level refdefs (document-level first wins).
	localRefs := refs
	if subRefs := collectRefDefs(subLines, subSegs); subRefs.Len() > 0 {
		merged := NewRefDefTable()
		if refs != nil {
			for _, k := range refs.order {
				merged.Add(refs.defs[k])
			}
		}
		for _, k := range subRefs.order {
			merged.Add(subRefs.defs[k])
		}
		localRefs = merged
	}
	var out []*doc.Node
	for _, s := range subSegs {
		out = append(out, parseSegment(subLines, s, schema, marks, opt, localRefs)...)
	}
	return out
}

func parseRichBlocks(md string, schema *doc.Schema, marks *doc.Interner, opt Options, refs *RefDefTable) []*doc.Node {
	blocks, _, _ := parseRichBlocksWithHTML(md, schema, marks, opt, refs)
	return blocks
}

func parseRichBlocksWithHTML(md string, schema *doc.Schema, marks *doc.Interner, opt Options, refs *RefDefTable) ([]*doc.Node, []string, [][]InlineHTMLAnchor) {
	src := []byte(md)
	pc := newRefTrackingContext(refs)
	astRoot := mdRichParser.Parser().Parse(text.NewReader(src), parser.WithContext(pc))
	c := &mdConverter{
		src:              src,
		schema:           schema,
		marks:            marks,
		opt:              opt,
		preserveRefStyle: true,
	}
	c.convertDocument(astRoot)
	if !c.hasRawHTML || strings.Contains(md, rawHTMLSentinelStart) {
		return c.blocks, nil, nil
	}

	// Shadow parse with sentinel markers to locate exact byte offsets of every
	// inline HTML token inside each block's baseline serialized Markdown.
	var tokens []string
	shadowMarks := doc.NewInterner()
	sc := &mdConverter{
		src:              src,
		schema:           schema,
		marks:            shadowMarks,
		opt:              opt,
		preserveRefStyle: true,
		rawHTMLTokens:    &tokens,
	}
	sc.convertDocument(astRoot)
	if len(tokens) == 0 || len(sc.blocks) != len(c.blocks) {
		return c.blocks, nil, nil
	}

	w := writer{picture: opt.PicturePath}
	origSers := make([]string, len(c.blocks))
	anchorsList := make([][]InlineHTMLAnchor, len(c.blocks))
	for i, sb := range sc.blocks {
		shadowSer := w.formatNode(sb, 0)
		origSer, anchors := extractInlineHTMLAnchors(shadowSer, tokens)
		if len(anchors) > 0 {
			origSers[i] = origSer
			anchorsList[i] = anchors
		}
	}
	return c.blocks, origSers, anchorsList
}

// BlockSemanticHash returns a deterministic SHA-256 digest of a node's full
// semantic content (kind, attributes, slots, inline text, marks, and children),
// independent of node IDs or order keys.
func BlockSemanticHash(n *doc.Node) [32]byte {
	h := sha256.New()
	hashNode(h, n)
	var out [32]byte
	h.Sum(out[:0])
	return out
}

func nodesSemanticHash(nodes []*doc.Node) [32]byte {
	h := sha256.New()
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], uint64(len(nodes)))
	h.Write(buf[:])
	for _, n := range nodes {
		hashNode(h, n)
	}
	var out [32]byte
	h.Sum(out[:0])
	return out
}

func hashNode(h interface{ Write([]byte) (int, error) }, n *doc.Node) {
	if n == nil {
		h.Write([]byte{0})
		return
	}
	var buf [8]byte
	binary.LittleEndian.PutUint16(buf[:2], uint16(n.Kind()))
	h.Write(buf[:2])
	hashAttrs(h, n.Attrs())
	slots := n.Slots()
	binary.LittleEndian.PutUint32(buf[:4], uint32(len(slots)))
	h.Write(buf[:4])
	for _, sl := range slots {
		if sl.IsInline() {
			h.Write([]byte{'I'})
			sl.Content().Each(func(_ int, it doc.Item) bool {
				if it.Node != nil {
					h.Write([]byte{'N'})
					hashNode(h, it.Node)
					return true
				}
				h.Write([]byte{'T'})
				hashString(h, it.Text)
				if it.Marks != nil && !it.Marks.Empty() {
					ms := it.Marks.Marks()
					binary.LittleEndian.PutUint32(buf[:4], uint32(len(ms)))
					h.Write(buf[:4])
					for _, m := range ms {
						binary.LittleEndian.PutUint16(buf[:2], uint16(m.Kind))
						h.Write(buf[:2])
						hashAttrs(h, m.Attrs)
					}
				} else {
					h.Write([]byte{0, 0, 0, 0})
				}
				return true
			})
			h.Write([]byte{';'})
			continue
		}
		h.Write([]byte{'B'})
		children := sl.Children()
		binary.LittleEndian.PutUint32(buf[:4], uint32(len(children)))
		h.Write(buf[:4])
		for _, ch := range children {
			hashNode(h, ch)
		}
	}
}

func hashAttrs(h interface{ Write([]byte) (int, error) }, a doc.Attrs) {
	fields := a.Fields()
	var buf [8]byte
	binary.LittleEndian.PutUint32(buf[:4], uint32(len(fields)))
	h.Write(buf[:4])
	for _, f := range fields {
		binary.LittleEndian.PutUint16(buf[:2], f.Num)
		h.Write(buf[:2])
		hashValue(h, f.Value)
	}
}

func hashValue(h interface{ Write([]byte) (int, error) }, v doc.Value) {
	h.Write([]byte{byte(v.Kind())})
	var buf [8]byte
	switch v.Kind() {
	case doc.ValueInt:
		binary.LittleEndian.PutUint64(buf[:], uint64(v.Int()))
		h.Write(buf[:])
	case doc.ValueBool:
		if v.Bool() {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
	case doc.ValueText:
		hashString(h, v.Text())
	case doc.ValueList:
		recs := v.Records()
		binary.LittleEndian.PutUint32(buf[:4], uint32(len(recs)))
		h.Write(buf[:4])
		for _, r := range recs {
			hashAttrs(h, r)
		}
	case doc.ValueRaw:
		w, raw := v.RawWire()
		h.Write([]byte{w})
		hashString(h, raw)
	}
}

func hashString(h interface{ Write([]byte) (int, error) }, s string) {
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], uint64(len(s)))
	h.Write(buf[:])
	h.Write([]byte(s))
}

// SerializeRoundTrip writes d back to Markdown bytes. Every top-level block
// whose semantic hash still matches prev is emitted verbatim from prev's raw
// bytes; disclosures whose open state alone changed have only their <details>
// open attribute patched; only edited or inserted blocks are re-serialized,
// using prev's original line endings and trailing newline convention.
func SerializeRoundTrip(d doc.Reader, prev *SourceMap, opt Options) ([]byte, error) {
	if d == nil || d.Root() == nil {
		return nil, fmt.Errorf("markdown: nil document")
	}
	var blocks []*doc.Node
	for _, s := range d.Root().Slots() {
		if !s.IsInline() {
			blocks = append(blocks, s.Children()...)
		}
	}

	eol := "\n"
	if prev != nil && prev.LineEnding != "" {
		eol = prev.LineEnding
	}

	// Preserve empty original file when still a single empty paragraph.
	if prev != nil && prev.WasEmpty && len(blocks) == 1 &&
		blocks[0].Kind() == profile.Paragraph && blocks[0].Text() == "" && blocks[0].Slot(0).Len() == 0 {
		var out bytes.Buffer
		if prev.HasBOM {
			out.Write(utf8BOM)
		}
		out.Write(prev.LeadingPrefix)
		return out.Bytes(), nil
	}

	w := writer{picture: opt.PicturePath}

	var used []bool
	byID := map[doc.ID]int{}
	groupByStart := map[int]int{}
	if prev != nil {
		used = make([]bool, len(prev.Blocks))
		for i, sb := range prev.Blocks {
			if sb.NodeID != 0 {
				byID[sb.NodeID] = i
			}
		}
		for gi, g := range prev.Groups {
			if g.BlockCount >= 2 && g.BlockStart >= 0 && g.BlockStart+g.BlockCount <= len(prev.Blocks) {
				groupByStart[g.BlockStart] = gi
			}
		}
	}

	hashes := make([][32]byte, len(blocks))
	for i, n := range blocks {
		hashes[i] = BlockSemanticHash(n)
	}

	matchGroup := func(bi int, g SourceGroup) bool {
		if len(g.RawBytes) == 0 || bi+g.BlockCount > len(blocks) {
			return false
		}
		for j := 0; j < g.BlockCount; j++ {
			pIdx := g.BlockStart + j
			if used[pIdx] || prev.Blocks[pIdx].SemanticHash != hashes[bi+j] {
				return false
			}
		}
		return true
	}

	type emitted struct {
		raw     []byte
		prevIdx int // -1 if not matched to prev
	}

	emittedBlocks := make([]emitted, 0, len(blocks))
	for bi := 0; bi < len(blocks); {
		n := blocks[bi]
		h := hashes[bi]

		// 0. One-to-many segment group match (e.g., adjacent standalone images).
		if prev != nil && len(prev.Groups) > 0 {
			matchedGroup := -1
			if startIdx, ok := byID[n.ID()]; ok {
				if gi, ok2 := groupByStart[startIdx]; ok2 && matchGroup(bi, prev.Groups[gi]) {
					matchedGroup = gi
				}
			}
			if matchedGroup < 0 {
				for gi, g := range prev.Groups {
					if matchGroup(bi, g) {
						matchedGroup = gi
						break
					}
				}
			}
			if matchedGroup >= 0 {
				g := prev.Groups[matchedGroup]
				for j := 0; j < g.BlockCount; j++ {
					used[g.BlockStart+j] = true
				}
				emittedBlocks = append(emittedBlocks, emitted{
					raw:     g.RawBytes,
					prevIdx: g.BlockStart + g.BlockCount - 1,
				})
				bi += g.BlockCount
				continue
			}
		}

		matchedIdx := -1
		var blockBytes []byte

		if prev != nil {
			// 1. Exact semantic match by NodeID.
			if idx, ok := byID[n.ID()]; ok && !used[idx] && len(prev.Blocks[idx].RawBytes) > 0 && prev.Blocks[idx].SemanticHash == h {
				matchedIdx = idx
				used[idx] = true
				blockBytes = prev.Blocks[idx].RawBytes
			}
			// 2. Exact semantic match by unused content hash (handles rebuilt nodes).
			if matchedIdx < 0 {
				for idx, sb := range prev.Blocks {
					if !used[idx] && len(sb.RawBytes) > 0 && sb.SemanticHash == h {
						matchedIdx = idx
						used[idx] = true
						blockBytes = sb.RawBytes
						break
					}
				}
			}
			// 3. Disclosure minimal open-toggle patch: preserves all <details>
			// attributes, <summary> HTML, inner bytes, and CRLF verbatim!
			if matchedIdx < 0 && n.Kind() == profile.KindDisclosure {
				ds := profile.DisclosureOf(n)
				bodyHash := nodesSemanticHash(n.Slot(0).Children())
				tryPatch := func(idx int) bool {
					sb := prev.Blocks[idx]
					if used[idx] || sb.Kind != profile.KindDisclosure || len(sb.RawBytes) == 0 {
						return false
					}
					if sb.DisclosureBodyHash == bodyHash &&
						sb.DisclosureSummary == ds.Summary &&
						sb.DisclosureRawAttrs == ds.RawAttrs &&
						sb.DisclosureRawSum == ds.RawSummary {
						if patched, ok := patchDetailsOpenAttr(sb.RawBytes, ds.Open); ok {
							matchedIdx = idx
							used[idx] = true
							blockBytes = patched
							return true
						}
					}
					return false
				}
				if idx, ok := byID[n.ID()]; ok {
					tryPatch(idx)
				}
				if matchedIdx < 0 {
					for idx := range prev.Blocks {
						if tryPatch(idx) {
							break
						}
					}
				}
			}
			// 4. Track original slot index for separator preservation and inline HTML splicing even when edited.
			if matchedIdx < 0 {
				if idx, ok := byID[n.ID()]; ok && !used[idx] {
					matchedIdx = idx
					used[idx] = true
				}
			}
		}

		if blockBytes == nil {
			serialized := w.formatNode(n, 0)
			if prev != nil && matchedIdx >= 0 && len(prev.Blocks[matchedIdx].InlineHTML) > 0 {
				serialized = spliceInlineHTML(prev.Blocks[matchedIdx].OrigSerialized, serialized, prev.Blocks[matchedIdx].InlineHTML)
			}
			blockBytes = applyLineEnding(serialized, eol)
		}
		emittedBlocks = append(emittedBlocks, emitted{raw: blockBytes, prevIdx: matchedIdx})
		bi++
	}

	var out bytes.Buffer
	if prev != nil {
		if prev.HasBOM {
			out.Write(utf8BOM)
		}
		out.Write(prev.LeadingPrefix)
	}

	defaultSep := []byte(eol + eol)
	for i, eb := range emittedBlocks {
		if i > 0 {
			sep := defaultSep
			prevEmitted := emittedBlocks[i-1]
			if prev != nil && prevEmitted.prevIdx >= 0 && len(prev.Blocks[prevEmitted.prevIdx].AfterSep) > 0 {
				sep = prev.Blocks[prevEmitted.prevIdx].AfterSep
			}
			out.Write(sep)
		}
		out.Write(eb.raw)
	}

	if prev != nil {
		if len(prev.TrailingSuffix) > 0 {
			out.Write(prev.TrailingSuffix)
		} else if prev.TrailingNewline && out.Len() > 0 {
			out.WriteString(eol)
		}
	} else if out.Len() > 0 {
		out.WriteString(eol)
	}

	return out.Bytes(), nil
}
