package ui

import (
	"strings"

	"cyberwriter/ui/wysiwyg"
	"github.com/egoist/mygo/transfer"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/richtext"
)

type notePasteKind uint8

const (
	plainNotePaste notePasteKind = iota
	inlineNotePaste
	blockNotePaste
)

type notePasteText struct {
	plain, markdown string
	kind            notePasteKind
	format          transfer.Format
	table           bool
}

const (
	nativeMarkdownPaste transfer.Format = "net.daringfireball.markdown"
	tabularTextPaste    transfer.Format = "text/tab-separated-values"
	nativeTabularPaste  transfer.Format = "public.tab-separated-values-text"
	nativeUTF8TSVPaste  transfer.Format = "public.utf8-tab-separated-values-text"
)

func readNotePasteText(services mygoui.Services) notePasteText {
	data := services.ReadClipboardData(transfer.Text, transfer.Markdown, nativeMarkdownPaste, transfer.HTML, richtext.RTF,
		tabularTextPaste, nativeTabularPaste, nativeUTF8TSVPaste)
	rawText, err := data.Read(transfer.Text)
	plain := string(rawText)
	if err != nil && len(data.Items()) == 0 {
		plain = services.ReadClipboard()
	}
	for _, format := range []transfer.Format{transfer.Markdown, nativeMarkdownPaste} {
		if raw, err := data.Read(format); err == nil && strings.TrimSpace(string(raw)) != "" {
			return classifyNotePaste(plain, string(raw), transfer.Markdown)
		}
	}
	text := classifyNotePaste(plain, plain, transfer.Text)
	// HTML companions can wrap each Markdown row in a separate paragraph.
	if text.table {
		return text
	}
	rawHTML, _ := data.Read(transfer.HTML)
	htmlSource := string(rawHTML)
	if markdown, ok := pastedHTMLTables(htmlSource); ok {
		return classifyNotePaste(plain, markdown, transfer.HTML)
	}
	for _, format := range []transfer.Format{tabularTextPaste, nativeTabularPaste, nativeUTF8TSVPaste} {
		raw, _ := data.Read(format)
		if markdown, ok := pasteTabularText(string(raw)); ok {
			return classifyNotePaste(plain, markdown, tabularTextPaste)
		}
	}
	if text.kind != blockNotePaste {
		if markdown, ok := pasteTabularText(text.markdown); ok {
			return classifyNotePaste(plain, markdown, transfer.Text)
		}
	}
	for _, format := range []transfer.Format{transfer.HTML, richtext.RTF} {
		var converted richtext.Text
		if format == transfer.HTML {
			if htmlSource == "" {
				continue
			}
			converted = richtext.ParseHTML(htmlSource)
		} else {
			raw, err := data.Read(format)
			if err != nil || len(raw) == 0 {
				continue
			}
			converted = richtext.ParseRTF(raw)
		}
		// A rendered copy of literal Markdown can also advertise HTML.
		// Prefer the Markdown characters when the rich text just wraps them.
		if text.kind != plainNotePaste && strings.TrimSpace(converted.PlainText()) == strings.TrimSpace(text.markdown) {
			return text
		}
		if markdown := converted.Markdown(); strings.TrimSpace(markdown) != "" {
			return classifyNotePaste(plain, markdown, format)
		}
	}
	return text
}

var notePasteNewlines = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n")

func classifyNotePaste(plain, markdown string, format transfer.Format) notePasteText {
	text := notePasteText{plain: plain, markdown: notePasteNewlines.Replace(strings.TrimPrefix(markdown, "\ufeff")), format: format}
	doc := parser.New(wysiwyg.Extensions)
	doc.Set(text.markdown)
	for index := range doc.Children(0) {
		if doc.Block(index).Kind == parser.Table {
			text.kind, text.table = blockNotePaste, true
			return text
		}
	}
	if repaired, ok := repairPastedMarkdownTable(text.markdown); ok {
		text.markdown, text.kind, text.table = repaired, blockNotePaste, true
		return text
	}
	paragraphs := 0
	for index := range doc.Children(0) {
		block := doc.Block(index)
		switch block.Kind {
		case parser.Heading, parser.ThematicBreak, parser.Quote, parser.List, parser.MathBlock:
			text.kind = blockNotePaste
			return text
		case parser.CodeBlock:
			if block.Fenced && !block.Open {
				text.kind = blockNotePaste
				return text
			}
		case parser.Paragraph:
			paragraphs++
			for _, span := range doc.Inlines(index) {
				switch span.Kind {
				case parser.Code, parser.Emphasis, parser.Strong, parser.Strikethrough, parser.Image, parser.Math:
					text.kind = inlineNotePaste
				case parser.Link:
					if !span.Auto || span.Start >= 0 && span.Start < len(text.markdown) && text.markdown[span.Start] == '<' {
						text.kind = inlineNotePaste
					}
				}
			}
		}
	}
	if paragraphs > 1 {
		text.kind = blockNotePaste
	}
	return text
}
