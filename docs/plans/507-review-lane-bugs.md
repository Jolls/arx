# #507 Review-lane bugs

Same branch as #506, applied after it. No schema change, no migration, no seed change.

## Overlap with #506

Written against the code as #506 leaves it:

- `internal/config/local.go`: #506 deletes `migrateLegacy` and its call in `LoadLocal`. This plan assumes `LoadLocal`'s not-exist branch is just `return &LocalConfig{}, nil`.
- `internal/config/config.go`: #506 deletes the `DATABASE_DSN` block and the `net/url` import. This plan edits the `LoadLocal`/`LoadSecrets` calls further down in `Load`.
- `internal/config/local_test.go`: #506 deletes the `migrateLegacy` tests. New config tests go in a new file.
- `internal/config/config_test.go`: #506 may edit `clearConfigEnv` and the `writeLocalJSON` comment. This plan only uses those helpers.
- `arx_go/static/records/app.js`: #506 deletes the `data-paginate` IIFE near the top. This plan deletes the hover block at the end of the file.
- `CHANGELOG.md`: one entry for the branch (see step 10).

Line numbers below are from before #506. Find each spot by its content.

## Implementation

### 1. Hover previews: wiring moves to `arx_go/static/shared/app.js`

`shared/app.js` is loaded by `templates/shared/layout.html` on every layout page: parts, records and settings. `records/app.js` is loaded only through `ExtraScript` (render_records.go). `paste_attachment.js` is loaded only by `part_attachments.html`. Moving the wiring into `shared/app.js` and deleting the other two copies wires each `.img-hover-wrap` once on every page.

- **`static/shared/app.js`**: add at the end of the file:

```js

// Lazy-load an image preview on first hover (.img-hover-wrap, e.g. the attachment_link
// partial) — avoids fetching every image on page load. Global: paste_result_image.js calls
// it for previews created or updated after the page loads.
function wireImgHoverPreview(wrap) {
    let loaded = false;
    wrap.addEventListener('mouseenter', function () {
        if (loaded) return;
        const img = wrap.querySelector('.img-hover-preview img');
        if (img) img.src = wrap.dataset.src;
        loaded = true;
    });
}

document.addEventListener('DOMContentLoaded', () => {
    document.querySelectorAll('.img-hover-wrap').forEach(wireImgHoverPreview);
});
```

- **`static/records/app.js`**: delete the final block. It starts at the comment `// Lazy-load an image preview on first hover — avoids fetching every image on` (`function wireImgHoverPreview` and the `DOMContentLoaded` listener that calls `forEach(wireImgHoverPreview)`) and runs to the end of the file. Also delete the blank line before it.
- **`static/parts/paste_attachment.js`**: delete lines 52-63, the `// Lazy-load image previews on first hover …` comment and its `DOMContentLoaded` listener, plus the blank line before it.
- **`static/records/paste_result_image.js`** line 5: change `wireImgHoverPreview in static/tr/app.js.` to `wireImgHoverPreview in static/shared/app.js.`

### 2. Config load errors: `internal/config`

**`local.go`**

- Imports: add `errors`, `fmt`, `path/filepath`.
- Above `LoadLocal`, add:

```go
// ErrCorrupt marks a config file that exists but is not valid JSON. The JSON error
// itself is dropped: it can quote bytes of the file, and these files hold secrets.
var ErrCorrupt = errors.New("not valid JSON")
```

- In `LoadLocal`, change the unmarshal failure return to `return nil, fmt.Errorf("%s: %w", localConfigPath, ErrCorrupt)`. The read-error return stays as it is. `os.ReadFile` errors already name the path.
- After `SaveLocal`, add:

