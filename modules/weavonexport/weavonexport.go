// Package weavonexport is a zero-cgo MyGo native module wrapping the Weavon
// Rust document conversion engine (Markdown -> PDF, HTML, DOCX, EPUB, LaTeX,
// Typst, ODT, RTF, PPTX, RST, Org, AsciiDoc, MediaWiki, JSON, and more) with
// graceful pure-Go fallback when the native shared library is absent.
package weavonexport

import (
	"io"

	"github.com/egoist/mygo/native"
)

// Format identifies a Weavon target output format.
type Format string

const (
	FormatMarkdown  Format = "markdown"
	FormatPDF       Format = "pdf"
	FormatHTML      Format = "html"
	FormatDOCX      Format = "docx"
	FormatEPUB      Format = "epub"
	FormatLaTeX     Format = "latex"
	FormatTypst     Format = "typst"
	FormatODT       Format = "odt"
	FormatRTF       Format = "rtf"
	FormatPPTX      Format = "pptx"
	FormatRST       Format = "rst"
	FormatOrg       Format = "org"
	FormatAsciiDoc  Format = "asciidoc"
	FormatMediaWiki Format = "mediawiki"
	FormatJSON      Format = "json"
)

var (
	// ErrInvalidArg is returned when a conversion argument or option is invalid.
	ErrInvalidArg = native.NewError("invalid_arg")
	// ErrConvert is returned when Weavon fails to parse or render the document.
	ErrConvert = native.NewError("convert")
	// ErrPanic is returned when the Rust engine catches an internal panic.
	ErrPanic = native.NewError("panic")
	// ErrCancelled is returned when a conversion is cancelled cooperatively.
	ErrCancelled = native.NewError("cancelled")
	// ErrTimeout is returned when a conversion exceeds its deadline.
	ErrTimeout = native.NewError("timeout")
)

// Asset represents a resolved local resource (such as an image) supplied to
// the sandboxed Weavon conversion context.
type Asset struct {
	Path string
	MIME string
	Data []byte
}

// Options configures a Markdown-to-target conversion.
type Options struct {
	// Standalone emits a complete document using the format's default template
	// (e.g., full HTML5 with <!DOCTYPE html> or LaTeX with \documentclass).
	Standalone bool
	// SelfContained implies Standalone and configures self-contained output
	// (such as inline SVG math in HTML so no external CDN scripts are needed).
	SelfContained bool
	// TOC inserts a table of contents where the output format supports it.
	TOC bool
	// TOCDepth sets the maximum heading depth included in the TOC (1..6; 0 uses default 3).
	TOCDepth int
	// PageSize sets the page size for paged formats (e.g., "a4", "letter", "legal", "a5").
	PageSize string
	// MathMethod selects HTML math rendering ("mathml", "svg", "plain", "mathjax", "katex").
	MathMethod string
	// Title sets the document title metadata when provided.
	Title string
	// StripFrontMatter strips leading YAML front matter before converting.
	StripFrontMatter bool
	// TimeoutMS bounds conversion time in milliseconds (0 means no timeout).
	TimeoutMS int
	// Assets supplies resolved local resources (such as images) to the sandboxed
	// Weavon conversion context so PDF, DOCX, EPUB, and self-contained HTML can
	// embed them without host filesystem access.
	Assets []Asset
}

// Result holds the converted document bytes and metadata.
type Result struct {
	Data          []byte
	Pages         int
	Format        string
	EngineVersion string
}

// ConvertOutput is the wire result type returned across the MyGo native ABI.
// Named distinctly from Result so generated Rust bindings do not shadow
// std::result::Result.
type ConvertOutput struct {
	Data          []byte
	Pages         int
	Format        string
	EngineVersion string
}

// Engine is the native module entry point for weavonexport.
//
//mygo:native
type Engine interface {
	// Version returns the embedded Weavon crate version string.
	Version() (string, error)
	// ListOutputFormats returns the sorted list of native output format names.
	ListOutputFormats() ([]string, error)
	// ConvertMarkdown converts Markdown bytes to the target format without an
	// external cancel handle.
	ConvertMarkdown(md []byte, to string, opts Options) (ConvertOutput, error)
	// NewSession creates a cancellable conversion session backed by a Weavon CancelToken.
	NewSession() (Session, error)
}

// Session runs a conversion that can be cancelled from another goroutine.
type Session interface {
	io.Closer
	// Cancel cooperatively signals cancellation on this session's CancelToken.
	Cancel() error
	// ConvertMarkdown converts Markdown bytes using this session's CancelToken.
	ConvertMarkdown(md []byte, to string, opts Options) (ConvertOutput, error)
}
