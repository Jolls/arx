package docfiles

import (
	"os"
	"path/filepath"
	"testing"
)

func TestComputeAttachmentHash(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("same content"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("same content"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "folder"), 0755); err != nil {
		t.Fatal(err)
	}
	contentHash := HashBytes([]byte("same content"))

	cases := []struct {
		name string
		root string
		link string
		want string // "" means "just check it's non-empty and equals HashLinkString(link)"
	}{
		{"single file present", root, "LOCAL:a.txt", contentHash},
		{"identical content, different name, same hash", root, "LOCAL:b.txt", contentHash},
		{"directory-style link hashes the string, not the dir", root, "LOCAL:folder\\", ""},
		{"http url hashes the string", root, "https://example.com/x.pdf", ""},
		{"UNC path hashes the string", root, `\\server\share\x.pdf`, ""},
		{"missing local file falls back to string hash", root, "LOCAL:missing.txt", ""},
		{"path traversal falls back to string hash", root, "LOCAL:..\\escape.txt", ""},
		{"empty root falls back to string hash", "", "LOCAL:a.txt", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ComputeAttachmentHash(c.root, c.link)
			if len(got) != 64 {
				t.Fatalf("ComputeAttachmentHash(%q, %q) = %q, want 64 hex chars", c.root, c.link, got)
			}
			want := c.want
			if want == "" {
				want = HashLinkString(c.link)
			}
			if got != want {
				t.Errorf("ComputeAttachmentHash(%q, %q) = %q, want %q", c.root, c.link, got, want)
			}
		})
	}

	if got := ComputeAttachmentHash(root, "LOCAL:a.txt"); got == ComputeAttachmentHash(root, "LOCAL:folder\\") {
		t.Errorf("file content hash should not equal the directory-link string hash by coincidence in this test")
	}
}

// A LOCAL: link that escapes root through a symlink hashes as the link string,
// never the outside file's content (#117, #519).
func TestComputeAttachmentHash_SymlinkEscape(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	outside := filepath.Join(parent, "outside")
	for _, d := range []string{root, outside} {
		if err := os.Mkdir(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("OUTSIDE"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	link := "LOCAL:link/secret.txt"
	if got, want := ComputeAttachmentHash(root, link), HashLinkString(link); got != want {
		t.Errorf("ComputeAttachmentHash(%q) = %q, want the link-string hash %q", link, got, want)
	}
}
