<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import { formatBytes, mediaStore, type InteractiveRelease } from '$lib/media.svelte';

  let {
    title,
    mediaType = 'movie',
    tmdbId = 0,
    year = 0,
    season = 0,
    episode = 0,
    posterUrl = '',
    releases = [],
    loading = false,
    error = '',
    onGrabbed,
    onRefresh
  }: {
    title: string;
    mediaType?: 'movie' | 'tv';
    tmdbId?: number;
    year?: number;
    season?: number;
    episode?: number;
    posterUrl?: string;
    releases: InteractiveRelease[];
    loading?: boolean;
    error?: string;
    onGrabbed?: (releaseTitle: string) => void;
    onRefresh?: () => void;
  } = $props();

  let showRejected = $state(false);
  let grabbingKey = $state<string | null>(null);
  let localNotice = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);

  const visibleReleases = $derived.by(() => {
    const base = showRejected ? releases : releases.filter((r) => !r.rejected && !r.is_blocklisted);
    return base;
  });

  const qualifiedCount = $derived(
    releases.filter((r) => !r.rejected && !r.is_blocklisted).length
  );

  async function grabRelease(rel: InteractiveRelease) {
    const key = rel.guid || rel.title;
    grabbingKey = key;
    localNotice = null;
    try {
      await apiFetch('/api/newznab/grab', {
        method: 'POST',
        body: JSON.stringify({
          title,
          release_title: rel.title,
          nzb_url: rel.nzb_url,
          indexer_name: rel.indexer || rel.indexer_name || '',
          media_type: mediaType,
          tmdb_id: tmdbId,
          year,
          poster_url: posterUrl,
          season_number: season,
          episode_number: episode
        })
      });
      localNotice = { tone: 'ok', text: `Queued "${rel.title}" in Native Usenet Engine!` };
      void mediaStore.refreshActivities();
      void mediaStore.refreshBadges();
      onGrabbed?.(rel.title);
    } catch (err) {
      localNotice = {
        tone: 'danger',
        text: err instanceof Error ? err.message : 'Grab failed'
      };
    } finally {
      grabbingKey = null;
    }
  }
</script>

