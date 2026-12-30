<script lang="ts">
  import { apiFetch, Dialog } from '@mwap/ui';
  import {
    localStatusMeta,
    type DiscoverItem,
    type DiscoverResult,
    type Genre,
    type StreamingProvider,
    type TitleDetails
  } from '$lib/media.svelte';

  let section = $state<'trending' | 'new' | 'blockbusters' | 'movies' | 'tv'>('trending');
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
  let metaLoaded = $state(false);
  let tmdbConfigured = $state(true);

  let loading = $state(false);
  let errorMsg = $state('');
  let result = $state<DiscoverResult | null>(null);

  // Detail modal state
  let modalOpen = $state(false);
  let detailLoading = $state(false);
  let details = $state<TitleDetails | null>(null);
  let detailError = $state('');
  let reqProfileId = $state<number>(0);
  let reqRootFolder = $state('');
  let requesting = $state(false);
  let requestFeedback = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);

  const visibleGenres = $derived(section === 'tv' ? tvGenres : movieGenres);
  const displayedItems = $derived.by(() => {
    const items = result?.items || [];
    if (!hideInLibrary) return items;
    return items.filter((it) => it.local_status === 'not_in_library');
  });

  async function loadMeta() {
    try {
      const m = await apiFetch<{
        tmdb_configured: boolean;
        region: string;
        providers: StreamingProvider[];
        movie_genres: Genre[];
        tv_genres: Genre[];
      }>('/api/discover/meta');
      tmdbConfigured = m.tmdb_configured;
      if (m.region) region = m.region;
      providers = m.providers || [];
      movieGenres = m.movie_genres || [];
      tvGenres = m.tv_genres || [];
    } catch {
      // ignore
    } finally {
      metaLoaded = true;
    }
  }

  async function loadDiscover() {
    loading = true;
    errorMsg = '';
    try {
      const params = new URLSearchParams();
      params.set('section', section);
      params.set('region', region);
      params.set('page', String(pageNum));
      if (selectedProvider > 0) params.set('provider', String(selectedProvider));
      if (selectedGenre > 0) params.set('genre', String(selectedGenre));
      if (activeQuery.trim()) params.set('q', activeQuery.trim());
      if (section === 'movies') params.set('media_type', 'movie');
      if (section === 'tv') params.set('media_type', 'tv');

      result = await apiFetch<DiscoverResult>(`/api/discover?${params.toString()}`);
      tmdbConfigured = result.configured;
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Failed to load catalog';
    } finally {
      loading = false;
    }
  }

  function selectSection(next: 'trending' | 'new' | 'blockbusters' | 'movies' | 'tv') {
    section = next;
    activeQuery = '';
    searchInput = '';
    selectedGenre = 0;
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
    detailLoading = true;
    detailError = '';
    details = null;
    requestFeedback = null;
    try {
      const d = await apiFetch<TitleDetails>(
        `/api/discover/${encodeURIComponent(item.media_type)}/${item.tmdb_id}`
      );
      details = d;
      reqProfileId = d.arr_options?.quality_profiles?.[0]?.id ?? 0;
      reqRootFolder = d.arr_options?.root_folders?.[0]?.path ?? '';
    } catch (e) {
      detailError = e instanceof Error ? e.message : 'Failed to load title details';
    } finally {
      detailLoading = false;
    }
  }

  async function submitRequest() {
    if (!details || requesting) return;
    requesting = true;
    requestFeedback = null;
    try {
      const res = await apiFetch<{ result: { message: string } }>('/api/requests', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: details.tmdb_id,
          media_type: details.media_type,
          title: details.title,
          year: details.year || 0,
          poster_url: details.poster_url || '',
          quality_profile_id: Number(reqProfileId) || 0,
          root_folder_path: reqRootFolder,
          search_now: true
        })
      });
      requestFeedback = { tone: 'ok', text: res.result?.message || 'Request submitted!' };
      details = {
        ...details,
        local_status: 'monitored',
        local_detail: `Requested via ${details.request_service || 'arr'}`,
        can_request: false
      };
      if (result) {
        result = {
          ...result,
          items: result.items.map((it) =>
            it.tmdb_id === details?.tmdb_id && it.media_type === details?.media_type
              ? { ...it, local_status: 'monitored' }
              : it
          )
        };
      }
    } catch (e) {
      requestFeedback = {
        tone: 'danger',
        text: e instanceof Error ? e.message : 'Failed to submit request'
      };
    } finally {
      requesting = false;
    }
  }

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
      <h1>Streaming Explorer</h1>
      <p class="media-subtitle">
        Browse major streaming platforms via TMDB, cross-referenced live with Plex, Sonarr, and Radarr.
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
    <div class="seg-group" role="tablist" aria-label="Catalog sections">
      <button type="button" class:active={section === 'trending' && !activeQuery} onclick={() => selectSection('trending')}>
        Trending
      </button>
      <button type="button" class:active={section === 'new' && !activeQuery} onclick={() => selectSection('new')}>
        New on Streaming
      </button>
      <button type="button" class:active={section === 'blockbusters' && !activeQuery} onclick={() => selectSection('blockbusters')}>
        Blockbusters
      </button>
      <button type="button" class:active={section === 'movies' && !activeQuery} onclick={() => selectSection('movies')}>
        Movies
      </button>
      <button type="button" class:active={section === 'tv' && !activeQuery} onclick={() => selectSection('tv')}>
        TV Shows
      </button>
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
      <button
        type="button"
        class="chip-btn"
        class:active={selectedProvider === 0}
        onclick={() => toggleProvider(0)}
      >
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

  {#if !tmdbConfigured}
    <div class="mwap-card" style="padding:1.25rem;display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:0.9rem;">
      <div>
        <h2 style="margin:0 0 0.25rem;font-size:1.05rem;">Connect TMDB to unlock Streaming Explorer</h2>
        <p style="margin:0;color:var(--text-muted);font-size:0.9rem;">
          {result?.notice || 'Set TMDB_API_KEY in your environment or save an encrypted override in Settings -> Integrations.'}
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
              <span>{item.year || '—'}</span>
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
      No titles matched the current filters. Try clearing your search or selecting another streaming platform.
    </div>
  {/if}
</section>

<Dialog open={modalOpen} title={details?.title || 'Title Details'} onClose={() => (modalOpen = false)}>
  {#if detailLoading}
    <p style="color:var(--text-muted);margin:0;">Loading title details…</p>
  {:else if detailError}
    <p style="color:var(--danger,#dc2626);margin:0;">{detailError}</p>
  {:else if details}
    {@const st = localStatusMeta(details.local_status)}
    <div style="display:flex;flex-direction:column;gap:0.9rem;">
      {#if details.backdrop_url}
        <img
          src={details.backdrop_url}
          alt=""
          style="width:100%;max-height:220px;object-fit:cover;border-radius:10px;"
        />
      {/if}

      <div style="display:flex;flex-wrap:wrap;gap:0.45rem;align-items:center;">
        <span class="status-pill {st.tone}">{st.label}</span>
        {#if details.local_detail}
          <span style="font-size:0.82rem;color:var(--text-muted);">{details.local_detail}</span>
        {/if}
        {#if details.year}
          <span class="status-pill muted">{details.year}</span>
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
      </div>

      {#if details.overview}
        <p style="margin:0;line-height:1.5;font-size:0.92rem;">{details.overview}</p>
      {/if}

      {#if details.watch_providers && details.watch_providers.length > 0}
        <div>
          <div class="stat-label" style="margin-bottom:0.35rem;">Streaming &amp; Watch Providers ({region})</div>
          <div class="chip-row">
            {#each details.watch_providers as wp (`${wp.category}-${wp.id}`)}
              <span class="status-pill info">
                {wp.name} · {wp.category}
              </span>
            {/each}
          </div>
        </div>
      {/if}

      {#if details.cast && details.cast.length > 0}
        <div>
          <div class="stat-label" style="margin-bottom:0.35rem;">Top Cast</div>
          <div style="display:flex;flex-wrap:wrap;gap:0.4rem;">
            {#each details.cast as c (c.name)}
              <span class="status-pill muted">{c.name}{c.character ? ` (${c.character})` : ''}</span>
            {/each}
          </div>
        </div>
      {/if}

      {#if requestFeedback}
        <div
          class="mwap-card"
          style="padding:0.7rem 0.85rem;border-color:{requestFeedback.tone === 'ok' ? '#16a34a' : '#dc2626'};"
        >
          {requestFeedback.text}
        </div>
      {/if}

      {#if details.local_status === 'not_in_library'}
        <div class="mwap-card" style="padding:0.9rem;display:flex;flex-direction:column;gap:0.65rem;">
          <div class="stat-label">
            1-Tap Request ({details.media_type === 'tv' ? 'Sonarr' : 'Radarr'})
          </div>
          {#if details.arr_options?.configured}
            <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(180px,1fr));gap:0.5rem;">
              <label style="display:flex;flex-direction:column;gap:0.25rem;font-size:0.82rem;">
                <span>Quality Profile</span>
                <select class="mwap-input" bind:value={reqProfileId}>
                  {#each details.arr_options.quality_profiles as qp (qp.id)}
                    <option value={qp.id}>{qp.name}</option>
                  {/each}
                </select>
              </label>
              <label style="display:flex;flex-direction:column;gap:0.25rem;font-size:0.82rem;">
                <span>Root Folder</span>
                <select class="mwap-input" bind:value={reqRootFolder}>
                  {#each details.arr_options.root_folders as rf (rf.id)}
                    <option value={rf.path}>{rf.path}</option>
                  {/each}
                </select>
              </label>
            </div>
            <div>
              <button
                type="button"
                class="mwap-btn mwap-btn-primary"
                disabled={requesting}
                onclick={() => void submitRequest()}
              >
                {requesting ? 'Submitting…' : `Request in ${details.media_type === 'tv' ? 'Sonarr' : 'Radarr'}`}
              </button>
            </div>
          {:else}
            <p style="margin:0;font-size:0.86rem;color:var(--text-muted);">
              {details.media_type === 'tv' ? 'Sonarr' : 'Radarr'} is not configured yet. Add its URL and API key in Settings to enable 1-tap requests.
            </p>
            <div>
              <a href="/settings#integrations" class="mwap-btn mwap-btn-primary">Open Integration Settings</a>
            </div>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</Dialog>
