// Package obsidian is the Obsidian live Markdown shaping policy:
//   - ==text== -> profile.MarkHighlight
//   - [[target]] and [[target|alias]] -> profile.MarkWikilink (with optional
//     unresolved target styling via UseResolver)
//   - [label](url) -> profile.MarkLink
//   - > [!tip] / > [!note] / > [!warn] / > [!danger] (+ foldable +/-) + Enter
//     -> profile.KindCallout (4 muted warm tones via internal/core/callout)
//   - <details> + Enter (or ToggleDisclosure command) -> profile.KindDisclosure
//   - --- on line 1 + Enter -> profile.KindFrontmatter (with live property sync)
package obsidian

import (
	"strings"
	"sync"
	"time"

	"github.com/caelyreth/incipit/internal/core/callout"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

// ID is the policy's id.
const ID = "obsidian"

// GroupWikilinkUnresolved styles wikilinks whose target does not resolve to an
// existing note (rendered with a dotted underline in the page renderer).
var GroupWikilinkUnresolved = vocab.NewGroup("mark.wikilink.unresolved", 0)

// Resolver reports whether a wikilink target resolves to an existing note.
type Resolver interface {
	Exists(target string) bool
}

var (
	resolverMu sync.RWMutex
	resolver   Resolver
)

// UseResolver installs an optional wikilink target resolver before compiling a
// program; nil treats every wikilink as resolved.
func UseResolver(r Resolver) {
	resolverMu.Lock()
	resolver = r
	resolverMu.Unlock()
}

func currentResolver() Resolver {
	resolverMu.RLock()
	r := resolver
	resolverMu.RUnlock()
	return r
}

// Feature intents owned by the obsidian policy.
var (
	intentToggleCallout    = vocab.NewIntentKind("ToggleCallout")
	intentToggleDisclosure = vocab.NewIntentKind("ToggleDisclosure")
)

// ToggleCallout collapses or expands a foldable callout block (ID, or the
// callout enclosing the caret when ID is zero).
type ToggleCallout struct{ ID doc.ID }

func (ToggleCallout) Kind() vocab.IntentKind { return intentToggleCallout }

// ToggleDisclosure opens or closes a disclosure block (ID, or the disclosure
// enclosing the caret; outside any disclosure, wraps the caret's block in a
// new disclosure).
type ToggleDisclosure struct{ ID doc.ID }

func (ToggleDisclosure) Kind() vocab.IntentKind { return intentToggleDisclosure }

// Options.
var (
	Highlights  = policy.Bool("highlights", true, policy.Label("settings.obsidian.highlights"), policy.Description("settings.obsidian.highlights.description"))
	Wikilinks   = policy.Bool("wikilinks", true, policy.Label("settings.obsidian.wikilinks"), policy.Description("settings.obsidian.wikilinks.description"))
	Links       = policy.Bool("links", true, policy.Label("settings.obsidian.links"), policy.Description("settings.obsidian.links.description"))
	Callouts    = policy.Bool("callouts", true, policy.Label("settings.obsidian.callouts"), policy.Description("settings.obsidian.callouts.description"))
	Disclosures = policy.Bool("disclosures", true, policy.Label("settings.obsidian.disclosures"), policy.Description("settings.obsidian.disclosures.description"))
	Frontmatter = policy.Bool("frontmatter", true, policy.Label("settings.obsidian.frontmatter"), policy.Description("settings.obsidian.frontmatter.description"))
)

type inlineCfg struct {
	Highlights, Wikilinks, Links bool
	HasResolver                  bool
}

type blockCfg struct {
	Callouts, Disclosures, Frontmatter bool
}

type hlRun struct{}
type hlHalf struct{}

type wikilinkDraft struct {
	Target string
	Alias  string
}

type linkDraft struct {
	LeadLen int // bytes from opening '[' to urlStart (relative, cache-safe)
	Label   string
	Target  string
	Title   string
}

type autolinkDraft struct {
	Label  string
	Target string
}

type unresolvedMark struct{}

type blockTriggerKind uint8

const (
	triggerCallout blockTriggerKind = iota + 1
	triggerDisclosure
	triggerFrontmatter
)

type blockTrigger struct {
	Kind      blockTriggerKind
	InQuote   bool
	Callout   profile.CalloutSpec
	DiscOpen  bool
	FMFormat  profile.FrontmatterFormat
}

// Policy is the obsidian live shaping policy.
var Policy = policy.Define(ID, func(p *policy.P) {
	res := currentResolver()
	icfg := inlineCfg{
		Highlights:  policy.Get(p, Highlights),
		Wikilinks:   policy.Get(p, Wikilinks),
		Links:       policy.Get(p, Links),
		HasResolver: res != nil,
	}
	bcfg := blockCfg{
		Callouts:    policy.Get(p, Callouts),
		Disclosures: policy.Get(p, Disclosures),
		Frontmatter: policy.Get(p, Frontmatter),
	}

	hl := policy.Facts[hlRun](p, "highlight-run")
	half := policy.Facts[hlHalf](p, "highlight-half")
	wl := policy.Facts[wikilinkDraft](p, "wikilink-draft")
	lk := policy.Facts[linkDraft](p, "link-draft")
	al := policy.Facts[autolinkDraft](p, "autolink-draft")
	unres := policy.Facts[unresolvedMark](p, "wikilink-unresolved", policy.Styles(GroupWikilinkUnresolved))

	p.Analyze(policy.Lines, analyzeInline(icfg, res, hl, half, wl, lk, al, unres),
		[]policy.FactID{hl.Kind(), half.Kind(), wl.Kind(), lk.Kind(), al.Kind(), unres.Kind()},
		policy.Config(icfg),
		policy.Where(func(u *policy.Unit) bool { return !u.Spec.Literal && u.Spec.Marks != nil }))

	if icfg.Highlights {
		policy.On(p, "close-highlight", policy.Typed("="), hl.Inside(), closeHighlight).
			When(policy.Prose, policy.Behind(half))
	}
	if icfg.Wikilinks {
		policy.On(p, "close-wikilink", policy.Typed("]"), wl.AtEnd(), closeWikilink).
			When(policy.Prose)
	}
	if icfg.Links {
		policy.On(p, "close-link", policy.Typed(")"), lk.AtEnd(), closeLink).
			When(policy.Prose)
		policy.On(p, "close-autolink", policy.Typed(">"), al.AtEnd(), closeAutolink).
			When(policy.Prose)
	}

	bt := policy.Facts[blockTrigger](p, "block-trigger")
	p.Analyze(policy.Slots, analyzeBlockTriggers(bcfg, bt), []policy.FactID{bt.Kind()},
		policy.Config(bcfg),
		policy.Where(func(u *policy.Unit) bool { return u.Owner.Kind() == profile.Paragraph }))

	if bcfg.Callouts || bcfg.Disclosures || bcfg.Frontmatter {
		policy.On(p, "block-trigger", policy.Intent[vocab.Break](), bt.AtEnd(), applyBlockTrigger).
			When(policy.Prose)
	}

	if bcfg.Frontmatter {
		p.Rewrite("sync-frontmatter-props", policy.PhaseStructure).
			Trigger(policy.Trigger{Kinds: []doc.RecordKind{doc.RecordTextInserted, doc.RecordTextDeleted}}).
			Extent(policy.TouchedSlots).
			Produces(doc.RecordNodeChanged).
			Do(syncFrontmatterProps)
	}

	policy.On(p, "toggle-callout", policy.Intent[ToggleCallout](), policy.Slot.Inside(), toggleCallout).Any()
	policy.On(p, "toggle-disclosure", policy.Intent[ToggleDisclosure](), policy.Slot.Inside(), toggleDisclosure).Any()
	p.Command("obsidian.toggleCallout", "commands.toggleCallout", ToggleCallout{})
	p.Command("obsidian.toggleDisclosure", "commands.toggleDisclosure", ToggleDisclosure{})

	p.Showcase(2600*time.Millisecond,
		policy.Types("Mark ==highlights== and [[Notes]]."),
	)
}, policy.Label("policies.obsidian"), policy.Description("policies.obsidian.description"))

// --- inline analyzer ---------------------------------------------------------

func analyzeInline(
	cfg inlineCfg,
	res Resolver,
	hl *policy.FactKind[hlRun],
	half *policy.FactKind[hlHalf],
	wl *policy.FactKind[wikilinkDraft],
	lk *policy.FactKind[linkDraft],
	al *policy.FactKind[autolinkDraft],
	unres *policy.FactKind[unresolvedMark],
) func(u *policy.Unit, e *policy.Emit) {
	return func(u *policy.Unit, e *policy.Emit) {
		if u.Spec.Literal {
			return
		}
		// Mark unresolved wikilinks if a resolver is installed.
		if res != nil {
			u.Content.Each(func(at int, it doc.Item) bool {
				from, to := max(at, u.From), min(at+it.Len(), u.To)
				if from < to && it.Node == nil && it.Marks != nil {
					if m, ok := it.Marks.Get(profile.MarkWikilink); ok {
						if target := profile.WikilinkTarget(m); target != "" && !res.Exists(target) {
							e.Fact(unres.Span(from, to, unresolvedMark{}))
						}
					}
				}
				return at+it.Len() < u.To
			})
		}

		t := strings.TrimSuffix(u.Text(), "\n")
		if t == "" {
			return
		}
		base := u.From
		end := base + len(t)

		// Mask inline code items and inline nodes so syntax inside them is ignored.
		masked := maskLiteral(u, len(t))

		if cfg.Highlights {
			scanHighlights(masked, base, end, hl, half, e)
		}
		if cfg.Wikilinks {
			scanWikilinks(masked, base, wl, e)
		}
		if cfg.Links {
			scanLinks(masked, base, lk, e)
			scanAutolinks(masked, base, al, e)
		}
	}
}

func maskLiteral(u *policy.Unit, n int) string {
	var b strings.Builder
	b.Grow(n)
	limit := u.From + n
	u.Content.Each(func(at int, it doc.Item) bool {
		lo, hi := max(at, u.From), min(at+it.Len(), limit)
		if lo >= hi {
			return at < limit
		}
		if it.Node != nil || profile.Schema().Literal(it.Marks) {
			b.WriteString(strings.Repeat("\x00", hi-lo))
		} else {
			b.WriteString(it.Text[lo-at : hi-at])
		}
		return true
	})
	return b.String()
}

func scanHighlights(t string, base, end int, hl *policy.FactKind[hlRun], half *policy.FactKind[hlHalf], e *policy.Emit) {
	openPos := -1
	halfPos := -1
	inCode := false
	for i := 0; i < len(t); {
		if t[i] == '`' {
			inCode = !inCode
			i++
			continue
		}
		if inCode || t[i] == 0 {
			i++
			continue
		}
		if t[i] != '=' {
			i++
			continue
		}
		n := 1
		for i+n < len(t) && t[i+n] == '=' {
			n++
		}
		if openPos < 0 {
			// Opener "==" followed by non-space content.
			if n == 2 && i+2 < len(t) && t[i+2] != ' ' && t[i+2] != '\t' && t[i+2] != 0 {
				openPos = i
				halfPos = -1
			}
		} else {
			prevSpace := i == 0 || t[i-1] == ' ' || t[i-1] == '\t'
			if !prevSpace {
				if n == 1 && i > openPos+2 {
					halfPos = i
				} else if n >= 2 {
					openPos = -1
					halfPos = -1
				}
			}
		}
		i += n
	}
	if openPos >= 0 {
		e.Fact(hl.Delimited(base+openPos, base+openPos+2, end, end, hlRun{}))
		if halfPos >= 0 {
			e.Fact(half.Span(base+halfPos, base+halfPos+1, hlHalf{}))
		}
	}
}

func scanWikilinks(t string, base int, wl *policy.FactKind[wikilinkDraft], e *policy.Emit) {
	inCode := false
	for i := 0; i < len(t); i++ {
		if t[i] == '`' {
			inCode = !inCode
			continue
		}
		if inCode || t[i] == 0 {
			continue
		}
		if t[i] != '[' || i+1 >= len(t) || t[i+1] != '[' {
			continue
		}
		// Find first closing ']' on this line without crossing '[' or NUL.
		j := i + 2
		valid := true
		for j < len(t) && t[j] != ']' {
			if t[j] == '[' || t[j] == 0 || t[j] == '\n' {
				valid = false
				break
			}
			j++
		}
		if !valid || j >= len(t) || j == i+2 {
			continue
		}
		inner := t[i+2 : j]
		target, alias := parseWikilinkInner(inner)
		if target == "" {
			continue
		}
		e.Fact(wl.Span(base+i, base+j+1, wikilinkDraft{Target: target, Alias: alias}))
		i = j
	}
}

func parseWikilinkInner(inner string) (target, alias string) {
	if left, right, ok := strings.Cut(inner, "|"); ok {
		target = strings.TrimSpace(left)
		alias = strings.TrimSpace(right)
		return target, alias
	}
	return strings.TrimSpace(inner), ""
}

const maxLinkParenDepth = 8

func isEscapedAt(t string, idx int) bool {
	bs := 0
	for k := idx - 1; k >= 0 && t[k] == '\\'; k-- {
		bs++
	}
	return bs%2 == 1
}

func scanLinks(t string, base int, lk *policy.FactKind[linkDraft], e *policy.Emit) {
	inCode := false
	for i := 0; i < len(t); i++ {
		if t[i] == '`' {
			inCode = !inCode
			continue
		}
		if inCode || t[i] == 0 || t[i] != '[' || isEscapedAt(t, i) {
			continue
		}
		// Skip wikilinks "[[" and images "![".
		if i+1 < len(t) && t[i+1] == '[' {
			i++
			continue
		}
		if i > 0 && t[i-1] == '!' && !isEscapedAt(t, i-1) {
			continue
		}
		// Find matching ']', allowing empty labels, inline code spans (masked as
		// NUL), and escaped brackets (\[, \]).
		closeBracket := -1
		for j := i + 1; j < len(t); j++ {
			if t[j] == '\n' {
				break
			}
			if t[j] == '\\' && j+1 < len(t) && t[j+1] != 0 {
				j++
				continue
			}
			if t[j] == '[' {
				break
			}
			if t[j] == ']' {
				closeBracket = j
				break
			}
		}
		if closeBracket < i+1 || closeBracket+1 >= len(t) || t[closeBracket+1] != '(' {
			continue
		}
		label := t[i+1 : closeBracket]
		urlStart := closeBracket + 2
		urlEnd, ok := scanLinkDestEnd(t, urlStart)
		if !ok || urlEnd <= urlStart {
			continue
		}
		target, title := parseLinkDest(t[urlStart:urlEnd])
		if target == "" {
			continue
		}
		// Span only the URL portion [urlStart, urlEnd) so this fact sorts
		// strictly inner to any balanced "("..")" pair from pairs, while
		// carrying the relative offset back to '[' in LeadLen (safe for line caching).
		e.Fact(lk.Span(base+urlStart, base+urlEnd, linkDraft{LeadLen: urlStart - i, Label: label, Target: target, Title: title}))
		i = urlEnd - 1
	}
}

// scanLinkDestEnd scans from right after '(' to the position where the closing
// ')' of the inline link belongs, supporting <angle-bracketed> destinations,
// "..." / '...' / (...) titles, and balanced parentheses up to depth 8.
func scanLinkDestEnd(t string, urlStart int) (int, bool) {
	pos := urlStart
	inAngle := false
	var inQuote byte
	parenDepth := 0
	seenNonSpace := false

	for pos < len(t) {
		ch := t[pos]
		if ch == 0 || ch == '\n' {
			return 0, false
		}
		if ch == '\\' && pos+1 < len(t) && t[pos+1] != 0 {
			seenNonSpace = true
			pos += 2
			continue
		}
		if inAngle {
			if ch == '<' {
				return 0, false
			}
			if ch == '>' {
				inAngle = false
			}
			pos++
			continue
		}
		if inQuote != 0 {
			if ch == inQuote {
				inQuote = 0
			}
			pos++
			continue
		}
		if !seenNonSpace && (ch == ' ' || ch == '\t') {
			pos++
			continue
		}
		if !seenNonSpace && ch == '<' {
			inAngle = true
			seenNonSpace = true
			pos++
			continue
		}
		seenNonSpace = true
		if (ch == '"' || ch == '\'') && pos > urlStart && (t[pos-1] == ' ' || t[pos-1] == '\t') {
			inQuote = ch
			pos++
			continue
		}
		if ch == '(' {
			parenDepth++
			if parenDepth > maxLinkParenDepth {
				return 0, false
			}
			pos++
			continue
		}
		if ch == ')' {
			if parenDepth > 0 {
				parenDepth--
				pos++
				continue
			}
			return pos, true
		}
		pos++
	}
	if inAngle || inQuote != 0 || parenDepth != 0 {
		return 0, false
	}
	return pos, true
}

func parseLinkDest(raw string) (target, title string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	// Check <...> destination BEFORE splitting on whitespace so destinations
	// containing spaces plus optional titles (`<path with spaces> "title"`)
	// parse cleanly.
	if raw[0] == '<' {
		var dst strings.Builder
		closeGT := -1
		for i := 1; i < len(raw); i++ {
			ch := raw[i]
			if ch == '\\' && i+1 < len(raw) && isASCIIPunct(raw[i+1]) {
				dst.WriteByte(raw[i+1])
				i++
				continue
			}
			if ch == '<' || ch == '\n' {
				return "", ""
			}
			if ch == '>' {
				closeGT = i
				break
			}
			dst.WriteByte(ch)
		}
		if closeGT < 0 {
			return "", ""
		}
		dest := dst.String()
		if dest == "" {
			return "", ""
		}
		after := raw[closeGT+1:]
		if after == "" {
			return dest, ""
		}
		if after[0] != ' ' && after[0] != '\t' {
			return "", ""
		}
		rest := strings.TrimSpace(after)
		if rest == "" {
			return dest, ""
		}
		t, ok := parseLinkTitle(rest)
		if !ok {
			return "", ""
		}
		return dest, t
	}

	// Bare destination: no unescaped whitespace, balanced parentheses up to depth 8.
	var destRaw, rest string
	if sp := strings.IndexAny(raw, " \t"); sp > 0 {
		destRaw = raw[:sp]
		rest = strings.TrimSpace(raw[sp+1:])
	} else {
		destRaw = raw
	}
	dest, ok := parseBareLinkDest(destRaw)
	if !ok || dest == "" {
		return "", ""
	}
	if rest == "" {
		return dest, ""
	}
	t, ok := parseLinkTitle(rest)
	if !ok {
		return "", ""
	}
	return dest, t
}

func parseBareLinkDest(raw string) (string, bool) {
	var b strings.Builder
	depth := 0
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch <= 0x20 || ch == 0x7f {
			return "", false
		}
		if ch == '\\' && i+1 < len(raw) && isASCIIPunct(raw[i+1]) {
			b.WriteByte(raw[i+1])
			i++
			continue
		}
		if ch == '(' {
			depth++
			if depth > maxLinkParenDepth {
				return "", false
			}
		} else if ch == ')' {
			if depth == 0 {
				return "", false
			}
			depth--
		}
		b.WriteByte(ch)
	}
	if depth != 0 {
		return "", false
	}
	return b.String(), true
}

