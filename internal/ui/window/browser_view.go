package window

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/caelyreth/incipit/internal/app/litebrowser"
	"github.com/caelyreth/incipit/internal/app/markdown"
	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/caelyreth/incipit/modules/webhost"
	"github.com/egoist/mygo/ui"
)

func (a *AppState) browserPaneView(c *ui.Context, pg shell.Page, frame shell.PaneFrame) bool {
	pageID, ok := pageOf(pg.ID)
	if !ok {
		return false
	}
	bp, ok := a.browsers[pageID]
	if !ok || bp == nil {
		return false
	}
	semantic := frame.Theme
	scale := frame.UIFontSize
	if scale <= 0 {
		scale = theme.DefaultUIFontSize
	}
	k := scale / theme.DefaultUIFontSize
	animate := components.MotionEnabled(c, a.Shell.Appearance.Motion)

	if frame.Focus && c.Shortcut(ui.Cmd, ui.KeyL) {
		bp.focusAddress = true
	}
	if frame.Focus && c.Shortcut(ui.Cmd, ui.KeyD) {
		a.toggleBookmarkForPane(bp)
	}

	bp.drainFetchResult()

	bp.mu.Lock()
	mode := bp.mode
	loading := bp.loading
	loadErr := bp.loadErr
	curPage := bp.page
	canBack := bp.historyIdx > 0
	canForward := bp.historyIdx >= 0 && bp.historyIdx+1 < len(bp.history)
	if mode == browserModeWeb {
		canBack = bp.webCanBack
		canForward = bp.webCanForward
	}
	ws := bp.webSession
	webUnsupported := bp.webUnsupported
	webLoading := bp.webLoading
	webProgress := bp.webProgress
	webErr := bp.webErr
	privateMode := bp.privateMode
	if a.Shell != nil && a.Shell.OnDesk() && !a.browserOverlayActive() {
		bp.lastActive = c.Now()
	}
	bp.mu.Unlock()

	ui.Column(c.Key("browser-pane-" + pg.Column)).Fill().Background(semantic.Surface.Page).Children(func() {
		a.browserAddressBar(c, bp, pg.Column, semantic, k, animate, mode, canBack, canForward, privateMode, curPage)
		if a.Product.Toolkit.Browser.Normalized().ShowBookmarksBar {
			a.browserBookmarksBar(c, bp, pg.Column, frame, semantic, k, animate)
		}
		components.HorizontalDivider(c, semantic, components.VariantDivider)

		if mode == browserModeWeb {
			a.browserWebBody(c, bp, pg.Column, semantic, k, animate, ws, webUnsupported, webLoading, webProgress, webErr, loadErr)
			return
		}
		a.browserLiteBody(c, bp, pg.Column, frame, semantic, k, animate, loading, loadErr, curPage)
	})
	return true
}

