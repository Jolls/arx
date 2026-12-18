package docfiles

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"strings"

	"arx/internal/urlutil"
)

// HashBytes returns the lowercase-hex SHA-256 of data. Used where the bytes are
// already in memory (clipboard paste, DigiKey import) so the file isn't re-read.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HashLinkString returns the lowercase-hex SHA-256 of an attachment link string.
// Used for directory-style LOCAL: links, http(s) URLs, absolute/UNC paths, and as
// the fallback when a LOCAL: file can't be read.
func HashLinkString(link string) string {
	return HashBytes([]byte(link))
}

// ComputeAttachmentHash returns the hash identifying one attachment link (#71):
// the file's content for a single-file LOCAL: link under root, or the link string
// itself for a directory-style LOCAL: link, an http(s) URL, an absolute path, or a
// LOCAL: file that is missing/unreadable. root is the filesystem root the table's
// LOCAL: links resolve against — DocControlRoot for part_attachment,
// SupplierRoot(...) for company_attachment. Never returns "".
func ComputeAttachmentHash(root, link string) string {
	if root == "" || !urlutil.IsLocalFile(link) || urlutil.IsLocalDir(link) {
		return HashLinkString(link)
	}
	rel := strings.ReplaceAll(urlutil.StripLocalPrefix(link), "\\", "/")
	path, ok := SafePath(root, rel)
	if !ok {
		return HashLinkString(link)
	}
	f, err := os.Open(path)
	if err != nil {
		return HashLinkString(link)
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return HashLinkString(link)
	}
	return hex.EncodeToString(sum.Sum(nil))
}
