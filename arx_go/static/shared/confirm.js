// A <form data-confirm="message"> asks before it submits. Loaded in <head> so no click can beat it.
document.addEventListener('submit', function (e) {
    var msg = e.target.dataset.confirm;
    if (msg && !e.defaultPrevented && !confirm(msg)) e.preventDefault();
});
