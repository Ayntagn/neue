use crate::mygo::{HeadingEntry, LinkEntry, NoteMeta, SlimLinkEntry, SlimNoteMeta};
use std::collections::HashSet;
use std::path::Path;

/// Contiguous `(offset, len)` byte span into `VaultState::str_arena`.
#[derive(Clone, Copy, Default, Debug, PartialEq, Eq)]
pub struct StrSpan {
    pub off: u32,
    pub len: u32,
}

/// Compact per-note metadata retained permanently in `VaultState`.
/// All string payloads live in `VaultState::str_arena`, eliminating per-note
/// heap allocations. Never retains body, lower_body, frontmatter, wikilinks,
/// headings, or excerpt.
pub struct CompactNote {
    pub rel_path: StrSpan,
    pub lower_path: StrSpan,
    pub title: StrSpan,
    pub lower_title: StrSpan,
    pub mod_time_ms: i64,
    pub size: u64,
    pub content_hash: u64,
    pub non_ascii_bloom: u64,
    pub word_count: u32,
    pub deleted: bool,
}

/// Owned metadata produced by worker threads during scanning before interning
/// into `VaultState::str_arena`.
pub struct RawCompactNote {
    pub rel_path: String,
    pub title: String,
    pub mod_time_ms: i64,
    pub size: u64,
    pub content_hash: u64,
    pub non_ascii_bloom: u64,
    pub word_count: u32,
}

#[inline]
pub fn fnv1a_64(bytes: &[u8]) -> u64 {
    let mut hash: u64 = 0xcbf29ce484222325;
    for &b in bytes {
        hash ^= b as u64;
        hash = hash.wrapping_mul(0x100000001b3);
    }
    hash
}

/// Lowercases `s` and normalizes Greek final sigma (`ς`, U+03C2) to standard
/// medial sigma (`σ`, U+03C3) so string-level `to_lowercase()` matches
/// scalar-level n-gram indexing and query substrings regardless of word position.
pub fn fold_search_lowercase(s: &str) -> String {
    let lower = s.to_lowercase();
    if lower.contains('\u{03C2}') {
        lower.replace('\u{03C2}', "\u{03C3}")
    } else {
        lower
    }
}

impl CompactNote {
    #[inline]
    pub fn mark_deleted(&mut self) {
        self.deleted = true;
        self.rel_path = StrSpan::default();
        self.lower_path = StrSpan::default();
        self.title = StrSpan::default();
        self.lower_title = StrSpan::default();
        self.non_ascii_bloom = 0;
    }
}

/// Computes a single well-mixed bit in a 64-bit per-note non-ASCII bloom filter
/// for a folded non-ASCII Unicode scalar value.
#[inline]
pub fn non_ascii_bloom_bit(ch: char) -> u64 {
    let mut x = ch as u32;
    x = x.wrapping_mul(0x9e37_79b1);
    x ^= x >> 16;
    1u64 << ((x >> 26) & 63)
}

/// Streams `text` through Unicode `to_lowercase()` without allocating a lowercased
/// copy of `text`, emitting deduplicated sorted n-gram keys into `out`:
/// - Bit 31 == 0: 3 consecutive ASCII identifier bytes (`[a-z0-9_-]`) containing at
///   least one alphanumeric byte (skipping pure punctuation noise like `---`, `___`,
///   `***`, `|||`, `<<<`), packed as `(b0 << 16) | (b1 << 8) | b2`.
/// - Bit 31 == 1: 2 consecutive non-ASCII alphanumeric scalar values hashed into
///   31 bits (`0x8000_0000 | h31`), covering CJK bigrams, Greek (with `ς -> σ`),
///   Cyrillic, accented Latin, etc.
///
/// Queries that yield no n-gram keys (1-2 char ASCII, single-char CJK, emoji, or
/// pure punctuation) automatically fall back to filtered full-corpus verification
/// (with O(1) non-ASCII vault set rejection and per-note 64-bit bloom prefiltering),
/// guaranteeing zero false negatives across all inputs.
pub fn extract_ngrams_into(text: &str, out: &mut Vec<u32>) {
    let _ = extract_ngrams_and_non_ascii_into(text, out, None);
}

/// Like `extract_ngrams_into`, and also returns a 64-bit bloom mask of all
/// folded non-ASCII Unicode scalars in `text` (plus optionally collects their
/// deduplicated scalar codes into `non_ascii_out`).
pub fn extract_ngrams_and_non_ascii_into(
    text: &str,
    out: &mut Vec<u32>,
    mut non_ascii_out: Option<&mut Vec<u32>>,
) -> u64 {
    out.clear();
    if let Some(ref mut buf) = non_ascii_out {
        buf.clear();
    }
    let mut ascii_run: u8 = 0;
    let mut b0: u8 = 0;
    let mut b1: u8 = 0;
    let mut prev_non_ascii: Option<char> = None;
    let mut non_ascii_bloom: u64 = 0;
    for ch in text.chars() {
        feed_ngram_char(
            ch,
            &mut ascii_run,
            &mut b0,
            &mut b1,
            &mut prev_non_ascii,
            &mut non_ascii_bloom,
            out,
            non_ascii_out.as_deref_mut(),
        );
    }
    if out.len() > 1 {
        out.sort_unstable();
        out.dedup();
    }
    if let Some(buf) = non_ascii_out {
        if buf.len() > 1 {
            buf.sort_unstable();
            buf.dedup();
        }
    }
    non_ascii_bloom
}

