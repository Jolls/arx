// Field test report (test_report.html): "Copy for Excel".
(function() {
  // Copy every filtered row (all pages) in the default column order, regardless of
  // any user column reordering, so pasting into a template stays stable.
  var HEADERS = ['Serial Number', 'Part Number', 'Record Date', 'Result Date', 'Result', 'P/F', 'Comment'];
  document.addEventListener('DOMContentLoaded', function() {
    var btn = document.querySelector('[data-report-copy]');
    btn.addEventListener('click', function() {
      var lines = [HEADERS.join('\t')];
      (window.currentFilteredRows || []).forEach(function(r) {
        lines.push([r.sn, r.snPN, r.date, r.resultDate, r.result, r.pf, r.comment].join('\t'));
      });
      Copy.copyText(lines.join('\n'), btn);
    });
  });
})();
