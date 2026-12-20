import Button from '../../ui/Button';
import Modal from '../../ui/Modal';
import Notice from '../../ui/Notice';
import { Field, Input } from '../../ui/fields';
import { useSetPasswordModal } from './hooks/useSetPasswordModal';
import { SetPasswordModalProps } from './SetPasswordModal.types';

export default function SetPasswordModal({ open, username, onClose, onSave }: SetPasswordModalProps) {
  const { password, setPassword, error, busy, close, submit } = useSetPasswordModal({ onClose, onSave });

  return (
    <Modal open={open} onClose={close} title={`Set password for ${username}`} footer={(
      <>
        <Button variant="secondary" type="button" onClick={close} disabled={busy}>
          Cancel
        </Button>
        <Button type="submit" form="set-password-form" disabled={busy}>
          {busy ? 'Saving…' : 'Set password'}
        </Button>
      </>
    )}>
      <form id="set-password-form" className="stack" onSubmit={submit}>
        <p className="muted small">This signs {username} out everywhere.</p>
        <Field label="New password" hint="Minimum 8 characters">
          <Input
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoFocus
            autoComplete="new-password"
            disabled={busy}
          />
        </Field>
        {error && <Notice tone="error">{error}</Notice>}
      </form>
    </Modal>
  );
}
