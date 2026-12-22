// A data-remove-row button drops its table row, including rows added after load.
document.addEventListener('click', function (e) {
    var btn = e.target.closest('[data-remove-row]');
    if (btn) btn.closest('tr').remove();
});
