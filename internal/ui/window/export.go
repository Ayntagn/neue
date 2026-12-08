package window

import (
	"bytes"
	"context"
	"errors"
	"image"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/caelyreth/incipit/internal/app/export"
	"github.com/caelyreth/incipit/internal/app/library"
	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/app/themes"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/pdf"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/caelyreth/incipit/modules/weavonexport"
)

// Export writes a sheet or a group out of the notebook as files (package
// export), supporting Markdown, Incipit Paper PDF, and all Weavon v0.3.0
// formats (PDF, HTML, DOCX, EPUB, LaTeX, Typst, ODT, RTF, PPTX, RST, Org,
// AsciiDoc, MediaWiki, JSON AST).

type exportPDFEngineKind uint8

const (
	pdfEngineAuto exportPDFEngineKind = iota
	pdfEngineWeavon
	pdfEnginePaper
)

// exportFormatOptions holds per-format export configuration.
type exportFormatOptions struct {
	FrontMatter   bool
	TOC           bool
	TOCDepth      int
	Standalone    bool
	SelfContained bool
	PageSize      string
	MathMethod    string
}

type exportFormatInfo struct {
	Format weavonexport.Format
	Ext    string
	Binary bool
	Label  func() string
}

var primaryExportFormats = [...]exportFormatInfo{
	{Format: weavonexport.FormatMarkdown, Ext: ".md", Binary: false, Label: locales.Markdown},
	{Format: weavonexport.FormatPDF, Ext: ".pdf", Binary: true, Label: locales.Pdf},
	{Format: weavonexport.FormatHTML, Ext: ".html", Binary: false, Label: locales.ExportTabHTML},
	{Format: weavonexport.FormatDOCX, Ext: ".docx", Binary: true, Label: locales.ExportTabDOCX},
	{Format: weavonexport.FormatEPUB, Ext: ".epub", Binary: true, Label: locales.ExportTabEPUB},
	{Format: weavonexport.FormatLaTeX, Ext: ".tex", Binary: false, Label: locales.ExportTabLaTeX},
	{Format: weavonexport.FormatTypst, Ext: ".typ", Binary: false, Label: locales.ExportTabTypst},
}

type exportMoreGroup struct {
	Label   func() string
	Formats []exportFormatInfo
}

var moreExportGroups = [...]exportMoreGroup{
	{
		Label: locales.ExportGroupDocuments,
		Formats: []exportFormatInfo{
			{Format: weavonexport.FormatODT, Ext: ".odt", Binary: true, Label: locales.ExportFormatODT},
			{Format: weavonexport.FormatRTF, Ext: ".rtf", Binary: true, Label: locales.ExportFormatRTF},
		},
	},
	{
		Label: locales.ExportGroupSlides,
		Formats: []exportFormatInfo{
			{Format: weavonexport.FormatPPTX, Ext: ".pptx", Binary: true, Label: locales.ExportFormatPPTX},
		},
	},
	{
		Label: locales.ExportGroupMarkup,
		Formats: []exportFormatInfo{
			{Format: weavonexport.FormatRST, Ext: ".rst", Binary: false, Label: locales.ExportFormatRST},
			{Format: weavonexport.FormatOrg, Ext: ".org", Binary: false, Label: locales.ExportFormatOrg},
			{Format: weavonexport.FormatAsciiDoc, Ext: ".adoc", Binary: false, Label: locales.ExportFormatAsciiDoc},
			{Format: weavonexport.FormatMediaWiki, Ext: ".wiki", Binary: false, Label: locales.ExportFormatMediaWiki},
		},
	},
	{
		Label: locales.ExportGroupData,
		Formats: []exportFormatInfo{
			{Format: weavonexport.FormatJSON, Ext: ".json", Binary: false, Label: locales.ExportFormatJSON},
		},
	},
}

func formatInfoOf(f weavonexport.Format) exportFormatInfo {
	for _, info := range primaryExportFormats {
		if info.Format == f {
			return info
		}
	}
	for _, g := range moreExportGroups {
		for _, info := range g.Formats {
			if info.Format == f {
				return info
			}
		}
	}
	return primaryExportFormats[0]
}