```go
// SaveLocalAfterLoad writes lc for a Settings save, given the error LoadLocal returned.
// A corrupt file is first renamed to local.bad.json in the same folder. Any other load
// error is returned and nothing is written: the file exists but could not be read, so
// overwriting it could lose its contents.
func SaveLocalAfterLoad(lc *LocalConfig, loadErr error) error {
	if err := setAsideCorrupt(localConfigPath, loadErr); err != nil {
		return err
	}
	return SaveLocal(lc)
}

// setAsideCorrupt prepares path for a rewrite after a load that returned loadErr: nil
// does nothing, ErrCorrupt renames the file to local.bad.json in its folder (replacing an
// older one), and any other error is returned unchanged.
func setAsideCorrupt(path string, loadErr error) error {
	if loadErr == nil {
		return nil
	}
	if !errors.Is(loadErr, ErrCorrupt) {
		return loadErr
	}
	return os.Rename(path, filepath.Join(filepath.Dir(path), "local.bad.json"))
}
```

`.gitignore` line 18 `*local*.json` already ignores `config/local.bad.json` (checked with `git check-ignore`).

**`secrets.go`**

- Imports: add `fmt`.
- In `LoadSecrets`, change the unmarshal failure return to `return nil, fmt.Errorf("%s: %w", path, ErrCorrupt)`.
- `LoadSecrets` doc: change the last sentence to: `A nil return means the secrets store is unavailable (unresolvable path or unreadable file, with an error) or the migration is pending because config/local.json is not valid JSON (nil error); callers degrade gracefully rather than treat it as fatal.`
- After `SaveSecrets`, add:

```go
// SaveSecretsAfterLoad is SaveLocalAfterLoad for the per-user secrets file.
func SaveSecretsAfterLoad(sc *SecretsConfig, loadErr error) error {
	path, err := secretsPath()
	if err != nil {
		return err
	}
	if err := setAsideCorrupt(path, loadErr); err != nil {
		return err
	}
	return SaveSecrets(sc)
}
```

- In `migrateFromSharedConfig`, change `if json.Unmarshal(data, &shared) != nil { return &SecretsConfig{} }` to `return nil`. In its doc, replace `Always returns a non-nil config; an empty one when there is nothing to migrate (no file written in that case).` with `Returns nil when config/local.json is not valid JSON: the migration stays pending (no secrets file is written, so resolveSessionSecret writes none either) and runs once the file parses. Otherwise returns a non-nil config; an empty one when there is nothing to migrate (no file written in that case).`

**`config.go`**

- In `Config`, after `DigiKeyClientSecret`, add:

```go
	// Load errors for config/local.json and the per-user secrets file (#507). A missing
	// file is not an error. Shown on Settings; a Settings save that rewrites a file
	// clears its error.
	LocalLoadError   string
	SecretsLoadError string
```

- In `Load`, replace the comment and call `// local is nil only when … local, _ := LoadLocal()` with:

```go
	// local is nil only when local.json exists but is unreadable/corrupt (logged and
	// shown on Settings); a missing file yields an empty (non-nil) config.
	local, err := LoadLocal()
	if err != nil {
		log.Printf("warning: config file not loaded: %v", err)
		cfg.LocalLoadError = err.Error()
	}
```

- Replace `secrets, _ := LoadSecrets()` with the block below. In the comment above it, change `A nil return means the store is unavailable — leave passwords empty (re-prompt).` to `A nil return means the store is unavailable or the migration is pending — leave passwords empty (re-prompt).`

```go
	secrets, err := LoadSecrets()
	if err != nil {
		log.Printf("warning: per-user secrets file not loaded: %v", err)
		cfg.SecretsLoadError = err.Error()
	}
```

`resolveSessionSecret` is unchanged. It already skips the write when `secrets == nil`.

### 3. Settings: `arx_go/settings.go` and `templates/settings/settings.html`

**`settingsData`**: after the `"DBConnError"` entry, add:

```go
		"LocalLoadError":        h.cfg().LocalLoadError,
		"SecretsLoadError":      h.cfg().SecretsLoadError,
```

**`SettingsSave`**

- Replace lines 506-513 (the `LoadLocal`/`LoadSecrets` calls and nil fallbacks) with:

```go
	// Load errors are kept per file: a corrupt file is set aside and rewritten on save,
	// an unreadable one is left alone and reported (#507).
	local, localLoadErr := arxbase.LoadLocal()
	if local == nil {
		local = &arxbase.LocalConfig{}
	}
	secrets, secretsLoadErr := arxbase.LoadSecrets()
	if secrets == nil {
		secrets = &arxbase.SecretsConfig{}
	}
```

