<script lang="ts">
  import { apiFetch, Dialog } from '@mwap/ui';
  import {
    discoverCache,
    localStatusMeta,
    mediaStore,
    type DiscoverItem,
    type DiscoverMetaResponse,
    type DiscoverResult,
    type Genre,
    type LibraryGenreStat,
    type StreamingProvider,
    type TitleDetails
  } from '$lib/media.svelte';

  let mediaKind = $state<'movie' | 'tv'>('movie');
  let releaseFilter = $state<'current' | 'future'>('current');
  let hideInLibrary = $state(false);
  let selectedProvider = $state<number>(0);
  let selectedGenre = $state<number>(0);
  let region = $state('US');
  let searchInput = $state('');
  let activeQuery = $state('');
  let pageNum = $state(1);

  let providers = $state<StreamingProvider[]>([]);
  let movieGenres = $state<Genre[]>([]);
  let tvGenres = $state<Genre[]>([]);
  let libraryMovieGenres = $state<LibraryGenreStat[]>([]);
  let libraryTVGenres = $state<LibraryGenreStat[]>([]);
  let metaLoaded = $state(false);
  let tmdbConfigured = $state(true);

  let loading = $state(false);
  let errorMsg = $state('');
  let result = $state<DiscoverResult | null>(null);

  // Detail modal & Trailer player state
  let modalOpen = $state(false);
  let detailLoading = $state(false);
  let details = $state<TitleDetails | null>(null);
  let detailError = $state('');
  let trailerPlaying = $state(false);
  let actionBusy = $state(false);
  let actionFeedback = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);

  const visibleGenres = $derived(mediaKind === 'tv' ? tvGenres : movieGenres);
  const yourLibraryGenres = $derived(mediaKind === 'tv' ? libraryTVGenres : libraryMovieGenres);
  const displayedItems = $derived.by(() => {
    const items = result?.items || [];
    if (!hideInLibrary) return items;
    return items.filter((it) => it.local_status === 'not_in_library');
  });

  function applyMeta(m: DiscoverMetaResponse) {
    tmdbConfigured = m.tmdb_configured;
    if (m.region) region = m.region;
    providers = m.providers || [];
    movieGenres = m.movie_genres || [];
    tvGenres = m.tv_genres || [];
    libraryMovieGenres = m.library_movie_genres || [];
    libraryTVGenres = m.library_tv_genres || [];
    metaLoaded = true;
  }

  async function loadMeta() {
    const cached = discoverCache.getMeta();
    if (cached) {
      applyMeta(cached.data);
      if (!cached.stale) return;
    }
    try {
      const m = await apiFetch<DiscoverMetaResponse>('/api/discover/meta');
      discoverCache.setMeta(m);
      applyMeta(m);
    } catch {
      metaLoaded = true;
    }
  }

  async function loadDiscover() {
    const params = new URLSearchParams();
    params.set('media_type', mediaKind);
    params.set('release', releaseFilter);
    params.set('region', region);
    params.set('page', String(pageNum));
    if (selectedProvider > 0) params.set('provider', String(selectedProvider));
    if (selectedGenre > 0) params.set('genre', String(selectedGenre));
    if (activeQuery.trim()) params.set('q', activeQuery.trim());

    const cacheKey = params.toString();
    const cached = discoverCache.getResult(cacheKey);
    if (cached) {
      result = cached.data;
      tmdbConfigured = cached.data.configured;
      loading = false;
      errorMsg = '';
      if (!cached.stale) return;
      // Silent background SWR revalidation (zero spinner)
      void apiFetch<DiscoverResult>(`/api/discover?${cacheKey}`)
        .then((fresh) => {
          discoverCache.setResult(cacheKey, fresh);
          if (cacheKey === params.toString()) {
            result = fresh;
            tmdbConfigured = fresh.configured;
          }
        })
        .catch(() => {});
      return;
    }

    loading = true;
    errorMsg = '';
    try {
      const fresh = await apiFetch<DiscoverResult>(`/api/discover?${cacheKey}`);
      discoverCache.setResult(cacheKey, fresh);
      result = fresh;
      tmdbConfigured = fresh.configured;
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Failed to load catalog';
    } finally {
      loading = false;
    }
  }

  function setMediaKind(next: 'movie' | 'tv') {
    mediaKind = next;
    selectedGenre = 0;
    activeQuery = '';
    pageNum = 1;
    void loadDiscover();
  }

  function setReleaseFilter(next: 'current' | 'future') {
    releaseFilter = next;
    activeQuery = '';
    pageNum = 1;
    void loadDiscover();
  }

  function toggleProvider(id: number) {
    selectedProvider = selectedProvider === id ? 0 : id;
    activeQuery = '';
    pageNum = 1;
    void loadDiscover();
  }

  function submitSearch(e: SubmitEvent) {
    e.preventDefault();
    activeQuery = searchInput.trim();
    pageNum = 1;
    void loadDiscover();
  }

  function clearSearch() {
    searchInput = '';
    activeQuery = '';
    pageNum = 1;
    void loadDiscover();
  }

  async function openDetails(item: DiscoverItem) {
    modalOpen = true;
    detailError = '';
    trailerPlaying = false;
    actionFeedback = null;
    const key = `${item.media_type}:${item.tmdb_id}`;
    const cached = discoverCache.getDetails(key);
    if (cached) {
      details = cached.data;
      detailLoading = false;
      if (!cached.stale) return;
      void apiFetch<TitleDetails>(`/api/discover/${encodeURIComponent(item.media_type)}/${item.tmdb_id}`)
        .then((fresh) => {
          discoverCache.setDetails(key, fresh);
          if (details?.tmdb_id === fresh.tmdb_id && details?.media_type === fresh.media_type) {
            details = fresh;
          }
        })
        .catch(() => {});
      return;
    }
    detailLoading = true;
    details = null;
    try {
      const fresh = await apiFetch<TitleDetails>(
        `/api/discover/${encodeURIComponent(item.media_type)}/${item.tmdb_id}`
      );
      discoverCache.setDetails(key, fresh);
      details = fresh;
    } catch (e) {
      detailError = e instanceof Error ? e.message : 'Failed to load title details';
    } finally {
      detailLoading = false;
    }
  }

  async function startNonBlockingDownload() {
    if (!details || actionBusy) return;
    actionBusy = true;
    actionFeedback = null;
    try {
      await apiFetch('/api/downloads', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: details.tmdb_id,
          media_type: details.media_type,
          title: details.title,
          year: details.year || 0,
          poster_url: details.poster_url || '',
          search_now: true
        })
      });
      actionFeedback = {
        tone: 'ok',
        text: `Started download pipeline for ${details.title}! Watch live progress in the Activity pill below.`
      };
      details = { ...details, local_status: 'downloading', local_detail: 'Searching Usenet / NZBGet' };
      await mediaStore.refreshActivities();
    } catch (e) {
      actionFeedback = {
        tone: 'danger',
        text: e instanceof Error ? e.message : 'Failed to start download'
      };
    } finally {
      actionBusy = false;
    }
  }

  async function addToFutureWatchlist() {
    if (!details || actionBusy) return;
    actionBusy = true;
    actionFeedback = null;
    try {
      await apiFetch('/api/watchlist', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: details.tmdb_id,
          media_type: details.media_type,
          title: details.title,
          year: details.year || 0,
          release_date: details.release_date || '',
          poster_url: details.poster_url || '',
          backdrop_url: details.backdrop_url || '',
          auto_download: true
        })
      });
      details = { ...details, in_watchlist: true };
      actionFeedback = {
        tone: 'ok',
        text: `Added ${details.title} to Auto-Download Watchlist. Media will grab it automatically upon release!`
      };
    } catch (e) {
      actionFeedback = {
        tone: 'danger',
        text: e instanceof Error ? e.message : 'Failed to add to watchlist'
      };
    } finally {
      actionBusy = false;
    }
  }

  const isFutureTitle = $derived.by(() => {
    if (!details?.release_date) return releaseFilter === 'future';
    const today = new Date().toISOString().slice(0, 10);
    return details.release_date > today;
  });

  $effect(() => {
    if (!metaLoaded) {
      void loadMeta().then(() => loadDiscover());
    }
  });
