package textkernel

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
)

func normalizeFocusResult(r CodeFocusResult) CodeFocusResult {
	if len(r.FocusLines) == 0 {
		r.FocusLines = nil
	}
	if len(r.HighlightLines) == 0 {
		r.HighlightLines = nil
	}
	if len(r.DirectiveSpans) == 0 {
		r.DirectiveSpans = nil
	}
	return r
}

func TestTextKernelNativeLoadsOnHost(t *testing.T) {
	k, isNative, err := OpenKernel()
	if err != nil {
		t.Fatalf("OpenKernel: %v", err)
	}
	if !isNative {
		t.Fatal("expected Zig native module to load on host darwin/arm64, got pure-Go fallback")
	}
	if k == nil {
		t.Fatal("nil kernel")
	}
	if !IsNative() {
		t.Fatal("expected IsNative() == true")
	}
}

func TestParseCodeFocusParity(t *testing.T) {
	zigK, isNative, err := OpenKernel()
	if err != nil || !isNative {
		t.Fatalf("OpenKernel native=%v err=%v", isNative, err)
	}
	goK := NewPureGoKernel()

	cases := []struct {
		name          string
		info          string
		code          string
		wantFocus     []int32
		wantHighlight []int32
		wantHidden    []string
	}{
		{
			name:          "empty",
			info:          "zig focus=1-3 {1,2}",
			code:          "",
			wantFocus:     nil,
			wantHighlight: nil,
			wantHidden:    nil,
		},
		{
			name: "fence_meta_focus_and_highlight",
			info: "zig focus=2-3,5 {1,4-5}",
			code: strings.Join([]string{
				"const a = 1;",
				"const b = 2;",
				"const c = 3;",
				"const d = 4;",
				"const e = 5;",
			}, "\n") + "\n",
			wantFocus:     []int32{2, 3, 5},
			wantHighlight: []int32{1, 4, 5},
			wantHidden:    nil,
		},
		{
			name: "all_six_comment_styles_and_counts",
			info: "mixed focus=1 {9}",
			code: strings.Join([]string{
				"line 1 plain",
				"x := 1 // [!code focus]",
				"y = 2   # [!code focus:2]",
				"z = 3",
				"SELECT 1 -- [!code focus]",
				"mov ax, bx ; [!code focus]",
				"int v = 4; /* [!code focus:2] */",
				"int w = 5;",
				"<div>hi</div> <!-- [!code focus] -->",
				"tail",
			}, "\n"),
			wantFocus:     []int32{1, 2, 3, 4, 5, 6, 7, 8, 9},
			wantHighlight: []int32{9},
			wantHidden: []string{
				" // [!code focus]",
				"   # [!code focus:2]",
				" -- [!code focus]",
				" ; [!code focus]",
				" /* [!code focus:2] */",
				" <!-- [!code focus] -->",
			},
		},
		{
			name: "crlf_and_clamping_and_invalid_directives",
			info: "go focus=99,2-1 {1, 3-100}",
			code: "a() // [!code focus:99]\r\nb() // [!code focus:0]\r\nc() /* [!code focus] unclosed\r\n",
			// line 1..3 from inline :99 clamped to 3, plus fence focus 1-2
			wantFocus:     []int32{1, 2, 3},
			wantHighlight: []int32{1, 3},
			wantHidden:    []string{" // [!code focus:99]"},
		},
		{
			name:          "standalone_comment_line_and_trailing_code_rejected",
			info:          "js",
			code:          "  // [!code focus]\nfoo() // [!code focus] extra\nbar() /* [!code focus] */\n",
			wantFocus:     []int32{1, 3},
			wantHighlight: nil,
			wantHidden:    []string{"  // [!code focus]", " /* [!code focus] */"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			zRes, err := zigK.ParseCodeFocus(tc.info, tc.code)
			if err != nil {
				t.Fatalf("zig ParseCodeFocus: %v", err)
			}
			gRes, err := goK.ParseCodeFocus(tc.info, tc.code)
			if err != nil {
				t.Fatalf("go ParseCodeFocus: %v", err)
			}
			zRes = normalizeFocusResult(zRes)
			gRes = normalizeFocusResult(gRes)
			if !reflect.DeepEqual(zRes, gRes) {
				t.Fatalf("parity mismatch:\nzig=%+v\ngo =%+v", zRes, gRes)
			}
			if !reflect.DeepEqual(zRes.FocusLines, tc.wantFocus) {
				t.Fatalf("FocusLines=%v, want %v", zRes.FocusLines, tc.wantFocus)
			}
			if !reflect.DeepEqual(zRes.HighlightLines, tc.wantHighlight) {
				t.Fatalf("HighlightLines=%v, want %v", zRes.HighlightLines, tc.wantHighlight)
			}
			var gotHidden []string
			for _, sp := range zRes.DirectiveSpans {
				gotHidden = append(gotHidden, tc.code[sp.Start:sp.End])
			}
			if !reflect.DeepEqual(gotHidden, tc.wantHidden) {
				t.Fatalf("DirectiveSpans substrings=%q, want %q", gotHidden, tc.wantHidden)
			}
		})
	}
}