- Replace the persist block (lines 651-658, `if dbSwapped || !restricted { … SaveLocal … SaveSecrets … }`) with:

```go
	var saveErrs []string
	if dbSwapped || !restricted {
		localErr := arxbase.SaveLocalAfterLoad(local, localLoadErr)
		if localErr != nil {
			log.Printf("warning: could not save local config: %v", localErr)
			saveErrs = append(saveErrs, "Could not save config/local.json: "+localErr.Error())
		}
		secretsErr := arxbase.SaveSecretsAfterLoad(secrets, secretsLoadErr)
		if secretsErr != nil {
			log.Printf("warning: could not save secrets config: %v", secretsErr)
			saveErrs = append(saveErrs, "Could not save the per-user secrets file: "+secretsErr.Error())
		}
		h.update(func(s *runtimeState) {
			if localErr == nil {
				s.cfg.LocalLoadError = ""
			}
			if secretsErr == nil {
				s.cfg.SecretsLoadError = ""
			}
		})
	}
	saveErr := strings.Join(saveErrs, "; ")
```

- `connErr` render: add `"SaveError": saveErr,` to its map.
- Anonymous no-connect render: change its map to `map[string]any{"Error": msg, "SaveError": saveErr}`.
- `if restricted {` block: after the `testModeChanged` message line and before `http.Redirect`, add `if saveErr != "" { msg += " " + saveErr }`.
- `if testModeChanged && dbSwapped {` block: after `msg := "Test Mode switched …"` and before `http.Redirect`, add the same `if saveErr != "" { msg += " " + saveErr }`.
- Before the final `http.Redirect(w, r, "/", http.StatusSeeOther)` and its comment, add:

```go
	if saveErr != "" {
		h.render(w, r, "settings/settings.html", h.settingsData(w, r, map[string]any{"SaveError": saveErr}))
		return
	}
```

**`settings.html`**

- After the `{{if .DBConnError}}…{{end}}` block (line 18), add:

```html

    {{with .LocalLoadError}}
    <div class="alert alert-warning" role="alert">
        <strong>Settings file not loaded:</strong> {{.}}
    </div>
    {{end}}
    {{with .SecretsLoadError}}
    <div class="alert alert-warning" role="alert">
        <strong>Per-user secrets file not loaded:</strong> {{.}}
    </div>
    {{end}}
```

- After the `{{if .Error}}…{{end}}` block (line 34), add:

```html

    {{if .SaveError}}
    <div class="alert alert-danger" role="alert">
        <strong>Settings file error:</strong> {{.SaveError}}
    </div>
    {{end}}
```

### 4. `handleDirUpload`: `arx_go/files.go`

Above `handleDirUpload`, add `saveDirUpload`. It reuses `copyReaderIntoDocControl` (attachments.go), which closes, then removes the target on a copy or close failure:

```go
// saveDirUpload writes src into dir under the sanitized base of filename. On failure it
// writes the error response and returns false. A failed copy leaves no partial file
// (copyReaderIntoDocControl), so a retry is not refused as "already exists".
func saveDirUpload(w http.ResponseWriter, dir, filename string, src io.Reader) bool {
	name := sanitizeFileNamePart(filepath.Base(filename))
	dst, ok := safePath(dir, name)
	if !ok || name == "" {
		http.Error(w, "Invalid filename", http.StatusBadRequest)
		return false
	}
	// copyReaderIntoDocControl creates with O_EXCL, so two concurrent uploads of the
	// same name can't race past a separate existence check and clobber each other.
	existed, err := copyReaderIntoDocControl(dir, name, src)
	if existed {
		http.Error(w, "A file named \""+filepath.Base(dst)+"\" already exists in this folder", http.StatusConflict)
		return false
	}
	if err != nil {
		serverError(w, "Error saving file", err)
		return false
	}
	return true
}
```

In `handleDirUpload`, replace everything after `defer file.Close()` with:

```go
	if saveDirUpload(w, dir, header.Filename, file) {
		http.Redirect(w, r, redirectURL, http.StatusFound)
	}
```

Keep the `io` import (`saveDirUpload` uses `io.Reader`).

### 5. `SaveFormDef`: `arx_go/records.go`

- Imports: add `cmp`, `maps`, `slices`.
- Directly above the `// SaveFormDef` comment line, add:

```go
// sortedRowIdxs returns m's keys in ascending numeric order (the editor's new-row index),
// so new steps are inserted in the order they were added. Non-numeric keys, which the
// editor never sends, follow in string order.
func sortedRowIdxs[V any](m map[string]V) []string {
	keys := slices.Collect(maps.Keys(m))
	slices.SortFunc(keys, func(a, b string) int {
		ai, aErr := strconv.Atoi(a)
		bi, bErr := strconv.Atoi(b)
		switch {
		case aErr == nil && bErr == nil:
			return cmp.Compare(ai, bi)
		case aErr == nil:
			return -1
		case bErr == nil:
			return 1
		}
		return strings.Compare(a, b)
	})
	return keys
}
```

- Insert loop (line 761-763): change the comment to `// INSERT each non-blank new row in client row order; build map of client idx → real DB id.` Replace `for idx, row := range parsedNewRows {` with:

```go
	newIdxs := sortedRowIdxs(parsedNewRows)
	for _, idx := range newIdxs {
		row := parsedNewRows[idx]
```

- Fallback append (line 824): replace `for _, realID := range newIDMap {` with:

```go
		for _, idx := range newIdxs {
			realID, ok := newIDMap[idx]
			if !ok {
				continue // blank row, not inserted
			}
```

The `if !inOrder[...]` body stays unchanged.

### 6. `PartsNextNumber`: `arx_go/partnumber.go`

Replace the body with:

```go
	suggestion, err := h.nextBaseNumber(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"suggestion": suggestion})
```

`part_edit.html`'s fetch reads `data.suggestion` and ignores the status, so no JS change.

### 7. Mojibake: `arx_go/records.go`, `arx_go/named_query.go`

The file bytes were checked. Each bad sequence is UTF-8 `C3 A2` + `E2 82 AC` + `22` (shows as `â€"`; meant to be em dash `—` U+2014) or `C3 A2` + `E2 80 A0` + `27` (shows as `â†'`; meant to be arrow `→` U+2192). Use Edit with `replace_all` per file: `â€"` → `—`, then `â†'` → `→`. No other line changes. Both files are LF.

| File | Line | Replacement |
|---|---|---|
| records.go | 135 | `// FormsList — GET /` |
| records.go | 164 | `// RecordsList — GET /forms/{id}/records` |
| records.go | 295 | `// FormDef — GET /forms/{id}/def` |
| records.go | 481 | `// FormDefHistory — GET …` |
| records.go | 548 | `// EditFormDef — GET /forms/{id}/def/edit` |
| records.go | 567 | `// Load raw step values — no substituteRefs, …` |
| records.go | 602 | `// SaveFormDef — POST /forms/{id}/def/edit` |
| records.go | 616 | `// A's submitted value == A's original → skip → B's change is preserved.` |
| records.go | 617 | `// No SELECT needed — eliminates a DB round trip.` |
| records.go | 1040 | `// RecordDetail — GET /records/{id}` |
| records.go | 1978 | `// SaveResults — POST /records/{id}/edit` |
| records.go | 2045 | `// Load existing results keyed by form_row_id — used for …` |
| named_query.go | 62 | `// Returns the query name and a map of param name → value.` |
| named_query.go | 98 | `ResultType string // 'list' or 'single' — drives UI behavior in data entry` |
| named_query.go | 215 | `// APINamedQuery — GET /api/named-query?spec=…` |

(records.go line numbers move by the 18-line helper from step 5 if step 5 is done first.)

Verify: `git diff -U0 -- arx_go/named_query.go` shows exactly 3 `-`/`+` pairs. Check records.go's mojibake diff before step 5, or by `grep -c` showing 0 `â` matches afterwards.

