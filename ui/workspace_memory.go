package ui

import (
	"runtime"
	"runtime/debug"
	"sync"
	"testing"
	"time"
)

var memoryTrim struct {
	mu       sync.Mutex
	timer    *time.Timer
	lastTrim time.Time
}

const minMemoryTrimInterval = 4 * time.Second

// scheduleMemoryTrim coalesces bursts of memory-freeing events (vault index
// builds, tab closes, hidden WebView teardown) into a single GC + OS page
// scavenge pass so freed Go heap returns promptly to the OS.
func scheduleMemoryTrim(delay time.Duration) {
	if testing.Testing() {
		return
	}
	if delay < 250*time.Millisecond {
		delay = 250 * time.Millisecond
	}
	memoryTrim.mu.Lock()
	defer memoryTrim.mu.Unlock()
	if since := time.Since(memoryTrim.lastTrim); since < minMemoryTrimInterval {
		if wait := minMemoryTrimInterval - since; wait > delay {
			delay = wait
		}
	}
	if memoryTrim.timer != nil {
		memoryTrim.timer.Reset(delay)
		return
	}
	memoryTrim.timer = time.AfterFunc(delay, func() {
		memoryTrim.mu.Lock()
		memoryTrim.timer = nil
		memoryTrim.lastTrim = time.Now()
		memoryTrim.mu.Unlock()
		runtime.GC()
		debug.FreeOSMemory()
	})
}
