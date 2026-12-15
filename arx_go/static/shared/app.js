/* =============================================================
   Arx Parts Master — application JavaScript
   ============================================================= */

const ROWS_PER_PAGE = 30;
let currentPage = 1;
let allRows = [];
let sortCol = null;
let sortDir = 'asc';
// The table driving the current data-rows-url flow (#875). Most pages have exactly
// one <table>/<tbody>, so a bare document.querySelector('tbody') always found the
// right one; pages with extra plain tables (e.g. the lot/unit genealogy trace pages)
// need lookups scoped to this table specifically. Set once in loadListRows().
let activeTable = null;

// PO status / BOM cost-source badge markup, rendered client-side for the
// /pos and BOM table views. Mirrors the po_status_badge / bom_source_badge
// templates in shared/partials.html — keep both in sync.
const PO_STATUS_BADGES = {
    rfq:                '<span class="badge bg-dark">RFQ</span>',
    draft:              '<span class="badge bg-secondary">Draft</span>',
    open:               '<span class="badge bg-info text-dark">Open</span>',
    sent:               '<span class="badge badge-sent">Sent</span>',
    partially_received: '<span class="badge bg-warning text-dark">Partially Received</span>',
    closed:             '<span class="badge bg-success">Closed</span>',
    cancelled:          '<span class="badge bg-danger">Cancelled</span>',
};

// An RFQ group's overall status on the /rfqs list (see rfqGroupStatus in pos.go).
const RFQ_STATUS_BADGES = {
    open:     '<span class="badge bg-info text-dark">Open</span>',
    awarded:  '<span class="badge bg-success">Awarded</span>',
    declined: '<span class="badge bg-secondary">Declined</span>',
};

const BOM_SOURCE_BADGES = {
    rollup: '<span class="badge bg-info text-dark">Rollup</span>',
    price: '<span class="badge bg-success">Price</span>',
    labor: '<span class="badge badge-labor">Labor</span>',
    current_cost: '<span class="badge bg-secondary">Cost</span>',
    missing: '<span class="badge bg-warning text-dark">Missing</span>',
};

// --- Filter/sort state persistence across navigation (#390) ---
// Saves to sessionStorage so the list restores its view when you hit Back.

function _filterStorageKey() {
    return 'arx.filter.' + window.location.pathname;
}

function saveFilterState() {
    if (!document.querySelector('tr.filter-row')) return;
    const filters = getFilterColumns();
    const inactive = document.getElementById('show-inactive');
    try {
        sessionStorage.setItem(_filterStorageKey(), JSON.stringify({
            filters,
            sort: { col: sortCol, dir: sortDir },
            showInactive: inactive ? inactive.checked : null,
            page: currentPage
        }));
    } catch (e) {}
}

function restoreFilterState() {
    try {
        const raw = sessionStorage.getItem(_filterStorageKey());
        if (!raw) return;
        _applyState(JSON.parse(raw));
    } catch (e) {}
}

// Apply a parsed view-state object (filters/sort/toggles/page) to the DOM and
// engine globals. Shared by the sessionStorage and URL hydration paths.
function _applyState(st) {
    if (st.filters) {
        const ths = filterThs();
        st.filters.forEach((f, i) => {
            const th = ths[i];
            if (!th || !f) return;
            if (f.type === 'date') {
                const from = th.querySelector('.date-filter-from');
                const to   = th.querySelector('.date-filter-to');
                if (from) from.value = f.from || '';
                if (to)   to.value   = f.to   || '';
                updateDateFilterButton(th);
            } else {
                const input = th.querySelector('input, select');
                if (input) input.value = f.value || '';
            }
        });
    }
    if (st.sort && st.sort.col !== null) {
        sortCol = st.sort.col;
        sortDir = st.sort.dir || 'asc';
    }
    const inactive = document.getElementById('show-inactive');
    if (inactive && st.showInactive !== null) inactive.checked = st.showInactive;
    if (st.page) currentPage = st.page;
}

// --- Shareable/bookmarkable views via the URL query string (#513) ---
// Mirror the same state into the URL (replaceState, no reload). A pasted link
// reproduces the sender's view; URL state wins over sessionStorage on load.
//
// Column filters are keyed by the column's data-col name (#101), so a link stays
// correct when users have reordered columns differently: f.{key} for text/select,
// df.{key}/dt.{key} for a date column's from/to. Sort is sort={key}.{dir}; the
// inactive toggle is emitted only when on; page only when past 1. Column types are
// read back from the DOM, so they never need to live in the URL. Pre-#101
// index-based params (f0, sort=2.asc) are ignored.
function saveFilterStateToURL() {
    if (!document.querySelector('tr.filter-row')) return;
    const p = new URLSearchParams();
    getFilterColumns().forEach((c, i) => {
        const key = colKeyAt(i);
        if (c.type === 'date') {
            if (c.from) p.set('df.' + key, c.from);
            if (c.to)   p.set('dt.' + key, c.to);
        } else if (c.value) {
            p.set('f.' + key, c.value);
        }
    });
    if (sortCol !== null) p.set('sort', colKeyAt(sortCol) + '.' + sortDir);
    const inactive = document.getElementById('show-inactive');
    if (inactive && inactive.checked) p.set('inactive', '1');
    if (currentPage > 1) p.set('page', String(currentPage));
    const qs = p.toString();
    const url = window.location.pathname + (qs ? '?' + qs : '') + window.location.hash;
    try { history.replaceState(null, '', url); } catch (e) {}
}

// Hydrate from the URL query string. Returns true if any recognized view param
// was present, so the caller can skip the sessionStorage fallback (URL wins).
function restoreFilterStateFromURL() {
    if (!document.querySelector('tr.filter-row')) return false;
    const p = new URLSearchParams(window.location.search);
    let had = false;
    const filters = getFilterColumns().map((c, i) => {
        const key = colKeyAt(i);
        if (c.type === 'date') {
            const from = p.get('df.' + key);
            const to   = p.get('dt.' + key);
            if (from !== null || to !== null) had = true;
            return { type: 'date', from: from || '', to: to || '' };
        }
        const v = p.get('f.' + key);
        if (v !== null) had = true;
        return { type: 'text', value: v || '' };
    });
    const sortRaw     = p.get('sort');
    const pageRaw     = p.get('page');
    const inactiveRaw = p.get('inactive');
    if (!had && sortRaw === null && pageRaw === null && inactiveRaw === null) {
        return false;
    }
    let sort = { col: null, dir: 'asc' };
    if (sortRaw !== null) {
        const [keyStr, dirStr] = sortRaw.split('.');
        const col = colKeys.length ? colKeys.indexOf(keyStr) : parseInt(keyStr, 10);
        if (col >= 0) sort = { col, dir: dirStr === 'desc' ? 'desc' : 'asc' };
    }
    // On a shared link the toggles default off unless their param is present,
    // so the receiver's view matches the sender's exactly.
    _applyState({
        filters,
        sort,
        showInactive: inactiveRaw !== null,
        page: pageRaw ? (parseInt(pageRaw, 10) || 1) : 1,
    });
    return true;
}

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

const DASH = '<span class="text-muted">&mdash;</span>';
const dashIfEmpty = s => s ? escHtml(s) : DASH;
// Mirrors the note_cell template partial.
const noteCell = s => s
    ? `<span class="text-truncate d-inline-block" style="max-width:280px;" title="${escHtml(s)}">${escHtml(s)}</span>`
    : DASH;

