<script lang="ts">
  import { goto } from '$app/navigation';
  import { apiFetch } from '@mwap/ui';
  import CinemaDetailModal from '$lib/components/CinemaDetailModal.svelte';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import CinemaPreviewPane from '$lib/components/CinemaPreviewPane.svelte';
  import GridZoomControl from '$lib/components/GridZoomControl.svelte';
  import WhosWatchingModal from '$lib/components/WhosWatchingModal.svelte';
  import {
    isTouchOrCompactViewport,
    localStatusMeta,
    mediaStore,
    type DiscoverItem,
    type ForYouResponse,
    type HouseholdViewer,
    type PreviewCandidate
  } from '$lib/media.svelte';

  let viewers = $state<HouseholdViewer[]>([]);
  let selectedViewerId = $state('');
  let feed = $state<ForYouResponse | null>(null);
  let loading = $state(false);
  let errorMsg = $state('');

  let focusedItem = $state<PreviewCandidate | null>(null);
  let detailItem = $state<PreviewCandidate | null>(null);
  let playingItemId = $state<string | null>(null);
  let playStartFromZero = $state(false);
  let pendingPlay = $state<{ itemId: string; fromZero: boolean; title: string; tmdbId: number; mediaType: 'movie' | 'tv' } | null>(null);

  function fromDiscover(d: DiscoverItem): PreviewCandidate {
    return {
      key: `fy:${d.media_type}:${d.tmdb_id}`,
      media_type: d.media_type,
      tmdb_id: d.tmdb_id,
      title: d.title,
      year: d.year,
      overview: d.overview,
      poster_url: d.poster_url,
      backdrop_url: d.backdrop_url,
      vote_average: d.vote_average,
      local_status: d.local_status,
      library_item_id: d.library_item_id || '',
      release_date: d.release_date
    };
  }

  function selectTile(cand: PreviewCandidate) {
    if (isTouchOrCompactViewport()) {
      focusedItem = null;
      detailItem = cand;
      return;
    }
    if (focusedItem?.key === cand.key) {
      detailItem = cand;
      return;
    }
    focusedItem = cand;
  }

  function recordWatchEvent(viewerId: string, item: { itemId: string; title: string; tmdbId: number; mediaType: 'movie' | 'tv' }) {
    const now = new Date();
    void apiFetch('/api/viewers/watch-event', {
      method: 'POST',
      body: JSON.stringify({
        viewer_id: viewerId,
        tmdb_id: item.tmdbId,
        media_type: item.mediaType,
        library_item_id: item.itemId,
        title: item.title,
        source: 'local',
        day_of_week: now.getDay(),
        hour_of_day: now.getHours()
      })
    }).catch(() => {});
  }

  function startPlayWithOptionalPrompt(itemId: string, fromZero = false, meta?: PreviewCandidate | null) {
    const info = {
      itemId,
      fromZero,
      title: meta?.title || 'Video',
      tmdbId: meta?.tmdb_id || 0,
      mediaType: (meta?.media_type === 'tv' ? 'tv' : 'movie') as 'movie' | 'tv'
    };
    if (mediaStore.uiPrefs.prompt_viewer_on_play && viewers.length > 0) {
      pendingPlay = info;
      return;
    }
    if (selectedViewerId) {
      recordWatchEvent(selectedViewerId, info);
    }
    playStartFromZero = fromZero;
    playingItemId = itemId;
  }

  async function loadForYou(viewerId: string, refresh = false) {
    if (!viewerId) return;
    selectedViewerId = viewerId;
    loading = true;
    errorMsg = '';
    try {
      const tzOffset = new Date().getTimezoneOffset();
      const qs = new URLSearchParams({
        viewer_id: viewerId,
        tz_offset: String(tzOffset)
      });
      if (refresh) qs.set('refresh', '1');
      feed = await apiFetch<ForYouResponse>(`/api/for-you?${qs.toString()}`);
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Unable to load picks';
    } finally {
      loading = false;
    }
  }

  async function initPage() {
    try {
      const res = await apiFetch<{ viewers: HouseholdViewer[] }>('/api/viewers');
      viewers = res.viewers || [];
      if (viewers.length > 0) {
        let initial = viewers[0].id;
        try {
          const last = localStorage.getItem('media.last_viewer_id');
          if (last && viewers.some((v) => v.id === last)) initial = last;
        } catch {
          // ignore
        }
        await loadForYou(initial, false);
      }
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Unable to load household profiles';
    }
  }

  $effect(() => {
    void initPage();
  });
</script>

