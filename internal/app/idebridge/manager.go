package idebridge

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultPollInterval  = 120 * time.Millisecond
	defaultDebounceDelay = 150 * time.Millisecond
)

// SessionID uniquely identifies an active external IDE editing session.
type SessionID string

// BlockKey identifies a specific code block within a sheet/note.
type BlockKey struct {
	SheetKey string
	UnitID   string
}

// SessionState reports the lifecycle state of an external IDE session.
type SessionState uint8

const (
	StateOpening SessionState = iota + 1
	StateSynced
	StateSyncing
	StateConflict
	StateClosed
)

func (s SessionState) String() string {
	switch s {
	case StateOpening:
		return "opening"
	case StateSynced:
		return "synced"
	case StateSyncing:
		return "syncing"
	case StateConflict:
		return "conflict"
	case StateClosed:
		return "closed"
	default:
		return "unknown"
	}
}

// OpenRequest configures launching an external IDE session for a code block.
type OpenRequest struct {
	SheetKey    string
	UnitID      string
	NoteTitle   string
	BlockIndex  int
	Language    string
	Code        string
	Line        int
	Preset      string
	CustomCmd   string
	ReturnFocus bool
}

// SessionInfo is an immutable snapshot of a session's metadata and state.
type SessionInfo struct {
	ID          SessionID
	Key         BlockKey
	TempPath    string
	IDEName     string
	MacAppName  string
	State       SessionState
	ReturnFocus bool
	KeepTemp    bool
	StartedAt   time.Time
	LastSyncAt  time.Time
}

// Callbacks receive live sync, state, and close events from a Manager.
// Callbacks are always invoked sequentially per session and never while holding
// internal manager locks.
type Callbacks struct {
	// OnSync fires whenever the temp file content changes externally (and on
	// final flush before OnClose if modified since the last poll).
	// newCode has CRLF normalized to LF and exactly one trailing newline stripped.
	OnSync func(id SessionID, key BlockKey, newCode string)
	// OnClose fires once when the session ends (IDE exited or EndSession/CloseAll).
	// returnFocus is true when the session ended naturally and req.ReturnFocus was true.
	OnClose func(id SessionID, key BlockKey, finalCode string, returnFocus bool, err error)
	// OnStateChange optionally fires whenever a session's state changes.
	OnStateChange func(info SessionInfo)
}

// Config configures a Manager. Zero values use safe defaults.
type Config struct {
	CacheDir      string        // defaults to os.UserCacheDir()/object-N-A/ide
	PollInterval  time.Duration // defaults to 120ms
	DebounceDelay time.Duration // defaults to 150ms
	// DeferCleanup prevents Manager from deleting a session's temp file
	// automatically after OnClose returns. Asynchronous callers (such as a UI
	// thread that queues OnClose events) should set DeferCleanup: true and call
	// FinalizeSession(id, deleteTemp) or RemoveTempFile(tempPath) only after
	// the final content has been safely persisted.
	DeferCleanup bool
	Callbacks    Callbacks
}

// Manager coordinates active external IDE sessions, file watching, and cleanup.
type Manager struct {
	cacheDir      string
	pollInterval  time.Duration
	debounceDelay time.Duration
	deferCleanup  bool
	callbacks     Callbacks

	nextID atomic.Uint64
	wg     sync.WaitGroup

	mu             sync.Mutex
	closed         bool
	byID           map[SessionID]*session
	byBlock        map[BlockKey]*session
	pendingCleanup map[SessionID]*session
}

type pullResult struct {
	code    string
	changed bool
	err     error
}

type session struct {
	id          SessionID
	key         BlockKey
	tempPath    string
	ideName     string
	macAppName  string
	returnFocus bool
	startedAt   time.Time

	cmd      *exec.Cmd
	procDone chan error
	pullCh   chan chan pullResult
	stopCh   chan struct{}
	doneCh   chan struct{}
	stopOnce sync.Once

	mu         sync.Mutex
	state      SessionState
	conflict   bool
	keepTemp   bool
	lastSyncAt time.Time
	lastHash   [32]byte
	lastCode   string
}

