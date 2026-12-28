import type { ContainerOperation, ContainerTelemetry } from '@/types/containerTypes';

/** Live aggregate status derived for an imported Compose project from its containers. */
export type ImportedStackStatus = 'running' | 'stopped' | 'partial' | 'updating' | 'unknown';

/**
 * Computes an imported Compose project's runtime status from its live containers.
 * @param containers - Containers belonging to the imported project.
 * @param pending - In-flight container operations keyed by container ID.
 * @returns Aggregate status suitable for dashboard and modal badges.
 */
export function deriveImportedStatus(
  containers: readonly ContainerTelemetry[],
  pending: Readonly<Record<string, ContainerOperation>>,
): ImportedStackStatus {
  if (containers.length === 0) return 'unknown';
  const hasUpdating = containers.some(
    (container) => container.update_in_progress === true || pending[container.id] === 'updating',
  );
  if (hasUpdating) return 'updating';
  const runningCount = containers.filter((container) => container.status === 'running').length;
  if (runningCount === containers.length) return 'running';
  if (runningCount === 0) return 'stopped';
  return 'partial';
}
