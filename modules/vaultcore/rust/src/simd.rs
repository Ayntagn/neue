use crate::mygo::{Error, VaultcoreError, VectorHit};
use std::cmp::Ordering;

/// SIMD-accelerated (ARM NEON on aarch64, unrolled scalar elsewhere) cosine Top-K
/// over a zero-copy little-endian f32 matrix of shape [N, dims].
pub fn top_k_cosine(
    query: &[f32],
    corpus_bytes: &[u8],
    dims: i32,
    k: i32,
) -> Result<Vec<VectorHit>, Error> {
    if dims <= 0 || query.len() != dims as usize {
        return Err(VaultcoreError::InvalidDims.into());
    }
    let dims_usize = dims as usize;
    let row_bytes = dims_usize
        .checked_mul(4)
        .ok_or_else(|| Error::from(VaultcoreError::InvalidDims))?;
    if corpus_bytes.len() % row_bytes != 0 {
        return Err(VaultcoreError::InvalidDims.into());
    }
    if k <= 0 || corpus_bytes.is_empty() {
        return Ok(Vec::new());
    }

    let n = corpus_bytes.len() / row_bytes;
    let k_usize = (k as usize).min(n);

    let q_norm_sq = dot_self_f32(query);
    if q_norm_sq <= 0.0 || !q_norm_sq.is_finite() {
        return Ok(Vec::new());
    }
    let inv_q_norm = 1.0f32 / q_norm_sq.sqrt();

    // Check 4-byte alignment so we can view corpus directly as &[f32] on little-endian hosts
    // with zero copy! (native.NewBuffer allocates via libc malloc, which is 16-byte aligned on macOS/Linux).
    #[cfg(target_endian = "little")]
    let aligned_f32: Option<&[f32]> = if (corpus_bytes.as_ptr() as usize) % std::mem::align_of::<f32>() == 0 {
        Some(unsafe { std::slice::from_raw_parts(corpus_bytes.as_ptr() as *const f32, n * dims_usize) })
    } else {
        None
    };
    #[cfg(not(target_endian = "little"))]
    let aligned_f32: Option<&[f32]> = None;

    let threads = std::thread::available_parallelism()
        .map(|p| p.get())
        .unwrap_or(1)
        .min(8);

    if let Some(corpus_f32) = aligned_f32 {
        if n >= 1024 && threads > 1 {
            let chunk_rows = (n + threads - 1) / threads;
            let mut partials: Vec<Vec<VectorHit>> = std::thread::scope(|s| {
                let mut handles = Vec::with_capacity(threads);
                for t in 0..threads {
                    let start = t * chunk_rows;
                    if start >= n {
                        break;
                    }
                    let end = (start + chunk_rows).min(n);
                    let slice = &corpus_f32[start * dims_usize..end * dims_usize];
                    handles.push(s.spawn(move || {
                        score_chunk_f32(query, inv_q_norm, slice, dims_usize, start, k_usize)
                    }));
                }
                handles
                    .into_iter()
                    .map(|h| h.join().unwrap_or_default())
                    .collect()
            });
            let mut merged = Vec::with_capacity(partials.len() * k_usize);
            for mut p in partials.drain(..) {
                merged.append(&mut p);
            }
            sort_and_truncate(&mut merged, k_usize);
            return Ok(merged);
        }
        return Ok(score_chunk_f32(query, inv_q_norm, corpus_f32, dims_usize, 0, k_usize));
    }

    // Unaligned / big-endian fallback path
    let mut row_buf = vec![0.0f32; dims_usize];
    let mut hits: Vec<VectorHit> = Vec::with_capacity(k_usize + 1);
    for row_idx in 0..n {
        let base = row_idx * row_bytes;
        for d in 0..dims_usize {
            let off = base + d * 4;
            row_buf[d] = f32::from_le_bytes([
                corpus_bytes[off],
                corpus_bytes[off + 1],
                corpus_bytes[off + 2],
                corpus_bytes[off + 3],
            ]);
        }
        let score = cosine_row_f32(query, &row_buf, inv_q_norm);
        push_top_k(&mut hits, VectorHit { index: row_idx as i32, score }, k_usize);
    }
    sort_and_truncate(&mut hits, k_usize);
    Ok(hits)
}

