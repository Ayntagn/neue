package ui

import (
	"github.com/egoist/mygo/plugins/glass"
	mygoui "github.com/egoist/mygo/ui"
)

const glassScrollEdgeHeight float32 = 16

var overlayGlassTransition = mygoui.ElementTransition{
	Animation: &mygoui.Snappy,
	Enter:     &mygoui.Motion{Y: -8, Scale: 0.97},
	Exit:      &mygoui.Motion{Y: -6, Scale: 0.98},
}

func (app *workspaceWindow) windowMaterial() string {
	if app == nil || app.preferences == nil {
		return windowMaterialFrosted
	}
	return normalizedWindowMaterial(app.preferences.WindowMaterial)
}

func (app *workspaceWindow) glassEnabled(c *mygoui.Context) bool {
	if c == nil {
		return false
	}
	prefs := c.Preferences()
	if prefs.ReduceTransparency || prefs.HighContrast {
		return false
	}
	return app.windowMaterial() != windowMaterialSolid
}

func (app *workspaceWindow) glassStyle() glass.Style {
	if app.windowMaterial() == windowMaterialClearGlass {
		return glass.Clear
	}
	return glass.Regular
}

func (app *workspaceWindow) isDarkGlass(c *mygoui.Context) bool {
	if c != nil && c.Theme().Dark {
		return true
	}
	return app != nil && app.blackout
}

func (app *workspaceWindow) applyOverlayGlass(c *mygoui.Context, el mygoui.Element, fallbackFill mygoui.Color, radius float32) {
	dark := app.isDarkGlass(c)
	shadowAlpha := float32(0.18)
	contactAlpha := float32(0.08)
	if dark {
		shadowAlpha = 0.34
		contactAlpha = 0.22
	}
	el.Radius(radius).
		Shadow(0, 18, 44, 0, mygoui.RGBA(0, 0, 0, shadowAlpha)).
		Shadow(0, 4, 12, 0, mygoui.RGBA(0, 0, 0, contactAlpha)).
		Transition(overlayGlassTransition)
	if !app.glassEnabled(c) {
		el.Background(fallbackFill).Border(1, c.Theme().Border)
		return
	}
	style := app.glassStyle()
	tintAlpha := float32(0.56)
	if style == glass.Clear {
		tintAlpha = 0.28
	} else if dark {
		tintAlpha = 0.62
	}
	el.Material(glass.Glass{
		Style:   style,
		Clarity: 0.5,
		Tint:    fallbackFill.Alpha(tintAlpha),
		Native:  false,
	})
	if dark {
		el.InsetShadow(0, 1, 0, 0, mygoui.RGBA(255, 255, 255, 0.12))
	}
}

func (app *workspaceWindow) applyFloatingGlassPill(c *mygoui.Context, el mygoui.Element, fallbackFill mygoui.Color, radius float32, interactive bool) {
	dark := app.isDarkGlass(c)
	el.Radius(radius)
	if !app.glassEnabled(c) {
		shadowAlpha := float32(0.15)
		if dark {
			shadowAlpha = 0.28
		}
		el.Background(fallbackFill).Border(1, c.Theme().Border).
			Shadow(0, 2, 8, 0, mygoui.RGBA(0, 0, 0, shadowAlpha))
		return
	}
	style := app.glassStyle()
	tintAlpha := float32(0.45)
	if style == glass.Clear {
		tintAlpha = 0.22
	}
	el.Material(glass.Glass{
		Style:       style,
		Interactive: interactive,
		Tint:        fallbackFill.Alpha(tintAlpha),
		Native:      false,
	})
	if dark {
		el.InsetShadow(0, 1, 0, 0, mygoui.RGBA(255, 255, 255, 0.12)).
			Shadow(0, 4, 14, 0, mygoui.RGBA(0, 0, 0, 0.28))
	} else {
		el.InsetShadow(0, 1, 0, 0, mygoui.RGBA(255, 255, 255, 0.35)).
			Shadow(0, 4, 14, 0, mygoui.RGBA(0, 0, 0, 0.14))
	}
}

// glassScrollEdge renders a soft top/bottom scroll-edge fade.
// Keeping Hard: false ensures glass.ScrollEdge emits only a lightweight
// LinearGradient OpFill with zero persistent scene.OpEffect backdrop pass.
func (app *workspaceWindow) glassScrollEdge(c *mygoui.Context, bg mygoui.Color, bottom bool) {
	if !app.glassEnabled(c) {
		return
	}
	edge := mygoui.Box(c).Absolute().Left(0).Right(0).Height(glassScrollEdgeHeight).
		PassThrough().Role(mygoui.RoleNone).
		Material(glass.ScrollEdge{Hard: false, Bottom: bottom, Background: bg})
	if bottom {
		edge.Bottom(0)
	} else {
		edge.Top(0)
	}
}

func (app *workspaceWindow) paintScrollEdge(c *mygoui.Context, scroll mygoui.Element, bg mygoui.Color, bottom bool) {
	if !app.glassEnabled(c) || scroll == (mygoui.Element{}) {
		return
	}
	edgeMaterial := glass.ScrollEdge{Hard: false, Bottom: bottom, Background: bg}
	scroll.DrawOver(func(p *mygoui.Painter, r mygoui.Rect) {
		h := min(glassScrollEdgeHeight, r.H)
		if h <= 0 || r.W <= 0 {
			return
		}
		edge := mygoui.Rect{X: r.X, Y: r.Y, W: r.W, H: h}
		if bottom {
			edge.Y = r.Y + r.H - h
		}
		edgeMaterial.PaintMaterial(p, edge, [4]float32{})
	})
}