<svelte:head>
  <title>For You — Cinema</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div style="display:flex;align-items:center;gap:0.75rem;flex-wrap:wrap;">
      <GridZoomControl />
      <h1 style="margin:0;">For You</h1>
      {#if feed?.context_label}
        <span class="status-pill info">{feed.context_label}</span>
      {/if}
    </div>
    <div class="media-toolbar">
      {#if selectedViewerId}
        <button
          type="button"
          class="mwap-btn"
          aria-label="Refresh picks"
          title="Refresh picks"
          disabled={loading}
          onclick={() => void loadForYou(selectedViewerId, true)}
        >
          ↻
        </button>
      {/if}
    </div>
  </header>

  {#if viewers.length > 0}
    <div class="viewer-bar" role="group" aria-label="Who is watching">
      {#each viewers as v (v.id)}
        <button
          type="button"
          class="viewer-pill"
          class:active={selectedViewerId === v.id}
          onclick={() => {
            try {
              localStorage.setItem('media.last_viewer_id', v.id);
            } catch {}
            void loadForYou(v.id, false);
          }}
        >
          <span class="viewer-dot" style="background:{v.avatar_color || '#7c3aed'};"></span>
          <span>{v.name}</span>
        </button>
      {/each}
    </div>
  {/if}

  {#if errorMsg}
    <div class="mwap-card" style="padding:0.75rem 1rem;border-color:#dc2626;">{errorMsg}</div>
  {/if}

  <div class="cinema-split-layout" class:no-preview={!focusedItem} style="--cinema-cols:{mediaStore.uiPrefs.grid_columns};">
    <div style="display:flex;flex-direction:column;gap:1.5rem;min-width:0;">
      {#if loading && !feed}
        <div class="mwap-card" style="padding:1.25rem;color:var(--text-muted);">Loading…</div>
      {:else if feed && feed.sections.length > 0}
        {#each feed.sections as sec (sec.id)}
          <section style="display:flex;flex-direction:column;gap:0.65rem;">
            <h2 style="margin:0;font-size:1.08rem;">{sec.title}</h2>
            <div class="cinema-grid">
              {#each sec.items as item (`${sec.id}-${item.media_type}-${item.tmdb_id}`)}
                {@const cand = fromDiscover(item)}
                {@const badge = localStatusMeta(item.local_status)}
                <button
                  type="button"
                  class="cinema-tile"
                  class:selected={focusedItem?.key === cand.key}
                  onclick={() => selectTile(cand)}
                >
                  <div class="poster-media">
                    {#if item.poster_url}
                      <img src={item.poster_url} alt={item.title} loading="lazy" />
                    {:else}
                      <div class="poster-placeholder">{item.title}</div>
                    {/if}
                    <div class="poster-top-badges">
                      <span class="poster-type">{item.media_type === 'tv' ? 'TV' : 'Film'}</span>
                      {#if item.vote_average > 0}
                        <span class="poster-rating">★ {item.vote_average.toFixed(1)}</span>
                      {/if}
                    </div>
                  </div>
                  <div class="cinema-tile-title">{item.title}</div>
                  <div class="cinema-tile-meta">
                    <span>{item.year || '—'}</span>
                    <span>{item.local_status !== 'not_in_library' ? badge.label : ''}</span>
                  </div>
                </button>
              {/each}
            </div>
          </section>
        {/each}
      {/if}
    </div>

    {#if focusedItem}
      <div class="cinema-preview-sticky">
        <CinemaPreviewPane
          item={focusedItem}
          allowTrailerAutoPlay={false}
          paused={Boolean(playingItemId || detailItem)}
          onWatch={(it, fromZero = false) => {
            if (it.library_item_id) startPlayWithOptionalPrompt(it.library_item_id, fromZero, it);
            else detailItem = it;
          }}
          onPlayItem={(id, fromZero = false) => startPlayWithOptionalPrompt(id, fromZero, focusedItem)}
          onMoreInfo={(it) => (detailItem = it)}
          onDismiss={() => (focusedItem = null)}
        />
      </div>
    {/if}
  </div>
</section>

{#if detailItem}
  <CinemaDetailModal
    candidate={detailItem}
    onClose={() => (detailItem = null)}
    onPlayItem={(id, fromZero = false) => {
      const target = detailItem;
      detailItem = null;
      startPlayWithOptionalPrompt(id, fromZero, target);
    }}
    onSelectSimilar={(next) => (detailItem = next)}
    onSelectActor={(actor) => {
      detailItem = null;
      const qs = new URLSearchParams({ actor: actor.name });
      if (actor.id) qs.set('actor_id', String(actor.id));
      void goto(`/movies?${qs.toString()}`);
    }}
  />
{/if}

{#if pendingPlay}
  <WhosWatchingModal
    {viewers}
    onSelect={(v) => {
      const req = pendingPlay;
      pendingPlay = null;
      if (req) {
        recordWatchEvent(v.id, req);
        playStartFromZero = req.fromZero;
        playingItemId = req.itemId;
      }
    }}
    onCancel={() => (pendingPlay = null)}
  />
{/if}

{#if playingItemId}
  <CinemaPlayer
    itemId={playingItemId}
    startFromZero={playStartFromZero}
    onClose={() => {
      playStartFromZero = false;
      playingItemId = null;
    }}
    onPlayNext={(nextId) => {
      playStartFromZero = false;
      playingItemId = nextId;
    }}
  />
{/if}

<style>
  .viewer-bar {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
  }

  .viewer-pill {
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
    padding: 0.42rem 0.9rem;
    border-radius: 999px;
    border: 1px solid var(--border);
    background: var(--surface);
    color: var(--text);
    font: inherit;
    font-size: 0.88rem;
    font-weight: 600;
    cursor: pointer;
  }

  .viewer-pill.active {
    border-color: var(--accent);
    background: color-mix(in srgb, var(--accent) 18%, var(--surface));
  }

  .viewer-dot {
    width: 10px;
    height: 10px;
    border-radius: 999px;
    flex-shrink: 0;
  }
</style>
