// Vendor edit: a <select data-default-contact> shows the chosen contact's details in #contact-details.
(function () {
    function update(sel) {
        var panel = document.getElementById('contact-details');
        var opt = sel.options[sel.selectedIndex];
        if (!opt || !opt.value) { panel.style.display = 'none'; return; }
        panel.style.display = '';
        document.getElementById('cd-phone').textContent = opt.dataset.phone || '—';
        document.getElementById('cd-email').textContent = opt.dataset.email || '—';
        document.getElementById('cd-city').textContent  = opt.dataset.city  || '—';
    }
    document.addEventListener('DOMContentLoaded', function () {
        var sel = document.querySelector('[data-default-contact]');
        if (sel) update(sel);
    });
    document.addEventListener('change', function (e) {
        var sel = e.target.closest('[data-default-contact]');
        if (sel) update(sel);
    });
}());
