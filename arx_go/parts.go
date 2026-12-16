package main

import (
	"bytes"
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
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"arx/arx_go/models"
	"arx/internal/attachments"
	"arx/internal/inventory"
	"arx/internal/parts"
	"arx/internal/records"
	"arx/internal/urlutil"
)

// ── Shared helpers ──────────────────────────────────────────────────────────

func (h *Handler) fetchPartBasic(ctx context.Context, id int) (models.Part, error) {
	// the thumbnail subquery rides this one query (rather than a separate
	// round-trip) since fetchPartBasic backs every part detail-tab page (#56).
	b, err := h.parts().GetPartBasic(ctx, id, thumbnailCategory)
	if err != nil {
		return models.Part{}, err
	}
	p := models.Part{ID: b.ID, PartNumber: b.PartNumber, Description: b.Description, Category: b.Category,
		HasBOM: b.HasBOM, PrimaryAttachmentID: b.PrimaryAttachmentID, StockOnHand: b.StockOnHand,
		TrackingMode: b.TrackingMode, IsLotTracked: models.TracksLots(b.TrackingMode)}
	if urlutil.IsLocalFile(b.ThumbFile) {
		p.ThumbnailURL = urlutil.LocalFileURL(b.ThumbFile, "/local/")
	}
	if b.PrimaryAttID != nil {
		p.PrimaryAtt = &models.Attachment{ID: *b.PrimaryAttID, FileName: b.PrimaryAttFileName,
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
func tabVisible(p models.Part, detailTab string) bool {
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
		"ActiveTab": "parts",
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
		BelowMin    bool   `json:"belowMin"`
		Thumb       string `json:"thumb"`
	}

	// Thumb is the /parts hover-tooltip image from a part's generated PDF thumbnail
	// (#696), pulled with the parts rather than a separate round-trip.
	parts, err := h.parts().ListParts(r.Context(), thumbnailCategory)
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	out := make([]row, len(parts))
	for i, lp := range parts {
		p := row{ID: lp.ID, PN: lp.PartNumber, Rev: lp.Revision, Description: lp.Description, Detail: lp.Detail,
			ReqBy: lp.RequestedBy, Date: recordsFormatDate(lp.CreatedDate), Cat: lp.Category, Modified: recordsFormatDate(lp.ModifiedDate),
			Active: lp.IsActive, Attach: lp.AttachmentCount, POLines: lp.POLineCount, BelowMin: lp.BelowMin}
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

	p, err := h.fetchPartFull(r.Context(), id)
	if err == sql.ErrNoRows {
		h.renderError(w, r, "Part not found")
		return
	}
	if err != nil {
		h.renderError(w, r, "Error retrieving part: "+err.Error())
		return
	}

	if p.HasBOM && r.URL.Path == fmt.Sprintf("/part/%d", id) {
		http.Redirect(w, r, fmt.Sprintf("/part/%d/bom", id), http.StatusFound)
		return
	}

	h.setNavContext(w, r, fmt.Sprintf("/part/%d", p.ID), p.PartNumber)
	h.applyCategoryTabs(r.Context(), &p)
	sess := h.session(r)
	backURL, backLabel := navBack(sess)

	// Independent reads (#426); p is read-only until parallel returns. Failures leave a card
	// empty rather than failing the page, so every branch returns nil.
	var (
		primaryAtt   *models.Attachment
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

	var topAtts, photoAtts []models.Attachment
	for _, a := range partAtts {
		att := models.Attachment{ID: a.ID, FileName: a.FileName, Category: a.Category, PartRevision: a.PartRevision, OrderID: a.SortOrder}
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
	p := models.Part{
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
	src, err := h.fetchPartFull(r.Context(), id)
	if err != nil {
		h.renderError(w, r, "Error retrieving part: "+err.Error())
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
	newID, err := h.parts().CreatePart(r.Context(), partInput(partFromForm(r)), h.userNow(r))
	if err != nil {
		units, doc := h.newPartFormLookups(r.Context())
		h.render(w, r, "parts/part_edit.html", dupContext(r, map[string]any{
			"Part": partFromForm(r), "IsNew": true, "Error": "Error creating part: " + err.Error(),
			"NumberingDoc": doc, "Units": units, "Categories": h.st().partCategories,
			"ActiveTab": "parts", "ActiveDetailTab": "edit",
			}))
		return
	}
	// Duplicate flow: copy the source part's BOM onto the new part (#548).
	if srcID, e := strconv.Atoi(fv(r, "duplicate_bom_from")); e == nil && srcID > 0 {
		if err := h.parts().CopyBOM(r.Context(), srcID, newID); err != nil {
			h.renderError(w, r, "Part created but copying BOM failed: "+err.Error())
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
	full, err := h.fetchPartFull(r.Context(), p.ID)
	if err != nil {
		h.renderError(w, r, "Error retrieving part: "+err.Error())
		return
	}
	h.applyCategoryTabs(r.Context(), &full)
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
	full, err := h.fetchPartFull(r.Context(), p.ID)
	if err != nil {
		h.renderError(w, r, "Error retrieving part: "+err.Error())
		return
	}
	h.applyCategoryTabs(r.Context(), &full) // resolve tabs for the part_detail_tabs partial
	// fetchPartFull doesn't select this (#56); carry it over from the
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
	in := partInput(partFromForm(r))
	in.ID = id
	if err := h.parts().UpdatePart(r.Context(), in, h.userNow(r)); err != nil {
		h.renderPartEditError(w, r, "Error saving part: "+err.Error())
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
	h.applyCategoryTabs(r.Context(), &pf)
	pf.ThumbnailURL = p.ThumbnailURL
	data["Part"] = pf
	data["IsNew"] = false
	data["Error"] = msg
	data["Units"] = units
	data["Categories"] = h.st().partCategories
	h.render(w, r, "parts/part_edit.html", data)
}

// ── helpers ─────────────────────────────────────────────────────────────────

// activeFromStatus derives is_active from the release_status field: a Deprecated
// ("D") part is inactive, everything else is active. Release status is the single
// source of truth for a part's active state (#532).
func activeFromStatus(r *http.Request) bool { return fv(r, "release_status") != "D" }

// releaseStatusOrUnderReview coerces a release_status to "U" (Under Review) unless it
// is one of the valid codes A/D. A part with no explicit (or an out-of-range) status is
// Under Review — never implicitly active/released. Applied on write (so the DB never
// receives a blank or a value the CK_part_number_release_status CHECK would reject) and
// on read (so legacy/old-binary blank rows present as Under Review everywhere) (#542).
func releaseStatusOrUnderReview(s string) string {
	if s == "A" || s == "D" {
		return s
	}
	return "U"
}

// trackingModeFromForm reads the tracking_mode form value, defaulting to "none"
// and clamping to the four valid values so the CK_part_number_tracking_mode CHECK
// can never be violated by an unexpected submission (#745).
func trackingModeFromForm(r *http.Request) string {
	switch fv(r, "tracking_mode") {
	case "lot", "serial", "lot_serial":
		return fv(r, "tracking_mode")
	default:
		return "none"
	}
}

// partFromForm rebuilds a Part struct from POST form values (for re-displaying on error).
func partFromForm(r *http.Request) models.Part {
	mode := trackingModeFromForm(r)
	p := models.Part{
		PartNumber: fv(r, "part_number"), Revision: fv(r, "revision"),
		Description: fv(r, "description"), Detail: fv(r, "detail"), Category: fv(r, "category"),
		ReleaseStatus: releaseStatusOrUnderReview(fv(r, "release_status")), IsActive: activeFromStatus(r),
		RequestedBy: fv(r, "PNReqBy"), Notes: fv(r, "PNNotes"),
		UserField1: fv(r, "user_field_1"), UserField2: fv(r, "user_field_2"), UserField3: fv(r, "user_field_3"),
		UserField4: fv(r, "user_field_4"), UserField5: fv(r, "user_field_5"), UserField6: fv(r, "user_field_6"),
		UserField7: fv(r, "user_field_7"), UserField8: fv(r, "user_field_8"), UserField9: fv(r, "user_field_9"),
		UserField10:  fv(r, "user_field_10"),
		TrackingMode: mode,
		IsLotTracked: models.TracksLots(mode),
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

// fetchPartFull fetches the whole part row: the detail page and the edit form.
func (h *Handler) fetchPartFull(ctx context.Context, id int) (models.Part, error) {
	p, err := h.parts().GetPart(ctx, id)
	if err != nil {
		return models.Part{}, err
	}
	return models.Part{ID: p.ID, PartNumber: p.PartNumber, Revision: p.Revision, Description: p.Description,
		Detail: p.Detail, Category: p.Category, HasBOM: p.HasBOM,
		ReleaseStatus: releaseStatusOrUnderReview(p.ReleaseStatus), IsActive: p.IsActive,
		RequestedBy: p.RequestedBy, Notes: p.Notes, CreatedDate: p.CreatedDate, ModifiedDate: p.ModifiedDate,
		PrimaryAttachmentID: p.PrimaryAttachmentID, CurrentCost: p.CurrentCost, LastRollupCost: p.LastRollupCost,
		LastRollupAt: p.LastRollupAt, AttachmentCount: p.AttachmentCount, POLineCount: p.POLineCount,
		UnitID: p.UnitID, UnitAbbr: p.UnitAbbr, StockOnHand: p.StockOnHand, ReorderMin: p.ReorderMin,
		DefaultSupplierID: p.DefaultSupplierID, DefaultSupplierName: p.DefaultSupplierName, PriceID: p.PriceID,
		PriceEa: p.PriceEa, PriceSupplierName: p.PriceSupplierName,
		TrackingMode: p.TrackingMode, IsLotTracked: models.TracksLots(p.TrackingMode),
		UserField1: p.UserField1, UserField2: p.UserField2, UserField3: p.UserField3, UserField4: p.UserField4,
		UserField5: p.UserField5, UserField6: p.UserField6, UserField7: p.UserField7, UserField8: p.UserField8,
		UserField9: p.UserField9, UserField10: p.UserField10}, nil
}

// partInput is the create/update input for the editable fields of p (from partFromForm).
func partInput(p models.Part) parts.Part {
	return parts.Part{PartNumber: p.PartNumber, Revision: p.Revision, Description: p.Description,
		Detail: p.Detail, Category: p.Category, ReleaseStatus: p.ReleaseStatus, IsActive: p.IsActive,
		RequestedBy: p.RequestedBy, Notes: p.Notes, UnitID: p.UnitID, CurrentCost: p.CurrentCost,
		ReorderMin: p.ReorderMin, TrackingMode: p.TrackingMode,
		UserField1: p.UserField1, UserField2: p.UserField2, UserField3: p.UserField3, UserField4: p.UserField4,
		UserField5: p.UserField5, UserField6: p.UserField6, UserField7: p.UserField7, UserField8: p.UserField8,
		UserField9: p.UserField9, UserField10: p.UserField10}
}

// ── Detail-tab handlers ────────────────────────────────────────────────────────

// bomLeafCost picks the per-line unit cost and CostSource label for a BOM row,
// shared by the read-only BOM view (PartBOM) and CSV export (BOMExportCSV).
// Assembly rows use the stored rollup; leaf rows prefer the preferred-supplier
// price (0 = none), else current_cost — labelled "labor" for OPS lines whose current_cost
// is an hourly rate. Mirrors the leaf-cost rule in rollupCost.
func bomLeafCost(childHasBOM bool, lastRollupCost decimal.Decimal, preferredPrice decimal.Decimal, currentCost decimal.Decimal, category string) (decimal.Decimal, string) {
	if childHasBOM {
		if lastRollupCost.IsPositive() {
			return lastRollupCost, "rollup"
		}
		return decimal.Zero, "missing"
	}
	if preferredPrice.IsPositive() {
		return preferredPrice, "price"
	}
	if currentCost.IsPositive() {
		if category == "OPS" {
			return currentCost, "labor"
		}
		return currentCost, "current_cost"
	}
	return decimal.Zero, "missing"
}

// fetchBOMItems returns partID's BOM rows, with line costs, and their total, shared by the
// read-only BOM view (PartBOM), its lazy-loaded children endpoint
// (APIPartBOMChildren), the BOM editor and the CSV export.
func (h *Handler) fetchBOMItems(ctx context.Context, partID int) ([]models.BOMItem, decimal.Decimal, error) {
	lines, err := h.parts().ListBOMLines(ctx, partID)
	if err != nil {
		return nil, decimal.Zero, err
	}
	var items []models.BOMItem
	var bomTotal decimal.Decimal
	for _, l := range lines {
		item := models.BOMItem{ID: l.ID, LineNumber: l.LineNumber, Qty: l.Qty, ComponentPartID: l.ComponentPartID,
			PartNumber: l.PartNumber, Description: l.Description, Revision: l.Revision, Category: l.Category,
			CurrentCost: l.CurrentCost, AttachCount: l.AttachmentCount, POLineCount: l.POLineCount,
			LastRollupCost: l.LastRollupCost, ChildHasBOM: l.HasBOM}
		item.LineUnitCost, item.CostSource = bomLeafCost(l.HasBOM, l.LastRollupCost, l.PreferredPrice, l.CurrentCost, l.Category)
		item.LineExtCost = item.LineUnitCost.Mul(item.Qty)
		bomTotal = bomTotal.Add(item.LineExtCost)
		items = append(items, item)
	}
	return items, bomTotal, nil
}

// partPrimaryAttachment resolves the part's primary attachment for the header bar; nil if unset or missing.
func (h *Handler) partPrimaryAttachment(ctx context.Context, p models.Part) *models.Attachment {
	if p.PrimaryAttachmentID == nil {
		return nil
	}
	a, err := h.attachments().GetPartAttachment(ctx, *p.PrimaryAttachmentID, p.ID)
	if err != nil {
		return nil
	}
	return &models.Attachment{ID: a.ID, FileName: a.FileName, Category: a.Category, PartRevision: a.PartRevision}
}

func (h *Handler) PartBOM(w http.ResponseWriter, r *http.Request) {
	var items []models.BOMItem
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
	var items []models.BOMItem
	for _, u := range used {
		items = append(items, models.BOMItem{LineNumber: u.LineNumber, Qty: u.Qty, ParentPartID: u.ParentPartID,
			PartNumber: u.PartNumber, Description: u.Description, Revision: u.Revision, Category: u.Category})
	}
	data["WhereUsedItems"] = items
	h.render(w, r, "parts/part_where_used.html", data)
}

// ── BOM edit helpers ─────────────────────────────────────────────────────────

type bomRow struct {
	Item   string
	Qty    string
	PNID   string
	PartPN string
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
		}
		rows[id] = row
	}
	return rows
}

// ── PartBOMEdit — GET /part/{id}/bom/edit ───────────────────────────────────

func (h *Handler) PartBOMEdit(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "bom", nil)
	if !ok {
		return
	}
	edges, err := h.parts().ListBOMEdges(r.Context(), p.ID)
	if err != nil {
		h.renderError(w, r, "Error retrieving BOM: "+err.Error())
		return
	}
	items := make([]models.BOMItem, len(edges))
	for i, e := range edges {
		items[i] = models.BOMItem{ID: e.ID, LineNumber: e.LineNumber, Qty: e.Qty, ComponentPartID: e.ComponentPartID,
			PartNumber: e.PartNumber, Description: e.Description}
	}
	p.LastRollupCost, p.LastRollupAt, _ = h.parts().GetPartRollup(r.Context(), p.ID)
	data["Part"] = p
	data["BOMItems"] = items
	h.render(w, r, "parts/part_bom_edit.html", data)
}

// ── PartBOMSave — POST /part/{id}/bom ───────────────────────────────────────

func (h *Handler) PartBOMSave(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "bom")
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		h.renderError(w, r, "Error parsing form: "+err.Error())
		return
	}

	if err := h.inTx(r.Context(), func(tx *txLogger) error {

		svc := parts.New(tx)
		// line resolves a form row to a BOM line; ComponentPartID 0 means the
		// component didn't resolve (no id and no matching part number).
		line := func(row bomRow) parts.BOMLine {
			item, _ := strconv.Atoi(row.Item)
			qty, _ := parseDecimal(row.Qty)
			var pnid int
			if row.PNID != "" {
				pnid, _ = strconv.Atoi(row.PNID)
			}
			if pnid == 0 && row.PartPN != "" {
				ref, _ := svc.GetPartByNumber(r.Context(), row.PartPN)
				pnid = ref.ID
			}
			return parts.BOMLine{LineNumber: item, Qty: qty, ComponentPartID: pnid}
		}

		deleteSet := map[string]bool{}
		for _, plidStr := range r.Form["delete_pl[]"] {
			deleteSet[plidStr] = true
			plid, err := strconv.Atoi(plidStr)
			if err == nil {
				err = svc.DeleteBOMLine(r.Context(), plid, p.ID)
			}
			if err != nil {
				return fmt.Errorf("Error deleting BOM row: %w", err)
			}
		}

		for plidStr, row := range extractBOMRows(r.Form, "pl") {
			if deleteSet[plidStr] {
				continue
			}
			l := line(row)
			if l.ComponentPartID == 0 {
				continue
			}
			var err error
			if l.ID, err = strconv.Atoi(plidStr); err == nil {
				err = svc.UpdateBOMLine(r.Context(), p.ID, l)
			}
			if err != nil {
				return fmt.Errorf("Error updating BOM row: %w", err)
			}
		}

		for _, row := range extractBOMRows(r.Form, "new_pl") {
			if row.PartPN == "" && row.PNID == "" {
				continue
			}
			l := line(row)
			if l.ComponentPartID == 0 {
				continue
			}
			if err := svc.CreateBOMLine(r.Context(), p.ID, l); err != nil {
				return fmt.Errorf("Error inserting BOM row: %w", err)
			}
		}

		return nil
	}); err != nil {
		h.renderError(w, r, err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/bom", p.ID), http.StatusFound)
}

// ── BOM paste-import preview ────────────────────────────────────────────────

// bomPastePreviewRow is one parsed/resolved row of a pasted BOM paste,
// carrying everything the preview template and the Confirm-Import JS need.
type bomPastePreviewRow struct {
	PartNumber  string  // canonical part_number from the DB match, or the raw pasted text on error
	Description string
	Qty         decimal.Decimal
	Status      string // "new" | "update" | "noop" | "error"
	RowClass    string // Bootstrap row class for the status
	StatusLabel string
	PLID        int // existing bom.id for "update"/"noop" rows, 0 otherwise
	PNID        int // resolved component_part_id, 0 on error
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
	if err == sql.ErrNoRows {
		http.Error(w, "Part not found", http.StatusNotFound)
		return
	}
	if err != nil {
		serverError(w, "Error retrieving part", err)
		return
	}
	h.applyCategoryTabs(r.Context(), &p)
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

	var preview []bomPastePreviewRow
	hasError := false
	for _, line := range parseBOMPasteText(r.FormValue("paste_text")) {
		row := bomPastePreviewRow{PartNumber: line.PartNumber, RawText: line.RawText}

		var ref parts.PartRef
		if line.PartNumber != "" {
			if ref, err = h.parts().GetPartByNumber(r.Context(), line.PartNumber); err != nil && err != sql.ErrNoRows {
				serverError(w, "Error looking up part number", err)
				return
			}
		}
		pnid := ref.ID

		switch {
		case pnid == 0:
			row.Status, row.RowClass, row.StatusLabel = "error", "table-danger", "Error"
			hasError = true
		case !line.QtyOK:
			row.Status, row.RowClass, row.StatusLabel = "error", "table-danger", "Error"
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

// ── BOM cost rollup ──────────────────────────────────────────────────────────

type rollupResult struct {
	cost  decimal.Decimal
	cycle bool
}

// rollupCost computes the rolled-up cost for part pnid from the whole BOM tree,
// loaded in one query. visited is path-scoped for cycle detection; memo is global
// to the walk, and once a node is computed its result is reused.
func (h *Handler) rollupCost(ctx context.Context, pnid int, visited map[int]bool, memo map[int]rollupResult) (rollupResult, error) {
	tree, err := h.parts().ListBOMTree(ctx, pnid)
	if err != nil {
		return rollupResult{}, err
	}
	return rollupWalk(tree, pnid, visited, memo), nil
}

// rollupWalk is rollupCost's in-memory recursion over a ListBOMTree result.
// visited is path-scoped (defer-deleted on return) for cycle detection.
func rollupWalk(tree map[int][]parts.BOMTreeEdge, pnid int, visited map[int]bool, memo map[int]rollupResult) rollupResult {
	if visited[pnid] {
		return rollupResult{cycle: true}
	}
	if res, ok := memo[pnid]; ok {
		return res
	}
	visited[pnid] = true
	defer delete(visited, pnid)

	var total decimal.Decimal
	var hasCycle bool
	for _, e := range tree[pnid] {
		var unitCost decimal.Decimal
		if e.HasBOM {
			res := rollupWalk(tree, e.ComponentID, visited, memo)
			if res.cycle {
				hasCycle = true
			}
			unitCost = res.cost
		} else {
			unitCost, _ = bomLeafCost(false, decimal.Zero, e.PreferredPrice, e.CurrentCost, "")
		}
		total = total.Add(unitCost.Mul(e.Qty))
	}

	result := rollupResult{cost: total, cycle: hasCycle}
	memo[pnid] = result
	return result
}

// ── PartRollupCost — POST /part/{id}/rollup-cost ─────────────────────────────

func (h *Handler) PartRollupCost(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "bom")
	if !ok {
		return
	}
	memo := map[int]rollupResult{}
	res, err := h.rollupCost(r.Context(), p.ID, map[int]bool{}, memo)
	if err != nil {
		h.renderError(w, r, "Error computing rollup cost: "+err.Error())
		return
	}
	if res.cycle {
		h.renderError(w, r, "BOM contains a cycle — fix the BOM before running rollup.")
		return
	}
	// Write rollup cost back to every assembly visited during the walk (root + all
	// sub-assemblies) in one statement, so now() gives every assembly the same timestamp.
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		costs := make(map[int]decimal.Decimal, len(memo))
		for partID, result := range memo {
			costs[partID] = result.cost
		}
		return parts.New(tx).SetPartRollups(r.Context(), costs)
	}); err != nil {
		h.renderError(w, r, "Error saving rollup cost: "+err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/bom", p.ID), http.StatusSeeOther)
}

// ── Cost to build N (qty-break-aware) ───────────────────────────────────────

// priceTier is one active price row for a part+supplier, used for tier selection.
type priceTier struct {
	PriceEA  decimal.Decimal
	PackSize decimal.Decimal
}

// pickTier selects the tier with the largest PackSize <= qty. Returns ok=false
// if qty is below every tier's PackSize (or there are no tiers at all).
func pickTier(tiers []priceTier, qty decimal.Decimal) (unitPrice, packSize decimal.Decimal, ok bool) {
	found := false
	for _, t := range tiers {
		if t.PackSize.LessThanOrEqual(qty) && (!found || t.PackSize.GreaterThan(packSize)) {
			unitPrice, packSize, found = t.PriceEA, t.PackSize, true
		}
	}
	return unitPrice, packSize, found
}

type buildCostLine struct {
	PNID        int
	PartNumber  string
	Description string
	QtyNeeded   decimal.Decimal
	PackSize    decimal.Decimal
	UnitPrice   decimal.Decimal
	ExtCost     decimal.Decimal
	Source      string // "price" | "missing"
}

type buildCostResult struct {
	Lines []buildCostLine
	Total decimal.Decimal
	Cycle bool
}

// aggregateLeafQty walks the BOM tree from pnid, multiplying qty by parentQty at
// each level, and sums extended quantity into leaves (parts with no BOM) by pnid.
// The tree is loaded in one query; visited is path-scoped for cycle detection,
// matching rollupCost.
func (h *Handler) aggregateLeafQty(ctx context.Context, pnid int, parentQty decimal.Decimal, visited map[int]bool, leaves map[int]decimal.Decimal) (bool, error) {
	tree, err := h.parts().ListBOMTree(ctx, pnid)
	if err != nil {
		return false, err
	}
	return leafQtyWalk(tree, pnid, parentQty, visited, leaves), nil
}

// leafQtyWalk is aggregateLeafQty's in-memory recursion over a ListBOMTree result.
func leafQtyWalk(tree map[int][]parts.BOMTreeEdge, pnid int, parentQty decimal.Decimal, visited map[int]bool, leaves map[int]decimal.Decimal) bool {
	if visited[pnid] {
		return true
	}
	visited[pnid] = true
	defer delete(visited, pnid)

	var hasCycle bool
	for _, e := range tree[pnid] {
		extQty := e.Qty.Mul(parentQty)
		if e.HasBOM {
			if leafQtyWalk(tree, e.ComponentID, extQty, visited, leaves) {
				// A cycle anywhere in the tree makes the whole walk's result
				// discardable (buildCost returns Cycle:true without using
				// leaves), so skip the rest of this node's siblings.
				hasCycle = true
				break
			}
		} else {
			leaves[e.ComponentID] = leaves[e.ComponentID].Add(extQty)
		}
	}
	return hasCycle
}

// partSupplierKey identifies one part+supplier pairing, used to key batched
// price-tier lookups in buildCost's Pass 2.
type partSupplierKey struct {
	PartID     int
	SupplierID int
}

// buildCost computes the consolidated cost to build qty units of pnid: it
// aggregates each leaf part's total demand across every occurrence in the tree
// (Pass 1), then prices each leaf once at its aggregated qty using the largest
// qualifying pack_size tier for the part's default supplier (Pass 2). Leaves
// below every tier's pack_size are reported as "missing" — no current_cost
// fallback, no extrapolation. Pass 2 batches its part and price lookups, so
// pricing N leaves costs O(1) round trips instead of O(N).
func (h *Handler) buildCost(ctx context.Context, pnid int, qty decimal.Decimal) (buildCostResult, error) {
	leaves := map[int]decimal.Decimal{}
	hasCycle, err := h.aggregateLeafQty(ctx, pnid, qty, map[int]bool{}, leaves)
	if err != nil {
		return buildCostResult{}, err
	}
	if hasCycle {
		return buildCostResult{Cycle: true}, nil
	}

	ids := make([]int, 0, len(leaves))
	for id := range leaves {
		ids = append(ids, id)
	}
	partInfo, err := h.parts().BuildCostParts(ctx, ids)
	if err != nil {
		return buildCostResult{}, err
	}
	tierRows, err := h.parts().ActivePriceTiers(ctx, ids)
	if err != nil {
		return buildCostResult{}, err
	}
	priceTiers := map[partSupplierKey][]priceTier{}
	for _, t := range tierRows {
		key := partSupplierKey{PartID: t.PartID, SupplierID: t.SupplierID}
		priceTiers[key] = append(priceTiers[key], priceTier{PriceEA: t.PriceEA, PackSize: t.PackSize})
	}

	var result buildCostResult
	for childID, totalQty := range leaves {
		info := partInfo[childID]
		line := buildCostLine{
			PNID: childID, PartNumber: info.PartNumber, Description: info.Description,
			QtyNeeded: totalQty, Source: "missing",
		}

		if info.DefaultSupplierID != nil {
			tiers := priceTiers[partSupplierKey{PartID: childID, SupplierID: *info.DefaultSupplierID}]
			if unitPrice, packSize, ok := pickTier(tiers, totalQty); ok {
				line.UnitPrice = unitPrice
				line.PackSize = packSize
				line.ExtCost = unitPrice.Mul(totalQty)
				line.Source = "price"
			}
		}

		result.Total = result.Total.Add(line.ExtCost)
		result.Lines = append(result.Lines, line)
	}
	sort.Slice(result.Lines, func(i, j int) bool {
		return result.Lines[i].PartNumber < result.Lines[j].PartNumber
	})
	return result, nil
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
	res, err := h.buildCost(r.Context(), p.ID, qty)
	if err != nil {
		h.renderError(w, r, "Error computing build cost: "+err.Error())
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
		h.renderError(w, r, "Error retrieving attachments: "+err.Error())
		return
	}
	h.renderPartAttachmentsPage(w, r, data, p, rows, extra)
}

// renderPartAttachmentsPage renders the attachments page for an already-loaded part (data from
// partTab) and its attachment rows; shared by the GET tab and the POST re-render path.
func (h *Handler) renderPartAttachmentsPage(w http.ResponseWriter, r *http.Request, data map[string]any, p models.Part,
	rows []attachments.PartAttachment, extra map[string]any) {
	var atts []models.Attachment
	nextOrderID := 1
	for _, a := range rows {
		att := models.Attachment{ID: a.ID, FileName: a.FileName, Category: a.Category,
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
	var editingAtt *models.Attachment
	if editID != "" {
		for i := range atts {
			if fmt.Sprintf("%d", atts[i].ID) == editID {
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
		h.renderError(w, r, "Error retrieving linked vendors: "+err.Error())
		return
	}
	maps.Copy(data, map[string]any{
		"Attachments": atts, "EditingAtt": editingAtt,
		"AttachmentCategories":     cats,
		"AttachmentCategoriesJSON": template.JS(catsJSON),
		"VendorScopeOptions":       vendorOptions,
		"DocControlConfigured": h.cfg().DocControlRoot != "",
		"HasThumbnail":         hasThumbnail,
		"NextOrderID":          nextOrderID,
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
		if urlutil.IsLocalFile(link) && !urlutil.IsLocalDir(link) {
			_ = deleteAttachmentFileIfUnshared(r.Context(), h.partFileInUse,
				0, link, h.cfg().DocControlRoot, urlutil.StripLocalPrefix(link))
		}
		http.Redirect(w, r, fmt.Sprintf("/part/%d/attachments", id), http.StatusFound)
		return
	}

	oID := intPtrOrNil(fv(r, "order_id"))
	rev := fv(r, "FILPNRev")
	comment := fv(r, "comment")

	supplierPartID, mfgPartID, err := h.resolveVendorScope(r.Context(), id, fv(r, "vendor_scope"))
	if err != nil {
		h.renderPartAttachments(w, r, map[string]any{"Error": err.Error()})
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
		// single-file form's shared Category field): buildAttachmentFileName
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

	hash := computeAttachmentHash(h.cfg().DocControlRoot, in.FileName)
	if h.partAttachmentDuplicateWarning(w, r, "", hash, 0, upload, in.FileName, category, rev, comment) {
		return
	}

	if err := h.insertAttachmentRow(r.Context(), id, in.FileName, rev, category, oID, comment, supplierPartID, mfgPartID, hash); err != nil {
		h.renderError(w, r, "Error adding attachment: "+err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/attachments", id), http.StatusFound)
}

// partAttachmentDuplicateWarning runs the #71 duplicate-hash check shared by
// PartAttachmentCreate and PartAttachmentUpdate. On a match it renders the
// dismissible warning banner and returns true (the caller must return
// immediately without writing); on no match, or confirm_duplicate=1, it
// returns false. attID is "" for the create path.
func (h *Handler) partAttachmentDuplicateWarning(w http.ResponseWriter, r *http.Request, attID, hash string, excludeID int, upload *attachmentUploadSource, fileName, category, rev, comment string) bool {
	if fv(r, "confirm_duplicate") == "1" {
		return false
	}
	dup, err := h.findDuplicatePartAttachment(r.Context(), hash, excludeID)
	if err != nil {
		h.renderError(w, r, "Error checking for duplicate attachments: "+err.Error())
		return true
	}
	if dup == nil {
		return false
	}
	imported := ""
	if upload != nil && urlutil.IsLocalFile(fileName) {
		imported = "1"
	}
	h.renderPartAttachments(w, r, map[string]any{"DuplicateWarning": map[string]string{
		"FileName": fileName,
		"DupLabel": dup.Label,
		"DupURL":   dup.URL,
		"Category": category, "Rev": rev, "OrderID": fv(r, "order_id"),
		"Comment": comment, "VendorScope": fv(r, "vendor_scope"),
		"Imported": imported,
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
		h.renderPartAttachments(w, r, map[string]any{"Error": scopeErr.Error()})
		return
	}

	old, err := h.attachments().GetPartAttachment(r.Context(), attID, id)
	if err != nil {
		h.renderError(w, r, "Error loading attachment: "+err.Error())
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
		hash = computeAttachmentHash(h.cfg().DocControlRoot, in.FileName)
		if h.partAttachmentDuplicateWarning(w, r, strconv.Itoa(attID), hash, attID, upload, in.FileName, category, rev, comment) {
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
		h.renderError(w, r, "Error updating attachment: "+err.Error())
		return
	}

	if fileChanged && replaceName != "" {
		if err := deleteAttachmentFileIfUnshared(r.Context(), h.partFileInUse,
			attID, oldFileName, h.cfg().DocControlRoot, replaceName); err != nil {
			h.renderPartAttachments(w, r, map[string]any{
				"Error": "Attachment updated, but the old file could not be removed: " + err.Error()})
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
		h.renderError(w, r, "Error deleting attachment: "+err.Error())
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
		h.renderError(w, r, "Error setting primary attachment: "+err.Error())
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
		a := att{ID: row.ID}
		fn := row.FileName
		if !strings.HasPrefix(strings.ToUpper(fn), "LOCAL:") {
			continue
		}
		stripped := fn[6:]
		if strings.HasSuffix(stripped, "/") || strings.HasSuffix(stripped, "\\") {
			continue
		}
		a.BaseName = filepath.Base(strings.ReplaceAll(stripped, "\\", "/"))
		out = append(out, a)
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
	var items []models.PurchaseOrderLine
	for _, o := range orders {
		items = append(items, models.PurchaseOrderLine{PONumber: o.PONumber, SupplierName: o.SupplierName,
			DateOrdered: o.DateOrdered, DateClosed: o.DateClosed, Status: o.Status, LineNumber: o.LineNumber,
			Qty: o.Qty, UnitCost: o.UnitCost, Description: o.Description, VendorPN: o.VendorPN, SupplierID: o.SupplierID})
	}
	data["OrderItems"] = items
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
	Date     string   `json:"date"` // YYYY-MM-DD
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
	Rows         []models.Price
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
		row := modelPrice(pp)
		if idx, ok := seen[pp.SupplierID]; ok {
			groups[idx].Rows = append(groups[idx].Rows, row)
		} else {
			seen[pp.SupplierID] = len(groups)
			groups = append(groups, SupplierPriceGroup{SupplierID: pp.SupplierID, SupplierName: pp.SupplierName, Rows: []models.Price{row}})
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

// modelPrice maps a price row to the pricing templates' model.
func modelPrice(pp parts.PartPrice) models.Price {
	sid := pp.SupplierID
	return models.Price{ID: pp.ID, SupplierID: &sid, PriceEA: pp.PriceEA, PricePack: pp.PricePack,
		PackSize: pp.PackSize, IsActive: pp.IsActive, EffectiveDate: pp.EffectiveDate, SupplierName: pp.SupplierName}
}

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
	data["Price"] = models.Price{}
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
	p, ok := h.partForWrite(w, r, "pricing")
	if !ok {
		return
	}
	supplierID, err := strconv.Atoi(r.FormValue("supplier_id"))
	if err != nil || supplierID == 0 {
		h.renderError(w, r, "Invalid supplier")
		return
	}
	if err := h.parts().SetDefaultSupplier(r.Context(), p.ID, supplierID); err != nil {
		h.renderError(w, r, "Error setting preferred supplier: "+err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/pricing", p.ID), http.StatusSeeOther)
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
		h.renderError(w, r, "Error saving price: "+err.Error())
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
	if err == sql.ErrNoRows {
		h.renderError(w, r, "Price not found")
		return
	}
	if err != nil {
		h.renderError(w, r, "Error retrieving price: "+err.Error())
		return
	}
	data["Price"] = modelPrice(pp)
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
			return fmt.Errorf("Error updating price: %w", err)
		}
		priceEA, pricePack := resolvePriceFields(r)
		err := svc.CreatePrice(r.Context(), p.ID, supplierID, nullableDecimal(r.FormValue("pack_size")), priceEA, pricePack, effectiveDate)
		if err != nil {
			if isDuplicatePrice(err) {
				return errors.New("A price already exists for this supplier and pack size. Deactivate the existing row first.")
			}
			return fmt.Errorf("Error saving price: %w", err)
		}
		return nil
	}); err != nil {
		h.renderError(w, r, err.Error())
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
		h.renderError(w, r, "Error deactivating price: "+err.Error())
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
		h.renderError(w, r, "Error deleting price: "+err.Error())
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
		h.renderError(w, r, "Error activating price: "+err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/pricing", p.ID), http.StatusSeeOther)
}

// ── PartsExportCSV — GET /parts/export.csv ──────────────────────────────────

func (h *Handler) PartsExportCSV(w http.ResponseWriter, r *http.Request) {
	parts, err := h.parts().ListPartsExport(r.Context())
	if err != nil {
		serverError(w, "database error", err)
		return
	}
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", `attachment; filename="parts.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Part Number", "Revision", "Description", "Detail", "Requested By", "Created Date", "Category", "Modified Date", "Active"})
	for _, p := range parts {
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
			fmt.Sprintf("%d", item.LineNumber),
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
		writeJSONError(w, http.StatusInternalServerError, "Error searching parts: "+err.Error())
		return
	}
	type result struct {
		ID          int    `json:"pnid"`
		PartNumber  string `json:"part_number"`
		Revision    string `json:"revision"`
		Description string `json:"description"`
		Detail      string `json:"detail"`
	}
	out := make([]result, len(matches))
	for i, m := range matches {
		out[i] = result(m)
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
		writeJSONError(w, http.StatusInternalServerError, "Error loading BOM: "+err.Error())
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

// PopoutPartBelowMin renders the on-order qty and open PO lines behind a part's Below Min badge (#386).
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
// Returns the filename buildAttachmentFileName would produce, so the Browse
// live preview in part_attachments.html matches the saved name exactly (#558).
func (h *Handler) APIPartAttachmentName(w http.ResponseWriter, r *http.Request) {
	id, ok := pathIDJSON(w, r, "id")
	if !ok {
		return
	}
	p, err := h.fetchPartBasic(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Error loading part: "+err.Error())
		return
	}
	q := r.URL.Query()
	name := buildAttachmentFileName(p.PartNumber, q.Get("rev"), p.Description, q.Get("category"), q.Get("ext"))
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

	var body struct {
		ImageData string `json:"image_data"`
		Rev       string `json:"rev"`
		OrderID   string `json:"order_id"`
		Comment   string `json:"comment"`
	}
	if !decodeJSONBody(w, r, &body) {
		return
	}

	ext, data, err := decodePastedImage(body.ImageData)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	p, err := h.fetchPartBasic(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Error loading part: "+err.Error())
		return
	}

	name := buildAttachmentFileName(p.PartNumber, body.Rev, p.Description, "Photo", ext)
	finalName, err := writeIntoDocControlUnique(h.cfg().DocControlRoot, name, ext, data)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Error saving image: "+err.Error())
		return
	}

	if err := h.insertAttachmentRow(r.Context(), id, "LOCAL:"+finalName, body.Rev, "Photo", intPtrOrNil(body.OrderID), body.Comment,
		nil, nil, hashBytes(data)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Error adding attachment: "+err.Error())
		return
	}

	writeJSON(w, map[string]any{"ok": true})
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
		if err == sql.ErrNoRows {
			writeJSONError(w, http.StatusNotFound, "Attachment not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Error loading attachment: "+err.Error())
		return
	}
	oldFileName := old.FileName

	var body struct {
		ImageData string `json:"image_data"`
		Rev       string `json:"rev"`
		OrderID   string `json:"order_id"`
		Comment   string `json:"comment"`
	}
	if !decodeJSONBody(w, r, &body) {
		return
	}

	ext, data, err := decodePastedImage(body.ImageData)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	p, err := h.fetchPartBasic(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Error loading part: "+err.Error())
		return
	}

	name := buildAttachmentFileName(p.PartNumber, body.Rev, p.Description, "Photo", ext)
	finalName, err := writeIntoDocControlUnique(h.cfg().DocControlRoot, name, ext, data)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Error saving image: "+err.Error())
		return
	}

	if err := h.attachments().ReplacePartAttachmentPhoto(r.Context(), attachments.PartAttachment{ID: attID,
		PartRevision: body.Rev, Category: "Photo", SortOrder: intPtrOrNil(body.OrderID), Comment: body.Comment,
		FileName: "LOCAL:" + finalName, Hash: hashBytes(data)}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Error updating attachment: "+err.Error())
		return
	}

	if urlutil.IsLocalFile(oldFileName) {
		if err := deleteAttachmentFileIfUnshared(r.Context(), h.partFileInUse,
			attID, oldFileName, h.cfg().DocControlRoot, urlutil.StripLocalPrefix(oldFileName)); err != nil {
			writeJSON(w, map[string]any{"ok": true, "warning": "Attachment updated, but the old file could not be removed: " + err.Error()})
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
		if err == sql.ErrNoRows {
			writeJSONError(w, http.StatusNotFound, "Attachment not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Error loading attachment: "+err.Error())
		return
	}
	srcFile := src.FileName
	rev := src.PartRevision
	if !urlutil.IsLocalFile(srcFile) || urlutil.IsLocalDir(srcFile) || !urlutil.IsPDF(urlutil.FileBaseName(srcFile)) {
		writeJSONError(w, http.StatusBadRequest, "Thumbnails can only be generated from a local PDF attachment.")
		return
	}

	path, ok := safePath(h.cfg().DocControlRoot, urlutil.LocalFileURL(srcFile, ""))
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "Invalid attachment path.")
		return
	}
	pdfBytes, err := os.ReadFile(path)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Error reading PDF: "+err.Error())
		return
	}

	page, err := renderPDFFirstPage(pdfBytes, 150)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Error rendering PDF: "+err.Error())
		return
	}

	p, err := h.fetchPartBasic(r.Context(), id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Error loading part: "+err.Error())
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
			writeJSONError(w, http.StatusInternalServerError, "Error encoding image: "+err.Error())
			return
		}
		if err := h.saveGeneratedAttachment(r.Context(), id, rev, spec.category, p.PartNumber, p.Description, data); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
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
	if err == sql.ErrNoRows {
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
	name := buildAttachmentFileName(partNumber, rev, description, category, ".png")

	existing, err := h.attachments().GetGeneratedAttachment(ctx, partID, category)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("Error loading existing attachment: %w", err)
	}

	finalName := name
	if urlutil.IsLocalFile(existing.FileName) && strings.EqualFold(urlutil.StripLocalPrefix(existing.FileName), name) {
		if err := replaceDocControlData(h.cfg().DocControlRoot, name, data); err != nil {
			return fmt.Errorf("Error saving image: %w", err)
		}
	} else {
		var err error
		finalName, err = writeIntoDocControlUnique(h.cfg().DocControlRoot, name, ".png", data)
		if err != nil {
			return fmt.Errorf("Error saving image: %w", err)
		}
	}
	if err := h.upsertGeneratedAttachment(ctx, partID, rev, category, "LOCAL:"+finalName, hashBytes(data)); err != nil {
		return fmt.Errorf("Error saving attachment: %w", err)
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
func (h *Handler) generateThumbnailFromPhoto(ctx context.Context, partID int, part models.Part, photoData []byte) {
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