func TestBuildSineWaveParity(t *testing.T) {
	zigK, isNative, err := OpenKernel()
	if err != nil || !isNative {
		t.Fatalf("OpenKernel native=%v err=%v", isNative, err)
	}
	goK := NewPureGoKernel()

	for _, tc := range []struct {
		x0, x1, base, period, amp float32
	}{
		{0, 0, 10, 6, 1.1},
		{10, 5, 10, 6, 1.1},
		{10, 50, 10, 0, 1.1},
		{12.5, 96.25, 24.5, 6.0, 1.1},
		{0, 240, 100, 3.5, 0.9},
	} {
		zPts, err := zigK.BuildSineWave(tc.x0, tc.x1, tc.base, tc.period, tc.amp)
		if err != nil {
			t.Fatalf("zig BuildSineWave: %v", err)
		}
		gPts, err := goK.BuildSineWave(tc.x0, tc.x1, tc.base, tc.period, tc.amp)
		if err != nil {
			t.Fatalf("go BuildSineWave: %v", err)
		}
		if len(zPts) != len(gPts) {
			t.Fatalf("len mismatch: zig=%d go=%d", len(zPts), len(gPts))
		}
		if len(zPts) > 0 {
			if zPts[0] != tc.x0 || zPts[len(zPts)-2] != tc.x1 {
				t.Fatalf("endpoints=(%v..%v), want (%v..%v)", zPts[0], zPts[len(zPts)-2], tc.x0, tc.x1)
			}
			// Phase anchored to x0 => y(x0) == baselineY
			if math.Abs(float64(zPts[1]-tc.base)) > 1e-5 {
				t.Fatalf("y(x0)=%v, want %v", zPts[1], tc.base)
			}
		}
		for i := range zPts {
			if diff := math.Abs(float64(zPts[i] - gPts[i])); diff > 1e-4 {
				t.Fatalf("idx=%d zig=%v go=%v diff=%v", i, zPts[i], gPts[i], diff)
			}
		}
	}
}

