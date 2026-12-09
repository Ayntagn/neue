package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// DraftEntry holds one crash-safe recovery draft persisted outside the user's
// vault folder (inside Application Support / dataDir/drafts/).
type DraftEntry struct {
	CanonicalPath string    `json:"canonicalPath"`
	Content       []byte    `json:"content"`
	BaseHash      string    `json:"baseHash"`
	SavedAt       time.Time `json:"savedAt"`
	Reason        string    `json:"reason"`
}

// DraftStore persists crash-recovery drafts strictly inside dataDir/drafts/ so
// iCloud, Dropbox, git, and external editors never see stray draft files inside
// mounted vaults.
type DraftStore struct {
	mu        sync.RWMutex
	draftsDir string
}

// NewDraftStore creates a crash-safe DraftStore under filepath.Join(dataDir, "drafts").
func NewDraftStore(dataDir string) (*DraftStore, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("vault: empty dataDir for DraftStore")
	}
	absData, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("vault: resolve draft dataDir: %w", err)
	}
	draftsDir := filepath.Join(absData, "drafts")
	if err := os.MkdirAll(draftsDir, 0o755); err != nil {
		return nil, fmt.Errorf("vault: create drafts dir: %w", err)
	}
	return &DraftStore{draftsDir: draftsDir}, nil
}

// Dir returns the directory inside dataDir where recovery draft files live.
func (s *DraftStore) Dir() string {
	return s.draftsDir
}

func (s *DraftStore) normalizeKey(canonicalPath string) (string, string, error) {
	if strings.TrimSpace(canonicalPath) == "" {
		return "", "", errors.New("vault: empty draft path")
	}
	canon, err := CanonicalPath(canonicalPath)
	if err != nil {
		canon = filepath.Clean(canonicalPath)
	}
	sum := sha256.Sum256([]byte(canon))
	file := filepath.Join(s.draftsDir, hex.EncodeToString(sum[:])+".draft.json")
	return canon, file, nil
}

// WriteDraft atomically writes a recovery draft for canonicalPath (temp file +
// fsync + rename + parent-dir fsync).
func (s *DraftStore) WriteDraft(canonicalPath string, content []byte, baseHash, reason string) error {
	canon, file, err := s.normalizeKey(canonicalPath)
	if err != nil {
		return err
	}
	entry := DraftEntry{
		CanonicalPath: canon,
		Content:       append([]byte(nil), content...),
		BaseHash:      baseHash,
		SavedAt:       time.Now().UTC(),
		Reason:        reason,
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("vault: encode draft for %s: %w", canon, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := atomicWriteFile(file, raw, 0o600); err != nil {
		return fmt.Errorf("vault: write draft for %s: %w", canon, err)
	}
	return nil
}

// LoadDraft loads the persisted recovery draft for canonicalPath, if any.
func (s *DraftStore) LoadDraft(canonicalPath string) (*DraftEntry, bool) {
	_, file, err := s.normalizeKey(canonicalPath)
	if err != nil {
		return nil, false
	}
	s.mu.RLock()
	raw, readErr := os.ReadFile(file)
	s.mu.RUnlock()
	if readErr != nil {
		return nil, false
	}
	var entry DraftEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return nil, false
	}
	return &entry, true
}

// ClearDraft deletes any recovery draft stored for canonicalPath.
func (s *DraftStore) ClearDraft(canonicalPath string) error {
	return s.clearDraft(canonicalPath, nil)
}

// ClearSavedDraft retires a draft only when its bytes match a saved or
// superseded editor snapshot known to the caller.
func (s *DraftStore) ClearSavedDraft(canonicalPath string, hashes ...[32]byte) error {
	if len(hashes) == 0 {
		return nil
	}
	return s.clearDraft(canonicalPath, hashes)
}

func (s *DraftStore) clearDraft(canonicalPath string, hashes [][32]byte) error {
	_, file, err := s.normalizeKey(canonicalPath)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(hashes) != 0 {
		raw, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		var entry DraftEntry
		if err := json.Unmarshal(raw, &entry); err != nil {
			return err
		}
		if !slices.Contains(hashes, sha256.Sum256(entry.Content)) {
			return nil
		}
	}
	if rmErr := os.Remove(file); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
		return fmt.Errorf("vault: clear draft %s: %w", canonicalPath, rmErr)
	}
	_ = syncDir(s.draftsDir)
	return nil
}

// HasDraft reports whether a recovery draft currently exists for canonicalPath.
func (s *DraftStore) HasDraft(canonicalPath string) bool {
	_, file, err := s.normalizeKey(canonicalPath)
	if err != nil {
		return false
	}
	s.mu.RLock()
	_, statErr := os.Stat(file)
	s.mu.RUnlock()
	return statErr == nil
}

// ListDrafts returns all persisted recovery drafts sorted newest-first.
func (s *DraftStore) ListDrafts() ([]*DraftEntry, error) {
	s.mu.RLock()
	entries, err := os.ReadDir(s.draftsDir)
	if err != nil {
		s.mu.RUnlock()
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("vault: list drafts: %w", err)
	}
	var files []string
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasSuffix(name, ".draft.json") && !strings.HasPrefix(name, ".tmp-") {
			files = append(files, filepath.Join(s.draftsDir, name))
		}
	}
	var out []*DraftEntry
	for _, f := range files {
		raw, readErr := os.ReadFile(f)
		if readErr != nil {
			continue
		}
		var entry DraftEntry
		if json.Unmarshal(raw, &entry) == nil && entry.CanonicalPath != "" {
			out = append(out, &entry)
		}
	}
	s.mu.RUnlock()

	slices.SortFunc(out, func(a, b *DraftEntry) int {
		if !a.SavedAt.Equal(b.SavedAt) {
			if a.SavedAt.After(b.SavedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.CanonicalPath, b.CanonicalPath)
	})
	return out, nil
}
