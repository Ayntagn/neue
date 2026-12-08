//! Zero-cgo MyGo native module wrapping Weavon v0.3.0 (`modules/weavonexport`).
//!
//! Each conversion runs on an 8 MiB worker thread inside `catch_unwind` with a
//! sandboxed `PureHost` and restricted limits so untrusted or deeply nested
//! documents can never crash the host process.

mod mygo;

use mygo::*;
use std::any::Any;
use std::panic::{catch_unwind, AssertUnwindSafe};
use std::sync::Arc;
use std::time::{Duration, Instant};

use weavon::formats;
use weavon::pipeline::{convert_bytes, read_bytes, PipelineOptions, PipelineResult};
use weavon::WEAVON_VERSION;
use weavon_ast::walk::{walk_mut, VisitorMut};
use weavon_ast::{drop_deep, Attr, Block, Inline, Pandoc, Target};
use weavon_core::templates::Val;
use weavon_core::{
    compile_default_template, CancelToken, CompatMode, Context, Error as WeavonError,
    HtmlMathMethod, Limits, MediaBag, MediaItem, Output, PureHost, WriterOptions,
    FORMAT_EXTENSIONS, PANDOC_VERSION,
};
use weavon_tagsoup::TokenKind;

const CALL_STACK_BYTES: usize = 8 << 20;
const MAX_NESTING_DEPTH: usize = 512;
const MAX_TIMEOUT_MS: i64 = 100 * 365 * 24 * 60 * 60 * 1_000;

pub fn make_engine() -> Result<Arc<dyn Engine>, Error> {
    // On macOS 27 (ld-27037.1), an odd indirect symbol count leaves
    // LC_SYMTAB.stroff at 4 mod 8, which macOS 27 dyld rejects.
    // Referencing one external data symbol (1 GOT entry, 0 stubs) keeps
    // nindirectsyms even so LC_SYMTAB.stroff is 8-byte aligned.
    #[cfg(target_os = "macos")]
    {
        extern "C" {
            static _DefaultRuneLocale: usize;
        }
        let _ = std::hint::black_box(unsafe { &_DefaultRuneLocale as *const usize });
    }
    Ok(Arc::new(NativeEngine))
}

struct NativeEngine;

impl Engine for NativeEngine {
    fn version(&self) -> Result<String, Error> {
        Ok(WEAVON_VERSION.to_owned())
    }

    fn list_output_formats(&self) -> Result<Vec<String>, Error> {
        let mode = CompatMode::Native;
        let mut names: Vec<&'static str> = FORMAT_EXTENSIONS
            .iter()
            .map(|entry| entry.format)
            .filter(|name| formats::writer_with_mode(name, mode).is_some())
            .collect();
        names.extend(
            formats::native_writer_names()
                .iter()
                .copied()
                .filter(|name| formats::writer_with_mode(name, mode).is_some()),
        );
        names.push("pdf");
        names.sort_unstable();
        names.dedup();
        Ok(names.into_iter().map(str::to_owned).collect())
    }

    fn convert_markdown(
        &self,
        md: Vec<u8>,
        to: String,
        opts: Options,
    ) -> Result<ConvertOutput, Error> {
        run_guarded(move || do_convert_markdown(&md, &to, &opts, None))
    }

    fn new_session(&self) -> Result<Arc<dyn Session>, Error> {
        Ok(Arc::new(NativeSession {
            cancel: CancelToken::new(),
        }))
    }
}

struct NativeSession {
    cancel: CancelToken,
}

impl Session for NativeSession {
    fn close(&self) -> Result<(), Error> {
        self.cancel.cancel();
        Ok(())
    }

    fn cancel(&self) -> Result<(), Error> {
        self.cancel.cancel();
        Ok(())
    }

    fn convert_markdown(
        &self,
        md: Vec<u8>,
        to: String,
        opts: Options,
    ) -> Result<ConvertOutput, Error> {
        let token = self.cancel.clone();
        run_guarded(move || do_convert_markdown(&md, &to, &opts, Some(token)))
    }
}

