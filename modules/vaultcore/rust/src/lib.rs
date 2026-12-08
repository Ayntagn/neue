//! High-performance zero-dependency Rust native module for MyGo (`modules/vaultcore`).
//!
//! Keeps scanned Markdown bodies off Go's GC heap and accelerates scanning,
//! full-text search, fuzzy path scoring, and ARM NEON float32 cosine Top-K.

mod mygo;
mod parser;
mod simd;

use mygo::*;
use parser::{parse_markdown, ParsedNote};
use std::collections::HashMap;
use std::fs;
use std::path::{Component, Path, PathBuf};
use std::sync::{Arc, RwLock};
use std::time::UNIX_EPOCH;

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
    fn open(&self, root_dir: String) -> Result<Arc<dyn Vault>, Error> {
        let root = PathBuf::from(&root_dir);
        let meta = fs::metadata(&root).map_err(|_| Error::from(VaultcoreError::InvalidRoot))?;
        if !meta.is_dir() {
            return Err(VaultcoreError::InvalidRoot.into());
        }
        Ok(Arc::new(NativeVault {
            root,
            state: RwLock::new(VaultState::default()),
        }))
    }

    fn top_k_cosine(
        &self,
        query: Vec<f32>,
        corpus: Buffer,
        dims: i32,
        k: i32,
    ) -> Result<Vec<VectorHit>, Error> {
        simd::top_k_cosine(&query, corpus.bytes(), dims, k)
    }
}

#[derive(Clone)]
struct FolderEntry {
    rel_path: String,
    name: String,
    lower_path: String,
    lower_name: String,
    note_count: i32,
    subfolder_count: i32,
}

#[derive(Default)]
struct VaultState {
    notes: Vec<ParsedNote>,
    by_path: HashMap<String, usize>,
    folders: Vec<FolderEntry>,
}

impl VaultState {
    fn rebuild_index(&mut self) {
        self.notes.sort_by(|a, b| a.meta.rel_path.cmp(&b.meta.rel_path));
        self.by_path.clear();
        self.by_path.reserve(self.notes.len());
        for (i, n) in self.notes.iter().enumerate() {
            self.by_path.insert(n.meta.rel_path.clone(), i);
        }
        self.rebuild_folders();
    }

    fn rebuild_folders(&mut self) {
        let mut note_counts: HashMap<String, i32> = HashMap::new();
        for n in &self.notes {
            let rel = n.meta.rel_path.as_str();
            let mut slash = rel.rfind('/');
            while let Some(pos) = slash {
                let dir = &rel[..pos];
                if dir.is_empty() {
                    break;
                }
                if let Some(c) = note_counts.get_mut(dir) {
                    *c += 1;
                } else {
                    note_counts.insert(dir.to_string(), 1);
                }
                slash = dir.rfind('/');
            }
        }

        let mut subfolder_counts: HashMap<String, i32> = HashMap::new();
        for dir in note_counts.keys() {
            let mut slash = dir.rfind('/');
            while let Some(pos) = slash {
                let anc = &dir[..pos];
                if anc.is_empty() {
                    break;
                }
                if let Some(c) = subfolder_counts.get_mut(anc) {
                    *c += 1;
                } else {
                    subfolder_counts.insert(anc.to_string(), 1);
                }
                slash = anc.rfind('/');
            }
        }

        let mut folders = Vec::with_capacity(note_counts.len());
        for (rel_path, note_count) in note_counts {
            let name = rel_path.rsplit('/').next().unwrap_or(&rel_path).to_string();
            let lower_path = rel_path.to_lowercase();
            let lower_name = name.to_lowercase();
            let subfolder_count = subfolder_counts.get(&rel_path).copied().unwrap_or(0);
            folders.push(FolderEntry {
                rel_path,
                name,
                lower_path,
                lower_name,
                note_count,
                subfolder_count,
            });
        }
        folders.sort_by(|a, b| a.rel_path.cmp(&b.rel_path));
        self.folders = folders;
    }
}

