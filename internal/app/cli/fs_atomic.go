package cli

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

// errPathEscapesVault indicates a vault-relative path or symlink points outside
// the vault root boundary enforced by os.OpenRoot.
var errPathEscapesVault = errors.New("path escapes vault root")

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func validateHashPrefix(prefix string) (string, *CLIError) {
	p := strings.ToLower(strings.TrimSpace(prefix))
	if len(p) < 12 {
		return "", errUsage("--if-hash prefix must be at least 12 hex characters (got %d)", len(p))
	}
	if len(p) > 64 {
		return "", errUsage("--if-hash prefix must be at most 64 hex characters (got %d)", len(p))
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", errUsage("--if-hash must be lowercase or uppercase hexadecimal")
		}
	}
	return p, nil
}

func randomTempName() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return ".ona-cli-" + hex.EncodeToString(buf[:]) + ".tmp", nil
}

func cleanVaultRelPath(rel string) (string, bool) {
	s := strings.TrimSpace(filepath.ToSlash(rel))
	if s == "" {
		return "", false
	}
	if strings.HasPrefix(s, "/") {
		return "", false
	}
	cleaned := path.Clean(s)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false
	}
	if !fs.ValidPath(cleaned) {
		return "", false
	}
	return cleaned, true
}

func isRootEscapeErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errPathEscapesVault) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "escapes from parent") || strings.Contains(msg, "invalid path")
}

func wrapRootErr(err error) error {
	if err == nil {
		return nil
	}
	if isRootEscapeErr(err) {
		return fmt.Errorf("%w: %v", errPathEscapesVault, err)
	}
	return err
}

// openTempInDir creates a unique staged temp file in dir.
// When perm == 0 (new file honoring process umask), it opens with 0o666 so the
// kernel applies the active umask natively. When perm != 0 (preserving existing
// mode or explicit mode), it opens with 0o600 and the caller applies Chmod(perm)
// AFTER writing staged content.
func openTempInDir(dir string, perm os.FileMode) (*os.File, string, error) {
	createMode := os.FileMode(0o600)
	if perm == 0 {
		createMode = 0o666
	}
	for range 32 {
		name, err := randomTempName()
		if err != nil {
			return nil, "", fmt.Errorf("generate temp filename: %w", err)
		}
		full := filepath.Join(dir, name)
		f, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, createMode)
		if err == nil {
			return f, full, nil
		}
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return nil, "", fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	return nil, "", fmt.Errorf("create temp file in %s: exhausted retries", dir)
}

func openTempInRoot(root *os.Root, dirRel string, perm os.FileMode) (*os.File, string, error) {
	createMode := os.FileMode(0o600)
	if perm == 0 {
		createMode = 0o666
	}
	for range 32 {
		name, err := randomTempName()
		if err != nil {
			return nil, "", fmt.Errorf("generate temp filename: %w", err)
		}
		rel := name
		if dirRel != "" && dirRel != "." {
			rel = path.Join(dirRel, name)
		}
		f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, createMode)
		if err == nil {
			return f, rel, nil
		}
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return nil, "", wrapRootErr(err)
	}
	return nil, "", fmt.Errorf("create temp file in vault dir %q: exhausted retries", dirRel)
}

// resolveWithinVaultContainment verifies that a symlink inside vaultRoot points
// to a target strictly inside the canonical vaultRoot and returns the target's
// vault-relative slash path.
func resolveSymlinkWithinVault(vaultRoot, relPath string) (string, error) {
	evalRoot, err := filepath.EvalSymlinks(vaultRoot)
	if err != nil {
		evalRoot = filepath.Clean(vaultRoot)
	}
	full := filepath.Join(vaultRoot, filepath.FromSlash(relPath))
	evalTarget, err := filepath.EvalSymlinks(full)
	if err != nil {
		// Handle dangling symlink: inspect link target and canonicalize its parent.
		if target, rerr := os.Readlink(full); rerr == nil {
			base := filepath.Dir(full)
			if evBase, berr := filepath.EvalSymlinks(base); berr == nil {
				base = evBase
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(base, target)
			}
			target = filepath.Clean(target)
			if evParent, perr := filepath.EvalSymlinks(filepath.Dir(target)); perr == nil {
				target = filepath.Join(evParent, filepath.Base(target))
			}
			evalTarget = target
		} else {
			return "", wrapRootErr(err)
		}
	}
	rel, err := filepath.Rel(evalRoot, evalTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: symlink %q resolves outside vault", errPathEscapesVault, relPath)
	}
	cleaned, ok := cleanVaultRelPath(rel)
	if !ok {
		return "", fmt.Errorf("%w: symlink %q resolves to invalid vault path", errPathEscapesVault, relPath)
	}
	return cleaned, nil
}

