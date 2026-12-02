package ui

import (
	"net/url"
	"slices"
	"strings"

	"cyberwriter/internal/core/notehtml"
	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type nativeNoteEmbed struct {
	projection nativeMarkdownProjection
	candidates []nativeNoteCandidate
}

type nativeNoteCandidate struct {
	block, start, end int
	link              vaultindex.Wikilink
}

type nativeNoteBlocks map[int][]markdown.InlineBlock

func (blocks nativeNoteBlocks) forBlock(doc *parser.Document, i int) []markdown.InlineBlock {
	return blocks[doc.Block(i).Start]
}

// A reader keeps one plan across render frames. Saved target parses and
// excerpts are shared across placements within the same Vault snapshot.
type nativeNoteEmbeds struct {
	app          *workspaceWindow
	parent       *markdown.Options
	svg          *workspaceSVGPreview
	origin       previewResourceOrigin
	extensions   parser.Extensions
	documents    map[string]*parser.Document
	excerpts     map[wikiEmbedTarget]*nativeNoteEmbed
	dependencies *nativePreviewNoteDependencies
}

type nativeNotePlan struct {
	*nativeNoteEmbeds
	draft        string
	remaining    int
	previousDoc  map[string]*parser.Document
	previous     map[wikiEmbedTarget]*nativeNoteEmbed
	previousDeps map[string]previewNoteDependency
	files        map[string]previewNoteDependency
}

func (embeds *nativeNoteEmbeds) prepare(rendered, draft string, extensions parser.Extensions, origin previewResourceOrigin) {
	plan := nativeNotePlan{nativeNoteEmbeds: embeds, draft: draft, remaining: maxWebNoteEmbeds}
	if embeds.parent.FootnotesByReference {
		extensions |= parser.ExtFootnotes | parser.ExtInlineFootnotes
	}
	previous := embeds.dependencies
	if embeds.origin == origin && embeds.extensions == extensions && (previous == nil || !previous.stale) {
		plan.previousDoc, plan.previous = embeds.documents, embeds.excerpts
		if previous != nil {
			plan.previousDeps = previous.files
		}
	}
	embeds.origin, embeds.extensions = origin, extensions
	embeds.documents, embeds.excerpts, embeds.dependencies = nil, nil, nil
	embeds.parent.InlineBlocks = nil
	if origin.index == nil || origin.vault == nil || origin.note == "" || !strings.Contains(rendered, "![[") {
		return
	}
	doc := parser.New(extensions)
	doc.Set(rendered)
	embeds.documents = make(map[string]*parser.Document)
	embeds.excerpts = make(map[wikiEmbedTarget]*nativeNoteEmbed)
	plan.files = make(map[string]previewNoteDependency)
	blocks := plan.blocks(origin, nativeNoteCandidates(doc), []wikiEmbedTarget{noteEmbedTarget(origin.note, "")})
	if len(blocks) > 0 {
		embeds.parent.InlineBlocks = blocks.forBlock
	}
	if len(plan.files) > 0 {
		embeds.dependencies = &nativePreviewNoteDependencies{
			previewNoteDependencies: &previewNoteDependencies{vault: origin.vault, files: plan.files},
		}
	}
}

func nativeNoteCandidates(doc *parser.Document) []nativeNoteCandidate {
	source := doc.Source()
	var candidates []nativeNoteCandidate
	for i := 1; i < doc.Len(); i++ {
		block := doc.Block(i)
		if (block.Kind != parser.Paragraph && block.Kind != parser.TableCell) || !strings.Contains(source[block.Start:block.End], "![[") {
			continue
		}
		in := doc.Inlines(i)
		var literal string
		for j := 0; j < len(in); j++ {
			inline := in[j]
			switch inline.Kind {
			case parser.Link, parser.Image:
				j = inline.Next - 1
			case parser.HTML:
				tag := (notehtml.Policy{}).InlineTag(inline.Text)
				if tag.Close && tag.Name == literal {
					literal = ""
				} else if literal == "" && !tag.Close && !tag.Void && (tag.Name == "a" || tag.Name == "code" || tag.DropContent) {
					literal = tag.Name
				}
			case parser.Text:
				if literal != "" || !strings.Contains(inline.Text, "![[") {
					continue
				}
				for _, link := range vaultindex.Wikilinks(source[inline.Start:inline.End]) {
					if link.Embed {
						candidates = append(candidates, nativeNoteCandidate{block.Start, inline.Start + link.Start, inline.Start + link.End, link})
					}
				}
			}
		}
	}
	return candidates
}

func (plan *nativeNotePlan) blocks(origin previewResourceOrigin, candidates []nativeNoteCandidate, ancestors []wikiEmbedTarget) nativeNoteBlocks {
	embeds := plan.nativeNoteEmbeds
	var blocks nativeNoteBlocks
	for _, candidate := range candidates {
		link := candidate.link
		relative, ok := origin.index.Resolve(origin.note, link.Target)
		if !ok || nativeNoteAttachment(origin, link.Target) {
			continue
		}
		key := noteEmbedTarget(relative, link.Target)
		expand := plan.remaining > 0 && len(ancestors) <= maxWebNoteEmbedDepth && !slices.Contains(ancestors, key)
		var note *nativeNoteEmbed
		if expand {
			// Spend a slot before opening a target or checking its fragment.
			// A run of absent fragments must not bypass the read budget.
			plan.remaining--
			note = plan.excerpt(key, origin)
			if note == nil && key.hasFragment {
				continue
			}
		} else if key.hasFragment && plan.knownMissing(key) {
			continue
		}
		destination := previewNoteURL("", relative, previewWikiNavigationAnchor(link.Target))
		build := func(c *mygoui.Context) { embeds.sourceLink(c, link.Label, destination) }
		if note != nil {
			children := plan.blocks(note.projection.origin, note.candidates, append(ancestors, key))
			build = func(c *mygoui.Context) { embeds.drawNote(c, note, link.Label, destination, children) }
		}
		if blocks == nil {
			blocks = make(nativeNoteBlocks)
		}
		blocks[candidate.block] = append(blocks[candidate.block], markdown.InlineBlock{Start: candidate.start, End: candidate.end, Build: build})
	}
	return blocks
}

// Assets which already have a renderer must win over Markdown notes with
// similar names. Query only attachment types the native pipeline didn't
// already consume, and only when a note could also match.
func nativeNoteAttachment(origin previewResourceOrigin, target string) bool {
	if workspace.IsPreviewImagePath(target) {
		return true
	}
	if _, _, found := origin.resolveWikiPDF(target); found {
		return true
	}
	if workspace.IsPreviewMediaPath(target) {
		for _, relative := range previewWikiAttachmentCandidates(origin.note, target, origin.wikiMedia) {
			if file, _, err := origin.vault.OpenPreviewMedia(relative); err == nil {
				file.Close()
				return true
			}
		}
	}
	return false
}

func (plan *nativeNotePlan) excerpt(key wikiEmbedTarget, origin previewResourceOrigin) *nativeNoteEmbed {
	if note, known := plan.excerpts[key]; known {
		return note
	}
	doc := plan.targetDocument(key.path)
	if key.path != plan.origin.note {
		if note, known := plan.previous[key]; known {
			plan.excerpts[key] = note
			return note
		}
	}
	var note *nativeNoteEmbed
	if doc != nil {
		if body, found := nativeNoteExcerpt(doc, key); found {
			origin.note = key.path
			note = plan.note(body, origin)
		}
	}
	plan.excerpts[key] = note
	return note
}

// A cached negative result follows the same dependency rules as a parsed
// target. Using a previous parse retains its original observed version.
func (plan *nativeNotePlan) targetDocument(relative string) *parser.Document {
	if doc, known := plan.documents[relative]; known {
		return doc
	}
	if relative != plan.origin.note {
		if doc, known := plan.previousDoc[relative]; known {
			plan.documents[relative] = doc
			plan.files[relative] = plan.previousDeps[relative]
			return doc
		}
	}
	text := plan.draft
	if relative != plan.origin.note {
		source, version, err := readPreviewNoteDependency(plan.origin.vault, relative)
		plan.files[relative] = version
		if err != nil {
			plan.documents[relative] = nil
			return nil
		}
		text = source
	}
	_, _, body := workspace.SplitFrontmatter(text)
	doc := parser.New(plan.extensions)
	doc.Set(body)
	plan.documents[relative] = doc
	return doc
}

// At a depth, cycle, or budget cutoff, leave already-known absent
// fragments literal. Checking a fallback never opens another target.
func (plan *nativeNotePlan) knownMissing(key wikiEmbedTarget) bool {
	if note, known := plan.excerpts[key]; known {
		return note == nil
	}
	doc, loaded := plan.documents[key.path]
	if !loaded && key.path != plan.origin.note {
		if note, known := plan.previous[key]; known {
			return note == nil
		}
		doc, loaded = plan.previousDoc[key.path]
	}
	if !loaded {
		return false
	}
	if doc != nil {
		if _, found := nativeNoteExcerpt(doc, key); found {
			return false
		}
	}
	plan.excerpts[key] = nil
	return true
}

func (plan *nativeNotePlan) note(body string, origin previewResourceOrigin) *nativeNoteEmbed {
	note := new(nativeNoteEmbed)
	note.projection.prepare(body, plan.extensions, origin)
	if strings.Contains(note.projection.rendered, "![[") {
		doc := parser.New(plan.extensions)
		doc.Set(note.projection.rendered)
		note.candidates = nativeNoteCandidates(doc)
	}
	return note
}

func nativeNoteExcerpt(doc *parser.Document, key wikiEmbedTarget) (string, bool) {
	source := doc.Source()
	if !key.hasFragment {
		return source, true
	}
	if id, isBlock := strings.CutPrefix(key.fragment, "^"); isBlock {
		i, marker := wikiBlockExcerpt(doc, id)
		if i == 0 {
			return "", false
		}
		block := doc.Block(i)
		if marker.inline >= 0 {
			before := strings.TrimRight(source[block.Start:marker.start], " \t")
			return before + source[marker.start+len(marker.id)+1:block.End], true
		}
		return source[block.Start:block.End], true
	}
	start := wikiHeadingBlock(doc, key.fragment)
	if start == 0 {
		return "", false
	}
	heading := doc.Block(start)
	for i := heading.Next; i < doc.Len(); i = doc.Block(i).Next {
		block := doc.Block(i)
		if block.Kind == parser.Heading && block.Level <= heading.Level {
			return source[heading.Start:block.Start], true
		}
	}
	return source[heading.Start:], true
}

func (embeds *nativeNoteEmbeds) childOptions(note *nativeNoteEmbed) (*markdown.Options, *nativePreviewImages) {
	parent := embeds.parent
	options := &markdown.Options{
		Extensions: embeds.extensions, FootnotesByReference: parent.FootnotesByReference,
		WrapCode: parent.WrapCode, Callout: parent.Callout, HardBreak: parent.HardBreak,
	}
	if parent.CodeBlock != nil {
		withMarkdownCodeBadges(options)
	}
	origin := note.projection.origin
	images := origin.enableNativeMarkdownImages(options, embeds.svg)
	options.Disclosure = note.projection.disclosure
	options.ProjectCopy = note.projection.copy
	options.OnLink = func(destination string) {
		link, err := url.Parse(destination)
		if err != nil {
			return
		}
		if relative, anchor, ok := origin.resolveLocalLink(destination); ok {
			if workspace.IsMarkdownPath(relative) {
				if !strings.HasPrefix(anchor, wikiHeadingAnchorPrefix) && strings.ContainsAny(anchor, " \t") {
					anchor = previewWikiHeadingAnchor(anchor)
				}
				destination = previewNoteURL("", relative, anchor)
			} else {
				destination = previewFileDestination(relative, anchor)
			}
		} else if !link.IsAbs() {
			return
		}
		parent.OnLink(destination)
	}
	return options, images
}

func (embeds *nativeNoteEmbeds) sourceLink(c *mygoui.Context, label, destination string) {
	open := embeds.parent.OnLink
	mygoui.Link(c, label, "").Wrap().OnClick(func() { open(destination) })
}

func (embeds *nativeNoteEmbeds) drawNote(c *mygoui.Context, note *nativeNoteEmbed, label, destination string, children nativeNoteBlocks) {
	card := mygoui.Column(c).FillWidth().MinWidth(0).Gap(6).Padding(5, 0).PaddingStart(12).
		BorderStartWidth(2).BorderColor(c.Theme().Border)
	type childView struct {
		note    *nativeNoteEmbed
		options *markdown.Options
		images  *nativePreviewImages
	}
	view := mygoui.Local(card, "embedded note", func() childView { return childView{} })
	if view.note != note {
		options, images := embeds.childOptions(note)
		*view = childView{note: note, options: options, images: images}
	}
	view.options.Theme = embeds.parent.Theme
	view.options.InlineMath = embeds.parent.InlineMath
	view.options.InlineMathVersion = embeds.parent.InlineMathVersion
	view.options.DisplayMath = embeds.parent.DisplayMath
	view.options.InlineBlocks = nil
	if len(children) > 0 {
		view.options.InlineBlocks = children.forBlock
	}
	card.Children(func() {
		embeds.sourceLink(c, label, destination)
		view.images.observe(embeds.app)
		markdown.View(c, note.projection.rendered, view.options).FillWidth().MinWidth(0)
	})
}
