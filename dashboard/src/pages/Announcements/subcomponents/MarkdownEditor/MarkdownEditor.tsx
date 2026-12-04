import { ClipboardEvent, DragEvent, KeyboardEvent, useLayoutEffect, useRef, useState } from 'react';
import classNames from 'classnames';
import { ApiError } from '../../../../api/client';
import { defaultAltText, ImageUploadError } from '../../../../lib/imageUpload';
import { applyFormat, FormatCommand, imageMarkdown, insertBlock, TextSelection, UPLOADING_SCHEME } from '../../../../lib/markdownEdit';
import './MarkdownEditor.scss';

type Props = {
  id: string;
  value: string;
  maxLength: number;
  placeholder?: string;
  onChange: (value: string) => void;
  /** Uploads one image and resolves to the URL to put in the Markdown. */
  onUploadImage: (file: File) => Promise<string>;
};

type ToolbarItem = { command: FormatCommand; label: string; title: string; shortcut?: string };

const TOOLBAR: ToolbarItem[][] = [
  [
    { command: 'bold', label: 'B', title: 'Bold', shortcut: 'b' },
    { command: 'italic', label: 'I', title: 'Italic', shortcut: 'i' },
    { command: 'heading', label: 'H', title: 'Heading' },
  ],
  [
    { command: 'bulletList', label: '•', title: 'Bulleted list' },
    { command: 'numberedList', label: '1.', title: 'Numbered list' },
    { command: 'quote', label: '“', title: 'Quote' },
  ],
  [
    { command: 'link', label: 'Link', title: 'Link', shortcut: 'k' },
    { command: 'code', label: '</>', title: 'Code' },
  ],
];

const SHORTCUTS = new Map(TOOLBAR.flat().filter((item) => item.shortcut).map((item) => [item.shortcut!, item.command]));
const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);

function imageFiles(list: FileList | null | undefined) {
  return Array.from(list || []).filter((file) => file.type.startsWith('image/'));
}

function uploadErrorMessage(err: unknown) {
  if (err instanceof ImageUploadError || err instanceof ApiError) {
    const message = err.message;
    return message.charAt(0).toUpperCase() + message.slice(1);
  }
  return 'Could not upload the image. Try again.';
}

/**
 * A Markdown textarea with a formatting toolbar that takes images by paste,
 * drop or file picker, uploading them and inserting the result.
 */