fn score_chunk_f32(
    query: &[f32],
    inv_q_norm: f32,
    corpus: &[f32],
    dims: usize,
    base_row: usize,
    k: usize,
) -> Vec<VectorHit> {
    let rows = corpus.len() / dims;
    let mut hits: Vec<VectorHit> = Vec::with_capacity(k + 1);
    let mut min_score = f32::NEG_INFINITY;

    for i in 0..rows {
        let row = &corpus[i * dims..(i + 1) * dims];
        let score = cosine_row_f32(query, row, inv_q_norm);
        if hits.len() < k || score > min_score {
            push_top_k(
                &mut hits,
                VectorHit {
                    index: (base_row + i) as i32,
                    score,
                },
                k,
            );
            if hits.len() == k {
                min_score = hits[k - 1].score;
            }
        }
    }
    sort_and_truncate(&mut hits, k);
    hits
}

#[inline]
fn push_top_k(hits: &mut Vec<VectorHit>, item: VectorHit, k: usize) {
    if hits.len() < k {
        hits.push(item);
        if hits.len() == k {
            hits.sort_by(cmp_hit_desc);
        }
        return;
    }
    if cmp_hit_desc(&item, &hits[k - 1]) == Ordering::Less {
        hits[k - 1] = item;
        // Insertion bubble up (k is typically small: 5..50)
        let mut idx = k - 1;
        while idx > 0 && cmp_hit_desc(&hits[idx], &hits[idx - 1]) == Ordering::Less {
            hits.swap(idx, idx - 1);
            idx -= 1;
        }
    }
}

fn sort_and_truncate(hits: &mut Vec<VectorHit>, k: usize) {
    hits.sort_by(cmp_hit_desc);
    hits.truncate(k);
}

#[inline]
fn cmp_hit_desc(a: &VectorHit, b: &VectorHit) -> Ordering {
    b.score
        .total_cmp(&a.score)
        .then_with(|| a.index.cmp(&b.index))
}

#[inline]
fn dot_self_f32(a: &[f32]) -> f32 {
    #[cfg(target_arch = "aarch64")]
    {
        return unsafe { dot_self_neon(a) };
    }
    #[cfg(not(target_arch = "aarch64"))]
    {
        let mut sum = 0.0f32;
        for &v in a {
            sum += v * v;
        }
        sum
    }
}

#[inline]
fn cosine_row_f32(query: &[f32], row: &[f32], inv_q_norm: f32) -> f32 {
    let (dot, r_norm_sq) = dot_and_norm_f32(query, row);
    if r_norm_sq <= 0.0 || !r_norm_sq.is_finite() {
        return 0.0;
    }
    dot * inv_q_norm / r_norm_sq.sqrt()
}

#[inline]
fn dot_and_norm_f32(a: &[f32], b: &[f32]) -> (f32, f32) {
    #[cfg(target_arch = "aarch64")]
    {
        return unsafe { dot_and_norm_neon(a, b) };
    }
    #[cfg(not(target_arch = "aarch64"))]
    {
        let n = a.len();
        let mut d0 = 0.0f32;
        let mut d1 = 0.0f32;
        let mut d2 = 0.0f32;
        let mut d3 = 0.0f32;
        let mut n0 = 0.0f32;
        let mut n1 = 0.0f32;
        let mut n2 = 0.0f32;
        let mut n3 = 0.0f32;
        let mut i = 0usize;
        while i + 4 <= n {
            let b0 = b[i];
            let b1 = b[i + 1];
            let b2 = b[i + 2];
            let b3 = b[i + 3];
            d0 += a[i] * b0;
            d1 += a[i + 1] * b1;
            d2 += a[i + 2] * b2;
            d3 += a[i + 3] * b3;
            n0 += b0 * b0;
            n1 += b1 * b1;
            n2 += b2 * b2;
            n3 += b3 * b3;
            i += 4;
        }
        let mut dot = (d0 + d1) + (d2 + d3);
        let mut norm = (n0 + n1) + (n2 + n3);
        while i < n {
            let bi = b[i];
            dot += a[i] * bi;
            norm += bi * bi;
            i += 1;
        }
        (dot, norm)
    }
}

