package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"

	"arx/internal/digikey"
	"arx/internal/docfiles"
	"arx/internal/parts"
)

// ── PartSourcing — GET /part/{id}/suppliers ──────────────────────────────────

func (h *Handler) PartSourcing(w http.ResponseWriter, r *http.Request) {
	digiKeyEnabled := h.cfg().DigiKeyEnabled()
	var links []parts.SupplierPart
	var units []parts.UOM
	var manufacturers []parts.Manufacturer
	var pricesBySupplier map[int][]parts.Price
	var attsByLink map[int][]parts.Attachment
	data, _, ok := h.partTab(w, r, "suppliers", func(ctx context.Context, pid int) (err error) {
		return parallel(ctx,
			func(ctx context.Context) error {
				var err error
				if links, err = h.fetchSupplierLinks(r.WithContext(ctx), pid); err != nil {
					return pageErr("Error retrieving supplier links", err)
				}
				return nil
			},
			func(ctx context.Context) error {
				units, _ = h.parts().ListUOMs(ctx)
				return nil
			},
			func(ctx context.Context) error {
				if digiKeyEnabled {
					// Only fetched for the DigiKey manufacturer picker — skip the query
					// entirely on every other Sourcing tab render.
					manufacturers, _ = h.fetchManufacturers(r.WithContext(ctx))
				}
				return nil
			},
			func(ctx context.Context) error {
				pricesBySupplier = h.fetchActivePricesBySupplier(r.WithContext(ctx), pid)
				return nil
			},
			func(ctx context.Context) error {
				attsByLink = h.fetchAttachmentsByVendor(r.WithContext(ctx), pid, supplierScopeCol)
				return nil
			},
		)
	})
	if !ok {
		return
	}
	maps.Copy(data, map[string]any{
		"Links":             links,
		"PricesBySupplier":  pricesBySupplier,
		"AttachmentsByLink": attsByLink,
		"Units":             units,
		"Manufacturers":     manufacturers,
		"DigiKeyEnabled":    digiKeyEnabled,
	})
	h.render(w, r, "parts/part_sourcing.html", data)
}

// ── SupplierPartCreate — POST /part/{id}/suppliers ───────────────────────────

// SupplierPartCreate adds a supplier link. When the Add Supplier form was
// filled via the DigiKey lookup (issue #27), the optional dk_* fields carry
// prices/datasheet/photo/manufacturer data the user chose to import; those
// are written in the same transaction as the supplier link so a failure
// midway never leaves a supplier link with half-imported data.
func (h *Handler) SupplierPartCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "suppliers")
	if !ok {
		return
	}
	supplierIDStr := strings.TrimSpace(r.FormValue("supplier_id"))
	if supplierIDStr == "" {
		h.renderSourcingWithError(w, r, "Supplier is required", nil, supplierPartFromForm(r))
		return
	}
	supplierID, err := strconv.Atoi(supplierIDStr)
	if err != nil {
		h.renderSourcingWithError(w, r, "Error adding supplier link: "+err.Error(), nil, supplierPartFromForm(r))
		return
	}

	// Downloaded and written to DOC_CONTROL_ROOT before the transaction opens
	// (#62): each fetch can block for up to digikeyFileTimeout, and doing that
	// while holding a DB transaction open would tie up a pool connection for
	// no reason — the file writes aren't part of the SQL transaction anyway.
	preparedFiles, importedPart, err := h.prepareDigiKeyFiles(r.Context(), r, p.ID)
	if err != nil {
		h.renderSourcingWithError(w, r, err.Error(), nil, supplierPartFromForm(r))
		return
	}

	// The error renders after inTx has rolled back (#432): renderSourcingWithError reads through the pool.
	var pricesInserted bool
	var photoForThumbnail []byte
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		sp := supplierPartFromForm(r)
		sp.PartID = p.ID
		if err := parts.New(tx).CreateSupplierPart(r.Context(), *sp); err != nil {
			return fmt.Errorf("Error adding supplier link: %w", err)
		}

		var err error
		pricesInserted, photoForThumbnail, err = h.applyDigiKeyImportExtras(r, tx, p.ID, supplierID, preparedFiles)
		return err
	}); err != nil {
		h.renderSourcingWithError(w, r, err.Error(), nil, supplierPartFromForm(r))
		return
	}
	// Matches the trigger PriceCreate/PriceEdit use: fire only when a price
	// row actually landed, not merely when the user checked "import prices".
	if pricesInserted {
		h.ensureDefaultSupplier(r.Context(), p.ID, supplierID)
	}
	// Best-effort, like ensureDefaultSupplier above: runs after the supplier
	// link is already committed, so a thumbnail failure must not undo it.
	// importedPart is always populated here: photoForThumbnail is only set
	// when the Photo entry in preparedFiles was, which only happens after
	// prepareDigiKeyFiles has fetched the part.
	if photoForThumbnail != nil {
		h.generateThumbnailFromPhoto(r.Context(), p.ID, *importedPart, photoForThumbnail)
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/suppliers", p.ID), http.StatusFound)
}

