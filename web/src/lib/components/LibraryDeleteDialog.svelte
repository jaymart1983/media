<script lang="ts">
  import { apiFetch } from '@mwap/ui';

  let {
    open = false,
    libraryItemId = '',
    title = '',
    mediaType = 'movie',
    tvToken = '',
    dark = false,
    onClose,
    onCompleted
  }: {
    open: boolean;
    libraryItemId: string;
    title: string;
    mediaType: 'movie' | 'tv';
    tvToken?: string;
    dark?: boolean;
    onClose: () => void;
    onCompleted: (action: 'redownload' | 'unmonitor', message: string) => void;
  } = $props();

  let busyAction = $state<'redownload' | 'unmonitor' | null>(null);
  let errorMsg = $state('');

  async function reqJSON<T>(
    url: string,
    init?: { method?: string; body?: string; headers?: Record<string, string> }
  ): Promise<T> {
    if (tvToken) {
      const res = await fetch(url, {
        ...init,
        headers: {
          'Content-Type': 'application/json',
          Authorization: `Bearer ${tvToken}`,
          ...(init?.headers || {})
        }
      });
      if (!res.ok) {
        const txt = await res.text().catch(() => '');
        throw new Error(txt || `HTTP ${res.status}`);
      }
      return (await res.json()) as T;
    }
    return apiFetch<T>(url, init);
  }

  async function runAction(action: 'redownload' | 'unmonitor') {
    if (!libraryItemId || busyAction) return;
    busyAction = action;
    errorMsg = '';
    try {
      const path =
        action === 'redownload'
          ? `/api/library/${encodeURIComponent(libraryItemId)}/redownload`
          : `/api/library/${encodeURIComponent(libraryItemId)}/unmonitor-delete`;
      await reqJSON(path, { method: 'POST' });
      const msg =
        action === 'redownload'
          ? `Blocklisted previous release & queued re-download for ${title}`
          : `Deleted & un-monitored ${title}`;
      onCompleted(action, msg);
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Action failed';
    } finally {
      busyAction = null;
    }
  }

  function handleKeydown(e: KeyboardEvent) {
    if (!open) return;
    if (e.key === 'Escape' || e.key === 'Backspace') {
      e.preventDefault();
      e.stopPropagation();
      if (!busyAction) onClose();
      return;
    }
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      const btns = Array.from(
        document.querySelectorAll<HTMLElement>('.lib-del-dialog [data-tv-focusable]:not([disabled])')
      );
      if (btns.length === 0) return;
      e.preventDefault();
      e.stopPropagation();
      const idx = btns.indexOf(document.activeElement as HTMLElement);
      const step = e.key === 'ArrowDown' || e.key === 'ArrowRight' ? 1 : -1;
      const next = idx < 0 ? 0 : (idx + step + btns.length) % btns.length;
      btns[next]?.focus({ preventScroll: true });
    }
  }

  $effect(() => {
    if (open) {
      errorMsg = '';
      busyAction = null;
      requestAnimationFrame(() => {
        const first = document.querySelector<HTMLElement>('.lib-del-dialog [data-tv-focusable]:not([disabled])');
        first?.focus({ preventScroll: true });
      });
    }
  });
</script>

<svelte:window onkeydown={handleKeydown} />

