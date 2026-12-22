// Form definition editor (form_def_edit.html): drag to reorder, archive and add rows. Loaded after Sortable.
var editorForm = document.querySelector('[data-form-def-edit]');
// Lint and step preview (#469, #471): app.js posts this page's unsaved rows to /api/steps/resolve.
// Set before Sortable.create so they work even if the CDN script didn't load.
var STEP_EDITOR = { formId: Number(editorForm.dataset.formId), csrf: editorForm.dataset.csrfToken };
(function () {
  const tbody = document.querySelector('#steps-table tbody');
  Sortable.create(tbody, {
    handle: '.drag-handle',
    animation: 150,
    ghostClass: 'table-active',
  });
  document.getElementById('steps-form').addEventListener('submit', function () {
    const ids = Array.from(tbody.querySelectorAll('tr[data-step-id]'))
      .map(tr => tr.dataset.stepId);
    document.getElementById('step_order').value = ids.join(',');
  });

  // Archive/unarchive a single step. Posts to a dedicated route (separate from the bulk
  // save) via a generated form, so it works without nesting a form inside #steps-form.
  function archiveStep(id, archived) {
    const verb = archived ? 'Archive' : 'Unarchive';
    if (!confirm(verb + ' this step? Any unsaved edits on this page will be lost.')) return;
    const f = document.createElement('form');
    f.method = 'POST';
    f.action = '/forms/' + STEP_EDITOR.formId + '/tests/' + id + '/archive';
    f.innerHTML = '<input type="hidden" name="csrf_token" value="' + STEP_EDITOR.csrf + '">' +
                  '<input type="hidden" name="archived" value="' + archived + '">';
    document.body.appendChild(f);
    f.submit();
  }

  let newRowCounter = 0;
  function addRow() {
    const tpl = document.getElementById('new-row-tpl');
    const clone = tpl.content.cloneNode(true);
    const idx = newRowCounter++;
    const tr = clone.querySelector('tr');
    tr.dataset.stepId = 'new_' + idx;
    clone.querySelectorAll('[name]').forEach(el => {
      el.name = el.name.replace(/IDX/g, idx);
    });
    tbody.appendChild(clone);
    tr.querySelector('input[type="text"]') && tbody.lastElementChild.querySelector('input[type="text"]').focus();
  }

  document.addEventListener('click', function (e) {
    const btn = e.target.closest('[data-step-archive]');
    // Number(): the attribute "0" is a truthy string.
    if (btn) archiveStep(btn.dataset.stepArchive, Number(btn.dataset.archived));
    else if (e.target.closest('[data-step-add]')) addRow();
  });
})();
