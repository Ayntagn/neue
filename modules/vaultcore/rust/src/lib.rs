//! High-performance zero-dependency Rust native module for MyGo (`modules/vaultcore`).
//!
//! Keeps scanned Markdown bodies off Go's GC heap and accelerates scanning,
//! full-text search, fuzzy path scoring, and ARM NEON float32 cosine Top-K.

mod index;
mod mygo;
mod parser;
mod simd;

use index::{fold_doc_ngrams, InvertedIndex, PostingBuilder};
use mygo::*;
use parser::{
    extract_ngrams_into, fold_search_lowercase, non_ascii_bloom_bit, parse_markdown_full,
    parse_markdown_slim, split_frontmatter, CompactNote, RawCompactNote, StrSpan,
};
use std::collections::{HashMap, HashSet};
use std::fs;
use std::io::Read;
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

struct FolderEntry {
    rel_path: Box<str>,
    name: Box<str>,
    lower_path: Box<str>,
    lower_name: Box<str>,
    note_count: i32,
    subfolder_count: i32,
}

#[derive(Default)]
struct VaultState {
    /// Single contiguous UTF-8 string arena holding all `CompactNote` paths,
    /// titles, and (only when differing from original) lowercased forms.
    str_arena: String,
    notes: Vec<CompactNote>,
    /// Live doc IDs kept sorted by `rel_path` ascending (4 bytes/note, zero
    /// cloned path strings, O(log N) lookup and O(limit) empty-query fuzzy).
    by_path: Vec<u32>,
    folders: Vec<FolderEntry>,
    index: InvertedIndex,
    /// Vault-wide set of folded non-ASCII Unicode scalars present in any note's
    /// body, enabling O(1) zero-disk-read rejection for missing 1-char CJK/emoji queries.
    non_ascii_chars: HashSet<u32>,
    dead_count: usize,
}

#[inline]
fn is_already_folded_lower(s: &str) -> bool {
    s.bytes().all(|b| b < 0x80 && !b.is_ascii_uppercase())
}

#[inline]
fn push_arena_str(arena: &mut String, s: &str) -> StrSpan {
    let off = arena.len() as u32;
    arena.push_str(s);
    StrSpan {
        off,
        len: s.len() as u32,
    }
}

#[inline]
fn push_arena_str_and_lower(arena: &mut String, s: &str) -> (StrSpan, StrSpan) {
    let orig = push_arena_str(arena, s);
    if is_already_folded_lower(s) {
        return (orig, orig);
    }
    let lower = fold_search_lowercase(s);
    if lower == s {
        (orig, orig)
    } else {
        let low_span = push_arena_str(arena, &lower);
        (orig, low_span)
    }
}

fn intern_compact_note(arena: &mut String, raw: &RawCompactNote) -> CompactNote {
    let (rel_path, lower_path) = push_arena_str_and_lower(arena, &raw.rel_path);
    let (title, lower_title) = push_arena_str_and_lower(arena, &raw.title);
    CompactNote {
        rel_path,
        lower_path,
        title,
        lower_title,
        mod_time_ms: raw.mod_time_ms,
        size: raw.size,
        content_hash: raw.content_hash,
        non_ascii_bloom: raw.non_ascii_bloom,
        word_count: raw.word_count,
        deleted: false,
    }
}

impl VaultState {
    #[inline]
    fn str_of(&self, span: StrSpan) -> &str {
        let start = span.off as usize;
        let end = start + span.len as usize;
        &self.str_arena[start..end]
    }

    #[inline]
    fn find_by_path(&self, rel: &str) -> Result<usize, usize> {
        self.by_path
            .binary_search_by(|&doc_id| self.str_of(self.notes[doc_id as usize].rel_path).cmp(rel))
    }

    fn rebuild_folders(&mut self) {
        let mut note_counts: HashMap<String, i32> = HashMap::new();
        for &doc_id in &self.by_path {
            let n = &self.notes[doc_id as usize];
            if n.deleted {
                continue;
            }
            let rel = self.str_of(n.rel_path);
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
            let lower_path = fold_search_lowercase(&rel_path).into_boxed_str();
            let lower_name = fold_search_lowercase(&name).into_boxed_str();
            let subfolder_count = subfolder_counts.get(&rel_path).copied().unwrap_or(0);
            folders.push(FolderEntry {
                rel_path: rel_path.into_boxed_str(),
                name: name.into_boxed_str(),
                lower_path,
                lower_name,
                note_count,
                subfolder_count,
            });
        }
        folders.sort_by(|a, b| a.rel_path.cmp(&b.rel_path));
        folders.shrink_to_fit();
        self.folders = folders;
    }

    fn replace_corpus(
        &mut self,
        mut str_arena: String,
        mut notes: Vec<CompactNote>,
        builders: HashMap<u32, PostingBuilder>,
        mut non_ascii_chars: HashSet<u32>,
    ) {
        str_arena.shrink_to_fit();
        notes.shrink_to_fit();
        non_ascii_chars.shrink_to_fit();
        let doc_count = notes.len() as u32;
        let mut by_path: Vec<u32> = (0..doc_count).collect();
        // `files` were sorted by rel_path before batching; verify and sort only if needed.
        let is_sorted = by_path.windows(2).all(|w| {
            let a = &str_arena[notes[w[0] as usize].rel_path.off as usize
                ..(notes[w[0] as usize].rel_path.off + notes[w[0] as usize].rel_path.len) as usize];
            let b = &str_arena[notes[w[1] as usize].rel_path.off as usize
                ..(notes[w[1] as usize].rel_path.off + notes[w[1] as usize].rel_path.len) as usize];
            a <= b
        });
        if !is_sorted {
            by_path.sort_unstable_by(|&a, &b| {
                let sa = &str_arena[notes[a as usize].rel_path.off as usize
                    ..(notes[a as usize].rel_path.off + notes[a as usize].rel_path.len) as usize];
                let sb = &str_arena[notes[b as usize].rel_path.off as usize
                    ..(notes[b as usize].rel_path.off + notes[b as usize].rel_path.len) as usize];
                sa.cmp(sb)
            });
        }
        by_path.shrink_to_fit();

        self.str_arena = str_arena;
        self.notes = notes;
        self.by_path = by_path;
        self.index = InvertedIndex::from_builders(doc_count, builders);
        self.non_ascii_chars = non_ascii_chars;
        self.dead_count = 0;
        self.rebuild_folders();
    }