#[cfg(target_arch = "aarch64")]
#[target_feature(enable = "neon")]
unsafe fn dot_self_neon(a: &[f32]) -> f32 {
    use std::arch::aarch64::*;
    let n = a.len();
    let ptr = a.as_ptr();
    let mut acc0 = vdupq_n_f32(0.0);
    let mut acc1 = vdupq_n_f32(0.0);
    let mut i = 0usize;
    while i + 8 <= n {
        let v0 = vld1q_f32(ptr.add(i));
        let v1 = vld1q_f32(ptr.add(i + 4));
        acc0 = vfmaq_f32(acc0, v0, v0);
        acc1 = vfmaq_f32(acc1, v1, v1);
        i += 8;
    }
    acc0 = vaddq_f32(acc0, acc1);
    while i + 4 <= n {
        let v0 = vld1q_f32(ptr.add(i));
        acc0 = vfmaq_f32(acc0, v0, v0);
        i += 4;
    }
    let mut sum = vaddvq_f32(acc0);
    while i < n {
        let v = *ptr.add(i);
        sum += v * v;
        i += 1;
    }
    sum
}

/// 4-way unrolled ARM NEON FMA kernel: processes 16 f32 elements per iteration
/// computing dot(a, b) and ||b||^2 in a single pass over memory.
#[cfg(target_arch = "aarch64")]
#[target_feature(enable = "neon")]
unsafe fn dot_and_norm_neon(a: &[f32], b: &[f32]) -> (f32, f32) {
    use std::arch::aarch64::*;
    let n = a.len();
    let pa = a.as_ptr();
    let pb = b.as_ptr();

    let mut d0 = vdupq_n_f32(0.0);
    let mut d1 = vdupq_n_f32(0.0);
    let mut d2 = vdupq_n_f32(0.0);
    let mut d3 = vdupq_n_f32(0.0);

    let mut n0 = vdupq_n_f32(0.0);
    let mut n1 = vdupq_n_f32(0.0);
    let mut n2 = vdupq_n_f32(0.0);
    let mut n3 = vdupq_n_f32(0.0);

    let mut i = 0usize;
    while i + 16 <= n {
        let a0 = vld1q_f32(pa.add(i));
        let b0 = vld1q_f32(pb.add(i));
        let a1 = vld1q_f32(pa.add(i + 4));
        let b1 = vld1q_f32(pb.add(i + 4));
        let a2 = vld1q_f32(pa.add(i + 8));
        let b2 = vld1q_f32(pb.add(i + 8));
        let a3 = vld1q_f32(pa.add(i + 12));
        let b3 = vld1q_f32(pb.add(i + 12));

        d0 = vfmaq_f32(d0, a0, b0);
        n0 = vfmaq_f32(n0, b0, b0);
        d1 = vfmaq_f32(d1, a1, b1);
        n1 = vfmaq_f32(n1, b1, b1);
        d2 = vfmaq_f32(d2, a2, b2);
        n2 = vfmaq_f32(n2, b2, b2);
        d3 = vfmaq_f32(d3, a3, b3);
        n3 = vfmaq_f32(n3, b3, b3);
        i += 16;
    }

    d0 = vaddq_f32(vaddq_f32(d0, d1), vaddq_f32(d2, d3));
    n0 = vaddq_f32(vaddq_f32(n0, n1), vaddq_f32(n2, n3));

    while i + 4 <= n {
        let av = vld1q_f32(pa.add(i));
        let bv = vld1q_f32(pb.add(i));
        d0 = vfmaq_f32(d0, av, bv);
        n0 = vfmaq_f32(n0, bv, bv);
        i += 4;
    }

    let mut dot = vaddvq_f32(d0);
    let mut norm = vaddvq_f32(n0);
    while i < n {
        let av = *pa.add(i);
        let bv = *pb.add(i);
        dot += av * bv;
        norm += bv * bv;
        i += 1;
    }
    (dot, norm)
}

