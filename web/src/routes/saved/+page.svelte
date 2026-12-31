<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import CinemaDetailModal from '$lib/components/CinemaDetailModal.svelte';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import CinemaPreviewPane from '$lib/components/CinemaPreviewPane.svelte';
  import GridZoomControl from '$lib/components/GridZoomControl.svelte';
  import {
    isTouchOrCompactViewport,
    mediaStore,
    type PreviewCandidate,
    type WatchlistItem
  } from '$lib/media.svelte';

  let items = $state<WatchlistItem[]>([]);
  let loading = $state(true);
  let filterKind = $state<'all' | 'movie' | 'tv'>('all');
  let focusedItem = $state<PreviewCandidate | null>(null);
  let detailItem = $state<PreviewCandidate | null>(null);
  let playingItemId = $state<string | null>(null);
  let playStartFromZero = $state(false);

  const visibleItems = $derived.by(() => {
    if (filterKind === 'all') return items;
    return items.filter((it) => it.media_type === filterKind);
  });

  function toCandidate(w: WatchlistItem): PreviewCandidate {
    return {
      key: `saved:${w.media_type}:${w.tmdb_id}`,
      media_type: w.media_type,
      tmdb_id: w.tmdb_id,
      title: w.title,
      year: w.year,
      release_date: w.release_date,
      poster_url: w.poster_url,
      backdrop_url: w.backdrop_url,
      library_item_id: w.library_item_id || '',
      local_status:
        w.status === 'ready' && w.library_item_id
          ? 'in_library'
          : w.status === 'downloading'
            ? 'downloading'
            : 'monitored'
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

  async function loadSaved() {
    loading = true;
    try {
      const res = await apiFetch<{ items: WatchlistItem[] }>('/api/watchlist');
      items = res.items || [];
    } catch {
      items = [];
    } finally {
      loading = false;
    }
  }

  async function removeSaved(id: string, e: MouseEvent) {
    e.stopPropagation();
    try {
      await apiFetch(`/api/watchlist/${encodeURIComponent(id)}`, { method: 'DELETE' });
      items = items.filter((x) => x.id !== id);
    } catch {
      // ignore
    }
  }

  $effect(() => {
    void loadSaved();
  });
</script>

<svelte:head>
  <title>Save for Later — Media</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div style="display:flex;align-items:center;gap:0.75rem;flex-wrap:wrap;">
      <GridZoomControl />
      <h1 style="margin:0;">
        Save for Later
        <span style="font-size:0.88rem;color:var(--text-muted);font-weight:500;">({visibleItems.length})</span>
      </h1>
    </div>

    <div class="chip-row" role="group" aria-label="Filter saved titles">
      <button type="button" class="chip-btn" class:active={filterKind === 'all'} onclick={() => (filterKind = 'all')}>
        All ({items.length})
      </button>
      <button type="button" class="chip-btn" class:active={filterKind === 'movie'} onclick={() => (filterKind = 'movie')}>
        Movies ({items.filter((i) => i.media_type === 'movie').length})
      </button>
      <button type="button" class="chip-btn" class:active={filterKind === 'tv'} onclick={() => (filterKind = 'tv')}>
        TV Shows ({items.filter((i) => i.media_type === 'tv').length})
      </button>
    </div>
  </header>

  <div class="cinema-split-layout" class:no-preview={!focusedItem}>
    <div style="min-width:0;">
      {#if loading}
        <p style="color:var(--text-muted);">Loading saved titles…</p>
      {:else if visibleItems.length === 0}
        <div class="mwap-card" style="padding:2rem;text-align:center;">
          <p style="margin:0 0 0.75rem;color:var(--text-muted);">
            Nothing saved yet. Tap the Watchlist eye icon on any movie, show, or episode in Discover to save it for later!
          </p>
          <a href="/discover" class="mwap-btn mwap-btn-primary">Browse Discover</a>
        </div>
      {:else}
        <div class="cinema-grid" style="--cinema-cols:{mediaStore.uiPrefs.grid_columns};">
          {#each visibleItems as w (w.id)}
            {@const cand = toCandidate(w)}
            <div class="saved-tile-wrap">
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                style="width:100%;"
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if w.poster_url}
                    <img src={w.poster_url} alt={w.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{w.title}</div>
                  {/if}
                </div>
                <div class="cinema-tile-title">{w.title}</div>
                <div class="cinema-tile-meta">
                  <span>{w.media_type === 'tv' ? 'TV' : 'Movie'}{w.year ? ` · ${w.year}` : ''}</span>
                  {#if w.status === 'downloading'}
                    <span class="status-pill info" style="font-size:0.65rem;padding:0.05rem 0.35rem;">Downloading</span>
                  {:else if w.status === 'ready'}
                    <span class="status-pill ok" style="font-size:0.65rem;padding:0.05rem 0.35rem;">Ready</span>
                  {/if}
                </div>
              </button>
              <button
                type="button"
                class="saved-remove-btn"
                title="Remove from Save for Later"
                aria-label="Remove {w.title}"
                onclick={(e) => void removeSaved(w.id, e)}
              >
                ✕
              </button>
            </div>
          {/each}
        </div>
      {/if}
    </div>

    {#if focusedItem}
      <div class="cinema-preview-sticky">
        <CinemaPreviewPane
          item={focusedItem}
          onWatch={(it, fromZero = false) => {
            if (it.library_item_id) {
              playStartFromZero = fromZero;
              playingItemId = it.library_item_id;
            } else {
              detailItem = it;
            }
          }}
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
    onClose={() => {
      detailItem = null;
      void loadSaved();
    }}
    onPlayItem={(id, fromZero = false) => {
      detailItem = null;
      playStartFromZero = fromZero;
      playingItemId = id;
    }}
    onSelectSimilar={(next) => (detailItem = next)}
  />
{/if}

{#if playingItemId}
  <CinemaPlayer
    itemId={playingItemId}
    startFromZero={playStartFromZero}
    onClose={() => {
      playingItemId = null;
      playStartFromZero = false;
      void loadSaved();
    }}
    onPlayNext={(nextId) => {
      playStartFromZero = false;
      playingItemId = nextId;
    }}
  />
{/if}

<style>
  .saved-tile-wrap {
    position: relative;
  }

  .saved-remove-btn {
    position: absolute;
    top: 0.35rem;
    right: 0.35rem;
    z-index: 2;
    width: 24px;
    height: 24px;
    padding: 0;
    border-radius: 999px;
    border: 1px solid rgba(255, 255, 255, 0.25);
    background: rgba(15, 23, 42, 0.8);
    color: #f8fafc;
    font-size: 0.72rem;
    font-weight: 700;
    display: grid;
    place-items: center;
    cursor: pointer;
  }

  .saved-remove-btn:hover {
    background: rgba(220, 38, 38, 0.9);
  }
</style>
