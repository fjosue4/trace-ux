import { useState } from 'react';
import { Announcement } from '../../api';
import { useUser } from '../../App';
import { fmtTime } from '../../lib/format';
import { markdownToPlainText } from '../../lib/markdown';
import PageHeader from '../../components/ui/PageHeader';
import Button from '../../components/ui/Button';
import Card from '../../components/ui/Card';
import Badge from '../../components/ui/Badge';
import EmptyState from '../../components/ui/EmptyState';
import Loading from '../../components/ui/Loading';
import Modal from '../../components/ui/Modal';
import Notice from '../../components/ui/Notice';
import FilterPanel from '../../components/ui/FilterPanel';
import { Select } from '../../components/ui/fields';
import EngagementModal from './subcomponents/EngagementModal';
import AnnouncementPreview from './subcomponents/AnnouncementPreview';
import AnnouncementEditorModal from './subcomponents/AnnouncementEditorModal';
import { useAnnouncements } from './hooks/useAnnouncements';
import { useAnnouncementEditor } from './hooks/useAnnouncementEditor';
import './Announcements.scss';

export default function Announcements() {
  const { user } = useUser();
  const [engaging, setEngaging] = useState<Announcement | null>(null);
  const [previewing, setPreviewing] = useState<Announcement | null>(null);
  const { sites, siteId, setSiteId, items, filter, setFilter, error, busy, shown, load, action } = useAnnouncements();
  const editor = useAnnouncementEditor({ sites, defaultSiteId: siteId, onSaved: load });

  return (
    <main className="page announcements-page">
      <PageHeader
        title="Announcements"
        subtitle="Publish feature releases, maintenance notices, and product news to your visitors."
        actions={user.role === 'admin' ? <Button onClick={() => editor.open()} disabled={sites.length === 0}>New announcement</Button> : undefined}
      />
      <FilterPanel title="Filter announcements">
        <Select
          ariaLabel="Site"
          value={String(siteId || '')}
          onChange={(v) => setSiteId(v ? Number(v) : null)}
          options={[{ value: '', label: 'All sites' }, ...sites.map((s) => ({ value: String(s.id), label: s.name }))]}
        />
        <Select
          ariaLabel="Status"
          value={filter}
          onChange={setFilter}
          options={['all', 'draft', 'published', 'archived'].map((v) => ({ value: v, label: v[0].toUpperCase() + v.slice(1) }))}
        />
      </FilterPanel>
      {error && <Notice tone="error">{error}</Notice>}
      {items === null ? (
        <Loading />
      ) : shown.length === 0 ? (
        <EmptyState title="Nothing announced yet" description="Create a draft, preview the message, then publish it when you're ready." />
      ) : (
        <div className="announcement-grid">
          {shown.map((a) => (
            <Card key={a.id} className="announcement-card">
              <button
                type="button"
                className="announcement-card__preview"
                onClick={() => setPreviewing(a)}
                aria-label={`Preview ${a.title}`}
              >
                <div className="announcement-card__top">
                  <div>
                    <span className="announcement-kicker">
                      {[a.site_name, a.release_label || 'Announcement'].filter(Boolean).join(' · ')}
                    </span>
                    <h2>{a.title}</h2>
                  </div>
                  <Badge tone={a.status === 'published' ? 'accent' : 'neutral'}>{a.status}</Badge>
                </div>
                <p className="announcement-card__excerpt">{a.summary || markdownToPlainText(a.body) || 'No announcement details yet.'}</p>
                <span className="announcement-card__preview-label">Open formatted preview →</span>
              </button>
              <button type="button" className="announcement-stats" onClick={() => setEngaging(a)}>
                <span>{a.reads} reads</span>
                <span>{a.reactions} likes</span>
                <span>{a.comments} comments</span>
                <span>{a.published_at ? fmtTime(a.published_at) : `Updated ${fmtTime(a.updated_at)}`}</span>
              </button>
              {user.role === 'admin' && (
                <div className="announcement-actions">
                  <Button size="sm" variant="secondary" onClick={() => editor.open(a)}>Edit</Button>
                  {a.status !== 'published' && (
                    <Button size="sm" onClick={() => action(a, 'publish')} disabled={busy}>Publish</Button>
                  )}
                  {a.status === 'published' && (
                    <Button size="sm" variant="secondary" onClick={() => action(a, 'archive')} disabled={busy}>Archive</Button>
                  )}
                  <Button size="sm" variant="dangerGhost" onClick={() => action(a, 'delete')} disabled={busy}>Delete</Button>
                </div>
              )}
            </Card>
          ))}
        </div>
      )}
      <EngagementModal announcement={engaging} onClose={() => setEngaging(null)} />
      <Modal
        className="announcement-preview-modal"
        open={previewing !== null}
        onClose={() => setPreviewing(null)}
        title="Announcement preview"
        footer={<Button variant="secondary" onClick={() => setPreviewing(null)}>Close</Button>}
      >
        {previewing && (
          <div className="announcement-full-preview">
            <div className="announcement-full-preview__meta">
              <span>Visitor view</span>
              <Badge tone={previewing.status === 'published' ? 'accent' : 'neutral'}>{previewing.status}</Badge>
            </div>
            <AnnouncementPreview
              title={previewing.title}
              releaseLabel={previewing.release_label}
              summary={previewing.summary}
              body={previewing.body}
              linkUrl={previewing.link_url}
            />
          </div>
        )}
      </Modal>

      <AnnouncementEditorModal editor={editor} />
    </main>
  );
}
