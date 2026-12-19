// Settings page (#517): tab switcher, Connection, Part Categories, Named Queries editor,
// Users and My Preferences behaviour. Controls opt in with data-settings="<action>";
// one delegated click/change/submit listener each, so rows cloned from a <template> work.
// Loads before shared/app.js: escHtml/fetchJSON are only called from event handlers.
(function () {
    // ── Tabs: show the panel named by the #hash (or the first tab) ─────────────
    var panels = document.querySelectorAll('.settings-tab-panel');
    var tabs   = document.querySelectorAll('.detail-tabs [data-tab]');

    function showTab(name) {
        panels.forEach(function (p) {
            p.classList.toggle('d-none', p.id !== 'tab-' + name);
        });
        tabs.forEach(function (t) {
            t.classList.toggle('active', t.dataset.tab === name);
        });
        history.replaceState(null, '', '#' + name);
    }

    tabs.forEach(function (t) {
        t.addEventListener('click', function (e) {
            e.preventDefault();
            showTab(t.dataset.tab);
        });
    });

    var validTabs = Array.from(tabs).map(function (t) { return t.dataset.tab; });
    var initial   = (location.hash || '').replace('#', '');
    showTab(validTabs.indexOf(initial) >= 0 ? initial : validTabs[0]);

    // ── Connection ─────────────────────────────────────────────────────────────
    function confirmTestModeToggle(cb) {
        var msg = cb.checked
            ? "Switching TO test mode will reconnect to the test database.\n\nYou will be signed out and must log in again against that database.\n\nClose all other open tabs before saving to prevent data corruption.\n\nProceed?"
            : "Switching OUT of test mode will reconnect to the production database.\n\nYou will be signed out and must log in again against that database.\n\nClose all other open tabs before saving to prevent data corruption.\n\nProceed?";
        if (!confirm(msg)) cb.checked = !cb.checked;
    }

    function browseFolder(btn) {
        btn.disabled = true;
        btn.textContent = 'Browsing…';
        fetch('/api/browse-folder')
            .then(function (r) { return r.json(); })
            .then(function (data) {
                if (data.path) { document.getElementById(btn.dataset.target).value = data.path; }
            })
            .finally(function () {
                btn.disabled = false;
                btn.textContent = 'Browse…';
            });
    }

    // ── Part Categories ────────────────────────────────────────────────────────
    function addRowFromTemplate(tmplId, bodyId) {
        var t = document.getElementById(tmplId);
        document.getElementById(bodyId).appendChild(t.content.cloneNode(true));
    }

    function numberCats(form) {
        var n = 0;
        form.querySelectorAll('tr.cat-row').forEach(function (row) {
            var code = row.querySelector('[data-f=code]');
            if (!code.value.trim()) { return; }
            row.querySelectorAll('[data-f]').forEach(function (inp) {
                inp.name = inp.getAttribute('data-f') + '_' + n;
                if (inp.type === 'checkbox') { inp.value = '1'; }
            });
            n++;
        });
        form.querySelector('input[name=cat_count]').value = n;
    }

    // ── Named Queries editor ───────────────────────────────────────────────────
    // Show-inactive switch: unchecked hides inactive rows (active only), checked
    // shows all. Matches the Show inactive toggle used on the parts/suppliers lists.
    function applyNamedQueryFilter() {
        var sw = document.getElementById('nq-show-inactive');
        var show = sw ? sw.checked : true;
        document.querySelectorAll('#nq-rows tr.nq-row').forEach(function (row) {
            if (!row.querySelector('[data-f=active]').checked) {
                row.classList.toggle('d-none', !show);
            }
        });
    }

    function nqCsrf() {
        var el = document.getElementById('nq-csrf');
        return el ? el.value : '';
    }

    function nqSetStatus(row, msg, kind) {
        var el = row.querySelector('.nq-status');
        if (!el) { return; }
        el.textContent = msg;
        el.className = 'nq-status small mt-1 ' + (kind === 'error' ? 'text-danger' : kind === 'ok' ? 'text-success' : 'text-muted');
    }

    function saveNamedQueryRow(btn) {
        var row = btn.closest('tr');
        var idEl = row.querySelector('[data-f=id]');
        var name = row.querySelector('[data-f=name]').value.trim();
        var sql = row.querySelector('[data-f=sql]').value.trim();
        if (!name) { nqSetStatus(row, 'Name required', 'error'); return; }
        if (!sql) { nqSetStatus(row, 'SQL required', 'error'); return; }

        var body = new URLSearchParams();
        body.append('csrf_token', nqCsrf());
        body.append('id', idEl.value || '');
        body.append('name', name);
        body.append('description', row.querySelector('[data-f=description]').value);
        body.append('sql', sql);
        body.append('params', row.querySelector('[data-f=params]').value);
        body.append('result_type', row.querySelector('[data-f=result_type]').value);
        body.append('active', row.querySelector('[data-f=active]').checked ? '1' : '0');

        btn.disabled = true;
        nqSetStatus(row, 'Saving…', 'muted');
        fetch('/settings/named-queries/save', {
            method: 'POST',
            headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
            body: body.toString()
        })
        .then(function (r) { return r.json().then(function (j) { return { ok: r.ok, body: j }; }); })
        .then(function (res) {
            if (!res.ok) { nqSetStatus(row, res.body.error || 'Save failed', 'error'); return; }
            idEl.value = res.body.id;
            var upd = row.querySelector('.nq-updated');
            if (upd) { upd.textContent = res.body.updated || ''; }
            var disc = row.querySelector('.nq-discard');
            if (disc) { disc.remove(); } // row is now in the DB — no longer discardable
            nqSetStatus(row, '✓ Saved', 'ok');
        })
        .catch(function (e) { nqSetStatus(row, String(e), 'error'); })
        .finally(function () { btn.disabled = false; });
    }

    var nqTestRow = null;

    function nqParamNames(params) {
        if (!params) { return []; }
        return params.split(',').map(function (s) {
            return s.trim().replace(/^@/, '');
        }).filter(function (s) { return s.length > 0; });
    }

    function nqCollectParams() {
        var out = [];
        document.querySelectorAll('#nq-test-params .nq-test-param').forEach(function (inp) {
            out.push({ name: inp.getAttribute('data-param'), value: inp.value });
        });
        return out;
    }

    function nqMessage(cls, text) {
        return '<div class="' + cls + ' small">' + escHtml(text) + '</div>';
    }

    function testNamedQuery(btn) {
        nqTestRow = btn.closest('tr');
        var name = nqTestRow.querySelector('[data-f=name]').value.trim();
        var params = nqTestRow.querySelector('[data-f=params]').value.trim();

        document.getElementById('nq-test-name').textContent = name || '(unnamed)';
        var box = document.getElementById('nq-test-params');
        box.innerHTML = '';
        nqParamNames(params).forEach(function (p) {
            var wrap = document.createElement('div');
            var lbl = document.createElement('label');
            lbl.className = 'text-muted d-block mb-1 small';
            lbl.textContent = '@' + p;
            var inp = document.createElement('input');
            inp.className = 'form-control form-control-sm font-monospace nq-test-param';
            inp.setAttribute('data-param', p);
            inp.style.width = '150px';
            wrap.appendChild(lbl);
            wrap.appendChild(inp);
            box.appendChild(wrap);
        });
        if (!box.children.length) {
            box.innerHTML = '<span class="text-muted small">No parameters.</span>';
        }
        document.getElementById('nq-test-result').innerHTML = '';
        document.getElementById('nq-test-spec').classList.add('d-none');
        var panel = document.getElementById('nq-test-panel');
        panel.classList.remove('d-none');
        panel.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    }

    function runNamedQueryTest() {
        if (!nqTestRow) { return; }
        var sql = nqTestRow.querySelector('[data-f=sql]').value.trim();
        var resultType = nqTestRow.querySelector('[data-f=result_type]').value;
        var out = document.getElementById('nq-test-result');
        if (!sql) { out.innerHTML = nqMessage('text-danger', 'No SQL to test.'); return; }

        var body = new URLSearchParams();
        body.append('csrf_token', nqCsrf());
        body.append('sql', sql);
        body.append('result_type', resultType);
        nqCollectParams().forEach(function (p) {
            body.append('param_name', p.name);
            body.append('param_value', p.value);
        });

        out.innerHTML = '<span class="text-muted small">Running…</span>';
        fetch('/settings/named-queries/test', {
            method: 'POST',
            headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
            body: body.toString()
        })
        .then(function (r) { return r.json().then(function (j) { return { ok: r.ok, body: j }; }); })
        .then(function (res) {
            if (!res.ok) {
                out.innerHTML = nqMessage('text-danger', res.body.error || 'Query failed');
                return;
            }
            var rows = res.body.rows || [];
            if (!rows.length) {
                out.innerHTML = nqMessage('text-muted', 'No rows returned.');
                return;
            }
            var html = nqMessage('text-muted mb-1', rows.length + ' row(s) — result_type: ' + res.body.result_type);
            html += '<div class="table-responsive-sm"><table class="table table-sm table-bordered mb-0 small"><thead><tr><th>Value</th><th>Label</th></tr></thead><tbody>';
            rows.forEach(function (row) {
                html += '<tr><td class="font-monospace">' + escHtml(row.value) + '</td><td>' + escHtml(row.label) + '</td></tr>';
            });
            html += '</tbody></table></div>';
            out.innerHTML = html;
        })
        .catch(function (e) {
            out.innerHTML = nqMessage('text-danger', String(e));
        });
    }

    function buildSpecNom() {
        if (!nqTestRow) { return; }
        var name = nqTestRow.querySelector('[data-f=name]').value.trim();
        if (!name) {
            document.getElementById('nq-test-result').innerHTML = nqMessage('text-danger', 'Enter a query name first.');
            return;
        }
        var params = nqCollectParams();
        var spec = 'query:' + name;
        if (params.length) {
            spec += '(' + params.map(function (p) { return '@' + p.name + '=' + p.value; }).join(',') + ')';
        }
        document.getElementById('nq-test-spec-value').value = spec;
        document.getElementById('nq-test-spec').classList.remove('d-none');
    }

    // ── Users ──────────────────────────────────────────────────────────────────
    function promptPw(btn, e) {
        var pw = prompt('New password for this user:');
        if (!pw) { e.preventDefault(); return; }
        btn.closest('form').querySelector('.new-pw-field').value = pw;
    }

    // ── Dispatch ───────────────────────────────────────────────────────────────
    document.addEventListener('click', function (e) {
        var el = e.target.closest('[data-settings]');
        if (!el) return;
        switch (el.dataset.settings) {
        case 'browse':     browseFolder(el); break;
        case 'add-cat':    addRowFromTemplate('cat-row-tmpl', 'cat-rows'); break;
        case 'remove-row': el.closest('tr').remove(); break; // also Discard: client-side only, nothing is deleted
        case 'nq-add':     addRowFromTemplate('nq-row-tmpl', 'nq-rows'); break;
        case 'nq-save':    saveNamedQueryRow(el); break;
        case 'nq-test':    testNamedQuery(el); break;
        case 'nq-run':     runNamedQueryTest(); break;
        case 'nq-spec':    buildSpecNom(); break;
        case 'select-all': el.select(); break;
        case 'reset-pw':   promptPw(el, e); break;
        }
    });

    document.addEventListener('change', function (e) {
        var el = e.target.closest('[data-settings]');
        if (!el) return;
        switch (el.dataset.settings) {
        case 'test-mode':      confirmTestModeToggle(el); break;
        case 'show-pw':        document.getElementById(el.dataset.target).type = el.checked ? 'text' : 'password'; break;
        case 'nq-filter':      applyNamedQueryFilter(); break;
        case 'auto-submit':    el.form.submit(); break;
        case 'landing-choice': document.getElementById('landing_custom_wrap').classList.toggle('d-none', el.value !== 'custom'); break;
        }
    });

    document.addEventListener('submit', function (e) {
        if (e.target.dataset.settings === 'number-cats') numberCats(e.target);
    });

    // Apply the Named Queries active-only filter on load (switch defaults to off).
    if (document.getElementById('nq-show-inactive')) { applyNamedQueryFilter(); }

    // ── My Preferences: scope Default Contact to the selected Default Receiver ──
    var recNameEl = document.getElementById('po_default_receiver_name');
    var conSel = document.querySelector('#tab-preferences select[name="po_default_contact_id"]');
    if (recNameEl && conSel) {
        recNameEl.addEventListener('typeahead:select', function (e) {
            var s = e.detail.item;
            conSel.innerHTML = '';
            conSel.add(new Option('— none —', '0'));
            fetchJSON('/api/suppliers/' + encodeURIComponent(s.id) + '/contacts')
                .then(function (contacts) {
                    (contacts || []).forEach(function (c) {
                        conSel.add(new Option(c.name + ' (' + c.id + ')', c.id));
                    });
                })
                .catch(function (err) { console.error('Supplier contacts failed:', err.message); });
        });
    }
}());
