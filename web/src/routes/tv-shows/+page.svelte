<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { apiFetch } from '@mwap/ui';
  import CinemaDetailModal from '$lib/components/CinemaDetailModal.svelte';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import CinemaPreviewPane from '$lib/components/CinemaPreviewPane.svelte';
  import GridZoomControl from '$lib/components/GridZoomControl.svelte';
  import LibraryScanBanner from '$lib/components/LibraryScanBanner.svelte';
  import { mediaStore, type PreviewCandidate, type TVShowGroup } from '$lib/media.svelte';

  let shows = $state<TVShowGroup[]>([]);
  let search = $state('');
  let loading = $state(true);
  let focusedItem = $state<PreviewCandidate | null>(null);
  let detailItem = $state<PreviewCandidate | null>(null);
  let playingItemId = $state<string | null>(null);
  let playStartFromZero = $state(false);
  let queryHandled = $state(false);

  function toCandidate(sh: TVShowGroup): PreviewCandidate {
    return {
      key: `show:${sh.key}`,
      media_type: 'tv',
      tmdb_id: sh.tmdb_id,
      title: sh.title,
      year: sh.year,
      overview: sh.overview,
      poster_url: sh.poster_url,
      backdrop_url: sh.backdrop_url,
      vote_average: sh.vote_average,
      genres: sh.genres,
      trailer_key: sh.trailer_key,
      director: sh.director,
      cast: sh.cast,
      similar: sh.similar,
      local_status: 'in_library',
      watch_progress: sh.watch_progress || null,
      season_count: sh.seasons.length,
      episode_count: sh.episode_count,
      show_group: sh
    };
  }

  async function loadTV() {
    loading = true;
    try {
      const qs = search.trim() ? `?q=${encodeURIComponent(search.trim())}` : '';
      const res = await apiFetch<{ shows: TVShowGroup[] }>(`/api/library/tv${qs}`);
      shows = res.shows || [];
      if (!focusedItem && shows.length > 0) {
        focusedItem = toCandidate(shows[0]);
      }
    } catch {
      shows = [];
    } finally {
      loading = false;
    }
  }

  async function reindex() {
    await mediaStore.startLibraryScan(false);
  }

  $effect(() => {
    void loadTV().then(() => {
      if (queryHandled) return;
      queryHandled = true;
      const playParam = page.url.searchParams.get('play');
      if (playParam) {
        playingItemId = playParam;
        return;
      }
      const showParam = page.url.searchParams.get('show');
      if (showParam) {
        const match = shows.find((s) => s.key === showParam);
        if (match) detailItem = toCandidate(match);
      }
    });
  });
</script>

<svelte:head>
  <title>TV — Cinema</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div style="display:flex;align-items:center;gap:0.75rem;flex-wrap:wrap;">
      <GridZoomControl />
      <h1 style="margin:0;">TV <span style="font-size:0.88rem;color:var(--text-muted);font-weight:500;">({shows.length})</span></h1>
    </div>

    <form
      class="media-toolbar"
      onsubmit={(e) => {
        e.preventDefault();
        void loadTV();
      }}
    >
      <input class="mwap-input" placeholder="Search TV shows…" bind:value={search} />
      <button type="submit" class="mwap-btn">Search</button>
      <button
        type="button"
        class="mwap-btn"
        disabled={Boolean(mediaStore.libraryScan?.running)}
        onclick={() => void reindex()}
      >
        {mediaStore.libraryScan?.running ? 'Scanning…' : 'Scan Library'}
      </button>
    </form>
  </header>

  <LibraryScanBanner onRefresh={() => void loadTV()} />

  {#if loading}
    <p style="color:var(--text-muted);">Loading TV library…</p>
  {:else if shows.length === 0}
    <div class="mwap-card" style="padding:1.5rem;text-align:center;display:grid;gap:0.75rem;justify-items:center;">
      <p style="margin:0;color:var(--text-muted);">
        No TV shows indexed yet. Click <strong>Scan Local Library</strong> to index your <code>/media</code> folders in the background.
      </p>
      <button
        type="button"
        class="mwap-btn mwap-btn-primary"
        disabled={Boolean(mediaStore.libraryScan?.running)}
        onclick={() => void reindex()}
      >
        {mediaStore.libraryScan?.running ? 'Scanning…' : 'Scan Local Library'}
      </button>
    </div>
  {:else}
    <div class="cinema-split-layout" style="--cinema-cols:{mediaStore.uiPrefs.grid_columns};">
      <div class="cinema-grid">
        {#each shows as show (show.key)}
          {@const cand = toCandidate(show)}
          <button
            type="button"
            class="cinema-tile"
            class:selected={focusedItem?.key === cand.key}
            onmouseenter={() => (focusedItem = cand)}
            onfocus={() => (focusedItem = cand)}
            onclick={() => (detailItem = cand)}
          >
            <div class="poster-media">
              {#if show.poster_url}
                <img src={show.poster_url} alt={show.title} loading="lazy" />
              {:else}
                <div class="poster-placeholder">{show.title}</div>
              {/if}
              <div class="poster-top-badges">
                <span class="poster-type">{show.seasons.length}S · {show.episode_count}E</span>
                {#if show.vote_average > 0}
                  <span class="poster-rating">★ {show.vote_average.toFixed(1)}</span>
                {/if}
              </div>
            </div>
            <div class="cinema-tile-title">{show.title}</div>
            <div class="cinema-tile-meta">
              <span>{show.year || '—'}</span>
              <span>In Library</span>
            </div>
          </button>
        {/each}
      </div>

      <div class="cinema-preview-sticky">
        <CinemaPreviewPane
          item={focusedItem}
          onWatch={(it, fromZero = false) => {
            const firstEp =
              it.watch_progress?.library_item_id ||
              it.show_group?.watch_progress?.library_item_id ||
              it.show_group?.seasons?.[0]?.episodes?.[0]?.id;
            if (firstEp) {
              playStartFromZero = fromZero;
              playingItemId = firstEp;
            } else {
              detailItem = it;
            }
          }}
          onMoreInfo={(it) => (detailItem = it)}
        />
      </div>
    </div>
  {/if}
</section>

{#if detailItem}
  <CinemaDetailModal
    candidate={detailItem}
    onClose={() => (detailItem = null)}
    onPlayItem={(id, fromZero = false) => {
      detailItem = null;
      playStartFromZero = fromZero;
      playingItemId = id;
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

{#if playingItemId}
  <CinemaPlayer
    itemId={playingItemId}
    startFromZero={playStartFromZero}
    onClose={() => {
      playStartFromZero = false;
      playingItemId = null;
      void loadTV();
    }}
    onPlayNext={(nextId) => {
      playStartFromZero = false;
      playingItemId = nextId;
    }}
  />
{/if}
