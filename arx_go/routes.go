package main

import (
	"io/fs"
	"net/http"
)

func buildRouter(h *Handler) (http.Handler, []registeredRoute) {
	b := newRouteBuilder()

	withAuth := chain(h.RequireAuth)
	withAdmin := chain(h.RequireAuth, h.RequireAdmin)
	withAdminJSON := chain(h.RequireAuth, h.RequireAdminJSON)
	withAdminOnceConnected := chain(h.RequireAdminOnceConnected)

	open := b.group(nil)
	authed := b.group(withAuth)
	admin := b.group(withAdmin)
	adminJSON := b.group(withAdminJSON)
	adminOnce := b.group(withAdminOnceConnected)

	// Static assets under /static/<tab>/, plus /static/shared/ for cross-tab assets (icons, nav CSS/JS).
	subStatic, _ := fs.Sub(staticFS, "static")
	staticHandler := http.StripPrefix("/static/", http.FileServer(http.FS(subStatic)))
	b.handleWildcard(http.MethodGet, "/static/", nil, staticHandler.ServeHTTP, h.NotFound)

	// Always accessible — no DB connection required.
	open.get("/login", h.LoginGet)
	open.post("/login", h.LoginPost)
	open.post("/logout", h.Logout)
	// GET/POST /settings stay reachable during first-run setup (no DB connected) and
	// while the connection is broken. Once connected, a logged-in user sees the full
	// page (it also hosts My Preferences) and POST is admin-only: it rewrites the DB
	// connection (#106). A signed-out caller on a connected instance (#401) gets a
	// connection-only page: the target (server/name/user) is read-only and shown only
	// so they can see what is configured, file paths are hidden, and saving needs a
	// typed password. That narrows #781/#748 on purpose; see AllowSignedOutConnection.
	b.group(chain(h.AllowSignedOutConnection)).get("/settings", h.Settings)
	b.group(chain(h.RequireConnectionEditor)).post("/settings", h.SettingsSave)
	open.get("/whats-new", h.WhatsNew)
	// Reachable unauthenticated only during first-run setup or a broken connection
	// (not for signed-out users on a live one, unlike /settings), since it spawns a native folder-picker dialog and an
	// unauthenticated GET on a connected instance would be a local DoS/nuisance (#757).
	// That means admin-only once connected too (#106) — its only callers are the
	// File Paths pickers on the Connection tab, which is now admin-only, so leaving
	// it on RequireAuthOnceConnected would let a non-admin with no Connection UI
	// still pop a native dialog on the host.
	adminOnce.get("/api/browse-folder", h.APIBrowseFolder)

	// Admin-only routes, plain-text 403 for non-admins. RequireAuth runs first so the
	// session user is on the context. Every admin-only endpoint is declared here or
	// behind RequireAdminOnceConnected above — not gated inside the handler (#120).

	// Shop-wide API credentials (#106)
	admin.post("/settings/digikey", h.SettingsDigiKeySave)

	// User management (Settings → Users tab): a non-admin must not be able to
	// self-grant rights, reset passwords, or deactivate others (#750).
	admin.post("/settings/users", h.SettingsUsersCreate)
	admin.post("/settings/users/{userID}/password", h.SettingsUsersResetPassword)
	admin.post("/settings/users/{userID}/toggle-active", h.SettingsUsersToggleActive)
	admin.post("/settings/users/{userID}/toggle-approve", h.SettingsUsersToggleApprove)
	admin.post("/settings/users/{userID}/toggle-approve-records", h.SettingsUsersToggleApproveRecords)
	admin.post("/settings/users/{userID}/toggle-admin", h.SettingsUsersToggleAdmin)

	// Data backup: a full export of every table (#106)
	admin.get("/settings/backup", h.SettingsBackup)

	// Data diagnostics (Settings → Utilities): row counts and data-quality stats
	// across every table (#106), each run on its own (#677)
	admin.get("/settings/utilities", h.UtilitiesReport)
	admin.get("/settings/utilities/{key}", h.UtilityRun)

	// Admin-only routes, JSON 403 for non-admins: the Settings page parses every
	// response from these with r.json().

	// Named Queries editor (Settings → Named Queries tab). Admin-only because save
	// persists SQL that execQuery later runs and test runs caller-supplied SQL;
	// isSafeQuery blocks writes but not reads, so any user could otherwise SELECT
	// from any table (#103). Saving is per-row, not a bulk table submit.
	adminJSON.post("/settings/named-queries/save", h.SettingsNamedQueryRowSave)
	adminJSON.post("/settings/named-queries/test", h.SettingsNamedQueryTest)

	// All other routes require a live database connection.

	// Configuration tab saves (Settings → Configuration: attachment categories,
	// categories, part numbering, company logo). Behind auth because these mutate
	// shop-wide app_config that affects data integrity (#771).
	authed.post("/settings/attachment-categories", h.SettingsAttachmentCategoriesSave)
	authed.post("/settings/categories", h.SettingsCategoriesSave)
	authed.post("/settings/part-numbering", h.SettingsPartNumberingSave)
	authed.post("/settings/company-logo", h.SettingsCompanyLogoSave)
	authed.post("/settings/company-logo/remove", h.SettingsCompanyLogoRemove)

	// Per-user preferences (Settings → My Preferences tab; PO defaults — issue #463)
	authed.post("/settings/preferences", h.SettingsPreferencesSave)
	authed.post("/settings/accent-color", h.SettingsAccentColorSave)
	authed.post("/settings/default-route", h.SettingsDefaultRouteSave)
	authed.post("/settings/timezone", h.SettingsTimezoneSave)

	// Local file serving (Parts Master)
	b.handleWildcard(http.MethodGet, localFiles.filePrefix+"/", withAuth, h.serveRootFile(localFiles), h.NotFound)
	b.handleWildcard(http.MethodGet, localFiles.dirPrefix+"/", withAuth, h.serveRootDir(localFiles), h.NotFound)
	b.handleWildcard(http.MethodPost, localFiles.uploadPrefix+"/", withAuth, h.serveRootDirUpload(localFiles), h.NotFound)
	b.handleWildcard(http.MethodGet, supplierFiles.filePrefix+"/", withAuth, h.serveRootFile(supplierFiles), h.NotFound)
	b.handleWildcard(http.MethodGet, supplierFiles.dirPrefix+"/", withAuth, h.serveRootDir(supplierFiles), h.NotFound)
	b.handleWildcard(http.MethodPost, supplierFiles.uploadPrefix+"/", withAuth, h.serveRootDirUpload(supplierFiles), h.NotFound)

	// Test Records image serving
	b.handleWildcard(http.MethodGet, "/images/", withAuth, h.ServeImage, h.NotFound)

	// Reports (issue #282)
	authed.get("/reports", h.ReportsDashboard)
	authed.get("/reports/spend", h.ReportsSpend)
	authed.get("/reports/yield", h.ReportsYieldPicker)
	authed.get("/reports/failure-modes", h.ReportsFailureModesPicker)
	authed.get("/reports/spend/export-suppliers.csv", h.ReportsSpendBySupplierExportCSV)
	authed.get("/reports/spend/export-parts.csv", h.ReportsSpendByPartExportCSV)

	// Supplier performance and data quality reports (issue #659, RPT-8)
	authed.get("/reports/on-time", h.ReportsOnTime)
	authed.get("/reports/on-time/export.csv", h.ReportsOnTimeExportCSV)
	authed.get("/reports/cycle-time", h.ReportsCycleTime)
	authed.get("/reports/cycle-time/export.csv", h.ReportsCycleTimeExportCSV)
	authed.get("/reports/data-quality", h.ReportsDataQuality)
	authed.get("/reports/data-quality/export-no-attachments.csv", h.ReportsDataQualityNoAttachmentsExportCSV)
	authed.get("/reports/data-quality/export-missing-supplier.csv", h.ReportsDataQualityMissingSupplierExportCSV)
	authed.get("/reports/data-quality/export-stale-rollup.csv", h.ReportsDataQualityStaleRollupExportCSV)

	// Reports dashboard lazy-loaded cards (issue #435).
	authed.get("/api/reports/dashboard/top-failures", h.ReportsDashboardTopFailures)
	authed.get("/api/reports/dashboard/lowest-yield", h.ReportsDashboardLowestYield)
	authed.get("/api/reports/dashboard/stale-wip", h.ReportsDashboardStaleWIP)
	authed.get("/api/reports/dashboard/due-overdue", h.ReportsDashboardDueOverdue)
	authed.get("/api/reports/dashboard/pending-approval", h.ReportsDashboardPendingApproval)
	authed.get("/api/reports/dashboard/below-reorder", h.ReportsDashboardBelowReorder)
	authed.get("/api/reports/dashboard/recent-lots", h.ReportsDashboardRecentLots)
	authed.get("/api/reports/dashboard/recent-builds", h.ReportsDashboardRecentBuilds)
	authed.get("/api/reports/dashboard/recent-activity", h.ReportsDashboardRecentActivity)

	// App root: redirect to each user's configured landing page (issue #282).
	// "/{$}" matches only the exact root path — unlike a bare "/" pattern, it
	// is not a subtree wildcard, so it doesn't swallow unmatched paths that
	// should 404 instead (#319).
	authed.get("/{$}", h.RootRedirect)

	// Parts Master — Parts
	authed.get("/parts", h.PartsList)
	authed.get("/parts/new", h.PartsNew)
	authed.get("/parts/export.csv", h.PartsExportCSV)
	authed.get("/lots", h.AllLots)
	authed.get("/units", h.AllUnits)
	authed.get("/builds", h.AllBuilds)
	authed.get("/find", h.Find)
	authed.post("/parts", h.PartsCreate)
	authed.get("/part/{id}", h.PartDetail)
	authed.get("/part/{id}/summary", h.PartDetail)
	authed.get("/part/{id}/details", h.PartDetails)
	authed.get("/part/{id}/edit", h.PartEdit)
	authed.get("/part/{id}/duplicate", h.PartDuplicate)
	authed.post("/part/{id}", h.PartUpdate)
	authed.get("/part/{id}/bom", h.PartBOM)
	authed.get("/part/{id}/bom/edit", h.PartBOMEdit)
	authed.get("/part/{id}/bom/export.csv", h.BOMExportCSV)
	authed.post("/part/{id}/bom", h.PartBOMSave)
	authed.post("/part/{id}/bom/preview", h.PartBOMPastePreview)
	authed.post("/part/{id}/rollup-cost", h.PartRollupCost)
	authed.get("/part/{id}/create-rfqs", h.PartCreateRFQs)
	authed.post("/part/{id}/create-rfqs", h.PartCreateRFQsConfirm)
	authed.get("/part/{id}/build-cost", h.PartBuildCost)
	authed.get("/part/{id}/where-used", h.PartWhereUsed)
	authed.get("/part/{id}/attachments", h.PartAttachments)
	authed.post("/part/{id}/attachments", h.PartAttachmentCreate)
	authed.post("/part/{id}/attachments/{attID}", h.PartAttachmentUpdate)
	authed.post("/part/{id}/primary_attachment", h.PartSetPrimaryAttachment)
	authed.post("/part/{id}/attachments/{attID}/delete", h.PartAttachmentDelete)
	authed.get("/attachments/where-used", h.AttachmentWhereUsed)
	authed.get("/api/part/{id}/attachment-name", h.APIPartAttachmentName)
	authed.post("/api/part/{id}/paste-attachment", h.APIPartPasteAttachment)
	authed.post("/api/part/{id}/attachments/{attID}/paste-attachment", h.APIPartPasteAttachmentReplace)
	authed.post("/api/part/{id}/attachments/{attID}/generate-thumbnail", h.APIPartGenerateThumbnail)
	authed.get("/part/{id}/orders", h.PartOrders)
	authed.get("/part/{id}/records", h.PartRecords)
	authed.get("/api/part/{id}/records/rows", h.PartRecordsRows)
	authed.get("/part/{id}/price-history", h.PartPriceHistory)
	authed.get("/part/{id}/transactions", h.PartTransactions)
	authed.post("/part/{id}/adjust-stock", h.PartStockAdjust)
	authed.get("/part/{id}/build", h.PartBuild)
	authed.post("/part/{id}/build", h.PartBuildCreate)
	authed.get("/part/{id}/lots", h.PartLots)
	authed.get("/part/{id}/lots/{lotID}", h.PartLotTrace)
	authed.get("/part/{id}/lots/{lotID}/edit", h.LotEdit)
	authed.post("/part/{id}/lots/{lotID}", h.LotUpdate)
	authed.get("/api/part/{id}/lots/{lotID}/records/rows", h.LotRecordsRows)
	authed.get("/api/part/{id}/lots/{lotID}/sources", h.APILotSources)
	authed.get("/popout/part/{id}/where-used", h.PopoutPartWhereUsed)
	authed.get("/popout/part/{id}/lots/{lotID}/consumers", h.PopoutLotConsumers)
	authed.get("/popout/unit/{id}", h.PopoutUnit)
	authed.get("/popout/build/{id}", h.PopoutBuild)
	authed.get("/popout/part/{id}/thumb", h.PopoutPartThumb)
	authed.get("/popout/part/{id}/attachments", h.PopoutPartAttachments)
	authed.get("/popout/part/{id}/below-min", h.PopoutPartBelowMin)
	authed.get("/popout/part/{id}/stock", h.PopoutPartStock)
	authed.get("/popout/part/{id}/bom-component", h.PopoutPartBOMComponent)
	authed.get("/popout/supplier/{id}", h.PopoutSupplier)
	authed.get("/popout/po/{id}", h.PopoutPO)
	authed.get("/popout/contact/{id}", h.PopoutContact)
	authed.get("/part/{id}/units", h.PartUnits)
	authed.get("/part/{id}/units/new", h.UnitNew) // before {unitID}
	authed.post("/part/{id}/units", h.UnitCreate)
	authed.get("/part/{id}/units/{unitID}", h.PartUnitTrace)
	authed.get("/part/{id}/units/{unitID}/edit", h.UnitEdit)
	authed.post("/part/{id}/units/{unitID}", h.UnitUpdate)
	authed.get("/api/part/{id}/units/{unitID}/records/rows", h.UnitRecordsRows)
	authed.get("/part/{id}/pricing", h.PartPricing)
	authed.get("/part/{id}/pricing/new", h.PriceNew)
	authed.post("/part/{id}/pricing", h.PriceCreate)
	authed.post("/part/{id}/pricing/preferred", h.PricePreferred)
	authed.get("/part/{id}/pricing/{priceID}/edit", h.PriceEdit)
	authed.post("/part/{id}/pricing/{priceID}", h.PriceUpdate)
	authed.post("/part/{id}/pricing/{priceID}/deactivate", h.PriceDeactivate)
	authed.post("/part/{id}/pricing/{priceID}/activate", h.PriceActivate)
	authed.post("/part/{id}/pricing/{priceID}/delete", h.PriceDelete)
	authed.get("/part/{id}/mfg-parts", h.PartMfgParts)
	authed.post("/part/{id}/mfg-parts", h.MfgPartCreate)
	authed.get("/part/{id}/mfg-parts/{mid}/edit", h.MfgPartEdit)
	authed.post("/part/{id}/mfg-parts/{mid}", h.MfgPartUpdate)
	authed.post("/part/{id}/mfg-parts/{mid}/delete", h.MfgPartDelete)
	authed.get("/part/{id}/suppliers", h.PartSourcing)
	authed.post("/part/{id}/suppliers", h.SupplierPartCreate)
	authed.post("/part/{id}/suppliers/preferred", h.SupplierPartPreferred)
	authed.get("/part/{id}/suppliers/{spID}/edit", h.SupplierPartEdit)
	authed.post("/part/{id}/suppliers/{spID}", h.SupplierPartUpdate)
	authed.post("/part/{id}/suppliers/{spID}/delete", h.SupplierPartDelete)

	// Parts Master — Suppliers / Vendors
	authed.get("/suppliers", h.SuppliersList)
	authed.get("/suppliers/new", h.SuppliersNew)
	authed.post("/suppliers", h.SuppliersCreate)
	authed.get("/supplier/{id}", h.SupplierDetail)
	authed.get("/supplier/{id}/edit", h.SupplierEdit)
	authed.post("/supplier/{id}", h.SupplierUpdate)
	authed.get("/supplier/{id}/parts", h.SupplierParts)
	authed.get("/supplier/{id}/pos", h.SupplierPOs)
	authed.get("/supplier/{id}/parts-ordered", h.SupplierPartsOrdered)
	authed.get("/supplier/{id}/attachments", h.SupplierAttachments)
	authed.post("/supplier/{id}/attachments", h.SupplierAttachmentCreate)
	authed.post("/supplier/{id}/attachments/{attID}", h.SupplierAttachmentUpdate)
	authed.post("/supplier/{id}/attachments/{attID}/delete", h.SupplierAttachmentDelete)
	authed.post("/supplier/{id}/primary_attachment", h.SupplierSetPrimaryAttachment)
	b.handleWildcard(http.MethodGet, "/supplier/{id}/folder/", withAuth, h.SupplierFolderSub, h.SupplierFolder)
	b.handleWildcard(http.MethodPost, "/supplier/{id}/folder-upload/", withAuth, h.SupplierFolderUploadSub, h.SupplierFolderUpload)
	b.handleWildcard(http.MethodGet, "/supplier/{id}/file/", withAuth, h.SupplierFile, h.NotFound)

	// Parts Master — Contacts
	authed.get("/contacts", h.ContactsList)
	authed.get("/contacts/new", h.ContactsNew)
	authed.post("/contacts", h.ContactsCreate)
	authed.get("/contact/{id}", h.ContactDetail)
	authed.get("/contact/{id}/edit", h.ContactEdit)
	authed.post("/contact/{id}", h.ContactUpdate)

	// Parts Master — Purchase Orders
	authed.get("/pos", h.POList)
	authed.get("/pos/new", h.PONew)
	authed.get("/pos/export.csv", h.POsExportCSV)
	authed.post("/pos", h.POCreate)
	// RFQ (issue #270) — an RFQ is a purchase_order with status 'rfq'
	authed.get("/rfqs", h.RFQList)
	authed.get("/api/rfqs/rows", h.RFQRows)
	authed.get("/rfqs/new", h.RFQNew)
	authed.get("/rfq/{id}/add-supplier", h.RFQAddSupplier)
	authed.get("/rfq/{group}/compare", h.RFQCompare)
	authed.post("/rfq/{group}/compare", h.RFQCompareSave)
	authed.post("/rfq/{id}/convert", h.RFQConvert)
	authed.get("/po/{id}", h.PODetail)
	authed.get("/po/{id}/edit", h.POEdit)
	authed.post("/po/{id}", h.POUpdate)
	authed.post("/po/{id}/status", h.POStatusTransition)
	authed.post("/po/{id}/receive", h.POReceive)
	authed.post("/po/{id}/approval", h.POApprovalAction)
	authed.get("/po/{id}/note", h.PONote)
	authed.get("/po/{id}/print", h.POPrint)
	authed.post("/po/{id}/mark-printed", h.POMarkPrinted)
	authed.post("/po/{id}/add-suggestions", h.POAddSuggestions)
	authed.post("/po/{id}/open-folder", h.POOpenFolder)
	authed.post("/po/{id}/import-part-file", h.POImportPartFile)
	authed.get("/po/{id}/duplicate", h.PODuplicate)
	authed.get("/po/{id}/start-rfq", h.POStartRFQ)
	b.handleWildcard(http.MethodGet, "/po/{id}/folder/", withAuth, h.POFolderSub, h.POFolder)
	b.handleWildcard(http.MethodPost, "/po/{id}/folder-upload/", withAuth, h.POFolderUploadSub, h.POFolderUpload)
	b.handleWildcard(http.MethodGet, "/po/{id}/file/", withAuth, h.POFile, h.NotFound)

	// Parts Master — API
	authed.get("/api/suppliers/search", h.APISupplierSearch)
	authed.get("/api/suppliers/{id}/contacts", h.APISupplierContacts)
	authed.get("/api/parts/search", h.APIPartSearch)
	authed.get("/api/parts/next-number", h.PartsNextNumber)
	authed.get("/api/supplier-part", h.APISupplierPN)
	authed.get("/api/digikey/lookup", h.APIDigiKeyLookup)
	authed.get("/api/part/{id}/local-attachments", h.APIPartLocalAttachments)
	authed.get("/api/part/{id}/bom-children", h.APIPartBOMChildren)
	authed.get("/api/parts/rows", h.PartsRows)
	authed.get("/api/suppliers/rows", h.SuppliersRows)
	authed.get("/api/supplier/{id}/po-lines/rows", h.SupplierPOLineRows)
	authed.get("/api/lots/rows", h.AllLotsRows)
	authed.get("/api/units/rows", h.AllUnitsRows)
	authed.get("/api/builds/rows", h.AllBuildsRows)
	authed.get("/api/forms/rows", h.FormsRows)
	authed.get("/api/contacts/rows", h.ContactsRows)
	authed.get("/api/pos/rows", h.PORows)

	// Test Records — Forms and Records
	authed.get("/records", h.FormsList)
	authed.get("/forms/{id}/records", h.RecordsList)
	authed.get("/forms/{id}/yield", h.RecordsYieldSummary)
	authed.get("/forms/{id}/failure-modes", h.RecordsFailureModes)
	authed.get("/api/forms/{id}/records/rows", h.RecordsRows)
	authed.post("/forms/{id}/records/bulk-lock", h.BulkLockRecords)
	authed.get("/forms/{id}/records/new", h.NewRecord)
	authed.get("/forms/{id}/records/new/units", h.NewRecordUnits)
	authed.post("/forms/{id}/records/new", h.CreateRecord)
	authed.get("/forms/{id}/def", h.FormDef)
	authed.get("/forms/{id}/def/edit", h.EditFormDef)
	authed.post("/forms/{id}/def/edit", h.SaveFormDef)
	authed.get("/api/forms/{id}/def/history", h.FormDefHistory)
	authed.get("/forms/{id}/tests/{testID}/report", h.TestReport)
	authed.get("/api/forms/{id}/tests/{testID}/report/rows", h.TestReportRows)
	authed.post("/forms/{id}/tests/{testID}/archive", h.ArchiveStep)
	authed.get("/records/{id}", h.RecordDetail)
	authed.get("/records/{id}/print", h.RecordPrint)
	authed.get("/records/{id}/edit", h.EditRecord)
	authed.post("/records/{id}/edit", h.SaveResults)
	authed.post("/api/record/{id}/step/{tid}/paste-image", h.APIRecordPasteResultImage)
	authed.post("/api/record/{id}/step/{tid}/upload-result-file", h.APIRecordUploadResultFile)
	authed.post("/records/{id}/resync", h.ResyncRecord)
	authed.post("/records/{id}/lock", h.LockRecord)
	authed.post("/records/{id}/approve", h.ApproveRecord)
	authed.post("/records/{id}/unlock", h.UnlockRecord)
	authed.post("/records/{id}/duplicate", h.DuplicateRecord)
	authed.get("/forms/new", h.NewForm)
	authed.post("/forms/new", h.CreateForm)
	authed.get("/forms/{id}/duplicate", h.DuplicateForm)
	authed.post("/forms/{id}/duplicate", h.CreateDuplicate)
	authed.post("/forms/{id}/lock", h.LockForm)
	authed.post("/forms/{id}/unlock", h.UnlockForm)
	authed.get("/api/named-query", h.APINamedQuery)
	authed.post("/api/steps/resolve", h.APIStepsResolve)

	// Outermost first. limitBody must stay ahead of parsePostBody (#36).
	return chain(
		h.RequireLocalHost,
		loggingMiddleware,
		recovererMiddleware,
		h.profileRequest,
		limitBody,
		refuseCrossOrigin,
		parsePostBody,
	)(withNotFound(b.mux, h.NotFound)), b.routes
}
