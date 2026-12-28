import { createSignal, onCleanup, onMount, type Accessor } from 'solid-js';

import { isUpdateProgressEvent, type UpdateProgressEvent } from '@/types/updateTypes';

const SSE_RECONNECT_DELAY_MS = 2000;

/**
 * Subscribes to /api/updates/events and exposes the latest validated progress event.
 * @returns An accessor returning the latest update progress event, if any.
 */
export function useUpdateStream(): Accessor<UpdateProgressEvent | undefined> {
  const [latestEvent, setLatestEvent] = createSignal<UpdateProgressEvent | undefined>(undefined);

  onMount((): void => {
    if (typeof EventSource === 'undefined') return;
    let source: EventSource | undefined;
    let reconnectTimer: number | undefined;
    let isDisposed = false;

    const connect = (): void => {
      if (isDisposed) return;
      source = new EventSource('/api/updates/events');
      source.onmessage = (message: MessageEvent<string>): void => {
        try {
          const parsed: unknown = JSON.parse(message.data);
          if (isUpdateProgressEvent(parsed)) {
            setLatestEvent(parsed);
          } else if (import.meta.env.DEV) {
            console.warn('Dropped invalid update progress SSE frame', parsed);
          }
        } catch (parseError) {
          if (import.meta.env.DEV) {
            console.warn('Failed to parse update progress SSE frame', parseError);
          }
        }
      };
      source.onerror = (): void => {
        if (source?.readyState === EventSource.CLOSED && !isDisposed) {
          if (reconnectTimer !== undefined) window.clearTimeout(reconnectTimer);
          reconnectTimer = window.setTimeout(connect, SSE_RECONNECT_DELAY_MS);
        }
      };
    };

    connect();

    onCleanup((): void => {
      isDisposed = true;
      if (reconnectTimer !== undefined) window.clearTimeout(reconnectTimer);
      source?.close();
    });
  });

  return latestEvent;
}