func isPrimaryExportFormat(f weavonexport.Format) bool {
	for _, info := range primaryExportFormats {
		if info.Format == f {
			return true
		}
	}
	return false
}

// exportJob is one export as its window shows it.
type exportJob struct {
	name         string
	group        bool
	sheet        export.Sheet
	folder       export.Folder
	sheets       int
	diskNotePath string
	diskSession  *sheetSession
	dir          string
	plan         *export.Plan
	planErr      error
	planned      atomic.Int64
	planMu       sync.Mutex
	planning     bool
	cancelPlan   context.CancelFunc
	shown        string
	writing      bool
	written      int
	writeErr     error
	pictures     *page.Pictures
}

// exportPreviewSide is the longest side a picture's preview is read at.
const exportPreviewSide = 720

// Export is part of shell.Library: it opens the export window for an
// object, "sheet:" or "group:" and its ID.
func (a *AppState) Export(id string) {
	if a.exporting != nil {
		if a.exportWindow != nil {
			a.exportWindow.Focus()
		}
		return
	}
	job, ok := a.exportJob(id)
	if !ok {
		return
	}
	job.dir = a.exportDir
	if job.dir == "" || !isDir(job.dir) {
		job.dir = defaultExportDir()
	}
	a.exporting = job
	a.openExportWindow()
	a.planExport()
}

func defaultExportDir() string {
	for _, kind := range []mygo.PathName{mygo.PathDesktop, mygo.PathDocuments} {
		if dir, err := mygo.App.Path(kind); err == nil && isDir(dir) {
			return dir
		}
	}
	if home, err := os.UserHomeDir(); err == nil && isDir(home) {
		return home
	}
	return ""
}

// activeExportFormat returns the active target format, keeping compatibility
// with callers that toggle a.exportPDF directly.
func (a *AppState) activeExportFormat() weavonexport.Format {
	if a == nil {
		return weavonexport.FormatMarkdown
	}
	if a.exportFormat != "" {
		return a.exportFormat
	}
	if a.exportPDF {
		return weavonexport.FormatPDF
	}
	return weavonexport.FormatMarkdown
}

func (a *AppState) effectivePDFEngine() exportPDFEngineKind {
	if a == nil {
		return pdfEnginePaper
	}
	switch a.exportPDFEngine {
	case pdfEnginePaper:
		return pdfEnginePaper
	case pdfEngineWeavon:
		if weavonexport.Available() {
			return pdfEngineWeavon
		}
		return pdfEnginePaper
	default:
		if weavonexport.Available() {
			return pdfEngineWeavon
		}
		return pdfEnginePaper
	}
}

func (a *AppState) defaultExportOptions(f weavonexport.Format) exportFormatOptions {
	pageSize := "a4"
	if a != nil && a.running && pdf.PaperFor(mygo.App.Region().Locale) == pdf.Letter {
		pageSize = "letter"
	}
	opts := exportFormatOptions{
		FrontMatter: f != weavonexport.FormatMarkdown,
		TOC:         f == weavonexport.FormatEPUB,
		TOCDepth:    3,
		Standalone:  f == weavonexport.FormatHTML || f == weavonexport.FormatLaTeX || f == weavonexport.FormatTypst,
		PageSize:    pageSize,
		MathMethod:  "mathml",
	}
	if f == weavonexport.FormatMarkdown && a != nil {
		opts.FrontMatter = a.exportFrontMatter
	}
	return opts
}

func (a *AppState) exportOptionsFor(f weavonexport.Format) exportFormatOptions {
	if a != nil && a.exportOpts != nil {
		if opts, ok := a.exportOpts[f]; ok {
			if f == weavonexport.FormatMarkdown {
				opts.FrontMatter = a.exportFrontMatter
			}
			if opts.TOCDepth < 1 || opts.TOCDepth > 6 {
				opts.TOCDepth = 3
			}
			if opts.PageSize == "" {
				opts.PageSize = "a4"
			}
			if opts.MathMethod == "" {
				opts.MathMethod = "mathml"
			}
			return opts
		}
	}
	return a.defaultExportOptions(f)
}

