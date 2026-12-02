package vaultindex

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"cyberwriter/internal/core/workspace"
)

func largeMentionVault(t testing.TB) *workspace.Vault {
	t.Helper()
	root := t.TempDir()
	body := []byte("Beacon [[missing]]\n" + strings.Repeat(" ", 1<<20))
	for i := 0; i < 12; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("Source%02d.md", i)), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	v, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	if _, err := v.CreateDocument("Beacon.md", "A landmark"); err != nil {
		t.Fatal(err)
	}
	return v
}

func liveScanHeap() int64 {
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return int64(stats.HeapAlloc)
}

func TestScanResultsReleaseSourceBodies(t *testing.T) {
	// A single retained 1 MiB body must exceed the noise budget.
	const maxRetained = 512 << 10
	v := largeMentionVault(t)
	before := liveScanHeap()
	mentions, err := ScanUnlinkedMentions(t.Context(), v, "Beacon.md")
	if err != nil || len(mentions.Hits) != 12 {
		t.Fatalf("hits %d, error %v", len(mentions.Hits), err)
	}
	after := liveScanHeap()
	runtime.KeepAlive(mentions)
	if delta := after - before; delta > maxRetained {
		t.Errorf("mention results retained %d bytes", delta)
	}
	health, err := scanVaultHealth(v)
	if err != nil || len(health.broken) != 12 || health.mentionCount != 12 {
		t.Fatalf("unexpected health result %+v, error %v", health, err)
	}
	if delta := liveScanHeap() - before; delta > maxRetained {
		t.Errorf("health report retained %d bytes", delta)
	}
	runtime.KeepAlive(health)
}

func BenchmarkScanRetainedHeap(b *testing.B) {
	v := largeMentionVault(b)
	for _, name := range []string{"mentions", "health"} {
		b.Run(name, func(b *testing.B) {
			var delta int64
			for i := 0; i < b.N; i++ {
				before := liveScanHeap()
				var result any
				var err error
				if name == "mentions" {
					result, err = ScanUnlinkedMentions(context.Background(), v, "Beacon.md")
				} else {
					result, err = scanVaultHealth(v)
				}
				if err != nil {
					b.Fatal(err)
				}
				delta += liveScanHeap() - before
				runtime.KeepAlive(result)
			}
			b.ReportMetric(float64(delta)/float64(b.N), "live-B/op")
		})
	}
}
