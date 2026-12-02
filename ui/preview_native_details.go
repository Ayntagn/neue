package ui

import (
	"cyberwriter/internal/core/markdowndetails"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type nativeDetailsOpeners map[int]markdowndetails.Block

func projectNativeDetails(source string, extensions parser.Extensions) (string, func(*parser.Document, int) (markdown.Disclosure, bool)) {
	rendered, regions := markdowndetails.Project(source, extensions)
	if len(regions) == 0 {
		return rendered, nil
	}
	openers := make(nativeDetailsOpeners, len(regions))
	for _, region := range regions {
		openers[region.Start] = region
	}
	return rendered, openers.disclosure
}

func (openers nativeDetailsOpeners) disclosure(doc *parser.Document, index int) (markdown.Disclosure, bool) {
	block := doc.Block(index)
	region, ok := openers[block.Start]
	if !ok || block.Kind != parser.HTMLBlock || block.Parent != 0 {
		return markdown.Disclosure{}, false
	}
	for i := block.Next; i < doc.Len(); i = doc.Block(i).Next {
		sibling := doc.Block(i)
		if sibling.Start > region.Close {
			break
		}
		if sibling.Start == region.Close && sibling.Kind == parser.HTMLBlock {
			return markdown.Disclosure{Title: region.Summary, Close: i, Open: region.Open}, true
		}
	}
	return markdown.Disclosure{}, false
}
