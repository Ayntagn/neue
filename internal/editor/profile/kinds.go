// Package profile is the product's document profile: its node and mark
// kinds with their slots, fields and validity, their notation, highlight
// groups and the roles they provide. Generic code never imports it; the
// composition root hands it to the framework as a vocab.Profile, and
// kind-aware policies name its kinds.
package profile

import (
	"fmt"
	"sync"

	"github.com/caelyreth/incipit/internal/editor/doc"
)

// Node kinds. Values are persisted in notebook storage and must stay invariant.
const (
	Page            doc.Kind = 1
	Paragraph       doc.Kind = 2
	Heading         doc.Kind = 3
	Quote           doc.Kind = 4
	List            doc.Kind = 5
	Item            doc.Kind = 6
	Code            doc.Kind = 7
	Math            doc.Kind = 8
	Divider         doc.Kind = 9
	Figure          doc.Kind = 10
	Table           doc.Kind = 11
	Row             doc.Kind = 12
	Cell            doc.Kind = 13
	Formula         doc.Kind = 14
	KindCallout     doc.Kind = 15
	KindDisclosure  doc.Kind = 16
	KindFrontmatter doc.Kind = 17
	KindRawBlock    doc.Kind = 18
)

// Mark kinds. Values are persisted in notebook storage and must stay invariant.
// Emphasis and strong are independent: bold italic is the set {strong, emphasis}.
const (
	Emphasis      doc.MarkKind = 1
	Strong        doc.MarkKind = 2
	CodeMark      doc.MarkKind = 3
	Strike        doc.MarkKind = 4
	MarkLink      doc.MarkKind = 5
	MarkHighlight doc.MarkKind = 6
	MarkWikilink  doc.MarkKind = 7
	MarkWavy      doc.MarkKind = 8
)

// MarkKinds are every mark kind, in kind order.
var MarkKinds = []doc.MarkKind{Emphasis, Strong, CodeMark, Strike, MarkLink, MarkHighlight, MarkWikilink, MarkWavy}

// Field numbers. They are persisted, so they never change meaning.
const (
	FieldLevel = 1 // heading

	FieldListStyle = 1 // list
	FieldListStart = 2

	FieldTask = 1 // item

	FieldInfo = 1 // code

	FieldDialect = 1 // math, formula

	FieldMedia         = 1  // figure: its picture's media id
	FieldWidth         = 2  // the picture's size in pixels
	FieldAlign         = 3
	FieldHeight        = 4
	FieldSpan          = 5  // the share of the column it takes, in thousandths
	FieldDisplayWidth  = 6  // display width CSS/HTML value (e.g. "50%", "480", "480px")
	FieldDisplayHeight = 7  // display height CSS/HTML value (e.g. "auto", "320", "320px")
	FieldHSpace        = 8  // horizontal spacing in px (0..200)
	FieldVSpace        = 9  // vertical spacing in px (0..200)
	FieldFloat         = 10 // FloatNone=0, FloatLeft=1, FloatRight=2
	FieldInline        = 11 // inline image mode
	FieldAlt           = 12 // markdown ![alt] / <img alt="...">
	FieldExplicitAlign = 13 // explicit alignment override (e.g. Center) requiring HTML serialization

	FieldColumns = 1 // table
	FieldHeader  = 2

	FieldColumnAlign = 1 // a table column record
	FieldColumnWidth = 2 // in DIPs; 0 sets it from its text
	FieldColumnFit   = 3 // its text kept on one line

	FieldLinkTarget = 1 // link mark: URL or relative target
	FieldLinkTitle  = 2 // link mark: optional title
	FieldLinkRef    = 3 // link mark: optional reference label (e.g. "go-doc")
	FieldLinkStyle  = 4 // link mark: "" (inline), "full", "collapsed", "shortcut", "auto"

	FieldWikilinkTarget = 1 // wikilink mark: target note/heading/block
	FieldWikilinkAlias  = 2 // wikilink mark: optional display alias

	FieldCalloutTone      = 1 // callout: note, tip, warn, danger
	FieldCalloutTitle     = 2 // callout: optional title text
	FieldCalloutFoldable  = 3 // callout: whether +/- fold modifier is set
	FieldCalloutCollapsed = 4 // callout: true when folded closed (-)
	FieldCalloutType      = 5 // callout: original Obsidian type tag when distinct from tone

	FieldDisclosureSummary    = 1 // disclosure: plain summary text
	FieldDisclosureOpen       = 2 // disclosure: open attribute
	FieldDisclosureRawAttrs   = 3 // disclosure: preserved raw attributes on <details>
	FieldDisclosureRawSummary = 4 // disclosure: preserved raw <summary ...>...</summary> markup

	FieldFrontmatterFormat = 1 // frontmatter: "yaml" or "toml"
	FieldFrontmatterProps  = 2 // frontmatter: parsed key/value property records

	FieldPropKey   = 1 // frontmatter property record: key
	FieldPropValue = 2 // frontmatter property record: value

	FieldRawKind = 1 // rawblock: optional hint ("html", "footnote", "comment", etc.)
)