struct NativeVault {
    root: PathBuf,
    state: RwLock<VaultState>,
}

impl Vault for NativeVault {
    fn close(&self) -> Result<(), Error> {
        if let Ok(mut guard) = self.state.write() {
            guard.notes.clear();
            guard.notes.shrink_to_fit();
            guard.by_path.clear();
            guard.by_path.shrink_to_fit();
            guard.folders.clear();
            guard.folders.shrink_to_fit();
        }
        Ok(())
    }

    fn scan(&self) -> Result<Vec<NoteMeta>, Error> {
        let mut files: Vec<(String, PathBuf)> = Vec::new();
        collect_md_files(&self.root, &self.root, &mut files)?;

        let threads = std::thread::available_parallelism()
            .map(|p| p.get())
            .unwrap_or(1)
            .min(8);

        let mut parsed: Vec<ParsedNote> = if files.len() >= 64 && threads > 1 {
            let chunk_size = (files.len() + threads - 1) / threads;
            std::thread::scope(|s| {
                let mut handles = Vec::with_capacity(threads);
                for chunk in files.chunks(chunk_size) {
                    handles.push(s.spawn(move || {
                        let mut out = Vec::with_capacity(chunk.len());
                        for (rel, full) in chunk {
                            if let Ok(note) = read_and_parse(rel.clone(), full) {
                                out.push(note);
                            }
                        }
                        out
                    }));
                }
                let mut all = Vec::with_capacity(files.len());
                for h in handles {
                    if let Ok(mut part) = h.join() {
                        all.append(&mut part);
                    }
                }
                all
            })
        } else {
            let mut all = Vec::with_capacity(files.len());
            for (rel, full) in files {
                if let Ok(note) = read_and_parse(rel, &full) {
                    all.push(note);
                }
            }
            all
        };

        parsed.sort_by(|a, b| a.meta.rel_path.cmp(&b.meta.rel_path));
        let metas: Vec<NoteMeta> = parsed.iter().map(|n| n.meta.clone()).collect();

        let mut guard = self
            .state
            .write()
            .map_err(|_| Error::other("vault lock poisoned"))?;
        let state = &mut *guard;
        state.notes = parsed;
        state.by_path.clear();
        state.by_path.reserve(state.notes.len());
        for (i, n) in state.notes.iter().enumerate() {
            state.by_path.insert(n.meta.rel_path.clone(), i);
        }
        state.rebuild_folders();

        Ok(metas)
    }

    fn update_file(&self, rel_path: String) -> Result<NoteMeta, Error> {
        let clean_rel = sanitize_rel_path(&rel_path)?;
        let full = self.root.join(&clean_rel);
        let note = match read_and_parse(clean_rel.clone(), &full) {
            Ok(n) => n,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                return Err(VaultcoreError::NotFound.into());
            }
            Err(e) => return Err(Error::other(e.to_string())),
        };
        let meta = note.meta.clone();

