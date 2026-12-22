// Record print page button (record_print.html, no layout).
document.addEventListener('click', function (e) {
  if (e.target.closest('[data-print]')) window.print();
});