// ListStyle is a list's style. Values are persisted.
type ListStyle int64

const (
	Bullet  ListStyle = 0
	Ordered ListStyle = 1
)

// Task is an item's task state. Values are persisted.
type Task int64

const (
	NoTask   Task = 0
	TaskOpen Task = 1
	TaskDone Task = 2
)

// MathDialect is the input syntax of a formula or math block. Values are persisted.
type MathDialect int64

const (
	DialectTeX   MathDialect = 0
	DialectTypst MathDialect = 1
)

// Label is the short dialect label shown on open formula controls.
func (d MathDialect) Label() string {
	if d == DialectTypst {
		return "Typst"
	}
	return "TeX"
}

// Align is a figure's or a column's alignment. Values are persisted.
type Align int64

const (
	AlignStart  Align = 0
	AlignCenter Align = 1
	AlignEnd    Align = 2
)

// CalloutTone is a callout's visual tone. Values are persisted.
type CalloutTone string

const (
	CalloutNote   CalloutTone = "note"
	CalloutTip    CalloutTone = "tip"
	CalloutWarn   CalloutTone = "warn"
	CalloutDanger CalloutTone = "danger"
)

// NormalizeCalloutTone maps an Obsidian callout keyword onto one of the four tones.
func NormalizeCalloutTone(raw string) CalloutTone {
	switch asciiLower(raw) {
	case "tip", "hint", "important", "success", "check", "done", "example":
		return CalloutTip
	case "warn", "warning", "caution", "attention", "question", "help", "faq":
		return CalloutWarn
	case "danger", "error", "failure", "fail", "missing", "bug":
		return CalloutDanger
	default:
		return CalloutNote
	}
}

