# #517 List filter state, URL only (F1#14)

Branch: `feature/517-url-only-filter-state`, off `main`. One file: `arx_go/static/shared/app.js`. Owner decision: drop the sessionStorage copy; reopening a list from its tab starts unfiltered.

## File changes (`arx_go/static/shared/app.js`)
1. Delete the `#390` block: its header comment, `_filterStorageKey`, `saveFilterState`, `restoreFilterState`.
2. Keep `_applyState` as the URL path's helper; its comment drops "Shared by the sessionStorage and URL hydration paths".
3. `#513` header: drop "URL state wins over sessionStorage on load".
4. `restoreFilterStateFromURL`: no return value (`return false` → `return`, drop `return true`); comment drops the fallback sentence. The early return when no view param is present stays, so server-rendered defaults (show-inactive) are untouched.
5. `applyFilters`: delete `saveFilterState();`.
6. `loadListRows`: `if (!restoreFilterStateFromURL()) restoreFilterState();` → `restoreFilterStateFromURL();`, comment updated.

## Test plan
1. **Coverage audit**: no Go/node test touches the filter-state functions.
2. **Characterization**: none; the URL path is unchanged code and needs a DOM to run.
3. **Red test**: `TestListStateURLOnly` (`arx_go/list_state_test.go`): `static/shared/app.js` has no `sessionStorage`, no `\bsaveFilterState\(` and no `\brestoreFilterState\(`, and still has `saveFilterStateToURL(` and `restoreFilterStateFromURL(`. Fails today on all three.
4. **Manual-only**: filter/sort/page a list, reload → kept; Back from a detail page → kept; reopen the list from its main/section tab → unfiltered; shared link with `f.`/`sort`/`inactive` params → applied.
