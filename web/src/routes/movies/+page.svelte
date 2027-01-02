<script lang="ts">
  import { page } from '$app/state';
  import { apiFetch } from '@mwap/ui';
  import CinemaDetailModal from '$lib/components/CinemaDetailModal.svelte';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import CinemaPreviewPane from '$lib/components/CinemaPreviewPane.svelte';
  import GridZoomControl from '$lib/components/GridZoomControl.svelte';
  import LibraryScanBanner from '$lib/components/LibraryScanBanner.svelte';
  import SmartPlayMenu from '$lib/components/SmartPlayMenu.svelte';
  import ViewerStatusDots from '$lib/components/ViewerStatusDots.svelte';
  import {
    isTouchOrCompactViewport,
    matchesViewerFilter,
    mediaStore,
    tmdbImageUrl,
    type CastMember,
    type CinemaLibraryItem,
    type HouseholdViewer,
    type PersonCreditsResponse,
    type PreviewCandidate,
    type ViewerStatusBadge
  } from '$lib/media.svelte';

  let movies = $state<CinemaLibraryItem[]>([]);
  let viewers = $state<HouseholdViewer[]>([]);
  let selectedViewerId = $state('');
  let unwatchedOnly = $state(false);
  let search = $state('');
  let loading = $state(true);
  let activeActor = $state<CastMember | null>(null);
  let actorLoading = $state(false);
  let focusedItem = $state<PreviewCandidate | null>(null);
  let detailItem = $state<PreviewCandidate | null>(null);
  let playingItemId = $state<string | null>(null);
  let playingViewerId = $state('');
  let playResumeSec = $state<number | null>(null);
  let playStartFromZero = $state(false);
  let smartPlayReq = $state<{
    itemId: string;
    title: string;
    statuses: ViewerStatusBadge[];
    cand: PreviewCandidate | null;
  } | null>(null);
  let autoPlayHandled = $state(false);
  let actorQueryHandled = $state(false);

  const visibleMovies = $derived.by(() =>
    movies.filter((m) => matchesViewerFilter(m.viewer_statuses, selectedViewerId, unwatchedOnly))
  );

  async function loadViewers() {
    try {
      const res = await apiFetch<{ viewers?: HouseholdViewer[] }>('/api/viewers');
      viewers = res.viewers || [];
    } catch {
      viewers = [];
    }
  }

  function requestPlay(id: string, fromZero = false, cand: PreviewCandidate | null = null) {
    const matchedMovie = movies.find((m) => m.id === id);
    const resolvedCand = cand || detailItem || focusedItem || (matchedMovie ? toCandidate(matchedMovie) : null);
    if (viewers.length > 0 && !fromZero) {
      smartPlayReq = {
        itemId: id,
        title: resolvedCand?.title || matchedMovie?.title || '',
        statuses: resolvedCand?.viewer_statuses || matchedMovie?.viewer_statuses || [],
        cand: resolvedCand
      };
      return;
    }
    playingViewerId = '';
    playResumeSec = null;
    playStartFromZero = fromZero;
    playingItemId = id;
  }

  function handleSmartPlayChoice(choice: { viewer: HouseholdViewer | null; resumeSec: number; startFromZero: boolean }) {
    const req = smartPlayReq;
    smartPlayReq = null;
    if (!req) return;
    if (choice.viewer) {
      const now = new Date();
      void apiFetch('/api/viewers/watch-event', {
        method: 'POST',
        body: JSON.stringify({
          viewer_id: choice.viewer.id,
          tmdb_id: req.cand?.tmdb_id || 0,
          media_type: 'movie',
          library_item_id: req.itemId,
          title: req.title || 'Movie',
          genres: req.cand?.genres || [],
          source: 'local',
          day_of_week: now.getDay(),
          hour_of_day: now.getHours()
        })
      }).catch(() => {});
    }
    playingViewerId = choice.viewer?.id || '';
    playResumeSec = choice.startFromZero ? 0 : choice.resumeSec > 0 ? choice.resumeSec : null;
    playStartFromZero = choice.startFromZero;
    playingItemId = req.itemId;
  }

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
      viewer_statuses: m.viewer_statuses || [],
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
    void loadViewers();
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
      <h1 style="margin:0;">Movies <span style="font-size:0.88rem;color:var(--text-muted);font-weight:500;">({visibleMovies.length})</span></h1>
    </div>

    <form
      class="media-toolbar"
      onsubmit={(e) => {
        e.preventDefault();
        void loadMovies();
      }}
    >
      {#if viewers.length > 0}
        <select
          class="mwap-input"
          style="width:auto;min-width:110px;"
          aria-label="Filter by viewer"
          bind:value={selectedViewerId}
        >
          <option value="">All Viewers</option>
          {#each viewers as v (v.id)}
            <option value={v.id}>{v.name}</option>
          {/each}
        </select>
        <button
          type="button"
          class="mwap-btn"
          class:mwap-btn-primary={unwatchedOnly}
          aria-pressed={unwatchedOnly}
          onclick={() => (unwatchedOnly = !unwatchedOnly)}
        >
          Unwatched
        </button>
      {/if}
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
        {#each visibleMovies as m (m.id)}
          {@const cand = toCandidate(m)}
          <button
            type="button"
            class="cinema-tile"
            class:selected={focusedItem?.key === cand.key}
            title={m.title}
            onclick={() => selectTile(cand)}
          >
            <div class="poster-media">
              {#if m.poster_url}
                <img src={tmdbImageUrl(m.poster_url, 'w342')} alt={m.title} loading="lazy" decoding="async" />
              {:else}
                <div class="poster-placeholder">{m.title}</div>
              {/if}
              <ViewerStatusDots statuses={m.viewer_statuses} filterViewerId={selectedViewerId} />
            </div>
          </button>
        {/each}
      </div>

      {#if focusedItem}
        <div class="cinema-preview-sticky">
          <CinemaPreviewPane
            item={focusedItem}
            {viewers}
            activeViewerId={selectedViewerId}
            paused={Boolean(playingItemId || detailItem || smartPlayReq)}
            onListChanged={() => void loadMovies()}
            onWatch={(it, fromZero = false) => {
              if (it.library_item_id) {
                requestPlay(it.library_item_id, fromZero, it);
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
    {viewers}
    onClose={() => (detailItem = null)}
    onLibraryChanged={() => void loadMovies()}
    onPlayItem={(id, fromZero = false) => {
      const cand = detailItem;
      detailItem = null;
      requestPlay(id, fromZero, cand);
    }}
    onSelectSimilar={(next) => (detailItem = next)}
    onSelectActor={(actor) => void filterByActor(actor)}
  />
{/if}

{#if smartPlayReq}
  <SmartPlayMenu
    itemId={smartPlayReq.itemId}
    title={smartPlayReq.title}
    {viewers}
    statuses={smartPlayReq.statuses}
    onPlay={handleSmartPlayChoice}
    onCancel={() => (smartPlayReq = null)}
  />
{/if}

{#if playingItemId}
  <CinemaPlayer
    itemId={playingItemId}
    viewerId={playingViewerId}
    resumeSecOverride={playResumeSec}
    startFromZero={playStartFromZero}
    onClose={() => {
      playStartFromZero = false;
      playingViewerId = '';
      playResumeSec = null;
      playingItemId = null;
      void loadMovies();
    }}
    onPlayNext={(nextId) => {
      playStartFromZero = false;
      playResumeSec = null;
      playingItemId = nextId;
    }}
  />
{/if}