fn run_guarded<T: Send>(
    work: impl FnOnce() -> std::result::Result<T, Error> + Send,
) -> std::result::Result<T, Error> {
    let outcome: std::thread::Result<std::result::Result<T, Error>> = std::thread::scope(|scope| {
        let spawned = std::thread::Builder::new()
            .name("weavon-convert".to_owned())
            .stack_size(CALL_STACK_BYTES)
            .spawn_scoped(scope, move || catch_unwind(AssertUnwindSafe(work)));
        match spawned {
            Ok(handle) => handle.join().unwrap_or_else(Err),
            Err(err) => {
                let msg = format!("weavonexport: failed to spawn worker thread: {err}");
                Err(Box::new(msg) as Box<dyn Any + Send>)
            }
        }
    });
    match outcome {
        Ok(res) => res,
        Err(payload) => Err(error_with_code(
            WeavonexportError::Panic,
            &panic_message(payload.as_ref()),
        )),
    }
}

fn panic_message(payload: &(dyn Any + Send)) -> String {
    let detail = payload
        .downcast_ref::<&str>()
        .copied()
        .or_else(|| payload.downcast_ref::<String>().map(String::as_str))
        .unwrap_or("unknown internal panic");
    format!("weavon internal panic: {detail}")
}

fn error_with_code(kind: WeavonexportError, _detail: &str) -> Error {
    Error::from(kind)
}

fn infer_mime(path: &str, data: &[u8]) -> &'static str {
    if data.starts_with(b"\x89PNG\r\n\x1a\n") {
        "image/png"
    } else if data.starts_with(&[0xFF, 0xD8, 0xFF]) {
        "image/jpeg"
    } else if data.starts_with(b"GIF87a") || data.starts_with(b"GIF89a") {
        "image/gif"
    } else if data.len() >= 12 && &data[..4] == b"RIFF" && &data[8..12] == b"WEBP" {
        "image/webp"
    } else {
        match path.rsplit_once('.').map(|(_, e)| e.to_ascii_lowercase()).as_deref() {
            Some("png") => "image/png",
            Some("jpg" | "jpeg") => "image/jpeg",
            Some("gif") => "image/gif",
            Some("webp") => "image/webp",
            Some("svg") => "image/svg+xml",
            Some("pdf") => "application/pdf",
            Some("css") => "text/css",
            _ => "application/octet-stream",
        }
    }
}

fn sandboxed_context(mode: CompatMode, assets: &[Asset]) -> Context {
    let mut host = PureHost::sandboxed();
    let limits = Limits::restricted();
    let mut media_entries: Vec<(String, MediaItem)> = Vec::new();
    let mut total_bytes = 0u64;

    for asset in assets {
        let raw = asset.path.trim();
        let len = asset.data.len() as u64;
        if raw.is_empty() || len > limits.max_resource_size {
            continue;
        }
        if total_bytes.saturating_add(len) > limits.max_embedded_size {
            break;
        }
        total_bytes = total_bytes.saturating_add(len);

        let normalized = raw.replace('\\', "/");
        let clean = normalized.trim_start_matches("./");
        if clean.is_empty() {
            continue;
        }
        let mime = match asset.mime.trim() {
            "" => infer_mime(clean, &asset.data),
            m => m,
        };
        let mut keys = vec![clean.to_owned()];
        if raw != clean {
            keys.push(raw.to_owned());
        }
        if !clean.starts_with('/') {
            let dot_rel = format!("./{clean}");
            if dot_rel != raw {
                keys.push(dot_rel);
            }
        }
        if clean.contains(' ') {
            keys.push(clean.replace(' ', "%20"));
        }
        for key in keys {
            host.files.insert(key.as_str().into(), asset.data.clone());
            media_entries.push((
                key,
                MediaItem {
                    mime_type: mime.into(),
                    contents: asset.data.clone(),
                },
            ));
        }
    }

    let mut context = Context::new(Box::new(host));
    context.limits = limits;
    context.limits.max_nesting_depth = MAX_NESTING_DEPTH;
    context.set_compat_mode(mode);
    for (key, item) in media_entries {
        context.media.insert(key, item);
    }
    context
}

