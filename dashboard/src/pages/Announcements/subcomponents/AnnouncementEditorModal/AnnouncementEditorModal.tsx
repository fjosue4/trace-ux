import { useEffect, useId, useMemo, useState } from 'react';
import Modal from '../../../../components/ui/Modal';
import Button from '../../../../components/ui/Button';
import Badge from '../../../../components/ui/Badge';
import Notice from '../../../../components/ui/Notice';
import ConfirmDialog from '../../../../components/ui/ConfirmDialog';
import { Field, Input, Select } from '../../../../components/ui/fields';
import { findImages, removeImage, updateImage } from '../../../../lib/markdownEdit';
import { AnnouncementEditor } from '../../hooks/useAnnouncementEditor';
import AnnouncementPreview from '../AnnouncementPreview';
import MarkdownEditor from '../MarkdownEditor';
import PostImages from '../PostImages';
import InternalHeadersEditor from '../InternalHeadersEditor';
import './AnnouncementEditorModal.scss';

const BODY_MAX = 10000;

type Props = { editor: AnnouncementEditor };

/** The modal for writing, saving and publishing one announcement. */
export default function AnnouncementEditorModal({ editor }: Props) {
  const { editing, form, patch, sites, busy, uploading, isDirty, error } = editor;
  const [confirmingDiscard, setConfirmingDiscard] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const bodyId = useId();
  const images = useMemo(() => findImages(form.body), [form.body]);

  const isNew = editing === 'new';
  const status = editing && editing !== 'new' ? editing.status : null;
  const siteName = sites.find((site) => site.id === form.site_id)?.name;
  const canSave = !busy && !uploading && !!form.site_id && !!form.title.trim();
  const headersInUse = form.internal_headers.filter((row) => row.key.trim()).length;

  // Opened for a post that already uses headers, closed otherwise; after that
  // it is the user's to toggle, so clearing the last key does not collapse it.
  useEffect(() => {
    if (editing) setAdvancedOpen(headersInUse > 0);
  }, [editing]);

  function requestClose() {
    if (busy) return;
    if (isDirty) setConfirmingDiscard(true);
    else editor.close();
  }

  const saveHint = uploading
    ? 'Waiting for images to finish uploading…'
    : !form.site_id
      ? 'Choose a site to continue.'
      : !form.title.trim()
        ? 'Add a title to continue.'
        : status === 'published'
          ? 'Changes go live as soon as you update.'
          : 'Visitors see it only after you publish.';

  return (
    <>
      <Modal
        className="announcement-editor-modal"
        open={editing !== null}
        onClose={requestClose}
        title={isNew ? 'New announcement' : 'Edit announcement'}
        footer={
          <>
            <span className="announcement-editor__save-hint">{saveHint}</span>
            <Button variant="ghost" onClick={requestClose} disabled={busy}>
              Cancel
            </Button>
            {status === 'published' ? (
              <Button onClick={() => editor.save(false)} disabled={!canSave}>
                {busy ? 'Updating…' : 'Update live announcement'}
              </Button>
            ) : (
              <>
                <Button variant="secondary" onClick={() => editor.save(false)} disabled={!canSave}>
                  {busy ? 'Saving…' : 'Save draft'}
                </Button>
                <Button onClick={() => editor.save(true)} disabled={!canSave}>
                  {busy ? 'Publishing…' : 'Publish'}
                </Button>
              </>
            )}
          </>
        }
      >
        <div className="announcement-editor">
          <div className="announcement-editor__main">
            {error && <Notice tone="error">{error}</Notice>}

            {isNew && sites.length > 1 ? (
              <Field label="Site" hint="The site can’t be changed after the draft is created.">
                <Select
                  ariaLabel="Announcement site"
                  value={form.site_id ? String(form.site_id) : ''}
                  onChange={(value) => patch({ site_id: value ? Number(value) : null })}
                  options={[{ value: '', label: 'Choose a site' }, ...sites.map((site) => ({ value: String(site.id), label: site.name }))]}
                />
              </Field>
            ) : (
              <p className="announcement-editor__site">
                Posting to <strong>{siteName ?? 'this site'}</strong>
                {status && <Badge tone={status === 'published' ? 'accent' : 'neutral'}>{status}</Badge>}
              </p>
            )}

            <Field label="Title">
              <Input
                className="announcement-editor__title"
                value={form.title}
                maxLength={160}
                onChange={(e) => patch({ title: e.currentTarget.value })}
                placeholder="What’s new?"
                autoFocus={isNew}
              />
            </Field>

            <div className="announcement-editor__field">
              <label className="field-label" htmlFor={bodyId}>
                Details
              </label>
              <MarkdownEditor
                id={bodyId}
                value={form.body}
                maxLength={BODY_MAX}
                placeholder="Explain the update. Paste a screenshot to show it."
                onChange={(body) => patch({ body })}
                onUploadImage={editor.uploadImage}
              />
            </div>

            <PostImages
              images={images}
              onResize={(image, size) => patch({ body: updateImage(form.body, image, { size }) })}
              onAltChange={(image, alt) => patch({ body: updateImage(form.body, image, { alt }) })}
              onRemove={(image) => patch({ body: removeImage(form.body, image) })}
            />

            <div className="announcement-editor__row">
              <Field label="Release label">
                <Input value={form.release_label} maxLength={60} onChange={(e) => patch({ release_label: e.currentTarget.value })} placeholder="v2.4 · Maintenance" />
              </Field>
              <Field label="“Learn more” link">
                <Input type="url" value={form.link_url} maxLength={500} onChange={(e) => patch({ link_url: e.currentTarget.value })} placeholder="https://…" />
              </Field>
            </div>

            <Field label="Feed summary (optional)" hint="Shown in the updates list. Leave empty to use the first lines of the details.">
              <textarea
                className="field-control announcement-editor__summary"
                value={form.summary}
                maxLength={300}
                onChange={(e) => patch({ summary: e.currentTarget.value })}
                placeholder="A one-line overview."
              />
            </Field>

            <details className="announcement-editor__advanced" open={advancedOpen} onToggle={(e) => setAdvancedOpen(e.currentTarget.open)}>
              <summary>
                Advanced: internal headers
                {headersInUse > 0 && <Badge tone="quiet">{headersInUse}</Badge>}
              </summary>
              <InternalHeadersEditor rows={form.internal_headers} onChange={editor.patchHeader} onAdd={editor.addHeader} onRemove={editor.removeHeader} />
            </details>
          </div>

          <aside className="announcement-editor__aside" aria-label="Visitor preview">
            <span className="announcement-editor__aside-title">What visitors see</span>
            <AnnouncementPreview
              showFeedItem
              title={form.title}
              releaseLabel={form.release_label}
              summary={form.summary}
              body={form.body}
              linkUrl={form.link_url}
            />
          </aside>
        </div>
      </Modal>

      <ConfirmDialog
        open={confirmingDiscard}
        title="Discard changes?"
        description="You have unsaved changes to this announcement. Discarding them can’t be undone."
        confirmLabel="Discard changes"
        onConfirm={() => {
          setConfirmingDiscard(false);
          editor.close();
        }}
        onClose={() => setConfirmingDiscard(false)}
      />
    </>
  );
}
