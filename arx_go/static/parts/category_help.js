// Part form: shows the selected category's description under the Category dropdown.
(function () {
    function show(sel) {
        const help = document.getElementById(sel.dataset.categoryHelp);
        const opt = sel.options[sel.selectedIndex];
        const text = (opt && opt.dataset.description) || '';
        help.textContent = text;
        help.classList.toggle('d-none', !text);
    }
    document.addEventListener('change', e => {
        if (e.target.matches('[data-category-help]')) show(e.target);
    });
    // pageshow runs after the browser restores form values on Back.
    window.addEventListener('pageshow', () => document.querySelectorAll('[data-category-help]').forEach(show));
})();
