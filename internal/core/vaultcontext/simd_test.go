package vaultcontext

import (
	"context"
	"encoding/binary"
	"math"
	"reflect"
	"testing"

	"github.com/caelyreth/incipit/modules/vaultcore"
)

func TestVaultCoreSIMDParityWithPureGoFallback(t *testing.T) {
	index, query := retrievalFixture(256, 64)
	ctx := context.Background()

	got, err := index.SearchVector(ctx, query)
	if err != nil {
		t.Fatalf("SearchVector: %v", err)
	}
	if len(got) != searchLimit {
		t.Fatalf("expected %d matches, got %d", searchLimit, len(got))
	}

	corpus := index.packedCorpus()
	if corpus == nil {
		t.Fatal("expected non-nil packed native.Buffer corpus")
	}

	pureHits, err := vaultcore.TopKCosinePureGo(query, corpus, int32(index.Dimension()), int32(searchLimit))
	if err != nil {
		t.Fatalf("TopKCosinePureGo: %v", err)
	}
	if len(pureHits) != len(got) {
		t.Fatalf("pure-Go hit count = %d, want %d", len(pureHits), len(got))
	}
	for rank, hit := range pureHits {
		chunk := &index.data.Chunks[hit.Index]
		if got[rank].Path != index.data.Paths[chunk.File] || got[rank].Offset != chunk.Offset {
			t.Fatalf("rank %d mismatch: SearchVector=%+v vs pure-Go idx=%d (%s)", rank, got[rank], hit.Index, index.data.Paths[chunk.File])
		}
	}

	// Verify repeated queries reuse the same packed corpus buffer and return identical results.
	got2, err := index.SearchVector(ctx, query)
	if err != nil || !reflect.DeepEqual(got, got2) {
		t.Fatalf("repeated SearchVector mismatch: %v", err)
	}
	t.Logf("vaultcontext vector backend: native Rust SIMD active = %v", UsingNativeSIMD())
}

func TestPackedCorpusDirectEncoding(t *testing.T) {
	index, _ := retrievalFixture(12, 8)
	buf := index.packedCorpus()
	if buf == nil {
		t.Fatal("expected non-nil packed buffer")
	}
	raw := buf.Bytes()
	dims := index.Dimension()
	wantLen := len(index.data.Chunks) * dims * 4
	if len(raw) != wantLen {
		t.Fatalf("packed buffer len = %d, want %d", len(raw), wantLen)
	}
	for row, ch := range index.data.Chunks {
		for col, want := range ch.Vector {
			off := (row*dims + col) * 4
			got := math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4]))
			if got != want {
				t.Fatalf("row=%d col=%d got=%v want=%v", row, col, got, want)
			}
		}
	}
}
