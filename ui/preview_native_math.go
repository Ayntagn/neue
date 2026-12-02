package ui

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// The shared atlas is 1600 points wide at 2x zoom. Leave room for the
// sample's padding and glyph overhang.
const nativeMathAtlasWidth = 760

type nativeReadingMath struct {
	renderer *workspaceMathRender
	window   *mygo.Window
	width    float32
	size     float32
	ink      mygoui.Color
}

func configureNativeReadingMath(c *mygoui.Context, viewport mygoui.Element, win *mygo.Window, options *markdown.Options, renderer *workspaceMathRender) {
	const horizontalPadding = 32
	width := viewport.LayoutBounds().W - horizontalPadding
	if width <= 0 {
		width = 360
	}
	size, ink := options.Theme.FontSize, options.Theme.Text
	if size <= 0 {
		size = markdown.DefaultTheme(c.Theme()).FontSize
	}
	if ink == (mygoui.Color{}) {
		ink = c.Theme().Text
	}
	math := nativeReadingMath{renderer: renderer, window: win, width: width, size: size, ink: ink}
	options.InlineMathVersion = renderer.version<<16 | uint64(math.inlineWrap())
	options.InlineMath = math.inline
	options.DisplayMath = math.display
}

func (math nativeReadingMath) inlineWrap() int {
	return max(1, min(nativeMathAtlasWidth, int(math.width)))
}

func (math nativeReadingMath) inline(tex string, size float32) (markdown.InlineObject, bool) {
	key := workspaceMathKey{Source: tex, Size: size, Ink: math.ink, Wrap: math.inlineWrap()}
	return math.object(key), true
}

func (math nativeReadingMath) display(c *mygoui.Context, tex string) mygoui.Element {
	key := workspaceMathKey{Source: tex, Display: true, Size: math.size, Ink: math.ink, Wrap: nativeMathAtlasWidth}
	object := math.object(key)
	row := mygoui.ScrollHorizontal(c).FillWidth().MinWidth(0)
	var formula mygoui.Element
	row.Children(func() {
		mygoui.Row(c).Width(max(math.width, object.Width)).Shrink(0).Justify(mygoui.Center).Children(func() {
			formula = mygoui.RichText(c, mygoui.Span{
				Text: "\uFFFC", Size: math.size, ObjectWidth: object.Width,
				ObjectHeight: object.Height, ObjectDescent: object.Depth,
			}).Width(object.Width).Shrink(0).Label(tex).DrawObjects(func(p *mygoui.Painter, _ int, r mygoui.Rect) {
				object.Draw(p, r)
			})
			if img := math.renderer.entries[key].image; img.Image != nil && img.Valid {
				formula.Role(mygoui.RoleImage).Label("Formula: " + tex)
			}
		})
	})
	return formula
}

func (math nativeReadingMath) object(key workspaceMathKey) markdown.InlineObject {
	var width, ascent, descent float32
	if img := math.renderer.entries[key].image; img.Image != nil {
		width, ascent, descent = img.Width, img.Ascent, max(0, img.Height-img.Ascent)
		if !key.Display && width > float32(key.Wrap) {
			scale := float32(key.Wrap) / width
			width, ascent, descent = float32(key.Wrap), ascent*scale, descent*scale
		}
	} else {
		// Reserve a selectable atom from the first frame. Its position in the
		// selection stays stable when the KaTeX metrics replace this estimate.
		columns, lines := 0, 0
		for line := range strings.SplitSeq(key.Source, "\n") {
			columns = max(columns, utf8.RuneCountInString(line))
			lines++
		}
		width = min(float32(key.Wrap), max(1, float32(columns)*key.Size*0.62))
		ascent = key.Size
		descent = key.Size * (float32(max(1, lines))*1.35 - 1)
	}
	return markdown.InlineObject{
		Width: width, Height: ascent, Depth: descent,
		Draw: func(p *mygoui.Painter, r mygoui.Rect) {
			// MyGo calls object painting only within the current clip. All
			// paragraphs can measure cheaply, including those off screen.
			// Keep the cache key here so paragraph spans don't retain bitmaps.
			img, _ := math.renderer.formula(math.window, key.Source, key.Display, key.Size, key.Ink, key.Wrap)
			if img.Image != nil {
				p.Image(img.Image, r, mygoui.Contain)
				return
			}
			p.Clip(r, 0, func() {
				font := mygoui.Font{Family: visualMathMono, Size: key.Size, LineHeight: 1.35}
				layout := mygoui.ShapeText(key.Source, font, r.W)
				p.TextLayout(layout, r.X, r.Y, key.Ink.Alpha(.7))
			})
		},
	}
}
