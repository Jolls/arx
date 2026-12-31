// Create RFQs preview (#667): a data-rfq-assign form moves parts with no preferred supplier into
// supplier sections and adds further suppliers to a section. Assigning a part raises its quantity to
// the supplier's Min Order Qty, unless the user edited it (#687). A section can go to an open RFQ: what is
// already on it counts towards the Min Order Qty (#686). A part that stock covers starts at 0 and isn't
// raised (#689). Nothing is ordered until the form is sent.
(function () {
    function formOf() { return document.querySelector('[data-rfq-assign]'); }

    function sync(form) {
        form.querySelectorAll('[data-rfq-added-section]').forEach(function (s) {
            if (!s.querySelector('tbody tr')) s.remove();
        });
        var pool = form.querySelector('[data-rfq-unassigned]');
        if (pool) {
            var rows = pool.querySelectorAll('[data-rfq-pick]').length;
            var ticked = pool.querySelectorAll('[data-rfq-pick]:checked').length;
            pool.classList.toggle('d-none', rows === 0);
            pool.querySelector('[data-rfq-assign-btn]').disabled = ticked === 0;
            pool.querySelector('[data-rfq-select-all]').checked = rows > 0 && ticked === rows;
        }
        var submit = form.querySelector('[data-rfq-submit]');
        var toOrder = Array.from(form.querySelectorAll('[data-rfq-section] tbody tr')).some(function (row) { return Number(row.querySelector('[name="qty"]').value) > 0; });
        if (submit) submit.disabled = !toOrder || !!form.querySelector('[data-rfq-pending]');
    }

    // move puts a row at the end of tbody, with the controls of a section's row or of an unassigned one.
    function move(row, tbody, assigned) {
        row.querySelector('[data-rfq-pick]').checked = false;
        row.querySelector('[data-rfq-pick-cell]').classList.toggle('d-none', assigned);
        row.querySelector('[data-rfq-undo]').classList.toggle('d-none', !assigned);
        tbody.appendChild(row);
        update(row);
    }

    var rfqs; // RFQ group -> part id -> quantities {low, high, new, by: {supplier id: quantity}}, read once

    // onRFQ is what the RFQ chosen for the row's section has of its part, if any; have is the quantity
    // the section's own supplier has, or would get copied to a new quote.
    function onRFQ(row) {
        var section = row.closest('[data-rfq-section]');
        if (!section) return undefined;
        if (!rfqs) rfqs = JSON.parse(document.getElementById('page-data').textContent).onRFQ;
        var rfq = rfqs[section.querySelector('[data-rfq-target]').value];
        var on = rfq && rfq[row.querySelector('[name="pid"]').value];
        if (!on) return undefined;
        var supplier = section.querySelector('[data-rfq-primary]').value;
        return {low: on.low, high: on.high, have: supplier in on.by ? on.by[supplier] : on.new};
    }

    // update shows what the chosen RFQ already has of the row's part, and works out an unedited
    // quantity: data-rfq-base, raised if it isn't 0 and the supplier's total would stay below its Min Order Qty.
    function update(row) {
        var qty = row.querySelector('[name="qty"]'), note = row.querySelector('[data-rfq-on]'), on = onRFQ(row);
        note.classList.toggle('d-none', !on);
        if (on) note.textContent = 'On RFQ: ' + (on.low === on.high ? on.low : on.low + ' to ' + on.high) + '. Stock may have been counted for both.';
        var raised = false;
        if (!qty.dataset.rfqEdited) {
            var missing = Math.round((Number(qty.dataset.rfqMin || 0) - (on ? on.have : 0)) * 100) / 100;
            raised = Number(qty.dataset.rfqBase) > 0 && missing > Number(qty.dataset.rfqBase);
            qty.value = raised ? missing : qty.dataset.rfqBase;
        }
        row.querySelector('[data-rfq-raised]').classList.toggle('d-none', !raised);
    }

    // applyMin looks up the supplier's Min Order Qty for a row. The row is pending, which holds back
    // Create RFQs, until the answer comes; row.rfqRequest tells a late answer from the current one.
    function applyMin(row, sid) {
        var request = row.rfqRequest = {};
        row.setAttribute('data-rfq-pending', '');
        var pid = row.querySelector('[name="pid"]').value;
        fetchJSON('/api/supplier-part?part_id=' + encodeURIComponent(pid) + '&supplier_id=' + encodeURIComponent(sid))
            .catch(function () { return {}; })
            .then(function (d) {
                if (row.rfqRequest !== request) return;
                row.removeAttribute('data-rfq-pending');
                row.querySelector('[name="qty"]').dataset.rfqMin = d.min_increment || '';
                update(row);
                sync(formOf());
            });
    }

    // dropMin undoes applyMin; move then recalculates the quantity.
    function dropMin(row) {
        row.rfqRequest = null;
        row.removeAttribute('data-rfq-pending');
        row.querySelector('[name="qty"]').dataset.rfqMin = '';
    }

    function newSection(form, sid, name) {
        var s = document.getElementById('rfq-section-tpl').content.firstElementChild.cloneNode(true);
        s.dataset.rfqSection = sid;
        s.setAttribute('data-rfq-added-section', '');
        s.querySelector('[data-rfq-section-name]').textContent = name;
        var primary = s.querySelector('[data-rfq-primary]');
        primary.name = 'sup_' + sid;
        primary.value = sid;
        s.querySelector('[data-rfq-target]').name = 'rfq_' + sid;
        form.querySelector('[data-rfq-sections]').appendChild(s);
        return s;
    }

    function assign(form) {
        var input = form.querySelector('[data-rfq-assign-supplier]');
        var id = document.getElementById(input.dataset.typeaheadId);
        var sid = id.value;
        if (!sid) { input.classList.add('is-invalid'); input.focus(); return; }
        var section = form.querySelector('[data-rfq-section="' + sid + '"]') || newSection(form, sid, input.value);
        form.querySelectorAll('[data-rfq-unassigned] [data-rfq-pick]:checked').forEach(function (box) {
            var row = box.closest('tr');
            move(row, section.querySelector('tbody'), true);
            applyMin(row, sid);
        });
        input.value = '';
        id.value = '';
    }

    function addSupplier(section, supplier) {
        var name = 'sup_' + section.dataset.rfqSection;
        var sid = String(supplier.id);
        if (Array.from(section.querySelectorAll('[name="' + name + '"]')).some(function (i) { return i.value === sid; })) return;
        var chip = document.getElementById('rfq-supplier-tpl').content.firstElementChild.cloneNode(true);
        chip.querySelector('[data-rfq-extra-name]').textContent = supplier.name;
        var hidden = chip.querySelector('input');
        hidden.name = name;
        hidden.value = sid;
        section.querySelector('[data-rfq-extras]').appendChild(chip);
    }

    document.addEventListener('typeahead:select', function (e) {
        var input = e.target.closest('[data-rfq-add-supplier]');
        if (!input) return;
        addSupplier(input.closest('[data-rfq-section]'), e.detail.item);
        input.value = '';
    });

    // Buttons only: syncing on a checkbox click would reset select-all before its change event.
    // The form is looked up from the document because remove_row.js has already detached the row.
    document.addEventListener('click', function (e) {
        var form = formOf();
        if (!form || !e.target.closest('button')) return;
        if (e.target.closest('[data-rfq-assign-btn]')) assign(form);
        var undo = e.target.closest('[data-rfq-undo]');
        if (undo) {
            dropMin(undo.closest('tr'));
            move(undo.closest('tr'), form.querySelector('[data-rfq-unassigned-rows]'), false);
        }
        var drop = e.target.closest('[data-rfq-remove-supplier]');
        if (drop) drop.closest('[data-rfq-extra]').remove();
        sync(form);
    });

    document.addEventListener('change', function (e) {
        var form = e.target.closest('[data-rfq-assign]');
        if (!form) return;
        if (e.target.matches('[data-rfq-target]')) e.target.closest('[data-rfq-section]').querySelectorAll('tbody tr').forEach(update);
        if (e.target.matches('[data-rfq-select-all]')) {
            form.querySelectorAll('[data-rfq-unassigned] [data-rfq-pick]').forEach(function (b) { b.checked = e.target.checked; });
        }
        sync(form);
    });

    document.addEventListener('input', function (e) {
        if (!e.target.matches('[data-rfq-assign] [name="qty"]')) return;
        e.target.dataset.rfqEdited = '1';
        e.target.closest('tr').querySelector('[data-rfq-raised]').classList.add('d-none');
        sync(formOf());
    });

    // Enter in a supplier box picks from its list; it must not create the RFQs.
    document.addEventListener('keydown', function (e) {
        if (e.key === 'Enter' && e.target.matches('[data-rfq-assign] input[data-typeahead]')) e.preventDefault();
    });

    // Each line's section is where its row is now. Set here, not when the row moves: after Back the
    // browser can restore an old field value while the row is back in its original place.
    document.addEventListener('submit', function (e) {
        if (!e.target.matches('[data-rfq-assign]')) return;
        e.target.querySelectorAll('[name="sec"]').forEach(function (sec) {
            var section = sec.closest('[data-rfq-section]');
            sec.value = section ? section.dataset.rfqSection : '';
        });
    });

    // Going back, the browser can restore an RFQ choice without a change event, and into a reloaded page
    // also a typed quantity, without the mark that keeps it.
    window.addEventListener('pageshow', function (e) {
        var form = formOf();
        if (!form) return;
        form.querySelectorAll('[data-rfq-section] tbody tr').forEach(function (row) {
            var qty = row.querySelector('[name="qty"]');
            if (!e.persisted && qty.value !== qty.defaultValue) qty.dataset.rfqEdited = '1';
            update(row);
        });
        sync(form);
    });
})();
