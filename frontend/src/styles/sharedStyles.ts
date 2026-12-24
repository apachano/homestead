import styles from './sharedStyles.module.css';

/** Role-named class strings backed by sharedStyles.module.css. */
export const sharedStyles = {
  primaryAction: styles.primaryAction,
  secondaryAction: styles.secondaryAction,
  dangerAction: styles.dangerAction,
  modalCloseButton: styles.modalCloseButton,
  modalBackdrop: styles.modalBackdrop,
  modalBackdropTop: styles.modalBackdropTop,
  modalDialog: styles.modalDialog,
  modalHeader: styles.modalHeader,
  modalActions: styles.modalActions,
  eyebrow: styles.eyebrow,
  calloutNotice: styles.calloutNotice,
  calloutDanger: styles.calloutDanger,
  calloutInfo: styles.calloutInfo,
  fieldError: styles.fieldError,
} as const;

/** Union of all available shared style role names. */
export type SharedStyleName = keyof typeof sharedStyles;
