// Build tab: live "Required" = qty per assembly × build qty, with shortage highlight.
document.addEventListener('DOMContentLoaded', function () {
    var qtyInput = document.getElementById('build-qty');
    var rows = document.querySelectorAll('#build-components tbody tr');
    if (!qtyInput || !rows.length) return;
    function recompute() {
        var buildQty = parseFloat(qtyInput.value);
        rows.forEach(function (tr) {
            var per = parseFloat(tr.getAttribute('data-qty-per')) || 0;
            var onHand = parseFloat(tr.getAttribute('data-on-hand')) || 0;
            var reqCell = tr.querySelector('.build-required');
            var onHandCell = tr.querySelector('.build-onhand');
            if (isNaN(buildQty) || buildQty <= 0) {
                reqCell.textContent = '—';
                onHandCell.classList.remove('text-danger', 'fw-bold');
                return;
            }
            var required = per * buildQty;
            reqCell.textContent = required.toFixed(2);
            if (required > onHand) {
                onHandCell.classList.add('text-danger', 'fw-bold');
            } else {
                onHandCell.classList.remove('text-danger', 'fw-bold');
            }
        });
    }
    qtyInput.addEventListener('input', recompute);
});
