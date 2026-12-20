import { TeamMember } from '../../../api';

export type UserActivityModalProps = {
  open: boolean;
  user: TeamMember;
  onClose: () => void;
};
