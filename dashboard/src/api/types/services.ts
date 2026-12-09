import { LogSeverity } from './logs';

export type Service = {
  id: number;
  site_id: number;
  name: string;
  key_hint: string;
  inherit_severities: boolean;
  severities: LogSeverity[];
  /** Web pages may send logs with this key (CORS). Off unless an admin opts in. */
  browser_logs: boolean;
  /** Origins allowed to send browser logs; empty means the site's URL. */
  browser_origins: string[];
  created_at: number;
  last_used_at: number;
  revoked_at: number;
};

export type ServiceKeyResponse = {
  service: Service;
  api_key: string;
};
