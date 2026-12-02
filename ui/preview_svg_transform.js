const previewSVGTransforms = new WeakMap();

async function decodePreviewSVGDimensions(source) {
  // WebKitGTK can report layout-constrained SVG dimensions for a mounted image.
  const image = new Image();
  image.src = source;
  await image.decode();
  return [image.naturalWidth, image.naturalHeight];
}

function layoutPreviewSVGTransform(image, [naturalWidth, naturalHeight]) {
  const frame = image.parentElement;
  const transform = frame?.dataset.cwSvgTransform;
  if (!image.isConnected || !transform || !naturalWidth || !naturalHeight) return;
  const [scale, rotation] = transform.split(" ").map(Number);
  if (!(scale > 0 && Number.isFinite(scale)) || ![0, 90, 180, 270].includes(rotation)) return;

  // Use the same logical dimensions as the bounded native SVG bitmap.
  const cap = Math.min(1, previewSVGMaxSide / naturalWidth, previewSVGMaxSide / naturalHeight,
    Math.sqrt(previewSVGMaxPixels / (naturalWidth * naturalHeight)));
  const width = Math.max(1, Math.floor(naturalWidth * cap));
  const height = Math.max(1, Math.floor(naturalHeight * cap));
  const swapped = rotation === 90 || rotation === 270;
  const orientedWidth = swapped ? height : width;
  const orientedHeight = swapped ? width : height;
  const factor = Math.min(Math.max(scale, 1 / Math.max(width, height)), 4096 / orientedHeight);
  const inline = frame.classList.contains("md-inline-image");

  Object.assign(frame.style, {
    display: inline ? "inline-block" : "block", position: "relative", overflow: "hidden",
    marginInline: inline ? "0" : "auto", verticalAlign: inline ? "middle" : "",
    width: "min(100%, " + orientedWidth * factor + "px)",
    aspectRatio: orientedWidth + " / " + orientedHeight,
  });
  Object.assign(image.style, {
    position: "absolute", left: "50%", top: "50%", maxWidth: "none",
    width: 100 * width / orientedWidth + "%", height: "auto",
    aspectRatio: width + " / " + height, objectFit: "fill",
    transform: "translate(-50%, -50%) rotate(" + rotation + "deg)",
  });
}

function renderPreviewSVGTransforms(preview) {
  const sources = new Map();
  const pending = [];
  for (const image of preview.querySelectorAll("span[data-cw-svg-transform] > img")) {
    let task = previewSVGTransforms.get(image);
    if (task === undefined) {
      const source = image.src;
      let dimensions = sources.get(source);
      if (!dimensions) {
        dimensions = decodePreviewSVGDimensions(source);
        sources.set(source, dimensions);
      }
      task = dimensions.then(size => layoutPreviewSVGTransform(image, size), () => {})
        .finally(() => previewSVGTransforms.set(image, null));
      previewSVGTransforms.set(image, task);
    }
    if (task) pending.push(task);
  }
  if (pending.length) return Promise.all(pending);
}