### 8. `CLAUDE.md`

Line 44: replace `PO defaults (contact/receiver) saved there via Settings UI.` with `PO defaults (contact/receiver) are per-user, stored in the database (users.default_po_contact_id/default_po_receiver_id) via Settings → My Preferences.`

### 9. Docs

None beyond step 8.

### 10. `CHANGELOG.md`

Add under the version entry #506 adds on this branch (create `## [0.8.126] - <commit date>` if there is none):

```
### Fixed
- Image hover previews load on a part's Mfg Parts and Sourcing tabs ([#507](https://github.com/Jolls/arx/issues/507))
- A corrupt or unreadable config/local.json or per-user secrets file is logged at startup and shown on Settings; saving Settings sets a corrupt file aside as local.bad.json and reports a file it could not save ([#507](https://github.com/Jolls/arx/issues/507))
- A corrupt config/local.json no longer cancels the one-time secrets migration ([#507](https://github.com/Jolls/arx/issues/507))
- A failed folder upload leaves no partial file behind, so a retry works ([#507](https://github.com/Jolls/arx/issues/507))
- New form-definition steps are saved in the order they were added ([#507](https://github.com/Jolls/arx/issues/507))
- `/api/parts/next-number` returns HTTP 500 on failure ([#507](https://github.com/Jolls/arx/issues/507))
```

No RELEASE_NOTES change (not a user release).

## Order of work

1. Add the characterization tests. Run `go test ./internal/config/ ./arx_go/` on the #506 code. All pass.
2. Add the stubs listed under Red tests. Add the red tests. Run them. Each fails on an assertion.
3. Implement steps 1-8. Verify: `go build ./...`, `go vet ./...`, `go test ./...`.
4. Integration tests on the local container: `docker compose -f SQL/compose.yml up -d --wait db`, then `ARX_TEST_DSN=postgres://postgres:postgres@127.0.0.1:55432/ArxDev?sslmode=require go test -tags integration ./arx_go/...`, then `docker compose -f SQL/compose.yml down`.
5. Step 10, then the CLAUDE.md pre-commit sequence.

## Test plan

### 1. Coverage audit

| File | Test | Covers | Change needed |
|---|---|---|---|
| `internal/config/config_test.go` | `TestLoad_Defaults`, `TestLoad_EnvVarsApply`, `TestLoad_EnvVarWinsOverDotEnvFile`, `TestLoad_LocalJSONOverridesEnvAndDotEnv`, `TestLoad_LocalJSONAbsentFieldsDoNotOverride` | `Load` with valid files | none |
| `internal/config/session_secret_test.go` | `TestResolveSessionSecret_*` (5), `TestMigrateSecretsFromSharedConfig` | session secret, migration of valid `local.json` | none |
| `arx_go/settings_save_test.go` | `TestSettingsSave_ConnectFailure`, `_FieldSemantics`, `_AnonymousNoStoredPasswordReconnect`, `_AuthenticatedReusesStoredPassword`, `_ConnectFailure_PasswordNotRendered`, `_FriendlyMessage`, `_FallbackCode`, `_LogsCodeNotSecret` | save with valid or missing files | none |
| `arx_go/settings_save_integration_test.go` | `TestIntegration_SettingsSave_TestModeSwap`, `_TestModeToggleForcesRelogin` | swap and relogin redirects | none |
| `arx_go/attachments_test.go` | `TestCopyReaderIntoDocControl` (failing reader leaves no file), `TestDocControlRejectsEscapingNames` | the helper `saveDirUpload` now uses | none |
| — | none | `handleDirUpload`, `ServeLocalDirUpload`, `ServeSupplierDirUpload`, PO folder upload | characterization below |
| `arx_go/integration_test.go` | `TestIntegration_SaveFormDef_UpdatesStepSkipsUnchangedAndReordersWithNewRow`, `TestIntegration_SaveFormDef_DoesNotAlterLockedRecordSnapshot` | one new row (idx 0) | none |
| `arx_go/records_writes_integration_test.go` | `TestIntegration_RecordsWrites_SaveFormDef` (letter idx a/b/c, `c` appended via fallback), `_SaveFormDefIsAtomic` | non-numeric idx, fallback append | none |
| `arx_go/rfq_bom_integration_test.go` | `TestIntegration_NextBaseNumber_ScansAllParts` | `PartsNextNumber` success body | none |
| `arx_go/route_budget_test.go` | `API part next-number` row | route budget | none |
| `arx_go/render_records_test.go` | `TestRecordsShowMainCell_AttachStepNonMatchingSerial`, `_LegacyNonAttachRowStillRenders` | `img-hover-wrap` markup on records | none |
| `arx_go/numbering_doc_test.go` | `TestAttachmentLinkTemplate_ByKind`, `TestPopoutPartAttachments_ImageIsPlainLink` | `attachment_link` image markup | none |
| — | none | JS hover wiring, mojibake | red tests below |

