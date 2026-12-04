import { useEffect, useMemo, useState } from 'react';
import { Announcement, api, Site } from '../../../api';

/** Owns the announcement list: sites, filters, loading and the card actions. */
export function useAnnouncements() {
  const [sites, setSites] = useState<Site[]>([]);
  const [siteId, setSiteId] = useState<number | null>(null);
  const [items, setItems] = useState<Announcement[] | null>(null);
  const [filter, setFilter] = useState('all');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const load = () => api.listAnnouncements(siteId).then(setItems).catch(() => setError('Could not load announcements.'));

  useEffect(() => {
    api.listSites().then(setSites).catch(() => setError('Could not load sites.'));
  }, []);

  useEffect(() => {
    setItems(null);
    load();
  }, [siteId]);

  const shown = useMemo(() => (items || []).filter((a) => filter === 'all' || a.status === filter), [items, filter]);

  async function action(a: Announcement, kind: 'publish' | 'archive' | 'delete') {
    setBusy(true);
    try {
      if (kind === 'publish') await api.publishAnnouncement(a.id);
      else if (kind === 'archive') await api.archiveAnnouncement(a.id);
      else await api.deleteAnnouncement(a.id);
      await load();
    } catch {
      setError(`Could not ${kind} the announcement.`);
    } finally {
      setBusy(false);
    }
  }

  return {
    sites,
    siteId,
    setSiteId,
    items,
    filter,
    setFilter,
    error,
    busy,
    shown,
    load,
    action,
  };
}