        let mut guard = self
            .state
            .write()
            .map_err(|_| Error::other("vault lock poisoned"))?;
        if let Some(&idx) = guard.by_path.get(&clean_rel) {
            guard.notes[idx] = note;
        } else {
            guard.notes.push(note);
            guard.rebuild_index();
        }
        Ok(meta)
    }

    fn remove_file(&self, rel_path: String) -> Result<(), Error> {
        let clean_rel = sanitize_rel_path(&rel_path)?;
        let mut guard = self
            .state
            .write()
            .map_err(|_| Error::other("vault lock poisoned"))?;
        if let Some(idx) = guard.by_path.remove(&clean_rel) {
            guard.notes.remove(idx);
            guard.rebuild_index();
        }
        Ok(())
    }

    fn search(&self, query: String, limit: i64) -> Result<Vec<SearchHit>, Error> {
        let q = query.trim();
        if q.is_empty() || limit <= 0 {
            return Ok(Vec::new());
        }
        let lower_q = q.to_lowercase();
        let needle = lower_q.as_bytes();
        let limit_usize = limit as usize;

        let guard = self
            .state
            .read()
            .map_err(|_| Error::other("vault lock poisoned"))?;
        let notes = &guard.notes;
        if notes.is_empty() {
            return Ok(Vec::new());
        }

        let threads = std::thread::available_parallelism()
            .map(|p| p.get())
            .unwrap_or(1)
            .min(8);

        let mut hits: Vec<SearchHit> = if notes.len() >= 256 && threads > 1 {
            let chunk_size = (notes.len() + threads - 1) / threads;
            std::thread::scope(|s| {
                let mut handles = Vec::with_capacity(threads);
                for chunk in notes.chunks(chunk_size) {
                    handles.push(s.spawn(move || {
                        let mut local = Vec::new();
                        for note in chunk {
                            if let Some(hit) = score_search_note(note, needle) {
                                local.push(hit);
                            }
                        }
                        local
                    }));
                }
                let mut all = Vec::new();
                for h in handles {
                    if let Ok(mut part) = h.join() {
                        all.append(&mut part);
                    }
                }
                all
            })
        } else {
            let mut all = Vec::new();
            for note in notes {
                if let Some(hit) = score_search_note(note, needle) {
                    all.push(hit);
                }
            }
            all
        };

        hits.sort_by(|a, b| b.score.cmp(&a.score).then_with(|| a.rel_path.cmp(&b.rel_path)));
        hits.truncate(limit_usize);
        Ok(hits)
    }

    fn fuzzy_paths(&self, query: String, limit: i64) -> Result<Vec<FuzzyHit>, Error> {
        if limit <= 0 {
            return Ok(Vec::new());
        }
        let limit_usize = limit as usize;
        let q = query.trim();

        let guard = self
            .state
            .read()
            .map_err(|_| Error::other("vault lock poisoned"))?;
        let notes = &guard.notes;

        if q.is_empty() {
            let mut hits = Vec::with_capacity(limit_usize.min(notes.len()));
            for note in notes.iter().take(limit_usize) {
                hits.push(FuzzyHit {
                    rel_path: note.meta.rel_path.clone(),
                    title: note.meta.title.clone(),
                    score: 0,
                });
            }
            return Ok(hits);
        }

        let q_lower = q.to_lowercase();
        let q_chars: Vec<char> = q_lower.chars().collect();
        let mut hits: Vec<FuzzyHit> = Vec::new();

        for note in notes {
            let path_score = fuzzy_score(&q_chars, &note.lower_path);
            let title_score = fuzzy_score(&q_chars, &note.lower_title).map(|s| s + 10);
            let best = match (path_score, title_score) {
                (Some(p), Some(t)) => Some(p.max(t)),
                (Some(p), None) => Some(p),
                (None, Some(t)) => Some(t),
                (None, None) => None,
            };
            if let Some(score) = best {
                hits.push(FuzzyHit {
                    rel_path: note.meta.rel_path.clone(),
                    title: note.meta.title.clone(),
                    score,
                });
            }
        }

        hits.sort_by(|a, b| b.score.cmp(&a.score).then_with(|| a.rel_path.cmp(&b.rel_path)));
        hits.truncate(limit_usize);
        Ok(hits)
    }

    fn search_folders(&self, query: String, limit: i64) -> Result<Vec<FolderHit>, Error> {
        if limit <= 0 {
            return Ok(Vec::new());
        }
        let limit_usize = limit as usize;
        let q = query.trim();

        let guard = self
            .state
            .read()
            .map_err(|_| Error::other("vault lock poisoned"))?;
        let folders = &guard.folders;
        if folders.is_empty() {
            return Ok(Vec::new());
        }

        if q.is_empty() {
            let mut hits: Vec<FolderHit> = folders
                .iter()
                .map(|f| FolderHit {
                    rel_path: f.rel_path.clone(),
                    name: f.name.clone(),
                    note_count: f.note_count,
                    subfolder_count: f.subfolder_count,
                    score: 0,
                })
                .collect();
            hits.sort_by(|a, b| {
                b.note_count
                    .cmp(&a.note_count)
                    .then_with(|| a.rel_path.cmp(&b.rel_path))
            });
            hits.truncate(limit_usize);
            return Ok(hits);
        }

        let q_lower = q.to_lowercase();
        let q_chars: Vec<char> = q_lower.chars().collect();
        let q_segs: Vec<&str> = q_lower.split('/').filter(|s| !s.is_empty()).collect();

        let mut hits: Vec<FolderHit> = Vec::new();
        for f in folders {
            if let Some(score) = score_folder(f, &q_lower, &q_chars, &q_segs) {
                hits.push(FolderHit {
                    rel_path: f.rel_path.clone(),
                    name: f.name.clone(),
                    note_count: f.note_count,
                    subfolder_count: f.subfolder_count,
                    score,
                });
            }
        }

        hits.sort_by(|a, b| {
            b.score
                .cmp(&a.score)
                .then_with(|| b.note_count.cmp(&a.note_count))
                .then_with(|| a.rel_path.cmp(&b.rel_path))
        });
        hits.truncate(limit_usize);
        Ok(hits)
    }

    fn top_k_cosine(
        &self,
        query: Vec<f32>,
        corpus: Buffer,
        dims: i32,
        k: i32,
    ) -> Result<Vec<VectorHit>, Error> {
        simd::top_k_cosine(&query, corpus.bytes(), dims, k)
    }
}