### 2. Characterization tests (pass on #506 code)

New file `internal/config/load_errors_test.go` (uses `isolateStores`, `clearConfigEnv`, `writeLocalJSON`):

- `TestLoadLocal_MissingFileIsEmpty`: no `config/local.json`. `LoadLocal()` returns a non-nil config and a nil error.
- `TestLoadSecrets_NoFilesWritesNothing`: neither file exists. `LoadSecrets()` returns a non-nil empty config and a nil error. `secretsPath()` does not exist afterwards.

In `arx_go/settings_save_test.go`:

- `TestSettingsSave_ValidFilesNoBadFile`: `isolatedSettingsHandler`. Write `config/local.json` `{"db_server":"keep"}`, and `<os.UserConfigDir()>/Arx/local.json` `{"session_secret":"keep-secret"}` (`MkdirAll` first). Post `test_db_server=x`. Afterwards: neither `config/local.bad.json` nor `Arx/local.bad.json` exists; `LoadLocal().DBServer == "keep"`; `LoadSecrets().SessionSecret == "keep-secret"`.

In `arx_go/files_test.go` (multipart body built with `mime/multipart`, field `upload`; call `(&Handler{}).handleDirUpload(rec, req, dir, "/back")`):

- `TestHandleDirUpload_SavesAndRedirects`: file `a.txt` with content `hi`. Status 302, `Location: /back`, `dir/a.txt` reads `hi`.
- `TestHandleDirUpload_ExistingName409`: `dir/a.txt` already holds `old`. Status 409, body contains `already exists`, file still reads `old`.

None of these lock in a bug.

### 3. Red tests

Compile stubs, added before the red tests and replaced in step 3:

- `Config.LocalLoadError`, `Config.SecretsLoadError` fields (never set).
- `var ErrCorrupt = errors.New("not valid JSON")` (not yet returned by anything).
- `SaveLocalAfterLoad(lc, loadErr) error { return SaveLocal(lc) }`, `SaveSecretsAfterLoad(sc, loadErr) error { return SaveSecrets(sc) }`.
- `saveDirUpload` with the current `handleDirUpload` logic moved verbatim (`OpenFile` O_EXCL, `defer out.Close()`, `io.Copy`), with `handleDirUpload` calling it as in step 4 (the characterization tests above still pass).
- `sortedRowIdxs` returning `slices.Sorted(maps.Keys(m))` (string order). `SaveFormDef` is not yet changed.

`internal/config/load_errors_test.go`:

