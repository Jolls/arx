package main

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"image"
	_ "image/jpeg" // registers jpeg decoding for image.Decode (DigiKey photos, #62)
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"arx/internal/attachments"
	"arx/internal/docfiles"
	"arx/internal/inventory"
	"arx/internal/parts"
	"arx/internal/records"
	"arx/internal/reports"
	"arx/internal/urlutil"
)

// ── Shared helpers ──────────────────────────────────────────────────────────

func (h *Handler) fetchPartBasic(ctx context.Context, id int) (parts.Part, error) {
	// the thumbnail subquery rides this one query (rather than a separate
	// round-trip) since fetchPartBasic backs every part detail-tab page (#56).
	b, err := h.parts().GetPartBasic(ctx, id, thumbnailCategory)
	if err != nil {
		return parts.Part{}, err
	}
	p := parts.Part{ID: b.ID, PartNumber: b.PartNumber, Description: b.Description, Category: b.Category,
		HasBOM: b.HasBOM, PrimaryAttachmentID: b.PrimaryAttachmentID, StockOnHand: b.StockOnHand,
		TrackingMode: b.TrackingMode}
	if urlutil.IsLocalFile(b.ThumbFile) {
		p.ThumbnailURL = urlutil.LocalFileURL(b.ThumbFile, "/local/")
	}
	if b.PrimaryAttID != nil {
		p.PrimaryAtt = &parts.Attachment{ID: *b.PrimaryAttID, FileName: b.PrimaryAttFileName,
			Category: b.PrimaryAttCategory, PartRevision: b.PrimaryAttRevision}
	}
	return p, nil
}

// tabVisible reports whether a part detail tab applies to p's category. It is the
// single source of truth for detail tab gating: partTab calls it to guard every
// GET view, and partForWrite calls it to guard writes — the detail tabs are
// hidden in the UI for categories that don't apply, but the routes stay
// reachable by direct URL. Sections not listed here
// (details, edit, where-used, attachments) apply to every category.
func tabVisible(p parts.Part, detailTab string) bool {
	switch detailTab {
	case "bom":
		return p.ShowBOM()
	case "build":
		return p.ShowBuild()
	case "lots":
		return p.ShowLots()
	case "units":
		return p.ShowUnits()
	case "orders":
		return p.ShowOrders()
	case "transactions":
		return p.ShowInventory()
	case "pricing", "price-history":
		return p.ShowPricing()
	case "mfg-parts":
		return p.ShowMfgParts()
	case "suppliers":
		return p.ShowSuppliers()
	default:
		return true
	}
}

func fv(r *http.Request, key string) string { return strings.TrimSpace(r.FormValue(key)) }

// ── PartsList — GET /parts ──────────────────────────────────────────────────

// RootRedirect is the app root ("/"): it sends each user to their configured
// landing page (issue #282), defaulting to the parts list. The parts list
// itself is served at "/parts".
func (h *Handler) RootRedirect(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, landingRoute(h.currentUser(r)), http.StatusSeeOther)
}

func (h *Handler) PartsList(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, "parts/index.html", map[string]any{
		"ActiveTab":  "parts",
		"Categories": h.st().partCategories,
	})
}

func (h *Handler) PartsRows(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	type row struct {
		ID          int    `json:"id"`
		PN          string `json:"pn"`
		Rev         string `json:"rev"`
		Description string `json:"description"`
		Detail      string `json:"detail"`
		ReqBy       string `json:"reqBy"`
		Date        string `json:"date"`
		Cat         string `json:"cat"`
		Modified    string `json:"modified"`
		Active      bool   `json:"active"`
		Attach      int    `json:"attach"`
		POLines     int    `json:"poLines"`
		UsedIn      int    `json:"usedIn"`
		BelowMin    bool   `json:"belowMin"`
		Thumb       string `json:"thumb"`
	}

	// Thumb is the /parts hover-tooltip image from a part's generated PDF thumbnail
	// (#696), pulled with the parts rather than a separate round-trip.
	all, err := h.parts().ListParts(r.Context(), thumbnailCategory)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	out := make([]row, len(all))
	for i, lp := range all {
		p := row{ID: lp.ID, PN: lp.PartNumber, Rev: lp.Revision, Description: lp.Description, Detail: lp.Detail,
			ReqBy: lp.RequestedBy, Date: recordsFormatDate(lp.CreatedDate), Cat: lp.Category, Modified: recordsFormatDate(lp.ModifiedDate),
			Active: lp.IsActive, Attach: lp.AttachmentCount, POLines: lp.POLineCount, UsedIn: lp.UsedInCount, BelowMin: lp.BelowMin}
		if urlutil.IsLocalFile(lp.ThumbFile) {
			p.Thumb = urlutil.LocalFileURL(lp.ThumbFile, "/local/")
		}
		out[i] = p
	}
	log.Printf("[rows] parts: %d rows in %v", len(out), time.Since(start))
	writeJSON(w, out)
}

// ── PartDetail — GET /part/{id} and /part/{id}/summary ──────────────────────

func (h *Handler) PartDetail(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	p, err := h.parts().GetPart(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		h.renderError(w, r, "Part not found")
		return
	}
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving part", err))
		return
	}

	if p.HasBOM && r.URL.Path == fmt.Sprintf("/part/%d", id) {
		http.Redirect(w, r, fmt.Sprintf("/part/%d/bom", id), http.StatusFound)
		return
	}

	h.setNavContext(w, r, fmt.Sprintf("/part/%d", p.ID), p.PartNumber)
	h.applyCategoryTabs(&p)
	sess := h.session(r)
	backURL, backLabel := navBack(sess)

	// Independent reads (#426); p is read-only until parallel returns. Failures leave a card
	// empty rather than failing the page, so every branch returns nil.
	var (
		primaryAtt   *parts.Attachment
		partAtts     []attachments.PartAttachment
		prefPrice    *decimal.Decimal
		recentPOs    []parts.RecentPO
		recentTxns   []partTxnSummary
		recentLots   []inventory.LotRow
		lotCount     int
		recentUnits  []inventory.UnitRow
		unitCount    int
		buildCount   int
		prefSupplier *preferredSupplierSummary
		pts          []pricePoint
	)
	_ = parallel(r.Context(),
		func(ctx context.Context) error {
			primaryAtt = h.partPrimaryAttachment(ctx, p)
			return nil
		},
		func(ctx context.Context) (err error) {
			if partAtts, err = h.attachments().ListPartAttachments(ctx, p.ID); err != nil {
				log.Printf("[part] attachments for part %d: %v", p.ID, err)
			}
			return nil
		},
		func(ctx context.Context) error {
			prefPrice, _ = h.parts().PreferredSupplierPrice(ctx, p.ID)
			return nil
		},
		func(ctx context.Context) error {
			if p.ShowOrders() {
				recentPOs, _ = h.parts().ListRecentPOs(ctx, p.ID, 5)
			}
			return nil
		},
		func(ctx context.Context) error {
			if p.ShowInventory() {
				recentTxns = h.recentPartTxns(ctx, p.ID, 5)
			}
			return nil
		},
		func(ctx context.Context) error {
			if p.ShowLots() {
				recentLots, lotCount, _ = h.inventory().ListRecentPartLots(ctx, p.ID, 5)
			}
			return nil
		},
		func(ctx context.Context) error {
			if p.ShowUnits() {
				recentUnits, unitCount, _ = h.inventory().ListRecentPartUnits(ctx, p.ID, 5)
			}
			return nil
		},
		func(ctx context.Context) error {
			if p.ShowBuild() {
				buildCount, _ = h.inventory().CountPartBuilds(ctx, p.ID)
			}
			return nil
		},
		func(ctx context.Context) error {
			if p.ShowSuppliers() {
				prefSupplier = h.preferredSupplier(ctx, p.ID)
			}
			return nil
		},
		func(ctx context.Context) error {
			if p.ShowPricing() {
				pts = h.partPricePoints(ctx, p.ID)
			}
			return nil
		},
	)

	var topAtts, photoAtts []parts.Attachment
	for _, a := range partAtts {
		att := parts.Attachment{ID: a.ID, FileName: a.FileName, Category: a.Category, PartRevision: a.PartRevision, OrderID: a.SortOrder}
		if (p.PrimaryAttachmentID == nil || att.ID != *p.PrimaryAttachmentID) && len(topAtts) < 5 {
			topAtts = append(topAtts, att)
		}
		// The generated "Thumbnail" (#696) is purpose-built for the /parts
		// hover tooltip; its larger "PDF Preview" sibling represents the PDF
		// in the Photos card, so keep the tiny thumbnail out of it.
		if urlutil.IsLocalFile(att.FileName) && !urlutil.IsLocalDir(att.FileName) &&
			urlutil.IsImage(urlutil.FileBaseName(att.FileName)) && att.Category != thumbnailCategory {
			photoAtts = append(photoAtts, att)
		}
		// PartDetail runs its own attachment query rather than fetchPartBasic
		// (#56), so the breadcrumb hover thumbnail is resolved here off this
		// same loop instead of a second round-trip.
		if att.Category == thumbnailCategory && urlutil.IsLocalFile(att.FileName) {
			p.ThumbnailURL = urlutil.LocalFileURL(att.FileName, "/local/")
		}
	}

	// Phase 2 (#465): the delta compares the rollup against the part's purchase
	// price — the cheapest active price from its preferred supplier, falling back
	// to current_cost when no preferred-supplier price exists.
	purchasePrice := p.CurrentCost
	if prefPrice != nil && prefPrice.IsPositive() {
		purchasePrice = *prefPrice
	}

	var rollupDelta, rollupDeltaPct decimal.Decimal
	var rollupSignificant bool
	if p.LastRollupAt != nil && purchasePrice.IsPositive() {
		rollupDelta = p.LastRollupCost.Sub(purchasePrice)
		rollupDeltaPct = rollupDelta.Div(purchasePrice).Mul(decimal.NewFromInt(100))
		rollupSignificant = rollupDeltaPct.Abs().GreaterThanOrEqual(decimal.NewFromInt(5))
	}

	if prefSupplier != nil {
		prefSupplier.Price = prefPrice
	}

	var priceJSON template.JS
	var hasPriceData bool
	if len(pts) > 0 {
		data, _ := json.Marshal(pts)
		priceJSON = template.JS(data)
		hasPriceData = true
	}

	h.render(w, r, "parts/part_detail.html", map[string]any{
		"Part": p, "PrimaryAtt": primaryAtt, "TopAtts": topAtts, "PhotoAtts": photoAtts,
		"ActiveTab": "parts", "ActiveDetailTab": "summary",
		"NavBackURL": backURL, "NavBackLabel": backLabel,
		"RollupDelta":       rollupDelta,
		"RollupDeltaPct":    rollupDeltaPct,
		"RollupSignificant": rollupSignificant,
		"RecentPOs":         recentPOs,
		"RecentTxns":        recentTxns,
		"RecentLots":        recentLots,
		"LotCount":          lotCount,
		"RecentUnits":       recentUnits,
		"UnitCount":         unitCount,
		"BuildCount":        buildCount,
		"PreferredSupplier": prefSupplier,
		"PriceDataJSON":     priceJSON,
		"HasPriceData":      hasPriceData,
	})
}