func TestBuildSineWaveNonFiniteAndExtremeSpans(t *testing.T) {
	zigK, isNative, err := OpenKernel()
	if err != nil || !isNative {
		t.Fatalf("OpenKernel native=%v err=%v", isNative, err)
	}
	goK := NewPureGoKernel()

	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))

	nonFiniteCases := []struct {
		name                      string
		x0, x1, base, period, amp float32
	}{
		{"x0_nan", nan, 100, 10, 6, 1},
		{"x1_nan", 0, nan, 10, 6, 1},
		{"base_nan", 0, 100, nan, 6, 1},
		{"period_nan", 0, 100, 10, nan, 1},
		{"amp_nan", 0, 100, 10, 6, nan},
		{"x1_pos_inf", 0, posInf, 10, 6, 1},
		{"x0_neg_inf", negInf, 100, 10, 6, 1},
		{"x0_neg_inf_x1_pos_inf", negInf, posInf, 10, 6, 1},
		{"base_pos_inf", 0, 100, posInf, 6, 1},
		{"base_neg_inf", 0, 100, negInf, 6, 1},
		{"period_pos_inf", 0, 100, 10, posInf, 1},
		{"amp_pos_inf", 0, 100, 10, 6, posInf},
		{"amp_neg_inf", 0, 100, 10, 6, negInf},
	}

	for _, tc := range nonFiniteCases {
		t.Run(tc.name, func(t *testing.T) {
			zPts, err := zigK.BuildSineWave(tc.x0, tc.x1, tc.base, tc.period, tc.amp)
			if err != nil {
				t.Fatalf("zig BuildSineWave error: %v", err)
			}
			gPts, err := goK.BuildSineWave(tc.x0, tc.x1, tc.base, tc.period, tc.amp)
			if err != nil {
				t.Fatalf("go BuildSineWave error: %v", err)
			}
			if len(zPts) != 0 || len(gPts) != 0 {
				t.Fatalf("expected empty slice for non-finite input, got zig=%d go=%d", len(zPts), len(gPts))
			}
		})
	}

	// Huge finite spans must clamp cleanly to max_samples (65537 points = 131074 floats)
	// without trapping in @intFromFloat.
	for _, tc := range []struct {
		name   string
		x0, x1 float32
	}{
		{"span_1e30", 0, 1e30},
		{"span_neg_to_pos_1e30", -1e30, 1e30},
		{"span_max_f32", -3e38, 3e38},
	} {
		t.Run(tc.name, func(t *testing.T) {
			zPts, err := zigK.BuildSineWave(tc.x0, tc.x1, 10, 6, 1.5)
			if err != nil {
				t.Fatalf("zig BuildSineWave: %v", err)
			}
			gPts, err := goK.BuildSineWave(tc.x0, tc.x1, 10, 6, 1.5)
			if err != nil {
				t.Fatalf("go BuildSineWave: %v", err)
			}
			const wantLen = (65536 + 1) * 2
			if len(zPts) != wantLen || len(gPts) != wantLen {
				t.Fatalf("len zig=%d go=%d, want %d", len(zPts), len(gPts), wantLen)
			}
			if zPts[0] != tc.x0 || zPts[len(zPts)-2] != tc.x1 {
				t.Fatalf("endpoints=(%v..%v), want (%v..%v)", zPts[0], zPts[len(zPts)-2], tc.x0, tc.x1)
			}
			for i, v := range zPts {
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					t.Fatalf("non-finite output at idx %d: %v", i, v)
				}
			}
		})
	}
}

func TestLineStartsAndCountLinesAndCJKParity(t *testing.T) {
	zigK, isNative, err := OpenKernel()
	if err != nil || !isNative {
		t.Fatalf("OpenKernel native=%v err=%v", isNative, err)
	}
	goK := NewPureGoKernel()

	samples := []string{
		"",
		"hello world",
		"line 1\nline 2\nline 3\n",
		"中文测试：潮汐与页面引擎，性能极速提升。\n日本語テスト + 한글 테스트\nASCII 123 café résumé\n",
	}

	for _, s := range samples {
		zStarts, err := zigK.LineStarts(s)
		if err != nil {
			t.Fatalf("zig LineStarts: %v", err)
		}
		gStarts, err := goK.LineStarts(s)
		if err != nil {
			t.Fatalf("go LineStarts: %v", err)
		}
		if !reflect.DeepEqual(zStarts, gStarts) {
			t.Fatalf("LineStarts parity mismatch:\nzig=%v\ngo =%v", zStarts, gStarts)
		}
		zStats, err := zigK.CountLinesAndCJK(s)
		if err != nil {
			t.Fatalf("zig CountLinesAndCJK: %v", err)
		}
		gStats, err := goK.CountLinesAndCJK(s)
		if err != nil {
			t.Fatalf("go CountLinesAndCJK: %v", err)
		}
		if zStats != gStats {
			t.Fatalf("CountLinesAndCJK parity mismatch for %q:\nzig=%+v\ngo =%+v", s, zStats, gStats)
		}
	}

	// Verify LineForOffset binary search
	starts := LineStarts("alpha\nbeta\ngamma")
	if got := LineForOffset(starts, 0); got != 0 {
		t.Fatalf("LineForOffset(0)=%d, want 0", got)
	}
	if got := LineForOffset(starts, 6); got != 1 {
		t.Fatalf("LineForOffset(6)=%d, want 1", got)
	}
	if got := LineForOffset(starts, 15); got != 2 {
		t.Fatalf("LineForOffset(15)=%d, want 2", got)
	}
}

