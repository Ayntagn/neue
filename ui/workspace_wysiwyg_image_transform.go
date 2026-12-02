package ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"cyberwriter/internal/core/workspace"
	"cyberwriter/ui/wysiwyg"
	mygoui "github.com/egoist/mygo/ui"
)

type visualImageEditor struct {
	open         bool
	scale, width string
	problem      string
}

func visualImageFrameSize(picture *wysiwyg.Image, width, height float32) (float32, float32) {
	if picture.WikiHeight > 0 {
		width, height = float32(picture.WikiWidth), float32(picture.WikiHeight)
	}
	if picture.SwapsAxes() {
		return height, width
	}
	return width, height
}

func transformedVisualImageSize(picture *wysiwyg.Image, naturalW, naturalH, available float32) (width, height float32) {
	transform := picture.ImageTransform
	explicitFrame := picture.WikiHeight > 0
	frameW, frameH := float64(naturalW), float64(naturalH)
	fitWidth := float64(available)
	if explicitFrame {
		frameW, frameH = float64(picture.WikiWidth), float64(picture.WikiHeight)
		// Constrain only the layout width. Rotation and scaling use the
		// original authored frame.
		fitWidth = math.Inf(1)
	} else if picture.WikiWidth > 0 && !picture.HasTransform() {
		transform.Ratio = float64(picture.WikiWidth) / float64(naturalW)
	}
	x, y := transform.DisplaySize(frameW, frameH, fitWidth)
	return min(available, float32(x)), float32(y)
}

func drawTransformedVisualBitmap(p *mygoui.Painter, bounds mygoui.Rect, bitmap *mygoui.Bitmap,
	transform wysiwyg.ImageTransform, fit mygoui.Fit) {
	if transform.Rotation == 0 {
		p.Image(bitmap, bounds, fit)
		return
	}
	cx, cy := bounds.X+bounds.W/2, bounds.Y+bounds.H/2
	width, height := bounds.W, bounds.H
	if transform.SwapsAxes() {
		width, height = height, width
	}
	local := mygoui.Rect{X: cx - width/2, Y: cy - height/2, W: width, H: height}
	p.Clip(bounds, 0, func() {
		p.Transform(mygoui.Rotation(float32(transform.Rotation)), cx, cy, func() {
			p.Image(bitmap, local, fit)
		})
	})
}

