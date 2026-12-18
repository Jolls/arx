// Expand/collapse trees (#517): the BOM, Lots and RFQ list views. A table opts in with
// data-tree="bom|lots|rfq"; its caret buttons (.bom-expand-toggle) insert the row's
// children directly after it, indented, and remove them again. Expand All / Collapse All
// buttons point at a table with data-tree-expand-all / data-tree-collapse-all="<table id>".
// The row builders below are per tree; the engine at the bottom is shared.

// --- BOM (#579): lazily fetches a child part's BOM lines, numbered "{parentItem}.{i}".
// Any inserted row whose ChildHasBOM is true gets its own caret, so nesting is unbounded.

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
        ? '<button type="button" class="bom-expand-toggle" data-part-id="' + item.ComponentPartID + '" data-item="' + num + '" aria-expanded="false">&#9656;</button> '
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

// --- Lots: a lot's immediate source lots/units. Each row's data-path is the chain of lot
// ids from the top-level row ("12/7/3"), used to collapse descendants and to stop
// re-offering a lot already in its own chain.
function buildLotSubRow(node, parentPath) {
    var isUnit = node.NodeType === 'unit'
    var path = parentPath + '/' + (isUnit ? 'u' : '') + node.ID
    var depth = path.split('/').length - 1
    var tr = document.createElement('tr')
    tr.className = 'bom-sub-row'
    tr.dataset.path = path
    var cycle = !isUnit && ('/' + parentPath + '/').indexOf('/' + node.ID + '/') !== -1
    var toggle = node.HasSources && !cycle
        ? '<button type="button" class="bom-expand-toggle" data-lot-id="' + node.ID + '" aria-expanded="false" aria-label="Show source lots">&#9656;</button> '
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

// --- RFQs: one row per RFQ; its vendor quotes arrive with the group in /api/rfqs/rows,
// so expanding needs no fetch.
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

;(function () {
    var MAX_LEVELS = 25 // guards against a circular reference hanging the browser

    // children(btn, tr, table) returns the child nodes (or a promise of them);
    // buildRow(node, i, tr, btn) builds one child row; isDescendant(row, tr) says which
    // rows a collapse removes.
    var CONFIGS = {
        bom: {
            children: function (btn) { return fetchJSON('/api/part/' + btn.dataset.partId + '/bom-children') },
            buildRow: function (node, i, tr) { return buildBOMSubRow(node, tr.dataset.item + '.' + (i + 1)) },
            isDescendant: function (row, tr) { return (row.dataset.item || '').indexOf(tr.dataset.item + '.') === 0 },
            afterInsert: function (table) {
                if (window.__trColState && window.__trColState[table.id]) window.__trColState[table.id]()
            },
        },
        lots: {
            children: function (btn, tr, table) {
                return fetchJSON('/api/part/' + table.dataset.partId + '/lots/' + btn.dataset.lotId + '/sources')
            },
            buildRow: function (node, i, tr) { return buildLotSubRow(node, tr.dataset.path) },
            isDescendant: function (row, tr) { return (row.dataset.path || '').indexOf(tr.dataset.path + '/') === 0 },
        },
        rfq: {
            children: function (btn) {
                var group = allRows.find(function (g) { return String(g.gid) === btn.dataset.gid })
                if (!group) throw new Error('RFQ ' + btn.dataset.gid + ' not loaded')
                return group.quotes
            },
            buildRow: function (node, i, tr, btn) { return buildRFQQuoteRow(node, btn.dataset.gid) },
            isDescendant: function (row, tr) { return row.classList.contains('bom-sub-row') && row.dataset.gid === tr.dataset.gid },
        },
    }

    function setCaret(btn, open) {
        btn.setAttribute('aria-expanded', open ? 'true' : 'false')
        btn.innerHTML = open ? '&#9662;' : '&#9656;'
    }

    function togglesOf(table, expanded) {
        return Array.from(table.querySelectorAll('.bom-expand-toggle')).filter(function (b) {
            return b.getAttribute('aria-expanded') === expanded
        })
    }

    // Resolves true on success, false on failure (never rejects). A failure leaves the
    // caret collapsed so the user can retry, and lets expandAll stop instead of retrying
    // the same row forever.
    function expand(btn) {
        var tr = btn.closest('tr')
        var table = tr.closest('table')
        var cfg = CONFIGS[table.dataset.tree]
        return Promise.resolve()
            .then(function () { return cfg.children(btn, tr, table) })
            .then(function (nodes) {
                var insertAfter = tr
                ;(nodes || []).forEach(function (node, i) {
                    var row = cfg.buildRow(node, i, tr, btn)
                    insertAfter.insertAdjacentElement('afterend', row)
                    insertAfter = row
                })
                if (cfg.afterInsert) cfg.afterInsert(table)
                setCaret(btn, true)
                return true
            })
            .catch(function (err) {
                console.error('Failed to expand row:', err)
                return false
            })
    }

    function collapse(btn) {
        var tr = btn.closest('tr')
        var table = tr.closest('table')
        var cfg = CONFIGS[table.dataset.tree]
        table.querySelectorAll('tbody tr').forEach(function (row) {
            if (cfg.isDescendant(row, tr)) row.remove()
        })
        setCaret(btn, false)
    }

    async function expandAll(table) {
        if (!table) return
        var toggles, level = 0
        while ((toggles = togglesOf(table, 'false')).length) {
            if (++level > MAX_LEVELS) {
                console.error('Expand All: stopped after ' + MAX_LEVELS + ' levels — check for a circular reference.')
                return
            }
            for (var i = 0; i < toggles.length; i++) {
                if (!(await expand(toggles[i]))) return
            }
        }
    }

    function collapseAll(table) {
        if (!table) return
        table.querySelectorAll('tbody tr').forEach(function (row) {
            if (row.classList.contains('bom-sub-row')) row.remove()
        })
        togglesOf(table, 'true').forEach(function (btn) { setCaret(btn, false) })
    }

    document.addEventListener('click', function (e) {
        if (!e.target.closest) return
        var btn = e.target.closest('.bom-expand-toggle')
        var table = btn && btn.closest('table')
        if (table && table.dataset.tree) {
            if (btn.getAttribute('aria-expanded') === 'true') collapse(btn)
            else expand(btn)
            return
        }
        var all = e.target.closest('[data-tree-expand-all]')
        if (all) { expandAll(document.getElementById(all.dataset.treeExpandAll)); return }
        all = e.target.closest('[data-tree-collapse-all]')
        if (all) collapseAll(document.getElementById(all.dataset.treeCollapseAll))
    })

    window.Tree = { expand: expand, collapse: collapse, expandAll: expandAll, collapseAll: collapseAll }
})()
