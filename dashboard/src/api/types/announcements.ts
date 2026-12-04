export type AnnouncementAppearance = {
  theme?: 'light' | 'dark';
  button_bg?: string; button_text?: string; button_label?: string; panel_bg?: string;
  panel_text?: string; accent?: string; action_bg?: string; action_text?: string;
  radius?: number; max_width?: number;
};

export type AnnouncementStatus = 'draft' | 'published' | 'archived';
export type Announcement = {
  id: number; site_id: number; site_name?: string; title: string; summary: string; body: string;
  release_label: string; link_url: string; internal_headers?: Record<string, string>; status: AnnouncementStatus; published_at: number;
  created_at: number; updated_at: number; reactions: number; comments: number; reads: number;
};

// An image uploaded into an announcement body. `url` is absolute (built from
// TRACE_UX_PUBLIC_URL or the request), so the body can store it as-is and the
// widget loads it from TraceUX rather than from the customer's domain.
export type AnnouncementImage = {
  key: string;
  url: string;
  mime: string;
  width: number;
  height: number;
  created_at: number;
};

export type AnnouncementEngagementEntry = {
  id: number;
  visitor_key: string;
  user_id?: string;
  body?: string;
  created_at: number;
};

export type AnnouncementEngagement = {
  // Absent from servers built before reads were attributed to visitors.
  reads?: AnnouncementEngagementEntry[];
  reactions: AnnouncementEngagementEntry[];
  comments: AnnouncementEngagementEntry[];
};