// verifyPathContainment checks via EvalSymlinks that dirAbs stays strictly
// inside canonical vaultRoot before atomic rename/publish.
func verifyDirContainment(vaultRoot, dirRel string) error {
	evalRoot, err := filepath.EvalSymlinks(vaultRoot)
	if err != nil {
		evalRoot = filepath.Clean(vaultRoot)
	}
	targetDir := vaultRoot
	if dirRel != "" && dirRel != "." {
		targetDir = filepath.Join(vaultRoot, filepath.FromSlash(dirRel))
	}
	evalDir, err := filepath.EvalSymlinks(targetDir)
	if err != nil {
		return wrapRootErr(err)
	}
	rel, err := filepath.Rel(evalRoot, evalDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: directory %q resolves outside vault", errPathEscapesVault, dirRel)
	}
	return nil
}

// atomicWriteFile writes data durably to targetPath (outside a vault) via
// staged temp file + write + final mode chmod (preserving existing permissions
// on overwrite or honoring process umask when creating a new file with perm==0)
// + fsync + atomic rename + parent directory fsync.
func atomicWriteFile(targetPath string, data []byte, perm os.FileMode) error {
	resolved := targetPath
	if info, err := os.Lstat(targetPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if dest, rerr := filepath.EvalSymlinks(targetPath); rerr == nil {
				resolved = dest
			}
		}
		if perm == 0 {
			if st, serr := os.Stat(resolved); serr == nil {
				perm = st.Mode().Perm()
			}
		}
	}

	dir := filepath.Dir(resolved)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create parent dir %s: %w", dir, err)
	}

	tmp, tmpPath, err := openTempInDir(dir, perm)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp file: %w", err)
	}
	if perm != 0 {
		if err := tmp.Chmod(perm); err != nil {
			cleanup()
			return fmt.Errorf("chmod temp file: %w", err)
		}
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("fsync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, resolved); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename %s -> %s: %w", tmpPath, resolved, err)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("fsync dir %s: %w", dir, err)
	}
	return nil
}

