<script lang="ts">
  import { page } from '$app/state';
  import { apiFetch } from '@mwap/ui';
  import CinemaDetailModal from '$lib/components/CinemaDetailModal.svelte';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import CinemaPreviewPane from '$lib/components/CinemaPreviewPane.svelte';
  import GridZoomControl from '$lib/components/GridZoomControl.svelte';
  import LibraryScanBanner from '$lib/components/LibraryScanBanner.svelte';
  import {
    isTouchOrCompactViewport,
    mediaStore,
    tmdbImageUrl,
    type CastMember,
    type CinemaLibraryItem,
    type PersonCreditsResponse,
    type PreviewCandidate
  } from '$lib/media.svelte';

  let movies = $state<CinemaLibraryItem[]>([]);
  let search = $state('');
  let loading = $state(true);
  let activeActor = $state<CastMember | null>(null);
  let actorLoading = $state(false);
  let focusedItem = $state<PreviewCandidate | null>(null);
  let detailItem = $state<PreviewCandidate | null>(null);
  let playingItemId = $state<string | null>(null);
  let playStartFromZero = $state(false);
  let autoPlayHandled = $state(false);
  let actorQueryHandled = $state(false);

  function toCandidate(m: CinemaLibraryItem): PreviewCandidate {
    return {
      key: `movie:${m.id}`,
      media_type: 'movie',
      tmdb_id: m.tmdb_id,
      title: m.title,
      year: m.year,
      overview: m.overview,
      poster_url: m.poster_url,
      backdrop_url: m.backdrop_url,
      vote_average: m.vote_average,
      genres: m.genres,
      trailer_key: m.trailer_key,
      director: m.director,
      cast: m.cast,
      similar: m.similar,
      local_status: 'in_library',
      library_item_id: m.id,
      height: m.height,
      hdr: m.hdr,
      video_codec: m.video_codec,
      audio_codec: m.audio_codec,
      audio_channels: m.audio_channels,
      duration_sec: m.duration_sec,
      watch_progress: m.watch_progress || null,
      library_item: m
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

  async function loadMovies() {
    activeActor = null;
    loading = true;
    try {
      const qs = search.trim() ? `?q=${encodeURIComponent(search.trim())}` : '';
      const res = await apiFetch<{ movies: CinemaLibraryItem[] }>(`/api/library/movies${qs}`);
      movies = res.movies || [];
      if (focusedItem && !movies.some((m) => `movie:${m.id}` === focusedItem?.key)) {
        focusedItem = null;
      }
    } catch {
      movies = [];
      focusedItem = null;
    } finally {
      loading = false;
    }
  }

  async function filterByActor(actor: CastMember) {
    detailItem = null;
    activeActor = actor;
    actorLoading = true;
    loading = true;
    try {
      const qs = new URLSearchParams();
      if (actor.id && actor.id > 0) qs.set('id', String(actor.id));
      if (actor.name) qs.set('name', actor.name);
      const res = await apiFetch<PersonCreditsResponse>(`/api/discover/person?${qs.toString()}`);
      activeActor = {
        id: res.person.id || actor.id,
        name: res.person.name || actor.name,
        profile_url: res.person.profile_url || actor.profile_url
      };
      movies = res.library_movies || [];
      if (focusedItem && !movies.some((m) => `movie:${m.id}` === focusedItem?.key)) {
        focusedItem = null;
      }
    } catch {
      movies = [];
      focusedItem = null;
    } finally {
      actorLoading = false;
      loading = false;
    }
  }

  async function reindex() {
    await mediaStore.startLibraryScan(false);
  }

  $effect(() => {
    const actorParam = page.url.searchParams.get('actor');
    const actorIdParam = Number(page.url.searchParams.get('actor_id') || '0');
    if (actorParam && !actorQueryHandled) {
      actorQueryHandled = true;
      void filterByActor({ id: actorIdParam || undefined, name: actorParam });
    } else if (!activeActor) {
      void loadMovies();
    }
    const playParam = page.url.searchParams.get('play');
    if (playParam && !autoPlayHandled) {
      autoPlayHandled = true;
      playingItemId = playParam;
    }
  });
</script>

<svelte:window
  onkeydown={(e) => {
    if (e.key === 'Escape' && focusedItem && !detailItem && !playingItemId) {
      focusedItem = null;
    }
  }}
/>

<svelte:head>
  <title>Movies — Cinema</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div style="display:flex;align-items:center;gap:0.75rem;flex-wrap:wrap;">
      <GridZoomControl />
      <h1 style="margin:0;">Movies <span style="font-size:0.88rem;color:var(--text-muted);font-weight:500;">({movies.length})</span></h1>
    </div>

    <form
      class="media-toolbar"
      onsubmit={(e) => {
        e.preventDefault();
        void loadMovies();
      }}
    >
      <input class="mwap-input" placeholder="Search movies…" bind:value={search} />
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

  <LibraryScanBanner onRefresh={() => void loadMovies()} />

  {#if activeActor}
    <div class="mwap-card" style="padding:0.65rem 0.9rem;display:flex;align-items:center;justify-content:space-between;gap:0.75rem;border-color:var(--accent);">
      <div style="display:flex;align-items:center;gap:0.6rem;">
        {#if activeActor.profile_url}
          <img
            src={tmdbImageUrl(activeActor.profile_url, 'w185')}
            alt={activeActor.name}
            style="width:36px;height:36px;border-radius:999px;object-fit:cover;"
          />
        {/if}
        <span>
          Filtered by actor: <strong>{activeActor.name}</strong>
          {#if !actorLoading}
            <span style="color:var(--text-muted);"> ({movies.length} in library)</span>
          {/if}
        </span>
      </div>
      <button type="button" class="mwap-btn" onclick={() => void loadMovies()}>Clear Filter</button>
    </div>
  {/if}

  {#if loading}
    <p style="color:var(--text-muted);">Loading movies…</p>
  {:else if movies.length === 0}
    <div class="mwap-card" style="padding:1.5rem;text-align:center;display:grid;gap:0.75rem;justify-items:center;">
      <p style="margin:0;color:var(--text-muted);">
        No movies indexed yet. Click <strong>Scan Local Library</strong> to index your <code>/media</code> folders in the background.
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
    <div class="cinema-split-layout" class:no-preview={!focusedItem} style="--cinema-cols:{mediaStore.uiPrefs.grid_columns};">
      <div class="cinema-grid">
        {#each movies as m (m.id)}
          {@const cand = toCandidate(m)}
          <button
            type="button"
            class="cinema-tile"
            class:selected={focusedItem?.key === cand.key}
            onclick={() => selectTile(cand)}
          >
            <div class="poster-media">
              {#if m.poster_url}
                <img src={tmdbImageUrl(m.poster_url, 'w342')} alt={m.title} loading="lazy" decoding="async" />
              {:else}
                <div class="poster-placeholder">{m.title}</div>
              {/if}
              <div class="poster-top-badges">
                <span class="poster-type">{m.height && m.height >= 2000 ? '4K' : m.height ? `${m.height}p` : 'HD'}</span>
                {#if m.hdr}
                  <span class="poster-rating">HDR</span>
                {:else if m.vote_average > 0}
                  <span class="poster-rating">★ {m.vote_average.toFixed(1)}</span>
                {/if}
              </div>
            </div>
            <div class="cinema-tile-title">{m.title}</div>
            <div class="cinema-tile-meta">
              <span>{m.year || '—'}</span>
              <span>{m.audio_channels && m.audio_channels >= 6 ? '5.1' : m.video_codec?.toUpperCase() || ''}</span>
            </div>
          </button>
        {/each}
      </div>

      {#if focusedItem}
        <div class="cinema-preview-sticky">
          <CinemaPreviewPane
            item={focusedItem}
            paused={Boolean(playingItemId || detailItem)}
            onWatch={(it, fromZero = false) => {
              if (it.library_item_id) {
                playStartFromZero = fromZero;
                playingItemId = it.library_item_id;
              }
            }}
            onMoreInfo={(it) => (detailItem = it)}
            onDismiss={() => (focusedItem = null)}
          />
        </div>
      {/if}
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
    onSelectActor={(actor) => void filterByActor(actor)}
  />
{/if}

{#if playingItemId}
  <CinemaPlayer
    itemId={playingItemId}
    startFromZero={playStartFromZero}
    onClose={() => {
      playStartFromZero = false;
      playingItemId = null;
      void loadMovies();
    }}
    onPlayNext={(nextId) => {
      playStartFromZero = false;
      playingItemId = nextId;
    }}
  />
{/if}