// supplierPartFromForm rebuilds a SupplierPart from submitted form values so a
// failed create/update can redisplay what the user typed instead of losing it.
func supplierPartFromForm(r *http.Request) *parts.SupplierPart {
	sp := &parts.SupplierPart{
		SupplierPN:   strings.TrimSpace(r.FormValue("supplier_pn")),
		SupplierDesc: strings.TrimSpace(r.FormValue("supplier_desc")),
		LeadTime:     strings.TrimSpace(r.FormValue("lead_time")),
		SupplierName: strings.TrimSpace(r.FormValue("supplier_name")),
	}
	if v, err := strconv.Atoi(strings.TrimSpace(r.FormValue("supplier_id"))); err == nil {
		sp.SupplierID = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(r.FormValue("preference"))); err == nil {
		sp.Preference = &v
	}
	if v, err := parseDecimal(strings.TrimSpace(r.FormValue("min_increment"))); err == nil {
		sp.MinIncrement = &v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(r.FormValue("unit_id"))); err == nil {
		sp.UnitID = &v
	}
	return sp
}

// digikeyPreparedFile is a DigiKey datasheet/photo already downloaded and
// written into DOC_CONTROL_ROOT by prepareDigiKeyFiles, ready for its
// part_attachment row to be inserted once a transaction is open. data carries
// the raw bytes only for category "Photo", so generateThumbnailFromPhoto can
// build a Thumbnail from it without fetching the URL a second time. hash
// (#71) is computed from the downloaded bytes for every category, since data
// itself is discarded for anything other than Photo.
type digikeyPreparedFile struct {
	category string
	fileName string // "LOCAL:<name>"
	data     []byte
	hash     string
}

// prepareDigiKeyFiles downloads the datasheet/photo the user chose to import
// (issue #27) and copies them into DOC_CONTROL_ROOT like every other
// attachment (#62) rather than storing DigiKey's bare remote URL — a remote
// file_name isn't recognised as local by urlutil.IsLocalFile, so it silently
// never showed up in the part detail page's Photos card, and a remote
// "Datasheet" couldn't be used with Generate Thumbnail either.
//
// Runs before SupplierPartCreate opens its DB transaction: each download can
// block for up to digikeyFileTimeout, and the file writes aren't part of the
// SQL transaction anyway, so there's no reason to hold a transaction open
// across them. Returns the part it had to look up (for docfiles.BuildAttachmentFileName),
// or nil if neither dk_import_datasheet nor dk_import_photo was requested.
func (h *Handler) prepareDigiKeyFiles(ctx context.Context, r *http.Request, partID int) (files []digikeyPreparedFile, part *parts.Part, err error) {
	for _, imp := range []struct{ flag, urlField, category, defaultExt string }{
		{"dk_import_datasheet", "dk_datasheet_url", "Datasheet", ".pdf"},
		{"dk_import_photo", "dk_photo_url", "Photo", ".jpg"},
	} {
		if r.FormValue(imp.flag) != "1" {
			continue
		}
		fileURL := strings.TrimSpace(r.FormValue(imp.urlField))
		if fileURL == "" {
			continue
		}
		if h.cfg().DocControlRoot == "" {
			return nil, nil, errors.New("DOC_CONTROL_ROOT is not configured; cannot import DigiKey files")
		}
		if part == nil {
			fetched, ferr := h.fetchPartBasic(ctx, partID)
			if ferr != nil {
				return nil, nil, fmt.Errorf("could not load part for DigiKey import: %w", ferr)
			}
			part = &fetched
		}
		data, ferr := h.dk.FetchFile(ctx, fileURL)
		if ferr != nil {
			return nil, nil, fmt.Errorf("could not download DigiKey %s: %w", strings.ToLower(imp.category), ferr)
		}
		ext := imp.defaultExt
		if u, perr := url.Parse(fileURL); perr == nil {
			if e := path.Ext(u.Path); e != "" {
				ext = e
			}
		}
		name := docfiles.BuildAttachmentFileName(part.PartNumber, "", part.Description, imp.category, ext)
		finalName, werr := docfiles.WriteIntoUnique(h.cfg().DocControlRoot, name, ext, data)
		if werr != nil {
			return nil, nil, fmt.Errorf("could not save imported %s: %w", strings.ToLower(imp.category), werr)
		}
		pf := digikeyPreparedFile{category: imp.category, fileName: "LOCAL:" + finalName, hash: docfiles.HashBytes(data)}
		if imp.category == "Photo" {
			pf.data = data
		}
		files = append(files, pf)
	}
	return files, part, nil
}