func asciiLower(s string) string {
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func isCalloutTone(v doc.Value) bool {
	if v.Kind() != doc.ValueText {
		return false
	}
	switch CalloutTone(v.Text()) {
	case CalloutNote, CalloutTip, CalloutWarn, CalloutDanger:
		return true
	}
	return false
}

// FrontmatterFormat names the serialization format of a frontmatter block.
type FrontmatterFormat string

const (
	FrontmatterYAML FrontmatterFormat = "yaml"
	FrontmatterTOML FrontmatterFormat = "toml"
)

func isFrontmatterFormat(v doc.Value) bool {
	if v.Kind() != doc.ValueText {
		return false
	}
	switch FrontmatterFormat(v.Text()) {
	case FrontmatterYAML, FrontmatterTOML:
		return true
	}
	return false
}

// FrontmatterProp is one parsed key/value property in a frontmatter block.
type FrontmatterProp struct {
	Key   string
	Value string
}

func frontmatterPropFieldKnown(num uint16) bool {
	return num == FieldPropKey || num == FieldPropValue
}

func frontmatterPropsValid(v doc.Value) bool {
	if v.Kind() != doc.ValueList {
		return false
	}
	for _, rec := range v.Records() {
		for _, f := range rec.Fields() {
			switch f.Num {
			case FieldPropKey, FieldPropValue:
				if !isText(f.Value) {
					return false
				}
			default:
				if f.Value.Kind() != doc.ValueRaw {
					return false
				}
			}
		}
	}
	return true
}

func intIn(lo, hi int64) func(doc.Value) bool {
	return func(v doc.Value) bool { return v.Kind() == doc.ValueInt && v.Int() >= lo && v.Int() <= hi }
}

func isText(v doc.Value) bool { return v.Kind() == doc.ValueText }
func isBool(v doc.Value) bool { return v.Kind() == doc.ValueBool }

func columnFieldKnown(num uint16) bool {
	return num == FieldColumnAlign || num == FieldColumnWidth || num == FieldColumnFit
}

func columnsValid(v doc.Value) bool {
	if v.Kind() != doc.ValueList || v.Len() == 0 {
		return false
	}
	for _, column := range v.Records() {
		for _, f := range column.Fields() {
			switch f.Num {
			case FieldColumnAlign:
				if !intIn(0, 2)(f.Value) {
					return false
				}
			case FieldColumnWidth:
				if !intIn(0, 1<<16)(f.Value) {
					return false
				}
			case FieldColumnFit:
				if !isBool(f.Value) {
					return false
				}
			default:
				if f.Value.Kind() != doc.ValueRaw {
					return false
				}
			}
		}
	}
	return true
}

// flowBlocks is what a quote, an item's body, a callout, and a disclosure hold.
func flowBlocks(k doc.Kind) bool {
	switch k {
	case Paragraph, Heading, Quote, List, Code, Math, Divider, Figure, Table,
		KindCallout, KindDisclosure, KindRawBlock:
		return true
	}
	return false
}

// pageBlocks is what a page holds: every flow block plus frontmatter.
func pageBlocks(k doc.Kind) bool {
	return flowBlocks(k) || k == KindFrontmatter
}

func richMarks(doc.MarkKind) bool { return true }

func inlineObjects(k doc.Kind) bool { return k == Formula }

func only(kind doc.Kind) func(doc.Kind) bool { return func(k doc.Kind) bool { return k == kind } }

func richSlot(name string, lines bool) doc.SlotSpec {
	return doc.SlotSpec{Name: name, Marks: richMarks, Accepts: inlineObjects, Lines: lines}
}

var kindSpecs = []doc.KindSpec{
	{Kind: Page, Name: "page", Placement: doc.PlaceRoot,
		Slots: []doc.SlotSpec{{Name: "blocks", Blocks: true, Accepts: pageBlocks}}},
	{Kind: Paragraph, Name: "paragraph", Placement: doc.PlaceBlock, Plain: true,
		Slots: []doc.SlotSpec{richSlot("text", true)}},
	{Kind: Heading, Name: "heading", Placement: doc.PlaceBlock,
		Slots:  []doc.SlotSpec{richSlot("text", false)},
		Fields: []doc.FieldSpec{{Num: FieldLevel, Name: "level", Default: doc.Int(1), Valid: intIn(1, 6)}}},
	{Kind: Quote, Name: "quote", Placement: doc.PlaceBlock,
		Slots: []doc.SlotSpec{{Name: "body", Blocks: true, Accepts: flowBlocks}}},
	{Kind: List, Name: "list", Placement: doc.PlaceBlock,
		Slots: []doc.SlotSpec{{Name: "items", Blocks: true, Accepts: only(Item)}},
		Fields: []doc.FieldSpec{
			{Num: FieldListStyle, Name: "style", Default: doc.Int(int64(Bullet)), Valid: intIn(0, 1)},
			{Num: FieldListStart, Name: "start", Default: doc.Int(1), Valid: intIn(0, 1<<31)},
		}},
	{Kind: Item, Name: "item", Placement: doc.PlaceBlock, Entry: true,
		Slots:  []doc.SlotSpec{richSlot("head", true), {Name: "body", Blocks: true, Accepts: flowBlocks}},
		Fields: []doc.FieldSpec{{Num: FieldTask, Name: "task", Default: doc.Int(int64(NoTask)), Valid: intIn(0, 2)}}},
	{Kind: Code, Name: "code", Placement: doc.PlaceBlock,
		Slots:  []doc.SlotSpec{{Name: "text", Literal: true, Lines: true}},
		Fields: []doc.FieldSpec{{Num: FieldInfo, Name: "info", Default: doc.Text(""), Valid: isText}}},
	{Kind: Math, Name: "math", Placement: doc.PlaceBlock, Object: true,
		Slots:  []doc.SlotSpec{{Name: "source", Literal: true, Lines: true}},
		Fields: []doc.FieldSpec{{Num: FieldDialect, Name: "dialect", Default: doc.Int(int64(DialectTeX)), Valid: intIn(0, 1)}}},
	{Kind: Divider, Name: "divider", Placement: doc.PlaceBlock, Object: true},
	{Kind: Figure, Name: "figure", Placement: doc.PlaceBlock, Object: true,
		Slots: []doc.SlotSpec{richSlot("caption", false)},
		Fields: []doc.FieldSpec{
			{Num: FieldMedia, Name: "media", Default: doc.Text(""), Valid: isText},
			{Num: FieldWidth, Name: "width", Default: doc.Int(0), Valid: intIn(0, 1<<16)},
			{Num: FieldAlign, Name: "align", Default: doc.Int(int64(AlignCenter)), Valid: intIn(0, 2)},
			{Num: FieldHeight, Name: "height", Default: doc.Int(0), Valid: intIn(0, 1<<16)},
			{Num: FieldSpan, Name: "span", Default: doc.Int(0), Valid: intIn(0, SpanFull)},
			{Num: FieldDisplayWidth, Name: "displayWidth", Default: doc.Text(""), Valid: isText},
			{Num: FieldDisplayHeight, Name: "displayHeight", Default: doc.Text(""), Valid: isText},
			{Num: FieldHSpace, Name: "hspace", Default: doc.Int(0), Valid: intIn(0, 200)},
			{Num: FieldVSpace, Name: "vspace", Default: doc.Int(0), Valid: intIn(0, 200)},
			{Num: FieldFloat, Name: "float", Default: doc.Int(int64(FloatNone)), Valid: intIn(0, 2)},
			{Num: FieldInline, Name: "inline", Default: doc.Bool(false), Valid: isBool},
			{Num: FieldAlt, Name: "alt", Default: doc.Text(""), Valid: isText},
			{Num: FieldExplicitAlign, Name: "explicitAlign", Default: doc.Bool(false), Valid: isBool},
		}},
	{Kind: Table, Name: "table", Placement: doc.PlaceBlock, Object: true,
		Slots: []doc.SlotSpec{{Name: "rows", Blocks: true, Accepts: only(Row)}},
		Fields: []doc.FieldSpec{
			{Num: FieldColumns, Name: "columns", Default: doc.List(), Valid: columnsValid, NestedFields: columnFieldKnown},
			{Num: FieldHeader, Name: "header", Default: doc.Bool(true), Valid: isBool},
		},
		Check: checkTable},
	{Kind: Row, Name: "row", Placement: doc.PlaceBlock,
		Slots: []doc.SlotSpec{{Name: "cells", Blocks: true, Accepts: only(Cell)}}},
	{Kind: Cell, Name: "cell", Placement: doc.PlaceBlock,
		Slots: []doc.SlotSpec{richSlot("text", true)}},
	{Kind: Formula, Name: "formula", Placement: doc.PlaceInline, Object: true,
		Slots:  []doc.SlotSpec{{Name: "source", Literal: true}},
		Fields: []doc.FieldSpec{{Num: FieldDialect, Name: "dialect", Default: doc.Int(int64(DialectTeX)), Valid: intIn(0, 1)}}},
	{Kind: KindCallout, Name: "callout", Placement: doc.PlaceBlock,
		Slots: []doc.SlotSpec{{Name: "body", Blocks: true, Accepts: flowBlocks}},
		Fields: []doc.FieldSpec{
			{Num: FieldCalloutTone, Name: "tone", Default: doc.Text(string(CalloutNote)), Valid: isCalloutTone},
			{Num: FieldCalloutTitle, Name: "title", Default: doc.Text(""), Valid: isText},
			{Num: FieldCalloutFoldable, Name: "foldable", Default: doc.Bool(false), Valid: isBool},
			{Num: FieldCalloutCollapsed, Name: "collapsed", Default: doc.Bool(false), Valid: isBool},
			{Num: FieldCalloutType, Name: "type", Default: doc.Text(""), Valid: isText},
		}},
	{Kind: KindDisclosure, Name: "disclosure", Placement: doc.PlaceBlock,
		Slots: []doc.SlotSpec{{Name: "body", Blocks: true, Accepts: flowBlocks}},
		Fields: []doc.FieldSpec{
			{Num: FieldDisclosureSummary, Name: "summary", Default: doc.Text(""), Valid: isText},
			{Num: FieldDisclosureOpen, Name: "open", Default: doc.Bool(false), Valid: isBool},
			{Num: FieldDisclosureRawAttrs, Name: "rawAttrs", Default: doc.Text(""), Valid: isText},
			{Num: FieldDisclosureRawSummary, Name: "rawSummary", Default: doc.Text(""), Valid: isText},
		}},
	{Kind: KindFrontmatter, Name: "frontmatter", Placement: doc.PlaceBlock, Object: true,
		Slots: []doc.SlotSpec{{Name: "source", Literal: true, Lines: true}},
		Fields: []doc.FieldSpec{
			{Num: FieldFrontmatterFormat, Name: "format", Default: doc.Text(string(FrontmatterYAML)), Valid: isFrontmatterFormat},
			{Num: FieldFrontmatterProps, Name: "props", Default: doc.List(), Valid: frontmatterPropsValid, NestedFields: frontmatterPropFieldKnown},
		}},
	{Kind: KindRawBlock, Name: "rawblock", Placement: doc.PlaceBlock, Object: true,
		Slots:  []doc.SlotSpec{{Name: "source", Literal: true, Lines: true}},
		Fields: []doc.FieldSpec{{Num: FieldRawKind, Name: "rawKind", Default: doc.Text(""), Valid: isText}}},
}

// checkTable holds every row to as many cells as the table has columns.
func checkTable(n *doc.Node) error {
	columns, _ := n.Attrs().Get(FieldColumns)
	for _, row := range n.Slot(0).Children() {
		if got := row.Slot(0).Len(); got != columns.Len() {
			return fmt.Errorf("a row has %d cells for %d columns", got, columns.Len())
		}
	}
	return nil
}

var markSpecs = []doc.MarkSpec{
	{Kind: Emphasis, Name: "emphasis"},
	{Kind: Strong, Name: "strong"},
	{Kind: CodeMark, Name: "code", Bounded: true, Literal: true, Excludes: func(k doc.MarkKind) bool { return k != MarkLink }},
	{Kind: Strike, Name: "strike"},
	{Kind: MarkLink, Name: "link", Bounded: true,
		Fields: []doc.FieldSpec{
			{Num: FieldLinkTarget, Name: "target", Default: doc.Text(""), Valid: isText},
			{Num: FieldLinkTitle, Name: "title", Default: doc.Text(""), Valid: isText},
			{Num: FieldLinkRef, Name: "ref", Default: doc.Text(""), Valid: isText},
			{Num: FieldLinkStyle, Name: "style", Default: doc.Text(""), Valid: isText},
		},
		Excludes: func(k doc.MarkKind) bool { return k == MarkWikilink }},
	{Kind: MarkHighlight, Name: "highlight"},
	{Kind: MarkWikilink, Name: "wikilink", Bounded: true,
		Fields: []doc.FieldSpec{
			{Num: FieldWikilinkTarget, Name: "target", Default: doc.Text(""), Valid: isText},
			{Num: FieldWikilinkAlias, Name: "alias", Default: doc.Text(""), Valid: isText},
		},
		Excludes: func(k doc.MarkKind) bool { return k == MarkLink }},
	{Kind: MarkWavy, Name: "wavy"},
}

var schema = sync.OnceValue(func() *doc.Schema {
	s, err := doc.NewSchema(Page, kindSpecs, markSpecs)
	if err != nil {
		panic(err)
	}
	return s
})

// Schema is the document schema of every page.
func Schema() *doc.Schema { return schema() }

// HeadingLevel is a heading's level.
func HeadingLevel(n *doc.Node) int { return int(Schema().Attr(n, FieldLevel).Int()) }

// ListStyleOf is a list's style.
func ListStyleOf(n *doc.Node) ListStyle { return ListStyle(Schema().Attr(n, FieldListStyle).Int()) }

// ListStart is an ordered list's first number.
func ListStart(n *doc.Node) int { return int(Schema().Attr(n, FieldListStart).Int()) }

// TaskOf is an item's task state.
func TaskOf(n *doc.Node) Task { return Task(Schema().Attr(n, FieldTask).Int()) }

// MathDialectOf is a formula or math block's input dialect.
func MathDialectOf(n *doc.Node) MathDialect {
	if n == nil {
		return DialectTeX
	}
	return MathDialect(Schema().Attr(n, FieldDialect).Int())
}

// MathDialectAttrs returns the node attributes for dialect.
func MathDialectAttrs(d MathDialect) doc.Attrs {
	if d == DialectTypst {
		return doc.MakeAttrs(doc.Field{Num: FieldDialect, Value: doc.Int(int64(DialectTypst))})
	}
	return doc.Attrs{}
}

// EmptyPage is a page holding one empty paragraph. Its node ids come from
// seed's stream, so the same seed builds the same page.
func EmptyPage(root doc.ID, seed uint64, marks *doc.Interner) (*doc.Snapshot, error) {
	bare, err := doc.NewSnapshot(Schema(), marks, doc.NewNodeWithID(root, Page, doc.Attrs{}, "", doc.BlockSlot()), seed)
	if err != nil {
		return nil, err
	}
	tx := bare.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.Insert{Parent: root, Nodes: []*doc.Node{NewParagraph()}}); err != nil {
		return nil, err
	}
	return tx.Commit()
}