// atomicWriteInRoot writes data atomically inside vaultRoot using os.OpenRoot,
// rejecting any symlink that escapes vaultRoot, preserving existing permissions
// on overwrite, and honoring process umask when creating a new file (perm == 0).
func atomicWriteInRoot(vaultRoot, relPath string, data []byte, perm os.FileMode) error {
	cleanRel, ok := cleanVaultRelPath(relPath)
	if !ok {
		return fmt.Errorf("%w: %q", errPathEscapesVault, relPath)
	}
	root, err := os.OpenRoot(vaultRoot)
	if err != nil {
		return fmt.Errorf("open vault root %s: %w", vaultRoot, err)
	}
	defer root.Close()

	destRel := cleanRel
	if linfo, lerr := root.Lstat(cleanRel); lerr == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			// Verify the symlink stays strictly inside vaultRoot!
			if _, serr := root.Stat(cleanRel); serr != nil && !errors.Is(serr, os.ErrNotExist) {
				return wrapRootErr(serr)
			}
			resolvedRel, rerr := resolveSymlinkWithinVault(vaultRoot, cleanRel)
			if rerr != nil {
				return rerr
			}
			destRel = resolvedRel
			if st, serr := root.Stat(destRel); serr == nil {
				if st.IsDir() {
					return fmt.Errorf("path is a directory: %s", destRel)
				}
				if perm == 0 {
					perm = st.Mode().Perm()
				}
			} else if !errors.Is(serr, os.ErrNotExist) {
				return wrapRootErr(serr)
			}
		} else {
			if linfo.IsDir() {
				return fmt.Errorf("path is a directory: %s", cleanRel)
			}
			if perm == 0 {
				perm = linfo.Mode().Perm()
			}
		}
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return wrapRootErr(lerr)
	}

	dirRel := path.Dir(destRel)
	if dirRel != "." && dirRel != "" {
		if err := root.MkdirAll(dirRel, 0o755); err != nil {
			return wrapRootErr(err)
		}
	}
	if err := verifyDirContainment(vaultRoot, dirRel); err != nil {
		return err
	}

	tmp, tmpRel, err := openTempInRoot(root, dirRel, perm)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = root.Remove(tmpRel)
	}

	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp file: %w", err)
	}
	if perm != 0 {
		if err := tmp.Chmod(perm); err != nil {
			cleanup()
			return fmt.Errorf("chmod temp file: %w", err)
		}
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("fsync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = root.Remove(tmpRel)
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := root.Rename(tmpRel, destRel); err != nil {
		_ = root.Remove(tmpRel)
		return wrapRootErr(err)
	}
	syncTarget := vaultRoot
	if dirRel != "." && dirRel != "" {
		syncTarget = filepath.Join(vaultRoot, filepath.FromSlash(dirRel))
	}
	if err := syncDir(syncTarget); err != nil {
		return fmt.Errorf("fsync dir %s: %w", syncTarget, err)
	}
	return nil
}

// atomicWriteNoteFile dispatches vault-scoped writes through os.OpenRoot and
// loose-file writes through atomicWriteFile.
func atomicWriteNoteFile(vaultRoot, absPath, relPath string, data []byte, perm os.FileMode) error {
	if vaultRoot != "" && relPath != "" {
		return atomicWriteInRoot(vaultRoot, relPath, data, perm)
	}
	return atomicWriteFile(absPath, data, perm)
}

// createFileExclusive creates targetPath with atomic no-replace publication:
// writes and fsyncs data into a staged temp file in the destination directory
// first, then publishes without replacement via os.Link(tmp, target) so
// concurrent readers never observe empty or partially written files. Returns
// os.ErrExist cleanly if targetPath already exists.
func createFileExclusive(targetPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create parent dir %s: %w", dir, err)
	}

	tmp, tmpPath, err := openTempInDir(dir, perm)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write staged %s: %w", targetPath, err)
	}
	if perm != 0 {
		if err := tmp.Chmod(perm); err != nil {
			cleanup()
			return fmt.Errorf("chmod staged %s: %w", targetPath, err)
		}
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("fsync staged %s: %w", targetPath, err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close staged %s: %w", targetPath, err)
	}

	linkErr := os.Link(tmpPath, targetPath)
	_ = os.Remove(tmpPath)
	if linkErr != nil {
		if errors.Is(linkErr, os.ErrExist) {
			return os.ErrExist
		}
		if isHardLinkUnsupported(linkErr) {
			return createFileExclusiveFallback(targetPath, data, perm)
		}
		return fmt.Errorf("publish %s: %w", targetPath, linkErr)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("fsync dir %s: %w", dir, err)
	}
	return nil
}

func isHardLinkUnsupported(err error) bool {
	return errors.Is(err, syscall.EXDEV) ||
		errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.EPERM)
}

func createFileExclusiveFallback(targetPath string, data []byte, perm os.FileMode) error {
	createMode := os.FileMode(0o600)
	if perm == 0 {
		createMode = 0o666
	}
	f, err := os.OpenFile(targetPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, createMode)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(targetPath)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write %s: %w", targetPath, err)
	}
	if perm != 0 {
		if err := f.Chmod(perm); err != nil {
			cleanup()
			return fmt.Errorf("chmod %s: %w", targetPath, err)
		}
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("fsync %s: %w", targetPath, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(targetPath)
		return fmt.Errorf("close %s: %w", targetPath, err)
	}
	return syncDir(filepath.Dir(targetPath))
}

// createInRootExclusive creates a new file inside vaultRoot using os.OpenRoot
// with staged temp write + fsync + root.Link atomic no-replace publication.
func createInRootExclusive(vaultRoot, relPath string, data []byte, perm os.FileMode) error {
	cleanRel, ok := cleanVaultRelPath(relPath)
	if !ok {
		return fmt.Errorf("%w: %q", errPathEscapesVault, relPath)
	}
	root, err := os.OpenRoot(vaultRoot)
	if err != nil {
		return fmt.Errorf("open vault root %s: %w", vaultRoot, err)
	}
	defer root.Close()

	if _, lerr := root.Lstat(cleanRel); lerr == nil {
		return os.ErrExist
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return wrapRootErr(lerr)
	}

	dirRel := path.Dir(cleanRel)
	if dirRel != "." && dirRel != "" {
		if err := root.MkdirAll(dirRel, 0o755); err != nil {
			return wrapRootErr(err)
		}
	}
	if err := verifyDirContainment(vaultRoot, dirRel); err != nil {
		return err
	}

	tmp, tmpRel, err := openTempInRoot(root, dirRel, perm)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = root.Remove(tmpRel)
	}

	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write staged %s: %w", cleanRel, err)
	}
	if perm != 0 {
		if err := tmp.Chmod(perm); err != nil {
			cleanup()
			return fmt.Errorf("chmod staged %s: %w", cleanRel, err)
		}
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("fsync staged %s: %w", cleanRel, err)
	}
	if err := tmp.Close(); err != nil {
		_ = root.Remove(tmpRel)
		return fmt.Errorf("close staged %s: %w", cleanRel, err)
	}

	linkErr := root.Link(tmpRel, cleanRel)
	_ = root.Remove(tmpRel)
	if linkErr != nil {
		if errors.Is(linkErr, os.ErrExist) {
			return os.ErrExist
		}
		return wrapRootErr(linkErr)
	}
	syncTarget := vaultRoot
	if dirRel != "." && dirRel != "" {
		syncTarget = filepath.Join(vaultRoot, filepath.FromSlash(dirRel))
	}
	if err := syncDir(syncTarget); err != nil {
		return fmt.Errorf("fsync dir %s: %w", syncTarget, err)
	}
	return nil
}

