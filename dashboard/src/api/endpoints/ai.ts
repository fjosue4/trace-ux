import { request } from '../client';

export type AIGrant = {
  id: string;
  name: string;
  client: string;
  created: number;
  expires: number;
  sites: number[];
  scopes: string[];
  calls: { tool: string; site: number; at: number }[];
};

export type AIConfig = { grants: AIGrant[]; secure_cookies: boolean } & (
  | { enabled: false }
  | { enabled: true; can_disable: boolean; endpoint: string; clients: Record<string, { name: string; redirect: string }> }
);

type GrantRequest = {
  user_id: number;
  name: string;
  password: string;
  days: number;
  sites: number[];
  scopes: string[];
  authorization?: string;
};

const headers = { 'X-TraceUX-AI': '1' };

export const aiEndpoints = {
  setAIEnabled: (enabled: boolean) =>
    request<{ enabled: boolean }>('/api/ai/settings', {
      method: 'PUT', headers, body: JSON.stringify({ enabled }), redirect: 'error',
    }),
  aiConnections: () => request<AIConfig>('/api/ai'),
  createAIConnection: (grant: GrantRequest) =>
    request<{ token: string } | { redirect: string }>('/api/ai', {
      method: 'POST',
      headers,
      body: JSON.stringify(grant),
      redirect: 'error',
    }),
  revokeAIConnection: (id: string) =>
    request<{ ok: true }>(`/api/ai/${encodeURIComponent(id)}`, { method: 'DELETE', headers }),
};