export default function MarkdownEditor({ id, value, maxLength, placeholder, onChange, onUploadImage }: Props) {
  const textarea = useRef<HTMLTextAreaElement>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  // Uploads finish after later edits, so they patch the latest text, not the
  // text from when they started.
  const latest = useRef(value);
  latest.current = value;
  const pendingSelection = useRef<{ start: number; end: number } | null>(null);
  const [uploading, setUploading] = useState(0);
  const [uploadError, setUploadError] = useState('');
  const [dragging, setDragging] = useState(false);

  useLayoutEffect(() => {
    const sel = pendingSelection.current;
    if (!sel || !textarea.current) return;
    pendingSelection.current = null;
    textarea.current.focus();
    textarea.current.setSelectionRange(sel.start, sel.end);
  }, [value]);

  function selection(): TextSelection {
    const el = textarea.current;
    return { value: latest.current, start: el?.selectionStart ?? latest.current.length, end: el?.selectionEnd ?? latest.current.length };
  }

  function commit(next: TextSelection) {
    pendingSelection.current = { start: next.start, end: next.end };
    latest.current = next.value;
    onChange(next.value);
  }

  function handleFormat(command: FormatCommand) {
    commit(applyFormat(selection(), command));
  }

  function handleKeyDown(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (!(isMac ? e.metaKey : e.ctrlKey) || e.altKey || e.shiftKey) return;
    const command = SHORTCUTS.get(e.key.toLowerCase());
    if (!command) return;
    e.preventDefault();
    handleFormat(command);
  }

  async function uploadOne(file: File, placeholder: string) {
    let replacement = '';
    try {
      replacement = imageMarkdown(defaultAltText(file), await onUploadImage(file));
    } catch (err) {
      setUploadError(uploadErrorMessage(err));
    } finally {
      setUploading((n) => n - 1);
    }
    const current = latest.current;
    if (!current.includes(placeholder)) return; // the user deleted it meanwhile
    const next = replacement
      ? current.replace(placeholder, replacement)
      : current.replace(placeholder, '').replace(/\n{3,}/g, '\n\n').trim();
    latest.current = next;
    onChange(next);
  }

  function uploadFiles(files: File[]) {
    if (!files.length) return;
    setUploadError('');
    // Not crypto.randomUUID: a self-hosted dashboard may be served over plain
    // HTTP, where it is unavailable. The id only has to be unique in this text.
    const placeholders = files.map(() => imageMarkdown('Uploading image…', `${UPLOADING_SCHEME}${Math.random().toString(36).slice(2)}`));
    // One insertion keeps several images in the order they were chosen.
    commit(insertBlock(selection(), placeholders.join('\n\n')));
    setUploading((n) => n + files.length);
    files.forEach((file, i) => void uploadOne(file, placeholders[i]));
  }

  function handlePaste(e: ClipboardEvent<HTMLTextAreaElement>) {
    const files = imageFiles(e.clipboardData.files);
    if (!files.length) return;
    e.preventDefault();
    uploadFiles(files);
  }

  function handleDrop(e: DragEvent<HTMLTextAreaElement>) {
    setDragging(false);
    const files = imageFiles(e.dataTransfer.files);
    if (!files.length) return;
    e.preventDefault();
    uploadFiles(files);
  }

  function handleDragOver(e: DragEvent<HTMLTextAreaElement>) {
    if (!Array.from(e.dataTransfer.items).some((item) => item.kind === 'file')) return;
    e.preventDefault();
    setDragging(true);
  }

  const remaining = maxLength - value.length;

  return (
    <div className={classNames('md-editor', dragging && 'md-editor--dragging')}>
      <div className="md-editor__toolbar" role="toolbar" aria-label="Formatting" aria-controls={id}>
        {TOOLBAR.map((group, i) => (
          <div className="md-editor__group" key={i}>
            {group.map((item) => (
              <button
                key={item.command}
                type="button"
                className={classNames('md-editor__tool', `md-editor__tool--${item.command}`)}
                title={item.shortcut ? `${item.title} (${isMac ? '⌘' : 'Ctrl+'}${item.shortcut.toUpperCase()})` : item.title}
                aria-label={item.title}
                // Keep the textarea's selection: a click would otherwise move focus first.
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => handleFormat(item.command)}
              >
                {item.label}
              </button>
            ))}
          </div>
        ))}
        <button
          type="button"
          className="md-editor__tool md-editor__tool--image"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => fileInput.current?.click()}
        >
          Add image
        </button>
        <input
          ref={fileInput}
          type="file"
          accept="image/png,image/jpeg,image/gif,image/webp"
          multiple
          hidden
          onChange={(e) => {
            uploadFiles(imageFiles(e.currentTarget.files));
            e.currentTarget.value = '';
          }}
        />
      </div>
      <textarea
        id={id}
        ref={textarea}
        className="field-control md-editor__input"
        value={value}
        maxLength={maxLength}
        placeholder={placeholder}
        onChange={(e) => onChange(e.currentTarget.value)}
        onKeyDown={handleKeyDown}
        onPaste={handlePaste}
        onDrop={handleDrop}
        onDragOver={handleDragOver}
        onDragLeave={() => setDragging(false)}
      />
      <div className="md-editor__footer">
        <span className="md-editor__status" role="status">
          {uploading > 0
            ? `Uploading ${uploading === 1 ? 'image' : `${uploading} images`}…`
            : 'Paste or drop images here. Markdown supported.'}
        </span>
        <span className={classNames('md-editor__count', remaining < 500 && 'md-editor__count--low')}>
          {value.length.toLocaleString()} / {maxLength.toLocaleString()}
        </span>
      </div>
      {uploadError && (
        <p className="md-editor__error" role="alert">
          {uploadError}
        </p>
      )}
    </div>
  );
}