func createNoteExclusive(vaultRoot, absPath, relPath string, data []byte, perm os.FileMode) error {
	if vaultRoot != "" && relPath != "" {
		return createInRootExclusive(vaultRoot, relPath, data, perm)
	}
	return createFileExclusive(absPath, data, perm)
}

// readNoteFile reads a note strictly inside os.OpenRoot(vaultRoot) when
// vault-scoped, preventing in-vault symlinks from reading files outside the vault.
func readNoteFile(vaultRoot, absPath, relPath string) ([]byte, os.FileInfo, error) {
	if vaultRoot != "" && relPath != "" {
		cleanRel, ok := cleanVaultRelPath(relPath)
		if !ok {
			return nil, nil, fmt.Errorf("%w: %q", errPathEscapesVault, relPath)
		}
		root, err := os.OpenRoot(vaultRoot)
		if err != nil {
			return nil, nil, fmt.Errorf("open vault root %s: %w", vaultRoot, err)
		}
		defer root.Close()

		info, err := root.Stat(cleanRel)
		if err != nil {
			return nil, nil, wrapRootErr(err)
		}
		if info.IsDir() {
			return nil, nil, fmt.Errorf("path is a directory: %s", cleanRel)
		}
		raw, err := root.ReadFile(cleanRel)
		if err != nil {
			return nil, nil, wrapRootErr(err)
		}
		return raw, info, nil
	}

	info, err := os.Stat(absPath)
	if err != nil {
		return nil, nil, err
	}
	if info.IsDir() {
		return nil, nil, fmt.Errorf("path is a directory: %s", absPath)
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil, nil, err
	}
	return raw, info, nil
}

// statNoteInRoot stats relPath strictly through os.OpenRoot(vaultRoot).
func statNoteInRoot(vaultRoot, relPath string) (os.FileInfo, error) {
	cleanRel, ok := cleanVaultRelPath(relPath)
	if !ok {
		return nil, fmt.Errorf("%w: %q", errPathEscapesVault, relPath)
	}
	root, err := os.OpenRoot(vaultRoot)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Stat(cleanRel)
	if err != nil {
		return nil, wrapRootErr(err)
	}
	return info, nil
}

// lstatNoteInRoot lstats relPath strictly through os.OpenRoot(vaultRoot).
func lstatNoteInRoot(vaultRoot, relPath string) (os.FileInfo, error) {
	cleanRel, ok := cleanVaultRelPath(relPath)
	if !ok {
		return nil, fmt.Errorf("%w: %q", errPathEscapesVault, relPath)
	}
	root, err := os.OpenRoot(vaultRoot)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(cleanRel)
	if err != nil {
		return nil, wrapRootErr(err)
	}
	return info, nil
}

// checkTargetContainmentInRoot verifies that relPath (even if it does not yet
// exist) does not traverse or land on a symlink escaping vaultRoot.
func checkTargetContainmentInRoot(vaultRoot, relPath string) error {
	cleanRel, ok := cleanVaultRelPath(relPath)
	if !ok {
		return fmt.Errorf("%w: %q", errPathEscapesVault, relPath)
	}
	root, err := os.OpenRoot(vaultRoot)
	if err != nil {
		return err
	}
	defer root.Close()

	linfo, lerr := root.Lstat(cleanRel)
	if lerr == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			if _, serr := root.Stat(cleanRel); serr != nil && !errors.Is(serr, os.ErrNotExist) {
				return wrapRootErr(serr)
			}
			if _, rerr := resolveSymlinkWithinVault(vaultRoot, cleanRel); rerr != nil {
				return rerr
			}
		}
		return nil
	}
	if !errors.Is(lerr, os.ErrNotExist) {
		return wrapRootErr(lerr)
	}
	// Walk existing ancestor directories via root.Stat to catch escaping dir symlinks
	// when the leaf does not exist yet.
	cur := path.Dir(cleanRel)
	for cur != "." && cur != "" && cur != "/" {
		_, serr := root.Stat(cur)
		if serr == nil {
			return nil
		}
		if !errors.Is(serr, os.ErrNotExist) {
			return wrapRootErr(serr)
		}
		cur = path.Dir(cur)
	}
	return nil
}

