package cli

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/caelyreth/incipit/modules/weavonexport"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	xnethtml "golang.org/x/net/html"
)

var exportMarkdownParser = goldmark.New(goldmark.WithExtensions(extension.GFM))

func (s *session) runExport(args []string) (*cmdResult, error) {
	var (
		pathArg          string
		formatArg        string
		outPath          string
		standalone       = true
		selfContained    = false
		toc              = false
		tocDepth         = 0
		pageSize         = ""
		mathMethod       = ""
		title            = ""
		stripFrontmatter = false
	)

	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--format":
			if i+1 >= len(args) {
				return nil, errUsage("--format requires a target format (e.g. md, html, pdf, docx, epub, latex, typst)")
			}
			i++
			formatArg = args[i]
		case strings.HasPrefix(tok, "--format="):
			formatArg = strings.TrimPrefix(tok, "--format=")
		case tok == "--out":
			if i+1 >= len(args) {
				return nil, errUsage("--out requires an output file path")
			}
			i++
			outPath = args[i]
		case strings.HasPrefix(tok, "--out="):
			outPath = strings.TrimPrefix(tok, "--out=")
		case tok == "--standalone":
			standalone = true
		case tok == "--no-standalone":
			standalone = false
		case tok == "--self-contained":
			selfContained = true
		case tok == "--toc":
			toc = true
		case tok == "--toc-depth":
			if i+1 >= len(args) {
				return nil, errUsage("--toc-depth requires an integer 1..6")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 || n > 6 {
				return nil, errUsage("--toc-depth must be between 1 and 6")
			}
			tocDepth = n
		case strings.HasPrefix(tok, "--toc-depth="):
			n, err := strconv.Atoi(strings.TrimPrefix(tok, "--toc-depth="))
			if err != nil || n < 1 || n > 6 {
				return nil, errUsage("--toc-depth must be between 1 and 6")
			}
			tocDepth = n
		case tok == "--page-size":
			if i+1 >= len(args) {
				return nil, errUsage("--page-size requires a value (e.g. a4, letter)")
			}
			i++
			pageSize = args[i]
		case strings.HasPrefix(tok, "--page-size="):
			pageSize = strings.TrimPrefix(tok, "--page-size=")
		case tok == "--math":
			if i+1 >= len(args) {
				return nil, errUsage("--math requires a value (mathml|svg|plain|mathjax|katex)")
			}
			i++
			mathMethod = args[i]
		case strings.HasPrefix(tok, "--math="):
			mathMethod = strings.TrimPrefix(tok, "--math=")
		case tok == "--title":
			if i+1 >= len(args) {
				return nil, errUsage("--title requires a value")
			}
			i++
			title = args[i]
		case strings.HasPrefix(tok, "--title="):
			title = strings.TrimPrefix(tok, "--title=")
		case tok == "--strip-frontmatter":
			stripFrontmatter = true
		case strings.HasPrefix(tok, "-"):
			return nil, errUsage("unknown flag for export: %s", tok)
		default:
			if pathArg != "" {
				return nil, errUsage("export accepts exactly one <path> argument")
			}
			pathArg = tok
		}
	}

	if pathArg == "" {
		return nil, errUsage("export requires <path>")
	}
	if formatArg == "" {
		return nil, errUsage("export requires --format <md|html|pdf|docx|epub|latex|typst|...>")
	}
	if outPath == "" && !s.opts.DryRun {
		return nil, errUsage("export requires --out <file>")
	}

	targetFmt, ferr := normalizeExportFormat(formatArg)
	if ferr != nil {
		return nil, ferr
	}

	absPath, vaultRoot, relPath, err := s.resolveNotePath(pathArg, true)
	if err != nil {
		return nil, err
	}
	raw, _, err := readNoteFile(vaultRoot, absPath, relPath)
	if err != nil {
		return nil, classifyNoteFSErr("read", absPath, err)
	}

	parsed := parseNoteContent(absPath, raw)
	if title == "" {
		title = parsed.Title
	}
	boundaryDir := filepath.Dir(absPath)
	noteRelDir := "."
	if vaultRoot != "" && relPath != "" {
		boundaryDir = vaultRoot
		noteRelDir = path.Dir(filepath.ToSlash(relPath))
	}
	assets := collectLocalExportAssetsInRoot(boundaryDir, noteRelDir, raw)

	exportOpts := weavonexport.Options{
		Standalone:       standalone,
		SelfContained:    selfContained,
		TOC:              toc,
		TOCDepth:         tocDepth,
		PageSize:         pageSize,
		MathMethod:       mathMethod,
		Title:            title,
		StripFrontMatter: stripFrontmatter,
		Assets:           assets,
	}

	var (
		outBytes []byte
		pages    int
		engine   string
		warnings []string
	)

	res, convErr := weavonexport.ConvertMarkdownWithContext(s.ctx, raw, targetFmt, exportOpts)
	if convErr == nil {
		outBytes = res.Data
		pages = res.Pages
		engine = "weavon " + res.EngineVersion
	} else if errors.Is(convErr, weavonexport.ErrUnavailable) {
		switch targetFmt {
		case weavonexport.FormatMarkdown:
			if stripFrontmatter {
				outBytes = []byte(parsed.Body)
			} else {
				outBytes = raw
			}
			engine = "builtin-markdown"
			warnings = append(warnings, "weavonexport native library unavailable; exported Markdown directly")
		case weavonexport.FormatHTML:
			mdSource := raw
			if stripFrontmatter {
				mdSource = []byte(parsed.Body)
			}
			var buf bytes.Buffer
			if err := goldmark.Convert(mdSource, &buf); err != nil {
				return nil, errInternal("goldmark html fallback: %v", err)
			}
			if standalone {
				outBytes = []byte(fmt.Sprintf("<!DOCTYPE html>\n<html>\n<head><meta charset=\"utf-8\"><title>%s</title></head>\n<body>\n%s</body>\n</html>\n",
					html.EscapeString(title), buf.String()))
			} else {
				outBytes = buf.Bytes()
			}
			engine = "goldmark-fallback"
			warnings = append(warnings, "weavonexport native library unavailable; used pure-Go goldmark HTML fallback")
		default:
			return nil, errInternal("export format %q requires native weavonexport library: %v", targetFmt, convErr)
		}
	} else if errors.Is(convErr, weavonexport.ErrInvalidArg) {
		return nil, errUsage("export invalid option: %v", convErr)
	} else {
		return nil, errInternal("export %s to %s: %v", absPath, targetFmt, convErr)
	}

	absOut := ""
	if outPath != "" {
		a, aerr := filepath.Abs(outPath)
		if aerr != nil {
			return nil, errInternal("resolve output path %q: %v", outPath, aerr)
		}
		absOut = a
		if !s.opts.DryRun {
			if err := atomicWriteFile(absOut, outBytes, 0); err != nil {
				return nil, errInternal("write export %s: %v", absOut, err)
			}
		}
	}

	data := map[string]any{
		"path":    absPath,
		"relPath": relPath,
		"format":  string(targetFmt),
		"out":     absOut,
		"bytes":   len(outBytes),
		"pages":   pages,
		"engine":  strings.TrimSpace(engine),
	}
	if s.opts.DryRun {
		data["dryRun"] = true
	}

	prefix := ""
	if s.opts.DryRun {
		prefix = "[dry-run] "
	}
	return &cmdResult{
		Cmd:      "export",
		Data:     data,
		Warnings: warnings,
		Human:    fmt.Sprintf("%sExported %s -> %s (%s, %d bytes, engine=%s)\n", prefix, absPath, absOut, targetFmt, len(outBytes), strings.TrimSpace(engine)),
	}, nil
}