fn parse_single_html_img(html: &str, media: &MediaBag) -> Option<Inline> {
    let mut found: Option<Inline> = None;
    for token in weavon_tagsoup::tokenize(html) {
        match token.kind {
            TokenKind::Open(name, attrs) if name.eq_ignore_ascii_case("img") => {
                if found.is_some() {
                    return None;
                }
                let (mut src, mut alt, mut title, mut id) = (String::new(), String::new(), String::new(), String::new());
                let (mut classes, mut extra) = (Vec::new(), Vec::new());
                for (k, v) in attrs {
                    match k.to_ascii_lowercase().as_str() {
                        "src" => src = v.into_string(),
                        "alt" => alt = v.into_string(),
                        "title" => title = v.into_string(),
                        "id" => id = v.into_string(),
                        "class" => classes.extend(v.split_whitespace().map(weavon_ast::Text::from)),
                        lower => extra.push((weavon_ast::Text::from(lower), v)),
                    }
                }
                let src = src.trim();
                if src.is_empty() || (!src.starts_with("data:") && media.get(src).is_none()) {
                    return None;
                }
                let alt_inlines = (!alt.is_empty()).then(|| Inline::Str(alt.into())).into_iter().collect();
                found = Some(Inline::image(Attr::new(id, classes, extra), alt_inlines, Target::new(src, title)));
            }
            TokenKind::Close(name) if name.eq_ignore_ascii_case("img") => {}
            TokenKind::Text(t) if t.trim().is_empty() => {}
            TokenKind::Comment(_) => {}
            _ => return None,
        }
    }
    found
}

fn promote_raw_html_images(doc: &mut Pandoc, media: &MediaBag) -> bool {
    struct Promoter<'a> {
        media: &'a MediaBag,
        changed: bool,
    }
    impl VisitorMut for Promoter<'_> {
        fn inline(&mut self, inline: &mut Inline) {
            if let Inline::RawInline(raw) = inline {
                if matches!(raw.0 .0.to_ascii_lowercase().as_str(), "html" | "html4" | "html5") {
                    if let Some(img) = parse_single_html_img(&raw.1, self.media) {
                        *inline = img;
                        self.changed = true;
                    }
                }
            }
        }
        fn block(&mut self, block: &mut Block) {
            if let Block::RawBlock(raw) = block {
                if matches!(raw.0 .0.to_ascii_lowercase().as_str(), "html" | "html4" | "html5") {
                    if let Some(img) = parse_single_html_img(&raw.1, self.media) {
                        *block = Block::Para(vec![img]);
                        self.changed = true;
                    }
                }
            }
        }
    }
    let mut p = Promoter {
        media,
        changed: false,
    };
    walk_mut(doc, &mut p);
    p.changed
}

fn parse_deadline(timeout_ms: i64) -> std::result::Result<Option<Instant>, Error> {
    if timeout_ms < 0 || timeout_ms > MAX_TIMEOUT_MS {
        return Err(WeavonexportError::InvalidArg.into());
    }
    if timeout_ms == 0 {
        return Ok(None);
    }
    Instant::now()
        .checked_add(Duration::from_millis(timeout_ms as u64))
        .map(Some)
        .ok_or_else(|| WeavonexportError::InvalidArg.into())
}

fn parse_math_method(name: &str) -> std::result::Result<HtmlMathMethod, Error> {
    let lower = name.trim().to_ascii_lowercase();
    let url = |default: &str| HtmlMathMethod::default_url(&lower).unwrap_or(default).into();
    match lower.as_str() {
        "mathml" => Ok(HtmlMathMethod::MathMl),
        "plain" => Ok(HtmlMathMethod::PlainMath),
        "svg" => Ok(HtmlMathMethod::MathSvg),
        "mathjax" => Ok(HtmlMathMethod::MathJax(url(""))),
        "katex" => Ok(HtmlMathMethod::KaTex(url(""))),
        _ => Err(WeavonexportError::InvalidArg.into()),
    }
}