/// Fast SIMD-accelerated first-byte + last-byte prefilter substring finder.
/// Uses ARM NEON 16-byte parallel comparison on aarch64 for blazing-fast corpus scanning.
#[inline]
pub fn find_bytes(haystack: &[u8], needle: &[u8]) -> Option<usize> {
    let nlen = needle.len();
    let hlen = haystack.len();
    if nlen == 0 {
        return Some(0);
    }
    if nlen > hlen {
        return None;
    }
    if nlen == 1 {
        return find_byte(haystack, needle[0]);
    }
    #[cfg(target_arch = "aarch64")]
    {
        return unsafe { find_bytes_neon(haystack, needle) };
    }
    #[cfg(not(target_arch = "aarch64"))]
    {
        find_bytes_scalar(haystack, needle)
    }
}

#[inline]
fn find_byte(haystack: &[u8], b: u8) -> Option<usize> {
    haystack.iter().position(|&x| x == b)
}

#[cfg(not(target_arch = "aarch64"))]
#[inline]
fn find_bytes_scalar(haystack: &[u8], needle: &[u8]) -> Option<usize> {
    let first = needle[0];
    let last = needle[needle.len() - 1];
    let last_off = needle.len() - 1;
    let limit = haystack.len() - needle.len();
    let mut i = 0;
    while i <= limit {
        if haystack[i] == first && haystack[i + last_off] == last && &haystack[i..i + needle.len()] == needle {
            return Some(i);
        }
        i += 1;
    }
    None
}

#[cfg(target_arch = "aarch64")]
#[target_feature(enable = "neon")]
unsafe fn find_bytes_neon(haystack: &[u8], needle: &[u8]) -> Option<usize> {
    use std::arch::aarch64::*;
    let nlen = needle.len();
    let last_off = nlen - 1;
    let limit = haystack.len() - nlen;
    let first_b = needle[0];
    let last_b = needle[last_off];
    let v_first = vdupq_n_u8(first_b);
    let v_last = vdupq_n_u8(last_b);
    let ptr = haystack.as_ptr();

    let mut i = 0usize;
    while i + 16 <= limit + 1 {
        let c_first = vld1q_u8(ptr.add(i));
        let c_last = vld1q_u8(ptr.add(i + last_off));
        let eq = vandq_u8(vceqq_u8(c_first, v_first), vceqq_u8(c_last, v_last));
        // Quick 16-byte zero check using horizontal max
        if vmaxvq_u8(eq) != 0 {
            let mut lanes = [0u8; 16];
            vst1q_u8(lanes.as_mut_ptr(), eq);
            for (k, &m) in lanes.iter().enumerate() {
                if m != 0 {
                    let pos = i + k;
                    if &haystack[pos..pos + nlen] == needle {
                        return Some(pos);
                    }
                }
            }
        }
        i += 16;
    }
    while i <= limit {
        if *ptr.add(i) == first_b && *ptr.add(i + last_off) == last_b && &haystack[i..i + nlen] == needle {
            return Some(i);
        }
        i += 1;
    }
    None
}

