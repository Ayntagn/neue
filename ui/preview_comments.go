package ui

import (
	"sort"
	"strings"

	"cyberwriter/internal/core/vaultindex"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type previewCommentDelimiter struct {
	at, line, depth, scope, nextBlock int
	block                             bool
}

type previewLiteralRange struct{ start, end int }

// projectPreviewComments hides paired Obsidian comments on a preview copy.
// Inline comments pair on one line. Standalone markers can surround blocks.
// Keeping line endings lets preview scrolling still address the source.
func projectPreviewComments(source string, extensions parser.Extensions) string {
	return rewritePreviewComments(source, extensions, nil)
}

func rewritePreviewComments(source string, extensions parser.Extensions, stage *nativeMarkdownStage) string {
	if !strings.Contains(source, "%%") {
		return source
	}
	var delimiters []previewCommentDelimiter
	// A comment in a quote can pair only within the same run of quote lines.
	scopes := []int{0}
	var lastScope int
	offset := 0
	for line := range strings.SplitAfterSeq(source, "\n") {
		depth, prefix := commentQuotePrefix(line, -1)
		if depth < len(scopes) {
			scopes = scopes[:depth+1]
		}
		for len(scopes) <= depth {
			lastScope++
			scopes = append(scopes, lastScope)
		}
		at := strings.Index(line, "%%")
		if at >= 0 {
			block := strings.TrimSpace(line[prefix:]) == "%%"
			for at >= 0 {
				delimiters = append(delimiters, previewCommentDelimiter{
					at: offset + at, line: offset, depth: depth, scope: scopes[depth], block: block,
				})
				next := strings.Index(line[at+2:], "%%")
				if next < 0 {
					break
				}
				at += 2 + next
			}
		}
		offset += len(line)
	}
	if len(delimiters) < 2 {
		return source
	}
	blockClosers := make(map[int]int)
	for i := len(delimiters) - 1; i >= 0; i-- {
		marker := &delimiters[i]
		if marker.block {
			marker.nextBlock = blockClosers[marker.scope]
			blockClosers[marker.scope] = i
		}
	}
	literalRanges := previewCommentLiteralRanges(source, extensions)
	var output strings.Builder
	cursor, protectedUntil, rangeIndex := 0, 0, 0
	for i := 0; i+1 < len(delimiters); i++ {
		open := delimiters[i]
		for rangeIndex < len(literalRanges) && literalRanges[rangeIndex].start <= open.at {
			literal := literalRanges[rangeIndex]
			if literal.start >= cursor {
				protectedUntil = max(protectedUntil, literal.end)
			}
			rangeIndex++
		}
		if open.at < protectedUntil || escapedCommentDelimiter(source, open.at) {
			continue
		}
		close := i + 1
		if open.block {
			close = open.nextBlock
			if close == 0 {
				continue
			}
		} else if delimiters[close].line != open.line {
			continue
		}
		end := delimiters[close].at + 2
		output.WriteString(source[cursor:open.at])
		renderedStart := output.Len()
		if open.block {
			// A blank line with a space stays a blank Markdown line, while
			// retaining the location of the first line after frontmatter.
			output.WriteByte(' ')
			first := true
			for line := range strings.SplitAfterSeq(source[open.at:end], "\n") {
				if !first && open.depth > 0 {
					_, prefix := commentQuotePrefix(line, open.depth)
					output.WriteString(line[:prefix])
				}
				if strings.HasSuffix(line, "\r\n") {
					output.WriteByte('\r')
				}
				if strings.HasSuffix(line, "\n") {
					output.WriteByte('\n')
				}
				first = false
			}
		}
		stage.record(open.at, end, renderedStart, output.Len(), false)
		cursor, i = end, close
	}
	if cursor == 0 {
		return source
	}
	output.WriteString(source[cursor:])
	return output.String()
}

// commentQuotePrefix counts the literal quote markers at a physical line start.
// A negative limit counts all levels, which is useful when finding delimiters.
func commentQuotePrefix(line string, limit int) (depth, prefix int) {
	for limit < 0 || depth < limit {
		trimmed := strings.TrimLeft(line[prefix:], " \t")
		if !strings.HasPrefix(trimmed, ">") {
			break
		}
		prefix = len(line) - len(trimmed) + 1
		depth++
	}
	return depth, prefix
}

func previewCommentLiteralRanges(source string, extensions parser.Extensions) []previewLiteralRange {
	doc := parser.New(extensions)
	doc.Set(source)
	var ranges []previewLiteralRange
	for _, link := range vaultindex.Wikilinks(source) {
		ranges = append(ranges, previewLiteralRange{link.Start, link.End})
	}
	for i := 1; i < doc.Len(); i++ {
		block := doc.Block(i)
		switch block.Kind {
		case parser.CodeBlock, parser.MathBlock, parser.HTMLBlock:
			ranges = append(ranges, previewLiteralRange{block.Start, block.End})
		default:
			inlines := doc.Inlines(i)
			for index, inline := range inlines {
				switch inline.Kind {
				case parser.Code, parser.Math, parser.HTML, parser.Image:
					ranges = append(ranges, previewLiteralRange{inline.Start, inline.End})
				case parser.Link:
					// The destination and title are literal. An ordinary link's
					// label is parsed prose and can contain a comment.
					labelEnd := inline.Start
					if !inline.Auto && inline.Next > index+1 {
						for _, child := range inlines[index+1 : inline.Next] {
							labelEnd = max(labelEnd, child.End)
						}
					}
					ranges = append(ranges, previewLiteralRange{labelEnd, inline.End})
				}
			}
		}
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].start < ranges[j].start })
	return ranges
}

func escapedCommentDelimiter(source string, at int) bool {
	start := at
	for start > 0 && source[start-1] == '\\' {
		start--
	}
	return (at-start)%2 != 0
}