func (w *workspaceWYSIWYG) drawImageTransformControls(c *mygoui.Context, app *workspaceWindow, state *visualImageInput,
	offset int, right, top float32, size visualImageGeometry) {
	form := &state.editor
	widthLabel := app.tr("Width (px)", "宽度（px）")
	initialWidth := max(1, int(math.Round(float64(size.width))))
	effectiveTransform := func() wysiwyg.ImageTransform {
		picture := state.picture
		transform := picture.ImageTransform
		if widthOnlyWikiImage(picture) && picture.WikiWidth > 0 && !picture.HasTransform() {
			transform.Ratio = float64(picture.WikiWidth) / float64(size.frameWidth)
		}
		return transform
	}
	anchor := chromeButtonIcon(c.Key("edit image"), "slider.horizontal.3", "Edit image", func() {
		if !w.editable(app) {
			return
		}
		if form.open {
			form.open = false
			return
		}
		w.commitImageCaption(app, offset, state)
		w.session.Document.SetSelection(offset, offset+1)
		*form = visualImageEditor{
			open: true, width: strconv.Itoa(initialWidth),
			scale: strconv.FormatFloat(effectiveTransform().Ratio*100, 'f', -1, 64),
		}
	}, 20, w.math.appearance.surface).Absolute().Right(right).Top(top).Size(32, 32).Radius(16).
		Background(w.math.appearance.ink.Alpha(.6)).KeepFocus()

	commit := func(transform wysiwyg.ImageTransform) {
		form.open = false
		if !w.editable(app) {
			return
		}
		if next, ok := w.session.TransformImage(offset, state.picture, transform); ok {
			state.picture = next
			w.sync(app)
		}
		w.focus = true
	}
	rotate := func(degrees int) {
		transform := effectiveTransform()
		transform.Rotation = (transform.Rotation + degrees + 360) % 360
		commit(transform)
	}
	apply := func() {
		percent, err := strconv.ParseFloat(strings.TrimSpace(form.scale), 64)
		if err != nil || !(percent >= 1 && percent <= 1000) {
			form.problem = app.tr("Enter a percentage from 1 to 1000.", "请输入 1 到 1000 的百分比。")
			return
		}
		transform := state.picture.ImageTransform
		transform.Ratio = percent / 100
		if widthOnlyWikiImage(state.picture) {
			form.open = false
			if transform.Ratio != effectiveTransform().Ratio {
				width := max(1, int(math.Round(float64(size.frameWidth)*transform.Ratio)))
				w.commitImageWidth(app, state, offset, width, size.frameWidth)
			}
			w.focus = true
			return
		}
		commit(transform)
	}
	applyWidth := func() {
		width, height := workspace.ParseImageSize(form.width)
		if width <= 0 || height != 0 {
			form.problem = app.tr("Enter a positive whole number for width.", "请输入大于零的整数宽度。")
			return
		}
		form.open = false
		if width != initialWidth {
			w.commitImageWidth(app, state, offset, width, size.frameWidth)
		}
		w.focus = true
	}
	reset := func() {
		if widthOnlyWikiImage(state.picture) && state.picture.WikiWidth > 0 {
			form.open = false
			w.commitImageWidth(app, state, offset, max(1, int(math.Round(float64(size.frameWidth)))), size.frameWidth)
			w.focus = true
			return
		}
		commit(wysiwyg.ImageTransform{Ratio: 1})
	}

	mygoui.PopoverBase(c.Key("image edit panel"), anchor, &form.open, func(panel mygoui.Element) {
		panel.AttachTo(anchor, mygoui.AnchorBottomEnd, mygoui.AnchorTopEnd).Margin(6, 0, 0).
			Width(228).Padding(10).Radius(8).Role(mygoui.RolePopup).Label("Edit image").
			Background(c.Theme().Surface).Border(1, c.Theme().TextMuted.Alpha(.2)).
			Shadow(0, 2, 6, 0, mygoui.RGBA(0, 0, 0, .18))
		mygoui.Column(c).FillWidth().Gap(8).Children(func() {
			mygoui.Row(c).FillWidth().Gap(6).Children(func() {
				mygoui.Button(c, "Rotate Left").Grow(1).OnClick(func() { rotate(-90) })
				mygoui.Button(c, "Rotate Right").Grow(1).OnClick(func() { rotate(90) })
			})
			mygoui.Text(c, widthLabel).Role(mygoui.RoleNone).IgnoreInput(true)
			mygoui.Row(c).FillWidth().Gap(6).Children(func() {
				mygoui.TextInput(c, &form.width).Label(widthLabel).Width(70).OnChange(func() { form.problem = "" }).OnSubmit(applyWidth)
				mygoui.Button(c, app.tr("Apply Width", "应用宽度")).Grow(1).OnClick(applyWidth)
			})
			mygoui.Text(c, "Scale (%)").Role(mygoui.RoleNone).IgnoreInput(true)
			mygoui.Row(c).FillWidth().Gap(6).Children(func() {
				mygoui.TextInput(c, &form.scale).Label("Scale (%)").Width(70).OnChange(func() { form.problem = "" }).OnSubmit(apply)
				mygoui.Button(c, "Apply Size").Grow(1).OnClick(apply)
			})
			if form.problem != "" {
				mygoui.Text(c, form.problem).Role(mygoui.RoleAlert).FontSize(11).FillWidth().TextColor(c.Theme().TextMuted)
			}
			mygoui.Button(c, "Reset Image").FillWidth().OnClick(reset)
		})
	})
}

func widthOnlyWikiImage(picture *wysiwyg.Image) bool {
	return picture.Wiki && picture.WikiHeight == 0 && picture.Rotation == 0
}

