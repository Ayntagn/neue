//! High-performance zero-dependency Zig 0.17.1 native module for MyGo (`modules/textkernel`).
//!
//! Provides:
//! - Single-pass code-block focus & highlight scanner (`ParseCodeFocus`)
//! - Smooth phase-anchored sine-wave polyline builder (`BuildSineWave`)
//! - Exact-allocation line-start offset table (`LineStarts`)
//! - Single-pass CJK-aware line & word statistics (`CountLinesAndCJK`)

const std = @import("std");
const mygo = @import("mygo.zig");
const Allocator = std.mem.Allocator;

pub fn makeKernel() mygo.Error!mygo.Kernel {
    const v = try mygo.allocator.create(NativeKernel);
    v.* = .{};
    return mygo.Kernel.of(v);
}

const NativeKernel = struct {
    pub fn deinit(self: *NativeKernel) void {
        mygo.allocator.destroy(self);
    }

    pub fn parseCodeFocus(
        self: *NativeKernel,
        arena: Allocator,
        info: []const u8,
        code: []const u8,
    ) mygo.Error!mygo.CodeFocusResult {
        _ = self;
        return parseCodeFocusImpl(arena, info, code);
    }

    pub fn buildSineWave(
        self: *NativeKernel,
        arena: Allocator,
        x0: f32,
        x1: f32,
        baseline_y: f32,
        period: f32,
        amplitude: f32,
    ) mygo.Error![]const f32 {
        _ = self;
        return buildSineWaveImpl(arena, x0, x1, baseline_y, period, amplitude);
    }

    pub fn lineStarts(
        self: *NativeKernel,
        arena: Allocator,
        text: []const u8,
    ) mygo.Error![]const i32 {
        _ = self;
        return lineStartsImpl(arena, text);
    }

    pub fn countLinesAndCJK(
        self: *NativeKernel,
        arena: Allocator,
        text: []const u8,
    ) mygo.Error!mygo.TextStats {
        _ = self;
        _ = arena;
        return countLinesAndCJKImpl(text);
    }
};

fn countLogicalLines(code: []const u8) i32 {
    if (code.len == 0) return 0;
    var effective = code;
    if (effective.len > 0 and effective[effective.len - 1] == '\n') {
        effective = effective[0 .. effective.len - 1];
    }
    var lines: i32 = 1;
    for (effective) |b| {
        if (b == '\n') lines += 1;
    }
    return lines;
}

fn isSpaceOrTab(b: u8) bool {
    return b == ' ' or b == '\t';
}

fn isAsciiWhitespace(b: u8) bool {
    return b == ' ' or b == '\t' or b == '\r' or b == '\n';
}

fn parseRangeList(
    arena: Allocator,
    spec: []const u8,
    max_line: i32,
    out: *std.ArrayList(i32),
) Allocator.Error!void {
    if (max_line <= 0) return;
    var it = std.mem.splitScalar(u8, spec, ',');
    while (it.next()) |raw_part| {
        const part = std.mem.trim(u8, raw_part, " \t\r\n");
        if (part.len == 0) continue;

        if (std.mem.indexOfScalar(u8, part, '-')) |dash| {
            const left = std.mem.trim(u8, part[0..dash], " \t");
            const right = std.mem.trim(u8, part[dash + 1 ..], " \t");
            const a = std.fmt.parseInt(i64, left, 10) catch continue;
            const b = std.fmt.parseInt(i64, right, 10) catch continue;
            const lo = @max(@min(a, b), 1);
            const hi = @min(@max(a, b), @as(i64, max_line));
            if (lo <= hi) {
                var ln = lo;
                while (ln <= hi) : (ln += 1) {
                    try out.append(arena, @intCast(ln));
                }
            }
        } else {
            const v = std.fmt.parseInt(i64, part, 10) catch continue;
            if (v >= 1 and v <= @as(i64, max_line)) {
                try out.append(arena, @intCast(v));
            }
        }
    }
}

