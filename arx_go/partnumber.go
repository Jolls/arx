package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"arx/arx_go/models"
	"arx/internal/parts"
)

// partNumberingKey is the app_config key holding the base-number config as JSON.
const partNumberingKey = "part_numbering"

// numberingDocKey is the app_config key holding the part id of the part
// numbering procedure document (#440); blank = none.
const numberingDocKey = "part_numbering_doc"

// numberingDoc returns the configured numbering document part, nil when none is
// set. An error means the setting could not be read, which is not "none".
func (h *Handler) numberingDoc(ctx context.Context) (*parts.PartRef, error) {
	ref, err := h.parts().PartByConfigKey(ctx, numberingDocKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		log.Printf("warning: load part numbering document: %v", err)
		return nil, err
	}
	return &ref, nil
}

// loadBaseNumberConfig returns the configured base-number settings, falling
// back to the built-in default when nothing is saved or the saved JSON is
// unreadable.
func (h *Handler) loadBaseNumberConfig(ctx context.Context) models.BaseNumberConfig {
	raw := h.appConfigGetOr(ctx, partNumberingKey, "")
	if raw == "" {
		return models.DefaultBaseNumberConfig()
	}
	var cfg models.BaseNumberConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil || cfg.Separator == "" || cfg.Width <= 0 {
		return models.DefaultBaseNumberConfig()
	}
	return cfg
}

// nextBaseNumber suggests the next available base-number segment, given the
// configured separator/segment position, by scanning all existing
// part_number values. It is a suggestion only — the DB unique constraint on
// part_number still catches collisions at save time.
func (h *Handler) nextBaseNumber(ctx context.Context) (string, error) {
	cfg := h.loadBaseNumberConfig(ctx)

	partNumbers, err := h.parts().ListPartNumbers(ctx)
	if err != nil {
		return "", err
	}

	return suggestBaseNumber(cfg, partNumbers), nil
}

// suggestBaseNumber is the pure computation behind nextBaseNumber: parse the
// configured segment out of each part number, then apply cfg.Mode to pick
// the suggestion. Split out so it's testable without a DB.
func suggestBaseNumber(cfg models.BaseNumberConfig, partNumbers []string) string {
	gapFill := cfg.Mode == "next_open_after"
	var used map[int]bool
	if gapFill {
		used = map[int]bool{}
	}
	max := 0
	for _, pn := range partNumbers {
		segs := strings.Split(pn, cfg.Separator)
		if cfg.SegmentIndex < 0 || cfg.SegmentIndex >= len(segs) {
			continue
		}
		n, err := strconv.Atoi(segs[cfg.SegmentIndex])
		if err != nil {
			continue
		}
		if gapFill {
			used[n] = true
		} else if n > max {
			max = n
		}
	}

	var next int
	if gapFill {
		next = cfg.Floor
		for used[next] {
			next++
		}
	} else {
		next = max + 1
	}

	return fmt.Sprintf("%0*d", cfg.Width, next)
}

// PartsNextNumber — GET /api/parts/next-number. Returns the suggested next
// base number as JSON for the New Part form's helper text.
func (h *Handler) PartsNextNumber(w http.ResponseWriter, r *http.Request) {
	suggestion, err := h.nextBaseNumber(r.Context())
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"suggestion": suggestion})
}

// SettingsPartNumberingSave persists the base-number config to app_config.
func (h *Handler) SettingsPartNumberingSave(w http.ResponseWriter, r *http.Request) {
	if h.database() == nil {
		http.Redirect(w, r, "/settings", http.StatusFound)
		return
	}
	// Resolved before any write, so an unknown part number saves nothing.
	// The field is absent (disabled) when Settings could not load it: keep the value.
	docID := ""
	_ = r.FormValue("numbering_doc_part_number") // parses the form
	_, docSent := r.PostForm["numbering_doc_part_number"]
	if pn := strings.TrimSpace(r.FormValue("numbering_doc_part_number")); pn != "" {
		ref, err := h.parts().GetPartByNumber(r.Context(), pn)
		if errors.Is(err, sql.ErrNoRows) {
			h.render(w, r, "settings/settings.html", h.settingsData(w, r, map[string]any{
				"Error": fmt.Sprintf("Part numbering document: part %q does not exist.", pn),
			}))
			return
		}
		if err != nil {
			h.renderError(w, r, "Could not save part numbering settings: "+err.Error())
			return
		}
		docID = strconv.Itoa(ref.ID)
	}
	segmentIndex, _ := strconv.Atoi(r.FormValue("segment_index"))
	width, _ := strconv.Atoi(r.FormValue("width"))
	floor, _ := strconv.Atoi(r.FormValue("floor"))
	mode := r.FormValue("mode")
	if mode != "next_open_after" {
		mode = "max_plus_one"
	}
	cfg := models.BaseNumberConfig{
		Separator:    r.FormValue("separator"),
		SegmentIndex: segmentIndex,
		Width:        width,
		Mode:         mode,
		Floor:        floor,
	}
	data, _ := json.Marshal(cfg)
	if err := h.appConfigSet(r.Context(), partNumberingKey, string(data)); err != nil {
		h.renderError(w, r, "Could not save part numbering settings: "+err.Error())
		return
	}
	if docSent {
		if err := h.appConfigSet(r.Context(), numberingDocKey, docID); err != nil {
			h.renderError(w, r, "Could not save part numbering settings: "+err.Error())
			return
		}
	}
	http.Redirect(w, r, "/settings", http.StatusFound)
}