func normalizeExportFormat(raw string) (weavonexport.Format, *CLIError) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "md", "markdown":
		return weavonexport.FormatMarkdown, nil
	case "html", "htm":
		return weavonexport.FormatHTML, nil
	case "pdf":
		return weavonexport.FormatPDF, nil
	case "docx":
		return weavonexport.FormatDOCX, nil
	case "epub":
		return weavonexport.FormatEPUB, nil
	case "latex", "tex":
		return weavonexport.FormatLaTeX, nil
	case "typst", "typ":
		return weavonexport.FormatTypst, nil
	case "odt":
		return weavonexport.FormatODT, nil
	case "rtf":
		return weavonexport.FormatRTF, nil
	case "pptx":
		return weavonexport.FormatPPTX, nil
	case "rst":
		return weavonexport.FormatRST, nil
	case "org":
		return weavonexport.FormatOrg, nil
	case "asciidoc", "adoc":
		return weavonexport.FormatAsciiDoc, nil
	case "mediawiki":
		return weavonexport.FormatMediaWiki, nil
	case "json":
		return weavonexport.FormatJSON, nil
	default:
		return "", errUsage("unsupported export format %q (supported: md, html, pdf, docx, epub, latex, typst, odt, rtf, pptx, rst, org, asciidoc, mediawiki, json)", raw)
	}
}

