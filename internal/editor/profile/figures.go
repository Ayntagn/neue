package profile

import (
	"strings"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

// A figure shows a picture the notebook keeps, named by its media id, over
// a caption. The page never holds the picture's bytes: the figure records
// its media id and its size in pixels, so it lays out before the picture is
// read, and how it is set on the page.

// Picture is a kept picture: its media id and its size in pixels.
type Picture struct {
	Media         string
	Width, Height int
}

// PictureUse is what the host is asked to do with pictures.
type PictureUse uint8

const (
	// PictureInsert picks pictures to place where the selection is.
	PictureInsert PictureUse = iota
	// PictureCopy puts a figure's picture on the clipboard.
	PictureCopy
	// PictureSave saves a figure's picture out as a file.
	PictureSave
	// PicturePreview shows a figure's picture at its own size, apart from
	// the page.
	PicturePreview
	// PictureReplace picks a picture to show in a figure instead.
	PictureReplace
	// PictureEdit opens the image metadata editor modal for a figure.
	PictureEdit
)

// PictureAsk is the data of the effect asking the host for pictures, or
// to use one: the figure and its picture, unless Use is PictureInsert.
type PictureAsk struct {
	Use    PictureUse
	Figure doc.ID
	Media  string
}

// FloatMode is a figure's horizontal float setting. Values are persisted.
type FloatMode int64

const (
	FloatNone  FloatMode = 0
	FloatLeft  FloatMode = 1
	FloatRight FloatMode = 2
)

// ImageAlignMode maps a figure's alignment/float fields 1-to-1 onto the four
// image alignment buttons in the metadata editor (Block, Float Left, Center,
// Float Right).
type ImageAlignMode uint8

const (
	ImageAlignBlock ImageAlignMode = iota
	ImageAlignFloatLeft
	ImageAlignCenter
	ImageAlignFloatRight
)

// SpanFull is the span of a figure across the whole column.
const SpanFull = 1000

// Shape is what a figure shows apart from its caption.
type Shape struct {
	Picture
	// Span is the share of the column the picture takes, in thousandths;
	// 0 sets it at its own size, at most the column.
	Span          int
	Align         Align
	DisplayWidth  string
	DisplayHeight string
	HSpace        int
	VSpace        int
	Float         FloatMode
	Inline        bool
	Alt           string
	ExplicitAlign bool
}

// NeedsHTML reports whether serializing this figure requires an HTML <img>
// element instead of plain Markdown `![alt](src)`.
func (s Shape) NeedsHTML() bool {
	return strings.TrimSpace(s.DisplayWidth) != "" ||
		strings.TrimSpace(s.DisplayHeight) != "" ||
		s.HSpace > 0 ||
		s.VSpace > 0 ||
		s.Float != FloatNone ||
		s.Inline ||
		s.ExplicitAlign ||
		s.Align == AlignEnd
}

// AlignMode returns the UI alignment mode represented by this shape.
func (s Shape) AlignMode() ImageAlignMode {
	switch s.Float {
	case FloatLeft:
		return ImageAlignFloatLeft
	case FloatRight:
		return ImageAlignFloatRight
	}
	if s.ExplicitAlign && s.Align == AlignCenter {
		return ImageAlignCenter
	}
	if s.Align == AlignEnd {
		return ImageAlignFloatRight
	}
	return ImageAlignBlock
}

// SetAlignMode updates Float, Align, and ExplicitAlign to match mode.
func (s *Shape) SetAlignMode(mode ImageAlignMode) {
	switch mode {
	case ImageAlignFloatLeft:
		s.Float = FloatLeft
		s.Align = AlignStart
		s.ExplicitAlign = false
	case ImageAlignCenter:
		s.Float = FloatNone
		s.Align = AlignCenter
		s.ExplicitAlign = true
	case ImageAlignFloatRight:
		s.Float = FloatRight
		s.Align = AlignEnd
		s.ExplicitAlign = false
	default:
		s.Float = FloatNone
		s.Align = AlignStart
		s.ExplicitAlign = false
	}
}

// ShapeOf is a figure's shape.
func ShapeOf(n *doc.Node) Shape {
	s := Schema()
	return Shape{
		Picture: Picture{
			Media:  s.Attr(n, FieldMedia).Text(),
			Width:  int(s.Attr(n, FieldWidth).Int()),
			Height: int(s.Attr(n, FieldHeight).Int()),
		},
		Span:          int(s.Attr(n, FieldSpan).Int()),
		Align:         Align(s.Attr(n, FieldAlign).Int()),
		DisplayWidth:  s.Attr(n, FieldDisplayWidth).Text(),
		DisplayHeight: s.Attr(n, FieldDisplayHeight).Text(),
		HSpace:        int(s.Attr(n, FieldHSpace).Int()),
		VSpace:        int(s.Attr(n, FieldVSpace).Int()),
		Float:         FloatMode(s.Attr(n, FieldFloat).Int()),
		Inline:        s.Attr(n, FieldInline).Bool(),
		Alt:           s.Attr(n, FieldAlt).Text(),
		ExplicitAlign: s.Attr(n, FieldExplicitAlign).Bool(),
	}
}

// Attrs are the attributes of a figure of this shape, in canonical form.
func (s Shape) Attrs() doc.Attrs {
	return Schema().Canonical(Figure, doc.MakeAttrs(
		doc.Field{Num: FieldMedia, Value: doc.Text(s.Media)},
		doc.Field{Num: FieldWidth, Value: doc.Int(int64(min(max(s.Width, 0), 1<<16)))},
		doc.Field{Num: FieldHeight, Value: doc.Int(int64(min(max(s.Height, 0), 1<<16)))},
		doc.Field{Num: FieldSpan, Value: doc.Int(int64(min(max(s.Span, 0), SpanFull)))},
		doc.Field{Num: FieldAlign, Value: doc.Int(int64(min(max(s.Align, AlignStart), AlignEnd)))},
		doc.Field{Num: FieldDisplayWidth, Value: doc.Text(s.DisplayWidth)},
		doc.Field{Num: FieldDisplayHeight, Value: doc.Text(s.DisplayHeight)},
		doc.Field{Num: FieldHSpace, Value: doc.Int(int64(min(max(s.HSpace, 0), 200)))},
		doc.Field{Num: FieldVSpace, Value: doc.Int(int64(min(max(s.VSpace, 0), 200)))},
		doc.Field{Num: FieldFloat, Value: doc.Int(int64(min(max(s.Float, FloatNone), FloatRight)))},
		doc.Field{Num: FieldInline, Value: doc.Bool(s.Inline)},
		doc.Field{Num: FieldAlt, Value: doc.Text(s.Alt)},
		doc.Field{Num: FieldExplicitAlign, Value: doc.Bool(s.ExplicitAlign)},
	))
}

// NewFigure is a figure showing a picture centered at its own size, over
// caption.
func NewFigure(s *doc.Schema, p Picture, caption string) *doc.Node {
	return NewFigureWithShape(s, Shape{Picture: p, Align: AlignCenter, Alt: caption}, caption)
}

// NewFigureWithShape constructs a canonical Figure node with shape and caption.
func NewFigureWithShape(s *doc.Schema, shape Shape, caption string) *doc.Node {
	if caption == "" && shape.Alt != "" {
		caption = shape.Alt
	} else if shape.Alt == "" && caption != "" {
		shape.Alt = caption
	}
	var text []doc.Item
	if caption != "" {
		text = append(text, doc.TextItem(caption, nil))
	}
	return vocab.NewBlock(s, Figure, shape.Attrs(), text...)
}

// SetShape gives a figure another shape, keeping its caption: resizing,
// aligning and replacing its picture are all this one edit.
func SetShape(id doc.ID, shape Shape) vocab.Edit {
	return vocab.SetAttrs(id, shape.Attrs())
}
