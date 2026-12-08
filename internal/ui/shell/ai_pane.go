package shell

import (
	"fmt"
	"strings"

	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

type aiState struct {
	open       bool
	draft      string
	focused    bool
	focusInput bool
	scroll     ui.ScrollState
}

// aiPaneWidth returns the quiet Desk split width for the AI Workspace pane.
func aiPaneWidth(totalW, k float32) float32 {
	w := totalW * 0.32
	lo, hi := float32(310)*k, float32(430)*k
	if w < lo {
		w = lo
	}
	if w > hi {
		w = hi
	}
	if maxAllowed := totalW * 0.48; w > maxAllowed {
		w = maxAllowed
	}
	return w
}

// aiPaneView draws the quiet AI Workspace + Local Vault RAG Desk pane (⌘J),
// styled strictly in Incipit's Starfield/Daybreak tokens: semantic.Surface.Page,
// 1pt hairline separator, serif assistant prose, sans secondary user turns,
// and clickable [[wikilink]] citation chips.
func (s *State) aiPaneView(c *ui.Context, semantic theme.Theme, x, y, w, h, k float32, animate bool) {
	if !s.ai.open || w <= 0 || h <= 0 {
		return
	}
	pane := ui.Column(c).Key("ai-workspace-pane").Absolute().
		Left(x).Top(y).Width(w).Height(h).
		Background(semantic.Surface.Page).
		Role(ui.RoleRegion).Label(locales.CommandAIWorkspace())

	proseFamily := s.Settings.Prose().Family
	if proseFamily == "" {
		proseFamily = theme.ProseFontFamily
	}

	var msgs []AIMessage
	if s.AIMessages != nil {
		msgs = s.AIMessages()
	}
	busy := s.AIBusy != nil && s.AIBusy()
	provider := ""
	if s.AIProvider != nil {
		provider = s.AIProvider()
	}
	ragCount := 0
	if s.AIRAGCount != nil {
		ragCount = s.AIRAGCount()
	}

	pane.Children(func() {
		// 1pt left hairline divider.
		ui.Box(c).Key("ai-left-rule").Absolute().Left(0).Top(0).Width(1).Height(h).
			Background(semantic.Border.Variant).IgnoreInput(true)
		// Quiet pane head matching Incipit's sheetHead restraint.
		headH := float32(40) * k
		ui.Row(c).Key("ai-head").WidthPercent(100).Height(headH).Shrink(0).
			PaddingX(16 * k).AlignItems(ui.Center).Gap(8 * k).Children(func() {
			ui.Icon(c, components.IconPencilSpark.SVG()).FontSize(14 * k).TextColor(semantic.Icon.Muted)
			components.CenteredLabel(c, locales.CommandAIWorkspace(), theme.TextSmall, semantic.Text.Heading)
			if ragCount > 0 {
				components.CenteredLabel(c, locales.AiNotesCount(ragCount), theme.TextXSmall, semantic.Text.Muted).FontFeatures("tnum")
			}
			ui.Box(c).Grow(1)
			if len(msgs) > 0 && s.AIClear != nil {
				clr := ui.ButtonBase(c.Key("ai-clear")).PaddingX(6*k).PaddingY(3*k).Radius(5*k).
					FocusRing(false).KeepFocus().Label(locales.AiClearConversation())
				ch := components.HoverAmount(clr, clr.Hovered(), animate)
				clr.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, ch))
				if clr.Clicked() {
					s.AIClear()
				}
				clr.Children(func() {
					ui.Text(c, locales.Clear()).Font(theme.UIFontFamily).FontSize(11 * k).TextColor(semantic.Text.Muted)
				})
			}
			closeBtn := ui.ButtonBase(c.Key("ai-close")).Size(24*k, 24*k).Radius(5*k).
				AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).KeepFocus().Label(locales.AiCloseWorkspace())
			xh := components.HoverAmount(closeBtn, closeBtn.Hovered(), animate)
			closeBtn.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, xh))
			if closeBtn.Clicked() {
				s.HideAI()
			}
			closeBtn.Children(func() {
				ui.Icon(c, components.IconClose.SVG()).FontSize(12 * k).TextColor(semantic.Icon.Muted)
			})
		})

		components.HorizontalDivider(c, semantic, components.VariantDivider)

		// Conversation transcript.
		ui.Scroll(c).Key("ai-messages").WidthPercent(100).Grow(1).MinHeight(0).
			TrackScroll(&s.ai.scroll).Children(func() {
			ui.Column(c).Key("ai-messages-col").WidthPercent(100).Padding(16 * k).Gap(16 * k).Children(func() {
				if len(msgs) == 0 {
					ui.Column(c).Key("ai-empty").WidthPercent(100).Padding(24*k, 0, 0, 0).Gap(8 * k).Children(func() {
						ui.Text(c, locales.AiEmptyTitle()).Font(proseFamily).FontSize(16 * k).
							TextColor(semantic.Text.Heading)
						sub := locales.AiEmptySubtitleLocal()
						if provider != "" {
							sub = locales.AiEmptySubtitleConnected(provider)
						}
						ui.Text(c, sub).Font(theme.UIFontFamily).FontSize(12.5 * k).
							TextColor(semantic.Text.Muted)
					})
					return
				}
				for i, msg := range msgs {
					s.aiMessageView(c, semantic, proseFamily, i, msg, k, animate)
				}
			})
		})

		components.HorizontalDivider(c, semantic, components.VariantDivider)
		// Quiet bottom composer with 32pt bottom inset for status clearance.
		ui.Column(c).Key("ai-composer").WidthPercent(100).Shrink(0).
			Padding(12*k, 12*k, 32*k, 12*k).Gap(6 * k).Children(func() {
			row := ui.Row(c).Key("ai-input-row").WidthPercent(100).AlignItems(ui.Center).Gap(8 * k).
				PaddingX(10 * k).PaddingY(8 * k).Radius(8 * k).
				Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant)
			var input ui.Element
			row.Children(func() {
				input = ui.TextInputBase(c.Key("ai-input"), &s.ai.draft).
					Grow(1).MinWidth(0).Font(theme.UIFontFamily).
					FontSize(13.5 * k).TextColor(semantic.Text.Default).
					Placeholder(locales.AiInputPlaceholder()).Label(locales.AiInputLabel())
				input.OnTextKey(func(key ui.TextKey) bool {
					if key.Key == ui.KeyEnter && key.Mods == 0 {
						s.submitAI()
						return true
					}
					if key.Key == ui.KeyEscape {
						s.HideAI()
						return true
					}
					return false
				})
				if s.ai.focusInput {
					s.ai.focusInput = false
					input.Focus()
				}
				sendBtn := ui.ButtonBase(c.Key("ai-send")).PaddingX(10*k).PaddingY(4*k).Radius(6*k).
					Shrink(0).FocusRing(false).KeepFocus().Label(locales.AiSend()).Disabled(busy || strings.TrimSpace(s.ai.draft) == "")
				sh := components.HoverAmount(sendBtn, sendBtn.Hovered(), animate)
				sendBtn.Background(components.Blend(semantic.GhostElement.Background, semantic.Accent.Tint, sh))
				if sendBtn.Clicked() {
					s.submitAI()
				}
				sendLabel := locales.AiAsk()
				if busy {
					sendLabel = "…"
				}
				sendBtn.Children(func() {
					ui.Text(c, sendLabel).Font(theme.UIFontFamily).FontSize(12 * k).
						TextColor(semantic.Accent.Foreground).NoWrap()
				})
			})
			s.ai.focused = input.Focused()
		})
	})
}

