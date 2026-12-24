import styles from './sharedStyles.module.css';

/** Role-named class strings backed by sharedStyles.module.css. */
export const sharedStyles = {
  secondaryAction: styles.secondaryAction,
  dangerAction: styles.dangerAction,
  modalCloseButton: styles.modalCloseButton,
} as const;

/** Union of all available shared style role names. */
export type SharedStyleName = keyof typeof sharedStyles;