// newPartFormLookups loads what the create form needs besides the part itself.
// Both are optional on the page, so failures leave them empty.
func (h *Handler) newPartFormLookups(ctx context.Context) (units []parts.UOM, doc *parts.PartRef) {
	_ = parallel(ctx,
		func(ctx context.Context) error { units, _ = h.parts().ListUOMs(ctx); return nil },
		func(ctx context.Context) error { doc, _ = h.numberingDoc(ctx); return nil },
	)
	return units, doc
}

// ── PartsNew — GET /parts/new ───────────────────────────────────────────────

func (h *Handler) PartsNew(w http.ResponseWriter, r *http.Request) {
	p := parts.Part{
		PartNumber:  r.URL.Query().Get("part_number"),
		Description: r.URL.Query().Get("description"),
	}
	if u := h.currentUser(r); u != nil {
		p.RequestedBy = u.DisplayName
	}
	units, doc := h.newPartFormLookups(r.Context())
	h.render(w, r, "parts/part_edit.html", map[string]any{
		"Part": p, "IsNew": true,
		"NumberingDoc": doc, "Units": units, "Categories": h.st().partCategories,
		"ActiveTab": "parts", "ActiveDetailTab": "edit",
	})
}

// ── PartDuplicate — GET /part/{id}/duplicate ────────────────────────────────

// PartDuplicate renders the create form pre-filled from an existing part so the
// user can clone it. The BOM is carried through via the duplicate_bom_from hidden
// field and copied by PartsCreate on save; everything else (attachments, pricing,
// suppliers, mfg parts, history) is intentionally excluded (#548).
func (h *Handler) PartDuplicate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	src, err := h.parts().GetPart(r.Context(), id)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving part", err))
		return
	}
	sourcePN := src.PartNumber
	src.PartNumber = ""     // force the user to enter a new, unique number
	src.ReleaseStatus = "U" // a fresh clone starts Under Review
	units, doc := h.newPartFormLookups(r.Context())
	h.render(w, r, "parts/part_edit.html", map[string]any{
		"Part": src, "IsNew": true, "IsDuplicate": true,
		"DuplicateFrom": sourcePN, "DuplicateBOMFrom": src.ID, "SourceHasBOM": src.HasBOM,
		"NumberingDoc": doc, "Units": units, "Categories": h.st().partCategories,
		"ActiveTab": "parts", "ActiveDetailTab": "edit",
	})
}

// ── PartsCreate — POST /parts ───────────────────────────────────────────────

func (h *Handler) PartsCreate(w http.ResponseWriter, r *http.Request) {
	partNumber := fv(r, "part_number")
	if partNumber == "" {
		units, doc := h.newPartFormLookups(r.Context())
		h.render(w, r, "parts/part_edit.html", dupContext(r, map[string]any{
			"Part": partFromForm(r), "IsNew": true, "Error": "Part Number is required",
			"NumberingDoc": doc, "Units": units, "Categories": h.st().partCategories,
			"ActiveTab": "parts", "ActiveDetailTab": "edit",
		}))
		return
	}
	newID, err := h.parts().CreatePart(r.Context(), partFromForm(r), h.userNow(r))
	if err != nil {
		units, doc := h.newPartFormLookups(r.Context())
		h.render(w, r, "parts/part_edit.html", dupContext(r, map[string]any{
			"Part": partFromForm(r), "IsNew": true, "Error": h.userErr("Error creating part", err),
			"NumberingDoc": doc, "Units": units, "Categories": h.st().partCategories,
			"ActiveTab": "parts", "ActiveDetailTab": "edit",
		}))
		return
	}
	// Duplicate flow: copy the source part's BOM onto the new part (#548).
	if srcID, e := strconv.Atoi(fv(r, "duplicate_bom_from")); e == nil && srcID > 0 {
		if err := h.parts().CopyBOM(r.Context(), srcID, newID); err != nil {
			h.renderError(w, r, h.userErr("Part created but copying BOM failed", err))
			return
		}
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/details", newID), http.StatusFound)
}

// dupContext re-adds the duplicate banner/hidden-field context to a render map
// when a create request came from PartDuplicate, so the info banner and the BOM
// source survive validation re-renders (#548).
func dupContext(r *http.Request, m map[string]any) map[string]any {
	if v := fv(r, "duplicate_bom_from"); v != "" {
		m["IsDuplicate"] = true
		m["DuplicateBOMFrom"] = v
		m["DuplicateFrom"] = fv(r, "duplicate_from")
		m["SourceHasBOM"] = fv(r, "duplicate_has_bom") == "1"
	}
	return m
}

// ── PartDetails — GET /part/{id}/details ────────────────────────────────────

// PartDetails lists every part column read-only; Edit and Duplicate live on its tab bar (#378).
func (h *Handler) PartDetails(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "details", nil)
	if !ok {
		return
	}
	full, err := h.parts().GetPart(r.Context(), p.ID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving part", err))
		return
	}
	h.applyCategoryTabs(&full)
	full.ThumbnailURL = p.ThumbnailURL
	data["Part"] = full
	h.render(w, r, "parts/part_details.html", data)
}

// ── PartEdit — GET /part/{id}/edit ──────────────────────────────────────────

func (h *Handler) PartEdit(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "edit", nil)
	if !ok {
		return
	}
	// fetch full part for form values
	full, err := h.parts().GetPart(r.Context(), p.ID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving part", err))
		return
	}
	h.applyCategoryTabs(&full) // resolve tabs for the part_detail_tabs partial
	// GetPart doesn't select this (#56); carry it over from the
	// fetchPartBasic-backed p above rather than a third query.
	full.ThumbnailURL = p.ThumbnailURL
	units, _ := h.parts().ListUOMs(r.Context())
	data["Part"] = full
	data["IsNew"] = false
	data["Units"] = units
	data["Categories"] = h.st().partCategories
	h.render(w, r, "parts/part_edit.html", data)
}

// ── PartUpdate — POST /part/{id} ────────────────────────────────────────────

func (h *Handler) PartUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	if fv(r, "part_number") == "" {
		h.renderPartEditError(w, r, "Part Number is required")
		return
	}
	in := partFromForm(r)
	in.ID = id
	if err := h.parts().UpdatePart(r.Context(), in, h.userNow(r)); err != nil {
		h.renderPartEditError(w, r, h.userErr("Error saving part", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/details", id), http.StatusFound)
}

// renderPartEditError re-renders the edit form from the submitted values with msg.
func (h *Handler) renderPartEditError(w http.ResponseWriter, r *http.Request, msg string) {
	data, p, ok := h.partTab(w, r, "edit", nil)
	if !ok {
		return
	}
	units, _ := h.parts().ListUOMs(r.Context())
	pf := partFromForm(r)
	h.applyCategoryTabs(&pf)
	pf.ThumbnailURL = p.ThumbnailURL
	data["Part"] = pf
	data["IsNew"] = false
	data["Error"] = msg
	data["Units"] = units
	data["Categories"] = h.st().partCategories
	h.render(w, r, "parts/part_edit.html", data)
}

// ── helpers ─────────────────────────────────────────────────────────────────

// partFromForm rebuilds a Part struct from POST form values (for re-displaying on error).
func partFromForm(r *http.Request) parts.Part {
	p := parts.Part{
		PartNumber: fv(r, "part_number"), Revision: fv(r, "revision"),
		Description: fv(r, "description"), Detail: fv(r, "detail"), Category: fv(r, "category"),
		ReleaseStatus: fv(r, "release_status"),
		RequestedBy:   fv(r, "PNReqBy"), Notes: fv(r, "PNNotes"),
		TrackingMode: fv(r, "tracking_mode"),
	}
	for i := range p.UserFields {
		p.UserFields[i] = fv(r, fmt.Sprintf("user_field_%d", i+1))
	}
	if v := fv(r, "current_cost"); v != "" {
		if c, err := parseDecimal(v); err == nil {
			p.CurrentCost = c
		}
	}
	if v := fv(r, "PNUNID"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			p.UnitID = &n
		}
	}
	if v := fv(r, "reorder_min"); v != "" {
		if f, err := parseDecimal(v); err == nil {
			p.ReorderMin = &f
		}
	}
	return p
}

// ── Detail-tab handlers ────────────────────────────────────────────────────────

// fetchBOMItems returns partID's BOM rows, with line costs, and their total, shared by the
// read-only BOM view (PartBOM), its lazy-loaded children endpoint
// (APIPartBOMChildren), the BOM editor and the CSV export.
func (h *Handler) fetchBOMItems(ctx context.Context, partID int) ([]parts.BOMItem, decimal.Decimal, error) {
	lines, err := h.parts().ListBOMLines(ctx, partID)
	if err != nil {
		return nil, decimal.Zero, err
	}
	var items []parts.BOMItem
	var bomTotal decimal.Decimal
	for _, l := range lines {
		item := parts.BOMItem{ID: l.ID, LineNumber: l.LineNumber, Qty: l.Qty, ComponentPartID: l.ComponentPartID,
			PartNumber: l.PartNumber, Description: l.Description, Revision: l.Revision, Category: l.Category,
			CurrentCost: l.CurrentCost, AttachCount: l.AttachmentCount, POLineCount: l.POLineCount,
			LastRollupCost: l.LastRollupCost, ChildHasBOM: l.HasBOM}
		item.LineUnitCost, item.CostSource = parts.LeafCost(l.HasBOM, l.LastRollupCost, l.PreferredPrice, l.CurrentCost, l.Category)
		item.LineExtCost = item.LineUnitCost.Mul(item.Qty)
		bomTotal = bomTotal.Add(item.LineExtCost)
		items = append(items, item)
	}
	return items, bomTotal, nil
}

// partPrimaryAttachment resolves the part's primary attachment for the header bar; nil if unset or missing.
func (h *Handler) partPrimaryAttachment(ctx context.Context, p parts.Part) *parts.Attachment {
	if p.PrimaryAttachmentID == nil {
		return nil
	}
	a, err := h.attachments().GetPartAttachment(ctx, *p.PrimaryAttachmentID, p.ID)
	if err != nil {
		return nil
	}
	return &parts.Attachment{ID: a.ID, FileName: a.FileName, Category: a.Category, PartRevision: a.PartRevision}
}

func (h *Handler) PartBOM(w http.ResponseWriter, r *http.Request) {
	var items []parts.BOMItem
	var bomTotal decimal.Decimal
	data, p, ok := h.partTab(w, r, "bom", func(ctx context.Context, pid int) (err error) {
		items, bomTotal, err = h.fetchBOMItems(ctx, pid)
		return pageErr("Error retrieving BOM", err)
	})
	if !ok {
		return
	}
	data["PrimaryAtt"] = p.PrimaryAtt
	data["BOMItems"] = items
	data["BOMTotal"] = bomTotal
	h.render(w, r, "parts/part_bom.html", data)
}

func (h *Handler) PartWhereUsed(w http.ResponseWriter, r *http.Request) {
	var used []parts.WhereUsed
	data, _, ok := h.partTab(w, r, "where-used", func(ctx context.Context, pid int) (err error) {
		used, err = h.parts().ListWhereUsed(ctx, pid)
		return pageErr("Error retrieving where-used", err)
	})
	if !ok {
		return
	}
	assemblies := map[int]bool{} // an assembly can list the part on several lines
	for _, u := range used {
		assemblies[u.ParentPartID] = true
	}
	data["WhereUsedItems"] = used
	data["AssemblyCount"] = len(assemblies)
	h.render(w, r, "parts/part_where_used.html", data)
}

// ── BOM edit helpers ─────────────────────────────────────────────────────────

type bomRow struct {
	Item   string
	Qty    string
	PNID   string
	PartPN string
	Desc   string // display only: shown again when the save is refused
}

// partID is the picked component's id, 0 when none was picked.
func (b bomRow) partID() int {
	id, _ := strconv.Atoi(b.PNID)
	return id
}

func (b bomRow) line() parts.BOMLine {
	item, _ := strconv.Atoi(b.Item)
	qty, _ := parseDecimal(b.Qty)
	return parts.BOMLine{LineNumber: item, Qty: qty, ComponentPartID: b.partID()}
}

// bomForm is a submitted BOM editor: rows by bom id, new rows by form index, and the bom ids to delete.
type bomForm struct {
	Changed, Added map[string]bomRow
	Deleted        []string
}

// parseBOMForm drops the rows to delete from Changed, and rows left blank from Added (their line number
// is filled in for the user).
func parseBOMForm(form url.Values) bomForm {
	f := bomForm{Changed: extractBOMRows(form, "pl"), Added: extractBOMRows(form, "new_pl"), Deleted: form["delete_pl[]"]}
	for _, id := range f.Deleted {
		delete(f.Changed, id)
	}
	maps.DeleteFunc(f.Added, func(_ string, row bomRow) bool { return row == bomRow{Item: row.Item} })
	return f
}

// resolve sets PNID on the rows whose part number was typed, not picked. It returns what is wrong with
// the rows it can't resolve, "" when there are none.
func (f bomForm) resolve(ctx context.Context, svc *parts.Service) (problem string, err error) {
	var typed []string
	for _, rows := range []map[string]bomRow{f.Changed, f.Added} {
		for _, row := range rows {
			if row.partID() == 0 && row.PartPN != "" {
				typed = append(typed, row.PartPN)
			}
		}
	}
	found, err := svc.PartsByNumber(ctx, typed)
	if err != nil {
		return "", err
	}
	var unknown []string
	blank := false
	for _, rows := range []map[string]bomRow{f.Changed, f.Added} {
		for key, row := range rows {
			if row.partID() != 0 {
				continue
			}
			if ref, ok := found[row.PartPN]; ok {
				row.PNID = strconv.Itoa(ref.ID)
				rows[key] = row
			} else if row.PartPN != "" {
				unknown = append(unknown, row.PartPN)
			} else {
				blank = true
			}
		}
	}
	if len(unknown) > 0 {
		slices.Sort(unknown)
		problem = "No part has this part number: " + strings.Join(slices.Compact(unknown), ", ") + ". "
	}
	if blank {
		problem += "A row has no part number: enter one or remove the row. "
	}
	if problem != "" {
		problem += "The BOM was not saved."
	}
	return problem, nil
}

// positiveQty is whether q is above zero as stored: bom.qty has 5 decimal places.
func positiveQty(q decimal.Decimal) bool { return q.Round(5).IsPositive() }

// check compares the resolved form with the saved lines. problem names the added and changed lines
// without a quantity above zero, "" when there are none; a line left as it was saved isn't checked.
// relinked is whether a line was added or a component changed, so the save could make a BOM loop.
func (f bomForm) check(saved []parts.BOMEdge) (problem string, relinked bool) {
	var bad []string
	relinked = len(f.Added) > 0
	for _, e := range saved {
		row, ok := f.Changed[strconv.Itoa(e.ID)]
		if !ok {
			continue
		}
		line := row.line()
		relinked = relinked || line.ComponentPartID != e.ComponentPartID
		qty, err := parseDecimal(row.Qty)
		if err == nil && qty.Equal(e.Qty) && line.LineNumber == e.LineNumber && line.ComponentPartID == e.ComponentPartID {
			continue
		}
		if err != nil || !positiveQty(qty) {
			bad = append(bad, row.PartPN)
		}
	}
	for _, row := range f.Added {
		if qty, err := parseDecimal(row.Qty); err != nil || !positiveQty(qty) {
			bad = append(bad, row.PartPN)
		}
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		problem = "Enter a quantity above zero for: " + strings.Join(slices.Compact(bad), ", ") + ". The BOM was not saved."
	}
	return problem, relinked
}

// addedKeys is the new rows' form indexes in the order the rows were added.
func (f bomForm) addedKeys() []string {
	return slices.SortedFunc(maps.Keys(f.Added), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b)) // numeric order
	})
}