// One row HTML builder per endpoint. Dates arrive pre-formatted "YYYY-MM-DD" or "".
const ROW_BUILDERS = {
    '/api/parts/rows': r => `<tr${r.active === false ? ' class="row-inactive"' : ''}>
        <td data-col="col-pn"><a href="/part/${r.id}" class="part-number-link" data-popout-url="/popout/part/${r.id}/where-used">${escHtml(r.pn)}</a>${r.active === false ? ' <span class="badge bg-secondary ms-1">Inactive</span>' : ''}${r.belowMin ? ' <span class="badge bg-warning text-dark ms-1" title="Stock on hand is below the reorder minimum" data-popout-url="/popout/part/' + r.id + '/below-min">Below Min</span>' : ''}</td>
        <td data-col="col-rev">${escHtml(r.rev)}</td>
        <td data-col="col-title">${escHtml(r.description)}</td>
        <td data-col="col-detail">${escHtml(r.detail)}</td>
        <td data-col="col-reqby">${escHtml(r.reqBy)}</td>
        <td data-col="col-date">${r.date || 'N/A'}</td>
        <td data-col="col-cat">${escHtml(r.cat)}</td>
        <td data-col="col-modified">${r.modified || 'N/A'}</td>
        <td data-col="col-attach" class="text-end">${r.attach}</td>
        <td data-col="col-polines" class="text-end">${r.poLines}</td>
    </tr>`,

    '/api/suppliers/rows': r => `<tr${r.active === false ? ' class="row-inactive"' : ''}>
        <td><a href="/supplier/${r.id}" class="part-number-link" data-popout-url="/popout/supplier/${r.id}">${escHtml(r.name)}</a></td>
        <td>${r.active ? 'Active' : 'Inactive'}</td>
        <td>${escHtml(r.country)}</td>
        <td>${r.links}</td>
        <td>${r.pos}</td>
        <td>${escHtml(r.contact)}</td>
        <td>${escHtml(r.code)}</td>
    </tr>`,

    '/api/lots/rows': r => `<tr>
        <td><a href="/part/${r.partId}/lots/${r.id}" data-popout-url="/popout/part/${r.partId}/lots/${r.id}/consumers">${escHtml(r.lot)}</a></td>
        <td>${dashIfEmpty(r.vendorLot)}</td>
        <td>${dashIfEmpty(r.lotDesc)}</td>
        <td><a href="/part/${r.partId}" data-popout-url="/popout/part/${r.partId}/where-used">${escHtml(r.pn)}</a></td>
        <td>${dashIfEmpty(r.partDesc)}</td>
        <td>${noteCell(r.notes)}</td>
        <td>${r.created}</td>
        <td>${r.active ? '<span class="badge bg-success">Active</span>' : '<span class="badge bg-secondary">Inactive</span>'}</td>
    </tr>`,

    '/api/units/rows': r => `<tr>
        <td><a href="/part/${r.partId}/units/${r.id}" data-popout-url="/popout/unit/${r.id}">${escHtml(r.sn)}</a></td>
        <td><a href="/part/${r.partId}" data-popout-url="/popout/part/${r.partId}/where-used">${escHtml(r.pn)}</a></td>
        <td>${dashIfEmpty(r.partDesc)}</td>
        <td>${r.lotId ? `<a href="/part/${r.partId}/lots/${r.lotId}" data-popout-url="/popout/part/${r.partId}/lots/${r.lotId}/consumers">${escHtml(r.lot)}</a>` : DASH}</td>
        <td>${r.created}</td>
        <td>${r.active ? '<span class="badge bg-success">Active</span>' : '<span class="badge bg-secondary">Scrapped</span>'}</td>
    </tr>`,

    '/api/builds/rows': r => `<tr>
        <td><a data-popout-url="/popout/build/${r.id}" href="/part/${r.partId}/${r.outLotId ? 'lots/' + r.outLotId : 'build'}">${r.id}</a></td>
        <td><a href="/part/${r.partId}" data-popout-url="/popout/part/${r.partId}/where-used">${escHtml(r.pn)}</a></td>
        <td>${dashIfEmpty(r.partDesc)}</td>
        <td>${escHtml(r.qty)}</td>
        <td>${r.date}</td>
        <td>${r.outLotId ? `<a href="/part/${r.partId}/lots/${r.outLotId}" data-popout-url="/popout/part/${r.partId}/lots/${r.outLotId}/consumers">${escHtml(r.lot)}</a>` : DASH}</td>
        <td>${noteCell(r.note)}</td>
    </tr>`,

    '/api/forms/rows': r => `<tr>
        <td><a href="/forms/${r.id}/records" class="fw-semibold">${escHtml(r.pn)}</a></td>
        <td>${escHtml(r.desc)}</td>
        <td class="text-center">${r.rev ? 'Rev ' + escHtml(r.rev) : 'Draft'}</td>
        <td class="text-center">${r.locked ? '<span class="badge bg-secondary"><i class="bi bi-lock-fill"></i> Locked</span>' : '<span class="badge bg-success">Active</span>'}</td>
    </tr>`,

    '/api/contacts/rows': r => `<tr>
        <td>${r.suid ? `<a href="/supplier/${r.suid}" class="part-number-link">${escHtml(r.supplier)}</a>` : escHtml(r.supplier)}</td>
        <td><a href="/contact/${r.id}" class="part-number-link" data-popout-url="/popout/contact/${r.id}">${escHtml(r.name)}</a></td>
        <td>${escHtml(r.email)}</td>
        <td>${escHtml(r.country)}</td>
        <td>${escHtml(r.state)}</td>
        <td>${escHtml(r.city)}</td>
        <td>${escHtml(r.phone)}</td>
        <td>${escHtml(r.web)}</td>
        <td>${r.modified || 'N/A'}</td>
        <td>${escHtml(r.notes)}</td>
        <td>${r.active ? 'Yes' : 'No'}</td>
    </tr>`,

    '/api/pos/rows': r => {
        const vendor = r.sid
            ? `<a href="/supplier/${r.sid}" class="part-number-link">${escHtml(r.supplier)}</a>`
            : escHtml(r.supplier);
        return `<tr>
            <td><a href="/po/${escHtml(r.num)}" class="part-number-link" data-popout-url="/popout/po/${encodeURIComponent(r.num)}">${escHtml(r.num)}</a></td>
            <td>${PO_STATUS_BADGES[r.status] || `<span class="badge bg-secondary">${escHtml(r.status)}</span>`}</td>
            <td>${vendor}</td>
            <td>${r.ordered || '—'}</td>
            <td>${r.closed  || '—'}</td>
            <td>${escHtml(r.orderer)}</td>
            <td style="text-align:right;">$${r.cost.toFixed(2)}</td>
        </tr>`;
    },

    // One row per RFQ; its vendor quotes are the expandable child rows (buildRFQQuoteRow).
    '/api/rfqs/rows': r => `<tr data-gid="${r.gid}">
            <td><button type="button" class="bom-expand-toggle" data-gid="${r.gid}" aria-expanded="false" aria-label="Show quotes" onclick="toggleRFQRow(this)">&#9656;</button> <a href="/rfq/${r.gid}/compare" class="part-number-link">${escHtml(r.num)}</a></td>
            <td>${RFQ_STATUS_BADGES[r.status] || escHtml(r.status)}</td>
            <td>${r.quotes.length}</td>
            <td>${escHtml(r.vendors)}</td>
            <td>${r.requested || '—'}</td>
            <td style="text-align:right;">${escHtml(r.cost)}</td>
        </tr>`,
};

// Per-column text for filter matching — column order must match the thead.
const CELL_TEXT = {
    '/api/parts/rows':     r => [r.pn, r.rev, r.description, r.detail, r.reqBy, r.date, r.cat, r.modified, String(r.attach), String(r.poLines)],
    '/api/suppliers/rows': r => [r.name, r.active ? 'active' : 'inactive', r.country, String(r.links), String(r.pos), r.contact, r.code],
    '/api/lots/rows':      r => [r.lot, r.vendorLot, r.lotDesc, r.pn, r.partDesc, r.notes, r.created, r.active ? 'active' : 'inactive'],
    '/api/units/rows':     r => [r.sn, r.pn, r.partDesc, r.lot, r.created, r.active ? 'active' : 'scrapped'],
    '/api/builds/rows':    r => [String(r.id), r.pn, r.partDesc, r.qty, r.date, r.lot, r.note],
    '/api/forms/rows':     r => [r.pn, r.desc, r.rev ? 'Rev ' + r.rev : 'Draft', r.locked ? 'locked' : 'active'],
    '/api/contacts/rows':  r => [r.supplier, r.name, r.email, r.country, r.state, r.city, r.phone, r.web, r.modified, r.notes, r.active ? 'yes' : 'no'],
    '/api/pos/rows':       r => [r.num, r.status, r.supplier, r.ordered, r.closed, r.orderer, String(r.cost)],
    '/api/rfqs/rows':      r => [r.num, r.status, String(r.quotes.length), r.vendors, r.requested, r.cost],
};

// Status badge markup shared by the TR records row builder (mirrors the badges
// records_index.html used to render server-side).
const TR_STATUS_BADGE = {
    approved: '<span class="badge bg-success"><i class="bi bi-patch-check-fill"></i> Approved</span>',
    complete: '<span class="badge bg-secondary"><i class="bi bi-check2-circle"></i> Complete</span>',
    wip:      '<span class="badge bg-info text-dark">WIP</span>',
};

