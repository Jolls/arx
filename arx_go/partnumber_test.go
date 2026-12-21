package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	arxbase "arx/internal/config"
	"arx/internal/parts"
)

func TestSuggestBaseNumber(t *testing.T) {
	cfg := parts.BaseNumberConfig{Separator: "-", SegmentIndex: 1, Width: 5, Mode: "max_plus_one"}

	t.Run("max_plus_one with no existing parts", func(t *testing.T) {
		got := suggestBaseNumber(cfg, nil)
		if got != "00001" {
			t.Errorf("got %q, want 00001", got)
		}
	})

	t.Run("max_plus_one increments past the highest existing number", func(t *testing.T) {
		got := suggestBaseNumber(cfg, []string{"010-00003-01", "010-00007-01", "020-00002-01"})
		if got != "00008" {
			t.Errorf("got %q, want 00008", got)
		}
	})

	t.Run("max_plus_one ignores unparsable or short part numbers", func(t *testing.T) {
		got := suggestBaseNumber(cfg, []string{"010-00005-01", "not-a-number", "onlyonesegment"})
		if got != "00006" {
			t.Errorf("got %q, want 00006", got)
		}
	})

	t.Run("next_open_after fills a gap at or above floor", func(t *testing.T) {
		gapCfg := cfg
		gapCfg.Mode = "next_open_after"
		gapCfg.Floor = 300
		got := suggestBaseNumber(gapCfg, []string{"010-00300-01", "010-00301-01", "010-00305-01"})
		if got != "00302" {
			t.Errorf("got %q, want 00302", got)
		}
	})

	t.Run("next_open_after leaves smart numbers below floor untouched", func(t *testing.T) {
		gapCfg := cfg
		gapCfg.Mode = "next_open_after"
		gapCfg.Floor = 300
		got := suggestBaseNumber(gapCfg, []string{"010-00099-01", "010-00150-01"})
		if got != "00300" {
			t.Errorf("got %q, want 00300", got)
		}
	})

	t.Run("edge cases", func(t *testing.T) {
		gap := cfg
		gap.Mode, gap.Floor = "next_open_after", 5
		under := cfg
		under.Separator = "_"
		wide := cfg
		wide.Width = 2
		for _, c := range []struct {
			name string
			cfg  parts.BaseNumberConfig
			pns  []string
			want string
		}{
			{"gap-fill with no parts starts at floor", gap, nil, "00005"},
			{"gap-fill skips a contiguous run from floor", gap, []string{"a-00005", "a-00006", "a-00007"}, "00008"},
			{"max_plus_one ignores a negative segment", under, []string{"x_-5"}, "00001"},
			{"a number wider than Width is not truncated", wide, []string{"a-123"}, "124"},
		} {
			if got := suggestBaseNumber(c.cfg, c.pns); got != c.want {
				t.Errorf("%s: got %q, want %q", c.name, got, c.want)
			}
		}
	})
}

// #580 B1#13: a form that fails to parse is a 400, not a save of an empty form.
func TestSettingsPartNumberingSave_BadFormReturns400(t *testing.T) {
	db, err := sql.Open("failing-driver", "")
	if err != nil {
		t.Fatal(err)
	}
	h := New(db, &arxbase.Config{SessionSecret: "x"}, templatesFS, nil)
	if err := h.loadTemplates(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/settings/part-numbering", strings.NewReader("a=%zz"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.SettingsPartNumberingSave(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status %d, want 400", rec.Code)
	}
}
