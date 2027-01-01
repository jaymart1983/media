<script lang="ts">
  import type { HouseholdViewer } from '$lib/media.svelte';

  const LAST_VIEWER_KEY = 'media.last_viewer_id';

  let {
    viewers,
    title = "Who's Watching?",
    onSelect,
    onCancel
  }: {
    viewers: HouseholdViewer[];
    title?: string;
    onSelect: (viewer: HouseholdViewer) => void;
    onCancel: () => void;
  } = $props();

  let lastViewerId = $state('');

  function pickViewer(v: HouseholdViewer) {
    try {
      localStorage.setItem(LAST_VIEWER_KEY, v.id);
    } catch {
      // ignore storage errors
    }
    onSelect(v);
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' || e.key === 'Backspace') {
      e.preventDefault();
      e.stopPropagation();
      onCancel();
      return;
    }
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight' || e.key === 'ArrowUp' || e.key === 'ArrowDown') {
      e.preventDefault();
      e.stopPropagation();
      const btns = Array.from(document.querySelectorAll<HTMLElement>('.who-modal [data-tv-focusable]'));
      if (btns.length === 0) return;
      const active = document.activeElement as HTMLElement | null;
      const idx = active ? btns.indexOf(active) : -1;
      if (e.key === 'ArrowRight' || e.key === 'ArrowDown') {
        btns[idx >= 0 ? (idx + 1) % btns.length : 0].focus({ preventScroll: true });
      } else {
        btns[idx > 0 ? idx - 1 : btns.length - 1].focus({ preventScroll: true });
      }
    }
  }

  $effect(() => {
    try {
      lastViewerId = localStorage.getItem(LAST_VIEWER_KEY) || '';
    } catch {
      lastViewerId = '';
    }
    requestAnimationFrame(() => {
      const target =
        (lastViewerId
          ? document.querySelector<HTMLElement>(`.who-modal [data-viewer-id="${lastViewerId}"]`)
          : null) ||
        document.querySelector<HTMLElement>('.who-modal [data-tv-focusable]');
      target?.focus({ preventScroll: true });
    });
  });
</script>

<svelte:window onkeydown={handleKeydown} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<div
  class="who-backdrop"
  role="dialog"
  aria-modal="true"
  aria-label={title}
  tabindex={-1}
  onclick={(e) => {
    if (e.target === e.currentTarget) onCancel();
  }}
>
  <div class="who-modal">
    <h2 class="who-heading">{title}</h2>
    <div class="who-grid">
      {#each viewers as v (v.id)}
        <button
          type="button"
          class="who-card"
          class:is-last={v.id === lastViewerId}
          data-tv-focusable
          data-viewer-id={v.id}
          onclick={() => pickViewer(v)}
        >
          <span class="who-avatar" style="background:{v.avatar_color || '#7c3aed'};">
            {v.name.slice(0, 1).toUpperCase()}
          </span>
          <span class="who-name">{v.name}</span>
        </button>
      {/each}
    </div>
  </div>
</div>

<style>
  .who-backdrop {
    position: fixed;
    inset: 0;
    z-index: 180;
    background: rgba(2, 6, 23, 0.88);
    display: grid;
    place-items: center;
    padding: 1.25rem;
  }

  .who-modal {
    width: min(740px, 94vw);
    background: var(--tv-surface, #0b1120);
    border: 0;
    border-radius: 18px;
    padding: 1.4rem 1.5rem 1.6rem;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 1.15rem;
    color: #ffffff;
  }

  .who-heading {
    margin: 0;
    font-size: 1.35rem;
    font-weight: 700;
    letter-spacing: -0.01em;
  }

  .who-grid {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: 0.75rem;
    width: 100%;
  }

  .who-card {
    flex: 0 1 116px;
    min-width: 104px;
    padding: 0.85rem 0.65rem;
    border-radius: 12px;
    border: 0;
    background: #121622;
    color: #ffffff;
    font: inherit;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.5rem;
    cursor: pointer;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .who-card.is-last {
    background: #1b2132;
  }

  .who-card:hover,
  .who-card:focus,
  .who-card:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .who-card:focus,
  .who-card:focus-visible {
    animation: whoFocusPulse 1.3s ease-in-out infinite;
  }

  .who-card:active {
    animation: whoBtnPulse 220ms ease-out;
  }

  @keyframes whoFocusPulse {
    0%, 100% {
      transform: scale(1);
      filter: brightness(1);
    }
    50% {
      transform: scale(1.06);
      filter: brightness(1.22);
    }
  }

  @keyframes whoBtnPulse {
    0% {
      transform: scale(1);
      filter: brightness(1);
    }
    45% {
      transform: scale(0.93);
      filter: brightness(1.28);
    }
    100% {
      transform: scale(1.03);
      filter: brightness(1);
    }
  }

  .who-avatar {
    width: 52px;
    height: 52px;
    border-radius: 999px;
    display: grid;
    place-items: center;
    font-size: 1.35rem;
    font-weight: 800;
    color: #ffffff;
    border: 0;
  }

  .who-name {
    font-size: 0.92rem;
    font-weight: 700;
    text-align: center;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    max-width: 100%;
  }
</style>