// NewParagraph is an empty paragraph to insert.
func NewParagraph(items ...doc.Item) *doc.Node {
	return doc.NewNode(Paragraph, doc.Attrs{}, doc.InlineSlot(items...))
}

// Link styles persisted in FieldLinkStyle.
const (
	LinkStyleInline    = ""
	LinkStyleFull      = "full"
	LinkStyleCollapsed = "collapsed"
	LinkStyleShortcut  = "shortcut"
	LinkStyleAuto      = "auto"
)

// LinkMark constructs a canonical MarkLink with target and optional title.
func LinkMark(target, title string) doc.Mark {
	return LinkMarkWithRef(target, title, "", LinkStyleInline)
}

// LinkMarkWithRef constructs a canonical MarkLink with target, optional title,
// optional reference label, and serialization style.
func LinkMarkWithRef(target, title, ref, style string) doc.Mark {
	var a doc.Attrs
	if target != "" {
		a = a.With(FieldLinkTarget, doc.Text(target))
	}
	if title != "" {
		a = a.With(FieldLinkTitle, doc.Text(title))
	}
	if ref != "" {
		a = a.With(FieldLinkRef, doc.Text(ref))
	}
	if style != "" {
		a = a.With(FieldLinkStyle, doc.Text(style))
	}
	return doc.Mark{Kind: MarkLink, Attrs: a}
}