// NewManager creates a Manager with the provided configuration.
func NewManager(cfg Config) *Manager {
	cacheDir := strings.TrimSpace(cfg.CacheDir)
	if cacheDir == "" {
		if base, err := os.UserCacheDir(); err == nil && base != "" {
			cacheDir = filepath.Join(base, "object-N-A", "ide")
		} else {
			cacheDir = filepath.Join(os.TempDir(), "object-N-A", "ide")
		}
	}
	poll := cfg.PollInterval
	if poll <= 0 {
		poll = defaultPollInterval
	}
	debounce := cfg.DebounceDelay
	if debounce < 0 {
		debounce = 0
	} else if debounce == 0 {
		debounce = defaultDebounceDelay
	}
	return &Manager{
		cacheDir:       cacheDir,
		pollInterval:   poll,
		debounceDelay:  debounce,
		deferCleanup:   cfg.DeferCleanup,
		callbacks:      cfg.Callbacks,
		byID:           make(map[SessionID]*session),
		byBlock:        make(map[BlockKey]*session),
		pendingCleanup: make(map[SessionID]*session),
	}
}

// Open launches an external IDE for the specified code block. If an active
// session already exists for (req.SheetKey, req.UnitID), it re-focuses that
// IDE and returns the existing session without spawning a duplicate process.
func (m *Manager) Open(req OpenRequest) (SessionInfo, error) {
	key := BlockKey{SheetKey: req.SheetKey, UnitID: req.UnitID}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return SessionInfo{}, ErrManagerClosed
	}
	if existing, ok := m.byBlock[key]; ok {
		info := existing.snapshot()
		m.mu.Unlock()
		_ = BringAppForward(info.MacAppName)
		return info, nil
	}
	m.mu.Unlock()

	presetID := strings.ToLower(strings.TrimSpace(req.Preset))
	if presetID == "" {
		presetID = PresetVSCode
	}
	spec, _ := PresetByID(presetID)
	resolvedBin, template, displayName, found := DetectCommand(presetID, req.CustomCmd)
	if !found {
		// Distinguish missing {file} in custom templates from missing binary.
		if presetID == PresetCustom {
			trimmed := strings.TrimSpace(req.CustomCmd)
			if trimmed == "" {
				return SessionInfo{}, ErrInvalidTemplate
			}
			if _, err := SplitCommand(trimmed); err != nil {
				return SessionInfo{}, ErrInvalidTemplate
			}
			if !strings.Contains(trimmed, "{file}") {
				return SessionInfo{}, ErrMissingFilePlaceholder
			}
		}
		return SessionInfo{}, ErrCommandNotFound
	}

	ext := ExtForLanguage(req.Language)
	if err := os.MkdirAll(m.cacheDir, 0o755); err != nil {
		return SessionInfo{}, fmt.Errorf("idebridge: create cache dir: %w", err)
	}
	initialNormalized := normalizeLF(req.Code)
	initialBytes := []byte(initialNormalized + "\n")
	tempPath, err := m.allocateTempFile(req, ext, initialBytes)
	if err != nil {
		return SessionInfo{}, fmt.Errorf("idebridge: write temp file: %w", err)
	}

	bin, args, err := FormatCommand(template, resolvedBin, CommandVars{
		File: tempPath,
		Line: req.Line,
		Ext:  ext,
	})
	if err != nil {
		_ = os.Remove(tempPath)
		return SessionInfo{}, err
	}

	cmd := exec.Command(bin, args...)
	cmd.Stdin = nil
	if err := cmd.Start(); err != nil {
		_ = os.Remove(tempPath)
		return SessionInfo{}, fmt.Errorf("idebridge: start %s: %w", displayName, err)
	}

	macAppTarget := strings.TrimSpace(spec.MacAppName)
	if macAppTarget == "" {
		macAppTarget = ResolveMacAppTarget(resolvedBin)
	}

	now := time.Now()
	id := SessionID(fmt.Sprintf("ide-%d", m.nextID.Add(1)))
	sess := &session{
		id:          id,
		key:         key,
		tempPath:    tempPath,
		ideName:     displayName,
		macAppName:  macAppTarget,
		returnFocus: req.ReturnFocus,
		startedAt:   now,
		cmd:         cmd,
		procDone:    make(chan error, 1),
		pullCh:      make(chan chan pullResult),
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
		state:       StateOpening,
		lastSyncAt:  now,
		lastHash:    sha256.Sum256(initialBytes),
		lastCode:    initialNormalized,
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = os.Remove(tempPath)
		return SessionInfo{}, ErrManagerClosed
	}
	if existing, ok := m.byBlock[key]; ok {
		// Another goroutine won the race for the same block.
		info := existing.snapshot()
		m.mu.Unlock()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = os.Remove(tempPath)
		_ = BringAppForward(info.MacAppName)
		return info, nil
	}
	m.byID[id] = sess
	m.byBlock[key] = sess
	m.wg.Add(1)
	m.mu.Unlock()

	info := sess.snapshot()
	m.notifyState(info)

	go func() {
		sess.procDone <- cmd.Wait()
	}()
	go m.watchLoop(sess)

	return info, nil
}