</script>

<svelte:head>
  <title>Discover — Media</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div>
      <h1>Discover</h1>
      <p class="media-subtitle">
        Explore Current &amp; Future TV and Movies across streaming platforms, play trailers, download directly, or watchlist for auto-download.
      </p>
    </div>

    <form class="media-toolbar" onsubmit={submitSearch}>
      <input
        class="mwap-input"
        style="min-width:220px;"
        placeholder="Search movies & TV shows…"
        bind:value={searchInput}
        aria-label="Search movies and TV shows"
      />
      <button type="submit" class="mwap-btn mwap-btn-primary">Search</button>
      {#if activeQuery}
        <button type="button" class="mwap-btn" onclick={clearSearch}>Clear</button>
      {/if}
    </form>
  </header>

  <div class="media-toolbar" style="justify-content:space-between;">
    <div style="display:flex;flex-wrap:wrap;gap:0.5rem;align-items:center;">
      <div class="seg-group" role="tablist" aria-label="Media type">
        <button type="button" class:active={mediaKind === 'movie' && !activeQuery} onclick={() => setMediaKind('movie')}>
          Movies
        </button>
        <button type="button" class:active={mediaKind === 'tv' && !activeQuery} onclick={() => setMediaKind('tv')}>
          TV
        </button>
      </div>

      <div class="seg-group" role="tablist" aria-label="Release window">
        <button type="button" class:active={releaseFilter === 'current' && !activeQuery} onclick={() => setReleaseFilter('current')}>
          Current (Available Now)
        </button>
        <button type="button" class:active={releaseFilter === 'future' && !activeQuery} onclick={() => setReleaseFilter('future')}>
          Future (Watchlist)
        </button>
      </div>
    </div>

    <div class="media-toolbar">
      {#if visibleGenres.length > 0}
        <select
          class="mwap-input"
          style="width:auto;min-height:36px;"
          aria-label="Filter by genre"
          value={selectedGenre}
          onchange={(e) => {
            selectedGenre = Number((e.currentTarget as HTMLSelectElement).value) || 0;
            pageNum = 1;
            void loadDiscover();
          }}
        >
          <option value={0}>All Genres</option>
          {#each visibleGenres as g (g.id)}
            <option value={g.id}>{g.name}</option>
          {/each}
        </select>
      {/if}

      <select
        class="mwap-input"
        style="width:auto;min-height:36px;"
        aria-label="Watch provider region"
        bind:value={region}
        onchange={() => {
          pageNum = 1;
          void loadDiscover();
        }}
      >
        <option value="US">US</option>
        <option value="CA">CA</option>
        <option value="GB">UK</option>
        <option value="AU">AU</option>
      </select>

      <label style="display:inline-flex;align-items:center;gap:0.35rem;font-size:0.82rem;color:var(--text-muted);">
        <input type="checkbox" bind:checked={hideInLibrary} />
        <span>Only missing</span>
      </label>
    </div>
  </div>

  {#if providers.length > 0}
    <div class="chip-row" role="group" aria-label="Filter by streaming platform">
      <button type="button" class="chip-btn" class:active={selectedProvider === 0} onclick={() => toggleProvider(0)}>
        All Platforms
      </button>
      {#each providers as prov (prov.id)}
        <button
          type="button"
          class="chip-btn"
          class:active={selectedProvider === prov.id}
          onclick={() => toggleProvider(prov.id)}
        >
          <span class="chip-dot" style="background:{prov.color};"></span>
          <span>{prov.name}</span>
        </button>
      {/each}
    </div>
  {/if}

  {#if yourLibraryGenres.length > 0}
    <div class="chip-row" role="group" aria-label="Your top library genres">
      <span style="font-size:0.78rem;font-weight:700;text-transform:uppercase;letter-spacing:0.04em;color:var(--text-muted);margin-right:0.2rem;">
        Your Genres:
      </span>
      <button
        type="button"
        class="chip-btn"
        class:active={selectedGenre === 0}
        onclick={() => {
          selectedGenre = 0;
          pageNum = 1;
          void loadDiscover();
        }}
      >
        All
      </button>
      {#each yourLibraryGenres as lg (lg.id)}
        <button
          type="button"
          class="chip-btn"
          class:active={selectedGenre === lg.id}
          onclick={() => {
            selectedGenre = selectedGenre === lg.id ? 0 : lg.id;
            activeQuery = '';
            pageNum = 1;
            void loadDiscover();
          }}
        >
          <span>{lg.name}</span>
          <span style="opacity:0.7;font-size:0.74rem;">({lg.count})</span>
        </button>
      {/each}
    </div>
  {/if}

  {#if !tmdbConfigured}
    <div class="mwap-card" style="padding:1.25rem;display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:0.9rem;">
      <div>
        <h2 style="margin:0 0 0.25rem;font-size:1.05rem;">Connect TMDB to unlock Discover</h2>
        <p style="margin:0;color:var(--text-muted);font-size:0.9rem;">
          {result?.notice || 'Set TMDB_API_KEY (v3 key or v4 JWT Bearer token) in Settings -> Integrations.'}
        </p>
      </div>
      <a href="/settings#integrations" class="mwap-btn mwap-btn-primary">Configure Integrations</a>
    </div>
  {/if}

  {#if errorMsg}
    <div class="mwap-card" role="alert" style="padding:0.9rem 1rem;border-color:var(--danger,#dc2626);color:var(--danger,#dc2626);">
      {errorMsg}
    </div>
  {/if}

  {#if loading}
    <div class="poster-grid" aria-busy="true">
      {#each [1, 2, 3, 4, 5, 6, 7, 8] as n (n)}
        <div class="poster-card" style="opacity:0.45;pointer-events:none;">
          <div class="poster-media"></div>
          <div class="poster-body">
            <div style="height:14px;width:80%;background:var(--border);border-radius:4px;"></div>
            <div style="height:12px;width:50%;background:var(--border);border-radius:4px;"></div>
          </div>
        </div>
      {/each}
    </div>
  {:else if result && displayedItems.length > 0}
    <div class="poster-grid">
      {#each displayedItems as item (`${item.media_type}-${item.tmdb_id}`)}
        {@const st = localStatusMeta(item.local_status)}
        <button type="button" class="poster-card" onclick={() => void openDetails(item)}>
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
          <div class="poster-body">
            <div class="poster-title">{item.title}</div>
            <div class="poster-meta">
              <span>{item.release_date?.slice(0, 4) || item.year || 'TBA'}</span>
              <span class="status-pill {st.tone}">{st.label}</span>
            </div>
          </div>
        </button>
      {/each}
    </div>

    {#if result.total_pages > 1}
      <div class="media-toolbar" style="justify-content:center;padding-top:0.5rem;">
        <button
          type="button"
          class="mwap-btn"
          disabled={pageNum <= 1}
          onclick={() => {
            pageNum = Math.max(1, pageNum - 1);
            void loadDiscover();
          }}
        >
          Previous
        </button>
        <span style="font-size:0.88rem;color:var(--text-muted);">
          Page {result.page} of {Math.min(result.total_pages, 500)}
        </span>
        <button
          type="button"
          class="mwap-btn"
          disabled={pageNum >= result.total_pages}
          onclick={() => {
            pageNum = pageNum + 1;
            void loadDiscover();
          }}
        >
          Next
        </button>
      </div>
    {/if}
  {:else if tmdbConfigured && !loading}
    <div class="mwap-card" style="padding:1.5rem;text-align:center;color:var(--text-muted);">
      No titles matched the current filters.
    </div>
  {/if}
</section>

<Dialog open={modalOpen} title={details?.title || 'Title Details'} onClose={() => { modalOpen = false; trailerPlaying = false; }}>
  {#if detailLoading}
    <p style="color:var(--text-muted);margin:0;">Loading title details &amp; trailer…</p>
  {:else if detailError}
    <p style="color:var(--danger,#dc2626);margin:0;">{detailError}</p>
  {:else if details}
    {@const st = localStatusMeta(details.local_status)}
    <div style="display:flex;flex-direction:column;gap:0.9rem;">
      {#if trailerPlaying && details.trailer_embed_url}
        <div style="position:relative;width:100%;aspect-ratio:16/9;border-radius:10px;overflow:hidden;background:#000;">
          <iframe
            src="{details.trailer_embed_url}&autoplay=1"
            title={details.trailer_name || `${details.title} Trailer`}
            style="width:100%;height:100%;border:0;"
            allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture; fullscreen"
            allowfullscreen
            referrerpolicy="strict-origin-when-cross-origin"
          ></iframe>
        </div>
      {:else if details.backdrop_url}
        <div style="position:relative;border-radius:10px;overflow:hidden;">
          <img
            src={details.backdrop_url}
            alt=""
            style="width:100%;max-height:240px;object-fit:cover;display:block;"
          />
          {#if details.trailer_embed_url}
            <button
              type="button"
              class="mwap-btn mwap-btn-primary"
              style="position:absolute;bottom:0.75rem;left:0.75rem;"
              onclick={() => (trailerPlaying = true)}
            >
              ▶ Play Trailer
            </button>
          {/if}
        </div>
      {/if}

      <div style="display:flex;flex-wrap:wrap;gap:0.45rem;align-items:center;">
        <span class="status-pill {st.tone}">{st.label}</span>
        {#if details.in_watchlist}
          <span class="status-pill warn">On Auto-Download Watchlist</span>
        {/if}
        {#if details.release_date}
          <span class="status-pill muted">{details.release_date}</span>
        {/if}
        {#if details.runtime_minutes}
          <span class="status-pill muted">{details.runtime_minutes} min</span>
        {/if}
        {#if details.season_count}
          <span class="status-pill muted">{details.season_count} season{details.season_count === 1 ? '' : 's'}</span>
        {/if}
        {#if details.vote_average > 0}
          <span class="status-pill warn">★ {details.vote_average.toFixed(1)}</span>
        {/if}
        {#if details.trailer_embed_url && !trailerPlaying}
          <button type="button" class="mwap-btn" style="padding:0.2rem 0.65rem;min-height:28px;font-size:0.8rem;" onclick={() => (trailerPlaying = true)}>
            ▶ Watch Trailer
          </button>
        {/if}
      </div>

      {#if details.overview}
        <p style="margin:0;line-height:1.5;font-size:0.92rem;">{details.overview}</p>
      {/if}

      {#if details.watch_providers && details.watch_providers.length > 0}
        <div class="chip-row">
          {#each details.watch_providers as wp (`${wp.category}-${wp.id}`)}
            <span class="status-pill info">{wp.name} · {wp.category}</span>
          {/each}
        </div>
      {/if}

      {#if details.cast && details.cast.length > 0}
        <div style="display:flex;flex-wrap:wrap;gap:0.35rem;">
          {#each details.cast.slice(0, 6) as c (c.name)}
            <span class="status-pill muted">{c.name}</span>
          {/each}
        </div>
      {/if}

      {#if actionFeedback}
        <div
          class="mwap-card"
          style="padding:0.7rem 0.85rem;border-color:{actionFeedback.tone === 'ok' ? '#16a34a' : '#dc2626'};"
        >
          {actionFeedback.text}
        </div>
      {/if}

      <div style="display:flex;flex-wrap:wrap;gap:0.55rem;align-items:center;">
        {#if details.library_item_id}
          <a
            href={details.media_type === 'tv' ? `/tv-shows?play=${details.library_item_id}` : `/movies?play=${details.library_item_id}`}
            class="mwap-btn mwap-btn-primary"
          >
            ▶ Watch Now
          </a>
        {:else if !isFutureTitle && details.local_status === 'not_in_library'}
          <button
            type="button"
            class="mwap-btn mwap-btn-primary"
            disabled={actionBusy}
            onclick={() => void startNonBlockingDownload()}
          >
            {actionBusy ? 'Starting…' : '⬇ Download Now'}
          </button>
        {/if}

        {#if !details.in_watchlist}
          <button
            type="button"
            class="mwap-btn {isFutureTitle ? 'mwap-btn-primary' : ''}"
            disabled={actionBusy}
            onclick={() => void addToFutureWatchlist()}
          >
            {isFutureTitle ? '+ Watchlist (Auto-Download)' : '+ Add to Watchlist'}
          </button>
        {/if}
      </div>
    </div>
  {/if}
</Dialog>