    fn compact(&mut self) {
        let old_arena = std::mem::take(&mut self.str_arena);
        let old_notes = std::mem::take(&mut self.notes);
        let old_by_path = std::mem::take(&mut self.by_path);

        let live_cap = old_by_path.len();
        let mut old_to_new = vec![u32::MAX; old_notes.len()];
        let mut new_notes = Vec::with_capacity(live_cap);
        let mut new_arena = String::with_capacity(old_arena.len().min(live_cap.saturating_mul(160)));

        let copy_span = |dst: &mut String, span: StrSpan| -> StrSpan {
            let start = span.off as usize;
            let s = &old_arena[start..start + span.len as usize];
            push_arena_str(dst, s)
        };

        for (old_idx, note) in old_notes.into_iter().enumerate() {
            if note.deleted {
                continue;
            }
            let new_id = new_notes.len() as u32;
            old_to_new[old_idx] = new_id;

            let rel_path = copy_span(&mut new_arena, note.rel_path);
            let lower_path = if note.lower_path == note.rel_path {
                rel_path
            } else {
                copy_span(&mut new_arena, note.lower_path)
            };
            let title = copy_span(&mut new_arena, note.title);
            let lower_title = if note.lower_title == note.title {
                title
            } else {
                copy_span(&mut new_arena, note.lower_title)
            };

            new_notes.push(CompactNote {
                rel_path,
                lower_path,
                title,
                lower_title,
                mod_time_ms: note.mod_time_ms,
                size: note.size,
                content_hash: note.content_hash,
                non_ascii_bloom: note.non_ascii_bloom,
                word_count: note.word_count,
                deleted: false,
            });
        }
        new_arena.shrink_to_fit();
        new_notes.shrink_to_fit();

        let mut new_by_path = Vec::with_capacity(new_notes.len());
        for old_id in old_by_path {
            if let Some(&new_id) = old_to_new.get(old_id as usize) {
                if new_id != u32::MAX {
                    new_by_path.push(new_id);
                }
            }
        }
        new_by_path.shrink_to_fit();

        let live_count = new_notes.len() as u32;
        self.str_arena = new_arena;
        self.notes = new_notes;
        self.by_path = new_by_path;
        self.index.compact(&old_to_new, live_count);
        self.dead_count = 0;
    }

    fn maybe_compact(&mut self) -> bool {
        let live_count = self.by_path.len();
        let dead_threshold = (live_count / 4).max(256);
        if self.dead_count >= dead_threshold || self.index.delta_entries() >= 50_000 {
            self.compact();
            true
        } else {
            false
        }
    }
}

struct NativeVault {
    root: PathBuf,
    state: RwLock<VaultState>,
}

struct SearchCandidate {
    rel_path: String,
    title: String,
    mscore: i64,
    title_match: bool,
    path_match: bool,
}

impl NativeVault {
    fn scan_with<M, F>(&self, parse_fn: F) -> Result<Vec<M>, Error>
    where
        M: Send,
        F: Fn(String, i64, &[u8], &mut Vec<u32>, &mut Vec<u32>) -> (M, RawCompactNote) + Sync,
    {
        let mut files: Vec<(String, PathBuf)> = Vec::new();
        collect_md_files(&self.root, &self.root, &mut files)?;
        files.sort_by(|a, b| a.0.cmp(&b.0));

        let threads = std::thread::available_parallelism()
            .map(|p| p.get())
            .unwrap_or(1)
            .min(8);

        let mut metas: Vec<M> = Vec::with_capacity(files.len());
        let mut notes: Vec<CompactNote> = Vec::with_capacity(files.len());
        let mut str_arena = String::with_capacity(files.len().saturating_mul(96));
        let mut builders: HashMap<u32, PostingBuilder> = HashMap::new();
        let mut non_ascii_chars: HashSet<u32> = HashSet::new();

        // Process in batches of 2048 files so per-file uncompressed n-gram vectors
        // are folded into delta-varint postings and dropped promptly (low peak RAM).
        const BATCH_SIZE: usize = 2048;
        for batch in files.chunks(BATCH_SIZE) {
            let batch_results: Vec<(M, RawCompactNote, Box<[u32]>, Box<[u32]>)> =
                if batch.len() >= 64 && threads > 1 {
                    let chunk_size = (batch.len() + threads - 1) / threads;
                    std::thread::scope(|s| {
                        let mut handles = Vec::with_capacity(threads);
                        for chunk in batch.chunks(chunk_size) {
                            let pf = &parse_fn;
                            handles.push(s.spawn(move || {
                                let mut out = Vec::with_capacity(chunk.len());
                                let mut ngram_buf = Vec::with_capacity(1024);
                                let mut non_ascii_buf = Vec::with_capacity(64);
                                for (rel, full) in chunk {
                                    if let Ok((meta, compact)) = read_and_parse_with(
                                        rel.clone(),
                                        full,
                                        pf,
                                        &mut ngram_buf,
                                        &mut non_ascii_buf,
                                    ) {
                                        out.push((
                                            meta,
                                            compact,
                                            ngram_buf.as_slice().into(),
                                            non_ascii_buf.as_slice().into(),
                                        ));
                                    }
                                }
                                out
                            }));
                        }
                        let mut all = Vec::with_capacity(batch.len());
                        for h in handles {
                            if let Ok(mut part) = h.join() {
                                all.append(&mut part);
                            }
                        }
                        all
                    })
                } else {
                    let mut all = Vec::with_capacity(batch.len());
                    let mut ngram_buf = Vec::with_capacity(1024);
                    let mut non_ascii_buf = Vec::with_capacity(64);
                    for (rel, full) in batch {
                        if let Ok((meta, compact)) = read_and_parse_with(
                            rel.clone(),
                            full,
                            &parse_fn,
                            &mut ngram_buf,
                            &mut non_ascii_buf,
                        ) {
                            all.push((
                                meta,
                                compact,
                                ngram_buf.as_slice().into(),
                                non_ascii_buf.as_slice().into(),
                            ));
                        }
                    }
                    all
                };

            for (meta, raw_compact, keys, note_non_ascii) in batch_results {
                let doc_id = notes.len() as u32;
                fold_doc_ngrams(&mut builders, doc_id, &keys);
                for &ch in note_non_ascii.iter() {
                    non_ascii_chars.insert(ch);
                }
                let compact = intern_compact_note(&mut str_arena, &raw_compact);
                metas.push(meta);
                notes.push(compact);
            }
        }

        {
            let mut guard = self
                .state
                .write()
                .map_err(|_| Error::other("vault lock poisoned"))?;
            guard.replace_corpus(str_arena, notes, builders, non_ascii_chars);
        }
        release_os_memory();
        Ok(metas)
    }
}

