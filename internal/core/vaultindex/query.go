package vaultindex

import (
	"cmp"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"cyberwriter/internal/core/workspace"

	"golang.org/x/text/cases"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

// ErrInvalidQuery indicates that the source is empty or has a malformed clause.
var ErrInvalidQuery = errors.New("invalid query")

// QueryResult contains the visible property headings and matching notes.
// Nil Columns represents LIST. TABLE always includes a separate File column.
type QueryResult struct {
	Columns []string
	Rows    []QueryRow
}

// QueryRow contains the display name and exact Vault-relative path of a note.
// Cells follow the order of the property headings in QueryResult.Columns.
type QueryRow struct {
	Path  string
	Name  string
	Cells []string
}

var queryCaseFold = cases.Fold()

// Query evaluates a fenced query's body against the saved Vault snapshot.
// A nil index acts as an empty snapshot, including when there is no open Vault.
func (index *Index) Query(source string) (QueryResult, error) {
	query, err := parseQuery(source)
	if err != nil {
		return QueryResult{}, err
	}
	var headers []string
	if query.columns != nil {
		headers = make([]string, len(query.columns))
		for i, col := range query.columns {
			headers[i] = col.header
		}
	}
	result := QueryResult{Columns: headers}
	if index == nil || query.limit == 0 {
		return result, nil
	}
	type match struct {
		note *note
		name string
	}
	var matches []match
	for id := range index.notes {
		note := &index.notes[id]
		if query.matches(index, note) {
			matches = append(matches, match{note: note, name: markdownStem(path.Base(note.entry.Path))})
		}
	}
	if len(matches) > 1 {
		if query.sortField == "" {
			names := collate.New(language.Und, collate.IgnoreCase)
			slices.SortStableFunc(matches, func(a, b match) int {
				return names.CompareString(a.name, b.name)
			})
		} else {
			slices.SortStableFunc(matches, func(a, b match) int {
				var order int
				switch query.sortField {
				case "file.mtime":
					order = cmp.Compare(a.note.entry.ModTime().UnixNano(), b.note.entry.ModTime().UnixNano())
				case "file.ctime":
					at := a.note.entry.CreatedTime()
					if at.IsZero() {
						at = a.note.entry.ModTime()
					}
					bt := b.note.entry.CreatedTime()
					if bt.IsZero() {
						bt = b.note.entry.ModTime()
					}
					order = cmp.Compare(at.UnixNano(), bt.UnixNano())
				default:
					av, _ := index.queryFieldValue(a.note, query.sortField)
					bv, _ := index.queryFieldValue(b.note, query.sortField)
					order = compareQueryValues(av, bv)
				}
				if query.descending {
					return -order
				}
				return order
			})
		}
	}
	if query.limit >= 0 && query.limit < len(matches) {
		matches = matches[:query.limit]
	}
	columnKeys := make([]string, len(query.columns))
	for i, column := range query.columns {
		columnKeys[i] = strings.ToLower(column.field)
	}
	result.Rows = make([]QueryRow, 0, len(matches))
	for _, match := range matches {
		row := QueryRow{Path: match.note.entry.Path, Name: match.name}
		if len(columnKeys) != 0 {
			row.Cells = make([]string, len(columnKeys))
			for i, key := range columnKeys {
				val, _ := index.queryFieldValue(match.note, key)
				row.Cells[i] = queryPropertyText(val)
			}
		}
		result.Rows = append(result.Rows, row)
	}
	return result, nil
}

func (index *Index) queryFieldValue(n *note, field string) (workspace.Property, bool) {
	if prop, ok := n.properties[field]; ok {
		return prop, true
	}
	if !strings.HasPrefix(field, "file.") {
		return workspace.Property{}, false
	}
	switch field {
	case "file.name":
		return workspace.Property{Kind: workspace.PropertyText, Text: markdownStem(path.Base(n.entry.Path))}, true
	case "file.path":
		return workspace.Property{Kind: workspace.PropertyText, Text: n.entry.Path}, true
	case "file.folder":
		dir := path.Dir(n.entry.Path)
		if dir == "." {
			dir = ""
		}
		return workspace.Property{Kind: workspace.PropertyText, Text: dir}, true
	case "file.ext":
		return workspace.Property{Kind: workspace.PropertyText, Text: strings.TrimPrefix(path.Ext(n.entry.Path), ".")}, true
	case "file.size":
		return workspace.Property{Kind: workspace.PropertyNumber, Text: strconv.FormatInt(n.entry.Size(), 10)}, true
	case "file.mtime":
		mt := n.entry.ModTime()
		if mt.IsZero() {
			return workspace.Property{Kind: workspace.PropertyNull}, false
		}
		return workspace.Property{Kind: workspace.PropertyDate, Text: mt.Local().Format("2006-01-02 15:04")}, true
	case "file.ctime":
		ct := n.entry.CreatedTime()
		if ct.IsZero() {
			ct = n.entry.ModTime()
		}
		if ct.IsZero() {
			return workspace.Property{Kind: workspace.PropertyNull}, false
		}
		return workspace.Property{Kind: workspace.PropertyDate, Text: ct.Local().Format("2006-01-02 15:04")}, true
	case "file.mday":
		mt := n.entry.ModTime()
		if mt.IsZero() {
			return workspace.Property{Kind: workspace.PropertyNull}, false
		}
		return workspace.Property{Kind: workspace.PropertyDate, Text: mt.Local().Format(time.DateOnly)}, true
	case "file.cday":
		ct := n.entry.CreatedTime()
		if ct.IsZero() {
			ct = n.entry.ModTime()
		}
		if ct.IsZero() {
			return workspace.Property{Kind: workspace.PropertyNull}, false
		}
		return workspace.Property{Kind: workspace.PropertyDate, Text: ct.Local().Format(time.DateOnly)}, true
	case "file.tags":
		items := make([]workspace.Property, len(n.graphTags))
		for i, tag := range n.graphTags {
			items[i] = workspace.Property{Kind: workspace.PropertyText, Text: "#" + tag}
		}
		return workspace.Property{Kind: workspace.PropertyList, Items: items}, true
	case "file.link":
		return workspace.Property{Kind: workspace.PropertyText, Text: markdownStem(path.Base(n.entry.Path))}, true
	case "file.outlinks":
		return workspace.Property{Kind: workspace.PropertyNumber, Text: strconv.Itoa(len(index.outgoing[n.entry.Path]))}, true
	case "file.inlinks":
		return workspace.Property{Kind: workspace.PropertyNumber, Text: strconv.Itoa(len(index.incoming[n.entry.Path]))}, true
	}
	return workspace.Property{}, false
}

// EvalInlineDataview evaluates safe Obsidian Dataview inline expressions such as
// `$=dv.pages().length`, `$=dv.pages("#tag").length`, today's note count, and
// `= this.<field>` against the saved Vault snapshot.
func (index *Index) EvalInlineDataview(expr, currentPath string) (string, bool) {
	if index == nil {
		return "", false
	}
	trimmed := strings.TrimSpace(expr)
	if body, ok := strings.CutPrefix(trimmed, "$="); ok {
		return index.evalInlineDataviewJS(strings.TrimSpace(body), time.Now())
	}
	if body, ok := strings.CutPrefix(trimmed, "="); ok {
		return index.evalInlineDataviewField(strings.TrimSpace(body), currentPath)
	}
	return "", false
}

func (index *Index) evalInlineDataviewField(body, currentPath string) (string, bool) {
	field, ok := strings.CutPrefix(strings.ToLower(body), "this.")
	if !ok || currentPath == "" {
		return "", false
	}
	id, exists := index.byPath[currentPath]
	if !exists {
		return "", false
	}
	val, found := index.queryFieldValue(&index.notes[id], strings.TrimSpace(field))
	if !found {
		return "", false
	}
	return queryPropertyText(val), true
}

func (index *Index) evalInlineDataviewJS(body string, now time.Time) (string, bool) {
	compact := strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, body)
	if !strings.HasPrefix(compact, "dv.pages(") || !strings.HasSuffix(compact, ").length") && !strings.HasSuffix(compact, ".length") {
		return "", false
	}
	rest := strings.TrimPrefix(compact, "dv.pages(")
	closeParen := strings.IndexByte(rest, ')')
	if closeParen < 0 {
		return "", false
	}
	arg := strings.Trim(rest[:closeParen], `"'`)
	tail := rest[closeParen+1:]

	var scope querySpec
	if arg == "" {
		scope.scope = queryAll
	} else if tag, ok := strings.CutPrefix(arg, "#"); ok {
		scope.scope, scope.source = queryTag, strings.ToLower(tag)
	} else {
		scope.scope, scope.source = queryFolder, arg
	}

	if tail == ".length" {
		count := 0
		for id := range index.notes {
			if scope.matches(index, &index.notes[id]) {
				count++
			}
		}
		return strconv.Itoa(count), true
	}
	// Support today's created/modified count pattern from Home.md:
	// dv.pages().where(p => p.file.cday && dv.date(p.file.cday).ts === dv.date('today').ts).length
	if strings.HasPrefix(tail, ".where(") && strings.HasSuffix(tail, ").length") &&
		strings.Contains(tail, "today") && (strings.Contains(tail, "file.cday") || strings.Contains(tail, "file.mday")) {
		today := now.Local().Format(time.DateOnly)
		useCreated := strings.Contains(tail, "file.cday")
		count := 0
		for id := range index.notes {
			n := &index.notes[id]
			if !scope.matches(index, n) {
				continue
			}
			ts := n.entry.ModTime()
			if useCreated {
				if ct := n.entry.CreatedTime(); !ct.IsZero() {
					ts = ct
				}
			}
			if !ts.IsZero() && ts.Local().Format(time.DateOnly) == today {
				count++
			}
		}
		return strconv.Itoa(count), true
	}
	return "", false
}