func (a *AppState) browserAddressBar(
	c *ui.Context,
	bp *browserPane,
	colKey string,
	semantic theme.Theme,
	k float32,
	animate bool,
	mode string,
	canBack, canForward, privateMode bool,
	curPage *litebrowser.Page,
) {
	ui.Row(c.Key("br-bar-" + colKey)).WidthPercent(100).Height(36 * k).Shrink(0).
		PaddingX(8 * k).Gap(4 * k).AlignItems(ui.Center).Background(semantic.Surface.Elevated).Children(func() {
		components.IconButton{
			Key: "br-back-" + colKey, Label: locales.BrowserBack(), Tooltip: locales.BrowserBack(),
			Icon: components.IconBack.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: semantic.Icon.Muted, Disabled: !canBack,
			Animate: animate, Action: bp.goBack,
		}.View(c, semantic)

		components.IconButton{
			Key: "br-fwd-" + colKey, Label: locales.BrowserForward(), Tooltip: locales.BrowserForward(),
			Icon: components.IconChevronRight.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: semantic.Icon.Muted, Disabled: !canForward,
			Animate: animate, Action: bp.goForward,
		}.View(c, semantic)

		components.IconButton{
			Key: "br-reload-" + colKey, Label: locales.BrowserReload(), Tooltip: locales.BrowserReload(),
			Icon: components.IconRefresh.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: semantic.Icon.Muted, Animate: animate, Action: bp.reload,
		}.View(c, semantic)

		ui.Row(c.Key("br-url-box-"+colKey)).Grow(1).MinWidth(0).Height(26*k).
			PaddingX(8*k).AlignItems(ui.Center).Radius(6*k).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Children(func() {
			beforeInput := bp.addressInput
			in := ui.TextInputBase(c.Key("br-url-in-"+colKey), &bp.addressInput).
				Grow(1).MinWidth(0).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Default).
				Placeholder(locales.BrowserAddressPlaceholder()).
				Label(locales.BrowserAddressPlaceholder())
			bp.addressFocused = in.Focused()
			if bp.addressInput != beforeInput {
				bp.omnibarEditGen++
			}
			submitted := false
			in.OnTextKey(func(key ui.TextKey) bool {
				if key.Key == ui.KeyEnter {
					bp.addressInput = key.Text()
					submitted = true
					bp.navigate(bp.addressInput)
					return true
				}
				return false
			})
			if !submitted && in.Submitted() {
				bp.navigate(bp.addressInput)
			}
			if bp.focusAddress {
				bp.focusAddress = false
				in.Focus()
			}
		})

		curURL := bp.currentURL()
		_, bookmarked := a.findBookmarkByURL(curURL)
		bmColor := semantic.Icon.Muted
		bmLabel := locales.BrowserBookmarkAdd()
		if bookmarked {
			bmColor = semantic.Accent.Foreground
			bmLabel = locales.BrowserBookmarkRemove()
		}
		components.IconButton{
			Key: "br-bm-toggle-" + colKey, Label: bmLabel, Tooltip: bmLabel,
			Icon: components.IconBookmark.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: bmColor, Disabled: normalizeBookmarkURL(curURL) == "",
			Animate: animate, Action: func() { a.toggleBookmarkForPane(bp) },
		}.View(c, semantic)

		// [Lite | Web] pill
		ui.Row(c.Key("br-mode-pill-"+colKey)).Height(24*k).Padding(2*k).Gap(2*k).Radius(6*k).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).AlignItems(ui.Center).Shrink(0).Children(func() {
			liteStyle := components.SubtleButton
			webStyle := components.SubtleButton
			if mode == browserModeLite {
				liteStyle = components.PrimaryButton
			} else {
				webStyle = components.PrimaryButton
			}
			components.Button{
				Key: "br-mode-lite-" + colKey, Label: locales.BrowserModeLite(),
				Style: liteStyle, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.setMode(browserModeLite) },
			}.View(c, semantic)
			components.Button{
				Key: "br-mode-web-" + colKey, Label: locales.BrowserModeWeb(),
				Style: webStyle, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.setMode(browserModeWeb) },
			}.View(c, semantic)
		})

		privStyle := components.SubtleButton
		if privateMode {
			privStyle = components.PrimaryButton
		}
		components.Button{
			Key: "br-priv-" + colKey, Label: locales.BrowserPrivateMode(),
			Style: privStyle, Size: components.CompactButton, Animate: animate,
			Action: bp.togglePrivateMode,
		}.View(c, semantic)

		if mode == browserModeLite && curPage != nil && len(curPage.TOC) > 0 {
			components.IconButton{
				Key: "br-toc-" + colKey, Label: locales.BrowserTOC(), Tooltip: locales.BrowserTOC(),
				Icon: components.IconList.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
				IconSize: 13 * k, IconColor: semantic.Icon.Muted, Animate: animate,
				Action: func() { bp.tocOpen = !bp.tocOpen },
			}.View(c, semantic)
		}

		components.Button{
			Key: "br-clip-" + colKey, Label: locales.BrowserClip(),
			Style: components.SubtleButton, Size: components.CompactButton,
			Disabled: curPage == nil, Animate: animate,
			Action: func() {
				if _, err := bp.clipToVault(); err != nil {
					a.fail(locales.CouldntSaveFile(), err)
				}
			},
		}.View(c, semantic)

		components.IconButton{
			Key: "br-ext-" + colKey, Label: locales.BrowserOpenExternal(), Tooltip: locales.BrowserOpenExternal(),
			Icon: components.IconExport.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: semantic.Icon.Muted, Animate: animate,
			Action: func() {
				if u := bp.currentURL(); u != "" {
					a.openExternalURL(u)
				}
			},
		}.View(c, semantic)
	})
}