// edit is the form as the change to save, once resolve found no problem. A bom id that isn't a number
// is an error.
func (f bomForm) edit() (parts.BOMEdit, error) {
	var e parts.BOMEdit
	for _, key := range f.Deleted {
		id, err := strconv.Atoi(key)
		if err != nil {
			return e, serverErr("Error deleting BOM row", err)
		}
		e.Delete = append(e.Delete, id)
	}
	for key, row := range f.Changed {
		l := row.line()
		var err error
		if l.ID, err = strconv.Atoi(key); err != nil {
			return e, serverErr("Error updating BOM row", err)
		}
		e.Update = append(e.Update, l)
	}
	for _, key := range f.addedKeys() {
		e.Add = append(e.Add, f.Added[key].line())
	}
	return e, nil
}

// bomFormRow is one row of the BOM editor.
type bomFormRow struct {
	bomRow
	Name    string // form field prefix: "pl[<bom id>]" or "new_pl[<index>]"
	ID      int    // bom id, 0 for a new row
	Deleted bool
	Invalid bool // no part has this part number
}

// bomFormRows is the saved lines with the submitted changes laid over them, then the new rows in the
// order they were added.
func bomFormRows(edges []parts.BOMEdge, f bomForm) []bomFormRow {
	rows := make([]bomFormRow, 0, len(edges)+len(f.Added))
	for _, e := range edges {
		key := strconv.Itoa(e.ID)
		row, ok := f.Changed[key]
		if !ok {
			row = bomRow{Item: strconv.Itoa(e.LineNumber), Qty: e.Qty.String(), PNID: strconv.Itoa(e.ComponentPartID),
				PartPN: e.PartNumber, Desc: e.Description}
		}
		rows = append(rows, bomFormRow{bomRow: row, Name: "pl[" + key + "]", ID: e.ID,
			Deleted: slices.Contains(f.Deleted, key), Invalid: row.partID() == 0})
	}
	for _, key := range f.addedKeys() {
		row := f.Added[key]
		rows = append(rows, bomFormRow{bomRow: row, Name: fmt.Sprintf("new_pl[%d]", len(rows)), Invalid: row.partID() == 0})
	}
	return rows
}

func extractBOMRows(form map[string][]string, prefix string) map[string]bomRow {
	rows := map[string]bomRow{}
	for key, vals := range form {
		if !strings.HasPrefix(key, prefix+"[") {
			continue
		}
		rest := key[len(prefix)+1:]
		before, after, ok := strings.Cut(rest, "][")
		if !ok {
			continue
		}
		id := before
		field := strings.TrimSuffix(after, "]")
		val := ""
		if len(vals) > 0 {
			val = strings.TrimSpace(vals[0])
		}
		row := rows[id]
		switch field {
		case "PLItem":
			row.Item = val
		case "PLQty":
			row.Qty = val
		case "PLPNID":
			row.PNID = val
		case "PLPartNumber":
			row.PartPN = val
		case "PLDesc":
			row.Desc = val
		}
		rows[id] = row
	}
	return rows
}

// ── PartBOMEdit — GET /part/{id}/bom/edit ───────────────────────────────────

func (h *Handler) PartBOMEdit(w http.ResponseWriter, r *http.Request) {
	h.renderBOMEdit(w, r, bomForm{}, "")
}

// renderBOMEdit shows the BOM editor; a refused save passes its form and the reason.
func (h *Handler) renderBOMEdit(w http.ResponseWriter, r *http.Request, f bomForm, msg string) {
	data, p, ok := h.partTab(w, r, "bom", nil)
	if !ok {
		return
	}
	edges, err := h.parts().ListBOMEdges(r.Context(), p.ID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving BOM", err))
		return
	}
	p.LastRollupCost, p.LastRollupAt, _ = h.parts().GetPartRollup(r.Context(), p.ID)
	data["Part"] = p
	data["BOMRows"] = bomFormRows(edges, f)
	data["Error"] = msg
	h.render(w, r, "parts/part_bom_edit.html", data)
}

// ── PartBOMSave — POST /part/{id}/bom ───────────────────────────────────────

func (h *Handler) PartBOMSave(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "bom")
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, h.userErr("Error parsing form", err))
		return
	}

	f := parseBOMForm(r.Form)
	problem, err := f.resolve(r.Context(), h.parts())
	if err != nil {
		h.renderError(w, r, h.userErr("Error looking up part numbers", err))
		return
	}
	relinked := false
	if problem == "" {
		saved, err := h.parts().ListBOMEdges(r.Context(), p.ID)
		if err != nil {
			h.renderError(w, r, h.userErr("Error retrieving BOM", err))
			return
		}
		problem, relinked = f.check(saved)
	}
	if problem != "" {
		h.renderBOMEdit(w, r, f, problem)
		return
	}

	var loop []reports.BOMLoopPart // set when the save is rolled back because of it
	edit, err := f.edit()
	if err == nil {
		err = h.inTx(r.Context(), func(tx *txLogger) error {
			if err := parts.New(tx).SaveBOM(r.Context(), p.ID, edit); err != nil || !relinked {
				return stepErr(err)
			}
			var err error
			if loop, err = reports.New(tx).BOMLoopThrough(r.Context(), p.ID); err != nil {
				return serverErr("Error checking for a BOM loop", err)
			}
			if loop != nil {
				return errors.New("BOM loop")
			}
			return nil
		})
	}
	if loop != nil {
		h.renderBOMEdit(w, r, f, "This would put "+p.PartNumber+" inside its own BOM: "+loopPath(loop)+". The BOM was not saved.")
		return
	}
	if err != nil {
		h.failPage(w, r, err, "Error saving BOM")
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/bom", p.ID), http.StatusFound)
}

// ── BOM paste-import preview ────────────────────────────────────────────────

// bomPastePreviewRow is one parsed/resolved row of a pasted BOM paste,
// carrying everything the preview template and the Confirm-Import JS need.
type bomPastePreviewRow struct {
	PartNumber  string // canonical part_number from the DB match, or the raw pasted text on error
	Description string
	Qty         decimal.Decimal
	Status      string // "new" | "update" | "noop" | "error"
	RowClass    string // Bootstrap row class for the status
	StatusLabel string
	PLID        int    // existing bom.id for "update"/"noop" rows, 0 otherwise
	PNID        int    // resolved component_part_id, 0 on error
	RawText     string // original pasted line, shown for error rows
}