fn check_control(context: &Context) -> std::result::Result<(), Error> {
    if context.is_cancelled() {
        return Err(WeavonexportError::Cancelled.into());
    }
    if context
        .deadline()
        .is_some_and(|deadline| Instant::now() >= deadline)
    {
        if context.is_cancelled() {
            return Err(WeavonexportError::Cancelled.into());
        }
        return Err(WeavonexportError::Timeout.into());
    }
    Ok(())
}

fn map_weavon_error(err: WeavonError, context: &Context) -> Error {
    if matches!(err, WeavonError::Cancelled) || context.is_cancelled() {
        return WeavonexportError::Cancelled.into();
    }
    if matches!(err, WeavonError::Timeout)
        || context
            .deadline()
            .is_some_and(|deadline| Instant::now() >= deadline)
    {
        return WeavonexportError::Timeout.into();
    }
    if matches!(err, WeavonError::UnknownWriter(_)) {
        return WeavonexportError::InvalidArg.into();
    }
    Error::other(err.to_string())
}

/// Strips a leading YAML front matter block (`---` ... `---` or `...`) if present.
fn strip_yaml_front_matter(input: &[u8]) -> &[u8] {
    let mut s = input;
    if let Some(rest) = s.strip_prefix(&[0xEF, 0xBB, 0xBF]) {
        s = rest;
    }
    let after_open = if let Some(rest) = s.strip_prefix(b"---\r\n") {
        rest
    } else if let Some(rest) = s.strip_prefix(b"---\n") {
        rest
    } else {
        return input;
    };

    let mut pos = 0usize;
    while pos < after_open.len() {
        let line_end = after_open[pos..]
            .iter()
            .position(|&b| b == b'\n')
            .map(|rel| pos + rel)
            .unwrap_or(after_open.len());
        let mut line = &after_open[pos..line_end];
        if let Some(stripped) = line.strip_suffix(b"\r") {
            line = stripped;
        }
        let next_pos = if line_end < after_open.len() {
            line_end + 1
        } else {
            after_open.len()
        };
        if line == b"---" || line == b"..." {
            return &after_open[next_pos..];
        }
        pos = next_pos;
    }
    input
}