// LinkTarget returns a link mark's target URL/path.
func LinkTarget(m doc.Mark) string {
	v, _ := m.Attrs.Get(FieldLinkTarget)
	return v.Text()
}

// LinkTitle returns a link mark's optional title.
func LinkTitle(m doc.Mark) string {
	v, _ := m.Attrs.Get(FieldLinkTitle)
	return v.Text()
}

// LinkRef returns a link mark's optional reference label.
func LinkRef(m doc.Mark) string {
	v, _ := m.Attrs.Get(FieldLinkRef)
	return v.Text()
}

// LinkStyle returns a link mark's serialization style ("", "full", "collapsed",
// "shortcut", or "auto").
func LinkStyle(m doc.Mark) string {
	v, _ := m.Attrs.Get(FieldLinkStyle)
	return v.Text()
}

// WikilinkMark constructs a canonical MarkWikilink with target and optional alias.
func WikilinkMark(target, alias string) doc.Mark {
	var a doc.Attrs
	if target != "" {
		a = a.With(FieldWikilinkTarget, doc.Text(target))
	}
	if alias != "" {
		a = a.With(FieldWikilinkAlias, doc.Text(alias))
	}
	return doc.Mark{Kind: MarkWikilink, Attrs: a}
}

// WikilinkTarget returns a wikilink mark's target note/heading/block.
func WikilinkTarget(m doc.Mark) string {
	v, _ := m.Attrs.Get(FieldWikilinkTarget)
	return v.Text()
}