// parseBOMPasteText splits pasted TSV text into (partNumber, qtyText, rawLine)
// triples, sniffing off row 1 as a header when its qty column doesn't parse
// as a number (issue #53). Blank lines are skipped. Pure/no I/O — kept
// separate from PartBOMPastePreview so the parsing rule is unit-testable
// without a DB.
type bomPasteLine struct {
	PartNumber string
	QtyText    string
	Qty        decimal.Decimal
	QtyOK      bool
	RawText    string
}

func parseBOMPasteText(text string) []bomPasteLine {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var trimmedLines []string
	for _, line := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			trimmedLines = append(trimmedLines, t)
		}
	}
	var out []bomPasteLine
	for i, trimmed := range trimmedLines {
		cols := strings.SplitN(trimmed, "\t", 2)
		partNumber := strings.TrimSpace(cols[0])
		qtyText := ""
		if len(cols) > 1 {
			qtyText = strings.TrimSpace(cols[1])
		}
		qty, err := parseDecimal(qtyText)
		// Row 1 is sniffed as a header and skipped only when there's at least
		// one more row to import — a single-line paste is always treated as
		// data, even with a malformed qty column, so a one-line typo surfaces
		// as an error row instead of silently vanishing as a "header".
		if i == 0 && len(trimmedLines) > 1 && err != nil {
			continue
		}
		out = append(out, bomPasteLine{
			PartNumber: partNumber, QtyText: qtyText, Qty: qty, QtyOK: err == nil, RawText: trimmed,
		})
	}
	return out
}

// PartBOMPastePreview — POST /part/{id}/bom/preview. Parses pasted TSV
// part-number+qty rows, resolves each part number against the parts table,
// and diffs against the part's current BOM by component_part_id. Writes
// nothing; returns an HTML preview fragment (parts/part_bom_paste_preview.html).
func (h *Handler) PartBOMPastePreview(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	// Not h.partForWrite: that renders a full page via h.renderError on failure,
	// but this handler is fetched by JS and its response is dropped straight
	// into a small preview <div> — a full-page error response would end up
	// dumping the whole app shell into that div instead of a clean message.
	// (A non-numeric id, above, does get the 404 page; the JS shows only its status.)
	p, err := h.fetchPartBasic(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Part not found", http.StatusNotFound)
		return
	}
	if err != nil {
		serverError(w, "Error retrieving part", err)
		return
	}
	h.applyCategoryTabs(&p)
	if !tabVisible(p, "bom") {
		http.Error(w, "The bom section does not apply to "+p.Category+" parts.", http.StatusBadRequest)
		return
	}
	if err := r.ParseForm(); err != nil {
		log.Printf("Error parsing form: %v", err)
		http.Error(w, "Error parsing form", http.StatusBadRequest)
		return
	}

	lines, err := h.parts().ListBOMEdges(r.Context(), p.ID)
	if err != nil {
		serverError(w, "Error retrieving BOM", err)
		return
	}
	existing := map[int]parts.BOMEdge{}
	for _, l := range lines {
		existing[l.ComponentPartID] = l
	}

	pasted := parseBOMPasteText(r.FormValue("paste_text"))
	numbers := make([]string, len(pasted))
	for i, line := range pasted {
		numbers[i] = line.PartNumber
	}
	found, err := h.parts().PartsByNumber(r.Context(), numbers)
	if err != nil {
		serverError(w, "Error looking up part number", err)
		return
	}

	var preview []bomPastePreviewRow
	hasError := false
	for _, line := range pasted {
		row := bomPastePreviewRow{PartNumber: line.PartNumber, RawText: line.RawText}
		ref := found[line.PartNumber] // the zero PartRef when no part has the number
		pnid := ref.ID

		switch {
		case pnid == 0:
			row.Status, row.RowClass, row.StatusLabel = "error", "table-danger", "Error"
			hasError = true
		case !line.QtyOK || !positiveQty(line.Qty):
			row.Status, row.RowClass, row.StatusLabel = "error", "table-danger", "Quantity must be above zero"
			hasError = true
		default:
			row.PartNumber = ref.PartNumber
			row.Description = ref.Description
			row.Qty = line.Qty
			row.PNID = pnid
			if ex, ok := existing[pnid]; ok {
				row.PLID = ex.ID
				if ex.Qty.Equal(line.Qty) {
					row.Status, row.RowClass, row.StatusLabel = "noop", "table-secondary text-muted", "No change"
				} else {
					row.Status, row.RowClass, row.StatusLabel = "update", "table-warning", "Update"
				}
			} else {
				row.Status, row.RowClass, row.StatusLabel = "new", "table-success", "New"
			}
		}
		preview = append(preview, row)
	}

	h.renderPrint(w, "parts/part_bom_paste_preview.html", map[string]any{
		"Rows": preview, "HasError": hasError,
	})
}

// ── PartRollupCost — POST /part/{id}/rollup-cost ─────────────────────────────