type exportImageRef struct {
	rawPath  string
	isEmbed  bool
}

// extractExportImageRefs parses Markdown with goldmark AST and extracts ALL
// local image destinations: inline & reference-style *ast.Image (including
// <angle bracket paths with spaces>), Obsidian ![[embed]] syntax outside code,
// and HTML <img src="..."> tags.
func extractExportImageRefs(md []byte) []exportImageRef {
	normalized := strings.TrimPrefix(string(md), "\uFEFF")
	normalized = strings.ReplaceAll(normalized, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	bodyStart, _ := frontmatterEndOffset(normalized)
	body := []byte(normalized[bodyStart:])

	doc := exportMarkdownParser.Parser().Parse(text.NewReader(body))
	var (
		refs      []exportImageRef
		seen      = map[string]bool{}
		inlineBuf strings.Builder
	)
	addRef := func(ref string, isEmbed bool) {
		ref = strings.TrimSpace(ref)
		if ref == "" || seen[ref] {
			return
		}
		if strings.Contains(ref, "://") || strings.HasPrefix(strings.ToLower(ref), "data:") || strings.HasPrefix(ref, "#") {
			return
		}
		if filepath.IsAbs(ref) || strings.HasPrefix(ref, "/") {
			return
		}
		seen[ref] = true
		refs = append(refs, exportImageRef{rawPath: ref, isEmbed: isEmbed})
	}
	flushEmbeds := func() {
		if inlineBuf.Len() == 0 {
			return
		}
		for _, target := range extractObsidianEmbedTargets(inlineBuf.String()) {
			addRef(target, true)
		}
		inlineBuf.Reset()
	}

	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		switch x := n.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock, *ast.CodeSpan:
			if entering {
				return ast.WalkSkipChildren, nil
			}
			return ast.WalkContinue, nil

		case *ast.Paragraph, *ast.Heading, *ast.TextBlock:
			if entering {
				flushEmbeds()
			} else {
				flushEmbeds()
			}

		case *ast.Image:
			if entering {
				dst := unescapeExportDest(string(x.Destination))
				addRef(dst, false)
			}

		case *ast.HTMLBlock:
			if entering {
				var rawHTML strings.Builder
				for i := range x.Lines().Len() {
					seg := x.Lines().At(i)
					rawHTML.Write(seg.Value(body))
				}
				for _, src := range extractHTMLImgSrcs(rawHTML.String()) {
					addRef(src, false)
				}
			}

		case *ast.RawHTML:
			if entering {
				var rawHTML strings.Builder
				for i := range x.Segments.Len() {
					seg := x.Segments.At(i)
					rawHTML.Write(seg.Value(body))
				}
				for _, src := range extractHTMLImgSrcs(rawHTML.String()) {
					addRef(src, false)
				}
			}

		case *ast.Text:
			if entering {
				inlineBuf.Write(x.Segment.Value(body))
				if x.SoftLineBreak() || x.HardLineBreak() {
					inlineBuf.WriteByte('\n')
				}
			}

		case *ast.String:
			if entering {
				inlineBuf.Write(x.Value)
			}
		}
		return ast.WalkContinue, nil
	})
	flushEmbeds()
	return refs
}

