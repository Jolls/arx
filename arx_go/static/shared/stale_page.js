// Blocks a page that was loaded before the user signed in as someone else or to another database (#648). Its
// ids belong to the old one, but the browser would send the new session with it. The server stamps each page
// (body data-session) and keeps the current stamp in the arx-page cookie; see pageSession in auth.go.
(function () {
    var mine = document.body.dataset.session;
    if (!mine) { return; }

    function isStale() { return !document.cookie.split('; ').includes('arx-page=' + mine); }

    function block() {
        var box = document.getElementById('stale-page');
        if (!box) {
            box = document.createElement('dialog');
            box.id = 'stale-page';
            box.innerHTML = '<p>You have signed in as someone else or to another database since this page was opened. ' +
                'Reload it before changing anything.</p><button type="button" class="btn btn-primary">Reload</button>';
            box.querySelector('button').addEventListener('click', function () { location.reload(); });
            document.body.appendChild(box);
        }
        if (!box.open) { box.showModal(); }
    }

    function check() { if (isStale()) { block(); } }
    window.addEventListener('focus', check);
    window.addEventListener('pageshow', check);
    document.addEventListener('visibilitychange', check);
    // Capture phase on window: runs before the page's own handlers.
    ['submit', 'click', 'change', 'drop', 'paste'].forEach(function (type) {
        window.addEventListener(type, function (e) {
            if (e.target.closest && e.target.closest('#stale-page') || !isStale()) { return; }
            e.preventDefault();
            e.stopImmediatePropagation();
            block();
        }, true);
    });
})();
