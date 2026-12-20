export type SetPasswordModalProps = {
  open: boolean;
  username: string;
  onClose: () => void;
  onSave: (password: string) => Promise<void>;
};
