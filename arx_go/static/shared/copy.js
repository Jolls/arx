// Shared copy-to-clipboard (#517). A <button data-copy="text"> copies its value on click; with
// data-copy-target="<id>" (and an empty data-copy) it copies that element's text instead. One
// delegated listener, so buttons added after load (popouts) work too.
// Copy.copyText(text, btn) is the only clipboard write: it resolves true/false and, given a button,
// shows "Copied!"/"Copy failed" (a check/X icon on an icon-only button) for 2 s.
(function () {
    function feedback(btn, ok) {
        if (btn._copyTimer) clearTimeout(btn._copyTimer);
        else btn._copyOrig = btn.innerHTML;
        const iconOnly = btn.textContent.trim() === '';
        btn.innerHTML = ok ? '<i class="bi bi-check-lg"></i>' + (iconOnly ? '' : ' Copied!')
            : iconOnly ? '<i class="bi bi-x-lg"></i>' : 'Copy failed';
        btn._copyTimer = setTimeout(() => { btn.innerHTML = btn._copyOrig; btn._copyTimer = null; }, 2000);
    }

    function copyText(text, btn) {
        const write = navigator.clipboard ? navigator.clipboard.writeText(text) : Promise.reject(new Error('no clipboard'));
        return write.then(() => true, () => false).then(ok => { if (btn) feedback(btn, ok); return ok; });
    }

    document.addEventListener('click', e => {
        const btn = e.target.closest?.('[data-copy]');
        if (!btn) return;
        const target = btn.dataset.copyTarget;
        copyText(target ? document.getElementById(target).textContent : btn.dataset.copy, btn);
    });

    window.Copy = { copyText };
})();
