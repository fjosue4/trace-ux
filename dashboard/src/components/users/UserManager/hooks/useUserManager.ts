import { useEffect, useState } from 'react';
import { api, Role, TeamMember } from '../../../../api';

export function useUserManager() {
  const [users, setUsers] = useState<TeamMember[] | null>(null);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [adding, setAdding] = useState(false);

  async function load() {
    try {
      // Whoever used TraceUX last comes first; unused accounts keep their order
      // at the end.
      setUsers((await api.listUsers()).sort((a, b) => b.last_seen - a.last_seen));
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Could not load users.');
    }
  }
  useEffect(() => {
    load();
  }, []);

  function onEvent(message: string, tone: 'success' | 'error') {
    if (tone === 'error') {
      setError(message);
      setNotice('');
    } else {
      setNotice(message);
      setError('');
      setTimeout(() => setNotice(''), 2500);
    }
  }

  async function create(username: string, password: string, role: Role) {
    await api.createUser(username, password, role);
    onEvent(`User "${username}" created.`, 'success');
    setAdding(false);
    load();
  }

  return { users, error, notice, adding, setAdding, load, onEvent, create };
}
