const DNS_LABEL_PATTERN = /^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/;
const DNS_LABEL_ERROR = 'Use a lowercase DNS label with 1-32 characters';

/** Minimum password length enforced across first-run setup and password changes. */
export const MIN_PASSWORD_LENGTH = 10;

/**
 * Validates a lowercase DNS label shared by app names, local domains, and server names.
 * @param value - Candidate DNS label.
 * @returns `null` when valid, otherwise a user-facing validation message.
 */
function validateDnsLabel(value: string): string | null {
  return DNS_LABEL_PATTERN.test(value) ? null : DNS_LABEL_ERROR;
}

/**
 * Validates an application identifier used in Compose project names and URLs.
 * @param value - Candidate application name.
 * @returns `null` when valid, otherwise a user-facing validation message.
 */
export function validateAppName(value: string): string | null {
  return validateDnsLabel(value);
}

/**
 * Validates a lowercase DNS label used as an app's local hostname.
 * @param value - Candidate hostname label without the `.local` suffix.
 * @returns `null` when valid, otherwise a user-facing validation message.
 */
export function validateDomain(value: string): string | null {
  return validateDnsLabel(value);
}

/**
 * Validates the server hostname label shown in the setup flow.
 * @param value - Candidate server name.
 * @returns `null` when valid, otherwise a user-facing validation message.
 */
export function validateServerName(value: string): string | null {
  return validateDnsLabel(value);
}

/**
 * Validates a TCP port number.
 * @param value - Candidate integer port.
 * @returns `null` for ports from 1 through 65535, otherwise a validation message.
 */
export function validatePort(value: number): string | null {
  return Number.isInteger(value) && value >= 1 && value <= 65535
    ? null
    : 'Port must be between 1 and 65535';
}