fn do_convert_markdown(
    md: &[u8],
    to_raw: &str,
    opts: &Options,
    cancel: Option<CancelToken>,
) -> Result<ConvertOutput, Error> {
    let to = to_raw.trim();
    if to.is_empty() {
        return Err(WeavonexportError::InvalidArg.into());
    }
    let limits = Limits::restricted();
    if md.len() as u64 > limits.max_input_size {
        return Err(WeavonexportError::InvalidArg.into());
    }
    let deadline = parse_deadline(opts.timeout_ms)?;
    let input = if opts.strip_front_matter {
        strip_yaml_front_matter(md)
    } else {
        md
    };

    let mode = CompatMode::Native;
    let to_spec = formats::format_spec_with_mode(to, mode);
    let resolved_format = to_spec.name.to_string();

    if resolved_format == "pdf" {
        return convert_pdf(input, opts, cancel, deadline, limits.max_output_size);
    }

    let mut context = sandboxed_context(mode, &opts.assets);
    context.set_cancel_token(cancel);
    context.set_deadline(deadline);
    check_control(&context)?;

    let mut options = PipelineOptions::new(mode, to);
    options.from = Some("markdown".to_owned());
    options.writer_options.table_of_contents = opts.toc;
    if opts.toc_depth > 0 {
        options.writer_options.toc_depth = opts.toc_depth.clamp(1, 6);
    }

    let math_trimmed = opts.math_method.trim();
    if !math_trimmed.is_empty() {
        options.writer_options.html_math_method = parse_math_method(math_trimmed)?;
    } else if opts.self_contained {
        options.writer_options.html_math_method = HtmlMathMethod::MathSvg;
    }

    let title_trimmed = opts.title.trim();
    if !title_trimmed.is_empty() {
        options
            .writer_options
            .variables
            .insert("title", Val::text(title_trimmed));
        options
            .writer_options
            .variables
            .insert("pagetitle", Val::text(title_trimmed));
    }

    let page_trimmed = opts.page_size.trim();
    if !page_trimmed.is_empty() {
        options
            .writer_options
            .variables
            .insert("papersize", Val::text(page_trimmed));
    }

    let standalone = opts.standalone || opts.self_contained;
    let mut rewrite_native_html_generator = false;
    if standalone {
        options.reader_options.standalone = true;
        let renders = formats::writer_with_mode(&to_spec.name, mode)
            .is_some_and(|writer| writer.renders_template());
        if renders {
            let template_fmt = match to_spec.name.as_str() {
                "html" => "html5",
                "epub" => "epub3",
                "docbook" => "docbook4",
                "jats" => "jats_archiving",
                other => other,
            };
            options.writer_options.template =
                compile_default_template(template_fmt, context.limits.max_nesting_depth)
                    .map_err(|err| map_weavon_error(err, &context))?;
            if options
                .writer_options
                .variables
                .get("pandoc-version")
                .is_none()
            {
                options
                    .writer_options
                    .variables
                    .insert("pandoc-version", Val::text(PANDOC_VERSION));
            }
            rewrite_native_html_generator =
                matches!(to_spec.name.as_str(), "html" | "html5" | "html4");
        }
    }

    let PipelineResult {
        mut output,
        mut document,
        ..
    } = convert_bytes(input, None, &options, &mut context)
        .map_err(|err| map_weavon_error(err, &context))?;
    let keep_raw_html = matches!(
        to_spec.name.as_str(),
        "html" | "html5" | "html4" | "markdown" | "json"
    );
    if !keep_raw_html && promote_raw_html_images(&mut document, &context.media) {
        let rewrite_res = (|| {
            context.check_deadline()?;
            let writer = formats::writer_with_mode(&to_spec.name, mode)
                .ok_or_else(|| WeavonError::UnknownWriter(to_spec.name.clone()))?;
            let mut writer_options = options.writer_options.clone();
            if writer_options.extensions.is_empty() {
                writer_options.extensions = to_spec.extensions_with_mode(mode)?;
            }
            writer_options.native_features = mode.is_native();
            writer.write(&document, &writer_options, &mut context)
        })();
        match rewrite_res {
            Ok(rewritten) => output = rewritten,
            Err(err) => {
                drop_deep(document);
                return Err(map_weavon_error(err, &context));
            }
        }
    }
    drop_deep(document);
    check_control(&context)?;

    let bytes = match output {
        Output::Binary(bytes) => bytes,
        Output::Text(text) => {
            let mut text = text.into_string();
            if opts.self_contained && matches!(to_spec.name.as_str(), "html" | "html5" | "html4") {
                text = weavon_embed::embed_resources(&text, &mut context)
                    .map_err(|err| map_weavon_error(err, &context))?;
                check_control(&context)?;
            }
            if rewrite_native_html_generator {
                let pandoc_meta =
                    format!("  <meta name=\"generator\" content=\"pandoc {PANDOC_VERSION}\" />\n");
                let weavon_meta =
                    format!("  <meta name=\"generator\" content=\"weavon {WEAVON_VERSION}\" />\n");
                text = text.replacen(&pandoc_meta, &weavon_meta, 1);
            }
            if !standalone && !text.is_empty() && !text.ends_with('\n') {
                text.push('\n');
            }
            text.into_bytes()
        }
    };

    if bytes.len() as u64 > limits.max_output_size {
        return Err(WeavonexportError::Convert.into());
    }

    Ok(ConvertOutput {
        data: bytes,
        pages: 0,
        format: resolved_format,
        engine_version: WEAVON_VERSION.to_owned(),
    })
}

