// Build Cost "Copy" button: the table as TSV. copyTableTSV is in static/table-sort.js.
document.addEventListener('DOMContentLoaded', function() {
    if (!document.querySelector('[data-build-cost-copy]')) return;
    copyTableTSV('build-cost-table', 'copy-build-cost',
        ['Part Number', 'Description', 'Qty Needed', 'Tier (pack)', 'Unit Price', 'Ext Cost', 'Source'],
        function(tr, cells, i) {
            if (i === 6) return cells[6].getAttribute('data-source') === 'price' ? 'Price' : 'Missing';
            return cells[i].textContent.trim();
        });
});