#[inline]
fn is_ascii_ngram_byte(b: u8) -> bool {
    b.is_ascii_alphanumeric() || b == b'_' || b == b'-'
}

#[inline]
fn hash_non_ascii_bigram(c1: char, c2: char) -> u32 {
    let mut x = ((c1 as u64) << 21) | (c2 as u64);
    x ^= x >> 30;
    x = x.wrapping_mul(0xbf58476d1ce4e5b9);
    x ^= x >> 27;
    x = x.wrapping_mul(0x94d049bb133111eb);
    x ^= x >> 31;
    0x8000_0000 | ((x as u32) & 0x7FFF_FFFF)
}

#[allow(clippy::too_many_arguments)]
#[inline]
fn feed_ngram_char(
    ch: char,
    ascii_run: &mut u8,
    b0: &mut u8,
    b1: &mut u8,
    prev_non_ascii: &mut Option<char>,
    non_ascii_bloom: &mut u64,
    out: &mut Vec<u32>,
    mut non_ascii_out: Option<&mut Vec<u32>>,
) {
    if ch.is_ascii() {
        *prev_non_ascii = None;
        let b = ch.to_ascii_lowercase() as u8;
        if is_ascii_ngram_byte(b) {
            match *ascii_run {
                0 => {
                    *b0 = b;
                    *ascii_run = 1;
                }
                1 => {
                    *b1 = b;
                    *ascii_run = 2;
                }
                _ => {
                    if b0.is_ascii_alphanumeric()
                        || b1.is_ascii_alphanumeric()
                        || b.is_ascii_alphanumeric()
                    {
                        out.push(((*b0 as u32) << 16) | ((*b1 as u32) << 8) | (b as u32));
                    }
                    *b0 = *b1;
                    *b1 = b;
                }
            }
        } else {
            *ascii_run = 0;
        }
    } else {
        for lc in ch.to_lowercase() {
            if lc.is_ascii() {
                feed_ngram_char(
                    lc,
                    ascii_run,
                    b0,
                    b1,
                    prev_non_ascii,
                    non_ascii_bloom,
                    out,
                    non_ascii_out.as_deref_mut(),
                );
            } else {
                *ascii_run = 0;
                let norm = if lc == '\u{03C2}' { '\u{03C3}' } else { lc };
                *non_ascii_bloom |= non_ascii_bloom_bit(norm);
                if let Some(ref mut buf) = non_ascii_out {
                    buf.push(norm as u32);
                }
                if norm.is_alphanumeric() {
                    if let Some(prev) = *prev_non_ascii {
                        out.push(hash_non_ascii_bigram(prev, norm));
                    }
                    *prev_non_ascii = Some(norm);
                } else {
                    *prev_non_ascii = None;
                }
            }
        }
    }
}

