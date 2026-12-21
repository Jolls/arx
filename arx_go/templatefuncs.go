package main

import (
	"cmp"
	"errors"
	"fmt"
	"html/template"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"arx/internal/records"
	"arx/internal/docfiles"
	"arx/internal/parts"
	"arx/internal/urlutil"
)

// --- Template functions (core) ---------------------------------------------

// localTime converts an audit timestamp (timestamptz; pgx scans it in time.Local) to the
// viewing user's zone for display (#192). A nil loc (template tests not going through
// render) leaves t unchanged.
func localTime(loc *time.Location, t time.Time) time.Time {
	if loc == nil {
		return t
	}
	return t.In(loc)
}

func localTimePtr(loc *time.Location, t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	lt := localTime(loc, *t)
	return &lt
}

func coreTemplateFuncs() template.FuncMap {
	return template.FuncMap{
		"localTime":    localTime,
		"localTimePtr": localTimePtr,
		"filterRow":    filterRow,
		// dict builds a map from alternating string-key/value pairs so a
		// {{template}} call can pass more than one value to a named template
		// (a Go html/template block only ever receives a single ".").
		"dict": func(pairs ...any) (map[string]any, error) {
			if len(pairs)%2 != 0 {
				return nil, errors.New("dict: odd number of arguments")
			}
			m := make(map[string]any, len(pairs)/2)
			for i := 0; i < len(pairs); i += 2 {
				key, ok := pairs[i].(string)
				if !ok {
					return nil, errors.New("dict: keys must be strings")
				}
				m[key] = pairs[i+1]
			}
			return m, nil
		},
		"formatDate":           formatDate,
		"fileIcon":             urlutil.FileIcon,
		"isHTTPURL":            urlutil.IsHTTPURL,
		"isLocalDir":           urlutil.IsLocalDir,
		"isLocalFile":          urlutil.IsLocalFile,
		"localFileURL":         func(val string) string { return urlutil.LocalFileURL(val, "/local/") },
		"fileBaseName":         urlutil.FileBaseName,
		"displayLink":          urlutil.StripLocalPrefix,
		"attachLabel":          attachLabel,
		"attachHref":           attachHref,
		"isPDF":                urlutil.IsPDF,
		"isImage":              urlutil.IsImage,
		"deref": func(d *decimal.Decimal) decimal.Decimal {
			if d == nil {
				return decimal.Zero
			}
			return *d
		},
		"tracksLots": parts.TracksLots,
		"derefInt": func(i *int) int {
			if i == nil {
				return 0
			}
			return *i
		},
		"intOrBlank": intOrBlank,
		"orDash":     orDash,
		"plural":     plural,
		"crumbs":     crumbs,
		"packSizeStr": func(d *decimal.Decimal) string {
			if d == nil {
				return "—"
			}
			return d.String()
		},
		"supplierPrefLabel": func(i *int) string {
			if i == nil {
				return ""
			}
			switch *i {
			case 1:
				return "Primary"
			case 2:
				return "Alternate"
			case 3:
				return "Backup"
			default:
				return strconv.Itoa(*i)
			}
		},
		"categoryCtx": func(opts []string, current, inputID string) map[string]any {
			return map[string]any{"Opts": opts, "Current": current, "InputID": inputID}
		},
		"partCategoryCtx": func(cats any, selected string) map[string]any {
			return map[string]any{"Categories": cats, "Selected": selected}
		},
		"inList": func(list []string, val string) bool {
			return slices.Contains(list, val)
		},
		"not": func(v any) bool {
			if v == nil {
				return true
			}
			val := reflect.ValueOf(v)
			switch val.Kind() {
			case reflect.Bool:
				return !val.Bool()
			case reflect.String:
				return val.String() == ""
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				return val.Int() == 0
			case reflect.Slice, reflect.Map, reflect.Array:
				return val.Len() == 0
			case reflect.Pointer, reflect.Interface:
				return val.IsNil()
			default:
				return false
			}
		},
		"formatDateInput": func(t *time.Time) string {
			if t == nil {
				return ""
			}
			return t.Format("2006-01-02")
		},
		"formatDateTime": func(t time.Time) string {
			if t.IsZero() {
				return "—"
			}
			return t.Format("2006-01-02 15:04")
		},
		// Record pages' datetime helpers (#511): nil-safe pointer variants.
		"formatDateTimePtr": func(t *time.Time) string {
			if t == nil {
				return ""
			}
			return t.Format("2006-01-02 15:04")
		},
		"formatDateTimeInput": func(t *time.Time) string {
			if t == nil {
				return ""
			}
			return t.Format("2006-01-02T15:04")
		},
		"formatDateTimeFull": func(t *time.Time) string {
			if t == nil {
				return ""
			}
			return t.Format("2006-01-02 3:04 PM")
		},
		"isQuerySpec": func(s string) bool { return strings.HasPrefix(s, "query:") },
		"isAttachRow": isAttachRow,
		"imageURL": func(partNumber, val string) string {
			// docfiles.SanitizeFileNamePart must match the folder name APIRecordPasteResultImage
			// writes to, or the link 404s for any part number with an illegal filename char.
			return "/images/" + docfiles.SanitizeFileNamePart(partNumber) + "/" + val
		},
		// sanitizedPartNumber exposes the same folder-name sanitization to JS via a
		// data attribute, so client-side image URL building (paste_result_image.js)
		// matches the write path without needing a round-trip through the server.
		"sanitizedPartNumber": docfiles.SanitizeFileNamePart,
		"pfBadge": func(row records.ResultRow) template.HTML {
			res := row.Result
			if res == nil {
				// No saved result: MISSING only where edit mode flags it (CalcPF honors default_result).
				if row.CalcPF() == "MISSING" {
					return `<span class="badge bg-warning text-dark">MISSING</span>`
				}
				return `<span class="badge bg-secondary">—</span>`
			}
			if res.Result == "" {
				return `<span class="badge bg-warning text-dark">MISSING</span>`
			}
			if res.PassFail == nil {
				// Recorded but not evaluable (no bounds, non-numeric value or bound) — not a failure (#468).
				return `<span class="badge bg-secondary">—</span>`
			}
			if *res.PassFail {
				return `<span class="badge bg-success">PASS</span>`
			}
			return `<span class="badge bg-danger">FAIL</span>`
		},
		"applyFormat": applyResultFormat,
		"fmtOptFloat": func(d *decimal.Decimal) string {
			if d == nil || d.IsZero() {
				return ""
			}
			return d.String()
		},
		"mul":     func(a, b decimal.Decimal) decimal.Decimal { return a.Mul(b) },
		"printf":  templatePrintf,
		"isPos":   func(d decimal.Decimal) bool { return d.IsPositive() },
		"nonZero": func(d decimal.Decimal) bool { return !d.IsZero() },
		"decGE":   func(a, b decimal.Decimal) bool { return a.GreaterThanOrEqual(b) },
		"decGT":   func(a decimal.Decimal, n int) bool { return a.GreaterThan(decimal.NewFromInt(int64(n))) },
		"cityLine": func(city, state, zip string) string {
			var segs []string
			if city != "" {
				segs = append(segs, city)
			}
			if state != "" {
				segs = append(segs, state)
			}
			result := strings.Join(segs, ", ")
			if zip != "" {
				result += "  " + zip
			}
			return result
		},
	}
}

