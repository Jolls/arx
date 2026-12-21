// Package docfiles is the HTTP-free filesystem layer for Doc Control, supplier and PO folders: path guards, attachment writers, file naming and content hashing. Every function takes its root as a parameter.
package docfiles

import (
	"os"
	"path/filepath"
	"strings"
)

// SplatParts splits a URL splat on "/" into safe single path segments: each is
// trimmed, "", "." and ".." are dropped, and only filepath.Base of the rest is
// kept. The only splat parser for SafePath and the PO/supplier folder routes (#519).
func SplatParts(splat string) []string {
	var clean []string
	for seg := range strings.SplitSeq(splat, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." {
			continue
		}
		base := filepath.Base(seg)
		if base != "" && base != "." && base != ".." {
			clean = append(clean, base)
		}
	}
	return clean
}

// SupplierRoot is the filesystem root for supplier files and company_attachment
// LOCAL: links: SUPPLIER_FILES_ROOT, falling back to DOC_CONTROL_ROOT. The only
// definition of that fallback (#519).
func SupplierRoot(supplierFilesRoot, docControlRoot string) string {
	if supplierFilesRoot != "" {
		return supplierFilesRoot
	}
	return docControlRoot
}

// SafePath sanitises a URL splat and resolves it under root.
// Returns the absolute path and true, or ("", false) if the result
// would escape root (path traversal attempt).
func SafePath(root, splat string) (string, bool) {
	clean := SplatParts(splat)

	result := root
	if len(clean) > 0 {
		result = filepath.Join(root, filepath.Join(clean...))
	}

	absRoot, err1 := filepath.Abs(root)
	absResult, err2 := filepath.Abs(result)
	if err1 != nil || err2 != nil {
		return "", false
	}
	// Ensure result is actually inside root
	if !strings.HasPrefix(absResult+string(filepath.Separator), absRoot+string(filepath.Separator)) &&
		absResult != absRoot {
		return "", false
	}
	// The check above is lexical; a symlink inside root could still point
	// outside it. Compare fully-resolved paths (#117).
	if !resolvedInside(absRoot, absResult) {
		return "", false
	}
	return result, true
}

// resolvedInside reports whether absPath, with symlinks resolved, is root or
// inside root (also resolved). Both arguments must be absolute.
func resolvedInside(absRoot, absPath string) bool {
	realRoot, err1 := resolveExisting(absRoot)
	realResult, err2 := resolveExisting(absPath)
	if err1 != nil || err2 != nil {
		return false
	}
	return realResult == realRoot ||
		strings.HasPrefix(realResult, realRoot+string(filepath.Separator))
}

// resolveExisting resolves symlinks in p. Missing trailing components (e.g. an
// upload target not yet created) are re-appended to the resolved deepest
// existing ancestor, since EvalSymlinks errors on a nonexistent path.
func resolveExisting(p string) (string, error) {
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(p)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return resolved, nil
		}
		parent := filepath.Dir(p)
		if !os.IsNotExist(err) || parent == p {
			return "", err
		}
		// A dangling symlink also reports not-exist; it is not a missing
		// component, so refuse rather than strip it and check its parent.
		if _, lerr := os.Lstat(p); lerr == nil {
			return "", err
		}
		tail = append(tail, filepath.Base(p))
		p = parent
	}
}
