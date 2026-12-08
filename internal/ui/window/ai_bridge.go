package window

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/core/aiworkspace"
	"github.com/caelyreth/incipit/internal/core/vaultcontext"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
)

type ragNoteRef struct {
	AbsPath string
	Title   string
}

// aiBridge connects the Desk AI Workspace pane (⌘J) to internal/core/aiworkspace
// and internal/core/vaultcontext (Rust NEON SIMD Top-K cosine RAG).
type aiBridge struct {
	mu           sync.RWMutex
	messages     []shell.AIMessage
	busy         bool
	cancel       context.CancelFunc
	requestGen   uint64
	ragIndex     *vaultcontext.Index
	ragCiteMap   map[string]ragNoteRef
	ragRev       uint64
	ragNoteCount int
	ragStale     bool
	config       aiworkspace.Config

	// Optional hooks for deterministic concurrency & race testing.
	ragHook func(context.Context)
	chatFn  func(context.Context, aiworkspace.Config, []aiworkspace.Message, func(string, aiworkspace.StreamProgress)) (aiworkspace.ChatReply, error)
}

func newAIBridge() *aiBridge {
	return &aiBridge{
		ragStale: true,
		config:   defaultAIConfig(),
	}
}

func defaultAIConfig() aiworkspace.Config {
	// Respect standard environment configuration when present; when unconfigured,
	// local Vault RAG retrieval still runs cleanly offline with wikilink citations.
	if key := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")); key != "" {
		base := strings.TrimSpace(os.Getenv("ANTHROPIC_BASE_URL"))
		if base == "" {
			base = "https://api.anthropic.com"
		}
		model := strings.TrimSpace(os.Getenv("ANTHROPIC_MODEL"))
		if model == "" {
			model = "claude-sonnet-4-20250514"
		}
		return aiworkspace.Config{
			Protocol: aiworkspace.ProtocolAnthropic,
			BaseURL:  base,
			APIKey:   key,
			Model:    model,
		}
	}
	if key := strings.TrimSpace(os.Getenv("OPENAI_API_KEY")); key != "" {
		base := strings.TrimSpace(os.Getenv("OPENAI_BASE_URL"))
		if base == "" {
			base = "https://api.openai.com/v1"
		}
		model := strings.TrimSpace(os.Getenv("OPENAI_MODEL"))
		if model == "" {
			model = "gpt-4o-mini"
		}
		return aiworkspace.Config{
			Protocol: aiworkspace.ProtocolOpenAI,
			BaseURL:  base,
			APIKey:   key,
			Model:    model,
		}
	}
	return aiworkspace.Config{}
}

func (b *aiBridge) markCorpusStale() {
	b.mu.Lock()
	b.ragStale = true
	b.mu.Unlock()
}

func (b *aiBridge) snapshotMessages() []shell.AIMessage {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]shell.AIMessage, len(b.messages))
	copy(out, b.messages)
	return out
}

func (b *aiBridge) isBusy() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.busy
}

func (b *aiBridge) providerLabel() string {
	b.mu.RLock()
	cfg := b.config
	b.mu.RUnlock()
	if strings.TrimSpace(cfg.Model) == "" {
		return ""
	}
	return cfg.Model
}

func (b *aiBridge) ragCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.ragNoteCount
}

func (b *aiBridge) clear() {
	b.mu.Lock()
	b.requestGen++
	if b.cancel != nil {
		b.cancel()
		b.cancel = nil
	}
	b.messages = nil
	b.busy = false
	b.mu.Unlock()
}

