// Clipboard-paste image attachments (Add/Edit Attachment forms,
// part_attachments.html). Uses the shared readImageFromClipboard/
// postImageDataURL/firstClipboardFile/showError helpers in
// static/shared/clipboard_paste.js, and the attId(mode, name) id-mapping
// helper defined inline in part_attachments.html.

function uploadPastedImage(blob, mode, attID) {
    mode = mode || 'add';
    var btn = document.getElementById(attId(mode, 'paste-clipboard-btn'));
    var errEl = document.getElementById(attId(mode, 'paste-error'));
    showError(errEl, '');
    var url = mode === 'edit'
        ? '/api/part/' + PASTE_ATTACHMENT_PART_ID + '/attachments/' + attID + '/paste-attachment?csrf_token=' + encodeURIComponent(PASTE_ATTACHMENT_CSRF_TOKEN)
        : '/api/part/' + PASTE_ATTACHMENT_PART_ID + '/paste-attachment?csrf_token=' + encodeURIComponent(PASTE_ATTACHMENT_CSRF_TOKEN);
    if (btn) { btn.disabled = true; }
    postImageDataURL(url, blob, function (dataURL) {
        return {
            image_data: dataURL,
            rev: (document.getElementById(attId(mode, 'FILPNRev')) || {}).value || '',
            order_id: (document.getElementById(attId(mode, 'order_id')) || {}).value || '',
            comment: (document.getElementById(attId(mode, 'comment')) || {}).value || ''
        };
    }, function () {
        location.reload();
    }, function (msg) {
        showError(errEl, msg);
        if (btn) { btn.disabled = false; }
    });
}

function pasteAttachmentFromClipboard(btn, mode, attID) {
    mode = mode || 'add';
    var errEl = document.getElementById(attId(mode, 'paste-error'));
    showError(errEl, '');
    readImageFromClipboard(function (blob) { uploadPastedImage(blob, mode, attID); }, function (msg) {
        showError(errEl, msg);
    });
}

// "Grab from clipboard" buttons opt in with data-paste-attachment="add|edit"
// (plus data-att-id on the edit form's button).
document.addEventListener('click', function (e) {
    var btn = e.target.closest('[data-paste-attachment]');
    if (btn) { pasteAttachmentFromClipboard(btn, btn.dataset.pasteAttachment, btn.dataset.attId); }
});

document.addEventListener('paste', function (e) {
    var categoryInput = document.getElementById('add_category');
    if (!categoryInput || categoryInput.value !== 'Photo') { return; }
    var file = firstClipboardFile(e, ['image/']);
    if (file) {
        uploadPastedImage(file);
        e.preventDefault();
    }
});
