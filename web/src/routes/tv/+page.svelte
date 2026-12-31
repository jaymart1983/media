<script lang="ts">
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import CinemaPreviewPane from '$lib/components/CinemaPreviewPane.svelte';
  import {
    discoverCache,
    localStatusMeta,
    mediaStore,
    tmdbImageUrl,
    type CastMember,
    type CinemaLibraryItem,
    type ContinueWatchingItem,
    type DiscoverItem,
    type DiscoverMetaResponse,
    type DiscoverResult,
    type Genre,
    type GenreLibraryRow,
    type LibraryGenreStat,
    type PersonCreditsResponse,
    type PreviewCandidate,
    type ReadyToast,
    type StreamingProvider,
    type TVShowGroup
  } from '$lib/media.svelte';

  const TV_TOKEN_STORAGE_KEY = 'media.tv.token';
  const TV_CACHE_STORAGE_KEY = 'media.tv.snapshot.v1';

  type TVTab = 'home' | 'tv' | 'movies' | 'discover';

  let tvToken = $state('');
  let paired = $state(false);
  let checkingAuth = $state(true);

  // Pairing flow state
  let pairCode = $state('');
  let pollSecret = $state('');
  let pairStatus = $state<'idle' | 'pending' | 'expired' | 'error'>('idle');
  let pairOrigin = $state('');
  let pairError = $state('');

  // Active 4-tab 10-foot Cinema UI state (ZERO admin controls, ZERO brand logo clutter)
  let activeTab = $state<TVTab>('home');
  let continueWatching = $state<ContinueWatchingItem[]>([]);
  let movies = $state<CinemaLibraryItem[]>([]);
  let shows = $state<TVShowGroup[]>([]);
  let topRated = $state<CinemaLibraryItem[]>([]);
  let genreRows = $state<GenreLibraryRow[]>([]);
  let discoverKind = $state<'all' | 'movie' | 'tv'>('all');
  let discoverRelease = $state<'current' | 'future'>('current');
  let discoverProvider = $state(0);
  let discoverGenre = $state(0);
  let discoverProviders = $state<StreamingProvider[]>([]);
  let allMovieGenres = $state<Genre[]>([]);
  let allTVGenres = $state<Genre[]>([]);
  let libMovieGenres = $state<LibraryGenreStat[]>([]);
  let libTVGenres = $state<LibraryGenreStat[]>([]);
  let discoverItems = $state<DiscoverItem[]>([]);
  let loadingContent = $state(false);
  let platformDropdownOpen = $state(false);

  // Preview, Expand-In-Place Details, Actor Filter, Virtualized Movies Window, Settings & Smart Back state
  let focusedItem = $state<PreviewCandidate | null>(null);
  let selectedKey = $state('');
  let expandedItem = $state<PreviewCandidate | null>(null);
  let actorFilter = $state<{
    actor: CastMember;
    loading: boolean;
    libraryMovies: CinemaLibraryItem[];
    libraryShows: TVShowGroup[];
    discoverItems: DiscoverItem[];
  } | null>(null);
  let movieAnchorRow = $state(0);
  let playingItemId = $state<string | null>(null);
  let playStartFromZero = $state(false);
  let settingsOpen = $state(false);
  let moreGenresOpen = $state(false);
  let updateCheckMsg = $state('');
  let readyToast = $state<ReadyToast | null>(null);
  let exitPromptVisible = $state(false);
  let lastBackOnTopbarMs = 0;
  let lastNavKeyMs = 0;
  let previewDebounceTimer: number | null = null;
  let lastFocusedTileEl: HTMLElement | null = null;
  let leftScrollEl = $state<HTMLElement | null>(null);
  let hasNativeBridge = $state(false);

  const MOVIE_EST_ROW_PX = 148;
  const movieCols = $derived(Math.max(4, Math.min(8, mediaStore.uiPrefs.grid_columns || 6)));
  const movieTotalRows = $derived(Math.ceil(movies.length / movieCols));
  const movieWinStartRow = $derived(Math.max(0, movieAnchorRow - 3));
  const movieWinEndRow = $derived(Math.min(movieTotalRows, movieAnchorRow + 7));
  const visibleMovies = $derived.by(() => {
    const startIdx = movieWinStartRow * movieCols;
    const endIdx = Math.min(movies.length, movieWinEndRow * movieCols);
    return movies.slice(startIdx, endIdx).map((m, offset) => ({ item: m, idx: startIdx + offset }));
  });
  const movieTopSpacerPx = $derived(movieWinStartRow * MOVIE_EST_ROW_PX);
  const movieBottomSpacerPx = $derived(Math.max(0, movieTotalRows - movieWinEndRow) * MOVIE_EST_ROW_PX);

  let pollTimer: number | null = null;
  let sseSource: EventSource | null = null;

  function setFocusedImmediate(cand: PreviewCandidate | null) {
    if (previewDebounceTimer !== null) {
      window.clearTimeout(previewDebounceTimer);
      previewDebounceTimer = null;
    }
    selectedKey = cand?.key || '';
    focusedItem = cand;
  }

  function scheduleFocusedItem(cand: PreviewCandidate) {
    selectedKey = cand.key;
    if (previewDebounceTimer !== null) {
      window.clearTimeout(previewDebounceTimer);
    }
    // Short 110ms dwell debounce keeps rapid D-pad scrolling at 60fps with zero preview churn
    previewDebounceTimer = window.setTimeout(() => {
      previewDebounceTimer = null;
      focusedItem = cand;
    }, 110);
  }

  const visibleTVGenres = $derived.by<Genre[]>(() => {
    if (discoverKind === 'tv') return allTVGenres;
    if (discoverKind === 'movie') return allMovieGenres;
    // 'all': deduplicated union of movie + TV genres sorted cleanly
    const seen = new Map<number, Genre>();
    for (const g of allMovieGenres) seen.set(g.id, g);
    for (const g of allTVGenres) {
      if (!seen.has(g.id)) seen.set(g.id, g);
    }
    return Array.from(seen.values()).sort((a, b) => a.name.localeCompare(b.name));
  });
  const selectedGenreObj = $derived(visibleTVGenres.find((g) => g.id === discoverGenre) || null);
  const selectedPlatformObj = $derived(discoverProviders.find((p) => p.id === discoverProvider) || null);

  function tvHeaders(): Record<string, string> {
    const h: Record<string, string> = { 'Content-Type': 'application/json' };
    if (tvToken) h['Authorization'] = `Bearer ${tvToken}`;
    return h;
  }

  async function tvFetch<T>(url: string, init?: globalThis.RequestInit): Promise<T> {
    const res = await fetch(url, {
      ...init,
      headers: {
        ...tvHeaders(),
        ...(init?.headers as Record<string, string> | undefined)
      }
    });
    if (res.status === 401) {
      unpairTV();
      throw new Error('TV session expired or revoked');
    }
    if (!res.ok) {
      const txt = await res.text();
      throw new Error(txt || `HTTP ${res.status}`);
    }
    return res.json() as Promise<T>;
  }

  function fromMovie(m: CinemaLibraryItem): PreviewCandidate {
    return {
      key: `movie:${m.id}`,
      media_type: m.media_type,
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

  function fromShow(sh: TVShowGroup): PreviewCandidate {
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

  function fromDiscover(d: DiscoverItem): PreviewCandidate {
    return {
      key: `disc:${d.media_type}:${d.tmdb_id}`,
      media_type: d.media_type,
      tmdb_id: d.tmdb_id,
      title: d.title,
      year: d.year,
      overview: d.overview,
      poster_url: d.poster_url,
      backdrop_url: d.backdrop_url,
      vote_average: d.vote_average,
      local_status: d.local_status,
      release_date: d.release_date
    };
  }

  function scrollContainerToCenter(container: HTMLElement, target: HTMLElement, rapid = false) {
    const cRect = container.getBoundingClientRect();
    const tRect = target.getBoundingClientRect();
    const startTop = container.scrollTop;
    const targetCenter = startTop + (tRect.top - cRect.top) + tRect.height / 2;
    const maxScroll = Math.max(0, container.scrollHeight - container.clientHeight);
    const desiredTop = Math.max(0, Math.min(maxScroll, targetCenter - container.clientHeight * 0.46));
    if (Math.abs(desiredTop - startTop) < 4) return;
    container.scrollTo({ top: desiredTop, behavior: rapid ? 'auto' : 'smooth' });
  }

  function scrollExpandedToTop() {
    const expScroll = document.querySelector<HTMLElement>('[data-tv-expanded-scroll]');
    if (expScroll) {
      expScroll.scrollTo({ top: 0, behavior: 'auto' });
    }
  }

  function scrollHorizStripToCenter(strip: HTMLElement, target: HTMLElement) {
    const sRect = strip.getBoundingClientRect();
    const tRect = target.getBoundingClientRect();
    const targetCenter = strip.scrollLeft + (tRect.left - sRect.left) + tRect.width / 2;
    const maxScroll = Math.max(0, strip.scrollWidth - strip.clientWidth);
    const desiredLeft = Math.max(0, Math.min(maxScroll, targetCenter - strip.clientWidth / 2));
    strip.scrollTo({ left: desiredLeft, behavior: 'smooth' });
  }

  function openTileDetails(cand: PreviewCandidate, ev?: MouseEvent) {
    lastFocusedTileEl = (ev?.currentTarget as HTMLElement | null) || (document.activeElement as HTMLElement | null);
    setFocusedImmediate(cand);
    expandedItem = cand;
    queueMicrotask(() => {
      scrollExpandedToTop();
      const primary =
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-expanded-primary]') ||
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-focusable]');
      primary?.focus({ preventScroll: true });
    });
  }

  async function selectActorFilter(actor: CastMember) {
    expandedItem = null;
    const cacheKey = `tv:${actor.id || 0}:${actor.name.toLowerCase()}`;
    const cached = discoverCache.getPerson(cacheKey);
    if (cached) {
      const d = cached.data;
      actorFilter = {
        actor: {
          id: d.person.id || actor.id,
          name: d.person.name || actor.name,
          profile_url: d.person.profile_url || actor.profile_url
        },
        loading: false,
        libraryMovies: d.library_movies || [],
        libraryShows: d.library_shows || [],
        discoverItems: d.discover_items || []
      };
      leftScrollEl?.scrollTo({ top: 0 });
      if (d.library_movies?.length) setFocusedImmediate(fromMovie(d.library_movies[0]));
      else if (d.library_shows?.length) setFocusedImmediate(fromShow(d.library_shows[0]));
      else if (d.discover_items?.length) setFocusedImmediate(fromDiscover(d.discover_items[0]));
      queueMicrotask(() => {
        const first =
          leftScrollEl?.querySelector<HTMLElement>('.cinema-grid [data-tv-focusable]') ||
          leftScrollEl?.querySelector<HTMLElement>('[data-tv-focusable]');
        first?.focus({ preventScroll: true });
      });
      if (!cached.stale) return;
    } else {
      actorFilter = {
        actor,
        loading: true,
        libraryMovies: [],
        libraryShows: [],
        discoverItems: []
      };
      leftScrollEl?.scrollTo({ top: 0 });
      queueMicrotask(() => {
        leftScrollEl?.querySelector<HTMLElement>('[data-tv-actor-clear]')?.focus({ preventScroll: true });
      });
    }

    try {
      const qs = new URLSearchParams();
      if (actor.id && actor.id > 0) qs.set('id', String(actor.id));
      if (actor.name) qs.set('name', actor.name);
      const res = await tvFetch<PersonCreditsResponse>(`/api/discover/person?${qs.toString()}`);
      discoverCache.setPerson(cacheKey, res);
      if (!actorFilter || actorFilter.actor.name.toLowerCase() !== actor.name.toLowerCase()) return;
      actorFilter = {
        actor: {
          id: res.person.id || actor.id,
          name: res.person.name || actor.name,
          profile_url: res.person.profile_url || actor.profile_url
        },
        loading: false,
        libraryMovies: res.library_movies || [],
        libraryShows: res.library_shows || [],
        discoverItems: res.discover_items || []
      };
      if (res.library_movies?.length) setFocusedImmediate(fromMovie(res.library_movies[0]));
      else if (res.library_shows?.length) setFocusedImmediate(fromShow(res.library_shows[0]));
      else if (res.discover_items?.length) setFocusedImmediate(fromDiscover(res.discover_items[0]));
      queueMicrotask(() => {
        const first =
          leftScrollEl?.querySelector<HTMLElement>('.cinema-grid [data-tv-focusable]') ||
          leftScrollEl?.querySelector<HTMLElement>('[data-tv-actor-clear]');
        first?.focus({ preventScroll: true });
      });
    } catch {
      if (actorFilter) actorFilter = { ...actorFilter, loading: false };
    }
  }

  function clearActorFilter() {
    actorFilter = null;
    leftScrollEl?.scrollTo({ top: 0 });
    queueMicrotask(() => {
      if (lastFocusedTileEl && document.contains(lastFocusedTileEl)) {
        lastFocusedTileEl.focus({ preventScroll: true });
      } else {
        const first = leftScrollEl?.querySelector<HTMLElement>('[data-tv-focusable]');
        (first || getActiveTopNavEl())?.focus({ preventScroll: true });
      }
    });
  }

  function closeModalAndRestoreFocus() {
    if (playingItemId) {
      playingItemId = null;
      if (expandedItem) {
        queueMicrotask(() => {
          const primary =
            document.querySelector<HTMLElement>('.tv-right-pane [data-tv-expanded-primary]') ||
            document.querySelector<HTMLElement>('.tv-right-pane [data-tv-focusable]');
          primary?.focus({ preventScroll: true });
        });
        return;
      }
    } else if (expandedItem) {
      expandedItem = null;
    }
    queueMicrotask(() => {
      if (lastFocusedTileEl && document.contains(lastFocusedTileEl)) {
        lastFocusedTileEl.focus({ preventScroll: true });
        if (leftScrollEl && leftScrollEl.contains(lastFocusedTileEl)) {
          scrollContainerToCenter(leftScrollEl, lastFocusedTileEl, true);
        }
      }
    });
  }

  function openSettingsDrawer() {
    updateCheckMsg = '';
    settingsOpen = true;
    queueMicrotask(() => {
      const first = document.querySelector<HTMLElement>('.tv-settings-drawer [data-tv-focusable]');
      first?.focus();
    });
  }

  function closeSettingsDrawer() {
    settingsOpen = false;
    queueMicrotask(() => {
      const gear = document.querySelector<HTMLElement>('[data-tv-gear]');
      gear?.focus();
    });
  }

  function openMoreGenresModal() {
    platformDropdownOpen = false;
    moreGenresOpen = true;
    queueMicrotask(() => {
      const active =
        document.querySelector<HTMLElement>('.tv-more-genres-modal [data-tv-focusable].active') ||
        document.querySelector<HTMLElement>('.tv-more-genres-modal [data-tv-focusable]');
      active?.focus();
    });
  }

  function closeMoreGenresModal() {
    moreGenresOpen = false;
    queueMicrotask(() => {
      const btn = document.querySelector<HTMLElement>('[data-tv-more-genres]');
      btn?.focus();
    });
  }

  function openPlatformDropdown() {
    moreGenresOpen = false;
    platformDropdownOpen = true;
    queueMicrotask(() => {
      const active =
        document.querySelector<HTMLElement>('.tv-platform-modal [data-tv-focusable].active') ||
        document.querySelector<HTMLElement>('.tv-platform-modal [data-tv-focusable]');
      active?.focus();
    });
  }

  function closePlatformDropdown() {
    platformDropdownOpen = false;
    queueMicrotask(() => {
      const btn = document.querySelector<HTMLElement>('[data-tv-platform-dropdown]');
      btn?.focus();
    });
  }

  function triggerNativeUpdateCheck() {
    const bridge = (
      window as unknown as {
        MediaTVBridge?: { checkForUpdate?: () => void; openServerSettings?: () => void };
      }
    ).MediaTVBridge;
    if (bridge?.checkForUpdate) {
      bridge.checkForUpdate();
      updateCheckMsg = 'Checking server for a newer Google TV APK…';
    } else {
      updateCheckMsg = 'Running in web browser (APK self-updater is active inside the Google TV app).';
    }
  }

  function triggerNativeServerSettings() {
    const bridge = (
      window as unknown as { MediaTVBridge?: { openServerSettings?: () => void } }
    ).MediaTVBridge;
    bridge?.openServerSettings?.();
  }

  function formattedPairCode(): string {
    if (pairCode.length === 6) return `${pairCode.slice(0, 3)}-${pairCode.slice(3)}`;
    return pairCode;
  }

  async function startPairing() {
    pairStatus = 'pending';
    pairError = '';
    try {
      const res = await fetch('/api/tv/pair/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ device_name: 'Living Room TV' })
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = (await res.json()) as { code: string; poll_secret: string };
      pairCode = data.code;
      pollSecret = data.poll_secret;
      beginPolling();
    } catch (e) {
      pairStatus = 'error';
      pairError = e instanceof Error ? e.message : 'Unable to start pairing';
    }
  }

  function stopPolling() {
    if (pollTimer !== null) {
      window.clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  function notifyNativeBridgePaired(tok: string) {
    if (!tok || typeof window === 'undefined') return;
    const bridge = (window as unknown as { MediaTVBridge?: { onPaired?: (t: string) => void } }).MediaTVBridge;
    bridge?.onPaired?.(tok);
  }

  function beginPolling() {
    stopPolling();
    pollTimer = window.setInterval(async () => {
      if (!pairCode || !pollSecret) return;
      try {
        const res = await fetch(
          `/api/tv/pair/poll?code=${encodeURIComponent(pairCode)}&secret=${encodeURIComponent(pollSecret)}`
        );
        if (!res.ok) return;
        const data = (await res.json()) as { status: string; device_token?: string };
        if (data.status === 'approved' && data.device_token) {
          stopPolling();
          tvToken = data.device_token;
          localStorage.setItem(TV_TOKEN_STORAGE_KEY, tvToken);
          notifyNativeBridgePaired(tvToken);
          paired = true;
          connectTVStream();
          await loadAllTabs();
        } else if (data.status === 'expired') {
          stopPolling();
          pairStatus = 'expired';
        }
      } catch {
        // retry next tick
      }
    }, 3000);
  }

  function connectTVStream() {
    if (sseSource) {
      sseSource.close();
      sseSource = null;
    }
    const qs = tvToken ? `?tv_token=${encodeURIComponent(tvToken)}` : '';
    const es = new EventSource(`/api/tv/events/stream${qs}`);
    sseSource = es;
    es.addEventListener('message', (evt) => {
      try {
        const parsed = JSON.parse((evt as MessageEvent).data) as { type: string; data: unknown };
        if (parsed.type === 'activity.ready' && parsed.data && typeof parsed.data === 'object') {
          readyToast = parsed.data as ReadyToast;
          void loadHomeAndLibrary();
        } else if (parsed.type === 'library.updated') {
          void loadHomeAndLibrary();
        }
      } catch {
        // ignore malformed frames
      }
    });
  }

  function unpairTV() {
    settingsOpen = false;
    stopPolling();
    if (sseSource) {
      sseSource.close();
      sseSource = null;
    }
    tvToken = '';
    localStorage.removeItem(TV_TOKEN_STORAGE_KEY);
    paired = false;
    void startPairing();
  }

  function hydrateSnapshotFromCache() {
    try {
      const raw = localStorage.getItem(TV_CACHE_STORAGE_KEY);
      if (!raw) return;
      const snap = JSON.parse(raw) as {
        savedAt: number;
        continueWatching?: ContinueWatchingItem[];
        topRated?: CinemaLibraryItem[];
        genreRows?: GenreLibraryRow[];
        movies?: CinemaLibraryItem[];
        shows?: TVShowGroup[];
      };
      if (!snap || Date.now() - (snap.savedAt || 0) > 24 * 60 * 60 * 1000) return;
      if (snap.continueWatching) continueWatching = snap.continueWatching;
      if (snap.topRated) topRated = snap.topRated;
      if (snap.genreRows) genreRows = snap.genreRows;
      if (snap.movies) movies = snap.movies;
      if (snap.shows) shows = snap.shows;
      if (!focusedItem) {
        if (continueWatching.length > 0) setFocusedImmediate(fromMovie(continueWatching[0].item));
        else if (movies.length > 0) setFocusedImmediate(fromMovie(movies[0]));
        else if (shows.length > 0) setFocusedImmediate(fromShow(shows[0]));
      }
    } catch {
      // ignore corrupted/quota localStorage
    }
  }

  function persistSnapshotToCache() {
    try {
      // Keep snapshot compact (~400KB) so localStorage stays fast and well under 5MB quota
      const compactMovie = (m: CinemaLibraryItem): CinemaLibraryItem => ({
        ...m,
        cast: undefined,
        similar: undefined
      });
      localStorage.setItem(
        TV_CACHE_STORAGE_KEY,
        JSON.stringify({
          savedAt: Date.now(),
          continueWatching,
          topRated: topRated.slice(0, 18).map(compactMovie),
          genreRows: genreRows.map((gr) => ({ genre: gr.genre, items: gr.items.slice(0, 12).map(compactMovie) })),
          movies: movies.map(compactMovie),
          shows: shows.map((sh) => ({ ...sh, cast: undefined, similar: undefined }))
        })
      );
    } catch {
      // ignore quota errors
    }
  }

  async function loadHomeAndLibrary() {
    const hadData = movies.length > 0 || shows.length > 0;
    if (!hadData) loadingContent = true;
    try {
      const [homeRes, libRes] = await Promise.all([
        tvFetch<{
          continue_watching: ContinueWatchingItem[];
          top_rated?: CinemaLibraryItem[];
          genre_rows?: GenreLibraryRow[];
        }>('/api/tv/home'),
        tvFetch<{ movies: CinemaLibraryItem[]; shows: TVShowGroup[] }>('/api/library')
      ]);
      continueWatching = homeRes.continue_watching || [];
      topRated = homeRes.top_rated || [];
      genreRows = homeRes.genre_rows || [];
      movies = libRes.movies || [];
      shows = libRes.shows || [];
      persistSnapshotToCache();
      if (!focusedItem) {
        if (continueWatching.length > 0) setFocusedImmediate(fromMovie(continueWatching[0].item));
        else if (movies.length > 0) setFocusedImmediate(fromMovie(movies[0]));
        else if (shows.length > 0) setFocusedImmediate(fromShow(shows[0]));
      }
    } catch {
      // handled in tvFetch
    } finally {
      loadingContent = false;
    }
  }

  async function loadDiscoverMeta() {
    try {
      const m = await tvFetch<DiscoverMetaResponse>('/api/discover/meta');
      discoverProviders = m.providers || [];
      allMovieGenres = m.movie_genres || [];
      allTVGenres = m.tv_genres || [];
      libMovieGenres = m.library_movie_genres || [];
      libTVGenres = m.library_tv_genres || [];
    } catch {
      // ignore
    }
  }

  async function loadDiscover() {
    const params = new URLSearchParams();
    params.set('media_type', discoverKind);
    params.set('release', discoverRelease);
    params.set('page', '1');
    if (discoverProvider > 0) params.set('provider', String(discoverProvider));
    if (discoverGenre > 0) params.set('genre', String(discoverGenre));

    const qs = params.toString();
    const key = `tv:${qs}`;
    const cached = discoverCache.getResult(key);
    if (cached) {
      discoverItems = cached.data.items || [];
      if (!focusedItem && discoverItems.length > 0) focusedItem = fromDiscover(discoverItems[0]);
      if (!cached.stale) return;
      void tvFetch<DiscoverResult>(`/api/discover?${qs}`)
        .then((fresh) => {
          discoverCache.setResult(key, fresh);
          discoverItems = fresh.items || [];
        })
        .catch(() => {});
      return;
    }
    try {
      const res = await tvFetch<DiscoverResult>(`/api/discover?${qs}`);
      discoverCache.setResult(key, res);
      discoverItems = res.items || [];
      if (activeTab === 'discover' && discoverItems.length > 0) {
        focusedItem = fromDiscover(discoverItems[0]);
      }
    } catch {
      discoverItems = [];
    }
  }

  async function loadAllTabs() {
    hydrateSnapshotFromCache();
    focusTopNav();
    await mediaStore.refreshUIPrefs(tvToken);
    await Promise.all([loadHomeAndLibrary(), loadDiscoverMeta(), loadDiscover()]);
  }

  function getActiveTopNavEl(): HTMLElement | null {
    return (
      document.querySelector<HTMLElement>('.tv-topbar [data-tv-topbar].active') ||
      document.querySelector<HTMLElement>('.tv-topbar [data-tv-focusable]')
    );
  }

  function focusTopNav() {
    queueMicrotask(() => {
      getActiveTopNavEl()?.focus({ preventScroll: true });
    });
  }

  function isFocusableVisible(el: HTMLElement): boolean {
    // Inactive tabs are unmounted by Svelte, so avoiding el.offsetParent eliminates 100+ forced reflows per keypress!
    return !el.hasAttribute('disabled');
  }

  function getFocusableIn(root: ParentNode | null): HTMLElement[] {
    if (!root) return [];
    return Array.from(root.querySelectorAll<HTMLElement>('[data-tv-focusable]')).filter(
      isFocusableVisible
    );
  }

  function focusTVElement(el: HTMLElement | null, rapid = false) {
    if (!el) return;
    el.focus({ preventScroll: true });
    if (el.closest('[data-tv-expanded-top-row]')) {
      scrollExpandedToTop();
    } else if (leftScrollEl && leftScrollEl.contains(el)) {
      scrollContainerToCenter(leftScrollEl, el, rapid);
    } else {
      const expScroll = document.querySelector<HTMLElement>('[data-tv-expanded-scroll]');
      if (expScroll && expScroll.contains(el)) {
        scrollContainerToCenter(expScroll, el, rapid);
      }
      const targetStrip = el.closest<HTMLElement>('[data-tv-horiz-strip]');
      if (targetStrip) {
        scrollHorizStripToCenter(targetStrip, el);
      }
    }
  }

  function focusVirtualizedMovieIndex(nextIdx: number, rapid: boolean) {
    if (movies.length === 0) return;
    const clamped = Math.max(0, Math.min(movies.length - 1, nextIdx));
    const targetRow = Math.floor(clamped / movieCols);
    if (Math.abs(targetRow - movieAnchorRow) >= 2) {
      movieAnchorRow = targetRow;
    }
    const tryFocus = () => {
      const el = leftScrollEl?.querySelector<HTMLElement>(`[data-movie-idx="${clamped}"]`);
      if (el) {
        focusTVElement(el, rapid);
        return true;
      }
      return false;
    };
    if (!tryFocus()) {
      movieAnchorRow = targetRow;
      requestAnimationFrame(() => {
        tryFocus();
      });
    }
  }

  function getGridColumnCount(grid: HTMLElement, tiles: HTMLElement[]): number {
    if (grid.hasAttribute('data-tv-virtual-movies')) {
      return movieCols;
    }
    const prefsCols = mediaStore.uiPrefs.grid_columns || 6;
    if (prefsCols >= 4 && prefsCols <= 8) return prefsCols;
    if (tiles.length >= 2) {
      const firstTop = tiles[0].getBoundingClientRect().top;
      let count = 1;
      for (let i = 1; i < tiles.length; i++) {
        if (Math.abs(tiles[i].getBoundingClientRect().top - firstTop) <= 8) count++;
        else break;
      }
      if (count >= 1) return count;
    }
    return 6;
  }

  function getLeftScrollZones(): HTMLElement[] {
    if (!leftScrollEl) return [];
    return Array.from(
      leftScrollEl.querySelectorAll<HTMLElement>('.tv-actor-banner, .tv-filters, .tv-genre-row, .cinema-grid')
    ).filter((zone) => zone.querySelector('[data-tv-focusable]:not([disabled])') !== null);
  }

  function pickClosestInVisualBand(
    items: HTMLElement[],
    refX: number,
    preferBottom: boolean
  ): HTMLElement | null {
    if (items.length === 0) return null;
    const measured = items.map((el) => {
      const r = el.getBoundingClientRect();
      return { el, x: r.left + r.width / 2, y: r.top + r.height / 2 };
    });
    const edgeY = preferBottom
      ? Math.max(...measured.map((m) => m.y))
      : Math.min(...measured.map((m) => m.y));
    const band = measured.filter((m) => Math.abs(m.y - edgeY) <= 16);
    band.sort((a, b) => Math.abs(a.x - refX) - Math.abs(b.x - refX));
    return band[0]?.el || items[preferBottom ? items.length - 1 : 0];
  }

  function pickWrappedRowNeighbor(
    rowItems: HTMLElement[],
    active: HTMLElement,
    dir: 'up' | 'down'
  ): HTMLElement | null {
    const aRect = active.getBoundingClientRect();
    const ax = aRect.left + aRect.width / 2;
    const candidates = rowItems
      .filter((el) => el !== active)
      .map((el) => {
        const r = el.getBoundingClientRect();
        return { el, x: r.left + r.width / 2, y: r.top + r.height / 2, top: r.top, bottom: r.bottom };
      })
      .filter((m) => (dir === 'down' ? m.top >= aRect.bottom - 4 : m.bottom <= aRect.top + 4));
    if (candidates.length === 0) return null;
    const nearestY =
      dir === 'down'
        ? Math.min(...candidates.map((m) => m.y))
        : Math.max(...candidates.map((m) => m.y));
    const line = candidates.filter((m) => Math.abs(m.y - nearestY) <= 16);
    line.sort((a, b) => Math.abs(a.x - ax) - Math.abs(b.x - ax));
    return line[0]?.el || null;
  }

  function focusExpandedPrimary() {
    scrollExpandedToTop();
    const primary =
      document.querySelector<HTMLElement>('.tv-right-pane [data-tv-expanded-primary]') ||
      document.querySelector<HTMLElement>('.tv-right-pane [data-tv-expanded-top-action]') ||
      getFocusableIn(document.querySelector('.tv-right-pane'))[0] ||
      null;
    focusTVElement(primary);
  }

  function getExpandedGroups(): HTMLElement[] {
    const pane = document.querySelector('.tv-right-pane');
    if (!pane) return [];
    return Array.from(
      pane.querySelectorAll<HTMLElement>(
        '[data-tv-expanded-top-row], .expanded-section .preview-badges, .expanded-episodes, [data-tv-horiz-strip]'
      )
    ).filter((group) => getFocusableIn(group).length > 0);
  }

  function spatialFallbackWithin(
    scope: ParentNode,
    active: HTMLElement | null,
    key: 'ArrowUp' | 'ArrowDown' | 'ArrowLeft' | 'ArrowRight'
  ) {
    const candidates = getFocusableIn(scope);
    if (candidates.length === 0) return;
    if (!active || !candidates.includes(active)) {
      focusTVElement(candidates[0]);
      return;
    }

    const aRect = active.getBoundingClientRect();
    const ax = aRect.left + aRect.width / 2;
    const ay = aRect.top + aRect.height / 2;
    let best: HTMLElement | null = null;
    let bestScore = Infinity;

    for (const el of candidates) {
      if (el === active) continue;
      const r = el.getBoundingClientRect();
      const dx = r.left + r.width / 2 - ax;
      const dy = r.top + r.height / 2 - ay;

      let primary = 0;
      let secondary = 0;
      if (key === 'ArrowRight' && dx > 12) {
        primary = dx;
        secondary = Math.abs(dy);
      } else if (key === 'ArrowLeft' && dx < -12) {
        primary = -dx;
        secondary = Math.abs(dy);
      } else if (key === 'ArrowDown' && dy > 12) {
        primary = dy;
        secondary = Math.abs(dx);
      } else if (key === 'ArrowUp' && dy < -12) {
        primary = -dy;
        secondary = Math.abs(dx);
      } else {
        continue;
      }

      const score = primary + secondary * 2.4;
      if (score < bestScore) {
        bestScore = score;
        best = el;
      }
    }
    focusTVElement(best);
  }

  // Exact Chromecast / Android TV Back-Button Hierarchy:
  // 1. If Video Player / Expanded Details / Settings Drawer / More Genres Popover is open -> close & restore focus ("handled")
  // 2. If Actor Filter view is active -> clear actor filter & restore previous catalog ("handled")
  // 3. If focus is anywhere in the content grid/rows -> move focus UP to the top nav bar ("handled")
  // 4. ONLY when focus is already on the top nav bar -> "Press Back again to exit" -> second press returns "exit"
  function handleSmartTVBack(): 'handled' | 'exit' {
    if (moreGenresOpen) {
      closeMoreGenresModal();
      return 'handled';
    }
    if (platformDropdownOpen) {
      closePlatformDropdown();
      return 'handled';
    }
    if (settingsOpen) {
      closeSettingsDrawer();
      return 'handled';
    }
    if (playingItemId || expandedItem) {
      closeModalAndRestoreFocus();
      return 'handled';
    }
    if (actorFilter) {
      clearActorFilter();
      return 'handled';
    }
    const active = document.activeElement as HTMLElement | null;
    const isOnTopbar = Boolean(active?.hasAttribute('data-tv-topbar'));
    if (!isOnTopbar) {
      exitPromptVisible = false;
      focusTopNav();
      return 'handled';
    }
    const now = Date.now();
    if (now - lastBackOnTopbarMs < 3000) {
      exitPromptVisible = false;
      return 'exit';
    }
    lastBackOnTopbarMs = now;
    exitPromptVisible = true;
    window.setTimeout(() => {
      if (Date.now() - lastBackOnTopbarMs >= 2900) {
        exitPromptVisible = false;
      }
    }, 3000);
    return 'handled';
  }

  // 100% Deterministic Zone-Aware 10-foot D-pad Navigation
  function handleTVKeydown(e: KeyboardEvent) {
    if (playingItemId) return;

    if (e.key === 'Backspace' || e.key === 'Escape') {
      e.preventDefault();
      handleSmartTVBack();
      return;
    }

    if (
      e.key !== 'ArrowUp' &&
      e.key !== 'ArrowDown' &&
      e.key !== 'ArrowLeft' &&
      e.key !== 'ArrowRight'
    ) {
      return;
    }
    const key = e.key;
    const nowMs = performance.now();
    const rapid = nowMs - lastNavKeyMs < 150;
    lastNavKeyMs = nowMs;
    exitPromptVisible = false;
    e.preventDefault();

    const active = document.activeElement as HTMLElement | null;

    // 0. Overlay Modals / Drawers stay strictly trapped inside their overlay scope
    const modalScope =
      document.querySelector('.tv-more-genres-modal') ||
      document.querySelector('.tv-platform-modal') ||
      document.querySelector('.tv-settings-drawer');
    if (modalScope) {
      spatialFallbackWithin(modalScope, active, key);
      return;
    }

    // 1. Top Nav Bar Zone (.tv-topbar: Home | TV | Movies | Discover | ⚙ Settings)
    const topbar = document.querySelector<HTMLElement>('.tv-topbar');
    if (topbar && active && topbar.contains(active)) {
      const navItems = getFocusableIn(topbar);
      const idx = navItems.indexOf(active);
      if (key === 'ArrowRight') {
        if (idx >= 0 && idx + 1 < navItems.length) {
          focusTVElement(navItems[idx + 1]);
        }
        return;
      }
      if (key === 'ArrowLeft') {
        if (idx > 0) {
          focusTVElement(navItems[idx - 1]);
        }
        return;
      }
      if (key === 'ArrowUp') {
        return;
      }
      // ArrowDown from Top Nav -> Expanded Details, Discover lower filter bar, Ready toast, or first content item
      if (expandedItem) {
        focusExpandedPrimary();
        return;
      }
      const subbar = document.querySelector<HTMLElement>('.tv-subbar');
      if (subbar) {
        const subItems = getFocusableIn(subbar);
        if (subItems.length > 0) {
          const aRect = active.getBoundingClientRect();
          const ax = aRect.left + aRect.width / 2;
          focusTVElement(pickClosestInVisualBand(subItems, ax, false));
          return;
        }
      }
      const toastFirst = getFocusableIn(document.querySelector('.tv-toast'))[0];
      if (toastFirst) {
        focusTVElement(toastFirst);
        return;
      }
      const zones = getLeftScrollZones();
      const firstContent =
        (zones.length > 0 ? getFocusableIn(zones[0])[0] : null) ||
        getFocusableIn(leftScrollEl)[0] ||
        null;
      focusTVElement(firstContent);
      return;
    }

    // 1b. Discover Lower Filter Sub-Bar (.tv-subbar: All | Movies | TV | Current | Future | Genre ▾ | Platform ▾)
    const subbar = document.querySelector<HTMLElement>('.tv-subbar');
    if (subbar && active && subbar.contains(active)) {
      const subItems = getFocusableIn(subbar);
      const idx = subItems.indexOf(active);
      if (key === 'ArrowRight') {
        if (idx >= 0 && idx + 1 < subItems.length) {
          focusTVElement(subItems[idx + 1]);
        }
        return;
      }
      if (key === 'ArrowLeft') {
        if (idx > 0) {
          focusTVElement(subItems[idx - 1]);
        }
        return;
      }
      if (key === 'ArrowUp') {
        focusTVElement(getActiveTopNavEl());
        return;
      }
      // ArrowDown -> first content tile below
      const toastFirst = getFocusableIn(document.querySelector('.tv-toast'))[0];
      if (toastFirst) {
        focusTVElement(toastFirst);
        return;
      }
      const zones = getLeftScrollZones();
      const firstContent =
        (zones.length > 0 ? getFocusableIn(zones[0])[0] : null) ||
        getFocusableIn(leftScrollEl)[0] ||
        null;
      focusTVElement(firstContent);
      return;
    }

    // 2. Expanded Details Pane (.tv-right-pane when expanded)
    if (expandedItem) {
      const rightPane = document.querySelector<HTMLElement>('.tv-right-pane');
      if (!rightPane || !active || !rightPane.contains(active)) {
        focusExpandedPrimary();
        return;
      }
      const groups = getExpandedGroups();
      const group = groups.find((g) => g.contains(active)) || null;
      if (!group) {
        spatialFallbackWithin(rightPane, active, key);
        return;
      }
      const gIdx = groups.indexOf(group);
      const items = getFocusableIn(group);
      const idx = items.indexOf(active);
      const isVerticalList = group.classList.contains('expanded-episodes');

      if (key === 'ArrowLeft' || key === 'ArrowRight') {
        if (!isVerticalList && idx >= 0) {
          const nextIdx = key === 'ArrowRight' ? idx + 1 : idx - 1;
          if (nextIdx >= 0 && nextIdx < items.length) {
            focusTVElement(items[nextIdx]);
          }
        }
        return;
      }

      if (key === 'ArrowDown') {
        if (isVerticalList && idx >= 0 && idx + 1 < items.length) {
          focusTVElement(items[idx + 1]);
          return;
        }
        if (gIdx + 1 < groups.length) {
          focusTVElement(getFocusableIn(groups[gIdx + 1])[0] || null);
        }
        return;
      }

      if (key === 'ArrowUp') {
        if (isVerticalList && idx > 0) {
          focusTVElement(items[idx - 1]);
          return;
        }
        if (gIdx > 0) {
          const prevGroup = groups[gIdx - 1];
          const prevItems = getFocusableIn(prevGroup);
          const target = prevGroup.classList.contains('expanded-episodes')
            ? prevItems[prevItems.length - 1]
            : prevItems[0];
          focusTVElement(target || null);
        } else {
          scrollExpandedToTop();
          focusTVElement(getActiveTopNavEl());
        }
        return;
      }
    }

    // 3. Ready Toast Bar (.tv-toast)
    const toast = active?.closest<HTMLElement>('.tv-toast');
    if (toast && active) {
      const items = getFocusableIn(toast);
      const idx = items.indexOf(active);
      if (key === 'ArrowRight') {
        if (idx >= 0 && idx + 1 < items.length) focusTVElement(items[idx + 1]);
        return;
      }
      if (key === 'ArrowLeft') {
        if (idx > 0) focusTVElement(items[idx - 1]);
        return;
      }
      if (key === 'ArrowUp') {
        focusTVElement(getActiveTopNavEl());
        return;
      }
      if (key === 'ArrowDown') {
        const zones = getLeftScrollZones();
        focusTVElement((zones.length > 0 ? getFocusableIn(zones[0])[0] : null) || null);
        return;
      }
    }

    // 4. Poster Grid Zone (.cinema-grid inside .tv-left-scroll)
    const grid = active?.closest<HTMLElement>('.cinema-grid');
    if (grid && active) {
      // O(1) virtualized Movies tab navigation (never scans 609 DOM tiles!)
      if (grid.hasAttribute('data-tv-virtual-movies')) {
        const idx = Number(active.getAttribute('data-movie-idx') ?? '-1');
        if (idx >= 0) {
          if (key === 'ArrowRight') {
            if (idx + 1 < movies.length) focusVirtualizedMovieIndex(idx + 1, rapid);
            return;
          }
          if (key === 'ArrowLeft') {
            if (idx - 1 >= 0) focusVirtualizedMovieIndex(idx - 1, rapid);
            return;
          }
          if (key === 'ArrowDown') {
            const curRow = Math.floor(idx / movieCols);
            const lastRow = Math.floor((movies.length - 1) / movieCols);
            if (idx + movieCols < movies.length) focusVirtualizedMovieIndex(idx + movieCols, rapid);
            else if (curRow < lastRow && idx < movies.length - 1) focusVirtualizedMovieIndex(movies.length - 1, rapid);
            return;
          }
          if (key === 'ArrowUp') {
            if (idx - movieCols >= 0) {
              focusVirtualizedMovieIndex(idx - movieCols, rapid);
            } else {
              const toastFirst = getFocusableIn(document.querySelector('.tv-toast'))[0];
              focusTVElement(toastFirst || getActiveTopNavEl(), rapid);
            }
            return;
          }
        }
      }

      const tiles = getFocusableIn(grid);
      const idx = tiles.indexOf(active);
      if (idx < 0) return;
      const cols = getGridColumnCount(grid, tiles);
      const zones = getLeftScrollZones();
      const zIdx = zones.indexOf(grid);

      if (key === 'ArrowRight') {
        if (idx + 1 < tiles.length) {
          focusTVElement(tiles[idx + 1], rapid);
        } else if (zIdx >= 0 && zIdx + 1 < zones.length) {
          const nextZone = zones[zIdx + 1];
          if (nextZone.classList.contains('cinema-grid')) {
            focusTVElement(getFocusableIn(nextZone)[0] || null, rapid);
          }
        }
        return;
      }

      if (key === 'ArrowLeft') {
        if (idx - 1 >= 0) {
          focusTVElement(tiles[idx - 1], rapid);
        } else if (zIdx > 0) {
          const prevZone = zones[zIdx - 1];
          if (prevZone.classList.contains('cinema-grid')) {
            const prevTiles = getFocusableIn(prevZone);
            focusTVElement(prevTiles[prevTiles.length - 1] || null, rapid);
          }
        }
        return;
      }

      if (key === 'ArrowDown') {
        const curRow = Math.floor(idx / cols);
        const lastRow = Math.floor((tiles.length - 1) / cols);
        if (idx + cols < tiles.length) {
          focusTVElement(tiles[idx + cols], rapid);
        } else if (curRow < lastRow && idx < tiles.length - 1) {
          focusTVElement(tiles[tiles.length - 1], rapid);
        } else if (zIdx >= 0 && zIdx + 1 < zones.length) {
          focusTVElement(getFocusableIn(zones[zIdx + 1])[0] || null, rapid);
        }
        return;
      }

      if (key === 'ArrowUp') {
        if (idx - cols >= 0) {
          focusTVElement(tiles[idx - cols], rapid);
        } else if (zIdx > 0) {
          const prevZone = zones[zIdx - 1];
          const prevItems = getFocusableIn(prevZone);
          if (prevZone.classList.contains('cinema-grid')) {
            const prevCols = getGridColumnCount(prevZone, prevItems);
            const prevLastRowStart = Math.floor((prevItems.length - 1) / prevCols) * prevCols;
            const col = idx % cols;
            focusTVElement(prevItems[Math.min(prevLastRowStart + col, prevItems.length - 1)] || null, rapid);
          } else {
            const aRect = active.getBoundingClientRect();
            const ax = aRect.left + aRect.width / 2;
            focusTVElement(pickClosestInVisualBand(prevItems, ax, true), rapid);
          }
        } else {
          const toastFirst = getFocusableIn(document.querySelector('.tv-toast'))[0];
          const subbarFirst = getFocusableIn(document.querySelector('.tv-subbar'))[0];
          focusTVElement(toastFirst || subbarFirst || getActiveTopNavEl(), rapid);
        }
        return;
      }
    }

    // 5. Horizontal Chip / Filter / Genre / Actor Banner Rows (.tv-actor-banner, .tv-filters, .tv-genre-row, [data-tv-row])
    const horizRow = active?.closest<HTMLElement>('.tv-actor-banner, .tv-filters, .tv-genre-row, [data-tv-row]');
    if (horizRow && active) {
      const rowItems = getFocusableIn(horizRow);
      const idx = rowItems.indexOf(active);
      if (idx < 0) return;

      if (key === 'ArrowRight') {
        if (idx + 1 < rowItems.length) {
          focusTVElement(rowItems[idx + 1]);
        }
        return;
      }

      if (key === 'ArrowLeft') {
        if (idx - 1 >= 0) {
          focusTVElement(rowItems[idx - 1]);
        }
        return;
      }

      const zones = getLeftScrollZones();
      const zIdx = zones.indexOf(horizRow);
      const aRect = active.getBoundingClientRect();
      const ax = aRect.left + aRect.width / 2;

      if (key === 'ArrowDown') {
        const wrappedDown = pickWrappedRowNeighbor(rowItems, active, 'down');
        if (wrappedDown) {
          focusTVElement(wrappedDown);
          return;
        }
        if (zIdx >= 0 && zIdx + 1 < zones.length) {
          const nextZone = zones[zIdx + 1];
          const nextItems = getFocusableIn(nextZone);
          if (nextZone.classList.contains('cinema-grid')) {
            focusTVElement(nextItems[0] || null);
          } else {
            focusTVElement(pickClosestInVisualBand(nextItems, ax, false));
          }
        }
        return;
      }

      if (key === 'ArrowUp') {
        const wrappedUp = pickWrappedRowNeighbor(rowItems, active, 'up');
        if (wrappedUp) {
          focusTVElement(wrappedUp);
          return;
        }
        if (zIdx > 0) {
          const prevZone = zones[zIdx - 1];
          const prevItems = getFocusableIn(prevZone);
          focusTVElement(pickClosestInVisualBand(prevItems, ax, true));
        } else {
          const toastFirst = getFocusableIn(document.querySelector('.tv-toast'))[0];
          focusTVElement(toastFirst || getActiveTopNavEl());
        }
        return;
      }
    }

    // 6. No active zone yet (e.g. initial load / pairing screen / body focus)
    if (!paired) {
      spatialFallbackWithin(document.querySelector('.tv-shell') || document, active, key);
      return;
    }
    if (key === 'ArrowDown') {
      const zones = getLeftScrollZones();
      const first = (zones.length > 0 ? getFocusableIn(zones[0])[0] : null) || getActiveTopNavEl();
      focusTVElement(first);
    } else {
      focusTVElement(getActiveTopNavEl());
    }
  }

  async function bootstrapTV() {
    pairOrigin = window.location.origin;
    hasNativeBridge = Boolean(
      (window as unknown as { MediaTVBridge?: unknown }).MediaTVBridge
    );
    const saved = localStorage.getItem(TV_TOKEN_STORAGE_KEY) || '';
    tvToken = saved;

    try {
      const res = await fetch('/api/tv/me', { headers: tvHeaders() });
      if (res.ok) {
        paired = true;
        checkingAuth = false;
        if (tvToken) notifyNativeBridgePaired(tvToken);
        connectTVStream();
        await loadAllTabs();
        return;
      }
    } catch {
      // fall through to pairing
    }

    if (saved) {
      localStorage.removeItem(TV_TOKEN_STORAGE_KEY);
      tvToken = '';
    }
    checkingAuth = false;
    await startPairing();
  }

  $effect(() => {
    (window as unknown as { MediaTVHandleBack?: () => 'handled' | 'exit' }).MediaTVHandleBack =
      handleSmartTVBack;
    void bootstrapTV();
    return () => {
      delete (window as unknown as { MediaTVHandleBack?: () => 'handled' | 'exit' }).MediaTVHandleBack;
      if (previewDebounceTimer !== null) {
        window.clearTimeout(previewDebounceTimer);
        previewDebounceTimer = null;
      }
      stopPolling();
      if (sseSource) sseSource.close();
    };
  });
</script>

<svelte:head>
  <title>Cinema TV</title>
</svelte:head>

<svelte:window onkeydown={handleTVKeydown} />

<div class="tv-shell">
  {#if checkingAuth}
    <div class="tv-center-panel">
      <p style="font-size:1.35rem;color:#94a3b8;">Connecting…</p>
    </div>
  {:else if !paired}
    <div class="tv-center-panel">
      <h1 style="margin:0;font-size:2.2rem;">Pair this TV</h1>
      <p style="margin:0;font-size:1.15rem;color:#cbd5e1;max-width:600px;text-align:center;">
        On your phone or computer, open <strong style="color:#a78bfa;">{pairOrigin}/link</strong> and enter this 6-character code:
      </p>

      {#if pairCode}
        <div class="tv-pair-code">{formattedPairCode()}</div>
      {/if}

      {#if pairStatus === 'expired' || pairStatus === 'error'}
        <p style="color:#fca5a5;">{pairError || 'Code expired. Generate a fresh code below.'}</p>
        <button type="button" class="tv-btn tv-btn-primary" data-tv-focusable onclick={() => void startPairing()}>
          Generate New Code
        </button>
      {:else}
        <p style="color:#94a3b8;font-size:0.98rem;">Waiting for approval from your phone or browser…</p>
      {/if}
    </div>
  {:else}
    <!-- Flush, Flat, Sharp Top Bar: Left-Aligned Home | TV | Movies | Discover + Far-Right Settings Gear -->
    <header class="tv-topbar">
      <nav class="tv-nav" aria-label="TV Navigation">
        <button
          type="button"
          class="tv-nav-tab"
          class:active={activeTab === 'home' && !actorFilter}
          data-tv-focusable
          data-tv-topbar
          onclick={() => {
            actorFilter = null;
            expandedItem = null;
            activeTab = 'home';
            leftScrollEl?.scrollTo({ top: 0 });
            if (continueWatching.length > 0) setFocusedImmediate(fromMovie(continueWatching[0].item));
            else if (movies.length > 0) setFocusedImmediate(fromMovie(movies[0]));
          }}
        >
          Home
        </button>
        <button
          type="button"
          class="tv-nav-tab"
          class:active={activeTab === 'tv' && !actorFilter}
          data-tv-focusable
          data-tv-topbar
          onclick={() => {
            actorFilter = null;
            expandedItem = null;
            activeTab = 'tv';
            leftScrollEl?.scrollTo({ top: 0 });
            if (shows.length > 0) setFocusedImmediate(fromShow(shows[0]));
          }}
        >
          TV
        </button>
        <button
          type="button"
          class="tv-nav-tab"
          class:active={activeTab === 'movies' && !actorFilter}
          data-tv-focusable
          data-tv-topbar
          onclick={() => {
            actorFilter = null;
            expandedItem = null;
            movieAnchorRow = 0;
            activeTab = 'movies';
            leftScrollEl?.scrollTo({ top: 0 });
            if (movies.length > 0) setFocusedImmediate(fromMovie(movies[0]));
          }}
        >
          Movies
        </button>
        <button
          type="button"
          class="tv-nav-tab"
          class:active={activeTab === 'discover' && !actorFilter}
          data-tv-focusable
          data-tv-topbar
          onclick={() => {
            actorFilter = null;
            expandedItem = null;
            activeTab = 'discover';
            leftScrollEl?.scrollTo({ top: 0 });
            if (discoverItems.length === 0) void loadDiscover();
            else setFocusedImmediate(fromDiscover(discoverItems[0]));
          }}
        >
          Discover
        </button>
      </nav>

      <div class="tv-topbar-actions">
        <button
          type="button"
          class="tv-nav-tab tv-gear-btn"
          aria-label="TV Settings"
          title="TV Settings"
          data-tv-focusable
          data-tv-topbar
          data-tv-gear
          onclick={openSettingsDrawer}
        >
          ⚙
        </button>
      </div>
    </header>

    {#if activeTab === 'discover' && !actorFilter}
      <!-- Clean Single-Row Discover Lower Menu Bar: All | Movies | TV | Current | Future | Genre ▾ | Platform ▾ -->
      <div class="tv-subbar" role="toolbar" aria-label="Discover filters">
        <div class="tv-subbar-group" role="group" aria-label="Type">
          <button
            type="button"
            class="tv-sub-btn"
            class:active={discoverKind === 'all'}
            data-tv-focusable
            data-tv-subbar
            onclick={() => {
              discoverKind = 'all';
              discoverGenre = 0;
              void loadDiscover();
            }}
          >
            All
          </button>
          <button
            type="button"
            class="tv-sub-btn"
            class:active={discoverKind === 'movie'}
            data-tv-focusable
            data-tv-subbar
            onclick={() => {
              discoverKind = 'movie';
              discoverGenre = 0;
              void loadDiscover();
            }}
          >
            Movies
          </button>
          <button
            type="button"
            class="tv-sub-btn"
            class:active={discoverKind === 'tv'}
            data-tv-focusable
            data-tv-subbar
            onclick={() => {
              discoverKind = 'tv';
              discoverGenre = 0;
              void loadDiscover();
            }}
          >
            TV
          </button>
        </div>

        <span class="tv-subbar-sep" aria-hidden="true"></span>

        <div class="tv-subbar-group" role="group" aria-label="Release timing">
          <button
            type="button"
            class="tv-sub-btn"
            class:active={discoverRelease === 'current'}
            data-tv-focusable
            data-tv-subbar
            onclick={() => {
              discoverRelease = 'current';
              void loadDiscover();
            }}
          >
            Current
          </button>
          <button
            type="button"
            class="tv-sub-btn"
            class:active={discoverRelease === 'future'}
            data-tv-focusable
            data-tv-subbar
            onclick={() => {
              discoverRelease = 'future';
              void loadDiscover();
            }}
          >
            Future
          </button>
        </div>

        <span class="tv-subbar-sep" aria-hidden="true"></span>

        <button
          type="button"
          class="tv-sub-btn tv-sub-dropdown"
          class:active={discoverGenre > 0}
          data-tv-focusable
          data-tv-subbar
          data-tv-more-genres
          onclick={openMoreGenresModal}
        >
          {selectedGenreObj ? `Genre: ${selectedGenreObj.name} ▾` : 'All Genres ▾'}
        </button>

        {#if discoverProviders.length > 0}
          <button
            type="button"
            class="tv-sub-btn tv-sub-dropdown tv-sub-right"
            class:active={discoverProvider > 0}
            data-tv-focusable
            data-tv-subbar
            data-tv-platform-dropdown
            onclick={openPlatformDropdown}
          >
            {selectedPlatformObj ? `${selectedPlatformObj.name} ▾` : 'All Platforms ▾'}
          </button>
        {/if}
      </div>
    {/if}

    {#if readyToast}
      <div class="tv-toast">
        <div>
          <strong style="color:#4ade80;">Ready to Watch:</strong> {readyToast.title}
        </div>
        <div style="display:flex;gap:0.5rem;">
          <button
            type="button"
            class="tv-btn tv-btn-primary"
            data-tv-focusable
            onclick={() => {
              playingItemId = readyToast?.library_item_id || null;
              readyToast = null;
            }}
          >
            ▶ Watch Now
          </button>
          <button type="button" class="tv-btn" data-tv-focusable onclick={() => (readyToast = null)}>
            Dismiss
          </button>
        </div>
      </div>
    {/if}

    <!-- Locked 16:9 2/3-Left Independent Scroll + Permanent 1/3-Right Preview Pane (Expands to 3/4) -->
    <main class="tv-main">
      <div class="tv-split-body" style="--cinema-cols:{mediaStore.uiPrefs.grid_columns};">
        <div
          class="tv-left-scroll"
          class:tv-left-dimmed={Boolean(expandedItem)}
          bind:this={leftScrollEl}
          onscroll={() => {
            if (activeTab === 'movies' && !actorFilter && leftScrollEl) {
              const approxRow = Math.max(0, Math.floor(leftScrollEl.scrollTop / MOVIE_EST_ROW_PX));
              if (Math.abs(approxRow - movieAnchorRow) >= 2) {
                movieAnchorRow = approxRow;
              }
            }
          }}
        >
          {#if actorFilter}
            <section class="tv-section">
              <div class="tv-actor-banner">
                <div class="tv-actor-banner-info">
                  {#if actorFilter.actor.profile_url}
                    <img
                      src={tmdbImageUrl(actorFilter.actor.profile_url, 'w185', tvToken)}
                      alt={actorFilter.actor.name}
                      class="tv-actor-avatar"
                      decoding="async"
                    />
                  {:else}
                    <div class="tv-actor-avatar tv-actor-avatar-fb">
                      {actorFilter.actor.name.slice(0, 2).toUpperCase()}
                    </div>
                  {/if}
                  <div>
                    <h2 style="margin:0;">{actorFilter.actor.name}</h2>
                    <div style="font-size:0.78rem;color:#94a3b8;">
                      {#if actorFilter.loading}
                        Finding movies &amp; shows…
                      {:else}
                        {actorFilter.libraryMovies.length + actorFilter.libraryShows.length} in your library
                        {#if actorFilter.discoverItems.length > 0}
                          · {actorFilter.discoverItems.length} more on TMDB
                        {/if}
                      {/if}
                    </div>
                  </div>
                </div>
                <button
                  type="button"
                  class="tv-btn"
                  data-tv-focusable
                  data-tv-actor-clear
                  onclick={clearActorFilter}
                >
                  Clear Filter
                </button>
              </div>
            </section>

            {#if actorFilter.loading}
              <p class="tv-empty">Loading filmography for {actorFilter.actor.name}…</p>
            {:else}
              {#if actorFilter.libraryMovies.length > 0}
                <section class="tv-section">
                  <h2>Movies in Your Library ({actorFilter.libraryMovies.length})</h2>
                  <div class="cinema-grid">
                    {#each actorFilter.libraryMovies as m (m.id)}
                      {@const cand = fromMovie(m)}
                      <button
                        type="button"
                        class="tv-card"
                        class:selected={selectedKey === cand.key}
                        data-tv-focusable
                        onfocus={() => scheduleFocusedItem(cand)}
                        onmouseenter={() => scheduleFocusedItem(cand)}
                        onclick={(e) => openTileDetails(cand, e)}
                      >
                        <div class="tv-poster">
                          {#if m.poster_url}
                            <img src={tmdbImageUrl(m.poster_url, 'w185', tvToken)} alt={m.title} loading="lazy" decoding="async" />
                          {:else}
                            <div class="tv-poster-fallback">{m.title}</div>
                          {/if}
                          <span class="tv-badge">{m.height && m.height >= 2000 ? '4K' : 'HD'}{m.hdr ? ' HDR' : ''}</span>
                        </div>
                        <div class="tv-card-title">{m.title}</div>
                      </button>
                    {/each}
                  </div>
                </section>
              {/if}

              {#if actorFilter.libraryShows.length > 0}
                <section class="tv-section">
                  <h2>TV Shows in Your Library ({actorFilter.libraryShows.length})</h2>
                  <div class="cinema-grid">
                    {#each actorFilter.libraryShows as sh (sh.key)}
                      {@const cand = fromShow(sh)}
                      <button
                        type="button"
                        class="tv-card"
                        class:selected={selectedKey === cand.key}
                        data-tv-focusable
                        onfocus={() => scheduleFocusedItem(cand)}
                        onmouseenter={() => scheduleFocusedItem(cand)}
                        onclick={(e) => openTileDetails(cand, e)}
                      >
                        <div class="tv-poster">
                          {#if sh.poster_url}
                            <img src={tmdbImageUrl(sh.poster_url, 'w185', tvToken)} alt={sh.title} loading="lazy" decoding="async" />
                          {:else}
                            <div class="tv-poster-fallback">{sh.title}</div>
                          {/if}
                          <span class="tv-badge">{sh.episode_count} ep</span>
                        </div>
                        <div class="tv-card-title">{sh.title}</div>
                      </button>
                    {/each}
                  </div>
                </section>
              {/if}

              {#if actorFilter.discoverItems.length > 0}
                <section class="tv-section">
                  <h2>More Featuring {actorFilter.actor.name} ({actorFilter.discoverItems.length})</h2>
                  <div class="cinema-grid">
                    {#each actorFilter.discoverItems as item (`actor-${item.media_type}-${item.tmdb_id}`)}
                      {@const st = localStatusMeta(item.local_status)}
                      {@const cand = fromDiscover(item)}
                      <button
                        type="button"
                        class="tv-card"
                        class:selected={selectedKey === cand.key}
                        data-tv-focusable
                        onfocus={() => scheduleFocusedItem(cand)}
                        onmouseenter={() => scheduleFocusedItem(cand)}
                        onclick={(e) => openTileDetails(cand, e)}
                      >
                        <div class="tv-poster">
                          {#if item.poster_url}
                            <img src={tmdbImageUrl(item.poster_url, 'w185', tvToken)} alt={item.title} loading="lazy" decoding="async" />
                          {:else}
                            <div class="tv-poster-fallback">{item.title}</div>
                          {/if}
                          {#if item.vote_average > 0}
                            <span class="tv-badge">★ {item.vote_average.toFixed(1)}</span>
                          {/if}
                        </div>
                        <div class="tv-card-title">{item.title}</div>
                        <div class="tv-card-sub">{item.year || 'TBA'} · {st.label}</div>
                      </button>
                    {/each}
                  </div>
                </section>
              {/if}

              {#if actorFilter.libraryMovies.length === 0 && actorFilter.libraryShows.length === 0 && actorFilter.discoverItems.length === 0}
                <p class="tv-empty">No titles found for {actorFilter.actor.name}.</p>
              {/if}
            {/if}
          {:else if activeTab === 'home'}
            {#if continueWatching.length > 0}
              <section class="tv-section">
                <h2>Continue Watching</h2>
                <div class="cinema-grid">
                  {#each continueWatching as cw (cw.item.id)}
                    {@const cand = fromMovie(cw.item)}
                    <button
                      type="button"
                      class="tv-card"
                      class:selected={selectedKey === cand.key}
                      data-tv-focusable
                      onfocus={() => scheduleFocusedItem(cand)}
                      onmouseenter={() => scheduleFocusedItem(cand)}
                      onclick={() => (playingItemId = cw.item.id)}
                    >
                      <div class="tv-poster">
                        {#if cw.item.poster_url}
                          <img src={tmdbImageUrl(cw.item.poster_url, 'w185', tvToken)} alt={cw.item.title} loading="lazy" decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{cw.item.title}</div>
                        {/if}
                        <div class="tv-progress-bar">
                          <div style="width:{Math.min(100, Math.max(5, cw.progress_pct))}%;"></div>
                        </div>
                      </div>
                      <div class="tv-card-title">{cw.item.title}</div>
                    </button>
                  {/each}
                </div>
              </section>
            {/if}

            <section class="tv-section">
              <h2>Recently Added Movies ({movies.length})</h2>
              {#if movies.length === 0 && !loadingContent}
                <p class="tv-empty">No local movies indexed yet.</p>
              {:else}
                <div class="cinema-grid">
                  {#each movies.slice(0, 24) as m (m.id)}
                    {@const cand = fromMovie(m)}
                    <button
                      type="button"
                      class="tv-card"
                      class:selected={selectedKey === cand.key}
                      data-tv-focusable
                      onfocus={() => scheduleFocusedItem(cand)}
                      onmouseenter={() => scheduleFocusedItem(cand)}
                      onclick={(e) => openTileDetails(cand, e)}
                    >
                      <div class="tv-poster">
                        {#if m.poster_url}
                          <img src={tmdbImageUrl(m.poster_url, 'w185', tvToken)} alt={m.title} loading="lazy" decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{m.title}</div>
                        {/if}
                        <span class="tv-badge">{m.height && m.height >= 2000 ? '4K' : 'HD'}{m.hdr ? ' HDR' : ''}</span>
                      </div>
                      <div class="tv-card-title">{m.title}</div>
                    </button>
                  {/each}
                </div>
              {/if}
            </section>

            <section class="tv-section">
              <h2>Recently Added TV ({shows.length})</h2>
              {#if shows.length === 0 && !loadingContent}
                <p class="tv-empty">No TV shows in your library yet.</p>
              {:else}
                <div class="cinema-grid">
                  {#each shows.slice(0, 24) as sh (sh.key)}
                    {@const cand = fromShow(sh)}
                    <button
                      type="button"
                      class="tv-card"
                      class:selected={selectedKey === cand.key}
                      data-tv-focusable
                      onfocus={() => scheduleFocusedItem(cand)}
                      onmouseenter={() => scheduleFocusedItem(cand)}
                      onclick={(e) => openTileDetails(cand, e)}
                    >
                      <div class="tv-poster">
                        {#if sh.poster_url}
                          <img src={tmdbImageUrl(sh.poster_url, 'w185', tvToken)} alt={sh.title} loading="lazy" decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{sh.title}</div>
                        {/if}
                        <span class="tv-badge">{sh.episode_count} ep</span>
                      </div>
                      <div class="tv-card-title">{sh.title}</div>
                    </button>
                  {/each}
                </div>
              {/if}
            </section>

            {#if topRated.length > 0}
              <section class="tv-section">
                <h2>Top Rated in Your Library</h2>
                <div class="cinema-grid">
                  {#each topRated.slice(0, 18) as tr (tr.id)}
                    {@const cand = fromMovie(tr)}
                    <button
                      type="button"
                      class="tv-card"
                      class:selected={selectedKey === cand.key}
                      data-tv-focusable
                      onfocus={() => scheduleFocusedItem(cand)}
                      onmouseenter={() => scheduleFocusedItem(cand)}
                      onclick={(e) => openTileDetails(cand, e)}
                    >
                      <div class="tv-poster">
                        {#if tr.poster_url}
                          <img src={tmdbImageUrl(tr.poster_url, 'w185', tvToken)} alt={tr.title} loading="lazy" decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{tr.title}</div>
                        {/if}
                        {#if tr.vote_average > 0}
                          <span class="tv-badge">★ {tr.vote_average.toFixed(1)}</span>
                        {/if}
                      </div>
                      <div class="tv-card-title">{tr.title}</div>
                    </button>
                  {/each}
                </div>
              </section>
            {/if}

            {#each genreRows as gr (gr.genre)}
              <section class="tv-section">
                <h2>{gr.genre} in Your Library</h2>
                <div class="cinema-grid">
                  {#each gr.items.slice(0, 12) as gi (`${gr.genre}-${gi.id}`)}
                    {@const cand = fromMovie(gi)}
                    <button
                      type="button"
                      class="tv-card"
                      class:selected={selectedKey === cand.key}
                      data-tv-focusable
                      onfocus={() => scheduleFocusedItem(cand)}
                      onmouseenter={() => scheduleFocusedItem(cand)}
                      onclick={(e) => openTileDetails(cand, e)}
                    >
                      <div class="tv-poster">
                        {#if gi.poster_url}
                          <img src={tmdbImageUrl(gi.poster_url, 'w185', tvToken)} alt={gi.title} loading="lazy" decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{gi.title}</div>
                        {/if}
                      </div>
                      <div class="tv-card-title">{gi.title}</div>
                    </button>
                  {/each}
                </div>
              </section>
            {/each}
          {:else if activeTab === 'tv'}
            <section class="tv-section">
              <h2>TV Library ({shows.length})</h2>
              <div class="cinema-grid">
                {#each shows as sh (sh.key)}
                  {@const cand = fromShow(sh)}
                  <button
                    type="button"
                    class="tv-card"
                    class:selected={selectedKey === cand.key}
                    data-tv-focusable
                    onfocus={() => scheduleFocusedItem(cand)}
                    onmouseenter={() => scheduleFocusedItem(cand)}
                    onclick={(e) => openTileDetails(cand, e)}
                  >
                    <div class="tv-poster">
                      {#if sh.poster_url}
                        <img src={tmdbImageUrl(sh.poster_url, 'w185', tvToken)} alt={sh.title} loading="lazy" decoding="async" />
                      {:else}
                        <div class="tv-poster-fallback">{sh.title}</div>
                      {/if}
                      <span class="tv-badge">{sh.seasons.length}S · {sh.episode_count}E</span>
                    </div>
                    <div class="tv-card-title">{sh.title}</div>
                  </button>
                {/each}
              </div>
            </section>
          {:else if activeTab === 'movies'}
            <section class="tv-section">
              <h2>Movie Library ({movies.length})</h2>
              {#if movieTopSpacerPx > 0}
                <div style="height:{movieTopSpacerPx}px;" aria-hidden="true"></div>
              {/if}
              <div class="cinema-grid" data-tv-virtual-movies>
                {#each visibleMovies as entry (entry.item.id)}
                  {@const m = entry.item}
                  {@const cand = fromMovie(m)}
                  <button
                    type="button"
                    class="tv-card"
                    class:selected={selectedKey === cand.key}
                    data-tv-focusable
                    data-movie-idx={entry.idx}
                    onfocus={() => {
                      const r = Math.floor(entry.idx / movieCols);
                      if (Math.abs(r - movieAnchorRow) >= 2) movieAnchorRow = r;
                      scheduleFocusedItem(cand);
                    }}
                    onmouseenter={() => scheduleFocusedItem(cand)}
                    onclick={(e) => openTileDetails(cand, e)}
                  >
                    <div class="tv-poster">
                      {#if m.poster_url}
                        <img src={tmdbImageUrl(m.poster_url, 'w185', tvToken)} alt={m.title} loading="lazy" decoding="async" />
                      {:else}
                        <div class="tv-poster-fallback">{m.title}</div>
                      {/if}
                      <span class="tv-badge">{m.height && m.height >= 2000 ? '4K' : 'HD'}{m.hdr ? ' HDR' : ''}</span>
                    </div>
                    <div class="tv-card-title">{m.title}</div>
                  </button>
                {/each}
              </div>
              {#if movieBottomSpacerPx > 0}
                <div style="height:{movieBottomSpacerPx}px;" aria-hidden="true"></div>
              {/if}
            </section>
          {:else if activeTab === 'discover'}
            <section class="tv-section">
              <div class="cinema-grid">
                {#each discoverItems as item (`${item.media_type}-${item.tmdb_id}`)}
                  {@const st = localStatusMeta(item.local_status)}
                  {@const cand = fromDiscover(item)}
                  <button
                    type="button"
                    class="tv-card"
                    class:selected={selectedKey === cand.key}
                    data-tv-focusable
                    onfocus={() => scheduleFocusedItem(cand)}
                    onmouseenter={() => scheduleFocusedItem(cand)}
                    onclick={(e) => openTileDetails(cand, e)}
                  >
                    <div class="tv-poster">
                      {#if item.poster_url}
                        <img src={tmdbImageUrl(item.poster_url, 'w185', tvToken)} alt={item.title} loading="lazy" decoding="async" />
                      {:else}
                        <div class="tv-poster-fallback">{item.title}</div>
                      {/if}
                      {#if item.vote_average > 0}
                        <span class="tv-badge">★ {item.vote_average.toFixed(1)}</span>
                      {/if}
                    </div>
                    <div class="tv-card-title">{item.title}</div>
                    <div class="tv-card-sub">{item.year || 'TBA'} · {st.label}</div>
                  </button>
                {/each}
              </div>
            </section>
          {/if}
        </div>

        <!-- Permanent Right 1/3 Preview Pane that Smoothly Expands In-Place (GPU-only transition) -->
        <div
          class="tv-right-pane"
          class:expanded={Boolean(expandedItem)}
          onfocusin={(e) => {
            const target = e.target as HTMLElement | null;
            if (!target) return;
            if (target.closest('[data-tv-expanded-top-row]')) {
              scrollExpandedToTop();
            } else {
              const strip = target.closest<HTMLElement>('[data-tv-horiz-strip]');
              if (strip) scrollHorizStripToCenter(strip, target);
            }
          }}
        >
          <CinemaPreviewPane
            item={expandedItem || focusedItem}
            {tvToken}
            dark={true}
            fillHeight={true}
            expanded={Boolean(expandedItem)}
            onPlayItem={(id, fromZero = false) => {
              playStartFromZero = fromZero;
              playingItemId = id;
            }}
            onWatch={(it, fromZero = false) => {
              const id =
                it.watch_progress?.library_item_id ||
                it.library_item_id ||
                it.show_group?.watch_progress?.library_item_id ||
                it.show_group?.seasons?.[0]?.episodes?.[0]?.id;
              if (id) {
                playStartFromZero = fromZero;
                playingItemId = id;
              } else {
                openTileDetails(it);
              }
            }}
            onMoreInfo={(it) => openTileDetails(it)}
            onSelectSimilar={(next) => {
              setFocusedImmediate(next);
              expandedItem = next;
              queueMicrotask(() => {
                scrollExpandedToTop();
                const primary =
                  document.querySelector<HTMLElement>('.tv-right-pane [data-tv-expanded-primary]') ||
                  document.querySelector<HTMLElement>('.tv-right-pane [data-tv-focusable]');
                primary?.focus({ preventScroll: true });
              });
            }}
            onSelectActor={(actor) => void selectActorFilter(actor)}
          />
        </div>
      </div>
    </main>
  {/if}
</div>

<!-- D-Pad-Friendly Genre Dropdown List Modal (NO Close button — Back/Escape or backdrop closes cleanly) -->
{#if moreGenresOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div
    class="tv-overlay-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label="Select genre"
    tabindex={-1}
    onclick={(e) => {
      if (e.target === e.currentTarget) closeMoreGenresModal();
    }}
  >
    <div class="tv-more-genres-modal">
      <h2 style="margin:0;font-size:1.15rem;">Select Genre</h2>
      <div class="tv-dropdown-grid">
        <button
          type="button"
          class="tv-chip"
          class:active={discoverGenre === 0}
          data-tv-focusable
          onclick={() => {
            discoverGenre = 0;
            closeMoreGenresModal();
            void loadDiscover();
          }}
        >
          All Genres
        </button>
        {#each visibleTVGenres as g (g.id)}
          <button
            type="button"
            class="tv-chip"
            class:active={discoverGenre === g.id}
            data-tv-focusable
            onclick={() => {
              discoverGenre = g.id;
              closeMoreGenresModal();
              void loadDiscover();
            }}
          >
            {g.name}
          </button>
        {/each}
      </div>
    </div>
  </div>
{/if}

<!-- D-Pad-Friendly Streaming Platform Dropdown Modal -->
{#if platformDropdownOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div
    class="tv-overlay-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label="Select streaming platform"
    tabindex={-1}
    onclick={(e) => {
      if (e.target === e.currentTarget) closePlatformDropdown();
    }}
  >
    <div class="tv-more-genres-modal tv-platform-modal">
      <h2 style="margin:0;font-size:1.15rem;">Streaming Platform</h2>
      <div class="tv-dropdown-grid">
        <button
          type="button"
          class="tv-chip"
          class:active={discoverProvider === 0}
          data-tv-focusable
          onclick={() => {
            discoverProvider = 0;
            closePlatformDropdown();
            void loadDiscover();
          }}
        >
          All Platforms
        </button>
        {#each discoverProviders as prov (prov.id)}
          <button
            type="button"
            class="tv-chip"
            class:active={discoverProvider === prov.id}
            data-tv-focusable
            onclick={() => {
              discoverProvider = prov.id;
              closePlatformDropdown();
              void loadDiscover();
            }}
          >
            {prov.name}
          </button>
        {/each}
      </div>
    </div>
  </div>
{/if}

<!-- Far-Right Gear TV Settings Drawer (NO Close button — Back/Escape or backdrop closes cleanly) -->
{#if settingsOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div
    class="tv-overlay-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label="TV Settings"
    tabindex={-1}
    onclick={(e) => {
      if (e.target === e.currentTarget) closeSettingsDrawer();
    }}
  >
    <aside class="tv-settings-drawer">
      <h2 style="margin:0;font-size:1.3rem;">TV Settings</h2>

      <section class="tv-settings-group">
        <h3>Auto-Play Trailers on Focus</h3>
        <div style="display:flex;gap:0.6rem;flex-wrap:wrap;align-items:center;">
          <button
            type="button"
            class="tv-btn"
            class:tv-btn-primary={mediaStore.uiPrefs.autoplay_trailers}
            data-tv-focusable
            onclick={() =>
              void mediaStore.saveUIPrefs(
                { autoplay_trailers: !mediaStore.uiPrefs.autoplay_trailers },
                tvToken
              )}
          >
            {mediaStore.uiPrefs.autoplay_trailers ? 'Auto-Play: ON' : 'Auto-Play: OFF'}
          </button>
          <button
            type="button"
            class="tv-btn"
            disabled={mediaStore.uiPrefs.trailer_delay_sec <= 1}
            data-tv-focusable
            onclick={() =>
              void mediaStore.saveUIPrefs(
                { trailer_delay_sec: Math.max(1, mediaStore.uiPrefs.trailer_delay_sec - 1) },
                tvToken
              )}
          >
            −1s
          </button>
          <span style="font-weight:700;min-width:68px;text-align:center;">
            Delay: {mediaStore.uiPrefs.trailer_delay_sec}s
          </span>
          <button
            type="button"
            class="tv-btn"
            disabled={mediaStore.uiPrefs.trailer_delay_sec >= 30}
            data-tv-focusable
            onclick={() =>
              void mediaStore.saveUIPrefs(
                { trailer_delay_sec: Math.min(30, mediaStore.uiPrefs.trailer_delay_sec + 1) },
                tvToken
              )}
          >
            +1s
          </button>
        </div>
      </section>

      <section class="tv-settings-group">
        <h3>Poster Grid Zoom (4–8 Columns)</h3>
        <div style="display:flex;gap:0.5rem;flex-wrap:wrap;">
          {#each [4, 5, 6, 7, 8] as cols (cols)}
            <button
              type="button"
              class="tv-btn"
              class:tv-btn-primary={mediaStore.uiPrefs.grid_columns === cols}
              data-tv-focusable
              onclick={() => mediaStore.setGridColumns(cols, tvToken)}
            >
              {cols}×
            </button>
          {/each}
        </div>
      </section>

      <section class="tv-settings-group">
        <h3>Server &amp; App</h3>
        <p style="margin:0;color:#94a3b8;font-size:0.88rem;word-break:break-all;">
          Connected server: <strong style="color:#e2e8f0;">{pairOrigin}</strong>
        </p>
        {#if updateCheckMsg}
          <p style="margin:0;color:#38bdf8;font-size:0.86rem;">{updateCheckMsg}</p>
        {/if}
        <div style="display:flex;gap:0.55rem;flex-wrap:wrap;">
          <button type="button" class="tv-btn" data-tv-focusable onclick={triggerNativeUpdateCheck}>
            Check for APK Update
          </button>
          {#if hasNativeBridge}
            <button type="button" class="tv-btn" data-tv-focusable onclick={triggerNativeServerSettings}>
              Change Server URL
            </button>
          {/if}
          {#if tvToken}
            <button
              type="button"
              class="tv-btn"
              style="background:rgba(220,38,38,0.25);border-color:#ef4444;"
              data-tv-focusable
              onclick={unpairTV}
            >
              Unpair TV
            </button>
          {/if}
        </div>
      </section>
    </aside>
  </div>
{/if}

{#if exitPromptVisible}
  <div class="tv-exit-toast" role="status">Press Back again to exit</div>
{/if}

{#if playingItemId}
  <CinemaPlayer
    itemId={playingItemId}
    {tvToken}
    startFromZero={playStartFromZero}
    onClose={() => {
      playStartFromZero = false;
      closeModalAndRestoreFocus();
      void loadHomeAndLibrary();
    }}
    onPlayNext={(nextId) => {
      playStartFromZero = false;
      playingItemId = nextId;
    }}
  />
{/if}

<style>
  .tv-shell {
    height: 100vh;
    height: 100dvh;
    overflow: hidden;
    background: radial-gradient(circle at top right, #1e1b4b 0%, #090d16 55%, #04060b 100%);
    color: #f8fafc;
    display: flex;
    flex-direction: column;
    font-family: system-ui, -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif;
  }

  .tv-center-panel {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 1.25rem;
    padding: 2.5rem;
  }

  .tv-pair-code {
    font-size: clamp(2.8rem, 7vw, 4.8rem);
    font-weight: 800;
    letter-spacing: 0.22em;
    padding: 1rem 2.2rem;
    border-radius: 20px;
    background: rgba(124, 58, 237, 0.2);
    border: 2px solid #7c3aed;
    color: #fff;
    box-shadow: 0 0 40px rgba(124, 58, 237, 0.35);
  }

  /* Flush, flat, sharp top navigation bar — zero top margin/padding/border, zero rounded corners */
  .tv-topbar {
    flex-shrink: 0;
    margin: 0;
    padding: 0;
    border: none;
    background: rgba(5, 8, 18, 0.94);
    display: flex;
    align-items: stretch;
    justify-content: space-between;
  }

  .tv-nav {
    display: flex;
    align-items: stretch;
    gap: 0;
    margin: 0;
    padding: 0;
  }

  .tv-nav-tab {
    margin: 0;
    padding: 0.68rem 1.3rem;
    border: none;
    border-radius: 0;
    background: transparent;
    color: #cbd5e1;
    font: inherit;
    font-size: 1rem;
    font-weight: 600;
    cursor: pointer;
    position: relative;
    transition: background 120ms ease, color 120ms ease;
  }

  .tv-nav-tab.active {
    color: #ffffff;
    box-shadow: inset 0 -3px 0 #7c3aed;
  }

  .tv-nav-tab:hover {
    background: rgba(148, 163, 184, 0.12);
    color: #ffffff;
  }

  .tv-nav-tab:focus-visible {
    outline: none;
    background: rgba(56, 189, 248, 0.22);
    color: #ffffff;
    box-shadow: inset 0 -3px 0 #38bdf8;
  }

  .tv-topbar-actions {
    margin-left: auto;
    display: flex;
    align-items: stretch;
    gap: 0;
  }

  .tv-gear-btn {
    padding: 0.68rem 1.25rem;
    font-size: 1.2rem;
    line-height: 1;
  }

  /* Clean Single-Row Discover Lower Menu Bar */
  .tv-subbar {
    flex-shrink: 0;
    display: flex;
    align-items: center;
    flex-wrap: nowrap;
    gap: 0.45rem;
    padding: 0.36rem 0.95rem;
    background: rgba(11, 17, 32, 0.94);
    border-top: 1px solid rgba(148, 163, 184, 0.14);
    border-bottom: 1px solid rgba(148, 163, 184, 0.14);
    overflow-x: auto;
    scrollbar-width: none;
  }

  .tv-subbar-group {
    display: inline-flex;
    align-items: center;
    gap: 0.2rem;
    flex-shrink: 0;
  }

  .tv-subbar-sep {
    width: 1px;
    height: 18px;
    background: rgba(148, 163, 184, 0.24);
    margin: 0 0.2rem;
    flex-shrink: 0;
  }

  .tv-sub-btn {
    border: 2px solid transparent;
    border-radius: 8px;
    background: transparent;
    color: #cbd5e1;
    padding: 0.28rem 0.68rem;
    font: inherit;
    font-size: 0.84rem;
    font-weight: 600;
    white-space: nowrap;
    cursor: pointer;
    flex-shrink: 0;
    transition: background 90ms ease-out, color 90ms ease-out, border-color 90ms ease-out;
  }

  .tv-sub-btn:hover {
    background: rgba(148, 163, 184, 0.14);
    color: #ffffff;
  }

  .tv-sub-btn.active {
    background: #7c3aed;
    color: #ffffff;
  }

  .tv-sub-dropdown {
    background: rgba(30, 41, 59, 0.85);
    border-color: rgba(148, 163, 184, 0.24);
  }

  .tv-sub-dropdown.active {
    background: #7c3aed;
    border-color: #7c3aed;
  }

  .tv-sub-right {
    margin-left: auto;
  }

  .tv-sub-btn:focus-visible {
    outline: none;
    border-color: #38bdf8;
    box-shadow: 0 0 0 2px #38bdf8;
    color: #ffffff;
  }

  .tv-dropdown-grid {
    display: flex;
    flex-wrap: wrap;
    gap: 0.45rem;
    max-height: 60vh;
    overflow-y: auto;
  }

  .tv-btn {
    background: rgba(30, 41, 59, 0.75);
    color: #f1f5f9;
    border: 2px solid transparent;
    border-radius: 12px;
    padding: 0.55rem 1.15rem;
    font: inherit;
    font-size: 0.96rem;
    font-weight: 600;
    cursor: pointer;
    transition: transform 120ms ease, border-color 120ms ease, box-shadow 120ms ease;
  }

  .tv-chip {
    background: rgba(30, 41, 59, 0.75);
    color: #e2e8f0;
    border: 2px solid rgba(148, 163, 184, 0.22);
    border-radius: 999px;
    padding: 0.35rem 0.85rem;
    font: inherit;
    font-size: 0.85rem;
    font-weight: 600;
    cursor: pointer;
  }

  .tv-chip.active,
  .tv-btn-primary {
    background: #7c3aed;
    border-color: #7c3aed;
    color: #fff;
  }

  .tv-btn:focus-visible,
  .tv-chip:focus-visible,
  .tv-card:focus-visible {
    outline: none;
    border-color: #38bdf8;
    box-shadow: 0 0 0 2px #38bdf8;
    transform: translate3d(0, 0, 0) scale(1.03);
  }

  .tv-main {
    flex: 1;
    min-height: 0;
    overflow: hidden;
    padding: 0.65rem 0.95rem 0.75rem;
    display: flex;
    flex-direction: column;
  }

  /* Locked 2/3 Left + 1/3 Right Cinema Split — NEVER collapses even at 960x540 Chromecast HD */
  .tv-split-body {
    position: relative;
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: minmax(0, 2fr) minmax(0, 1fr);
    gap: 0.9rem;
    overflow: hidden;
  }

  .tv-left-scroll {
    grid-column: 1;
    height: 100%;
    min-height: 0;
    overflow-y: auto;
    overflow-x: hidden;
    padding: 0.15rem 0.35rem 1.5rem 0.15rem;
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
    transition: opacity 160ms ease;
    scrollbar-width: thin;
    scrollbar-color: rgba(148, 163, 184, 0.35) transparent;
  }

  .tv-left-dimmed {
    opacity: 0.24;
    pointer-events: none;
  }

  /* Permanent full-height 1/3 right pane — expands cleanly to 3/4 (75%) across full grid container */
  .tv-right-pane {
    grid-column: 2;
    height: 100%;
    min-height: 0;
    overflow: hidden;
    contain: layout paint;
  }

  .tv-right-pane.expanded {
    grid-column: 1 / -1;
    position: absolute;
    top: 0;
    right: 0;
    bottom: 0;
    left: auto;
    width: 75%;
    z-index: 25;
    animation: tvExpandGPU 150ms ease-out;
  }

  @keyframes tvExpandGPU {
    from {
      opacity: 0.85;
      transform: translate3d(28px, 0, 0);
    }
    to {
      opacity: 1;
      transform: translate3d(0, 0, 0);
    }
  }

  .tv-actor-banner {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    padding: 0.65rem 0.85rem;
    border-radius: 12px;
    background: rgba(15, 23, 42, 0.9);
    border: 1px solid rgba(124, 58, 237, 0.45);
  }

  .tv-actor-banner-info {
    display: flex;
    align-items: center;
    gap: 0.7rem;
    min-width: 0;
  }

  .tv-actor-avatar {
    width: 46px;
    height: 46px;
    border-radius: 999px;
    object-fit: cover;
    border: 2px solid rgba(124, 58, 237, 0.55);
    flex-shrink: 0;
  }

  .tv-actor-avatar-fb {
    display: grid;
    place-items: center;
    background: #1e293b;
    color: #cbd5e1;
    font-weight: 700;
    font-size: 0.85rem;
  }

  .tv-section h2 {
    margin: 0 0 0.48rem;
    font-size: 1.05rem;
    letter-spacing: -0.01em;
  }

  .tv-card {
    background: rgba(15, 23, 42, 0.85);
    border: 2px solid rgba(148, 163, 184, 0.16);
    border-radius: 10px;
    overflow: hidden;
    padding: 0;
    text-align: left;
    color: inherit;
    cursor: pointer;
    contain: layout style paint;
    transition: transform 90ms ease-out, border-color 90ms ease-out;
  }

  .tv-card.selected {
    border-color: #a78bfa;
  }

  /* ~25% shorter poster tiles (8:9 instead of 2:3) so ~2.5-3 clean rows fit on 960x540 TV */
  .tv-poster {
    position: relative;
    aspect-ratio: 8 / 9;
    background: linear-gradient(135deg, #1e1b4b, #0f172a);
    overflow: hidden;
  }

  .tv-poster img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    object-position: center 20%;
    display: block;
  }

  .tv-poster-fallback {
    width: 100%;
    height: 100%;
    display: grid;
    place-items: center;
    padding: 0.55rem;
    text-align: center;
    font-weight: 700;
    font-size: 0.78rem;
    color: #cbd5e1;
  }

  .tv-badge {
    position: absolute;
    top: 0.32rem;
    right: 0.32rem;
    background: rgba(2, 6, 23, 0.86);
    color: #fbbf24;
    font-size: 0.64rem;
    font-weight: 700;
    padding: 0.12rem 0.34rem;
    border-radius: 5px;
  }

  .tv-progress-bar {
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    height: 4px;
    background: rgba(0, 0, 0, 0.7);
  }

  .tv-progress-bar > div {
    height: 100%;
    background: linear-gradient(90deg, #7c3aed, #06b6d4);
  }

  .tv-card-title {
    padding: 0.28rem 0.4rem 0.22rem;
    font-weight: 600;
    font-size: 0.76rem;
    line-height: 1.15;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .tv-card-sub {
    padding: 0 0.4rem 0.28rem;
    font-size: 0.66rem;
    color: #94a3b8;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .tv-empty {
    color: #94a3b8;
    font-size: 1rem;
  }

  .tv-toast {
    margin: 0.75rem 1.6rem 0;
    padding: 0.8rem 1.15rem;
    border-radius: 14px;
    background: rgba(15, 23, 42, 0.95);
    border: 2px solid #22c55e;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 1rem;
  }

  .tv-overlay-backdrop {
    position: fixed;
    inset: 0;
    z-index: 85;
    background: rgba(2, 6, 23, 0.88);
    display: flex;
    justify-content: flex-end;
    align-items: stretch;
  }

  .tv-settings-drawer {
    width: min(460px, 92vw);
    background: #0b1120;
    border-left: 2px solid rgba(124, 58, 237, 0.45);
    padding: 1.6rem;
    display: flex;
    flex-direction: column;
    gap: 1.25rem;
    overflow-y: auto;
    color: #f8fafc;
  }

  .tv-settings-group {
    display: flex;
    flex-direction: column;
    gap: 0.65rem;
    padding-top: 0.85rem;
    border-top: 1px solid rgba(148, 163, 184, 0.16);
  }

  .tv-settings-group h3 {
    margin: 0;
    font-size: 0.95rem;
    color: #cbd5e1;
  }

  .tv-more-genres-modal {
    margin: auto;
    width: min(640px, 92vw);
    background: #0b1120;
    border: 2px solid rgba(124, 58, 237, 0.55);
    border-radius: 18px;
    padding: 1.5rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
    color: #f8fafc;
  }

  .tv-exit-toast {
    position: fixed;
    left: 50%;
    bottom: 2rem;
    transform: translateX(-50%);
    z-index: 95;
    background: rgba(15, 23, 42, 0.96);
    border: 2px solid #7c3aed;
    color: #f8fafc;
    padding: 0.7rem 1.4rem;
    border-radius: 999px;
    font-weight: 700;
    font-size: 1rem;
    box-shadow: 0 14px 34px rgba(0, 0, 0, 0.65);
  }
</style>