fn convert_pdf(
    input: &[u8],
    opts: &Options,
    cancel: Option<CancelToken>,
    deadline: Option<Instant>,
    max_output_size: u64,
) -> Result<ConvertOutput, Error> {
    let page_trimmed = opts.page_size.trim();
    if !page_trimmed.is_empty() && weavon_pdf::PageSize::parse(page_trimmed).is_none() {
        return Err(WeavonexportError::InvalidArg.into());
    }

    let mut context = sandboxed_context(CompatMode::Native, &opts.assets);
    context.set_cancel_token(cancel);
    context.set_deadline(deadline);
    check_control(&context)?;

    let mut document = read_bytes(input, "input.md", Some("markdown"), false, false, &mut context)
        .map_err(|err| map_weavon_error(err, &context))?
        .document;
    promote_raw_html_images(&mut document, &context.media);

    let pdf_res = (|| {
        check_control(&context)?;
        let mut writer_options = WriterOptions::default();
        writer_options.native_features = true;
        writer_options.table_of_contents = opts.toc;
        if opts.toc_depth > 0 {
            writer_options.toc_depth = opts.toc_depth.clamp(1, 6);
        }
        let title_trimmed = opts.title.trim();
        if !title_trimmed.is_empty() {
            writer_options
                .variables
                .insert("title", Val::text(title_trimmed));
        }
        if !page_trimmed.is_empty() {
            writer_options
                .variables
                .insert("papersize", Val::text(page_trimmed));
        }
        weavon_pdf::write_embedded_pdf_from_writer_options(&document, &writer_options, &mut context)
            .map_err(|err| map_weavon_error(err, &context))
    })();
    drop_deep(document);

    let bytes = pdf_res?;
    check_control(&context)?;
    if bytes.len() as u64 > max_output_size {
        return Err(WeavonexportError::Convert.into());
    }

    let pages = count_pdf_pages(&bytes);
    Ok(ConvertOutput {
        data: bytes,
        pages,
        format: "pdf".to_owned(),
        engine_version: WEAVON_VERSION.to_owned(),
    })
}

/// Counts pages in a generated PDF by parsing `/Type /Pages ... /Count N`,
/// falling back to counting `/Type /Page` leaf dictionaries.
fn count_pdf_pages(pdf: &[u8]) -> i64 {
    const NEEDLE: &[u8] = b"/Type /Pages";
    let mut pos = 0usize;
    let mut max_count: i64 = 0;
    while let Some(rel) = find_subslice(&pdf[pos..], NEEDLE) {
        let start = pos + rel + NEEDLE.len();
        let window_end = (start + 4096).min(pdf.len());
        let window = &pdf[start..window_end];
        if let Some(c_rel) = find_subslice(window, b"/Count") {
            let mut i = c_rel + b"/Count".len();
            while i < window.len() && window[i].is_ascii_whitespace() {
                i += 1;
            }
            let num_start = i;
            while i < window.len() && window[i].is_ascii_digit() {
                i += 1;
            }
            if i > num_start {
                if let Ok(s) = std::str::from_utf8(&window[num_start..i]) {
                    if let Ok(n) = s.parse::<i64>() {
                        if n > max_count {
                            max_count = n;
                        }
                    }
                }
            }
        }
        pos = start;
    }
    if max_count > 0 {
        return max_count;
    }

    // Fallback: count `/Type /Page` not followed by `s`.
    const PAGE_NEEDLE: &[u8] = b"/Type /Page";
    let mut count: i64 = 0;
    let mut p = 0usize;
    while let Some(rel) = find_subslice(&pdf[p..], PAGE_NEEDLE) {
        let after = p + rel + PAGE_NEEDLE.len();
        let next = pdf.get(after).copied().unwrap_or(b' ');
        if next != b's' && !next.is_ascii_alphanumeric() {
            count += 1;
        }
        p = after;
    }
    count
}

fn find_subslice(haystack: &[u8], needle: &[u8]) -> Option<usize> {
    if needle.is_empty() || needle.len() > haystack.len() {
        return None;
    }
    haystack.windows(needle.len()).position(|w| w == needle)
}
