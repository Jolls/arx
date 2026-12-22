// Price entry forms: data-default-today fills an empty date with the local date;
// data-price-exclusive="<id>" clears that other price field while this one is typed.
document.addEventListener('DOMContentLoaded', () => {
    const d = new Date();
    const today = `${d.getFullYear()}-${String(d.getMonth()+1).padStart(2,'0')}-${String(d.getDate()).padStart(2,'0')}`;
    document.querySelectorAll('[data-default-today]').forEach(el => { if (!el.value) el.value = today; });
});
document.addEventListener('input', e => {
    const field = e.target.closest('[data-price-exclusive]');
    if (field) document.getElementById(field.dataset.priceExclusive).value = '';
});
