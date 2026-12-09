import { FormEvent, useEffect, useState } from 'react';
import { api } from '../../../../../api';
import Button from '../../../../../components/ui/Button';
import Modal from '../../../../../components/ui/Modal';
import Switch from '../../../../../components/ui/Switch';
import { Field, Input } from '../../../../../components/ui/fields';
import { InlineSpinner } from '../../../../../components/ui/Loading';
import { errorMessage, parseOrigins } from '../helpers';
import { KeyReveal } from './KeyReveal';

type Props = {
  open: boolean;
  siteId: number;
  siteUrl: string;
  onClose: () => void;
  onCreated: (serviceId: number) => void;
};

export function AddServiceModal({ open, siteId, siteUrl, onClose, onCreated }: Props) {
  const [name, setName] = useState('');
  const [browserLogs, setBrowserLogs] = useState(false);
  const [origins, setOrigins] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [created, setCreated] = useState<{ name: string; key: string } | null>(null);

  useEffect(() => {
    if (!open) return;
    setName('');
    setBrowserLogs(false);
    setOrigins('');
    setError('');
    setCreated(null);
  }, [open]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!name.trim()) {
      setError('Enter a service name.');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const result = await api.createService(
        siteId,
        name.trim(),
        browserLogs ? { browser_logs: true, browser_origins: parseOrigins(origins) } : undefined,
      );
      setCreated({ name: result.service.name, key: result.api_key });
      onCreated(result.service.id);
    } catch (e) {
      setError(errorMessage(e, "Couldn't create the service."));
    } finally {
      setBusy(false);
    }
  }

  if (created) {
    return (
      <Modal
        open={open}
        onClose={onClose}
        title={`${created.name} is ready`}
        footer={<Button variant="primary" onClick={onClose}>Done</Button>}
      >
        <p className="muted small service-modal__lead">Use this key for logs and performance from {created.name}.</p>
        <KeyReveal value={created.key} />
      </Modal>
    );
  }

  return (
    <Modal
      open={open}
      onClose={busy ? () => {} : onClose}
      title="Add service"
      footer={
        <>
          <Button variant="secondary" type="button" onClick={onClose} disabled={busy}>Cancel</Button>
          <Button variant="primary" type="submit" form="add-service-form" disabled={busy}>
            {busy ? <InlineSpinner /> : 'Create service'}
          </Button>
        </>
      }
    >
      <form id="add-service-form" className="service-modal" onSubmit={submit}>
        <Field label="Service name" hint={error || 'A backend, worker or web app that sends logs or performance data.'}>
          <Input
            value={name}
            onChange={(event) => {
              setName(event.target.value);
              setError('');
            }}
            placeholder="billing-api"
            maxLength={100}
            autoFocus
            aria-invalid={Boolean(error)}
          />
        </Field>
        <div className="service-modal__toggle">
          <div>
            <span className="field-label">Browser logs</span>
            <span className="field-hint">Let web pages send logs with this key.</span>
          </div>
          <Switch checked={browserLogs} onChange={setBrowserLogs} label={browserLogs ? 'On' : 'Off'} />
        </div>
        {browserLogs && (
          <Field label="Allowed origins" hint={`Leave blank to allow only ${siteUrl || "this site's URL"}. The key is visible in the page, so treat it as public.`}>
            <Input
              value={origins}
              onChange={(event) => setOrigins(event.target.value)}
              placeholder="https://app.example.com, https://other.example.com"
            />
          </Field>
        )}
      </form>
    </Modal>
  );
}