fn is_markdown_path(path: &Path) -> bool {
    path.extension()
        .and_then(|e| e.to_str())
        .map(|ext| ext.eq_ignore_ascii_case("md") || ext.eq_ignore_ascii_case("markdown"))
        .unwrap_or(false)
}

fn is_ignored_dir_name(name: &str) -> bool {
    name.starts_with('.') || name == "node_modules"
}

fn is_ignored_file_name(name: &str) -> bool {
    name.starts_with('.') || name.starts_with(".tmp-") || name.ends_with('~')
}

fn collect_md_files(root: &Path, dir: &Path, out: &mut Vec<(String, PathBuf)>) -> Result<(), Error> {
    let entries = fs::read_dir(dir).map_err(|e| Error::other(e.to_string()))?;
    for entry in entries.flatten() {
        let name = entry.file_name();
        let name_str = name.to_string_lossy();
        let ft = match entry.file_type() {
            Ok(ft) => ft,
            Err(_) => continue,
        };
        let path = entry.path();
        if ft.is_dir() {
            if is_ignored_dir_name(&name_str) {
                continue;
            }
            let _ = collect_md_files(root, &path, out);
        } else {
            if is_ignored_file_name(&name_str) {
                continue;
            }
            let is_regular_file = ft.is_file()
                || (ft.is_symlink() && fs::metadata(&path).map(|m| m.is_file()).unwrap_or(false));
            if is_regular_file && is_markdown_path(&path) {
                if let Ok(rel) = path.strip_prefix(root) {
                    let rel_str = rel
                        .to_string_lossy()
                        .replace(std::path::MAIN_SEPARATOR, "/");
                    out.push((rel_str, path));
                }
            }
        }
    }
    Ok(())
}

fn read_and_parse(rel_path: String, full_path: &Path) -> std::io::Result<ParsedNote> {
    let meta = fs::metadata(full_path)?;
    let mod_time_ms = meta
        .modified()
        .ok()
        .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0);
    let raw = fs::read(full_path)?;
    Ok(parse_markdown(rel_path, mod_time_ms, &raw))
}

