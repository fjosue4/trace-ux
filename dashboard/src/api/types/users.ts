export type Role = 'admin' | 'viewer';

export type CurrentUser = {
  /** Optional: servers older than Analyze do not send it. */
  id?: number;
  username: string;
  role: Role;
  /** Build version of the server, e.g. "v0.2.9". Optional: a server older than
   *  this field simply does not send it, and the sidebar hides the line. */
  version?: string;
};

export type User = {
  id: number;
  username: string;
  role: Role;
  created_at: number;
};

/** A browser, device and country someone has used the dashboard from. */
export type UserDevice = {
  browser: string;
  os: string;
  device: string;
  /** ISO code; empty when no trusted proxy reports one. */
  country: string;
  first_seen: number;
  last_seen: number;
};

export type TeamMember = User & {
  /** 0 until the account is used. */
  last_seen: number;
  /** Most recent first. */
  devices: UserDevice[];
};
