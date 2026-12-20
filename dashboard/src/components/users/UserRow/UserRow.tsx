import { Role } from '../../../api';
import { deviceDetail, deviceIcon } from '../../../lib/device';
import { fmtDate, fmtLocalDateTime, fmtRelative, formatCountry } from '../../../lib/format';
import { Select, SelectOption } from '../../ui/fields';
import Badge from '../../ui/Badge';
import ConfirmDialog from '../../ui/ConfirmDialog';
import { Icon } from '../../ui/Icon';
import SetPasswordModal from '../SetPasswordModal';
import UserActivityModal from '../UserActivityModal';
import { useUserRow } from './hooks/useUserRow';
import { UserRowProps } from './UserRow.types';
import './UserRow.scss';

export const ROLE_OPTIONS: SelectOption[] = [
  { value: 'viewer', label: 'Viewer' },
  { value: 'admin', label: 'Admin' },
];

// The server notes activity at most once a minute, so anything this recent
// means the person has TraceUX open right now.
const ACTIVE_WITHIN_S = 5 * 60;

// One team member: who they are, what they may do, and when and from where
// they last used TraceUX. Passwords and deletion open dialogs so a row never
// changes shape.
export default function UserRow({ user, currentUsername, onEvent, onChanged }: UserRowProps) {
  const { dialog, openDialog, closeDialog, deleting, resetPassword, changeRole, remove } = useUserRow({
    user,
    onEvent,
    onChanged,
  });
  const isCurrentUser = user.username.toLowerCase() === currentUsername.toLowerCase();
  const latest = user.devices[0];
  const others = user.devices.length - 1;
  const isActive = user.last_seen > 0 && Date.now() / 1000 - user.last_seen < ACTIVE_WITHIN_S;

  return (
    <tr className="user-row">
      <td className="user-row__user">
        <div className="user-row__identity">
          <span className="user-row__avatar" aria-hidden="true">{user.username.charAt(0).toUpperCase()}</span>
          <div className="cell-stack">
            <span className="cell-stack__main user-row__name" title={user.username}>
              <span>{user.username}</span>
              {isCurrentUser && <Badge tone="neutral">You</Badge>}
            </span>
            <span className="cell-stack__sub">Added {fmtDate(user.created_at)}</span>
          </div>
        </div>
      </td>
      <td className="user-row__role">
        <Select
          className="user-row__role-select"
          ariaLabel={`Role for ${user.username}${isCurrentUser ? ' (your own role cannot be changed)' : ''}`}
          value={user.role}
          options={ROLE_OPTIONS}
          disabled={isCurrentUser}
          onChange={(v) => changeRole(v as Role)}
        />
      </td>
      <td className="user-row__seen">
        {user.last_seen ? (
          <span className={isActive ? 'user-row__active' : undefined} title={fmtLocalDateTime(user.last_seen)}>
            {isActive ? 'Active now' : fmtRelative(user.last_seen)}
          </span>
        ) : (
          <span className="muted">No activity yet</span>
        )}
      </td>
      <td className="user-row__device">
        {latest ? (
          <div className="cell-stack">
            <span className="cell-stack__main user-row__plain">
              <Icon name={deviceIcon(latest.device)} size={14} /> {latest.browser}
              {others > 0 && (
                <button
                  type="button"
                  className="user-row__more"
                  onClick={() => openDialog('activity')}
                  aria-label={`Show all ${user.devices.length} places ${user.username} signs in from`}
                >
                  +{others} more
                </button>
              )}
            </span>
            <span className="cell-stack__sub">{deviceDetail(latest.device, latest.os)}</span>
          </div>
        ) : (
          <span className="muted">—</span>
        )}
      </td>
      <td className="user-row__location">
        {latest?.country ? (
          formatCountry(latest.country)
        ) : (
          <span className="muted" title={latest ? 'Location unavailable' : undefined}>—</span>
        )}
      </td>
      <td className="user-row__actions">
        <button
          type="button"
          className="icon-btn"
          onClick={() => openDialog('password')}
          aria-label={`Set password for ${user.username}`}
          title="Set password"
        >
          <Icon name="lock" size={15} />
        </button>
        <button
          type="button"
          className="icon-btn icon-btn--danger"
          disabled={isCurrentUser}
          onClick={() => openDialog('delete')}
          aria-label={`Delete ${user.username}`}
          title={isCurrentUser ? 'You cannot delete the account you are signed in with' : 'Delete user'}
        >
          <Icon name="trash" size={15} />
        </button>
        <SetPasswordModal
          open={dialog === 'password'}
          username={user.username}
          onClose={closeDialog}
          onSave={resetPassword}
        />
        <UserActivityModal open={dialog === 'activity'} user={user} onClose={closeDialog} />
        <ConfirmDialog
          open={dialog === 'delete'}
          title={`Delete "${user.username}"?`}
          description="Their dashboard access ends immediately. Sites and recordings are not affected."
          confirmLabel="Delete user"
          busy={deleting}
          onConfirm={remove}
          onClose={closeDialog}
        />
      </td>
    </tr>
  );
}
