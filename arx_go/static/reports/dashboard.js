// Loaded by templates/reports/dashboard.html only (#562).

// Reports dashboard lazy cards (#435): each [data-dashboard-card] placeholder's .card-body
// contents are swapped for its fragment once loaded. The card-header is never touched, so a
// failure still shows the card's title, and does not affect sibling cards.
document.addEventListener('DOMContentLoaded', function () {
    document.querySelectorAll('[data-dashboard-card]').forEach(function (card) {
        var name = card.dataset.dashboardCard
        var body = card.querySelector('.card-body')
        fetch('/api/reports/dashboard/' + name)
            .then(function (r) { if (!r.ok) throw new Error('HTTP ' + r.status); return r.text() })
            .then(function (html) { body.innerHTML = html })
            .catch(function () {
                body.innerHTML = '<div class="alert alert-danger mb-0" role="alert">Failed to load.</div>'
            })
    })
})