// WikilinkAlias returns a wikilink mark's optional display alias.
func WikilinkAlias(m doc.Mark) string {
	v, _ := m.Attrs.Get(FieldWikilinkAlias)
	return v.Text()
}

// CalloutSpec describes a callout block's metadata.
type CalloutSpec struct {
	Tone      CalloutTone
	Title     string
	Foldable  bool
	Collapsed bool
	RawType   string
}

// CalloutOf reads a callout node's metadata.
func CalloutOf(n *doc.Node) CalloutSpec {
	s := Schema()
	return CalloutSpec{
		Tone:      CalloutTone(s.Attr(n, FieldCalloutTone).Text()),
		Title:     s.Attr(n, FieldCalloutTitle).Text(),
		Foldable:  s.Attr(n, FieldCalloutFoldable).Bool(),
		Collapsed: s.Attr(n, FieldCalloutCollapsed).Bool(),
		RawType:   s.Attr(n, FieldCalloutType).Text(),
	}
}

// NewCallout constructs a canonical KindCallout node.
func NewCallout(spec CalloutSpec, children ...*doc.Node) *doc.Node {
	tone := spec.Tone
	if tone == "" {
		tone = CalloutNote
	}
	attrs := Schema().Canonical(KindCallout, doc.MakeAttrs(
		doc.Field{Num: FieldCalloutTone, Value: doc.Text(string(tone))},
		doc.Field{Num: FieldCalloutTitle, Value: doc.Text(spec.Title)},
		doc.Field{Num: FieldCalloutFoldable, Value: doc.Bool(spec.Foldable)},
		doc.Field{Num: FieldCalloutCollapsed, Value: doc.Bool(spec.Collapsed)},
		doc.Field{Num: FieldCalloutType, Value: doc.Text(spec.RawType)},
	))
	return doc.NewNode(KindCallout, attrs, doc.BlockSlot(children...))
}