// applyDigiKeyImportExtras writes the optional DigiKey-imported price breaks,
// datasheet/photo attachment rows (already downloaded by prepareDigiKeyFiles),
// and manufacturer link submitted alongside a new supplier link. A no-op when
// none of the dk_* fields are present, so a plain (non-imported) Add Supplier
// submit is unaffected. Returns whether at least one price row was actually
// inserted (as opposed to skipped as a pre-existing active price), which the
// caller uses to decide whether to run ensureDefaultSupplier.
// photoForThumbnail is the raw bytes of a "dk_import_photo" download, returned
// only when the user also checked "dk_generate_thumbnail" — the caller uses it
// to build the /parts hover-tooltip Thumbnail after the transaction commits.
func (h *Handler) applyDigiKeyImportExtras(r *http.Request, tx *txLogger, partID, supplierID int, preparedFiles []digikeyPreparedFile) (pricesInserted bool, photoForThumbnail []byte, err error) {
	ctx := r.Context()
	svc := parts.New(tx)

	if r.FormValue("dk_import_prices") == "1" {
		var breaks []digikey.PriceBreak
		if raw := r.FormValue("dk_prices_json"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &breaks); err != nil {
				return false, nil, fmt.Errorf("could not read imported prices: %w", err)
			}
		}
		effectiveDate := h.userNow(r).Format("2006-01-02")
		for _, b := range breaks {
			// An active price already at this pack size is left alone (inserted=false).
			inserted, err := svc.ImportPrice(ctx, partID, supplierID, decimal.NewFromFloat(b.BreakQuantity), decimal.NewFromFloat(b.UnitPrice), decimal.NewFromFloat(b.TotalPrice), effectiveDate)
			if err != nil {
				return false, nil, fmt.Errorf("could not save imported price: %w", err)
			}
			pricesInserted = pricesInserted || inserted
		}
	}

	for _, pf := range preparedFiles {
		if err := svc.CreateImportedAttachment(ctx, partID, pf.fileName, pf.category, "Imported from DigiKey", pf.hash); err != nil {
			return false, nil, fmt.Errorf("could not save imported %s: %w", strings.ToLower(pf.category), err)
		}
		if pf.category == "Photo" && r.FormValue("dk_generate_thumbnail") == "1" {
			photoForThumbnail = pf.data
		}
	}

	mfgChoice := strings.TrimSpace(r.FormValue("dk_mfg_choice"))
	mfgPartNumber := strings.TrimSpace(r.FormValue("dk_mfg_part_number"))
	if mfgChoice != "" && mfgChoice != "skip" && mfgPartNumber != "" {
		var mfgID int
		if mfgChoice == "create" {
			mfgName := strings.TrimSpace(r.FormValue("dk_mfg_name"))
			if mfgName == "" {
				return pricesInserted, nil, errors.New("manufacturer name is required to create a new manufacturer")
			}
			newID, err := svc.CreateManufacturer(ctx, mfgName)
			if err == parts.ErrCompanyNameTaken {
				return pricesInserted, nil, fmt.Errorf("a company named %q already exists — pick it from the manufacturer list instead", mfgName)
			}
			if err != nil {
				return pricesInserted, nil, fmt.Errorf("could not create manufacturer: %w", err)
			}
			mfgID = newID
		} else if mfgID, err = strconv.Atoi(mfgChoice); err != nil {
			return pricesInserted, nil, fmt.Errorf("could not save manufacturer part: %w", err)
		}
		// An MPN the part already has from this manufacturer is left alone.
		if err := svc.ImportMfgPart(ctx, partID, mfgID, mfgPartNumber); err != nil {
			return pricesInserted, nil, fmt.Errorf("could not save manufacturer part: %w", err)
		}
	}

	return pricesInserted, photoForThumbnail, nil
}