// intOrBlank renders a nullable int, "" for NULL. Use derefInt where the value is compared.
func intOrBlank(i *int) string {
	if i == nil {
		return ""
	}
	return strconv.Itoa(*i)
}

// orDash renders a string, nullable int or nullable date, with an em dash for ""/NULL.
func orDash(v any) (string, error) {
	var s string
	switch v := v.(type) {
	case string:
		s = v
	case *int:
		s = intOrBlank(v)
	case *time.Time:
		if v != nil {
			s = formatDate(v)
		}
	default:
		return "", fmt.Errorf("orDash: unsupported type %T", v)
	}
	return cmp.Or(s, "—"), nil
}

// plural renders a count with its noun: "1 lot", "3 lots". Regular nouns only.
func plural(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return strconv.Itoa(n) + " " + noun
}

type crumb struct{ Label, URL string }

// crumbs builds the breadcrumb partial's list: label/url pairs, then the current page's label.
// It takes any so a missing page value leaves a blank label instead of failing the page.
func crumbs(args ...any) ([]crumb, error) {
	if len(args)%2 != 1 {
		return nil, errors.New("crumbs: want label/url pairs and a final label")
	}
	text := func(v any) string {
		if v == nil {
			return ""
		}
		return fmt.Sprint(v)
	}
	var out []crumb
	for i := 0; i+1 < len(args); i += 2 {
		out = append(out, crumb{text(args[i]), text(args[i+1])})
	}
	return append(out, crumb{Label: text(args[len(args)-1])}), nil
}

func formatDate(t *time.Time) string {
	if t == nil {
		return "N/A"
	}
	return t.Format("2006-01-02")
}

func formatFileSize(bytes int64) string {
	switch {
	case bytes < 1024:
		return fmt.Sprintf("%d B", bytes)
	case bytes < 1_048_576:
		return fmt.Sprintf("%.1f KB", float64(bytes)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(bytes)/1_048_576)
	}
}

// splitCSV splits a comma-separated string into trimmed, non-empty tokens.
func splitCSV(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func attachLabel(filename, category string) string {
	if category != "" {
		return category
	}
	return urlutil.FileBaseName(filename)
}

// attachTarget is how one attachment file_name renders as a link (#517, F2#1).
// Kind is http, dir, file, abs (absolute path, no link) or text (anything else).
type attachTarget struct {
	Kind     string
	Href     string
	Label    string // default visible text
	Title    string
	Download string // download= file name; empty opens in place
	NewTab   bool
}

// attachHref picks the href and open mode for an attachment file_name. scope
// "supplier" serves LOCAL: paths from the supplier mounts; anything else from the
// part (doc control) mounts.
func attachHref(file, scope string) attachTarget {
	filePrefix, dirPrefix := "/local/", "/local-dir/"
	if scope == "supplier" {
		filePrefix, dirPrefix = "/supplier-local/", "/supplier-local-dir/"
	}
	switch {
	case urlutil.IsHTTPURL(file):
		return attachTarget{Kind: "http", Href: file, Label: file, Title: file, NewTab: true}
	case urlutil.IsLocalDir(file):
		return attachTarget{Kind: "dir", Href: urlutil.LocalDirURL(file, dirPrefix), Label: urlutil.StripLocalPrefix(file), Title: "Open folder"}
	case urlutil.IsLocalFile(file):
		name := urlutil.FileBaseName(file)
		t := attachTarget{Kind: "file", Href: urlutil.LocalFileURL(file, filePrefix), Label: name, Title: name}
		if urlutil.IsPDF(file) || urlutil.IsImage(name) {
			t.NewTab = true
		} else {
			t.Download = name
		}
		return t
	case urlutil.IsAbsPath(file):
		return attachTarget{Kind: "abs", Label: file, Title: file}
	}
	return attachTarget{Kind: "text", Label: file, Title: file}
}
