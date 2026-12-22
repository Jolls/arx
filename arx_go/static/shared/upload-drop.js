// Drag a file onto the folder page's upload form to upload it.
(function() {
    var form = document.querySelector('[data-upload-drop]');
    var input = document.getElementById('upload-input');
    ['dragenter', 'dragover'].forEach(function(evt) {
        form.addEventListener(evt, function(e) {
            e.preventDefault();
            form.style.borderColor = '#0d6efd';
            form.style.background = 'var(--bs-primary-bg-subtle)';
        });
    });
    ['dragleave', 'drop'].forEach(function(evt) {
        form.addEventListener(evt, function(e) {
            e.preventDefault();
            form.style.borderColor = 'transparent';
            form.style.background = '';
        });
    });
    form.addEventListener('drop', function(e) {
        var files = e.dataTransfer.files;
        if (!files.length) return;
        var dt = new DataTransfer();
        dt.items.add(files[0]);
        input.files = dt.files;
        form.submit();
    });
})();
