package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"arx/internal/records"
	"arx/internal/urlutil"
)

// applyResultFormat renders a recorded result through a step's number format
// (e.g. "0.00", "0%"); values or formats it doesn't understand pass through.
func applyResultFormat(val, format string) string {
	if val == "" {
		return val
	}
	f := strings.TrimSpace(format)
	if f == "" || f == "General" || f == "@" {
		return val
	}
	isPercent := strings.HasSuffix(f, "%")
	numFmt := strings.TrimSuffix(f, "%")
	if numFmt != "0" && !strings.HasPrefix(numFmt, "0.") {
		return val
	}
	decimals := 0
	if idx := strings.Index(numFmt, "."); idx >= 0 {
		decimals = len(numFmt) - idx - 1
	}
	v, err := strconv.ParseFloat(val, 64)
	if err != nil {
		return val
	}
	if isPercent {
		v *= 100
	}
	result := fmt.Sprintf("%.*f", decimals, v)
	if isPercent {
		result += "%"
	}
	return result
}

func recordsFormatDate(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02")
}

// imageResultRe matches a test-record image filename: either the legacy
// dashed VBA shape (SN-..._rID-4..._tID-5...) or the new no-dash shape written
// by the Go paste feature (SN..._rID45_tID6...). "-?\d+" after RID/TID
// requires a digit run right after the token (with an optional dash before
// it), so free text that merely contains the substrings "_RID"/"_TID" without
// being followed by digits (e.g. "SNAPSHOT_RIDGE_TIDY") does not match.
var imageResultRe = regexp.MustCompile(`(?i)^SN[A-Z0-9-]*_RID-?\d+.*_TID-?\d+`)

// imageResult returns true for a result value that is a test-record image
// filename (see imageResultRe). Legacy values may lack a file extension
// (ServeImage auto-appends ".PNG"), so this stays pattern-based rather than
// checking urlutil.IsImage.
func imageResult(val string) bool {
	return imageResultRe.MatchString(val)
}

// attachRowKind classifies a Level-0 result row for the record view's
// attachment sections: "image" (thumbnail gallery), "file" (plain-link
// list, currently PDF only, #446), or "" (not an attachment — a plain data
// value, or a legacy pre-#587 row whose value doesn't match the image
// filename shape). Computes the row's value/PDF-ness once rather than
// re-deriving them per candidate kind.
func attachRowKind(row records.ResultRow) string {
	val := row.EffectiveValue()
	if val == "" {
		return ""
	}
	isAttach := row.Step != nil && row.Step.PFType == "attach"
	if !isAttach && !imageResult(val) {
		return ""
	}
	if urlutil.IsPDF(val) {
		return "file"
	}
	return "image"
}

// isAttachRow returns true for any row attachRowKind classifies as an image or file —
// the gate for the main results table's thumbnail/link cell.
func isAttachRow(row records.ResultRow) bool {
	return attachRowKind(row) != ""
}

// splitAttachRows partitions a record's Level-0 result rows into the image
// gallery and file-list rows shown on the record detail/print pages (#446).
// Shared by RecordDetail and RecordPrint.
func splitAttachRows(resultRows []records.ResultRow) (imageRows, fileRows []records.ResultRow) {
	for _, row := range resultRows {
		if row.Level != 0 {
			continue
		}
		switch attachRowKind(row) {
		case "image":
			imageRows = append(imageRows, row)
		case "file":
			fileRows = append(fileRows, row)
		}
	}
	return imageRows, fileRows
}
