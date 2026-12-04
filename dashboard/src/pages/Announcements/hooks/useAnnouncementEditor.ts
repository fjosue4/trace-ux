import { useMemo, useState } from 'react';
import { Announcement, api, Site } from '../../../api';
import { ImageUploadError, prepareImageForUpload } from '../../../lib/imageUpload';

export type AnnouncementHeaderRow = { key: string; value: string };

export type AnnouncementForm = {
  site_id: number | null;
  title: string;
  summary: string;
  body: string;
  release_label: string;
  link_url: string;
  internal_headers: AnnouncementHeaderRow[];
};

const emptyHeader = (): AnnouncementHeaderRow => ({ key: '', value: '' });

const blank: AnnouncementForm = {
  site_id: null,
  title: '',
  summary: '',
  body: '',
  release_label: '',
  link_url: '',
  internal_headers: [emptyHeader()],
};

function headerRows(headers?: Record<string, string>): AnnouncementHeaderRow[] {
  const rows = Object.entries(headers || {}).map(([key, value]) => ({ key, value }));
  return rows.length ? rows : [emptyHeader()];
}

function headerMap(rows: AnnouncementHeaderRow[]): Record<string, string> {
  return rows.reduce<Record<string, string>>((out, row) => {
    const key = row.key.trim();
    if (key) out[key] = row.value;
    return out;
  }, {});
}

function formFor(item: Announcement): AnnouncementForm {
  return {
    site_id: item.site_id,
    title: item.title,
    summary: item.summary,
    body: item.body,
    release_label: item.release_label,
    link_url: item.link_url,
    internal_headers: headerRows(item.internal_headers),
  };
}

type Options = {
  sites: Site[];
  /** The site the list is filtered to; a new draft starts there. */
  defaultSiteId: number | null;
  onSaved: () => Promise<unknown>;
};

/** Owns the announcement being written: its form, saving, publishing and image uploads. */
export function useAnnouncementEditor({ sites, defaultSiteId, onSaved }: Options) {
  const [editing, setEditing] = useState<Announcement | 'new' | null>(null);
  const [form, setForm] = useState<AnnouncementForm>(blank);
  const [initial, setInitial] = useState<AnnouncementForm>(blank);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  // Saving mid-upload would store the "Uploading image…" placeholder.
  const [uploading, setUploading] = useState(0);

  const isDirty = useMemo(() => JSON.stringify(form) !== JSON.stringify(initial), [form, initial]);

  function open(item?: Announcement) {
    // With a single site there is nothing to choose, so the picker is skipped.
    const siteId = defaultSiteId ?? (sites.length === 1 ? sites[0].id : null);
    const next = item ? formFor(item) : { ...blank, site_id: siteId, internal_headers: [emptyHeader()] };
    setEditing(item || 'new');
    setForm(next);
    setInitial(next);
    setError('');
  }

  function close() {
    setEditing(null);
    setError('');
  }

  function patch(changes: Partial<AnnouncementForm>) {
    setForm((current) => ({ ...current, ...changes }));
  }

  async function save(publish: boolean) {
    if (!form.site_id || !form.title.trim() || !editing || uploading) return;
    setBusy(true);
    setError('');
    try {
      const payload = {
        title: form.title,
        summary: form.summary,
        body: form.body,
        release_label: form.release_label,
        link_url: form.link_url.trim(),
        internal_headers: headerMap(form.internal_headers),
      };
      let id: number;
      if (editing === 'new') {
        id = (await api.createAnnouncement({ ...payload, site_id: form.site_id })).id;
      } else {
        await api.updateAnnouncement(editing.id, payload);
        id = editing.id;
      }
      if (publish) await api.publishAnnouncement(id);
      setEditing(null);
      await onSaved();
    } catch {
      // The form stays open with everything the user wrote.
      setError(publish ? 'Could not publish the announcement. Check the fields and try again.' : 'Could not save the announcement. Check the fields and try again.');
    } finally {
      setBusy(false);
    }
  }

  /** Uploads an image for the draft's site and returns its URL. */
  async function uploadImage(file: File): Promise<string> {
    if (!form.site_id) throw new ImageUploadError('Choose a site before adding images.');
    setUploading((n) => n + 1);
    try {
      const prepared = await prepareImageForUpload(file);
      const image = await api.uploadAnnouncementImage(form.site_id, prepared);
      return image.url;
    } finally {
      setUploading((n) => n - 1);
    }
  }

  function patchHeader(index: number, changes: Partial<AnnouncementHeaderRow>) {
    setForm((current) => ({
      ...current,
      internal_headers: current.internal_headers.map((header, i) => (i === index ? { ...header, ...changes } : header)),
    }));
  }

  function addHeader() {
    setForm((current) => ({ ...current, internal_headers: [...current.internal_headers, emptyHeader()] }));
  }

  function removeHeader(index: number) {
    setForm((current) => {
      const next = current.internal_headers.filter((_, i) => i !== index);
      return { ...current, internal_headers: next.length ? next : [emptyHeader()] };
    });
  }

  return {
    editing,
    form,
    isDirty,
    error,
    busy,
    uploading: uploading > 0,
    sites,
    open,
    close,
    patch,
    save,
    uploadImage,
    patchHeader,
    addHeader,
    removeHeader,
  };
}

export type AnnouncementEditor = ReturnType<typeof useAnnouncementEditor>;
