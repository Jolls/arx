// Keyboard-reachable scrolling table boxes (#258). Moved out of shared/app.js; loaded by layout.html.

// #258: a table box that scrolls sideways must be reachable by keyboard
// (WCAG 2.1.1). Only boxes that actually scroll get a tab stop and a name, so
// tables that fit add no empty tab stops.
function markScrollingTables() {
    document.querySelectorAll('.table-responsive, .table-responsive-sm').forEach(box => {
        const scrolls = getComputedStyle(box).overflowX === 'auto' && box.scrollWidth > box.clientWidth;
        if (scrolls && !box.hasAttribute('tabindex')) {
            const heading = box.closest('.card')?.querySelector('.card-header');
            box.tabIndex = 0;
            box.setAttribute('role', 'region');
            box.setAttribute('aria-label', (heading ? heading.textContent.trim().replace(/\s+/g, ' ') + ' ' : '') + 'table, scrolls sideways');
            box.dataset.scrollRegion = '';
        } else if (!scrolls && 'scrollRegion' in box.dataset) {
            box.removeAttribute('tabindex');
            box.removeAttribute('role');
            box.removeAttribute('aria-label');
            delete box.dataset.scrollRegion;
        }
    });
}
// Re-checked whenever a box or its table changes size: window resize, a hidden
// settings tab being shown, rows loading, desktop column resize.
document.addEventListener('DOMContentLoaded', () => {
    const observer = new ResizeObserver(markScrollingTables);
    document.querySelectorAll('.table-responsive, .table-responsive-sm').forEach(box => {
        observer.observe(box);
        const table = box.querySelector('table');
        if (table) observer.observe(table);
    });
});