// DisclosureSpec describes a <details> disclosure block's metadata.
type DisclosureSpec struct {
	Summary    string
	Open       bool
	RawAttrs   string
	RawSummary string
}

// DisclosureOf reads a disclosure node's metadata.
func DisclosureOf(n *doc.Node) DisclosureSpec {
	s := Schema()
	return DisclosureSpec{
		Summary:    s.Attr(n, FieldDisclosureSummary).Text(),
		Open:       s.Attr(n, FieldDisclosureOpen).Bool(),
		RawAttrs:   s.Attr(n, FieldDisclosureRawAttrs).Text(),
		RawSummary: s.Attr(n, FieldDisclosureRawSummary).Text(),
	}
}

// NewDisclosure constructs a canonical KindDisclosure node.
func NewDisclosure(spec DisclosureSpec, children ...*doc.Node) *doc.Node {
	attrs := Schema().Canonical(KindDisclosure, doc.MakeAttrs(
		doc.Field{Num: FieldDisclosureSummary, Value: doc.Text(spec.Summary)},
		doc.Field{Num: FieldDisclosureOpen, Value: doc.Bool(spec.Open)},
		doc.Field{Num: FieldDisclosureRawAttrs, Value: doc.Text(spec.RawAttrs)},
		doc.Field{Num: FieldDisclosureRawSummary, Value: doc.Text(spec.RawSummary)},
	))
	return doc.NewNode(KindDisclosure, attrs, doc.BlockSlot(children...))
}

