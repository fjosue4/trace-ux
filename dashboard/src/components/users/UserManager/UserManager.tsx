import { motion } from 'motion/react';
import { fadeUp } from '../../../lib/motion';
import Button from '../../ui/Button';
import Notice from '../../ui/Notice';
import Table from '../../ui/Table';
import { Icon } from '../../ui/Icon';
import UserRow from '../UserRow';
import AddUserModal from '../AddUserModal';
import { useUserManager } from './hooks/useUserManager';
import { UserManagerProps } from './UserManager.types';
import './UserManager.scss';

// Admin-only team management, embedded in Settings. The server enforces admin
// rights and protects the last admin; this component mirrors those rules.
export default function UserManager({ currentUsername }: UserManagerProps) {
  const { users, error, notice, adding, setAdding, load, onEvent, create } = useUserManager();

  return (
    <motion.div className="user-manager" variants={fadeUp} initial="hidden" animate="visible">
      <div className="user-manager__head">
        <div>
          <h3>
            Team
            {users && <span className="user-manager__count">{users.length}</span>}
          </h3>
          <p className="muted small">
            Admins manage users and sites; viewers can only browse. Changing a role or password signs that person out.
          </p>
        </div>
        <Button size="sm" onClick={() => setAdding(true)}>
          <Icon name="plus" size={13} />
          Add user
        </Button>
      </div>

      {notice && <Notice tone="success">{notice}</Notice>}
      {error && <Notice tone="error">{error}</Notice>}

      <AddUserModal open={adding} onClose={() => setAdding(false)} onCreate={create} />

      {users === null ? (
        <Notice tone="info">Loading users…</Notice>
      ) : (
        <Table
          className="users-table"
          fixed
          widths={['28%', '14%', '15%', '20%', '14%', '9%']}
          headers={['User', 'Role', 'Last seen', 'Device', 'Location', '']}
        >
          {users.map((u) => (
            <UserRow key={u.id} user={u} currentUsername={currentUsername} onEvent={onEvent} onChanged={load} />
          ))}
        </Table>
      )}
    </motion.div>
  );
}