// Session returns a snapshot of the session with id, if still active.
func (m *Manager) Session(id SessionID) (SessionInfo, bool) {
	m.mu.Lock()
	s, ok := m.byID[id]
	m.mu.Unlock()
	if !ok {
		return SessionInfo{}, false
	}
	return s.snapshot(), true
}

// SessionForBlock returns a snapshot of the active session for key, if any.
func (m *Manager) SessionForBlock(key BlockKey) (SessionInfo, bool) {
	m.mu.Lock()
	s, ok := m.byBlock[key]
	m.mu.Unlock()
	if !ok {
		return SessionInfo{}, false
	}
	return s.snapshot(), true
}

// ActiveSessions returns snapshots of all currently active sessions.
func (m *Manager) ActiveSessions() []SessionInfo {
	m.mu.Lock()
	sessions := make([]*session, 0, len(m.byID))
	for _, s := range m.byID {
		sessions = append(sessions, s)
	}
	m.mu.Unlock()

	out := make([]SessionInfo, len(sessions))
	for i, s := range sessions {
		out[i] = s.snapshot()
	}
	return out
}

// PullNow forces an immediate read of the session's temp file, emitting OnSync
// if its content changed since the last sync.
func (m *Manager) PullNow(id SessionID) (string, bool, error) {
	m.mu.Lock()
	s, ok := m.byID[id]
	m.mu.Unlock()
	if !ok {
		return "", false, ErrSessionNotFound
	}
	reply := make(chan pullResult, 1)
	select {
	case s.pullCh <- reply:
	case <-s.doneCh:
		return "", false, ErrSessionNotFound
	}
	select {
	case res := <-reply:
		return res.code, res.changed, res.err
	case <-s.doneCh:
		return "", false, ErrSessionNotFound
	}
}

// KeepTempFile marks the session so its temp file is NOT deleted when closed
// (for example, when the host note was deleted during the session or when
// OnClose could not persist the final content). Safe to call while the session
// is active, inside OnClose, or before FinalizeSession when DeferCleanup is true.
func (m *Manager) KeepTempFile(id SessionID) bool {
	m.mu.Lock()
	s, ok := m.byID[id]
	if !ok {
		s, ok = m.pendingCleanup[id]
	}
	m.mu.Unlock()
	if !ok {
		return false
	}
	s.mu.Lock()
	s.keepTemp = true
	s.mu.Unlock()
	return true
}