// Pattern-keyed row builders, for endpoints whose URL varies (e.g. embeds an id).
// Checked when an exact ROW_BUILDERS/CELL_TEXT key isn't found.
const ROW_BUILDER_PATTERNS = [
    {
        // /api/supplier/{id}/po-lines/rows (#496). qty/cost cell text has fixed decimals
        // so the numeric-collation sort orders decimals correctly.
        test: /\/api\/supplier\/\d+\/po-lines\/rows$/,
        build: r => `<tr>
            <td><a href="/po/${escHtml(r.po)}" class="part-number-link" data-popout-url="/popout/po/${encodeURIComponent(r.po)}">${escHtml(r.po)}</a></td>
            <td>${r.line}</td>
            <td>${r.partId ? `<a href="/part/${r.partId}" class="part-number-link" data-popout-url="/popout/part/${r.partId}/where-used">${escHtml(r.pn)}</a>` : escHtml(r.pn)}</td>
            <td>${escHtml(r.vendorPn)}</td>
            <td>${escHtml(r.desc)}</td>
            <td class="text-end">${r.qty.toFixed(2)}</td>
            <td class="text-end">$${r.cost.toFixed(4)}</td>
            <td>${r.ordered || '—'}</td>
            <td>${r.closed || '—'}</td>
            <td>${PO_STATUS_BADGES[r.status] || `<span class="badge bg-secondary">${escHtml(r.status)}</span>`}</td>
        </tr>`,
        cellText: r => [r.po, String(r.line), r.pn, r.vendorPn, r.desc, r.qty.toFixed(2), r.cost.toFixed(4), r.ordered, r.closed, r.status],
    },
    {
        // /api/forms/{id}/records/rows — column order: select, sn, pn, desc, date, type, status, form-rev.
        // data-col attributes match records_index.html so the #386 column-visibility toggle keeps working.
        test: /\/api\/forms\/\d+\/records\/rows$/,
        build: r => {
            const pn = r.pnId
                ? `<a href="/part/${r.pnId}">${escHtml(r.snPN)}</a>`
                : escHtml(r.snPN);
            return `<tr>
                <td data-col="col-select"><input type="checkbox" class="row-select" value="${r.id}"></td>
                <td data-col="col-sn"><a href="/records/${r.id}" class="fw-semibold">${escHtml(r.sn)}</a></td>
                <td data-col="col-pn">${pn}</td>
                <td data-col="col-desc">${escHtml(r.snDesc)}</td>
                <td data-col="col-date" class="text-nowrap">${r.date || ''}</td>
                <td data-col="col-type">${escHtml(r.type)}</td>
                <td data-col="col-status" class="text-center">${TR_STATUS_BADGE[r.status] || ''}</td>
                <td data-col="col-form-rev" class="text-center">${escHtml(r.formRev)}</td>
            </tr>`;
        },
        cellText: r => ['', r.sn, r.snPN, r.snDesc, r.date, r.type, r.status, r.formRev],
    },
    {
        // /api/part/{id}/records/rows, /api/part/{id}/lots/{lotID}/records/rows,
        // /api/part/{id}/units/{unitID}/records/rows — #875. Same column shape as
        // the per-form records table, minus the select checkbox (read-only,
        // cross-form view), plus a trailing Form column (records span multiple
        // forms in these scoped views).
        test: /\/api\/part\/\d+\/(?:lots\/\d+\/|units\/\d+\/)?records\/rows$/,
        build: r => {
            const pn = r.pnId
                ? `<a href="/part/${r.pnId}">${escHtml(r.snPN)}</a>`
                : escHtml(r.snPN);
            return `<tr>
                <td data-col="col-sn"><a href="/records/${r.id}" class="fw-semibold">${escHtml(r.sn)}</a></td>
                <td data-col="col-pn">${pn}</td>
                <td data-col="col-desc">${escHtml(r.snDesc)}</td>
                <td data-col="col-date" class="text-nowrap">${r.date || ''}</td>
                <td data-col="col-type">${escHtml(r.type)}</td>
                <td data-col="col-status" class="text-center">${TR_STATUS_BADGE[r.status] || ''}</td>
                <td data-col="col-form-rev" class="text-center">${escHtml(r.formRev)}</td>
                <td data-col="col-form"><a href="/forms/${r.formId}/records">${escHtml(r.formLabel)}</a></td>
            </tr>`;
        },
        cellText: r => [r.sn, r.snPN, r.snDesc, r.date, r.type, r.status, r.formRev, r.formLabel],
    },
    {
        // /api/forms/{id}/tests/{testID}/report/rows — column order: sn, pn, record date,
        // result date, result, p/f, comment. Matches templates/records/test_report.html.
        test: /\/api\/forms\/\d+\/tests\/\d+\/report\/rows$/,
        build: r => {
            const pn = r.pnId
                ? `<a href="/part/${r.pnId}">${escHtml(r.snPN)}</a>`
                : escHtml(r.snPN);
            const pf = r.pf === 'PASS' ? '<span class="badge bg-success">PASS</span>'
                : r.pf === 'FAIL' ? '<span class="badge bg-danger">FAIL</span>'
                : '<span class="badge bg-secondary">—</span>';
            return `<tr>
                <td data-col="col-sn"><a href="/records/${r.id}">${escHtml(r.sn)}</a></td>
                <td data-col="col-pn">${pn}</td>
                <td data-col="col-record-date" class="text-nowrap">${escHtml(r.date)}</td>
                <td data-col="col-result-date" class="text-nowrap small text-muted">${escHtml(r.resultDate)}</td>
                <td data-col="col-result" class="text-center font-mono">${escHtml(r.result)}</td>
                <td data-col="col-pf" class="text-center">${pf}</td>
                <td data-col="col-comment">${escHtml(r.comment)}</td>
            </tr>`;
        },
        cellText: r => [r.sn, r.snPN, r.date, r.resultDate, r.result, r.pf, r.comment],
    },
];

function resolveRowConfig(url) {
    if (ROW_BUILDERS[url]) return { build: ROW_BUILDERS[url], cellText: CELL_TEXT[url] };
    const match = ROW_BUILDER_PATTERNS.find(p => p.test.test(url));
    return match ? { build: match.build, cellText: match.cellText } : null;
}

// One descriptor per filter-row <th>, in column order. A column with no
// filter control (e.g. a select/checkbox column) reads as an inert text
// filter. Read from the th itself (not its inputs) so columns with zero,
// one, or two controls each still occupy exactly one positional slot.
// Compiles a `*`/`?` glob into a case-insensitive, whole-field RegExp.
// Returns null when the trimmed value has no wildcard chars, so callers
// fall back to the existing substring `includes` behavior unchanged (#51).
function compileGlob(raw) {
    const v = (raw || '').trim();
    if (!v || !/[*?]/.test(v)) return null;
    const pattern = v
        .replace(/[.+^${}()|[\]\\]/g, '\\$&') // escape regex specials (not * or ?)
        .replace(/\*/g, '.*')
        .replace(/\?/g, '.');
    return new RegExp('^' + pattern + '$', 'i');
}

// One filter term -> matcher: a glob RegExp when it has `*`/`?`, else a
// lowercase substring.
function termMatcher(term) {
    const regex = compileGlob(term);
    return regex ? { regex } : { sub: term.toLowerCase() };
}

// Splits a text filter on `;`. A term with a leading `!` excludes; others
// include. Empty terms are dropped. `plain` (select inputs) skips parsing and
// treats the whole value as one include term (#382).
function parseFilterTerms(raw, plain) {
    const terms = { include: [], exclude: [] };
    const parts = plain ? [raw || ''] : (raw || '').split(';');
    for (const part of parts) {
        let t = part.trim();
        const exclude = !plain && t.startsWith('!');
        if (exclude) t = t.slice(1).trim();
        if (!t) continue;
        (exclude ? terms.exclude : terms.include).push(termMatcher(t));
    }
    return terms;
}

function makeTextFilter(raw, plain) {
    return { type: 'text', value: raw, terms: parseFilterTerms(raw, plain) };
}

function getFilterColumns() {
    return filterThs().map(th => {
        if (th.dataset.filterType === 'date') {
            const from = th.querySelector('.date-filter-from');
            const to   = th.querySelector('.date-filter-to');
            return { type: 'date', from: from ? from.value : '', to: to ? to.value : '' };
        }
        const input = th.querySelector('input, select');
        const raw = input ? input.value : '';
        return makeTextFilter(raw, !!input && input.tagName === 'SELECT');
    });
}

function matchesRow(row, cols) {
    return cols.every((c, i) => {
        const text = row._text[i] || '';
        if (c.type === 'date') {
            if (!c.from && !c.to) return true;
            const d = text.slice(0, 10); // ISO date prefix
            if (!d) return false;
            if (c.from && d < c.from) return false;
            if (c.to && d > c.to) return false;
            return true;
        }
        const hit = m => m.regex ? m.regex.test(text) : text.includes(m.sub);
        return c.terms.include.every(hit) && !c.terms.exclude.some(hit);
    });
}

// Engine-rendered date-range popover for any filter-row <th data-filter-type="date">.
// Templates only mark the column; the engine supplies the control.
function initDateFilters() {
    document.querySelectorAll('tr.filter-row th[data-filter-type="date"]').forEach(th => {
        th.innerHTML = `
            <div class="dropdown date-filter">
                <button type="button" class="btn btn-sm btn-outline-secondary date-filter-btn" data-bs-toggle="dropdown" data-bs-auto-close="outside" aria-label="Date range filter" title="Filter by date range">
                    <i class="bi bi-calendar-range"></i>
                </button>
                <div class="dropdown-menu p-3" style="min-width:230px">
                    <label class="form-label mb-1 small text-muted">From</label>
                    <input type="date" class="form-control form-control-sm mb-2 date-filter-from">
                    <label class="form-label mb-1 small text-muted">To</label>
                    <input type="date" class="form-control form-control-sm mb-3 date-filter-to">
                    <div class="d-flex gap-2">
                        <button type="button" class="btn btn-sm btn-outline-secondary date-filter-clear">Clear</button>
                    </div>
                </div>
            </div>`;
        const from  = th.querySelector('.date-filter-from');
        const to    = th.querySelector('.date-filter-to');
        const clear = th.querySelector('.date-filter-clear');
        const onChange = () => { updateDateFilterButton(th); applyFilters(true); };
        from.addEventListener('change', onChange);
        to.addEventListener('change', onChange);
        clear.addEventListener('click', () => { from.value = ''; to.value = ''; onChange(); });
    });
    // The date-filter dropdown toggle is created above, after the shared
    // DOMContentLoaded listener that applies Popper's 'fixed' strategy to
    // dropdowns already in the DOM — apply it here too so this toggle isn't
    // clipped by .table-wrapper's computed overflow-y (#52).
    useFixedDropdownStrategy();
}

