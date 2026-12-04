
// Pure text transforms behind the announcement editor's toolbar and image
// list. Each takes the textarea's value and selection and returns the next
// value with the selection to restore, so the editor stays a plain textarea
// and the stored format stays plain Markdown.

export type TextSelection = { value: string; start: number; end: number };

export type FormatCommand = 'bold' | 'italic' | 'heading' | 'bulletList' | 'numberedList' | 'quote' | 'code' | 'link';

const WRAPS: Partial<Record<FormatCommand, { marker: string; placeholder: string }>> = {
  bold: { marker: '**', placeholder: 'bold text' },
  italic: { marker: '_', placeholder: 'italic text' },
  code: { marker: '`', placeholder: 'code' },
};

const LINE_PREFIXES: Partial<Record<FormatCommand, (index: number) => string>> = {
  heading: () => '## ',
  bulletList: () => '- ',
  numberedList: (index) => `${index + 1}. `,
  quote: () => '> ',
};

const LINE_PREFIX_PATTERN: Partial<Record<FormatCommand, RegExp>> = {
  heading: /^#{1,6} /,
  bulletList: /^[-*] /,
  numberedList: /^\d+\. /,
  quote: /^> ?/,
};

function wrap({ value, start, end }: TextSelection, marker: string, placeholder: string): TextSelection {
  const before = value.slice(0, start);
  const after = value.slice(end);
  // Pressing the same button again on wrapped text removes the markers.
  if (before.endsWith(marker) && after.startsWith(marker)) {
    return {
      value: before.slice(0, -marker.length) + value.slice(start, end) + after.slice(marker.length),
      start: start - marker.length,
      end: end - marker.length,
    };
  }
  const text = value.slice(start, end) || placeholder;
  return {
    value: before + marker + text + marker + after,
    start: start + marker.length,
    end: start + marker.length + text.length,
  };
}

function prefixLines({ value, start, end }: TextSelection, command: FormatCommand): TextSelection {
  const prefix = LINE_PREFIXES[command]!;
  const pattern = LINE_PREFIX_PATTERN[command]!;
  const lineStart = value.lastIndexOf('\n', start - 1) + 1;
  const nextBreak = value.indexOf('\n', end > start && value[end - 1] === '\n' ? end - 1 : end);
  const lineEnd = nextBreak === -1 ? value.length : nextBreak;
  const lines = value.slice(lineStart, lineEnd).split('\n');
  const allPrefixed = lines.every((line) => pattern.test(line));
  const next = lines.map((line, i) => (allPrefixed ? line.replace(pattern, '') : prefix(i) + line.replace(pattern, ''))).join('\n');
  const replaced = value.slice(0, lineStart) + next + value.slice(lineEnd);
  return { value: replaced, start: lineStart, end: lineStart + next.length };
}

/** Applies one toolbar command to the selected text. */
export function applyFormat(selection: TextSelection, command: FormatCommand): TextSelection {
  const { value, start, end } = selection;
  if (command === 'link') {
    const label = value.slice(start, end) || 'link text';
    const url = 'https://';
    const inserted = `[${label}](${url})`;
    const urlStart = start + label.length + 3;
    return { value: value.slice(0, start) + inserted + value.slice(end), start: urlStart, end: urlStart + url.length };
  }
  if (command === 'code' && value.slice(start, end).includes('\n')) {
    return wrap(selection, '\n```\n', 'code');
  }
  const wrapSpec = WRAPS[command];
  if (wrapSpec) return wrap(selection, wrapSpec.marker, wrapSpec.placeholder);
  return prefixLines(selection, command);
}

/** Inserts a block (an image) on its own paragraph at the cursor. */
export function insertBlock({ value, start, end }: TextSelection, block: string): TextSelection {
  let before = value.slice(0, start);
  let after = value.slice(end);
  if (before && !before.endsWith('\n\n')) before += before.endsWith('\n') ? '\n' : '\n\n';
  if (after && !after.startsWith('\n\n')) after = (after.startsWith('\n') ? '\n' : '\n\n') + after;
  const cursor = before.length + block.length;
  return { value: before + block + after, start: cursor, end: cursor };
}

// ---- images ----

export const IMAGE_SIZES = ['small', 'medium', 'full'] as const;
export type ImageSize = (typeof IMAGE_SIZES)[number];

// Markdown has no width syntax, and the deployed widget shows an image at its
// natural width. So a smaller size is a smaller copy the TraceUX server makes
// at upload, picked with `?size=` on the image URL; Full is the URL without it.
const SIZE_PARAM = /\?size=(small|medium)$/;

export function splitImageSize(href: string): { src: string; size: ImageSize } {
  const match = href.match(SIZE_PARAM);
  return match ? { src: href.slice(0, match.index), size: match[1] as ImageSize } : { src: href, size: 'full' };
}

export function withImageSize(src: string, size: ImageSize) {
  return size === 'full' ? src : `${src}?size=${size}`;
}

/**
 * Only images uploaded to TraceUX have smaller copies, and GIFs have none:
 * redrawing one would keep a single frame of its animation.
 */
export function canResize(src: string) {
  return /\/api\/announcement-images\/[0-9a-f]{32}\.(png|jpg)$/.test(src);
}

export type MarkdownImage = {
  /** Offset of the `![` in the body; identifies the image between renders. */
  start: number;
  end: number;
  alt: string;
  src: string;
  size: ImageSize;
};

// `![alt](src)` or `![alt](src "title")`, the forms the editor writes.
const IMAGE_PATTERN = /!\[([^\]\n]*)\]\(([^)\s]+)(\s+"[^"\n]*")?\)/g;

/** Placeholder scheme for an image still uploading; the renderers drop it. */
export const UPLOADING_SCHEME = 'uploading:';

// Brackets and line breaks would end the alt text early. Spaces are kept as
// typed: the alt field edits this text live, keystroke by keystroke.
function cleanAlt(alt: string) {
  return alt.replace(/[[\]\n]/g, ' ');
}

export function imageMarkdown(alt: string, src: string, size: ImageSize = 'full') {
  return `![${cleanAlt(alt)}](${withImageSize(src, size)})`;
}

/** Every image in the body except ones still uploading, in order. */
export function findImages(value: string): MarkdownImage[] {
  const images: MarkdownImage[] = [];
  for (const match of value.matchAll(IMAGE_PATTERN)) {
    if (match[2].startsWith(UPLOADING_SCHEME)) continue;
    const { src, size } = splitImageSize(match[2]);
    images.push({ start: match.index!, end: match.index! + match[0].length, alt: match[1], src, size });
  }
  return images;
}

export function updateImage(value: string, image: MarkdownImage, patch: { alt?: string; size?: ImageSize }) {
  const next = imageMarkdown(patch.alt ?? image.alt, image.src, patch.size ?? image.size);
  return value.slice(0, image.start) + next + value.slice(image.end);
}

export function removeImage(value: string, image: MarkdownImage) {
  const before = value.slice(0, image.start).replace(/\n+$/, '');
  const after = value.slice(image.end).replace(/^\n+/, '');
  return before && after ? `${before}\n\n${after}` : before + after;
}