// FinalizeSession completes deferred temp file cleanup for a closed session
// when Config.DeferCleanup is enabled. When deleteTemp is true and KeepTempFile
// was not called for id, the session's temp file is removed from disk; when
// deleteTemp is false, the temp file is preserved for recovery.
func (m *Manager) FinalizeSession(id SessionID, deleteTemp bool) error {
	m.mu.Lock()
	s, ok := m.pendingCleanup[id]
	if ok {
		delete(m.pendingCleanup, id)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	if !deleteTemp {
		s.mu.Lock()
		s.keepTemp = true
		s.mu.Unlock()
		return nil
	}
	s.mu.Lock()
	keep := s.keepTemp
	path := s.tempPath
	s.mu.Unlock()
	if keep || path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// RemoveTempFile deletes a session temp file inside the manager's cache
// directory after an asynchronous caller has persisted the final edits.
// Missing files and empty paths are treated as a no-op.
func (m *Manager) RemoveTempFile(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	cleaned := filepath.Clean(path)
	cacheDir := filepath.Clean(m.cacheDir)
	if filepath.Dir(cleaned) != cacheDir {
		return fmt.Errorf("idebridge: refusing to remove file outside cache dir: %q", path)
	}
	m.mu.Lock()
	for id, s := range m.pendingCleanup {
		if filepath.Clean(s.tempPath) == cleaned {
			delete(m.pendingCleanup, id)
		}
	}
	m.mu.Unlock()
	if err := os.Remove(cleaned); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// MarkConflict transitions an active session into StateConflict (e.g. when the
// host note changed on disk while editing externally).
func (m *Manager) MarkConflict(id SessionID) bool {
	m.mu.Lock()
	s, ok := m.byID[id]
	m.mu.Unlock()
	if !ok {
		return false
	}
	s.mu.Lock()
	if s.state == StateClosed {
		s.mu.Unlock()
		return false
	}
	s.conflict = true
	s.state = StateConflict
	info := s.snapshotLocked()
	s.mu.Unlock()
	m.notifyState(info)
	return true
}

// BringIDEForward brings the session's external IDE application to the front.
func (m *Manager) BringIDEForward(id SessionID) error {
	m.mu.Lock()
	s, ok := m.byID[id]
	m.mu.Unlock()
	if !ok {
		return ErrSessionNotFound
	}
	return BringAppForward(s.macAppName)
}

// EndSession terminates an active session cleanly, performing a final flush,
// removing the temp file (unless KeepTempFile was called), and waiting for
// cleanup to complete.
func (m *Manager) EndSession(id SessionID) error {
	m.mu.Lock()
	s, ok := m.byID[id]
	m.mu.Unlock()
	if !ok {
		return ErrSessionNotFound
	}
	s.stopOnce.Do(func() { close(s.stopCh) })
	<-s.doneCh
	return nil
}

// CloseAll terminates all active sessions cleanly and prevents new sessions
// from opening. Safe to call multiple times.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	m.closed = true
	sessions := make([]*session, 0, len(m.byID))
	for _, s := range m.byID {
		sessions = append(sessions, s)
	}
	m.mu.Unlock()

	for _, s := range sessions {
		s.stopOnce.Do(func() { close(s.stopCh) })
	}
	for _, s := range sessions {
		<-s.doneCh
	}
	m.wg.Wait()
}

func (m *Manager) watchLoop(s *session) {
	defer m.wg.Done()
	defer close(s.doneCh)

	ticker := time.NewTicker(m.pollInterval)
	defer ticker.Stop()

	// Transition from Opening -> resting state once watching begins (unless already closed/conflict).
	s.mu.Lock()
	if s.state == StateOpening {
		s.state = s.restingStateLocked()
		info := s.snapshotLocked()
		s.mu.Unlock()
		m.notifyState(info)
	} else {
		s.mu.Unlock()
	}

	var (
		hasPending  bool
		pendingHash [32]byte
		debounceCh  <-chan time.Time
		debounceTmr *time.Timer
	)
	stopDebounce := func() {
		if debounceTmr != nil {
			if !debounceTmr.Stop() {
				select {
				case <-debounceTmr.C:
				default:
				}
			}
			debounceTmr = nil
		}
		debounceCh = nil
		hasPending = false
	}
	defer stopDebounce()

	commitFromDisk := func() (code string, changed bool, err error) {
		raw, err := os.ReadFile(s.tempPath)
		if err != nil {
			return s.currentCode(), false, err
		}
		hash := sha256.Sum256(raw)
		normalized := normalizeReadContent(raw)

		s.mu.Lock()
		prevState := s.state
		resting := s.restingStateLocked()
		if hash == s.lastHash && normalized == s.lastCode {
			var (
				notify bool
				info   SessionInfo
			)
			if s.state != StateClosed && s.state != resting {
				s.state = resting
				info = s.snapshotLocked()
				notify = true
			}
			code = s.lastCode
			s.mu.Unlock()
			if notify {
				m.notifyState(info)
			}
			return code, false, nil
		}
		changed = normalized != s.lastCode
		s.lastHash = hash
		s.lastCode = normalized
		if changed {
			s.lastSyncAt = time.Now()
		}
		if s.state != StateClosed {
			s.state = resting
		}
		stateChanged := s.state != prevState
		info := s.snapshotLocked()
		s.mu.Unlock()

		if changed || stateChanged {
			m.notifyState(info)
		}
		if changed && m.callbacks.OnSync != nil {
			m.callbacks.OnSync(s.id, s.key, normalized)
		}
		return normalized, changed, nil
	}

	finish := func(naturalExit bool, procErr error) {
		stopDebounce()
		// Final flush of temp file before cleanup and OnClose.
		finalCode, _, _ := commitFromDisk()

		if !naturalExit && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
			// Drain procDone so the waiter goroutine exits cleanly.
			select {
			case <-s.procDone:
			case <-time.After(2 * time.Second):
			}
		}

		s.mu.Lock()
		s.state = StateClosed
		finalCode = s.lastCode
		info := s.snapshotLocked()
		s.mu.Unlock()

		m.mu.Lock()
		if cur, ok := m.byID[s.id]; ok && cur == s {
			delete(m.byID, s.id)
		}
		if cur, ok := m.byBlock[s.key]; ok && cur == s {
			delete(m.byBlock, s.key)
		}
		m.pendingCleanup[s.id] = s
		m.mu.Unlock()

		m.notifyState(info)
		if m.callbacks.OnClose != nil {
			retFocus := naturalExit && s.returnFocus
			m.callbacks.OnClose(s.id, s.key, finalCode, retFocus, procErr)
		}

		if !m.deferCleanup {
			m.mu.Lock()
			delete(m.pendingCleanup, s.id)
			m.mu.Unlock()

			s.mu.Lock()
			keep := s.keepTemp
			s.mu.Unlock()
			if !keep {
				_ = os.Remove(s.tempPath)
			}
		}
	}

	for {
		select {
		case procErr := <-s.procDone:
			finish(true, procErr)
			return

		case <-s.stopCh:
			finish(false, nil)
			return

		case reply := <-s.pullCh:
			stopDebounce()
			code, changed, err := commitFromDisk()
			reply <- pullResult{code: code, changed: changed, err: err}

		case <-debounceCh:
			debounceTmr = nil
			debounceCh = nil
			// Re-read to check if another write happened right before timer fired.
			raw, err := os.ReadFile(s.tempPath)
			if err != nil {
				// File transiently missing during atomic save; wait for next poll.
				hasPending = false
				continue
			}
			hash := sha256.Sum256(raw)
			if hasPending && hash != pendingHash && m.debounceDelay > 0 {
				pendingHash = hash
				debounceTmr = time.NewTimer(m.debounceDelay)
				debounceCh = debounceTmr.C
				continue
			}
			hasPending = false
			_, _, _ = commitFromDisk()

		case <-ticker.C:
			raw, err := os.ReadFile(s.tempPath)
			if err != nil {
				// Atomic-rename editors may briefly unlink/replace; retry next tick.
				continue
			}
			hash := sha256.Sum256(raw)
			s.mu.Lock()
			lastHash := s.lastHash
			s.mu.Unlock()
			if hash == lastHash {
				if hasPending {
					stopDebounce()
				}
				s.mu.Lock()
				resting := s.restingStateLocked()
				if s.state == StateSyncing {
					s.state = resting
					info := s.snapshotLocked()
					s.mu.Unlock()
					m.notifyState(info)
				} else {
					s.mu.Unlock()
				}
				continue
			}
			if m.debounceDelay == 0 {
				_, _, _ = commitFromDisk()
				continue
			}
			if !hasPending || hash != pendingHash {
				hasPending = true
				pendingHash = hash
				s.mu.Lock()
				if s.state == StateSynced {
					s.state = StateSyncing
					info := s.snapshotLocked()
					s.mu.Unlock()
					m.notifyState(info)
				} else {
					s.mu.Unlock()
				}
				if debounceTmr != nil {
					if !debounceTmr.Stop() {
						select {
						case <-debounceTmr.C:
						default:
						}
					}
				}
				debounceTmr = time.NewTimer(m.debounceDelay)
				debounceCh = debounceTmr.C
			}
		}
	}
}

func (m *Manager) notifyState(info SessionInfo) {
	if m.callbacks.OnStateChange != nil {
		m.callbacks.OnStateChange(info)
	}
}

func (m *Manager) allocateTempFile(req OpenRequest, ext string, data []byte) (string, error) {
	slug := sanitizeSlug(req.NoteTitle)
	pid := os.Getpid()
	const maxAttempts = 16
	for range maxAttempts {
		var nonce [8]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return "", fmt.Errorf("generate temp nonce: %w", err)
		}
		name := fmt.Sprintf("%s-%d-%s%s", slug, pid, hex.EncodeToString(nonce[:]), ext)
		path := filepath.Join(m.cacheDir, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", err
		}
		if _, werr := f.Write(data); werr != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return "", werr
		}
		if cerr := f.Close(); cerr != nil {
			_ = os.Remove(path)
			return "", cerr
		}
		return path, nil
	}
	return "", errors.New("failed to allocate unique temp file")
}

func (s *session) restingStateLocked() SessionState {
	if s.conflict {
		return StateConflict
	}
	return StateSynced
}

func (s *session) snapshot() SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

func (s *session) snapshotLocked() SessionInfo {
	return SessionInfo{
		ID:          s.id,
		Key:         s.key,
		TempPath:    s.tempPath,
		IDEName:     s.ideName,
		MacAppName:  s.macAppName,
		State:       s.state,
		ReturnFocus: s.returnFocus,
		KeepTemp:    s.keepTemp,
		StartedAt:   s.startedAt,
		LastSyncAt:  s.lastSyncAt,
	}
}

func (s *session) currentCode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastCode
}

func normalizeLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s
}

func normalizeReadContent(raw []byte) string {
	s := normalizeLF(string(raw))
	return strings.TrimSuffix(s, "\n")
}

func sanitizeSlug(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return "code"
	}
	var b strings.Builder
	lastDash := false
	for _, r := range title {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_':
			if r >= 'A' && r <= 'Z' {
				r = r - 'A' + 'a'
			}
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == ' ' || r == '.' || r == '/' || r == '\\':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 48 {
			break
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "code"
	}
	return out
}
