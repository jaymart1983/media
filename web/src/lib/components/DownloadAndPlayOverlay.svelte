<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import {
    mediaStore,
    type DiscoverItem,
    type DiscoverResult,
    type DownloadActivity,
    type TrailerInfo,
    type TrailerStreamMeta
  } from '$lib/media.svelte';

  interface QueueEntry {
    tmdb_id: number;
    media_type: 'movie' | 'tv';
    title: string;
    year?: number;
    backdrop_url?: string;
  }

  let {
    targetTitle,
    tmdbId,
    mediaType,
    activityId = '',
    similarItems = [],
    tvToken = '',
    onReadyToPlay,
    onClose
  }: {
    targetTitle: string;
    tmdbId: number;
    mediaType: 'movie' | 'tv';
    activityId?: string;
    similarItems?: DiscoverItem[];
    tvToken?: string;
    onReadyToPlay: (libraryItemId: string) => void;
    onClose: () => void;
  } = $props();

  let queue = $state<QueueEntry[]>([]);
  let currentIdx = $state(0);
  let loadingTrailer = $state(true);
  let streamUrl = $state('');
  let embedUrl = $state('');
  let muted = $state(false);
  let nativeFailed = $state(false);

  // Live download & post-processing activity state
  let activity = $state<DownloadActivity | null>(null);
  let readyItemId = $state('');
  let autoLaunchSec = $state(0);

  const currentEntry = $derived<QueueEntry | null>(queue[currentIdx] || null);

  async function reqJSON<T>(url: string): Promise<T> {
    if (!tvToken) return apiFetch<T>(url);
    const res = await fetch(url, { headers: { Authorization: `Bearer ${tvToken}` } });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return res.json() as Promise<T>;
  }

  async function buildTrailerQueue() {
    const seen = new Set<string>();
    const list: QueueEntry[] = [];
    const pushItem = (it: DiscoverItem) => {
      if (!it.tmdb_id || (it.tmdb_id === tmdbId && it.media_type === mediaType)) return;
      const k = `${it.media_type}:${it.tmdb_id}`;
      if (seen.has(k)) return;
      seen.add(k);
      list.push({
        tmdb_id: it.tmdb_id,
        media_type: it.media_type,
        title: it.title,
        year: it.year,
        backdrop_url: it.backdrop_url || it.poster_url
      });
    };

    for (const s of similarItems || []) pushItem(s);

    try {
      const [tr, pop] = await Promise.all([
        reqJSON<DiscoverResult>(`/api/discover?section=trending&media_type=${mediaType}&region=US&orig_lang=en&major_only=1&page=1`).catch(() => null),
        reqJSON<DiscoverResult>(`/api/discover?section=popular&media_type=${mediaType}&region=US&orig_lang=en&major_only=1&page=1`).catch(() => null)
      ]);
      for (const it of tr?.items || []) pushItem(it);
      for (const it of pop?.items || []) pushItem(it);
    } catch {
      // keep similarItems
    }

    queue = list.slice(0, 24);
    currentIdx = 0;
    if (queue.length > 0) {
      void loadTrailerAt(0);
    } else {
      loadingTrailer = false;
    }
  }

  async function loadTrailerAt(idx: number, hops = 0) {
    if (queue.length === 0 || hops >= Math.min(queue.length, 8)) {
      loadingTrailer = false;
      return;
    }
    const normIdx = ((idx % queue.length) + queue.length) % queue.length;
    currentIdx = normIdx;
    const entry = queue[normIdx];
    loadingTrailer = true;
    streamUrl = '';
    embedUrl = '';
    nativeFailed = false;

    try {
      const info = await reqJSON<TrailerInfo>(
        `/api/media/trailer?media_type=${encodeURIComponent(entry.media_type)}&tmdb_id=${entry.tmdb_id}`
      );
      const key = info?.trailer_key || '';
      if (!key) {
        void loadTrailerAt(normIdx + 1, hops + 1);
        return;
      }
      embedUrl = `https://www.youtube-nocookie.com/embed/${encodeURIComponent(key)}?autoplay=1&controls=1&modestbranding=1&rel=0&playsinline=1&mute=${muted ? 1 : 0}`;
      const meta: TrailerStreamMeta = await reqJSON<TrailerStreamMeta>(
        `/api/media/trailer/resolve?key=${encodeURIComponent(key)}`
      ).catch((): TrailerStreamMeta => ({ key, available: false }));
      if (currentIdx !== normIdx) return;
      if (meta.available && meta.stream_url) {
        streamUrl = meta.stream_url;
      } else {
        nativeFailed = true;
      }
    } catch {
      void loadTrailerAt(normIdx + 1, hops + 1);
      return;
    } finally {
      loadingTrailer = false;
    }
  }

  function nextTrailer() {
    if (queue.length > 1) void loadTrailerAt(currentIdx + 1);
  }

  function prevTrailer() {
    if (queue.length > 1) void loadTrailerAt(currentIdx - 1);
  }

  function matchesTarget(act: DownloadActivity): boolean {
    if (activityId && act.id === activityId) return true;
    return act.tmdb_id === tmdbId && act.media_type === mediaType;
  }

  function applyActivity(act: DownloadActivity) {
    activity = act;
    if (act.stage === 'ready' && act.library_item_id && !readyItemId) {
      readyItemId = act.library_item_id;
      autoLaunchSec = 4;
    }
  }

  async function pollActivity() {
    try {
      const res = await reqJSON<{ activities: DownloadActivity[] }>('/api/activities');
      const hit = (res.activities || []).find(matchesTarget);
      if (hit) applyActivity(hit);
    } catch {
      // retry next tick
    }
  }

  const stageLabel = $derived.by(() => {
    const st = activity?.stage || 'searching';
    switch (st) {
      case 'searching':
        return 'Searching NZBs';
      case 'downloading':
        return 'Downloading';
      case 'unpacking':
        return 'Unpacking';
      case 'transcoding':
        return 'Processing';
      case 'moving':
        return 'Finalizing';
      case 'ready':
        return 'Ready to Watch!';
      case 'failed':
        return 'Download Failed';
      default:
        return st;
    }
  });

  const progressPct = $derived(
    readyItemId ? 100 : Math.max(5, Math.min(100, Math.round(activity?.progress_pct || 5)))
  );

  $effect(() => {
    void buildTrailerQueue();
    void pollActivity();

    const unsub = mediaStore.subscribe((type, data) => {
      if ((type === 'activity.updated' || type === 'activity.ready') && data && typeof data === 'object') {
        const act = data as DownloadActivity;
        if (matchesTarget(act)) applyActivity(act);
      }
    });

    const pollTimer = window.setInterval(() => {
      if (!readyItemId) void pollActivity();
    }, 3000);

    return () => {
      unsub();
      window.clearInterval(pollTimer);
    };
  });

  // Auto-launch countdown once the movie/episode is ready to watch
  $effect(() => {
    if (!readyItemId || autoLaunchSec <= 0) return;
    const t = window.setTimeout(() => {
      if (autoLaunchSec <= 1) {
        onReadyToPlay(readyItemId);
      } else {
        autoLaunchSec -= 1;
      }
    }, 1000);
    return () => window.clearTimeout(t);
  });

  function portalToBody(node: HTMLElement) {
    const shell = document.querySelector<HTMLElement>('.tv-shell');
    if (shell) {
      const accent = getComputedStyle(shell).getPropertyValue('--tv-accent').trim();
      if (accent) node.style.setProperty('--tv-accent', accent);
    }
    document.body.appendChild(node);
    return {
      destroy() {
        node.remove();
      }
    };
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      onClose();
    } else if (e.key === 'ArrowRight') {
      nextTrailer();
    } else if (e.key === 'ArrowLeft') {
      prevTrailer();
    }
  }