fn sortAndDedupeI32(arena: Allocator, list: *std.ArrayList(i32)) Allocator.Error![]const i32 {
    if (list.items.len == 0) return &.{};
    std.mem.sort(i32, list.items, {}, std.sort.asc(i32));
    var write: usize = 1;
    var read: usize = 1;
    while (read < list.items.len) : (read += 1) {
        if (list.items[read] != list.items[write - 1]) {
            list.items[write] = list.items[read];
            write += 1;
        }
    }
    list.items.len = write;
    return try arena.dupe(i32, list.items);
}

const DirectiveMatch = struct {
    span_start: i32,
    span_end: i32,
    count: i32,
};

fn matchInlineDirective(line: []const u8, line_base_offset: usize) ?DirectiveMatch {
    const marker = "[!code focus";
    const tag_pos = std.mem.indexOf(u8, line, marker) orelse return null;
    var after = tag_pos + marker.len;
    if (after >= line.len) return null;

    var count: i32 = 1;
    if (line[after] == ']') {
        after += 1;
    } else if (line[after] == ':') {
        after += 1;
        const num_start = after;
        while (after < line.len and line[after] >= '0' and line[after] <= '9') : (after += 1) {}
        if (after == num_start or after >= line.len or line[after] != ']') return null;
        const parsed = std.fmt.parseInt(i64, line[num_start..after], 10) catch return null;
        if (parsed < 1) return null;
        count = @intCast(@min(parsed, 1_000_000));
        after += 1; // skip ']'
    } else {
        return null;
    }

    // Look backward before tag_pos skipping spaces/tabs to find comment opener.
    var pre = tag_pos;
    while (pre > 0 and isSpaceOrTab(line[pre - 1])) : (pre -= 1) {}

    var comment_start: usize = 0;
    var comment_end: usize = line.len;

    if (pre >= 4 and std.mem.eql(u8, line[pre - 4 .. pre], "<!--")) {
        // HTML block comment: must close with -->
        var close_pos = after;
        while (close_pos < line.len and isSpaceOrTab(line[close_pos])) : (close_pos += 1) {}
        if (close_pos + 3 > line.len or !std.mem.eql(u8, line[close_pos .. close_pos + 3], "-->")) {
            return null;
        }
        comment_start = pre - 4;
        comment_end = close_pos + 3;
        while (comment_end < line.len and isSpaceOrTab(line[comment_end])) : (comment_end += 1) {}
    } else if (pre >= 2 and std.mem.eql(u8, line[pre - 2 .. pre], "/*")) {
        // C-style block comment: must close with */
        var close_pos = after;
        while (close_pos < line.len and isSpaceOrTab(line[close_pos])) : (close_pos += 1) {}
        if (close_pos + 2 > line.len or !std.mem.eql(u8, line[close_pos .. close_pos + 2], "*/")) {
            return null;
        }
        comment_start = pre - 2;
        comment_end = close_pos + 2;
        while (comment_end < line.len and isSpaceOrTab(line[comment_end])) : (comment_end += 1) {}
    } else if (pre >= 2 and (std.mem.eql(u8, line[pre - 2 .. pre], "//") or std.mem.eql(u8, line[pre - 2 .. pre], "--"))) {
        // Line comment: only optional whitespace may trail after ']'
        var tail = after;
        while (tail < line.len and isSpaceOrTab(line[tail])) : (tail += 1) {}
        if (tail != line.len) return null;
        comment_start = pre - 2;
        comment_end = line.len;
    } else if (pre >= 1 and (line[pre - 1] == '#' or line[pre - 1] == ';')) {
        var tail = after;
        while (tail < line.len and isSpaceOrTab(line[tail])) : (tail += 1) {}
        if (tail != line.len) return null;
        comment_start = pre - 1;
        comment_end = line.len;
    } else {
        return null;
    }

    // Consume horizontal whitespace immediately preceding the comment opener.
    var span_start = comment_start;
    while (span_start > 0 and isSpaceOrTab(line[span_start - 1])) : (span_start -= 1) {}

    return .{
        .span_start = @intCast(line_base_offset + span_start),
        .span_end = @intCast(line_base_offset + comment_end),
        .count = count,
    };
}