func (a *AppState) updateExportOptions(f weavonexport.Format, mutate func(*exportFormatOptions)) {
	if a == nil || (a.exporting != nil && a.exporting.writing) {
		return
	}
	if a.exportOpts == nil {
		a.exportOpts = map[weavonexport.Format]exportFormatOptions{}
	}
	opts := a.exportOptionsFor(f)
	mutate(&opts)
	opts.TOCDepth = min(max(opts.TOCDepth, 1), 6)
	if !opts.Standalone {
		opts.SelfContained = false
	}
	a.exportOpts[f] = opts
	if f == weavonexport.FormatMarkdown {
		a.setExportFrontMatter(opts.FrontMatter)
		return
	}
	a.planExport()
	a.invalidateExport()
}

// exportJob is what exporting the object id writes.
func (a *AppState) exportJob(id string) (*exportJob, bool) {
	if name, ok := strings.CutPrefix(id, "sheet:"); ok {
		session, ok := a.sessionOf(name)
		if !ok {
			return nil, false
		}
		sheet := a.exportSheet(session)
		job := &exportJob{name: sheet.Title, sheet: sheet, sheets: 1}
		if a.isDiskSession(session) {
			job.diskNotePath = session.diskPath
			job.diskSession = session
		}
		return job, true
	}
	if name, ok := strings.CutPrefix(id, "group:"); ok {
		group, ok := a.Group(name)
		if !ok {
			return nil, false
		}
		folder, count := a.exportFolder(group)
		return &exportJob{name: folder.Name, group: true, folder: folder, sheets: count}, true
	}
	return nil, false
}

// exportFolder is a group to write, its groups within, and how many sheets
// it holds in all. A smart folder holds what its query finds.
func (a *AppState) exportFolder(group shell.GroupItem) (export.Folder, int) {
	folder := export.Folder{Name: group.Title()}
	count := 0
	for _, item := range a.Sheets(shell.Place{Kind: shell.PlaceGroup, Group: group.ID}) {
		if session, ok := a.sessionOf(item.ID); ok {
			folder.Sheets = append(folder.Sheets, a.exportSheet(session))
			count++
		}
	}
	if !group.Smart() && a.library != nil {
		for _, sub := range a.library.Groups(groupOf(group.ID)) {
			inner, n := a.exportFolder(a.groupItem(sub))
			folder.Folders = append(folder.Folders, inner)
			count += n
		}
	}
	return folder, count
}

// exportSheet is a sheet to write: its title, times and tags, and its
// document read from its live engine if open, else from disk (for disk-backed
// notes), else from the SQLite notebook store.
func (a *AppState) exportSheet(session *sheetSession) export.Sheet {
	title := strings.TrimSpace(session.Title())
	if title == "" {
		if session.diskPath != "" {
			title = strings.TrimSuffix(filepath.Base(session.diskPath), filepath.Ext(session.diskPath))
		}
		if title == "" {
			title = locales.Untitled()
		}
	}
	sheet := export.Sheet{Title: title, Tags: tagNames(session.summary.Tags)}
	if a.library != nil {
		if s, ok := a.library.Sheet(library.SheetID(session.key)); ok {
			sheet.Created, sheet.Updated = s.Created, s.Updated
		}
	}
	if sheet.Updated.IsZero() && !session.diskModTime.IsZero() {
		sheet.Updated = session.diskModTime
	}
	switch {
	case session.engine != nil:
		snap := session.engine.Snapshot()
		sheet.Read = func() (*doc.Snapshot, error) { return snap, nil }
	case a.isDiskSession(session):
		diskPath := session.diskPath
		if diskPath == "" && a.vault != nil {
			if p, ok := a.vault.mgr.PathForPageKey(vault.PageKey(session.key)); ok {
				diskPath = p
			}
		}
		if sheet.Updated.IsZero() && diskPath != "" {
			if info, err := os.Stat(diskPath); err == nil {
				sheet.Updated = info.ModTime()
			}
		}
		sheet.Read = func() (*doc.Snapshot, error) {
			if diskPath == "" {
				return nil, os.ErrNotExist
			}
			vb, err := a.ensureVault()
			if err != nil {
				return nil, err
			}
			note, err := vb.mgr.LoadNoteWith(diskPath, markdown.Options{
				Picture: func(source string) (profile.Picture, bool) {
					localPath, ok := a.resolveDiskPicturePathForNote(diskPath, source)
					if !ok {
						return profile.Picture{}, false
					}
					raw, rerr := os.ReadFile(localPath)
					if rerr != nil {
						return profile.Picture{Media: source}, true
					}
					cfg, _, derr := image.DecodeConfig(bytes.NewReader(raw))
					if derr != nil || cfg.Width <= 0 || cfg.Height <= 0 {
						return profile.Picture{Media: source}, true
					}
					return profile.Picture{Media: source, Width: cfg.Width, Height: cfg.Height}, true
				},
			})
			if err != nil {
				return nil, err
			}
			return note.Snapshot, nil
		}
	case a.notebook != nil:
		store, key := a.notebook.store, session.key
		sheet.Read = func() (*doc.Snapshot, error) {
			return store.LoadPage(key, profile.Schema(), doc.NewInterner())
		}
	}
	return sheet
}

