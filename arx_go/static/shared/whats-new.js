// "What's new" banner: [data-whats-new="<version>"] shows until it is dismissed or the release
// notes page ([data-whats-new-page]) is opened, once per version and browser.
(function () {
    const banner = document.querySelector('[data-whats-new]');
    if (!banner) return;
    const version = banner.dataset.whatsNew;
    function markSeen() {
        localStorage.setItem('whats_new_seen', version);
        banner.classList.add('d-none');
    }
    banner.querySelector('.btn-close').addEventListener('click', markSeen);
    if (document.querySelector('[data-whats-new-page]')) markSeen();
    else if (localStorage.getItem('whats_new_seen') !== version) banner.classList.remove('d-none');
})();
