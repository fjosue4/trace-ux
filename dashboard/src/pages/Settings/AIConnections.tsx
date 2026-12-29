import { FormEvent, useEffect, useState } from 'react';
import { useLocation } from 'react-router-dom';
import { useUser } from '../../App';
import { api, Site } from '../../api';
import type { AIConfig, AIGrant } from '../../api/endpoints/ai';
import Badge from '../../components/ui/Badge';
import Button from '../../components/ui/Button';
import Card from '../../components/ui/Card';
import ConfirmDialog from '../../components/ui/ConfirmDialog';
import Notice from '../../components/ui/Notice';
import PageHeader from '../../components/ui/PageHeader';
import { Field, Input, Select } from '../../components/ui/fields';
import './AIConnections.scss';

const scopes = [
  ['sessions', 'Sessions and navigation'],
  ['logs', 'Log messages, errors and session IDs'],
  ['performance', 'Endpoint performance'],
  ['analytics', 'Daily session and page counts, visible site reports and counts'],
  ['tickets', 'Support conversations'],
  ['feedback', 'Customer feedback'],
];

const date = (seconds: number) => new Date(seconds * 1000).toLocaleString();

export function AuthorizeAI() {
  const { search } = useLocation();
  return (
    <main className="page ai-consent">
      <PageHeader title="Authorize AI access" />
      <AIConnections key={search} authorization={search.slice(1)} />
    </main>
  );
}

// The server validates the request again during approval. Only configured
// callbacks may be displayed or receive a response, including a denial.
function parseClient(query: string, clients: Extract<AIConfig, { enabled: true }>['clients'], endpoint: string) {
  const p = new URLSearchParams(query);
  const id = p.get('client_id');
  const state = p.get('state');
  if (!id || !state || !Object.prototype.hasOwnProperty.call(clients, id)) return null;
  const { name, redirect } = clients[id];
  if (
    [...p.keys()].some((key) => p.getAll(key).length !== 1) ||
    !redirect.startsWith('https://') || p.get('redirect_uri') !== redirect ||
    p.get('response_type') !== 'code' || p.get('code_challenge_method') !== 'S256' ||
    !/^[A-Za-z0-9_-]{43}$/.test(p.get('code_challenge') ?? '') ||
    (p.has('resource') && p.get('resource') !== endpoint) ||
    !['', 'traceux.read', 'traceux.read offline_access', 'offline_access traceux.read'].includes(p.get('scope') ?? '')
  ) return null;
  const deny = new URLSearchParams({ error: 'access_denied', state, iss: window.location.origin });
  return { name, redirect, deny: redirect + '?' + deny };
}