fn sanitize_rel_path(rel_path: &str) -> Result<String, Error> {
    let normalized = rel_path.replace('\\', "/");
    let trimmed = normalized.trim_start_matches("./");
    if trimmed.is_empty() || trimmed.starts_with('/') {
        return Err(VaultcoreError::InvalidPath.into());
    }
    let p = Path::new(trimmed);
    for c in p.components() {
        match c {
            Component::Normal(_) => {}
            _ => return Err(VaultcoreError::InvalidPath.into()),
        }
    }
    Ok(trimmed.to_string())
}

fn score_search_note(note: &ParsedNote, needle: &[u8]) -> Option<SearchHit> {
    let title_match = simd::find_bytes(note.lower_title.as_bytes(), needle).is_some();
    let path_match = simd::find_bytes(note.lower_path.as_bytes(), needle).is_some();

    let body_bytes = note.lower_body.as_bytes();
    let first_body_off = simd::find_bytes(body_bytes, needle);

    if !title_match && !path_match && first_body_off.is_none() {
        return None;
    }

    let mut score: i64 = 0;
    if title_match {
        score += 200;
    }
    if path_match {
        score += 100;
    }

    let (line, byte_offset, snippet) = if let Some(first_off) = first_body_off {
        let mut count = 1i64;
        let mut pos = first_off + needle.len();
        while count < 50 && pos < body_bytes.len() {
            if let Some(rel) = simd::find_bytes(&body_bytes[pos..], needle) {
                count += 1;
                pos += rel + needle.len();
            } else {
                break;
            }
        }
        score += count * 10;
        if first_off < 256 {
            score += 50;
        }
        let line_no = 1 + body_bytes[..first_off].iter().filter(|&&b| b == b'\n').count() as i64;
        let snip = extract_snippet(&note.body, first_off, needle.len());
        (line_no, first_off as i64, snip)
    } else {
        let snip = extract_snippet(&note.body, 0, 0);
        (1, 0, snip)
    };

    Some(SearchHit {
        rel_path: note.meta.rel_path.clone(),
        title: note.meta.title.clone(),
        score,
        line,
        byte_offset,
        snippet,
    })
}

fn extract_snippet(body: &str, match_byte_off: usize, match_len: usize) -> String {
    if body.is_empty() {
        return String::new();
    }
    // Clamp match_byte_off to body length and valid UTF-8 char boundary.
    let mut center = match_byte_off.min(body.len());
    while center > 0 && !body.is_char_boundary(center) {
        center -= 1;
    }
    let mut start = center.saturating_sub(40);
    while start > 0 && !body.is_char_boundary(start) {
        start -= 1;
    }
    let mut end = (center + match_len + 80).min(body.len());
    while end < body.len() && !body.is_char_boundary(end) {
        end += 1;
    }

    let slice = &body[start..end];
    let mut out = String::with_capacity(slice.len());
    let mut prev_space = false;
    for ch in slice.chars() {
        if ch == '\n' || ch == '\r' || ch == '\t' || ch == ' ' {
            if !prev_space && !out.is_empty() {
                out.push(' ');
                prev_space = true;
            }
        } else {
            out.push(ch);
            prev_space = false;
        }
    }
    out.trim().to_string()
}

fn fuzzy_score(query: &[char], target: &str) -> Option<i64> {
    if query.is_empty() {
        return Some(0);
    }
    let mut qi = 0usize;
    let mut score: i64 = 0;
    let mut prev_match_idx: Option<usize> = None;
    let mut first_match_idx: Option<usize> = None;
    let mut prev_ch: Option<char> = None;
    let mut target_len = 0usize;

    for (idx, ch) in target.chars().enumerate() {
        target_len = idx + 1;
        if qi < query.len() && ch == query[qi] {
            score += 10;
            if first_match_idx.is_none() {
                first_match_idx = Some(idx);
                if idx == 0 {
                    score += 25;
                }
            }
            if let Some(pm) = prev_match_idx {
                if idx == pm + 1 {
                    score += 15;
                }
            }
            if idx == 0 || matches!(prev_ch, Some('/' | '-' | '_' | ' ' | '.')) {
                score += 20;
            }
            prev_match_idx = Some(idx);
            qi += 1;
        }
        prev_ch = Some(ch);
    }

    if qi != query.len() {
        return None;
    }
    if target_len == query.len() {
        score += 100;
    }
    score -= target_len as i64;
    Some(score)
}