fn parseCodeFocusImpl(
    arena: Allocator,
    info: []const u8,
    code: []const u8,
) mygo.Error!mygo.CodeFocusResult {
    const line_count = countLogicalLines(code);
    if (line_count == 0) {
        return .{};
    }

    var focus_list: std.ArrayList(i32) = .empty;
    var highlight_list: std.ArrayList(i32) = .empty;
    var spans: std.ArrayList(mygo.ByteSpan) = .empty;

    // 1. Parse fence meta info: `focus=5-6,9,18-19` and `{1,3-5}`
    var idx: usize = 0;
    while (idx < info.len) {
        while (idx < info.len and isAsciiWhitespace(info[idx])) : (idx += 1) {}
        if (idx >= info.len) break;

        if (info[idx] == '{') {
            if (std.mem.indexOfScalarPos(u8, info, idx + 1, '}')) |close_idx| {
                try parseRangeList(arena, info[idx + 1 .. close_idx], line_count, &highlight_list);
                idx = close_idx + 1;
                continue;
            }
        }

        const tok_start = idx;
        while (idx < info.len and !isAsciiWhitespace(info[idx])) : (idx += 1) {}
        const tok = info[tok_start..idx];

        if (tok.len > 6 and std.ascii.eqlIgnoreCase(tok[0..6], "focus=")) {
            try parseRangeList(arena, tok[6..], line_count, &focus_list);
        } else if (tok.len >= 3 and tok[0] == '{' and tok[tok.len - 1] == '}') {
            try parseRangeList(arena, tok[1 .. tok.len - 1], line_count, &highlight_list);
        }
    }

    // 2. Single-pass scan over code bytes for inline [!code focus] / [!code focus:N] directives.
    var pos: usize = 0;
    var line_no: i32 = 1;
    while (pos < code.len) {
        const nl = std.mem.indexOfScalarPos(u8, code, pos, '\n');
        const raw_end = nl orelse code.len;
        const line_end = if (raw_end > pos and code[raw_end - 1] == '\r') raw_end - 1 else raw_end;
        const line = code[pos..line_end];

        if (matchInlineDirective(line, pos)) |m| {
            try spans.append(arena, .{ .start = m.span_start, .end = m.span_end });
            const end_line = @min(line_no + m.count - 1, line_count);
            var ln = line_no;
            while (ln <= end_line) : (ln += 1) {
                try focus_list.append(arena, ln);
            }
        }

        if (nl) |nl_pos| {
            pos = nl_pos + 1;
            if (pos >= code.len) break; // trailing newline does not start a phantom line
            line_no += 1;
        } else {
            break;
        }
    }

    const final_focus = try sortAndDedupeI32(arena, &focus_list);
    const final_highlight = try sortAndDedupeI32(arena, &highlight_list);
    const final_spans: []const mygo.ByteSpan = if (spans.items.len > 0)
        try arena.dupe(mygo.ByteSpan, spans.items)
    else
        &.{};

    return .{
        .focus_lines = final_focus,
        .highlight_lines = final_highlight,
        .directive_spans = final_spans,
    };
}

fn buildSineWaveImpl(
    arena: Allocator,
    x0: f32,
    x1: f32,
    baseline_y: f32,
    period: f32,
    amplitude: f32,
) mygo.Error![]const f32 {
    if (!std.math.isFinite(x0) or
        !std.math.isFinite(x1) or
        !std.math.isFinite(baseline_y) or
        !std.math.isFinite(period) or
        !std.math.isFinite(amplitude))
    {
        return &.{};
    }
    if (!(x1 > x0) or !(period > 0.0)) {
        return &.{};
    }
    const span: f64 = @as(f64, x1) - @as(f64, x0);
    const step: f64 = @max(@as(f64, period) / 8.0, 0.5);
    if (!std.math.isFinite(span) or !std.math.isFinite(step) or !(step > 0.0)) {
        return &.{};
    }
    const max_steps: usize = 65536;
    const max_samples: usize = max_steps + 1;
    const raw_samples: f64 = @ceil(span / step) + 1.0;
    if (!std.math.isFinite(raw_samples)) {
        return &.{};
    }
    const clamped_samples: f64 = std.math.clamp(
        raw_samples,
        2.0,
        @as(f64, @floatFromInt(max_samples)),
    );
    const num_points: usize = @intFromFloat(clamped_samples);
    const n_steps: usize = num_points - 1;

    const out = try arena.alloc(f32, num_points * 2);
    const omega: f64 = (2.0 * std.math.pi) / @as(f64, period);
    const x0_f64: f64 = @as(f64, x0);
    const base_f64: f64 = @as(f64, baseline_y);
    const amp_f64: f64 = @as(f64, amplitude);

    var i: usize = 0;
    while (i < num_points) : (i += 1) {
        const dx: f64 = if (i == n_steps) span else @min(@as(f64, @floatFromInt(i)) * step, span);
        const x: f32 = if (i == n_steps) x1 else @floatCast(x0_f64 + dx);
        const y: f32 = @floatCast(base_f64 + amp_f64 * @sin(omega * dx));
        out[i * 2] = x;
        out[i * 2 + 1] = y;
    }
    return out;
}