func (w *workspaceWYSIWYG) commitImageWidth(app *workspaceWindow, state *visualImageInput, offset, width int, frameWidth float32) {
	if !w.editable(app) {
		return
	}
	var next *wysiwyg.Image
	var ok bool
	if widthOnlyWikiImage(state.picture) {
		next, ok = w.session.ResizeWikiImageWidth(offset, state.picture, width)
	} else {
		transform := state.picture.ImageTransform
		transform.Ratio = float64(width) / float64(frameWidth)
		next, ok = w.session.TransformImage(offset, state.picture, transform)
	}
	if ok {
		state.picture = next
		w.session.Document.SetSelection(offset, offset+1)
		w.sync(app)
		w.focus = true
	}
}

func (w *workspaceWYSIWYG) drawImageWidthGrip(c *mygoui.Context, app *workspaceWindow, state *visualImageInput, offset int, size visualImageGeometry) {
	const hit = 18
	left := (size.available - size.width) / 2
	corner := mygoui.Box(c.Key("image width grip")).Absolute().Left(left+max(0, size.width-hit)).
		Top(max(0, size.height-hit)).Size(hit, hit).Cursor(mygoui.CursorResizeEW).
		KeepFocus().Role(mygoui.RoleButton).Label(app.tr("Resize image width", "调整图片宽度"))
	colors := w.math.appearance
	corner.Draw(func(p *mygoui.Painter, r mygoui.Rect) {
		box := mygoui.Rect{X: r.X + 2, Y: r.Y + 2, W: r.W - 4, H: r.H - 4}
		p.Fill(box, colors.surface.Alpha(.94), 4)
		p.Stroke(box, colors.accent, 4, 1)
	})
	w.bindImageResize(c, app, corner, state, offset, size, true)
	if w.imageResize.picture == state.picture {
		mygoui.Row(c.Key("image dimensions")).Absolute().Left(left+4).Top(max(3, size.height-26)).
			Padding(3, 6).Radius(5).Background(colors.surface.Alpha(.94)).IgnoreInput(true).
			Children(func() {
				mygoui.Text(c, fmt.Sprintf("%.0f × %.0f px", size.width, size.height)).FontSize(11).TextColor(colors.ink)
			})
	}
}

func (w *workspaceWYSIWYG) bindImageResize(c *mygoui.Context, app *workspaceWindow, grip mygoui.Element,
	state *visualImageInput, offset int, size visualImageGeometry, horizontal bool) {
	handle := mygoui.Local(grip, "image resize handle", func() mygoui.Handle { return mygoui.Handle{} })
	grip.Bind(handle).HandleInput(func(event mygoui.InputEvent) bool {
		drag := &w.imageResize
		bounds := handle.Bounds(c)
		position, changePerPoint := bounds.Y+event.Y, size.frameWidth/size.frameHeight
		if horizontal {
			// The image stays centered, so the right edge moves half as
			// far as its width changes.
			position, changePerPoint = bounds.X+event.X, 2
		}
		switch event.Kind {
		case mygoui.InputPointerDown:
			if event.Button != 0 || !w.editable(app) {
				return false
			}
			w.commitImageCaption(app, offset, state)
			original := size.width
			if state.picture.WikiHeight > 0 {
				// An authored frame's height is kept when its width is clipped.
				original = size.height * size.frameWidth / size.frameHeight
			}
			*drag = visualImageResize{picture: state.picture, press: position, original: original, width: original}
			w.session.Document.SetSelection(offset, offset+1)
		case mygoui.InputPointerMove, mygoui.InputPointerUp:
			if drag.picture != state.picture {
				return false
			}
			limit := max(drag.original, min(size.available, 4096*size.frameWidth/size.frameHeight))
			target := min(limit, max(1, drag.original+(position-drag.press)*changePerPoint))
			if math.Abs(float64(target-drag.original)) < .5 {
				drag.width = drag.original
			} else {
				drag.width = float32(math.Round(float64(target)))
			}
			if event.Kind == mygoui.InputPointerUp {
				changed, width := drag.width != drag.original, int(drag.width)
				*drag = visualImageResize{}
				if changed && !event.Canceled {
					w.commitImageWidth(app, state, offset, width, size.frameWidth)
				}
			}
		default:
			return false
		}
		return true
	})
}