export function AIConnections({ authorization }: { authorization?: string }) {
  const { user } = useUser();
  const [config, setConfig] = useState<AIConfig>();
  const [sites, setSites] = useState<Site[]>([]);
  const [creating, setCreating] = useState(authorization !== undefined);
  const [secret, setSecret] = useState('');
  const [revoke, setRevoke] = useState<AIGrant>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const consent = authorization !== undefined;

  useEffect(() => {
    let active = true;
    async function load() {
      const settings = await api.aiConnections();
      const available = settings.enabled ? await api.listSites() : [];
      if (active) {
        setSites(available);
        setConfig(settings);
      }
    }
    load().catch(() => { if (active) setError('Could not load AI connections. Reload to try again.'); });
    return () => { active = false; };
  }, []);

  // Refresh grants after the provider finishes in another tab.
  useEffect(() => {
    if (consent || creating || secret || !config?.enabled) return;
    let active = true;
    const refresh = () => {
      api.aiConnections().then((next) => {
        if (active) setConfig(next);
      }).catch(() => { if (active) setError('Reload to refresh your connections.'); });
    };
    window.addEventListener('focus', refresh);
    return () => { active = false; window.removeEventListener('focus', refresh); };
  }, [consent, creating, secret, config?.enabled]);

  // Discard one-time credentials before a back/forward cache restore.
  useEffect(() => {
    const clearSecret = () => setSecret('');
    window.addEventListener('pagehide', clearSecret);
    return () => window.removeEventListener('pagehide', clearSecret);
  }, []);

  if (!config) return error ? <Notice tone="error" floating={false}>{error}</Notice> : null;
  if (!config.enabled) return (
    <Card className="ai-connections">
      <h3>AI connections</h3>
      <p className="small muted">Read-only MCP access is disabled on this server.
        {user.role === 'admin' && <> Set <code>TRACE_UX_AI_ORIGIN</code> to your public HTTPS origin to enable it.</>}
      </p>
    </Card>
  );

  const client = consent ? parseClient(authorization, config.clients, config.endpoint) : null;
  if (!user.id || (consent && !client) || config.endpoint !== window.location.origin + '/mcp') {
    return <Notice tone="error" floating={false}>Invalid connection request. Start again from your trusted connector on the configured TraceUX domain.</Notice>;
  }

  async function disconnect() {
    if (!revoke) return;
    setBusy(true);
    setError('');
    try {
      await api.revokeAIConnection(revoke.id);
      setConfig((c) => c?.enabled ? { ...c, grants: c.grants.filter((g) => g.id !== revoke.id) } : c);
      setRevoke(undefined);
    } catch {
      setRevoke(undefined);
      setError('Could not revoke this connection. Check your login and try again.');
    } finally {
      setBusy(false);
    }
  }

  const claudeParams = new URLSearchParams({
    modal: 'add-custom-connector', connectorName: 'TraceUX', connectorUrl: config.endpoint,
  });
  const siteLabel = (id: number) => sites.find((site) => site.id === id)?.name || 'Site #' + id;

  return (
    <Card className="ai-connections stack">
      <div className="row row--between row--wrap">
        <div className="row row--wrap">
          <h3>{client ? `Connect ${client.name} as ${user.username}` : 'AI connections'}</h3>
          <Badge tone="neutral">Read only</Badge>
        </div>
      </div>
      {client ? (
        <p className="small">Only approve a connection you started. You will return to <code>{client.redirect}</code>.</p>
      ) : !creating && !secret && (
        <div className="stack">
          <p className="small muted">Claude opens with TraceUX already filled in. Verify the server, then choose which sites and data Claude can read.</p>
          <div className="row row--wrap">
            <Button onClick={() => window.open('https://claude.ai/customize/connectors?' + claudeParams, '_blank', 'noopener,noreferrer')}>
              Connect with Claude
            </Button>
            <Button variant="secondary" onClick={() => setCreating(true)}>Create token</Button>
          </div>
          <details className="small">
            <summary>ChatGPT and other MCP clients</summary>
            <p>In ChatGPT, add a custom MCP server using this URL and select OAuth. Sign in to TraceUX to approve access. For clients that require a bearer credential, use Create token.</p>
            <CopyValue label="MCP server URL" value={config.endpoint} />
          </details>
        </div>
      )}
      {secret && (
        <div className="stack ai-connections__section">
          <Notice tone="warn">Copy this token now. It appears only once. Use it as a private bearer credential. Anyone with the token can read the selected data. Never paste it into chat.</Notice>
          <CopyValue label="Personal token" value={secret} />
          <div><Button size="sm" onClick={() => setSecret('')}>Done</Button></div>
        </div>
      )}
      {creating && (
        <GrantForm key={user.id} userId={user.id} sites={sites} authorization={authorization} client={client}
          onCancel={() => setCreating(false)}
          onCreated={(token) => {
            setCreating(false);
            setSecret(token);
            setError('');
            api.aiConnections().then(setConfig).catch(() => setError('Reload to see the new connection after saving your token.'));
          }} />
      )}
      {error && <Notice tone="error" floating={false}>{error}</Notice>}
      {!consent && !creating && !secret && config.grants.map((grant) => (
        <section className="ai-connections__section" key={grant.id}>
          <div className="row row--between row--wrap">
            <div>
              <strong>{grant.name}</strong> <span className="muted small">· {grant.client ? 'OAuth' : 'Personal token'}</span>
              <p className="small">{grant.sites.map(siteLabel).join(', ') || 'No remaining sites'} · {grant.scopes.join(', ')}</p>
              <p className="muted small">Created {date(grant.created)} · Expires {date(grant.expires)}</p>
            </div>
            <Button variant="dangerGhost" size="sm" disabled={busy} onClick={() => setRevoke(grant)}>Revoke</Button>
          </div>
          {grant.calls.length ? (
            <details className="small">
              <summary>Last used {date(grant.calls[0].at)} · Recent activity</summary>
              {grant.calls.map((call, i) => (
                <p key={i}>{date(call.at)} · <code>{call.tool}</code>{call.site > 0 && ' · ' + siteLabel(call.site)}</p>
              ))}
            </details>
          ) : <span className="small muted">No calls yet</span>}
        </section>
      ))}
      <ConfirmDialog open={!!revoke} title="Revoke connection?" confirmLabel="Revoke" busy={busy}
        description={<>This immediately stops future access for <strong>{revoke?.name}</strong>. Previously shared data stays with the provider.</>}
        onClose={() => setRevoke(undefined)} onConfirm={disconnect} />
    </Card>
  );
}

