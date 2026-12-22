// Records list (records_index.html): the select column and "Lock selected". window.onRowsRendered is
// called by static/shared/list.js, which loads after this file.
(function() {
  var table = document.querySelector('[data-record-select]');
  if (!table) return;
  var statusSelect = document.getElementById('status-filter');
  var selected = new Set();

  var bulkActions = document.getElementById('bulk-actions');
  var lockForm = document.getElementById('bulk-lock-form');

  // 'lock' in the WIP view; otherwise no bulk action is available and the select column
  // stays hidden.
  function currentMode() {
    if (!statusSelect) return null;
    if (statusSelect.value === 'wip') return 'lock';
    return null;
  }

  function updateBulkActions() {
    var mode = currentMode();
    if (lockForm) lockForm.classList.toggle('d-none', mode !== 'lock');
    document.querySelectorAll('.selected-count').forEach(function (el) { el.textContent = selected.size; });
    if (bulkActions) bulkActions.classList.toggle('d-none', !mode || selected.size === 0);
  }

  function updateSelectColumn() {
    var mode = currentMode();
    table.classList.toggle('show-select', !!mode);
    if (window.syncColWidths) window.syncColWidths();
    if (!mode) selected.clear();
    updateBulkActions();
  }

  function syncSelectAll() {
    var selectAll = document.getElementById('select-all');
    if (!selectAll) return;
    var visible = Array.prototype.slice.call(table.querySelectorAll('.row-select'));
    selectAll.checked = visible.length > 0 && visible.every(function (cb) { return cb.checked; });
  }

  // Re-apply selection + hidden-column state to whichever page of rows the
  // shared engine just rendered (only ~30 rows exist in the DOM at a time).
  window.onRowsRendered = function () {
    table.querySelectorAll('.row-select').forEach(function (cb) {
      cb.checked = selected.has(cb.value);
    });
    syncSelectAll();
    var applyColState = window.__trColState && window.__trColState['records-table'];
    if (applyColState) applyColState();
    updateBulkActions();
  };

  table.addEventListener('change', function (e) {
    if (e.target.classList.contains('row-select')) {
      if (e.target.checked) selected.add(e.target.value);
      else selected.delete(e.target.value);
      syncSelectAll();
      updateBulkActions();
    } else if (e.target.id === 'select-all') {
      // Acts on every row matching the current filters, not just the visible page.
      (window.currentFilteredRows || []).forEach(function (r) {
        if (e.target.checked) selected.add(String(r.id));
        else selected.delete(String(r.id));
      });
      table.querySelectorAll('.row-select').forEach(function (cb) { cb.checked = e.target.checked; });
      updateBulkActions();
    }
  });

  [lockForm].forEach(function (form) {
    if (!form) return;
    form.addEventListener('submit', function () {
      form.querySelectorAll('input[name="record_ids[]"]').forEach(function (el) { el.remove(); });
      selected.forEach(function (id) {
        var input = document.createElement('input');
        input.type = 'hidden';
        input.name = 'record_ids[]';
        input.value = id;
        form.appendChild(input);
      });
    });
  });

  if (statusSelect) statusSelect.addEventListener('change', updateSelectColumn);
  updateSelectColumn();
})();