function updateDateFilterButton(th) {
    const btn  = th.querySelector('.date-filter-btn');
    const from = th.querySelector('.date-filter-from');
    const to   = th.querySelector('.date-filter-to');
    if (!btn) return;
    const active = (from && from.value) || (to && to.value);
    btn.classList.toggle('btn-primary', !!active);
    btn.classList.toggle('btn-outline-secondary', !active);
}

function applySort() {
    if (sortCol === null) return;
    allRows.sort((a, b) => {
        const va = a._text[sortCol] || '';
        const vb = b._text[sortCol] || '';
        const cmp = va.localeCompare(vb, undefined, { numeric: true, sensitivity: 'base' });
        return sortDir === 'asc' ? cmp : -cmp;
    });
}

function updateSortHeaders() {
    (activeTable || document).querySelectorAll('thead tr:first-child th').forEach((th, i) => {
        th.classList.remove('sort-asc', 'sort-desc');
        if (defaultIndex(th, i) === sortCol) th.classList.add(sortDir === 'asc' ? 'sort-asc' : 'sort-desc');
    });
}

function sortByCol(colIndex) {
    if (sortCol === colIndex) {
        sortDir = sortDir === 'asc' ? 'desc' : 'asc';
    } else {
        sortCol = colIndex;
        sortDir = 'asc';
    }
    applySort();
    updateSortHeaders();
    currentPage = 1;
    applyFilters(false);
}

function applyFilters(resetPage = true) {
    if (!document.querySelector('tr.filter-row')) return;
    if (resetPage) currentPage = 1;
    let rows = allRows.filter(r => matchesRow(r, getFilterColumns()));
    // Parts/Vendors lists: hide soft-deleted (inactive) rows unless the
    // "Show inactive" switch is on. Endpoints without an active flag are kept.
    const showInactive = document.getElementById('show-inactive');
    if (showInactive && !showInactive.checked) {
        rows = rows.filter(r => r.active !== false);
    }
    renderRows(rows);
    saveFilterState();
    saveFilterStateToURL();
}

function applyTruncationTooltips(tbody) {
    tbody.querySelectorAll('td').forEach(td => {
        if (td.scrollWidth > td.clientWidth) {
            td.title = td.textContent.trim();
        } else {
            td.removeAttribute('title');
        }
    });
}

function renderRows(rowsToShow) {
    const tbody = (activeTable || document).querySelector('tbody');
    if (!tbody) return;

    // Full filtered+sorted set (pre-pagination), exposed for callers that need
    // to act across all matching rows rather than just the visible page (e.g.
    // a "select all" that should reach rows on other pages).
    window.currentFilteredRows = rowsToShow;

    const totalPages = Math.max(1, Math.ceil(rowsToShow.length / ROWS_PER_PAGE));
    if (currentPage > totalPages) currentPage = totalPages;

    const start = (currentPage - 1) * ROWS_PER_PAGE;
    const end   = start + ROWS_PER_PAGE;

    const emptyMessage = activeTable && activeTable.dataset.emptyMessage;
    tbody.innerHTML = emptyMessage && allRows.length === 0
        ? `<tr><td colspan="${activeTable.querySelectorAll('thead tr:first-child th').length}" class="no-results">${escHtml(emptyMessage)}</td></tr>`
        : rowsToShow.slice(start, end).map(r => r._html).join('');
    if (colOrder) reorderRowCells(tbody);
    applyTruncationTooltips(tbody);

    const count = rowsToShow.length;
    const pi = document.querySelector('.pagination-info');
    const rc = document.querySelector('.record-count');
    if (rc) rc.textContent = count;
    if (pi) pi.textContent = count === 0
        ? 'No results'
        : `Showing ${start + 1}–${Math.min(end, count)} of ${count} (Page ${currentPage} of ${totalPages})`;

    const prev = document.querySelector('.page-nav.prev');
    const next = document.querySelector('.page-nav.next');
    if (prev) {
        prev.disabled = currentPage === 1;
        prev.parentElement.classList.toggle('disabled', prev.disabled);
    }
    if (next) {
        next.disabled = currentPage >= totalPages;
        next.parentElement.classList.toggle('disabled', next.disabled);
    }

    if (window.onRowsRendered) window.onRowsRendered();
}

function prevPage() {
    if (currentPage > 1) { currentPage--; applyFilters(false); }
}

function nextPage() {
    currentPage++;
    applyFilters(false);
}

function loadListRows() {
    const table = document.querySelector('table[data-rows-url]');
    if (!table) return;
    activeTable = table;
    const url = table.dataset.rowsUrl;
    const cfg = resolveRowConfig(url);
    if (!cfg) return;
    const buildRow = cfg.build;
    const cellText = cfg.cellText;

    const t0 = performance.now();
    fetch(url)
        .then(r => {
            if (!r.ok) throw new Error('HTTP ' + r.status);
            return r.json();
        })
        .then(data => {
            const tFetch = performance.now();
            allRows = (data || []).map(item => {
                item._html = buildRow(item);
                item._text = cellText(item).map(s => (s == null ? '' : String(s)).toLowerCase());
                return item;
            });
            table.querySelectorAll('thead tr:first-child th').forEach((th, i) => {
                th.classList.add('sortable');
                th.addEventListener('click', () => sortByCol(defaultIndex(th, i)));
            });
            // URL state wins over sessionStorage so a shared link reproduces
            // the sender's exact view; fall back to the saved session otherwise.
            if (!restoreFilterStateFromURL()) restoreFilterState();
            applySort();
            updateSortHeaders();
            applyFilters(false);
            const tDone = performance.now();
            console.log(`[rows] ${url}: fetch=${Math.round(tFetch - t0)}ms  render=${Math.round(tDone - tFetch)}ms  rows=${allRows.length}`);
        })
        .catch(err => {
            const tbody = table.querySelector('tbody');
            const cols  = table.querySelectorAll('thead tr:first-child th').length;
            if (tbody) tbody.innerHTML =
                `<tr><td colspan="${cols}" class="no-results">Error loading data: ${err.message}</td></tr>`;
        });
}

