// PO/RFQ form (po_edit.html): line items, running total, contact fill, unsaved-changes warning.
const poForm = document.querySelector('[data-po-edit]');
let newLineIdx = Number(poForm.dataset.nextIndex);
let formDirty = false;

function nextItemNumber() {
    let max = 0;
    document.querySelectorAll('#line-items-tbody tr:not(.line-removed) [name$="[POLItem]"]').forEach(el => {
        const v = parseInt(el.value, 10);
        if (!isNaN(v) && v > max) max = v;
    });
    return max + 1;
}

function addNewLine() {
    const tpl = document.getElementById('new-line-tpl');
    const tbody = document.getElementById('line-items-tbody');
    const clone = tpl.content.cloneNode(true);
    const idx = newLineIdx++;
    clone.querySelectorAll('[name]').forEach(el => { el.name = el.name.replace('IDX', idx); });
    const itemInput = clone.querySelector('[name$="[POLItem]"]');
    if (itemInput) itemInput.value = nextItemNumber();
    tbody.appendChild(clone);
    formDirty = true;
    const row = tbody.lastElementChild;
    row.querySelector('[name$="[POLPNPartNumber]"]')?.focus();
    recalcTotal();
}

function recalcTotal() {
    let lineSum = 0;
    document.querySelectorAll('#line-items-tbody tr:not(.line-removed)').forEach(row => {
        const qty  = parseFloat(row.querySelector('[name$="[POLQty]"]')?.value)  || 0;
        const cost = parseFloat(row.querySelector('[name$="[POLCost]"]')?.value) || 0;
        lineSum += qty * cost;
    });
    const tax      = parseFloat(document.getElementById('tax1')?.value)         || 0;
    const shipping = parseFloat(document.getElementById('shipping_cost')?.value) || 0;
    const misc     = parseFloat(document.getElementById('misc_cost')?.value)     || 0;
    document.getElementById('total-cost-display').textContent = '$' + (lineSum + tax + shipping + misc).toFixed(2);
}

['tax1','shipping_cost','misc_cost'].forEach(id => document.getElementById(id)?.addEventListener('input', recalcTotal));
document.getElementById('line-items-tbody').addEventListener('input', e => {
    if (e.target.name?.includes('[POLQty]') || e.target.name?.includes('[POLCost]')) recalcTotal();
    if (e.target.name?.includes('[POLPNPartNumber]') || e.target.name?.includes('[POLPNID]')) setBuyNote(e.target.closest('tr'), '');
});
recalcTotal();

poForm.addEventListener('input', () => { formDirty = true; });
poForm.addEventListener('change', () => { formDirty = true; });

window.addEventListener('beforeunload', (e) => {
    if (!formDirty) return;
    e.preventDefault();
    e.returnValue = '';
});

function removeExistingLine(btn, polid) {
    formDirty = true;
    const row = btn.closest('tr');
    const form = btn.closest('form');
    const hidden = document.createElement('input');
    hidden.type = 'hidden'; hidden.name = 'delete_pol[]'; hidden.value = polid;
    form.appendChild(hidden);
    row.classList.add('line-removed');
    btn.disabled = true;
    recalcTotal();
}

function fillContactFields(select, prefix) {
    const opt = select.options[select.selectedIndex];
    const idEl = document.getElementById(prefix + '_contact_id');
    if (!opt?.value) { if (idEl) idEl.value = ''; return; }
    if (idEl) idEl.value = opt.dataset.cnid || '';
    const map = prefix === 'supplier'
        ? {address:'supplier_address', city:'supplier_city', state:'supplier_state',
           zipcode:'supplier_zipcode', country:'supplier_country',
           phone:'supplier_phone_number', fax:'supplier_fax_number', email:'supplier_email'}
        : {address:'receiver_address', city:'receiver_city', state:'receiver_state',
           zipcode:'receiver_zipcode', country:'receiver_country',
           phone:'receiver_phone', fax:'receiver_fax', email:'receiver_email'};
    Object.keys(map).forEach(key => {
        const el = document.getElementById(map[key]);
        if (el && opt.dataset[key] !== undefined) el.value = opt.dataset[key];
    });
}