</script>

<svelte:window onkeydown={handleKeydown} />

<div
  use:portalToBody
  class="theater-overlay"
  role="dialog"
  aria-modal="true"
  aria-label="Download and Play trailer theater"
>
  <!-- Top Bar: Now Playing Trailer + Controls -->
  <header class="theater-top">
    <div class="theater-now-playing">
      <span class="theater-tag">TRAILERS WHILE YOU WAIT</span>
      {#if currentEntry}
        <strong>{currentEntry.title}{currentEntry.year ? ` (${currentEntry.year})` : ''}</strong>
      {/if}
    </div>
    <div class="theater-controls">
      <button type="button" class="theater-btn" data-tv-focusable onclick={prevTrailer} disabled={queue.length < 2}>
        ⏮ Prev
      </button>
      <button type="button" class="theater-btn" data-tv-focusable onclick={nextTrailer} disabled={queue.length < 2}>
        Next ⏭
      </button>
      <button type="button" class="theater-btn" data-tv-focusable onclick={() => (muted = !muted)}>
        {muted ? '🔇 Unmute' : '🔊 Mute'}
      </button>
      <button type="button" class="theater-btn theater-btn-close" data-tv-focusable onclick={onClose} aria-label="Close theater">
        ✕ Close
      </button>
    </div>
  </header>

  <!-- Full-Screen Trailer Stage -->
  <div class="theater-stage">
    {#if currentEntry?.backdrop_url && (loadingTrailer || (!streamUrl && !embedUrl))}
      <img src={currentEntry.backdrop_url} alt="" class="theater-backdrop" />
    {/if}

    {#if !nativeFailed && streamUrl}
      {#key streamUrl}
        <video
          src={streamUrl}
          class="theater-video"
          autoplay
          {muted}
          playsinline
          controls={!tvToken}
          onended={nextTrailer}
          onerror={() => (nativeFailed = true)}
        ></video>
      {/key}
    {:else if nativeFailed && embedUrl}
      {#key embedUrl}
        <iframe
          src={embedUrl}
          title={currentEntry?.title || 'Trailer'}
          class="theater-video"
          allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture"
          allowfullscreen
          referrerpolicy="strict-origin-when-cross-origin"
        ></iframe>
      {/key}
    {:else if loadingTrailer}
      <div class="theater-loading">Loading similar &amp; trending trailers…</div>
    {:else}
      <div class="theater-loading">Preparing your video — trailers will appear shortly.</div>
    {/if}
  </div>

  <!-- Bottom Docked Live Download & Post-Processing Status Bar -->
  <footer class="theater-status-bar" class:is-ready={Boolean(readyItemId)}>
    <div class="theater-status-top">
      <div class="theater-status-info">
        <span class="status-pill {readyItemId ? 'ok' : activity?.stage === 'failed' ? 'danger' : 'info'}">
          {stageLabel}
        </span>
        <strong class="theater-target-title">{targetTitle}</strong>
        {#if activity?.error_message}
          <span class="theater-detail" style="color:#fca5a5;">{activity.error_message}</span>
        {:else if activity?.speed_bps && activity.speed_bps > 0}
          <span class="theater-detail">
            {(activity.speed_bps / (1024 * 1024)).toFixed(1)} MB/s{activity.eta_seconds > 0 ? ` · ~${Math.ceil(activity.eta_seconds / 60)}m left` : ''}
          </span>
        {:else if !readyItemId}
          <span class="theater-detail">{progressPct}% complete</span>
        {/if}
      </div>

      <div class="theater-status-actions">
        {#if readyItemId}
          <button
            type="button"
            class="mwap-btn mwap-btn-primary"
            data-tv-focusable
            onclick={() => onReadyToPlay(readyItemId)}
          >
            ▶ Watch Now{autoLaunchSec > 0 ? ` (${autoLaunchSec}s)` : ''}
          </button>
          {#if autoLaunchSec > 0}
            <button type="button" class="theater-btn" data-tv-focusable onclick={() => (autoLaunchSec = 0)}>
              Stay on Trailers
            </button>
          {/if}
        {:else}
          <span class="theater-pct">{progressPct}%</span>
        {/if}
      </div>
    </div>

    <div class="theater-progress-track">
      <div class="theater-progress-fill" style="width:{progressPct}%;"></div>
    </div>
  </footer>
</div>

<style>
  .theater-overlay {
    position: fixed;
    inset: 0;
    z-index: 260;
    background: #03060f;
    color: #f8fafc;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .theater-top {
    flex: 0 0 auto;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    flex-wrap: wrap;
    padding: calc(0.75rem + env(safe-area-inset-top, 0px)) 1.15rem 0.65rem;
    background: #050812;
    z-index: 3;
  }

  .theater-now-playing {
    display: flex;
    flex-direction: column;
    gap: 0.12rem;
    min-width: 0;
  }

  .theater-tag {
    font-size: 0.68rem;
    font-weight: 700;
    letter-spacing: 0.08em;
    color: #a78bfa;
  }

  .theater-controls {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    flex-wrap: wrap;
  }

  .theater-btn {
    background: #05070d;
    color: #ffffff;
    border: 2px solid rgba(255, 255, 255, 0.35);
    border-radius: 999px;
    padding: 0.35rem 0.75rem;
    font: inherit;
    font-size: 0.8rem;
    font-weight: 600;
    cursor: pointer;
  }

  .theater-btn:hover:not(:disabled),
  .theater-btn:focus:not(:disabled),
  .theater-btn:focus-visible:not(:disabled) {
    background: var(--tv-accent, #7c3aed);
    border-color: var(--tv-accent, #7c3aed);
    color: #ffffff;
    outline: 3px solid var(--tv-accent, #7c3aed);
    outline-offset: 2px;
  }

  .theater-btn:active:not(:disabled) {
    opacity: 0.78;
  }

  .theater-btn:disabled {
    opacity: 0.45;
    cursor: default;
  }

  .theater-btn-close:hover {
    border-color: #ef4444;
    background: rgba(220, 38, 38, 0.35);
  }

  .theater-stage {
    flex: 1 1 0;
    min-height: 0;
    position: relative;
    background: #000;
    overflow: hidden;
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .theater-backdrop {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
    opacity: 0.25;
  }

  .theater-video {
    position: absolute;
    inset: 0;
    z-index: 1;
    width: 100%;
    height: 100%;
    border: 0;
    object-fit: contain;
    background: #000;
  }

  .theater-loading {
    position: relative;
    z-index: 2;
    font-size: 0.95rem;
    color: #cbd5e1;
    padding: 1rem;
    text-align: center;
  }

  .theater-status-bar {
    flex: 0 0 auto;
    padding: 0.8rem 1.15rem calc(0.85rem + env(safe-area-inset-bottom, 0px));
    background: #070b14;
    display: flex;
    flex-direction: column;
    gap: 0.55rem;
    z-index: 3;
  }

  .theater-status-bar.is-ready {
    border-top-color: #22c55e;
  }

  .theater-status-top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    flex-wrap: wrap;
  }

  .theater-status-info {
    display: flex;
    align-items: center;
    gap: 0.55rem;
    flex-wrap: wrap;
    min-width: 0;
  }

  .theater-target-title {
    font-size: 0.95rem;
  }

  .theater-detail {
    font-size: 0.82rem;
    color: #94a3b8;
  }

  .theater-status-actions {
    display: flex;
    align-items: center;
    gap: 0.5rem;
  }

  .theater-pct {
    font-weight: 700;
    font-size: 0.92rem;
    color: #a78bfa;
    font-variant-numeric: tabular-nums;
  }

  .theater-progress-track {
    width: 100%;
    height: 6px;
    border-radius: 999px;
    background: rgba(148, 163, 184, 0.2);
    overflow: hidden;
  }

  .theater-progress-fill {
    height: 100%;
    border-radius: 999px;
    background: linear-gradient(90deg, #7c3aed, #38bdf8);
    transition: width 300ms ease;
  }

  .theater-status-bar.is-ready .theater-progress-fill {
    background: linear-gradient(90deg, #16a34a, #4ade80);
  }
</style>