// exportPictures finds a picture's file in the notebook, saved under the
// name it came with.
func (a *AppState) exportPictures() export.Pictures {
	return a.exportPicturesFor("")
}

func (a *AppState) exportPicturesFor(diskNotePath string) export.Pictures {
	var store *export.Picture
	_ = store
	if diskNotePath == "" && a.notebook == nil {
		return nil
	}
	return func(media string) (export.Picture, bool) {
		if diskNotePath != "" {
			if localPath, ok := a.resolveDiskPicturePathForNote(diskNotePath, media); ok {
				pic := export.Picture{Path: localPath, Name: filepath.Base(localPath)}
				if raw, err := os.ReadFile(localPath); err == nil {
					if cfg, format, derr := image.DecodeConfig(bytes.NewReader(raw)); derr == nil {
						pic.Width, pic.Height, pic.Type = cfg.Width, cfg.Height, format
					}
				}
				return pic, true
			}
		}
		if a.notebook != nil && a.notebook.store != nil {
			if m, ok := a.notebook.store.Media(media); ok {
				return export.Picture{
					Path:   a.notebook.store.MediaFile(m),
					Name:   m.FileName(),
					Type:   m.Type,
					Width:  m.Width,
					Height: m.Height,
				}, true
			}
		}
		return export.Picture{}, false
	}
}

func weavonEngineCaption() string {
	if v := weavonexport.Version(); v != "" {
		return locales.ExportEngineWeavonVersion(v)
	}
	return locales.ExportEngineWeavon()
}

var (
	exportMDImageRe   = regexp.MustCompile(`!\[[^\]]*\]\(\s*(?:<([^>]+)>|([^)\s]+))`)
	exportHTMLImgRe   = regexp.MustCompile(`(?is)<img\b[^>]*\bsrc\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))`)
)

const maxExportAssetBytes = 8 << 20

func inferAssetMIME(p, format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "png":
		return "image/png"
	case "jpeg", "jpg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "svg", "svg+xml":
		return "image/svg+xml"
	}
	if ext := filepath.Ext(p); ext != "" {
		if m := mime.TypeByExtension(strings.ToLower(ext)); m != "" {
			if semi := strings.IndexByte(m, ';'); semi >= 0 {
				m = m[:semi]
			}
			return strings.TrimSpace(m)
		}
	}
	return "application/octet-stream"
}

