//! Compact delta-varint single-arena inverted n-gram index.
//!
//! Stores sorted `doc_id: u32` posting lists for base scanned notes packed into
//! a single contiguous `Box<[u8]>` arena indexed by a sorted flat directory
//! `Box<[(u32, u32)]>` of `(ngram_key, start_offset)` pairs (8 bytes/entry,
//! zero empty hash slots, binary searched in O(log K)).
//!
//! Incremental edits after `scan` append monotonically increasing `doc_id`s to
//! `delta_postings`, while obsolete doc_ids are tombstoned on `CompactNote::deleted`.

use crate::parser::CompactNote;
use std::collections::HashMap;

pub struct PostingBuilder {
    last_doc: u32,
    buf: Vec<u8>,
}

impl PostingBuilder {
    #[inline]
    pub fn push(&mut self, doc_id: u32) {
        let delta = if self.buf.is_empty() {
            doc_id
        } else {
            doc_id - self.last_doc
        };
        encode_varint(delta, &mut self.buf);
        self.last_doc = doc_id;
    }
}

#[derive(Default)]
pub struct InvertedIndex {
    base_doc_count: u32,
    arena: Box<[u8]>,
    /// Sorted by `key` ascending: `(key, start_off)` where `end_off` is the next
    /// entry's `start_off` (or `arena.len()` for the last entry).
    base_dir: Box<[(u32, u32)]>,
    delta_postings: HashMap<u32, Vec<u32>>,
    delta_entries: usize,
}

impl InvertedIndex {
    pub fn clear_and_shrink(&mut self) {
        self.base_doc_count = 0;
        self.arena = Box::from([]);
        self.base_dir = Box::from([]);
        self.delta_postings.clear();
        self.delta_postings.shrink_to_fit();
        self.delta_entries = 0;
    }

    pub fn from_builders(base_doc_count: u32, builders: HashMap<u32, PostingBuilder>) -> Self {
        let mut entries: Vec<(u32, PostingBuilder)> = builders
            .into_iter()
            .filter(|(_, pb)| !pb.buf.is_empty())
            .collect();
        entries.sort_unstable_by_key(|(k, _)| *k);

        let total_bytes: usize = entries.iter().map(|(_, b)| b.buf.len()).sum();
        let mut arena_vec = Vec::with_capacity(total_bytes);
        let mut dir_vec = Vec::with_capacity(entries.len());

        for (key, pb) in entries {
            let off = arena_vec.len();
            let len = pb.buf.len();
            if off + len <= u32::MAX as usize {
                arena_vec.extend_from_slice(&pb.buf);
                dir_vec.push((key, off as u32));
            }
        }

        Self {
            base_doc_count,
            arena: arena_vec.into_boxed_slice(),
            base_dir: dir_vec.into_boxed_slice(),
            delta_postings: HashMap::new(),
            delta_entries: 0,
        }
    }

    pub fn add_delta_doc(&mut self, doc_id: u32, keys: &[u32]) {
        debug_assert!(doc_id >= self.base_doc_count);
        for &k in keys {
            self.delta_postings.entry(k).or_default().push(doc_id);
        }
        self.delta_entries += keys.len();
    }

    #[inline]
    pub fn delta_entries(&self) -> usize {
        self.delta_entries
    }

    #[cfg(test)]
    pub fn base_key_count(&self) -> usize {
        self.base_dir.len()
    }

    #[cfg(test)]
    pub fn arena_bytes(&self) -> usize {
        self.arena.len()
    }

    /// Rebuilds the single-arena base postings and flat sorted directory in memory
    /// from live documents via a zero-HashMap two-pointer merge of `base_dir` and
    /// `delta_postings`, stripping all tombstoned docIDs.
    ///
    /// Requires `old_to_new` to map live `old_id`s strictly monotonically to
    /// `0..live_doc_count`, with `u32::MAX` for tombstoned slots.
    pub fn compact(&mut self, old_to_new: &[u32], live_doc_count: u32) {
        let old_arena = std::mem::take(&mut self.arena);
        let old_dir = std::mem::take(&mut self.base_dir);
        let old_delta = std::mem::take(&mut self.delta_postings);

        let mut delta_sorted: Vec<(u32, Vec<u32>)> = old_delta.into_iter().collect();
        delta_sorted.sort_unstable_by_key(|(k, _)| *k);

        let mut new_arena = Vec::with_capacity(old_arena.len());
        let mut new_dir = Vec::with_capacity(old_dir.len() + delta_sorted.len());

        let mut bi = 0usize;
        let mut di = 0usize;
        let blen = old_dir.len();
        let dlen = delta_sorted.len();

        while bi < blen || di < dlen {
            let take_base = bi < blen && (di >= dlen || old_dir[bi].0 <= delta_sorted[di].0);
            let take_delta = di < dlen && (bi >= blen || delta_sorted[di].0 <= old_dir[bi].0);

            let key = if take_base {
                old_dir[bi].0
            } else {
                delta_sorted[di].0
            };

            let base_slice = if take_base {
                let start = old_dir[bi].1 as usize;
                let end = if bi + 1 < blen {
                    old_dir[bi + 1].1 as usize
                } else {
                    old_arena.len()
                };
                bi += 1;
                &old_arena[start..end]
            } else {
                &[]
            };

            let delta_slice: &[u32] = if take_delta {
                let s = delta_sorted[di].1.as_slice();
                di += 1;
                s
            } else {
                &[]
            };

            if let Some(start_off) =
                write_compacted_posting(base_slice, delta_slice, old_to_new, &mut new_arena)
            {
                new_dir.push((key, start_off));
            }
        }

        self.base_doc_count = live_doc_count;
        self.arena = new_arena.into_boxed_slice();
        self.base_dir = new_dir.into_boxed_slice();
        self.delta_postings = HashMap::new();
        self.delta_entries = 0;
    }

