# Changelog

All notable changes to this project will be documented in this file.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.8.227] - 2027-01-01
### Added
- Data Quality checks for duplicate supplier links, unusable preferred suppliers, BOM parts with no cost, unusable default contacts, negative stock, lot-tracked stock without a lot, BOM loops, BOM lines with no quantity, inactive parts on BOMs and parts repeated on a BOM ([#704](https://github.com/Jolls/arx/issues/704))
- Utilities checks for stock that doesn't match its transactions, look-alike records and PO lines linked to the wrong part ([#704](https://github.com/Jolls/arx/issues/704))
- Adding or editing a supplier link warns when the part already has a link to that supplier ([#705](https://github.com/Jolls/arx/issues/705))
### Changed
- "Data Quality Gaps" is now "Data Quality": its checks are grouped, load one by one and each has a CSV export. "Part category issues" moved there from Utilities ([#704](https://github.com/Jolls/arx/issues/704))
- Utilities is a tab of its own in Settings ([#704](https://github.com/Jolls/arx/issues/704))
- The preferred supplier check covers every Purchased category, not only BUY and FAB ([#704](https://github.com/Jolls/arx/issues/704))
- Saving a BOM refuses a loop, and a new or changed line without a quantity above zero ([#704](https://github.com/Jolls/arx/issues/704))
### Fixed
- A vendor part number that differs only in capitals, spaces or dashes no longer creates or suggests a second supplier link ([#705](https://github.com/Jolls/arx/issues/705))

## [0.8.226] - 2027-01-01
### Changed
- A part's Suppliers tab lists the preferred supplier first. When a part has two links to the same supplier, the link added first is used ([#694](https://github.com/Jolls/arx/issues/694))
### Removed
- The Preference setting (Primary, Alternate, Backup) on supplier links; Preferred is the only ranking ([#694](https://github.com/Jolls/arx/issues/694))

## [0.8.225] - 2027-01-01
### Fixed
- Create RFQs no longer subtracts stock for parts whose category has Inventory off, such as services and tooling, so it orders the full quantity ([#700](https://github.com/Jolls/arx/issues/700))

## [0.8.224] - 2027-01-01
### Changed
- MFG parts are Purchased by default in new databases, so Create RFQs orders the part itself. Existing databases keep their setting; it can be ticked in Settings → Part Categories ([#690](https://github.com/Jolls/arx/issues/690))
- "Part category issues" also lists a part without a BOM when its category has both Purchased and BOM on ([#690](https://github.com/Jolls/arx/issues/690))

## [0.8.223] - 2026-12-31
### Changed
- "Reorder Min" is now "Reorder Point", "Min Incr." is "Min Order Qty", and the "Below Min" badge is "Low Stock" ([#698](https://github.com/Jolls/arx/issues/698))

## [0.8.222] - 2026-12-31
### Added
- Create RFQs lists the parts stock covers with a quantity of 0, so they can still be ordered, and names the sub-assemblies it leaves out because stock covers them ([#689](https://github.com/Jolls/arx/issues/689))
- PO and RFQ lines show a warning when the part's category isn't Purchased, and the part search shows each part's category ([#691](https://github.com/Jolls/arx/issues/691))

## [0.8.221] - 2026-12-31
### Changed
- The preferred attachment of a part or supplier has the green "Preferred" badge instead of a star, and is called "preferred" everywhere instead of "primary" or "default" ([#692](https://github.com/Jolls/arx/issues/692))

## [0.8.220] - 2026-12-31
### Added
- Create RFQs: each supplier section can add its parts to an open RFQ instead of creating a new one; priced lines whose quantity grew are listed afterwards ([#686](https://github.com/Jolls/arx/issues/686))

## [0.8.219] - 2026-12-31
### Added
- Create RFQs: "Exclude items already in inventory" (on by default) and "Top up to reorder minimum" (off by default) choose how quantities are worked out ([#687](https://github.com/Jolls/arx/issues/687))
- Create RFQs raises a quantity to the supplier's Min Incr. and marks it in the preview ([#687](https://github.com/Jolls/arx/issues/687))
### Changed
- Create RFQs no longer adds a short part's reorder minimum unless "Top up to reorder minimum" is checked ([#687](https://github.com/Jolls/arx/issues/687))
### Fixed
- Create RFQs no longer rounds order quantities to 5 digits (123456 was ordered as 123460) ([#687](https://github.com/Jolls/arx/issues/687))

## [0.8.218] - 2026-12-30
### Added
- `/parts`: "Used In" column with the number of assemblies whose BOM lists the part, also in Export CSV ([#665](https://github.com/Jolls/arx/issues/665))
### Fixed
- Where Used tab: the "Used in N assemblies" footer counts an assembly once when it lists the part on several lines ([#665](https://github.com/Jolls/arx/issues/665))

## [0.8.217] - 2026-12-30
### Added
- Settings → Connection: "Server Certificate" sets whether Arx checks the database server's certificate and host name (`db_sslmode` / `DB_SSLMODE`, with a separate test value). New installs verify by default; existing ones keep encrypting without verifying until an admin changes it ([#683](https://github.com/Jolls/arx/issues/683))
### Changed
- Building needs Go 1.27.5 or later, and `build.bat` stops if `govulncheck` reports a vulnerability ([#682](https://github.com/Jolls/arx/issues/682))
- A certificate that can't be verified gets its own connection error message ([#683](https://github.com/Jolls/arx/issues/683))
- Dependency bump: pgx 5.13.0 → 5.14.0 ([#669](https://github.com/Jolls/arx/pull/669))
### Security
- `migrate` refuses an `ARX_MIGRATE_DSN` that allows an unencrypted connection, including one with no `sslmode` ([#683](https://github.com/Jolls/arx/issues/683))

## [0.8.216] - 2026-12-30
### Added
- Settings → Utilities: "Part category issues" lists active parts that don't fit their category: data for a setting the category has off, no BOM in a category built from one, or no category ([#677](https://github.com/Jolls/arx/issues/677))
### Changed
- Settings → Utilities opens as a list, and each utility runs on its own ([#677](https://github.com/Jolls/arx/issues/677))

## [0.8.215] - 2026-12-30
### Fixed
- Accepting a suggested vendor part number after saving a PO makes the PO's supplier the preferred one for parts that have none, as adding a supplier or price does ([#679](https://github.com/Jolls/arx/issues/679))

## [0.8.214] - 2026-12-30
### Changed
- Welded, glued and bonded assemblies are `MFG`: clearer built-in `ASM` and `MFG` descriptions and README chart. Migration `20261230130000_676_part_category_joined.sql` updates the two descriptions unless you edited them ([#676](https://github.com/Jolls/arx/issues/676))
- "Parts Missing Attachments" also lists `MFG` parts ([#676](https://github.com/Jolls/arx/issues/676))

## [0.8.213] - 2026-12-30
### Added
- Two built-in part categories: `CAT` / "Catalog Item" for what customers order, and `FIXT` / "Fixture" for tools and fixtures built in-house, which is also in the "Parts Missing Attachments" list. Needs migration `20261230120000_673_part_category_cat_fixt.sql`: close Arx everywhere, run it, then start the new version ([#673](https://github.com/Jolls/arx/issues/673))
- README: a chart for choosing a part category and a table of the default settings ([#673](https://github.com/Jolls/arx/issues/673))
### Changed
- Clearer built-in descriptions for the `BUY`, `FAB`, `MFG`, `RAW`, `TOOL` and `DOC` categories; the migration leaves descriptions you edited alone ([#673](https://github.com/Jolls/arx/issues/673))

## [0.8.212] - 2026-12-29
### Added
- Part categories have an optional description, edited in Settings and shown under the part form's Category dropdown and as a tooltip in the part header bar. Needs migration `20261229120000_671_part_category_description_fab.sql`: close Arx everywhere, run it, then start the new version ([#671](https://github.com/Jolls/arx/issues/671))
- A built-in `FAB` / "Custom Fabricated" category for parts made to our drawing by an outside shop, included in the data-quality lists alongside BUY ([#671](https://github.com/Jolls/arx/issues/671))
- Every settings column in Part Categories has a tooltip saying what it does ([#671](https://github.com/Jolls/arx/issues/671))
### Fixed
- Saving Part Categories no longer overwrites the stored categories with the built-in ones after Arx failed to read them ([#671](https://github.com/Jolls/arx/issues/671))

## [0.8.211] - 2026-12-28
### Removed
- 51 redundant or obsolete tests; the few checks only they made moved into the tests that remain

## [0.8.210] - 2026-12-28
### Added
- Create RFQs: assign parts with no preferred supplier to a supplier in the preview, and ask several suppliers to quote the same parts ([#667](https://github.com/Jolls/arx/issues/667))
- Converting a quote to a PO offers to make its supplier the preferred one for the parts that have none ([#667](https://github.com/Jolls/arx/issues/667))
### Fixed
- Create RFQs says why there is nothing to order, and no longer says so when parts only lack a preferred supplier ([#667](https://github.com/Jolls/arx/issues/667))

## [0.8.209] - 2026-12-28
### Added
- A part's Suppliers tab marks the preferred supplier and has a "Set preferred" button on the others, so a part can be put on an RFQ without a price
### Changed
- Adding a supplier to a part that has no preferred supplier makes it the preferred one
- Removing a part's preferred supplier from its Suppliers tab, or changing that link to another supplier, updates the preferred supplier too, unless the old one still has an active price
- Saving an RFQ adds its supplier to the Suppliers tab of every part on it, without changing the preferred supplier
- Adding a supplier part number suggested after saving a PO or RFQ fills in the part's existing link to that supplier if it has no part number, instead of adding a second link

## [0.8.208] - 2026-12-23
### Changed
- Lot and unit trace pages take the same number of database round trips however many lots and units are linked ([#657](https://github.com/Jolls/arx/issues/657))

## [0.8.207] - 2026-12-23
### Fixed
- Saving a test record no longer clears its Instrument Type when the form no longer lists that type, or lists it in a different case; the stored type is kept as an extra option ([#659](https://github.com/Jolls/arx/issues/659))
- The integration tests pass whether or not `debug_mode` is on in `local.json` ([#660](https://github.com/Jolls/arx/issues/660))

## [0.8.206] - 2026-12-23
### Fixed
- Saving a test record no longer blanks a dropdown result, and its pass/fail, when the stored value isn't an exact match for one of the options; a value that isn't in the list is kept as an extra option ([#656](https://github.com/Jolls/arx/issues/656))

## [0.8.205] - 2026-12-23
### Changed
- Posts are protected from other sites by the browser's own `Sec-Fetch-Site` and `Origin` headers (Go's `http.CrossOriginProtection`), so forms and scripts no longer carry a CSRF token ([#648](https://github.com/Jolls/arx/issues/648))
- A page left open while you sign in as someone else or to another database asks to be reloaded, instead of failing when you save ([#648](https://github.com/Jolls/arx/issues/648))
### Fixed
- A form or upload that is cut off on the way always gets a clear message, and nothing is saved ([#648](https://github.com/Jolls/arx/issues/648))

## [0.8.204] - 2026-12-23
### Changed
- Recording a build and receiving a PO take the same time however many lines there are ([#646](https://github.com/Jolls/arx/issues/646))
### Fixed
- Two builds or PO receipts at the same time could block each other when they shared parts, and one of them failed ([#646](https://github.com/Jolls/arx/issues/646))

## [0.8.203] - 2026-12-23
### Changed
- Creating and saving a PO, saving a BOM and previewing a pasted BOM take the same time however many lines there are ([#646](https://github.com/Jolls/arx/issues/646))

## [0.8.202] - 2026-12-23
### Changed
- Creating, saving, completing and updating a test record, duplicating a form and saving its definition take the same time however many steps there are: the rows are written in one statement ([#646](https://github.com/Jolls/arx/issues/646))

## [0.8.201] - 2026-12-23
### Changed
- Editing a record or a PO and opening a supplier load faster: their independent queries run together, 7 round trips down to 3 for a record and 4 down to 2 for the others ([#647](https://github.com/Jolls/arx/issues/647))

## [0.8.200] - 2026-12-23
### Changed
- Every query runs in one round trip instead of being prepared first, which takes about a third off the first visit to a page ([#645](https://github.com/Jolls/arx/issues/645))

## [0.8.199] - 2026-12-23
### Fixed
- Saving a BOM with a part number that doesn't exist is refused with a message naming it, and the editor keeps what was entered; before, the row was silently dropped ([#644](https://github.com/Jolls/arx/issues/644))

## [0.8.198] - 2026-12-23
### Added
- Tests apply migrations to a scratch database, covering a failing migration, the ledger checks and `NOTICE` output; CI runs them ([#641](https://github.com/Jolls/arx/issues/641))

## [0.8.197] - 2026-12-23
### Fixed
- A save in progress while an admin switches to another database fails with an error, instead of landing in the new database under whoever has the same user id there ([#640](https://github.com/Jolls/arx/issues/640))

## [0.8.196] - 2026-12-23
### Security
- The error shown when a list fails to load is escaped, so it can't be read as HTML

## [0.8.195] - 2026-12-23
### Security
- Changing the server or database in Settings ends every session signed in on the old one, so nobody carries on as a different user with the same id. Everyone signs in once after this update ([#621](https://github.com/Jolls/arx/issues/621))

## [0.8.194] - 2026-12-22
### Changed
- Error messages say in plain words what went wrong, such as "that part number is already in use", instead of showing database or file system text; the detail is in the server log, and on screen in debug mode ([#626](https://github.com/Jolls/arx/issues/626))

## [0.8.193] - 2026-12-22
### Added
- Tests for write paths and gates that neither suite covered: the PO print approval gate, refused build quantities, first-run admin creation, PO and supplier folder uploads, DigiKey credential saving, the attachment batch staging check and the record date on a build at test time ([#627](https://github.com/Jolls/arx/issues/627))

## [0.8.192] - 2026-12-22
### Changed
- Debug mode logs and times SQL through pgx's query tracer, so every statement on the app's connections is covered, including `begin`; times now include reading the rows but not waiting for a connection ([#629](https://github.com/Jolls/arx/issues/629))

## [0.8.191] - 2026-12-22
### Changed
- Creating and updating a PO, setting its status after a receipt and declining an RFQ's other quotes moved from the page handlers into `internal/purchasing` ([#624](https://github.com/Jolls/arx/issues/624))

## [0.8.190] - 2026-12-22
### Changed
- Handlers that save POs, RFQs, records and forms return their errors from the transaction and write the response in one place; messages are unchanged ([#624](https://github.com/Jolls/arx/issues/624))

## [0.8.189] - 2026-12-22
### Changed
- CI runs `golangci-lint`, and its first findings are fixed ([#625](https://github.com/Jolls/arx/issues/625))

## [0.8.188] - 2026-12-22
### Changed
- Four database helpers that only tests use moved out of production code ([#628](https://github.com/Jolls/arx/issues/628))

## [0.8.187] - 2026-12-22
### Changed
- Every Go file is `gofmt`-formatted, and CI checks it ([#628](https://github.com/Jolls/arx/issues/628))

## [0.8.186] - 2026-12-22
### Fixed
- The browser tab on the Lots, Units, Builds and Find pages says "Arx Parts Master" again, not "Arx: Test Records" ([#505](https://github.com/Jolls/arx/issues/505))

## [0.8.185] - 2026-12-22
### Fixed
- Delete, Approve, Convert to PO and similar buttons always ask first, even when clicked while the page is still loading ([#505](https://github.com/Jolls/arx/issues/505))
- Signing in works straight away after switching to another database, instead of sometimes returning to the login page for a minute ([#505](https://github.com/Jolls/arx/issues/505))
- Signing in to a database that needs migrating says so, instead of showing "database error" ([#505](https://github.com/Jolls/arx/issues/505))
- Cancel on a duplicate-file warning removes the imported file even after many earlier warnings were left unanswered ([#505](https://github.com/Jolls/arx/issues/505))
### Security
- Debug SQL logging no longer prints the DigiKey client secret ([#618](https://github.com/Jolls/arx/issues/618))
- A password reset or deactivation ends the user's sessions even if one of their requests is in progress ([#619](https://github.com/Jolls/arx/issues/619))

## [0.8.184] - 2026-12-22
### Fixed
- Columns hidden from the Parts list's Columns menu stay hidden after a reload, filter, sort or page change, so values line up with their headings ([#614](https://github.com/Jolls/arx/issues/614))

## [0.8.183] - 2026-12-22
### Removed
- The one-off `cmd/backfill_attachment_hash` command, now that every ArxProd attachment has a hash ([#505](https://github.com/Jolls/arx/issues/505))

## [0.8.182] - 2026-12-22
### Fixed
- New steps in the form definition editor can be given the P/F type `comment` ([#607](https://github.com/Jolls/arx/issues/607))

## [0.8.181] - 2026-12-22
### Changed
- Each list page's row markup, filter text and CSV export columns are defined in one place, `LIST_VIEWS` in `shared/list.js`; the pages and exports are unchanged ([#582](https://github.com/Jolls/arx/issues/582))

## [0.8.180] - 2026-12-22
### Changed
- Bootstrap's `font-monospace`, `table-responsive` and `d-none` replace the app's own copies of those classes, and every list filter has the same look and a screen-reader label ([#582](https://github.com/Jolls/arx/issues/582))
- The sign-out button, user link and "What's new" banner use Bootstrap classes instead of inline styles ([#582](https://github.com/Jolls/arx/issues/582))

## [0.8.179] - 2026-12-22
### Fixed
- Restoring a draft on the record edit page updates the P/F badges and query pickers, and keeps manual overrides of default results ([#611](https://github.com/Jolls/arx/issues/611))
- Pasting or uploading a file on an attach step updates its P/F badge right away ([#611](https://github.com/Jolls/arx/issues/611))

## [0.8.178] - 2026-12-22
### Fixed
- The records list's "select all" box selects every filtered record instead of sorting the table ([#603](https://github.com/Jolls/arx/issues/603))
- Returning to a test record from "Build this unit" restores the whole draft when the form has attach or query steps, and no longer deletes it ([#604](https://github.com/Jolls/arx/issues/604))
- Autosave on the record edit page waits for Restore or Discard instead of overwriting the offered draft ([#605](https://github.com/Jolls/arx/issues/605))
- Restoring a draft no longer shows a "View" link on attach steps with no file ([#606](https://github.com/Jolls/arx/issues/606))

## [0.8.177] - 2026-12-21
### Changed
- The shared templates' scripts and inline event handlers (help buttons, What's New banner, New Part modal, attachment menu, folder upload) moved into static files, and the lint test now covers every template ([#571](https://github.com/Jolls/arx/issues/571))

## [0.8.176] - 2026-12-21
### Changed
- The vendor edit page's script moved out of the template into `static/suppliers`, a What's New page script that never ran is removed, and the lint test now covers `templates/settings` and `templates/suppliers` ([#571](https://github.com/Jolls/arx/issues/571))

## [0.8.175] - 2026-12-21
### Changed
- The test record pages' scripts and inline event handlers moved out of the templates into `static/records`, and the lint test now covers `templates/records` ([#571](https://github.com/Jolls/arx/issues/571))

## [0.8.174] - 2026-12-21
### Changed
- The PO and RFQ pages' scripts and inline event handlers moved out of the templates into `static/pos`, and the lint test now covers `templates/pos` ([#571](https://github.com/Jolls/arx/issues/571))
### Fixed
- File names in the PO page's "Copy file to PO folder" list are HTML-escaped ([#571](https://github.com/Jolls/arx/issues/571))

## [0.8.173] - 2026-12-21
### Changed
- The parts pages' scripts and inline event handlers moved out of the templates into static files, with a lint test that keeps `templates/parts` free of them; delete confirmations use a shared `data-confirm` ([#571](https://github.com/Jolls/arx/issues/571))

## [0.8.172] - 2026-12-21
### Changed
- Three single-purpose supplier reads are one `GetSupplierBasic` query ([#583](https://github.com/Jolls/arx/issues/583))
- `company_attachment.supplier_id` is an enforced, indexed foreign key. The migration is not breaking; it stops and lists the ids if orphan rows exist ([#583](https://github.com/Jolls/arx/issues/583))
- `SQL/SCHEMA.md` lists the grandfathered naming exceptions and the naming rule for new constraints ([#583](https://github.com/Jolls/arx/issues/583))

## [0.8.171] - 2026-12-21
### Changed
- The DB wrappers log and time statements through one `loggedDB` type; debug output is unchanged ([#581](https://github.com/Jolls/arx/issues/581))
- `config.Base` is merged into `Config`, and `config.Load` uses `cmp.Or` per field; the load order is unchanged ([#581](https://github.com/Jolls/arx/issues/581))
- Browser-tab icons come from the main-tab list, and the DigiKey token and product calls share one request helper ([#581](https://github.com/Jolls/arx/issues/581))

### Fixed
- A cut-off DigiKey response reports the connection error instead of a JSON syntax error ([#581](https://github.com/Jolls/arx/issues/581))

## [0.8.170] - 2026-12-21
### Changed
- The Create RFQs preview reads the whole BOM in one query, so it makes 2 database round trips at any BOM depth instead of one per sub-assembly and supplier ([#579](https://github.com/Jolls/arx/issues/579))
- The backup export runs in the settings service (`WriteBackup`), and credential rows are left out in SQL; the ZIP contents are unchanged ([#579](https://github.com/Jolls/arx/issues/579))

### Fixed
- The backup export logs a table whose read breaks partway, instead of silently writing a cut-off CSV ([#579](https://github.com/Jolls/arx/issues/579))

## [0.8.169] - 2026-12-21
### Changed
- Building a part runs in the inventory service (`PerformBuild`), shared by the Build tab and the record editor; what a build writes is unchanged ([#579](https://github.com/Jolls/arx/issues/579))
- The parts service checks release status and tracking mode and derives the active flag on every save, instead of the form handler ([#579](https://github.com/Jolls/arx/issues/579))
- Part user fields are one `UserFields` array instead of ten separate fields ([#581](https://github.com/Jolls/arx/issues/581))

## [0.8.168] - 2026-12-21
### Changed
- CLAUDE.md names Sonnet 5.6 at medium effort as the default and the minimum for Claude sessions and agents, including `/evaluate-issue`

## [0.8.167] - 2026-12-21
### Changed
- Paste/upload handlers share their preludes: one `readPastedPhoto` for the part photo paste handlers, a status-carrying error and one save tail for the record attach-step handlers, the batch attachment import as a loop over a `batchCtx` instead of a 12-parameter recursion, `return_record` parsed once in the build POST, and `pdfthumb.go` off the deprecated `render.Result.Image`; responses and stored file names are unchanged ([#578](https://github.com/Jolls/arx/issues/578))
- Sourcing, purchasing, supplier and contact handlers share their create/update and edit-page code: one `renderSourcing`/`renderMfgParts`, `saveSupplierPart`, a typed `poLinesFromForm` for PO lines, one `renderPOForm` for the six PO form pages, `buildRFQGrid` over the query rows, `purchasing.NextQuoteNumber` (one query instead of two), and shared supplier/contact edit renders; pages are unchanged ([#577](https://github.com/Jolls/arx/issues/577))

### Fixed
- A supplier or contact update that fails validation re-renders the form posting back to that record, instead of to `/supplier/0` or `/contact/0` ([#577](https://github.com/Jolls/arx/issues/577))

## [0.8.166] - 2026-12-21
### Security
- An admin password reset now signs the user out of every existing session (an admin resetting their own password stays signed in where they did it), and deactivating then reactivating a user no longer revives their old sessions ([#573](https://github.com/Jolls/arx/issues/573))
- Login takes the same time whether or not the username exists, so response timing no longer reveals valid usernames ([#575](https://github.com/Jolls/arx/issues/575))

## [0.8.165] - 2026-12-21
### Changed
- Shared template partials for breadcrumbs, the attachment pages' row menu and duplicate warning, the "Consumed into" popout rows and the part release-status badge, plus `plural`, `orDash` and `intOrBlank` template helpers; pages look and behave the same ([#582](https://github.com/Jolls/arx/issues/582))

## [0.8.164] - 2026-12-21
### Changed
- CLAUDE.md's message-style rule asks for short messages in complete sentences instead of "terse" ones, which newer Claude models can take literally and write clipped, hard-to-follow replies

## [0.8.163] - 2026-12-21
### Security
- Debug SQL logging masks bcrypt password hashes as `[REDACTED]` ([#574](https://github.com/Jolls/arx/issues/574))

### Changed
- Supplier and contact pages parse the path id once with `pathID`; a non-numeric id now shows the 404 page instead of a lookup error ([#570](https://github.com/Jolls/arx/issues/570))
- Go idiom and lint cleanup: `errors.Is` for `sql.ErrNoRows`, `slices.SortFunc`/`cmp` instead of `sort.Slice`, `strings.Cut`, `cmp.Or`, `errors.AsType`, a kind table for `/find`, helper splits in the named-param scanner, and zero hits on the issue's lint set; user-facing messages are unchanged ([#580](https://github.com/Jolls/arx/issues/580))

### Fixed
- A named query whose row fails to scan now reports an error instead of silently dropping the row; a cross-origin Referer no longer sets the back link; a malformed part-numbering Settings form returns 400 ([#580](https://github.com/Jolls/arx/issues/580))

## [0.8.162] - 2026-12-20
### Security
- Cancel on the duplicate-attachment warning deletes only a file the upload itself copied in, recorded in the session when the warning renders; a forged `discard_import` naming any other unlinked file under the Doc Control or supplier root is ignored, and attachment file deletes do nothing when no root is configured instead of resolving against the working directory ([#572](https://github.com/Jolls/arx/issues/572))

## [0.8.161] - 2026-12-20
### Changed
- Docs brought in line with the code after the [#505](https://github.com/Jolls/arx/issues/505) epic: CLAUDE.md's `internal/` package list, plus stale identifiers in `SQL/SCHEMA.md`, `docs/conventions.md` and one test comment ([#505](https://github.com/Jolls/arx/issues/505))

### Removed
- Dead code found by the whole-epic sweep after [#505](https://github.com/Jolls/arx/issues/505): `folderpick.BrowseFolder` and `recordFilters.StatusWIP`, neither called outside tests ([#505](https://github.com/Jolls/arx/issues/505))

## [0.8.160] - 2026-12-20
### Changed
- **Breaking: schema v14. Every user must upgrade the exe once the migration runs.** The `part` text columns (revision, description, detail, requested_by, notes, user fields 1–10) and `purchase_order.internal_notes` are `NOT NULL DEFAULT ''`, and the queries no longer wrap them in `COALESCE` ([#526](https://github.com/Jolls/arx/issues/526))

### Removed
- The trigger-maintained count columns `company.supplier_part_count`/`po_count` and `part.attachment_count`/`po_line_count`, with their 4 trigger functions and 12 triggers. The migration refuses to run while a named query mentions one of them ([#526](https://github.com/Jolls/arx/issues/526))
- The Settings → Utilities "Purchase order is_active drift" check: the schema v14 gate guarantees the #520 backfill has run ([#526](https://github.com/Jolls/arx/issues/526))

## [0.8.159] - 2026-12-19
### Changed
- Test-record types live in `internal/records` (one type per entity: `Record`, `TestForm`, `Listed`, `TestResult`, `RecordResultSnapshot`), `arx_go/models` is gone, and vendor attachments use `attachments.CompanyAttachment` ([#524](https://github.com/Jolls/arx/issues/524))
- The step-expression engine, math parser, history timeline, yield buckets and snapshot diff moved from `arx_go` into `internal/records`; the math parser is rewritten as precedence climbing with a function table, with identical results ([#524](https://github.com/Jolls/arx/issues/524))
- Saving test results, saving a form definition and resyncing a record are split into phase helpers that return errors, with one response writer at the end; serial-tracked unit lookup/minting is one `inventory` call (`ResolveTestUnit`) ([#524](https://github.com/Jolls/arx/issues/524))

### Fixed
- Saving test results: when recording the unit fails, the error message is always "could not record unit"; a failed part tracking-mode read is logged and shows only "could not read part tracking mode" instead of the database error ([#524](https://github.com/Jolls/arx/issues/524))
- Form definition save: with no step order posted, new steps are added to the end of the existing order instead of replacing it; the serial format is left alone when its fields aren't posted instead of resetting to none; a failed step insert is logged and shows only "could not insert new step" instead of the database error; changed steps save in step-id order ([#524](https://github.com/Jolls/arx/issues/524))

## [0.8.158] - 2026-12-18
### Fixed
- PO edit: typing over a line's part number without picking from the dropdown now clears its Part ID, so the line can't stay linked to the previous part (and receive inventory against it); rewording the description keeps the link ([#543](https://github.com/Jolls/arx/issues/543))

## [0.8.157] - 2026-12-18
### Changed
- `static/shared/app.js` is split into one file per feature (`list.js`, `columns.js`, `popout.js`, `section-tabs.js`, `scroll-regions.js`, `detail-tabs.js`, `img-hover.js`, and `static/reports/dashboard.js` for the dashboard cards); `app.js` keeps only `escHtml`, `fetchJSON` and the dropdown helper, with no behaviour change ([#562](https://github.com/Jolls/arx/issues/562))

## [0.8.156] - 2026-12-18
### Changed
- List filter, sort and page state lives only in the URL: the browser-session copy is gone, so reload, Back and shared links keep the view, but reopening a list from its main or section tab starts unfiltered ([#517](https://github.com/Jolls/arx/issues/517))

## [0.8.155] - 2026-12-18
### Changed
- The Settings page's inline script moved to `static/settings/settings.js`, binding by `data-settings` attributes with no inline handlers; each tab is its own `templates/settings/_tab_*.html` partial, the connection/file-path inputs, part-category rows and named-query rows each render from one shared row partial instead of hand-written copies, and the repeated inline styles became Bootstrap utilities ([#517](https://github.com/Jolls/arx/issues/517))

### Fixed
- The Landing Page "Custom link" placeholder now shows the current filter URL format (`/parts?f.col-pn=as&f.col-cat=ASM`) ([#517](https://github.com/Jolls/arx/issues/517))

## [0.8.154] - 2026-12-18
### Changed
- Attachment links on every page (part detail and status bar, part attachments, where-used, PO lines, vendor detail and attachments, part popouts) render through one `attachHref` template func and `attachment_anchor` partial instead of seven hand-written copies, with one rule: PDFs and images open in a new tab, other files download, folder links show the folder icon and path without the `LOCAL:` prefix, and absolute paths get the copy-path button (except on PO lines, which keep showing the vendor part number) ([#517](https://github.com/Jolls/arx/issues/517))

## [0.8.153] - 2026-12-18
### Changed
- The PO and test-record print pages share their common CSS through `static/shared/print.css`, and the PO print page uses the same `.doc-*` class names as the record print page ([#517](https://github.com/Jolls/arx/issues/517))
- The supplier, PO, part and reports detail tabs render through shared `detail_back_link` and `detail_tab_link` partials instead of repeating the back-link block and the active-tab expression; the PO tab row's inline style became Bootstrap utilities ([#517](https://github.com/Jolls/arx/issues/517))

## [0.8.152] - 2026-12-18
### Changed
- The 15 client-rendered list pages share one `list_pager` partial for the pagination bar and "Total matching" footer; the Previous/Next buttons bind by a `data-page-nav` attribute, with no inline handler, and the footer's inline style became Bootstrap utilities ([#517](https://github.com/Jolls/arx/issues/517))

## [0.8.151] - 2026-12-18
### Changed
- The BOM, Lots and RFQ expand/collapse trees share one engine in `static/shared/tree.js`, moved out of `shared/app.js`; carets and Expand All/Collapse All bind by `data-tree` attributes, with no inline handlers, and Expand All's 25-level circular-reference guard now covers every tree ([#517](https://github.com/Jolls/arx/issues/517))

## [0.8.150] - 2026-12-18
### Changed
- The clipboard-paste scripts share `firstClipboardFile` (the Ctrl+V scan) and `showError` from `static/shared/clipboard_paste.js`, moved there from `static/`; the part attachment "Grab from clipboard" buttons bind by a `data-paste-attachment` attribute, with no inline handler ([#517](https://github.com/Jolls/arx/issues/517))

## [0.8.149] - 2026-12-17
### Security
- Pasting or uploading a test-record result image for a part number of `.`, `..`, blank, or (on Windows) a trailing-dot name like `...` is now refused (400) instead of writing outside IMAGE_ROOT or into its top folder; "Link to existing file" in Doc Control no longer accepts such a name or one that leads outside the root through a symlink ([#554](https://github.com/Jolls/arx/issues/554))

## [0.8.148] - 2026-12-17
### Changed
- Every copy-to-clipboard button goes through one shared helper, `static/shared/copy.js`. Plain copy buttons bind by a `data-copy` attribute, with no inline handler. All copy buttons show the same "Copied!"/"Copy failed" feedback, and the file-path copy icon, which gave no feedback before, now flips to a check mark ([#517](https://github.com/Jolls/arx/issues/517))

## [0.8.147] - 2026-12-17
### Changed
- HTTP-free filesystem code (path guards, attachment writers, naming, hashing) moves from `arx_go` into `internal/docfiles`; the `/local*` and `/supplier-local*` handler twins and the PO/supplier folder flows each share one implementation; `cmd/backfill_attachment_hash` drops its copies ([#519](https://github.com/Jolls/arx/issues/519))
### Security
- After an upload on a Doc Control or supplier folder listing, the redirect back is built from the cleaned path, so a `..` in the upload URL can no longer send the browser outside the listing or, on Windows, to another host ([#519](https://github.com/Jolls/arx/issues/519))

## [0.8.146] - 2026-12-17
### Security
- The DigiKey client's token and product URLs are fixed constants, no longer overridable fields, so API requests can only go to DigiKey; tests reach their fake server through the HTTP client's transport instead (clears CodeQL go/request-forgery alert #32)

## [0.8.145] - 2026-12-17
### Changed
- The DigiKey API client moves from `arx_go/digikey.go` into `internal/digikey`: the OAuth2 token cache, the product lookup and the public-only datasheet/photo download, behind a `digikey.Client` whose zero value talks to DigiKey. The handler keeps only the "is DigiKey configured" check and the JSON response. New `httptest` tests cover token caching and early refresh, the request headers, and the 401, 404, 429 and 500 messages ([#523](https://github.com/Jolls/arx/issues/523))

## [0.8.144] - 2026-12-17
### Changed
- The BOM cost engine moves from `arx_go/parts.go` into `internal/parts/cost.go`: the per-line leaf cost, the memoized cost rollup and the qty-break-aware cost to build N, now `parts.LeafCost`, `Service.RollupCost` and `Service.BuildCost`. Build cost picks tiers straight from the `PriceTier` rows. The unit tests move with it, unchanged apart from names ([#523](https://github.com/Jolls/arx/issues/523))

## [0.8.143] - 2026-12-17
### Changed
- Parts use one type per entity: `Part`, `Category` (with its embedded `CategoryTabs`), `BOMItem`, `Attachment`, `BaseNumberConfig` and the `Show*` tab methods move from `arx_go/models` into `internal/parts`, and `models/part.go` and `models/price.go` are deleted. The part, category and price copy helpers (`partInput`, `modelCategory`, `serviceCategory`, `modelPrice`) are gone, the where-used page renders the service rows directly, and `IsLotTracked` is now a method on `TrackingMode`, not a stored flag. A new render test executes the part summary, details, edit, BOM, where-used, pricing and attachments pages ([#523](https://github.com/Jolls/arx/issues/523))

## [0.8.142] - 2026-12-17
### Changed
- The PO lifecycle rules live in `internal/purchasing/lifecycle.go`: the transition table, the send-requires-approval gate, `ResetApproval`, and `ChangeStatus`, which the status-change and receive handlers now share. The unused `LockPOStatus` query is gone ([#522](https://github.com/Jolls/arx/issues/522))
### Fixed
- Converting an RFQ checks that its base PO number is free inside the transaction, after the locks, so a clash shows "PO number is already in use" instead of a raw database error ([#522](https://github.com/Jolls/arx/issues/522))

## [0.8.141] - 2026-12-17
### Changed
- Purchasing and contacts use one type per entity: `purchasing.PO`, `POLine`, `Supplier` and the other row types are aliases of the sqlc rows (sibling queries line up through per-query `AS` aliases), and about 20 copy loops are gone. `models.PurchaseOrder`, `models.PurchaseOrderLine`, `models.Supplier`, `models.SupplierPart` and the handler-side `ContactSummary` are deleted. `PO.SupplierID` is now a plain `int`, matching its `NOT NULL` column. New render tests execute the PO, supplier, contact and part-orders pages ([#521](https://github.com/Jolls/arx/issues/521))

## [0.8.140] - 2026-12-17
### Fixed
- `docker compose -f SQL/compose.yml restart db` no longer exits with code 1: the local test container now removes the previous run's TLS certificate and key before generating new ones

## [0.8.139] - 2026-12-17
### Changed
- Frontend JS convention documented in docs/conventions.md: one file per feature, `data-<feature>` auto-binding, `data-*` scalars plus a `page-data` JSON block, and no new inline `on*=` handlers. The five typeahead copies are now one `static/shared/typeahead.js`, which binds rows added to the BOM and PO tables automatically. The copies were the supplier pickers on contacts, prices, sourcing and settings; the PO supplier/receiver and line-item part pickers; the BOM part picker; and the new-record serial picker. Part pickers now close 200 ms after blur like the rest, and show the description as secondary text instead of after a dash ([#516](https://github.com/Jolls/arx/issues/516))
- `escHtml` is defined once, in `shared/app.js`, and the price history chart uses it ([#516](https://github.com/Jolls/arx/issues/516))
### Removed
- `static/shared/supplier-typeahead.js`, and the inline typeahead and `escHtml` copies in the PO, BOM and new-record templates ([#516](https://github.com/Jolls/arx/issues/516))

## [0.8.138] - 2026-12-17
### Changed
- Integration tests reorganised: harness in integration_testutil_test.go, tests split by domain, liveHandler returns only the handler and closes its own connection, shared part/user seed helpers and a `withPath` request builder, duplicate tests table-driven ([#515](https://github.com/Jolls/arx/issues/515))

## [0.8.137] - 2026-12-17
### Changed
- Reports and inventory use one type per entity: most domain types are now aliases of the sqlc rows, the rest convert through one generic `db.MapRows`, and the hand-written copy loops are gone. The nine dashboard cards share one handler, and the spend, on-time and cycle-time pages share one date-range helper. New render tests execute every touched report and inventory template ([#518](https://github.com/Jolls/arx/issues/518))

## [0.8.136] - 2026-12-17
### Changed
- The main Settings save runs in phases (parse, pin restricted fields, apply, connect and swap, write files, respond) instead of one 266-line handler; the four My Preferences saves share one `savePref` skeleton, and the `company_logo`/`digikey_client_id` `app_config` keys are constants. No behavior change; new unit tests pin the signed-out restricted save ([#525](https://github.com/Jolls/arx/issues/525))

## [0.8.135] - 2026-12-17
### Changed
- Every foreign key column has an index (39 added), and the part, BOM and supplier lists count attachments, PO lines, supplier parts and POs directly instead of reading the trigger-maintained count columns; the columns and triggers stay until #526 ([#520](https://github.com/Jolls/arx/issues/520))
### Fixed
- The migration backfills `purchase_order.is_active` from `status` for older rows that disagree ([#520](https://github.com/Jolls/arx/issues/520))

## [0.8.133] - 2026-12-16
### Changed
- PO `is_active` is derived from `status` in the `CreatePO`/`SetPOStatus` SQL instead of in Go. The Utilities "Purchase order is_active drift" check now finds mismatches in SQL and stays until older rows are backfilled ([#520](https://github.com/Jolls/arx/issues/520))
- Inventory queries use `sqlc.narg` filters: `ListUnits`, `ListLots` and `ListBuilds` replace ten near-duplicate queries. Nullable `bool`/`timestamp` columns map to Go pointers, replacing the `nullTime`/`nullBool`/`optBool` helpers ([#520](https://github.com/Jolls/arx/issues/520))
### Removed
- The "Orphaned part pointers" Utilities check and its three queries: foreign keys already enforce those columns. Settings → Utilities drops from 8 to 5 round trips ([#520](https://github.com/Jolls/arx/issues/520))

## [0.8.132] - 2026-12-16
### Changed
- Password hashing and checking move into `auth.Service`: a new `Authenticate` replaces the inline bcrypt compare in login, `Create`/`SetPassword` take the plaintext password, `ByUsername` no longer returns the password hash, and `arx_go` no longer imports bcrypt ([#513](https://github.com/Jolls/arx/issues/513))
### Fixed
- Settings → Users reset password with a password over 72 bytes shows "could not reset password" instead of a bare 500 "hashing error" ([#513](https://github.com/Jolls/arx/issues/513))

## [0.8.131] - 2026-12-15
### Changed
- Handlers call the inventory, reports, records and parts services directly instead of through one-line wrappers and type aliases; auth goes through a new `h.users()` accessor, the four Settings user toggles share one `toggleUser` factory, and `RequireAdmin`/`RequireAdminJSON` share one `requireAdmin` builder. Lint tests block new pass-through wrappers and aliases ([#512](https://github.com/Jolls/arx/issues/512))
- Test-record pages render through the core template set with `render`/`renderPrint`; the separate records template set and its `renderRecords`/`renderPrintRecords` renderers are gone, and the records date helpers are renamed `formatDateTimePtr`/`formatDateTimeInput` ([#511](https://github.com/Jolls/arx/issues/511))
- Fewer database round trips on page loads: Settings drops from 8 to 2 by reading everything in one parallel group; the part BOM tab loads the primary attachment with the part header, and the part transactions tab reads lots alongside the ledger (1 round trip each); startup and a connection change reload cached state in parallel ([#514](https://github.com/Jolls/arx/issues/514))

## [0.8.130] - 2026-12-15
### Changed
- The non-parts domains (records, forms, suppliers, contacts, POs, settings users) use `pathID`/`pathIDJSON`/`loadErr`, and page maps no longer pass the `TestMode`/`CSRFToken` keys that `render`/`renderRecords` already set; a lint test enforces both across `arx_go`. A non-numeric path id on the converted endpoints (records, forms, popouts, PO-line rows, supplier attachment delete, settings users) now shows the 404 page (JSON endpoints: 404 `{"error":"Not found"}`) instead of a plain-text 404, or a 400 for the form-history and record attach-step endpoints. Supplier/contact load failures read "Error loading supplier/contact: …" ([#531](https://github.com/Jolls/arx/issues/531))
### Fixed
- The 404 page no longer drops a new session's CSRF cookie, so its forms (e.g. logout) pass CSRF ([#531](https://github.com/Jolls/arx/issues/531))

## [0.8.129] - 2026-12-15
### Changed
- Request helpers `pathID`/`pathIDJSON`/`loadErr` and part-page helpers `partTab`/`partForWrite` replace the per-handler id parsing, part loading and tab-gate boilerplate across the parts domain; `render` takes a `map[string]any`. A non-numeric id in a part URL now shows the 404 page (JSON endpoints: 404 `{"error":"Not found"}`), and part load failures read "Error loading part: …" ([#510](https://github.com/Jolls/arx/issues/510))
### Fixed
- Part search, BOM children, supplier search and supplier contacts endpoints return a 500 JSON error on a database failure instead of an empty list; the typeaheads, PO contact picker, Settings default receiver and BOM expansion show no results and log the error ([#510](https://github.com/Jolls/arx/issues/510))

## [0.8.128] - 2026-12-14
### Fixed
- Debug mode no longer logs a false ROLLBACK after a successful save ([#509](https://github.com/Jolls/arx/issues/509))
### Changed
- Every database transaction in `arx_go` goes through one `h.inTx` helper; the hand-written commit/rollback scaffolds and `recordsTx`/`attachmentTx` are gone. A failure to start a transaction now shows the same error as a failed save ([#509](https://github.com/Jolls/arx/issues/509))

## [0.8.127] - 2026-12-14
### Changed
- `arx_go` reorganised by concern with no behaviour change: `handlers.go`, `records.go`, `records_history.go` and `api.go` split into per-concern and per-domain files, service accessors gathered in `services.go`, and `buildRouter` moved to `routes.go` with a route-group helper; a golden test pins the route table ([#508](https://github.com/Jolls/arx/issues/508))

## [0.8.126] - 2026-12-14
### Fixed
- Saving a part with an error on a missing or invalid part shows one error page instead of an error page followed by the edit form ([#506](https://github.com/Jolls/arx/issues/506))
- Settings → Users: Reset password no longer throws a console error on submit ([#506](https://github.com/Jolls/arx/issues/506))
- Image hover previews load on a part's Mfg Parts and Sourcing tabs ([#507](https://github.com/Jolls/arx/issues/507))
- A corrupt or unreadable config/local.json or per-user secrets file is logged at startup and shown on Settings; saving Settings sets a corrupt file aside as local.bad.json and reports a file it could not save ([#507](https://github.com/Jolls/arx/issues/507))
- A corrupt or unreadable config/local.json no longer cancels the one-time secrets migration at startup ([#507](https://github.com/Jolls/arx/issues/507))
- A failed folder upload leaves no partial file behind, so a retry works ([#507](https://github.com/Jolls/arx/issues/507))
- New form-definition steps are saved in the order they were added ([#507](https://github.com/Jolls/arx/issues/507))
- `/api/parts/next-number` returns HTTP 500 on failure ([#507](https://github.com/Jolls/arx/issues/507))
### Changed
- The `postgres-integration` CI job starts the container from `SQL/compose.yml`; stale SQL Server, Azure and rename-history notes removed from `SQL/SCHEMA.md`, SQL comments and `.env.example` ([#506](https://github.com/Jolls/arx/issues/506))
### Removed
- Dead code and leftovers: unused Go helpers, template functions and model types, the SQL Server `DATABASE_DSN` parse, the two-app `local.pm.json`/`local.tr.json` config migration, `go.work.sum`, the unused records pagination script, `records/not_found.html` and `.header-app-link` ([#506](https://github.com/Jolls/arx/issues/506))

## [0.8.125] - 2026-12-10
### Added
- Every part detail tab has a New Part button that opens the same quick-add popup as the Parts list ([#503](https://github.com/Jolls/arx/issues/503))

## [0.8.124] - 2026-12-02
### Added
- Settings → Configuration → Part Numbering can set a part as the numbering procedure document; the New Part and Duplicate Part forms link to it, with a hover popup of its attachments ([#440](https://github.com/Jolls/arx/issues/440))

## [0.8.123] - 2026-12-02
### Added
- Vendor page has a Parts Ordered detail tab listing every PO line for the vendor, with column sorting, filtering and pagination ([#496](https://github.com/Jolls/arx/issues/496))

## [0.8.122] - 2026-11-23
### Fixed
- Weekly Postgres version check opens one issue per major version, so closing it after deciding not to upgrade no longer re-opens a duplicate every Monday; CONTRIBUTING.md's local test database version corrected to 18 ([#490](https://github.com/Jolls/arx/issues/490))

## [0.8.121] - 2026-11-23
### Added
- Header Find box also matches the vendor PN on PO lines with no linked part (opens the PO), and has a hover tooltip spelling out what it matches
### Changed
- Header Find box matches text case-insensitively (still exact, no partial matches)

## [0.8.120] - 2026-11-23
### Changed
- `SQL/schema_diagram.md`: `contact.company_id`, `part.price_id` and `part.default_supplier_id` drawn as the enforced FKs they are (the last two were missing from the full schema), `company_attachment.supplier_id` drawn as logical-only, and `form_events`/`record_events` event types corrected to what the app writes

## [0.8.119] - 2026-11-20
### Fixed
- Form definition history: each date now shows steps as active or archived as they were then, hides steps that didn't exist yet, and notes when changed steps are hidden; step history records the archived flag, backfilled for older entries where it can be inferred ([#484](https://github.com/Jolls/arx/issues/484))

## [0.8.118] - 2026-11-20
### Added
- Form definition view: "Audit log (N)" collapsible listing each release and unlock with date, user and comment, so unlock comments are visible in the app ([#487](https://github.com/Jolls/arx/issues/487))

## [0.8.117] - 2026-11-20
### Added
- Form definition history timeline: each release shows as a padlock marker ("Released Rev N — user — date"); clicking it shows the form as released, highlighting the steps changed since the previous release. A day with a release shows only its padlock, and the timeline now appears for a form that has releases but no edits ([#481](https://github.com/Jolls/arx/issues/481))
- Form definition history timeline: each edit dot's tooltip shows the revision it drafts (e.g. "Rev 2 → draft of Rev 3"), counted back from the form's current revision so releases from before the event log still count ([#481](https://github.com/Jolls/arx/issues/481))

### Changed
- Form definition history timeline code simplified: one query feeds both edit dots and release markers (no extra round trip), the history query string is built server-side, and the history integration tests share the `recForm` fixture and a `defHistoryStep` helper ([#481](https://github.com/Jolls/arx/issues/481))

## [0.8.116] - 2026-11-19
### Changed
- `SQL/schema_diagram.md`: added the `part_attachment.supplier_part_id`/`mfg_part_id` FKs and their relationships, the recent form/record/result columns (serial prefix/padding, recurrence and next due date, evaluated bounds), and the behaviour-driving columns the per-area diagrams left out (`form_row.archived`/`hide_formula`, `part.tracking_mode`, unlock comments, `form_row_history`'s stored earlier values, PO dates) ([#483](https://github.com/Jolls/arx/issues/483))

## [0.8.115] - 2026-11-19
### Changed
- Form definition history timeline: each gap between dots gets a minimum 2% of the bar plus a share proportional to its length capped at 20 days, so a burst of edits no longer overlaps and long quiet stretches no longer take over the bar ([#480](https://github.com/Jolls/arx/issues/480))

## [0.8.114] - 2026-11-19
### Added
- Form definition history: previous/next buttons beside the timeline step through the history dots ([#478](https://github.com/Jolls/arx/issues/478))

### Changed
- Form definition history: a timeline dot now shows the form as it stood at the end of that day (the day's last save wins) instead of before it ([#478](https://github.com/Jolls/arx/issues/478))

### Fixed
- Form definition history: a step saved more than once in a day appeared twice with an arbitrary in-between value, and a step changed only on a later day showed its current value instead of the value it had that day ([#478](https://github.com/Jolls/arx/issues/478))

## [0.8.113] - 2026-11-19
### Changed
- Form definition editor: a step's Preview lists every option of a `query:` picker, separated by `; `, instead of only its first row ([#469](https://github.com/Jolls/arx/issues/469))

## [0.8.112] - 2026-11-19
### Fixed
- Failure Modes page and the dashboard's Top Failing Steps showed raw tokens (e.g. `{nom}{units} check`) in step labels for records created since the step expression engine; labels now come from the step's live definition with its own `{nom}`/`{min}`/`{max}`/`{units}` and `{form.X}` tokens resolved ([#473](https://github.com/Jolls/arx/issues/473))

## [0.8.111] - 2026-11-19
### Added
- Record edit page re-evaluates steps live as values are typed — specification text, bounds and P/F, defaults, hidden steps and query pickers — through the same server engine a save uses; opening the page re-runs its queries ([#469](https://github.com/Jolls/arx/issues/469))
- Form definition editor: a per-step Preview that resolves the unsaved row against the form's newest (or a chosen) record and sample results, without saving or adding history ([#469](https://github.com/Jolls/arx/issues/469))
- Form definition editor: inline warnings for values that won't do what they look like (`query:` or `=` in a column that doesn't run it, `=query:`, malformed math/query syntax, unknown tokens or step IDs, a bound that isn't a number) and column-header tooltips ([#471](https://github.com/Jolls/arx/issues/471))

### Fixed
- `round(x, digits)` in step math (e.g. the seeded Power Draw default `=round({6102}*{6103}/1000,2)`) was rejected, leaving the default blank; `round` now takes an optional digits argument ([#469](https://github.com/Jolls/arx/issues/469))

### Removed
- The edit page's browser-side copies of the math, token and hide-formula evaluators ([#469](https://github.com/Jolls/arx/issues/469))

## [0.8.110] - 2026-11-18
### Added
- Test steps' spec_min/spec_max/spec_nom accept `=` math (e.g. `={nom}*0.9`) and spec_min/spec_max accept `query:` named queries; saving a record evaluates them and stores the values (new `result.eval_min/eval_nom/eval_max`), which view, print and the completion snapshot show ([#468](https://github.com/Jolls/arx/issues/468))
- Form definition editor: a "What each column accepts" table listing which columns take tokens, `=` math, `query:` and `List:` ([#471](https://github.com/Jolls/arx/issues/471))

### Changed
- One server-side step resolver replaces the separate token, hide-formula and pass/fail code paths; new records copy the definition as-is and resolve tokens at render/save, so editing a record's type reaches `{record.type}` ([#468](https://github.com/Jolls/arx/issues/468))
- A bound that doesn't evaluate to a number now leaves P/F blank instead of passing; the record view shows blank, not FAIL, for an unevaluated P/F ([#468](https://github.com/Jolls/arx/issues/468))
- "Update to latest" re-evaluates bounds and P/F against the refreshed definition, keeping query-derived values until the next save ([#468](https://github.com/Jolls/arx/issues/468))

### Fixed
- Saving a record ignored `{id}` cross-step bounds (they passed) and left a downstream step's P/F stale when only an upstream value changed ([#468](https://github.com/Jolls/arx/issues/468))
- Completion snapshots stored specification text with unresolved `{id}` tokens ([#468](https://github.com/Jolls/arx/issues/468))
- `{id}` tokens in heading rows never resolved ([#471](https://github.com/Jolls/arx/issues/471))

## [0.8.109] - 2026-11-18
### Changed
- Dependency bumps: Bootstrap 5.3.8 → 5.3.9 (CDN links + SRI hashes), pgx 5.12.0 → 5.13.0, goose 3.29.0 → 3.30.1, `golang.org/x/crypto` 0.58.0 → 0.59.0, `golang.org/x/image` 0.47.0 → 0.48.0

## [0.8.108] - 2026-11-18
### Fixed
- Updating a record to the latest form definition now drops archived steps that never recorded a value or comment; archived steps with a recorded result stay on the record

## [0.8.107] - 2026-11-18
### Fixed
- Cross-step `{id}` tokens in a step's Parameter or Specification now resolve on saved records instead of showing the literal `{269}` ([#467](https://github.com/Jolls/arx/issues/467))

## [0.8.105] - 2026-11-13
### Removed
- One-time Azure SQL → Postgres data-migration tooling and docs (`arx_go/cmd/migrate_data`, `internal/datamigrate`, `docs/216-data-migration/`); the timestamp-provenance limitation in `SQL/SCHEMA.md` stays documented ([#345](https://github.com/Jolls/arx/issues/345))

## [0.8.104] - 2026-11-12
### Added
- Recurring records (e.g. calibration/PM): a form can set a default recurrence interval in days, which prefills a per-record "Next due" date (editable until the record locks); a unit's current due date comes from its latest locked record. A Due / Overdue card on the Reports dashboard lists overdue units and those due within 30 days, and the unit and record views show an overdue / due-soon badge. Needs migration `20261112192814_447_recurring_due_dates.sql` ([#447](https://github.com/Jolls/arx/issues/447))

## [0.8.103] - 2026-11-12
### Fixed
- Narrows the 0.8.101 auto-mint: saving a record for a serial-tracked part that has a BOM, with no build or lot picked, no longer mints a provenance-less unit (only a no-BOM part does); it links an existing unit as before ([#452](https://github.com/Jolls/arx/issues/452))

## [0.8.102] - 2026-11-12
### Added
- A form can set a serial-number prefix and zero-padding (e.g. `SK-0042`) that shapes the suggested serial on a new record; the sequence is form-wide, and an accepted default skips past the chosen unit-under-test's existing serials. Typed serials outside the format are still accepted, with a warning badge. Needs migration `20261112100000_450_form_serial_format.sql` ([#450](https://github.com/Jolls/arx/issues/450))
- New-record serial field offers the selected unit-under-test's existing unit serials, and flags an entered serial that matches an existing unit ([#451](https://github.com/Jolls/arx/issues/451))

## [0.8.101] - 2026-11-12
### Fixed
- A serial-tracked part with no BOM (or any serial/lot_serial save with no build/lot picked) now mints its unit automatically instead of leaving the record unlinked with no unit ever created ([#452](https://github.com/Jolls/arx/issues/452))
- An attach-step image/PDF result now renders as a clickable thumbnail/link in the main results table even when the record's serial number contains a character outside letters/digits/hyphens, matching the Screenshots/Attachments sections below ([#453](https://github.com/Jolls/arx/issues/453))

## [0.8.100] - 2026-11-12
### Fixed
- The form definition editor's spec_nom lint no longer rejects a valid zero-param named query (`query:name` with no parentheses) ([#449](https://github.com/Jolls/arx/issues/449))

## [0.8.99] - 2026-11-12
### Added
- Test-record "attach" steps accept a browsed file in addition to a clipboard-pasted image, and now accept PDFs (e.g. an external calibration certificate) alongside the existing image types; the record view/print pages show PDF attachments in a new Attachments section instead of the image gallery ([#446](https://github.com/Jolls/arx/issues/446))

## [0.8.98] - 2026-11-06
### Added
- `/find` also matches a part number, PO number, company name, contact name, manufacturer part number or supplier part number exactly, redirecting to the part, PO, supplier, contact or part Sourcing page ([#2](https://github.com/Jolls/arx/issues/2))

## [0.8.97] - 2026-11-06
### Fixed
- Typing in a part attachment's Rev or Category field no longer clears a manually pasted File/URL value ([#442](https://github.com/Jolls/arx/issues/442))
- Cancelling a duplicate-link warning for a manually-linked (non-imported) attachment no longer leaves a blank attachment row ([#442](https://github.com/Jolls/arx/issues/442))

## [0.8.96] - 2026-10-31
### Changed
- POST handlers that save a BOM, PO, test record, RFQ or supplier link no longer read through the connection pool while their own save transaction is open, removing a second-connection requirement that could stall under a busier pool ([#432](https://github.com/Jolls/arx/issues/432))
- `PartSourcing`'s supplier-link/unit/manufacturer/price/attachment reads run concurrently instead of sequentially, saving three round trips on the Sourcing tab ([#437](https://github.com/Jolls/arx/issues/437))
- The Reports dashboard renders its shell immediately and fills its eight slower cards (Top Failing Steps, Lowest Yield Forms, Stale WIP Records, POs Pending Approval, Below Reorder Point, Recent Lots, Recent Builds, Recent Activity) in the background, each with its own loading and failure state so one slow or failed card no longer blocks the rest of the page ([#435](https://github.com/Jolls/arx/issues/435))

## [0.8.95] - 2026-10-31
### Changed
- Part detail tabs (BOM, Orders, Where Used, Records, Transactions, Units, Lots, Pricing, Mfg Parts, Suppliers, Attachments, Build) look up the part concurrently with their own queries, saving up to one database round trip per tab ([#431](https://github.com/Jolls/arx/issues/431))
- The route round-trip budget test now covers every GET route (Settings, popouts, `/find`, edit forms and the remaining `/api/*` endpoints run as a seeded admin), a build-time guard fails when a new GET route has neither a budget nor a documented exemption, `[PROFILE]` lines also count connection opens, statement preparations and idle pings, and a scaling test checks that list and detail pages issue the same number of round trips however many child rows they show ([#430](https://github.com/Jolls/arx/issues/430))

## [0.8.94] - 2026-10-31
### Changed
- Pages with many independent queries load faster: the Reports dashboard, part Summary, record detail, lot trace, unit trace and PO detail now run them concurrently over an explicitly sized connection pool (12 connections, 15-minute idle expiry, 30 s idle ping threshold); round-trip budgets lowered to match, and debug logging shows round trips (critical path) next to total queries ([#426](https://github.com/Jolls/arx/issues/426))

## [0.8.93] - 2026-10-31
### Changed
- The route round-trip integration test now covers 54 pages (row feeds, section-tab landing pages, reports, detail tabs) with a per-page round-trip budget and an estimated Azure latency; audit findings and follow-up in [#426](https://github.com/Jolls/arx/issues/426) ([#361](https://github.com/Jolls/arx/issues/361))

## [0.8.92] - 2026-10-31
### Added
- Find box in the header and `/find?q=` look up a lot, unit or build by id, lot number or serial: one match opens it, several list a pick list ([#416](https://github.com/Jolls/arx/issues/416))
### Changed
- The Source of a test-created unit shows as a grey `test record` badge on the part Units tab and unit trace page ([#423](https://github.com/Jolls/arx/issues/423))
### Fixed
- Saving a test record now links to an existing unit for its serial even when no lot or build is picked, and fills a unit's blank lot/build from the pick without overwriting existing ones; a manual unit filled this way becomes a `test` unit ([#422](https://github.com/Jolls/arx/issues/422))

## [0.8.91] - 2026-10-30
### Changed
- Lots, units and builds now share one id sequence so a number identifies exactly one of them; migration `20261030221102_420_shared_id_sequence.sql` renumbers existing rows and their references and bumps `schema_version` to 13; the app login needs `GRANT USAGE ON SEQUENCE trace_id_seq` ([#420](https://github.com/Jolls/arx/issues/420))

## [0.8.90] - 2026-10-30
### Added
- Export CSV button on the Lots, Units and Builds lists; exports every row matching the current column filters ([#418](https://github.com/Jolls/arx/issues/418))
- Part Summary Traceability card with lot/unit/build counts that link to the filtered lists ([#417](https://github.com/Jolls/arx/issues/417))
- Recent Lots and Recent Builds cards on the Reports dashboard ([#414](https://github.com/Jolls/arx/issues/414))
- Cross-links: test records link to their unit; PO receipts link to the lot they created; lot pages show their purchase order, the units in the lot and a link to the part's transactions; a record's lot card shows its PO ([#415](https://github.com/Jolls/arx/issues/415))

## [0.8.89] - 2026-10-30
### Changed
- Renamed legacy "sub-tab" identifiers to "detail tab" (`.detail-tab` CSS, `ActiveDetailTab`, `*_detail_tabs` partials); no visible change ([#410](https://github.com/Jolls/arx/issues/410))

## [0.8.88] - 2026-10-30
### Added
- Column filters, sorting and pagination on the Lots, Units and Builds list pages, loaded from new `/api/{lots,units,builds}/rows` endpoints like the Parts list ([#411](https://github.com/Jolls/arx/issues/411))

### Changed
- All 11 existing filtered tables now render their filter row from one shared `filter_row` partial, with column definitions in `filter_cols.go`; no visible change ([#411](https://github.com/Jolls/arx/issues/411))
- Builds list shows the plain build number without a `#` ([#411](https://github.com/Jolls/arx/issues/411))

## [0.8.87] - 2026-10-30
### Added
- RFQs section tab under POs: one row per RFQ with its vendor quotes as expandable rows, replacing the "Show RFQs" toggle on the PO list; the PO list now shows only POs ([#363](https://github.com/Jolls/arx/issues/363))
- Lots, Units, Builds and RFQs tab icons ([#363](https://github.com/Jolls/arx/issues/363))

### Changed
- Section tabs: Contacts moved under Vendors, Lots, Units and Builds under Records, and RFQs under POs, as a row that pops down when the main tab is hovered; the main tab then shows the selected section tab's name and icon, and remembers it from other sections. Touch devices keep the current section's tabs visible ([#363](https://github.com/Jolls/arx/issues/363))

### Removed
- Contacts main tab, the "Parts / All Lots|Units|Builds" breadcrumbs on those list pages, and the "All Lots" button on the Parts list ([#363](https://github.com/Jolls/arx/issues/363))

## [0.8.86] - 2026-10-29
### Changed
- List pagination (Previous/Next) now uses the Bootstrap pagination component inside a labelled `<nav>`, with link colors following the theme accent ([#399](https://github.com/Jolls/arx/issues/399))

## [0.8.85] - 2026-10-29
### Changed
- Bump Bootstrap Icons from 1.11.3 to 1.13.2 ([#407](https://github.com/Jolls/arx/pull/407))

## [0.8.84] - 2026-10-29
### Added
- Dependabot now tracks Bootstrap and Bootstrap Icons versions via a tracking-only root package.json, with a test that fails if the template CDN versions drift from it ([#405](https://github.com/Jolls/arx/issues/405))

## [0.8.83] - 2026-10-29
### Fixed
- The Settings link on the sign-in page now opens a connection-only Settings page when signed out, where the database password and Test Mode can be changed (the password must be typed); the server, database and user stay read-only ([#401](https://github.com/Jolls/arx/issues/401))

## [0.8.82] - 2026-10-29
### Changed
- The "show archived" toggles on the form definition pages now use switch semantics for screen readers, matching the other toggles ([#397](https://github.com/Jolls/arx/issues/397))

## [0.8.81] - 2026-10-29
### Changed
- Bootstrap CDN bundle updated from 5.3.3 to 5.3.8 ([#396](https://github.com/Jolls/arx/issues/396))

## [0.8.80] - 2026-10-29
### Added
- Part Details tab listing every part field (dates, counts, supplier, price) read-only, with Edit and Duplicate buttons ([#378](https://github.com/Jolls/arx/issues/378))

### Changed
- The part dashboard tab is now Summary at `/part/{id}/summary` and is the default landing; saving or creating a part returns to Details ([#378](https://github.com/Jolls/arx/issues/378))

## [0.8.79] - 2026-10-28
### Added
- Hover popouts on unit serials (lot, build, test-record pass/fail, consumed into) and build numbers (consumed lots/units, produced units) ([#387](https://github.com/Jolls/arx/issues/387))

### Changed
- The part breadcrumb thumbnail hover now uses the shared popout component; the separate thumbnail hover mechanism is removed ([#387](https://github.com/Jolls/arx/issues/387))
- Unit "Consumed into" popout moved from `/popout/part/{id}/units/{unitID}/consumers` into the new unit popout at `/popout/unit/{id}` ([#387](https://github.com/Jolls/arx/issues/387))

## [0.8.78] - 2026-10-28
### Security
- Named queries now run on a read-only database session (and `set_config` is blocked) with a 30 s statement timeout, so the database itself refuses writes
- Attachment links starting with LOCAL: that point outside the Doc Control / supplier files folder (absolute paths or `..`) are rejected when saving
- Attachment file writes, replacements and deletes no longer follow symlinks out of the Doc Control / supplier files folder, and refuse names that resolve to the folder itself
- Post-login redirect also rejects default routes starting with `/\`

## [0.8.77] - 2026-10-28
### Security
- DigiKey datasheet/photo import now refuses to download from local-network or loopback addresses

## [0.8.76] - 2026-10-28
### Security
- Attachment file writes and deletes now refuse file names that would resolve outside the Doc Control / supplier files folder

## [0.8.75] - 2026-10-28
### Added
- Hover popouts for Below Min (on order), stock on hand (by lot), BOM component (stock + preferred supplier), supplier, PO and contact ([#386](https://github.com/Jolls/arx/issues/386))

### Changed
- Hover popouts now refresh after 45 s instead of staying cached for the whole page load ([#386](https://github.com/Jolls/arx/issues/386))

## [0.8.74] - 2026-10-28
### Changed
- "Used in" / "Consumed into" hover popouts added to part numbers on `/parts`, supplier parts, Where Used, PO lines and `/lots`/`/units`/`/builds`, and to lot/unit numbers there; the part thumbnail now appears inside the "Used in" popout instead of a separate hover ([#385](https://github.com/Jolls/arx/issues/385))

## [0.8.73] - 2026-10-28
### Changed
- Part header bar now shows Current Cost and Stock (with Below Min badge), has an icon on every cell, and also appears on the BOM subtab ([#379](https://github.com/Jolls/arx/issues/379))

## [0.8.72] - 2026-10-28
### Added
- Column text filters accept `;`-separated terms (all must match) and a leading `!` to exclude matches, e.g. `ABC*; *-01; !*-OBS` ([#382](https://github.com/Jolls/arx/issues/382))
- Help popover (i) in list-table column headers and on part/supplier search boxes describing filter and search wildcards ([#381](https://github.com/Jolls/arx/issues/381))
- Settings shows a plain-language message, a lookup code and collapsed raw Details when a database connection fails; codes are documented in `docs/db-connection-errors.md` ([#380](https://github.com/Jolls/arx/issues/380))

## [0.8.71] - 2026-10-21
### Changed
- CI now runs on the latest Go 1.27.x (`go-version: '1.27'` with `check-latest`) instead of a pinned patch, so new stdlib advisories no longer break the `govulncheck` step until a pin is bumped
- Updated dependencies: `pressly/goose/v3` 3.29.0, `golang.org/x/crypto` 0.58.0, `golang.org/x/image` 0.47.0, `klippa-app/go-pdfium` 1.21.3, `shopspring/decimal` 1.6.0
### Security
- Build with Go 1.27.3 or later: 1.27.0 carries 13 stdlib advisories (net/http, http2, crypto/tls, crypto/x509, mime/multipart, html/template)

## [0.8.70] - 2026-10-06
### Added
- Reusable hover popout: any element with `data-popout-url` shows a lazily loaded, server-rendered fragment (`templates/shared/popouts.html`) with clickable links; first uses are a "Consumed into" popout on lot numbers in the part Lots list and a "Used in" (where-used) popout on BOM part numbers, including expanded sub-rows ([#365](https://github.com/Jolls/arx/issues/365))

## [0.8.69] - 2026-10-05
### Added
- Cross-part All Units (`/units`) and All Builds (`/builds`) list pages, linked from All Lots ([#362](https://github.com/Jolls/arx/issues/362))

## [0.8.68] - 2026-10-05
### Added
- Part Lots list rows now have an expand arrow that lazily shows a lot's source lots (recursively down to raw vendor lots), plus Expand All / Collapse All and sortable headers
### Changed
- `/records` (Test Forms list) now uses the shared rows-API table, so it gets column resize/reorder, column filters and saved view state like the other primary tabs

## [0.8.67] - 2026-10-04
### Fixed
- Replaced the systray/favicon icon (previously an unrelated gear placeholder) with a black rendering of the Arx brand mark on a transparent background, matching the app's header logo; also fixed `appIcon()` using premultiplied-alpha pixel values, which darkened anti-aliased edges ([#348](https://github.com/Jolls/arx/issues/348))

## [0.8.66] - 2026-10-04
### Removed
- Removed 140 `docs/plans/` and 5 `docs/superpowers/` implementation planning/design docs tied to closed issues, plus the `docs/archive/` point-in-time review docs; their content is already captured in CHANGELOG history and the closed issues themselves ([#339](https://github.com/Jolls/arx/issues/339))

## [0.8.65] - 2026-10-04
### Added
- Added `.github/ISSUE_TEMPLATE/` bug report and feature request forms, both fully optional with blank issues still enabled ([#334](https://github.com/Jolls/arx/issues/334))

## [0.8.64] - 2026-10-04
### Added
- Added `CODE_OF_CONDUCT.md`, linked from README and CONTRIBUTING ([#336](https://github.com/Jolls/arx/issues/336))

## [0.8.63] - 2026-10-03
### Changed
- `handleWildcard` now takes the bare-prefix sibling handler as a parameter instead of hardcoding `h.NotFound`, so the PO/supplier folder and folder-upload routes (whose bare path is a real folder-root view, not a dead end) register through the same mechanism as every other `{rest...}` route ([#328](https://github.com/Jolls/arx/issues/328))
- Documented that `handleWildcard`'s bare-prefix sibling runs behind the same auth middleware as its wildcard route, so an unauthenticated request to an auth-gated bare prefix (e.g. `GET /local`) redirects to `/login` rather than 404ing — already covered by `TestBuildRouter_AllAppRoutesRequireAuth` ([#327](https://github.com/Jolls/arx/issues/327))
- Corrected the stale comment on `POFile`/`serveSupplierFile`'s bare-prefix-rejection checks: the router's own `handleWildcard` sibling already intercepts that path in production, but the checks stay as each handler's own invariant since both are also called directly by tests ([#329](https://github.com/Jolls/arx/issues/329))

## [0.8.62] - 2026-10-03
### Changed
- Bumped the dev/CI Postgres pin from 17 to 18, matching ArxProd's actual Azure version (18.6); the local throwaway container's tmpfs mount moved from `/var/lib/postgresql/data` to `/var/lib/postgresql` since 18+ images store data in a version-specific subdirectory ([#326](https://github.com/Jolls/arx/issues/326))

## [0.8.61] - 2026-10-02
### Changed
- Replaced `go-chi/chi/v5` routing with stdlib `net/http.ServeMux` (Go 1.22+ method+pattern routing), dropping the dependency entirely; a route-walking auth-tier test confirms no route's RequireAuth/RequireAdmin/RequireAdminJSON protection changed ([#319](https://github.com/Jolls/arx/issues/319))

### Fixed
- A request to an existing route with the wrong HTTP method now gets a 405 with an `Allow` header instead of a false 404 ([#319](https://github.com/Jolls/arx/issues/319))

## [0.8.60] - 2026-10-02
### Changed
- The local test DB and dev container compose project is now named `arx`, so the dev container is `arx-dev-1` instead of `postgres-dev-1`, and the dev container stops immediately instead of waiting 10s for SIGKILL

### Removed
- `libayatana-appindicator3-dev` from the dev container image, CI and Linux setup docs; `fyne.io/systray` needs no cgo ([#317](https://github.com/Jolls/arx/issues/317))

## [0.8.59] - 2026-10-02
### Changed
- Test record section headings (`.row-heading-1`/`-2`) now use the Settings-selected accent theme (`--accent-1`/`--header-bg`) instead of hardcoded gray/orange, so they follow the chosen theme like the rest of the app
- Seed data: added form 6002 and record 7015, the only seeded record with level-2 and level-3 section headings, so all three heading shades are visible on a real record

## [0.8.58] - 2026-10-02
### Changed
- Replaced the unmaintained `getlantern/systray` with the actively maintained `fyne.io/systray` fork, dropping 6 stale getlantern indirect dependencies ([#317](https://github.com/Jolls/arx/issues/317))
- Replaced the dormant `pkg/browser` dependency with a small stdlib `os/exec` helper for opening the app URL ([#318](https://github.com/Jolls/arx/issues/318))

## [0.8.57] - 2026-10-02
### Fixed
- Money and quantities (prices, PO line/tax/shipping/total costs, BOM and build quantities, rollup costs, stock) are now exact decimals (`shopspring/decimal`) from the database through the handlers and templates, instead of `float64`, so rollups and PO totals no longer pick up binary floating-point error. Decimals marshal as JSON numbers; the BOM/PO CSV exports now write quantities in full instead of 4 significant figures ([#193](https://github.com/Jolls/arx/issues/193))

## [0.8.56] - 2026-10-02
### Changed
- `build.build_date`, `inventory_transaction.txn_date`, `part.created_date`/`modified_date` and `price.effective_date` no longer default to the database's `CURRENT_DATE` (migration `20261002151500_279_drop_date_defaults`, no rows change); the app already supplies the user's local day. `SCHEMA.md` records which pre-go-live timestamps and dates are not corrected ([#279](https://github.com/Jolls/arx/issues/279))

### Fixed
- The test report's Result Date column now shows the time in the viewing user's timezone instead of the server's ([#279](https://github.com/Jolls/arx/issues/279))

## [0.8.55] - 2026-10-02
### Changed
- Seed data: every seeded PO lifecycle state (rejected/reset, partially received, closed, cancelled, RFQ) now has a purchase_order_history trail ([#312](https://github.com/Jolls/arx/issues/312))

## [0.8.54] - 2026-10-02
### Fixed
- Marking a PO printed now checks approval in the UPDATE itself, so a concurrent edit or cancel can't leave a stamped `date_printed` on an unapproved PO ([#311](https://github.com/Jolls/arx/issues/311))
- The PO print page now sends its CSRF token, so Date Printed is recorded and the PO folder opens; background shading is kept when saving to PDF ([#311](https://github.com/Jolls/arx/issues/311))

## [0.8.53] - 2026-10-02
### Fixed
- Dark-mode contrast: accent-coloured text (links, active sub-tab, detail labels) and `btn-outline-secondary` now reach 4.5:1, and the login card fits 320px viewports ([#258](https://github.com/Jolls/arx/issues/258))

## [0.8.52] - 2026-10-02
### Fixed
- PO status changes, approval actions and edits now lock the PO row and re-check its status/approval inside the transaction, so a concurrent close, cancel or approval reset can no longer be overwritten or let a PO be marked Sent without approval ([#261](https://github.com/Jolls/arx/issues/261))

## [0.8.51] - 2026-10-02
### Changed
- Dependabot ignores postgres major-version bumps for the local test DB ([#260](https://github.com/Jolls/arx/issues/260))

### Fixed
- The `devcontainer` CI job now starts the seeded DB, so a broken image or init script fails it ([#260](https://github.com/Jolls/arx/issues/260))

## [0.8.50] - 2026-10-01
### Added
- `ARX_HEADLESS=1` starts Arx without the systray, shutting down cleanly on SIGINT/SIGTERM ([#301](https://github.com/Jolls/arx/issues/301))
- Dev container (`.devcontainer/`) with Go, sqlc, the systray build dependencies and the seeded `ArxDev` database, plus a CI drift check and Dependabot entries ([#302](https://github.com/Jolls/arx/issues/302))

## [0.8.49] - 2026-10-01
### Removed
- `TestStep` debug fields `ArchiveID` and `Revision` and their rows in the record-detail debug panel ([#293](https://github.com/Jolls/arx/issues/293))

## [0.8.48] - 2026-10-01
### Added
- `SQL/postgres/compose.yml`: one-command throwaway local Postgres with schema and test seed on tmpfs, so the live integration suite runs in about a minute against a fresh DB instead of the remote ArxDev ([#300](https://github.com/Jolls/arx/issues/300), [#298](https://github.com/Jolls/arx/issues/298))

## [0.8.46] - 2026-10-01
### Fixed
- Date-only business dates (RFQ/PO dates, PO closed date, part and price effective dates, form "Today" defaults, dashboard month-to-date) now all use the user's local day instead of a mix of the server's and the database's; fixes `TestIntegration_RFQ_BOMConfirmCreatesQuotes` failing in the evening. Existing rows are not corrected ([#265](https://github.com/Jolls/arx/issues/265))

## [0.8.45] - 2026-10-01
### Changed
- Remove the two ArxDev ledger integration tests: they ran as the app login, which has no grant on `schema_migrations` by design; check the ledger with `migrate status` instead, and add the missing version to the `SCHEMA.md` backfill snippet

## [0.8.44] - 2026-10-01
### Changed
- BOM cost rollup and build cost load the BOM tree in one query, and rollup saves all assembly costs in one statement (fewer database round trips) ([#278](https://github.com/Jolls/arx/issues/278))
- Slimmer queries for the BOM editor and paste preview, PO line revision, supplier lookups and the parts CSV export ([#264](https://github.com/Jolls/arx/issues/264))

### Fixed
- BOM editor Part Number and Description inputs rendered unstyled and truncated; they now use Bootstrap form controls

## [0.8.43] - 2026-10-01
### Changed
- docs: merge `docs/FUTURE_GOALS.md` into `ROADMAP.md` (vision, deferred decisions); record the central-server decision as deferred and take #189 out of the v0.8.0 milestone ([#189](https://github.com/Jolls/arx/issues/189))
- docs: track the `TestStep` debug-field cleanup as an issue instead of a doc entry ([#293](https://github.com/Jolls/arx/issues/293))

## [0.8.42] - 2026-10-01
### Changed
- Page loads no longer wait on the session-user DB lookup after the 60 s cache expires: GET/HEAD requests use the cached user and refresh it in the background, while POST/PUT/PATCH/DELETE still look it up first (saves one DB round trip, ~80-170 ms on a high-latency link, on the first page load after a pause)

## [0.8.41] - 2026-10-01
### Fixed
- Unlocking a record that doesn't exist returns 404 instead of 500, and part/supplier search matches `%` and `_` literally and takes `*` as the wildcard, like the list-table filters ([#266](https://github.com/Jolls/arx/issues/266))
- Replacing or discarding an attachment file no longer deletes a file a part or supplier attachment still links when both share the Doc Control folder ([#233](https://github.com/Jolls/arx/issues/233))
- Saving test results for two records with the same new serial at once no longer fails with a 500; both link to one unit ([#263](https://github.com/Jolls/arx/issues/263))
- Saving a stale RFQ compare page no longer rewrites quotes already awarded or cancelled, and queues behind an in-flight convert ([#262](https://github.com/Jolls/arx/issues/262))

## [0.8.40] - 2026-09-30
### Security
- `seed_test_data.sql` aborts before its first `DELETE` on a prod-named database, or on one that has parts but not the seed sentinel row ([#286](https://github.com/Jolls/arx/issues/286))
## [0.8.39] - 2026-09-30
### Added
- CONTRIBUTING.md: how to run a throwaway local test database (Postgres 17 with TLS, schema and seed) and point Settings at it
### Fixed
- `/parts` grid load time: index on `part_attachment` so the per-part thumbnail lookup no longer seq-scans the table once per part (migration `20260930150000_285_part_attachment_index`) ([#285](https://github.com/Jolls/arx/issues/285))

## [0.8.38] - 2026-09-30
### Fixed
- Accessibility: pages have a `<main>` landmark; list-table filter boxes are named after their column for screen readers; a table that scrolls sideways can be reached and scrolled with the keyboard; the test-mode header text and Sign out meet contrast; the footer Source link is underlined; list and record toolbars wrap on narrow phones instead of widening the page ([#258](https://github.com/Jolls/arx/issues/258))

## [0.8.37] - 2026-09-30
### Added
- Phone layout for look-up pages: below 576px the main nav stacks icon over label, part and settings sub-tabs scroll sideways with the active tab in view, label/value rows stack, the header hides the company logo and user name, and tables scroll inside their own box instead of widening the page ([#16](https://github.com/Jolls/arx/issues/16))

## [0.8.36] - 2026-09-30
### Changed
- Roadmap: removed the shipped ArxProd data migration item ([#216](https://github.com/Jolls/arx/issues/216))

## [0.8.35] - 2026-09-30
### Changed
- In-app release notes now cover 0.8.6 through 0.8.35 (no code changes)

## [0.8.34] - 2026-09-30
### Added
- Azure SQL to Postgres data migration tool (`arx_go/cmd/migrate_data`), CSV export script and runbook ([#216](https://github.com/Jolls/arx/issues/216))

## [0.8.33] - 2026-09-29
### Fixed
- Supplier and part typeahead searches now match regardless of case ([#272](https://github.com/Jolls/arx/issues/272))

## [0.8.32] - 2026-09-29
### Changed
- Roadmap: dropped the shipped header icon item and moved backup/restore to v0.9.0 ([#206](https://github.com/Jolls/arx/issues/206))

## [0.8.31] - 2026-09-29
### Changed
- Closed out the data-access conversion: the architecture review now marks it done, and the raw-SQL lint and the attachment-hash backfill tool document why `cmd/` tools keep table-parameterised SQL ([#190](https://github.com/Jolls/arx/issues/190))

## [0.8.30] - 2026-09-29
### Changed
- Review cleanup after the data-access conversion: lot/build ids on the record save path are typed `*int` instead of `any`, the Part/Lot/Unit records tables take a `records.Scope`, one nullable-int and one nullable-float form helper, and the PO status-event, part-orders and lot-list queries are one query each ([#269](https://github.com/Jolls/arx/issues/269))
- The integration tests write literal table names in their SQL instead of formatting them in ([#190](https://github.com/Jolls/arx/issues/190))

### Fixed
- The Settings backup now includes the serialized units (`unit` table), so a restore keeps `unit_id` links and unit genealogy; a test fails when a new table is missing from the backup ([#267](https://github.com/Jolls/arx/issues/267))
- A build's components are now consumed in ascending part id, so two builds that share components can no longer lock them in opposite orders and deadlock ([#268](https://github.com/Jolls/arx/issues/268))

## [0.8.29] - 2026-09-28
### Changed
- Data-access layer: the records write paths (create, results save, resync, duplicate, complete/approve/unlock with the completion snapshot, form create/duplicate/lock/unlock, step edit/archive) moved to sqlc in `internal/records`. Each transaction keeps its statement order and row locks, with the service built over the handler's transaction; `SaveResults` now loads steps with the same query as every other page. `records.go` and `records_history.go` are free of raw SQL ([#249](https://github.com/Jolls/arx/issues/249))
- Named queries: the `named_queries` table's list/lookup/save moved to sqlc; only the admin-authored query itself still runs as raw SQL, the one exception to the sqlc rule (documented in `docs/conventions.md`) ([#250](https://github.com/Jolls/arx/issues/250))
- Removed the last `cfg.*Table()` helpers; the integration tests and the attachment-hash backfill tool use literal table names ([#249](https://github.com/Jolls/arx/issues/249))
- The raw-SQL lint now checks every handler file by default instead of a list of converted ones ([#190](https://github.com/Jolls/arx/issues/190))

### Fixed
- Creating, saving, re-syncing or duplicating a test record no longer fails with a server error when the record (or its form) has an empty serial number, part number, description, type or step order; a duplicate copies such empty fields as empty ([#249](https://github.com/Jolls/arx/issues/249))
- Recording a first value on a step of an older record now keeps that step's display format ([#249](https://github.com/Jolls/arx/issues/249))
- Re-syncing a record now takes the record's lock first, so a record completed (or saved) at the same moment is no longer rewritten or given duplicate result rows ([#249](https://github.com/Jolls/arx/issues/249))
- An approval that lands while a non-reviewer is unlocking the record now wins; the approved record stays locked ([#249](https://github.com/Jolls/arx/issues/249))
- Approving, unlocking, and locking/unlocking a form now write the change and its audit-trail entry together, so a failed audit entry no longer leaves an unrecorded state change ([#249](https://github.com/Jolls/arx/issues/249))
- A test-definition save that fails part-way (e.g. on the record-types update) no longer keeps its step edits and new steps ([#249](https://github.com/Jolls/arx/issues/249))
- Creating a record no longer silently drops the subject part when its lookup fails with a database error ([#249](https://github.com/Jolls/arx/issues/249))

## [0.8.28] - 2026-09-28
### Changed
- Data-access layer: the records read paths (forms list, records tables incl. the Part/Lot/Unit ones, form definition and edit pages, record view/print/edit/new pages, audit trail and snapshots, test-step report, yield and failure-mode reports, new/duplicate-form pickers) moved to sqlc in `internal/records`; one step-loading and one form-header query replace the copies that were spread over the handlers. `records_yield.go` and `records_failure_modes.go` are now free of raw SQL; the save/lock/approve/event write paths follow ([#249](https://github.com/Jolls/arx/issues/249))

### Fixed
- A record with an empty serial number, part number, type or test order no longer fails the whole records table or its detail page with a server error ([#249](https://github.com/Jolls/arx/issues/249))
- The failure-mode report no longer silently drops a step whose result rows have no parameter text, and the audit trail no longer stops at an event with no username ([#249](https://github.com/Jolls/arx/issues/249))

## [0.8.27] - 2026-09-28
### Changed
- Data-access layer: the users table (login lookup, user count, create, list, password reset, the four admin toggles and the per-user accent/timezone/landing-page/PO-default preferences) moved to sqlc in the new `internal/auth`; `auth.go` is now free of raw SQL, and password hashing, sessions and CSRF are unchanged ([#251](https://github.com/Jolls/arx/issues/251))
- Data-access layer: the Settings page's contact/supplier dropdowns, attachment-category list and backup export moved to the new `internal/settings`; the backup reads only tables on a fixed allowlist, and `settings.go` is now free of raw SQL ([#247](https://github.com/Jolls/arx/issues/247))
- Removed the `cfg.*Table()` helpers for tables no longer queried by non-test code (users, app_config, company, contact, purchase order and line/history, price, supplier/mfg part, uom, inventory, lot, build, genealogy, part/attachment category); tests use literal table names ([#224](https://github.com/Jolls/arx/issues/224))

## [0.8.26] - 2026-09-28
### Changed
- Data-access layer: the Reports dashboard and reports (spend, on-time delivery, PO cycle time, data-quality gaps, form pickers) and the Settings → Utilities data-integrity checks moved to sqlc in the new `internal/reports`; the date-range filter is now nullable query parameters instead of string-built SQL, and `reports.go` and `utilities.go` are free of raw SQL ([#246](https://github.com/Jolls/arx/issues/246))
- Data-access layer: the unit-of-measure list, the `app_config` reads/writes (including the schema-version check, whose `CheckSchemaVersion` now takes a reader function) and the paste-image record lookup moved to sqlc in `internal/parts`, the new `internal/appconfig` and the new `internal/records`; `api.go` is now free of raw SQL, and `handlers.go` keeps only the DB logging wrappers ([#248](https://github.com/Jolls/arx/issues/248))

### Fixed
- The Utilities "Purchase order is_active drift" check failed outright when any purchase order had a NULL status or `is_active`; such rows are now read as an empty status / false and the check completes ([#246](https://github.com/Jolls/arx/issues/246))
- The Yield Summary and Failure Modes form pickers silently omitted a form whose part had no description; it is now listed ([#246](https://github.com/Jolls/arx/issues/246))

## [0.8.25] - 2026-09-28
### Changed
- Data-access layer: the inventory domain (stock ledger, lots, builds, serialized units and genealogy trace) moved to sqlc in the new `internal/inventory`; `inventory.go`, `lot.go`, `unit.go` and `build.go` are now free of raw SQL, and the receiving, adjustment, build and test-record paths keep their single transactions ([#222](https://github.com/Jolls/arx/issues/222))

### Fixed
- Appending a lot note from a test record's edit page always failed with a database error (the note text had no parameter type); it now saves ([#222](https://github.com/Jolls/arx/issues/222))

## [0.8.24] - 2026-09-28
### Changed
- Data-access layer: the RFQ writes (saving quoted costs and lead times, converting a quote to a PO, and creating RFQs from an assembly's BOM) moved to sqlc in `internal/purchasing`; `pos.go` and `rfq_bom.go` are now free of raw SQL, completing the purchasing domain ([#221](https://github.com/Jolls/arx/issues/221))

## [0.8.23] - 2026-09-28
### Changed
- Data-access layer: the PO lifecycle (status transitions, approval submit/approve/reject and resets, and receiving's PO/line updates) moved to sqlc in `internal/purchasing`; receiving's inventory ledger writes stay with #222 ([#221](https://github.com/Jolls/arx/issues/221))

## [0.8.22] - 2026-09-28
### Changed
- Data-access layer: PO create/edit writes (new PO/RFQ quote, PO edit with line changes, the detail page's supplier-link/price suggestions, mark printed, PO folder naming, import part file) moved to sqlc in `internal/purchasing` and `internal/parts` ([#221](https://github.com/Jolls/arx/issues/221))
### Fixed
- Adding a suggested supplier part link from the PO detail page failed with a database error; the link is now saved ([#221](https://github.com/Jolls/arx/issues/221))

## [0.8.21] - 2026-09-28
### Changed
- Data-access layer: the PO reads (PO list, detail header and lines, receipts, history, link/price suggestions, print supplier code, open-folder lookup, new-PO receiver defaults, line revision fallback, RFQ comparison grid) moved to sqlc in `internal/purchasing` ([#221](https://github.com/Jolls/arx/issues/221))
### Fixed
- The purchase-order CSV export (`/pos/export.csv`) failed with a database error on every request; it now exports each PO line ([#221](https://github.com/Jolls/arx/issues/221))

## [0.8.20] - 2026-09-28
### Changed
- Data-access layer: the supplier pages (list, detail dashboard, create/edit, Parts and POs tabs), the supplier typeahead and supplier-contacts APIs, and the PO forms' supplier contact and bulk-order lookups moved to sqlc in a new `internal/purchasing` package; `suppliers.go` is now free of raw SQL ([#221](https://github.com/Jolls/arx/issues/221))
### Fixed
- Supplier typeahead and supplier-contacts lookups with no results now return an empty list instead of `null`, which raised a script error in the supplier pickers and the PO editor ([#221](https://github.com/Jolls/arx/issues/221))

## [0.8.19] - 2026-09-28
### Changed
- Data-access layer: the part search autocomplete and the PO-line supplier part number/price autofill APIs moved to sqlc (`internal/parts`), completing the parts domain ([#220](https://github.com/Jolls/arx/issues/220))
### Fixed
- Part search autocomplete with no matches now returns an empty list instead of `null`, which raised a script error in the BOM and PO editors ([#220](https://github.com/Jolls/arx/issues/220))

## [0.8.18] - 2026-09-28
### Changed
- Data-access layer: the part detail dashboard (attachments, photos, preferred supplier, recent POs, inventory, price trend), the Orders and Price History tabs, and the first-price preferred-supplier default moved to sqlc (`internal/parts`); `parts.go` is now free of raw SQL ([#220](https://github.com/Jolls/arx/issues/220))

## [0.8.17] - 2026-09-28
### Changed
- Data-access layer: the BOM cost rollup and the cost-to-build-N calculation moved to sqlc (`internal/parts`) ([#220](https://github.com/Jolls/arx/issues/220))

## [0.8.16] - 2026-09-28
### Changed
- Data-access layer: the part pricing tab (price list, add/edit, activate/deactivate/delete, preferred supplier) moved to sqlc (`internal/parts`) ([#220](https://github.com/Jolls/arx/issues/220))
### Fixed
- Adding, editing or activating a price that duplicates an active price for the same supplier and pack size now shows the "price already exists" message instead of a raw database error ([#220](https://github.com/Jolls/arx/issues/220))

## [0.8.15] - 2026-09-27
### Changed
- Data-access layer: the BOM view, where-used, BOM editor, BOM paste preview, BOM CSV export and the duplicate-part BOM copy moved to sqlc (`internal/parts`) ([#220](https://github.com/Jolls/arx/issues/220))

## [0.8.14] - 2026-09-27
### Changed
- Data-access layer: reading, creating and editing a part (detail page, edit form, part sub-tab header) moved to sqlc (`internal/parts`) ([#220](https://github.com/Jolls/arx/issues/220))

## [0.8.13] - 2026-09-27
### Changed
- Data-access layer: the parts list and parts CSV export moved to sqlc (`internal/parts`) ([#220](https://github.com/Jolls/arx/issues/220))

## [0.8.12] - 2026-09-27
### Changed
- Data-access layer: the Create RFQs BOM walk and the next-part-number scan moved to sqlc (`internal/parts`) ([#220](https://github.com/Jolls/arx/issues/220))

## [0.8.11] - 2026-09-27
### Changed
- Data-access layer: part and supplier attachment queries (list, add, edit, delete, primary, paste, PDF thumbnails, vendor scope, duplicate check, where-used) moved to sqlc in a new `internal/attachments` package ([#220](https://github.com/Jolls/arx/issues/220))
### Fixed
- With a supplier files folder set, replacing a supplier attachment's file now removes the old file from that folder; it used to look in Doc Control, which left the old file behind and could delete a part file with the same name ([#220](https://github.com/Jolls/arx/issues/220))

## [0.8.10] - 2026-09-27
### Changed
- Data-access layer: sourcing-tab queries (supplier links, their prices, DigiKey import) moved to sqlc (`internal/parts`); the pricing sub-row now shows the pack price ([#220](https://github.com/Jolls/arx/issues/220))
### Fixed
- DigiKey import no longer fails the whole supplier-link save when a price break's pack size already has an active price or the MPN is already on the part (both are skipped), and naming a new manufacturer after an existing company shows the "pick it from the list" message instead of a database error ([#220](https://github.com/Jolls/arx/issues/220))

## [0.8.9] - 2026-09-27
### Changed
- Data-access layer: manufacturer-part queries moved to sqlc (`internal/parts`); a non-numeric manufacturer-part id in the URL shows "Manufacturer part not found" ([#220](https://github.com/Jolls/arx/issues/220))

## [0.8.8] - 2026-09-27
### Changed
- Data-access layer: part-category queries moved to sqlc (`internal/parts`); `TestSQLCConvertedFilesHaveNoRawSQL` keeps converted handler files free of raw SQL ([#190](https://github.com/Jolls/arx/issues/190))
### Fixed
- Test seed gives `named_queries` rows fixed ids 1-10, so a reseed matches a fresh build ([#213](https://github.com/Jolls/arx/issues/213))

## [0.8.7] - 2026-09-26
### Changed
- Data-access layer, first domain: contacts queries live in `internal/contacts/contacts.sql` and run through sqlc-generated typed Go (`internal/dbq`, config `sqlc.yaml`) instead of `fmt.Sprintf` SQL in handlers; CI fails when the generated code is stale; a non-numeric contact id in the URL shows "Contact not found" ([#190](https://github.com/Jolls/arx/issues/190))

## [0.8.6] - 2026-09-26
### Fixed
- Reports pages (and any page rendered via the shared layout) now show the test-mode header when Test Mode is on ([#212](https://github.com/Jolls/arx/issues/212))

## [0.8.5] - 2026-09-26
### Added
- Dark mode: follows the OS light/dark setting by default, with a header toggle (Auto/Light/Dark) remembered per browser; the login page follows it too, print pages stay light ([#202](https://github.com/Jolls/arx/issues/202))
### Changed
- Header home link shows a fixed Arx brand icon instead of the per-section favicon ([#22](https://github.com/Jolls/arx/issues/22))
- Hardcoded light colors in `app.css` and templates replaced with Bootstrap theme variables/classes; `TestTemplates_NoHardcodedLightColors` guards against regressions ([#202](https://github.com/Jolls/arx/issues/202))

## [0.8.4] - 2026-09-26
### Added
- `migrate status` / `migrate up` command (`arx_go/cmd/migrate`, logic in `internal/migrate`) applies the embedded `SQL/postgres/migrations/` with goose, one transaction per file, recording each in `schema_migrations`; credentials only from `ARX_MIGRATE_DSN`, typed confirmation for any database but ArxDev ([#91](https://github.com/Jolls/arx/issues/91))
- `SQL/postgres/migrations/checksums.txt`: `go test` fails when a committed migration changes or a new one isn't listed ([#91](https://github.com/Jolls/arx/issues/91))
### Changed
- Migrations use goose format (no `BEGIN`/`COMMIT`, ArxDev guard or self-register `INSERT`), linted by `TestMigrationsGooseFormat`; `build_schema.sh` records every migration as applied on a fresh DB ([#91](https://github.com/Jolls/arx/issues/91))

## [0.8.3] - 2026-09-26
### Changed
- Postgres-only cutover: SQL is written as native Postgres (`$N` placeholders, `TRUE`/`FALSE`, `RETURNING id`, `LIMIT`) instead of passing through a runtime dialect rewrite; the connection is always `postgres://` with TLS required ([#29](https://github.com/Jolls/arx/issues/29))
### Removed
- SQL Server support: the `go-mssqldb` driver, the `Dialect` abstraction, `SQL/azure/`, the `engine`/`test_engine` settings (and `DB_ENGINE`/`TEST_DB_ENGINE`), and the Settings Test Connection engine selector; stale keys in existing configs are ignored ([#29](https://github.com/Jolls/arx/issues/29))

## [0.8.2] - 2026-09-26
### Added
- Migration `20260926120000_28_named_queries_postgres_text.sql` rewrites the 10 canonical named queries copied from Azure to their Postgres text ([#28](https://github.com/Jolls/arx/issues/28))
### Changed
- CI `postgres-integration` is now blocking (required check) and runs Postgres with TLS; integration-test helpers use Postgres SQL through the handler wrappers ([#32](https://github.com/Jolls/arx/issues/32))
### Fixed
- Creating a new test record on Postgres no longer fails; concurrent creates on one form still get distinct serial numbers ([#33](https://github.com/Jolls/arx/issues/33))
- On-Time Delivery, PO Cycle Time, stale-WIP dashboard, report/record date filters and PO-line supplier autofill work on Postgres ([#32](https://github.com/Jolls/arx/issues/32))
- Named queries: unused params no longer break Postgres execution, `@` inside quotes/comments is left alone, and `max_subbatch_result` handles empty dates and any server DateStyle ([#28](https://github.com/Jolls/arx/issues/28))
- Postgres seed: po_line 5504 carries `lead_time_days` like the Azure seed ([#32](https://github.com/Jolls/arx/issues/32))

## [0.8.1] - 2026-09-26
### Added
- CI job `postgres-integration` runs the `-tags integration` suite against a seeded `postgres:17` container on every push/PR, non-blocking until the test helpers are Postgres-clean; `SQL/postgres/build_schema.sh` loads the DDL with FKs deferred, since FK cycles break the per-file run order ([#19](https://github.com/Jolls/arx/issues/19))
- `SQL/postgres/migrations/` for Postgres schema changes, linted by `TestMigrationsSelfRegister` ([#201](https://github.com/Jolls/arx/issues/201))
### Changed
- `main` is Postgres-only; `SQL/azure` and T-SQL migrations continue on `release/0.7` ([#201](https://github.com/Jolls/arx/issues/201))
- Renamed legacy `company` columns to `notes`, `supplier_code`, `supplier_part_count`, `po_count`; schema_version 11 ([#31](https://github.com/Jolls/arx/issues/31))
- Audit timestamps are UTC `timestamptz` assigned by the database instead of the desktop clock, shown in each user's timezone ([#192](https://github.com/Jolls/arx/issues/192))
- Part and attachment categories moved from `app_config` JSON to `part_category`/`attachment_category` tables; `part.category` is an FK and an empty category is stored as NULL; schema_version 12 ([#194](https://github.com/Jolls/arx/issues/194))
- The Settings backup's `company.csv`/`part.csv` headers change with the column renames, and it now includes the two category tables
### Fixed
- A part saved with a category added in Settings is no longer rejected by the database; removing a category parts still use is refused with a clear message ([#194](https://github.com/Jolls/arx/issues/194))
- Saving test results, receiving a PO, converting an RFQ and linking a build to a record are now all-or-nothing and can't write to a record/PO that was locked or changed at the same moment ([#191](https://github.com/Jolls/arx/issues/191))
### Removed
- Dead `company.SUWeb`/`SUContact1` and `part.is_lot_tracked` columns and the unused `logs`/`release_notes` tables ([#31](https://github.com/Jolls/arx/issues/31))

## [0.8.0] - 2026-09-26
### Added
- Integration tests can run from the saved test-mode connection (`ARX_TEST_FROM_CONFIG=1`) instead of a hand-built `ARX_TEST_DSN`; engine now comes from the DSN scheme, and any database other than ArxDev is refused before connecting ([#207](https://github.com/Jolls/arx/issues/207))

## [0.7.72] - 2026-09-25
### Changed
- Config, DB connection and cached settings data (schema status, logo, part categories) now live in one immutable snapshot swapped atomically on save, removing data races between Settings saves and in-flight requests; CI now runs `go test -race` ([#196](https://github.com/Jolls/arx/issues/196))

## [0.7.71] - 2026-09-24
### Changed
- Templates are now parsed once at startup instead of on every request; a broken template fails at startup ([#197](https://github.com/Jolls/arx/issues/197))

## [0.7.70] - 2026-09-24
### Changed
- Merged `arxlib` and `go.work` into a single Go module at the repo root; `arxlib/*` moved to `internal/*`, CI/build/dependabot simplified ([#195](https://github.com/Jolls/arx/issues/195))

## [0.7.69] - 2026-09-23
### Added
- `.github/dependabot.yml`: weekly Dependabot update checks for the Go modules (`arx_go`, `arxlib`) and GitHub Actions ([#166](https://github.com/Jolls/arx/issues/166))

## [0.7.68] - 2026-09-23
### Security
- `build.bat` now builds with `-trimpath`, so `Arx.exe` no longer embeds the builder's local source and module-cache paths ([#163](https://github.com/Jolls/arx/issues/163))

## [0.7.67] - 2026-09-23
### Security
- Requests whose `Host` header isn't `localhost`, `127.0.0.1` or `[::1]` on the app's port now get 421, closing a DNS-rebinding path to the loopback listener ([#167](https://github.com/Jolls/arx/issues/167))

### Changed
- Refreshed outsider-facing docs: Go version, secrets location, `SCHEMA.md` link, contribution licensing, `.env.example` and `start.ps1` ([#171](https://github.com/Jolls/arx/issues/171))

## [0.7.66] - 2026-09-23
### Security
- `SESSION_SECRET` from the environment is now ignored (with a warning) when it is the old `.env.example` placeholder or under 32 bytes, so an install with a short `SESSION_SECRET` in `.env` switches to the generated key and is logged out once; `.env.example` no longer sets it ([#168](https://github.com/Jolls/arx/issues/168))
- ~120 more handlers no longer return driver/parse error text to the client; the detail is logged server-side and the client gets a generic message ([#169](https://github.com/Jolls/arx/issues/169))
- `POST /po/{id}/open-folder` validates the PO number and 404s for unknown POs instead of creating a folder from the raw route parameter ([#170](https://github.com/Jolls/arx/issues/170))

## [0.7.65] - 2026-09-22
### Changed
- Copyright notice in `LICENSE`/`README.md` now reads "Jolls and contributors", reflecting confirmed non-maintainer authorship in history ([#152](https://github.com/Jolls/arx/issues/152))
- Moved the three dated 745-747/test-coverage review docs into `docs/archive/` with a note that they're historical snapshots, not current documentation ([#151](https://github.com/Jolls/arx/issues/151))

## [0.7.64] - 2026-09-22
### Changed
- Corrected stale CRLF/line-ending guidance in `CLAUDE.md` and annotated the maintainer-local `CLAUDE.local.md` import ([#149](https://github.com/Jolls/arx/issues/149))

### Added
- AGPL-3.0 licence and source-link notice in the app footer ([#154](https://github.com/Jolls/arx/issues/154))

## [0.7.63] - 2026-09-22
### Security
- Handlers no longer return raw driver error text to clients; the real error is logged server-side and a generic message returned instead (~31 sites) ([#148](https://github.com/Jolls/arx/issues/148))
- Named-query guard now rejects `OPENROWSET`/`OPENDATASOURCE`/`OPENQUERY`/`BULK` and the Postgres file-read and sleep functions; required least-privilege DB grants documented in `SQL/SCHEMA.md` ([#146](https://github.com/Jolls/arx/issues/146))
- CI's vulnerability check now pins `govulncheck` to a fixed release instead of `@latest` ([#153](https://github.com/Jolls/arx/issues/153))

## [0.7.62] - 2026-09-21
### Security
- CDN-loaded Bootstrap, Bootstrap Icons and SortableJS now carry Subresource Integrity hashes ([#145](https://github.com/Jolls/arx/issues/145))
- `/images/*` now uses the symlink-hardened `safePath`, and no longer lists directories ([#147](https://github.com/Jolls/arx/issues/147))

### Removed
- Unused `resolveUnder` and `urlutil.SafePathSegments` ([#147](https://github.com/Jolls/arx/issues/147))

## [0.7.61] - 2026-09-21
### Fixed
- Record view and print show MISSING for unrecorded steps that edit mode flags ([#138](https://github.com/Jolls/arx/issues/138))
- Formula default_result fields on a fresh record's edit page compute live (blue) instead of showing raw formula text ([#139](https://github.com/Jolls/arx/issues/139))

## [0.7.60] - 2026-09-21
### Changed
- User release notes now cover 0.7.49 through 0.7.60

## [0.7.59] - 2026-09-21
### Added
- Test records: double-click a blue default_result field to override it; overridden values show an amber tint with an "Overrides default" tooltip, and clearing the field or double-clicking again restores the default ([#133](https://github.com/Jolls/arx/issues/133))

## [0.7.58] - 2026-09-21
### Fixed
- Test step default_result is evaluated as math only when it starts with `=`; `{record.pn}` (e.g. `750-01347-01`) no longer becomes `-598`. Existing formula defaults get the `=` via migration `20260921120000_132_default_result_formula_prefix.sql` ([#132](https://github.com/Jolls/arx/issues/132))

## [0.7.57] - 2026-09-20
### Added
- "Create RFQs" on the BOM tab: flattens the BOM for N assemblies, nets against stock and reorder minimums, and creates one RFQ per default supplier after an editable preview; new per-category **Purchased** flag in Settings > Part Categories ([#99](https://github.com/Jolls/arx/issues/99))

## [0.7.56] - 2026-09-20
### Added
- List tables (parts, contacts, suppliers, POs, records, test report, part records, unit/lot trace) support drag-to-resize columns, remembered per table, with double-click to reset one column and a "Reset column widths" button ([#20](https://github.com/Jolls/arx/issues/20))

### Changed
- The test report now uses the shared list-table engine: drag-and-drop column reordering, date-range filters on Record/Result Date, shared sort and pagination, and "Copy for Excel" copies every filtered row in the default column order; Record Date now shows 24-hour time ([#126](https://github.com/Jolls/arx/issues/126))

## [0.7.55] - 2026-09-20
### Added
- List tables (parts, contacts, suppliers, POs, records) support drag-and-drop column reordering, remembered per table, with a "Reset column order" button; shared filter/sort URLs are now keyed by column name instead of position, so older shared filter links no longer apply ([#101](https://github.com/Jolls/arx/issues/101))

## [0.7.54] - 2026-09-20
### Added
- The first active attachment on a part or supplier with no primary is now set as primary automatically, and deleting the primary promotes the next active attachment (or clears it when none remain); migration `20260919231000_121_backfill_primary_attachment.sql` backfills existing records ([#121](https://github.com/Jolls/arx/issues/121))

### Changed
- Admin-only endpoints are now enforced by route middleware declared in `main.go` instead of per-handler checks; the named-query 403 message is now the generic "Only an admin can do this." ([#120](https://github.com/Jolls/arx/issues/120))
- `app_config` credentials are now identified by a `secret_` key prefix and excluded from the Settings backup automatically; the DigiKey client secret key is renamed to `secret_digikey_client` — run migration `20260919230000_119_secret_prefix_digikey_client.sql` when deploying ([#119](https://github.com/Jolls/arx/issues/119))

## [0.7.53] - 2026-09-19
### Added
- `SECURITY.md` (private vulnerability reporting) and `CONTRIBUTING.md` (build/test commands, workspace and migration conventions) ([#114](https://github.com/Jolls/arx/issues/114))
- `LICENSE` now names the copyright holder ([#113](https://github.com/Jolls/arx/issues/113))

### Security
- File serving and uploads now reject paths that reach outside a configured root through a symlink, including dangling ones ([#117](https://github.com/Jolls/arx/issues/117))
- The CI workflow's `GITHUB_TOKEN` is now limited to `contents: read` ([#115](https://github.com/Jolls/arx/issues/115))

## [0.7.52] - 2026-09-19
### Security
- Bumped chi (v5.3.0), `golang.org/x/crypto` (v0.56.0, now aligned across both modules) and `golang.org/x/image` (v0.45.0) past published advisories, and added a `govulncheck` step to CI so new ones surface early ([#109](https://github.com/Jolls/arx/issues/109))
- The login page no longer returns raw database driver errors to the browser, which could expose the server, login and database name before sign-in; the detail is logged instead ([#110](https://github.com/Jolls/arx/issues/110))

## [0.7.51] - 2026-09-19
### Security
- `.gitignore` now protects local-only files by name (`*.local`, `*.local.*`) as well as by directory, matches `local/` and `.local/` at any depth, and covers `.bacpac` database exports — so moving or renaming a local-only file no longer silently makes it committable ([#108](https://github.com/Jolls/arx/issues/108))

## [0.7.50] - 2026-09-18
### Security
- The Named Queries editor is now admin-only. It executes SQL supplied in the request, and its plain-SELECT check blocks writes but not reads, so any signed-in user could previously read any table the app's database login can reach — including stored password hashes ([#103](https://github.com/Jolls/arx/issues/103))
- Settings' data backup no longer exports the DigiKey client secret. The export already withheld user password hashes, but carried the `app_config` table wholesale, which is where that credential is stored ([#104](https://github.com/Jolls/arx/issues/104))
- Changing the database connection, saving DigiKey credentials, downloading a backup, opening Utilities and browsing for a folder are now admin-only. First-run setup and broken-connection recovery still work without an admin, so a bad connection can't lock you out. Attachment categories, part categories, part numbering and the company logo stay editable by any signed-in user ([#106](https://github.com/Jolls/arx/issues/106))
- `.gitignore` now covers `.env.*` variants, database backup exports and a repo-root `Arx.exe`, so a downloaded backup or an `.env.local` can't be committed by accident ([#107](https://github.com/Jolls/arx/issues/107))
### Changed
- The bundled verbatim copy of DigiKey's API User Agreement is replaced by a pointer to their developer portal, and the DigiKey test fixture now uses synthetic data rather than a captured live API response ([#111](https://github.com/Jolls/arx/issues/111))
## [0.7.49] - 2026-09-18
### Added
- `schema_migrations` ledger table; new migrations use `YYYYMMDDHHMMSS_<issue>_<desc>.sql` names and self-register, enforced by a `go test` lint ([#48](https://github.com/Jolls/arx/issues/48))

## [0.7.48] - 2026-09-18
### Added
- `default_result` formulas now support `min`, `max`, `abs`, `mod`, `round`, `floor`, `ceil`, `sqrt`, and `pow` function calls, evaluated by a safe allowlisted parser rather than a widened character whitelist ([#95](https://github.com/Jolls/arx/issues/95))

## [0.7.47] - 2026-09-17
### Added
- BOM line editing now supports searching by description/detail (in addition to part number), matching PO line item search ([#94](https://github.com/Jolls/arx/issues/94))

## [0.7.46] - 2026-09-17
### Added
- Paste-import BOM rows from Excel (tab-separated part number + qty) with a preview showing new/updated/unchanged/error rows before committing ([#53](https://github.com/Jolls/arx/issues/53))
- Attachments now carry a content hash and warn before saving a file or link that's already attached elsewhere, with an option to add it anyway ([#71](https://github.com/Jolls/arx/issues/71))

## [0.7.45] - 2026-09-17
### Removed
- Dead `_Test` clone-table DDL from `SQL/azure/app_config.sql`, `uom.sql`, `company_attachment.sql` — a fossil of the pre-#241 test-mode mechanism, superseded by the ArxDev connection-profile swap ([#92](https://github.com/Jolls/arx/issues/92))

## [0.7.44] - 2026-09-17
### Added
- Part Attachments' Add form accepts multiple files at once, each with its own category, importing them all in one submission instead of one file per submission ([#70](https://github.com/Jolls/arx/issues/70))
### Fixed
- Uploading a file over the 100 MB limit now shows a clear "file too large" message instead of a generic, CSRF-looking "Invalid form submission" error ([#88](https://github.com/Jolls/arx/issues/88))

## [0.7.43] - 2026-09-17
### Changed
- Attachment import now uses a standard browser file upload on both part and vendor Attachments tabs, replacing the native Windows file-picker dialog; the Copy/Move toggle is gone — imports are always a copy ([#65](https://github.com/Jolls/arx/issues/65))
- Vendor Attachments tab now also supports uploading a file directly, alongside the existing URL/path text field ([#65](https://github.com/Jolls/arx/issues/65))
### Removed
- `GET /api/browse-file` and `folderpick.BrowseFile`/`BrowseFileContext` — the folder-picker dialog (Settings) is unaffected ([#65](https://github.com/Jolls/arx/issues/65))

## [0.7.42] - 2026-09-16
### Added
- On a PO, selecting a supplier with only one contact now auto-selects that contact instead of leaving it blank ([#82](https://github.com/Jolls/arx/issues/82))
### Fixed
- Error page's "Back" link now returns to the page you came from (via Referer) instead of always going to Parts, fixing the wrong "Back to Parts" link shown after a folder→print navigation error ([#83](https://github.com/Jolls/arx/issues/83))
- "Copy for Excel" buttons on the Part Build Cost and Test Report pages could fire before table-sort.js loaded, throwing a console error and silently failing to attach ([#84](https://github.com/Jolls/arx/issues/84))

## [0.7.41] - 2026-09-16
### Added
- "Start RFQ" button on draft POs clones the PO's line items and supplier pricing into a new RFQ as the first quote, leaving the original PO untouched ([#74](https://github.com/Jolls/arx/issues/74))
- File upload in PO/part/supplier folder views now supports drag-and-drop, in addition to click-to-browse ([#73](https://github.com/Jolls/arx/issues/73))
### Fixed
- Sub-tabs (and the PO detail action buttons alongside them) now wrap to a second row instead of overflowing on mobile/narrow windows ([#72](https://github.com/Jolls/arx/issues/72))
- Suppliers can set a bulk-order delimiter and PN source in Ordering Options; PO detail pages now have a "Copy for Ordering" button that copies part number + qty pairs formatted for pasting into the supplier's ordering system, e.g. McMaster-Carr's comma-separated bulk order form ([#80](https://github.com/Jolls/arx/issues/80))

## [0.7.40] - 2026-09-16
### Added
- Selecting a part on a PO line now autofills Qty (from the supplier's minimum order increment) and Unit Cost (from the supplier's cheapest active price) when available ([#76](https://github.com/Jolls/arx/issues/76))
- Adding/editing a price now auto-calculates Price/Unit from Price/Pack (or vice versa) when only one is entered, using the pack size ([#75](https://github.com/Jolls/arx/issues/75))

## [0.7.39] - 2026-09-16
### Added
- Part attachments can now be scoped to one of the part's supplier links or manufacturer parts, via a new "Linked Vendor" picker on the Add/Edit Attachment forms and a matching column on the Attachments tab; scoped attachments appear under their supplier/manufacturer row on the Suppliers and Mfg Parts tabs, while part-level attachments stay on the Attachments tab as before ([#56](https://github.com/Jolls/arx/issues/56))
- Part breadcrumb PN label now shows the same `/parts` hover-tooltip thumbnail when the part has one ([#56](https://github.com/Jolls/arx/issues/56))
### Fixed
- Part Records tab was missing its breadcrumb trail ([#56](https://github.com/Jolls/arx/issues/56))
### Changed
- Part sub-tab breadcrumb markup consolidated into a shared partial, so every part tab renders the same trail ([#56](https://github.com/Jolls/arx/issues/56))

## [0.7.38] - 2026-09-14
### Fixed
- Accepting a PO's "New unit cost(s) — add to part pricing?" suggestion always saved the price at `pack_size=1`, clobbering the part's base unit price with what was actually a quantity-break price; it now saves at the PO line's ordered quantity, and the suggestion matching/dedup check no longer assumes `pack_size=1` either ([#57](https://github.com/Jolls/arx/issues/57))
### Added
- Deactivated prices on the Part Pricing tab can now be permanently deleted ([#57](https://github.com/Jolls/arx/issues/57))

## [0.7.37] - 2026-09-14
### Added
- Supplier "Linked Parts" table now shows the same `/parts` hover-tooltip thumbnail on the Internal PN column when a linked part has one ([#63](https://github.com/Jolls/arx/issues/63))
- Table text filters now support `*`/`?` glob wildcards (e.g. `65*-013*-*`), matched whole-field and case-insensitively; plain filter text with no wildcard chars still matches by substring as before ([#51](https://github.com/Jolls/arx/issues/51))
### Fixed
- Date-range filter dropdown on tables (e.g. `/parts`, `/records`) was clipped by the table's bottom edge when the filtered result set was short, since the dropdown's toggle button is created after the shared "fixed positioning" pass that escapes the table wrapper's scroll clipping; the same fix is now reapplied when the date-filter control is built ([#52](https://github.com/Jolls/arx/issues/52))

## [0.7.36] - 2026-09-14
### Added
- "Fetch from DigiKey" is now available on the Edit Supplier Link form, not just Add Supplier — pulls fresh description/lead time/MOQ/pricing/datasheet/photo/manufacturer data when editing an existing DigiKey-sourced supplier link
### Fixed
- DigiKey-imported datasheet/photo downloads failed with "unsupported protocol scheme" for the schemeless `//host/...` URLs the API returns for `DatasheetUrl`/`PhotoUrl`; these are now normalized to `https://` before fetching

## [0.7.35] - 2026-09-14
### Added
- New Part button now opens a quick-add modal for entering Part Number/Description before continuing to the full New Part form, prefilling those two fields ([#50](https://github.com/Jolls/arx/issues/50))

## [0.7.34] - 2026-09-14
### Fixed
- DigiKey-imported "Datasheet"/"Photo" attachments are now copied into `DOC_CONTROL_ROOT` like every other attachment instead of stored as a bare remote URL, which silently excluded the photo from the part detail page's Photos card and prevented Generate Thumbnail from working on the imported datasheet ([#62](https://github.com/Jolls/arx/issues/62))
### Added
- "Generate thumbnail from photo" option on the DigiKey import form, building the `/parts` hover-tooltip Thumbnail from the imported photo without a separate manual step ([#62](https://github.com/Jolls/arx/issues/62))

## [0.7.33] - 2026-09-14
### Changed
- DigiKey API client ID/secret now stored in `app_config` (shared by every user of the shop's install) instead of the per-user secrets store, matching the shop-level nature of the DigiKey app registration ([#60](https://github.com/Jolls/arx/issues/60))

## [0.7.32] - 2026-09-11
### Added
- Import part metadata from DigiKey: fetch pricing, datasheet, photo, manufacturer, and MPN by DigiKey part number on the part Sourcing tab's Add Supplier form; requires a DigiKey developer API client ID/secret configured in Settings ([#27](https://github.com/Jolls/arx/issues/27))
## [0.7.31] - 2026-09-14
### Added
- Preferred Supplier card on the part detail dashboard showing the preferred supplier's part number, description, and active price ([#55](https://github.com/Jolls/arx/issues/55))

## [0.7.30] - 2026-09-11
### Changed
- `migrate_40_part_description.sql` now bumps `schema_version` 9 → 10 and `ExpectedSchemaVersion` is bumped to match — the `part.title` → `part.description` rename in 0.7.29 is not backward-compatible (a pre-#40 binary queries the old column name) and was missing the schema-version gate every other rename migration uses to show the mismatch banner instead of a raw DB error ([#40](https://github.com/Jolls/arx/issues/40))

## [0.7.29] - 2026-09-10
### Changed
- Renamed `part.title` → `part.description`, previously labeled inconsistently as "Title" or "Name" across pages, now consistently the `description` column labeled "Description" everywhere. Run `migrate_40_part_description.sql` ([#40](https://github.com/Jolls/arx/issues/40))

## [0.7.28] - 2026-09-10
### Fixed
- Supplier link "preference" field crashed with a SQL conversion error since it was a free-text input over an INT column; now a Primary/Alternate/Backup dropdown ([#41](https://github.com/Jolls/arx/issues/41))
- Add/Edit Supplier Link forms lost the user's input on a validation or DB error instead of redisplaying it ([#42](https://github.com/Jolls/arx/issues/42))
- Edit Supplier Link form showed a blank supplier name on open despite a valid link ([#43](https://github.com/Jolls/arx/issues/43))

## [0.7.27] - 2026-09-04
### Added
- Warning when navigating away from the PO edit form (new/edit/RFQ/duplicate) with unsaved changes ([#34](https://github.com/Jolls/arx/issues/34))
- Banner prompting a user with no default PO receiver configured to finish account setup, shown on New PO/RFQ ([#35](https://github.com/Jolls/arx/issues/35))
- Upload a file directly into a PO folder, supplier folder, or the generic document-control folder browsers ([#36](https://github.com/Jolls/arx/issues/36))

## [0.7.26] - 2026-08-27
### Changed
- Pre-publication privacy cleanup: rewrote history to drop the tracked `CLAUDE.md` (named the private companion repo and local paths) and a since-removed `.claude/settings.local.json`, and redacted a changelog byline naming the repo owner. Split `CLAUDE.md` into a sanitized tracked file plus a gitignored `CLAUDE.local.md` for the private sections.

## [0.7.25] - 2026-08-26
### Changed
- Repository migrated to `Jolls/arx`; the pre-migration history now lives in the private `Jolls/arx-legacy`. Existing changelog and docs issue links intentionally point at `arx-legacy`, where those numbers resolve — new entries link to `Jolls/arx`

## [0.7.24] - 2026-08-20
### Added
- GitHub Actions workflow (`test.yml`) running `go vet`/`go build`/`go test` for `arx_go` and `arxlib` on every push to main and PR — unit tests only, no DB credentials or integration tests involved

## [0.7.23] - 2026-08-20
### Changed
- Upgraded Go toolchain to 1.27.0 and applied `go fix`'s modernizers across `arx_go` (range-over-int loops, `any` instead of `interface{}`, `strings.Cut`/`CutPrefix`/`SplitSeq`, `maps.Copy`, `slices.Contains`) — no behavior change

## [0.7.22] - 2026-08-07
### Changed
- Renamed `form_record.comments` → `record_type`: the column never held comments — it holds the record Type ("New Release" / "Re-Test" / "Upgrade") shown in the UI. The misleading name blocked #870 from adding a real record-level comment field. Bumps `ExpectedSchemaVersion` 8 → 9; run `migrate_874_form_record_type_rename.sql` ([#874](https://github.com/Jolls/arx-legacy/issues/874))

## [0.7.21] - 2026-08-07
### Changed
- Promoted four deferred logical references to real, DB-enforced foreign keys: `contact.company_id` and `part.default_supplier_id` → `company.id`; `part.price_id` → `price.id`; `part.primary_attachment_id` → `part_attachment.id`. The latter two also convert their `DEFAULT 0` "no value" sentinel to `NULL`, matching the existing `company.primary_attachment_id` pattern — `Part.PrimaryAttachmentID` is now `*int` instead of `int` ([#735](https://github.com/Jolls/arx-legacy/issues/735), follow-up to [#213](https://github.com/Jolls/arx-legacy/issues/213))

### Fixed
- `seed_test_data.sql` (both dialects) now breaks the circular FK between `contact`/`company` and nulls `part`'s three newly-FK'd columns before its DELETE cascade, so a reseed no longer fails against the new constraints
- `TestIntegration_RunNamedQuery_SingleResult`'s cleanup now clears `part.primary_attachment_id` before deleting the attachment row, avoiding an FK violation that silently orphaned test fixtures

## [0.7.20] - 2026-08-06
### Fixed
- `SuppliersRows` now checks `rows.Err()` after its scan loop, matching `PartsRows`/`PORows` — a failure part-way through row iteration no longer returns a silently truncated supplier list as HTTP 200 ([#862](https://github.com/Jolls/arx-legacy/issues/862))
- `SupplierFile`/`POFile` now set `Cache-Control: no-cache` and RFC 6266-encode filenames via `mime.FormatMediaType`, matching `ServeLocalFile`/`ServeSupplierFile` — closes the gap left when #363 and #839 were fixed in only two of the four file-serving handlers. Image inlining (alongside PDFs) is now uniform across all four file-serving sites ([#861](https://github.com/Jolls/arx-legacy/issues/861))

### Changed
- Unified the four directory-listing handlers (`ServeLocalDir`, `ServeSupplierDir`, `renderSupplierFolder`, `renderPOFolder`) and four file-serving handlers (`ServeLocalFile`, `ServeSupplierFile`, `SupplierFile`, `POFile`) onto shared `renderDirListing`/`serveLocalizedFile` helpers in `files.go`, removing near-duplicate sort/entry-loop/path-containment logic. `renderPOFolder`/`POFile` gain `safePath` containment (previously unchecked); `renderSupplierFolder`'s path-traversal handling now matches the other three sites (silently resolves under root instead of rejecting with 400) ([#864](https://github.com/Jolls/arx-legacy/issues/864))

## [0.7.19] - 2026-08-06
### Added
- "Receive All" button on the PO detail page's receive form, pre-filling every open line's remaining quantity and submitting in one click alongside the existing "Receive" button ([#879](https://github.com/Jolls/arx-legacy/issues/879))

### Fixed
- Saving a serial/lot_serial test record already linked to a unit now reuses that unit via `record.UnitID` instead of re-deriving it from `serial_number` — previously, editing a unit's serial after linking (#799) and then re-saving the record would silently mint a duplicate unit and orphan the original ([#876](https://github.com/Jolls/arx-legacy/issues/876))
- Seed record 7013's `serial_number` corrected to match its linked unit 8501's serial, removing a self-corrupting seed fixture ([#877](https://github.com/Jolls/arx-legacy/issues/877))

## [0.7.18] - 2026-08-06
### Added
- New "Records" subtab on the part detail page listing every active test record across every test form for that part, sortable/filterable/linkable ([#875](https://github.com/Jolls/arx-legacy/issues/875))
- Lot and unit genealogy trace pages gain a matching test-records table scoped to that lot/unit ([#875](https://github.com/Jolls/arx-legacy/issues/875))

## [0.7.17] - 2026-08-06
### Added
- Test record's read-only view shows the linked build, alongside the existing lot card, without needing to open Edit; removed a dead commented-out block from #677 that this supersedes ([#871](https://github.com/Jolls/arx-legacy/issues/871))

## [0.7.16] - 2026-08-06
### Added
- Lots carry free-text notes (`lot.notes`), editable in full on the lot edit page and shown on the lot detail header, the per-part Lots subtab, the cross-part Lots list, and both genealogy trace tables ([#872](https://github.com/Jolls/arx-legacy/issues/872))
- A test record's read-only view gains a related-lot card beside the record info, showing the linked lot's number, description, vendor lot, and current batch note ([#872](https://github.com/Jolls/arx-legacy/issues/872))
- A test record's edit page can append a line to its linked lot's note, saved with the record in the same transaction. Only the new text is posted and the server concatenates it, stamped with the author's username and date, so two testers appending from long-open record pages both land instead of one clobbering the other ([#872](https://github.com/Jolls/arx-legacy/issues/872))
- Test records carry a record-level note (`form_record.notes`) for remarks covering the whole test session, distinct from the per-step Comment column. It shows on the record view and printed record, freezes when the record is locked/approved, and is deliberately not carried over by Duplicate ([#870](https://github.com/Jolls/arx-legacy/issues/870))

## [0.7.15] - 2026-08-05
### Added
- ArxDev seed data: BOM line 3913 adds part 3012 (`lot`-tracked, not `lot_serial`, with its own BOM) as a further FORM-1001 testable unit, so the whole-lot/batch build-at-test-time qty field has a selectable, buildable fixture to exercise ([#867](https://github.com/Jolls/arx-legacy/issues/867))

### Fixed
- Inline "Build this unit" panel on a test record's edit page hardcoded qty=1 even for whole-lot/batch records (a `lot`/`none`-tracked part's record, which has no single serialized unit under Q8) — those records now get a "Qty to build" input instead of being stuck at 1; serial/lot_serial records are unaffected ([#867](https://github.com/Jolls/arx-legacy/issues/867))

## [0.7.14] - 2026-08-05
### Added
- Test coverage for the local-filesystem browse/serve handlers (`files.go`'s four handlers and the `suppliers.go`/`pos.go` folder+file equivalents), pinning current behavior including drift between the three copies ([#863](https://github.com/Jolls/arx-legacy/issues/863))

### Changed
- Integration tests (`-tags integration`) no longer trust the target database's name — `ARX_TEST_DSN` is now validated by checking for known seed content instead, since a test target may not literally be named "ArxDev". A `TestMain` runs this check once up front so a bad credential/connection fails the whole run immediately instead of every test independently redialing and failing.

## [0.7.13] - 2026-07-29
### Changed
- ArxDev seed data: renamed the "Widget" reference product family to a "Skyrunner Drone" one (part titles, form title, and denormalized record snapshots) so the assembly/sub-assembly/tracking-mode structure reads as a recognizable, concrete product instead of a generic placeholder ([#797](https://github.com/Jolls/arx-legacy/issues/797))

## [0.7.12] - 2026-07-29
### Fixed
- `/settings` was unreachable to fix a misconfigured or unreachable DB connection: auth was only bypassed when no DB was configured at all, and a connected-but-broken connection also left `/login` itself failing, so there was no way back. `/settings` now bypasses login whenever the connection is genuinely unusable (bad server/auth/connectivity), while a plain schema-version mismatch on an otherwise-working connection still requires login as before. An unauthenticated visit in this state can't reconnect using a previously-stored password — reconnecting requires typing it again ([#852](https://github.com/Jolls/arx-legacy/issues/852))

## [0.7.11] - 2026-07-29
### Added
- Part → Units: "Add Unit" and per-unit "Edit" let a user create or fix a serial with no test record involved — for a pre-existing unit that predates Arx's traceability data ([#799](https://github.com/Jolls/arx-legacy/issues/799))

### Changed
- `unit.source` (`test`/`manual`) distinguishes a test-minted unit from a manually back-filled one; the Build tab's "Tested" completeness count now excludes manual units so a back-filled serial doesn't inflate it ([#799](https://github.com/Jolls/arx-legacy/issues/799))

## [0.7.10] - 2026-07-29
### Fixed
- Postgres reference DDL (`SQL/postgres/`) had fallen behind `SQL/`: `users.sql` was missing the `timezone` column from #847, and `app_config.sql` seeded a stale `schema_version` ('6' instead of '8') on both dialects

## [0.7.9] - 2026-07-29
### Added
- Test coverage for `arxlib/folderpick` (context cancellation/timeout paths) ([#822](https://github.com/Jolls/arx-legacy/issues/822))
- Test coverage for `icon.go`'s ICO byte-encoding logic (`appIcon`/`fallbackIcon`/`buildICO`) ([#823](https://github.com/Jolls/arx-legacy/issues/823))
- Correctness assertions (status + rendered content) to `TestIntegration_RouteRoundTrips`, previously profiling-only ([#824](https://github.com/Jolls/arx-legacy/issues/824))
- Template render-data assertions covering one representative page per family (core tab, records, core print, shared standalone), beyond the existing parse-only checks ([#825](https://github.com/Jolls/arx-legacy/issues/825))

## [0.7.8] - 2026-07-29
### Added
- Per-user timezone preference (Settings → My Preferences), used to convert UTC audit timestamps into the user's local calendar day ([#847](https://github.com/Jolls/arx-legacy/issues/847))

### Fixed
- Form-definition history bucketed audit timestamps by UTC calendar day, so edits made in the evening local time were attributed to the next day and the pre-change snapshot silently fell back to current values; timestamps are now bucketed in each user's timezone ([#847](https://github.com/Jolls/arx-legacy/issues/847))

## [0.7.7] - 2026-07-28
### Added
- Test coverage for `pdfthumb.go`'s PDF render/pool/PNG-encode path (`renderPDFFirstPage`/`getPdfiumPool`/`encodePNG`) ([#818](https://github.com/Jolls/arx-legacy/issues/818))
- Test coverage for `categories.go`'s `SettingsCategoriesSave` handler ([#820](https://github.com/Jolls/arx-legacy/issues/820))

## [0.7.6] - 2026-07-28
### Added
- Integration test coverage for attachment resolve/delete/primary-attachment logic (`resolveAttachmentFileInput`/`deleteAttachmentFileIfUnshared`/`setPrimaryAttachment`) ([#809](https://github.com/Jolls/arx-legacy/issues/809))
- Test coverage for `api.go`'s attachment-paste/thumbnail handlers (`APIPartAttachmentName`/`APIPartPasteAttachment`/`APIPartPasteAttachmentReplace`/`APIPartGenerateThumbnail`/`upsertGeneratedAttachment`/`decodePastedImage`), including the previously-untested paste-result-image write path ([#821](https://github.com/Jolls/arx-legacy/issues/821))
- Integration test coverage for the Reports family beyond the 3 dashboard cards (Spend/OnTime/CycleTime/DataQuality queries, handlers, and CSV exports) ([#815](https://github.com/Jolls/arx-legacy/issues/815))
- Integration test coverage for the `ReportsDashboard` page handler assembly ([#816](https://github.com/Jolls/arx-legacy/issues/816))
- Integration test coverage for Contacts/Suppliers/MfgParts/SupplierPart edit/update/detail handlers ([#817](https://github.com/Jolls/arx-legacy/issues/817))

## [0.7.5] - 2026-07-27
### Added
- Integration test coverage for the record lock/approve state machine (`LockRecord`/`ApproveRecord`/`UnlockRecord`/`BulkLockRecords`) and the completion-audit snapshot chain it drives ([#806](https://github.com/Jolls/arx-legacy/issues/806))
- Integration test coverage for form definition CRUD + history (`SaveFormDef`/`EditFormDef`/`ArchiveStep`/`FormDefHistory`), including regression tests that archiving/editing a form def never alters an already-locked record's frozen snapshot ([#813](https://github.com/Jolls/arx-legacy/issues/813))
- Integration test coverage for lot handlers and manual stock adjustment (`PartLots`/`PartLotTrace`/`LotEdit`/`LotUpdate`/`AllLots`/`PartStockAdjust`) ([#808](https://github.com/Jolls/arx-legacy/issues/808))
- Integration test coverage for unit read/trace handlers (`PartUnits`/`PartUnitTrace`) ([#814](https://github.com/Jolls/arx-legacy/issues/814))

## [0.7.4] - 2026-07-27
### Added
- Part detail dashboard now shows Lots/Units cards (total count + 5 most recent) for lot- and serial-tracked parts ([#798](https://github.com/Jolls/arx-legacy/issues/798))

## [0.7.3] - 2026-07-27
### Fixed
- Editing a part attachment to import a replacement PDF appeared not to reimport the file — the attachment's `LOCAL:` URL stays the same on replace, and the browser could serve the old PDF from cache without revalidating; doc-control file routes now send `Cache-Control: no-cache` ([#839](https://github.com/Jolls/arx-legacy/issues/839))
- Regenerating a part's PDF thumbnail/preview images left a `(2)`-suffixed file behind instead of replacing the original in place, since the write raced the not-yet-deleted original under the same name; the generated images now overwrite the existing file directly when the name is unchanged ([#839](https://github.com/Jolls/arx-legacy/issues/839))

## [0.7.2] - 2026-07-27
### Fixed
- The native Browse file/folder picker (part attachments, Settings) could open behind other windows — its owner form was never realized before `ShowDialog`, so `TopMost` wasn't reliably applied; the owner is now shown (invisibly, zero-opacity) before the dialog opens

## [0.7.1] - 2026-07-27
### Fixed
- PDF attachment thumbnails failed to render with `pdfium instance: could not instantiate webassembly module: GetFileType /dev/stdout: The handle is invalid` — go-pdfium's wasm module defaulted its WASI stdout/stderr to `os.Stdout`/`os.Stderr`, which are invalid handles under Arx's `-H windowsgui` build; now explicitly discarded ([#837](https://github.com/Jolls/arx-legacy/issues/837))

## [0.7.0] - 2026-07-27
### Added
- Traceability data model v0.7 (epic [#736](https://github.com/Jolls/arx-legacy/issues/736)): Part → Lot → Unit three-tier identity is complete and verified end-to-end against ArxProd. Parts carry a `none | lot | serial | lot_serial` tracking mode; serialized units are real rows with provenance (lot/build), a unified `genealogy` edge table covers both lot and unit endpoints, and a build/lot/unit traceability view (including a per-serial "birth certificate") and embedded build-at-test-time UX ship with it.

## [0.6.29] - 2026-07-25
### Added
- Postgres port of `SQL/seed_test_data.sql` and `SQL/seed_company_logo.sql` (`SQL/postgres/`) — the synthetic ArxDev reference dataset now has a Postgres-native equivalent ([#829](https://github.com/Jolls/arx-legacy/issues/829))
- `Dialect.BoolFromCondition` and `Dialect.RewriteNamedParams` helpers, closing the remaining SQL Server-only boolean-idiom and named-parameter gaps in `arx_go`'s BOM cost rollup and named-query execution paths ahead of Postgres integration ([#831](https://github.com/Jolls/arx-legacy/issues/831), [#830](https://github.com/Jolls/arx-legacy/issues/830))
- Postgres translation of the 9 seeded `named_queries` rows ([#830](https://github.com/Jolls/arx-legacy/issues/830))
### Fixed
- `named_query.go`'s `execQuery` built driver args by iterating a Go map in random order — harmless on SQL Server but silently broken on Postgres (positional binding, no `@name` placeholder syntax); args are now built deterministically from the params map ([#830](https://github.com/Jolls/arx-legacy/issues/830))
- `SQL/postgres/users.sql` was missing the `is_admin` column present in `SQL/users.sql` since #750 ([#829](https://github.com/Jolls/arx-legacy/issues/829))

## [0.6.28] - 2026-07-24
### Added
- Integration test coverage for `rollupCost`/`PartRollupCost` (legacy BOM cost rollup): nested/flat rollup, memoization, cycle detection, and the handler's write-back transaction ([#804](https://github.com/Jolls/arx-legacy/issues/804))
- Test coverage for `SettingsSave`'s DB connection/secrets swap: connect success/failure, password precedence, field clear-vs-preserve semantics, and the test-mode-swap forced relogin ([#805](https://github.com/Jolls/arx-legacy/issues/805))
- End-to-end test coverage for `config.Load`'s `.env` → env vars → `local.json` precedence chain ([#810](https://github.com/Jolls/arx-legacy/issues/810))
- Test coverage for `migrateLegacy` (pre-#422 two-app config merge) ([#819](https://github.com/Jolls/arx-legacy/issues/819))
### Changed
- Extracted `connectDB`/`selectConnectPassword` seams from `SettingsSave` to make the connect-failure path and password precedence unit-testable without a real DB dial (part of #805)

## [0.6.27] - 2026-07-24
### Added
- Integration/unit test coverage for auth middleware composition, login lockout, and idle-timeout — `buildRouter`'s real route table is now walked and asserted to require auth on every non-public route ([#802](https://github.com/Jolls/arx-legacy/issues/802))
- Integration test coverage for named-query execution (`runNamedQuery`/`execQuery`), including a regression test reproducing the stale-`spec_nom`-param-rename production incident ([#807](https://github.com/Jolls/arx-legacy/issues/807))
- Integration test coverage for `POReceive`/`POStatusTransition`/`POApprovalAction` end-to-end (partial/full receiving, lot creation, status transitions, approval workflow) ([#803](https://github.com/Jolls/arx-legacy/issues/803))
- Integration test coverage for the RFQ award/convert flow (`RFQNew`/`RFQAddSupplier`/`RFQCompare`/`RFQCompareSave`/`RFQConvert`) ([#812](https://github.com/Jolls/arx-legacy/issues/812))

## [0.6.26] - 2026-07-24
### Fixed
- BOM view's lazily-expanded sub-assembly rows linked to `/part/undefined` and showed a blank quantity — the JS row builder read stale field names (`PLPartID`/`PLQty`) that don't match the API's `ComponentPartID`/`Qty` ([#795](https://github.com/Jolls/arx-legacy/issues/795))
### Changed
- Dropped unnecessary single-letter table aliases (`p.`, `f.`) from the `bom_pn_by_item`, `pn_primary_attachment`, and `form_primary_attachment` named queries ([#794](https://github.com/Jolls/arx-legacy/issues/794))
- Documented an orphan-check requirement for future FK-promotion migrations, after `migrate_742` failed on ArxProd due to pre-mating orphan rows ArxDev's seed never surfaced ([#775](https://github.com/Jolls/arx-legacy/issues/775))

## [0.6.25] - 2026-07-22
### Added
- Serialized-unit create/render logic (traceability epic [#736](https://github.com/Jolls/arx-legacy/issues/736), slice 8): parts now carry a `none | lot | serial | lot_serial` tracking mode (replacing the lot-only checkbox); testing a serial/lot_serial part mints a `unit` row with provenance from the linked lot/build, retests reuse the same unit, unit-level records carry `unit_id` and read lot/build through the unit, and a build's history shows a "Tested N / qty" completeness column ([#745](https://github.com/Jolls/arx-legacy/issues/745))
- Build/lot/unit traceability view (slice 9): a read-only Units subtab and a per-serial genealogy "birth certificate" that walks the unified lot+unit `genealogy` edge table (seeded from the unit and its lot) to show a unit's as-built components; the existing lot trace now renders unit endpoints too ([#746](https://github.com/Jolls/arx-legacy/issues/746))
- Embedded build-at-test-time UX (slice 10): the "Build this unit" affordance on a test record now expands an inline BOM/lot panel that builds one unit and links it to the record in one transactional save, instead of navigating to the Build tab and back ([#747](https://github.com/Jolls/arx-legacy/issues/747))
### Fixed
- Settings' folder/file Browse… dialogs opened without an owner window, so they could appear behind Arx.exe with no taskbar entry and hang indefinitely waiting for a click nobody could make; the PowerShell picker now uses a topmost invisible owner form so the dialog always comes to the foreground
- The `max_subbatch_result` named query's `spec_nom` usage sites still passed `@test_id` after the [#769](https://github.com/Jolls/arx-legacy/issues/769) column rename to `@form_row_id`, failing at runtime with "Must declare the scalar variable '@form_row_id'"; a migration rewrites the stored `spec_nom` text in `form_row` and `result`

## [0.6.24] - 2026-07-19
### Security
- `GET /settings` now gated behind `RequireAuthOnceConnected` (same pattern as the POST sibling from [#748](https://github.com/Jolls/arx-legacy/issues/748)) so an unauthenticated caller on a connected instance can no longer load the settings form pre-filled with `db_server`, `db_user`, and the configured filesystem roots ([#781](https://github.com/Jolls/arx-legacy/issues/781))

## [0.6.23] - 2026-07-19
### Security
- Security-hardening batch (epic [#719](https://github.com/Jolls/arx-legacy/issues/719)): the `SettingsSave` DB swap now stores an immutable `{db, dialect}` snapshot through an `atomic.Pointer` so a concurrent request can no longer read a torn `h.db`/`h.dialect` pair or use a handle mid-close (the wider `cfg`/`companyLogo`/`partCategories`/`schemaMismatch` mutation race is deferred as a follow-up); the native folder/file browse endpoints (`/api/browse-folder`, `/api/browse-file`) are gated behind `RequireAuthOnceConnected` so an unauthenticated caller on a connected instance can't spawn local dialogs; CSRF verification uses a constant-time compare and the token is rotated on login/logout; a 7-day session idle timeout logs out abandoned sessions independent of the cookie's absolute lifetime; failed logins are throttled per username (10 fails → 1-minute cooldown, counter resets after the window, map bounded against unbounded growth); and the Postgres DSN now forces `sslmode=require` instead of `prefer` so a plaintext fallback can never be silently used ([#757](https://github.com/Jolls/arx-legacy/issues/757))
### Fixed
- Stopped discarding write errors and silently truncating scan loops across the PO and records handlers (M8–M10, epic [#719](https://github.com/Jolls/arx-legacy/issues/719)): `execContext`/`tx.ExecContext` calls whose returned error was ignored now surface a 500 instead of redirecting as if the write succeeded, `for rows.Next()` loops that swallowed a `Scan` error via `continue` now stop and report, and every result set gets a post-loop `rows.Err()` check so a mid-stream driver error is no longer mistaken for a clean end of rows ([#756](https://github.com/Jolls/arx-legacy/issues/756))
- Reporting/named-query correctness fixes (M26–M28, epic [#719](https://github.com/Jolls/arx-legacy/issues/719)): failure-mode reports (`records_failure_modes.go` and the dashboard top-failure-modes tile) labeled each `form_row_id` group with `MAX(res.parameter)` — the alphabetically-largest parameter name ever recorded, not the current one — now replaced with the latest definition via a portable `TOP 1`/`LIMIT 1` correlated subquery; spend-by-part grouped on `part_number_snapshot` so one part split across rows when its snapshot text drifted, now grouped by `part_id` with the snapshot as fallback; and a named query returning three or more columns silently returned nothing (the scan expected exactly one or two), now scans all columns and uses the first two ([#780](https://github.com/Jolls/arx-legacy/issues/780))
### Added
- Test coverage for the auth/user-admin surface and standalone templates (epic [#719](https://github.com/Jolls/arx-legacy/issues/719)): unit tests for the `db == nil` guard, `requireAdmin`'s 403 gate, `Logout`, and `validResultType`; integration tests (live ArxDev) for `LoginPost` success/failure branches and all six `SettingsUsers*` handlers including the self-deactivate/self-remove-admin guards; and a parse test for the `templates/shared` standalone pages that had zero parse coverage ([#758](https://github.com/Jolls/arx-legacy/issues/758))
## [0.6.22] - 2026-07-18
### Fixed
- Settings → Backup now includes `inventory_transaction`, `build`, `lot`, `genealogy`, `purchase_order_history`, and `record_event_results` (H5, epic [#719](https://github.com/Jolls/arx-legacy/issues/719)), which were previously silently omitted from a backup users trust to be complete. Also fixed `LinksTable()` returning the renamed-away `"LNK"` (dropped from the backup's table list entirely since the fixed string now duplicates the existing `SupplierPartTable()` entry) ([#754](https://github.com/Jolls/arx-legacy/issues/754))
## [0.6.21] - 2026-07-18
### Fixed
- Postgres-readiness batch (epic [#719](https://github.com/Jolls/arx-legacy/issues/719)): ported the lot/build/inventory schema to `SQL/postgres/*` (missing `inventory_transaction.build_id` + FK, `lot.lot_description`, and a `README.md` run-order bug that listed `form_record` before `unit` despite depending on it) and routed the remaining SQL-Server-only outlier SQL through the `arxlib/db` dialect seam: `POAddSuggestions`'s `IF NOT EXISTS...INSERT` rewritten as a portable `INSERT...SELECT...WHERE NOT EXISTS`, `RFQCompareSave`'s `UPDATE...FROM...OUTER APPLY` rewritten as a portable correlated subquery, inline `BIT` literals in `RFQConvert`/`CreateRecord`/`DuplicateRecord`/`CreateForm`/`CreateDuplicate` replaced with `dialect.BoolLiteral`, and `copyFormSteps` switched from a raw `*sql.Tx` (bypassing `dialect.Rewrite`/DEBUG logging, and reading its source outside the transaction it was handed) to the `*txLogger` wrapper via `h.beginTx` (H4, M1-M5, [#753](https://github.com/Jolls/arx-legacy/issues/753), [#755](https://github.com/Jolls/arx-legacy/issues/755))
## [0.6.20] - 2026-07-18
### Security
- Scoped PO-line and BOM row edits/deletes to their parent record (H2+H3, epic [#719](https://github.com/Jolls/arx-legacy/issues/719)). `POUpdate`'s delete/update loops and `PartBOMSave`'s delete/update loops took the row id straight from the submitted form with no `AND po_id=`/`AND parent_part_id=` guard, so a user editing PO A or part X's BOM could overwrite or delete a row belonging to PO B or part Y by crafting the form/id, silently drifting the other record's `total_cost`/BOM. Both loops now scope by the already-resolved parent id, matching the existing `MfgPartDelete`/`PriceDeactivate` guard pattern ([#752](https://github.com/Jolls/arx-legacy/issues/752))

## [0.6.19] - 2026-07-18
### Fixed
- Unified the leaf-cost rule between Roll Up Cost and the BOM tab/CSV export, and stopped storing blank preferred-price form fields as `0` instead of `NULL` (H1, epic [#719](https://github.com/Jolls/arx-legacy/issues/719)). Roll Up Cost used a looser rule (`preferredPrice.Valid` alone) than `bomLeafCost`'s `Valid && > 0` check, so a leaf whose preferred price was stored as `0.00` rolled up as `$0` while the BOM tab/CSV fell back to `current_cost` for the same leaf, silently understating assembly cost. `rollupCost` now calls the shared `bomLeafCost` helper, and `PriceCreate`/`PriceUpdate` now use `nullableFloat` so a blank price/pack-size field stores `NULL` rather than `0` ([#760](https://github.com/Jolls/arx-legacy/issues/760))

## [0.6.17] - 2026-07-18
### Security
- Gated the five user-admin endpoints and the Settings → Users management section behind a new `users.is_admin` flag (C3, epic [#719](https://github.com/Jolls/arx-legacy/issues/719)). They were protected only by `RequireAuth`, so any logged-in user could self-grant `can_approve_po`/`can_approve_records`, reset any user's password with no old-password check, or deactivate other accounts — a privilege-escalation hole with no admin/role concept in `users`. Added `is_admin BIT` (bootstrap first-run user is created as admin; the guarded migration `SQL/migrations/migrate_750_users_is_admin.sql` backfills existing active users so nobody is locked out), a `requireAdmin` gate on all five handlers plus the new admin-only `POST /settings/users/{id}/toggle-admin` (which can't strip your own admin rights), and hid the Users tab/panel from non-admins ([#750](https://github.com/Jolls/arx-legacy/issues/750))
### Fixed
- Record-history diff now flags a step's `specification`/`spec_units`/`parameter` as changed between Complete-event snapshots, not just `result`/`comment`/`pass_fail`. Resyncing an unlocked record pulls those fields from the live form definition, so a complete → unlock → resync → complete cycle could shift a step's acceptance criteria while the history view silently reported it as "unchanged" (H7, epic [#719](https://github.com/Jolls/arx-legacy/issues/719), [#779](https://github.com/Jolls/arx-legacy/issues/779))

## [0.6.15] - 2026-07-18
### Security
- Gated the main `POST /settings` save behind login once a database is connected (C1, epic [#719](https://github.com/Jolls/arx-legacy/issues/719)). The route stayed in the always-accessible block for first-run setup, so with a DB already connected an unauthenticated caller could submit a blank password with an attacker-controlled `db_server`; the handler fell back to the stored password (`firstNonEmpty(pw, cfg.DBPassword)`) and dialed the attacker's server, exfiltrating it. A new `RequireAuthOnceConnected` middleware lets `POST /settings` through only while `h.db == nil` (first-run) and requires a logged-in user otherwise; it intentionally skips the schema-mismatch redirect so an admin can still re-point a mis-connected DB ([#748](https://github.com/Jolls/arx-legacy/issues/748))

## [0.6.14] - 2026-07-18
### Added
- Formalized three previously-inferred value sets as `VARCHAR`+`CHECK` "enum" columns (traceability epic slice 7): `lot.source` (`purchase|build|adjust`, nullable — no neutral resting source, backfilled by inference from `po_line_id`/owning build), `form.form_type` (`inspection|test|calibration|checklist|batch record`, `NOT NULL DEFAULT 'test'` — the kind of quality document, orthogonal to `record_types`; `batch record` is a `form_type` value not a `record_types` token, Q10), and `form_row.granularity` (`lot|unit`, `NOT NULL DEFAULT 'unit'` — per-unit vs per-lot check). Also promoted `form.part_number_id` from a bare logical reference to a real FK (`FK_form_part`, §4.4). Additive and inert until a later slice reads these columns, so `ExpectedSchemaVersion` is deliberately unchanged; ships DDL for both SQL Server and Postgres, the guarded migration `SQL/migrations/migrate_744_enum_formalization.sql`, seed fixture backfill, and schema docs ([#744](https://github.com/Jolls/arx-legacy/issues/744))

## [0.6.13] - 2026-07-18
### Added
- Added `part.tracking_mode` (traceability epic slice 6): a `VARCHAR(10)` + `CK_part_number_tracking_mode` CHECK restricting it to `none|lot|serial|lot_serial`, backfilled from `is_lot_tracked` (`0`→`none`, `1`→`lot`). Additive and inert — `is_lot_tracked` stays and keeps driving reads; the read-swap happens in a later slice. Ships DDL for both SQL Server and Postgres, the guarded migration `SQL/migrations/migrate_743_part_tracking_mode.sql`, seed fixture backfill, and schema docs ([#743](https://github.com/Jolls/arx-legacy/issues/743))

## [0.6.12] - 2026-07-18
### Added
- Added the nullable `form_record.unit_id` FK (traceability epic slice 5) — the link from a quality record to the single serialized `unit` it tests (Q8): set on a unit-testing/retest record, NULL for whole-lot/batch records (no form_record↔unit m2m, so a plain FK, no join table). Also promoted `form_record.part_id` from a bare logical reference to a real FK (`FK_form_record_part`, §4.4). Additive and inert until a later slice wires create/render logic, so `ExpectedSchemaVersion` is deliberately unchanged; ships DDL for both SQL Server and Postgres (also closing pre-existing Postgres drift where `form_record` was missing `lot_id`/`build_id`), the guarded migration `SQL/migrations/migrate_742_form_record_unit_fk.sql`, seed fixtures wiring three records to units, and schema docs. The Q8 FK-consistency invariant (read lot/build through the unit when `unit_id` is set) is documented as an app-layer rule for the behavior slice ([#742](https://github.com/Jolls/arx-legacy/issues/742))

## [0.6.11] - 2026-07-18
### Security
- Gated the Settings → Configuration tab (attachment categories, categories, part numbering, company logo) behind login. Its five save routes were registered outside the `RequireAuth` group, so anyone who could reach the HTTP port could mutate shop-wide `app_config` without a session; they now sit inside the authenticated group and the Configuration tab link/panel is shown only when a user is logged in, matching the Named Queries/Users/Preferences tabs ([#771](https://github.com/Jolls/arx-legacy/issues/771))

## [0.6.10] - 2026-07-18
### Changed
- Widened the lot-genealogy edge table into a single provenance table for both lots and serialized units (traceability epic slice 4): renamed `lot_genealogy` → `genealogy`, added nullable `parent_unit_id` / `child_unit_id` FKs to `unit`, relaxed the lot columns to nullable, and added the `CK_gen_one_parent` / `CK_gen_one_child` CHECKs enforcing exactly one parent FK and one child FK per edge (so an edge is lot→lot, lot→unit, unit→lot, or unit→unit). Additive for data — existing lot→lot rows stay valid (unit columns NULL); no code writes unit endpoints until a later slice. Renamed the `Config.LotGenealogyTable()` helper to `GenealogyTable()`, ships DDL for both SQL Server and Postgres, the guarded migration `SQL/migrations/migrate_741_genealogy_table.sql`, updated seed fixtures, and schema docs. Bumped `ExpectedSchemaVersion` to `8` (the table rename is not backward-compatible) ([#741](https://github.com/Jolls/arx-legacy/issues/741))

## [0.6.9] - 2026-07-18
### Added
- Added the `unit` table — the Tier-3 serialized-instance (keystone) of the traceability data model: a serial number becomes a real row with FKs (`part_id`, nullable `lot_id`, nullable `build_id`, `serial_number` unique per part) rather than a parsed string. A `CK_unit_provenance` CHECK enforces every unit traces to at least a lot or a build. Additive and inert until a later slice wires create/render logic, so `ExpectedSchemaVersion` is deliberately unchanged; ships DDL for both SQL Server and Postgres, the guarded migration `SQL/migrations/migrate_740_unit_table.sql`, seed fixtures, and schema docs. Also renamed the stale `Config.UnitTable()` helper (which returned `"uom"`) to `UomTable()`, freeing `UnitTable()` for the new table ([#740](https://github.com/Jolls/arx-legacy/issues/740))

## [0.6.8] - 2026-07-18
### Changed
- Completed the traceability-epic slice-1 rename wave with the pure column renames the slice bullets never carved: `result.record_id` → `form_record_id`, `record_events.test_record_id` → `form_record_id`, `form_record.serial_number_pn` / `serial_number_pn_desc` → `subject_part_number` / `subject_pn_description`, and `form_record.part_number_id` → `part_id` (the form's own `form.part_number_id` deliberately unchanged). Pure renames, no behavior change, across DDL (both SQL Server and Postgres), Go, seed, and schema docs; the stored `max_subbatch_result` named query and its `@test_id` param (→ `@form_row_id`) are rewritten in lockstep. Bumped `ExpectedSchemaVersion` to `7`; ships with the guarded rename migration `SQL/migrations/migrate_769_traceability_renames.sql`, which gates the rollout via the schema banner ([#769](https://github.com/Jolls/arx-legacy/issues/769), closes [#717](https://github.com/Jolls/arx-legacy/issues/717))

## [0.6.7] - 2026-07-17
### Changed
- Renamed the unit-of-measure reference table `unit` → `uom` (and `part.unit_id` / `supplier_part.unit_id` → `uom_id`), freeing the `unit` name for the Tier-3 serialized-instance table in a later traceability-epic slice. Pure rename, no behavior change; ships with migration `SQL/migrations/migrate_rename_uom.sql` and bumps `schema_version` 5 → 6 ([#739](https://github.com/Jolls/arx-legacy/issues/739), absorbs [#712](https://github.com/Jolls/arx-legacy/issues/712))

## [0.6.6] - 2026-07-17
### Changed
- Cleaned up leftover PM/TR (Parts Master/Test Records) naming from the pre-merge separate-app era: dropped unused `TestRecordsURL`/`PartsMasterURL` config fields and `TR_URL`/`PM_URL` env vars (dead data, not referenced in any template), renamed `renderTR`/`renderPrintTR`/`trTemplateFuncs` to `renderRecords`/`renderPrintRecords`/`recordsTemplateFuncs`, `pmTemplateFuncs` to `coreTemplateFuncs`, and fixed CLAUDE.md's stale `templates/pm/`+`templates/tr/` description to match the actual unified `templates/` tree ([#764](https://github.com/Jolls/arx-legacy/issues/764))

## [0.6.5] - 2026-07-17
### Fixed
- Schema-version mismatch now blocks app routes (redirecting to `/login`) instead of only showing a banner while every page kept querying the DB, since rename migrations bump `schema_version` last, leaving a window where renamed/dropped columns could throw raw DB errors on live pages ([#720](https://github.com/Jolls/arx-legacy/issues/720))

## [0.6.4] - 2026-07-17
### Changed
- Renamed the test-record table family for the traceability data model epic (slice 1, pure rename, no behavior change): `test_record`→`form_record`, `test_result`→`result`, `test_definition`→`form_row` (`test_definition_history`→`form_row_history`, column `test_id`→`form_row_id`), across DDL (both SQL Server and Postgres), Go, seed, and schema docs. Bumped `ExpectedSchemaVersion` to `5`; a human-run guarded rename migration (`SQL/migrations/migrate_rename_test_record_family.sql`) recreates the definition-history trigger against the new names, rewrites the two stored `named_queries` that referenced the old table/column names, and gates the rollout via the schema banner ([#738](https://github.com/Jolls/arx-legacy/issues/738))
### Fixed
- Reconciled the reference/seed `named_queries` set (`SQL/named_queries.sql`, `SQL/seed_test_data.sql`) with production, which had drifted: `fil_category_for_pn` now selects the attachment `comment` (was incorrectly `category`, from an un-applied migration that no longer exists), `recent_serial_numbers_for_form` is `multi`, and `pos_for_pn`/`vendor_pns_for_pn` match the production query text ([#738](https://github.com/Jolls/arx-legacy/issues/738))

## [0.6.3] - 2026-07-17
### Changed
- Expanded `SQL/seed_test_data.sql` into a richer PRE-state migration testbed for the traceability data model epic: a manually-adjusted lot with no `po_line_id`/owning build (the third `lot.source` origin), and a full receipt→incoming-inspection→build→build→final-test chain (new lot-tracked assembly 3013) with a two-level, branching lot genealogy tree, so later epic slices can dry-run their migrations against real rows ([#737](https://github.com/Jolls/arx-legacy/issues/737))

## [0.6.2] - 2026-07-17
### Fixed
- Folder-root settings (`DOC_CONTROL_ROOT`, `PO_FOLDER_ROOT`, `SUPPLIER_FILES_ROOT`, `IMAGE_ROOT`) under a user's profile directory (e.g. OneDrive) are now stored with a `%USERPROFILE%` token instead of a hardcoded path, so a shared/OneDrive `Arx.exe`'s `config/local.json` resolves correctly for every user instead of only the one who last saved Settings ([#731](https://github.com/Jolls/arx-legacy/issues/731))

## [0.6.1] - 2026-07-17
### Security
- Moved the DB passwords and session-signing secret out of the shared, exe-adjacent `config/local.json` into a per-user store (`%APPDATA%\Arx\local.json`; `~/.config/arx/local.json` on Linux). A shared/OneDrive `Arx.exe` no longer exposes one user's plaintext DB password to everyone with folder access or lets any user forge another's session cookie via a shared signing key. First run after upgrade migrates existing secrets into the per-user file and scrubs them from the shared file ([#732](https://github.com/Jolls/arx-legacy/issues/732))

## [0.6.0] - 2026-07-16
### Changed
- Bumped `ExpectedSchemaVersion` to `4` for the non-backwards-compatible schema changes below (column drops, the `named_queries` rename, and the `release_status` CHECK); a mismatched binary/DB now shows the schema banner until `SQL/migrations/migrate_schema_v4.sql` is run last after the four v4 migrations ([#540](https://github.com/Jolls/arx-legacy/issues/540))
- Renamed the `named_queries.active` column to `is_active` for naming consistency with every other table; updated the Go queries and reference DDL, with a human-run rename migration (`SQL/migrations/migrate_rename_named_queries_active.sql`) ([#573](https://github.com/Jolls/arx-legacy/issues/573), [#540](https://github.com/Jolls/arx-legacy/issues/540))
- Added a `CK_part_number_release_status` CHECK constraint restricting `part.release_status` to `U`/`A`/`D` at the DB level, with a human-run migration (`SQL/migrations/migrate_release_status_check.sql`) ([#542](https://github.com/Jolls/arx-legacy/issues/542), [#540](https://github.com/Jolls/arx-legacy/issues/540))
### Removed
- Dropped the unused `part.has_bom` column (BOM presence is computed on demand via `EXISTS(bom)` since #555), with a human-run migration (`SQL/migrations/migrate_drop_has_bom.sql`) ([#540](https://github.com/Jolls/arx-legacy/issues/540))
- Dropped the unused `contact.user_account_link` column (the User Account field was removed from the contact form/detail in #534) and its remaining read-only Go references, with a human-run migration (`SQL/migrations/migrate_drop_contact_user_account_link.sql`) ([#534](https://github.com/Jolls/arx-legacy/issues/534), [#540](https://github.com/Jolls/arx-legacy/issues/540))
- Hid the test-record lot/build linkage UI (lot/build pickers on the record editor, lot/build display rows on the record view) — the feature isn't finished for 0.6.0; the `lot_id`/`build_id` columns and data are untouched, and the completion gate requiring a lot on lot-tracked records is disabled since there's no picker to satisfy it. Deferred to v0.7.0's Lot & Serial epic ([#677](https://github.com/Jolls/arx-legacy/issues/677), [#687](https://github.com/Jolls/arx-legacy/issues/687))

## [0.5.131] - 2026-07-16
### Added
- Cross-part "All Lots" list at `/lots` for browsing lots without drilling into a part first, styled like the Parts table with sortable headers (Lot Number, Vendor Lot, Lot Description, Part Number, Part Description, Created, Status) ([#701](https://github.com/Jolls/arx-legacy/issues/701))
- Edit form for a lot's Description and Vendor Lot, reachable from the lot's trace page ([#701](https://github.com/Jolls/arx-legacy/issues/701))

## [0.5.130] - 2026-07-15
### Changed
- Reformatted CHANGELOG.md to follow [Keep a Changelog](https://keepachangelog.com/en/1.1.0/): added an `[Unreleased]` section, grouped every version's entries under `Added`/`Changed`/`Fixed`/`Removed`/`Security` subheadings, and dropped the per-version author suffix; updated CLAUDE.md's changelog instructions to match ([#699](https://github.com/Jolls/arx-legacy/issues/699))

## [0.5.129] - 2026-07-15
### Changed
- Renamed the `TestForm` and `TestRecord` Go struct fields (and the records-domain `BOMPart`/`formPN`/records-list view structs) to match their renamed snake_case DB columns (`PNID`→`PartNumberID`, `Locked`→`IsLocked`, `Approved`→`IsApproved`, `Active`→`IsActive`); no behavior change ([#693](https://github.com/Jolls/arx-legacy/issues/693))

## [0.5.128] - 2026-07-14
### Changed
- Renamed the `Contact` Go struct fields (and the `Supplier` contact join plus the `ContactSummary`/`siblingContact` view structs) from `CN`-prefixed names to match the renamed snake_case `contact` DB columns (`CNName`→`DisplayName`, `CNID`→`ID`, `CNDateModified`→`UpdatedAt`, etc.); no behavior change ([#693](https://github.com/Jolls/arx-legacy/issues/693))

## [0.5.127] - 2026-07-14
### Changed
- Renamed the `PurchaseOrderLine` Go struct fields (`POLQty`→`Qty`, `POLID`→`ID`, etc.) to match their renamed snake_case `po_line` DB columns; no behavior change ([#693](https://github.com/Jolls/arx-legacy/issues/693))

## [0.5.126] - 2026-07-14
### Changed
- Renamed the `Part`, `Attachment`, and `BOMItem` Go struct fields (and the `SupplierPart` part join) to match their renamed snake_case DB columns; no behavior change ([#693](https://github.com/Jolls/arx-legacy/issues/693))

## [0.5.125] - 2026-07-13
### Fixed
- Fixed auto-issued lot numbers colliding across multiple lot-tracked lines/partial receipts on the same PO by defaulting `lot_number` to the lot's own id instead of the PO number/build reference; added a `lot_description` column that instead carries that human-readable provenance ("PO 5003" / "Build #8202" / "Manual entry"), shown on the Lots subtab and lot detail ([#687](https://github.com/Jolls/arx-legacy/issues/687))
- Fixed the Lots subtab not appearing on a lot-tracked part's main Details page until another subtab was visited first (`PartDetail` wasn't loading `is_lot_tracked`) ([#687](https://github.com/Jolls/arx-legacy/issues/687))
### Changed
- A test record for a lot-tracked part can no longer be marked Complete without a lot selected ([#687](https://github.com/Jolls/arx-legacy/issues/687))

## [0.5.124] - 2026-07-13
### Added
- Added a tooltip to test record rows backed by a named query, showing the query's description on hover ([#688](https://github.com/Jolls/arx-legacy/issues/688))

## [0.5.123] - 2026-07-13
### Added
- Linked test records to the lot/build that produced the tested unit: the record editor now has Lot and Build fields (saved with the record's normal Save) for picking the unit's lot (on lot-controlled parts) and/or the build that made it, plus a "Build this unit" button that jumps to the Build form and links the resulting build and its output lot back to the record on return — auto-restoring your in-progress results when you come back — so a serial number traces through to the component lots it consumed even when the assembly itself isn't lot-controlled; the inventory ledger now also stamps each build's issue/receipt rows with the build id ([#677](https://github.com/Jolls/arx-legacy/issues/677))

## [0.5.122] - 2026-07-13
### Added
- Added a read-only Lot column to the part Transactions tab; adjusting a lot-controlled part now requires attributing the movement to an existing lot or a newly created one, matching the lot requirement builds already enforce on component consumption ([#682](https://github.com/Jolls/arx-legacy/issues/682))

## [0.5.121] - 2026-07-12
### Added
- Added lot/batch control: a new "Batch / lot controlled" flag on parts makes goods receipt create a lot record (defaulting the lot number to the PO number, with an optional vendor lot number per line), and makes a build of a lot-controlled assembly create an output lot and record its genealogy — one edge per lot-controlled component consumed, picked from that component's active lots on the Build form — so an output lot can be traced back through its component lots to the raw vendor lots ([#676](https://github.com/Jolls/arx-legacy/issues/676))
- Added a Lots subtab on lot-controlled parts: it lists the part's lots (lot #, vendor lot, source PO/build, created, status) and, per lot, traces its genealogy both directions — ancestors down to the raw vendor lots it came from, and the downstream assemblies it was consumed into ([#676](https://github.com/Jolls/arx-legacy/issues/676))
### Changed
- Reworked the Build subtab to show the consumed BOM components up front with quantity per assembly, live required quantity, and current on-hand (shortages highlighted inline), replacing the previous after-the-fact shortage notice; the lot picker now shows for any lot-controlled component being consumed, regardless of whether the assembly being built is itself lot-controlled ([#676](https://github.com/Jolls/arx-legacy/issues/676))
- Made the inventory ledger lot-aware: each stock movement records the lot it touched (inventory_transaction.lot_id) — the lot created on a receipt, the component lot consumed by a build, and the output lot produced — so a consumed component lot is captured even when the built assembly isn't lot-controlled ([#676](https://github.com/Jolls/arx-legacy/issues/676))

## [0.5.120] - 2026-07-12
### Fixed
- Fixed the Sent, Labor, and Part badges shifting to the accent color theme (e.g. unreadable white-on-teal) by giving them fixed colors instead of the theme-linked bg-primary variant, and fixed the /pos table's client-side JS having its own separate (and now out-of-sync) copy of the same badge markup

## [0.5.119] - 2026-07-12
### Added
- Added a generic Build flow on assemblies: a Build subtab consumes the part's BOM components (an inventory issue per line) and produces the output part (a receipt) in one transaction, keeping stock on hand in sync on both sides, with a non-blocking notice when a consumed component (e.g. an unbuilt sub-assembly) drops below zero on hand; no lot control yet ([#675](https://github.com/Jolls/arx-legacy/issues/675))
### Changed
- Enforced category-tab gating server-side across all part subtabs (BOM, Build, Order History, Transactions, Pricing, Mfg Parts, Suppliers) so a subtab hidden for a part's category can no longer be viewed or posted to via a direct URL; builds additionally skip non-stocked BOM components (e.g. OPS labor) instead of issuing them ([#675](https://github.com/Jolls/arx-legacy/issues/675))

## [0.5.118] - 2026-07-11
### Added
- Gave Test Mode a full second connection profile (server, engine, DB name, username, password) so ArxDev can live on a separate Postgres server while ArxProd stays on SQL Server; blank test fields inherit the prod value, and the fields are editable in Settings' new Test Connection section ([#672](https://github.com/Jolls/arx-legacy/issues/672))

## [0.5.117] - 2026-07-11
### Changed
- Ported the SQL Server triggers to Postgres (denormalized count maintenance and the test_definition audit-history snapshot) and routed the audit user through the Dialect (CONTEXT_INFO on SQL Server, an arx.username session GUC on Postgres); no behavior change on SQL Server ([#670](https://github.com/Jolls/arx-legacy/issues/670))

## [0.5.116] - 2026-07-11
### Added
- Introduced a Dialect abstraction over SQL-Server-specific SQL (pagination, insert-and-get-id, TRY_CAST, DATEFROMPARTS, ISNULL/COALESCE) as groundwork for Postgres/SQLite support; no behavior change on SQL Server ([#625](https://github.com/Jolls/arx-legacy/issues/625))

## [0.5.115] - 2026-07-10
### Added
- Added per-part reorder points: a Reorder Minimum field, below-minimum flags on the parts list and part detail, and a Below Reorder Point card on the Reports dashboard ([#273](https://github.com/Jolls/arx-legacy/issues/273))

## [0.5.114] - 2026-07-10
### Changed
- Moved Test Mode and Debug Mode to Bootstrap toggle switches at the top of the Database Connection section in Settings, and fixed stale Debug Mode label ([#656](https://github.com/Jolls/arx-legacy/issues/656))

## [0.5.113] - 2026-07-10
### Added
- Added Supplier On-Time Delivery, PO Cycle Time, and Attachment/Data Quality Gaps reports to the Reports tab ([#659](https://github.com/Jolls/arx-legacy/issues/659))

## [0.5.112] - 2026-07-10
### Added
- Added Stale WIP Records and POs Pending Approval summary cards to the Reports dashboard ([#658](https://github.com/Jolls/arx-legacy/issues/658))

## [0.5.111] - 2026-07-10
### Added
- Added a Failure Modes report per test form — ranks test steps by failure count, with total tested and failure rate, over a selectable date range ([#245](https://github.com/Jolls/arx-legacy/issues/245))
- Added Top Failing Steps and Lowest Yield Forms summary cards to the Reports dashboard ([#245](https://github.com/Jolls/arx-legacy/issues/245), [#244](https://github.com/Jolls/arx-legacy/issues/244))

## [0.5.110] - 2026-07-10
### Added
- Added a Yield Summary view per test form — total/passed/failed record counts and first-pass yield % over a selectable date range, optionally grouped by month ([#244](https://github.com/Jolls/arx-legacy/issues/244))

## [0.5.109] - 2026-07-10
### Added
- Added a Spend Analysis subtab under Reports — total spend by supplier and by part over This Month/This Quarter/YTD/custom date ranges, with CSV export ([#283](https://github.com/Jolls/arx-legacy/issues/283))

## [0.5.108] - 2026-07-10
### Added
- Added a Reports tab with a KPI dashboard — open POs, POs received this month, and a recent-activity feed ([#282](https://github.com/Jolls/arx-legacy/issues/282))
### Changed
- Made the home/landing page a per-user preference (any tab or a custom filtered link); the app root now redirects there and the parts list moved to `/parts` ([#282](https://github.com/Jolls/arx-legacy/issues/282))

## [0.5.107] - 2026-07-09
### Added
- Added per-user preset accent color themes (blue/indigo/teal/green/slate) on Settings → My Preferences, so primary-colored elements no longer blend into the app header ([#537](https://github.com/Jolls/arx-legacy/issues/537))

## [0.5.106] - 2026-07-09
### Security
- Replaced the hardcoded `"change-me-in-production"` session secret with an auto-generated random key persisted to `local.json`, and hardened the session cookie (`HttpOnly`, `SameSite=Lax`); regression of [#352](https://github.com/Jolls/arx-legacy/issues/352) reintroduced in the two-app merge ([#648](https://github.com/Jolls/arx-legacy/issues/648))

## [0.5.105] - 2026-07-09
### Changed
- Reorganized templates/ and static/ into tab-based subfolders (parts, suppliers, pos, contacts, settings, records, shared), replacing the leftover pm/tr split from the old separate-apps era

## [0.5.104] - 2026-07-09
### Changed
- Vendor PN on a PO line now links to the linked part's primary attachment ([#642](https://github.com/Jolls/arx-legacy/issues/642))
- Renamed "Supplier Code" to "Folder Stub" with a tooltip clarifying it names the supplier's attachment/PO folders, and validated it against filesystem-breaking characters on save ([#638](https://github.com/Jolls/arx-legacy/issues/638))

## [0.5.103] - 2026-07-08
### Fixed
- Fixed PO line items with only a vendor part number (or only qty/cost/rev) entered being silently dropped instead of saved ([#639](https://github.com/Jolls/arx-legacy/issues/639))

## [0.5.102] - 2026-07-08
### Removed
- Retired the legacy "None" sentinel part used as an Excel-era PO line spacer/comment workaround; migrated ~4993 po_line rows to use a null part_id (already supported) instead ([#561](https://github.com/Jolls/arx-legacy/issues/561))

## [0.5.101] - 2026-07-07
### Changed
- PO defaults are now per-user: buyers set their own default receiver/contact on a new Settings → My Preferences tab; the machine-level global PO defaults have been removed ([#463](https://github.com/Jolls/arx-legacy/issues/463))

## [0.5.100] - 2026-07-07
### Changed
- Force a re-login when Test Mode is toggled so writes are always attributed to a real user in the now-active database ([#631](https://github.com/Jolls/arx-legacy/issues/631))

## [0.5.99] - 2026-07-07
### Fixed
- arx: audited and backfilled pre-auth changed_by/username values in test_definition_history, form_events, and record_events ([#630](https://github.com/Jolls/arx-legacy/issues/630))

## [0.5.98] - 2026-07-08
### Removed
- arx: removed the SYSTEM_USER fallback from trg_test_definition_history now that all instances run the F1+ binary ([#461](https://github.com/Jolls/arx-legacy/issues/461))

## [0.5.97] - 2026-07-07
### Changed
- Deduplicate the attachment filename convention: the Browse live preview now fetches the name from a server endpoint instead of mirroring the naming rule in JS ([#558](https://github.com/Jolls/arx-legacy/issues/558))
### Fixed
- Fix the row-action kebab menu getting clipped for rows near the bottom of a table

## [0.5.96] - 2026-07-06
### Removed
- Drop the redundant `has_bom` column; compute BOM presence on demand instead of maintaining a denormalized flag ([#555](https://github.com/Jolls/arx-legacy/issues/555))

## [0.5.95] - 2026-07-06
### Changed
- Reduce redundant SQL round trips on part detail and parts pages by consolidating attachment queries and caching part categories ([#618](https://github.com/Jolls/arx-legacy/issues/618))

## [0.5.94] - 2026-07-06
### Changed
- Cache the logged-in session user server-side (with TTL + invalidation on permission/active-status changes) instead of re-querying it from the DB on every request ([#620](https://github.com/Jolls/arx-legacy/issues/620))

## [0.5.93] - 2026-07-06
### Changed
- Show a browser-tab favicon matching the active Parts Master tab, and update the Test Records favicon to the current icon design ([#621](https://github.com/Jolls/arx-legacy/issues/621))

## [0.5.92] - 2026-07-06
### Added
- Add per-request SQL round-trip count and timing to debug logs, with a per-route running summary and a curated route-profiling integration test ([#613](https://github.com/Jolls/arx-legacy/issues/613))

## [0.5.91] - 2026-07-06
### Changed
- Deduplicate the shared PM/TR page layout into one template ([#614](https://github.com/Jolls/arx-legacy/issues/614))

## [0.5.90] - 2026-07-06
### Changed
- Make the parts list "Type" filter a dropdown of configured categories instead of free text ([#611](https://github.com/Jolls/arx-legacy/issues/611))
- Split the price-history chart's price-list points into one series per pack-size tier so qty breaks no longer blend into a single trend line ([#612](https://github.com/Jolls/arx-legacy/issues/612))

## [0.5.89] - 2026-07-06
### Added
- Add qty-break-aware "Cost to Build" calculator on the BOM edit page: consolidates each leaf part's demand across every occurrence in the tree and prices it at the matching quantity-break tier ([#466](https://github.com/Jolls/arx-legacy/issues/466))

## [0.5.88] - 2026-07-06
### Added
- Suggest the next available part base number on the New Part form, configurable in Settings (separator, segment position, zero-pad width, max+1 or gap-filling mode) ([#346](https://github.com/Jolls/arx-legacy/issues/346))

## [0.5.87] - 2026-07-05
### Added
- Add company logo to the UI header, login page, and PO PDFs, uploadable in Settings ([#538](https://github.com/Jolls/arx-legacy/issues/538))

## [0.5.86] - 2026-07-05
### Added
- Add a "where used" view showing every part and vendor that links a given file ([#557](https://github.com/Jolls/arx-legacy/issues/557))
### Changed
- Collapse the part/vendor attachment row actions (Set default, Edit, Where used, Delete) into a single kebab menu ([#606](https://github.com/Jolls/arx-legacy/issues/606))

## [0.5.85] - 2026-07-05
### Added
- Show a contact's associated purchase orders on the contact detail page, linking POs to contacts via new nullable FK columns while keeping the printed name snapshot ([#597](https://github.com/Jolls/arx-legacy/issues/597))
- Link the supplier/receiver contact on the PO detail page to its contact record when the PO carries a contact id ([#597](https://github.com/Jolls/arx-legacy/issues/597))
- Add an "Other Contacts" card to the vendor detail page listing the vendor's non-default contacts

## [0.5.84] - 2026-07-04
### Added
- Add a Utilities section under Settings with read-only data-integrity diagnostics: dead attachment links, orphaned part pointers, soft-deleted primary attachments, and PO is_active drift ([#601](https://github.com/Jolls/arx-legacy/issues/601))

## [0.5.83] - 2026-07-04
### Changed
- Auto-detect attachment link types on input and render absolute/UNC paths as a copy-path control; keep `LOCAL:` internal-only (hidden from all views) ([#599](https://github.com/Jolls/arx-legacy/issues/599))

## [0.5.82] - 2026-07-03
### Added
- Add show/hide inactive toggle to the contacts list, defaulting to hidden, matching other list pages ([#596](https://github.com/Jolls/arx-legacy/issues/596))

## [0.5.81] - 2026-07-03
### Added
- Add clipboard-paste image attachments for test-record result steps (new `pf_type = "attach"`), reusing the parts paste pattern ([#587](https://github.com/Jolls/arx-legacy/issues/587))

## [0.5.80] - 2026-07-03
### Added
- Add clipboard-paste image attachments for parts (category "Photo"), with a thumbnail grid on the part detail page and hover-preview on the attachments list ([#587](https://github.com/Jolls/arx-legacy/issues/587))

## [0.5.79] - 2026-07-03
### Added
- Add a free-text comment field to part attachments, shown as a list column and editable via Add/Edit ([#585](https://github.com/Jolls/arx-legacy/issues/585))

## [0.5.78] - 2026-07-03
### Added
- Add per-tab icons to the Parts/Vendors/POs/Contacts/Records nav bar, with a distinct icon for the active tab

## [0.5.77] - 2026-07-02
### Added
- Add the Arx icon to the upper-left header bar ([#586](https://github.com/Jolls/arx-legacy/issues/586))

## [0.5.76] - 2026-07-02
### Added
- Add a Named Queries editor in Settings to create, edit, and deactivate `spec_nom` named queries without raw SQL, saved per row, with a per-row test-drive that runs the query and builds a copy-ready `spec_nom` string ([#573](https://github.com/Jolls/arx-legacy/issues/573))

## [0.5.75] - 2026-07-02
### Added
- Add Expand All / Collapse All to assembly BOMs so sub-assembly BOM lines can be viewed nested inline, indented and sub-numbered ([#579](https://github.com/Jolls/arx-legacy/issues/579))

## [0.5.74] - 2026-07-02
### Added
- Add a description autocomplete to the PO add-item form so parts can be searched by description as well as part number ([#580](https://github.com/Jolls/arx-legacy/issues/580))
### Fixed
- Fix the new BOM line quantity field to hint "0" instead of "1", matching the value actually saved when left blank ([#578](https://github.com/Jolls/arx-legacy/issues/578))

## [0.5.73] - 2026-07-02
### Fixed
- Fix a template panic ("error calling len") that crashed the PO detail page after saving when a PO produced only one kind of post-save suggestion (new vendor PN or new price, but not both)

## [0.5.72] - 2026-07-02
### Changed
- Replace `SQL/_test.sql` (prod-clone) with `SQL/seed_test_data.sql`: a documented, fixed-ID synthetic reference dataset covering every PO/RFQ/test-record lifecycle state for ArxDev ([#545](https://github.com/Jolls/arx-legacy/issues/545))

## [0.5.71] - 2026-07-02
### Changed
- Merge the two post-save PO suggestion banners (supplier links and pricing) into one banner so submitting or dismissing it no longer discards the other suggestion ([#567](https://github.com/Jolls/arx-legacy/issues/567))

## [0.5.70] - 2026-07-01
### Changed
- Show the primary attachment plus up to 5 more (by order) on the Part Details view, instead of just the primary ([#562](https://github.com/Jolls/arx-legacy/issues/562))

## [0.5.69] - 2026-07-01
### Added
- Add a view-only "Available named queries" reference to the form definition editor so authors can see which named queries exist and what parameters they take ([#564](https://github.com/Jolls/arx-legacy/issues/564))

## [0.5.68] - 2026-07-01
### Added
- Auto-fill the Order Number field with the next available value when adding a part or supplier attachment ([#565](https://github.com/Jolls/arx-legacy/issues/565))

## [0.5.67] - 2026-07-01
### Added
- Add an Order History sub-tab to the vendor detail page, listing all POs placed with that vendor ([#566](https://github.com/Jolls/arx-legacy/issues/566))
- Add `.gitattributes` to make line-ending handling explicit (LF for source/docs, CRLF for Windows scripts) and stop editing tools from flipping endings
### Fixed
- Fix a nil-pointer panic on `/settings` when the DB auto-connect fails on startup

## [0.5.66] - 2026-07-01
### Added
- Add a Browse button to part attachments that copies (or moves, via a toggle) the picked file into Doc Control, renaming it `<Part> <Rev> <Title> <Category>.<ext>`; offers to link to an existing file on name collision ([#547](https://github.com/Jolls/arx-legacy/issues/547))

## [0.5.65] - 2026-07-01
### Added
- Duplicate a part, including its BOM, from the part detail view ([#548](https://github.com/Jolls/arx-legacy/issues/548))
### Fixed
- BOM edits now keep the part's `has_bom` flag in sync (previously never maintained) ([#548](https://github.com/Jolls/arx-legacy/issues/548))

## [0.5.64] - 2026-07-01
### Added
- Part Title now shown alongside the part number in the breadcrumb on every part subtab ([#552](https://github.com/Jolls/arx-legacy/issues/552))

## [0.5.63] - 2026-07-01
### Added
- Parts list and BOM view now show Attachments and PO Lines counts, with a Columns dropdown to hide/show any column ([#550](https://github.com/Jolls/arx-legacy/issues/550))

## [0.5.62] - 2026-07-01
### Changed
- Redesign Part, Supplier, and Contact detail views as 2-wide dashboard grids summarizing sibling sub-tabs ([#521](https://github.com/Jolls/arx-legacy/issues/521))

## [0.5.61] - 2026-06-30
### Changed
- Supplier fields on Add/Edit Price, Add/Edit Contact, Add/Edit Supplier Sourcing, and the Settings default receiver now use search-as-you-type instead of a plain dropdown ([#528](https://github.com/Jolls/arx-legacy/issues/528))
- Add Price now defaults Effective Date to today ([#528](https://github.com/Jolls/arx-legacy/issues/528))

## [0.5.60] - 2026-06-30
### Changed
- Part Release Status now always has a value: new parts default to "Under Review", the blank option is gone, and the column is enforced `NOT NULL` in the database ([#542](https://github.com/Jolls/arx-legacy/issues/542))

## [0.5.59] - 2026-06-30
### Changed
- Renamed the part "Add Supplier Link" control to "Add Supplier" ([#531](https://github.com/Jolls/arx-legacy/issues/531))
### Removed
- Removed the redundant "Active" and "Has BOM" checkboxes from the part form; a part's active state now derives from its Release Status (Deprecated = inactive) and BOM visibility is governed by the part type ([#532](https://github.com/Jolls/arx-legacy/issues/532))
- Removed the unused "User Account" field from the contact form and detail page ([#534](https://github.com/Jolls/arx-legacy/issues/534))

## [0.5.58] - 2026-06-30
### Added
- New Price History tab on the part detail page: an SVG chart of unit cost over time, one point per purchase-order line plus any price-list entries, with hover tooltips showing PO number, supplier, date, and cost ([#284](https://github.com/Jolls/arx-legacy/issues/284))

## [0.5.57] - 2026-06-30
### Added
- Filter, sort, and page state on every main table (Parts, POs, Suppliers, Contacts, Test Records) now mirrors into the URL, so a filtered view can be bookmarked or shared; a pasted link reproduces the sender's view and wins over saved session state ([#513](https://github.com/Jolls/arx-legacy/issues/513))

## [0.5.56] - 2026-06-30
### Fixed
- Fixed needing to double-click a row link after filtering a list; a redundant `change` listener re-rendered the table on blur and swallowed the first click ([#525](https://github.com/Jolls/arx-legacy/issues/525))

## [0.5.55] - 2026-06-30
### Fixed
- Fixed new attachments saving with an empty Category; the add form's selected category is now persisted instead of an unused field ([#527](https://github.com/Jolls/arx-legacy/issues/527))

## [0.5.54] - 2026-06-30
### Changed
- Swept hand-written inline styles on the settings, login, PO, attachment, sourcing, and pricing pages over to Bootstrap utility classes; kept only genuinely custom values (fixed pixel widths, grid layouts) inline ([#500](https://github.com/Jolls/arx-legacy/issues/500))

## [0.5.53] - 2026-06-30
### Changed
- Form fields, select boxes, and inline validation now use native Bootstrap `form-control`/`form-select`/`is-invalid` styling instead of hand-maintained CSS clones; removed the duplicate rules from app.css ([#500](https://github.com/Jolls/arx-legacy/issues/500))

## [0.5.52] - 2026-06-30
### Changed
- Settings and login pages now use Bootstrap alert/badge/table components instead of hand-rolled inline-styled equivalents, and the login button uses the proper `btn btn-primary` styling ([#500](https://github.com/Jolls/arx-legacy/issues/500))

## [0.5.51] - 2026-06-30
### Changed
- Test record lists now use the same client-side filterable/sortable table as Parts/POs/Suppliers/Contacts, instead of full-page reloads ([#502](https://github.com/Jolls/arx-legacy/issues/502))
### Added
- Date columns on Parts, POs, Contacts, and Test Records now support a From/To range filter ([#502](https://github.com/Jolls/arx-legacy/issues/502))

## [0.5.50] - 2026-06-29
### Changed
- Test record headers (type 1/2/3) are now collapsible, hiding rows until the next header of the same or shallower level ([#509](https://github.com/Jolls/arx-legacy/issues/509))

## [0.5.49] - 2026-06-29
### Added
- Formal revision numbers on form definitions, captured on test records ([#260](https://github.com/Jolls/arx-legacy/issues/260))

## [0.5.48] - 2026-06-28
### Added
- Test records now capture a snapshot of their results each time they are completed; expand a "completed" entry in a record's audit log to see the result values at that moment with changes since the previous completion highlighted. Includes a one-time bulk action (TR reviewers, Complete view) to backfill history for already-completed records ([#251](https://github.com/Jolls/arx-legacy/issues/251))

## [0.5.47] - 2026-06-28
### Changed
- Test steps with a conditional hide formula now show/hide live in the record editor as you enter results, instead of only when the record is reloaded ([#257](https://github.com/Jolls/arx-legacy/issues/257))

## [0.5.46] - 2026-06-28
### Added
- Advanced filters (status, type, date range) on the test-record list, persisted as shareable query params; replaces the WIP-only toggle with a Status dropdown ([#247](https://github.com/Jolls/arx-legacy/issues/247))

## [0.5.45] - 2026-06-28
### Changed
- Concurrent "New Record" creations for the same form now get distinct sequential serial numbers — the serial number is allocated atomically at save time instead of when the form opens ([#369](https://github.com/Jolls/arx-legacy/issues/369))

## [0.5.44] - 2026-06-27
### Added
- BOM cost rollup now sources each part's leaf cost from its preferred supplier's cheapest active price (falling back to the unit cost), with a "Set preferred" control on the Pricing tab ([#465](https://github.com/Jolls/arx-legacy/issues/465))
- New OPS (Operation / Labor) part category — add a labor job to an assembly's BOM with qty = hours and the rollup includes hours × hourly rate; the unit cost / rate is now editable on the part form ([#465](https://github.com/Jolls/arx-legacy/issues/465))

## [0.5.43] - 2026-06-27
### Added
- "Duplicate" button on a test record creates a new WIP record with the same serial number, dated today, and all results copied, for quick re-testing ([#254](https://github.com/Jolls/arx-legacy/issues/254))

## [0.5.42] - 2026-06-27
### Added
- Bulk "Lock selected" action on the Test Records list marks multiple WIP records Complete at once ([#253](https://github.com/Jolls/arx-legacy/issues/253))

## [0.5.41] - 2026-06-25
### Added
- Test records now have a three-state lifecycle: WIP → Complete → Approved. Any user marks a record Complete; a TR reviewer Approves it, after which only a reviewer can unlock ([#249](https://github.com/Jolls/arx-legacy/issues/249))
- New per-user "TR Reviewer" permission, toggled in Settings → Users; gates approving and unlocking approved records ([#249](https://github.com/Jolls/arx-legacy/issues/249))
- Record detail page shows a collapsible audit log of complete/approve/unlock events with user, timestamp, and unlock reason ([#250](https://github.com/Jolls/arx-legacy/issues/250))

## [0.5.40] - 2026-06-24
### Added
- CSV export for parts list, PO list (one row per line item), and BOM with costs — download buttons on each list page ([#286](https://github.com/Jolls/arx-legacy/issues/286))

## [0.5.39] - 2026-06-24
### Changed
- Enter key in result/comment inputs advances focus to next input instead of submitting the form ([#258](https://github.com/Jolls/arx-legacy/issues/258))
### Added
- Auto-save partial results to localStorage every 30s; restore/discard banner on re-entering the edit page; draft cleared on save ([#259](https://github.com/Jolls/arx-legacy/issues/259))

## [0.5.37] - 2026-06-24
### Changed
- wrap `CreateRecord` record insert + step materialization in a single transaction so a record is either fully created+materialized or not at all ([#490](https://github.com/Jolls/arx-legacy/issues/490))

## [0.5.36] - 2026-06-23
### Added
- freeze saved test records to a materialized snapshot — every applicable step (incl. section headings) is captured into the record at creation, so a record renders spec/parameter/limits/units/pf_type/format/headings and evaluates pass/fail entirely from what it was created with, never the live definition; editing a form no longer changes existing records ([#487](https://github.com/Jolls/arx-legacy/issues/487))
- schema — adds `test_result.pf_type`, `format`, `type`, `hide_formula`, `default_result` snapshot columns; additive and rollback-safe — run `SQL/migrations/migrate_record_snapshot.sql` against ArxProd and ArxDev before deploying ([#487](https://github.com/Jolls/arx-legacy/issues/487))
### Changed
- editing a record always works against its frozen snapshot; "Update to latest" on an unlocked record is the only way to re-pull the current definition (refreshing the snapshot, materializing newly-added steps, and re-evaluating pass/fail) ([#487](https://github.com/Jolls/arx-legacy/issues/487))

## [0.5.35] - 2026-06-23
### Added
- archive/retire a test step instead of the `hide_formula="HIDE"` workaround — archived steps drop off new records and the live definition view, stay rendered on historical records that already recorded a result for them, and can be archived/restored from the definition editor with a "Show archived" toggle on the definition view ([#403](https://github.com/Jolls/arx-legacy/issues/403))
- schema — adds `test_definition.archived` (BIT, defaulted); additive and rollback-safe — run `SQL/migrations/migrate_tr_archive.sql` against ArxProd and ArxDev before deploying ([#403](https://github.com/Jolls/arx-legacy/issues/403))

## [0.5.34] - 2026-06-23
### Added
- import a part's LOCAL: file into the PO folder from the PO detail page ([#156](https://github.com/Jolls/arx-legacy/issues/156))

## [0.5.33] - 2026-06-23
### Added
- hide/show columns on the Records list, Test Results, and Form Definition tables — toggle per-column visibility from a Columns dropdown; preference persists across navigation in localStorage ([#386](https://github.com/Jolls/arx-legacy/issues/386))
- filter/sort state preserved on list pages — navigating to a record and back restores the filter and sort that was active ([#390](https://github.com/Jolls/arx-legacy/issues/390))

## [0.5.32] - 2026-06-23
### Added
- PO receiving / goods receipt — receive line items (partial or full) from the PO detail page; each receipt posts to the inventory ledger so stock-on-hand rises, the PO auto-advances to Partially Received or Closed, and receipt history is shown on the PO. Receipts cross-link to the part's transactions, and receipt rows on the transactions tab link back to the originating PO ([#269](https://github.com/Jolls/arx-legacy/issues/269))
- schema — adds `po_line.received_qty` (defaulted) and `po_line.date_received` (nullable); additive and rollback-safe — run `SQL/migrations/migrate_po_receiving.sql` against ArxProd and ArxDev before deploying ([#269](https://github.com/Jolls/arx-legacy/issues/269))

## [0.5.31] - 2026-06-23
### Added
- Parts and Vendors lists gain a "Show inactive" toggle (off by default) that hides soft-deleted (inactive) rows; shown inactive rows are styled muted/struck-through ([#477](https://github.com/Jolls/arx-legacy/issues/477))
- added a "PO Links" column to the vendor's parts page listing the POs placed with that vendor for each part ([#475](https://github.com/Jolls/arx-legacy/issues/475))
### Changed
- list pagination is now a fixed 30 rows per page (was 20), and the Test Records form and record lists are now paginated ([#479](https://github.com/Jolls/arx-legacy/issues/479))

## [0.5.30] - 2026-06-22
### Added
- Request for Quotation (RFQ) — request a quote from a supplier, add more suppliers' quotes to the same RFQ, enter each supplier's unit price and lead time per line on a side-by-side comparison grid, and award by converting the winning quote into a new PO (the RFQ and its quotes are retained, closed/cancelled, for the record). An RFQ group consumes a single PO number (quotes are `<base>R1`, `<base>R2`, … and the awarded PO is the bare `<base>`), and RFQ quotes are hidden on the PO list behind a "Show RFQs" toggle ([#270](https://github.com/Jolls/arx-legacy/issues/270))
- schema — adds `purchase_order.rfq_group_id` and `po_line.lead_time_days` (both nullable) and the `rfq` status; additive and rollback-safe — run `SQL/migrations/migrate_po_rfq.sql` against ArxProd and ArxDev before deploying ([#270](https://github.com/Jolls/arx-legacy/issues/270))
### Fixed
- fixed PO/RFQ default contact — the Settings default contact now populates the receiver contact (it was using the receiver company's own default contact instead), and the Settings default-contact dropdown is scoped to the selected default receiver's contacts

## [0.5.29] - 2026-06-21
### Changed
- db: renamed legacy tables/columns to the go-forward snake_case convention — `CN`→`contact`, `PL`→`bom`, `FIL`→`part_attachment`, `PO`/`PO_history`→`purchase_order`/`purchase_order_history`, `POL`→`po_line`, `PN`→`part_number`→`part`, and the test-records group (`Forms`→`form`, `TestRecords`→`test_record`, `TestResults`→`test_result`); columns modernized to bare `id` PKs, `{stem}_id` FKs, and `is_` boolean prefixes. Internal only — no behavior change; Go struct/field names are unchanged (reads are positional)
- db: this build expects the renamed schema — run the `SQL/migrations/migrate_rename_*.sql` scripts in commit order (contact → bom → part_attachment → purchase_order → po_line → part_number → test_records → part) against the DB before deploying
### Removed
- db: dropped vestigial `*_Test` legacy table copies (and `Tests_vba_archive_bak`) left over from before TEST_MODE used a separate ArxDev database — run `SQL/migrations/drop_legacy_test_tables.sql` against both ArxProd and ArxDev

## [0.5.28] - 2026-06-20
### Added
- pm: Inventory core — per-part stock on hand backed by an append-only `inventory_transaction` ledger; Transactions tab on stockable parts (configurable per category in Settings) with running balance + manual adjustments (reason required) ([#272](https://github.com/Jolls/arx-legacy/issues/272), [#274](https://github.com/Jolls/arx-legacy/issues/274))
### Removed
- pm: dropped the legacy `PN.PNQty` column (superseded by `stock_on_hand`); DB schema bumped to v3 — run `migrate_inventory_core.sql` before deploying this build

## [0.5.27] - 2026-06-20
### Added
- pm: PO approval workflow — Submit / Approve / Reject from the PO page; POs cannot be sent or printed until approved; editing an approved PO resets its approval; designated approvers configured via a "PO Approver" toggle in Settings → Users. Status and approval events now share one unified PO history timeline (`PO_history`, replacing `PO_status_history`) ([#267](https://github.com/Jolls/arx-legacy/issues/267))

## [0.5.26] - 2026-06-20
### Added
- pm: PO status lifecycle — Draft → Open → Sent → Partially Received → Closed (plus Cancelled), with transitions driven by buttons on the PO page, an audited status-history log (who/when), prominent status display, and a status filter on the PO list ([#271](https://github.com/Jolls/arx-legacy/issues/271))

## [0.5.25] - 2026-06-19
### Added
- pm: Settings → Configuration tab — Download Backup button exports all app tables as a ZIP of CSVs ([#467](https://github.com/Jolls/arx-legacy/issues/467))

## [0.5.24] - 2026-06-19
### Added
- arx: user identity tracking — username/password login, session-based auth, Settings → Users management ([#207](https://github.com/Jolls/arx-legacy/issues/207))
### Changed
- arx: SET CONTEXT_INFO before form-definition saves so trg_test_definition_history records the app user instead of SYSTEM_USER ([#207](https://github.com/Jolls/arx-legacy/issues/207))
- arx: lock/unlock record and form events now write the logged-in app user instead of the server OS user ([#207](https://github.com/Jolls/arx-legacy/issues/207))

## [0.5.23] - 2026-06-19
### Added
- parts_master: Suppliers tab shows active prices per supplier inline, with a link to the Pricing tab ([#457](https://github.com/Jolls/arx-legacy/issues/457))

## [0.5.22] - 2026-06-19
### Added
- parts_master: after saving a PO, offer to add new unit costs to part pricing if no matching active price exists ([#457](https://github.com/Jolls/arx-legacy/issues/457))

## [0.5.21] - 2026-06-19
### Added
- parts_master: after saving a PO, offer to add new vendor PNs to the supplier catalog if no link exists ([#455](https://github.com/Jolls/arx-legacy/issues/455))

## [0.5.20] - 2026-06-19
### Added
- parts_master: auto-populate Vendor PN when selecting a part on a PO edit if a supplier part record exists ([#444](https://github.com/Jolls/arx-legacy/issues/444))

## [0.5.19] - 2026-06-19
### Added
- parts_master: click any column header to sort Parts, Vendors, Contacts, and POs lists ascending/descending ([#448](https://github.com/Jolls/arx-legacy/issues/448))
- test_records: filter row on the Test Report page to narrow results by serial number, part number, date, result, pass/fail, or comment; Copy for Excel respects the active filter ([#449](https://github.com/Jolls/arx-legacy/issues/449))

## [0.5.18] - 2026-06-19
### Added
- parts_master: PO print page now shows the ship-to contact person's name ([#451](https://github.com/Jolls/arx-legacy/issues/451))
- parts_master: PO print page shows the PO folder path so users know where to save the PDF ([#450](https://github.com/Jolls/arx-legacy/issues/450))
- parts_master: new PO date ordered and date requested now default to today ([#445](https://github.com/Jolls/arx-legacy/issues/445))
- parts_master: adding a line item to a PO auto-increments the item number ([#443](https://github.com/Jolls/arx-legacy/issues/443))

## [0.5.17] - 2026-06-17
### Added
- arx: proportional column widths for Parts, Vendors, POs, and Contacts list tables; elastic column absorbs remaining width and scales responsively with the viewport ([#441](https://github.com/Jolls/arx-legacy/issues/441))
- arx: hovering a truncated table cell shows a native tooltip with the full text ([#441](https://github.com/Jolls/arx-legacy/issues/441))

## [0.5.16] - 2026-06-17
### Changed
- arx: unify PM and TR header bar and tab row — both now use the same structure, Bootstrap CSS, full-width tabs, and `.ActiveTab`-driven active state; fix TR header text (was "Parts Master") and hardcoded active tab
- arx: list pages (Parts, Vendors, Contacts, POs) now load the page shell instantly and fetch row data asynchronously via `/api/*/rows` JSON endpoints, eliminating the white-flash delay on navigation
- arx: client-side filtering and pagination now operate on in-memory JSON objects rather than injecting all rows into the DOM — render time dropped from ~574ms to ~5ms for 2240 rows
### Fixed
- arx: fix `start.ps1` to patch `config/local.json` (was looking for removed `local.pm.json` / `local.tr.json`) and remove stale two-port output

## [0.5.15] - 2026-06-08
### Added
- arx: add hover tooltips to column headers and field labels across Parts Master and Test Records ([#333](https://github.com/Jolls/arx-legacy/issues/333))

## [0.5.14] - 2026-06-07
### Changed
- arx: bind to 127.0.0.1 instead of 0.0.0.0 — app is localhost-only ([#361](https://github.com/Jolls/arx-legacy/issues/361))
### Fixed
- test_records: fix isSafeQuery false positives on column names containing keyword substrings (e.g. created_at, updated_at, alternate) by switching to word-boundary regex matching ([#358](https://github.com/Jolls/arx-legacy/issues/358))

## [0.5.13] - 2026-06-07
### Changed
- test_records: form definition history now shows the historical step values, not just which rows changed ([#389](https://github.com/Jolls/arx-legacy/issues/389))

## [0.5.12] - 2026-06-05
### Added
- both: add a Records tab to the Parts Master nav and show the shared Parts Master header + tab bar on Test Records pages (minimal slice of the unified shell) ([#421](https://github.com/Jolls/arx-legacy/issues/421))

## [0.5.11] - 2026-06-05
### Added
- parts_master: part subtabs (BOM, Order History, Pricing, Mfg Parts, Suppliers) now show or gray out per part category, with an editable category + tab-visibility table in Settings ([#345](https://github.com/Jolls/arx-legacy/issues/345))

## [0.5.10] - 2026-06-05
### Changed
- both: collapse the three Go packages into a single arx_go package ([#422](https://github.com/Jolls/arx-legacy/issues/422))

## [0.5.9] - 2026-06-04
### Added
- parts_master: add build-tagged live-DB integration tests for the part + attachment lifecycle (identity insert, FIL-count trigger) ([#416](https://github.com/Jolls/arx-legacy/issues/416))

## [0.5.8] - 2026-06-04
### Changed
- both: unify the session cookie into one shared name across the merged app ([#423](https://github.com/Jolls/arx-legacy/issues/423))

## [0.5.7] - 2026-06-04
### Changed
- both: collapse the two config.Config types and Load() functions into one shared arxlib/config.Config ([#419](https://github.com/Jolls/arx-legacy/issues/419))
- both: share a single DB connection pool across the merged app instead of one pool per app ([#420](https://github.com/Jolls/arx-legacy/issues/420))
### Removed
- both: retire per-app duplicates — single RELEASE_NOTES embed and one ExpectedSchemaVersion/CheckSchemaVersion ([#424](https://github.com/Jolls/arx-legacy/issues/424))

## [0.5.6] - 2026-06-04
### Changed
- both: merge Parts Master and Test Records onto a single port (4568); Test Records moves to /records, one unified settings page and config/local.json ([#413](https://github.com/Jolls/arx-legacy/issues/413))

## [0.5.5] - 2026-06-04
### Added
- both: expand the test suite with pure-function unit tests (path/SQL safety, form parsing, query-spec/token helpers) and no-DB httptest coverage of the RequireAuth and CSRF middleware ([#414](https://github.com/Jolls/arx-legacy/issues/414), [#240](https://github.com/Jolls/arx-legacy/issues/240))

## [0.5.4] - 2026-06-04
### Changed
- both: TEST_MODE now swaps the connection to a separate ArxDev database instead of _Test table-name suffixes; cfg.*Table() helpers return bare names ([#241](https://github.com/Jolls/arx-legacy/issues/241))

## [0.5.3] - 2026-06-03
### Removed
- parts_master_go: remove unused gopkg.in/yaml.v3 dependency, collapse the vestigial config.Settings wrapper into Config, and fix the stale settings.yml reference in the Settings UI ([#321](https://github.com/Jolls/arx-legacy/issues/321))

## [0.5.2] - 2026-06-03
### Changed
- arxlib: document LOCAL: FILFileName invariant in conventions.md; fix helper-function location reference ([#375](https://github.com/Jolls/arx-legacy/issues/375))
- both: extract arxlib/config.Base to de-duplicate BuildDSN, DSN, ConnectionSummary, Pick, and GetEnv across the two apps; no behavior change ([#372](https://github.com/Jolls/arx-legacy/issues/372))
### Removed
- test_records_go: drop pf_formula from test_definition and test_definition_history; add migration script ([#385](https://github.com/Jolls/arx-legacy/issues/385))

## [0.5.1] - 2026-06-03
### Changed
- parts_master_go: appConfigGet returns an error so callers can tell a missing key from a DB failure ([#371](https://github.com/Jolls/arx-legacy/issues/371))
- both: read cached schema-version check instead of re-querying app_config on every page load ([#370](https://github.com/Jolls/arx-legacy/issues/370))
- parts_master_go: txLogger now logs Commit/Rollback in debug mode ([#373](https://github.com/Jolls/arx-legacy/issues/373))
- test_records_go: view definition now shows raw spec_nom instead of expanding {id} tokens, so it matches the editor ([#405](https://github.com/Jolls/arx-legacy/issues/405))
- test_records_go: cap Comment column width to 240px so long step comments don't stretch the results table

## [0.5.0] - 2026-06-03
### Changed
- infra: merge Parts Master and Test Records into a single Arx.exe with one systray icon; both apps still serve on ports 4568/4569 ([#218](https://github.com/Jolls/arx-legacy/issues/218))

## [0.4.2] - 2026-06-03
### Security
- security: encode CSRF tokens as base64url instead of hex (same entropy, shorter token) ([#377](https://github.com/Jolls/arx-legacy/issues/377))
### Added
- arxlib: add BrowseFolderContext with exec.CommandContext so HTTP handlers can't hang on an open folder dialog ([#359](https://github.com/Jolls/arx-legacy/issues/359))
### Changed
- docs: relocate scattered code TODOs to tracked references in FUTURE_GOALS.md and issue numbers ([#368](https://github.com/Jolls/arx-legacy/issues/368))
- docs: relocate stale SQL DDL TODOs to #213 references in FUTURE_GOALS.md ([#376](https://github.com/Jolls/arx-legacy/issues/376))
- docs: reconcile FUTURE_GOALS.md — strike through completed Test Records items; fix two doc-drift references ([#384](https://github.com/Jolls/arx-legacy/issues/384))
- build: align go.mod toolchain with workspace go 1.26.3 ([#382](https://github.com/Jolls/arx-legacy/issues/382))
- build: stop running arxlib tests twice per full build; add root test.bat ([#380](https://github.com/Jolls/arx-legacy/issues/380))
- build: rewrite start.ps1 to launch the Go apps ([#349](https://github.com/Jolls/arx-legacy/issues/349))
- test_records_go: audit and document hide_formula nil-context call paths; nil is intentional for form-def view ([#360](https://github.com/Jolls/arx-legacy/issues/360))
- both: poll the port instead of a fixed 600ms sleep before opening the browser ([#364](https://github.com/Jolls/arx-legacy/issues/364))
- parts_master_go: local config ACL confirmed owner-only by inheritance — no code change needed ([#381](https://github.com/Jolls/arx-legacy/issues/381))
- parts_master_go: render() type guard confirmed present in both apps — no fix needed ([#366](https://github.com/Jolls/arx-legacy/issues/366))
### Fixed
- parts_master_go: nullableInt now parses to int instead of returning a raw string (caller panicked on type assertion) ([#355](https://github.com/Jolls/arx-legacy/issues/355))
- parts_master_go: raise test-mode PO sequence seed floor from 0 to 99999 so all-non-numeric snapshots can't collide ([#378](https://github.com/Jolls/arx-legacy/issues/378))
- parts_master_go: avoid double-rollback log noise on committed transactions (BOM update, PO create, PO update) ([#367](https://github.com/Jolls/arx-legacy/issues/367))
- both: RFC 6266-encode the Content-Disposition filename with mime.FormatMediaType ([#363](https://github.com/Jolls/arx-legacy/issues/363))
- parts_master_go: guard openDebugConsole against repeated allocation ([#379](https://github.com/Jolls/arx-legacy/issues/379))

## [0.4.1] - 2026-06-02
### Security
- security: CSRF check moved to middleware covering all POST routes in both apps; fixes two previously unprotected PO handlers ([#362](https://github.com/Jolls/arx-legacy/issues/362), [#350](https://github.com/Jolls/arx-legacy/issues/350))
- security: `crypto/rand.Read` error in CSRF token generation now panics instead of silently using a zeroed token ([#351](https://github.com/Jolls/arx-legacy/issues/351))
- security: hardcoded `"change-me-in-production"` session secret replaced with auto-generated random secret persisted to `local.json` ([#352](https://github.com/Jolls/arx-legacy/issues/352))
### Added
- test_records_go: add `{record.datetime}` formula token (MM/DD/YYYY H:MM AM/PM)
### Changed
- infra: `config/local.json` writes are now atomic (tmp → fsync → rename) to prevent zero-byte corruption on crash ([#356](https://github.com/Jolls/arx-legacy/issues/356))
- db: `h.db` access guarded with `sync.RWMutex`; old connection pool closed after reconnect from Settings ([#357](https://github.com/Jolls/arx-legacy/issues/357))
- db: connection pool limits added after `Ping()` — max 25 open, 5 idle, 30 min lifetime ([#353](https://github.com/Jolls/arx-legacy/issues/353))
- test_records_go: Test Date field now stores and displays date + time; inputs use datetime-local picker
### Removed
- db: drop legacy `trg_Tests_history` trigger that silently rolled back all `test_definition` UPDATEs; document in schema.md and TestRecords.sql
### Fixed
- db: silent `execContext` and `Scan` failures across both apps now log with context instead of discarding errors ([#354](https://github.com/Jolls/arx-legacy/issues/354))
- infra: `log.Fatal` in HTTP server goroutine replaced with `log.Print` + `systray.Quit()` so `onExit`/`CloseDB` runs on bind errors ([#365](https://github.com/Jolls/arx-legacy/issues/365))
- test_records_go: fix `{record.date}` formula overwriting stored result as decimal on edit ([#391](https://github.com/Jolls/arx-legacy/issues/391))

## [0.4.0] - 2026-05-26
### Changed
- release: v0.4.0 milestone — conditional step visibility, result format display, units of measure, vendor rename, manufacturer links, Windows login auto-fill

## [0.3.53] - 2026-05-26
### Added
- test_records_go: hide_formula — support `{token}=value` and `{token}!=value` expressions for dynamic per-record step visibility ([#210](https://github.com/Jolls/arx-legacy/issues/210))

## [0.3.52] - 2026-05-26
### Removed
- test_records_go: deprecate pf_formula — remove from all step queries and struct; pass/fail uses pf_type + ComputePassFail ([#199](https://github.com/Jolls/arx-legacy/issues/199))

## [0.3.51] - 2026-05-26
### Changed
- parts_master_go: rename "Suppliers" section to "Vendors" throughout UI; add Roles row to vendor detail page ([#336](https://github.com/Jolls/arx-legacy/issues/336))
### Fixed
- parts_master_go: fix "Supplier is active" label and manufacturer checkbox formatting ([#336](https://github.com/Jolls/arx-legacy/issues/336))

## [0.3.50] - 2026-05-26
### Changed
- parts_master_go: manufacturer name on Mfg Parts tab is now a clickable link to the supplier detail page ([#338](https://github.com/Jolls/arx-legacy/issues/338))

## [0.3.49] - 2026-05-26
### Added
- test_records_go: apply `format` field to result display in show/print views; add format placeholder to edit inputs; expose format column in form def editor ([#209](https://github.com/Jolls/arx-legacy/issues/209))

## [0.3.48] - 2026-05-26
### Added
- parts_master_go: add units of measure — `unit` reference table, base unit on parts (`PNUNID`), purchase unit on sourcing (`supplier_part.unit_id`); supplier parts list shows effective unit with base-unit fallback ([#314](https://github.com/Jolls/arx-legacy/issues/314))

## [0.3.47] - 2026-05-25
### Changed
- test_records_go: use `os/user.Current()` instead of `os.Getenv("USERNAME")` for audit username in lock/unlock handlers ([#330](https://github.com/Jolls/arx-legacy/issues/330))
- parts_master_go: pre-populate PO orderer field with Windows login name on new PO ([#330](https://github.com/Jolls/arx-legacy/issues/330))
- parts_master_go: pre-populate Requested By field with Windows login name on new part ([#330](https://github.com/Jolls/arx-legacy/issues/330))

## [0.3.46] - 2026-05-25
### Added
- parts_master_go: add manufacturer part number (MPN) management on part detail page; flag companies as manufacturers; soft-delete support ([#303](https://github.com/Jolls/arx-legacy/issues/303))

## [0.3.45] - 2026-05-25
### Added
- test_records_go: add New Form action on forms index — creates blank form (or optionally copies steps from an existing form) for any unassigned FORM-category PN ([#319](https://github.com/Jolls/arx-legacy/issues/319))
- test_records_go: add Duplicate Form action on form definition page — copies all steps, record_types, and instrument_types to a new form with chosen PN ([#255](https://github.com/Jolls/arx-legacy/issues/255))
- test_records_go: add record_types and instrument_types fields to form definition edit page

## [0.3.44] - 2026-05-25
### Added
- test_records_go: implement Form lock/unlock with audit trail written to `form_events`; require comment on unlock ([#200](https://github.com/Jolls/arx-legacy/issues/200))

## [0.3.43] - 2026-05-25
### Removed
- parts_master_go: drop unused `is_active` column from `supplier_part`; remove Active column from supplier linked-parts view

## [0.3.42] - 2026-05-25
### Added
- parts_master_go: add `status` enum to PO (`pending/placed/complete/cancelled/on_hold`); replace `is_active` checkbox with status dropdown; `is_active` kept in sync as convenience bit ([#300](https://github.com/Jolls/arx-legacy/issues/300))

## [0.3.41] - 2026-05-25
### Changed
- schema: replace `TestRecordHistory` with `form_events` + `record_events`; migrate 90 rows; real FK constraints on both tables ([#298](https://github.com/Jolls/arx-legacy/issues/298))
### Added
- test_records_go: lock/unlock UI for test records with required comment on unlock ([#201](https://github.com/Jolls/arx-legacy/issues/201))
- test_records_go: write lock/unlock audit events to `record_events` using Windows login ([#200](https://github.com/Jolls/arx-legacy/issues/200))

## [0.3.40] - 2026-05-25
### Changed
- schema: migrate `FIL.FILPNID` from `VARCHAR` to `INT NOT NULL` with enforced FK to `PN.PNID`; fix `FIL_Test` missing `is_active` DEFAULT in `_test.sql`; correct stale column names in schema docs ([#297](https://github.com/Jolls/arx-legacy/issues/297))

## [0.3.39] - 2026-05-24
### Changed
- parts_master_go: rename `FIL.FILNotes` → `FIL.category`; attachment categories now stored in `app_config` and editable via Settings; drop dead `settings.yml` / yaml approach ([#313](https://github.com/Jolls/arx-legacy/issues/313))

## [0.3.38] - 2026-05-24
### Removed
- test_records_go: drop `TestResults.form_id` — write-only denormalized column, never read by the app ([#299](https://github.com/Jolls/arx-legacy/issues/299))

## [0.3.37] - 2026-05-24
### Added
- test_records_go: add `instrument_type` field to `TestRecords` and rename `applicable_instrs` → `instrument_types` on `test_definition`; record show/edit/print views now filter steps by instrument type — steps with `instrument_types` set are hidden when the record's `instrument_type` doesn't match ([#203](https://github.com/Jolls/arx-legacy/issues/203))
- test_records_go: add `instrument_types` to `Forms`; record create/edit show a dropdown for Instrument Type when the form has types configured, free-text otherwise ([#203](https://github.com/Jolls/arx-legacy/issues/203))

## [0.3.36] - 2026-05-24
### Changed
- docs: refactor CLAUDE.md — move per-table schema reference into `SQL/schema.md`, attachment/PO folder conventions into new `docs/conventions.md`; CLAUDE.md now links to reference docs rather than embedding them ([#315](https://github.com/Jolls/arx-legacy/issues/315))

## [0.3.35] - 2026-05-24
### Changed
- parts_master_go: rename `LNK` → `supplier_part` with modernized column names (`LNKID`→`id`, `LNKSUID`→`supplier_id`, `LNKPNID`→`part_id`, `LNKVendorPN`→`supplier_pn`, `LNKVendorDesc`→`supplier_desc`, `LNKLeadtime`→`lead_time`, `LNKChoice`→`preference`, `LNKUse`→`is_active`, etc.); drop obsolete columns (`LNKMFRID`, `LNKMFRPNID`, `LNKUNID`, `LNKToPNID`, `LNKAtQty`, `LNKCurrentCost`, `LNKRFQDate`); add `mfg_part` table for manufacturer part records; add `is_supplier`/`is_manufacturer` role flags to `supplier`; update config helpers, models, handlers, templates, and schema docs; add test + prod migration scripts with backup and validation ([#225](https://github.com/Jolls/arx-legacy/issues/225))
- parts_master_go: rename `supplier` → `company` and `supplier_attachment` → `company_attachment`; manufacturers and distributors share one table distinguished by role flags; update all FK constraint names, config helpers (`CompanyTable`, `CompanyAttachmentsTable`), handlers, `_test.sql`, `triggers.sql`, and schema docs; fix deferred trigger bodies that still referenced `dbo.LNK`/`LNKSUID`/`dbo.supplier` ([#225](https://github.com/Jolls/arx-legacy/issues/225))

## [0.3.34] - 2026-05-23
### Added
- parts_master_go: add price CRUD — create, edit (deactivates old row + inserts new), deactivate, activate; add `effective_date` column for price history; replace unique constraint with filtered index (active rows only) so inactive rows serve as history ([#310](https://github.com/Jolls/arx-legacy/issues/310))

## [0.3.33] - 2026-05-22
### Changed
- both apps: rename `Tests` table → `test_definition` (and `Tests_Test` → `test_definition_Test`); update `StepsTable()` config helper, DDL, schema diagram, CLAUDE.md ([#215](https://github.com/Jolls/arx-legacy/issues/215))

## [0.3.32] - 2026-05-22
### Changed
- parts_master_go: rename `PNType` → `category` (CHECK-constrained: ASM/BUY/DWG/DOC/FORM/MFG/RAW/SVC/TOOL); add `has_bom` BIT column as explicit BOM capability driver; rename 5 `PN` columns to snake_case (`PNPartNumber`→`part_number`, `PNTitle`→`title`, `PNDetail`→`detail`, `PNStatus`→`status`, `PNActive`→`active`); update all queries, models, templates, and `named_queries` data (schema version 2)

## [0.3.31] - 2026-05-22
### Added
- both apps: embed user-facing release notes in binary; `/whats-new` route; "new version" banner in layout; release notes replace changelog on settings page ([#295](https://github.com/Jolls/arx-legacy/issues/295))

## [0.3.30] - 2026-05-22
### Added
- test_records_go: add image gallery to record detail and print views ([#208](https://github.com/Jolls/arx-legacy/issues/208))

## [0.3.29] - 2026-05-22
### Added
- test_records_go: add print/PDF export view for test records ([#204](https://github.com/Jolls/arx-legacy/issues/204))

## [0.3.28] - 2026-05-22
### Added
- parts_master_go: capture part revision at time of order — `POL.POLRev VARCHAR(10) NULL` wired up on INSERT and UPDATE; server-side fallback looks up `PN.revision` when POLPNID is set and form field is blank
- parts_master_go: `APIPartSearch` now returns `revision` field; PO edit autocomplete auto-fills Rev on part selection
- parts_master_go: Rev column added to PO detail, edit form, and print views
- SQL: add `POLRev VARCHAR(10) NULL` to `po_items.sql` DDL; migration: `ALTER TABLE dbo.POL ADD POLRev VARCHAR(10) NULL`
### Changed
- parts_master_go: PO print page auto-names PDF to `<PO Number> <SupplierCode>` via `<title>` tag
- parts_master_go: print button opens PO folder in Explorer after marking printed (`POST /po/{id}/open-folder`), creating folder if it doesn't exist
- parts_master_go: suppress browser URL/date headers from PO print output via `@page { margin: 0 }`
### Fixed
- parts_master_go: fix PO creation failure on tables with triggers — replace `OUTPUT INSERTED.ID` with combined INSERT + `SCOPE_IDENTITY()` batch
- closes #220

## [0.3.27] - 2026-05-21
### Added
- parts_master_go: add BOM rollup cost button on BOM tab — `POST /part/{id}/rollup-cost` computes `SUM(PNCurrentCost * PLQty)` for direct components and writes to `PN.PNLastRollupCost` + new `PN.PNLastRollupAt`
- parts_master_go: add Unit Cost column to BOM table (PNCurrentCost per component)
- SQL: add `PN.PNLastRollupAt DATETIME NULL` column (NULL = never run, paired with existing `PNLastRollupCost`)

## [0.3.26] - 2026-05-21
### Added
- SQL: add NOT NULL + FK constraints to LNK, PL, POL, PO, price, supplier, CN, Forms, Tests, TestRecords, TestResults; migration scripts in `SQL/migrate_add_constraints_parts.sql` and `SQL/migrate_add_constraints_tests.sql`
- SQL: add missing DEFAULT constraints for `supplier.is_active`, `supplier.SUNumOfLNKs`, `supplier.SUNumOfPOs`, `price.pack_size`
- Both apps: add cross-app navigation link in header (Parts Master ↔ Test Records); configurable via `PM_URL` / `TR_URL` env vars, defaulting to localhost ports
### Changed
- SQL: rename all auto-generated constraint names to explicit `DF_table_column` / `UQ_table_column` conventions; rename script in `SQL/rename_constraints.sql`
- SQL: update all DDL reference files with explicit CONSTRAINT names, NOT NULL, and FK declarations; remove resolved TODO comments
### Fixed
- parts_master_go: fix nil panic on new supplier form — `{{if not .Contacts}}` instead of `{{if eq (len .Contacts) 0}}`
- test_records_go: replace `serial_number + 0` sort trick with `TRY_CAST(serial_number AS INT)` in RecordsList and RecordDetail prev/next queries

## [0.3.25] - 2026-05-21
### Added
- Add `arxlib/urlutil/urlutil_test.go` — first unit test suite; covers all 9 urlutil functions
### Changed
- SQL: migrate `PN.PNLastRollupCost` from `VARCHAR(255)` to `DECIMAL(16,8) NULL`; NULL = no rollup ever run
### Fixed
- SQL: add `NOT NULL DEFAULT 0` to `PL.PLItem` and `PL.PLQty`; fixes NULL scan error on where-used page
- Fix `SafePathSegments` to correctly drop `..` traversal segments (was passing through via `filepath.Base`)

## [0.3.24] - 2026-05-20
### Added
- Both apps: open a Windows console window on startup when `DEBUG_MODE=true` (`console_windows.go`); SQL query logging is now visible without running from a terminal
- Both apps: add `app_config` table (key/value store for DB-side metadata); seed `schema_version = '1'`; add `app_config_Test` variant and update `_test.sql`
- Both apps: add `CheckSchemaVersion` — checks `app_config.schema_version` against `config.ExpectedSchemaVersion` on startup, on settings save, and on Parts/Forms/Records page load; shows a persistent banner if there is a mismatch

## [0.3.23] - 2026-05-20
### Added
- `parts_master_go`: add `PO.date_printed` to model, `fetchPO` SELECT/scan, update handler, detail status bar, and edit form; set automatically via `POST /po/{id}/mark-printed` when print button is clicked
### Changed
- Both apps: link `DEBUG_MODE` to SQL query logging — all `QueryContext`/`QueryRowContext`/`ExecContext`/transaction calls log to terminal when debug mode is on; `parts_master_go` adds wrapper methods; `test_records_go` unifies on `DebugMode` (removes separate `SQLDebug` field)
### Removed
- Schema audit: drop dead columns `supplier.SUWeb`, `supplier.SUContact1`, `Forms.custom_sheets`, `POL.POLRev`, `price.price_type` from DDL; update comments on remaining flagged columns confirming status

## [0.3.22] - 2026-05-19
### Added
- `test_records_go`: prev/next navigation arrows on record view — steps through records in the same form by the same ordering as the records list (serial number descending)
- `test_records_go`: debug mode setting — toggleable in Settings; when on, shows raw step fields panel on record view; persisted in `config/local.tr.json`
### Changed
- Both apps: test mode now toggleable in Settings UI under Developer; persisted in `local.json` which overrides `.env`; confirmation popup warns to close other tabs before switching
- Both apps: remove test mode port switching — each app runs on one port regardless of mode; test mode now only switches table name variants

## [0.3.21] - 2026-05-19
### Removed
- Remove `report_text` field — never used in VBA or Go UI; removed from `Tests` DDL, `test_definition_history` DDL and trigger, all Go handlers, models, templates, and migration script; DB column drop (`ALTER TABLE Tests DROP COLUMN report_text`) to be run separately

## [0.3.20] - 2026-05-19
### Changed
- DB migration: VBA `ArchiveTest` rows moved from `Tests` into `test_definition_history`; all definition change history now consolidated in one table and surfaced in the form definition timeline UI
- `SQL/migrate_vba_archive_to_history.sql`: migration script with pre-flight checks, `_Test` and prod steps, backup tables, and cleanup placeholders (section 4 deferred — archive rows and column drops pending)
### Removed
- `SQL/_test.sql`: remove conditional guard on `test_definition_history_Test` recreate — table is now permanent
- `test_records_go`: remove Calc P/F column from read-only record view — stored `pass_fail` is the source of truth; live spec comparison deferred to a future feature
- `TestRecord` xlsm: remove `Revision` column from `tbl_NewTests` test modification sheet

## [0.3.19] - 2026-05-18
### Removed
- `TestRecord` VBA: remove `ArchiveTest` mechanism — test definition history is now handled entirely by the `trg_Tests_history` DB trigger writing to `test_definition_history`; removes `ArchiveTest` sub, `Call ArchiveTest` call site, revision increment logic, and `Revision` column from the `Tests` SELECT query
### Changed
- Both apps: `PM_PORT`/`TR_PORT` and `PM_TEST_PORT`/`TR_TEST_PORT` env vars allow all four ports to be configured in a single shared `.env` file; falls back to `PORT`/`TEST_PORT` for backwards compatibility
- Both apps: app-specific local config files (`config/local.pm.json`, `config/local.tr.json`) prevent each app from clobbering the other's settings when run from the same folder
- `test_records_go`: `max_subbatch_result` named query refined — joins `TestRecords` to filter by `record_date <= @record_date`, preventing later batches from inflating the max when editing historical records

## [0.3.18] - 2026-05-18
### Added
- `parts_master_go`: Add BOM editing — GET `/part/{id}/bom/edit` renders an editable table; POST `/part/{id}/bom` saves changes (add rows, update item#/qty, delete rows) in one transaction; part number typeahead reused from PO line items; "Edit BOM" button added to the read-only BOM view
- `parts_master_go`: `TEST_PORT` env var allows prod and test mode to run simultaneously on different ports
- `test_records_go`: Form definition editor — drag-and-drop row reordering (SortableJS), add new test rows, hide checkbox on heading rows, hide applies to all row types
- `test_records_go`: Named queries — live re-resolution of `{id}` cross-step tokens on the edit page without a save/reload cycle; auto-fill single-result queries trigger P/F immediately; open-link icon for LOCAL: file results; `{form.id}`, `{form.pnid}`, `{form.pn}` tokens added; named query errors now surface in the UI instead of silently leaving the field stuck
- `test_records_go`: Add `pn_primary_attachment` and `form_primary_attachment` named queries using `PN.PNFILIDPrimary` for primary attachment lookup
- `test_records_go`: Add named queries — `recent_serial_numbers_for_form` (last 20 SNs for a form by date), `max_subbatch_result` (max integer result for a test step capped at record date), `bom_pn_by_item` changed to `list`
- `test_records_go`: `result_type = 'multi'` on named queries renders a checkbox list; selected values stored comma-delimited; includes "— Other —" for custom entries
- `test_records_go`: Formula evaluation in `default_result` — expressions like `{113} + {116}` auto-compute live on the edit page; computed inputs are readonly and highlighted blue
- `test_records_go`: `pf_type = 'comment'` always passes regardless of value
- `test_records_go`: `spec_nom` syntax lint in form definition editor — flags missing `@` on named query params on blur
- `test_records_go`: `TEST_PORT` env var allows prod and test mode to run simultaneously on different ports
### Changed
- `test_records_go`: Definition history timeline collapses to one dot per calendar day

## [0.3.17] - 2026-05-16
### Added
- Both apps now display proper branded icons in the system tray and browser tab
- `parts_master_go`: Arx single-gear icon (Arx-32.png embedded as systray ICO and favicon)
- `test_records_go`: Arx Assemblies double-gear icon (Arx-Assemblies-32.png embedded as systray ICO and favicon)
- `icons/` folder added to repo with SVG sources and PNG rasters at 16/32/64/128/256/512/1024px

## [0.3.16] - 2026-05-16
### Added
- Add `trg_FIL_part_count` trigger on `FIL` to maintain `PN.PNFILLinks` (active rows only)
- `SQL/_test.sql`: add `trg_FIL_Test_part_count`, combined FIL+POL recalibration
### Changed
- `PartsMaster/Part.cls`: convert FIL hard-delete to soft-delete; add `is_active=1` filter to `BuildFileLinkCollection` and `NumFileLinksViaSQL`; remove `UpdateNumFileLinks` (trigger owns count)
- `FIL.FILPNID` migrated from VARCHAR(255) to INT NOT NULL with FK constraint to PN.PNID
- Document all 4 triggers (+ 4 test variants) in `SQL/SCHEMA.md`, `SQL/FIL.sql`, `SQL/part_number.sql`, `CLAUDE.md`

## [0.3.15] - 2026-05-16
### Added
- Add `trg_FIL_part_count` trigger on `FIL` to maintain `PN.PNFILLinks` (active rows only, handles VARCHAR→INT FILPNID via TRY_CAST)
- `SQL/_test.sql`: add `trg_FIL_Test_part_count`, combine FIL+POL recalibration into one update
### Changed
- `PartsMaster/Part.cls`: convert FIL hard-delete to soft-delete (`UPDATE SET is_active=0`); add `is_active=1` filter to `BuildFileLinkCollection` and `NumFileLinksViaSQL`; remove `UpdateNumFileLinks` (trigger owns the count)
- Document in `SQL/SCHEMA.md`, `SQL/FIL.sql`, `SQL/part_number.sql`, and `CLAUDE.md`

## [0.3.14] - 2026-05-16
### Added
- Add `trg_POL_part_count` trigger on `POL` to maintain `PN.PNPOLinks` after any INSERT/UPDATE/DELETE
- `SQL/_test.sql`: add `trg_POL_Test_part_count` on `POL_Test` and recalibrate `PN_Test.PNPOLinks` in snapshot
### Changed
- Document in `SQL/SCHEMA.md`, `SQL/po_items.sql`, `SQL/part_number.sql`, and `CLAUDE.md`

## [0.3.13] - 2026-05-16
### Changed
- Document DB triggers in `SQL/SCHEMA.md` (new Triggers section), `SQL/LNK.sql`, `SQL/PO.sql`, and `CLAUDE.md`

## [0.3.12] - 2026-05-16
### Changed
- `POCreate` and `POUpdate` handlers wrapped in `db.BeginTx` transactions — PO header, line items, and total update now commit atomically or roll back together
- `POUpdate`: resolve PO ID once before new-line loop instead of per-row
### Fixed
- All DB calls in both handlers now check and surface errors (previously silently discarded)

## [0.3.11] - 2026-05-16
### Added
- Add `SQL/triggers.sql`: DB triggers `trg_LNK_supplier_count` and `trg_PO_supplier_count` keep `supplier.SUNumOfLNKs` / `SUNumOfPOs` accurate after any LNK or PO write, from any client
- `SQL/_test.sql`: recreate equivalent triggers on `_Test` tables after snapshot; recalibrate copied counts
### Changed
- `SQL/supplier.sql`: update comment — counts are now maintained by triggers, not the application
### Removed
- `PartsMaster/LNKs.bas`: remove `UpdateSUNumOfLNKs` (was querying `LNK_Test` against prod, overwriting the correct trigger value with a stale count)

## [0.3.10] - 2026-05-16
### Added
- New `arxlib/` shared Go module: `db` (Connect), `urlutil` (IsHTTPURL, IsLocalFile, LocalFileURL, FileIcon, SafePathSegments, etc.), `folderpick` (PowerShell folder picker)
- Go workspace (`go.work`) links arxlib, parts_master_go, test_records_go
### Changed
- Both apps now delegate duplicate helpers to arxlib; local db/db.go are thin wrappers

## [0.3.9] - 2026-05-16
### Added
- New `test_records_go/` Go app: port of `test_records/` Ruby/Sinatra app to Go
- Same chi/systray/go:embed/go-mssqldb stack as `parts_master_go`; port 4569
- Routes: `/` (forms list), `/forms/{id}/records` (WIP filter), `/records/{id}` (detail with hierarchical test results, p/f badges, image hover preview, LOCAL: file links)
- File serving: `/local/*` (DOC_CONTROL_ROOT), `/images/*` (IMAGE_ROOT, auto-.PNG)
- Settings page with DB connection, IMAGE_ROOT, DOC_CONTROL_ROOT, browse-folder picker
- Test-mode table variants: Forms/Forms_Test, TestRecords/TestRecords_Test, Tests/Tests_Test, TestResults/TestResults_Test
- Updated CLAUDE.md: both Go apps documented, test-mode table expanded

## [0.3.8] - 2026-05-15
### Added
- Supplier edit form: live contact details panel (phone, email, city) below default contact dropdown, updates on selection change
- Supplier detail view: dedicated "Default Contact Information" section showing name (linked), phone, email, city joined from CN
### Changed
- SUCity removed from Go model, queries, forms, and templates; supplier search API now joins CN for city
- Added TODO notes on SUWeb and SUContact1 for future removal (superseded by attachments and CN respectively)
### Removed
- Dropped unused supplier columns: SUFollowup, SUCode, SUCurDedExRate, SUCurExRate, SUCURID, SUCurReverse, SUNoPhonePrefix, SUContact2, SUDateLast, SUAccount, SUTerms, SUFedTaxID, SUStateTaxID, SUEMail2, SUZipcode, SUState, SUCity (confirmed absent from Go app and VBA codebase)

## [0.3.7] - 2026-05-15
### Added
- Added DEFAULT values to LNK.LNKUse, LNKChoice, LNKCurrentCost; PO.is_active; FIL.order_id
- Added new columns: supplier.SUZipcode/SUState, POL.POLRev, price.price_type
- Added schema_diagram.md ER diagram (new file)
- PO.sql: added CREATE SEQUENCE DDL for PO_Number_Seq
### Changed
- SQL schema cleanup: VARCHAR expansions (FIL, CN, PO, POL), DATE→DATETIME on date_modified/CNDateModified/PNDateModified, DEFAULT GETDATE() on date columns
- Diagram updated: supplier_attachment entity and relationships added
- TODO annotations: unsafe changes flagged with verification queries; unused columns flagged (supplier currency fields, SUFollowup, SUCode, SUNoPhonePrefix, PO.date_printed)

## [0.3.6] - 2026-05-15
### Added
- Part attachments: soft-delete (is_active flag); Delete button with confirm on attachments tab
- Supplier attachments: default attachment (primary_attachment_id on supplier table); star/Set UI matches parts
### Changed
- Shared helpers: softDeleteAttachment + setPrimaryAttachment in handlers/attachments.go used by both
### Fixed
- Part attachments: fixed PartSetPrimaryAttachment to use proper int parameters
- Fixed `not` template function to accept any type instead of requiring bool (was crashing notes_select)

## [0.3.5] - 2026-05-15
### Added
- Suppliers: new Attachments subtab for files and URLs (SUFIL / SUFIL_Test tables)
- Settings: SUPPLIER_FILES_ROOT path field with Browse button (falls back to DOC_CONTROL_ROOT if blank)
- File serving: /supplier-local/* and /supplier-local-dir/* routes for supplier file access

## [0.3.4.2] - 2026-05-14
### Added
- CSS: .form-input.input-invalid style for red border on invalid typeahead fields
### Changed
- PO edit: supplier and receiver typeahead now validates on blur and blocks save if no valid selection made
- PO new/edit: supplier and receiver are required fields; empty submission blocked with error banner
- Settings: version displayed as "Arx Parts Master vX.Y.Z"
- AppVersion constant in config.go drives both settings display and static asset cache-busting URL
### Fixed
- PO new: fixed broken JS caused by {{len .POItems}} on nil — all JavaScript now initializes correctly

## [0.3.4] - 2026-05-14
### Removed
- Removed parts_master_web (Ruby/Sinatra app) — superseded by parts_master_go

## [0.3.3] - 2026-05-14
### Added
- Cache-busting ?v= query string on static assets to force browser refresh after rebuild
### Changed
- Settings: Default Receiver dropdown now shows suppliers (not contacts) since receiver_id is a supplier ID
- Settings: PO default contact/receiver dropdowns now inside form so they save correctly
- Filter performance: replaceChildren replaces show/hide loop — INP drops from 2000ms to 40ms
- Filter: cell text cached at page load (initRows) — no DOM reads per keystroke
- CSS: contain:layout style on .table-wrapper isolates table repaints from page gradient/shadow
### Fixed
- Fixed supplier edit template error (not on []ContactSummary — use len check instead)

## [0.3.2] - 2026-05-14
### Changed
- templates/ and static/ embedded into binary via go:embed — distribute exe only, no supporting folders required
- config/local.json and .env still read from the exe's working directory at runtime

## [0.3.1] - 2026-05-14
### Added
- Settings page: DB connection fields (server, name, user, password) and file path overrides editable in UI
### Changed
- DB password removed from .env — stored only in gitignored config/local.json; app prompts for it on first run
- All app routes redirect to /settings when no database connection is active (RequireAuth middleware)
- Auto-reconnects on startup if local.json contains a saved password
- Backward compat: existing DATABASE_DSN in .env is parsed to extract server/db/user (password still required via UI)

## [0.3.0] - 2026-05-14
### Added
- Added parts_master_go: full Go port of parts_master_web
- Standalone Windows .exe — no Ruby/gems required
- System tray icon with Open/Quit; auto-opens browser on launch
- All read views: parts, suppliers, contacts, purchase orders, BOM, where-used, attachments, pricing, order history
- All edit/create/delete forms: parts, suppliers, contacts, purchase orders with line items
- PO sequence number, folder creation, duplicate, print, note, folder browser
- Local file and directory serving with path-traversal protection
- Supplier/part/contact search API endpoints for PO edit autocomplete
- CSS custom properties in static/app.css for easy retheme; JS in static/app.js

## [0.2.61] - 2026-05-08
### Changed
- Added changelog update instructions to CLAUDE.md

## [0.2.60] - 2026-05-08
### Changed
- PO folder name appends -testmode suffix when running in test mode

## [0.2.59] - 2026-05-08
### Added
- New PO creation auto-creates folder in PO_FOLDER_ROOT named "<number> <SUSupplierCode>"
### Changed
- PO folder tab replaces Open Folder button; folder listing shows PO header and sub-tabs

## [0.2.58] - 2026-05-08
### Added
- Added PO folder subtab: GET /po/:id/folder serves directory listing from PO_FOLDER_ROOT
### Changed
- Folder lookup matches any directory starting with the PO number (e.g. "4309 Acme")

## [0.2.57] - 2026-05-08
### Added
- Duplicate PO: added "Duplicate PO" button on PO detail/edit view; pre-fills new PO form with supplier, ship-to, line items, and costs from the source PO

## [0.2.56] - 2026-05-08
### Added
- Attachment CRUD: add, edit, and set-primary attachment actions now work on the part attachments tab

## [0.2.55] - 2026-05-08
### Added
- Folder attachments: LOCAL:path\to\folder\ syntax opens a server-side directory listing with file links and a Copy Path button

## [0.2.54] - 2026-05-08
### Fixed
- Fixed assign_po_fields writing to non-existent columns; supplier/receiver detail fields (address, email, phone, etc.) now save correctly when creating or editing a PO

## [0.2.53] - 2026-05-08
### Added
- Settings view accessible via gear icon in app header
- Changelog rendered from CHANGELOG.md in settings view

## [0.2.52] - 2026-05-08
### Changed
- PO supplier schema improved

## [0.2.51] - 2026-05-08
### Added
- Added PO_Test number sequence to remove race condition

## [0.2.50] - 2024-07-18
### Fixed
- Updating PO's now refresh PO List table

## [0.2.48] - 2023-08-10
### Changed
- Updated Qty on Parts List to 5 decimal places

## [0.2.48] - 2023-07-21
### Added
- Added Internal Notes to PO_Test Form

## [0.2.47] - 2023-07-21
### Changed
- Creating new Contact doesn't prompt for "SUID" anymore, prompts for "Supplier"

## [0.2.46] - 2023-07-21
### Fixed
- Fixed "Update Source Costs" where it would only go to a few decimals

## [0.2.45] - 2023-05-25
### Fixed
- Fixed re/deactivate on PN and CN tables

## [0.2.44] - 2023-02-07
### Fixed
- Fixed bug on double-click date in PO (vartypecheck error)

## [0.2.43] - 2023-02-03
### Changed
- Reduced min PO items from 5 to 1

## [0.2.42] - 2023-02-03
### Changed
- Refactored Link creation and viewing

## [0.2.41] - 2023-02-02
### Fixed
- Fixed issue with new contact creation
### Added
- Added button to update associated supplier for contact

## [0.2.40] - 2023-02-02
### Fixed
- Fixed Part Info dbl-click on Supplier bug

## [0.2.39] - 2023-02-01
### Added
- Added Discount Qty for parts onto Parts List

## [0.2.38] - 2023-01-30
### Fixed
- Fixed bug with adding Part Link to preexisting file from Doc Control

## [0.2.37] - 2023-01-27
### Changed
- Add Release Notes now had default incremented version

## [0.2.36] - 2023-01-27
### Fixed
- Pricing List now handles "Cancel" or "X" on both popups

## [0.2.35] - 2023-01-26
### Added
- Expanding BOM Item now shows Ext Cost with Links

## [0.2.34] - 2023-01-25
### Changed
- minor cleanup and refactor

## [0.2.33] - 2023-01-19
### Added
- Doubleclick on File now opens location of file in FileExplorer

## [0.2.32] - 2023-01-19
### Changed
- Assy cost now updates upon updating. also upon refreshing

## [0.2.31] - 2023-01-19
### Fixed
- Fixed where export/backup to csv was only doing limited columns

## [0.2.30] - 2023-01-03
### Added
- Initial draft release of Quanity Pricing

## [0.2.25] - 2022-12-28
### Changed
- Purchase History refreshes every time you access it now

## [0.2.24] - 2022-12-28
### Fixed
- Fixed issue on double-clicking merged cells; Contact issue, PO Inactivate button
### Added
- ADDED Ext. Costs and FIL Links to Parts List

## [0.2.23] - 2022-11-03
### Changed
- Updated dbcharlimit to include more supplier stuff

## [0.2.22] - 2022-10-29
### Changed
- Updated PO Form to use Supplier/Contact objects properly

## [0.2.21] - 2022-10-22
### Changed
- Updated supplier stuff to use the supplier object more

## [0.2.20] - 2022-10-20
### Removed
- Removed QuerySUInfo in favor of using Supplier Object

## [0.2.19] - 2022-10-15
### Changed
- admin Columns now autohide based on userConfig

## [0.2.18] - 2022-10-15
### Fixed
- Fixed bug on PO creation not saving order date

## [0.2.17] - 2022-10-15
### Changed
- Made default contact more robust on Supplier sheet

## [0.2.16] - 2022-10-14
### Changed
- Improved sqlExecute logging

## [0.2.15] - 2022-10-14
### Added
- Added admin mode to release notes

## [0.2.14] - 2022-10-14
### Added
- Added Copy Link to Part Info. So now you can select a link, hit that button to copy it to clipboard for ease of opening in other applications (or attaching to emails)

## [0.2.13] - 2022-10-11
### Added
- sqlExecute updates and added release note functionality

## [0.2.12] - 2022-10-02
### Fixed
- Fixed minor release_notes bug

## [0.2.11] - 2022-10-02
### Changed
- Replaced Supplier Info with Default Contact info

## [0.2.10] - 2022-10-01
### Added
- Added prompt to link new Contact with Supplier

## [0.2.9] - 2022-09-30
### Added
- Solo and Bulk methods to add Part to Parts List

## [0.2.8] - 2022-09-29
### Added
- Added ability to replace part on BOM with new part

## [0.2.7] - 2022-09-23
### Added
- Added ability to add HTTP link to Part via clipboard

## [0.2.6] - 2022-09-17
### Changed
- Updated Logging table and columns to new schema

## [0.2.5] - 2022-09-17
### Fixed
- Fixed column name bug

## [0.2.4] - 2022-09-15
### Added
- added release notes to database and Show Release Notes button to UI/Settings

## [0.2.3] - 2022-09-15
### Fixed
- Fixed bug where you couldn't add a PO Line Item if Line Item had no assigned supplier in PartInfo

## [0.2.2] - 2022-09-15
### Fixed
- Fixed bug where when creating new Supplier it didn't filter onto the supplier

## [0.2.1] - 2022-09-15
### Changed
- When adding new File/Link it will auto-increment the Order

## [0.2.0] - 2022-09-15
### Added
- Initial test release