func collectMarkdownExportAssets(md []byte, pictures export.Pictures) []weavonexport.Asset {
	if pictures == nil || len(md) == 0 {
		return nil
	}
	text := string(md)
	seen := map[string]bool{}
	var refs []string
	addRef := func(ref string) {
		ref = strings.TrimSpace(ref)
		if ref == "" || isRemoteImageRef(ref) || seen[ref] {
			return
		}
		seen[ref] = true
		refs = append(refs, ref)
	}
	for _, m := range exportMDImageRe.FindAllStringSubmatch(text, -1) {
		if m[1] != "" {
			addRef(m[1])
		} else {
			addRef(m[2])
		}
	}
	for _, m := range exportHTMLImgRe.FindAllStringSubmatch(text, -1) {
		switch {
		case m[1] != "":
			addRef(m[1])
		case m[2] != "":
			addRef(m[2])
		default:
			addRef(m[3])
		}
	}
	if len(refs) == 0 {
		return nil
	}
	assets := make([]weavonexport.Asset, 0, len(refs))
	for _, ref := range refs {
		pic, ok := pictures(ref)
		if !ok || pic.Path == "" {
			continue
		}
		info, err := os.Stat(pic.Path)
		if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxExportAssetBytes {
			continue
		}
		raw, err := os.ReadFile(pic.Path)
		if err != nil || len(raw) == 0 {
			continue
		}
		assets = append(assets, weavonexport.Asset{
			Path: ref,
			MIME: inferAssetMIME(pic.Path, pic.Type),
			Data: raw,
		})
	}
	return assets
}

type exportPlanInput struct {
	dir           string
	group         bool
	sheet         export.Sheet
	folder        export.Folder
	format        weavonexport.Format
	frontMatter   bool
	pdfEngine     exportPDFEngineKind
	opts          exportFormatOptions
	pictures      export.Pictures
	typeset       export.Typeset
	engineCaption string
}

// snapshotExportPlan captures immutable planning inputs on the UI thread so
// background planning workers never read mutable AppState or exportJob fields.
func (a *AppState) snapshotExportPlan(job *exportJob) exportPlanInput {
	format := a.activeExportFormat()
	pdfEngine := a.effectivePDFEngine()
	in := exportPlanInput{
		dir:           job.dir,
		group:         job.group,
		sheet:         job.sheet,
		folder:        job.folder,
		format:        format,
		frontMatter:   a.exportFrontMatter,
		pdfEngine:     pdfEngine,
		opts:          a.exportOptionsFor(format),
		pictures:      a.exportPicturesFor(job.diskNotePath),
		engineCaption: weavonEngineCaption(),
	}
	if format == weavonexport.FormatPDF && pdfEngine == pdfEnginePaper {
		in.typeset = a.exportTypesetFor(job.diskSession)
	}
	return in
}

func buildWeavonFormatSpec(
	ctx context.Context,
	format weavonexport.Format,
	opts exportFormatOptions,
	pictures export.Pictures,
	engineCaption string,
) export.FormatSpec {
	info := formatInfoOf(format)
	// Binary containers (PDF/DOCX/EPUB/ODT/PPTX) and self-contained HTML embed
	// assets directly inside the single output file via Weavon's sandboxed
	// MediaBag; non-self-contained text formats copy assets/ alongside the file.
	copyAssets := !info.Binary && !(format == weavonexport.FormatHTML && opts.SelfContained)
	wopts := weavonexport.Options{
		Standalone:       opts.Standalone,
		SelfContained:    opts.SelfContained,
		TOC:              opts.TOC,
		TOCDepth:         opts.TOCDepth,
		PageSize:         opts.PageSize,
		MathMethod:       opts.MathMethod,
		StripFrontMatter: !opts.FrontMatter,
	}
	return export.FormatSpec{
		Ext:                info.Ext,
		Binary:             info.Binary,
		CopyAssets:         copyAssets,
		IncludeFrontMatter: opts.FrontMatter,
		EngineLabel:        engineCaption,
		Convert: func(md []byte, title string) ([]byte, int, error) {
			runOpts := wopts
			if title != "" {
				runOpts.Title = title
			}
			if !copyAssets {
				runOpts.Assets = collectMarkdownExportAssets(md, pictures)
			}
			res, err := weavonexport.ConvertMarkdownWithContext(ctx, md, format, runOpts)
			if err != nil {
				return nil, 0, err
			}
			return res.Data, res.Pages, nil
		},
	}
}