    #[inline]
    fn base_slice(&self, key: u32) -> &[u8] {
        match self.base_dir.binary_search_by_key(&key, |&(k, _)| k) {
            Ok(idx) => {
                let start = self.base_dir[idx].1 as usize;
                let end = if idx + 1 < self.base_dir.len() {
                    self.base_dir[idx + 1].1 as usize
                } else {
                    self.arena.len()
                };
                &self.arena[start..end]
            }
            Err(_) => &[],
        }
    }

    #[inline]
    fn key_slices(&self, key: u32) -> (&[u8], &[u32]) {
        let base = self.base_slice(key);
        let delta = if self.delta_postings.is_empty() {
            &[]
        } else {
            self.delta_postings
                .get(&key)
                .map(|v| v.as_slice())
                .unwrap_or(&[])
        };
        (base, delta)
    }

    /// Intersects posting lists for all `keys` (smallest list first) and filters
    /// out tombstoned (`deleted == true`) documents.
    pub fn intersect_live(&self, keys: &[u32], notes: &[CompactNote]) -> Vec<u32> {
        if keys.is_empty() {
            return Vec::new();
        }

        // Order keys by estimated posting size ascending; bail out immediately if any key is absent.
        let mut ordered: Vec<(usize, u32)> = Vec::with_capacity(keys.len());
        for &k in keys {
            let (base, delta) = self.key_slices(k);
            if base.is_empty() && delta.is_empty() {
                return Vec::new();
            }
            ordered.push((base.len() + delta.len() * 2, k));
        }
        ordered.sort_unstable_by_key(|&(est, _)| est);

        // Decode smallest posting list into `candidates`, skipping deleted docs.
        let (first_base, first_delta) = self.key_slices(ordered[0].1);
        let mut candidates =
            Vec::with_capacity(first_base.len().min(notes.len()) + first_delta.len());
        decode_live_into(first_base, first_delta, notes, &mut candidates);
        if candidates.is_empty() {
            return candidates;
        }

        // Intersect remaining posting lists in-place without allocating temporary Vecs.
        for &(_, k) in &ordered[1..] {
            let (base, delta) = self.key_slices(k);
            intersect_in_place(&mut candidates, base, delta);
            if candidates.is_empty() {
                break;
            }
        }
        candidates
    }
}

pub fn fold_doc_ngrams(builders: &mut HashMap<u32, PostingBuilder>, doc_id: u32, keys: &[u32]) {
    for &k in keys {
        builders
            .entry(k)
            .or_insert_with(|| PostingBuilder {
                last_doc: 0,
                buf: Vec::new(),
            })
            .push(doc_id);
    }
}

#[inline]
fn encode_varint(mut v: u32, out: &mut Vec<u8>) {
    while v >= 0x80 {
        out.push(((v as u8) & 0x7F) | 0x80);
        v >>= 7;
    }
    out.push(v as u8);
}

#[inline]
fn decode_varint(slice: &[u8], pos: &mut usize) -> Option<u32> {
    let mut val: u32 = 0;
    let mut shift: u32 = 0;
    while *pos < slice.len() {
        let b = slice[*pos];
        *pos += 1;
        val |= ((b & 0x7F) as u32) << shift;
        if (b & 0x80) == 0 {
            return Some(val);
        }
        shift += 7;
    }
    None
}

fn write_compacted_posting(
    base_slice: &[u8],
    delta_slice: &[u32],
    old_to_new: &[u32],
    arena: &mut Vec<u8>,
) -> Option<u32> {
    let start_off = arena.len();
    let mut has_prev = false;
    let mut last_new: u32 = 0;

    let mut pos = 0usize;
    let mut cur_doc: u32 = 0;
    let mut first = true;
    while pos < base_slice.len() {
        let Some(d) = decode_varint(base_slice, &mut pos) else {
            break;
        };
        if first {
            cur_doc = d;
            first = false;
        } else {
            cur_doc += d;
        }
        if let Some(&new_id) = old_to_new.get(cur_doc as usize) {
            if new_id != u32::MAX && (!has_prev || new_id > last_new) {
                let delta = if has_prev { new_id - last_new } else { new_id };
                encode_varint(delta, arena);
                last_new = new_id;
                has_prev = true;
            }
        }
    }

    for &old_id in delta_slice {
        if let Some(&new_id) = old_to_new.get(old_id as usize) {
            if new_id != u32::MAX && (!has_prev || new_id > last_new) {
                let delta = if has_prev { new_id - last_new } else { new_id };
                encode_varint(delta, arena);
                last_new = new_id;
                has_prev = true;
            }
        }
    }

    let len = arena.len() - start_off;
    if len == 0 {
        return None;
    }
    if start_off + len > u32::MAX as usize {
        arena.truncate(start_off);
        return None;
    }
    Some(start_off as u32)
}

