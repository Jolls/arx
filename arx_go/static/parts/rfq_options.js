// Create RFQs options (#687): "Top up to reorder minimum" needs "Exclude items already in inventory".
(function () {
    function sync(form) {
        form.querySelector('[data-rfq-topup]').disabled = !form.querySelector('[data-rfq-exclude]').checked;
    }

    document.addEventListener('change', function (e) {
        if (e.target.matches('[data-rfq-exclude]')) sync(e.target.closest('[data-rfq-options]'));
    });

    // After Back the browser can restore the boxes without a change event.
    window.addEventListener('pageshow', function () {
        var form = document.querySelector('[data-rfq-options]');
        if (form) sync(form);
    });
})();
