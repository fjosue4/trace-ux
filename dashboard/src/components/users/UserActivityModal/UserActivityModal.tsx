import { deviceDetail, deviceIcon } from '../../../lib/device';
import { fmtDate, fmtLocalDateTime, fmtRelative, formatCountry } from '../../../lib/format';
import { Icon } from '../../ui/Icon';
import Modal from '../../ui/Modal';
import { UserActivityModalProps } from './UserActivityModal.types';
import './UserActivityModal.scss';

// Every device and country one person has used TraceUX from.
export default function UserActivityModal({ open, user, onClose }: UserActivityModalProps) {
  return (
    <Modal open={open} onClose={onClose} title={`Where ${user.username} signs in from`} className="user-activity-modal">
      <ul className="user-activity">
        {user.devices.map((d) => (
          <li key={[d.browser, d.os, d.device, d.country].join('|')} className="user-activity__item">
            <Icon name={deviceIcon(d.device)} size={18} />
            <div className="cell-stack">
              <span className="cell-stack__main">{d.browser} · {deviceDetail(d.device, d.os)}</span>
              <span className="cell-stack__sub">{d.country ? formatCountry(d.country) : 'Location unavailable'}</span>
            </div>
            <div className="cell-stack user-activity__when">
              <span className="cell-stack__main" title={fmtLocalDateTime(d.last_seen)}>{fmtRelative(d.last_seen)}</span>
              <span className="cell-stack__sub">First seen {fmtDate(d.first_seen)}</span>
            </div>
          </li>
        ))}
      </ul>
    </Modal>
  );
}