// FrontmatterFormatOf returns a frontmatter node's format ("yaml" or "toml").
func FrontmatterFormatOf(n *doc.Node) FrontmatterFormat {
	return FrontmatterFormat(Schema().Attr(n, FieldFrontmatterFormat).Text())
}

// FrontmatterPropsOf returns a frontmatter node's parsed key/value pairs.
func FrontmatterPropsOf(n *doc.Node) []FrontmatterProp {
	v := Schema().Attr(n, FieldFrontmatterProps)
	recs := v.Records()
	if len(recs) == 0 {
		return nil
	}
	out := make([]FrontmatterProp, len(recs))
	for i, r := range recs {
		k, _ := r.Get(FieldPropKey)
		val, _ := r.Get(FieldPropValue)
		out[i] = FrontmatterProp{Key: k.Text(), Value: val.Text()}
	}
	return out
}

// NewFrontmatter constructs a canonical KindFrontmatter node.
func NewFrontmatter(format FrontmatterFormat, rawSource string, props []FrontmatterProp) *doc.Node {
	if format == "" {
		format = FrontmatterYAML
	}
	var recs []doc.Attrs
	for _, p := range props {
		recs = append(recs, doc.MakeAttrs(
			doc.Field{Num: FieldPropKey, Value: doc.Text(p.Key)},
			doc.Field{Num: FieldPropValue, Value: doc.Text(p.Value)},
		))
	}
	attrs := Schema().Canonical(KindFrontmatter, doc.MakeAttrs(
		doc.Field{Num: FieldFrontmatterFormat, Value: doc.Text(string(format))},
		doc.Field{Num: FieldFrontmatterProps, Value: doc.List(recs...)},
	))
	var items []doc.Item
	if rawSource != "" {
		items = []doc.Item{doc.TextItem(rawSource, nil)}
	}
	return doc.NewNode(KindFrontmatter, attrs, doc.InlineSlot(items...))
}

// RawBlockKindOf returns a raw block's optional kind hint.
func RawBlockKindOf(n *doc.Node) string {
	return Schema().Attr(n, FieldRawKind).Text()
}

// NewRawBlock constructs a canonical KindRawBlock node.
func NewRawBlock(rawKind, source string) *doc.Node {
	attrs := Schema().Canonical(KindRawBlock, doc.MakeAttrs(
		doc.Field{Num: FieldRawKind, Value: doc.Text(rawKind)},
	))
	var items []doc.Item
	if source != "" {
		items = []doc.Item{doc.TextItem(source, nil)}
	}
	return doc.NewNode(KindRawBlock, attrs, doc.InlineSlot(items...))
}
