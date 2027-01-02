<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import {
    formatResumeStamp,
    viewerInitials,
    type HouseholdViewer,
    type ViewerStatusBadge
  } from '$lib/media.svelte';

  const LAST_VIEWER_KEY = 'media.last_viewer_id';

  type StepMode = 'menu' | 'who_fresh' | 'branch_source' | 'branch_target';

  let {
    itemId,
    title = '',
    viewers = [],
    statuses = [],
    tvToken = '',
    onPlay,
    onCancel
  }: {
    itemId: string;
    title?: string;
    viewers: HouseholdViewer[];
    statuses?: ViewerStatusBadge[];
    tvToken?: string;
    onPlay: (choice: { viewer: HouseholdViewer | null; resumeSec: number; startFromZero: boolean }) => void;
    onCancel: () => void;
  } = $props();

  let liveStatuses = $state<ViewerStatusBadge[]>([]);
  let loadingStatuses = $state(false);
  let step = $state<StepMode>('who_fresh');
  let stepInitialized = $state(false);
  let branchSource = $state<ViewerStatusBadge | null>(null);
  let branching = $state(false);
  let errorMsg = $state('');
  let lastViewerId = $state('');

  const inProgressList = $derived(
    liveStatuses.filter((s) => s.in_progress && !s.watched && s.position_sec >= 30)
  );

  const branchTargets = $derived.by(() => {
    if (!branchSource) return viewers;
    const others = viewers.filter((v) => v.id !== branchSource?.viewer_id);
    return others.length > 0 ? others : viewers;
  });

  async function reqJSON<T>(url: string, init?: globalThis.RequestInit): Promise<T> {
    if (!tvToken) return apiFetch<T>(url, init);
    const res = await fetch(url, {
      ...init,
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${tvToken}`,
        ...(init?.headers as Record<string, string> | undefined)
      }
    });
    if (!res.ok) throw new Error(await res.text());
    return res.json() as Promise<T>;
  }

  function rememberViewer(id: string) {
    if (!id) return;
    try {
      localStorage.setItem(LAST_VIEWER_KEY, id);
    } catch {
      // ignore storage errors
    }
  }

  function findViewerById(id: string): HouseholdViewer | null {
    return viewers.find((v) => v.id === id) || null;
  }

  function resumeAs(badge: ViewerStatusBadge) {
    rememberViewer(badge.viewer_id);
    const v = findViewerById(badge.viewer_id) || {
      id: badge.viewer_id,
      name: badge.name,
      avatar_color: badge.color || '#7c3aed',
      max_rating: '',
      sort_order: 0
    };
    onPlay({ viewer: v, resumeSec: badge.position_sec, startFromZero: false });
  }

  function playFreshAs(v: HouseholdViewer) {
    rememberViewer(v.id);
    onPlay({ viewer: v, resumeSec: 0, startFromZero: true });
  }

  function startBranchFlow() {
    errorMsg = '';
    if (inProgressList.length === 1) {
      branchSource = inProgressList[0];
      step = 'branch_target';
      focusFirstOption();
    } else if (inProgressList.length > 1) {
      step = 'branch_source';
      focusFirstOption();
    }
  }

  async function confirmBranchTarget(target: HouseholdViewer) {
    if (!branchSource || branching) return;
    branching = true;
    errorMsg = '';
    try {
      await reqJSON(`/api/watch-progress/${encodeURIComponent(itemId)}/branch`, {
        method: 'POST',
        body: JSON.stringify({
          from_viewer_id: branchSource.viewer_id,
          to_viewer_id: target.id
        })
      });
      rememberViewer(target.id);
      onPlay({ viewer: target, resumeSec: branchSource.position_sec, startFromZero: false });
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Unable to branch progress';
    } finally {
      branching = false;
    }
  }

  function goBackStep() {
    errorMsg = '';
    if (step === 'branch_target') {
      if (inProgressList.length > 1) {
        step = 'branch_source';
        focusFirstOption();
      } else {
        step = 'menu';
        focusFirstOption();
      }
      return;
    }
    if (step === 'branch_source') {
      step = 'menu';
      focusFirstOption();
      return;
    }
    if (step === 'who_fresh' && inProgressList.length > 0) {
      step = 'menu';
      focusFirstOption();
      return;
    }
    onCancel();
  }

  function focusFirstOption() {
    requestAnimationFrame(() => {
      const target =
        (step === 'who_fresh' && lastViewerId
          ? document.querySelector<HTMLElement>(`.smart-play-modal [data-viewer-id="${lastViewerId}"]`)
          : null) ||
        document.querySelector<HTMLElement>('.smart-play-modal [data-tv-focusable]:not([disabled])');
      target?.focus({ preventScroll: true });
    });
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' || e.key === 'Backspace') {
      e.preventDefault();
      e.stopPropagation();
      goBackStep();
      return;
    }
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight' || e.key === 'ArrowUp' || e.key === 'ArrowDown') {
      e.preventDefault();
      e.stopPropagation();
      const btns = Array.from(
        document.querySelectorAll<HTMLElement>('.smart-play-modal [data-tv-focusable]:not([disabled])')
      );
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
    const id = itemId;
    try {
      lastViewerId = localStorage.getItem(LAST_VIEWER_KEY) || '';
    } catch {
      lastViewerId = '';
    }
    liveStatuses = statuses ? [...statuses] : [];
    const hasSeedInProg = liveStatuses.some((s) => s.in_progress && !s.watched && s.position_sec >= 30);
    step = hasSeedInProg ? 'menu' : 'who_fresh';
    stepInitialized = true;
    branchSource = null;
    errorMsg = '';
    focusFirstOption();

    if (!id) return;
    let alive = true;
    loadingStatuses = true;
    void reqJSON<{ viewer_statuses?: ViewerStatusBadge[] }>(
      `/api/watch-progress/${encodeURIComponent(id)}/viewers`
    )
      .then((res) => {
        if (!alive) return;
        const fresh = res.viewer_statuses || [];
        liveStatuses = fresh;
        const hasFreshInProg = fresh.some((s) => s.in_progress && !s.watched && s.position_sec >= 30);
        if (stepInitialized && step === 'who_fresh' && hasFreshInProg && !hasSeedInProg) {
          step = 'menu';
          focusFirstOption();
        }
      })
      .catch(() => {})
      .finally(() => {
        if (alive) loadingStatuses = false;
      });
    return () => {
      alive = false;
    };
  });
</script>

<svelte:window onkeydown={handleKeydown} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<div
  class="smart-play-backdrop"
  role="dialog"
  aria-modal="true"
  aria-label={title ? `Play ${title}` : 'Play options'}
  tabindex={-1}
  onclick={(e) => {
    if (e.target === e.currentTarget) onCancel();
  }}
>
  <div class="smart-play-modal">
    {#if step === 'menu'}
      <div class="smart-play-head">
        <h2>{title || 'Resume or Start'}</h2>
      </div>

      <div class="smart-play-list">
        {#each inProgressList as badge (badge.viewer_id)}
          <button
            type="button"
            class="smart-play-row smart-play-resume"
            data-tv-focusable
            onclick={() => resumeAs(badge)}
          >
            <span class="sp-avatar" style="background:{badge.color || '#7c3aed'};">
              {badge.initials || viewerInitials(badge.name)}
            </span>
            <span class="sp-row-main">
              <strong>Resume as {badge.name}</strong>
            </span>
            <span class="sp-stamp" style="border-color:{badge.color || '#7c3aed'};">
              {formatResumeStamp(badge.position_sec)}
            </span>
          </button>
        {/each}

        {#if viewers.length > 1}
          <button
            type="button"
            class="smart-play-row"
            data-tv-focusable
            onclick={startBranchFlow}
          >
            <span class="sp-icon-badge" aria-hidden="true">⑂</span>
            <span class="sp-row-main">
              <strong>Continue from a saved spot as someone else…</strong>
            </span>
          </button>
        {/if}

        <button
          type="button"
          class="smart-play-row"
          data-tv-focusable
          onclick={() => {
            step = 'who_fresh';
            focusFirstOption();
          }}
        >
          <span class="sp-icon-badge" aria-hidden="true">↺</span>
          <span class="sp-row-main">
            <strong>Play from Beginning (0:00)</strong>
          </span>
        </button>
      </div>
    {:else if step === 'branch_source'}
      <div class="smart-play-head">
        <h2>Which saved spot?</h2>
      </div>
      <div class="smart-play-list">
        {#each inProgressList as badge (badge.viewer_id)}
          <button
            type="button"
            class="smart-play-row"
            data-tv-focusable
            onclick={() => {
              branchSource = badge;
              step = 'branch_target';
              focusFirstOption();
            }}
          >
            <span class="sp-avatar" style="background:{badge.color || '#7c3aed'};">
              {badge.initials || viewerInitials(badge.name)}
            </span>
            <span class="sp-row-main">
              <strong>{badge.name}</strong>
            </span>
            <span class="sp-stamp" style="border-color:{badge.color || '#7c3aed'};">
              {formatResumeStamp(badge.position_sec)}
            </span>
          </button>
        {/each}
      </div>
    {:else if step === 'branch_target' && branchSource}
      <div class="smart-play-head">
        <h2>Continue from {formatResumeStamp(branchSource.position_sec)} as…</h2>
      </div>
      {#if errorMsg}
        <p class="sp-error">{errorMsg}</p>
      {/if}
      <div class="sp-viewer-grid">
        {#each branchTargets as v (v.id)}
          <button
            type="button"
            class="sp-viewer-card"
            disabled={branching}
            data-tv-focusable
            onclick={() => void confirmBranchTarget(v)}
          >
            <span class="sp-viewer-avatar" style="background:{v.avatar_color || '#7c3aed'};">
              {viewerInitials(v.name)}
            </span>
            <span class="sp-viewer-name">{v.name}</span>
          </button>
        {/each}
      </div>
    {:else}
      <div class="smart-play-head">
        <h2>Who's Watching?</h2>
      </div>
      {#if loadingStatuses && viewers.length === 0}
        <p class="sp-muted">Loading…</p>
      {:else}
        <div class="sp-viewer-grid">
          {#each viewers as v (v.id)}
            <button
              type="button"
              class="sp-viewer-card"
              class:is-last={v.id === lastViewerId}
              data-tv-focusable
              data-viewer-id={v.id}
              onclick={() => playFreshAs(v)}
            >
              <span class="sp-viewer-avatar" style="background:{v.avatar_color || '#7c3aed'};">
                {viewerInitials(v.name)}
              </span>
              <span class="sp-viewer-name">{v.name}</span>
            </button>
          {/each}
        </div>
      {/if}
    {/if}
  </div>
</div>

<style>
  .smart-play-backdrop {
    position: fixed;
    inset: 0;
    z-index: 185;
    background: rgba(2, 6, 23, 0.88);
    display: grid;
    place-items: center;
    padding: 1.25rem;
  }

  .smart-play-modal {
    width: min(560px, 94vw);
    background: var(--tv-surface, #0b1120);
    border-radius: 18px;
    padding: 1.35rem 1.45rem 1.5rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
    color: #ffffff;
    box-shadow: 0 24px 64px rgba(0, 0, 0, 0.65);
  }

  .smart-play-head h2 {
    margin: 0;
    font-size: 1.22rem;
    font-weight: 700;
    text-align: center;
  }

  .smart-play-list {
    display: flex;
    flex-direction: column;
    gap: 0.55rem;
  }

  .smart-play-row {
    width: 100%;
    padding: 0.72rem 0.9rem;
    border-radius: 12px;
    border: 0;
    background: #141927;
    color: #ffffff;
    font: inherit;
    display: flex;
    align-items: center;
    gap: 0.75rem;
    cursor: pointer;
    text-align: left;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .smart-play-row:hover,
  .smart-play-row:focus,
  .smart-play-row:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
    transform: scale(1.015);
  }

  .sp-avatar {
    width: 34px;
    height: 34px;
    border-radius: 999px;
    display: grid;
    place-items: center;
    font-size: 0.78rem;
    font-weight: 800;
    color: #ffffff;
    flex-shrink: 0;
  }

  .sp-icon-badge {
    width: 34px;
    height: 34px;
    border-radius: 999px;
    background: rgba(255, 255, 255, 0.12);
    display: grid;
    place-items: center;
    font-size: 1rem;
    font-weight: 700;
    flex-shrink: 0;
  }

  .sp-row-main {
    flex: 1;
    min-width: 0;
    font-size: 0.94rem;
  }

  .sp-stamp {
    padding: 0.18rem 0.55rem;
    border-radius: 999px;
    border: 1px solid rgba(255, 255, 255, 0.3);
    background: rgba(0, 0, 0, 0.35);
    font-size: 0.82rem;
    font-weight: 700;
    font-variant-numeric: tabular-nums;
    flex-shrink: 0;
  }

  .sp-viewer-grid {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: 0.7rem;
  }

  .sp-viewer-card {
    flex: 0 1 112px;
    min-width: 100px;
    padding: 0.8rem 0.6rem;
    border-radius: 12px;
    border: 0;
    background: #141927;
    color: #ffffff;
    font: inherit;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.48rem;
    cursor: pointer;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .sp-viewer-card.is-last {
    background: #1d2438;
  }

  .sp-viewer-card:hover,
  .sp-viewer-card:focus,
  .sp-viewer-card:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    transform: scale(1.04);
  }

  .sp-viewer-avatar {
    width: 48px;
    height: 48px;
    border-radius: 999px;
    display: grid;
    place-items: center;
    font-size: 1.05rem;
    font-weight: 800;
    color: #ffffff;
  }

  .sp-viewer-name {
    font-size: 0.9rem;
    font-weight: 700;
    text-align: center;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    max-width: 100%;
  }

  .sp-error {
    margin: 0;
    color: #fca5a5;
    font-size: 0.84rem;
    text-align: center;
  }

  .sp-muted {
    margin: 0;
    color: #94a3b8;
    font-size: 0.88rem;
    text-align: center;
  }
</style>
