// Lazy image hover preview. Moved out of shared/app.js; loaded by layout.html.

// Lazy-load an image preview on first hover (.img-hover-wrap, e.g. the attachment_link
// partial) — avoids fetching every image on page load. Global: paste_result_image.js calls
// it for previews created or updated after the page loads.
function wireImgHoverPreview(wrap) {
    let loaded = false;
    wrap.addEventListener('mouseenter', function () {
        if (loaded) return;
        const img = wrap.querySelector('.img-hover-preview img');
        if (img) img.src = wrap.dataset.src;
        loaded = true;
    });
}

document.addEventListener('DOMContentLoaded', () => {
    document.querySelectorAll('.img-hover-wrap').forEach(wireImgHoverPreview);
});
