package templates

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Vars supplies values substituted into template placeholders.
type Vars struct {
	Title      string
	Now        time.Time
	DateFormat string
	TimeFormat string
	Custom     map[string]string
}

// TabStop records a byte span in an expanded template for interactive tab-stop
// navigation. Index 0 represents the final cursor position.
type TabStop struct {
	Index   int
	Offset  int
	Length  int
	Default string
}

// Expanded holds the rendered template text together with resolved cursor and
// tab-stop positions.
type Expanded struct {
	Text      string
	Cursor    int
	HasCursor bool
	TabStops  []TabStop
}

const (
	defaultDateFormat = "2006-01-02"
	defaultTimeFormat = "15:04"
)

// Expand substitutes template variables ({{date}}, {{date:FORMAT}}, {date},
// {{time}}, {{time:FORMAT}}, {{title}}, and custom variables) and extracts
// cursor / tab-stop placeholders ({{cursor}}, $0, $1, ${1:default}).
func Expand(source string, vars Vars) Expanded {
	now := vars.Now
	if now.IsZero() {
		now = time.Now()
	}
	dateFmt := vars.DateFormat
	if dateFmt == "" {
		dateFmt = defaultDateFormat
	}
	timeFmt := vars.TimeFormat
	if timeFmt == "" {
		timeFmt = defaultTimeFormat
	}

	var out strings.Builder
	out.Grow(len(source))
	var stops []TabStop
	cursor := -1

	for i := 0; i < len(source); {
		// Escaped dollar or brace placeholder.
		if source[i] == '\\' && i+1 < len(source) && (source[i+1] == '$' || source[i+1] == '{') {
			out.WriteByte(source[i+1])
			i += 2
			continue
		}

		// Double-brace template variables: {{date}}, {{time}}, {{title}}, {{cursor}}, {{date:YYYY-MM-DD}}, {{custom}}.
		if strings.HasPrefix(source[i:], "{{") {
			if end := strings.Index(source[i+2:], "}}"); end >= 0 {
				raw := strings.TrimSpace(source[i+2 : i+2+end])
				nextIdx := i + 2 + end + 2
				if handled, replacement, isCursor := evalBracedVar(raw, now, dateFmt, timeFmt, vars); handled {
					if isCursor {
						if cursor < 0 {
							cursor = out.Len()
						}
						stops = append(stops, TabStop{Index: 0, Offset: out.Len()})
					} else {
						out.WriteString(replacement)
					}
					i = nextIdx
					continue
				}
			}
		}

		// Legacy single-brace {date} from Builtin templates.
		if strings.HasPrefix(source[i:], "{date}") {
			out.WriteString(now.Format("January 2, 2006"))
			i += len("{date}")
			continue
		}

		// Tab-stop placeholders: ${1:default}, ${0}, $1, $0.
		if source[i] == '$' {
			if stop, consumed, ok := parseTabStop(source[i:], out.Len()); ok {
				out.WriteString(stop.Default)
				if stop.Index == 0 && cursor < 0 {
					cursor = stop.Offset
				}
				stops = append(stops, stop)
				i += consumed
				continue
			}
		}

		out.WriteByte(source[i])
		i++
	}

	// Order tab stops: positive indices ascending (1, 2, ...), with 0 (final cursor) last.
	slices.SortStableFunc(stops, func(a, b TabStop) int {
		if a.Index == b.Index {
			return cmp.Compare(a.Offset, b.Offset)
		}
		if a.Index == 0 {
			return 1
		}
		if b.Index == 0 {
			return -1
		}
		return cmp.Compare(a.Index, b.Index)
	})

	result := Expanded{
		Text:     out.String(),
		TabStops: stops,
	}
	if cursor >= 0 {
		result.Cursor = cursor
		result.HasCursor = true
	} else if len(stops) > 0 {
		result.Cursor = stops[0].Offset
		result.HasCursor = true
	}
	return result
}

func evalBracedVar(raw string, now time.Time, dateFmt, timeFmt string, vars Vars) (handled bool, value string, isCursor bool) {
	if raw == "" {
		return false, "", false
	}
	name, arg, hasArg := strings.Cut(raw, ":")
	key := strings.ToLower(strings.TrimSpace(name))
	arg = strings.TrimSpace(arg)
	switch key {
	case "date":
		layout := dateFmt
		if hasArg && arg != "" {
			layout = translateDateLayout(arg)
		}
		return true, now.Format(layout), false
	case "time":
		layout := timeFmt
		if hasArg && arg != "" {
			layout = translateDateLayout(arg)
		}
		return true, now.Format(layout), false
	case "title":
		return true, vars.Title, false
	case "cursor":
		return true, "", true
	default:
		if !hasArg && vars.Custom != nil {
			if v, ok := vars.Custom[raw]; ok {
				return true, v, false
			}
			if v, ok := vars.Custom[key]; ok {
				return true, v, false
			}
		}
		return false, "", false
	}
}

func parseTabStop(s string, offset int) (TabStop, int, bool) {
	if len(s) < 2 || s[0] != '$' {
		return TabStop{}, 0, false
	}
	if s[1] == '{' {
		end := strings.IndexByte(s[2:], '}')
		if end < 0 {
			return TabStop{}, 0, false
		}
		inner := s[2 : 2+end]
		numStr, def, _ := strings.Cut(inner, ":")
		idx, err := strconv.Atoi(numStr)
		if err != nil || idx < 0 {
			return TabStop{}, 0, false
		}
		return TabStop{
			Index:   idx,
			Offset:  offset,
			Length:  len(def),
			Default: def,
		}, 2 + end + 1, true
	}
	if s[1] >= '0' && s[1] <= '9' {
		j := 1
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		idx, err := strconv.Atoi(s[1:j])
		if err != nil || idx < 0 {
			return TabStop{}, 0, false
		}
		return TabStop{
			Index:  idx,
			Offset: offset,
		}, j, true
	}
	return TabStop{}, 0, false
}

// translateDateLayout converts common Obsidian / Moment-style date tokens
// (YYYY, MM, DD, HH, mm, ss) into Go time layout format when present, while
// leaving native Go time layouts untouched.
var dateTokenReplacer = strings.NewReplacer(
	"YYYY", "2006",
	"YY", "06",
	"MMMM", "January",
	"MMM", "Jan",
	"MM", "01",
	"DD", "02",
	"dddd", "Monday",
	"ddd", "Mon",
	"HH", "15",
	"hh", "03",
	"mm", "04",
	"ss", "05",
)

func translateDateLayout(raw string) string {
	return dateTokenReplacer.Replace(raw)
}
