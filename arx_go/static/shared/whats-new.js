// What's New banner: shown until the running version is dismissed.
(function() {
    var el = document.getElementById("whats-new-banner");
    var v = el ? el.dataset.whatsNew : "";
    if (v && localStorage.getItem("whats_new_seen") !== v) {
        el.classList.remove("d-none");
    }
})();
function dismissWhatsNew(v) {
    localStorage.setItem("whats_new_seen", v);
    var el = document.getElementById("whats-new-banner");
    if (el) el.classList.add("d-none");
}
document.addEventListener('click', function(e) {
    if (e.target.closest('[data-whats-new-dismiss]')) dismissWhatsNew(document.getElementById('whats-new-banner').dataset.whatsNew);
});
