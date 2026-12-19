// Hover popout (#365). Moved out of shared/app.js; loaded by layout.html.

// Generic hover popout (#365). Put data-popout-url="<endpoint>" on any element; the
// endpoint returns an HTML fragment (a template in templates/shared/popouts.html),
// fetched on hover and cached per URL for 45 s (stock/PO status go stale). One shared position:fixed element on
// <body> (escapes table clipping), flipped above/below to fit. Stays open while the
// pointer is over the trigger or the popout so links inside are clickable; also opens
// on keyboard focus.
;(function () {
    var SHOW_DELAY = 250, HIDE_DELAY = 150, TTL_MS = 45000
    var pop, current, showTimer, hideTimer
    var cache = {}
    function ensurePop() {
        if (pop) return
        pop = document.createElement('div')
        pop.className = 'hover-popout hover-preview-box'
        pop.addEventListener('mouseenter', function () { clearTimeout(hideTimer) })
        pop.addEventListener('mouseleave', scheduleHide)
        document.body.appendChild(pop)
    }
    function place(el) {
        var r = el.getBoundingClientRect()
        var h = pop.offsetHeight
        var above = r.top > h + 16
        pop.style.top = (above ? Math.max(8, r.top - h - 6) : r.bottom + 6) + 'px'
        pop.style.left = Math.max(8, Math.min(r.left, window.innerWidth - pop.offsetWidth - 8)) + 'px'
    }
    function show(el) {
        ensurePop()
        current = el
        var url = el.dataset.popoutUrl
        function render(html) {
            if (current !== el) return
            pop.innerHTML = html
            pop.classList.add('show')
            place(el)
            // an image changes the popout's size once loaded; re-place so the above/below flip stays right
            var img = pop.querySelector('img')
            if (img && !img.complete) img.addEventListener('load', function () { if (current === el) place(el) })
        }
        if (cache[url] !== undefined && Date.now() - cache[url].at < TTL_MS) { render(cache[url].html); return }
        fetch(url)
            .then(function (r) { if (!r.ok) throw new Error('HTTP ' + r.status); return r.text() })
            .then(function (html) { cache[url] = { html: html, at: Date.now() }; render(html) })
            .catch(function (err) { console.error('Failed to load popout:', err) })
    }
    function hide() {
        current = null
        if (pop) pop.classList.remove('show')
    }
    function scheduleHide() {
        clearTimeout(showTimer)
        clearTimeout(hideTimer)
        hideTimer = setTimeout(hide, HIDE_DELAY)
    }
    function trigger(e) { return e.target.closest ? e.target.closest('[data-popout-url]') : null }
    document.addEventListener('mouseover', function (e) {
        var t = trigger(e)
        if (!t || (e.relatedTarget && t.contains(e.relatedTarget))) return
        clearTimeout(hideTimer)
        clearTimeout(showTimer)
        if (t === current) return
        showTimer = setTimeout(function () { show(t) }, SHOW_DELAY)
    })
    document.addEventListener('mouseout', function (e) {
        var t = trigger(e)
        if (!t || (e.relatedTarget && t.contains(e.relatedTarget))) return
        scheduleHide()
    })
    document.addEventListener('focusin', function (e) {
        var t = trigger(e)
        if (t) show(t)
    })
    document.addEventListener('focusout', function (e) {
        if (trigger(e)) scheduleHide()
    })
})()
