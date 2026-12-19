// Column reorder, resize and visibility (#101, #20, #386). Moved out of shared/app.js; loads
// after list.js so its DOMContentLoaded listener runs after the list init that sets colTable.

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