func BenchmarkTextKernel(b *testing.B) {
	zigK, isNative, err := OpenKernel()
	if err != nil || !isNative {
		b.Fatalf("OpenKernel native=%v err=%v", isNative, err)
	}
	goK := NewPureGoKernel()

	var codeBuf strings.Builder
	for i := 1; i <= 500; i++ {
		if i%25 == 0 {
			fmt.Fprintf(&codeBuf, "    val_%d := compute(%d) // [!code focus:3]\n", i, i)
		} else {
			fmt.Fprintf(&codeBuf, "    val_%d := compute(%d) + offset\n", i, i)
		}
	}
	code := codeBuf.String()
	info := "go focus=10-20,100,250-260 {5,15-18,300}"

	b.Run("ParseCodeFocus_500Lines/ZigNative", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			res, err := zigK.ParseCodeFocus(info, code)
			if err != nil || len(res.FocusLines) == 0 {
				b.Fatalf("err=%v len=%d", err, len(res.FocusLines))
			}
		}
	})
	b.Run("ParseCodeFocus_500Lines/PureGo", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			res, err := goK.ParseCodeFocus(info, code)
			if err != nil || len(res.FocusLines) == 0 {
				b.Fatalf("err=%v len=%d", err, len(res.FocusLines))
			}
		}
	})

	b.Run("BuildSineWave_600px/ZigNative", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			pts, err := zigK.BuildSineWave(0, 600, 20, 6.0, 1.1)
			if err != nil || len(pts) == 0 {
				b.Fatalf("err=%v len=%d", err, len(pts))
			}
		}
	})
	b.Run("BuildSineWave_600px/PureGo", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			pts, err := goK.BuildSineWave(0, 600, 20, 6.0, 1.1)
			if err != nil || len(pts) == 0 {
				b.Fatalf("err=%v len=%d", err, len(pts))
			}
		}
	})

	bigDoc := strings.Repeat("潮汐引擎与本地优先 Markdown 编辑器支持 120Hz 流畅渲染 and fast zero-cgo scanning.\n", 2000)

	b.Run("CountLinesAndCJK_160KB/ZigNative", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			st, err := zigK.CountLinesAndCJK(bigDoc)
			if err != nil || st.LineCount < 2000 {
				b.Fatalf("err=%v st=%+v", err, st)
			}
		}
	})
	b.Run("CountLinesAndCJK_160KB/PureGo", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			st, err := goK.CountLinesAndCJK(bigDoc)
			if err != nil || st.LineCount < 2000 {
				b.Fatalf("err=%v st=%+v", err, st)
			}
		}
	})

	b.Run("LineStarts_160KB/ZigNative", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			ls, err := zigK.LineStarts(bigDoc)
			if err != nil || len(ls) < 2000 {
				b.Fatalf("err=%v len=%d", err, len(ls))
			}
		}
	})
	b.Run("LineStarts_160KB/PureGo", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			ls, err := goK.LineStarts(bigDoc)
			if err != nil || len(ls) < 2000 {
				b.Fatalf("err=%v len=%d", err, len(ls))
			}
		}
	})
}