func (a *AppState) ensureRAGIndex(ctx context.Context) (*vaultcontext.Index, map[string]ragNoteRef) {
	if a == nil || a.vault == nil || a.vault.index == nil || a.ai == nil {
		return nil, nil
	}
	rev := a.vaultRev()

	// Check revision-keyed cache BEFORE reading any files from disk (P2-13).
	a.ai.mu.RLock()
	hook := a.ai.ragHook
	if a.ai.ragIndex != nil && !a.ai.ragStale && a.ai.ragRev == rev {
		idx := a.ai.ragIndex
		citeMap := a.ai.ragCiteMap
		a.ai.mu.RUnlock()
		if hook != nil {
			hook(ctx)
		}
		return idx, citeMap
	}
	a.ai.mu.RUnlock()

	if hook != nil {
		hook(ctx)
	}
	if ctx.Err() != nil {
		return nil, nil
	}

	notes := a.vault.index.Notes("")
	if len(notes) == 0 {
		return nil, nil
	}

	citeMap := make(map[string]ragNoteRef, len(notes))
	docs := make([]vaultcontext.Document, 0, len(notes))
	for _, n := range notes {
		if ctx.Err() != nil {
			return nil, nil
		}
		raw, err := os.ReadFile(n.Path)
		if err != nil {
			continue
		}
		// Use a stable, unambiguous note key (PageKey / StableID) that is always
		// a valid fs.ValidPath so duplicate relative names across vaults never collide.
		docKey := ""
		if n.PageKey != 0 {
			docKey = fmt.Sprintf("k%d.md", n.PageKey)
		} else {
			docKey = strings.ReplaceAll(a.vault.mgr.StableID(n.Path), ":", "_") + ".md"
		}
		if _, dup := citeMap[docKey]; dup {
			continue
		}
		title := n.Title
		if title == "" {
			title = strings.TrimSuffix(filepath.Base(n.Path), filepath.Ext(n.Path))
		}
		citeMap[docKey] = ragNoteRef{AbsPath: n.Path, Title: title}
		docs = append(docs, vaultcontext.Document{Path: docKey, Text: string(raw)})
	}
	if len(docs) == 0 {
		return nil, nil
	}

	idx, err := vaultcontext.Build(ctx, docs, vaultcontext.Quick)
	if err != nil {
		return nil, nil
	}

	// Publish to cache ONLY if the vault revision has not advanced while building.
	if a.vaultRev() == rev {
		a.ai.mu.Lock()
		if a.vaultRev() == rev {
			a.ai.ragIndex = idx
			a.ai.ragCiteMap = citeMap
			a.ai.ragRev = rev
			a.ai.ragNoteCount = idx.FileCount()
			a.ai.ragStale = false
		}
		a.ai.mu.Unlock()
	}
	return idx, citeMap
}

