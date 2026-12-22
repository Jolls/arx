// New Part button. openNewPartModal() comes with the new_part_modal partial.
document.addEventListener('click', function (e) {
    if (e.target.closest('[data-new-part]')) openNewPartModal();
});
