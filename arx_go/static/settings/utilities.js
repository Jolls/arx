// Utilities page (#677): each [data-utility] Run button loads that URL's results fragment into
// its card's [data-utility-results], leaving the other cards alone.
document.addEventListener('click', function (e) {
    var btn = e.target.closest('[data-utility]')
    if (!btn) return
    var results = btn.closest('.card').querySelector('[data-utility-results]')
    btn.disabled = true
    results.innerHTML = '<p class="text-muted small mt-3 mb-0">Running…</p>'
    fetch(btn.dataset.utility)
        .then(function (r) {
            // signed out: the request was redirected to the login page
            if (r.redirected) throw new Error('Your session has ended. Reload the page to sign in.')
            return r.text().then(function (body) {
                if (!r.ok) throw new Error(body)
                results.innerHTML = body
            })
        })
        .catch(function (err) {
            results.innerHTML = '<div class="alert alert-danger mt-3 mb-0" role="alert"></div>'
            results.firstChild.textContent = err.message
        })
        .finally(function () { btn.disabled = false })
})