func (h *Handler) PartRollupCost(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "bom")
	if !ok {
		return
	}
	memo := map[int]parts.RollupResult{}
	res, err := h.parts().RollupCost(r.Context(), p.ID, map[int]bool{}, memo)
	if err != nil {
		h.renderError(w, r, h.userErr("Error computing rollup cost", err))
		return
	}
	if res.Cycle {
		h.renderError(w, r, "BOM contains a cycle — fix the BOM before running rollup.")
		return
	}
	// Write rollup cost back to every assembly visited during the walk (root + all
	// sub-assemblies) in one statement, so now() gives every assembly the same timestamp.
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		costs := make(map[int]decimal.Decimal, len(memo))
		for partID, result := range memo {
			costs[partID] = result.Cost
		}
		return parts.New(tx).SetPartRollups(r.Context(), costs)
	}); err != nil {
		h.renderError(w, r, h.userErr("Error saving rollup cost", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/bom", p.ID), http.StatusSeeOther)
}

// ── PartBuildCost — GET /part/{id}/build-cost?qty=N ─────────────────────────

func (h *Handler) PartBuildCost(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "bom", nil)
	if !ok {
		return
	}
	qty, err := parseDecimal(r.URL.Query().Get("qty"))
	if err != nil || !qty.IsPositive() {
		h.renderError(w, r, "Invalid build quantity")
		return
	}
	res, err := h.parts().BuildCost(r.Context(), p.ID, qty)
	if err != nil {
		h.renderError(w, r, h.userErr("Error computing build cost", err))
		return
	}
	if res.Cycle {
		h.renderError(w, r, "BOM contains a cycle — fix the BOM before calculating build cost.")
		return
	}
	data["BuildQty"] = qty
	data["Lines"] = res.Lines
	data["Total"] = res.Total
	h.render(w, r, "parts/part_build_cost.html", data)
}

func (h *Handler) PartAttachments(w http.ResponseWriter, r *http.Request) {
	var rows []attachments.PartAttachment
	data, p, ok := h.partTab(w, r, "attachments", func(ctx context.Context, pid int) (err error) {
		rows, err = h.attachments().ListPartAttachments(ctx, pid)
		return pageErr("Error retrieving attachments", err)
	})
	if !ok {
		return
	}
	h.renderPartAttachmentsPage(w, r, data, p, rows, nil)
}

// renderPartAttachments loads a part's attachments and renders the attachments
// page. extra is merged into the template data (used to surface errors or an
// import-collision prompt on the POST path).
func (h *Handler) renderPartAttachments(w http.ResponseWriter, r *http.Request, extra map[string]any) {
	data, p, ok := h.partTab(w, r, "attachments", nil)
	if !ok {
		return
	}
	rows, err := h.attachments().ListPartAttachments(r.Context(), p.ID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving attachments", err))
		return
	}
	h.renderPartAttachmentsPage(w, r, data, p, rows, extra)
}

// renderPartAttachmentsPage renders the attachments page for an already-loaded part (data from
// partTab) and its attachment rows; shared by the GET tab and the POST re-render path.
func (h *Handler) renderPartAttachmentsPage(w http.ResponseWriter, r *http.Request, data map[string]any, p parts.Part,
	rows []attachments.PartAttachment, extra map[string]any) {
	var atts []parts.Attachment
	nextOrderID := 1
	for _, a := range rows {
		att := parts.Attachment{ID: a.ID, FileName: a.FileName, Category: a.Category,
			PartRevision: a.PartRevision, OrderID: a.SortOrder, Comment: a.Comment, VendorName: a.VendorName}
		switch {
		case a.SupplierPartID != nil:
			att.VendorScope = fmt.Sprintf("s:%d", *a.SupplierPartID)
		case a.MfgPartID != nil:
			att.VendorScope = fmt.Sprintf("m:%d", *a.MfgPartID)
		}
		if a.SortOrder != nil && *a.SortOrder+1 > nextOrderID {
			nextOrderID = *a.SortOrder + 1
		}
		atts = append(atts, att)
	}
	// Fall back to the ImportCollision's AttID when there's no ?edit= query
	// param, so an edit-triggered collision keeps showing the same row's
	// Edit form instead of it disappearing from this direct (non-redirect) render.
	editID := r.URL.Query().Get("edit")
	if editID == "" {
		editID = attIDFromExtra(extra, "ImportCollision", "DuplicateWarning")
	}
	var editingAtt *parts.Attachment
	if editID != "" {
		for i := range atts {
			if strconv.Itoa(atts[i].ID) == editID {
				editingAtt = &atts[i]
				break
			}
		}
	}
	var hasThumbnail bool
	for i := range atts {
		if atts[i].Category == thumbnailCategory {
			hasThumbnail = true
			break
		}
	}
	cats := h.loadAttachmentCategories(r.Context())
	if cats == nil {
		cats = []string{} // keep the JS ATT_CATEGORIES an array
	}
	catsJSON, _ := json.Marshal(cats)
	vendorOptions, err := h.fetchVendorScopeOptions(r, p.ID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving linked vendors", err))
		return
	}
	maps.Copy(data, map[string]any{
		"Attachments": atts, "EditingAtt": editingAtt,
		"AttachmentCategories":     cats,
		"AttachmentCategoriesJSON": template.JS(catsJSON),
		"VendorScopeOptions":       vendorOptions,
		"DocControlConfigured":     h.cfg().DocControlRoot != "",
		"HasThumbnail":             hasThumbnail,
		"NextOrderID":              nextOrderID,
	})
	maps.Copy(data, extra)
	h.render(w, r, "parts/part_attachments.html", data)
}

// insertAttachmentRow inserts a single part_attachment row. Shared by
// PartAttachmentCreate's single-file path and importAttachmentBatch (#70).
func (h *Handler) insertAttachmentRow(ctx context.Context, partID int, fileName, rev, category string, oID *int, comment string, supplierPartID, mfgPartID *int, hash string) error {
	return h.inTx(ctx, func(tx *txLogger) error {
		s := attachments.New(tx)
		if err := s.CreatePartAttachment(ctx, attachments.PartAttachment{PartID: partID, FileName: fileName,
			PartRevision: rev, Category: category, SortOrder: oID, Comment: comment,
			SupplierPartID: supplierPartID, MfgPartID: mfgPartID, Hash: hash}); err != nil {
			return err
		}
		return s.EnsurePartPrimary(ctx, partID)
	})
}

func (h *Handler) PartAttachmentCreate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}

	// Cancel from a duplicate-hash warning (#71): the file was already copied
	// into Doc Control by the time the duplicate was detected, so discard it
	// unless some other active row already links the same name.
	if link := fv(r, "discard_import"); link != "" {
		h.discardPendingImport(w, r, "part", link, h.partFileInUse, h.cfg().DocControlRoot)
		http.Redirect(w, r, fmt.Sprintf("/part/%d/attachments", id), http.StatusFound)
		return
	}

	oID := intPtrOrNil(fv(r, "order_id"))
	rev := fv(r, "FILPNRev")
	comment := fv(r, "comment")

	supplierPartID, mfgPartID, err := h.resolveVendorScope(r.Context(), id, fv(r, "vendor_scope"))
	if err != nil {
		h.renderPartAttachments(w, r, map[string]any{"Error": h.userText(err)})
		return
	}

	// Batch resume: a collision decision ("Link to existing file" or Cancel)
	// posted back from a mid-batch collision page (#70). batch_dir identifies
	// the temp staging directory startAttachmentBatch created for the
	// original multi-file POST. Must run before the len(ups) check below: the
	// resume POST from Cancel carries no upload_file at all, and must not
	// fall into the plain zero-file/manual-link path.
	if dir := fv(r, "batch_dir"); dir != "" {
		h.resumeAttachmentBatch(w, r, id, rev, comment, oID, supplierPartID, mfgPartID, dir)
		return
	}

	ups := attachmentUploads(r, "upload_file")
	if len(ups) > 1 {
		// Each file in a batch gets its own category (rather than the
		// single-file form's shared Category field): docfiles.BuildAttachmentFileName
		// only varies by category/rev/ext, so files sharing a category (and
		// extension) would generate identical names and collide with each
		// other, not just with pre-existing files (#70).
		var categories []string
		if r.MultipartForm != nil {
			categories = r.MultipartForm.Value["batch_category"]
		}
		if len(categories) != len(ups) {
			h.renderPartAttachments(w, r, map[string]any{"Error": "Please select a category for every file."})
			return
		}
		for _, cat := range categories {
			if cat == "" {
				h.renderPartAttachments(w, r, map[string]any{"Error": "Please select a category for every file."})
				return
			}
			if isGeneratedCategory(cat) {
				h.renderPartAttachments(w, r, map[string]any{"Error": fmt.Sprintf(
					"Category %q is reserved for generated PDF thumbnails; please choose a different category.", cat)})
				return
			}
		}
		h.startAttachmentBatch(w, r, id, rev, comment, oID, supplierPartID, mfgPartID, ups, categories)
		return
	}

	category := fv(r, "category")
	if isGeneratedCategory(category) {
		h.renderPartAttachments(w, r, map[string]any{"Error": fmt.Sprintf(
			"Category %q is reserved for generated PDF thumbnails; please choose a different category.", category)})
		return
	}

	var upload *attachmentUploadSource
	if len(ups) == 1 {
		u := multipartUploadSource(ups[0])
		upload = &u
	}
	in := h.resolveAttachmentFileInput(r.Context(), r, id, rev, category, comment, "", upload, true)
	if in.ErrMsg != "" {
		h.renderPartAttachments(w, r, map[string]any{"Error": in.ErrMsg})
		return
	}
	if in.Collision != nil {
		h.renderPartAttachments(w, r, map[string]any{"ImportCollision": in.Collision})
		return
	}
	if in.FileName == "" {
		// Cancel from a duplicate-hash warning on a manually-linked (non-imported)
		// file/URL (#71) posts back with no FILFileName at all; nothing to add.
		http.Redirect(w, r, fmt.Sprintf("/part/%d/attachments", id), http.StatusFound)
		return
	}

	hash := docfiles.ComputeAttachmentHash(h.cfg().DocControlRoot, in.FileName)
	if h.partAttachmentDuplicateWarning(w, r, "", hash, 0, in.Imported, in.FileName, category, rev, comment) {
		return
	}

	if err := h.insertAttachmentRow(r.Context(), id, in.FileName, rev, category, oID, comment, supplierPartID, mfgPartID, hash); err != nil {
		h.renderError(w, r, h.userErr("Error adding attachment", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/attachments", id), http.StatusFound)
}

// partAttachmentDuplicateWarning runs the #71 duplicate-hash check shared by
// PartAttachmentCreate and PartAttachmentUpdate. On a match it renders the
// dismissible warning banner and returns true (the caller must return
// immediately without writing); on no match, or confirm_duplicate=1, it
// returns false. attID is "" for the create path. imported marks fileName as a
// new file this request copied into Doc Control, which Cancel may discard.
func (h *Handler) partAttachmentDuplicateWarning(w http.ResponseWriter, r *http.Request, attID, hash string, excludeID int, imported bool, fileName, category, rev, comment string) bool {
	if fv(r, "confirm_duplicate") == "1" {
		h.takePendingDiscard(w, r, "part", fileName) // kept, so no longer discardable
		return false
	}
	dup, err := h.findDuplicatePartAttachment(r.Context(), hash, excludeID)
	if err != nil {
		h.renderError(w, r, h.userErr("Error checking for duplicate attachments", err))
		return true
	}
	if dup == nil {
		return false
	}
	importedFlag := ""
	if imported {
		importedFlag = "1"
		h.rememberPendingDiscard(w, r, "part", fileName)
	}
	h.renderPartAttachments(w, r, map[string]any{"DuplicateWarning": map[string]string{
		"FileName": fileName,
		"DupLabel": dup.Label,
		"DupURL":   dup.URL,
		"Category": category, "Rev": rev, "OrderID": fv(r, "order_id"),
		"Comment": comment, "VendorScope": fv(r, "vendor_scope"),
		"Imported": importedFlag,
		"AttID":    attID,
	}})
	return true
}

func (h *Handler) PartAttachmentUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	attID, ok := h.pathID(w, r, "attID")
	if !ok {
		return
	}
	oID := intPtrOrNil(fv(r, "order_id"))
	rev, category := fv(r, "FILPNRev"), fv(r, "category")
	comment := fv(r, "comment")

	supplierPartID, mfgPartID, scopeErr := h.resolveVendorScope(r.Context(), id, fv(r, "vendor_scope"))
	if scopeErr != nil {
		h.renderPartAttachments(w, r, map[string]any{"Error": h.userText(scopeErr)})
		return
	}

	old, err := h.attachments().GetPartAttachment(r.Context(), attID, id)
	if err != nil {
		h.renderError(w, r, h.userErr("Error loading attachment", err))
		return
	}
	// Only reject when the category is actually changing into a reserved value —
	// re-saving a row that's already the generated one (e.g. editing its comment)
	// must keep working, since that's not a new collision.
	if isGeneratedCategory(category) && category != old.Category {
		h.renderPartAttachments(w, r, map[string]any{"Error": fmt.Sprintf(
			"Category %q is reserved for generated PDF thumbnails; please choose a different category.", category)})
		return
	}
	oldFileName := old.FileName
	var replaceName string
	if urlutil.IsLocalFile(oldFileName) {
		replaceName = urlutil.StripLocalPrefix(oldFileName)
	}

	var upload *attachmentUploadSource
	if ups := attachmentUploads(r, "upload_file"); len(ups) > 0 {
		u := multipartUploadSource(ups[0])
		upload = &u
	}
	in := h.resolveAttachmentFileInput(r.Context(), r, id, rev, category, comment, replaceName, upload, true)
	if in.ErrMsg != "" {
		h.renderPartAttachments(w, r, map[string]any{"Error": in.ErrMsg})
		return
	}
	if in.Collision != nil {
		in.Collision["AttID"] = strconv.Itoa(attID)
		h.renderPartAttachments(w, r, map[string]any{"ImportCollision": in.Collision})
		return
	}

	fileChanged := in.FileName != "" && in.FileName != oldFileName
	// contentChanged also covers replacing a file in place under the same
	// generated name (resolveAttachmentFileInput's replaceLocalFileFrom
	// branch): fileChanged is false there since in.FileName == oldFileName,
	// but the bytes on disk did change, so hash must still be recomputed.
	contentChanged := fileChanged || upload != nil
	var hash string
	if contentChanged {
		hash = docfiles.ComputeAttachmentHash(h.cfg().DocControlRoot, in.FileName)
		if h.partAttachmentDuplicateWarning(w, r, strconv.Itoa(attID), hash, attID, in.Imported, in.FileName, category, rev, comment) {
			return
		}
	}
	att := attachments.PartAttachment{ID: attID, PartRevision: rev, Category: category, SortOrder: oID,
		Comment: comment, SupplierPartID: supplierPartID, MfgPartID: mfgPartID, FileName: in.FileName, Hash: hash}
	if contentChanged {
		err = h.attachments().UpdatePartAttachmentFile(r.Context(), att)
	} else {
		err = h.attachments().UpdatePartAttachment(r.Context(), att)
	}
	if err != nil {
		h.renderError(w, r, h.userErr("Error updating attachment", err))
		return
	}

	if fileChanged && replaceName != "" {
		if err := deleteAttachmentFileIfUnshared(r.Context(), h.partFileInUse,
			attID, oldFileName, h.cfg().DocControlRoot, replaceName); err != nil {
			h.renderPartAttachments(w, r, map[string]any{
				"Error": h.userErr("Attachment updated, but the old file could not be removed", err)})
			return
		}
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/attachments", id), http.StatusFound)
}

func (h *Handler) PartAttachmentDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	attID, ok := h.pathID(w, r, "attID")
	if !ok {
		return
	}
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		s := attachments.New(tx)
		if err := s.DeletePartAttachment(r.Context(), attID, id); err != nil {
			return err
		}
		return s.EnsurePartPrimary(r.Context(), id)
	}); err != nil {
		h.renderError(w, r, h.userErr("Error deleting attachment", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/attachments", id), http.StatusFound)
}

func (h *Handler) PartSetPrimaryAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	filID := r.FormValue("filid")
	var val *int
	if n, err2 := strconv.Atoi(filID); err2 == nil && n != 0 {
		val = &n
	}
	if err := h.attachments().SetPartPrimary(r.Context(), id, val); err != nil {
		h.renderError(w, r, h.userErr("Error setting preferred attachment", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/attachments", id), http.StatusFound)
}

// APIPartLocalAttachments — GET /api/part/{id}/local-attachments (#156)
// Returns LOCAL: file (not directory) attachments for a part, for the PO import picker.
func (h *Handler) APIPartLocalAttachments(w http.ResponseWriter, r *http.Request) {
	id, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	rows, err := h.attachments().ListPartAttachments(r.Context(), id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	type att struct {
		ID       int    `json:"id"`
		BaseName string `json:"base_name"`
	}
	out := []att{}
	for _, row := range rows {
		fn := row.FileName
		if !urlutil.IsLocalFile(fn) || urlutil.IsLocalDir(fn) {
			continue
		}
		out = append(out, att{ID: row.ID, BaseName: urlutil.FileBaseName(fn)})
	}
	writeJSON(w, out)
}

func (h *Handler) PartOrders(w http.ResponseWriter, r *http.Request) {
	var orders []parts.PartOrder
	data, _, ok := h.partTab(w, r, "orders", func(ctx context.Context, pid int) (err error) {
		orders, err = h.parts().ListPartOrders(ctx, pid)
		return pageErr("Error retrieving orders", err)
	})
	if !ok {
		return
	}
	data["OrderItems"] = orders
	h.render(w, r, "parts/part_orders.html", data)
}

// PartRecords — GET /part/{id}/records. Lists every active test record across
// every form where subject part_id = this part (#875).
func (h *Handler) PartRecords(w http.ResponseWriter, r *http.Request) {
	var typeOptions []string
	data, _, ok := h.partTab(w, r, "records", func(ctx context.Context, pid int) (err error) {
		typeOptions, err = h.scopedRecordTypeOptions(ctx, records.ScopePart, pid)
		return pageErr("Error retrieving record types", err)
	})
	if !ok {
		return
	}
	data["TypeOptions"] = typeOptions
	h.render(w, r, "parts/part_records.html", data)
}

// PartRecordsRows — GET /api/part/{id}/records/rows. JSON rows for PartRecords'
// table (#875).
func (h *Handler) PartRecordsRows(w http.ResponseWriter, r *http.Request) {
	id, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	out, err := h.scopedRecordsRows(r.Context(), records.ScopePart, id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	writeJSON(w, out)
}

// partTxnSummary is one row in the Part dashboard "Inventory" card (#521).
type partTxnSummary struct {
	Type string
	Qty  decimal.Decimal
	Date string
}

// recentPartTxns returns the most recent inventory transactions for a part,
// newest first, capped at limit. Returns nil on error.
func (h *Handler) recentPartTxns(ctx context.Context, partID int, limit int) []partTxnSummary {
	rows, err := h.parts().ListRecentTxns(ctx, partID, limit)
	if err != nil {
		return nil
	}
	var out []partTxnSummary
	for _, t := range rows {
		out = append(out, partTxnSummary{Type: t.Type, Qty: t.Qty, Date: t.Date.Format("2006-01-02")})
	}
	return out
}

// preferredSupplierSummary is the part detail dashboard's Preferred Supplier
// card (#55): the part's preferred supplier (part.default_supplier_id, #465)
// plus its supplier_part reference fields. HasLink is false when the supplier
// is pinned but no supplier_part row exists for it yet.
type preferredSupplierSummary struct {
	SupplierID   int
	SupplierName string
	SupplierPN   string
	SupplierDesc string
	HasLink      bool
	Price        *decimal.Decimal // cheapest active price from this supplier; nil = none
}

// preferredSupplier loads the part's preferred supplier and its supplier_part
// reference row for the Preferred Supplier card (#55). Returns nil when no
// preferred supplier is pinned (the JOIN drops the row on a NULL
// default_supplier_id). Price is filled in by the caller.
func (h *Handler) preferredSupplier(ctx context.Context, partID int) *preferredSupplierSummary {
	s, err := h.parts().GetPreferredSupplier(ctx, partID)
	if err != nil {
		return nil
	}
	return &preferredSupplierSummary{SupplierID: s.SupplierID, SupplierName: s.SupplierName,
		SupplierPN: s.SupplierPN, SupplierDesc: s.SupplierDesc, HasLink: s.HasLink}
}

// pricePoint is one unit-cost-over-time sample for the price-history chart (#284),
// shared by the Price History tab and the Part dashboard trend card (#521).
type pricePoint struct {
	Date     string           `json:"date"` // YYYY-MM-DD
	Cost     decimal.Decimal  `json:"cost"`
	PO       string           `json:"po"`
	Supplier string           `json:"supplier"`
	Source   string           `json:"source"`             // "po" | "price"
	PackSize *decimal.Decimal `json:"packSize,omitempty"` // qty-break tier, "price" source only (#612)
}

// partPricePoints assembles the unit-cost-over-time samples for a part from its
// PO lines and active price-list entries, chronological within each source.
// Shared by PartPriceHistory and PartDetail (#521).
func (h *Handler) partPricePoints(ctx context.Context, partID int) []pricePoint {
	rows, err := h.parts().ListPricePoints(ctx, partID)
	if err != nil {
		return nil
	}
	var points []pricePoint
	for _, r := range rows {
		points = append(points, pricePoint{
			Date: r.Date.Format("2006-01-02"), Cost: r.Cost,
			PO: r.PONumber, Supplier: r.SupplierName, Source: r.Source, PackSize: r.PackSize,
		})
	}
	return points
}

// PartPriceHistory renders the Price History tab: a unit-cost-over-time chart
// sourced from this part's PO lines (one point per line) plus any active
// price-list entries (#284). Points are emitted as JSON for the SVG renderer in
// static/parts/price_history.js.
func (h *Handler) PartPriceHistory(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "price-history", nil)
	if !ok {
		return
	}

	points := h.partPricePoints(r.Context(), p.ID)

	pointsJSON, _ := json.Marshal(points)
	data["PriceDataJSON"] = template.JS(pointsJSON)
	data["HasData"] = len(points) > 0
	h.render(w, r, "parts/part_price_history.html", data)
}

type SupplierPriceGroup struct {
	SupplierID   int
	SupplierName string
	AllInactive  bool
	IsPreferred  bool // this supplier is the part's preferred source for cost rollup (#465)
	Rows         []parts.PartPrice
}

func (h *Handler) PartPricing(w http.ResponseWriter, r *http.Request) {
	var prices []parts.PartPrice
	var defSup *int
	data, _, ok := h.partTab(w, r, "pricing", func(ctx context.Context, pid int) (err error) {
		if prices, err = h.parts().ListPartPrices(ctx, pid); err != nil {
			return pageErr("Error retrieving pricing", err)
		}
		defSup, _ = h.parts().GetDefaultSupplier(ctx, pid)
		return nil
	})
	if !ok {
		return
	}
	seen := map[int]int{}
	var groups []SupplierPriceGroup
	for _, pp := range prices {
		row := pp
		if idx, ok := seen[pp.SupplierID]; ok {
			groups[idx].Rows = append(groups[idx].Rows, row)
		} else {
			seen[pp.SupplierID] = len(groups)
			groups = append(groups, SupplierPriceGroup{SupplierID: pp.SupplierID, SupplierName: pp.SupplierName, Rows: []parts.PartPrice{row}})
		}
	}
	for i := range groups {
		allInactive := true
		for _, r := range groups[i].Rows {
			if r.IsActive {
				allInactive = false
				break
			}
		}
		groups[i].AllInactive = allInactive
		groups[i].IsPreferred = defSup != nil && groups[i].SupplierID == *defSup
	}
	data["PriceGroups"] = groups
	h.render(w, r, "parts/part_pricing.html", data)
}

// ── Price CRUD ───────────────────────────────────────────────────────────────

// isDuplicatePrice reports whether err is UQ_price_active_combo rejecting a
// second active price for a supplier and pack size. Postgres folds the index
// name to lowercase, so match case-insensitively.
func isDuplicatePrice(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "uq_price")
}

func (h *Handler) PriceNew(w http.ResponseWriter, r *http.Request) {
	data, _, ok := h.partTab(w, r, "pricing", nil)
	if !ok {
		return
	}
	data["Price"] = parts.PartPrice{}
	data["IsNew"] = true
	h.render(w, r, "parts/part_pricing_form.html", data)
}

// ensureDefaultSupplier pins supplierID as the part's preferred supplier for cost
// rollup the first time a price is added (#465). No-op once one is already set.
func (h *Handler) ensureDefaultSupplier(ctx context.Context, partID, supplierID int) {
	_ = h.parts().EnsureDefaultSupplier(ctx, partID, supplierID)
}

// PricePreferred — POST /part/{id}/pricing/preferred. Sets the preferred supplier
// used for cost rollup (the multi-supplier review case from migration #484).
func (h *Handler) PricePreferred(w http.ResponseWriter, r *http.Request) {
	h.setPreferredSupplier(w, r, "pricing")
}

// setPreferredSupplier is the shared body of PricePreferred and
// SupplierPartPreferred: it sets the part's preferred supplier from the form's
// supplier_id and returns to detailTab, whose path is the tab's own key.
func (h *Handler) setPreferredSupplier(w http.ResponseWriter, r *http.Request, detailTab string) {
	p, ok := h.partForWrite(w, r, detailTab)
	if !ok {
		return
	}
	supplierID, err := strconv.Atoi(r.FormValue("supplier_id"))
	if err != nil || supplierID == 0 {
		h.renderError(w, r, "Invalid supplier")
		return
	}
	if err := h.parts().SetDefaultSupplier(r.Context(), p.ID, supplierID); err != nil {
		h.renderError(w, r, h.userErr("Error setting preferred supplier", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/%s", p.ID, detailTab), http.StatusSeeOther)
}

func (h *Handler) PriceCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "pricing")
	if !ok {
		return
	}
	supplierID, err := strconv.Atoi(r.FormValue("supplier_id"))
	if err != nil || supplierID == 0 {
		h.renderError(w, r, "Invalid supplier")
		return
	}
	effectiveDate := r.FormValue("effective_date")
	if effectiveDate == "" {
		effectiveDate = h.userNow(r).Format("2006-01-02")
	}
	priceEA, pricePack := resolvePriceFields(r)
	err = h.parts().CreatePrice(r.Context(), p.ID, supplierID, nullableDecimal(r.FormValue("pack_size")), priceEA, pricePack, effectiveDate)
	if err != nil {
		if isDuplicatePrice(err) {
			h.renderError(w, r, "A price already exists for this supplier and pack size. Deactivate the existing row first.")
			return
		}
		h.renderError(w, r, h.userErr("Error saving price", err))
		return
	}
	h.ensureDefaultSupplier(r.Context(), p.ID, supplierID)
	http.Redirect(w, r, fmt.Sprintf("/part/%d/pricing", p.ID), http.StatusSeeOther)
}

func (h *Handler) PriceEdit(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "pricing", nil)
	if !ok {
		return
	}
	priceID, ok := h.pathID(w, r, "priceID")
	if !ok {
		return
	}
	pp, err := h.parts().GetPartPrice(r.Context(), priceID, p.ID)
	if errors.Is(err, sql.ErrNoRows) {
		h.renderError(w, r, "Price not found")
		return
	}
	if err != nil {
		h.renderError(w, r, h.userErr("Error retrieving price", err))
		return
	}
	data["Price"] = pp
	data["IsNew"] = false
	h.render(w, r, "parts/part_pricing_form.html", data)
}

func (h *Handler) PriceUpdate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "pricing")
	if !ok {
		return
	}
	priceID, ok := h.pathID(w, r, "priceID")
	if !ok {
		return
	}
	supplierID, err := strconv.Atoi(r.FormValue("supplier_id"))
	if err != nil || supplierID == 0 {
		h.renderError(w, r, "Invalid supplier")
		return
	}
	effectiveDate := r.FormValue("effective_date")
	if effectiveDate == "" {
		effectiveDate = h.userNow(r).Format("2006-01-02")
	}
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		svc := parts.New(tx)
		if err := svc.SetPriceActive(r.Context(), priceID, p.ID, false); err != nil {
			return serverErr("Error updating price", err)
		}
		priceEA, pricePack := resolvePriceFields(r)
		err := svc.CreatePrice(r.Context(), p.ID, supplierID, nullableDecimal(r.FormValue("pack_size")), priceEA, pricePack, effectiveDate)
		if err != nil {
			if isDuplicatePrice(err) {
				return badRequest("A price already exists for this supplier and pack size. Deactivate the existing row first.")
			}
			return serverErr("Error saving price", err)
		}
		return nil
	}); err != nil {
		h.failPage(w, r, err, "Error saving price")
		return
	}
	h.ensureDefaultSupplier(r.Context(), p.ID, supplierID)
	http.Redirect(w, r, fmt.Sprintf("/part/%d/pricing", p.ID), http.StatusSeeOther)
}

