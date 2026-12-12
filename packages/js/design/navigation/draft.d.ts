/** Use inside NavigationProtection. Change scope when the draft owner changes. */
export declare function useUnsavedNavigation(options: {
  scope: string | null;
  dirty: boolean;
  busy: boolean;
  title: string;
  description: string;
}): {
  open: boolean;
  title: string;
  description: string;
  pending: boolean;
  confirmLabel: string;
  cancelLabel: string;
  onCancel: () => void;
  onConfirm: () => void;
};
