<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import CinemaDetailModal from '$lib/components/CinemaDetailModal.svelte';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import CinemaPreviewPane from '$lib/components/CinemaPreviewPane.svelte';
  import GridZoomControl from '$lib/components/GridZoomControl.svelte';
  import {
    discoverCache,
    isTouchOrCompactViewport,
    mediaStore,
    type DiscoverItem,
    type DiscoverMetaResponse,
    type DiscoverResult,
    type Genre,
    type LibraryGenreStat,
    type PreviewCandidate,
    type StreamingProvider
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
  let trendingItems = $state<DiscoverItem[]>([]);
  let futureItems = $state<DiscoverItem[]>([]);
  let becauseGenreName = $state('');
  let becauseGenreItems = $state<DiscoverItem[]>([]);

  let focusedItem = $state<PreviewCandidate | null>(null);
  let detailItem = $state<PreviewCandidate | null>(null);
  let openDetailWithNzb = $state(false);
  let playingItemId = $state<string | null>(null);
  let playStartFromZero = $state(false);
  let actionNotice = $state('');

  const visibleGenres = $derived(mediaKind === 'tv' ? tvGenres : movieGenres);
  const quickGenres = $derived.by<{ id: number; name: string; count?: number }[]>(() => {
    const lib = mediaKind === 'tv' ? libraryTVGenres : libraryMovieGenres;
    if (lib.length > 0) return lib;
    return visibleGenres.slice(0, 6);
  });
  const remainingGenres = $derived.by<Genre[]>(() => {
    const shownIds = new Set(quickGenres.map((g) => g.id));
    return visibleGenres.filter((g) => !shownIds.has(g.id));
  });
  const isMoreGenreSelected = $derived(
    selectedGenre > 0 && remainingGenres.some((g) => g.id === selectedGenre)
  );
  const isDefaultBrowse = $derived(
    !activeQuery && selectedProvider === 0 && selectedGenre === 0 && pageNum === 1 && releaseFilter === 'current'
  );
  const displayedItems = $derived.by(() => {
    const items = result?.items || [];
    if (!hideInLibrary) return items;
    return items.filter((it) => it.local_status === 'not_in_library');
  });

  function toCandidate(item: DiscoverItem): PreviewCandidate {
    return {
      key: `disc:${item.media_type}:${item.tmdb_id}`,
      media_type: item.media_type,
      tmdb_id: item.tmdb_id,
      title: item.title,
      year: item.year,
      overview: item.overview,
      poster_url: item.poster_url,
      backdrop_url: item.backdrop_url,
      vote_average: item.vote_average,
      local_status: item.local_status,
      release_date: item.release_date
    };
  }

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

  async function fetchCachedDiscover(qs: string): Promise<DiscoverResult | null> {
    const cached = discoverCache.getResult(qs);
    if (cached) {
      if (cached.stale) {
        void apiFetch<DiscoverResult>(`/api/discover?${qs}`)
          .then((fresh) => discoverCache.setResult(qs, fresh))
          .catch(() => {});
      }
      return cached.data;
    }
    try {
      const fresh = await apiFetch<DiscoverResult>(`/api/discover?${qs}`);
      discoverCache.setResult(qs, fresh);
      return fresh;
    } catch {
      return null;
    }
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

  async function loadCuratedRows() {
    if (!tmdbConfigured) return;
    const [tr, fut] = await Promise.all([
      fetchCachedDiscover(`section=trending&region=${region}&exclude_owned=1&page=1`),
      fetchCachedDiscover(`media_type=${mediaKind}&release=future&region=${region}&exclude_owned=1&page=1`)
    ]);
    if (tr) trendingItems = tr.items || [];
    if (fut) futureItems = fut.items || [];

    const topGenre = (mediaKind === 'tv' ? libraryTVGenres : libraryMovieGenres)[0];
    if (topGenre) {
      becauseGenreName = topGenre.name;
      const bg = await fetchCachedDiscover(
        `media_type=${mediaKind}&release=current&genre=${topGenre.id}&region=${region}&exclude_owned=1&page=1`
      );
      becauseGenreItems = bg?.items || [];
    } else {
      becauseGenreName = '';
      becauseGenreItems = [];
    }
  }

  function selectTile(cand: PreviewCandidate) {
    if (isTouchOrCompactViewport()) {
      openDetailWithNzb = false;
      focusedItem = null;
      detailItem = cand;
      return;
    }
    if (focusedItem?.key === cand.key) {
      openDetailWithNzb = false;
      detailItem = cand;
      return;
    }
    focusedItem = cand;
  }

  function reconcileFocusedItem(nextItems: DiscoverItem[]) {
    if (!focusedItem) return;
    const curKey = focusedItem.key;
    const visibleInMain = nextItems.some((it) => `disc:${it.media_type}:${it.tmdb_id}` === curKey);
    const visibleInCurated =
      isDefaultBrowse &&
      (trendingItems.some((it) => `disc:${it.media_type}:${it.tmdb_id}` === curKey) ||
        becauseGenreItems.some((it) => `disc:${it.media_type}:${it.tmdb_id}` === curKey) ||
        futureItems.some((it) => `disc:${it.media_type}:${it.tmdb_id}` === curKey));
    if (!visibleInMain && !visibleInCurated) {
      focusedItem = null;
    }
  }

  async function loadDiscover() {
    const params = new URLSearchParams();
    params.set('media_type', mediaKind);
    params.set('release', releaseFilter);
    params.set('region', region);
    params.set('exclude_owned', '1');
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
      reconcileFocusedItem(cached.data.items);
      if (!cached.stale) return;
      void apiFetch<DiscoverResult>(`/api/discover?${cacheKey}`)
        .then((fresh) => {
          discoverCache.setResult(cacheKey, fresh);
          if (cacheKey === params.toString()) {
            result = fresh;
            tmdbConfigured = fresh.configured;
            reconcileFocusedItem(fresh.items);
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
      reconcileFocusedItem(fresh.items);
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Failed to load catalog';
    } finally {
      loading = false;
    }
  }

  async function quickDownload(it: PreviewCandidate) {
    actionNotice = '';
    try {
      await apiFetch('/api/downloads', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: it.tmdb_id,
          media_type: it.media_type,
          title: it.title,
          year: it.year || 0,
          poster_url: it.poster_url || '',
          search_now: true
        })
      });
      actionNotice = `Started download pipeline for ${it.title}.`;
      void mediaStore.refreshActivities();
    } catch (e) {
      actionNotice = e instanceof Error ? e.message : 'Download failed';
    }
  }

  async function quickWatchlist(it: PreviewCandidate) {
    actionNotice = '';
    try {
      await apiFetch('/api/watchlist', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: it.tmdb_id,
          media_type: it.media_type,
          title: it.title,
          year: it.year || 0,
          release_date: it.release_date || '',
          poster_url: it.poster_url || '',
          backdrop_url: it.backdrop_url || '',
          auto_download: true
        })
      });
      actionNotice = `Added ${it.title} to Auto-Download Watchlist.`;
    } catch (e) {
      actionNotice = e instanceof Error ? e.message : 'Watchlist failed';
    }
  }

  function setMediaKind(next: 'movie' | 'tv') {
    mediaKind = next;
    selectedGenre = 0;
    activeQuery = '';
    pageNum = 1;
    focusedItem = null;
    void loadDiscover();
    void loadCuratedRows();
  }

  function setReleaseFilter(next: 'current' | 'future') {
    releaseFilter = next;
    activeQuery = '';
    pageNum = 1;
    focusedItem = null;
    void loadDiscover();
  }

  function toggleProvider(id: number) {
    selectedProvider = selectedProvider === id ? 0 : id;
    activeQuery = '';
    pageNum = 1;
    focusedItem = null;
    void loadDiscover();
  }

  function submitSearch(e: SubmitEvent) {
    e.preventDefault();
    activeQuery = searchInput.trim();
    pageNum = 1;
    focusedItem = null;
    void loadDiscover();
  }

  function clearSearch() {
    searchInput = '';
    activeQuery = '';
    pageNum = 1;
    focusedItem = null;
    void loadDiscover();
  }

  $effect(() => {
    void hideInLibrary;
    if (!loading && result) {
      reconcileFocusedItem(displayedItems);
    }
  });

  $effect(() => {
    if (!metaLoaded) {
      void loadMeta().then(() => {
        void loadDiscover();
        void loadCuratedRows();
      });
    }
    if (typeof window === 'undefined') return;
    const onHiddenChanged = (ev: Event) => {
      const d = (ev as CustomEvent<{ media_type: string; tmdb_id: number; hidden: boolean } | undefined>).detail;
      if (!d) return;
      if (d.hidden) {
        const keep = (it: DiscoverItem) => !(it.media_type === d.media_type && it.tmdb_id === d.tmdb_id);
        if (result) result = { ...result, items: (result.items || []).filter(keep) };
        trendingItems = trendingItems.filter(keep);
        futureItems = futureItems.filter(keep);
        becauseGenreItems = becauseGenreItems.filter(keep);
        if (focusedItem && focusedItem.media_type === d.media_type && focusedItem.tmdb_id === d.tmdb_id) {
          focusedItem = null;
        }
        if (detailItem && detailItem.media_type === d.media_type && detailItem.tmdb_id === d.tmdb_id) {
          detailItem = null;
        }
        actionNotice = 'Hidden from Discover. Review anytime under Activity → Hidden Items.';
      } else {
        void loadDiscover();
        void loadCuratedRows();
      }
    };
    window.addEventListener('media:hidden-changed', onHiddenChanged);
    return () => {
      window.removeEventListener('media:hidden-changed', onHiddenChanged);
    };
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
  <title>Discover — Cinema</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div style="display:flex;align-items:center;gap:0.75rem;flex-wrap:wrap;">
      <GridZoomControl />
      <h1 style="margin:0;">Discover</h1>
    </div>

    <form class="media-toolbar" onsubmit={submitSearch}>
      <input
        class="mwap-input"
        style="min-width:210px;"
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

      <a
        href="/activity?tab=hidden"
        class="mwap-btn"
        style="font-size:0.82rem;padding:0.32rem 0.7rem;text-decoration:none;"
      >
        Hidden Items
      </a>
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

  {#if quickGenres.length > 0 || remainingGenres.length > 0}
    <div class="chip-row" role="group" aria-label="Filter by genre">
      <button
        type="button"
        class="chip-btn"
        class:active={selectedGenre === 0}
        onclick={() => {
          selectedGenre = 0;
          activeQuery = '';
          pageNum = 1;
          void loadDiscover();
        }}
      >
        All
      </button>
      {#each quickGenres as lg (lg.id)}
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
          {#if lg.count}
            <span style="opacity:0.7;font-size:0.74rem;">({lg.count})</span>
          {/if}
        </button>
      {/each}
      {#if remainingGenres.length > 0}
        <select
          class="chip-btn chip-more-select"
          class:active={isMoreGenreSelected}
          aria-label="More genres"
          value={isMoreGenreSelected ? selectedGenre : 0}
          onchange={(e) => {
            const val = Number((e.currentTarget as HTMLSelectElement).value) || 0;
            selectedGenre = val;
            activeQuery = '';
            pageNum = 1;
            void loadDiscover();
          }}
        >
          <option value={0}>More ▾</option>
          {#each remainingGenres as g (g.id)}
            <option value={g.id}>{g.name}</option>
          {/each}
        </select>
      {/if}
    </div>
  {/if}

  {#if actionNotice}
    <div class="mwap-card" style="padding:0.7rem 0.9rem;border-color:var(--accent);font-size:0.86rem;">{actionNotice}</div>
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

  <div class="cinema-split-layout" class:no-preview={!focusedItem} style="--cinema-cols:{mediaStore.uiPrefs.grid_columns};">
    <!-- Left 2/3 Curated Sections & Poster Grid -->
    <div style="display:flex;flex-direction:column;gap:1.35rem;min-width:0;">
      {#if isDefaultBrowse && trendingItems.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.55rem;">
          <h2 style="margin:0;font-size:1.05rem;">Trending Now</h2>
          <div class="cinema-grid">
            {#each trendingItems.slice(0, mediaStore.uiPrefs.grid_columns) as item (`tr-${item.media_type}-${item.tmdb_id}`)}
              {@const cand = toCandidate(item)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                title={item.title}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if item.poster_url}
                    <img src={item.poster_url} alt={item.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{item.title}</div>
                  {/if}
                </div>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      {#if loading}
        <p style="color:var(--text-muted);">Loading catalog…</p>
      {:else if result && displayedItems.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.55rem;">
          <h2 style="margin:0;font-size:1.05rem;">
            {#if activeQuery}
              Search Results for “{activeQuery}”
            {:else if releaseFilter === 'future'}
              Coming Soon — Watchlist ({mediaKind === 'tv' ? 'TV' : 'Movies'})
            {:else}
              New &amp; Available Now ({mediaKind === 'tv' ? 'TV' : 'Movies'})
            {/if}
          </h2>
          <div class="cinema-grid">
            {#each displayedItems as item (`${item.media_type}-${item.tmdb_id}`)}
              {@const cand = toCandidate(item)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                title={item.title}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if item.poster_url}
                    <img src={item.poster_url} alt={item.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{item.title}</div>
                  {/if}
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
              <span style="font-size:0.85rem;color:var(--text-muted);">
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
        </section>
      {:else if tmdbConfigured && !loading}
        <div class="mwap-card" style="padding:1.5rem;text-align:center;color:var(--text-muted);">
          No titles matched the current filters.
        </div>
      {/if}

      {#if isDefaultBrowse && becauseGenreName && becauseGenreItems.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.55rem;">
          <h2 style="margin:0;font-size:1.05rem;">Because You Own {becauseGenreName}</h2>
          <div class="cinema-grid">
            {#each becauseGenreItems.slice(0, mediaStore.uiPrefs.grid_columns) as item (`bg-${item.media_type}-${item.tmdb_id}`)}
              {@const cand = toCandidate(item)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                title={item.title}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if item.poster_url}
                    <img src={item.poster_url} alt={item.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{item.title}</div>
                  {/if}
                </div>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      {#if isDefaultBrowse && futureItems.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.55rem;">
          <h2 style="margin:0;font-size:1.05rem;">Coming Soon — Watchlist</h2>
          <div class="cinema-grid">
            {#each futureItems.slice(0, mediaStore.uiPrefs.grid_columns) as item (`fut-${item.media_type}-${item.tmdb_id}`)}
              {@const cand = toCandidate(item)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                title={item.title}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if item.poster_url}
                    <img src={item.poster_url} alt={item.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{item.title}</div>
                  {/if}
                </div>
              </button>
            {/each}
          </div>
        </section>
      {/if}
    </div>

    <!-- Right 1/3 Sticky Preview Pane (hidden until a tile is clicked in Web UI) -->
    {#if focusedItem}
      <div class="cinema-preview-sticky">
        <CinemaPreviewPane
          item={focusedItem}
          paused={Boolean(playingItemId || detailItem)}
          onDownload={(it) => void quickDownload(it)}
          onWatchlist={(it) => void quickWatchlist(it)}
          onPickNZB={(it) => {
            openDetailWithNzb = true;
            detailItem = it;
          }}
          onMoreInfo={(it) => {
            openDetailWithNzb = false;
            detailItem = it;
          }}
          onDismiss={() => (focusedItem = null)}
        />
      </div>
    {/if}
  </div>
</section>

{#if detailItem}
  <CinemaDetailModal
    candidate={detailItem}
    initialOpenNzbPicker={openDetailWithNzb}
    onClose={() => {
      openDetailWithNzb = false;
      detailItem = null;
    }}
    onPlayItem={(id, fromZero = false) => {
      openDetailWithNzb = false;
      detailItem = null;
      playStartFromZero = fromZero;
      playingItemId = id;
    }}
    onSelectSimilar={(next) => {
      openDetailWithNzb = false;
      detailItem = next;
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
    }}
    onPlayNext={(nextId) => {
      playStartFromZero = false;
      playingItemId = nextId;
    }}
  />
{/if}
