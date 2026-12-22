// Package settings is the Settings-page data layer (#190, #247): dropdown options, the attachment
// category list and the backup export.
package settings

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"slices"
	"strings"

	"arx/internal/dbq"
)

// Option is one id/name dropdown entry.
type Option struct {
	ID   int
	Name string
}

// BackupTables is the allowlist of tables the backup exports, in export order. users and
// app_config are exported separately (column / row filtering) and are not in the list.
var BackupTables = []string{
	"part", "bom", "company", "contact", "purchase_order", "po_line",
	"part_attachment", "price",
	"mfg_part", "supplier_part", "company_attachment",
	"uom",
	"form", "form_record", "result",
	"form_row", "form_events", "record_events",
	"named_queries", "form_row_history",
	"inventory_transaction", "build", "lot", "unit",
	"genealogy", "purchase_order_history", "record_event_results",
	"part_category", "attachment_category",
}

// BackupUsers and BackupAppConfig are the two tables the backup filters before writing.
const (
	BackupUsers     = "users"
	BackupAppConfig = "app_config"
)

// SecretKeyPrefix marks an app_config key as a shop-wide credential. Any key starting with it, in
// any casing, is left out of the backup (#119); name new credential keys with it.
const SecretKeyPrefix = "secret_"

type Service struct {
	q  *dbq.Queries
	db dbq.DBTX
}

func New(db dbq.DBTX) *Service { return &Service{q: dbq.New(db), db: db} }

// ContactOptions returns active contacts by display name; companyID > 0 scopes to that company's
// contacts, 0 returns all of them.
func (s *Service) ContactOptions(ctx context.Context, companyID int) ([]Option, error) {
	rows, err := s.q.ListContactOptions(ctx, companyID)
	if err != nil {
		return nil, err
	}
	out := make([]Option, 0, len(rows))
	for _, r := range rows {
		out = append(out, Option{ID: r.ID, Name: r.DisplayName})
	}
	return out, nil
}

// SupplierOptions returns active companies by name.
func (s *Service) SupplierOptions(ctx context.Context) ([]Option, error) {
	rows, err := s.q.ListSupplierOptions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Option, 0, len(rows))
	for _, r := range rows {
		out = append(out, Option{ID: r.ID, Name: r.Name})
	}
	return out, nil
}

// AttachmentCategories returns the attachment Category dropdown options in order.
func (s *Service) AttachmentCategories(ctx context.Context) ([]string, error) {
	return s.q.ListAttachmentCategories(ctx)
}

// ReplaceAttachmentCategories replaces the list with cats in order, keeping the first of any
// repeated name. The caller owns the transaction (build the service on the tx).
func (s *Service) ReplaceAttachmentCategories(ctx context.Context, cats []string) error {
	if err := s.q.DeleteAttachmentCategories(ctx); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, c := range cats {
		if seen[c] {
			continue
		}
		seen[c] = true
		if err := s.q.InsertAttachmentCategory(ctx, dbq.InsertAttachmentCategoryParams{DisplayName: c, SortOrder: len(seen) - 1}); err != nil {
			return err
		}
	}
	return nil
}

// QueryTable reads every row of one backup table, except app_config's credential rows: a backup is
// a copy of shop data, not a credential store, and those values are re-enterable in Settings (#104).
// sqlc cannot take a table name, so this is the one raw statement here; the name is checked against
// BackupTables (plus users / app_config) first, so nothing caller-supplied ever reaches the SQL text.
func (s *Service) QueryTable(ctx context.Context, table string) (*sql.Rows, error) {
	if table != BackupUsers && table != BackupAppConfig && !slices.Contains(BackupTables, table) {
		return nil, fmt.Errorf("settings: %q is not a backup table", table)
	}
	query := "SELECT * FROM " + table
	if table == BackupAppConfig {
		query += " WHERE NOT starts_with(lower(setting_key), '" + SecretKeyPrefix + "')"
	}
	return s.db.QueryContext(ctx, query)
}

// WriteBackup writes one CSV per table to zw: BackupTables, then users without password_hash, then
// app_config. Each table is read on its own, so the export is not one snapshot. A table that fails
// does not stop the others; the returned error joins every failure.
func (s *Service) WriteBackup(ctx context.Context, zw *zip.Writer) error {
	var errs []error
	write := func(table string, excludeCols ...string) {
		if err := s.writeTableCSV(ctx, zw, table, excludeCols...); err != nil {
			errs = append(errs, fmt.Errorf("error exporting %s: %w", table, err))
		}
	}
	for _, table := range BackupTables {
		write(table)
	}
	write(BackupUsers, "password_hash")
	write(BackupAppConfig)
	return errors.Join(errs...)
}

// cellText renders a scanned column value. []byte is handled explicitly: a driver that returns a
// varchar as bytes would otherwise render via %v as "[100 105 ...]" (#104).
func cellText(v any) string {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return fmt.Sprintf("%v", v)
}

func (s *Service) writeTableCSV(ctx context.Context, zw *zip.Writer, table string, excludeCols ...string) error {
	rows, err := s.QueryTable(ctx, table)
	if err != nil {
		return err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return err
	}

	// Match exclusions case-insensitively: Postgres folds unquoted mixed-case
	// columns to lowercase, so rows.Columns() casing can differ from the exclude
	// keys (e.g. password_hash) by engine. Normalizing both keeps the exclusion
	// robust regardless of which engine's casing convention is in play.
	excluded := make(map[string]bool, len(excludeCols))
	for _, c := range excludeCols {
		excluded[strings.ToLower(c)] = true
	}

	// Build index map of columns to include.
	include := make([]int, 0, len(cols))
	filteredCols := make([]string, 0, len(cols))
	for i, c := range cols {
		if !excluded[strings.ToLower(c)] {
			include = append(include, i)
			filteredCols = append(filteredCols, c)
		}
	}

	fw, err := zw.Create(table + ".csv")
	if err != nil {
		return err
	}

	cw := csv.NewWriter(fw)
	if err := cw.Write(filteredCols); err != nil {
		return err
	}

	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}

	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		row := make([]string, len(include))
		for j, i := range include {
			if vals[i] == nil {
				row[j] = ""
			} else {
				row[j] = cellText(vals[i])
			}
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}

	// Flush before checking rows.Err, so the entry keeps the rows read before a broken read.
	cw.Flush()
	if err := rows.Err(); err != nil {
		return err
	}
	return cw.Error()
}