fn update_best(best: &mut Option<i64>, s: i64) {
    *best = Some(match *best {
        Some(prev) => prev.max(s),
        None => s,
    });
}

fn score_folder(f: &FolderEntry, q_lower: &str, q_chars: &[char], q_segs: &[&str]) -> Option<i64> {
    let mut best: Option<i64> = None;

    // 1. Folder name matches (highest priority: exact > prefix > substring).
    if f.lower_name == q_lower {
        update_best(&mut best, 1000);
    } else if f.lower_name.starts_with(q_lower) {
        let extra = f.lower_name.len().saturating_sub(q_lower.len()) as i64;
        update_best(&mut best, 850 - extra.min(100));
    } else if let Some(pos) = f.lower_name.find(q_lower) {
        let penalty = (pos + f.lower_name.len()) as i64;
        update_best(&mut best, 600 - penalty.min(100));
    }

    // 2. Full path matches (exact > all-exact segment > prefix > substring).
    if f.lower_path == q_lower {
        update_best(&mut best, 950);
    } else if f.lower_path.starts_with(q_lower) {
        let extra = f.lower_path.len().saturating_sub(q_lower.len()) as i64;
        update_best(&mut best, 720 - extra.min(100));
    } else if let Some(pos) = f.lower_path.find(q_lower) {
        let penalty = (pos + f.lower_path.len()) as i64;
        update_best(&mut best, 420 - penalty.min(100));
    }

    if q_segs.len() >= 2 {
        let p_segs: Vec<&str> = f.lower_path.split('/').collect();
        if let Some(seg_score) = score_path_segments(q_segs, &p_segs) {
            update_best(&mut best, seg_score);
        }
    }

    // 3. Fuzzy fallback on folder name then full path.
    if best.is_none() {
        if let Some(fs) = fuzzy_score(q_chars, &f.lower_name) {
            update_best(&mut best, (200 + fs).max(20));
        }
        if let Some(fs) = fuzzy_score(q_chars, &f.lower_path) {
            update_best(&mut best, (140 + fs).max(10));
        }
    }

    best
}

fn score_path_segments(q_segs: &[&str], p_segs: &[&str]) -> Option<i64> {
    if q_segs.is_empty() || p_segs.len() < q_segs.len() {
        return None;
    }
    let mut pi = 0usize;
    let mut score: i64 = 560;
    let mut matched_last_exact = false;
    let mut matched_last = false;

    for (qi, &qseg) in q_segs.iter().enumerate() {
        let mut found = false;
        while pi < p_segs.len() {
            let pseg = p_segs[pi];
            pi += 1;
            if pseg == qseg {
                score += 80;
                found = true;
                if qi + 1 == q_segs.len() && pi == p_segs.len() {
                    matched_last = true;
                    matched_last_exact = true;
                }
                break;
            } else if pseg.starts_with(qseg) {
                score += 40;
                found = true;
                if qi + 1 == q_segs.len() && pi == p_segs.len() {
                    matched_last = true;
                }
                break;
            } else if pseg.contains(qseg) {
                score += 20;
                found = true;
                if qi + 1 == q_segs.len() && pi == p_segs.len() {
                    matched_last = true;
                }
                break;
            }
        }
        if !found {
            return None;
        }
    }
    if matched_last_exact {
        score += 100;
    } else if matched_last {
        score += 40;
    }
    score -= (p_segs.len() as i64 - q_segs.len() as i64) * 5;
    Some(score)
}
