// New record page (record_new.html): the unit's serial numbers, suggestion and badges.
document.addEventListener('DOMContentLoaded', function () {
  var form = document.querySelector('[data-record-new]');
  var sn = document.getElementById('serial_number');
  var uut = document.getElementById('bom_pnid');
  var existingBadge = document.getElementById('sn_existing_badge');
  var patternBadge = document.getElementById('sn_pattern_badge');
  var suggested = document.querySelector('input[name="suggested_serial_number"]');
  var prefix = sn.dataset.prefix;
  var pad = parseInt(sn.dataset.pad, 10) || 0;
  var units = [];
  var loadSeq = 0;

  function refreshBadges() {
    var v = sn.value.trim();
    existingBadge.classList.toggle('d-none', units.indexOf(v) < 0);
    var digits = v.slice(prefix.length);
    var matches = v.indexOf(prefix) === 0 && /^[0-9]+$/.test(digits) && digits.length >= pad;
    patternBadge.classList.toggle('d-none', (prefix === '' && pad === 0) || v === '' || matches);
  }

  // The serial dropdown is the shared typeahead (#516), fed this part's existing serials.
  function loadUnits() {
    units = [];
    Typeahead.setItems(sn, units);
    refreshBadges();
    if (!uut || !uut.value) return;
    var seq = ++loadSeq;
    fetch('/forms/' + form.dataset.formId + '/records/new/units?bom_pnid=' + encodeURIComponent(uut.value))
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (data) {
        if (!data || seq !== loadSeq) return;
        units = data.serials || [];
        Typeahead.setItems(sn, units);
        // Keep an untouched suggestion in step with what the server will allocate for this part.
        if (sn.value === suggested.value) {
          sn.value = suggested.value = data.next;
        }
        refreshBadges();
      })
      .catch(function () {});
  }

  sn.addEventListener('input', refreshBadges);
  sn.addEventListener('typeahead:select', refreshBadges);
  if (uut) uut.addEventListener('change', loadUnits);
  loadUnits();
});
