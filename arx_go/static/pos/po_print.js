// PO print page button: copy the PO folder path, mark the PO printed, open its folder, print.
function printPO(btn) {
  var path = btn.dataset.folder;
  if (path) {
    Copy.copyText(path).then(function(ok) {
      var hint = document.getElementById('folder-hint');
      if (ok && hint) { hint.innerHTML = '&#10003; Folder path copied &mdash; paste in the save dialog address bar'; hint.style.color = '#155724'; }
    });
  }
  var url = '/po/' + btn.dataset.poNumber;
  var body = new URLSearchParams({csrf_token: btn.dataset.csrfToken});
  fetch(url + '/mark-printed', {method:'POST', body:body}).catch(function(){}).then(function() {
    fetch(url + '/open-folder', {method:'POST', body:body}).catch(function(){});
    window.print();
  });
}

document.addEventListener('click', function(e) {
  var btn = e.target.closest('[data-print-po]');
  if (btn) printPO(btn);
});
