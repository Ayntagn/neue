package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// Standard CLI exit codes.
const (
	ExitOK             = 0
	ExitInternal       = 1
	ExitUsage          = 2
	ExitNotFound       = 3
	ExitConflict       = 4
	ExitVaultMissing   = 5
	ExitIPCUnreachable = 6
)

// Machine-readable error codes placed in Envelope.Error.Code.
const (
	CodeInternal       = "internal"
	CodeUsage          = "usage"
	CodeNotFound       = "not_found"
	CodeConflict       = "conflict"
	CodeVaultMissing   = "vault_missing"
	CodeIPCUnreachable = "ipc_unreachable"
)

// OutputFormat controls how CLI command results are rendered.
type OutputFormat uint8

const (
	FormatAuto OutputFormat = iota
	FormatJSON
	FormatHuman
	FormatNDJSON
)

// Envelope is the universal v1 JSON response schema emitted by all CLI commands.
type Envelope struct {
	Version  int        `json:"v"`
	OK       bool       `json:"ok"`
	Cmd      string     `json:"cmd"`
	Data     any        `json:"data,omitempty"`
	Warnings []string   `json:"warnings"`
	Error    *ErrorBody `json:"error"`
}

// ErrorBody describes a structured failure inside Envelope.Error.
type ErrorBody struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Detail  map[string]any `json:"detail,omitempty"`
}

// CLIError is a typed error carrying the canonical exit code, error code, and
// optional structured detail map.
type CLIError struct {
	ExitCode int
	Code     string
	Message  string
	Detail   map[string]any
}

func (e *CLIError) Error() string {
	return e.Message
}

func errUsage(format string, args ...any) *CLIError {
	return &CLIError{
		ExitCode: ExitUsage,
		Code:     CodeUsage,
		Message:  fmt.Sprintf(format, args...),
	}
}

func errNotFound(format string, args ...any) *CLIError {
	return &CLIError{
		ExitCode: ExitNotFound,
		Code:     CodeNotFound,
		Message:  fmt.Sprintf(format, args...),
	}
}

func errConflict(msg string, detail map[string]any) *CLIError {
	return &CLIError{
		ExitCode: ExitConflict,
		Code:     CodeConflict,
		Message:  msg,
		Detail:   detail,
	}
}

func errVaultMissing(format string, args ...any) *CLIError {
	return &CLIError{
		ExitCode: ExitVaultMissing,
		Code:     CodeVaultMissing,
		Message:  fmt.Sprintf(format, args...),
	}
}

func errIPCUnreachable(format string, args ...any) *CLIError {
	return &CLIError{
		ExitCode: ExitIPCUnreachable,
		Code:     CodeIPCUnreachable,
		Message:  fmt.Sprintf(format, args...),
	}
}

func errInternal(format string, args ...any) *CLIError {
	return &CLIError{
		ExitCode: ExitInternal,
		Code:     CodeInternal,
		Message:  fmt.Sprintf(format, args...),
	}
}

func classifyError(err error) *CLIError {
	if err == nil {
		return nil
	}
	var ce *CLIError
	if errors.As(err, &ce) {
		return ce
	}
	return errInternal("%v", err)
}

// cmdResult holds the structured output of a command together with an optional
// human-readable renderer.
type cmdResult struct {
	Cmd        string
	Data       any
	Warnings   []string
	Human      string
	RawHuman   bool   // if true, print Human verbatim even without trailing decoration
	ListKey    string // primary slice field inside Data for --ndjson and --fields
}

// isTerminal reports whether w is backed by an interactive character device.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func resolveFormat(requested OutputFormat, stdout io.Writer) OutputFormat {
	if requested != FormatAuto {
		return requested
	}
	if isTerminal(stdout) {
		return FormatHuman
	}
	return FormatJSON
}

// knownCollectionKeys are wrapper keys whose slice items should be projected
// when --fields names item fields or streamed one-per-line under --ndjson.
var knownCollectionKeys = []string{
	"hits",
	"vaults",
	"headings",
	"links",
	"backlinks",
	"unresolved",
	"passages",
	"nodes",
	"edges",
}