pub fn parse_markdown_full(
    rel_path: String,
    mod_time_ms: i64,
    raw: &[u8],
    ngram_buf: &mut Vec<u32>,
    non_ascii_buf: &mut Vec<u32>,
) -> (NoteMeta, RawCompactNote) {
    let size = raw.len() as i64;
    let text = String::from_utf8_lossy(raw);
    let content = text.strip_prefix('\u{FEFF}').unwrap_or(&text);

    let (frontmatter_info, body_str, body_start_line) = split_frontmatter(content);
    let (frontmatter_kind, frontmatter) = match frontmatter_info {
        Some((kind, fm)) => (kind.to_string(), fm.as_bytes().to_vec()),
        None => (String::new(), Vec::new()),
    };

    let mut fm_title = String::new();
    let mut tags: Vec<String> = Vec::new();
    let mut seen_tags: HashSet<String> = HashSet::new();
    let mut aliases: Vec<String> = Vec::new();
    let mut seen_aliases: HashSet<String> = HashSet::new();

    if let Some((kind, fm)) = frontmatter_info {
        parse_frontmatter_fields(
            fm,
            kind,
            &mut fm_title,
            &mut tags,
            &mut seen_tags,
            &mut aliases,
            &mut seen_aliases,
        );
    }

    let mut wikilinks: Vec<LinkEntry> = Vec::new();
    let mut headings: Vec<HeadingEntry> = Vec::new();
    let mut first_h1 = String::new();
    let mut excerpt = String::new();

    let mut in_fence = false;
    let mut fence_char: u8 = 0;
    let mut fence_len: usize = 0;

    for (line_idx, raw_line) in body_str.split('\n').enumerate() {
        let line_no = body_start_line + line_idx as i64;
        let line = raw_line.strip_suffix('\r').unwrap_or(raw_line);
        let unindented = strip_up_to_3_spaces(line);

        if let Some(trimmed_start) = unindented {
            if let Some((fc, fl)) = detect_fence(trimmed_start) {
                if !in_fence {
                    in_fence = true;
                    fence_char = fc;
                    fence_len = fl;
                    continue;
                } else if fc == fence_char
                    && fl >= fence_len
                    && trimmed_start[fl..].trim().is_empty()
                {
                    in_fence = false;
                    continue;
                }
            }
        }
        if in_fence {
            continue;
        }

        if let Some(trimmed_start) = unindented {
            if let Some((level, htext)) = parse_heading(trimmed_start) {
                if level == 1 && first_h1.is_empty() {
                    first_h1 = htext.clone();
                }
                headings.push(HeadingEntry {
                    level: level as i64,
                    text: htext,
                    line: line_no,
                });
            }
        }

        if excerpt.is_empty() {
            let t = line.trim();
            if !t.is_empty()
                && !t.starts_with('#')
                && !t.starts_with("<!--")
                && !t.starts_with("---")
            {
                let plain = strip_markdown_for_excerpt(t);
                if !plain.is_empty() {
                    excerpt = truncate_utf8(&plain, 160);
                }
            }
        }

        scan_inline_tokens(
            line,
            line_no,
            &mut tags,
            &mut seen_tags,
            Some(&mut wikilinks),
            None,
        );
    }

    let title = if !fm_title.is_empty() {
        fm_title
    } else if !first_h1.is_empty() {
        first_h1
    } else {
        filename_stem(&rel_path)
    };

    let word_count = count_words(body_str) as i64;
    let non_ascii_bloom =
        extract_ngrams_and_non_ascii_into(body_str, ngram_buf, Some(non_ascii_buf));

    let compact = RawCompactNote {
        rel_path: rel_path.clone(),
        title: title.clone(),
        mod_time_ms,
        size: size.max(0) as u64,
        content_hash: fnv1a_64(raw),
        non_ascii_bloom,
        word_count: word_count.clamp(0, u32::MAX as i64) as u32,
    };

    let meta = NoteMeta {
        rel_path,
        title,
        excerpt,
        mod_time_ms,
        size,
        frontmatter,
        frontmatter_kind,
        aliases,
        tags,
        wikilinks,
        headings,
        word_count,
    };

    (meta, compact)
}

pub fn parse_markdown_slim(
    rel_path: String,
    mod_time_ms: i64,
    raw: &[u8],
    ngram_buf: &mut Vec<u32>,
    non_ascii_buf: &mut Vec<u32>,
) -> (SlimNoteMeta, RawCompactNote) {
    let size = raw.len() as i64;
    let text = String::from_utf8_lossy(raw);
    let content = text.strip_prefix('\u{FEFF}').unwrap_or(&text);

    let (frontmatter_info, body_str, body_start_line) = split_frontmatter(content);

    let mut fm_title = String::new();
    let mut tags: Vec<String> = Vec::new();
    let mut seen_tags: HashSet<String> = HashSet::new();
    let mut aliases: Vec<String> = Vec::new();
    let mut seen_aliases: HashSet<String> = HashSet::new();

    if let Some((kind, fm)) = frontmatter_info {
        parse_frontmatter_fields(
            fm,
            kind,
            &mut fm_title,
            &mut tags,
            &mut seen_tags,
            &mut aliases,
            &mut seen_aliases,
        );
    }

    let mut wikilinks: Vec<SlimLinkEntry> = Vec::new();
    let mut first_h1 = String::new();

    let mut in_fence = false;
    let mut fence_char: u8 = 0;
    let mut fence_len: usize = 0;

    for (line_idx, raw_line) in body_str.split('\n').enumerate() {
        let line_no = body_start_line + line_idx as i64;
        let line = raw_line.strip_suffix('\r').unwrap_or(raw_line);
        let unindented = strip_up_to_3_spaces(line);

        if let Some(trimmed_start) = unindented {
            if let Some((fc, fl)) = detect_fence(trimmed_start) {
                if !in_fence {
                    in_fence = true;
                    fence_char = fc;
                    fence_len = fl;
                    continue;
                } else if fc == fence_char
                    && fl >= fence_len
                    && trimmed_start[fl..].trim().is_empty()
                {
                    in_fence = false;
                    continue;
                }
            }
        }
        if in_fence {
            continue;
        }

        if fm_title.is_empty() && first_h1.is_empty() {
            if let Some(trimmed_start) = unindented {
                if let Some((1, htext)) = parse_heading(trimmed_start) {
                    first_h1 = htext;
                }
            }
        }

        scan_inline_tokens(
            line,
            line_no,
            &mut tags,
            &mut seen_tags,
            None,
            Some(&mut wikilinks),
        );
    }

    let title = if !fm_title.is_empty() {
        fm_title.clone()
    } else if !first_h1.is_empty() {
        first_h1
    } else {
        filename_stem(&rel_path)
    };

    let word_count = count_words(body_str) as i64;
    let non_ascii_bloom =
        extract_ngrams_and_non_ascii_into(body_str, ngram_buf, Some(non_ascii_buf));

    let compact = RawCompactNote {
        rel_path: rel_path.clone(),
        title: title.clone(),
        mod_time_ms,
        size: size.max(0) as u64,
        content_hash: fnv1a_64(raw),
        non_ascii_bloom,
        word_count: word_count.clamp(0, u32::MAX as i64) as u32,
    };

    let meta = SlimNoteMeta {
        rel_path,
        title,
        fm_title,
        mod_time_ms,
        size,
        aliases,
        tags,
        wikilinks,
        word_count,
    };

    (meta, compact)
}