func (a *AppState) browserWebBody(
	c *ui.Context,
	bp *browserPane,
	colKey string,
	semantic theme.Theme,
	k float32,
	animate bool,
	ws webhost.Session,
	unsupported bool,
	webLoading bool,
	webProgress float64,
	webErr string,
	loadErr string,
) {
	if unsupported || ws == nil {
		ui.Column(c.Key("br-web-unavail-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).
			AlignItems(ui.Center).Justify(ui.Center).Gap(12 * k).Padding(24 * k).Children(func() {
			ui.Text(c, locales.BrowserWebKitUnsupported()).Font(theme.UIFontFamily).
				FontSize(13 * k).TextColor(semantic.Text.Muted)
			if loadErr != "" {
				ui.Text(c, loadErr).Font(theme.UIFontFamily).FontSize(12 * k).TextColor(semantic.Text.Muted)
			}
			components.Button{
				Key: "br-web-ext-" + colKey, Label: locales.BrowserOpenExternal(),
				Style: components.PrimaryButton, Size: components.CompactButton, Animate: animate,
				Action: func() {
					if u := bp.currentURL(); u != "" {
						a.openExternalURL(u)
					}
				},
			}.View(c, semantic)
		})
		return
	}

	// 2pt live loading progress bar beneath the address bar.
	if webLoading {
		pct := float32(webProgress)
		if pct < 0.08 {
			pct = 0.08
		}
		if pct > 1.0 {
			pct = 1.0
		}
		ui.Box(c.Key("br-web-prog-" + colKey)).WidthPercent(100).Height(2 * k).Shrink(0).
			Background(semantic.Surface.Inset).Children(func() {
			ui.Box(c.Key("br-web-prog-fill-" + colKey)).WidthPercent(pct * 100).Height(2 * k).
				Background(semantic.Accent.Foreground)
		})
	}

	errMsg := strings.TrimSpace(webErr)
	if errMsg == "" {
		errMsg = strings.TrimSpace(loadErr)
	}
	if errMsg != "" {
		ui.Row(c.Key("br-web-err-"+colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8 * k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserLoadError()).Font(theme.UIFontFamily).FontSize(12 * k).
				FontWeight(600).TextColor(semantic.Text.Heading).Shrink(0)
			ui.Text(c, errMsg).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Grow(1).MinWidth(0).SingleLine()
			components.Button{
				Key: "br-web-retry-" + colKey, Label: locales.BrowserRetry(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: bp.reload,
			}.View(c, semantic)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	}

	// Direct AppKit Overlay Host placeholder box (bypasses evil-mygo's broken
	// ui.NativeView / OpHole path while keeping Metal at native frame rate).
	bgRGB := colorRGB24(semantic.Surface.Page)
	dark := semantic.Dark
	hostBox := ui.Box(c.Key("br-web-host-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).
		Background(semantic.Surface.Page)

	bp.mu.Lock()
	bp.frameSeenGen = a.frameGen
	bp.frameThemeDark = dark
	bp.frameBgRGB = bgRGB
	if b := hostBox.Bounds(); b.W > 1 && b.H > 1 {
		bp.frameRect = b
	}
	bp.mu.Unlock()

	hostBox.Draw(func(p *ui.Painter, r ui.Rect) {
		bp.mu.Lock()
		prevRect := bp.frameRect
		bp.frameRect = r
		activeSess := bp.webSession
		activeMode := bp.mode
		wasHidden := bp.webHidden
		initialFrame := prevRect.W <= 1 || prevRect.H <= 1
		collapsed := (prevRect.W > 1 && prevRect.H > 1) && (r.W <= 1 || r.H <= 1)
		if initialFrame && activeSess == ws && activeMode == browserModeWeb && !a.browserOverlayActive() && r.W > 1 && r.H > 1 {
			bp.webHidden = false
		}
		bp.mu.Unlock()
		// Keep reconcileWebOverlays as the single writer on steady-state frames.
		// Draw only places the overlay on its initial layout frame when frameRect was empty.
		if initialFrame && activeSess == ws && activeMode == browserModeWeb && !a.browserOverlayActive() && r.W > 1 && r.H > 1 {
			_ = ws.SetPlacement(
				float64(r.X), float64(r.Y), float64(r.W), float64(r.H),
				float64(r.X), float64(r.Y), float64(r.W), float64(r.H),
				true, dark, bgRGB,
			)
			if wasHidden {
				_ = ws.SetMediaSuspended(false)
			}
		} else if collapsed {
			// Wake UI so reconcileWebOverlays hides the collapsed hostBox immediately.
			a.wakeNonBlocking()
		}
	})
}

func (a *AppState) browserLiteBody(
	c *ui.Context,
	bp *browserPane,
	colKey string,
	frame shell.PaneFrame,
	semantic theme.Theme,
	k float32,
	animate bool,
	loading bool,
	loadErr string,
	curPage *litebrowser.Page,
) {
	cfg := a.Product.Toolkit.Browser.Normalized()
	if loading && curPage == nil {
		ui.Column(c.Key("br-loading-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Text(c, locales.BrowserLoading()).Font(theme.UIFontFamily).FontSize(13 * k).TextColor(semantic.Text.Muted)
		})
		return
	}
	if loadErr != "" && curPage == nil {
		ui.Column(c.Key("br-err-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).
			AlignItems(ui.Center).Justify(ui.Center).Gap(8 * k).Padding(24 * k).Children(func() {
			ui.Text(c, locales.BrowserLoadError()).Font(theme.UIFontFamily).FontSize(14 * k).FontWeight(600).TextColor(semantic.Text.Heading)
			ui.Text(c, loadErr).Font(theme.UIFontFamily).FontSize(12 * k).TextColor(semantic.Text.Muted)
			components.Button{
				Key: "br-err-web-" + colKey, Label: locales.BrowserSwitchToWeb(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.setMode(browserModeWeb) },
			}.View(c, semantic)
		})
		return
	}
	if curPage == nil {
		ui.Column(c.Key("br-empty-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Text(c, locales.BrowserAddressPlaceholder()).Font(theme.UIFontFamily).FontSize(13 * k).TextColor(semantic.Text.Muted)
		})
		return
	}

	bp.mu.Lock()
	authReturning := bp.authReturning
	authRetryFailed := bp.authRetryFailed
	bp.mu.Unlock()

	if authReturning {
		ui.Row(c.Key("br-auth-ret-"+colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8 * k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserAuthReturning()).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Grow(1).MinWidth(0)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	} else if curPage.BotChallenge {
		ui.Row(c.Key("br-bot-banner-"+colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8 * k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserBotChallengeBanner()).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Grow(1).MinWidth(0)
			components.Button{
				Key: "br-bot-web-" + colKey, Label: locales.BrowserAuthOpenWeb(),
				Style: components.PrimaryButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.switchToWebURL(curPage.FinalURL) },
			}.View(c, semantic)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	} else if authRetryFailed && !bp.isAuthDomainDismissed(curPage.AuthDomain) {
		ui.Row(c.Key("br-auth-fail-"+colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8 * k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserAuthStillWalled()).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Grow(1).MinWidth(0)
			components.Button{
				Key: "br-auth-fail-web-" + colKey, Label: locales.BrowserAuthOpenWeb(),
				Style: components.PrimaryButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.switchToWebURL(curPage.FinalURL) },
			}.View(c, semantic)
			components.Button{
				Key: "br-auth-fail-dismiss-" + colKey, Label: locales.BrowserDismiss(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.dismissAuthDomain(curPage.AuthDomain) },
			}.View(c, semantic)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	} else if curPage.AuthRequired && !bp.isAuthDomainDismissed(curPage.AuthDomain) {
		domain := curPage.AuthDomain
		if domain == "" {
			if u, err := url.Parse(curPage.FinalURL); err == nil {
				domain = u.Host
			}
		}
		ui.Row(c.Key("br-auth-banner-"+colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8 * k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserAuthBanner(domain)).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Default).Grow(1).MinWidth(0)
			components.Button{
				Key: "br-auth-signin-" + colKey, Label: locales.BrowserAuthSignIn(),
				Style: components.PrimaryButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.startAuthSignIn(curPage.FinalURL) },
			}.View(c, semantic)
			components.Button{
				Key: "br-auth-openweb-" + colKey, Label: locales.BrowserAuthOpenWeb(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.switchToWebURL(curPage.FinalURL) },
			}.View(c, semantic)
			components.Button{
				Key: "br-auth-dismiss-" + colKey, Label: locales.BrowserDismiss(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.dismissAuthDomain(domain) },
			}.View(c, semantic)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	}

	if curPage.NeedsJS && cfg.SuggestWebForJS {
		ui.Row(c.Key("br-js-banner-"+colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8 * k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserNeedsJSBanner()).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Grow(1).MinWidth(0)
			components.Button{
				Key: "br-js-switch-" + colKey, Label: locales.BrowserSwitchToWeb(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.setMode(browserModeWeb) },
			}.View(c, semantic)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	}

	if len(curPage.Videos) > 0 {
		ui.Column(c.Key("br-videos-"+colKey)).WidthPercent(100).Padding(8*k, 16*k, 8*k, 16*k).
			Gap(6 * k).Shrink(0).Children(func() {
			for i, v := range curPage.Videos {
				vid := v
				ui.Row(c.Key(fmt.Sprintf("br-vid-%s-%d", colKey, i))).WidthPercent(100).
					Padding(8*k, 12*k, 8*k, 12*k).Gap(10*k).AlignItems(ui.Center).Radius(8*k).
					Background(semantic.Surface.Elevated).Border(1, semantic.Border.Variant).Children(func() {
					if thumbURL := strings.TrimSpace(vid.ThumbnailURL); thumbURL != "" && cfg.Images != appsettings.BrowserImagesOff {
						bm, isLoading, _ := bp.thumbState(thumbURL, cfg.Images == appsettings.BrowserImagesAuto)
						if bm != nil {
							ui.Box(c.Key(fmt.Sprintf("br-vid-thumb-%s-%d", colKey, i))).Size(96*k, 54*k).
								Radius(6 * k).Clip().Shrink(0).Background(semantic.Surface.Inset).Children(func() {
								ui.Image(c, bm).WidthPercent(100).HeightPercent(100).Fit(ui.Cover)
							})
						} else if cfg.Images == appsettings.BrowserImagesClick && !isLoading {
							tb := ui.ButtonBase(c.Key(fmt.Sprintf("br-vid-thumb-btn-%s-%d", colKey, i))).
								Size(96*k, 54*k).Radius(6*k).Shrink(0).
								AlignItems(ui.Center).Justify(ui.Center).
								Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).
								FocusRing(false).KeepFocus().Label(locales.BrowserVideoPlayHere())
							if tb.Clicked() {
								bp.requestThumb(thumbURL)
							}
							tb.Children(func() {
								ui.Icon(c, components.IconGlobe.SVG()).FontSize(16 * k).TextColor(semantic.Icon.Muted)
							})
						}
					}
					label := strings.TrimSpace(vid.Title)
					if label == "" {
						label = vid.WatchURL
					}
					ui.Text(c, label).Font(theme.UIFontFamily).FontSize(12.5 * k).
						FontWeight(500).TextColor(semantic.Text.Default).Grow(1).MinWidth(0).SingleLine()
					components.Button{
						Key: fmt.Sprintf("br-vid-play-%s-%d", colKey, i), Label: locales.BrowserVideoPlayHere(),
						Style: components.PrimaryButton, Size: components.CompactButton, Animate: animate,
						Action: func() {
							target := vid.WatchURL
							if target == "" {
								target = vid.EmbedURL
							}
							if cfg.WebEscalation == appsettings.BrowserEscalationSystem {
								a.openExternalURL(target)
								return
							}
							bp.switchToWebURL(target)
						},
					}.View(c, semantic)
					components.Button{
						Key: fmt.Sprintf("br-vid-ext-%s-%d", colKey, i), Label: locales.BrowserVideoOpenExternal(),
						Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
						Action: func() {
							target := vid.WatchURL
							if target == "" {
								target = vid.EmbedURL
							}
							a.openExternalURL(target)
						},
					}.View(c, semantic)
				})
			}
		})
	}

	ui.Row(c.Key("br-content-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).Children(func() {
		if bp.tocOpen && len(curPage.TOC) > 0 {
			ui.Column(c.Key("br-toc-side-" + colKey)).Width(200 * k).FillHeight().Shrink(0).
				Padding(10 * k).Gap(4 * k).Background(semantic.Surface.Elevated).Children(func() {
				ui.Text(c, locales.BrowserTOC()).Font(theme.UIFontFamily).FontSize(11.5 * k).
					FontWeight(600).TextColor(semantic.Text.Muted).SingleLine()
				for i, item := range curPage.TOC {
					heading := item.Title
					indent := float32(max(0, item.Level-1)) * 10 * k
					rowBtn := ui.ButtonBase(c.Key(fmt.Sprintf("br-toc-i-%s-%d", colKey, i))).
						WidthPercent(100).Padding(3*k, 6*k, 3*k, 6*k+indent).Radius(5 * k).
						FocusRing(false).KeepFocus().Label(heading)
					if rowBtn.Clicked() && bp.readerEl != nil {
						bp.readerEl.ScrollToHeadingStatus(heading)
					}
					rowBtn.Children(func() {
						ui.Text(c, heading).Font(theme.UIFontFamily).FontSize(12 * k).
							TextColor(semantic.Text.Default).SingleLine()
					})
				}
			})
			components.VerticalDivider(c, semantic)
		}

		bp.ensureReaderElement(curPage.Markdown, curPage.FinalURL)
		if bp.readerEl != nil {
			el := bp.readerEl
			el.ReadOnlyReader = true
			el.Theme = semantic
			el.Prose = a.Shell.Settings.Prose()
			el.UIFontSize = k * theme.DefaultUIFontSize
			el.CodeLineNumbers = a.Product.CodeLineNumbers
			el.Top = 20 * k
			el.Bottom = 48 * k
			el.LayoutWidth = max(240, frame.Width)
			if bp.tocOpen && len(curPage.TOC) > 0 {
				el.LayoutWidth = max(200, el.LayoutWidth-200*k)
			}
			measure := min(float32(680), max(240, el.LayoutWidth-48*k))
			el.Inset = max(20*k, (el.LayoutWidth-measure)/2)
			ui.Box(c.Key("br-reader-" + colKey)).Grow(1).MinWidth(0).FillHeight().Clip().Children(func() {
				el.View(c)
			})
		}
	})
}

func (bp *browserPane) ensureReaderElement(mdText, baseRaw string) {
	if bp.readerEl != nil && bp.readerMarkdown == mdText {
		return
	}
	parsed, err := markdown.ParseDocument([]byte(mdText))
	if err != nil || parsed == nil || parsed.Snapshot == nil {
		return
	}
	if bp.readerEl != nil {
		bp.readerEl.Editor.Close()
		bp.readerEl = nil
	}
	eng := engine.New(parsed.Snapshot, bp.app.Product.Program, engine.Options{})
	bp.app.nextView++
	ed := page.NewEditor(eng, bp.app.nextView)
	el := page.NewElement(ed)
	el.ReadOnlyReader = true
	el.OnFollowLink = func(click page.LinkClick) {
		target := strings.TrimSpace(click.URL)
		if target == "" {
			target = strings.TrimSpace(click.Target)
		}
		if target == "" {
			return
		}
		if strings.HasPrefix(target, "#") {
			el.ScrollToHeadingStatus(strings.TrimPrefix(target, "#"))
			return
		}
		if base, err := url.Parse(baseRaw); err == nil {
			if ref, rerr := url.Parse(target); rerr == nil {
				target = base.ResolveReference(ref).String()
			}
		}
		bp.navigate(target)
	}
	bp.readerEngine = eng
	bp.readerEl = el
	bp.readerMarkdown = mdText
}

func (bp *browserPane) thumbState(thumbURL string, autoFetch bool) (*ui.Bitmap, bool, bool) {
	u := strings.TrimSpace(thumbURL)
	if u == "" {
		return nil, false, false
	}
	bp.mu.Lock()
	th := bp.thumbs[u]
	if th != nil {
		bm, loading, failed := th.bitmap, th.loading, th.failed
		bp.mu.Unlock()
		return bm, loading, failed
	}
	bp.mu.Unlock()
	if autoFetch {
		bp.requestThumb(u)
		return nil, true, false
	}
	return nil, false, false
}

func (bp *browserPane) requestThumb(thumbURL string) {
	u := strings.TrimSpace(thumbURL)
	parsed, err := url.Parse(u)
	if err != nil || (strings.ToLower(parsed.Scheme) != "http" && strings.ToLower(parsed.Scheme) != "https") {
		return
	}
	bp.mu.Lock()
	if bp.thumbs == nil {
		bp.thumbs = map[string]*browserThumb{}
	}
	if _, exists := bp.thumbs[u]; exists {
		bp.mu.Unlock()
		return
	}
	for len(bp.thumbOrder) >= maxBrowserThumbCache {
		oldest := bp.thumbOrder[0]
		bp.thumbOrder = bp.thumbOrder[1:]
		if prev := bp.thumbs[oldest]; prev != nil && prev.bitmap != nil {
			prev.bitmap.ReleasePixels()
		}
		delete(bp.thumbs, oldest)
	}
	entry := &browserThumb{loading: true}
	bp.thumbs[u] = entry
	bp.thumbOrder = append(bp.thumbOrder, u)
	transport := bp.app.browserTransport
	bp.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), browserThumbTimeout)
		defer cancel()
		hc := &http.Client{Timeout: browserThumbTimeout, Transport: transport}
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if rerr != nil {
			bp.finishThumb(u, nil)
			return
		}
		resp, derr := hc.Do(req)
		if derr != nil || resp == nil {
			bp.finishThumb(u, nil)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			bp.finishThumb(u, nil)
			return
		}
		raw, ierr := io.ReadAll(io.LimitReader(resp.Body, maxBrowserThumbBytes+1))
		if ierr != nil || len(raw) == 0 || len(raw) > maxBrowserThumbBytes {
			bp.finishThumb(u, nil)
			return
		}
		bm, berr := ui.DecodeBitmapScaled(raw, 320)
		if berr != nil {
			bp.finishThumb(u, nil)
			return
		}
		bp.finishThumb(u, bm)
	}()
}

func (bp *browserPane) finishThumb(thumbURL string, bm *ui.Bitmap) {
	bp.mu.Lock()
	th := bp.thumbs[thumbURL]
	if th == nil {
		bp.mu.Unlock()
		if bm != nil {
			bm.ReleasePixels()
		}
		return
	}
	th.loading = false
	th.bitmap = bm
	th.failed = bm == nil
	bp.mu.Unlock()
	if bp.app != nil {
		bp.app.wakeNonBlocking()
	}
}
