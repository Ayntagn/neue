package weavonexport

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// ErrUnavailable is returned when the native Weavon shared library cannot be loaded.
var ErrUnavailable = fmt.Errorf("weavonexport: native library unavailable: %w", errors.ErrUnsupported)

var (
	engineOnce    sync.Once
	engineInst    Engine
	engineErr     error
	versionCached string
)

func loadEngine() (Engine, error) {
	engineOnce.Do(func() {
		eng, err := NewEngine()
		if err != nil {
			if errors.Is(err, errors.ErrUnsupported) {
				engineErr = ErrUnavailable
			} else {
				engineErr = err
			}
			return
		}
		v, vErr := eng.Version()
		if vErr != nil {
			engineErr = vErr
			return
		}
		engineInst = eng
		versionCached = v
	})
	return engineInst, engineErr
}

// Available reports whether the native Weavon shared library is loaded and ready.
func Available() bool {
	eng, err := loadEngine()
	return err == nil && eng != nil
}

// Version returns the loaded Weavon engine version (e.g. "0.3.0"), or "" if
// the native library is unavailable.
func Version() string {
	if !Available() {
		return ""
	}
	return versionCached
}

// ListOutputFormats returns the sorted output format names supported by the
// loaded Weavon engine. Returns ErrUnavailable if the native library is absent.
func ListOutputFormats() ([]string, error) {
	eng, err := loadEngine()
	if err != nil {
		return nil, err
	}
	return eng.ListOutputFormats()
}

// ConvertMarkdown converts Markdown bytes into the requested target Format.
// Returns ErrUnavailable if the native library is absent.
func ConvertMarkdown(md []byte, to Format, opts Options) (Result, error) {
	eng, err := loadEngine()
	if err != nil {
		return Result{}, err
	}
	if to == "" {
		return Result{}, fmt.Errorf("%w: target format is empty", ErrInvalidArg)
	}
	out, err := eng.ConvertMarkdown(md, string(to), opts)
	if err != nil {
		return Result{}, err
	}
	return Result(out), nil
}

// ConvertMarkdownWithContext converts Markdown bytes into the requested target
// Format, propagating context cancellation and deadlines cooperatively into the
// native Weavon engine.
func ConvertMarkdownWithContext(ctx context.Context, md []byte, to Format, opts Options) (Result, error) {
	if ctx == nil {
		return ConvertMarkdown(md, to, opts)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	eng, err := loadEngine()
	if err != nil {
		return Result{}, err
	}
	if to == "" {
		return Result{}, fmt.Errorf("%w: target format is empty", ErrInvalidArg)
	}

	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return Result{}, context.DeadlineExceeded
		}
		remMS := int(remaining.Milliseconds())
		if remMS < 1 {
			remMS = 1
		}
		if opts.TimeoutMS <= 0 || remMS < opts.TimeoutMS {
			opts.TimeoutMS = remMS
		}
	}

	sess, err := eng.NewSession()
	if err != nil {
		return Result{}, err
	}

	var (
		cancelMu   sync.Mutex
		closed     bool
		cancelDone chan struct{}
	)
	stop := context.AfterFunc(ctx, func() {
		cancelMu.Lock()
		if closed {
			cancelMu.Unlock()
			return
		}
		ch := make(chan struct{})
		cancelDone = ch
		cancelMu.Unlock()
		defer close(ch)
		_ = sess.Cancel()
	})
	defer func() {
		if !stop() {
			cancelMu.Lock()
			closed = true
			ch := cancelDone
			cancelMu.Unlock()
			if ch != nil {
				<-ch
			}
		} else {
			cancelMu.Lock()
			closed = true
			cancelMu.Unlock()
		}
		_ = sess.Close()
	}()

	out, err := sess.ConvertMarkdown(md, string(to), opts)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			if errors.Is(err, ErrCancelled) || errors.Is(err, ErrTimeout) {
				return Result{}, ctxErr
			}
		}
		return Result{}, err
	}
	return Result(out), nil
}
