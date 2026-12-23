package docfiles

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"arx/internal/usererr"
)

// Target returns <root>/<name> after checking name is a plain relative
// path that names something inside root: not empty, rooted, containing "..", or
// resolving to root itself (e.g. "a/.."), and not reaching outside root through
// a symlink (#117, via resolvedInside).
func Target(root, name string) (string, error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) == "." {
		return "", usererr.Errorf("invalid file name %q", name)
	}
	target := filepath.Join(root, name)
	absRoot, err1 := filepath.Abs(root)
	absTarget, err2 := filepath.Abs(target)
	// absTarget == absRoot catches names Windows normalizes to root itself by
	// stripping trailing dots/spaces (e.g. "...", ". .") (#554).
	if err1 != nil || err2 != nil || absTarget == absRoot || !resolvedInside(absRoot, absTarget) {
		return "", usererr.Errorf("invalid file name %q", name)
	}
	return target, nil
}

// CopyInto streams src into <root>/<name> without overwriting.
// If the target already exists it returns (true, nil) and writes nothing.
// A failure leaves no orphan target behind. name must stay inside root.
func CopyInto(root, name string, src io.Reader) (existed bool, err error) {
	target, err := Target(root, name)
	if err != nil {
		return false, err
	}
	dst, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		if os.IsExist(err) {
			return true, nil
		}
		return false, err
	}

	// Close dst before any cleanup so os.Remove isn't blocked by an open handle
	// (Windows sharing violation).
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(target)
		if copyErr != nil {
			return false, copyErr
		}
		return false, closeErr
	}
	return false, nil
}

// WriteInto writes data to <root>/<name> without overwriting.
// If the target already exists it returns (true, nil) and does not write.
// A write failure leaves no orphan target behind.
func WriteInto(root, name string, data []byte) (existed bool, err error) {
	return CopyInto(root, name, bytes.NewReader(data))
}

// WriteIntoUnique calls WriteInto, retrying with " (2)",
// " (3)", ... appended before ext on collision. name must already include ext.
func WriteIntoUnique(root, name, ext string, data []byte) (finalName string, err error) {
	base := strings.TrimSuffix(name, ext)
	candidate := name
	for attempt := 1; attempt <= 20; attempt++ {
		existed, err := WriteInto(root, candidate, data)
		if err != nil {
			return "", err
		}
		if !existed {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s (%d)%s", base, attempt+1, ext)
	}
	return "", usererr.Errorf("could not find a unique name for %q after 20 attempts", name)
}

// CopyIntoUnique calls CopyInto, retrying with
// " (2)", " (3)", ... appended before ext on collision. name must already
// include ext. Safe to retry against the same src: a collision is detected
// before src is read, so no bytes are consumed on a failed attempt.
func CopyIntoUnique(root, name, ext string, src io.Reader) (finalName string, err error) {
	base := strings.TrimSuffix(name, ext)
	candidate := name
	for attempt := 1; attempt <= 20; attempt++ {
		existed, err := CopyInto(root, candidate, src)
		if err != nil {
			return "", err
		}
		if !existed {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s (%d)%s", base, attempt+1, ext)
	}
	return "", usererr.Errorf("could not find a unique name for %q after 20 attempts", name)
}

// ReplaceFrom streams src into root under name, keeping name intact
// even if the copy fails: it copies to a temporary sibling file first and only
// removes the existing file and swaps the temp file into place once the copy
// has fully succeeded, so a mid-copy failure never leaves name missing.
func ReplaceFrom(root, name string, src io.Reader) error {
	target, err := Target(root, name)
	if err != nil {
		return err
	}
	tmpName := name + ".tmp_replace"
	existed, err := CopyInto(root, tmpName, src)
	if err != nil {
		return err
	}
	if existed {
		return usererr.Errorf("a temporary file %q already exists; please try again", tmpName)
	}
	tmpPath := filepath.Join(root, tmpName)
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	return nil
}

// ReplaceData writes data into <root>/<name>, keeping name intact
// even if the write fails: it writes to a temporary sibling file first and
// only removes the existing file and swaps the temp file into place once the
// write has fully succeeded. Mirrors ReplaceFrom's copy-then-swap for
// byte data instead of an io.Reader source.
func ReplaceData(root, name string, data []byte) error {
	target, err := Target(root, name)
	if err != nil {
		return err
	}
	tmpName := name + ".tmp_replace"
	existed, err := WriteInto(root, tmpName, data)
	if err != nil {
		return err
	}
	if existed {
		return usererr.Errorf("a temporary file %q already exists; please try again", tmpName)
	}
	tmpPath := filepath.Join(root, tmpName)
	if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	return nil
}