func planExportWithInput(ctx context.Context, in exportPlanInput) (export.Plan, error) {
	switch {
	case in.format == weavonexport.FormatMarkdown:
		var plan export.Plan
		var err error
		if in.group {
			plan, err = export.PlanFolder(in.dir, in.folder, in.pictures, nil)
		} else {
			plan, err = export.PlanSheet(in.dir, in.sheet, in.pictures, nil)
		}
		plan.FrontMatter = in.frontMatter
		return plan, err

	case in.format == weavonexport.FormatPDF && in.pdfEngine == pdfEnginePaper:
		if in.group {
			return export.PlanFolder(in.dir, in.folder, in.pictures, in.typeset)
		}
		return export.PlanSheet(in.dir, in.sheet, in.pictures, in.typeset)

	default:
		spec := buildWeavonFormatSpec(ctx, in.format, in.opts, in.pictures, in.engineCaption)
		if in.group {
			return export.PlanFolderWithFormat(in.dir, in.folder, in.pictures, spec)
		}
		return export.PlanSheetWithFormat(in.dir, in.sheet, in.pictures, spec)
	}
}

// planExportSync executes export planning synchronously for ctx and job.
func (a *AppState) planExportSync(ctx context.Context, job *exportJob) (export.Plan, error) {
	return planExportWithInput(ctx, a.snapshotExportPlan(job))
}

// planExport plans the export into its folder off the UI thread, cancelling
// any in-flight conversion cleanly.
func (a *AppState) planExport() {
	job := a.exporting
	if job == nil {
		return
	}
	if job.cancelPlan != nil {
		job.cancelPlan()
		job.cancelPlan = nil
	}
	planned := job.planned.Add(1)
	ctx, cancel := context.WithCancel(context.Background())
	job.planMu.Lock()
	job.cancelPlan = cancel
	job.planning = true
	job.planErr = nil
	job.planMu.Unlock()
	in := a.snapshotExportPlan(job)

	go func() {
		plan, err := planExportWithInput(ctx, in)
		if job.planned.Load() != planned {
			return
		}
		a.onUI(func() {
			if job.planned.Load() != planned {
				return
			}
			job.planMu.Lock()
			defer job.planMu.Unlock()
			if a.exporting != job || job.planned.Load() != planned {
				return
			}
			job.planning = false
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				job.planErr = err
				a.invalidateExport()
				return
			}
			job.plan, job.planErr = &plan, nil
			if !planHas(plan, job.shown) {
				job.shown = firstSheet(plan)
			}
			a.invalidateExport()
		})
	}()
}

// planHas reports whether a plan makes the file at rel.
func planHas(p export.Plan, rel string) bool {
	for _, f := range p.Files {
		if f.Path == rel {
			return true
		}
	}
	return false
}

// firstSheet is the first sheet's file a plan makes, which the preview
// shows first.
func firstSheet(p export.Plan) string {
	for _, f := range p.Files {
		if f.Kind == export.KindSheet {
			return f.Path
		}
	}
	return ""
}

// printBody is the size, in points, body text prints at.
const printBody = 11

// exportTypeset is how an export makes a sheet a PDF using Incipit Paper.
func (a *AppState) exportTypeset() export.Typeset {
	return a.exportTypesetFor(nil)
}

func (a *AppState) exportTypesetFor(diskSession *sheetSession) export.Typeset {
	if a.activeExportFormat() != weavonexport.FormatPDF {
		return nil
	}
	prog, err := a.Product.PrintProgram()
	if err != nil {
		return func(*doc.Snapshot, string) ([]byte, int, error) { return nil, 0, err }
	}
	look := a.Shell.Settings.WithPalette(themes.DefaultLight())
	colors, prose := look.Semantic(), look.Prose()
	paper := pdf.A4
	if a.running {
		paper = pdf.PaperFor(mygo.App.Region().Locale)
	}
	width := (paper.Width - 2*paper.Margin) * prose.FontSize / printBody
	read := a.readPicture
	if diskSession != nil {
		read = func(ref string) ([]byte, error) {
			return a.readDiskPicture(diskSession, ref)
		}
	}
	return func(snap *doc.Snapshot, title string) ([]byte, int, error) {
		if snap == nil {
			var err error
			if snap, err = profile.EmptyPage(1, 1, doc.NewInterner()); err != nil {
				return nil, 0, err
			}
		}
		d := page.Print(engine.New(snap, prog, engine.Options{}), colors, prose, &page.Pictures{Read: read}, width)
		var out bytes.Buffer
		pages, err := pdf.Write(&out, d, pdf.Options{Page: paper, Title: title})
		return out.Bytes(), pages, err
	}
}

