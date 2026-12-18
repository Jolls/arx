// Command backfill_attachment_hash fills part_attachment.hash and
// company_attachment.hash for rows written before #71. Run once per database,
// from the arx_go directory so config/local.json resolves:
//
//	cd arx_go
//	go run ./cmd/backfill_attachment_hash            # dry run: reports counts only
//	go run ./cmd/backfill_attachment_hash -apply     # writes
//
// Reads DOC_CONTROL_ROOT / SUPPLIER_FILES_ROOT the same way the app does, which is
// why this is a Go command and not part of the SQL migration. Set TEST_MODE=true
// (or test_db_name in local.json) to target ArxDev.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"

	arxbase "arx/internal/config"
	arxdb "arx/internal/db"
	"arx/internal/docfiles"
)

// backfillTable runs the same statements against two tables, so it stays raw SQL (sqlc can't take a
// table name; #190). table/idCol/linkCol are constants from main, never user input.
func backfillTable(ctx context.Context, db *sql.DB, table, idCol, linkCol, root string, apply bool) (updated, failed int) {
	rows, err := db.QueryContext(ctx,
		fmt.Sprintf(`SELECT %s, %s FROM %s WHERE hash IS NULL`, idCol, linkCol, table),
	)
	if err != nil {
		log.Fatalf("querying %s: %v", table, err)
	}
	type pending struct {
		id   any
		link string
	}
	var toUpdate []pending
	for rows.Next() {
		var id any
		var link sql.NullString
		if err := rows.Scan(&id, &link); err != nil {
			rows.Close()
			log.Fatalf("scanning %s: %v", table, err)
		}
		toUpdate = append(toUpdate, pending{id: id, link: link.String})
	}
	rows.Close()

	for _, p := range toUpdate {
		hash := docfiles.ComputeAttachmentHash(root, p.link)
		if !apply {
			updated++
			continue
		}
		if _, err := db.ExecContext(ctx,
			fmt.Sprintf(`UPDATE %s SET hash=$1 WHERE %s=$2`, table, idCol),
			hash, p.id); err != nil {
			log.Printf("updating %s %v: %v", table, p.id, err)
			failed++
			continue
		}
		updated++
	}
	return updated, failed
}

func main() {
	apply := flag.Bool("apply", false, "write hashes (default is a dry run that only reports counts)")
	flag.Parse()

	cfg := arxbase.Load("backfill-attachment-hash")
	dsn := cfg.DSN()
	if dsn == "" {
		log.Fatal("no database password configured — run the app once and configure it via Settings first")
	}
	db, err := arxdb.Connect(dsn)
	if err != nil {
		log.Fatalf("connecting to database: %v", err)
	}
	defer db.Close()

	fmt.Printf("Target database: %s\n", cfg.ConnectionSummary())
	if !*apply {
		fmt.Println("Dry run (pass -apply to write). Reporting counts only.")
	}

	ctx := context.Background()

	supplierRoot := docfiles.SupplierRoot(cfg.SupplierFilesRoot, cfg.DocControlRoot)

	pu, pf := backfillTable(ctx, db, "part_attachment", "id", "file_name", cfg.DocControlRoot, *apply)
	fmt.Printf("%s: %d updated, %d failed\n", "part_attachment", pu, pf)

	cu, cf := backfillTable(ctx, db, "company_attachment", "supplier_attachment_id", "file_path", supplierRoot, *apply)
	fmt.Printf("%s: %d updated, %d failed\n", "company_attachment", cu, cf)
}