function exportCSV() {
    const table = document.querySelector('table[data-rows-url]');
    if (!table) return;
    const url = table.dataset.rowsUrl;

    // Apply same filters as the current view (all matching rows, not just current page)
    let rows = allRows.filter(r => matchesRow(r, getFilterColumns()));
    const showInactive = document.getElementById('show-inactive');
    if (showInactive && !showInactive.checked) rows = rows.filter(r => r.active !== false);

    const configs = {
        '/api/parts/rows': {
            filename: 'parts.csv',
            headers: ['Part Number','Revision','Description','Detail','Requested By','Date','Category','Modified','Attachments','PO Lines','Active'],
            row: r => [r.pn, r.rev, r.description, r.detail, r.reqBy, r.date, r.cat, r.modified, r.attach, r.poLines, r.active ? 'true' : 'false'],
        },
        '/api/pos/rows': {
            filename: 'purchase-orders.csv',
            headers: ['PO Number','Status','Supplier','Date Ordered','Date Closed','Orderer','Total Cost'],
            row: r => [r.num, r.status, r.supplier, r.ordered || '', r.closed || '', r.orderer, r.cost.toFixed(2)],
        },
        '/api/lots/rows': {
            filename: 'lots.csv',
            headers: ['Lot Number','Vendor Lot','Lot Description','Part Number','Part Description','Notes','Created','Status'],
            row: r => [r.lot, r.vendorLot, r.lotDesc, r.pn, r.partDesc, r.notes, r.created, r.active ? 'Active' : 'Inactive'],
        },
        '/api/units/rows': {
            filename: 'units.csv',
            headers: ['Serial #','Part Number','Description','Lot','Created','Status'],
            row: r => [r.sn, r.pn, r.partDesc, r.lot, r.created, r.active ? 'Active' : 'Scrapped'],
        },
        '/api/builds/rows': {
            filename: 'builds.csv',
            headers: ['Build','Part Number','Description','Qty','Build Date','Output Lot','Note'],
            row: r => [r.id, r.pn, r.partDesc, r.qty, r.date, r.lot, r.note],
        },
    };

    const cfg = configs[url];
    if (!cfg) return;

    const csvContent = [cfg.headers, ...rows.map(cfg.row)].map(row =>
        row.map(v => { const s = v == null ? '' : String(v); return /[",\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s; }).join(',')
    ).join('\r\n');

    const a = document.createElement('a');
    a.href = URL.createObjectURL(new Blob([csvContent], { type: 'text/csv' }));
    a.download = cfg.filename;
    a.click();
    URL.revokeObjectURL(a.href);
}

// Dropdown menus (e.g. row-action kebabs) default to Popper's 'absolute'
// strategy, which is clipped by any scrollable ancestor — .table-wrapper's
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
    initDateFilters();
    initColumnOrder();
    loadListRows();
    // Direct children only — excludes the date-popover's own from/to inputs,
    // which are nested deeper and wire their own listeners in initDateFilters().
    document.querySelectorAll('tr.filter-row > th > input, tr.filter-row > th > select')
        .forEach(i => {
            // input fires on every keystroke (and on select changes), so it
            // fully covers re-filtering. A change listener here is redundant and
            // fires on blur — i.e. exactly when the user clicks a row link —
            // re-rendering the tbody and detaching the in-flight anchor, which
            // swallows the first click (#525).
            i.addEventListener('input', () => applyFilters(true));
        });
    document.getElementById('show-inactive')?.addEventListener('change', () => applyFilters(true));
});

// --- Column reorder (#101) ---
// Engine state (sortCol, filter/_text indexes, row _html) always uses the template's
// default column order. Reordering is a DOM-only permutation: header cells carry their
// default index in data-ci, and body cells are permuted after each render. Order is
// per table in localStorage as arx.colorder.<tableId> (a list of data-col keys);
// arx.cols.<tableId> stays reserved for column visibility (#386).
const COL_PINNED = 'col-select';
let colKeys = [];     // data-col of each column, default order
let colOrder = null;  // display order as default indexes; null = table not reorderable
let colOrderKey = '';
let colResetBar = null;

// --- Column resize (#20) ---
// Widths persist per table in localStorage as arx.colw.<tableId> (data-col key -> px).
// With no saved widths the table keeps its default layout; once any column is
// resized every <col> takes an explicit px width and the table width becomes their sum.
const COL_MIN_W = 40;
let colWidths = {};
let colWidthsKey = '';
let colTable = null;
let colWidthsBar = null;

function colKeyAt(i) { return colKeys[i] || String(i); }

// A header cell's default index; falls back to its DOM position on tables that
// never went through initColumnOrder().
function defaultIndex(th, i) { return th.dataset.ci !== undefined ? +th.dataset.ci : i; }

function filterThs() {
    return Array.from(document.querySelectorAll('tr.filter-row th'))
        .sort((a, b) => defaultIndex(a, 0) - defaultIndex(b, 0));
}

function reorderRowCells(root) {
    root.querySelectorAll('tr').forEach(tr => {
        const cells = Array.from(tr.children);
        if (cells.length !== colOrder.length) return; // e.g. the colspan "Loading…" row
        const byIndex = cells.map((c, i) => [defaultIndex(c, i), c]);
        colOrder.forEach(ci => tr.appendChild(byIndex.find(e => e[0] === ci)[1]));
    });
}

function applyColumnOrder() {
    const table = document.querySelector('table[data-rows-url]');
    reorderRowCells(table.querySelector('thead'));
    const colgroup = table.querySelector('colgroup');
    if (colgroup) {
        const cols = Array.from(colgroup.children);
        colOrder.forEach(ci => colgroup.appendChild(cols.find(c => +c.dataset.ci === ci)));
    }
    colResetBar.classList.toggle('d-none', colOrder.every((v, i) => v === i));
    if (allRows.length) applyFilters(false);
}

function moveColumn(from, to) {
    if (from === null || from === to) return;
    const order = colOrder.filter(i => i !== from);
    order.splice(colOrder.indexOf(to), 0, from);
    colOrder = order;
    try { localStorage.setItem(colOrderKey, JSON.stringify(colOrder.map(colKeyAt))); } catch (e) {}
    applyColumnOrder();
}

function initColumnOrder() {
    const table = document.querySelector('table[data-rows-url]');
    if (!table || !table.querySelector('tr.filter-row')) return;
    table.querySelectorAll('thead tr').forEach(tr => {
        Array.from(tr.children).forEach((th, i) => { th.dataset.ci = i; });
    });
    const keys = Array.from(table.querySelectorAll('thead tr:first-child th')).map(th => th.dataset.col || '');
    if (keys.some(k => !k)) return;
    colKeys = keys;
    // Column widths come from app.css col:nth-child rules, which would follow the slot
    // rather than the column. Freeze each measured width inline so <col>s can move.
    // Tables without a <colgroup> get one (widths unset) so resizing has <col>s to drive.
    let colgroup = table.querySelector('colgroup');
    const hadColgroup = !!colgroup && colgroup.children.length === keys.length;
    if (colgroup && !hadColgroup) { colgroup.remove(); colgroup = null; }
    if (!colgroup) {
        colgroup = document.createElement('colgroup');
        keys.forEach(() => colgroup.appendChild(document.createElement('col')));
        table.prepend(colgroup);
    }
    const tw = table.getBoundingClientRect().width;
    const firstHeads = table.querySelectorAll('thead tr:first-child th');
    Array.from(colgroup.children).forEach((c, i) => {
        const w = firstHeads[i].getBoundingClientRect().width;
        c.dataset.ci = i;
        c.dataset.col = keys[i];
        c.dataset.defaultPx = Math.round(w);
        if (keys[i] === COL_PINNED) {
            // May be display:none (records select column) and measure 0; its th carries the fixed width.
            c.dataset.defaultPx = parseFloat(firstHeads[i].style.width) || Math.round(w);
            c.dataset.defaultWidth = c.dataset.defaultPx + 'px';
        } else {
            c.dataset.defaultWidth = hadColgroup ? (w / tw * 100).toFixed(2) + '%' : '';
        }
        c.style.width = c.dataset.defaultWidth;
    });
    const tableKey = table.id || window.location.pathname;
    colOrderKey = 'arx.colorder.' + tableKey;
    colWidthsKey = 'arx.colw.' + tableKey;

    // Saved keys first (pinned column always leads); columns the saved list
    // doesn't know about keep their relative order at the end.
    let saved = [];
    try { saved = JSON.parse(localStorage.getItem(colOrderKey)); } catch (e) {}
    if (!Array.isArray(saved)) saved = [];
    const pinned = colKeys.indexOf(COL_PINNED);
    const order = pinned >= 0 ? [pinned] : [];
    saved.forEach(k => {
        const i = colKeys.indexOf(k);
        if (i >= 0 && !order.includes(i)) order.push(i);
    });
    colKeys.forEach((_, i) => { if (!order.includes(i)) order.push(i); });
    colOrder = order;

    colResetBar = document.createElement('button');
    colResetBar.type = 'button';
    colResetBar.className = 'btn btn-sm btn-outline-secondary d-none';
    colResetBar.innerHTML = '<i class="bi bi-arrow-counterclockwise"></i> Reset column order';
    colResetBar.addEventListener('click', () => {
        colOrder = colKeys.map((_, i) => i);
        try { localStorage.removeItem(colOrderKey); } catch (e) {}
        applyColumnOrder();
    });
    colWidthsBar = document.createElement('button');
    colWidthsBar.type = 'button';
    colWidthsBar.className = 'btn btn-sm btn-outline-secondary d-none';
    colWidthsBar.innerHTML = '<i class="bi bi-arrow-counterclockwise"></i> Reset column widths';
    colWidthsBar.addEventListener('click', () => resetColWidths());
    // Join the page's existing button row (right side of the toolbar above the table);
    // pages without one get the button on its own right-aligned line.
    const wrapper = table.closest('.table-wrapper, .table-responsive-sm') || table;
    const toolbar = wrapper.previousElementSibling;
    if (toolbar && toolbar.matches('.justify-content-between') && toolbar.children.length > 1) {
        let group = toolbar.lastElementChild;
        if (!group.classList.contains('d-flex')) {
            const wrap = document.createElement('div');
            wrap.className = 'd-flex gap-2';
            group.replaceWith(wrap);
            wrap.appendChild(group);
            group = wrap;
        }
        group.prepend(colResetBar);
        group.prepend(colWidthsBar);
    } else {
        const bar = document.createElement('div');
        bar.className = 'text-end mb-1';
        bar.appendChild(colResetBar);
        colWidthsBar.classList.add('ms-2');
        bar.appendChild(colWidthsBar);
        wrapper.before(bar);
    }

    const heads = table.querySelectorAll('thead tr:first-child th');
    let dragged = null;
    heads.forEach(th => {
        const ci = +th.dataset.ci;
        if (ci === pinned) return;
        th.draggable = true;
        th.addEventListener('dragstart', e => {
            dragged = ci;
            e.dataTransfer.effectAllowed = 'move';
            e.dataTransfer.setData('text/plain', colKeys[ci]); // Firefox won't start a drag without data
        });
        th.addEventListener('dragover', e => {
            if (dragged === null || dragged === ci) return;
            e.preventDefault();
            th.classList.add('col-drag-over');
        });
        th.addEventListener('dragleave', () => th.classList.remove('col-drag-over'));
        th.addEventListener('drop', e => {
            e.preventDefault();
            th.classList.remove('col-drag-over');
            moveColumn(dragged, ci);
        });
        th.addEventListener('dragend', () => {
            dragged = null;
            heads.forEach(h => h.classList.remove('col-drag-over'));
        });
    });

    initColumnResize(table);
    applyColumnOrder();
}

function saveColWidths() {
    try {
        if (Object.keys(colWidths).length) localStorage.setItem(colWidthsKey, JSON.stringify(colWidths));
        else localStorage.removeItem(colWidthsKey);
    } catch (e) {}
}

// Also called after a column is shown/hidden, so the table width tracks visible columns only.
function syncColWidths() {
    if (!colTable) return;
    const cols = Array.from(colTable.querySelectorAll('colgroup > col'));
    const resized = Object.keys(colWidths).length > 0;
    colWidthsBar.classList.toggle('d-none', !resized);
    if (!resized) {
        cols.forEach(c => { c.style.width = c.dataset.defaultWidth; });
        colTable.style.width = '';
        return;
    }
    let sum = 0;
    cols.forEach(c => {
        const px = colWidths[c.dataset.col] ?? +c.dataset.defaultPx;
        c.style.width = px + 'px';
        if (getComputedStyle(c).display !== 'none') sum += px;
    });
    colTable.style.width = sum + 'px';
}

function resetColWidths() {
    colWidths = {};
    saveColWidths();
    syncColWidths();
}

function initColumnResize(table) {
    colTable = table;
    try {
        const saved = JSON.parse(localStorage.getItem(colWidthsKey)) || {};
        Object.keys(saved).forEach(k => {
            if (colKeys.includes(k) && k !== COL_PINNED && Number.isFinite(saved[k]) && saved[k] >= COL_MIN_W) colWidths[k] = saved[k];
        });
    } catch (e) {}
    syncColWidths();

    table.querySelectorAll('thead tr:first-child th').forEach(th => {
        const key = th.dataset.col;
        if (key === COL_PINNED) return;
        if (getComputedStyle(th).position === 'static') th.classList.add('position-relative');
        const handle = document.createElement('span');
        handle.className = 'col-resize-handle position-absolute top-0 bottom-0 end-0';
        th.appendChild(handle);

        let startX = 0, startW = 0, moved = false;
        handle.addEventListener('pointerdown', e => {
            if (e.pointerType === 'mouse' && e.button !== 0) return;
            e.preventDefault();
            e.stopPropagation();
            th.draggable = false; // keep the header's drag-reorder from starting
            handle.setPointerCapture(e.pointerId);
            startX = e.clientX;
            startW = th.getBoundingClientRect().width;
            moved = false;
            if (!Object.keys(colWidths).length) {
                // Entering px mode: re-measure so the other columns don't jump.
                table.querySelectorAll('thead tr:first-child th').forEach(h => {
                    const c = table.querySelector('colgroup > col[data-col="' + h.dataset.col + '"]');
                    const w = h.getBoundingClientRect().width;
                    if (c && h.dataset.col !== COL_PINNED && w) c.dataset.defaultPx = Math.round(w);
                });
            }
        });
        handle.addEventListener('pointermove', e => {
            if (!handle.hasPointerCapture(e.pointerId)) return;
            const dx = e.clientX - startX;
            if (!dx && !moved) return;
            moved = true;
            colWidths[key] = Math.max(COL_MIN_W, Math.round(startW + dx));
            syncColWidths();
        });
        const endDrag = () => {
            th.draggable = true;
            if (moved) saveColWidths();
            moved = false;
        };
        handle.addEventListener('pointerup', endDrag);
        handle.addEventListener('pointercancel', endDrag);
        handle.addEventListener('click', e => e.stopPropagation()); // don't trigger header sort
        handle.addEventListener('dblclick', e => {
            e.stopPropagation();
            delete colWidths[key];
            saveColWidths();
            syncColWidths();
        });
    });
}

// --- Column visibility toggle (#386) ---
// Dropdowns use data-col-table="tableId"; checkboxes use data-toggle-col="key".
// Hidden state persisted to localStorage as arx.cols.<tableId>.
document.addEventListener('DOMContentLoaded', function () {
  document.querySelectorAll('[data-col-table]').forEach(function (container) {
    var tableId = container.dataset.colTable
    var storageKey = 'arx.cols.' + tableId
    var table = document.getElementById(tableId)
    if (!table) return

    var stored = localStorage.getItem(storageKey)
    var hidden = stored ? JSON.parse(stored) : []

    function applyState() {
      table.querySelectorAll('[data-col]').forEach(function (el) {
        el.classList.remove('col-hidden')
      })
      hidden.forEach(function (key) {
        table.querySelectorAll('[data-col="' + key + '"]').forEach(function (el) {
          el.classList.add('col-hidden')
        })
      })
      container.querySelectorAll('input[data-toggle-col]').forEach(function (cb) {
        cb.checked = hidden.indexOf(cb.dataset.toggleCol) === -1
      })
      if (table === colTable) syncColWidths()
    }

    container.querySelectorAll('input[data-toggle-col]').forEach(function (cb) {
      cb.addEventListener('change', function () {
        var key = cb.dataset.toggleCol
        if (cb.checked) {
          hidden = hidden.filter(function (k) { return k !== key })
        } else {
          if (hidden.indexOf(key) === -1) hidden.push(key)
        }
        localStorage.setItem(storageKey, JSON.stringify(hidden))
        applyState()
      })
    })

    var resetBtn = container.querySelector('[data-col-reset]')
    if (resetBtn) {
      resetBtn.addEventListener('click', function (e) {
        e.preventDefault()
        hidden = []
        localStorage.removeItem(storageKey)
        applyState()
        if (table === colTable) resetColWidths()
      })
    }

    // Exposed so pages whose rows render asynchronously (e.g. the shared
    // API-driven table) can re-apply hidden columns after each render.
    window.__trColState = window.__trColState || {}
    window.__trColState[tableId] = applyState

    applyState()
  })
})

// --- BOM expand/collapse (#579) ---
// Assembly BOM rows with a sub-BOM get a caret toggle that lazily fetches and
// inserts the child part's own BOM lines directly after the row, indented and
// numbered "{parentItem}.{childIndex}". The same toggle applies recursively to
// any inserted row whose ChildHasBOM is true, so nesting depth is unbounded.

function bomSourceBadge(source) {
    return BOM_SOURCE_BADGES[source] || ''
}

// Mirrors the server's `{{printf "%.5g" .PLQty}}` formatting.
function formatBOMQty(v) {
    if (v == null) return ''
    var s = Number(v).toPrecision(5)
    if (s.indexOf('e') === -1 && s.indexOf('.') !== -1) {
        s = s.replace(/0+$/, '').replace(/\.$/, '')
    }
    return s
}

function formatBOMCost(v) {
    return v ? '$' + v.toFixed(4) : ''
}

function buildBOMSubRow(item, num) {
    var depth = (num.match(/\./g) || []).length
    var tr = document.createElement('tr')
    tr.className = 'bom-sub-row'
    tr.dataset.item = num
    var toggle = item.ChildHasBOM
        ? '<button type="button" class="bom-expand-toggle" data-part-id="' + item.ComponentPartID + '" data-item="' + num + '" aria-expanded="false" onclick="toggleBOMRow(this)">&#9656;</button> '
        : ''
    tr.innerHTML =
        '<td data-col="col-item" style="--bom-depth:' + depth + '">' + toggle + num + '</td>' +
        '<td data-col="col-pn"><a href="/part/' + item.ComponentPartID + '" class="part-number-link" data-popout-url="/popout/part/' + item.ComponentPartID + '/bom-component">' + escHtml(item.PartNumber) + '</a></td>' +
        '<td data-col="col-title">' + escHtml(item.Description) + '</td>' +
        '<td data-col="col-rev">' + escHtml(item.Revision) + '</td>' +
        '<td data-col="col-cat">' + escHtml(item.Category) + '</td>' +
        '<td data-col="col-qty" class="text-end">' + formatBOMQty(item.Qty) + '</td>' +
        '<td data-col="col-unit-cost" class="text-end">' + formatBOMCost(item.LineUnitCost) + '</td>' +
        '<td data-col="col-ext-cost" class="text-end">' + formatBOMCost(item.LineExtCost) + '</td>' +
        '<td data-col="col-source">' + bomSourceBadge(item.CostSource) + '</td>' +
        '<td data-col="col-attach" class="text-end">' + item.AttachCount + '</td>' +
        '<td data-col="col-polines" class="text-end">' + item.POLineCount + '</td>'
    return tr
}

function insertBOMChildren(parentTr, parentNum, children) {
    var insertAfter = parentTr
    children.forEach(function (child, i) {
        var row = buildBOMSubRow(child, parentNum + '.' + (i + 1))
        insertAfter.insertAdjacentElement('afterend', row)
        insertAfter = row
    })
    if (window.__trColState && window.__trColState['bom-table']) window.__trColState['bom-table']()
}

// Resolves true on success, false on failure (never rejects) — leaves the
// toggle in its original collapsed state on failure so the user can retry,
// and so expandAllBOM's loop below can detect and stop on failure instead of
// retrying the same row forever.
function expandBOMRow(btn) {
    var tr = btn.closest('tr')
    var itemNum = tr.dataset.item
    return fetch('/api/part/' + btn.dataset.partId + '/bom-children')
        .then(function (r) {
            if (!r.ok) throw new Error('HTTP ' + r.status)
            return r.json()
        })
        .then(function (children) {
            insertBOMChildren(tr, itemNum, children || [])
            btn.setAttribute('aria-expanded', 'true')
            btn.innerHTML = '&#9662;'
            return true
        })
        .catch(function (err) {
            console.error('Failed to load BOM children:', err)
            return false
        })
}

function collapseBOMRow(btn) {
    var tr = btn.closest('tr')
    var table = tr.closest('table')
    var prefix = tr.dataset.item + '.'
    table.querySelectorAll('tbody tr[data-item]').forEach(function (row) {
        if (row.dataset.item.indexOf(prefix) === 0) row.remove()
    })
    btn.setAttribute('aria-expanded', 'false')
    btn.innerHTML = '&#9656;'
}

function toggleBOMRow(btn) {
    if (btn.getAttribute('aria-expanded') === 'true') {
        collapseBOMRow(btn)
    } else {
        expandBOMRow(btn)
    }
}

async function expandAllBOM() {
    var table = document.getElementById('bom-table')
    if (!table) return
    var MAX_LEVELS = 25 // guards against a circular BOM reference hanging the browser
    var toggles, level = 0
    while ((toggles = Array.from(table.querySelectorAll('.bom-expand-toggle[aria-expanded="false"]'))).length) {
        if (++level > MAX_LEVELS) {
            console.error('Expand All: stopped after ' + MAX_LEVELS + ' levels — check for a circular BOM reference.')
            return
        }
        for (var i = 0; i < toggles.length; i++) {
            if (!(await expandBOMRow(toggles[i]))) return
        }
    }
}

function collapseAllBOM() {
    var table = document.getElementById('bom-table')
    if (!table) return
    table.querySelectorAll('.bom-sub-row').forEach(function (row) { row.remove() })
    table.querySelectorAll('.bom-expand-toggle[aria-expanded="true"]').forEach(function (btn) {
        btn.setAttribute('aria-expanded', 'false')
        btn.innerHTML = '&#9656;'
    })
}

// Lots list expand/collapse: lazily inserts a lot's immediate source lots/units as
// sub-rows (same toggle look as the BOM view). Each row's data-path is the chain of
// lot ids from the top-level row ("12/7/3"), used to collapse descendants and to
// stop re-offering a lot already in its own chain.
function buildLotSubRow(node, parentPath) {
    var isUnit = node.NodeType === 'unit'
    var path = parentPath + '/' + (isUnit ? 'u' : '') + node.ID
    var depth = path.split('/').length - 1
    var tr = document.createElement('tr')
    tr.className = 'bom-sub-row'
    tr.dataset.path = path
    var cycle = !isUnit && ('/' + parentPath + '/').indexOf('/' + node.ID + '/') !== -1
    var toggle = node.HasSources && !cycle
        ? '<button type="button" class="bom-expand-toggle" data-lot-id="' + node.ID + '" aria-expanded="false" aria-label="Show source lots" onclick="toggleLotRow(this)">&#9656;</button> '
        : ''
    var href = '/part/' + node.PartID + (isUnit ? '/units/' : '/lots/') + node.ID
    var badge = isUnit
        ? ' <span class="badge bg-info text-dark" title="Serialized unit">unit</span>'
        : (node.IsVendorLot ? ' <span class="badge bg-warning text-dark" title="Purchased raw/vendor lot">vendor</span>' : '')
    var notes = node.Notes ? escHtml(node.Notes) : ''
    var popout = ' data-popout-url="' + (isUnit ? '/popout/unit/' + node.ID : '/popout/part/' + node.PartID + '/lots/' + node.ID + '/consumers') + '"'
    tr.innerHTML =
        '<td style="--bom-depth:' + depth + '">' + toggle + '<a href="' + href + '" class="part-number-link"' + popout + '>' + escHtml(node.Number) + '</a>' + badge + '</td>' +
        '<td>' + (node.VendorLot ? escHtml(node.VendorLot) : '<span class="text-muted">&mdash;</span>') + '</td>' +
        '<td><a href="/part/' + node.PartID + '">' + escHtml(node.PartNumber) + '</a>' +
            (node.PartDescription ? ' &mdash; ' + escHtml(node.PartDescription) : '') +
            ' <span class="text-muted">(qty ' + escHtml(node.Qty) + ')</span></td>' +
        '<td>' + notes + '</td>' +
        '<td></td><td></td>'
    return tr
}

// Resolves true on success, false on failure (never rejects), like expandBOMRow.
function expandLotRow(btn) {
    var tr = btn.closest('tr')
    var table = tr.closest('table')
    return fetch('/api/part/' + table.dataset.partId + '/lots/' + btn.dataset.lotId + '/sources')
        .then(function (r) {
            if (!r.ok) throw new Error('HTTP ' + r.status)
            return r.json()
        })
        .then(function (nodes) {
            var insertAfter = tr
            ;(nodes || []).forEach(function (node) {
                var row = buildLotSubRow(node, tr.dataset.path)
                insertAfter.insertAdjacentElement('afterend', row)
                insertAfter = row
            })
            btn.setAttribute('aria-expanded', 'true')
            btn.innerHTML = '&#9662;'
            return true
        })
        .catch(function (err) {
            console.error('Failed to load lot sources:', err)
            return false
        })
}

function collapseLotRow(btn) {
    var tr = btn.closest('tr')
    var prefix = tr.dataset.path + '/'
    tr.closest('table').querySelectorAll('tbody tr[data-path]').forEach(function (row) {
        if (row.dataset.path.indexOf(prefix) === 0) row.remove()
    })
    btn.setAttribute('aria-expanded', 'false')
    btn.innerHTML = '&#9656;'
}

function toggleLotRow(btn) {
    if (btn.getAttribute('aria-expanded') === 'true') collapseLotRow(btn)
    else expandLotRow(btn)
}

async function expandAllLots() {
    var table = document.getElementById('lots-table')
    if (!table) return
    var toggles
    while ((toggles = Array.from(table.querySelectorAll('.bom-expand-toggle[aria-expanded="false"]'))).length) {
        for (var i = 0; i < toggles.length; i++) {
            if (!(await expandLotRow(toggles[i]))) return
        }
    }
}

function collapseAllLots() {
    var table = document.getElementById('lots-table')
    if (!table) return
    table.querySelectorAll('.bom-sub-row').forEach(function (row) { row.remove() })
    table.querySelectorAll('.bom-expand-toggle[aria-expanded="true"]').forEach(function (btn) {
        btn.setAttribute('aria-expanded', 'false')
        btn.innerHTML = '&#9656;'
    })
}

// Generic hover popout (#365). Put data-popout-url="<endpoint>" on any element; the
// endpoint returns an HTML fragment (a template in templates/shared/popouts.html),
// fetched on hover and cached per URL for 45 s (stock/PO status go stale). One shared position:fixed element on
// <body> (escapes table clipping), flipped above/below to fit. Stays open while the
// pointer is over the trigger or the popout so links inside are clickable; also opens
// on keyboard focus.
;(function () {
    var SHOW_DELAY = 250, HIDE_DELAY = 150, TTL_MS = 45000
    var pop, current, showTimer, hideTimer
    var cache = {}
    function ensurePop() {
        if (pop) return
        pop = document.createElement('div')
        pop.className = 'hover-popout hover-preview-box'
        pop.addEventListener('mouseenter', function () { clearTimeout(hideTimer) })
        pop.addEventListener('mouseleave', scheduleHide)
        document.body.appendChild(pop)
    }
    function place(el) {
        var r = el.getBoundingClientRect()
        var h = pop.offsetHeight
        var above = r.top > h + 16
        pop.style.top = (above ? Math.max(8, r.top - h - 6) : r.bottom + 6) + 'px'
        pop.style.left = Math.max(8, Math.min(r.left, window.innerWidth - pop.offsetWidth - 8)) + 'px'
    }
    function show(el) {
        ensurePop()
        current = el
        var url = el.dataset.popoutUrl
        function render(html) {
            if (current !== el) return
            pop.innerHTML = html
            pop.classList.add('show')
            place(el)
            // an image changes the popout's size once loaded; re-place so the above/below flip stays right
            var img = pop.querySelector('img')
            if (img && !img.complete) img.addEventListener('load', function () { if (current === el) place(el) })
        }
        if (cache[url] !== undefined && Date.now() - cache[url].at < TTL_MS) { render(cache[url].html); return }
        fetch(url)
            .then(function (r) { if (!r.ok) throw new Error('HTTP ' + r.status); return r.text() })
            .then(function (html) { cache[url] = { html: html, at: Date.now() }; render(html) })
            .catch(function (err) { console.error('Failed to load popout:', err) })
    }
    function hide() {
        current = null
        if (pop) pop.classList.remove('show')
    }
    function scheduleHide() {
        clearTimeout(showTimer)
        clearTimeout(hideTimer)
        hideTimer = setTimeout(hide, HIDE_DELAY)
    }
    function trigger(e) { return e.target.closest ? e.target.closest('[data-popout-url]') : null }
    document.addEventListener('mouseover', function (e) {
        var t = trigger(e)
        if (!t || (e.relatedTarget && t.contains(e.relatedTarget))) return
        clearTimeout(hideTimer)
        clearTimeout(showTimer)
        if (t === current) return
        showTimer = setTimeout(function () { show(t) }, SHOW_DELAY)
    })
    document.addEventListener('mouseout', function (e) {
        var t = trigger(e)
        if (!t || (e.relatedTarget && t.contains(e.relatedTarget))) return
        scheduleHide()
    })
    document.addEventListener('focusin', function (e) {
        var t = trigger(e)
        if (t) show(t)
    })
    document.addEventListener('focusout', function (e) {
        if (trigger(e)) scheduleHide()
    })
})()

// Reports dashboard lazy cards (#435): each [data-dashboard-card] placeholder's .card-body
// contents are swapped for its fragment once loaded. The card-header is never touched, so a
// failure still shows the card's title, and does not affect sibling cards.
document.addEventListener('DOMContentLoaded', function () {
    document.querySelectorAll('[data-dashboard-card]').forEach(function (card) {
        var name = card.dataset.dashboardCard
        var body = card.querySelector('.card-body')
        fetch('/api/reports/dashboard/' + name)
            .then(function (r) { if (!r.ok) throw new Error('HTTP ' + r.status); return r.text() })
            .then(function (html) { body.innerHTML = html })
            .catch(function () {
                body.innerHTML = '<div class="alert alert-danger mb-0" role="alert">Failed to load.</div>'
            })
    })
})

// Phone layout (#16): the detail-tab row scrolls sideways below 576px. Center the
// active tab on load so it's visible. Only scrollLeft changes, so the page
// never jumps; no-op when the row doesn't overflow (desktop).
document.addEventListener('DOMContentLoaded', () => {
    const active = document.querySelector('.detail-tabs .detail-tab.active');
    if (!active) return;
    const bar = active.closest('.detail-tabs');
    const a = active.getBoundingClientRect();
    const b = bar.getBoundingClientRect();
    bar.scrollLeft += a.left - b.left - (b.width - a.width) / 2;
});

// #258: list-table filter inputs have no visible label, so name each one after
// its column header for screen readers.
document.addEventListener('DOMContentLoaded', () => {
    document.querySelectorAll('tr.filter-row > th > input, tr.filter-row > th > select').forEach(el => {
        if (el.hasAttribute('aria-label')) return;
        const th = el.parentElement;
        const head = th.closest('thead')?.rows[0]?.cells[th.cellIndex];
        const name = head ? head.textContent.trim().replace(/\s+/g, ' ') : '';
        el.setAttribute('aria-label', name ? 'Filter ' + name : 'Filter');
    });
});

// #258: a table box that scrolls sideways must be reachable by keyboard
// (WCAG 2.1.1). Only boxes that actually scroll get a tab stop and a name, so
// tables that fit add no empty tab stops.
function markScrollingTables() {
    document.querySelectorAll('.table-wrapper, .table-responsive-sm').forEach(box => {
        const scrolls = getComputedStyle(box).overflowX === 'auto' && box.scrollWidth > box.clientWidth;
        if (scrolls && !box.hasAttribute('tabindex')) {
            const heading = box.closest('.card')?.querySelector('.card-header');
            box.tabIndex = 0;
            box.setAttribute('role', 'region');
            box.setAttribute('aria-label', (heading ? heading.textContent.trim().replace(/\s+/g, ' ') + ' ' : '') + 'table, scrolls sideways');
            box.dataset.scrollRegion = '';
        } else if (!scrolls && 'scrollRegion' in box.dataset) {
            box.removeAttribute('tabindex');
            box.removeAttribute('role');
            box.removeAttribute('aria-label');
            delete box.dataset.scrollRegion;
        }
    });
}
// Re-checked whenever a box or its table changes size: window resize, a hidden
// settings tab being shown, rows loading, desktop column resize.
document.addEventListener('DOMContentLoaded', () => {
    const observer = new ResizeObserver(markScrollingTables);
    document.querySelectorAll('.table-wrapper, .table-responsive-sm').forEach(box => {
        observer.observe(box);
        const table = box.querySelector('table');
        if (table) observer.observe(table);
    });
});

// Section tab popdowns (see section_tabs.go): hovering a main tab that has
// section tabs shows them over the page; it closes on mouse-leave, outside click or Esc.
// Keyboard: Down arrow on a main tab opens its section tabs and focuses the first; Left/Right
// move between them, Esc closes and returns to the main tab.
// Touch devices (no hover) skip this; they tap the main tab to enter the section.
if (window.matchMedia('(hover: hover)').matches) {
    const popdowns = document.querySelectorAll('.section-popdown');
    let closeTimer;
    const closeAll = () => popdowns.forEach(p => p.classList.remove('open'));
    const closeSoon = () => { clearTimeout(closeTimer); closeTimer = setTimeout(closeAll, 150); };
    const popFor = tab => document.querySelector('.section-popdown[data-section="' + tab.dataset.section + '"]');
    // After a click the popdown stays shut until the pointer leaves the tab, so it
    // doesn't reopen over the page while the next one loads.
    let suppressed = false;
    document.querySelectorAll('.tabs .tab[data-section]').forEach(tab => {
        tab.addEventListener('mouseenter', () => {
            if (suppressed) return;
            clearTimeout(closeTimer);
            closeAll();
            const pop = popFor(tab);
            if (pop) pop.classList.add('open');
        });
        tab.addEventListener('mouseleave', () => { suppressed = false; closeSoon(); });
        tab.addEventListener('keydown', e => {
            const pop = e.key === 'ArrowDown' && popFor(tab);
            if (!pop) return;
            e.preventDefault();
            closeAll();
            pop.classList.add('open');
            pop.querySelector('a').focus();
        });
    });
    popdowns.forEach(p => {
        p.addEventListener('mouseenter', () => clearTimeout(closeTimer));
        p.addEventListener('mouseleave', () => { suppressed = false; closeSoon(); });
        p.addEventListener('keydown', e => {
            const links = Array.from(p.querySelectorAll('a'));
            const i = links.indexOf(document.activeElement);
            if (e.key === 'ArrowRight') links[(i + 1) % links.length].focus();
            else if (e.key === 'ArrowLeft') links[(i - 1 + links.length) % links.length].focus();
            else if (e.key === 'Escape') document.querySelector('.tabs .tab[data-section="' + p.dataset.section + '"]').focus();
            else return;
            e.preventDefault();
        });
        p.addEventListener('focusout', e => { if (!p.contains(e.relatedTarget)) closeSoon(); });
    });
    document.addEventListener('click', e => {
        const plain = e.button === 0 && !e.ctrlKey && !e.metaKey && !e.shiftKey; // not "open in new tab"
        if (plain && e.target.closest('.section-popdown a, .tab[data-section]')) suppressed = true;
        closeAll();
    });
    document.addEventListener('keydown', e => { if (e.key === 'Escape') closeAll(); });
}

// Remember each section's last-selected section tab so its main tab keeps showing it (and
// linking to it) from other sections: hover Records > Units, go to Parts, and the main
// tab still reads "Units". Per browser, in localStorage. The server renders the label
// only for the page's own section, so this swaps it in for the others.
(function () {
    const key = k => 'arx.section.' + k;
    const cur = document.querySelector('.section-current');
    const active = cur && cur.querySelector('.tab.active');
    try {
        if (active) localStorage.setItem(key(cur.dataset.section), active.getAttribute('href'));
        document.querySelectorAll('.tabs .tab[data-section]').forEach(tab => {
            const section = tab.dataset.section;
            if (cur && cur.dataset.section === section) return;
            const href = localStorage.getItem(key(section));
            const link = href && document.querySelector(
                '.section-popdown[data-section="' + section + '"] a[href="' + CSS.escape(href) + '"]');
            if (!link) return;
            const label = Array.from(tab.childNodes).reverse().find(n => n.nodeType === 3 && n.textContent.trim());
            if (label) label.textContent = link.getAttribute('aria-label');
            tab.querySelectorAll('img').forEach((img, i) => { img.src = link.querySelectorAll('img')[i].src; });
            tab.setAttribute('href', href);
        });
    } catch (e) { /* storage blocked: tabs just show their default names */ }
})();

// --- RFQs list expand/collapse ---
// One row per RFQ; expanding inserts its vendor quotes as sub-rows (same toggle look as the BOM
// and lots lists). The quotes arrive with the group in /api/rfqs/rows, so no extra fetch.
function buildRFQQuoteRow(q, gid) {
    const tr = document.createElement('tr');
    tr.className = 'bom-sub-row';
    tr.dataset.gid = gid;
    tr.innerHTML =
        '<td style="--bom-depth:1"><a href="/po/' + encodeURIComponent(q.num) + '" class="part-number-link" data-popout-url="/popout/po/' + encodeURIComponent(q.num) + '">' + escHtml(q.num) + '</a></td>' +
        '<td>' + (PO_STATUS_BADGES[q.status] || '<span class="badge bg-secondary">' + escHtml(q.status) + '</span>') + '</td>' +
        '<td></td>' +
        '<td><a href="/supplier/' + q.sid + '" class="part-number-link">' + escHtml(q.supplier) + '</a></td>' +
        '<td></td>' +
        '<td style="text-align:right;">$' + q.cost.toFixed(2) + '</td>';
    return tr;
}

function expandRFQRow(btn) {
    const tr = btn.closest('tr');
    const group = allRows.find(g => String(g.gid) === btn.dataset.gid);
    if (!group) return;
    let insertAfter = tr;
    group.quotes.forEach(q => {
        const row = buildRFQQuoteRow(q, btn.dataset.gid);
        insertAfter.insertAdjacentElement('afterend', row);
        insertAfter = row;
    });
    btn.setAttribute('aria-expanded', 'true');
    btn.innerHTML = '&#9662;';
}

function collapseRFQRow(btn) {
    btn.closest('table').querySelectorAll('tbody tr.bom-sub-row[data-gid="' + btn.dataset.gid + '"]').forEach(r => r.remove());
    btn.setAttribute('aria-expanded', 'false');
    btn.innerHTML = '&#9656;';
}

function toggleRFQRow(btn) {
    if (btn.getAttribute('aria-expanded') === 'true') collapseRFQRow(btn);
    else expandRFQRow(btn);
}

function expandAllRFQs() {
    document.querySelectorAll('#rfqs-table .bom-expand-toggle[aria-expanded="false"]').forEach(expandRFQRow);
}

function collapseAllRFQs() {
    document.querySelectorAll('#rfqs-table .bom-expand-toggle[aria-expanded="true"]').forEach(collapseRFQRow);
}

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
