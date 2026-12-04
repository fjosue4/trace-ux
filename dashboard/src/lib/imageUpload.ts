// Prepares a picked, pasted or dropped image for the announcement upload
// endpoint. Screenshots from a retina display are often 3000px+ wide and
// several MB; visitors see them in a ~400px panel, so they are downscaled here
// rather than rejected by the server's 2 MB / 4096px limits.

export const MAX_IMAGE_BYTES = 2 * 1024 * 1024;
// Twice the widest the widget panel shows an image, for sharp retina output.
const MAX_EDGE = 1600;

export class ImageUploadError extends Error {}

function canvasBlob(canvas: HTMLCanvasElement, type: string, quality?: number) {
  return new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, type, quality));
}

/** Returns bytes the server will accept, or throws an ImageUploadError. */
export async function prepareImageForUpload(file: File): Promise<Blob> {
  if (!file.type.startsWith('image/')) {
    throw new ImageUploadError('Only image files can be added.');
  }
  // Redrawing a GIF on a canvas would keep only its first frame.
  if (file.type === 'image/gif') {
    if (file.size > MAX_IMAGE_BYTES) throw new ImageUploadError('GIFs must be 2 MB or smaller.');
    return file;
  }

  let bitmap: ImageBitmap;
  try {
    bitmap = await createImageBitmap(file);
  } catch {
    throw new ImageUploadError('This image format is not supported. Use PNG, JPEG, GIF or WebP.');
  }
  const { width, height } = bitmap;
  const serverFormat = file.type === 'image/png' || file.type === 'image/jpeg';
  if (serverFormat && width <= MAX_EDGE && height <= MAX_EDGE && file.size <= MAX_IMAGE_BYTES) {
    bitmap.close();
    return file;
  }

  const scale = Math.min(1, MAX_EDGE / Math.max(width, height));
  const canvas = document.createElement('canvas');
  canvas.width = Math.max(1, Math.round(width * scale));
  canvas.height = Math.max(1, Math.round(height * scale));
  const ctx = canvas.getContext('2d');
  if (!ctx) {
    bitmap.close();
    throw new ImageUploadError('Could not process this image.');
  }

  try {
    if (file.type === 'image/png') {
      ctx.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
      const png = await canvasBlob(canvas, 'image/png');
      if (png && png.size <= MAX_IMAGE_BYTES) return png;
    }
    // JPEG has no transparency, so paint white under the picture first.
    ctx.fillStyle = '#fff';
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    ctx.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
    for (const quality of [0.86, 0.7]) {
      const jpeg = await canvasBlob(canvas, 'image/jpeg', quality);
      if (jpeg && jpeg.size <= MAX_IMAGE_BYTES) return jpeg;
    }
  } finally {
    bitmap.close();
  }
  throw new ImageUploadError('This image is too large even after resizing.');
}

/** A starting alt text from the file name; clipboard images get a generic one. */
export function defaultAltText(file: File) {
  const base = file.name.replace(/\.[a-z0-9]+$/i, '').replace(/[-_]+/g, ' ').trim();
  return !base || /^image$/i.test(base) ? 'Screenshot' : base;
}
