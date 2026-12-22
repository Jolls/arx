// Bootstrap tooltips and popovers for the whole page, and the info buttons that open help popovers.
document.addEventListener('DOMContentLoaded', function() {
    document.querySelectorAll('[data-bs-toggle="tooltip"]').forEach(function(el) {
        new bootstrap.Tooltip(el);
    });
    document.querySelectorAll('[data-bs-toggle="popover"]').forEach(function(el) {
        new bootstrap.Popover(el);
    });
});
// A help button's click must not reach its sortable column header. The listener goes on the
// button itself: a delegated one would run too late to stop it. The buttons are all
// server-rendered, so binding once at load covers them.
document.querySelectorAll('[data-help-btn]').forEach(function(btn) {
    btn.addEventListener('click', function(e) { e.stopPropagation(); });
});
