// New Part form: suggests the next free base number under the Part Number field.
document.addEventListener('DOMContentLoaded', () => {
    const hint = document.querySelector('[data-next-number]');
    if (!hint) return;
    fetch('/api/parts/next-number')
        .then(r => r.json())
        .then(data => {
            if (data.suggestion) {
                hint.textContent = 'Next available base number: ' + data.suggestion;
            }
        })
        .catch(() => {});
});