{#if open}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div
    class="lib-del-backdrop"
    class:lib-del-dark={dark}
    role="dialog"
    aria-modal="true"
    aria-label={`Delete ${title}`}
    tabindex={-1}
    onclick={(e) => {
      if (e.target === e.currentTarget && !busyAction) onClose();
    }}
  >
    <div class="lib-del-dialog">
      <div class="lib-del-header">
        <div class="lib-del-icon" aria-hidden="true">
          <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <polyline points="3 6 5 6 21 6" />
            <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
            <line x1="10" y1="11" x2="10" y2="17" />
            <line x1="14" y1="11" x2="14" y2="17" />
          </svg>
        </div>
        <div style="min-width:0;">
          <h3 class="lib-del-title">Remove {mediaType === 'tv' ? 'Episode' : 'Movie'}</h3>
          <p class="lib-del-subtitle">{title}</p>
        </div>
      </div>

      {#if errorMsg}
        <p class="lib-del-error">{errorMsg}</p>
      {/if}

      <div class="lib-del-choices">
        <button
          type="button"
          class="lib-del-choice lib-del-choice-redownload"
          disabled={Boolean(busyAction)}
          data-tv-focusable
          onclick={() => void runAction('redownload')}
        >
          <span class="lib-del-choice-title">
            {busyAction === 'redownload' ? 'Blocklisting & Queuing…' : '↻ Re-download'}
          </span>
          <span class="lib-del-choice-desc">
            Delete file, blocklist this NZB release, and immediately download the best alternate release.
          </span>
        </button>

        <button
          type="button"
          class="lib-del-choice lib-del-choice-unmonitor"
          disabled={Boolean(busyAction)}
          data-tv-focusable
          onclick={() => void runAction('unmonitor')}
        >
          <span class="lib-del-choice-title">
            {busyAction === 'unmonitor' ? 'Deleting & Un-monitoring…' : '✕ Un-monitor & Delete'}
          </span>
          <span class="lib-del-choice-desc">
            Delete file from disk and stop monitoring so it will not auto-download again.
          </span>
        </button>
      </div>

      <div class="lib-del-footer">
        <button
          type="button"
          class="lib-del-cancel"
          disabled={Boolean(busyAction)}
          data-tv-focusable
          onclick={onClose}
        >
          Cancel
        </button>
      </div>
    </div>
  </div>
{/if}

<style>
  .lib-del-backdrop {
    position: fixed;
    inset: 0;
    z-index: 125;
    background: rgba(2, 6, 23, 0.78);
    backdrop-filter: blur(6px);
    display: grid;
    place-items: center;
    padding: 1rem;
  }

  .lib-del-dialog {
    width: min(470px, 95vw);
    background: var(--bg-elevated, #0f172a);
    color: var(--text, #f8fafc);
    border: 1px solid rgba(148, 163, 184, 0.22);
    border-radius: 16px;
    padding: 1.25rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
    box-shadow: 0 24px 60px rgba(0, 0, 0, 0.55);
  }

  .lib-del-dark .lib-del-dialog {
    background: #0b1120;
    color: #f8fafc;
    border-color: rgba(148, 163, 184, 0.25);
  }

  .lib-del-header {
    display: flex;
    align-items: center;
    gap: 0.75rem;
  }

  .lib-del-icon {
    width: 40px;
    height: 40px;
    border-radius: 10px;
    background: rgba(239, 68, 68, 0.14);
    color: #f87171;
    display: grid;
    place-items: center;
    flex-shrink: 0;
  }

  .lib-del-title {
    margin: 0;
    font-size: 1.08rem;
    font-weight: 700;
  }

  .lib-del-subtitle {
    margin: 0.15rem 0 0;
    font-size: 0.86rem;
    color: var(--text-muted, #94a3b8);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .lib-del-error {
    margin: 0;
    padding: 0.55rem 0.75rem;
    border-radius: 8px;
    background: rgba(220, 38, 38, 0.15);
    color: #fca5a5;
    font-size: 0.84rem;
  }

  .lib-del-choices {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
  }

  .lib-del-choice {
    width: 100%;
    text-align: left;
    border-radius: 12px;
    padding: 0.8rem 0.95rem;
    border: 1px solid rgba(148, 163, 184, 0.2);
    background: rgba(15, 23, 42, 0.75);
    color: inherit;
    font: inherit;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 0.22rem;
    transition: background-color 140ms ease, transform 140ms ease, border-color 140ms ease;
  }

  .lib-del-choice:hover,
  .lib-del-choice:focus,
  .lib-del-choice:focus-visible {
    outline: none;
    transform: scale(1.015);
  }

  .lib-del-choice-redownload:hover,
  .lib-del-choice-redownload:focus,
  .lib-del-choice-redownload:focus-visible {
    background: var(--tv-accent, #7c3aed);
    border-color: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .lib-del-choice-unmonitor:hover,
  .lib-del-choice-unmonitor:focus,
  .lib-del-choice-unmonitor:focus-visible {
    background: #dc2626;
    border-color: #dc2626;
    color: #ffffff;
  }

  .lib-del-choice:disabled {
    opacity: 0.6;
    cursor: wait;
  }

  .lib-del-choice-title {
    font-weight: 700;
    font-size: 0.95rem;
  }

  .lib-del-choice-desc {
    font-size: 0.8rem;
    opacity: 0.82;
    line-height: 1.35;
  }

  .lib-del-footer {
    display: flex;
    justify-content: flex-end;
  }

  .lib-del-cancel {
    padding: 0.45rem 0.95rem;
    border-radius: 9px;
    border: 1px solid rgba(148, 163, 184, 0.25);
    background: transparent;
    color: inherit;
    font: inherit;
    font-size: 0.86rem;
    font-weight: 600;
    cursor: pointer;
  }

  .lib-del-cancel:hover,
  .lib-del-cancel:focus,
  .lib-del-cancel:focus-visible {
    outline: none;
    background: rgba(148, 163, 184, 0.2);
  }
</style>
