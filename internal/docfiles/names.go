package docfiles

import (
	"fmt"
	"strings"
	"time"
)

// illegalFileNameChars are characters not permitted in a Windows filename.
const illegalFileNameChars = `<>:"/\|?*`

// descriptionMaxLen caps the part description portion of a generated attachment filename.
const descriptionMaxLen = 20

// BuildAttachmentFileName produces the base filename for an imported attachment:
// "<PartNumber> <Rev> <Description> <Category><ext>". Blank (or whitespace-only) parts
// are skipped so separators never double up, and the description is truncated to
// descriptionMaxLen. Each part is sanitised of filesystem-illegal characters, and the
// result is always a bare base name (no directory component), so it cannot
// escape the target folder.
//
// This is the sole implementation of the naming convention; the Browse live
// preview in templates/parts/part_attachments.html calls it via
// GET /api/part/{id}/attachment-name rather than duplicating the rule (#558).
func BuildAttachmentFileName(partNumber, rev, description, category, ext string) string {
	description = truncateRunes(strings.TrimSpace(description), descriptionMaxLen)
	var parts []string
	for _, p := range []string{partNumber, rev, description, category} {
		if s := SanitizeFileNamePart(p); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ") + ext
}

// BuildResultImageName produces the base filename for a pasted test-record
// result image: "SN<serial>_rID<recordID>_tID<testID>_<timestamp><ext>".
// Keeps the legacy SN/rID/tID field order but drops the dashes VBA used
// between labels and values, so the write-time timestamp (the only source of
// uniqueness — repeat pastes are not de-duped/suffixed) doesn't visually blend
// with SanitizeFileNamePart's dash-for-illegal-char substitution.
func BuildResultImageName(serial string, recordID, testID int, ext string) string {
	serial = SanitizeFileNamePart(serial)
	timestamp := time.Now().Format("20060102_150405")
	return fmt.Sprintf("SN%s_rID%d_tID%d_%s%s", serial, recordID, testID, timestamp, ext)
}

// truncateRunes returns s truncated to at most n runes.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// SanitizeFileNamePart trims a name part and replaces any filesystem-illegal
// character with '-'.
func SanitizeFileNamePart(s string) string {
	s = strings.TrimSpace(s)
	return strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(illegalFileNameChars, r) {
			return '-'
		}
		return r
	}, s)
}