func emitSuccess(out io.Writer, opts GlobalOpts, res *cmdResult) error {
	format := resolveFormat(opts.Format, out)

	warnings := res.Warnings
	if warnings == nil || opts.Quiet {
		warnings = []string{}
	}

	switch format {
	case FormatHuman:
		if opts.Quiet {
			return nil
		}
		if res.Human != "" {
			if strings.HasSuffix(res.Human, "\n") {
				_, err := io.WriteString(out, res.Human)
				return err
			}
			_, err := fmt.Fprintln(out, res.Human)
			return err
		}
		// Fallback to indented JSON if command provided no custom human template.
		b, err := json.MarshalIndent(res.Data, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, string(b))
		return err

	case FormatNDJSON:
		items := extractNDJSONItems(res.Data, res.ListKey)
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		for _, item := range items {
			projected := item
			if len(opts.Fields) > 0 {
				projected = projectObjectFields(item, opts.Fields)
			}
			if err := enc.Encode(projected); err != nil {
				return err
			}
		}
		return nil

	default: // FormatJSON
		data := res.Data
		if len(opts.Fields) > 0 && data != nil {
			data = applyFieldFilter(data, opts.Fields, res.ListKey)
		}
		env := Envelope{
			Version:  1,
			OK:       true,
			Cmd:      res.Cmd,
			Data:     data,
			Warnings: warnings,
			Error:    nil,
		}
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		return enc.Encode(env)
	}
}

func emitError(stdout, stderr io.Writer, opts GlobalOpts, cmdName string, err error) int {
	ce := classifyError(err)
	format := resolveFormat(opts.Format, stdout)

	switch format {
	case FormatHuman:
		fmt.Fprintf(stderr, "error [%s]: %s\n", ce.Code, ce.Message)
		if cur, ok := ce.Detail["current_hash"].(string); ok && cur != "" {
			fmt.Fprintf(stderr, "  current_hash: %s\n", cur)
		}
	default: // FormatJSON or FormatNDJSON
		env := Envelope{
			Version:  1,
			OK:       false,
			Cmd:      cmdName,
			Warnings: []string{},
			Error: &ErrorBody{
				Code:    ce.Code,
				Message: ce.Message,
				Detail:  ce.Detail,
			},
		}
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(env)
	}
	return ce.ExitCode
}

func toGenericValue(v any) (any, bool) {
	if v == nil {
		return nil, false
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return v, false
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return v, false
	}
	return generic, true
}

func extractNDJSONItems(data any, listKey string) []any {
	generic, ok := toGenericValue(data)
	if !ok || generic == nil {
		return nil
	}
	switch t := generic.(type) {
	case []any:
		return t
	case map[string]any:
		if listKey != "" {
			if raw, exists := t[listKey]; exists {
				if arr, isArr := raw.([]any); isArr {
					return arr
				}
				return nil
			}
		}
		for _, k := range knownCollectionKeys {
			if raw, exists := t[k]; exists {
				if arr, isArr := raw.([]any); isArr {
					return arr
				}
			}
		}
		return []any{t}
	default:
		return []any{t}
	}
}

func applyFieldFilter(data any, fields []string, listKey string) any {
	generic, ok := toGenericValue(data)
	if !ok || generic == nil {
		return data
	}
	switch t := generic.(type) {
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = projectObjectFields(item, fields)
		}
		return out
	case map[string]any:
		// Check whether any requested field exists directly at the top level.
		hasTopMatch := false
		for _, f := range fields {
			if _, exists := t[f]; exists {
				hasTopMatch = true
				break
			}
		}
		// If a collection wrapper key exists and the caller requested item-level
		// fields (not the wrapper key itself), project each element of the slice.
		targetKey := listKey
		if targetKey == "" {
			for _, k := range knownCollectionKeys {
				if _, exists := t[k]; exists {
					targetKey = k
					break
				}
			}
		}
		if targetKey != "" && !slices.Contains(fields, targetKey) && !hasTopMatch {
			if arr, isArr := t[targetKey].([]any); isArr {
				projected := make([]any, len(arr))
				for i, item := range arr {
					projected[i] = projectObjectFields(item, fields)
				}
				cp := make(map[string]any, len(t))
				for k, v := range t {
					cp[k] = v
				}
				cp[targetKey] = projected
				return cp
			}
		}
		return projectObjectFields(t, fields)
	default:
		return data
	}
}

func projectObjectFields(item any, fields []string) any {
	m, ok := item.(map[string]any)
	if !ok {
		return item
	}
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		if v, exists := m[f]; exists {
			out[f] = v
		}
	}
	return out
}
