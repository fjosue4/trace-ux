import { useState } from 'react';
import { api, Role } from '../../../../api';
import { UserRowProps } from '../UserRow.types';

type Dialog = 'password' | 'delete' | 'activity' | null;

export function useUserRow({ user, onEvent, onChanged }: Pick<UserRowProps, 'user' | 'onEvent' | 'onChanged'>) {
  const [dialog, setDialog] = useState<Dialog>(null);
  const [deleting, setDeleting] = useState(false);

  // Throws on failure so the dialog can show the reason beside the field.
  async function resetPassword(password: string) {
    await api.updateUser(user.id, { password });
    onEvent(`Password changed. ${user.username} has been signed out.`, 'success');
    onChanged();
  }

  async function changeRole(role: Role) {
    if (role === user.role) return;
    try {
      await api.updateUser(user.id, { role });
      onEvent(`${user.username} is now ${role === 'admin' ? 'an admin' : 'a viewer'}.`, 'success');
    } catch (e) {
      onEvent(e instanceof Error ? e.message : 'Could not change role.', 'error');
    }
    onChanged();
  }

  async function remove() {
    setDeleting(true);
    try {
      await api.deleteUser(user.id);
      onEvent('User deleted.', 'success');
      onChanged();
    } catch (e) {
      onEvent(e instanceof Error ? e.message : 'Could not delete user.', 'error');
      setDialog(null);
    } finally {
      setDeleting(false);
    }
  }

  return {
    dialog,
    openDialog: setDialog,
    closeDialog: () => setDialog(null),
    deleting,
    resetPassword,
    changeRole,
    remove,
  };
}