func parseLinkTitle(rest string) (string, bool) {
	if len(rest) < 2 {
		return "", false
	}
	openCh := rest[0]
	var closeCh byte
	switch openCh {
	case '"', '\'':
		closeCh = openCh
	case '(':
		closeCh = ')'
	default:
		return "", false
	}
	if rest[len(rest)-1] != closeCh {
		return "", false
	}
	var b strings.Builder
	for i := 1; i < len(rest)-1; i++ {
		ch := rest[i]
		if ch == '\\' && i+1 < len(rest)-1 && isASCIIPunct(rest[i+1]) {
			b.WriteByte(rest[i+1])
			i++
			continue
		}
		if ch == closeCh || (openCh == '(' && ch == '(') {
			return "", false
		}
		b.WriteByte(ch)
	}
	return b.String(), true
}

func isASCIIPunct(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') || (b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}

func unescapeLinkBrackets(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && (s[i+1] == '[' || s[i+1] == ']') {
			b.WriteByte(s[i+1])
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func scanAutolinks(t string, base int, al *policy.FactKind[autolinkDraft], e *policy.Emit) {
	inCode := false
	for i := 0; i < len(t); i++ {
		if t[i] == '`' {
			inCode = !inCode
			continue
		}
		if inCode || t[i] == 0 || t[i] != '<' || isEscapedAt(t, i) {
			continue
		}
		// Do not intercept angle-bracketed destinations inside `[label](<url>`.
		if insideMarkdownLinkDest(t, i) {
			continue
		}
		rest := t[i+1:]
		schemeLen := autolinkSchemeLen(rest)
		if schemeLen == 0 {
			continue
		}
		j := i + 1 + schemeLen
		for j < len(t) {
			ch := t[j]
			if ch == 0 || ch <= 0x20 || ch == 0x7f || ch == '<' || ch == '>' {
				break
			}
			j++
		}
		// Require non-empty body after the scheme prefix and disallow already-closed
		// text before typing '>' unless '>' is right at j (which shouldn't match AtEnd).
		if j <= i+1+schemeLen {
			continue
		}
		raw := t[i+1 : j]
		e.Fact(al.Span(base+i, base+j, autolinkDraft{Label: raw, Target: raw}))
		i = j - 1
	}
}

func insideMarkdownLinkDest(t string, ltPos int) bool {
	k := ltPos - 1
	for k >= 0 && (t[k] == ' ' || t[k] == '\t') {
		k--
	}
	return k >= 1 && t[k] == '(' && t[k-1] == ']'
}

func autolinkSchemeLen(s string) int {
	for _, prefix := range []string{"https://", "http://", "mailto:"} {
		if len(s) > len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
			return len(prefix)
		}
	}
	return 0
}

// --- inline handlers ---------------------------------------------------------

func closeHighlight(c *policy.Ctx, _ vocab.Type, at policy.At[hlRun]) policy.Result {
	f := *at.Fact
	head := c.Head().Pos
	ref := head.Ref()
	end := head.Offset
	if end <= f.Inner.From.At+1 {
		return policy.Pass
	}
	in, ok := c.Inline(ref)
	if !ok {
		return policy.Pass
	}
	outside := in.MarksAt(f.Outer.From.At)
	if outside == nil {
		outside = c.Doc().Marks().Empty()
	}
	contentEnd := end - 1 // drop the trailing half '='
	span := []vocab.Span{{Slot: ref, From: f.Inner.From.At, To: contentEnd}}
	ops := []vocab.Edit{
		vocab.ApplyMark(span, doc.Mark{Kind: profile.MarkHighlight}),
		vocab.Ops(doc.EditText{At: ref, From: contentEnd, To: end}),
		vocab.Ops(doc.EditText{At: ref, From: f.Outer.From.At, To: f.Inner.From.At}),
	}
	return policy.Result{Edits: ops, Pending: outside, Effects: []policy.Effect{{Kind: policy.EffectReveal}}}
}

func closeWikilink(c *policy.Ctx, _ vocab.Type, at policy.At[wikilinkDraft]) policy.Result {
	f := *at.Fact
	ref := at.Slot
	in, ok := c.Inline(ref)
	if !ok {
		return policy.Pass
	}
	from, to := f.Outer.From.At, f.Outer.To.At
	flat := in.Flat()
	// Consume an auto-closed trailing ']' left by pairs when present.
	replaceTo := to
	if replaceTo < len(flat) && flat[replaceTo] == ']' {
		replaceTo++
	}
	outside := in.MarksAt(from)
	if outside == nil {
		outside = c.Doc().Marks().Empty()
	}
	marks := outside
	for _, o := range marks.Marks() {
		if vocab.Excludes(c.Doc().Schema(), profile.MarkWikilink, o.Kind) {
			marks = marks.Without(o.Kind)
		}
	}
	marks = marks.With(profile.WikilinkMark(at.Data.Target, at.Data.Alias))
	display := at.Data.Target
	if at.Data.Alias != "" {
		display = at.Data.Alias
	}
	caret := doc.Collapsed(doc.CaretAt(doc.At(ref, from+len(display))))
	return policy.Result{
		Edits: []vocab.Edit{vocab.Ops(doc.EditText{
			At:    ref,
			From:  from,
			To:    replaceTo,
			Items: []doc.Item{doc.TextItem(display, marks)},
		})},
		Selection: &caret,
		Pending:   outside,
		Effects:   []policy.Effect{{Kind: policy.EffectReveal}},
	}
}

func closeLink(c *policy.Ctx, _ vocab.Type, at policy.At[linkDraft]) policy.Result {
	f := *at.Fact
	ref := at.Slot
	in, ok := c.Inline(ref)
	if !ok {
		return policy.Pass
	}
	from, to := f.Outer.From.At-at.Data.LeadLen, f.Outer.To.At
	if from < 0 {
		return policy.Pass
	}
	labelFrom := from + 1
	labelTo := f.Outer.From.At - 2
	flat := in.Flat()
	// Consume an auto-closed trailing ')' left by pairs when present.
	replaceTo := to
	if replaceTo < len(flat) && flat[replaceTo] == ')' {
		replaceTo++
	}
	outside := in.MarksAt(from)
	if outside == nil {
		outside = c.Doc().Marks().Empty()
	}
	linkMark := profile.LinkMark(at.Data.Target, at.Data.Title)

	// Slice the original label items so inner inline marks (bold, italic,
	// strike, highlight, inline code) are preserved under MarkLink.
	var items []doc.Item
	displayLen := 0
	if labelFrom < labelTo {
		in.Each(func(atOff int, it doc.Item) bool {
			lo, hi := max(atOff, labelFrom), min(atOff+it.Len(), labelTo)
			if lo >= hi {
				return atOff < labelTo
			}
			if it.Node != nil {
				items = append(items, it)
				displayLen += it.Len()
				return true
			}
			sub := it.Text[lo-atOff : hi-atOff]
			m := it.Marks
			if m == nil {
				m = c.Doc().Marks().Empty()
			}
			if !profile.Schema().Literal(m) {
				sub = unescapeLinkBrackets(sub)
			}
			if sub == "" {
				return true
			}
			for _, o := range m.Marks() {
				if vocab.Excludes(c.Doc().Schema(), profile.MarkLink, o.Kind) {
					m = m.Without(o.Kind)
				}
			}
			m = m.With(linkMark)
			items = append(items, doc.TextItem(sub, m))
			displayLen += len(sub)
			return true
		})
	}
	// Empty label `[](url)` falls back to displaying the URL itself.
	if len(items) == 0 {
		marks := outside
		for _, o := range marks.Marks() {
			if vocab.Excludes(c.Doc().Schema(), profile.MarkLink, o.Kind) {
				marks = marks.Without(o.Kind)
			}
		}
		marks = marks.With(linkMark)
		items = []doc.Item{doc.TextItem(at.Data.Target, marks)}
		displayLen = len(at.Data.Target)
	}
	caret := doc.Collapsed(doc.CaretAt(doc.At(ref, from+displayLen)))
	return policy.Result{
		Edits: []vocab.Edit{vocab.Ops(doc.EditText{
			At:    ref,
			From:  from,
			To:    replaceTo,
			Items: items,
		})},
		Selection: &caret,
		Pending:   outside,
		Effects:   []policy.Effect{{Kind: policy.EffectReveal}},
	}
}

func closeAutolink(c *policy.Ctx, _ vocab.Type, at policy.At[autolinkDraft]) policy.Result {
	f := *at.Fact
	ref := at.Slot
	in, ok := c.Inline(ref)
	if !ok {
		return policy.Pass
	}
	from, to := f.Outer.From.At, f.Outer.To.At
	flat := in.Flat()
	replaceTo := to
	if replaceTo < len(flat) && flat[replaceTo] == '>' {
		replaceTo++
	}
	outside := in.MarksAt(from)
	if outside == nil {
		outside = c.Doc().Marks().Empty()
	}
	marks := outside
	for _, o := range marks.Marks() {
		if vocab.Excludes(c.Doc().Schema(), profile.MarkLink, o.Kind) {
			marks = marks.Without(o.Kind)
		}
	}
	marks = marks.With(profile.LinkMarkWithRef(at.Data.Target, "", "", profile.LinkStyleAuto))
	display := at.Data.Label
	caret := doc.Collapsed(doc.CaretAt(doc.At(ref, from+len(display))))
	return policy.Result{
		Edits: []vocab.Edit{vocab.Ops(doc.EditText{
			At:    ref,
			From:  from,
			To:    replaceTo,
			Items: []doc.Item{doc.TextItem(display, marks)},
		})},
		Selection: &caret,
		Pending:   outside,
		Effects:   []policy.Effect{{Kind: policy.EffectReveal}},
	}
}

// --- block triggers ----------------------------------------------------------

func analyzeBlockTriggers(cfg blockCfg, bt *policy.FactKind[blockTrigger]) func(u *policy.Unit, e *policy.Emit) {
	return func(u *policy.Unit, e *policy.Emit) {
		t := u.Text()
		if t == "" {
			return
		}
		inQuote := len(u.Enclosing) > 0 && u.Enclosing[len(u.Enclosing)-1] == profile.Quote
		topLevel := len(u.Enclosing) == 1 && u.Enclosing[0] == profile.Page

		if cfg.Callouts {
			if inQuote {
				if hdr, ok := callout.ParseHeader(t); ok {
					e.Fact(bt.Span(0, len(t), blockTrigger{
						Kind:    triggerCallout,
						InQuote: true,
						Callout: calloutSpecFromHeader(hdr),
					}))
					return
				}
			} else if strings.HasPrefix(t, ">") {
				rest := strings.TrimPrefix(strings.TrimPrefix(t, ">"), " ")
				if hdr, ok := callout.ParseHeader(rest); ok {
					e.Fact(bt.Span(0, len(t), blockTrigger{
						Kind:    triggerCallout,
						InQuote: false,
						Callout: calloutSpecFromHeader(hdr),
					}))
					return
				}
			}
		}

		if cfg.Disclosures {
			lower := strings.ToLower(strings.TrimSpace(t))
			if lower == "<details>" || lower == "<details open>" {
				e.Fact(bt.Span(0, len(t), blockTrigger{
					Kind:     triggerDisclosure,
					DiscOpen: true,
				}))
				return
			}
		}

		if cfg.Frontmatter && topLevel {
			if t == "---" {
				e.Fact(bt.Span(0, len(t), blockTrigger{
					Kind:     triggerFrontmatter,
					FMFormat: profile.FrontmatterYAML,
				}))
				return
			}
			if t == "+++" {
				e.Fact(bt.Span(0, len(t), blockTrigger{
					Kind:     triggerFrontmatter,
					FMFormat: profile.FrontmatterTOML,
				}))
				return
			}
		}
	}
}

func calloutSpecFromHeader(hdr callout.Header) profile.CalloutSpec {
	tone := profile.CalloutTone(callout.ResolveTone(hdr.Kind))
	if tone == "" {
		tone = profile.NormalizeCalloutTone(hdr.Kind)
	}
	return profile.CalloutSpec{
		Tone:      tone,
		Title:     strings.TrimSpace(hdr.Title),
		Foldable:  hdr.Fold == '+' || hdr.Fold == '-',
		Collapsed: hdr.Fold == '-',
		RawType:   strings.ToLower(hdr.Kind),
	}
}

func applyBlockTrigger(c *policy.Ctx, _ vocab.Break, at policy.At[blockTrigger]) policy.Result {
	switch at.Data.Kind {
	case triggerCallout:
		return makeCallout(c, at)
	case triggerDisclosure:
		return makeDisclosure(c, at)
	case triggerFrontmatter:
		return makeFrontmatter(c, at)
	}
	return policy.Pass
}

func makeCallout(c *policy.Ctx, at policy.At[blockTrigger]) policy.Result {
	r := c.Doc()
	para := at.Node
	spec := at.Data.Callout

	var targetID doc.ID
	var body []*doc.Node
	if at.Data.InQuote {
		quoteID, slot, idx, ok := vocab.Index(r, para.ID())
		if !ok || idx != 0 {
			return policy.Pass
		}
		quoteNode, ok := r.Node(quoteID)
		if !ok || quoteNode.Kind() != profile.Quote {
			return policy.Pass
		}
		targetID = quoteID
		// Preserve any sibling blocks already inside the quote after the header paragraph.
		for i := 1; i < quoteNode.Slot(slot).Len(); i++ {
			body = append(body, vocab.Fresh(quoteNode.Slot(slot).Child(i)))
		}
	} else {
		targetID = para.ID()
	}
	if len(body) == 0 {
		body = []*doc.Node{profile.NewParagraph()}
	}

	parent, pslot, pindex, ok := vocab.Index(r, targetID)
	if !ok {
		return policy.Pass
	}
	if ps, ok := vocab.SlotSpec(r, doc.SlotRef{Node: parent, Slot: pslot}); !ok || ps.Accepts == nil || !ps.Accepts(profile.KindCallout) {
		return policy.Pass
	}

	co := profile.NewCallout(spec, body...)
	nodes := []*doc.Node{co}
	caretIdx := pindex
	if spec.Collapsed {
		// Keep a paragraph right after a newly created collapsed callout so the
		// caret has a visible stop to land on.
		nodes = append(nodes, profile.NewParagraph())
		caretIdx = pindex + 1
	}

	res := policy.Do(func(tx *doc.Tx) error {
		if err := tx.Apply(doc.Remove{IDs: []doc.ID{targetID}}); err != nil {
			return err
		}
		return tx.Apply(doc.Insert{Parent: parent, Slot: pslot, Index: pindex, Nodes: nodes})
	})
	res.Then = func(r doc.Reader) doc.Selection {
		if cb, ok := vocab.BlockCaret(r, doc.Pos{Node: parent, Slot: pslot, Offset: caretIdx}, vocab.Backward); ok {
			return doc.Collapsed(cb)
		}
		return doc.Collapsed(doc.CaretAt(doc.Pos{Node: parent, Slot: pslot, Offset: caretIdx}))
	}
	res.Effects = []policy.Effect{{Kind: policy.EffectReveal}}
	return res
}

func makeDisclosure(c *policy.Ctx, at policy.At[blockTrigger]) policy.Result {
	r := c.Doc()
	para := at.Node
	parent, pslot, pindex, ok := vocab.Index(r, para.ID())
	if !ok {
		return policy.Pass
	}
	if ps, ok := vocab.SlotSpec(r, doc.SlotRef{Node: parent, Slot: pslot}); !ok || ps.Accepts == nil || !ps.Accepts(profile.KindDisclosure) {
		return policy.Pass
	}
	disc := profile.NewDisclosure(profile.DisclosureSpec{Summary: "Details", Open: at.Data.DiscOpen}, profile.NewParagraph())
	res := policy.Do(func(tx *doc.Tx) error {
		if err := tx.Apply(doc.Remove{IDs: []doc.ID{para.ID()}}); err != nil {
			return err
		}
		return tx.Apply(doc.Insert{Parent: parent, Slot: pslot, Index: pindex, Nodes: []*doc.Node{disc}})
	})
	res.Then = func(r doc.Reader) doc.Selection {
		if cb, ok := vocab.BlockCaret(r, doc.Pos{Node: parent, Slot: pslot, Offset: pindex}, vocab.Backward); ok {
			return doc.Collapsed(cb)
		}
		return doc.Collapsed(doc.CaretAt(doc.Pos{Node: parent, Slot: pslot, Offset: pindex}))
	}
	res.Effects = []policy.Effect{{Kind: policy.EffectReveal}}
	return res
}

func makeFrontmatter(c *policy.Ctx, at policy.At[blockTrigger]) policy.Result {
	r := c.Doc()
	para := at.Node
	parent, pslot, pindex, ok := vocab.Index(r, para.ID())
	if !ok || pindex != 0 {
		// Only "---" on line 1 (block 0 of the Page) becomes frontmatter;
		// later "---" lines pass to markdown to become dividers.
		return policy.Pass
	}
	pageNode, ok := r.Node(parent)
	if !ok || pageNode.Kind() != profile.Page {
		return policy.Pass
	}
	fm := profile.NewFrontmatter(at.Data.FMFormat, "", nil)
	nodes := []*doc.Node{fm}
	if pageNode.Slot(pslot).Len() == 1 {
		nodes = append(nodes, profile.NewParagraph())
	}
	res := policy.Do(func(tx *doc.Tx) error {
		if err := tx.Apply(doc.Remove{IDs: []doc.ID{para.ID()}}); err != nil {
			return err
		}
		return tx.Apply(doc.Insert{Parent: parent, Slot: pslot, Index: 0, Nodes: nodes})
	})
	res.Then = func(r doc.Reader) doc.Selection {
		if cb, ok := vocab.BlockCaret(r, doc.Pos{Node: parent, Slot: pslot, Offset: 0}, vocab.Backward); ok {
			return doc.Collapsed(cb)
		}
		return doc.Collapsed(doc.CaretAt(doc.Pos{Node: parent, Slot: pslot, Offset: 0}))
	}
	res.Effects = []policy.Effect{{Kind: policy.EffectReveal}}
	return res
}

// --- frontmatter live property sync ------------------------------------------

func syncFrontmatterProps(c *policy.Ctx, site policy.Site) policy.Result {
	n, ok := c.Doc().Node(site.Slot.Node)
	if !ok || n.Kind() != profile.KindFrontmatter {
		return policy.Swallow
	}
	format := profile.FrontmatterFormatOf(n)
	want := parseFrontmatterProps(n.Text(), format)
	if sameProps(profile.FrontmatterPropsOf(n), want) {
		return policy.Swallow
	}
	return policy.Do(vocab.SetAttrs(n.ID(), frontmatterAttrs(format, want)))
}

// --- toggle intents ----------------------------------------------------------

func toggleCallout(c *policy.Ctx, in ToggleCallout, _ policy.At[doc.SlotRef]) policy.Result {
	r := c.Doc()
	id := in.ID
	if id == 0 {
		for _, anc := range append([]doc.ID{c.Head().Pos.Node}, doc.Ancestors(r, c.Head().Pos.Node)...) {
			if n, ok := r.Node(anc); ok && n.Kind() == profile.KindCallout {
				id = anc
				break
			}
		}
	}
	n, ok := r.Node(id)
	if !ok || n.Kind() != profile.KindCallout {
		return policy.Swallow
	}
	spec := profile.CalloutOf(n)
	spec.Foldable = true
	spec.Collapsed = !spec.Collapsed
	attrs := profile.Schema().Canonical(profile.KindCallout, doc.MakeAttrs(
		doc.Field{Num: profile.FieldCalloutTone, Value: doc.Text(string(spec.Tone))},
		doc.Field{Num: profile.FieldCalloutTitle, Value: doc.Text(spec.Title)},
		doc.Field{Num: profile.FieldCalloutFoldable, Value: doc.Bool(spec.Foldable)},
		doc.Field{Num: profile.FieldCalloutCollapsed, Value: doc.Bool(spec.Collapsed)},
		doc.Field{Num: profile.FieldCalloutType, Value: doc.Text(spec.RawType)},
	))
	return policy.Do(vocab.SetAttrs(n.ID(), attrs))
}

func toggleDisclosure(c *policy.Ctx, in ToggleDisclosure, _ policy.At[doc.SlotRef]) policy.Result {
	r := c.Doc()
	id := in.ID
	if id == 0 {
		for _, anc := range append([]doc.ID{c.Head().Pos.Node}, doc.Ancestors(r, c.Head().Pos.Node)...) {
			if n, ok := r.Node(anc); ok && n.Kind() == profile.KindDisclosure {
				id = anc
				break
			}
		}
	}
	if id != 0 {
		n, ok := r.Node(id)
		if !ok || n.Kind() != profile.KindDisclosure {
			return policy.Swallow
		}
		spec := profile.DisclosureOf(n)
		spec.Open = !spec.Open
		attrs := profile.Schema().Canonical(profile.KindDisclosure, doc.MakeAttrs(
			doc.Field{Num: profile.FieldDisclosureSummary, Value: doc.Text(spec.Summary)},
			doc.Field{Num: profile.FieldDisclosureOpen, Value: doc.Bool(spec.Open)},
			doc.Field{Num: profile.FieldDisclosureRawAttrs, Value: doc.Text(spec.RawAttrs)},
			doc.Field{Num: profile.FieldDisclosureRawSummary, Value: doc.Text(spec.RawSummary)},
		))
		return policy.Do(vocab.SetAttrs(n.ID(), attrs))
	}

	// Outside any disclosure: wrap the caret's current block into a new open disclosure.
	block, ok := vocab.Block(r, c.Head().Pos)
	if !ok || !vocab.Accepts(r, block.ID(), profile.KindDisclosure) {
		return policy.Swallow
	}
	attrs := profile.Schema().Canonical(profile.KindDisclosure, doc.MakeAttrs(
		doc.Field{Num: profile.FieldDisclosureSummary, Value: doc.Text("Details")},
		doc.Field{Num: profile.FieldDisclosureOpen, Value: doc.Bool(true)},
	))
	return policy.Do(vocab.Wrap([]doc.ID{block.ID()}, profile.KindDisclosure, attrs))
}