// setExportFormat switches the export target format and replans.
func (a *AppState) setExportFormat(f weavonexport.Format) {
	if a == nil || (a.exporting != nil && a.exporting.writing) {
		return
	}
	if a.activeExportFormat() == f && a.exportFormat == f {
		return
	}
	a.exportFormat = f
	a.exportPDF = f == weavonexport.FormatPDF
	if !isPrimaryExportFormat(f) {
		a.exportMoreFormat = f
	}
	a.planExport()
	a.invalidateExport()
}

func (a *AppState) dismissMoreExportFormat() {
	if a == nil || (a.exporting != nil && a.exporting.writing) {
		return
	}
	a.exportMoreFormat = ""
	if !isPrimaryExportFormat(a.activeExportFormat()) {
		a.setExportFormat(weavonexport.FormatMarkdown)
		return
	}
	a.invalidateExport()
}

func (a *AppState) setExportPDFEngine(kind exportPDFEngineKind) {
	if a == nil || (a.exporting != nil && a.exporting.writing) {
		return
	}
	if a.effectivePDFEngine() == kind {
		return
	}
	a.exportPDFEngine = kind
	if a.activeExportFormat() == weavonexport.FormatPDF {
		a.planExport()
	}
	a.invalidateExport()
}

// setExportPDF writes the export as PDF or as Markdown, planned anew.
func (a *AppState) setExportPDF(on bool) {
	if on {
		a.setExportFormat(weavonexport.FormatPDF)
	} else {
		a.setExportFormat(weavonexport.FormatMarkdown)
	}
}

// setExportFrontMatter turns front matter on or off for this export and
// those after it this session.
func (a *AppState) setExportFrontMatter(on bool) {
	a.exportFrontMatter = on
	if a.exportOpts != nil {
		if opts, ok := a.exportOpts[weavonexport.FormatMarkdown]; ok {
			opts.FrontMatter = on
			a.exportOpts[weavonexport.FormatMarkdown] = opts
		}
	}
	if job := a.exporting; job != nil && job.plan != nil && a.activeExportFormat() == weavonexport.FormatMarkdown {
		job.plan.FrontMatter = on
	}
	a.invalidateExport()
}

// exportInto has the export written into dir, planned there anew.
func (a *AppState) exportInto(dir string) {
	job := a.exporting
	if job == nil || job.writing || dir == "" {
		return
	}
	job.dir, job.writeErr = dir, nil
	a.exportDir = dir
	a.planExport()
	a.invalidateExport()
}

func (a *AppState) exportPlaces() []string {
	var places []string
	for _, name := range []mygo.PathName{mygo.PathDesktop, mygo.PathDocuments, mygo.PathDownloads} {
		if dir, err := mygo.App.Path(name); err == nil && isDir(dir) {
			places = append(places, dir)
		}
	}
	if dir := a.exportDir; dir != "" && isDir(dir) && !containsPath(places, dir) {
		places = append(places, dir)
	}
	return places
}