func removeNoteFile(vaultRoot, absPath, relPath string) error {
	if vaultRoot != "" && relPath != "" {
		cleanRel, ok := cleanVaultRelPath(relPath)
		if !ok {
			return fmt.Errorf("%w: %q", errPathEscapesVault, relPath)
		}
		root, err := os.OpenRoot(vaultRoot)
		if err != nil {
			return fmt.Errorf("open vault root %s: %w", vaultRoot, err)
		}
		defer root.Close()

		if _, serr := root.Stat(cleanRel); serr != nil && !errors.Is(serr, os.ErrNotExist) {
			return wrapRootErr(serr)
		}
		if err := root.Remove(cleanRel); err != nil {
			return wrapRootErr(err)
		}
		dirRel := path.Dir(cleanRel)
		syncTarget := vaultRoot
		if dirRel != "." && dirRel != "" {
			syncTarget = filepath.Join(vaultRoot, filepath.FromSlash(dirRel))
		}
		_ = syncDir(syncTarget)
		return nil
	}
	if err := os.Remove(absPath); err != nil {
		return err
	}
	_ = syncDir(filepath.Dir(absPath))
	return nil
}

func moveNoteInRootAtomicNoReplace(vaultRoot, srcRel, dstRel string) error {
	cleanSrc, ok := cleanVaultRelPath(srcRel)
	if !ok {
		return fmt.Errorf("%w: %q", errPathEscapesVault, srcRel)
	}
	cleanDst, ok := cleanVaultRelPath(dstRel)
	if !ok {
		return fmt.Errorf("%w: %q", errPathEscapesVault, dstRel)
	}
	root, err := os.OpenRoot(vaultRoot)
	if err != nil {
		return fmt.Errorf("open vault root %s: %w", vaultRoot, err)
	}
	defer root.Close()

	if _, err := root.Stat(cleanSrc); err != nil {
		return wrapRootErr(err)
	}
	if _, lerr := root.Lstat(cleanDst); lerr == nil {
		return os.ErrExist
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return wrapRootErr(lerr)
	}
	dirRel := path.Dir(cleanDst)
	if dirRel != "." && dirRel != "" {
		if err := root.MkdirAll(dirRel, 0o755); err != nil {
			return wrapRootErr(err)
		}
	}
	if err := verifyDirContainment(vaultRoot, dirRel); err != nil {
		return err
	}
	if err := root.Link(cleanSrc, cleanDst); err != nil {
		if errors.Is(err, os.ErrExist) {
			return os.ErrExist
		}
		return wrapRootErr(err)
	}
	dstSync := vaultRoot
	if dirRel != "." && dirRel != "" {
		dstSync = filepath.Join(vaultRoot, filepath.FromSlash(dirRel))
	}
	_ = syncDir(dstSync)
	if rmErr := root.Remove(cleanSrc); rmErr != nil {
		_ = root.Remove(cleanDst)
		return wrapRootErr(rmErr)
	}
	srcDirRel := path.Dir(cleanSrc)
	srcSync := vaultRoot
	if srcDirRel != "." && srcDirRel != "" {
		srcSync = filepath.Join(vaultRoot, filepath.FromSlash(srcDirRel))
	}
	_ = syncDir(srcSync)
	return nil
}

// syncDir flushes directory metadata after rename/create/remove where supported.
func syncDir(dirPath string) error {
	d, err := os.Open(dirPath)
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil && !errors.Is(syncErr, syscall.EINVAL) && !errors.Is(syncErr, syscall.EBADF) && !errors.Is(syncErr, syscall.ENOTSUP) {
		return syncErr
	}
	if closeErr != nil && !errors.Is(closeErr, syscall.EINVAL) && !errors.Is(closeErr, syscall.EBADF) {
		return closeErr
	}
	return nil
}