// ── SupplierPartEdit — GET /part/{id}/suppliers/{spID}/edit ──────────────────

func (h *Handler) SupplierPartEdit(w http.ResponseWriter, r *http.Request) {
	data, p, ok := h.partTab(w, r, "suppliers", nil)
	if !ok {
		return
	}
	spID, ok := h.pathID(w, r, "spID")
	if !ok {
		return
	}
	sp, err := h.parts().GetSupplierPart(r.Context(), spID, p.ID)
	if errors.Is(err, sql.ErrNoRows) {
		h.renderError(w, r, "Supplier link not found")
		return
	}
	if err != nil {
		h.renderError(w, r, "Error retrieving supplier link: "+err.Error())
		return
	}

	links, err := h.fetchSupplierLinks(r, p.ID)
	if err != nil {
		h.renderError(w, r, "Error retrieving supplier links: "+err.Error())
		return
	}
	units, _ := h.parts().ListUOMs(r.Context())
	digiKeyEnabled := h.cfg().DigiKeyEnabled()
	var manufacturers []parts.Manufacturer
	if digiKeyEnabled {
		manufacturers, _ = h.fetchManufacturers(r)
	}
	maps.Copy(data, map[string]any{
		"Links":             links,
		"EditingLink":       &sp,
		"PricesBySupplier":  h.fetchActivePricesBySupplier(r, p.ID),
		"AttachmentsByLink": h.fetchAttachmentsByVendor(r, p.ID, supplierScopeCol),
		"Units":             units,
		"Manufacturers":     manufacturers,
		"DigiKeyEnabled":    digiKeyEnabled,
	})
	h.render(w, r, "parts/part_sourcing.html", data)
}

// ── SupplierPartUpdate — POST /part/{id}/suppliers/{spID} ────────────────────

func (h *Handler) SupplierPartUpdate(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "suppliers")
	if !ok {
		return
	}
	spID, ok := h.pathID(w, r, "spID")
	if !ok {
		return
	}
	// fail renders the sourcing page with msg; a tx error renders after inTx has rolled back (#432).
	fail := func(msg string) {
		draft := supplierPartFromForm(r)
		draft.ID = spID
		h.renderSourcingWithError(w, r, msg, draft, nil)
	}
	supplierIDStr := strings.TrimSpace(r.FormValue("supplier_id"))
	if supplierIDStr == "" {
		fail("Supplier is required")
		return
	}
	supplierID, err := strconv.Atoi(supplierIDStr)
	if err != nil {
		fail("Error updating supplier link: " + err.Error())
		return
	}
	// Mirrors SupplierPartCreate: downloaded and written to DOC_CONTROL_ROOT
	// before the transaction opens (#62), since the fetch isn't part of the
	// SQL transaction anyway.
	preparedFiles, importedPart, err := h.prepareDigiKeyFiles(r.Context(), r, p.ID)
	if err != nil {
		fail(err.Error())
		return
	}

	var pricesInserted bool
	var photoForThumbnail []byte
	if err := h.inTx(r.Context(), func(tx *txLogger) error {
		sp := supplierPartFromForm(r)
		sp.ID, sp.PartID = spID, p.ID
		if err := parts.New(tx).UpdateSupplierPart(r.Context(), *sp); err != nil {
			return fmt.Errorf("Error updating supplier link: %w", err)
		}

		var err error
		pricesInserted, photoForThumbnail, err = h.applyDigiKeyImportExtras(r, tx, p.ID, supplierID, preparedFiles)
		return err
	}); err != nil {
		fail(err.Error())
		return
	}
	if pricesInserted {
		h.ensureDefaultSupplier(r.Context(), p.ID, supplierID)
	}
	if photoForThumbnail != nil {
		h.generateThumbnailFromPhoto(r.Context(), p.ID, *importedPart, photoForThumbnail)
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/suppliers", p.ID), http.StatusFound)
}

// ── SupplierPartDelete — POST /part/{id}/suppliers/{spID}/delete ─────────────

func (h *Handler) SupplierPartDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := h.partForWrite(w, r, "suppliers")
	if !ok {
		return
	}
	spID, ok := h.pathID(w, r, "spID")
	if !ok {
		return
	}
	if err := h.parts().DeleteSupplierPart(r.Context(), spID, p.ID); err != nil {
		h.renderError(w, r, "Error deleting supplier link: "+err.Error())
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/part/%d/suppliers", p.ID), http.StatusFound)
}