func (s *State) submitAI() {
	prompt := strings.TrimSpace(s.ai.draft)
	if prompt == "" || s.SendAI == nil {
		return
	}
	s.ai.draft = ""
	s.SendAI(prompt)
}

func (s *State) aiMessageView(c *ui.Context, semantic theme.Theme, proseFamily string, idx int, msg AIMessage, k float32, animate bool) {
	col := ui.Column(c).Key(fmt.Sprintf("ai-msg-%d", idx)).WidthPercent(100).Gap(6 * k)
	col.Children(func() {
		if msg.Role == "user" {
			// Sans secondary user turn.
			ui.Text(c, msg.Content).Font(theme.UIFontFamily).FontSize(13 * k).
				TextColor(semantic.Text.Muted).WidthPercent(100)
			return
		}
		// Serif assistant prose.
		body := msg.Content
		if body == "" && msg.Streaming {
			body = locales.AiThinking()
		}
		if body != "" {
			ui.Text(c, body).Font(proseFamily).FontSize(14.5 * k).
				TextColor(semantic.Text.Default).WidthPercent(100)
		}
		if msg.Error != "" {
			ui.Text(c, msg.Error).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Opacity(0.8).WidthPercent(100)
		}
		if len(msg.Citations) > 0 {
			ui.Row(c).Key(fmt.Sprintf("ai-cites-%d", idx)).WidthPercent(100).Wrap().Gap(6 * k).Children(func() {
				for ci, cite := range msg.Citations {
					chip := ui.ButtonBase(c.Key(fmt.Sprintf("ai-cite-%d-%d", idx, ci))).
						PaddingX(7 * k).PaddingY(3 * k).Radius(5 * k).
						Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).
						FocusRing(false).KeepFocus().Label(locales.OpenNamed(cite.Title))
					if chip.Clicked() && s.OpenGraphNode != nil && cite.Path != "" {
						alongside := chip.ClickModifiers()&(ui.Cmd|ui.Super|ui.Alt) != 0
						s.OpenGraphNode(cite.Path, alongside)
					}
					chip.Children(func() {
						ui.Text(c, "[["+cite.Title+"]]").Font(theme.UIFontFamily).FontSize(11.5 * k).
							TextColor(semantic.Accent.Foreground).SingleLine()
					})
				}
			})
		}
	})
}
