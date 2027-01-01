// Warns, without blocking, when the chosen supplier already has a link on the part (#705). A
// data-supplier-link-warning supplier typeahead names the alert to show, and data-link-id is the
// link being edited. The part's links are in #page-data.
(function () {
    const pageData = document.getElementById('page-data');
    if (!pageData) return;
    const links = (JSON.parse(pageData.textContent).supplierLinks || []).sort((a, b) => a.id - b.id);

    function update(input) {
        const warning = document.getElementById(input.dataset.supplierLinkWarning);
        const supplierId = Number(document.getElementById(input.dataset.typeaheadId).value);
        const link = links.find(l => l.supplierId === supplierId && l.id !== Number(input.dataset.linkId));
        warning.hidden = !link;
        warning.textContent = link
            ? 'This part already has a link to this supplier (' + (link.supplierPn || 'no part number') +
              '). Arx uses the link that was added first.'
            : '';
    }
    // typeahead.js clears the supplier id as the user types, before the event reaches document.
    ['input', 'typeahead:select'].forEach(type => document.addEventListener(type, e => {
        if (e.target.matches('[data-supplier-link-warning]')) update(e.target);
    }));
    document.querySelectorAll('[data-supplier-link-warning]').forEach(update);
})();
