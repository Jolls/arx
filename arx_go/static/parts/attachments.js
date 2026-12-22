// Add/Edit Attachment forms (part_attachments.html), including the category_select and
// attachment_kebab partials' data-notes-sel and data-generate-thumbnail hooks.
// Live preview of the imported filename. Fetched from the server so it always
// matches buildAttachmentFileName in arx_go/attachments.go exactly (#558).
var attRoot = document.querySelector('[data-part-attachments]');
var ATT_PART_ID = attRoot.dataset.partId;
var ATT_CATEGORIES = JSON.parse(document.getElementById('page-data').textContent).categories || [];
// Read by paste_attachment.js and generateThumbnail; this file must load first.
var PASTE_ATTACHMENT_PART_ID = ATT_PART_ID;
var PASTE_ATTACHMENT_CSRF_TOKEN = attRoot.dataset.csrfToken;
var attPreviewDebounce = {};
var attPreviewRequestSeq = {};

// attId maps a logical field name to the DOM id used by the given form.
// The Add form's ids predate this feature and aren't uniformly prefixed
// (only category/comment already followed an "add_" convention); the Edit
// form's ids are all "edit_"-prefixed so both forms can coexist on the page.
function attId(mode, name) {
    if (mode === 'edit') { return 'edit_' + name; }
    if (name === 'category') { return 'add_category'; }
    if (name === 'comment') { return 'add_comment'; }
    return name;
}
function updateBrowsePreview(mode) {
    mode = mode || 'add';
    var input = document.getElementById(attId(mode, 'upload_file'));
    var files = (input && input.files) ? input.files : null;
    var el = document.getElementById(attId(mode, 'browse-preview'));
    var note = document.getElementById(attId(mode, 'browse-note'));
    var multiList = document.getElementById(attId(mode, 'browse-multi-list'));
    var clearLink = document.getElementById(attId(mode, 'browse-clear'));
    var f = document.getElementById(attId(mode, 'FILFileName'));
    if (!files || files.length === 0) {
        if (el) { el.textContent = ''; }
        if (note) { note.style.display = 'none'; }
        if (multiList) { multiList.style.display = 'none'; multiList.textContent = ''; }
        if (clearLink) { clearLink.style.display = 'none'; }
        if (f && f.readOnly) { f.value = ''; f.readOnly = false; }
        return;
    }
    if (clearLink) { clearLink.style.display = ''; }
    var categoryRow = document.getElementById('category-row');
    if (files.length > 1) {
        // Each selected file becomes its own attachment row on submit, and
        // buildAttachmentFileName only varies by category/rev/ext — files
        // sharing a category (and extension) would generate identical names
        // and collide with each other, not just with pre-existing files. So
        // a batch requires its own category per file instead of the single
        // shared Category field above (#70).
        if (note) { note.style.display = 'none'; }
        if (categoryRow) { categoryRow.style.display = 'none'; }
        if (f) { f.value = files.length + ' files selected'; f.readOnly = true; }
        if (multiList) {
            multiList.style.display = '';
            multiList.textContent = '';
            var heading = document.createElement('div');
            heading.className = 'form-text';
            heading.textContent = files.length + ' files selected — choose a category for each:';
            multiList.appendChild(heading);
            for (var i = 0; i < files.length; i++) {
                var row = document.createElement('div');
                row.className = 'd-flex align-items-center gap-2 mt-1';
                var label = document.createElement('span');
                label.textContent = files[i].name;
                label.style.flex = '1';
                var sel = document.createElement('select');
                sel.name = 'batch_category';
                sel.className = 'form-select form-select-sm';
                sel.style.maxWidth = '200px';
                sel.required = true;
                var blank = document.createElement('option');
                blank.value = '';
                blank.textContent = '-- Select --';
                sel.appendChild(blank);
                for (var j = 0; j < ATT_CATEGORIES.length; j++) {
                    var opt = document.createElement('option');
                    opt.value = ATT_CATEGORIES[j];
                    opt.textContent = ATT_CATEGORIES[j];
                    sel.appendChild(opt);
                }
                row.appendChild(label);
                row.appendChild(sel);
                multiList.appendChild(row);
            }
        }
        return;
    }
    if (categoryRow) { categoryRow.style.display = ''; }
    if (multiList) { multiList.style.display = 'none'; multiList.textContent = ''; }
    var base = files[0].name;
    if (note) { note.style.display = ''; }
    if (f) { f.value = base; f.readOnly = true; }
    if (!el) { return; }
    var dot = base.lastIndexOf('.');
    var ext = dot > -1 ? base.slice(dot) : '';
    var rev = document.getElementById(attId(mode, 'FILPNRev')).value;
    var cat = document.getElementById(attId(mode, 'category')).value;
    clearTimeout(attPreviewDebounce[mode]);
    var seq = (attPreviewRequestSeq[mode] || 0) + 1;
    attPreviewRequestSeq[mode] = seq;
    attPreviewDebounce[mode] = setTimeout(function () {
        var qs = new URLSearchParams({rev: rev, category: cat, ext: ext});
        fetch('/api/part/' + ATT_PART_ID + '/attachment-name?' + qs)
            .then(function (r) { return r.json(); })
            .then(function (data) {
                if (attPreviewRequestSeq[mode] === seq) { el.textContent = data.name || ''; }
            });
    }, 250);
}
function clearBrowse(e, mode) {
    e.preventDefault();
    mode = mode || 'add';
    document.getElementById(attId(mode, 'upload_file')).value = '';
    document.getElementById(attId(mode, 'browse-note')).style.display = 'none';
    document.getElementById(attId(mode, 'browse-clear')).style.display = 'none';
    var f = document.getElementById(attId(mode, 'FILFileName'));
    f.value = '';
    f.readOnly = false;
    var multiList = document.getElementById(attId(mode, 'browse-multi-list'));
    if (multiList) { multiList.style.display = 'none'; multiList.textContent = ''; }
    var categoryRow = document.getElementById('category-row');
    if (categoryRow) { categoryRow.style.display = ''; }
}
function notesSelChange(sel, inputId) {
    var input = document.getElementById(inputId);
    if (sel.value === '__custom__') {
        input.style.display = ''; input.value = ''; input.focus();
    } else {
        input.style.display = 'none'; input.value = sel.value;
    }
    var mode = inputId === 'edit_category' ? 'edit' : 'add';
    updateBrowsePreview(mode);
    updatePasteButtonState(mode);
}
function updatePasteButtonState(mode) {
    mode = mode || 'add';
    var btn = document.getElementById(attId(mode, 'paste-clipboard-btn'));
    var input = document.getElementById(attId(mode, 'category'));
    if (btn && input) { btn.disabled = input.value !== 'Photo'; }
}
document.addEventListener('DOMContentLoaded', function() {
    document.querySelectorAll('select[data-notes-sel]').forEach(function(sel) {
        var inputId = sel.dataset.notesSel;
        var input = document.getElementById(inputId);
        if (!input) return;
        if (sel.value && sel.value !== '__custom__') input.value = sel.value;
    });
    ['FILPNRev', 'add_category'].forEach(function(fid) {
        var el = document.getElementById(fid);
        if (el) el.addEventListener('input', function() { updateBrowsePreview('add'); });
    });
    ['edit_FILPNRev', 'edit_category'].forEach(function(fid) {
        var el = document.getElementById(fid);
        if (el) el.addEventListener('input', function() { updateBrowsePreview('edit'); });
    });
    updatePasteButtonState('add');
    updatePasteButtonState('edit');
});
document.addEventListener('change', function (e) {
    var input = e.target.closest('[data-att-browse]');
    if (input) { updateBrowsePreview(input.dataset.attBrowse); }
    var sel = e.target.closest('[data-notes-sel]');
    if (sel) { notesSelChange(sel, sel.dataset.notesSel); }
});
document.addEventListener('click', function (e) {
    var link = e.target.closest('[data-att-clear]');
    if (link) { clearBrowse(e, link.dataset.attClear); }
    var thumb = e.target.closest('[data-generate-thumbnail]');
    if (thumb) { generateThumbnail(thumb, thumb.dataset.generateThumbnail); }
});
// Generate (or replace) a PDF's first-page images. Renders on the server into a
// "PDF Preview" + "Thumbnail" attachment; reloads to show the result.
function generateThumbnail(btn, attID) {
    var orig = btn.textContent;
    btn.disabled = true;
    btn.textContent = 'Working…';
    fetch('/api/part/' + ATT_PART_ID + '/attachments/' + attID + '/generate-thumbnail?csrf_token=' + encodeURIComponent(PASTE_ATTACHMENT_CSRF_TOKEN), { method: 'POST' })
        .then(function (r) { return r.json().then(function (d) { return { ok: r.ok, d: d }; }); })
        .then(function (res) {
            if (!res.ok) { throw new Error((res.d && res.d.error) || 'Failed to generate thumbnail'); }
            location.reload();
        })
        .catch(function (err) {
            alert(err.message);
            btn.disabled = false;
            btn.textContent = orig;
        });
}
