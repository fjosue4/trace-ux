import { request } from '../client';
import { Announcement, AnnouncementEngagement, AnnouncementImage } from '../types/announcements';

export const announcementsEndpoints = {
  listAnnouncements: (siteId: number | null) => request<Announcement[]>(`/api/announcements${siteId ? `?site_id=${siteId}` : ''}`),
  createAnnouncement: (input: Partial<Announcement> & { site_id: number; title: string }) => request<Announcement>('/api/announcements', { method: 'POST', body: JSON.stringify(input) }),
  updateAnnouncement: (id: number, input: Partial<Announcement>) => request<{ ok: boolean }>(`/api/announcements/${id}`, { method: 'PATCH', body: JSON.stringify(input) }),
  publishAnnouncement: (id: number) => request<{ ok: boolean }>(`/api/announcements/${id}/publish`, { method: 'POST' }),
  archiveAnnouncement: (id: number) => request<{ ok: boolean }>(`/api/announcements/${id}/archive`, { method: 'POST' }),
  deleteAnnouncement: (id: number) => request<{ ok: boolean }>(`/api/announcements/${id}`, { method: 'DELETE' }),
  getAnnouncementEngagement: (id: number) => request<AnnouncementEngagement>(`/api/announcements/${id}/engagement`),
  // Raw bytes, like the widget icon: the server decides the format by decoding.
  uploadAnnouncementImage: (siteId: number, image: Blob) =>
    request<AnnouncementImage>(`/api/sites/${siteId}/announcement-images`, {
      method: 'POST',
      body: image,
      headers: { 'Content-Type': 'application/octet-stream' },
    }),
  deleteAnnouncementComment: (id: number) => request<{ ok: boolean }>(`/api/announcements/comments/${id}`, { method: 'DELETE' }),
};
