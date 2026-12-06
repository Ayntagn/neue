package mdshortcuts

import (
	"encoding/json"
	"fmt"
	"strings"
)

type obsidianLatexSuiteJSON struct {
	Snippets               string `json:"snippets"`
	SnippetVariables       string `json:"snippetVariables"`
	SnippetsEnabled        *bool  `json:"snippetsEnabled"`
	AutofractionEnabled    bool   `json:"autofractionEnabled"`
	MatrixShortcutsEnabled bool   `json:"matrixShortcutsEnabled"`
	AutoEnlargeBrackets    bool   `json:"autoEnlargeBrackets"`
}

// ParseObsidianLatexSuiteData imports an Obsidian obsidian-latex-suite/data.json
// payload into an object-N/A Config. Individual snippet objects that rely on
// JavaScript function replacements or unsupported JS regex lookarounds are
// skipped cleanly and counted in skipped.
func ParseObsidianLatexSuiteData(data []byte) (cfg Config, skipped int, err error) {
	var raw obsidianLatexSuiteJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return Config{}, 0, fmt.Errorf("invalid Obsidian LaTeX Suite data.json: %w", err)
	}
	vars := make(map[string]string)
	if strings.TrimSpace(raw.SnippetVariables) != "" {
		if err := json.Unmarshal([]byte(raw.SnippetVariables), &vars); err != nil {
			// Ignore malformed optional variables and fall back to built-ins.
			vars = nil
		}
	}
	if len(vars) == 0 {
		vars = nil
	}
	rules, skipped := parseObsidianSnippetsBestEffort(raw.Snippets, vars)
	enabled := true
	if raw.SnippetsEnabled != nil {
		enabled = *raw.SnippetsEnabled
	}
	cfg = Config{
		Enabled:             enabled,
		Rules:               rules,
		SnippetSource:       FormatSnippets(rules),
		Variables:           vars,
		Autofraction:        raw.AutofractionEnabled,
		MatrixShortcuts:     raw.MatrixShortcutsEnabled,
		AutoEnlargeBrackets: raw.AutoEnlargeBrackets,
	}
	return cfg, skipped, nil
}

// parseObsidianSnippetsBestEffort splits top-level `{ ... }` entries from a JS
// snippets array and parses each static rule with ParseSnippets so JS arrow
// function rules (like iden(\d)) or unsupported JS lookbehind regexes don't
// block importing the other 150+ valid rules.
func parseObsidianSnippetsBestEffort(source string, vars map[string]string) (rules []Rule, skipped int) {
	objects := splitTopLevelSnippetObjects(source)
	for _, obj := range objects {
		parsed, err := ParseSnippets("[" + obj + "]")
		if err != nil || len(parsed) != 1 {
			skipped++
			continue
		}
		if _, err := compileRuleWithVars(parsed[0], vars); err != nil {
			skipped++
			continue
		}
		rules = append(rules, parsed[0])
	}
	return rules, skipped
}

func splitTopLevelSnippetObjects(source string) []string {
	var objects []string
	i := 0
	n := len(source)
	// Skip up to first '['.
	for i < n && source[i] != '[' {
		if strings.HasPrefix(source[i:], "//") {
			if nl := strings.IndexByte(source[i:], '\n'); nl >= 0 {
				i += nl + 1
				continue
			}
			return nil
		}
		if strings.HasPrefix(source[i:], "/*") {
			if end := strings.Index(source[i+2:], "*/"); end >= 0 {
				i += end + 4
				continue
			}
			return nil
		}
		i++
	}
	if i >= n {
		return nil
	}
	i++ // consume '['

	depth := 0
	objStart := -1
	inQuote := byte(0)
	inRegex := false
	inRegexClass := false
	prevNonSpace := byte('[')

	for i < n {
		ch := source[i]
		if inQuote != 0 {
			if ch == '\\' && i+1 < n {
				i += 2
				continue
			}
			if ch == inQuote {
				inQuote = 0
				prevNonSpace = '"'
			}
			i++
			continue
		}
		if inRegex {
			if ch == '\\' && i+1 < n {
				i += 2
				continue
			}
			if ch == '[' {
				inRegexClass = true
			} else if ch == ']' {
				inRegexClass = false
			} else if ch == '/' && !inRegexClass {
				inRegex = false
				prevNonSpace = '/'
			}
			i++
			continue
		}
		// Skip comments outside strings/regexes.
		if ch == '/' && i+1 < n && source[i+1] == '/' {
			if nl := strings.IndexByte(source[i:], '\n'); nl >= 0 {
				i += nl + 1
				continue
			}
			break
		}
		if ch == '/' && i+1 < n && source[i+1] == '*' {
			if end := strings.Index(source[i+2:], "*/"); end >= 0 {
				i += end + 4
				continue
			}
			break
		}
		switch ch {
		case '"', '\'', '`':
			inQuote = ch
		case '/':
			if prevNonSpace == ':' || prevNonSpace == ',' || prevNonSpace == '(' || prevNonSpace == '=' {
				inRegex = true
				inRegexClass = false
			}
		case '{':
			if depth == 0 {
				objStart = i
			}
			depth++
			prevNonSpace = '{'
		case '}':
			if depth > 0 {
				depth--
				if depth == 0 && objStart >= 0 {
					objects = append(objects, source[objStart:i+1])
					objStart = -1
				}
			}
			prevNonSpace = '}'
		default:
			if ch != ' ' && ch != '\t' && ch != '\n' && ch != '\r' {
				prevNonSpace = ch
			}
		}
		i++
	}
	return objects
}
