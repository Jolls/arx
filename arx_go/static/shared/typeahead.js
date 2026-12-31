// Shared search-as-you-type dropdown (#516). Any <input data-typeahead="supplier|part|local">
// binds itself, including inputs added after load (BOM/PO add row).
//   data-typeahead-id="<id>"           hidden id field: filled on select, cleared on input; the input is
//                                      marked is-invalid on blur when it has text but no id
//   data-typeahead-by="pn|desc"        part search field (default pn)
//   data-typeahead-supplier-only       limit the supplier search to suppliers
//   data-typeahead-clear-field="NAME"  clear the row's [name$="[NAME]"] on input
// On select the input fires a bubbling 'typeahead:select' event with detail.item (the search result,
// or the local string); pages hook their own follow-ups to it. Local lists come from Typeahead.setItems.
(function () {
    const kinds = {
        supplier: {
            minChars: 2, minWidth: 280, label: 'Supplier',
            url: (q, el) => '/api/suppliers/search?q=' + encodeURIComponent(q) +
                ('typeaheadSupplierOnly' in el.dataset ? '&supplier_only=1' : ''),
            row: s => '<strong>' + escHtml(s.name) + '</strong>' + (s.city ? ' &mdash; ' + escHtml(s.city) : ''),
            fill: (el, s, idEl) => { el.value = s.name; if (idEl) idEl.value = s.id; },
        },
        part: {
            minChars: 2, minWidth: 320, label: 'Part',
            url: (q, el) => '/api/parts/search?q=' + encodeURIComponent(q) + '&by=' + (el.dataset.typeaheadBy || 'pn'),
            row: p => '<strong>' + escHtml(p.part_number) + '</strong>' +
                (p.category ? ' <span class="badge text-bg-secondary">' + escHtml(p.category) + '</span>' : '') +
                (p.description ? ' <span class="search-dropdown-desc">' + escHtml(p.description) + '</span>' : ''),
            fill: () => {},
        },
        local: {
            minChars: 0, minWidth: 0, openOnFocus: true,
            row: s => escHtml(s),
            fill: (el, s) => { el.value = s; },
        },
    };
    const localItems = new WeakMap();
    const closers = new WeakMap();
    const bound = new WeakSet();

    function bind(el) {
        const kind = kinds[el.dataset.typeahead];
        if (!kind || bound.has(el)) return;
        bound.add(el);
        const idEl = el.dataset.typeaheadId ? document.getElementById(el.dataset.typeaheadId) : null;
        let dd = null, activeIdx = -1, timer = null, results = [];

        el.addEventListener('input', () => {
            clearTimeout(timer);
            if (idEl) { idEl.value = ''; el.classList.remove('is-invalid'); }
            const clear = el.dataset.typeaheadClearField;
            if (clear) {
                const f = el.closest('tr')?.querySelector('[name$="[' + clear + ']"]');
                if (f) f.value = '';
            }
            search(el.value.trim());
        });
        if (kind.openOnFocus) el.addEventListener('focus', () => search(''));
        el.addEventListener('keydown', e => {
            if (!dd) return;
            if (e.key === 'ArrowDown') { e.preventDefault(); activeIdx = Math.min(activeIdx + 1, results.length - 1); renderActive(); }
            else if (e.key === 'ArrowUp') { e.preventDefault(); activeIdx = Math.max(activeIdx - 1, 0); renderActive(); }
            else if (e.key === 'Enter' && activeIdx >= 0) { e.preventDefault(); select(results[activeIdx]); }
            else if (e.key === 'Escape') close();
        });
        el.addEventListener('blur', () => setTimeout(() => {
            close();
            if (idEl) el.classList.toggle('is-invalid', el.value.trim() !== '' && idEl.value === '');
        }, 200));

        function search(q) {
            if (q.length < kind.minChars) { close(); return; }
            if (!kind.url) {
                const lq = q.toLowerCase();
                show((localItems.get(el) || []).filter(s => s.toLowerCase().indexOf(lq) >= 0));
                return;
            }
            timer = setTimeout(() => {
                fetchJSON(kind.url(q, el)).then(show)
                    .catch(err => { console.error(kind.label + ' search failed:', err.message); show([]); });
            }, 280);
        }
        function show(items) {
            close();
            if (!items.length) return;
            results = items; activeIdx = -1;
            dd = document.createElement('div');
            dd.className = 'search-dropdown';
            const rect = el.getBoundingClientRect();
            dd.style.top   = (rect.bottom + 2) + 'px';
            dd.style.left  = rect.left + 'px';
            dd.style.width = Math.max(rect.width, kind.minWidth) + 'px';
            document.body.appendChild(dd);
            items.forEach(item => {
                const row = document.createElement('div');
                row.className = 'search-dropdown-item';
                row.innerHTML = kind.row(item);
                row.addEventListener('mousedown', e => { e.preventDefault(); select(item); });
                dd.appendChild(row);
            });
        }
        function renderActive() {
            if (dd) Array.from(dd.children).forEach((r, i) => r.classList.toggle('active', i === activeIdx));
        }
        function select(item) {
            kind.fill(el, item, idEl);
            if (idEl) el.classList.remove('is-invalid');
            close();
            el.dispatchEvent(new CustomEvent('typeahead:select', { bubbles: true, detail: { item } }));
        }
        function close() { dd?.remove(); dd = null; results = []; activeIdx = -1; }
        closers.set(el, close);
    }

    // setItems gives a local-kind input its list; safe to call before the input is bound.
    function setItems(el, items) {
        localItems.set(el, items);
        closers.get(el)?.();
    }

    function bindAll(root) {
        if (root.matches?.('input[data-typeahead]')) bind(root);
        root.querySelectorAll?.('input[data-typeahead]').forEach(bind);
    }
    function init() {
        bindAll(document);
        new MutationObserver(muts => muts.forEach(m => m.addedNodes.forEach(n => { if (n.nodeType === 1) bindAll(n); })))
            .observe(document.body, { childList: true, subtree: true });
    }
    if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init); else init();

    window.Typeahead = { bind, setItems };
})();