func (query querySpec) matches(index *Index, note *note) bool {
	switch query.scope {
	case queryFolder:
		prefix := query.source
		if !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
		if note.entry.Path != query.source && !strings.HasPrefix(note.entry.Path, prefix) {
			return false
		}
	case queryTag:
		if !slices.Contains(note.graphTags, query.source) {
			return false
		}
	}
	for _, condition := range query.conditions {
		field, ok := index.queryFieldValue(note, condition.field)
		if !condition.matches(field, ok) {
			return false
		}
	}
	return true
}

func (condition queryCondition) matches(field workspace.Property, exists bool) bool {
	if !exists {
		return condition.op == "!="
	}
	switch condition.op {
	case "=", "==":
		return equalQueryValues(field, condition.value)
	case "!=":
		return !equalQueryValues(field, condition.value)
	case "contains":
		if field.Kind == workspace.PropertyList {
			return slices.ContainsFunc(field.Items, func(item workspace.Property) bool {
				return equalQueryValues(item, condition.value)
			})
		}
		return strings.Contains(queryFoldText(field), queryFoldText(condition.value))
	case ">":
		return compareQueryValues(field, condition.value) > 0
	case "<":
		return compareQueryValues(field, condition.value) < 0
	case ">=":
		return compareQueryValues(field, condition.value) >= 0
	case "<=":
		return compareQueryValues(field, condition.value) <= 0
	}
	return false
}