func (h *Handler) PriceDeactivate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "pricing")
	if !ok {
		return
	}
	priceID, ok := h.pathID(w, r, "priceID")
	if !ok {
		return
	}
	if err := h.parts().SetPriceActive(r.Context(), priceID, p.ID, false); err != nil {
		h.renderError(w, r, h.userErr("Error deactivating price", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/pricing", p.ID), http.StatusSeeOther)
}

// PriceDelete hard-deletes a price row. Only deactivated rows may be deleted —
// active pricing must be deactivated first (#57).
func (h *Handler) PriceDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "pricing")
	if !ok {
		return
	}
	priceID, ok := h.pathID(w, r, "priceID")
	if !ok {
		return
	}
	if err := h.parts().DeleteInactivePrice(r.Context(), priceID, p.ID); err != nil {
		h.renderError(w, r, h.userErr("Error deleting price", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/pricing", p.ID), http.StatusSeeOther)
}

func (h *Handler) PriceActivate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "pricing")
	if !ok {
		return
	}
	priceID, ok := h.pathID(w, r, "priceID")
	if !ok {
		return
	}
	if err := h.parts().SetPriceActive(r.Context(), priceID, p.ID, true); err != nil {
		if isDuplicatePrice(err) {
			h.renderError(w, r, "Cannot activate: another active price exists for this supplier and pack size.")
			return
		}
		h.renderError(w, r, h.userErr("Error activating price", err))
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/pricing", p.ID), http.StatusSeeOther)
}

// ── PartsExportCSV — GET /parts/export.csv ──────────────────────────────────

func (h *Handler) PartsExportCSV(w http.ResponseWriter, r *http.Request) {
	all, err := h.parts().ListPartsExport(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", `attachment; filename="parts.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Part Number", "Revision", "Description", "Detail", "Requested By", "Created Date", "Category", "Modified Date", "Active"})
	for _, p := range all {
		_ = cw.Write([]string{p.PartNumber, p.Revision, p.Description, p.Detail, p.RequestedBy,
			recordsFormatDate(p.CreatedDate), p.Category, recordsFormatDate(p.ModifiedDate), strconv.FormatBool(p.IsActive)})
	}
	cw.Flush()
}

// ── BOMExportCSV — GET /part/{id}/bom/export.csv ────────────────────────────

func (h *Handler) BOMExportCSV(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "bom")
	if !ok {
		return
	}
	parentPN := p.PartNumber
	if parentPN == "" {
		parentPN = strconv.Itoa(p.ID)
	}
	items, _, err := h.fetchBOMItems(r.Context(), p.ID)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", `attachment; filename="`+parentPN+`-bom.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Line #", "Qty", "Part Number", "Description", "Revision", "Category", "Unit Cost", "Ext Cost", "Cost Source"})
	for _, item := range items {
		_ = cw.Write([]string{
			strconv.Itoa(item.LineNumber),
			item.Qty.String(),
			item.PartNumber, item.Description, item.Revision, item.Category,
			item.LineUnitCost.StringFixed(2),
			item.LineExtCost.StringFixed(2),
			item.CostSource,
		})
	}
	cw.Flush()
}

func (h *Handler) APIPartSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) < 2 {
		writeJSON(w, []any{})
		return
	}
	matches, err := h.parts().SearchParts(r.Context(), q, r.URL.Query().Get("by") == "desc", 25)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, h.userErr("Error searching parts", err))
		return
	}
	type result struct {
		ID          int    `json:"pnid"`
		PartNumber  string `json:"part_number"`
		Revision    string `json:"revision"`
		Description string `json:"description"`
		Detail      string `json:"detail"`
		Category    string `json:"category"`
		BuyNote     string `json:"buy_note"`
	}
	out := make([]result, len(matches))
	for i, m := range matches {
		out[i] = result{m.ID, m.PartNumber, m.Revision, m.Description, m.Detail, m.Category, h.notBoughtNote(m.Category, m.HasBom)}
	}
	writeJSON(w, out)
}

