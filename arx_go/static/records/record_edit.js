// Record edit page (record_edit.html). Runs when parsed, before the paste scripts.
var recordForm = document.querySelector('[data-record-edit]');
// Live step resolution (#469): app.js posts this back to /api/steps/resolve with the values being typed.
var STEP_CTX = JSON.parse(document.getElementById('page-data').textContent).stepCtx;

// #258 — Enter key advances focus to next result/comment input instead of submitting
function editInputs() {
  return [...document.querySelectorAll(
    '#edit-form input.form-control:not([type=hidden]), #edit-form select.form-select'
  )];
}

document.addEventListener('keydown', function(e) {
  if (e.key !== 'Enter') return;
  if (!e.target.matches('#edit-form input.form-control, #edit-form select.form-select')) return;
  e.preventDefault();
  const inputs = editInputs();
  const idx = inputs.indexOf(e.target);
  if (idx >= 0 && idx < inputs.length - 1) {
    inputs[idx + 1].focus();
  }
});

// #259 — Auto-save draft to localStorage every 30s, restore/discard on re-entry
const DRAFT_KEY = 'arx-record-draft-' + recordForm.dataset.recordId;

function draftData() {
  const data = { _saved: new Date().toISOString() };
  document.querySelectorAll(
    '#edit-form input[name^="result_"], #edit-form select[name^="result_"], ' +
    '#edit-form input[name^="comment_"]'
  ).forEach(el => { data[el.name] = el.value; });
  // notes = the record-level note (#870); lot_note = the pending append to the lot's
  // batch note (#872), which is only written on save, so an unsaved one is draft state.
  ['record_date', 'record_type', 'instrument_type', 'next_due_date', 'notes', 'lot_note'].forEach(n => {
    const el = document.querySelector('#edit-form [name="' + n + '"]');
    if (el) data[n] = el.value;
  });
  return data;
}

function saveDraft() {
  const ind = document.getElementById('draft-indicator');
  // Saving now would overwrite the draft the banner is offering (#605).
  if (document.getElementById('draft-banner')) {
    if (ind) ind.textContent = 'Autosave paused until you restore or discard the draft';
    return;
  }
  localStorage.setItem(DRAFT_KEY, JSON.stringify(draftData()));
  const ts = new Date().toLocaleTimeString();
  if (ind) ind.textContent = 'Draft saved ' + ts;
}

function restoreDraft(draft) {
  Object.entries(draft).forEach(([name, val]) => {
    if (name.startsWith('_')) return;
    const el = document.querySelector('#edit-form [name="' + name + '"]');
    if (!el) return;
    el.value = val;
    // A dropdown without the drafted value would post nothing and drop the step (#656).
    if (el.tagName === 'SELECT' && el.value !== val) {
      val = val.trim(); // options are trimmed; an older draft's value may not be
      el.value = val;
      if (el.value !== val) {
        const opt = document.createElement('option');
        opt.value = opt.textContent = val;
        el.appendChild(opt);
        el.value = val;
      }
    }
    // Query steps: app.js replaces this input with a picker built from data-current-val (#604).
    const picker = document.querySelector('[data-query-spec][data-input-name="' + name + '"]');
    if (picker) picker.dataset.currentVal = val;
    // Attach steps: the hidden result input is a sibling of [data-attach-cell]
    // (not an ancestor/descendant), so look it up via the shared parent <td>.
    // applyPastedResultImage (paste_result_image.js) also refreshes the visible
    // preview/link, which a plain el.value assignment does not.
    const attachCell = el.parentElement && el.parentElement.querySelector('[data-attach-cell]');
    if (attachCell) applyPastedResultImage(attachCell, val);
  });
}

// On load: check for saved draft. Coming back from "Build this unit" (?built=1) the
// in-progress results are auto-restored silently (#677); otherwise show the restore
// banner. The lot/build linkage is never in the draft — it's read fresh from the DB —
// so restoring only brings back the test-result fields the user was entering.
const _autoRestore = new URLSearchParams(window.location.search).get('built') === '1';
const _savedRaw = localStorage.getItem(DRAFT_KEY);
if (_savedRaw) {
  let draft = null;
  try {
    draft = JSON.parse(_savedRaw);
  } catch(e) {
    localStorage.removeItem(DRAFT_KEY);
  }
  if (draft) {
    if (_autoRestore) {
      // restoreDraft needs applyPastedResultImage, from a script that loads after this one (#604).
      document.addEventListener('DOMContentLoaded', function() {
        restoreDraft(draft);
        const ind = document.getElementById('draft-indicator');
        if (ind) ind.textContent = 'Restored your in-progress results';
      });
    } else {
      const ts = new Date(draft._saved).toLocaleTimeString();
      const banner = document.createElement('div');
      banner.className = 'alert alert-warning d-flex align-items-center gap-3 mb-3';
      banner.id = 'draft-banner';
      banner.innerHTML =
        '<span>Unsaved draft from ' + ts + '</span>' +
        '<button type="button" class="btn btn-sm btn-warning" id="draft-restore">Restore</button>' +
        '<button type="button" class="btn btn-sm btn-outline-secondary" id="draft-discard">Discard</button>';
      const form = document.getElementById('edit-form');
      form.insertAdjacentElement('beforebegin', banner);

      document.getElementById('draft-restore').addEventListener('click', function() {
        restoreDraft(draft);
        document.dispatchEvent(new Event('draft:restored')); // app.js refreshes badges, pickers and defaults (#611)
        banner.remove();
      });
      document.getElementById('draft-discard').addEventListener('click', function() {
        localStorage.removeItem(DRAFT_KEY);
        banner.remove();
      });
    }
  }
}

// #747 — "Build this unit" toggles the inline build panel (no navigation). The
// build_panel flag input is disabled while collapsed so it never POSTs; opening the
// panel enables it (and the component lot pickers) so saving triggers the build.
(function () {
  var btn = document.getElementById('build-panel-toggle');
  var panel = document.getElementById('build-panel');
  var flag = document.getElementById('build-panel-flag');
  if (!btn || !panel || !flag) return;
  btn.addEventListener('click', function () {
    var open = panel.style.display === 'none';
    panel.style.display = open ? '' : 'none';
    flag.disabled = !open;
    btn.classList.toggle('active', open);
    panel.querySelectorAll('.build-lot-pick, .build-qty-input').forEach(function (s) { s.disabled = !open; });
  });
})();

// Auto-save every 30s
setInterval(saveDraft, 30000);

// Clear draft on successful submit (navigates away on success)
document.getElementById('edit-form').addEventListener('submit', function() {
  localStorage.removeItem(DRAFT_KEY);
});
