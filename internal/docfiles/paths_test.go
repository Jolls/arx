package docfiles

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestSupplierRoot(t *testing.T) {
	for _, c := range []struct{ sup, doc, want string }{
		{"S", "D", "S"},
		{"", "D", "D"},
		{"S", "", "S"},
		{"", "", ""},
	} {
		if got := SupplierRoot(c.sup, c.doc); got != c.want {
			t.Errorf("SupplierRoot(%q, %q) = %q, want %q", c.sup, c.doc, got, c.want)
		}
	}
}

// A symlink inside root that points outside it must be rejected (#117).
func TestSafePath_SymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}

	for _, splat := range []string{"link", "link/secret.txt", "link/not-yet-created.txt"} {
		if got, ok := SafePath(root, splat); ok {
			t.Errorf("SafePath(root, %q) = %q, ok=true, want rejected", splat, got)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "missing.txt"), filepath.Join(root, "dangling")); err == nil {
		if got, ok := SafePath(root, "dangling"); ok {
			t.Errorf("SafePath(root, \"dangling\") = %q, ok=true, want rejected", got)
		}
	}
	if _, ok := SafePath(root, "new-upload.txt"); !ok {
		t.Error("nonexistent leaf directly under root should be allowed")
	}
}

func TestSafePath(t *testing.T) {
	root := filepath.Join("some", "root")

	cases := []struct {
		name  string
		splat string
		want  string // expected returned path
	}{
		{"empty stays at root", "", root},
		{"nested path", "sub/dir/file.txt", filepath.Join(root, "sub", "dir", "file.txt")},
		{"leading slash ignored", "/etc/passwd", filepath.Join(root, "etc", "passwd")},
		{"dotdot segments stripped", "../../etc", filepath.Join(root, "etc")},
		{"interior dotdot stripped", "foo/../bar", filepath.Join(root, "foo", "bar")},
	}
	for _, c := range cases {
		got, ok := SafePath(root, c.splat)
		if !ok {
			t.Errorf("%s: SafePath(%q, %q) ok=false, want true", c.name, root, c.splat)
			continue
		}
		if got != c.want {
			t.Errorf("%s: SafePath(%q, %q) = %q, want %q", c.name, root, c.splat, got, c.want)
		}
		if strings.Contains(got, "..") {
			t.Errorf("%s: SafePath result %q still contains ..", c.name, got)
		}
	}
}

// splatCases are shared by TestSplatParts and TestSafePath_StaysInsideRoot.
// Backslash is a separator only on Windows, so those rows differ per OS.
func splatCases() []struct {
	splat string
	want  []string
} {
	windows := runtime.GOOS == "windows"
	pick := func(win, other []string) []string {
		if windows {
			return win
		}
		return other
	}
	return []struct {
		splat string
		want  []string
	}{
		{"", nil},
		{"a/b", []string{"a", "b"}},
		{"../../etc", []string{"etc"}},
		{" a / . /b ", []string{"a", "b"}},
		{"/etc/passwd", []string{"etc", "passwd"}},
		{`a\b`, pick([]string{"b"}, []string{`a\b`})},
		{`..\..\x`, pick([]string{"x"}, []string{`..\..\x`})},
	}
}

func TestSplatParts(t *testing.T) {
	for _, c := range splatCases() {
		if got := SplatParts(c.splat); !reflect.DeepEqual(got, c.want) {
			t.Errorf("SplatParts(%q) = %q, want %q", c.splat, got, c.want)
		}
	}
}

func TestSafePath_StaysInsideRoot(t *testing.T) {
	root := t.TempDir()
	absRoot, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	splats := []string{"C:/x"}
	for _, c := range splatCases() {
		splats = append(splats, c.splat)
	}
	for _, splat := range splats {
		got, ok := SafePath(root, splat)
		if !ok {
			t.Errorf("SafePath(root, %q) ok=false, want true", splat)
			continue
		}
		abs, err := filepath.Abs(got)
		if err != nil {
			t.Fatal(err)
		}
		if abs != absRoot && !strings.HasPrefix(abs, absRoot+string(filepath.Separator)) {
			t.Errorf("SafePath(root, %q) = %q, outside root %q", splat, abs, absRoot)
		}
	}
}
