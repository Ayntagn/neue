use crate::mygo::NoteMeta;
use std::collections::HashSet;
use std::path::Path;

pub struct ParsedNote {
    pub meta: NoteMeta,
    pub body: String,
    pub lower_body: String,
    pub lower_title: String,
    pub lower_path: String,
}

pub fn parse_markdown(rel_path: String, mod_time_ms: i64, raw: &[u8]) -> ParsedNote {
    let size = raw.len() as i64;
    let text = String::from_utf8_lossy(raw);
    let content = text.strip_prefix('\u{FEFF}').unwrap_or(&text);

    let (frontmatter_str, body_str) = split_frontmatter(content);
    let frontmatter = frontmatter_str.map(|s| s.as_bytes().to_vec()).unwrap_or_default();

    let mut fm_title = String::new();
    let mut tags: Vec<String> = Vec::new();
    let mut seen_tags: HashSet<String> = HashSet::new();

    if let Some(fm) = frontmatter_str {
        parse_frontmatter_fields(fm, &mut fm_title, &mut tags, &mut seen_tags);
    }

    let mut wikilinks: Vec<String> = Vec::new();
    let mut seen_links: HashSet<String> = HashSet::new();
    let mut headings: Vec<String> = Vec::new();
    let mut first_h1 = String::new();

    let mut in_fence = false;
    let mut fence_char: u8 = 0;
    let mut fence_len: usize = 0;

    for raw_line in body_str.split('\n') {
        let line = raw_line.strip_suffix('\r').unwrap_or(raw_line);
        let trimmed_start = line.trim_start_matches([' ', '\t']);

        if let Some((fc, fl)) = detect_fence(trimmed_start) {
            if !in_fence {
                in_fence = true;
                fence_char = fc;
                fence_len = fl;
                continue;
            } else if fc == fence_char && fl >= fence_len && trimmed_start[fl..].trim().is_empty() {
                in_fence = false;
                continue;
            }
        }
        if in_fence {
            continue;
        }

        if let Some((level, htext)) = parse_heading(trimmed_start) {
            if level == 1 && first_h1.is_empty() {
                first_h1 = htext.clone();
            }
            headings.push(htext);
        }

        scan_inline_tokens(line, &mut tags, &mut seen_tags, &mut wikilinks, &mut seen_links);
    }

    let title = if !fm_title.is_empty() {
        fm_title
    } else if !first_h1.is_empty() {
        first_h1
    } else {
        filename_stem(&rel_path)
    };

    let word_count = count_words(body_str) as i64;
    let body = body_str.to_string();
    let lower_body = body_str.to_lowercase();
    let lower_title = title.to_lowercase();
    let lower_path = rel_path.to_lowercase();

    let meta = NoteMeta {
        rel_path,
        title,
        mod_time_ms,
        size,
        frontmatter,
        tags,
        wikilinks,
        headings,
        word_count,
    };

    ParsedNote {
        meta,
        body,
        lower_body,
        lower_title,
        lower_path,
    }
}

fn split_frontmatter(content: &str) -> (Option<&str>, &str) {
    let rest = if let Some(r) = content.strip_prefix("---\r\n") {
        r
    } else if let Some(r) = content.strip_prefix("---\n") {
        r
    } else {
        return (None, content);
    };

    let bytes = rest.as_bytes();
    let mut pos = 0usize;
    while pos <= bytes.len() {
        let line_end = match bytes[pos..].iter().position(|&b| b == b'\n') {
            Some(off) => pos + off,
            None => bytes.len(),
        };
        let line_raw = &rest[pos..line_end];
        let line = line_raw.strip_suffix('\r').unwrap_or(line_raw).trim_end_matches([' ', '\t']);
        if line == "---" || line == "..." {
            let fm = &rest[..pos];
            let fm_trimmed = fm.strip_suffix("\r\n").or_else(|| fm.strip_suffix('\n')).unwrap_or(fm);
            let body_start = if line_end < bytes.len() { line_end + 1 } else { bytes.len() };
            return (Some(fm_trimmed), &rest[body_start..]);
        }
        if line_end == bytes.len() {
            break;
        }
        pos = line_end + 1;
    }
    (None, content)
}

fn parse_frontmatter_fields(
    fm: &str,
    title: &mut String,
    tags: &mut Vec<String>,
    seen_tags: &mut HashSet<String>,
) {
    let mut in_tags_list = false;
    for raw_line in fm.split('\n') {
        let line = raw_line.strip_suffix('\r').unwrap_or(raw_line);
        let trimmed = line.trim();
        if trimmed.is_empty() || trimmed.starts_with('#') {
            continue;
        }
        if in_tags_list {
            if let Some(item) = trimmed.strip_prefix('-') {
                if item.is_empty() || item.starts_with(' ') || item.starts_with('\t') {
                    let clean = clean_yaml_tag(item);
                    if !clean.is_empty() && seen_tags.insert(clean.clone()) {
                        tags.push(clean);
                    }
                    continue;
                }
            }
            if !line.starts_with(' ') && !line.starts_with('\t') {
                in_tags_list = false;
            }
        }

        if let Some((key, val)) = line.split_once(':') {
            let k = key.trim();
            let v = val.trim();
            if k.eq_ignore_ascii_case("title") && title.is_empty() {
                *title = unquote_yaml(v).to_string();
            } else if k.eq_ignore_ascii_case("tags") || k.eq_ignore_ascii_case("tag") {
                if v.is_empty() {
                    in_tags_list = true;
                } else if v.starts_with('[') && v.ends_with(']') {
                    for part in v[1..v.len() - 1].split(',') {
                        let clean = clean_yaml_tag(part);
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
            }
        }
    }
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

fn scan_inline_tokens(
    line: &str,
    tags: &mut Vec<String>,
    seen_tags: &mut HashSet<String>,
    wikilinks: &mut Vec<String>,
    seen_links: &mut HashSet<String>,
) {
    let bytes = line.as_bytes();
    let n = bytes.len();
    let mut i = 0usize;
    let mut in_code = false;

    while i < n {
        let b = bytes[i];
        if b == b'`' {
            in_code = !in_code;
            i += 1;
            continue;
        }
        if in_code {
            i += 1;
            continue;
        }

        // Wikilink [[target]] or [[target|alias]]
        if b == b'[' && i + 1 < n && bytes[i + 1] == b'[' {
            if let Some(rel_end) = find_double_bracket_close(&bytes[i + 2..]) {
                let inner = &line[i + 2..i + 2 + rel_end];
                let raw_target = match inner.split_once('|') {
                    Some((t, _)) => t.trim(),
                    None => inner.trim(),
                };
                if !raw_target.is_empty() && seen_links.insert(raw_target.to_string()) {
                    wikilinks.push(raw_target.to_string());
                }
                i = i + 2 + rel_end + 2;
                continue;
            }
        }

        // Tag #foo/bar
        if b == b'#' {
            let valid_prev = i == 0 || matches!(bytes[i - 1], b' ' | b'\t' | b'(' | b'[' | b',' | b';' | b':');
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
