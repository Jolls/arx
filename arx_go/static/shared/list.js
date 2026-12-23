// List engine (#562): row builders, filters, sort, pagination, URL view state, CSV export.
// Moved out of shared/app.js; loaded by layout.html after app.js and before columns.js
// (its DOMContentLoaded listener must register first).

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

// Apply a parsed view-state object (filters/sort/toggles/page) to the DOM and
// engine globals, for the URL hydration path below.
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
// The list's view state lives only in the URL (replaceState, no reload; #517 dropped
// the browser-session copy). Back, reload and a pasted link all reproduce the view;
// reopening the list from its tab starts unfiltered.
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

// Hydrate from the URL query string. With no recognized view param it changes
// nothing, so server-rendered defaults (e.g. the show-inactive switch) stand.
function restoreFilterStateFromURL() {
    if (!document.querySelector('tr.filter-row')) return;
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
        return;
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
            <td><button type="button" class="bom-expand-toggle" data-gid="${r.gid}" aria-expanded="false" aria-label="Show quotes">&#9656;</button> <a href="/rfq/${r.gid}/compare" class="part-number-link">${escHtml(r.num)}</a></td>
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
    window.__trColState?.[activeTable?.id]?.(); // hide the new rows' cells in hidden columns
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

document.addEventListener('click', e => {
    const btn = e.target.closest('[data-page-nav]');
    if (!btn) return;
    if (btn.dataset.pageNav === 'prev') prevPage(); else nextPage();
});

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
                th.addEventListener('click', e => {
                    // A header checkbox (records "select all") isn't a sort click: the re-render would
                    // untick it before its change event fires (#603).
                    if (!e.target.closest('input')) sortByCol(defaultIndex(th, i));
                });
            });
            // The URL carries the view, so a shared link reproduces the sender's exact view.
            restoreFilterStateFromURL();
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

// Export CSV buttons opt in with data-export-csv.
document.addEventListener('click', function (e) {
    if (e.target.closest('[data-export-csv]')) exportCSV();
});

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
