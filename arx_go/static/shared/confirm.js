// A <form data-confirm="message"> asks before it submits.
document.addEventListener('submit', function (e) {
    var msg = e.target.dataset.confirm;
    if (msg && !e.defaultPrevented && !confirm(msg)) e.preventDefault();
});
