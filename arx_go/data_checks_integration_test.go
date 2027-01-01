//go:build integration

package main

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestIntegration_DataQualityCheckRoutes: each Data Quality check returns its rows as a fragment
// and as CSV, with the part number linking to where the problem is fixed, and leaves out
// inactive parts (#704).
func TestIntegration_DataQualityCheckRoutes(t *testing.T) {
	h := liveHandler(t)
	user := &User{ID: 7, Username: "tester"}
	id, pn := repPart(t, h, "BUY") // no attachments, no preferred supplier, no cost rollup
	asm, asmPN := repPart(t, h, "ASM")
	gone, gonePN := repPart(t, h, "BUY")
	repExec(t, h, `UPDATE part SET is_active=FALSE WHERE id=$1`, gone)
	none, nonePN := repPart(t, h, "BUY")
	repExec(t, h, `UPDATE part SET category=NULL WHERE id=$1`, none)

	for _, c := range []struct {
		key, pn, href, file string
		header, row         []string
	}{
		{"no-attachments", pn, fmt.Sprintf("/part/%d/attachments", id), "data_quality_no_attachments.csv",
			[]string{"Part Number", "Description", "Category"}, []string{pn, "rpt desc", "BUY"}},
		{"category-issues", nonePN, fmt.Sprintf("/part/%d", none), "data_quality_category_issues.csv",
			[]string{"Part Number", "Problem"}, []string{nonePN, "No category set"}},
		{"no-preferred-supplier", pn, fmt.Sprintf("/part/%d/suppliers", id), "data_quality_no_preferred_supplier.csv",
			[]string{"Part Number", "Description", "Category"}, []string{pn, "rpt desc", "BUY"}},
		{"no-rollup", asmPN, fmt.Sprintf("/part/%d/bom", asm), "data_quality_no_rollup.csv",
			[]string{"Part Number", "Description", "Category"}, []string{asmPN, "rpt desc", "ASM"}},
		// BUY parts have no BOM tab, so the link is to the part.
		{"no-rollup", pn, fmt.Sprintf("/part/%d", id), "data_quality_no_rollup.csv",
			[]string{"Part Number", "Description", "Category"}, []string{pn, "rpt desc", "BUY"}},
	} {
		t.Run(c.key, func(t *testing.T) {
			rec := getAs(t, h, "/reports/data-quality/"+c.key, user)
			assertStatusOK(t, rec)
			body := rec.Body.String()
			requireContains(t, c.key, body, `<a href="`+c.href+`">`+c.pn+`</a>`, "data-check-count=")
			if strings.Contains(body, gonePN) {
				t.Errorf("%s lists an inactive part", c.key)
			}

			rec = getAs(t, h, "/reports/data-quality/"+c.key+"/export", user)
			assertStatusOK(t, rec)
			if got, want := rec.Header().Get("Content-Disposition"), fmt.Sprintf("attachment; filename=%q", c.file); got != want {
				t.Errorf("Content-Disposition = %q, want %q", got, want)
			}
			records, err := csv.NewReader(rec.Body).ReadAll()
			if err != nil {
				t.Fatalf("parse CSV: %v", err)
			}
			if len(records) == 0 || !csvRowsContain(records[:1], c.header) || !csvRowsContain(records[1:], c.row) {
				t.Errorf("CSV = %v, want header %v and row %v", records, c.header, c.row)
			}
		})
	}
}

// TestIntegration_SettingsUtilitiesTab: an admin's Settings page holds the Utilities cards, and
// running one returns the shared results fragment.
func TestIntegration_SettingsUtilitiesTab(t *testing.T) {
	h := liveHandler(t)
	admin := &User{ID: seedAdminUserID, Username: "admin", IsAdmin: true}
	rec := getAs(t, h, "/settings", admin)
	assertStatusOK(t, rec)
	requireContains(t, "settings page", rec.Body.String(), `data-check="/settings/utilities/dead-links"`)

	partID, pn := repPart(t, h, "BUY")
	att := repInsert(t, h, `INSERT INTO part_attachment (part_id, file_name, category, is_active) VALUES ($1,'LOCAL:rpt-gone.pdf','Drawing',FALSE) RETURNING id`,
		[]any{partID},
		`UPDATE part SET primary_attachment_id=NULL WHERE primary_attachment_id=$1`,
		`DELETE FROM part_attachment WHERE id=$1`)
	repExec(t, h, `UPDATE part SET primary_attachment_id=$2 WHERE id=$1`, partID, att)

	rec = getAs(t, h, "/settings/utilities/deleted-primary", admin)
	assertStatus(t, "deleted-primary", rec, http.StatusOK)
	requireContains(t, "deleted-primary", rec.Body.String(), "<th>Item</th>", "<th>Problem</th>",
		fmt.Sprintf(`<a href="/part/%d">%s</a>`, partID, pn), "preferred attachment is soft-deleted")
}