func equalQueryValues(a, b workspace.Property) bool {
	if a.Kind == workspace.PropertyNumber && b.Kind == workspace.PropertyNumber {
		x, _ := strconv.ParseFloat(a.Text, 64)
		y, _ := strconv.ParseFloat(b.Text, 64)
		return x == y
	}
	return queryFoldText(a) == queryFoldText(b)
}

func compareQueryValues(a, b workspace.Property) int {
	aMissing := a.Kind == "" || a.Kind == workspace.PropertyNull
	bMissing := b.Kind == "" || b.Kind == workspace.PropertyNull
	if aMissing && bMissing {
		return 0
	}
	if aMissing {
		return 1
	}
	if bMissing {
		return -1
	}
	if a.Kind == workspace.PropertyNumber && b.Kind == workspace.PropertyNumber {
		x, _ := strconv.ParseFloat(a.Text, 64)
		y, _ := strconv.ParseFloat(b.Text, 64)
		return cmp.Compare(x, y)
	}
	if a.Kind == workspace.PropertyDate && b.Kind == workspace.PropertyDate {
		// The Properties reader normalizes dates to year-month-day.
		return strings.Compare(a.Text, b.Text)
	}
	return strings.Compare(queryFoldText(a), queryFoldText(b))
}

func queryFoldText(property workspace.Property) string {
	return norm.NFC.String(queryCaseFold.String(queryPropertyText(property)))
}

func queryPropertyText(property workspace.Property) string {
	switch property.Kind {
	case "", workspace.PropertyNull:
		return ""
	case workspace.PropertyList:
		values := make([]string, len(property.Items))
		for i, item := range property.Items {
			values[i] = queryPropertyText(item)
		}
		return strings.Join(values, ", ")
	case workspace.PropertyObject:
		values := make([]string, len(property.Items))
		for i, item := range property.Items {
			values[i] = item.Key + ": " + queryPropertyText(item)
		}
		return strings.Join(values, ", ")
	}
	return property.Text
}