func (a *AppState) sendAIPrompt(prompt string) {
	if a == nil || a.ai == nil {
		return
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return
	}

	a.ai.mu.Lock()
	if a.ai.cancel != nil {
		a.ai.cancel()
	}
	a.ai.requestGen++
	gen := a.ai.requestGen
	ctx, cancel := context.WithCancel(context.Background())
	a.ai.cancel = cancel
	a.ai.busy = true
	a.ai.messages = append(a.ai.messages,
		shell.AIMessage{Role: "user", Content: prompt},
		shell.AIMessage{Role: "assistant", Streaming: true},
	)
	assistantIdx := len(a.ai.messages) - 1
	// Capture an immutable snapshot of message history under lock so Clear()
	// while in flight can never cause an out-of-bounds slice panic (P1-7).
	history := make([]aiworkspace.Message, 0, assistantIdx)
	for _, m := range a.ai.messages[:assistantIdx] {
		if m.Content != "" {
			history = append(history, aiworkspace.Message{Role: m.Role, Content: m.Content})
		}
	}
	cfg := a.ai.config
	chatFn := a.ai.chatFn
	a.ai.mu.Unlock()

	if chatFn == nil {
		chatFn = aiworkspace.Chat
	}

	go func() {
		defer cancel()
		idx, citeMap := a.ensureRAGIndex(ctx)
		if ctx.Err() != nil {
			return
		}
		var citations []shell.AICitation
		var ctxBuilder strings.Builder
		if idx != nil {
			if matches, err := idx.Search(ctx, prompt); err == nil {
				for _, m := range matches {
					ref := citeMap[m.Path]
					absPath := ref.AbsPath
					title := ref.Title
					if title == "" {
						title = strings.TrimSuffix(filepath.Base(m.Path), filepath.Ext(m.Path))
					}
					snippet := formatRAGExcerpt(m.Text, prompt, 240)
					citations = append(citations, shell.AICitation{
						Path:    absPath,
						Title:   title,
						Snippet: snippet,
						Score:   m.Score,
					})
					fmt.Fprintf(&ctxBuilder, "[[%s]]:\n%s\n\n", title, snippet)
				}
			}
		}
		if ctx.Err() != nil {
			return
		}

		// If no remote LLM model is configured, present retrieved local RAG passages cleanly.
		if strings.TrimSpace(cfg.Model) == "" {
			var reply strings.Builder
			if len(citations) > 0 {
				reply.WriteString(locales.AiLocalPassagesFound(len(citations)))
				for _, cite := range citations {
					fmt.Fprintf(&reply, "\n\n%s — %s", cite.Title, cite.Snippet)
				}
			} else {
				reply.WriteString(locales.AiNoMatchingPassages())
			}
			a.finishAIMessage(gen, assistantIdx, reply.String(), citations, "")
			return
		}

		// Build conversation with retrieved RAG context injected from the immutable history snapshot.
		reqMsgs := make([]aiworkspace.Message, 0, len(history)+1)
		systemPrompt := aiworkspace.BuildVaultSystemPrompt(ctxBuilder.String())
		reqMsgs = append(reqMsgs, aiworkspace.Message{Role: "system", Content: systemPrompt})
		reqMsgs = append(reqMsgs, history...)

		var streamed strings.Builder
		reply, err := chatFn(ctx, cfg, reqMsgs, func(delta string, _ aiworkspace.StreamProgress) {
			if ctx.Err() != nil {
				return
			}
			streamed.WriteString(delta)
			text := streamed.String()
			a.ai.mu.Lock()
			if a.ai.requestGen == gen && assistantIdx < len(a.ai.messages) {
				a.ai.messages[assistantIdx].Content = text
				a.ai.messages[assistantIdx].Citations = citations
			}
			a.ai.mu.Unlock()
			a.wakeNonBlocking()
		})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			a.finishAIMessage(gen, assistantIdx, streamed.String(), citations, err.Error())
			return
		}
		a.finishAIMessage(gen, assistantIdx, reply.Text, citations, "")
	}()
}

func (a *AppState) finishAIMessage(gen uint64, idx int, text string, citations []shell.AICitation, errText string) {
	a.ai.mu.Lock()
	if a.ai.requestGen != gen {
		a.ai.mu.Unlock()
		return
	}
	if idx < len(a.ai.messages) {
		a.ai.messages[idx].Content = text
		a.ai.messages[idx].Citations = citations
		a.ai.messages[idx].Streaming = false
		a.ai.messages[idx].Error = errText
	}
	a.ai.busy = false
	a.ai.cancel = nil
	a.ai.mu.Unlock()
	a.wakeNonBlocking()
}

var (
	reWikilinkAlias = regexp.MustCompile(`\[\[[^\[\]|]+\|([^\[\]]+)\]\]`)
	reWikilinkPlain = regexp.MustCompile(`\[\[([^\[\]]+)\]\]`)
	reMarkdownLink  = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	reHTMLTag       = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	reCalloutMarker = regexp.MustCompile(`^\[![a-zA-Z0-9_-]+\][+-]?\s*`)
	reHeadingPrefix = regexp.MustCompile(`^#{1,6}\s+`)
)

var ragStopWords = map[string]bool{
	"a": true, "an": true, "the": true, "is": true, "are": true, "was": true,
	"were": true, "be": true, "do": true, "does": true, "did": true, "how": true,
	"what": true, "why": true, "when": true, "where": true, "who": true,
	"in": true, "on": true, "at": true, "of": true, "to": true, "for": true,
	"and": true, "or": true, "with": true, "from": true, "by": true, "it": true,
	"this": true, "that": true, "work": true, "works": true,
}