fn lineStartsImpl(arena: Allocator, text: []const u8) mygo.Error![]const i32 {
    // Pass 1: count newlines for exact single allocation.
    var nl_count: usize = 0;
    for (text) |b| {
        if (b == '\n') nl_count += 1;
    }

    const out = try arena.alloc(i32, nl_count + 1);
    out[0] = 0;
    var write: usize = 1;
    for (text, 0..) |b, i| {
        if (b == '\n') {
            out[write] = @intCast(i + 1);
            write += 1;
        }
    }
    return out;
}

fn isCJKCodepoint(cp: u21) bool {
    return (cp >= 0x4E00 and cp <= 0x9FFF) or
        (cp >= 0x3400 and cp <= 0x4DBF) or
        (cp >= 0xF900 and cp <= 0xFAFF) or
        (cp >= 0x3040 and cp <= 0x30FF) or
        (cp >= 0xAC00 and cp <= 0xD7AF);
}

fn isNonAsciiWordCodepoint(cp: u21) bool {
    // Common non-ASCII word blocks (Latin extended, Greek, Cyrillic, Hebrew, Arabic, Devanagari, Thai, etc.).
    return (cp >= 0x00C0 and cp <= 0x02AF and cp != 0x00D7 and cp != 0x00F7) or
        (cp >= 0x0370 and cp <= 0x052F) or
        (cp >= 0x0590 and cp <= 0x06FF) or
        (cp >= 0x0900 and cp <= 0x0E7F) or
        (cp >= 0x1E00 and cp <= 0x1FFF);
}

fn countLinesAndCJKImpl(text: []const u8) mygo.TextStats {
    if (text.len == 0) {
        return .{ .line_count = 0, .cjk_count = 0, .word_count = 0 };
    }

    var lines: i32 = 1;
    var cjk: i32 = 0;
    var words: i32 = 0;
    var in_word = false;

    var i: usize = 0;
    while (i < text.len) {
        const b = text[i];
        if (b < 0x80) {
            if (b == '\n') {
                lines += 1;
                in_word = false;
            } else if ((b >= 'a' and b <= 'z') or (b >= 'A' and b <= 'Z') or (b >= '0' and b <= '9')) {
                if (!in_word) {
                    words += 1;
                    in_word = true;
                }
            } else {
                in_word = false;
            }
            i += 1;
            continue;
        }

        const seq_len = std.unicode.utf8ByteSequenceLength(b) catch {
            in_word = false;
            i += 1;
            continue;
        };
        if (i + seq_len > text.len) {
            in_word = false;
            break;
        }
        const cp = std.unicode.utf8Decode(text[i .. i + seq_len]) catch {
            in_word = false;
            i += 1;
            continue;
        };
        if (isCJKCodepoint(cp)) {
            cjk += 1;
            words += 1;
            in_word = false;
        } else if (isNonAsciiWordCodepoint(cp)) {
            if (!in_word) {
                words += 1;
                in_word = true;
            }
        } else {
            in_word = false;
        }
        i += seq_len;
    }

    return .{
        .line_count = lines,
        .cjk_count = cjk,
        .word_count = words,
    };
}