func extractHTMLImgSrcs(fragment string) []string {
	if !strings.Contains(strings.ToLower(fragment), "<img") {
		return nil
	}
	z := xnethtml.NewTokenizer(strings.NewReader(fragment))
	var out []string
	for {
		tt := z.Next()
		if tt == xnethtml.ErrorToken {
			if z.Err() == io.EOF {
				break
			}
			break
		}
		if tt == xnethtml.StartTagToken || tt == xnethtml.SelfClosingTagToken {
			name, hasAttr := z.TagName()
			if !strings.EqualFold(string(name), "img") || !hasAttr {
				continue
			}
			for {
				k, v, more := z.TagAttr()
				if strings.EqualFold(string(k), "src") {
					if s := strings.TrimSpace(string(v)); s != "" {
						out = append(out, s)
					}
				}
				if !more {
					break
				}
			}
		}
	}
	return out
}

func extractObsidianEmbedTargets(s string) []string {
	if !strings.Contains(s, "![[") {
		return nil
	}
	var out []string
	for i := 0; i < len(s); {
		idx := strings.Index(s[i:], "![[")
		if idx < 0 {
			break
		}
		start := i + idx + 3
		endRel := strings.Index(s[start:], "]]")
		if endRel < 0 {
			break
		}
		inner := s[start : start+endRel]
		i = start + endRel + 2
		if strings.ContainsAny(inner, "\r\n") {
			continue
		}
		if pipe := strings.IndexByte(inner, '|'); pipe >= 0 {
			inner = inner[:pipe]
		}
		if hash := strings.IndexByte(inner, '#'); hash >= 0 {
			inner = inner[:hash]
		}
		inner = strings.TrimSpace(inner)
		if inner != "" {
			out = append(out, inner)
		}
	}
	return out
}

func unescapeExportDest(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isExportASCIIPunct(s[i+1]) {
			b.WriteByte(s[i+1])
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isExportASCIIPunct(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') || (b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}

// collectLocalExportAssetsInRoot extracts all local image assets referenced by
// md and reads them strictly inside boundaryDir via os.OpenRoot so in-vault
// symlinks and traversal paths can never read files outside the vault boundary.
func collectLocalExportAssetsInRoot(boundaryDir, noteRelDir string, md []byte) []weavonexport.Asset {
	refs := extractExportImageRefs(md)
	if len(refs) == 0 {
		return nil
	}
	root, err := os.OpenRoot(boundaryDir)
	if err != nil {
		return nil
	}
	defer root.Close()

	noteRelDir = path.Clean(filepath.ToSlash(strings.TrimSpace(noteRelDir)))
	if noteRelDir == "" || noteRelDir == "/" {
		noteRelDir = "."
	}

	readCandidate := func(cand string) ([]byte, string, bool) {
		cleanRel, ok := cleanVaultRelPath(cand)
		if !ok {
			return nil, "", false
		}
		info, err := root.Stat(cleanRel)
		if err != nil || !info.Mode().IsRegular() {
			return nil, "", false
		}
		data, err := root.ReadFile(cleanRel)
		if err != nil {
			return nil, "", false
		}
		return data, cleanRel, true
	}

	var assets []weavonexport.Asset
	for _, ref := range refs {
		slashRef := filepath.ToSlash(ref.rawPath)
		candidates := make([]string, 0, 4)
		addCand := func(c string) {
			if c == "" {
				return
			}
			for _, prev := range candidates {
				if prev == c {
					return
				}
			}
			candidates = append(candidates, c)
		}

		if noteRelDir != "." {
			addCand(path.Join(noteRelDir, slashRef))
		} else {
			addCand(slashRef)
		}
		if strings.Contains(slashRef, "%") {
			if unesc, uerr := url.PathUnescape(slashRef); uerr == nil && unesc != slashRef {
				if noteRelDir != "." {
					addCand(path.Join(noteRelDir, unesc))
				} else {
					addCand(unesc)
				}
			}
		}
		if ref.isEmbed && noteRelDir != "." {
			addCand(slashRef)
		}

		for _, cand := range candidates {
			data, resolvedRel, ok := readCandidate(cand)
			if !ok {
				continue
			}
			mimeType := mime.TypeByExtension(strings.ToLower(path.Ext(resolvedRel)))
			if mimeType == "" {
				mimeType = "application/octet-stream"
			}
			assets = append(assets, weavonexport.Asset{
				Path: ref.rawPath,
				MIME: mimeType,
				Data: data,
			})
			break
		}
	}
	return assets
}
