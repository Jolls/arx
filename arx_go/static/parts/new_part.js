// New Part quick-add modal (new_part_modal partial, which loads this file).
function openNewPartModal() {
  document.getElementById('newPartNumber').value = '';
  document.getElementById('newPartDescription').value = '';
  bootstrap.Modal.getOrCreateInstance(document.getElementById('newPartModal')).show();
}
function continueNewPart() {
  var pn = document.getElementById('newPartNumber').value.trim();
  var desc = document.getElementById('newPartDescription').value.trim();
  var url = '/parts/new';
  var params = [];
  if (pn) params.push('part_number=' + encodeURIComponent(pn));
  if (desc) params.push('description=' + encodeURIComponent(desc));
  if (params.length) url += '?' + params.join('&');
  window.location.href = url;
}
document.addEventListener('click', function (e) {
    if (e.target.closest('[data-new-part]')) openNewPartModal();
    if (e.target.closest('[data-new-part-continue]')) continueNewPart();
});
