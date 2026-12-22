// DigiKey import on the Add and Edit Supplier Link forms (part_sourcing.html).
document.addEventListener('DOMContentLoaded', () => {
    // ── DigiKey import (issue #27) ───────────────────────────────────────
    // Fetch is read-only: it only fills the form. Nothing is written to the
    // database until the user reviews the fields and clicks Add/Save.
    // Shared between the Add Supplier and Edit Supplier Link forms, whose
    // DigiKey elements differ only by "digikey-" vs "edit-digikey-" prefix
    // (only one of the two forms is ever rendered at a time).
    function setupDigiKeyFetch(fieldPrefix, prefix, saveButtonLabel) {
        const fetchBtn = document.getElementById(prefix + 'fetch-btn');
        if (!fetchBtn) return;
        const statusRow = document.getElementById(prefix + 'status-row');
        const statusEl = document.getElementById(prefix + 'status');
        const resultsEl = document.getElementById(prefix + 'results');
        const pnInput = document.getElementById(fieldPrefix + 'supplier_pn');
        const descInput = document.getElementById(fieldPrefix + 'supplier_desc');
        const leadTimeInput = document.getElementById(fieldPrefix + 'lead_time');
        const minIncrementInput = document.getElementById(fieldPrefix + 'min_increment');

        // Generating a thumbnail needs the photo itself imported, so the two
        // checkboxes travel together (#62).
        const importPhotoCheckbox = document.getElementById(prefix + 'import-photo');
        const generateThumbCheckbox = document.getElementById(prefix + 'generate-thumbnail');
        if (importPhotoCheckbox && generateThumbCheckbox) {
            importPhotoCheckbox.addEventListener('change', () => {
                generateThumbCheckbox.disabled = !importPhotoCheckbox.checked;
            });
        }

        function setStatus(msg, isError) {
            statusRow.hidden = !msg;
            statusEl.textContent = msg || '';
            statusEl.className = isError ? 'text-danger' : 'text-muted';
        }

        // Shows/hides an import row and fills its hidden URL field + link
        // preview. Used for datasheet and photo, which are identical apart
        // from element-id suffix.
        function wireImportLink(suffix, url) {
            const row = document.getElementById(prefix + suffix + '-row');
            row.hidden = !url;
            if (!url) return;
            document.getElementById(prefix + suffix + '-url').value = url;
            const link = document.getElementById(prefix + suffix + '-link');
            link.href = url;
            link.textContent = url;
        }

        fetchBtn.addEventListener('click', async () => {
            const pn = pnInput.value.trim();
            if (!pn) {
                setStatus('Enter a DigiKey part number first.', true);
                return;
            }
            fetchBtn.disabled = true;
            setStatus('Fetching…', false);
            resultsEl.hidden = true;
            try {
                const resp = await fetch('/api/digikey/lookup?pn=' + encodeURIComponent(pn));
                const data = await resp.json();
                if (!resp.ok) {
                    setStatus(data.error || 'Lookup failed.', true);
                    return;
                }

                if (data.supplier_desc) descInput.value = data.supplier_desc;
                if (data.lead_time) leadTimeInput.value = data.lead_time;
                if (data.min_increment) minIncrementInput.value = data.min_increment;

                const pricesRow = document.getElementById(prefix + 'prices-row');
                if (data.prices && data.prices.length) {
                    pricesRow.hidden = false;
                    document.getElementById(prefix + 'prices-json').value = JSON.stringify(data.prices);
                    document.getElementById(prefix + 'prices-list').textContent =
                        data.prices.map(p => p.break_quantity + '+: $' + p.unit_price.toFixed(4)).join('   ');
                } else {
                    pricesRow.hidden = true;
                }

                wireImportLink('datasheet', data.datasheet_url);
                wireImportLink('photo', data.photo_url);

                const mfgRow = document.getElementById(prefix + 'mfg-row');
                const mfgChoice = document.getElementById(prefix + 'mfg-choice');
                if (data.mfg_part_number) {
                    mfgRow.hidden = false;
                    document.getElementById(prefix + 'mfg-name').value = data.mfg_name || '';
                    document.getElementById(prefix + 'mfg-part-number').value = data.mfg_part_number;
                    // Match against the manufacturer options already rendered into this
                    // <select> (case-insensitive) instead of a separate server round trip.
                    // Default to Skip unless there's an exact match — creating a new
                    // manufacturer is something the user opts into, never a silent default.
                    const nameLower = (data.mfg_name || '').toLowerCase();
                    const match = nameLower && Array.from(mfgChoice.options).find(
                        o => o.value !== 'skip' && o.value !== 'create' && o.text.toLowerCase() === nameLower);
                    mfgChoice.value = match ? match.value : 'skip';
                } else {
                    mfgRow.hidden = true;
                    mfgChoice.value = 'skip';
                }

                resultsEl.hidden = false;
                setStatus('Fetched. Review the fields below, then ' + saveButtonLabel + '.', false);
            } catch (e) {
                setStatus('Lookup failed: ' + e.message, true);
            } finally {
                fetchBtn.disabled = false;
            }
        });
    }
    setupDigiKeyFetch('add_', 'digikey-', 'Add Supplier');
    setupDigiKeyFetch('edit_', 'edit-digikey-', 'Save Changes');
});