// APIPartBOMChildren returns a part's direct BOM lines as JSON, used to
// lazily expand a sub-assembly row in the BOM view without a page reload.
func (h *Handler) APIPartBOMChildren(w http.ResponseWriter, r *http.Request) {
	id, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	items, _, err := h.fetchBOMItems(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, h.userErr("Error loading BOM", err))
		return
	}
	writeJSON(w, items)
}

// PopoutPartWhereUsed renders the "Used in" hover-popout fragment for a part.
func (h *Handler) PopoutPartWhereUsed(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	used, err := h.parts().ListWhereUsed(r.Context(), id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	// The thumbnail rides this popout rather than opening a second box on the
	// same part-number trigger (#385).
	p, err := h.fetchPartBasic(r.Context(), id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	h.renderPopout(w, "popout_part_where_used", map[string]any{"Thumb": p.ThumbnailURL, "Used": used})
}

// PopoutPartBelowMin renders the on-order qty and open PO lines behind a part's Low Stock badge (#386).
func (h *Handler) PopoutPartBelowMin(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	lines, onOrder, err := h.parts().ListOpenPOLines(r.Context(), id, popoutRows+1)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	lines, more := capPopoutRows(lines)
	h.renderPopout(w, "popout_part_below_min", map[string]any{"OnOrder": onOrder, "Lines": lines, "More": more})
}

// PopoutPartStock renders a part's stock by lot (#386).
func (h *Handler) PopoutPartStock(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	lots, unlotted, err := h.inventory().PartLotStock(r.Context(), id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	p, err := h.fetchPartBasic(r.Context(), id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	lots, more := capPopoutRows(lots)
	h.renderPopout(w, "popout_part_stock", map[string]any{"PartID": id, "Total": p.StockOnHand, "Lots": lots, "Unlotted": unlotted, "More": more})
}

// PopoutPartBOMComponent renders "Used in" plus stock on hand and the preferred supplier/price for a BOM component (#386).
func (h *Handler) PopoutPartBOMComponent(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	used, err := h.parts().ListWhereUsed(r.Context(), id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	p, err := h.fetchPartBasic(r.Context(), id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	var supplier string
	var price *decimal.Decimal
	ps, err := h.parts().GetPreferredSupplier(r.Context(), id)
	switch {
	case err == nil:
		supplier = ps.SupplierName
		if price, err = h.parts().PreferredSupplierPrice(r.Context(), id); err != nil {
			serverError(w, "database error", err)
			return
		}
	case !errors.Is(err, sql.ErrNoRows):
		serverError(w, "database error", err)
		return
	}
	h.renderPopout(w, "popout_part_bom_component", map[string]any{"Thumb": p.ThumbnailURL, "Used": used,
		"Stock": p.StockOnHand, "Supplier": supplier, "Price": price})
}

// APIPartAttachmentName — GET /api/part/{id}/attachment-name?rev=&category=&ext=
// Returns the filename docfiles.BuildAttachmentFileName would produce, so the Browse
// live preview in static/parts/attachments.js matches the saved name exactly (#558).
func (h *Handler) APIPartAttachmentName(w http.ResponseWriter, r *http.Request) {
	id, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	p, err := h.fetchPartBasic(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, h.userErr("Error loading part", err))
		return
	}
	q := r.URL.Query()
	name := docfiles.BuildAttachmentFileName(p.PartNumber, q.Get("rev"), p.Description, q.Get("category"), q.Get("ext"))
	writeJSON(w, map[string]any{"name": name})
}

// APIPartPasteAttachment saves a clipboard-pasted image as a new part_attachment
// row with category "Photo". POST /api/part/{id}/paste-attachment.
func (h *Handler) APIPartPasteAttachment(w http.ResponseWriter, r *http.Request) {
	id, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	if h.cfg().DocControlRoot == "" {
		writeJSONError(w, http.StatusBadRequest, "DOC_CONTROL_ROOT is not configured; cannot save pasted images.")
		return
	}

	ph, ok := h.readPastedPhoto(w, r, id)
	if !ok {
		return
	}

	if err := h.insertAttachmentRow(r.Context(), id, "LOCAL:"+ph.FinalName, ph.Rev, "Photo", ph.OrderID, ph.Comment,
		nil, nil, ph.Hash); err != nil {
		writeJSONError(w, http.StatusInternalServerError, h.userErr("Error adding attachment", err))
		return
	}

	writeJSON(w, map[string]any{"ok": true})
}

// pastedPhoto is a clipboard-pasted part photo already written into Doc Control.
type pastedPhoto struct {
	Rev       string
	OrderID   *int
	Comment   string
	FinalName string
	Hash      string
}

// readPastedPhoto decodes a paste-attachment JSON body, loads the part and
// writes the image into Doc Control under a unique name. It is shared by
// APIPartPasteAttachment and APIPartPasteAttachmentReplace, which check the
// Doc Control root themselves first. On failure it writes the JSON error and
// returns false.
func (h *Handler) readPastedPhoto(w http.ResponseWriter, r *http.Request, partID int) (pastedPhoto, bool) {
	var body struct {
		ImageData string `json:"image_data"`
		Rev       string `json:"rev"`
		OrderID   string `json:"order_id"`
		Comment   string `json:"comment"`
	}
	if !h.decodeJSONBody(w, r, &body) {
		return pastedPhoto{}, false
	}

	ext, data, err := decodePastedImage(body.ImageData)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, h.userText(err))
		return pastedPhoto{}, false
	}

	p, err := h.fetchPartBasic(r.Context(), partID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, h.userErr("Error loading part", err))
		return pastedPhoto{}, false
	}

	name := docfiles.BuildAttachmentFileName(p.PartNumber, body.Rev, p.Description, "Photo", ext)
	finalName, err := docfiles.WriteIntoUnique(h.cfg().DocControlRoot, name, ext, data)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, h.userErr("Error saving image", err))
		return pastedPhoto{}, false
	}
	return pastedPhoto{Rev: body.Rev, OrderID: intPtrOrNil(body.OrderID), Comment: body.Comment,
		FinalName: finalName, Hash: docfiles.HashBytes(data)}, true
}