fn decode_live_into(base: &[u8], delta: &[u32], notes: &[CompactNote], out: &mut Vec<u32>) {
    let mut pos = 0usize;
    let mut cur_doc: u32 = 0;
    let mut first = true;
    while pos < base.len() {
        let Some(d) = decode_varint(base, &mut pos) else {
            break;
        };
        if first {
            cur_doc = d;
            first = false;
        } else {
            cur_doc += d;
        }
        if let Some(n) = notes.get(cur_doc as usize) {
            if !n.deleted {
                out.push(cur_doc);
            }
        }
    }
    for &doc_id in delta {
        if let Some(n) = notes.get(doc_id as usize) {
            if !n.deleted {
                out.push(doc_id);
            }
        }
    }
}

fn intersect_in_place(candidates: &mut Vec<u32>, base: &[u8], delta: &[u32]) {
    let mut write = 0usize;
    let mut ci = 0usize;
    let clen = candidates.len();

    let mut pos = 0usize;
    let mut cur_doc: u32 = 0;
    let mut first = true;
    while ci < clen && pos < base.len() {
        let Some(d) = decode_varint(base, &mut pos) else {
            break;
        };
        if first {
            cur_doc = d;
            first = false;
        } else {
            cur_doc += d;
        }
        while ci < clen && candidates[ci] < cur_doc {
            ci += 1;
        }
        if ci < clen && candidates[ci] == cur_doc {
            candidates[write] = cur_doc;
            write += 1;
            ci += 1;
        }
    }

    let mut di = 0usize;
    while ci < clen && di < delta.len() {
        let d = delta[di];
        let c = candidates[ci];
        if c < d {
            ci += 1;
        } else if d < c {
            di += 1;
        } else {
            candidates[write] = c;
            write += 1;
            ci += 1;
            di += 1;
        }
    }

    candidates.truncate(write);
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::parser::StrSpan;

    fn dummy_note(deleted: bool) -> CompactNote {
        CompactNote {
            rel_path: StrSpan::default(),
            lower_path: StrSpan::default(),
            title: StrSpan::default(),
            lower_title: StrSpan::default(),
            mod_time_ms: 0,
            size: 0,
            content_hash: 0,
            non_ascii_bloom: 0,
            word_count: 0,
            deleted,
        }
    }

    #[test]
    fn flat_directory_intersect_and_compact() {
        let mut builders = HashMap::new();
        fold_doc_ngrams(&mut builders, 0, &[10, 20, 30]);
        fold_doc_ngrams(&mut builders, 1, &[20, 30, 40]);
        fold_doc_ngrams(&mut builders, 2, &[10, 40]);

        let mut idx = InvertedIndex::from_builders(3, builders);
        assert_eq!(idx.base_key_count(), 4);
        assert!(idx.base_dir.windows(2).all(|w| w[0].0 < w[1].0));

        let mut notes = vec![dummy_note(false), dummy_note(false), dummy_note(false)];
        assert_eq!(idx.intersect_live(&[20, 30], &notes), vec![0, 1]);
        assert_eq!(idx.intersect_live(&[10, 40], &notes), vec![2]);
        assert_eq!(idx.intersect_live(&[10, 20, 40], &notes), Vec::<u32>::new());
        assert_eq!(idx.intersect_live(&[999], &notes), Vec::<u32>::new());

        // Tombstone doc 1 and append delta doc 3 with keys [20, 50].
        notes[1].deleted = true;
        notes.push(dummy_note(false));
        idx.add_delta_doc(3, &[20, 50]);
        assert_eq!(idx.intersect_live(&[20], &notes), vec![0, 3]);
        assert_eq!(idx.intersect_live(&[20, 50], &notes), vec![3]);

        // Compact: old docs [0, 1(dead), 2, 3] -> new docs [0, u32::MAX, 1, 2].
        let old_to_new = [0, u32::MAX, 1, 2];
        idx.compact(&old_to_new, 3);
        let live_notes = vec![dummy_note(false), dummy_note(false), dummy_note(false)];
        assert_eq!(idx.delta_entries(), 0);
        assert!(idx.base_dir.windows(2).all(|w| w[0].0 < w[1].0));
        assert_eq!(idx.intersect_live(&[20], &live_notes), vec![0, 2]);
        assert_eq!(idx.intersect_live(&[20, 50], &live_notes), vec![2]);
        assert_eq!(idx.intersect_live(&[10, 40], &live_notes), vec![1]);
        assert_eq!(idx.intersect_live(&[30], &live_notes), vec![0]);
    }
}
