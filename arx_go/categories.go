package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"arx/internal/parts"
)

// loadPartCategories caches the part_category rows on the Handler so the hot
// render path stays DB-free, falling back to the built-in defaults when no DB
// is connected or the read fails. Safe to call when db is nil.
func (h *Handler) loadPartCategories(ctx context.Context) {
	cats, unread := parts.DefaultCategories(), false
	if h.database() != nil {
		if rows, err := h.fetchPartCategories(ctx); err != nil {
			log.Printf("warning: could not load part categories: %v", err)
			unread = true
		} else {
			cats = rows
		}
	}
	h.updateFromDB(ctx, func(s *runtimeState) { s.partCategories, s.partCategoriesUnread = cats, unread })
}

// fetchPartCategories reads part_category in editor order (#194).
func (h *Handler) fetchPartCategories(ctx context.Context) ([]parts.Category, error) {
	return h.parts().ListCategories(ctx)
}

// categoriesInUse lists, sorted, the used codes that keep would remove.
func categoriesInUse(usage map[string]int, keep map[string]bool) []string {
	var blocked []string
	for code, n := range usage {
		if !keep[code] {
			blocked = append(blocked, fmt.Sprintf("%s (%d parts)", code, n))
		}
	}
	sort.Strings(blocked)
	return blocked
}

// savePartCategories upserts cats (in order) and deletes codes not in cats, in
// one transaction. FK_part_category rejects deleting a code a part still uses.
func (h *Handler) savePartCategories(ctx context.Context, cats []parts.Category) error {
	return h.inTx(ctx, func(tx *txLogger) error {
		return parts.New(tx).SaveCategories(ctx, cats)
	})
}

// applyCategoryTabs resolves p.Category against the configured categories and
// sets p.Tabs, which the part_detail_tabs partial uses to show/hide detail tabs,
// and p.CategoryTip, the header bar's category tooltip.
func (h *Handler) applyCategoryTabs(p *parts.Part) {
	cats := h.st().partCategories
	p.Tabs = parts.TabsForCategory(cats, p.Category)
	p.CategoryTip = parts.CategoryTooltip(cats, p.Category)
}

// notBoughtNote is the warning on a PO line for a part whose category isn't Purchased (#691); "" for
// a Purchased, blank or unknown category.
func (h *Handler) notBoughtNote(category string, hasBOM bool) string {
	cats := h.st().partCategories
	i := slices.IndexFunc(cats, func(c parts.Category) bool { return c.Code == category })
	if i < 0 || cats[i].Purchased {
		return ""
	}
	note := category + " parts aren't normally bought."
	if hasBOM {
		note += " This line doesn't order the material on its BOM."
	}
	return note
}

// SettingsCategoriesSave persists the part-category editor table to the
// part_category table (#194). Rows are submitted indexed (code_i, label_i,
// description_i, bom_i, ...) with cat_count rows; rows with an empty or repeated code are
// dropped. Removing a code that parts still use is refused.
func (h *Handler) SettingsCategoriesSave(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		http.Redirect(w, r, "/settings", http.StatusFound)
		return
	}
	settingsError := func(msg string) {
		h.render(w, r, "settings/settings.html", h.settingsData(r, map[string]any{"Error": msg}))
	}
	if h.st().partCategoriesUnread {
		// The form showed the built-in defaults; saving them would overwrite the stored rows (#671).
		h.loadPartCategories(r.Context())
		if h.st().partCategoriesUnread {
			settingsError("Nothing was saved: the part categories could not be read from the database. Check that all database migrations have been applied.")
			return
		}
		settingsError("Nothing was saved: the form was showing the built-in part categories. It now shows the ones in the database; make your change again.")
		return
	}
	n, _ := strconv.Atoi(r.FormValue("cat_count"))
	var cats []parts.Category
	seen := map[string]bool{}
	for i := range n {
		code := strings.ToUpper(strings.TrimSpace(r.FormValue("code_" + strconv.Itoa(i))))
		if code == "" || seen[code] {
			continue
		}
		seen[code] = true
		cats = append(cats, parts.Category{
			Code:        code,
			Label:       strings.TrimSpace(r.FormValue("label_" + strconv.Itoa(i))),
			Description: strings.TrimSpace(r.FormValue("description_" + strconv.Itoa(i))),
			Purchased:   r.FormValue("purchased_"+strconv.Itoa(i)) == "1",
			CategoryTabs: parts.CategoryTabs{
				BOM:       r.FormValue("bom_"+strconv.Itoa(i)) == "1",
				Orders:    r.FormValue("orders_"+strconv.Itoa(i)) == "1",
				Pricing:   r.FormValue("pricing_"+strconv.Itoa(i)) == "1",
				MfgParts:  r.FormValue("mfgparts_"+strconv.Itoa(i)) == "1",
				Suppliers: r.FormValue("suppliers_"+strconv.Itoa(i)) == "1",
				Inventory: r.FormValue("inventory_"+strconv.Itoa(i)) == "1",
			},
		})
	}
	if len(cats) == 0 {
		settingsError("At least one part category is required.")
		return
	}
	usage, err := h.parts().CategoryUsage(r.Context())
	if err != nil {
		settingsError(h.userErr("Could not save categories", err))
		return
	}
	if blocked := categoriesInUse(usage, seen); len(blocked) > 0 {
		settingsError("Cannot remove part categories still used by parts: " + strings.Join(blocked, ", ") + ". Reassign those parts first.")
		return
	}
	if err := h.savePartCategories(r.Context(), cats); err != nil {
		settingsError(h.userErr("Could not save categories", err))
		return
	}
	h.loadPartCategories(r.Context())
	http.Redirect(w, r, "/settings", http.StatusFound)
}
