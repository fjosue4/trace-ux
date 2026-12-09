import { useEffect, useState } from 'react';
import { LogSeverity, Service } from '../../../../../api';
import Badge from '../../../../../components/ui/Badge';
import Button from '../../../../../components/ui/Button';
import Card from '../../../../../components/ui/Card';
import ConfirmDialog from '../../../../../components/ui/ConfirmDialog';
import Switch from '../../../../../components/ui/Switch';
import { Field, Input, Select } from '../../../../../components/ui/fields';
import { fmtTime } from '../../../../../lib/format';
import { lastUsedLabel, parseOrigins, ServiceUpdate, severityOptions } from '../helpers';
import { KeyReveal } from './KeyReveal';

type Props = {
  service: Service;
  isAdmin: boolean;
  siteUrl: string;
  siteSeverities: LogSeverity[];
  newKey: string | null;
  onUpdate: (service: Service, update: ServiceUpdate) => Promise<void>;
  onRotate: (service: Service) => Promise<void>;
  onRevoke: (service: Service) => Promise<void>;
};

export function ServicePanel({ service, isAdmin, siteUrl, siteSeverities, newKey, onUpdate, onRotate, onRevoke }: Props) {
  const [name, setName] = useState(service.name);
  const [inherit, setInherit] = useState(service.inherit_severities);
  const [severities, setSeverities] = useState<LogSeverity[]>(service.severities);
  const [browserLogs, setBrowserLogs] = useState(service.browser_logs);
  const [origins, setOrigins] = useState(service.browser_origins.join(', '));
  const [saving, setSaving] = useState(false);
  const [confirm, setConfirm] = useState<'rotate' | 'revoke' | null>(null);
  const [confirmBusy, setConfirmBusy] = useState(false);

  const reset = () => {
    setName(service.name);
    setInherit(service.inherit_severities);
    setSeverities(service.severities);
    setBrowserLogs(service.browser_logs);
    setOrigins(service.browser_origins.join(', '));
  };
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(reset, [service]);

  const effective = inherit ? siteSeverities : severities;
  const dirty =
    name.trim() !== service.name ||
    inherit !== service.inherit_severities ||
    JSON.stringify(severities) !== JSON.stringify(service.severities) ||
    browserLogs !== service.browser_logs ||
    JSON.stringify(parseOrigins(origins)) !== JSON.stringify(service.browser_origins);
  const revoked = Boolean(service.revoked_at);

  async function save() {
    setSaving(true);
    try {
      await onUpdate(service, {
        name: name.trim(),
        inherit_severities: inherit,
        severities,
        browser_logs: browserLogs,
        browser_origins: parseOrigins(origins),
      });
    } catch {
      // The tab shows the error; keep the edits so they can be fixed.
    } finally {
      setSaving(false);
    }
  }

  async function runConfirmed() {
    if (!confirm) return;
    setConfirmBusy(true);
    try {
      await (confirm === 'rotate' ? onRotate(service) : onRevoke(service));
    } finally {
      setConfirmBusy(false);
      setConfirm(null);
    }
  }

  return (
    <Card className="service-panel">
      <div className="service-panel__head">
        <div>
          <h3>{service.name}</h3>
          <span className="muted small">Created {fmtTime(service.created_at)}</span>
        </div>
        <Badge tone={revoked ? 'danger' : 'accent'}>{revoked ? 'Revoked' : 'Active'}</Badge>
      </div>

      <section className="service-panel__section">
        <h4>General</h4>
        <Field label="Service name">
          <Input value={name} onChange={(event) => setName(event.target.value)} disabled={!isAdmin} maxLength={100} />
        </Field>
      </section>

      <section className="service-panel__section">
        <div className="service-panel__section-head">
          <h4>Log levels</h4>
          <Switch
            checked={inherit}
            disabled={!isAdmin}
            onChange={(value) => {
              if (!value && inherit) setSeverities(siteSeverities);
              setInherit(value);
            }}
            label="Use site levels"
          />
        </div>
        <Select
          multiple
          value={effective}
          disabled={!isAdmin || inherit}
          emptyLabel="No levels selected"
          options={severityOptions}
          onChange={(value) => setSeverities(value as LogSeverity[])}
        />
        <span className="field-hint">
          {inherit ? `Following this site: ${effective.join(', ') || 'none'}.` : 'Custom levels for this service.'}
        </span>
      </section>

      <section className="service-panel__section">
        <div className="service-panel__section-head">
          <h4>Browser logs</h4>
          <Switch checked={browserLogs} disabled={!isAdmin} onChange={setBrowserLogs} label={browserLogs ? 'On' : 'Off'} />
        </div>
        {browserLogs ? (
          <>
            <Input
              value={origins}
              onChange={(event) => setOrigins(event.target.value)}
              disabled={!isAdmin}
              placeholder="https://app.example.com"
              aria-label="Allowed origins"
            />
            <span className="field-hint">
              Web pages on these origins can send logs. Leave blank to allow only {siteUrl || "this site's URL"}. The key is
              visible in the page, so treat it as public.
            </span>
          </>
        ) : (
          <span className="field-hint">This key only works from servers and scripts.</span>
        )}
      </section>

      {isAdmin && dirty && (
        <div className="service-panel__save">
          <Button variant="secondary" size="sm" onClick={reset} disabled={saving}>Discard</Button>
          <Button variant="primary" size="sm" onClick={save} disabled={saving || !name.trim()}>
            {saving ? 'Saving…' : 'Save changes'}
          </Button>
        </div>
      )}

      <section className="service-panel__section">
        <h4>Key</h4>
        <dl className="service-panel__facts">
          <dt>Key</dt>
          <dd><code>{service.key_hint}</code></dd>
          <dt>Last used</dt>
          <dd>{lastUsedLabel(service)}</dd>
          {revoked && (
            <>
              <dt>Revoked</dt>
              <dd>{fmtTime(service.revoked_at)}</dd>
            </>
          )}
        </dl>
        {newKey && <KeyReveal value={newKey} />}
        {isAdmin && (
          <div className="service-panel__key-actions">
            <Button variant="secondary" size="sm" onClick={() => (revoked ? onRotate(service) : setConfirm('rotate'))}>
              {revoked ? 'Generate new key' : 'Rotate key'}
            </Button>
            {!revoked && (
              <Button variant="dangerGhost" size="sm" onClick={() => setConfirm('revoke')}>Revoke key</Button>
            )}
          </div>
        )}
      </section>

      <ConfirmDialog
        open={confirm !== null}
        title={confirm === 'rotate' ? `Rotate the ${service.name} key?` : `Revoke the ${service.name} key?`}
        description={
          confirm === 'rotate'
            ? 'A new key is issued and the current one stops working right away. Update every place that uses it.'
            : 'The key stops working right away and anything using it can no longer send logs or performance data. You can generate a new key later.'
        }
        confirmLabel={confirm === 'rotate' ? 'Rotate key' : 'Revoke key'}
        busy={confirmBusy}
        onConfirm={runConfirmed}
        onClose={() => setConfirm(null)}
      />
    </Card>
  );
}
