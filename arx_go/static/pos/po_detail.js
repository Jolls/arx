// PO detail page: import a part file, Receive All, rejection note, Copy for Ordering.
function openImportModal(partId, partNumber) {
  document.getElementById('importPartID').value = partId;
  document.getElementById('importModalPN').textContent = partNumber;
  document.getElementById('importSubmitBtn').disabled = true;
  document.getElementById('importFileList').innerHTML = '<span class="text-muted small">Loading…</span>';
  bootstrap.Modal.getOrCreateInstance(document.getElementById('importFileModal')).show();
  fetch('/api/part/' + partId + '/local-attachments')
    .then(function(r) { return r.json(); })
    .then(function(atts) {
      if (!atts.length) {
        document.getElementById('importFileList').innerHTML = '<span class="text-muted small">No local files attached to this part.</span>';
        return;
      }
      var html = atts.map(function(a) {
        return '<div class="form-check">' +
          '<input class="form-check-input" type="radio" name="att_id" value="' + a.id + '" id="impatt' + a.id + '">' +
          '<label class="form-check-label" for="impatt' + a.id + '">' + escHtml(a.base_name) + '</label>' +
          '</div>';
      }).join('');
      document.getElementById('importFileList').innerHTML = html;
    })
    .catch(function() {
      document.getElementById('importFileList').innerHTML = '<span class="text-danger small">Error loading attachments.</span>';
    });
}

function fillReceiveAll(btn) {
  var form = btn.closest('form');
  form.querySelectorAll('input[name^="recv["]').forEach(function (input) {
    var qty = parseFloat(input.dataset.qty);
    var received = parseFloat(input.dataset.received);
    var remaining = Math.round((qty - received) * 100) / 100;
    input.value = remaining > 0 ? remaining : '';
  });
  form.submit();
}

document.addEventListener('click', function(e) {
  var imp = e.target.closest('[data-import-part]');
  if (imp) { openImportModal(imp.dataset.importPart, imp.dataset.partNumber); return; }
  var all = e.target.closest('[data-receive-all]');
  if (all) fillReceiveAll(all);
});

// Picking a file in the import modal enables its submit button.
document.addEventListener('change', function(e) {
  if (e.target.closest('#importFileList')) document.getElementById('importSubmitBtn').disabled = false;
});

// A <form data-prompt-note="question"> asks for an optional note; Cancel stops the submit.
document.addEventListener('submit', function(e) {
  var question = e.target.dataset.promptNote;
  if (!question) return;
  var note = prompt(question);
  if (note === null) { e.preventDefault(); return; }
  e.target.elements.note.value = note;
});

document.addEventListener('DOMContentLoaded', function() {
  var root = document.querySelector('[data-bulk-order-delimiter]');
  copyBulkOrderList('po-line-items-table', 'copy-bulk-order-btn', root.dataset.bulkOrderDelimiter);
});
