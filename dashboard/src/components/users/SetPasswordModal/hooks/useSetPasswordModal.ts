import { FormEvent, useState } from 'react';
import { SetPasswordModalProps } from '../SetPasswordModal.types';

export function useSetPasswordModal({ onClose, onSave }: Pick<SetPasswordModalProps, 'onClose' | 'onSave'>) {
  const [password, setPassword] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  function close() {
    if (busy) return;
    setPassword('');
    setError('');
    onClose();
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (password.length < 8) {
      setError('Password needs at least 8 characters.');
      return;
    }
    setBusy(true);
    setError('');
    try {
      await onSave(password);
      setPassword('');
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not set the password.');
    } finally {
      setBusy(false);
    }
  }

  return { password, setPassword, error, busy, close, submit };
}