// APIPartPasteAttachmentReplace saves a clipboard-pasted image as the new
// file for an existing part_attachment row, replacing its current file.
// POST /api/part/{id}/attachments/{attID}/paste-attachment.
func (h *Handler) APIPartPasteAttachmentReplace(w http.ResponseWriter, r *http.Request) {
	id, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	attID, ok := pathIDJSON(w, r, "attID")
	if !ok {
		return
	}
	if h.cfg().DocControlRoot == "" {
		writeJSONError(w, http.StatusBadRequest, "DOC_CONTROL_ROOT is not configured; cannot save pasted images.")
		return
	}

	old, err := h.attachments().GetPartAttachment(r.Context(), attID, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeJSONError(w, http.StatusNotFound, "Attachment not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, h.userErr("Error loading attachment", err))
		return
	}
	oldFileName := old.FileName

	ph, ok := h.readPastedPhoto(w, r, id)
	if !ok {
		return
	}

	if err := h.attachments().ReplacePartAttachmentPhoto(r.Context(), attachments.PartAttachment{ID: attID,
		PartRevision: ph.Rev, Category: "Photo", SortOrder: ph.OrderID, Comment: ph.Comment,
		FileName: "LOCAL:" + ph.FinalName, Hash: ph.Hash}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, h.userErr("Error updating attachment", err))
		return
	}

	if urlutil.IsLocalFile(oldFileName) {
		if err := deleteAttachmentFileIfUnshared(r.Context(), h.partFileInUse,
			attID, oldFileName, h.cfg().DocControlRoot, urlutil.StripLocalPrefix(oldFileName)); err != nil {
			writeJSON(w, map[string]any{"ok": true, "warning": h.userErr("Attachment updated, but the old file could not be removed", err)})
			return
		}
	}

	writeJSON(w, map[string]any{"ok": true})
}

// Categories for the images generated from a PDF's first page (#696). Both are
// distinct from user-pasted "Photo" rows so regeneration can find and replace
// exactly these rows. previewCategory (large) surfaces in the part's Photos card;
// thumbnailCategory (small) drives the /parts part-number hover tooltip and is
// kept out of the Photos card.
const (
	previewCategory   = attachments.PreviewCategory
	thumbnailCategory = attachments.ThumbnailCategory
)

// isGeneratedCategory reports whether category is reserved for PDF-thumbnail
// generation (#696). The category field is otherwise free text (users can type
// any value via the Add/Edit Attachment form's custom-category option), so
// PartAttachmentCreate/PartAttachmentUpdate reject these two values on user
// submissions — otherwise a user's own attachment could later be silently
// overwritten and its file deleted the next time someone clicks "Generate
// Thumbnail" on an unrelated PDF for the same part, since upsertGeneratedAttachment
// finds its target by (part_id, category) alone.
func isGeneratedCategory(category string) bool {
	return category == previewCategory || category == thumbnailCategory
}

// generateThumbnailLocks serialises concurrent "Generate Thumbnail" requests for
// the same part (e.g. a double-click, or two requests racing) so the find-or-create
// logic in upsertGeneratedAttachment never runs twice in parallel for one part and
// can't create duplicate PDF Preview/Thumbnail rows.
var (
	generateThumbnailLocksMu sync.Mutex
	generateThumbnailLocks   = map[int]*sync.Mutex{}
)

func lockPartForThumbnail(partID int) func() {
	generateThumbnailLocksMu.Lock()
	mu, ok := generateThumbnailLocks[partID]
	if !ok {
		mu = &sync.Mutex{}
		generateThumbnailLocks[partID] = mu
	}
	generateThumbnailLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// APIPartGenerateThumbnail renders page 1 of a local PDF attachment into two
// images — a large "PDF Preview" (which surfaces in the part's Photos card) and a
// small "Thumbnail" (which drives the /parts hover tooltip) — each stored as its
// own part_attachment row. Re-running edits those rows in place rather than
// creating duplicates. POST /api/part/{id}/attachments/{attID}/generate-thumbnail.
func (h *Handler) APIPartGenerateThumbnail(w http.ResponseWriter, r *http.Request) {
	id, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	attID, ok := pathIDJSON(w, r, "attID")
	if !ok {
		return
	}
	if h.cfg().DocControlRoot == "" {
		writeJSONError(w, http.StatusBadRequest, "DOC_CONTROL_ROOT is not configured; cannot generate thumbnails.")
		return
	}

	src, err := h.attachments().GetActivePartAttachment(r.Context(), attID, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeJSONError(w, http.StatusNotFound, "Attachment not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, h.userErr("Error loading attachment", err))
		return
	}
	srcFile := src.FileName
	rev := src.PartRevision
	if !urlutil.IsLocalFile(srcFile) || urlutil.IsLocalDir(srcFile) || !urlutil.IsPDF(urlutil.FileBaseName(srcFile)) {
		writeJSONError(w, http.StatusBadRequest, "Thumbnails can only be generated from a local PDF attachment.")
		return
	}

	path, ok := docfiles.SafePath(h.cfg().DocControlRoot, urlutil.LocalFileURL(srcFile, ""))
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "Invalid attachment path.")
		return
	}
	pdfBytes, err := os.ReadFile(path)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, h.userErr("Error reading PDF", err))
		return
	}

	page, err := renderPDFFirstPage(pdfBytes, 150)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, h.userErr("Error rendering PDF", err))
		return
	}

	p, err := h.fetchPartBasic(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, h.userErr("Error loading part", err))
		return
	}

	unlock := lockPartForThumbnail(id)
	defer unlock()

	for _, spec := range []struct {
		category string
		maxPx    int
	}{{previewCategory, 800}, {thumbnailCategory, 250}} {
		data, err := encodePNG(resizeLongEdge(page, spec.maxPx))
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, h.userErr("Error encoding image", err))
			return
		}
		if err := h.saveGeneratedAttachment(r.Context(), id, rev, spec.category, p.PartNumber, p.Description, data); err != nil {
			writeJSONError(w, http.StatusInternalServerError, h.userText(err))
			return
		}
	}

	writeJSON(w, map[string]any{"ok": true})
}

// upsertGeneratedAttachment points the part's single active row of the given
// generated category (PDF Preview / Thumbnail) at newFile: it edits the existing
// row in place — preserving its id so any primary-attachment pointer stays valid —
// or inserts one if none exists. Callers must hold lockPartForThumbnail(partID) so
// the find-or-create check below can't race with another request for the same
// part.
func (h *Handler) upsertGeneratedAttachment(ctx context.Context, partID int, rev, category, newFile, hash string) error {
	svc := h.attachments()
	existing, err := svc.GetGeneratedAttachment(ctx, partID, category)
	if errors.Is(err, sql.ErrNoRows) {
		return svc.CreateGeneratedAttachment(ctx, attachments.PartAttachment{PartID: partID, FileName: newFile,
			PartRevision: rev, Category: category, Hash: hash})
	}
	if err != nil {
		return err
	}
	existingID := existing.ID
	if err := svc.UpdateGeneratedAttachment(ctx, attachments.PartAttachment{ID: existingID, FileName: newFile,
		PartRevision: rev, Hash: hash}); err != nil {
		return err
	}
	// The DB row is already correctly repointed at newFile at this point, so a
	// failure removing the now-superseded old file is a cleanup miss, not a
	// request failure — matches APIPartPasteAttachmentReplace's soft-warning
	// treatment of the same failure mode instead of hard-failing the request.
	oldFile := existing.FileName
	if urlutil.IsLocalFile(oldFile) && oldFile != newFile {
		if err := deleteAttachmentFileIfUnshared(ctx, h.partFileInUse,
			existingID, oldFile, h.cfg().DocControlRoot, urlutil.StripLocalPrefix(oldFile)); err != nil {
			log.Printf("[thumbnail] part %d: attachment %d updated, but old file %q could not be removed: %v", partID, existingID, oldFile, err)
		}
	}
	return nil
}

// saveGeneratedAttachment writes data as a PNG for partID/category, then
// upserts the attachment row via upsertGeneratedAttachment. Regenerating
// produces the same name as last time (same part/rev/description/category),
// so it replaces that file in place rather than writing a fresh
// "(2)"-suffixed copy and deleting the original out from under it (#839).
// Callers must hold lockPartForThumbnail(partID), same as upsertGeneratedAttachment.
func (h *Handler) saveGeneratedAttachment(ctx context.Context, partID int, rev, category, partNumber, description string, data []byte) error {
	name := docfiles.BuildAttachmentFileName(partNumber, rev, description, category, ".png")

	existing, err := h.attachments().GetGeneratedAttachment(ctx, partID, category)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return serverErr("Error loading existing attachment", err)
	}

	finalName := name
	if urlutil.IsLocalFile(existing.FileName) && strings.EqualFold(urlutil.StripLocalPrefix(existing.FileName), name) {
		if err := docfiles.ReplaceData(h.cfg().DocControlRoot, name, data); err != nil {
			return serverErr("Error saving image", err)
		}
	} else {
		var err error
		finalName, err = docfiles.WriteIntoUnique(h.cfg().DocControlRoot, name, ".png", data)
		if err != nil {
			return serverErr("Error saving image", err)
		}
	}
	if err := h.upsertGeneratedAttachment(ctx, partID, rev, category, "LOCAL:"+finalName, docfiles.HashBytes(data)); err != nil {
		return serverErr("Error saving attachment", err)
	}
	return nil
}

// generateThumbnailFromPhoto builds a "Thumbnail" attachment (#62) from an
// already-downloaded DigiKey photo, mirroring APIPartGenerateThumbnail's
// PDF-page path but starting from image bytes instead of a rendered PDF page.
// part is passed in rather than re-fetched: the caller (SupplierPartCreate,
// via prepareDigiKeyFiles) already looked it up earlier in the same request.
// Called after the supplier-link transaction has already committed, so
// unlike the rest of the DigiKey import this is best-effort: a failure here
// must not undo a supplier link that already saved successfully, so it only
// logs instead of surfacing an error to the user.
func (h *Handler) generateThumbnailFromPhoto(ctx context.Context, partID int, part parts.Part, photoData []byte) {
	if h.cfg().DocControlRoot == "" {
		return
	}
	img, _, err := image.Decode(bytes.NewReader(photoData))
	if err != nil {
		log.Printf("[thumbnail] part %d: could not decode DigiKey photo for thumbnail: %v", partID, err)
		return
	}
	data, err := encodePNG(resizeLongEdge(img, 250))
	if err != nil {
		log.Printf("[thumbnail] part %d: could not encode DigiKey thumbnail: %v", partID, err)
		return
	}

	unlock := lockPartForThumbnail(partID)
	defer unlock()

	if err := h.saveGeneratedAttachment(ctx, partID, "", thumbnailCategory, part.PartNumber, part.Description, data); err != nil {
		log.Printf("[thumbnail] part %d: could not save DigiKey thumbnail: %v", partID, err)
	}
}

// PopoutPartAttachments renders a part's active attachments, in the part page's order (#440).
func (h *Handler) PopoutPartAttachments(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	rows, err := h.attachments().ListPartAttachments(r.Context(), id)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	h.renderPopout(w, "popout_part_attachments", rows)
}

// PopoutPartThumb renders the part thumbnail hover-popout fragment shown from the breadcrumb (#387).
func (h *Handler) PopoutPartThumb(w http.ResponseWriter, r *http.Request) {
	id, ok := h.pathID(w, r, "id")
	if !ok {
		return
	}
	p, err := h.fetchPartBasic(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	h.renderPopout(w, "popout_part_thumb", map[string]any{"Thumb": p.ThumbnailURL})
}