// ── helpers ──────────────────────────────────────────────────────────────────

func (h *Handler) fetchSupplierLinks(r *http.Request, partID int) ([]parts.SupplierPart, error) {
	return h.parts().ListSupplierParts(r.Context(), partID)
}

// fetchActivePricesBySupplier returns active prices for a part keyed by
// supplier_id, or nil on error.
func (h *Handler) fetchActivePricesBySupplier(r *http.Request, partID int) map[int][]parts.Price {
	out, _ := h.parts().ActivePricesBySupplier(r.Context(), partID)
	return out
}

// renderSourcingWithError re-renders the sourcing page in place after a failed
// create/update, so the user's input isn't lost. editing repopulates the Edit
// Supplier form (an in-progress edit of an existing link); draft repopulates
// the Add Supplier form. At most one of the two is non-nil.
func (h *Handler) renderSourcingWithError(w http.ResponseWriter, r *http.Request, errMsg string, editing, draft *parts.SupplierPart) {
	data, p, ok := h.partTab(w, r, "suppliers", nil)
	if !ok {
		return
	}
	links, _ := h.fetchSupplierLinks(r, p.ID)
	units, _ := h.parts().ListUOMs(r.Context())
	digiKeyEnabled := h.cfg().DigiKeyEnabled()
	var manufacturers []parts.Manufacturer
	if digiKeyEnabled {
		manufacturers, _ = h.fetchManufacturers(r)
	}
	maps.Copy(data, map[string]any{
		"Links":             links,
		"EditingLink":       editing,
		"AddDraft":          draft,
		"PricesBySupplier":  h.fetchActivePricesBySupplier(r, p.ID),
		"AttachmentsByLink": h.fetchAttachmentsByVendor(r, p.ID, supplierScopeCol),
		"Units":             units,
		"Manufacturers":     manufacturers,
		"DigiKeyEnabled":    digiKeyEnabled,
		"Error":             errMsg,
	})
	h.render(w, r, "parts/part_sourcing.html", data)
}

// nullableDecimal returns nil for empty/unparseable strings, otherwise the decimal value.
func nullableDecimal(s string) *decimal.Decimal {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	d, err := parseDecimal(s)
	if err != nil {
		return nil
	}
	return &d
}

// resolvePriceFields fills in a missing price_ea/price_pack from the other
// using pack_size, when only one was submitted (#75).
func resolvePriceFields(r *http.Request) (priceEA, pricePack *decimal.Decimal) {
	priceEA = nullableDecimal(r.FormValue("price_ea"))
	pricePack = nullableDecimal(r.FormValue("price_pack"))
	packSize, err := parseDecimal(r.FormValue("pack_size"))
	if err != nil || !packSize.IsPositive() {
		return priceEA, pricePack
	}
	if priceEA == nil && pricePack != nil {
		v := pricePack.Div(packSize)
		priceEA = &v
	} else if pricePack == nil && priceEA != nil {
		v := priceEA.Mul(packSize)
		pricePack = &v
	}
	return priceEA, pricePack
}

// APISupplierPN returns the supplier_pn, minimum order increment, and cheapest
// active unit price for a (part, supplier) pair, used to autofill a PO line
// (#76).
// GET /api/supplier-part?part_id=X&supplier_id=Y
func (h *Handler) APISupplierPN(w http.ResponseWriter, r *http.Request) {
	partID, err1 := strconv.Atoi(r.URL.Query().Get("part_id"))
	supplierID, err2 := strconv.Atoi(r.URL.Query().Get("supplier_id"))
	if err1 != nil || err2 != nil {
		writeJSON(w, map[string]string{"supplier_pn": ""})
		return
	}
	d, err := h.parts().GetSupplierPartDefaults(r.Context(), partID, supplierID)
	if err != nil {
		writeJSON(w, map[string]string{"supplier_pn": ""})
		return
	}

	resp := map[string]any{"supplier_pn": d.SupplierPN}
	if d.MinIncrement != nil && d.MinIncrement.IsPositive() {
		resp["min_increment"] = *d.MinIncrement
	}
	if d.PriceEA != nil {
		resp["price_ea"] = *d.PriceEA
	}
	writeJSON(w, resp)
}