#[cfg(target_os = "macos")]
#[inline]
fn release_os_memory() {
    extern "C" {
        fn malloc_zone_pressure_relief(zone: *mut std::ffi::c_void, goal: usize) -> usize;
    }
    unsafe {
        malloc_zone_pressure_relief(std::ptr::null_mut(), 0);
    }
}

#[cfg(not(target_os = "macos"))]
#[inline]
fn release_os_memory() {}

impl Vault for NativeVault {
    fn close(&self) -> Result<(), Error> {
        if let Ok(mut guard) = self.state.write() {
            guard.str_arena.clear();
            guard.str_arena.shrink_to_fit();
            guard.notes.clear();
            guard.notes.shrink_to_fit();
            guard.by_path.clear();
            guard.by_path.shrink_to_fit();
            guard.folders.clear();
            guard.folders.shrink_to_fit();
            guard.index.clear_and_shrink();
            guard.non_ascii_chars.clear();
            guard.non_ascii_chars.shrink_to_fit();
            guard.dead_count = 0;
        }
        release_os_memory();
        Ok(())
    }

    fn scan(&self) -> Result<Vec<NoteMeta>, Error> {
        self.scan_with(parse_markdown_full)
    }

    fn scan_slim(&self) -> Result<Vec<SlimNoteMeta>, Error> {
        self.scan_with(parse_markdown_slim)
    }

    fn update_file(&self, rel_path: String) -> Result<NoteMeta, Error> {
        let clean_rel = sanitize_rel_path(&rel_path)?;
        let full = self.root.join(&clean_rel);
        let mut ngram_buf = Vec::with_capacity(1024);
        let mut non_ascii_buf = Vec::with_capacity(64);
        let (meta, raw_compact) = match read_and_parse_with(
            clean_rel.clone(),
            &full,
            &parse_markdown_full,
            &mut ngram_buf,
            &mut non_ascii_buf,
        ) {
            Ok(v) => v,
            Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
                return Err(VaultcoreError::NotFound.into());
            }
            Err(e) => return Err(Error::other(e.to_string())),
        };

