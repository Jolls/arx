package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	arxbase "arx/internal/config"

	"arx/internal/parts"
)

// TestSettingsCategoriesSave_NoDatabaseRedirects covers the h.database() == nil
// short-circuit: with no DB connected, SettingsCategoriesSave must redirect to
// /settings without attempting any app_config write (which would nil-pointer or
// error against a nil db).
func TestSettingsCategoriesSave_NoDatabaseRedirects(t *testing.T) {
	h := New(nil, &arxbase.Config{}, templatesFS, nil)

	vals := url.Values{"cat_count": {"1"}, "code_0": {"BUY"}, "label_0": {"Purchased"}}
	req := httptest.NewRequest(http.MethodPost, "/settings/categories/save", nil)
	req.PostForm = vals

	rec := httptest.NewRecorder()
	h.SettingsCategoriesSave(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("SettingsCategoriesSave(no db): status %d, want %d. body: %s", rec.Code, http.StatusFound, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/settings" {
		t.Errorf("SettingsCategoriesSave(no db): redirect Location = %q, want \"/settings\"", loc)
	}
}

// TestLoadPartCategories_NoDatabaseUsesDefaults: with no DB connected the cache
// falls back to the built-in defaults without touching the database.
func TestLoadPartCategories_NoDatabaseUsesDefaults(t *testing.T) {
	h := New(nil, &arxbase.Config{}, templatesFS, nil)
	h.update(func(s *runtimeState) { s.partCategories = nil })
	h.loadPartCategories(context.Background())
	if got, want := h.st().partCategories, parts.DefaultCategories(); !reflect.DeepEqual(got, want) {
		t.Errorf("partCategories = %+v, want DefaultCategories", got)
	}
}

// Create RFQs orders FAB (#671) and MFG (#690) parts themselves, like BUY, but not ASM.
func TestFABIsPurchased(t *testing.T) {
	h := New(nil, &arxbase.Config{}, templatesFS, nil)
	h.loadPartCategories(context.Background())
	for code, want := range map[string]bool{"BUY": true, "FAB": true, "MFG": true, "ASM": false} {
		if got := h.isPurchasedCategory(code); got != want {
			t.Errorf("isPurchasedCategory(%s) = %v, want %v", code, got, want)
		}
	}
}

func TestCategoriesInUse(t *testing.T) {
	usage := map[string]int{"BUY": 3, "ASM": 1, "RAW": 2}
	if got, want := categoriesInUse(usage, map[string]bool{"ASM": true}), []string{"BUY (3 parts)", "RAW (2 parts)"}; !reflect.DeepEqual(got, want) {
		t.Errorf("categoriesInUse = %v, want %v", got, want)
	}
	if got := categoriesInUse(nil, map[string]bool{"ASM": true}); len(got) != 0 {
		t.Errorf("categoriesInUse(no usage) = %v, want empty", got)
	}
}