<div class="nzb-picker">
  <div class="nzb-picker-head">
    <div style="display:flex;align-items:center;gap:0.45rem;flex-wrap:wrap;">
      <strong style="font-size:0.9rem;">Available NZB Releases</strong>
      <span class="nzb-pill {qualifiedCount > 0 ? 'ok' : 'muted'}">
        {qualifiedCount} qualified / {releases.length} total
      </span>
    </div>
    <div style="display:flex;align-items:center;gap:0.55rem;flex-wrap:wrap;">
      {#if releases.length > qualifiedCount}
        <label class="nzb-toggle">
          <input type="checkbox" bind:checked={showRejected} />
          <span>Show rejected ({releases.length - qualifiedCount})</span>
        </label>
      {/if}
      {#if onRefresh}
        <button type="button" class="mwap-btn nzb-btn-sm" disabled={loading} onclick={onRefresh}>
          {loading ? 'Checking…' : 'Refresh'}
        </button>
      {/if}
    </div>
  </div>

  {#if localNotice}
    <div class="nzb-notice {localNotice.tone}">{localNotice.text}</div>
  {/if}

  {#if loading}
    <div class="nzb-empty">Searching configured Newznab indexers…</div>
  {:else if error}
    <div class="nzb-notice danger">{error}</div>
  {:else if visibleReleases.length === 0}
    <div class="nzb-empty">
      {#if releases.length > 0 && !showRejected}
        {releases.length} release(s) found but filtered out by your Quality Profile. Toggle "Show rejected" to inspect them.
      {:else}
        No Usenet releases found on configured Newznab indexers yet.
      {/if}
    </div>
  {:else}
    <div class="nzb-list">
      {#each visibleReleases as rel (rel.guid + rel.title + rel.indexer)}
        {@const relKey = rel.guid || rel.title}
        <div class="nzb-row" class:dim={rel.rejected || rel.is_blocklisted}>
          <div class="nzb-row-main">
            <div class="nzb-title">{rel.title}</div>
            <div class="nzb-badges">
              <span class="nzb-pill muted">{rel.indexer || rel.indexer_name || 'Indexer'}</span>
              <span class="nzb-pill {rel.resolution === '2160p' ? 'ok' : 'info'}">{rel.resolution || '—'}</span>
              {#if rel.codec}<span class="nzb-pill">{rel.codec.toUpperCase()}</span>{/if}
              {#if rel.hdr}<span class="nzb-pill ok">HDR/DV</span>{/if}
              {#if rel.audio}
                <span class="nzb-pill {rel.audio === 'he-aac' ? 'warn' : 'ok'}">{rel.audio.toUpperCase()}</span>
              {/if}
              <span class="nzb-pill muted">{formatBytes(rel.size_bytes)}</span>
              <span class="nzb-pill muted">{rel.age_days}d</span>
              <span
                class="nzb-pill {rel.score >= 170 ? 'ok' : rel.score >= 100 ? 'info' : 'err'}"
                title={(rel.score_breakdown || []).join(' | ')}
              >
                Score {rel.score}
              </span>
              {#if rel.is_blocklisted}
                <span class="nzb-pill err">Blocklisted</span>
              {/if}
            </div>
            {#if rel.score_breakdown && rel.score_breakdown.length > 0 && !rel.rejected}
              <div class="nzb-sub">{rel.score_breakdown.slice(0, 4).join(' · ')}</div>
            {/if}
            {#if rel.rejected_reasons && rel.rejected_reasons.length > 0}
              <div class="nzb-sub warn">{rel.rejected_reasons.join(' · ')}</div>
            {/if}
          </div>

          <button
            type="button"
            class="mwap-btn mwap-btn-primary nzb-btn-sm"
            disabled={grabbingKey === relKey}
            onclick={() => void grabRelease(rel)}
          >
            {grabbingKey === relKey ? 'Grabbing…' : '⬇ Grab'}
          </button>
        </div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .nzb-picker {
    border: 1px solid rgba(16, 185, 129, 0.35);
    background: rgba(15, 23, 42, 0.62);
    border-radius: 12px;
    padding: 0.75rem 0.85rem;
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
  }
  .nzb-picker-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
  }
  .nzb-toggle {
    display: inline-flex;
    align-items: center;
    gap: 0.3rem;
    font-size: 0.76rem;
    color: var(--text-muted, #94a3b8);
    cursor: pointer;
  }
  .nzb-empty {
    font-size: 0.82rem;
    color: var(--text-muted, #94a3b8);
    padding: 0.35rem 0;
  }
  .nzb-notice {
    font-size: 0.8rem;
    padding: 0.45rem 0.65rem;
    border-radius: 8px;
    border: 1px solid transparent;
  }
  .nzb-notice.ok {
    background: rgba(16, 185, 129, 0.14);
    border-color: rgba(16, 185, 129, 0.45);
    color: #34d399;
  }
  .nzb-notice.danger {
    background: rgba(239, 68, 68, 0.14);
    border-color: rgba(239, 68, 68, 0.45);
    color: #f87171;
  }
  .nzb-list {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
    max-height: 300px;
    overflow-y: auto;
    padding-right: 0.15rem;
  }
  .nzb-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.65rem;
    padding: 0.55rem 0.65rem;
    border-radius: 9px;
    border: 1px solid rgba(148, 163, 184, 0.2);
    background: rgba(30, 41, 59, 0.55);
  }
  .nzb-row.dim {
    opacity: 0.65;
  }
  .nzb-row-main {
    min-width: 0;
    flex: 1;
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
  }
  .nzb-title {
    font-size: 0.8rem;
    font-weight: 600;
    word-break: break-word;
    line-height: 1.25;
  }
  .nzb-badges {
    display: flex;
    flex-wrap: wrap;
    gap: 0.28rem;
    align-items: center;
  }
  .nzb-sub {
    font-size: 0.72rem;
    color: #94a3b8;
  }
  .nzb-sub.warn {
    color: #fbbf24;
  }
  .nzb-pill {
    display: inline-flex;
    align-items: center;
    padding: 0.1rem 0.42rem;
    border-radius: 999px;
    font-size: 0.7rem;
    font-weight: 600;
    border: 1px solid rgba(148, 163, 184, 0.28);
    background: rgba(15, 23, 42, 0.5);
  }
  .nzb-pill.ok {
    border-color: rgba(16, 185, 129, 0.5);
    background: rgba(16, 185, 129, 0.15);
    color: #34d399;
  }
  .nzb-pill.info {
    border-color: rgba(56, 189, 248, 0.5);
    background: rgba(56, 189, 248, 0.14);
    color: #38bdf8;
  }
  .nzb-pill.warn {
    border-color: rgba(245, 158, 11, 0.5);
    background: rgba(245, 158, 11, 0.14);
    color: #fbbf24;
  }
  .nzb-pill.err {
    border-color: rgba(239, 68, 68, 0.5);
    background: rgba(239, 68, 68, 0.14);
    color: #f87171;
  }
  .nzb-pill.muted {
    color: #94a3b8;
  }
  .nzb-btn-sm {
    padding: 0.26rem 0.6rem;
    min-height: 30px;
    font-size: 0.78rem;
    flex-shrink: 0;
  }
</style>
