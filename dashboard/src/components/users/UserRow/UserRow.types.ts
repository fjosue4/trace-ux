import { TeamMember } from '../../../api';

export type UserRowProps = {
  user: TeamMember;
  currentUsername: string;
  onEvent: (message: string, tone: 'success' | 'error') => void;
  onChanged: () => void;
};
