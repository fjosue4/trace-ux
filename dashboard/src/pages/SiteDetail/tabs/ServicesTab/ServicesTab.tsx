import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { api, LogSeverity, PerformanceKey, Service } from '../../../../api';
import Badge from '../../../../components/ui/Badge';
import Button from '../../../../components/ui/Button';
import Card from '../../../../components/ui/Card';
import ConfirmDialog from '../../../../components/ui/ConfirmDialog';
import EmptyState from '../../../../components/ui/EmptyState';
import Loading from '../../../../components/ui/Loading';
import Notice from '../../../../components/ui/Notice';
import Table from '../../../../components/ui/Table';
import { Icon } from '../../../../components/ui/Icon';
import { fmtTime } from '../../../../lib/format';
import { errorMessage, lastUsedLabel, ServiceUpdate } from './helpers';
import { AddServiceModal } from './subcomponents/AddServiceModal';
import { ServicePanel } from './subcomponents/ServicePanel';
import { SetupGuide } from './subcomponents/SetupGuide';

type Props = {
  siteId: number;
  siteUrl: string;
  isAdmin: boolean;
  siteSeverities: LogSeverity[];
  legacyPerformanceKeys: PerformanceKey[];
};

export function ServicesTab({ siteId, siteUrl, isAdmin, siteSeverities, legacyPerformanceKeys }: Props) {
  const [services, setServices] = useState<Service[] | null>(null);
  const [selectedId, setSelectedId] = useState<number | null>(null);
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState('');
  const [rotatedKey, setRotatedKey] = useState<{ serviceId: number; value: string } | null>(null);
  const [legacyKeys, setLegacyKeys] = useState<PerformanceKey[]>(legacyPerformanceKeys);
  const [legacyToRemove, setLegacyToRemove] = useState<PerformanceKey | null>(null);
  const [legacyBusy, setLegacyBusy] = useState(false);

  useEffect(() => {
    setLegacyKeys(legacyPerformanceKeys);
  }, [legacyPerformanceKeys]);

  async function load(select?: number) {
    try {
      const list = await api.listServices(siteId);
      setServices(list);
      setSelectedId((current) => {
        const wanted = select ?? current;
        return list.some((service) => service.id === wanted) ? (wanted as number) : (list[0]?.id ?? null);
      });
      setError('');
    } catch (e) {
      setError(errorMessage(e, "Couldn't load services."));
    }
  }

  useEffect(() => {
    setServices(null);
    setSelectedId(null);
    setRotatedKey(null);
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [siteId]);

  async function update(service: Service, changes: ServiceUpdate) {
    setError('');
    try {
      await api.updateService(siteId, service.id, changes);
      await load(service.id);
    } catch (e) {
      setError(errorMessage(e, "Couldn't save the service."));
      throw e;
    }
  }

  async function rotate(service: Service) {
    setError('');
    try {
      const result = await api.rotateServiceKey(siteId, service.id);
      setRotatedKey({ serviceId: service.id, value: result.api_key });
      await load(service.id);
    } catch (e) {
      setError(errorMessage(e, "Couldn't rotate the key."));
    }
  }

  async function revoke(service: Service) {
    setError('');
    try {
      await api.revokeServiceKey(siteId, service.id);
      if (rotatedKey?.serviceId === service.id) setRotatedKey(null);
      await load(service.id);
    } catch (e) {
      setError(errorMessage(e, "Couldn't revoke the key."));
    }
  }

  async function removeLegacyKey() {
    if (!legacyToRemove) return;
    setLegacyBusy(true);
    setError('');
    try {
      await api.deletePerformanceKey(siteId, legacyToRemove.id);
      setLegacyKeys((keys) => keys.filter((item) => item.id !== legacyToRemove.id));
      setLegacyToRemove(null);
    } catch (e) {
      setError(errorMessage(e, "Couldn't remove the legacy key."));
    } finally {
      setLegacyBusy(false);
    }
  }

  const selected = services?.find((service) => service.id === selectedId) ?? null;

  return (
    <div className="services-tab">
      {error && <Notice tone="error">{error}</Notice>}

      {services === null ? (
        <Loading />
      ) : services.length === 0 ? (
        <Card>
          <EmptyState
            title="Connect your first service"
            description="A service gets one key for sending logs and performance data from a backend, worker or web app."
            icon={<Icon name="code" size={20} />}
            action={
              isAdmin ? (
                <Button variant="primary" onClick={() => setAdding(true)}>
                  <Icon name="plus" size={13} /> Add service
                </Button>
              ) : undefined
            }
          />
          <SetupGuide />
        </Card>
      ) : (
        <div className="services-layout">
          <Card className="services-list-card">
            <div className="services-list-card__head">
              <div>
                <h2>
                  Services <span className="muted">{services.length}</span>
                </h2>
                <span className="muted small">
                  One revocable key per service for logs and <Link to="/performance">performance</Link>.
                </span>
              </div>
              {isAdmin && (
                <Button variant="primary" size="sm" onClick={() => setAdding(true)}>
                  <Icon name="plus" size={13} /> Add service
                </Button>
              )}
            </div>
            <Table headers={['Name', 'Key', 'Status', 'Last used']} headerClassNames={[undefined, 'col-fit services-col-key', 'col-fit', 'col-fit services-col-used']}>
              {services.map((service) => (
                <tr
                  key={service.id}
                  className={`is-clickable services-row${service.id === selectedId ? ' is-selected' : ''}`}
                  onClick={() => setSelectedId(service.id)}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter' || event.key === ' ') {
                      event.preventDefault();
                      setSelectedId(service.id);
                    }
                  }}
                  tabIndex={0}
                  aria-selected={service.id === selectedId}
                >
                  <td>
                    <span className="services-row__name">
                      {service.name}
                      {service.browser_logs && <span className="services-row__tag">Browser</span>}
                    </span>
                  </td>
                  <td className="col-fit services-col-key">
                    <code className="muted">{service.key_hint}</code>
                  </td>
                  <td className="col-fit">
                    <Badge tone={service.revoked_at ? 'danger' : 'accent'}>{service.revoked_at ? 'Revoked' : 'Active'}</Badge>
                  </td>
                  <td className="col-fit muted services-col-used">{lastUsedLabel(service)}</td>
                </tr>
              ))}
            </Table>
            <SetupGuide />
          </Card>

          {selected && (
            <ServicePanel
              key={selected.id}
              service={selected}
              isAdmin={isAdmin}
              siteUrl={siteUrl}
              siteSeverities={siteSeverities}
              newKey={rotatedKey?.serviceId === selected.id ? rotatedKey.value : null}
              onUpdate={update}
              onRotate={rotate}
              onRevoke={revoke}
            />
          )}
        </div>
      )}

      {legacyKeys.length > 0 && (
        <Card className="legacy-keys">
          <div className="legacy-keys__head">
            <strong>Legacy performance keys</strong>
            <span className="muted small">Site-level keys from before services. Move those backends to a service key, then remove these.</span>
          </div>
          <div className="legacy-keys__rows">
            {legacyKeys.map((key) => (
              <div className="legacy-keys__row" key={key.id}>
                <code>{key.key_hint}</code>
                <span className="muted small">
                  Created {fmtTime(key.created_at)} · {key.last_used_at ? `Last used ${fmtTime(key.last_used_at)}` : 'Never used'}
                </span>
                {isAdmin && (
                  <Button variant="dangerGhost" size="sm" onClick={() => setLegacyToRemove(key)}>
                    <Icon name="trash" size={13} /> Remove
                  </Button>
                )}
              </div>
            ))}
          </div>
        </Card>
      )}

      <AddServiceModal open={adding} siteId={siteId} siteUrl={siteUrl} onClose={() => setAdding(false)} onCreated={(serviceId) => load(serviceId)} />

      <ConfirmDialog
        open={legacyToRemove !== null}
        title="Remove legacy performance key?"
        description={`Any backend still using ${legacyToRemove?.key_hint ?? 'this key'} stops sending performance data.`}
        confirmLabel="Remove key"
        busy={legacyBusy}
        onConfirm={removeLegacyKey}
        onClose={() => setLegacyToRemove(null)}
      />
    </div>
  );
}
