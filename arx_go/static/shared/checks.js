// Data checks (#704), on Reports → Data Quality and Settings → Utilities: a [data-check] card
// loads that URL's results fragment into its [data-check-results]. A card with a [data-check-run]
// button loads on click; the others load by themselves, at most 4 at a time, and show the number
// found in their [data-check-badge].
(function () {
    function load(card) {
        var results = card.querySelector('[data-check-results]')
        var badge = card.querySelector('[data-check-badge]')
        function show(text, colour) {
            if (!badge) return
            badge.textContent = text
            badge.className = 'badge ms-1 text-bg-' + colour
        }
        return fetch(card.dataset.check)
            .then(function (r) {
                // signed out: the request was redirected to the login page
                if (r.redirected) throw new Error('Your session has ended. Reload the page to sign in.')
                return r.text().then(function (body) {
                    if (!r.ok) throw new Error(body)
                    results.innerHTML = body
                    var count = results.querySelector('[data-check-count]').dataset.checkCount
                    show(count, count === '0' ? 'success' : 'warning')
                })
            })
            .catch(function (err) {
                results.innerHTML = '<div class="alert alert-danger mt-3 mb-0" role="alert"></div>'
                results.firstChild.textContent = err.message
                show('Error', 'danger')
            })
    }

    document.addEventListener('click', function (e) {
        var btn = e.target.closest('[data-check-run]')
        if (!btn) return
        var card = btn.closest('[data-check]')
        btn.disabled = true
        card.querySelector('[data-check-results]').innerHTML = '<p class="text-muted small mt-3 mb-0">Running…</p>'
        load(card).finally(function () { btn.disabled = false })
    })

    var queue = Array.from(document.querySelectorAll('[data-check]')).filter(function (card) {
        return !card.querySelector('[data-check-run]')
    })
    function next() {
        var card = queue.shift()
        if (card) load(card).then(next)
    }
    for (var i = 0; i < 4; i++) next()
})()