func containsPath(paths []string, p string) bool {
	for _, q := range paths {
		if filepath.Clean(q) == filepath.Clean(p) {
			return true
		}
	}
	return false
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// openExportWindow shows the export window, modal to the main window.
func (a *AppState) openExportWindow() {
	scale := a.Shell.Settings.UIFontSize / theme.DefaultUIFontSize
	readPic := a.readPicture
	if a.exporting.diskSession != nil {
		sess := a.exporting.diskSession
		readPic = func(ref string) ([]byte, error) {
			return a.readDiskPicture(sess, ref)
		}
	}
	a.exporting.pictures = &page.Pictures{Read: readPic, MaxSide: exportPreviewSide, Wake: a.invalidateExport}
	window := mygo.NewWindow(mygo.WindowOptions{
		Title:           locales.ExportTitle(a.exporting.name),
		Width:           int(960 * scale),
		Height:          int(680 * scale),
		MinWidth:        int(760 * scale),
		MinHeight:       int(540 * scale),
		Parent:          a.mainWindow,
		Modal:           true,
		Content:         ui.View(a.exportView),
		BackgroundColor: colorHex(a.Shell.Settings.Semantic().Surface.Background),
	})
	window.OnClose(func(e *mygo.CloseEvent) {
		if a.exportingBusy() {
			e.PreventDefault()
			a.warnExportBusy(window)
		}
	})
	window.OnClosed(func() {
		if a.exporting != nil && a.exporting.cancelPlan != nil {
			a.exporting.cancelPlan()
		}
		a.exporting, a.exportWindow = nil, nil
		a.syncMenu()
	})
	a.exportWindow = window
	a.syncMenu()
}

func (a *AppState) exportingBusy() bool {
	return a != nil && a.exporting != nil && a.exporting.writing
}

func (a *AppState) warnExportBusy(parent *mygo.Window) {
	if a == nil {
		return
	}
	if parent == nil {
		if a.exportWindow != nil && !a.exportWindow.IsDestroyed() {
			parent = a.exportWindow
		} else {
			parent = a.mainWindow
		}
	}
	if a.exportWindow != nil && !a.exportWindow.IsDestroyed() {
		a.exportWindow.Restore()
		a.exportWindow.Focus()
	}
	go func() {
		_, _ = mygo.Dialog.Message(mygo.MessageOptions{
			Parent:  parent,
			Type:    mygo.MessageInfo,
			Title:   locales.ExportInProgressTitle(),
			Message: locales.ExportInProgressMessage(),
		})
	}()
}

// invalidateExport redraws the export window.
func (a *AppState) invalidateExport() {
	if w := a.exportWindow; w != nil && !w.IsDestroyed() {
		w.Invalidate()
	}
}

// closeExport aborts any in-flight conversion and closes the export window,
// unless it is actively writing files.
func (a *AppState) closeExport() {
	if a.exportingBusy() {
		a.warnExportBusy(a.exportWindow)
		return
	}
	if a.exporting != nil && a.exporting.cancelPlan != nil {
		a.exporting.cancelPlan()
		a.exporting.cancelPlan = nil
		a.exporting.planning = false
	}
	if a.exportWindow != nil {
		a.exportWindow.Close()
	}
}

// chooseExportDir asks for another folder to export into.
func (a *AppState) chooseExportDir() {
	job, window := a.exporting, a.exportWindow
	if job == nil || job.writing {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: locales.ChooseExportFolder(), DefaultPath: job.dir,
			Directory: true, CreateDirectories: true, ButtonLabel: locales.ChooseFolder(),
		})
		if err != nil {
			go func() {
				_, _ = mygo.Dialog.Message(mygo.MessageOptions{
					Parent:  window,
					Type:    mygo.MessageError,
					Title:   locales.CouldntOpenDialog(),
					Message: describeNotice(err),
				})
			}()
			a.fail(locales.CouldntOpenDialog(), err)
			return
		}
		if len(paths) == 0 {
			return
		}
		a.onUI(func() { a.exportInto(paths[0]) })
	}()
}

// runExport writes the plan off the UI thread, counting the files as they
// are written.
func (a *AppState) runExport() {
	job := a.exporting
	if job == nil || job.writing || job.planning || job.plan == nil || job.planErr != nil {
		return
	}
	plan := *job.plan
	job.writing, job.written, job.writeErr = true, 0, nil
	go func() {
		top, err := plan.Write(func(n int) {
			a.onUI(func() {
				job.written = n
				a.invalidateExport()
			})
		})
		a.onUI(func() {
			job.writing = false
			if err != nil {
				job.writeErr = err
				a.planExport()
				return
			}
			a.closeExport()
			a.Notices.Post(Notice{Kind: NoticeSuccess, Title: locales.Exported(job.name), Description: shownPath(top),
				Action: locales.RevealInFileManager(), OnAction: func() { mygo.Shell.ShowItemInFolder(top) }})
		})
	}()
}

// shownPath is a path as people read it: the home folder as ~.
func shownPath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rest, ok := strings.CutPrefix(path, home); ok && (rest == "" || rest[0] == os.PathSeparator) {
			return "~" + rest
		}
	}
	return path
}
