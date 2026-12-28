import { createSignal, Show, type JSX } from 'solid-js';

import { useFocusTrap } from '@/hooks/useFocusTrap';
import { deployApp } from '@/services/apiClient';
import { sharedStyles } from '@/styles/sharedStyles';
import { getErrorMessage } from '@/utils/errors';
import { validateAppName, validateDomain, validatePort } from '@/utils/formValidators';
import styles from '@/App.module.css';

/** Callbacks required by the Compose deployment dialog. */
interface DeployModalProps {
  readonly onClose: () => void;
  readonly onDeployed: () => void;
}

/** Field-level validation messages displayed inline in DeployModal. */
interface DeployFieldErrors {
  readonly appName?: string | undefined;
  readonly domain?: string | undefined;
  readonly port?: string | undefined;
  readonly compose?: string | undefined;
}

/**
 * Collects and submits a Compose project for deployment with inline validation errors.
 * @param props - Close and post-deployment refresh callbacks.
 * @returns The deployment modal dialog element.
 */
export function DeployModal(props: DeployModalProps): JSX.Element {
  const [appName, setAppName] = createSignal('');
  const [domain, setDomain] = createSignal('');
  const [port, setPort] = createSignal(8080);
  const [compose, setCompose] = createSignal('');
  const [fieldErrors, setFieldErrors] = createSignal<DeployFieldErrors>({});
  const [submitError, setSubmitError] = createSignal('');
  const [isDeploying, setIsDeploying] = createSignal(false);

  const handleClose = (): void => {
    if (isDeploying()) return;
    props.onClose();
  };
  const setDialogElement = useFocusTrap(handleClose);

  /** Clears a single field's validation message when the user edits that input. */
  const clearFieldError = (field: keyof DeployFieldErrors): void => {
    setFieldErrors((current) => ({ ...current, [field]: undefined }));
    setSubmitError('');
  };

  /** Validates all deployment fields and submits the Compose request. */
  const handleDeploy = async (): Promise<void> => {
    const nextErrors: DeployFieldErrors = {
      appName: validateAppName(appName()) ?? undefined,
      domain: validateDomain(domain()) ?? undefined,
      port: validatePort(port()) ?? undefined,
      compose: compose().trim() ? undefined : 'Compose YAML is required',
    };
    setFieldErrors(nextErrors);
    if (nextErrors.appName || nextErrors.domain || nextErrors.port || nextErrors.compose) {
      return;
    }
    setSubmitError('');
    setIsDeploying(true);
    try {
      await deployApp(appName(), domain(), port(), compose());
      props.onClose();
      props.onDeployed();
    } catch (deployError) {
      setSubmitError(getErrorMessage(deployError, 'Deployment failed'));
    } finally {
      setIsDeploying(false);
    }
  };

  const handleSubmit = (event: SubmitEvent): void => {
    event.preventDefault();
    void handleDeploy();
  };

  return (
    <div
      class={sharedStyles.modalBackdrop}
      onClick={(event) => event.target === event.currentTarget && handleClose()}
    >
      <section
        ref={setDialogElement}
        class={styles.modal}
        role="dialog"
        aria-modal="true"
        aria-labelledby="deploy-title"
        tabindex="-1"
      >
        <div class={styles.cardHeader}>
          <h2 id="deploy-title">Deploy Compose Stack</h2>
          <button
            type="button"
            class={sharedStyles.modalCloseButton}
            aria-label="Close"
            disabled={isDeploying()}
            onClick={handleClose}
          >
            ×
          </button>
        </div>
        <form onSubmit={handleSubmit} novalidate>
          <label>
            App name
            <input
              value={appName()}
              disabled={isDeploying()}
              aria-invalid={Boolean(fieldErrors().appName)}
              aria-describedby={fieldErrors().appName ? 'deploy-app-name-error' : undefined}
              onInput={(event) => {
                setAppName(event.currentTarget.value);
                clearFieldError('appName');
              }}
              placeholder="nginx"
            />
            <Show when={fieldErrors().appName}>
              <span id="deploy-app-name-error" class={sharedStyles.fieldError} role="alert">
                {fieldErrors().appName}
              </span>
            </Show>
          </label>
          <label>
            Local domain
            <input
              value={domain()}
              disabled={isDeploying()}
              aria-invalid={Boolean(fieldErrors().domain)}
              aria-describedby={fieldErrors().domain ? 'deploy-domain-error' : undefined}
              onInput={(event) => {
                setDomain(event.currentTarget.value);
                clearFieldError('domain');
              }}
              placeholder="portal"
            />
            <Show when={fieldErrors().domain}>
              <span id="deploy-domain-error" class={sharedStyles.fieldError} role="alert">
                {fieldErrors().domain}
              </span>
            </Show>
          </label>
          <label>
            Loopback port
            <input
              type="number"
              value={port()}
              disabled={isDeploying()}
              aria-invalid={Boolean(fieldErrors().port)}
              aria-describedby={fieldErrors().port ? 'deploy-port-error' : undefined}
              onInput={(event) => {
                setPort(Number(event.currentTarget.value));
                clearFieldError('port');
              }}
            />
            <Show when={fieldErrors().port}>
              <span id="deploy-port-error" class={sharedStyles.fieldError} role="alert">
                {fieldErrors().port}
              </span>
            </Show>
          </label>
          <label>
            docker-compose.yml
            <textarea
              value={compose()}
              disabled={isDeploying()}
              aria-invalid={Boolean(fieldErrors().compose)}
              aria-describedby={fieldErrors().compose ? 'deploy-compose-error' : undefined}
              onInput={(event) => {
                setCompose(event.currentTarget.value);
                clearFieldError('compose');
              }}
              rows={12}
            />
            <Show when={fieldErrors().compose}>
              <span id="deploy-compose-error" class={sharedStyles.fieldError} role="alert">
                {fieldErrors().compose}
              </span>
            </Show>
          </label>
          <Show when={submitError()}>
            <div class={sharedStyles.calloutDanger} role="alert">
              {submitError()}
            </div>
          </Show>
          <div class={sharedStyles.modalActions}>
            <button
              type="button"
              class={sharedStyles.secondaryAction}
              disabled={isDeploying()}
              onClick={handleClose}
            >
              Cancel
            </button>
            <button type="submit" class={sharedStyles.primaryAction} disabled={isDeploying()}>
              {isDeploying() ? 'Deploying...' : 'Deploy'}
            </button>
          </div>
        </form>
      </section>
    </div>
  );
}