// After a supplier/receiver is picked (typeahead:select), reload its contact dropdown.
function refreshContacts(supplierId, sel) {
    const idEl = document.getElementById(sel.id + '_id');
    if (idEl) idEl.value = '';
    fetchJSON('/api/suppliers/' + supplierId + '/contacts').then(contacts => {
        sel.innerHTML = '<option value="">-- Select --</option>';
        contacts.forEach(c => {
            const opt = document.createElement('option');
            opt.value = c.name; opt.textContent = c.name;
            Object.assign(opt.dataset, {cnid:c.id, address:c.address, city:c.city, state:c.state,
                zipcode:c.zipcode, country:c.country, phone:c.phone, fax:c.fax, email:c.email});
            sel.appendChild(opt);
        });
        if (contacts.length === 1) {
            sel.value = contacts[0].name;
            fillContactFields(sel, sel.id.replace('_contact', ''));
        }
    }).catch(err => {
        sel.innerHTML = '<option value="">-- Select --</option>';
        console.error('Supplier contacts failed:', err.message);
    });
}

// The warning on a line whose part isn't normally bought (#691); '' hides it.
function setBuyNote(row, text) {
    const note = row.querySelector('[data-po-buy-note]');
    note.textContent = text;
    note.classList.toggle('d-none', !text);
}

// After a line's part is picked (typeahead:select), fill the line and its supplier-part defaults.
// Typing in the part number clears POLPNID (data-typeahead-clear-field); typing in the description does not (#543).
function onPartSelected(row, p) {
    const pnInput     = row.querySelector('[name$="[POLPNPartNumber]"]');
    const revInput    = row.querySelector('[name$="[POLRev]"]');
    const descInput   = row.querySelector('[name$="[POLDesc]"]');
    const idInput     = row.querySelector('[name$="[POLPNID]"]');
    const vendorInput = row.querySelector('[name$="[VendorPN]"]');
    const qtyInput    = row.querySelector('[name$="[POLQty]"]');
    const costInput   = row.querySelector('[name$="[POLCost]"]');
    if (pnInput)   pnInput.value   = p.part_number;
    if (descInput) descInput.value = p.description || '';
    if (revInput  && !revInput.value)  revInput.value  = p.revision || '';
    if (idInput) idInput.value = p.pnid;
    setBuyNote(row, p.buy_note);
    const suppID = document.getElementById('supplier_id')?.value;
    if (vendorInput && suppID) {
        fetch('/api/supplier-part?part_id=' + encodeURIComponent(p.pnid) + '&supplier_id=' + encodeURIComponent(suppID))
            .then(r => r.json())
            .then(d => {
                vendorInput.value = d.supplier_pn || '';
                if (qtyInput  && !qtyInput.value  && d.min_increment) qtyInput.value  = d.min_increment;
                if (costInput && !costInput.value && d.price_ea)      costInput.value = d.price_ea;
                recalcTotal();
            });
    }
    row.querySelector('[name$="[POLQty]"]')?.focus();
}

document.addEventListener('click', e => {
    if (e.target.closest('[data-po-add-line]')) { addNewLine(); return; }
    const remove = e.target.closest('[data-po-remove-line]');
    if (!remove) return;
    if (remove.dataset.poRemoveLine) { removeExistingLine(remove, remove.dataset.poRemoveLine); return; }
    remove.closest('tr').remove();
    formDirty = true;
});

document.addEventListener('change', e => {
    const contact = e.target.closest('[data-po-contact]');
    if (contact) fillContactFields(contact, contact.dataset.poContact);
});

document.addEventListener('DOMContentLoaded', () => {
    ['supplier', 'receiver'].forEach(prefix => {
        document.getElementById(prefix + '_name').addEventListener('typeahead:select', e =>
            refreshContacts(e.detail.item.id, document.getElementById(prefix + '_contact')));
    });
    document.getElementById('line-items-tbody').addEventListener('typeahead:select', e =>
        onPartSelected(e.target.closest('tr'), e.detail.item));

    poForm.addEventListener('submit', function(e) {
        const checks = [
            { nameEl: document.getElementById('supplier_name'), idEl: document.getElementById('supplier_id'), label: 'Supplier' },
        ];
        if ('requireReceiver' in poForm.dataset) {
            checks.push({ nameEl: document.getElementById('receiver_name'), idEl: document.getElementById('receiver_id'), label: 'Receiver' });
        }
        // Fail if ID is missing (empty = not selected) OR text present without a valid ID
        const invalid = checks.filter(c => !c.idEl.value);
        if (!invalid.length) { formDirty = false; return; }
        e.preventDefault();
        invalid.forEach(c => c.nameEl.classList.add('is-invalid'));
        let banner = document.getElementById('typeahead-error-banner');
        if (!banner) {
            banner = document.createElement('div');
            banner.id = 'typeahead-error-banner';
            banner.className = 'alert alert-danger';
            this.insertBefore(banner, this.firstChild);
        }
        banner.textContent = invalid.map(c => c.label).join(' and ') + ': please select from the dropdown — free text is not accepted.';
        banner.scrollIntoView({ behavior: 'smooth', block: 'center' });
    });
});
