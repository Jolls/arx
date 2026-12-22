/* =============================================================
   Arx Parts Master — shared helpers (escHtml, fetchJSON, ...)
   Loads first; the feature files in static/shared/ follow it.
   ============================================================= */

function escHtml(s) {
    if (s == null) return '';
    return String(s).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
}

// fetchJSON resolves to the parsed JSON body, or rejects with the server's {"error"} message
// on a non-2xx response (#510), so callers can fall back instead of rendering an error object.
function fetchJSON(url) {
    return fetch(url).then(function (r) {
        if (r.ok) return r.json();
        return r.json().catch(function () { return {}; })
            .then(function (e) { throw new Error(e.error || 'HTTP ' + r.status); });
    });
}

// Dropdown menus (e.g. row-action kebabs) default to Popper's 'absolute'
// strategy, which is clipped by any scrollable ancestor — .table-responsive's
// overflow-x:auto clips rows near the bottom of a table. 'fixed' strategy
// positions relative to the viewport instead, escaping that clipping.
function useFixedDropdownStrategy(root = document) {
    root.querySelectorAll('[data-bs-toggle="dropdown"]').forEach(el => {
        bootstrap.Dropdown.getOrCreateInstance(el, {
            popperConfig: defaultConfig => Object.assign({}, defaultConfig, { strategy: 'fixed' }),
        });
    });
}
document.addEventListener('DOMContentLoaded', () => useFixedDropdownStrategy());

document.addEventListener('DOMContentLoaded', () => {
    document.querySelectorAll('[data-bs-toggle="tooltip"]').forEach(el => new bootstrap.Tooltip(el));
    document.querySelectorAll('[data-bs-toggle="popover"]').forEach(el => new bootstrap.Popover(el));
});