/// Zero-allocation SIMD-accelerated case-insensitive ASCII substring finder.
/// `lower_needle` MUST be pure ASCII and already lowercased.
#[inline]
pub fn find_bytes_ascii_ci(haystack: &[u8], lower_needle: &[u8]) -> Option<usize> {
    let nlen = lower_needle.len();
    let hlen = haystack.len();
    if nlen == 0 {
        return Some(0);
    }
    if nlen > hlen {
        return None;
    }
    if nlen == 1 {
        let first = lower_needle[0];
        let mask = if first.is_ascii_lowercase() { 0x20u8 } else { 0x00u8 };
        return haystack.iter().position(|&b| (b | mask) == first);
    }
    #[cfg(target_arch = "aarch64")]
    {
        return unsafe { find_bytes_ascii_ci_neon(haystack, lower_needle) };
    }
    #[cfg(not(target_arch = "aarch64"))]
    {
        find_bytes_ascii_ci_scalar(haystack, lower_needle)
    }
}

#[cfg(not(target_arch = "aarch64"))]
#[inline]
fn find_bytes_ascii_ci_scalar(haystack: &[u8], lower_needle: &[u8]) -> Option<usize> {
    let nlen = lower_needle.len();
    let last_off = nlen - 1;
    let first = lower_needle[0];
    let last = lower_needle[last_off];
    let first_mask = if first.is_ascii_lowercase() { 0x20u8 } else { 0x00u8 };
    let last_mask = if last.is_ascii_lowercase() { 0x20u8 } else { 0x00u8 };
    let limit = haystack.len() - nlen;
    let mut i = 0;
    while i <= limit {
        if (haystack[i] | first_mask) == first
            && (haystack[i + last_off] | last_mask) == last
            && haystack[i..i + nlen].eq_ignore_ascii_case(lower_needle)
        {
            return Some(i);
        }
        i += 1;
    }
    None
}

#[cfg(target_arch = "aarch64")]
#[target_feature(enable = "neon")]
unsafe fn find_bytes_ascii_ci_neon(haystack: &[u8], lower_needle: &[u8]) -> Option<usize> {
    use std::arch::aarch64::*;
    let nlen = lower_needle.len();
    let last_off = nlen - 1;
    let limit = haystack.len() - nlen;
    let first_b = lower_needle[0];
    let last_b = lower_needle[last_off];
    let first_mask = if first_b.is_ascii_lowercase() { 0x20u8 } else { 0x00u8 };
    let last_mask = if last_b.is_ascii_lowercase() { 0x20u8 } else { 0x00u8 };
    let v_first = vdupq_n_u8(first_b);
    let v_last = vdupq_n_u8(last_b);
    let v_first_mask = vdupq_n_u8(first_mask);
    let v_last_mask = vdupq_n_u8(last_mask);
    let ptr = haystack.as_ptr();

    let mut i = 0usize;
    while i + 16 <= limit + 1 {
        let c_first = vorrq_u8(vld1q_u8(ptr.add(i)), v_first_mask);
        let c_last = vorrq_u8(vld1q_u8(ptr.add(i + last_off)), v_last_mask);
        let eq = vandq_u8(vceqq_u8(c_first, v_first), vceqq_u8(c_last, v_last));
        if vmaxvq_u8(eq) != 0 {
            let mut lanes = [0u8; 16];
            vst1q_u8(lanes.as_mut_ptr(), eq);
            for (k, &m) in lanes.iter().enumerate() {
                if m != 0 {
                    let pos = i + k;
                    if haystack[pos..pos + nlen].eq_ignore_ascii_case(lower_needle) {
                        return Some(pos);
                    }
                }
            }
        }
        i += 16;
    }
    while i <= limit {
        if (*ptr.add(i) | first_mask) == first_b
            && (*ptr.add(i + last_off) | last_mask) == last_b
            && haystack[i..i + nlen].eq_ignore_ascii_case(lower_needle)
        {
            return Some(i);
        }
        i += 1;
    }
    None
}
