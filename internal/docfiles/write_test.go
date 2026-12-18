package docfiles

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

func TestCopyInto(t *testing.T) {
	root := t.TempDir()

	// fresh copy
	existed, err := CopyInto(root, "1234_Drawing_A.pdf", strings.NewReader("hello"))
	if err != nil {
		t.Fatalf("fresh copy error: %v", err)
	}
	if existed {
		t.Fatal("fresh copy reported existed=true")
	}
	got, err := os.ReadFile(filepath.Join(root, "1234_Drawing_A.pdf"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("copied content = %q err %v, want %q", got, err, "hello")
	}

	// collision: does not overwrite, reports existed
	existed, err = CopyInto(root, "1234_Drawing_A.pdf", strings.NewReader("changed"))
	if err != nil {
		t.Fatalf("collision returned error: %v", err)
	}
	if !existed {
		t.Fatal("collision reported existed=false")
	}
	got, _ = os.ReadFile(filepath.Join(root, "1234_Drawing_A.pdf"))
	if string(got) != "hello" {
		t.Fatalf("collision overwrote target: got %q, want unchanged %q", got, "hello")
	}

	// failing reader: error, and no orphan target left behind
	_, err = CopyInto(root, "new.pdf", iotest.ErrReader(io.ErrUnexpectedEOF))
	if err == nil {
		t.Fatal("failing reader did not error")
	}
	if _, statErr := os.Stat(filepath.Join(root, "new.pdf")); !os.IsNotExist(statErr) {
		t.Fatal("failing-reader copy left an orphan target file")
	}
}

// Names reach the writers from form fields and stored file_name values, so
// one that resolves outside root must be refused before touching the disk.
func TestCopyInto_RejectsEscapingNames(t *testing.T) {
	outside := t.TempDir()
	root := filepath.Join(outside, "root")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}

	if _, err := CopyInto(root, "../new.txt", strings.NewReader("x")); err == nil {
		t.Error("copy ../new.txt: want error, got nil")
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("copy wrote a file outside root")
	}
}

func TestReplaceFrom(t *testing.T) {
	root := t.TempDir()
	if _, err := CopyInto(root, "part.pdf", strings.NewReader("original")); err != nil {
		t.Fatal(err)
	}

	if err := ReplaceFrom(root, "part.pdf", strings.NewReader("replaced")); err != nil {
		t.Fatalf("replace error: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "part.pdf"))
	if string(got) != "replaced" {
		t.Fatalf("replaced content = %q, want %q", got, "replaced")
	}

	// a failing reader must leave the original target intact
	if err := ReplaceFrom(root, "part.pdf", iotest.ErrReader(io.ErrUnexpectedEOF)); err == nil {
		t.Fatal("failing reader did not error")
	}
	got, _ = os.ReadFile(filepath.Join(root, "part.pdf"))
	if string(got) != "replaced" {
		t.Fatalf("failed replace altered target: got %q, want unchanged %q", got, "replaced")
	}
}

func TestWriteInto(t *testing.T) {
	root := t.TempDir()

	existed, err := WriteInto(root, "photo.png", []byte("data1"))
	if err != nil || existed {
		t.Fatalf("first write: existed=%v err=%v, want existed=false err=nil", existed, err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "photo.png"))
	if string(got) != "data1" {
		t.Fatalf("file contents = %q, want %q", got, "data1")
	}

	existed, err = WriteInto(root, "photo.png", []byte("data2"))
	if err != nil || !existed {
		t.Fatalf("collision write: existed=%v err=%v, want existed=true err=nil", existed, err)
	}
	got, _ = os.ReadFile(filepath.Join(root, "photo.png"))
	if string(got) != "data1" {
		t.Fatalf("collision write must not overwrite; got %q", got)
	}
}

func TestWriteIntoUnique(t *testing.T) {
	root := t.TempDir()

	name, err := WriteIntoUnique(root, "part Photo.png", ".png", []byte("a"))
	if err != nil || name != "part Photo.png" {
		t.Fatalf("first paste: name=%q err=%v, want %q, nil", name, err, "part Photo.png")
	}

	name, err = WriteIntoUnique(root, "part Photo.png", ".png", []byte("b"))
	if err != nil || name != "part Photo (2).png" {
		t.Fatalf("second paste: name=%q err=%v, want %q, nil", name, err, "part Photo (2).png")
	}

	name, err = WriteIntoUnique(root, "part Photo.png", ".png", []byte("c"))
	if err != nil || name != "part Photo (3).png" {
		t.Fatalf("third paste: name=%q err=%v, want %q, nil", name, err, "part Photo (3).png")
	}
}

// Names that resolve to the root itself or climb out of it are refused by the
// replace helpers before anything is touched (a name ending in ".." passes the
// ".tmp_replace" IsLocal check on the temp name).
func TestReplaceHelpers_RejectEscapingNames(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"sub/..", "..", "../x.pdf", "."} {
		if err := ReplaceFrom(root, name, strings.NewReader("x")); err == nil {
			t.Errorf("ReplaceFrom(%q) = nil, want error", name)
		}
		if err := ReplaceData(root, name, []byte("x")); err == nil {
			t.Errorf("ReplaceData(%q) = nil, want error", name)
		}
	}
	if _, err := os.Stat(root); err != nil {
		t.Errorf("root should be untouched: %v", err)
	}
}

// A symlinked directory inside the root that points outside it must not be
// written through (#117).
func TestWriters_SymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}

	if _, err := CopyInto(root, "link/new.txt", strings.NewReader("x")); err == nil {
		t.Error("CopyInto through symlink dir = nil, want error")
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); err == nil {
		t.Error("file was written outside the root")
	}
	if err := ReplaceFrom(root, "link/victim.txt", strings.NewReader("x")); err == nil {
		t.Error("ReplaceFrom through symlink dir = nil, want error")
	}
	if err := ReplaceData(root, "link/victim.txt", []byte("x")); err == nil {
		t.Error("ReplaceData through symlink dir = nil, want error")
	}
	if b, err := os.ReadFile(victim); err != nil || string(b) != "keep" {
		t.Errorf("victim file changed: %q, %v", b, err)
	}
}