// formatRAGExcerpt extracts the passage within chunkText that best matches
// query and strips raw Markdown syntax (**, ==, [[target|alias]], HTML tags)
// so local RAG answers show the relevant matching explanation cleanly.
func formatRAGExcerpt(chunkText, query string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 240
	}
	paras := splitCleanParagraphs(chunkText)
	if len(paras) == 0 {
		return truncateRunesWord(cleanMarkdownExcerpt(chunkText), maxRunes)
	}
	tokens := ragQueryTokens(query)
	bestIdx := 0
	bestScore := -1
	for i, p := range paras {
		low := strings.ToLower(p)
		score := 0
		for _, tok := range tokens {
			if strings.Contains(low, tok) {
				score += 10
			}
		}
		// Prefer explanatory body paragraphs over very short titles on ties.
		if score > 0 && utf8.RuneCountInString(p) >= 40 {
			score += 2
		}
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	chosen := paras[bestIdx]
	// If the best-matching paragraph is a short heading or <summary> question,
	// include the immediately following explanatory paragraph.
	if bestIdx+1 < len(paras) && utf8.RuneCountInString(chosen) < 90 {
		chosen = chosen + " " + paras[bestIdx+1]
	}
	return truncateRunesWord(chosen, maxRunes)
}

func splitCleanParagraphs(raw string) []string {
	// Treat disclosure/summary tags as paragraph boundaries so FAQ Q&A cleanly separates.
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "</summary>", "\n\n")
	normalized = strings.ReplaceAll(normalized, "<summary>", "\n\n")
	normalized = strings.ReplaceAll(normalized, "</details>", "\n\n")

	lines := strings.Split(normalized, "\n")
	var paras []string
	var cur []string
	flush := func() {
		if len(cur) == 0 {
			return
		}
		joined := cleanMarkdownExcerpt(strings.Join(cur, " "))
		if joined != "" {
			paras = append(paras, joined)
		}
		cur = cur[:0]
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "<details") {
			flush()
			continue
		}
		// Headings start a new paragraph block.
		if strings.HasPrefix(trimmed, "#") {
			flush()
		}
		cur = append(cur, trimmed)
		if strings.HasPrefix(trimmed, "#") {
			flush()
		}
	}
	flush()
	return paras
}

func cleanMarkdownExcerpt(s string) string {
	s = reHTMLTag.ReplaceAllString(s, " ")
	s = reWikilinkAlias.ReplaceAllString(s, "$1")
	s = reWikilinkPlain.ReplaceAllString(s, "$1")
	s = reMarkdownLink.ReplaceAllString(s, "$1")

	lines := strings.Split(s, "\n")
	for i, line := range lines {
		t := strings.TrimSpace(line)
		for strings.HasPrefix(t, ">") {
			t = strings.TrimSpace(strings.TrimPrefix(t, ">"))
		}
		t = reCalloutMarker.ReplaceAllString(t, "")
		t = reHeadingPrefix.ReplaceAllString(t, "")
		lines[i] = t
	}
	s = strings.Join(lines, " ")
	replacer := strings.NewReplacer(
		"**", "",
		"__", "",
		"==", "",
		"~~", "",
		"`", "",
	)
	s = replacer.Replace(s)
	// Strip single emphasis asterisks wrapping words without breaking math like a * b.
	s = stripInlineAsterisks(s)
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

func stripInlineAsterisks(s string) string {
	if !strings.ContainsRune(s, '*') {
		return s
	}
	var b strings.Builder
	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		if runes[i] == '*' {
			prevSpace := i == 0 || unicode.IsSpace(runes[i-1])
			nextSpace := i+1 >= len(runes) || unicode.IsSpace(runes[i+1])
			if prevSpace != nextSpace {
				continue
			}
		}
		b.WriteRune(runes[i])
	}
	return b.String()
}

func ragQueryTokens(query string) []string {
	var out []string
	seen := map[string]bool{}
	var cur []rune
	flush := func() {
		if len(cur) == 0 {
			return
		}
		tok := strings.ToLower(string(cur))
		cur = cur[:0]
		if utf8.RuneCountInString(tok) < 2 || ragStopWords[tok] || seen[tok] {
			return
		}
		seen[tok] = true
		out = append(out, tok)
	}
	for _, r := range query {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur = append(cur, r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func truncateRunesWord(s string, maxRunes int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	cut := maxRunes
	for i := maxRunes; i > maxRunes-32 && i > 0; i-- {
		if unicode.IsSpace(runes[i]) {
			cut = i
			break
		}
	}
	return strings.TrimRightFunc(string(runes[:cut]), unicode.IsSpace) + "…"
}