| Test | Asserts | Fails today because |
|---|---|---|
| `TestLoad_CorruptLocalRecorded` | `writeLocalJSON` `{"db_password":"s3cret-marker" x}`. Capture `log` output. `Load("v0")`. `cfg.LocalLoadError` contains `local.json` and `not valid JSON`; the log contains `local.json`; neither contains `s3cret-marker` | field stays empty |
| `TestLoad_UnreadableLocalRecorded` | `config/local.json` is a directory. `cfg.LocalLoadError` contains `local.json` and does not contain `not valid JSON` | field stays empty |
| `TestLoad_CorruptSecretsRecorded` | `writeLocalJSON("{}")`, secrets file `{bad`. `cfg.SecretsLoadError` contains `local.json` and `not valid JSON`; `cfg.LocalLoadError == ""` | field stays empty |
| `TestLoadSecrets_CorruptLocalKeepsMigrationPending` | Secrets file missing, `local.json` `{"db_password":"sekret",`. `LoadSecrets()` returns `(nil, nil)`. Then `Load("v0")`, and the secrets file still does not exist. Then `writeLocalJSON({"db_password":"sekret"})`, and `LoadSecrets().DBPassword == "sekret"` | returns empty non-nil; `Load` creates the file |
| `TestLoadLocal_CorruptIsErrCorrupt` | `local.json` `{bad`. `errors.Is(err, ErrCorrupt)`, and `err.Error()` contains `config/local.json` | raw JSON error |
| `TestSaveLocalAfterLoad_ReplacesOldBadFile` | `config/local.bad.json` holds `old`, `local.json` holds `{bad`. `_, err := LoadLocal()`; `SaveLocalAfterLoad(&LocalConfig{DBServer:"new"}, err)` returns nil. `local.bad.json` reads `{bad`. `LoadLocal().DBServer == "new"` | stub never renames, so `local.bad.json` still reads `old` |

`arx_go/settings_save_test.go` (each uses `isolatedSettingsHandler` and posts `test_db_server=x` anonymously, the path `TestSettingsSave_FieldSemantics` uses; `secretsFile := filepath.Join(os.UserConfigDir(), "Arx", "local.json")`):

| Test | Asserts | Fails today because |
|---|---|---|
| `TestSettingsSave_CorruptLocalSetAside` | `local.json` `{bad`. Afterwards `config/local.bad.json` reads `{bad`, and `LoadLocal()` gives `TestDBServer == "x"` | overwritten, no `.bad` file |
| `TestSettingsSave_UnreadableLocalNotWritten` | `config/local.json` is a directory. Body contains `Could not save config/local.json`; it is still a directory; the secrets file exists | write failure is only logged |
| `TestSettingsSave_LocalRenameFailsNotWritten` | `local.json` `{bad`; `config/local.bad.json/keep` exists (non-empty directory). Body contains `Could not save config/local.json`; `local.json` still reads `{bad` | overwritten, no message |
| `TestSettingsSave_CorruptSecretsSetAside` | secrets file `{bad`. `Arx/local.bad.json` reads `{bad`; the secrets file is valid JSON | overwritten, no `.bad` file |
| `TestSettingsSave_UnreadableSecretsNotWritten` | secrets path is a directory. Body contains `Could not save the per-user secrets file`; `config/local.json` gives `TestDBServer == "x"` | write failure is only logged |
| `TestSettingsSave_ClearsLoadWarningAfterRewrite` | `cfg.LocalLoadError = "config/local.json: not valid JSON"`, `local.json` `{bad`. After save, `h.cfg().LocalLoadError == ""` | never cleared |
| `TestSettings_ShowsLoadWarnings` | `cfg.LocalLoadError = "config/local.json: not valid JSON"`, `cfg.SecretsLoadError = "S: not valid JSON"`. `h.Settings` on GET `/settings`: body contains both strings and `alert-warning` | not rendered |

`arx_go/files_test.go`:

| Test | Asserts | Fails today because |
|---|---|---|
| `TestSaveDirUpload_CopyFailureLeavesNoFile` | `saveDirUpload(rec, dir, "p.pdf", iotest.ErrReader(io.ErrUnexpectedEOF))` returns false with status 500, and `dir/p.pdf` does not exist. A retry with `strings.NewReader("x")` returns true and the file reads `x` | partial file left; retry gets 409 |

`arx_go/partnumber_test.go`:

| Test | Asserts | Fails today because |
|---|---|---|
| `TestPartsNextNumber_DBErrorReturns500` | `New(sql.Open("failing-driver", ""), cfg, nil, nil)` (driver from auth_test.go). GET. Status 500, `Content-Type` `application/json`, body decodes to a non-empty `error` | status 200 |