        let mut guard = self
            .state
            .write()
            .map_err(|_| Error::other("vault lock poisoned"))?;
        let state = &mut *guard;
        let existed = match state.find_by_path(&clean_rel) {
            Ok(pos) => {
                let old_id = state.by_path[pos];
                let old_title_matches = {
                    let old_note = &state.notes[old_id as usize];
                    !old_note.deleted
                        && old_note.size == raw_compact.size
                        && old_note.content_hash == raw_compact.content_hash
                        && old_note.word_count == raw_compact.word_count
                        && state.str_of(old_note.title) == raw_compact.title
                };
                if old_title_matches {
                    let old_note = &mut state.notes[old_id as usize];
                    if old_note.mod_time_ms != raw_compact.mod_time_ms {
                        old_note.mod_time_ms = raw_compact.mod_time_ms;
                    }
                    return Ok(meta);
                }
                if let Some(old_note) = state.notes.get_mut(old_id as usize) {
                    if !old_note.deleted {
                        old_note.mark_deleted();
                        state.dead_count += 1;
                    }
                }
                let new_id = state.notes.len() as u32;
                let compact = intern_compact_note(&mut state.str_arena, &raw_compact);
                state.by_path[pos] = new_id;
                state.notes.push(compact);
                state.index.add_delta_doc(new_id, &ngram_buf);
                for &ch in &non_ascii_buf {
                    state.non_ascii_chars.insert(ch);
                }
                true
            }
            Err(insert_pos) => {
                let new_id = state.notes.len() as u32;
                let compact = intern_compact_note(&mut state.str_arena, &raw_compact);
                state.by_path.insert(insert_pos, new_id);
                state.notes.push(compact);
                state.index.add_delta_doc(new_id, &ngram_buf);
                for &ch in &non_ascii_buf {
                    state.non_ascii_chars.insert(ch);
                }
                false
            }
        };
        if !existed {
            state.rebuild_folders();
        }
        let compacted = state.maybe_compact();
        drop(guard);
        if compacted {
            release_os_memory();
        }
        Ok(meta)
    }

    fn remove_file(&self, rel_path: String) -> Result<(), Error> {
        let clean_rel = sanitize_rel_path(&rel_path)?;
        let mut guard = self
            .state
            .write()
            .map_err(|_| Error::other("vault lock poisoned"))?;
        let state = &mut *guard;
        let mut compacted = false;
        if let Ok(pos) = state.find_by_path(&clean_rel) {
            let old_id = state.by_path.remove(pos);
            if let Some(old_note) = state.notes.get_mut(old_id as usize) {
                if !old_note.deleted {
                    old_note.mark_deleted();
                    state.dead_count += 1;
                }
            }
            state.rebuild_folders();
            compacted = state.maybe_compact();
        }
        drop(guard);
        if compacted {
            release_os_memory();
        }
        Ok(())
    }

    fn search(&self, query: String, limit: i64) -> Result<Vec<SearchHit>, Error> {
        let q = query.trim();
        if q.is_empty() || limit <= 0 {
            return Ok(Vec::new());
        }
        let lower_q = fold_search_lowercase(q);
        let needle = lower_q.as_bytes();
        let limit_usize = limit as usize;

        let mut q_keys = Vec::new();
        extract_ngrams_into(&lower_q, &mut q_keys);

        let mut q_non_ascii_chars: Vec<u32> = Vec::new();
        let mut q_non_ascii_mask: u64 = 0;
        for ch in lower_q.chars() {
            if !ch.is_ascii() {
                let code = ch as u32;
                if !q_non_ascii_chars.contains(&code) {
                    q_non_ascii_chars.push(code);
                }
                q_non_ascii_mask |= non_ascii_bloom_bit(ch);
            }
        }

        let (meta_work, body_work): (Vec<SearchCandidate>, Vec<SearchCandidate>) = {
            let guard = self
                .state
                .read()
                .map_err(|_| Error::other("vault lock poisoned"))?;
            let notes = &guard.notes;
            if notes.is_empty() {
                return Ok(Vec::new());
            }

            // 1. Score all live title/path matches directly from compact in-memory metadata.
            let mut meta_hits: Vec<(u32, i64, bool, bool)> = Vec::new();
            let mut meta_set: HashSet<u32> = HashSet::new();
            for &id in &guard.by_path {
                let note = &notes[id as usize];
                if note.deleted {
                    continue;
                }
                let title_match =
                    simd::find_bytes(guard.str_of(note.lower_title).as_bytes(), needle).is_some();
                let path_match =
                    simd::find_bytes(guard.str_of(note.lower_path).as_bytes(), needle).is_some();
                if title_match || path_match {
                    let mscore = (if title_match { 200 } else { 0 })
                        + (if path_match { 100 } else { 0 });
                    meta_hits.push((id, mscore, title_match, path_match));
                    meta_set.insert(id);
                }
            }

            // 2. Intersect inverted index posting lists, with O(1) vault-level
            //    non-ASCII rejection and 64-bit per-note bloom prefiltering for
            //    single-char CJK / emoji / non-ASCII queries.
            let body_missing_non_ascii = !q_non_ascii_chars.is_empty()
                && q_non_ascii_chars
                    .iter()
                    .any(|c| !guard.non_ascii_chars.contains(c));
            let mut body_ids: Vec<u32> = if body_missing_non_ascii {
                Vec::new()
            } else if !q_keys.is_empty() {
                let mut ids = guard.index.intersect_live(&q_keys, notes);
                if q_non_ascii_mask != 0 {
                    ids.retain(|&id| {
                        (notes[id as usize].non_ascii_bloom & q_non_ascii_mask) == q_non_ascii_mask
                    });
                }
                ids
            } else if q_non_ascii_mask != 0 {
                guard
                    .by_path
                    .iter()
                    .copied()
                    .filter(|&id| {
                        let n = &notes[id as usize];
                        !n.deleted && (n.non_ascii_bloom & q_non_ascii_mask) == q_non_ascii_mask
                    })
                    .collect()
            } else {
                guard.by_path.clone()
            };
            if !meta_set.is_empty() {
                body_ids.retain(|id| !meta_set.contains(id));
            }

            // Rank candidates in priority order WITHOUT dropping unverified candidates
            // before exact body verification: title/path hits first, then newest mtime desc.
            meta_hits.sort_by(|a, b| {
                b.1.cmp(&a.1)
                    .then_with(|| {
                        notes[b.0 as usize]
                            .mod_time_ms
                            .cmp(&notes[a.0 as usize].mod_time_ms)
                    })
                    .then_with(|| {
                        guard
                            .str_of(notes[a.0 as usize].rel_path)
                            .cmp(guard.str_of(notes[b.0 as usize].rel_path))
                    })
            });
            body_ids.sort_by(|&a, &b| {
                notes[b as usize]
                    .mod_time_ms
                    .cmp(&notes[a as usize].mod_time_ms)
                    .then_with(|| {
                        guard
                            .str_of(notes[a as usize].rel_path)
                            .cmp(guard.str_of(notes[b as usize].rel_path))
                    })
            });

            let mut meta_items = Vec::with_capacity(meta_hits.len());
            for (id, mscore, title_match, path_match) in meta_hits {
                let n = &notes[id as usize];
                meta_items.push(SearchCandidate {
                    rel_path: guard.str_of(n.rel_path).to_string(),
                    title: guard.str_of(n.title).to_string(),
                    mscore,
                    title_match,
                    path_match,
                });
            }
            let mut body_items = Vec::with_capacity(body_ids.len());
            for id in body_ids {
                let n = &notes[id as usize];
                body_items.push(SearchCandidate {
                    rel_path: guard.str_of(n.rel_path).to_string(),
                    title: guard.str_of(n.title).to_string(),
                    mscore: 0,
                    title_match: false,
                    path_match: false,
                });
            }
            (meta_items, body_items)
        };

        if meta_work.is_empty() && body_work.is_empty() {
            return Ok(Vec::new());
        }

        let threads = std::thread::available_parallelism()
            .map(|p| p.get())
            .unwrap_or(1)
            .min(8);

        const BATCH_SIZE: usize = 128;
        const MAX_BODY_SCORE: i64 = 550; // 50 occurrences * 10 + 50 near-start bonus
        let verified_budget = limit_usize.saturating_mul(6).max(384);

        let root = &self.root;
        let mut hits: Vec<SearchHit> = Vec::new();
        let mut verified_meta: usize = 0;

        for batch in meta_work.chunks(BATCH_SIZE) {
            if let Some(kth) = kth_best_score(&hits, limit_usize) {
                if kth > batch[0].mscore + MAX_BODY_SCORE || verified_meta >= verified_budget {
                    break;
                }
            }
            let mut batch_hits = score_candidate_batch(root, batch, needle, threads);
            verified_meta += batch_hits.len();
            hits.append(&mut batch_hits);
        }

        let mut verified_body: usize = 0;
        for batch in body_work.chunks(BATCH_SIZE) {
            if let Some(kth) = kth_best_score(&hits, limit_usize) {
                if kth > MAX_BODY_SCORE || verified_body >= verified_budget {
                    break;
                }
            }
            let mut batch_hits = score_candidate_batch(root, batch, needle, threads);
            verified_body += batch_hits.len();
            hits.append(&mut batch_hits);
        }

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
            let mut hits = Vec::with_capacity(limit_usize.min(guard.by_path.len()));
            for &id in guard.by_path.iter().take(limit_usize) {
                let note = &notes[id as usize];
                hits.push(FuzzyHit {
                    rel_path: guard.str_of(note.rel_path).to_string(),
                    title: guard.str_of(note.title).to_string(),
                    score: 0,
                });
            }
            return Ok(hits);
        }

        let q_lower = fold_search_lowercase(q);
        let q_chars: Vec<char> = q_lower.chars().collect();
        let mut hits: Vec<FuzzyHit> = Vec::new();

        for &id in &guard.by_path {
            let note = &notes[id as usize];
            if note.deleted {
                continue;
            }
            let path_score = fuzzy_score(&q_chars, guard.str_of(note.lower_path));
            let title_score = fuzzy_score(&q_chars, guard.str_of(note.lower_title)).map(|s| s + 10);
            let best = match (path_score, title_score) {
                (Some(p), Some(t)) => Some(p.max(t)),
                (Some(p), None) => Some(p),
                (None, Some(t)) => Some(t),
                (None, None) => None,
            };
            if let Some(score) = best {
                hits.push(FuzzyHit {
                    rel_path: guard.str_of(note.rel_path).to_string(),
                    title: guard.str_of(note.title).to_string(),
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
                    rel_path: f.rel_path.to_string(),
                    name: f.name.to_string(),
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

        let q_lower = fold_search_lowercase(q);
        let q_chars: Vec<char> = q_lower.chars().collect();
        let q_segs: Vec<&str> = q_lower.split('/').filter(|s| !s.is_empty()).collect();

        let mut hits: Vec<FolderHit> = Vec::new();
        for f in folders {
            if let Some(score) = score_folder(f, &q_lower, &q_chars, &q_segs) {
                hits.push(FolderHit {
                    rel_path: f.rel_path.to_string(),
                    name: f.name.to_string(),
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

    fn trim_memory(&self) -> Result<(), Error> {
        release_os_memory();
        Ok(())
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

fn read_regular_file(path: &Path) -> std::io::Result<(fs::Metadata, Vec<u8>)> {
    let pre_meta = fs::metadata(path)?;
    if !pre_meta.is_file() {
        return Err(std::io::Error::new(
            std::io::ErrorKind::InvalidInput,
            "not a regular file",
        ));
    }
    let mut opts = fs::OpenOptions::new();
    opts.read(true);
    #[cfg(any(
        target_os = "macos",
        target_os = "ios",
        target_os = "freebsd",
        target_os = "openbsd",
        target_os = "netbsd",
        target_os = "dragonfly"
    ))]
    {
        use std::os::unix::fs::OpenOptionsExt;
        const O_NONBLOCK: i32 = 0x0004;
        opts.custom_flags(O_NONBLOCK);
    }
    #[cfg(all(
        any(target_os = "linux", target_os = "android"),
        any(
            target_arch = "x86_64",
            target_arch = "x86",
            target_arch = "aarch64",
            target_arch = "arm",
            target_arch = "riscv64"
        )
    ))]
    {
        use std::os::unix::fs::OpenOptionsExt;
        const O_NONBLOCK: i32 = 0x0800;
        opts.custom_flags(O_NONBLOCK);
    }
    let mut file = opts.open(path)?;
    let meta = file.metadata()?;
    if !meta.is_file() {
        return Err(std::io::Error::new(
            std::io::ErrorKind::InvalidInput,
            "not a regular file",
        ));
    }
    let mut raw = Vec::with_capacity(meta.len().min(64 * 1024 * 1024) as usize);
    file.read_to_end(&mut raw)?;
    Ok((meta, raw))
}

fn read_and_parse_with<M, F>(
    rel_path: String,
    full_path: &Path,
    parse_fn: &F,
    ngram_buf: &mut Vec<u32>,
    non_ascii_buf: &mut Vec<u32>,
) -> std::io::Result<(M, RawCompactNote)>
where
    F: Fn(String, i64, &[u8], &mut Vec<u32>, &mut Vec<u32>) -> (M, RawCompactNote),
{
    let (meta, raw) = read_regular_file(full_path)?;
    let mod_time_ms = meta
        .modified()
        .ok()
        .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0);
    Ok(parse_fn(
        rel_path,
        mod_time_ms,
        &raw,
        ngram_buf,
        non_ascii_buf,
    ))
}

fn sanitize_rel_path(rel_path: &str) -> Result<String, Error> {
    #[cfg(windows)]
    let normalized = rel_path.replace('\\', "/");
    #[cfg(not(windows))]
    let normalized = rel_path;

    let trimmed = normalized.trim_start_matches("./");
    if trimmed.is_empty()
        || trimmed.starts_with('/')
        || trimmed.ends_with('/')
        || trimmed.contains("//")
    {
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

fn kth_best_score(hits: &[SearchHit], k: usize) -> Option<i64> {
    if k == 0 || hits.len() < k {
        return None;
    }
    let mut scores: Vec<i64> = hits.iter().map(|h| h.score).collect();
    let idx = k - 1;
    let (_, nth, _) = scores.select_nth_unstable_by(idx, |a, b| b.cmp(a));
    Some(*nth)
}

fn score_candidate_batch(
    root: &Path,
    batch: &[SearchCandidate],
    needle: &[u8],
    threads: usize,
) -> Vec<SearchHit> {
    if batch.len() >= 16 && threads > 1 {
        let chunk_size = (batch.len() + threads - 1) / threads;
        std::thread::scope(|s| {
            let mut handles = Vec::with_capacity(threads);
            for chunk in batch.chunks(chunk_size) {
                handles.push(s.spawn(move || {
                    let mut local = Vec::new();
                    for cand in chunk {
                        if let Some(hit) = score_search_candidate(root, cand, needle) {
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
        for cand in batch {
            if let Some(hit) = score_search_candidate(root, cand, needle) {
                all.push(hit);
            }
        }
        all
    }
}

#[cfg(test)]
static TEST_SEARCH_BODY_READS: std::sync::atomic::AtomicUsize =
    std::sync::atomic::AtomicUsize::new(0);

fn score_search_candidate(
    root: &Path,
    cand: &SearchCandidate,
    needle: &[u8],
) -> Option<SearchHit> {
    #[cfg(test)]
    TEST_SEARCH_BODY_READS.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
    let full = root.join(&cand.rel_path);
    let raw = match read_regular_file(&full) {
        Ok((_, b)) => b,
        Err(_) => {
            if !cand.title_match && !cand.path_match {
                return None;
            }
            let score = (if cand.title_match { 200 } else { 0 })
                + (if cand.path_match { 100 } else { 0 });
            return Some(SearchHit {
                rel_path: cand.rel_path.clone(),
                title: cand.title.clone(),
                score,
                line: 1,
                byte_offset: 0,
                snippet: String::new(),
            });
        }
    };

    let text = String::from_utf8_lossy(&raw);
    let content = text.strip_prefix('\u{FEFF}').unwrap_or(&text);
    let (_, body_str, _) = split_frontmatter(content);

    // Zero-allocation ASCII case-insensitive fast path; exact UTF-8 lowercase fallback otherwise.
    let (first_body_off, count, line_no) = if body_str.is_ascii() && needle.is_ascii() {
        let body_bytes = body_str.as_bytes();
        if let Some(first_off) = simd::find_bytes_ascii_ci(body_bytes, needle) {
            let mut cnt = 1i64;
            let mut pos = first_off + needle.len();
            while cnt < 50 && pos < body_bytes.len() {
                if let Some(rel) = simd::find_bytes_ascii_ci(&body_bytes[pos..], needle) {
                    cnt += 1;
                    pos += rel + needle.len();
                } else {
                    break;
                }
            }
            let lno = 1 + body_bytes[..first_off].iter().filter(|&&b| b == b'\n').count() as i64;
            (Some(first_off), cnt, lno)
        } else {
            (None, 0, 1)
        }
    } else {
        let lower_body = fold_search_lowercase(body_str);
        let body_bytes = lower_body.as_bytes();
        if let Some(first_off) = simd::find_bytes(body_bytes, needle) {
            let mut cnt = 1i64;
            let mut pos = first_off + needle.len();
            while cnt < 50 && pos < body_bytes.len() {
                if let Some(rel) = simd::find_bytes(&body_bytes[pos..], needle) {
                    cnt += 1;
                    pos += rel + needle.len();
                } else {
                    break;
                }
            }
            let lno = 1 + body_bytes[..first_off].iter().filter(|&&b| b == b'\n').count() as i64;
            (Some(first_off), cnt, lno)
        } else {
            (None, 0, 1)
        }
    };

    if !cand.title_match && !cand.path_match && first_body_off.is_none() {
        return None;
    }

    let mut score: i64 = 0;
    if cand.title_match {
        score += 200;
    }
    if cand.path_match {
        score += 100;
    }

    let (line, byte_offset, snippet) = if let Some(first_off) = first_body_off {
        score += count * 10;
        if first_off < 256 {
            score += 50;
        }
        let snip = extract_snippet(body_str, first_off, needle.len());
        (line_no, first_off as i64, snip)
    } else {
        let snip = extract_snippet(body_str, 0, 0);
        (1, 0, snip)
    };

    Some(SearchHit {
        rel_path: cand.rel_path.clone(),
        title: cand.title.clone(),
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
    if f.lower_name.as_ref() == q_lower {
        update_best(&mut best, 1000);
    } else if f.lower_name.starts_with(q_lower) {
        let extra = f.lower_name.len().saturating_sub(q_lower.len()) as i64;
        update_best(&mut best, 850 - extra.min(100));
    } else if let Some(pos) = f.lower_name.find(q_lower) {
        let penalty = (pos + f.lower_name.len()) as i64;
        update_best(&mut best, 600 - penalty.min(100));
    }

    // 2. Full path matches (exact > all-exact segment > prefix > substring).
    if f.lower_path.as_ref() == q_lower {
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

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::{SystemTime, UNIX_EPOCH};

    fn temp_vault_dir(tag: &str) -> PathBuf {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let dir = std::env::temp_dir().join(format!(
            "vaultcore-test-{}-{}-{}",
            tag,
            std::process::id(),
            nanos
        ));
        fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[test]
    fn repeated_update_file_stays_bounded() {
        let dir = temp_vault_dir("compact");
        let file = dir.join("mutable.md");
        let other = dir.join("stable.md");
        fs::write(&other, "# Stable\nAlways here stable-anchor-token.\n").unwrap();
        fs::write(&file, "# Mutable\nVersion 0 token-v0000.\n").unwrap();

        let vault = NativeVault {
            root: dir.clone(),
            state: RwLock::new(VaultState::default()),
        };
        vault.scan_slim().unwrap();

        // 1. 500 unchanged saves must not add tombstones or delta postings.
        for _ in 0..500 {
            vault.update_file("mutable.md".to_string()).unwrap();
        }
        {
            let st = vault.state.read().unwrap();
            assert_eq!(st.dead_count, 0, "unchanged saves must not create tombstones");
            assert_eq!(st.notes.len(), 2, "unchanged saves must not grow notes vec");
            assert_eq!(
                st.index.delta_entries(),
                0,
                "unchanged saves must not append delta postings"
            );
        }

        // 2. 1,000 modified saves must trigger compaction and stay bounded.
        for i in 1..=1000 {
            fs::write(&file, format!("# Mutable\nVersion {i} uniq-tok-{i:04}.\n")).unwrap();
            vault.update_file("mutable.md".to_string()).unwrap();
        }
        {
            let st = vault.state.read().unwrap();
            assert_eq!(st.by_path.len(), 2);
            assert!(
                st.dead_count < 256,
                "dead_count {} exceeded compaction bound",
                st.dead_count
            );
            assert!(
                st.notes.len() < 2 + 256,
                "notes.len() {} exceeded compaction bound",
                st.notes.len()
            );
            assert!(
                st.index.delta_entries() < 50_000,
                "delta_entries {} exceeded bound",
                st.index.delta_entries()
            );
        }

        // Latest version and untouched neighbor must both remain searchable; stale versions must not.
        let hits_latest = vault.search("uniq-tok-1000".to_string(), 10).unwrap();
        assert_eq!(hits_latest.len(), 1);
        assert_eq!(hits_latest[0].rel_path, "mutable.md");

        let hits_stale = vault.search("uniq-tok-0001".to_string(), 10).unwrap();
        assert!(hits_stale.is_empty());

        let hits_stable = vault.search("stable-anchor-token".to_string(), 10).unwrap();
        assert_eq!(hits_stable.len(), 1);
        assert_eq!(hits_stable[0].rel_path, "stable.md");

        // String arena must also stay compact after repeated updates + compaction.
        {
            let st = vault.state.read().unwrap();
            assert!(
                st.str_arena.len() < 16 * 1024,
                "str_arena grew unbounded: {} bytes",
                st.str_arena.len()
            );
            assert!(st.index.arena_bytes() > 0);
        }
        vault.trim_memory().unwrap();

        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn lean_ngrams_skip_punctuation_and_preserve_cjk_and_sigma_search() {
        let mut keys = Vec::new();
        extract_ngrams_into("--- *** ||| <<< >>> === ~~~ [[[]]]", &mut keys);
        assert!(
            keys.is_empty(),
            "pure punctuation noise should emit 0 n-grams, got {:?}",
            keys
        );

        // Single-char CJK yields 0 bigrams (handled via fast fallback scan).
        extract_ngrams_into("栈", &mut keys);
        assert!(keys.is_empty(), "single CJK char should emit 0 bigrams");

        // 2-char CJK emits 1 bigram with bit 31 set.
        extract_ngrams_into("栈帧", &mut keys);
        assert_eq!(keys.len(), 1);
        assert_ne!(keys[0] & 0x8000_0000, 0);

        // Greek final sigma normalizes identically to medial sigma.
        let mut k_upper = Vec::new();
        let mut k_final = Vec::new();
        extract_ngrams_into("ΟΔΥΣΣΕΥΣ", &mut k_upper);
        extract_ngrams_into("οδυσσευς", &mut k_final);
        assert_eq!(k_upper, k_final);
        assert!(!k_upper.is_empty());

        let dir = temp_vault_dir("ngrams");
        fs::write(
            dir.join("note.md"),
            "# 栈帧与符号\n包含栈和栈帧，希腊字母 οδυσσευς，分隔线 --- 与 ***。\n",
        )
        .unwrap();
        let vault = NativeVault {
            root: dir.clone(),
            state: RwLock::new(VaultState::default()),
        };
        vault.scan_slim().unwrap();

        for q in ["栈", "栈帧", "ΟΔΥΣΣΕΥΣ", "σς", "---", "***"] {
            let hits = vault.search(q.to_string(), 10).unwrap();
            assert_eq!(hits.len(), 1, "query {:?} failed to find note.md", q);
        }
        assert!(vault.search("不存在的词".to_string(), 10).unwrap().is_empty());
        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn multi_backtick_code_spans_and_indented_headings() {
        let content = concat!(
            "# Real H1\n",
            "   ## Real 3-Space H2\n",
            "    # Indented 4-Space Not Heading\n",
            "\t# Tab Indented Not Heading\n",
            "    ```\n",
            "## Heading After Indented Fence\n",
            "Inline ``[[not-a-link]]`` and `` `[[still-not-a-link]]` `` and ``` ``[[nope]]`` ```.\n",
            "Also ``#notatag`` and real [[RealTarget]] with #realtag.\n",
            "Unclosed `backtick before [[AfterUnclosed]].\n",
        );
        let mut ngrams = Vec::new();
        let mut non_ascii = Vec::new();
        let (full, _) = parse_markdown_full(
            "test.md".to_string(),
            0,
            content.as_bytes(),
            &mut ngrams,
            &mut non_ascii,
        );
        let heading_texts: Vec<&str> = full.headings.iter().map(|h| h.text.as_str()).collect();
        assert_eq!(
            heading_texts,
            vec!["Real H1", "Real 3-Space H2", "Heading After Indented Fence"]
        );
        let link_targets: Vec<&str> = full.wikilinks.iter().map(|l| l.target.as_str()).collect();
        assert_eq!(link_targets, vec!["RealTarget", "AfterUnclosed"]);
        assert_eq!(full.tags, vec!["realtag"]);

        let (slim, _) = parse_markdown_slim(
            "test.md".to_string(),
            0,
            content.as_bytes(),
            &mut ngrams,
            &mut non_ascii,
        );
        let slim_targets: Vec<&str> = slim.wikilinks.iter().map(|l| l.target.as_str()).collect();
        assert_eq!(slim_targets, vec!["RealTarget", "AfterUnclosed"]);
        assert_eq!(slim.tags, vec!["realtag"]);
    }

    #[cfg(not(windows))]
    #[test]
    fn unix_backslash_filename_preserved() {
        let dir = temp_vault_dir("backslash");
        fs::create_dir_all(dir.join("a")).unwrap();
        fs::write(dir.join("a\\b.md"), "# Backslash File\nalpha-backslash-only\n").unwrap();
        fs::write(dir.join("a/b.md"), "# Nested File\nbeta-nested-only\n").unwrap();

        assert_eq!(sanitize_rel_path("a\\b.md").unwrap(), "a\\b.md");
        assert_eq!(sanitize_rel_path("a/b.md").unwrap(), "a/b.md");

        let vault = NativeVault {
            root: dir.clone(),
            state: RwLock::new(VaultState::default()),
        };
        let metas = vault.scan().unwrap();
        let rels: Vec<&str> = metas.iter().map(|m| m.rel_path.as_str()).collect();
        assert!(rels.contains(&"a\\b.md"), "rels = {:?}", rels);
        assert!(rels.contains(&"a/b.md"), "rels = {:?}", rels);

        let updated = vault.update_file("a\\b.md".to_string()).unwrap();
        assert_eq!(updated.rel_path, "a\\b.md");
        assert_eq!(updated.title, "Backslash File");

        let updated_nested = vault.update_file("a/b.md".to_string()).unwrap();
        assert_eq!(updated_nested.rel_path, "a/b.md");
        assert_eq!(updated_nested.title, "Nested File");

        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn single_char_cjk_miss_zero_disk_reads_and_bloom_filter() {
        use std::sync::atomic::Ordering;

        let dir = temp_vault_dir("cjk-bloom");
        for i in 0..120 {
            fs::write(
                dir.join(format!("ascii_{i:03}.md")),
                format!("# Note {i}\nPure ASCII English content number {i}.\n"),
            )
            .unwrap();
        }
        fs::write(dir.join("cjk_stack.md"), "# Stack\n这里讨论栈帧与内存管理。\n").unwrap();
        fs::write(dir.join("cjk_graph.md"), "# Graph\n图论与最短路径算法。\n").unwrap();

        let vault = NativeVault {
            root: dir.clone(),
            state: RwLock::new(VaultState::default()),
        };
        vault.scan_slim().unwrap();

        // Missing single CJK character must reject in O(1) with ZERO disk reads.
        TEST_SEARCH_BODY_READS.store(0, Ordering::SeqCst);
        let miss = vault.search("龘".to_string(), 10).unwrap();
        assert!(miss.is_empty());
        assert_eq!(
            TEST_SEARCH_BODY_READS.load(Ordering::SeqCst),
            0,
            "missing 1-char CJK must perform 0 disk reads"
        );

        // Present rare 1-char CJK must skip all 120 ASCII notes via per-note 64-bit bloom filter.
        TEST_SEARCH_BODY_READS.store(0, Ordering::SeqCst);
        let hits = vault.search("栈".to_string(), 10).unwrap();
        assert_eq!(hits.len(), 1);
        assert_eq!(hits[0].rel_path, "cjk_stack.md");
        let reads = TEST_SEARCH_BODY_READS.load(Ordering::SeqCst);
        assert!(
            reads <= 2,
            "expected <= 2 disk reads via per-note bloom filter (skipping 120 ASCII notes), got {reads}"
        );

        // Incrementally added note with a brand-new CJK char updates vault set + bloom.
        fs::write(dir.join("cjk_new.md"), "# New\n新增字符：麟。\n").unwrap();
        vault.update_file("cjk_new.md".to_string()).unwrap();
        TEST_SEARCH_BODY_READS.store(0, Ordering::SeqCst);
        let new_hits = vault.search("麟".to_string(), 10).unwrap();
        assert_eq!(new_hits.len(), 1);
        assert_eq!(new_hits[0].rel_path, "cjk_new.md");
        assert!(TEST_SEARCH_BODY_READS.load(Ordering::SeqCst) <= 3);

        let _ = fs::remove_dir_all(&dir);
    }
}