function CopyValue({ label, value }: { label: string; value: string }) {
  const [message, setMessage] = useState('Copy');
  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setMessage('Copied');
    } catch {
      setMessage('Select and copy manually');
    }
  }
  return (
    <div className="row row--wrap ai-connections__copy">
      <code aria-label={label}>{value}</code>
      <Button size="sm" variant="ghost" onClick={copy}>{message}</Button>
    </div>
  );
}

type FormProps = {
  userId: number;
  sites: Site[];
  client: ReturnType<typeof parseClient>;
  authorization?: string;
  onCancel: () => void;
  onCreated: (secret: string) => void;
};

function GrantForm({ userId, sites, client, authorization, onCancel, onCreated }: FormProps) {
  const [name, setName] = useState('');
  const [days, setDays] = useState('30');
  const [password, setPassword] = useState('');
  const [selected, setSelected] = useState<string[]>([]);
  const [allowed, setAllowed] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || (authorization !== undefined && !client)) return;
    setBusy(true);
    setError('');
    setPassword('');
    try {
      const result = await api.createAIConnection({
        user_id: userId, name: name.trim(), password, days: Number(days), sites: selected.map(Number), scopes: allowed, authorization,
      });
      if (client && 'redirect' in result && result.redirect.startsWith(client.redirect + '?')) {
        window.location.replace(result.redirect);
        return;
      }
      if (client || !('token' in result)) throw new Error('Unexpected connection response.');
      onCreated(result.token);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not create connection.');
      setBusy(false);
    }
  }

  return (
    <form className="stack ai-connections__section" onSubmit={submit}>
      <Notice tone="warn">
        The assistant can read selected data even while you are signed out, until expiry or revocation in Settings.
        Messages, URLs and logs may contain sensitive information. Only share data you trust this provider to handle.
      </Notice>
      {!client && <Field label="Connection name">
        <Input required maxLength={64} placeholder="My Claude connector" value={name} onChange={(e) => setName(e.target.value)} />
      </Field>}
      <Field label="Sites" hint="Select up to 100 sites. New sites are excluded.">
        <Select multiple ariaLabel="Sites" emptyLabel={sites.length ? 'Choose sites' : 'No sites available'} value={selected} onChange={setSelected}
          options={sites.map((s) => ({ value: String(s.id), label: s.name + ' (#' + s.id + ')' }))} />
      </Field>
      {selected.length > 0 && (
        <p className="small muted">
          Selected sites ({selected.length}/100) · {sites.filter((s) => selected.includes(String(s.id))).map((s) => s.name + ' (#' + s.id + ')').join(', ')}
        </p>
      )}
      <fieldset>
        <legend className="field-label">Allow access to</legend>
        {scopes.map(([scope, label]) => (
          <label key={scope} className="row small">
            <input type="checkbox" checked={allowed.includes(scope)} onChange={(e) =>
              setAllowed(e.target.checked ? [...allowed, scope] : allowed.filter((item) => item !== scope))} />
            {label}
          </label>
        ))}
      </fieldset>
      <Field label="Access duration">
        <Select ariaLabel="Access duration" value={days} onChange={setDays}
          options={['1', '7', '30', '90'].map((d) => ({ value: d, label: d === '1' ? '1 day' : d + ' days' }))} />
      </Field>
      <Field label="Confirm your TraceUX password">
        <Input type="password" required autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
      </Field>
      {error && <Notice tone="error" floating={false}>{error}</Notice>}
      <div className="row row--wrap">
        <Button type="submit" disabled={busy || !selected.length || selected.length > 100 || !allowed.length || !password || (!client && !name.trim())}>
          {busy ? 'Connecting…' : client ? 'Allow read-only access' : 'Generate token'}
        </Button>
        <Button variant="secondary" disabled={busy} onClick={() => client ? window.location.replace(client.deny) : onCancel()}>
          {client ? 'Deny' : 'Cancel'}
        </Button>
      </div>
    </form>
  );
}