`arx_go/records_formdef_order_test.go` (new):

| Test | Asserts | Fails today because |
|---|---|---|
| `TestSortedRowIdxs` | keys `10, 2, 0, 9, 1, b, a` give `0, 1, 2, 9, 10, a, b` | stub sorts as strings (`10` before `2`) |

`arx_go/records_writes_integration_test.go` (integration):

| Test | Asserts | Fails today because |
|---|---|---|
| `TestIntegration_RecordsWrites_SaveFormDefNewRowOrder` | `recForm` + `wCleanupForm`. Post `new_row[i][type]=0`, `new_row[i][parameter]=N<i>` for i = 0..11 and `step_order = wOrder(f.s1, f.s2, f.s3)`, so every new row goes through the fallback. `SELECT string_agg(parameter, ',' ORDER BY id) … WHERE form_id=$1 AND parameter ~ '^N[0-9]+$'` is `N0,…,N11`. `test_order` is `wOrder(s1, s2, s3, <those ids in id order>)` | map order is random (chance of passing ≈ 1/12!) |

`arx_go/img_hover_test.go` (new, reads `staticFS`):

| Test | Asserts | Fails today because |
|---|---|---|
| `TestImgHoverWiring_SharedOnly` | `static/shared/app.js` contains `\nfunction wireImgHoverPreview(` and `.forEach(wireImgHoverPreview)`; `static/records/app.js` and `static/parts/paste_attachment.js` contain neither `img-hover-wrap` nor `function wireImgHoverPreview`; `static/records/paste_result_image.js` contains `wireImgHoverPreview(preview)` | not in shared/app.js |

`arx_go/mojibake_test.go` (new):

| Test | Asserts | Fails today because |
|---|---|---|
| `TestGoSourcesHaveNoMojibake` | No `*.go` in the package dir contains `"â€"` or `"â†"`. Write the patterns as escapes so the test file itself does not match | 15 lines in records.go/named_query.go |

### 4. Manual only

- Part Mfg Parts and Sourcing tabs: hovering an image attachment shows the preview. The image is fetched once (Network tab) and not on page load.
- Part Attachments tab, record view and record edit: hover previews still work. On record edit, a pasted result image previews on hover.
- Put `{bad` in `config/local.json` and start the app. The log line names the file without contents, and Settings shows the warning. Saving Settings creates `config/local.bad.json`, writes a fresh `local.json` and clears the warning.
- Same as the last bullet with `%APPDATA%\Arx\local.json`.
- Lock `config/local.json` (open it in another program that locks it, or deny read in its ACL). Saving Settings shows `Could not save config/local.json: …`, and the file is unchanged.
- Folder listing upload (Doc Control, supplier and PO folders): uploading still works and a duplicate name still gets 409.
- Form definition editor: add three new rows and save without dragging. They appear in the order added.

## Resolved decisions (owner, 2026-12-14)

1. **Unreadable `local.json` also keeps the migration pending.** In `migrateFromSharedConfig` (`secrets.go`), the read-error branch becomes:
   ```go
   if err != nil {
   	if errors.Is(err, fs.ErrNotExist) {
   		return &SecretsConfig{}
   	}
   	return nil // unreadable: migration stays pending
   }
   ```
   (imports `errors`, `io/fs`). Update the doc sentence from step 2 to say `Returns nil when config/local.json exists but cannot be read or is not valid JSON: …`. Add red test `TestLoadSecrets_UnreadableLocalKeepsMigrationPending` in `load_errors_test.go`: secrets file missing, `config/local.json` is a directory; `LoadSecrets()` returns `(nil, nil)`; after `Load("v0")` the secrets file still does not exist. Fails today: returns empty non-nil and `Load` creates the file.
2. **Login-redirect paths:** append `saveErr` to the login notice, as written in step 3.
3. **Write failures after a clean load** are shown on the page via `saveErr`, as written in step 3.
4. **Non-numeric indexes:** numeric ascending, then non-numeric in string order, as written in step 5.
5. **Pending migration + failed `local.json` rename:** accepted, no extra code.