pub fn split_frontmatter(content: &str) -> (Option<(&'static str, &str)>, &str, i64) {
    let (delim, kind, rest) = if let Some(r) = content.strip_prefix("---\r\n") {
        ("---", "yaml", r)
    } else if let Some(r) = content.strip_prefix("---\n") {
        ("---", "yaml", r)
    } else if let Some(r) = content.strip_prefix("+++\r\n") {
        ("+++", "toml", r)
    } else if let Some(r) = content.strip_prefix("+++\n") {
        ("+++", "toml", r)
    } else {
        return (None, content, 1);
    };

    let bytes = rest.as_bytes();
    let mut pos = 0usize;
    let mut line_num: i64 = 2; // line 1 was the opening delimiter
    while pos <= bytes.len() {
        let line_end = match bytes[pos..].iter().position(|&b| b == b'\n') {
            Some(off) => pos + off,
            None => bytes.len(),
        };
        let line_raw = &rest[pos..line_end];
        let line = line_raw
            .strip_suffix('\r')
            .unwrap_or(line_raw)
            .trim_end_matches([' ', '\t']);
        if line == delim || (delim == "---" && line == "...") {
            let fm = &rest[..pos];
            let fm_trimmed = fm
                .strip_suffix("\r\n")
                .or_else(|| fm.strip_suffix('\n'))
                .unwrap_or(fm);
            let body_start = if line_end < bytes.len() {
                line_end + 1
            } else {
                bytes.len()
            };
            return (Some((kind, fm_trimmed)), &rest[body_start..], line_num + 1);
        }
        if line_end == bytes.len() {
            break;
        }
        pos = line_end + 1;
        line_num += 1;
    }
    (None, content, 1)
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum FmListKind {
    None,
    Tags,
    Aliases,
}

fn parse_frontmatter_fields(
    fm: &str,
    fm_kind: &str,
    title: &mut String,
    tags: &mut Vec<String>,
    seen_tags: &mut HashSet<String>,
    aliases: &mut Vec<String>,
    seen_aliases: &mut HashSet<String>,
) {
    if fm_kind == "toml" {
        parse_toml_frontmatter_fields(fm, title, tags, seen_tags, aliases, seen_aliases);
        return;
    }
    let mut in_list = FmListKind::None;
    for raw_line in fm.split('\n') {
        let line = raw_line.strip_suffix('\r').unwrap_or(raw_line);
        let trimmed = line.trim();
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }
        if in_list != FmListKind::None {
            if let Some(item) = trimmed.strip_prefix('-') {
                if item.is_empty() || item.starts_with(' ') || item.starts_with('\t') {
                    let clean_item = strip_inline_comment(item.trim());
                    match in_list {
                        FmListKind::Tags => {
                            let clean = clean_yaml_tag(clean_item);
                            if !clean.is_empty() && seen_tags.insert(clean.clone()) {
                                tags.push(clean);
                            }
                        }
                        FmListKind::Aliases => {
                            let clean = unquote_yaml(clean_item).to_string();
                            if !clean.is_empty() && seen_aliases.insert(clean.to_lowercase()) {
                                aliases.push(clean);
                            }
                        }
                        FmListKind::None => {}
                    }
                    continue;
                }
            }
            if !line.starts_with(' ') && !line.starts_with('\t') {
                in_list = FmListKind::None;
            }
        }

        if let Some((key, val)) = line.split_once(':') {
            let k = key.trim();
            let v = strip_inline_comment(val.trim());
            if k.eq_ignore_ascii_case("title") && title.is_empty() {
                *title = unquote_yaml(v).to_string();
            } else if k.eq_ignore_ascii_case("tags") || k.eq_ignore_ascii_case("tag") {
                if v.is_empty() {
                    in_list = FmListKind::Tags;
                } else if v.starts_with('[') {
                    let inner = if v.ends_with(']') && v.len() >= 2 {
                        &v[1..v.len() - 1]
                    } else {
                        &v[1..]
                    };
                    for part in split_inline_list(inner) {
                        let clean = clean_yaml_tag(&part);
                        if !clean.is_empty() && seen_tags.insert(clean.clone()) {
                            tags.push(clean);
                        }
                    }
                } else {
                    for part in v.split([',', ' ']) {
                        let clean = clean_yaml_tag(part);
                        if !clean.is_empty() && seen_tags.insert(clean.clone()) {
                            tags.push(clean);
                        }
                    }
                }
            } else if k.eq_ignore_ascii_case("aliases") || k.eq_ignore_ascii_case("alias") {
                if v.is_empty() {
                    in_list = FmListKind::Aliases;
                } else if v.starts_with('[') {
                    let inner = if v.ends_with(']') && v.len() >= 2 {
                        &v[1..v.len() - 1]
                    } else {
                        &v[1..]
                    };
                    for part in split_inline_list(inner) {
                        let clean = unquote_yaml(&part).to_string();
                        if !clean.is_empty() && seen_aliases.insert(clean.to_lowercase()) {
                            aliases.push(clean);
                        }
                    }
                } else {
                    for part in split_inline_list(v) {
                        let clean = unquote_yaml(&part).to_string();
                        if !clean.is_empty() && seen_aliases.insert(clean.to_lowercase()) {
                            aliases.push(clean);
                        }
                    }
                }
            }
        }
    }
}

fn parse_toml_frontmatter_fields(
    fm: &str,
    title: &mut String,
    tags: &mut Vec<String>,
    seen_tags: &mut HashSet<String>,
    aliases: &mut Vec<String>,
    seen_aliases: &mut HashSet<String>,
) {
    for raw_line in fm.split('\n') {
        let line = raw_line.strip_suffix('\r').unwrap_or(raw_line);
        let trimmed = line.trim();
        if trimmed.is_empty() || trimmed.starts_with('#') || trimmed.starts_with('[') {
            continue;
        }
        let Some((key, val)) = trimmed.split_once('=') else {
            continue;
        };
        let k = key.trim();
        let v = strip_inline_comment(val.trim());
        if k.eq_ignore_ascii_case("title") && title.is_empty() {
            *title = unquote_yaml(v).to_string();
        } else if k.eq_ignore_ascii_case("tags") || k.eq_ignore_ascii_case("tag") {
            let items: Vec<String> = if v.starts_with('[') && v.ends_with(']') {
                split_inline_list(&v[1..v.len() - 1])
            } else {
                split_inline_list(unquote_yaml(v))
            };
            for part in items {
                let clean = clean_yaml_tag(&part);
                if !clean.is_empty() && seen_tags.insert(clean.clone()) {
                    tags.push(clean);
                }
            }
        } else if k.eq_ignore_ascii_case("aliases") || k.eq_ignore_ascii_case("alias") {
            let items: Vec<String> = if v.starts_with('[') && v.ends_with(']') {
                split_inline_list(&v[1..v.len() - 1])
            } else {
                split_inline_list(unquote_yaml(v))
            };
            for part in items {
                let clean = unquote_yaml(&part).to_string();
                if !clean.is_empty() && seen_aliases.insert(clean.to_lowercase()) {
                    aliases.push(clean);
                }
            }
        }
    }
}

fn strip_inline_comment(s: &str) -> &str {
    let bytes = s.as_bytes();
    let mut quote: u8 = 0;
    let mut i = 0usize;
    while i < bytes.len() {
        let c = bytes[i];
        if quote != 0 {
            if c == b'\\' && quote == b'"' && i + 1 < bytes.len() {
                i += 2;
                continue;
            }
            if c == quote {
                quote = 0;
            }
            i += 1;
            continue;
        }
        if c == b'"' || c == b'\'' {
            quote = c;
            i += 1;
            continue;
        }
        if c == b'#' && (i == 0 || bytes[i - 1] == b' ' || bytes[i - 1] == b'\t') {
            return s[..i].trim();
        }
        i += 1;
    }
    s.trim()
}

fn split_inline_list(s: &str) -> Vec<String> {
    let mut out = Vec::new();
    let mut cur = String::new();
    let bytes = s.as_bytes();
    let mut quote: u8 = 0;
    let mut i = 0usize;
    while i < bytes.len() {
        let c = bytes[i];
        if quote != 0 {
            if c == b'\\' && quote == b'"' && i + 1 < bytes.len() {
                if let Some(ch) = s[i + 1..].chars().next() {
                    cur.push(ch);
                    i += 1 + ch.len_utf8();
                    continue;
                }
            }
            if c == quote {
                quote = 0;
                i += 1;
                continue;
            }
            if let Some(ch) = s[i..].chars().next() {
                cur.push(ch);
                i += ch.len_utf8();
                continue;
            }
        }
        if c == b'"' || c == b'\'' {
            quote = c;
            i += 1;
            continue;
        }
        if c == b',' {
            let v = cur.trim();
            if !v.is_empty() {
                out.push(v.to_string());
            }
            cur.clear();
            i += 1;
            continue;
        }
        if let Some(ch) = s[i..].chars().next() {
            cur.push(ch);
            i += ch.len_utf8();
        } else {
            break;
        }
    }
    let v = cur.trim();
    if !v.is_empty() {
        out.push(v.to_string());
    }
    out
}

fn unquote_yaml(s: &str) -> &str {
    let s = s.trim();
    if s.len() >= 2
        && ((s.starts_with('"') && s.ends_with('"')) || (s.starts_with('\'') && s.ends_with('\'')))
    {
        s[1..s.len() - 1].trim()
    } else {
        s
    }
}

fn clean_yaml_tag(s: &str) -> String {
    let s = unquote_yaml(s);
    s.trim_start_matches('#').trim().to_string()
}

/// Strips 0..=3 leading ASCII spaces per CommonMark block-indentation rules.
/// Returns `None` for lines indented by 4+ spaces or a leading tab (indented code blocks).
#[inline]
fn strip_up_to_3_spaces(line: &str) -> Option<&str> {
    let bytes = line.as_bytes();
    let mut spaces = 0usize;
    while spaces < bytes.len() && bytes[spaces] == b' ' {
        spaces += 1;
        if spaces > 3 {
            return None;
        }
    }
    if spaces < bytes.len() && bytes[spaces] == b'\t' {
        return None;
    }
    Some(&line[spaces..])
}

fn detect_fence(trimmed: &str) -> Option<(u8, usize)> {
    let bytes = trimmed.as_bytes();
    if bytes.len() < 3 {
        return None;
    }
    let ch = bytes[0];
    if ch != b'`' && ch != b'~' {
        return None;
    }
    let mut n = 0;
    while n < bytes.len() && bytes[n] == ch {
        n += 1;
    }
    if n >= 3 {
        Some((ch, n))
    } else {
        None
    }
}

fn parse_heading(trimmed: &str) -> Option<(usize, String)> {
    let bytes = trimmed.as_bytes();
    let mut level = 0;
    while level < bytes.len() && level < 6 && bytes[level] == b'#' {
        level += 1;
    }
    if level == 0 || level >= bytes.len() {
        return None;
    }
    if bytes[level] != b' ' && bytes[level] != b'\t' {
        return None;
    }
    let mut text = trimmed[level..].trim();
    text = text.trim_end_matches('#').trim();
    if text.is_empty() {
        return None;
    }
    Some((level, text.to_string()))
}

const MAX_LINK_CONTEXT_BYTES: usize = 200;

fn bounded_link_context(
    line: &str,
    match_start: usize,
    match_end: usize,
    max_bytes: usize,
) -> String {
    let trimmed_start = line.trim_start();
    let leading_ws = line.len() - trimmed_start.len();
    let trimmed = trimmed_start.trim_end();
    if trimmed.len() <= max_bytes {
        return trimmed.to_string();
    }
    if max_bytes == 0 {
        return String::new();
    }
    let n = trimmed.len();
    let ms = match_start.saturating_sub(leading_ws).min(n);
    let me = match_end.saturating_sub(leading_ws).clamp(ms, n);
    let match_len = me - ms;

    if max_bytes <= 6 {
        let mut end = max_bytes.min(n);
        while end > 0 && !trimmed.is_char_boundary(end) {
            end -= 1;
        }
        return trimmed[..end].trim().to_string();
    }

    let (mut start, mut end) = if match_len >= max_bytes - 6 {
        let left_ell = if ms > 0 { 3 } else { 0 };
        let budget = max_bytes.saturating_sub(left_ell + 3);
        (ms, (ms + budget).min(n))
    } else {
        let full_extra = max_bytes.saturating_sub(match_len);
        let ideal_left = full_extra / 2;
        if ms <= ideal_left {
            let budget = max_bytes - 3;
            (0, budget.min(n))
        } else if n.saturating_sub(me) <= full_extra - ideal_left {
            let budget = max_bytes - 3;
            (n.saturating_sub(budget), n)
        } else {
            let budget = max_bytes - 6;
            let extra = budget.saturating_sub(match_len);
            let left = extra / 2;
            let right = extra - left;
            (ms.saturating_sub(left), (me + right).min(n))
        }
    };

    while start < end && !trimmed.is_char_boundary(start) {
        start += 1;
    }
    while end > start && !trimmed.is_char_boundary(end) {
        end -= 1;
    }

    let truncated_left = start > 0;
    let truncated_right = end < n;
    let snippet = trimmed[start..end].trim();

    let mut out = String::with_capacity(
        snippet.len() + if truncated_left { 3 } else { 0 } + if truncated_right { 3 } else { 0 },
    );
    if truncated_left {
        out.push('…');
    }
    out.push_str(snippet);
    if truncated_right {
        out.push('…');
    }
    out
}

fn scan_inline_tokens(
    line: &str,
    line_no: i64,
    tags: &mut Vec<String>,
    seen_tags: &mut HashSet<String>,
    mut wikilinks: Option<&mut Vec<LinkEntry>>,
    mut slim_links: Option<&mut Vec<SlimLinkEntry>>,
) {
    let bytes = line.as_bytes();
    let n = bytes.len();
    let mut i = 0usize;

    while i < n {
        let b = bytes[i];
        if b == b'`' {
            let mut ticks = 0usize;
            while i + ticks < n && bytes[i + ticks] == b'`' {
                ticks += 1;
            }
            if let Some(close_end) = find_matching_backtick_run(bytes, i + ticks, ticks) {
                i = close_end;
            } else {
                // CommonMark: unmatched backtick run is literal text, not an open code span.
                i += ticks;
            }
            continue;
        }

        // Wikilink [[target#heading|alias]] (skip ![[embeds]] and \[[escaped]])
        if b == b'[' && i + 1 < n && bytes[i + 1] == b'[' {
            if i > 0 && (bytes[i - 1] == b'!' || bytes[i - 1] == b'\\') {
                i += 2;
                continue;
            }
            if let Some(rel_end) = find_double_bracket_close(&bytes[i + 2..]) {
                let match_end = i + 2 + rel_end + 2;
                let inner = &line[i + 2..i + 2 + rel_end];
                let (target_part, alias) = match inner.split_once('|') {
                    Some((t, a)) => (t.strip_suffix('\\').unwrap_or(t), a.trim()),
                    None => (inner, ""),
                };
                let (raw_target, raw_heading) = match target_part.split_once('#') {
                    Some((t, h)) => (t.trim(), h.trim()),
                    None => (target_part.trim(), ""),
                };
                if !raw_target.is_empty() || !raw_heading.is_empty() {
                    if let Some(ref mut full) = wikilinks {
                        let ctx = bounded_link_context(line, i, match_end, MAX_LINK_CONTEXT_BYTES);
                        full.push(LinkEntry {
                            target: raw_target.to_string(),
                            heading: raw_heading.to_string(),
                            alias: alias.to_string(),
                            raw: inner.to_string(),
                            context: ctx,
                            line: line_no,
                        });
                    }
                    if let Some(ref mut slim) = slim_links {
                        slim.push(SlimLinkEntry {
                            target: raw_target.to_string(),
                            heading: raw_heading.to_string(),
                            alias: alias.to_string(),
                            line: line_no,
                        });
                    }
                }
                i = match_end;
                continue;
            }
        }

        // Tag #foo/bar
        if b == b'#' {
            let valid_prev = i == 0
                || matches!(
                    bytes[i - 1],
                    b' ' | b'\t' | b'(' | b'[' | b',' | b';' | b':'
                );
            if valid_prev && i + 1 < n {
                let rest = &line[i + 1..];
                let mut end_off = 0usize;
                let mut has_non_digit = false;
                for ch in rest.chars() {
                    if is_tag_char(ch) {
                        if !ch.is_ascii_digit() && ch != '/' && ch != '-' && ch != '_' {
                            has_non_digit = true;
                        }
                        end_off += ch.len_utf8();
                    } else {
                        break;
                    }
                }
                if end_off > 0 && has_non_digit {
                    let tag = rest[..end_off].trim_end_matches('/');
                    if !tag.is_empty() && seen_tags.insert(tag.to_string()) {
                        tags.push(tag.to_string());
                    }
                    i += 1 + end_off;
                    continue;
                }
            }
        }

        i += 1;
    }
}

fn find_matching_backtick_run(bytes: &[u8], start: usize, ticks: usize) -> Option<usize> {
    let n = bytes.len();
    let mut j = start;
    while j < n {
        if bytes[j] != b'`' {
            j += 1;
            continue;
        }
        let mut run = 0usize;
        while j + run < n && bytes[j + run] == b'`' {
            run += 1;
        }
        if run == ticks {
            return Some(j + run);
        }
        j += run;
    }
    None
}

fn find_double_bracket_close(bytes: &[u8]) -> Option<usize> {
    if bytes.len() < 2 {
        return None;
    }
    let mut i = 0;
    while i + 1 < bytes.len() {
        if bytes[i] == b']' && bytes[i + 1] == b']' {
            return Some(i);
        }
        if bytes[i] == b'[' && bytes[i + 1] == b'[' {
            return None;
        }
        i += 1;
    }
    None
}

fn strip_markdown_for_excerpt(line: &str) -> String {
    let mut s = line.trim();
    loop {
        if let Some(rest) = s.strip_prefix('>') {
            s = rest.trim();
            continue;
        }
        if let Some(rest) = s
            .strip_prefix("- ")
            .or_else(|| s.strip_prefix("* "))
            .or_else(|| s.strip_prefix("+ "))
        {
            s = rest.trim();
            continue;
        }
        let sb = s.as_bytes();
        let mut i = 0usize;
        while i < sb.len() && sb[i].is_ascii_digit() {
            i += 1;
        }
        if i > 0 && i + 1 < sb.len() && (sb[i] == b'.' || sb[i] == b')') && sb[i + 1] == b' ' {
            s = s[i + 2..].trim();
            continue;
        }
        break;
    }
    if let Some(rest) = s
        .strip_prefix("[ ] ")
        .or_else(|| s.strip_prefix("[x] "))
        .or_else(|| s.strip_prefix("[X] "))
    {
        s = rest.trim();
    }

    let bytes = s.as_bytes();
    let mut out = String::with_capacity(s.len());
    let mut i = 0usize;
    while i < bytes.len() {
        // ![[...]] or [[...]]
        if (bytes[i] == b'!' && i + 2 < bytes.len() && bytes[i + 1] == b'[' && bytes[i + 2] == b'[')
            || (bytes[i] == b'[' && i + 1 < bytes.len() && bytes[i + 1] == b'[')
        {
            let start = if bytes[i] == b'!' { i + 3 } else { i + 2 };
            if let Some(rel) = s[start..].find("]]") {
                let inner = &s[start..start + rel];
                let label = if let Some((_, a)) = inner.split_once('|') {
                    a.trim()
                } else if let Some((t, _)) = inner.split_once('#') {
                    t.trim()
                } else {
                    inner.trim()
                };
                out.push_str(label);
                i = start + rel + 2;
                continue;
            }
        }
        // ![alt](url) or [label](url)
        if (bytes[i] == b'!' && i + 1 < bytes.len() && bytes[i + 1] == b'[') || bytes[i] == b'[' {
            let label_start = if bytes[i] == b'!' { i + 2 } else { i + 1 };
            if let Some(close_bracket) = s[label_start..].find(']') {
                let after_bracket = label_start + close_bracket + 1;
                if after_bracket < bytes.len() && bytes[after_bracket] == b'(' {
                    if let Some(close_paren) = s[after_bracket + 1..].find(')') {
                        out.push_str(&s[label_start..label_start + close_bracket]);
                        i = after_bracket + 1 + close_paren + 1;
                        continue;
                    }
                }
            }
        }
        // Inline HTML <...>
        if bytes[i] == b'<' {
            if let Some(close_gt) = s[i + 1..].find('>') {
                if close_gt > 0 {
                    let first = bytes[i + 1];
                    if first.is_ascii_alphabetic() || first == b'/' {
                        i = i + 1 + close_gt + 1;
                        continue;
                    }
                }
            }
        }
        // Paired double delimiters: **, __, ==, ~~
        if i + 1 < bytes.len()
            && ((bytes[i] == b'*' && bytes[i + 1] == b'*')
                || (bytes[i] == b'_' && bytes[i + 1] == b'_')
                || (bytes[i] == b'=' && bytes[i + 1] == b'=')
                || (bytes[i] == b'~' && bytes[i + 1] == b'~'))
        {
            i += 2;
            continue;
        }
        if bytes[i] == b'`' || bytes[i] == b'*' {
            i += 1;
            continue;
        }
        if bytes[i] == b'_' {
            let prev_word = i > 0 && bytes[i - 1].is_ascii_alphanumeric();
            let next_word = i + 1 < bytes.len() && bytes[i + 1].is_ascii_alphanumeric();
            if !(prev_word && next_word) {
                i += 1;
                continue;
            }
        }
        let ch = s[i..].chars().next().unwrap();
        out.push(ch);
        i += ch.len_utf8();
    }

    // Collapse whitespace runs into single spaces.
    let mut collapsed = String::with_capacity(out.len());
    for word in out.split_whitespace() {
        if !collapsed.is_empty() {
            collapsed.push(' ');
        }
        collapsed.push_str(word);
    }
    collapsed
}

fn truncate_utf8(s: &str, max_bytes: usize) -> String {
    if s.len() <= max_bytes {
        return s.to_string();
    }
    let mut end = max_bytes;
    while end > 0 && !s.is_char_boundary(end) {
        end -= 1;
    }
    s[..end].trim().to_string()
}

fn is_tag_char(ch: char) -> bool {
    if ch.is_ascii() {
        ch.is_ascii_alphanumeric() || ch == '_' || ch == '-' || ch == '/'
    } else {
        ch.is_alphanumeric() || ch == '_'
    }
}

fn filename_stem(rel_path: &str) -> String {
    let base = rel_path.rsplit('/').next().unwrap_or(rel_path);
    let path = Path::new(base);
    if let Some(ext) = path.extension().and_then(|e| e.to_str()) {
        if ext.eq_ignore_ascii_case("md") || ext.eq_ignore_ascii_case("markdown") {
            if let Some(stem) = path.file_stem().and_then(|s| s.to_str()) {
                return stem.to_string();
            }
        }
    }
    base.to_string()
}

pub fn count_words(s: &str) -> usize {
    let mut words = 0usize;
    let mut in_word = false;
    for ch in s.chars() {
        if is_cjk(ch) {
            words += 1;
            in_word = false;
        } else if ch.is_alphanumeric() {
            if !in_word {
                words += 1;
                in_word = true;
            }
        } else {
            in_word = false;
        }
    }
    words
}

fn is_cjk(ch: char) -> bool {
    let c = ch as u32;
    (0x4E00..=0x9FFF).contains(&c)
        || (0x3400..=0x4DBF).contains(&c)
        || (0xF900..=0xFAFF).contains(&c)
        || (0x3040..=0x30FF).contains(&c)
        || (0xAC00..=0xD7AF).contains(&c)
}
