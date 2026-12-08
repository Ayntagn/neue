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
    extract_ngrams_into, fold_search_lowercase, parse_markdown_full, parse_markdown_slim,
    split_frontmatter, CompactNote,
};
use std::collections::{HashMap, HashSet};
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
    notes: Vec<CompactNote>,
    by_path: HashMap<Box<str>, u32>,
    folders: Vec<FolderEntry>,
    index: InvertedIndex,
    dead_count: usize,
    unsorted_updates: bool,
}

impl VaultState {
    fn rebuild_folders(&mut self) {
        let mut note_counts: HashMap<String, i32> = HashMap::new();
        for n in &self.notes {
            if n.deleted {
                continue;
            }
            let rel = n.rel_path.as_ref();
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

    fn replace_corpus(&mut self, mut notes: Vec<CompactNote>, builders: HashMap<u32, PostingBuilder>) {
        notes.shrink_to_fit();
        let doc_count = notes.len() as u32;
        self.by_path.clear();
        self.by_path.reserve(notes.len());
        for (i, n) in notes.iter().enumerate() {
            self.by_path.insert(n.rel_path.clone(), i as u32);
        }
        self.by_path.shrink_to_fit();
        self.notes = notes;
        self.index = InvertedIndex::from_builders(doc_count, builders);
        self.dead_count = 0;
        self.unsorted_updates = false;
        self.rebuild_folders();
    }

    fn compact(&mut self) {
        let old_notes = std::mem::take(&mut self.notes);
        let mut old_to_new = vec![u32::MAX; old_notes.len()];
        let mut new_notes = Vec::with_capacity(self.by_path.len());
        for (old_idx, note) in old_notes.into_iter().enumerate() {
            if note.deleted {
                continue;
            }
            let new_id = new_notes.len() as u32;
            old_to_new[old_idx] = new_id;
            new_notes.push(note);
        }
        new_notes.shrink_to_fit();

        self.by_path.clear();
        self.by_path.reserve(new_notes.len());
        for (i, n) in new_notes.iter().enumerate() {
            self.by_path.insert(n.rel_path.clone(), i as u32);
        }
        self.by_path.shrink_to_fit();

        let live_count = new_notes.len() as u32;
        self.notes = new_notes;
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
        F: Fn(String, i64, &[u8], &mut Vec<u32>) -> (M, CompactNote) + Sync,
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
        let mut builders: HashMap<u32, PostingBuilder> = HashMap::new();

        // Process in batches of 2048 files so per-file uncompressed n-gram vectors
        // are folded into delta-varint postings and dropped promptly (low peak RAM).
        const BATCH_SIZE: usize = 2048;
        for batch in files.chunks(BATCH_SIZE) {
            let batch_results: Vec<(M, CompactNote, Box<[u32]>)> = if batch.len() >= 64 && threads > 1
            {
                let chunk_size = (batch.len() + threads - 1) / threads;
                std::thread::scope(|s| {
                    let mut handles = Vec::with_capacity(threads);
                    for chunk in batch.chunks(chunk_size) {
                        let pf = &parse_fn;
                        handles.push(s.spawn(move || {
                            let mut out = Vec::with_capacity(chunk.len());
                            let mut ngram_buf = Vec::with_capacity(1024);
                            for (rel, full) in chunk {
                                if let Ok((meta, compact)) =
                                    read_and_parse_with(rel.clone(), full, pf, &mut ngram_buf)
                                {
                                    out.push((meta, compact, ngram_buf.as_slice().into()));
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
                for (rel, full) in batch {
                    if let Ok((meta, compact)) =
                        read_and_parse_with(rel.clone(), full, &parse_fn, &mut ngram_buf)
                    {
                        all.push((meta, compact, ngram_buf.as_slice().into()));
                    }
                }
                all
            };

            for (meta, compact, keys) in batch_results {
                let doc_id = notes.len() as u32;
                fold_doc_ngrams(&mut builders, doc_id, &keys);
                metas.push(meta);
                notes.push(compact);
            }
        }

        {
            let mut guard = self
                .state
                .write()
                .map_err(|_| Error::other("vault lock poisoned"))?;
            guard.replace_corpus(notes, builders);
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
            guard.notes.clear();
            guard.notes.shrink_to_fit();
            guard.by_path.clear();
            guard.by_path.shrink_to_fit();
            guard.folders.clear();
            guard.folders.shrink_to_fit();
            guard.index.clear_and_shrink();
            guard.dead_count = 0;
            guard.unsorted_updates = false;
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
        let (meta, compact) =
            match read_and_parse_with(clean_rel.clone(), &full, &parse_markdown_full, &mut ngram_buf)
            {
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
        let existed = if let Some(&old_id) = state.by_path.get(clean_rel.as_str()) {
            if let Some(old_note) = state.notes.get_mut(old_id as usize) {
                if !old_note.deleted
                    && old_note.size == compact.size
                    && old_note.content_hash == compact.content_hash
                    && old_note.title == compact.title
                    && old_note.word_count == compact.word_count
                {
                    if old_note.mod_time_ms != compact.mod_time_ms {
                        old_note.mod_time_ms = compact.mod_time_ms;
                    }
                    return Ok(meta);
                }
                if !old_note.deleted {
                    old_note.clear_deleted();
                    state.dead_count += 1;
                }
            }
            true
        } else {
            false
        };
        let new_id = state.notes.len() as u32;
        state.by_path.insert(compact.rel_path.clone(), new_id);
        state.notes.push(compact);
        state.index.add_delta_doc(new_id, &ngram_buf);
        state.unsorted_updates = true;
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
        if let Some(old_id) = state.by_path.remove(clean_rel.as_str()) {
            if let Some(old_note) = state.notes.get_mut(old_id as usize) {
                if !old_note.deleted {
                    old_note.clear_deleted();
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
            for (idx, note) in notes.iter().enumerate() {
                if note.deleted {
                    continue;
                }
                let title_match = simd::find_bytes(note.lower_title.as_bytes(), needle).is_some();
                let path_match = simd::find_bytes(note.lower_path.as_bytes(), needle).is_some();
                if title_match || path_match {
                    let id = idx as u32;
                    let mscore = (if title_match { 200 } else { 0 })
                        + (if path_match { 100 } else { 0 });
                    meta_hits.push((id, mscore, title_match, path_match));
                    meta_set.insert(id);
                }
            }

            // 2. Intersect inverted index posting lists (or fallback to all live docs
            //    for tiny 1-2 byte ASCII queries with no trigrams).
            let mut body_ids: Vec<u32> = if !q_keys.is_empty() {
                guard.index.intersect_live(&q_keys, notes)
            } else {
                notes
                    .iter()
                    .enumerate()
                    .filter_map(|(i, n)| if !n.deleted { Some(i as u32) } else { None })
                    .collect()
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
                        notes[a.0 as usize]
                            .rel_path
                            .cmp(&notes[b.0 as usize].rel_path)
                    })
            });
            body_ids.sort_by(|&a, &b| {
                notes[b as usize]
                    .mod_time_ms
                    .cmp(&notes[a as usize].mod_time_ms)
                    .then_with(|| notes[a as usize].rel_path.cmp(&notes[b as usize].rel_path))
            });

            let mut meta_items = Vec::with_capacity(meta_hits.len());
            for (id, mscore, title_match, path_match) in meta_hits {
                let n = &notes[id as usize];
                meta_items.push(SearchCandidate {
                    rel_path: n.rel_path.to_string(),
                    title: n.title.to_string(),
                    mscore,
                    title_match,
                    path_match,
                });
            }
            let mut body_items = Vec::with_capacity(body_ids.len());
            for id in body_ids {
                let n = &notes[id as usize];
                body_items.push(SearchCandidate {
                    rel_path: n.rel_path.to_string(),
                    title: n.title.to_string(),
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
            if !guard.unsorted_updates {
                let mut hits = Vec::with_capacity(limit_usize.min(notes.len()));
                for note in notes.iter().filter(|n| !n.deleted).take(limit_usize) {
                    hits.push(FuzzyHit {
                        rel_path: note.rel_path.to_string(),
                        title: note.title.to_string(),
                        score: 0,
                    });
                }
                return Ok(hits);
            }
            let mut live: Vec<&CompactNote> = notes.iter().filter(|n| !n.deleted).collect();
            live.sort_by(|a, b| a.rel_path.cmp(&b.rel_path));
            let hits = live
                .into_iter()
                .take(limit_usize)
                .map(|note| FuzzyHit {
                    rel_path: note.rel_path.to_string(),
                    title: note.title.to_string(),
                    score: 0,
                })
                .collect();
            return Ok(hits);
        }

        let q_lower = fold_search_lowercase(q);
        let q_chars: Vec<char> = q_lower.chars().collect();
        let mut hits: Vec<FuzzyHit> = Vec::new();

        for note in notes {
            if note.deleted {
                continue;
            }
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
                    rel_path: note.rel_path.to_string(),
                    title: note.title.to_string(),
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

fn read_and_parse_with<M, F>(
    rel_path: String,
    full_path: &Path,
    parse_fn: &F,
    ngram_buf: &mut Vec<u32>,
) -> std::io::Result<(M, CompactNote)>
where
    F: Fn(String, i64, &[u8], &mut Vec<u32>) -> (M, CompactNote),
{
    let meta = fs::metadata(full_path)?;
    let mod_time_ms = meta
        .modified()
        .ok()
        .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0);
    let raw = fs::read(full_path)?;
    Ok(parse_fn(rel_path, mod_time_ms, &raw, ngram_buf))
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

fn score_search_candidate(
    root: &Path,
    cand: &SearchCandidate,
    needle: &[u8],
) -> Option<SearchHit> {
    let full = root.join(&cand.rel_path);
    let raw = match fs::read(&full) {
        Ok(b) => b,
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

        let _ = fs::remove_dir_all(&dir);
    }
}
