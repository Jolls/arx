// BOM editor (part_bom_edit.html): add/remove rows, paste-from-Excel import, cost buttons.
const bomRoot = document.querySelector('[data-bom-edit]');
let newRowIdx = Number(bomRoot.dataset.nextIndex);

function addNewRow() {
    const tpl = document.getElementById('new-row-tpl');
    const tbody = document.getElementById('bom-tbody');
    const clone = tpl.content.cloneNode(true);
    const idx = newRowIdx++;
    clone.querySelectorAll('[name]').forEach(el => { el.name = el.name.replace('IDX', idx); });
    const existingItems = [...tbody.querySelectorAll('[name$="[PLItem]"]')]
        .map(el => parseInt(el.value) || 0);
    const nextItem = existingItems.length ? Math.max(...existingItems) + 1 : 1;
    tbody.appendChild(clone);
    const row = tbody.lastElementChild;
    row.querySelector('[name$="[PLItem]"]').value = nextItem;
    row.querySelector('.bom-pn-input').focus();
}

function removeExistingRow(btn, plid) {
    const row = btn.closest('tr');
    const form = btn.closest('form');
    const hidden = document.createElement('input');
    hidden.type = 'hidden'; hidden.name = 'delete_pl[]'; hidden.value = plid;
    form.appendChild(hidden);
    row.classList.add('line-removed');
    btn.disabled = true;
}

function togglePasteBox() {
    const box = document.getElementById('bom-paste-box');
    box.style.display = box.style.display === 'none' ? '' : 'none';
}

function cancelBOMPaste() {
    document.getElementById('bom-paste-box').style.display = 'none';
    document.getElementById('bom-paste-textarea').value = '';
    document.getElementById('bom-paste-preview').innerHTML = '';
    document.getElementById('bom-paste-error').style.display = 'none';
}

function previewBOMPaste() {
    const errEl = document.getElementById('bom-paste-error');
    errEl.style.display = 'none';
    const text = document.getElementById('bom-paste-textarea').value;
    const csrfToken = document.querySelector('form input[name="csrf_token"]').value;
    fetch('/part/' + bomRoot.dataset.partId + '/bom/preview', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
        body: new URLSearchParams({ csrf_token: csrfToken, paste_text: text })
    })
        .then(r => {
            if (!r.ok) { throw new Error('Preview failed (' + r.status + ')'); }
            return r.text();
        })
        .then(html => { document.getElementById('bom-paste-preview').innerHTML = html; })
        .catch(err => { errEl.textContent = err.message; errEl.style.display = ''; });
}

function confirmBOMPasteImport() {
    const tbody = document.getElementById('bom-paste-preview-tbody');
    if (!tbody) return;
    const bomTbody = document.getElementById('bom-tbody');
    const existingItems = [...bomTbody.querySelectorAll('[name$="[PLItem]"]')]
        .map(el => parseInt(el.value) || 0);
    let nextItem = existingItems.length ? Math.max(...existingItems) + 1 : 1;

    tbody.querySelectorAll('tr').forEach(tr => {
        const status = tr.dataset.status;
        if (status === 'error' || status === 'noop') return;
        if (status === 'update') {
            const row = bomTbody.querySelector('tr[data-plid="' + tr.dataset.plid + '"]');
            if (row) { row.querySelector('[name$="[PLQty]"]').value = tr.dataset.qty; }
            return;
        }
        if (status === 'new') {
            const tpl = document.getElementById('new-row-tpl');
            const clone = tpl.content.cloneNode(true);
            const idx = newRowIdx++;
            clone.querySelectorAll('[name]').forEach(el => { el.name = el.name.replace('IDX', idx); });
            bomTbody.appendChild(clone);
            const row = bomTbody.lastElementChild;
            row.querySelector('[name$="[PLItem]"]').value = nextItem++;
            row.querySelector('[name$="[PLPartNumber]"]').value = tr.dataset.partNumber;
            row.querySelector('[name$="[PLPNID]"]').value = tr.dataset.pnid;
            row.querySelector('[name$="[PLQty]"]').value = tr.dataset.qty;
            const descInput = row.querySelector('.bom-desc-input');
            if (descInput) { descInput.value = tr.dataset.description || ''; }
        }
    });

    cancelBOMPaste();
    document.querySelector('form[action$="/bom"]').requestSubmit();
}

function showSpinner(form, label) {
    const btn = form.querySelector('button[type="submit"]');
    if (btn) {
        btn.disabled = true;
        btn.innerHTML = '<span class="spinner-border spinner-border-sm me-1" role="status"></span> ' + label;
    }
}

document.addEventListener('click', e => {
    if (e.target.closest('[data-bom-add-row]')) { addNewRow(); return; }
    const del = e.target.closest('[data-bom-delete]');
    if (del) { removeExistingRow(del, del.dataset.bomDelete); return; }
    const paste = e.target.closest('[data-bom-paste]');
    if (paste) {
        ({ toggle: togglePasteBox, preview: previewBOMPaste, cancel: cancelBOMPaste, confirm: confirmBOMPasteImport })[paste.dataset.bomPaste]();
    }
});

document.addEventListener('submit', e => {
    const label = e.target.dataset.bomSpinner;
    if (label && !e.defaultPrevented) showSpinner(e.target, label);
});

// After a row's part is picked (typeahead:select), fill the row and move on to Qty.
document.addEventListener('DOMContentLoaded', () => {
    document.getElementById('bom-tbody').addEventListener('typeahead:select', e => {
        const row = e.target.closest('tr'), p = e.detail.item;
        const pnInput = row.querySelector('.bom-pn-input');
        const descInput = row.querySelector('.bom-desc-input');
        const pnidInput = row.querySelector('[name$="[PLPNID]"]');
        if (pnInput) pnInput.value = p.part_number;
        if (descInput) descInput.value = p.description || '';
        if (pnidInput) pnidInput.value = p.pnid;
        row.querySelector('[name$="[PLQty]"]')?.focus();
    });
});
