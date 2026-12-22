// A data-require-supplier typeahead blocks its form's submit until a supplier is picked.
document.addEventListener('submit', function (e) {
    var name = e.target.querySelector('[data-require-supplier]');
    if (name && !document.getElementById(name.dataset.typeaheadId).value) {
        e.preventDefault();
        name.classList.add('is-invalid');
        name.focus();
    }
});
