<script lang="ts">
  import QRCode from 'qrcode';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import CinemaPreviewPane from '$lib/components/CinemaPreviewPane.svelte';
  import LibraryDeleteDialog from '$lib/components/LibraryDeleteDialog.svelte';
  import RemoteButtonsModal, { type RemoteButtonEntry } from '$lib/components/RemoteButtonsModal.svelte';
  import SmartPlayMenu from '$lib/components/SmartPlayMenu.svelte';
  import TVCompactKeyboard from '$lib/components/TVCompactKeyboard.svelte';
  import ViewerStatusDots from '$lib/components/ViewerStatusDots.svelte';
  import WhosWatchingModal from '$lib/components/WhosWatchingModal.svelte';
  import {
    cachedImg,
    CINEMA_THEMES,
    discoverCache,
    matchesViewerFilter,
    mediaStore,
    tmdbImageUrl,
    type CastMember,
    type CinemaLibraryItem,
    type CinemaTheme,
    type ContinueWatchingItem,
    type DiscoverItem,
    type DiscoverMetaResponse,
    type DiscoverResult,
    type ExternalWatchProgress,
    type ForYouResponse,
    type Genre,
    type GenreLibraryRow,
    type HouseholdViewer,
    type LibraryGenreStat,
    type PersonCreditsResponse,
    type PreviewCandidate,
    type ReadyToast,
    type StreamingLaunchTarget,
    type StreamingProvider,
    type TVShowGroup,
    type ViewerStatusBadge,
    type WatchlistItem,
    type WatchProgress
  } from '$lib/media.svelte';

  const TV_TOKEN_STORAGE_KEY = 'media.tv.token';
  const TV_CACHE_STORAGE_KEY = 'media.tv.snapshot.v1';
  const TV_THEME_STORAGE_KEY = 'media.tv.theme.v1';
  const TV_DISCOVER_PREFS_KEY = 'media.tv.discover_prefs.v1';
  const TV_PINNED_APPS_KEY = 'media_tv_pinned_apps';

  interface InstalledTVApp {
    packageName: string;
    label: string;
    iconDataUrl: string;
    preferred: boolean;
    isBanner?: boolean;
  }

  interface MediaTVBridgeAPI {
    getProvisionedToken?: () => string;
    onPaired?: (t: string) => void;
    checkForUpdate?: () => void;
    downloadAndInstallUpdate?: (apkUrl: string) => boolean;
    getAppVersionCode?: () => number;
    getAppVersionName?: () => string;
    openServerSettings?: () => void;
    quitApp?: () => void;
    listInstalledApps?: () => string;
    getInstalledApps?: () => string;
    launchApp?: (packageName: string) => boolean;
    launchDeepLink?: (packageName: string, deepLinkUrl: string, webUrl: string, title: string) => boolean;
    openDeviceSettings?: (section?: string) => boolean | void;
    openAndroidSettings?: () => void;
    isDefaultLauncher?: () => boolean;
    isWatchTrackerEnabled?: () => boolean;
    openNotificationListenerSettings?: () => boolean;
    isRemoteRemapperEnabled?: () => boolean;
    isRemoteServiceEnabled?: () => boolean;
    openAccessibilitySettings?: () => boolean;
    getRemoteButtonMappings?: () => string;
    setRemoteButtonMapping?: (keyCode: number, action: string, label: string) => string;
    setButtonMappings?: (json: string) => boolean;
    setRemoteCaptureMode?: (enabled: boolean) => boolean;
    removeRemoteButtonMapping?: (keyCode: number) => string;
    startRemoteKeyCapture?: () => boolean;
    cancelRemoteKeyCapture?: () => void;
    setSearchVoiceReady?: (ready: boolean) => boolean;
    startVoiceSearch?: () => boolean;
  }

  interface RemoteButtonMapping {
    key_code: number;
    action: string;
    label: string;
  }

  function getTVBridge(): MediaTVBridgeAPI | undefined {
    if (typeof window === 'undefined') return undefined;
    return (window as unknown as { MediaTVBridge?: MediaTVBridgeAPI }).MediaTVBridge;
  }

  const DISCOVER_REGION_OPTS = [
    { code: 'US', label: 'United States (US)' },
    { code: 'CA', label: 'Canada (CA)' },
    { code: 'GB', label: 'United Kingdom (UK)' },
    { code: 'AU', label: 'Australia (AU)' },
    { code: 'ALL', label: 'Global (All Regions)' }
  ];

  const DISCOVER_LANG_OPTS = [
    { code: 'en', label: 'English' },
    { code: 'all', label: 'Any Language' },
    { code: 'es', label: 'Spanish' },
    { code: 'ja', label: 'Japanese' },
    { code: 'ko', label: 'Korean' },
    { code: 'fr', label: 'French' }
  ];

  interface DiscoverSectionRow {
    id: string;
    title: string;
    section?: 'trending' | 'popular' | 'recent' | 'upcoming';
    genreId?: number;
    mediaType: 'all' | 'movie' | 'tv';
    release: 'current' | 'future';
    items: DiscoverItem[];
    loading: boolean;
    loaded: boolean;
  }

  interface ActiveDiscoverSectionView {
    id: string;
    title: string;
    section?: 'trending' | 'popular' | 'recent' | 'upcoming';
    genreId?: number;
    mediaType: 'all' | 'movie' | 'tv';
    release: 'current' | 'future';
    loading: boolean;
    popularItems: DiscoverItem[];
    allItems: DiscoverItem[];
    letter: string; // '' = All, '#' = 0-9, 'A'..'Z'
  }

  type TVTab = 'search' | 'home' | 'tv' | 'movies' | 'discover' | 'for_you';

  // Household Viewer Profiles ("Who's Watching?") & "For You" tab state
  let householdViewers = $state<HouseholdViewer[]>([]);
  let forYouViewer = $state<HouseholdViewer | null>(null);
  let forYouFeed = $state<ForYouResponse | null>(null);
  let forYouLoading = $state(false);
  let whoPrompt = $state<
    | null
    | { kind: 'for_you' }
    | { kind: 'play'; itemId: string; fromZero: boolean; cand: PreviewCandidate | null }
    | { kind: 'stream'; target: StreamingLaunchTarget; cand: PreviewCandidate | null }
  >(null);
  let smartPlayReq = $state<{
    itemId: string;
    title: string;
    statuses: ViewerStatusBadge[];
    cand: PreviewCandidate | null;
  } | null>(null);
  let playingViewerId = $state('');
  let playResumeSec = $state<number | null>(null);

  let tvToken = $state('');
  let paired = $state(false);
  let checkingAuth = $state(true);
  let reconnectingAuth = $state(false);
  let reconnectTimer: number | null = null;

  // TV-Displayed Pairing Code + QR Code state
  let pairOrigin = $state('');
  let pairCode = $state('');
  let pairPollSecret = $state('');
  let pairLoading = $state(false);
  let pairError = $state('');
  let pairQrCells = $state<{ x: number; y: number }[]>([]);
  let pairQrSize = $state(0);

  // Active 4-tab 10-foot Cinema UI state (ZERO admin controls, ZERO brand logo clutter)
  let activeTab = $state<TVTab>('home');
  let continueWatching = $state<ContinueWatchingItem[]>([]);
  let externalContinueWatching = $state<ExternalWatchProgress[]>([]);
  let watchTrackerEnabled = $state(false);
  let remoteRemapperEnabled = $state(false);
  let remoteMappings = $state<RemoteButtonMapping[]>([]);
  let remoteButtonsOpen = $state(false);
  let remoteButtonsRef = $state<{ handleBack: () => boolean } | null>(null);

  // Silent Periodic App Update Check + Settings Gear Badge (#1002)
  let isNativeAPK = $state(false);
  let installedAppCode = $state(0);
  let installedAppVersion = $state('');
  let updateAvailable = $state(false);
  let latestAppVersion = $state('');
  let latestApkUrl = $state('/api/tv/app/latest.apk');
  let checkingUpdate = $state(false);

  // Compact Upper-Right 1/3 TV Keyboard + Voice Search (#1014)
  let searchKeyboardOpen = $state(false);
  let voiceListening = $state(false);
  let myListItems = $state<WatchlistItem[]>([]);
  let popularUnwatched = $state<CinemaLibraryItem[]>([]);
  let popularDiscover = $state<DiscoverItem[]>([]);
  let movies = $state<CinemaLibraryItem[]>([]);
  let shows = $state<TVShowGroup[]>([]);
  let topRated = $state<CinemaLibraryItem[]>([]);
  let genreRows = $state<GenreLibraryRow[]>([]);

  // Session-only quick toggle for trailer autoplay across all filter bars (reverts to global setting on app restart!)
  let sessionTrailerAutoPlay = $state<boolean | null>(null);
  const effectiveTrailerAutoPlay = $derived(
    sessionTrailerAutoPlay !== null ? sessionTrailerAutoPlay : mediaStore.uiPrefs.autoplay_trailers
  );
  function toggleSessionTrailerAutoPlay() {
    sessionTrailerAutoPlay = !effectiveTrailerAutoPlay;
  }

  // Android TV Custom Home Launcher & App Switcher state (active ONLY inside Media TV Android APK)
  let hasAppSwitcher = $state(false);
  let hasDeviceSettings = $state(false);
  let installedApps = $state<InstalledTVApp[]>([]);
  let pinnedAppPkgs = $state<string[]>([]);
  let allAppsOpen = $state(false);
  let appRowFocused = $state(false);

  const pinnedApps = $derived.by<InstalledTVApp[]>(() => {
    const byPkg = new Map<string, InstalledTVApp>();
    for (const app of installedApps) byPkg.set(app.packageName, app);
    const out: InstalledTVApp[] = [];
    for (const pkg of pinnedAppPkgs) {
      const hit = byPkg.get(pkg);
      if (hit) out.push(hit);
    }
    return out;
  });

  const homeUnwatchedItems = $derived.by<CinemaLibraryItem[]>(() => {
    if (popularUnwatched.length > 0) return popularUnwatched;
    return movies.slice(0, 24);
  });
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
  let delayDropdownOpen = $state(false);
  let regionDropdownOpen = $state(false);
  let langDropdownOpen = $state(false);
  let navBarFocused = $state(true);
  let themeId = $state('midnight');

  // Regional / Language / Mainstream Discover preferences (default: US English major releases)
  let discoverRegion = $state('US');
  let discoverOrigLang = $state('en');
  let discoverMajorOnly = $state(true);

  // Sectioned Discover feed + infinite progressive genre loading + Section Drill-Down (Popular + A-Z)
  let discoverSections = $state<DiscoverSectionRow[]>([]);
  let activeDiscoverSection = $state<ActiveDiscoverSectionView | null>(null);
  let discoverGeneration = 0;

  // Search tab state (local library + TMDB Discover)
  let searchQuery = $state('');
  let searchRemoteItems = $state<DiscoverItem[]>([]);
  let searchRemoteLoading = $state(false);
  let searchTimer: number | null = null;

  // Library Movies & TV single-row filter bar state + Sectioned Movies/TV Browse
  let movieSortBy = $state<'recent' | 'title' | 'rating' | 'release_date'>('recent');
  let movieGenreFilter = $state('');
  let movieGenresShown = $state(4);
  interface ActiveMovieSectionView {
    id: string;
    title: string;
    items: CinemaLibraryItem[];
    letter: string;
  }
  let activeMovieSection = $state<ActiveMovieSectionView | null>(null);
  let tvStatusFilter = $state<'all' | 'in_progress'>('all');
  let tvSortBy = $state<'recent' | 'title' | 'rating' | 'release_date'>('recent');
  let tvGenreFilter = $state('');
  let movieViewerFilter = $state('');
  let movieUnwatchedOnly = $state(false);
  let tvViewerFilter = $state('');
  let tvUnwatchedOnly = $state(false);
  let libGenreModalOpen = $state(false);
  let libSortModalOpen = $state(false);
  let libViewerModalOpen = $state(false);

  const selectedMovieViewer = $derived(householdViewers.find((v) => v.id === movieViewerFilter) || null);
  const selectedTVViewer = $derived(householdViewers.find((v) => v.id === tvViewerFilter) || null);

  const filteredMovies = $derived.by(() => {
    let list = movies;
    if (movieUnwatchedOnly) {
      list = list.filter((m) => matchesViewerFilter(m.viewer_statuses, movieViewerFilter, true));
    }
    if (movieGenreFilter) {
      const gLow = movieGenreFilter.toLowerCase();
      list = list.filter((m) => (m.genres || []).some((g) => g.toLowerCase() === gLow));
    }
    if (movieSortBy === 'title') return [...list].sort((a, b) => a.title.localeCompare(b.title));
    if (movieSortBy === 'rating') return [...list].sort((a, b) => (b.vote_average || 0) - (a.vote_average || 0));
    if (movieSortBy === 'release_date') {
      return [...list].sort((a, b) => {
        if ((b.year || 0) !== (a.year || 0)) return (b.year || 0) - (a.year || 0);
        return (b.added_at || '').localeCompare(a.added_at || '');
      });
    }
    return list;
  });

  const filteredShows = $derived.by(() => {
    let list = shows;
    if (tvUnwatchedOnly) {
      list = list.filter((sh) => matchesViewerFilter(sh.viewer_statuses, tvViewerFilter, true));
    }
    if (tvStatusFilter === 'in_progress') {
      list = list.filter((sh) => Boolean(sh.watch_progress && !sh.watch_progress.completed && sh.watch_progress.position_sec >= 30));
    }
    if (tvGenreFilter) {
      const gLow = tvGenreFilter.toLowerCase();
      list = list.filter((sh) => (sh.genres || []).some((g) => g.toLowerCase() === gLow));
    }
    if (tvSortBy === 'title') return [...list].sort((a, b) => a.title.localeCompare(b.title));
    if (tvSortBy === 'rating') return [...list].sort((a, b) => (b.vote_average || 0) - (a.vote_average || 0));
    if (tvSortBy === 'release_date') {
      return [...list].sort((a, b) => {
        if ((b.year || 0) !== (a.year || 0)) return (b.year || 0) - (a.year || 0);
        return (b.latest_added || '').localeCompare(a.latest_added || '');
      });
    }
    return list;
  });

  // Ordered genres for progressive Discover sections: user's top library genres FIRST, then remaining TMDB genres
  const orderedDiscoverGenres = $derived.by<Genre[]>(() => {
    const all = visibleTVGenres;
    const byId = new Map<number, Genre>();
    for (const g of all) byId.set(g.id, g);

    const priorityIds: number[] = [];
    const seen = new Set<number>();
    const addStats = (stats: LibraryGenreStat[]) => {
      for (const st of stats) {
        if (byId.has(st.id) && !seen.has(st.id)) {
          seen.add(st.id);
          priorityIds.push(st.id);
        }
      }
    };
    if (discoverKind === 'tv') addStats(libTVGenres);
    else if (discoverKind === 'movie') addStats(libMovieGenres);
    else {
      const merged = [...libMovieGenres, ...libTVGenres].sort((a, b) => b.count - a.count);
      addStats(merged);
    }

    const out: Genre[] = [];
    for (const id of priorityIds) {
      const g = byId.get(id);
      if (g) out.push(g);
    }
    for (const g of all) {
      if (!seen.has(g.id)) {
        seen.add(g.id);
        out.push(g);
      }
    }
    return out;
  });

  const activeSectionAlphaLetters = $derived.by<string[]>(() => {
    if (!activeDiscoverSection) return [];
    const set = new Set<string>();
    for (const it of activeDiscoverSection.allItems) {
      const ch = (it.title || '').trim().charAt(0).toUpperCase();
      if (ch >= 'A' && ch <= 'Z') set.add(ch);
      else if (ch) set.add('#');
    }
    const letters = Array.from(set).filter((c) => c !== '#').sort();
    if (set.has('#')) letters.unshift('#');
    return letters;
  });

  const activeSectionAZItems = $derived.by<DiscoverItem[]>(() => {
    if (!activeDiscoverSection) return [];
    const sorted = [...activeDiscoverSection.allItems].sort((a, b) =>
      a.title.localeCompare(b.title, undefined, { sensitivity: 'base' })
    );
    const letter = activeDiscoverSection.letter;
    if (!letter) return sorted;
    return sorted.filter((it) => {
      const ch = (it.title || '').trim().charAt(0).toUpperCase();
      if (letter === '#') return !(ch >= 'A' && ch <= 'Z');
      return ch === letter;
    });
  });

  function saveDiscoverPrefs() {
    try {
      localStorage.setItem(
        TV_DISCOVER_PREFS_KEY,
        JSON.stringify({
          region: discoverRegion,
          orig_lang: discoverOrigLang,
          major_only: discoverMajorOnly
        })
      );
    } catch {
      // ignore
    }
    discoverCache.clear();
    if (activeTab === 'discover') {
      if (activeDiscoverSection) {
        void openDiscoverSection({
          id: activeDiscoverSection.id,
          title: activeDiscoverSection.title,
          section: activeDiscoverSection.section,
          genreId: activeDiscoverSection.genreId,
          mediaType: activeDiscoverSection.mediaType,
          release: activeDiscoverSection.release
        });
      } else {
        void loadDiscover();
      }
    }
  }

  const libraryMovieGenreNames = $derived.by(() => {
    const s = new Set<string>();
    for (const m of movies) for (const g of m.genres || []) if (g.trim()) s.add(g.trim());
    return Array.from(s).sort((a, b) => a.localeCompare(b));
  });

  // Trending / Popular TV shows in library (highest rated + newest added)
  const popularLibraryShows = $derived.by<TVShowGroup[]>(() => {
    return [...shows]
      .sort((a, b) => {
        if ((b.vote_average || 0) !== (a.vote_average || 0)) {
          return (b.vote_average || 0) - (a.vote_average || 0);
        }
        return (b.latest_added || '').localeCompare(a.latest_added || '');
      })
      .slice(0, 12);
  });

  // Sectioned Movies (mirrors Discover: Trending & Popular + Recently Added + Progressive Genre Sections)
  interface MovieLibrarySection {
    id: string;
    title: string;
    totalCount: number;
    previewItems: CinemaLibraryItem[];
    allItems: CinemaLibraryItem[];
  }

  const allMovieGenreSections = $derived.by<MovieLibrarySection[]>(() => {
    const byGenre = new Map<string, CinemaLibraryItem[]>();
    for (const m of movies) {
      for (const raw of m.genres || []) {
        const g = raw.trim();
        if (!g) continue;
        let arr = byGenre.get(g);
        if (!arr) {
          arr = [];
          byGenre.set(g, arr);
        }
        arr.push(m);
      }
    }
    const entries = Array.from(byGenre.entries())
      .filter(([, list]) => list.length > 0)
      .sort((a, b) => {
        if (b[1].length !== a[1].length) return b[1].length - a[1].length;
        return a[0].localeCompare(b[0]);
      });

    return entries.map(([genreName, list]) => {
      const popSorted = [...list].sort((a, b) => {
        if ((b.vote_average || 0) !== (a.vote_average || 0)) {
          return (b.vote_average || 0) - (a.vote_average || 0);
        }
        return (b.year || 0) - (a.year || 0);
      });
      return {
        id: `lib-genre-${genreName.toLowerCase()}`,
        title: genreName,
        totalCount: list.length,
        previewItems: popSorted.slice(0, 12),
        allItems: list
      };
    });
  });

  const movieBrowseSections = $derived.by<MovieLibrarySection[]>(() => {
    if (movies.length === 0) return [];
    const popSorted = [...movies].sort((a, b) => {
      if ((b.vote_average || 0) !== (a.vote_average || 0)) {
        return (b.vote_average || 0) - (a.vote_average || 0);
      }
      return (b.year || 0) - (a.year || 0);
    });
    const base: MovieLibrarySection[] = [
      {
        id: 'lib-popular-movies',
        title: 'Trending & Popular Movies',
        totalCount: movies.length,
        previewItems: popSorted.slice(0, 12),
        allItems: popSorted
      },
      {
        id: 'lib-recent-movies',
        title: 'Recently Added Movies',
        totalCount: movies.length,
        previewItems: movies.slice(0, 12),
        allItems: movies
      }
    ];
    return [...base, ...allMovieGenreSections.slice(0, movieGenresShown)];
  });

  const activeMovieSectionPopular = $derived.by<CinemaLibraryItem[]>(() => {
    if (!activeMovieSection) return [];
    return [...activeMovieSection.items]
      .sort((a, b) => {
        if ((b.vote_average || 0) !== (a.vote_average || 0)) {
          return (b.vote_average || 0) - (a.vote_average || 0);
        }
        return (b.year || 0) - (a.year || 0);
      })
      .slice(0, 12);
  });

  const activeMovieSectionAlphaLetters = $derived.by<string[]>(() => {
    if (!activeMovieSection) return [];
    const set = new Set<string>();
    for (const it of activeMovieSection.items) {
      const ch = (it.title || '').trim().charAt(0).toUpperCase();
      if (ch >= 'A' && ch <= 'Z') set.add(ch);
      else if (ch) set.add('#');
    }
    const letters = Array.from(set).filter((c) => c !== '#').sort();
    if (set.has('#')) letters.unshift('#');
    return letters;
  });

  const activeMovieSectionAZItems = $derived.by<CinemaLibraryItem[]>(() => {
    if (!activeMovieSection) return [];
    const sorted = [...activeMovieSection.items].sort((a, b) =>
      a.title.localeCompare(b.title, undefined, { sensitivity: 'base' })
    );
    const letter = activeMovieSection.letter;
    if (!letter) return sorted;
    return sorted.filter((it) => {
      const ch = (it.title || '').trim().charAt(0).toUpperCase();
      if (letter === '#') return !(ch >= 'A' && ch <= 'Z');
      return ch === letter;
    });
  });

  function openMovieSection(sec: MovieLibrarySection) {
    expandedItem = null;
    activeMovieSection = {
      id: sec.id,
      title: sec.title,
      items: sec.allItems,
      letter: ''
    };
    leftScrollEl?.scrollTo({ top: 0 });
    if (!navBarFocused && sec.previewItems.length > 0) {
      setFocusedImmediate(fromMovie(sec.previewItems[0]));
    }
    queueMicrotask(() => {
      const first =
        leftScrollEl?.querySelector<HTMLElement>('.cinema-grid [data-tv-focusable]') ||
        leftScrollEl?.querySelector<HTMLElement>('[data-tv-section-back]');
      if (first) focusTVElement(first);
    });
  }

  function closeMovieSection() {
    activeMovieSection = null;
    movieGenreFilter = '';
    leftScrollEl?.scrollTo({ top: 0 });
    queueMicrotask(() => {
      const first =
        leftScrollEl?.querySelector<HTMLElement>('.cinema-grid [data-tv-focusable]') ||
        getActiveTopNavEl();
      if (first) focusTVElement(first);
    });
  }

  const libraryTVGenreNames = $derived.by(() => {
    const s = new Set<string>();
    for (const sh of shows) for (const g of sh.genres || []) if (g.trim()) s.add(g.trim());
    return Array.from(s).sort((a, b) => a.localeCompare(b));
  });

  const searchLocalMovies = $derived.by(() => {
    const q = searchQuery.trim().toLowerCase();
    if (!q) return [];
    return movies
      .filter(
        (m) =>
          m.title.toLowerCase().includes(q) ||
          (m.director || '').toLowerCase().includes(q) ||
          (m.genres || []).some((g) => g.toLowerCase().includes(q)) ||
          (m.cast || []).some((c) => c.name.toLowerCase().includes(q))
      )
      .slice(0, 24);
  });

  const searchLocalShows = $derived.by(() => {
    const q = searchQuery.trim().toLowerCase();
    if (!q) return [];
    return shows
      .filter(
        (sh) =>
          sh.title.toLowerCase().includes(q) ||
          (sh.director || '').toLowerCase().includes(q) ||
          (sh.genres || []).some((g) => g.toLowerCase().includes(q)) ||
          (sh.cast || []).some((c) => c.name.toLowerCase().includes(q))
      )
      .slice(0, 12);
  });

  function onSearchInput() {
    if (searchTimer !== null) {
      window.clearTimeout(searchTimer);
      searchTimer = null;
    }
    const q = searchQuery.trim();
    if (q.length < 2) {
      searchRemoteItems = [];
      searchRemoteLoading = false;
      return;
    }
    searchRemoteLoading = true;
    searchTimer = window.setTimeout(() => {
      searchTimer = null;
      void tvFetch<DiscoverResult>(`/api/discover?q=${encodeURIComponent(q)}&page=1`)
        .then((res) => {
          if (searchQuery.trim() === q) {
            searchRemoteItems = res.items || [];
          }
        })
        .catch(() => {
          if (searchQuery.trim() === q) searchRemoteItems = [];
        })
        .finally(() => {
          if (searchQuery.trim() === q) searchRemoteLoading = false;
        });
    }, 300);
  }

  const activeTheme = $derived<CinemaTheme>(
    CINEMA_THEMES.find((t) => t.id === themeId) || CINEMA_THEMES[0]
  );
  const themeStyle = $derived(
    `--tv-bg:${activeTheme.bg};--tv-topbar:${activeTheme.topbar};--tv-subbar:${activeTheme.subbar};--tv-surface:${activeTheme.surface};--tv-card:${activeTheme.card};--tv-card-border:${activeTheme.cardBorder};--tv-card-focus-bg:${activeTheme.cardFocusBg};--tv-accent:${activeTheme.accent};--tv-accent-soft:${activeTheme.accentSoft};--tv-focus:${activeTheme.focus};`
  );

  // Preview, Expand-In-Place Details, Actor Filter, Virtualized Movies Window, Settings & Smart Back state
  let focusedItem = $state<PreviewCandidate | null>(null);
  let lastFocusedCand: PreviewCandidate | null = null;
  let lastFocusedExternal: ExternalWatchProgress | null = null;
  let selectedKey = $state('');
  let expandedItem = $state<PreviewCandidate | null>(null);

  // Long-Press Select (Enter held >= 550ms) Quick Actions context menu & Delete dialog
  let quickMenu = $state<
    | null
    | { kind: 'cand'; cand: PreviewCandidate; returnEl: HTMLElement | null }
    | { kind: 'external'; ext: ExternalWatchProgress; returnEl: HTMLElement | null }
  >(null);
  let tvDeleteTarget = $state<{ id: string; title: string; mediaType: 'movie' | 'tv' } | null>(null);
  let selectHoldTimer: number | null = null;
  let suppressSelectClickUntil = 0;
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
  let previewPaneRef = $state<{ handleBack: () => boolean } | null>(null);

  const MOVIE_EST_ROW_PX = 152;
  const hidePreviewPane = $derived((navBarFocused || appRowFocused) && !expandedItem);
  const movieCols = $derived(
    hidePreviewPane
      ? Math.min(10, Math.max(6, (mediaStore.uiPrefs.grid_columns || 6) + 2))
      : Math.max(4, Math.min(8, mediaStore.uiPrefs.grid_columns || 6))
  );
  const movieTotalRows = $derived(Math.ceil(filteredMovies.length / movieCols));
  const movieWinStartRow = $derived(Math.max(0, movieAnchorRow - 3));
  const movieWinEndRow = $derived(Math.min(movieTotalRows, movieAnchorRow + 7));
  const visibleMovies = $derived.by(() => {
    const startIdx = movieWinStartRow * movieCols;
    const endIdx = Math.min(filteredMovies.length, movieWinEndRow * movieCols);
    return filteredMovies.slice(startIdx, endIdx).map((m, offset) => ({ item: m, idx: startIdx + offset }));
  });
  const movieTopSpacerPx = $derived(movieWinStartRow * MOVIE_EST_ROW_PX);
  const movieBottomSpacerPx = $derived(Math.max(0, movieTotalRows - movieWinEndRow) * MOVIE_EST_ROW_PX);

  let pollTimer: number | null = null;
  let sseSource: EventSource | null = null;
  let lastOriginTile: HTMLElement | null = null;

  function clearTileExpandOrigin() {
    if (lastOriginTile) {
      lastOriginTile.style.removeProperty('transform-origin');
      lastOriginTile = null;
    }
  }

  // Symmetrical center-center transform-origin so every tile (including far-left and far-right)
  // expands equally up/down and left/right into our generous edge padding without clipping.
  function updateTileExpandOrigin(target: HTMLElement | null) {
    if (lastOriginTile && lastOriginTile !== target) {
      lastOriginTile.style.removeProperty('transform-origin');
      lastOriginTile = null;
    }
    if (!target) return;
    const isTile =
      target.classList.contains('tv-card') ||
      target.classList.contains('tv-app-tile') ||
      target.classList.contains('exp-season-tile') ||
      target.classList.contains('exp-cast-card') ||
      target.classList.contains('exp-similar-card');
    if (!isTile) return;

    target.style.transformOrigin = 'center center';
    lastOriginTile = target;
  }

  function triggerButtonPulse(el: HTMLElement | null) {
    if (!el) return;
    const btn = el.closest<HTMLElement>(
      '.tv-btn, .tv-sub-btn, .tv-chip, .tv-theme-btn, .tv-alpha-btn, .tv-inline-opt, .tv-nav-tab, .tv-section-link, .tv-all-apps-launch, .tv-all-apps-pin, .exp-btn, .exp-eye-btn, .exp-eye-opt, .player-btn, .who-card'
    );
    if (!btn) return;
    btn.classList.remove('tv-btn-pulsing');
    void btn.offsetWidth;
    btn.classList.add('tv-btn-pulsing');
    window.setTimeout(() => btn.classList.remove('tv-btn-pulsing'), 240);
  }

  function syncCandidateWithProgress(cand: PreviewCandidate | null, wpMap: Map<string, WatchProgress>): PreviewCandidate | null {
    if (!cand) return null;
    const libId = cand.library_item_id || cand.watch_progress?.library_item_id || '';
    if (libId && wpMap.has(libId)) {
      const wp = wpMap.get(libId)!;
      return {
        ...cand,
        watch_progress: wp,
        library_item: cand.library_item ? { ...cand.library_item, watch_progress: wp } : cand.library_item
      };
    }
    return cand;
  }

  function applyWatchProgressToState(wp: WatchProgress) {
    if (!wp || !wp.library_item_id) return;
    const id = wp.library_item_id;
    const map = new Map<string, WatchProgress>([[id, wp]]);
    movies = movies.map((m) => (m.id === id ? { ...m, watch_progress: wp } : m));
    popularUnwatched = popularUnwatched.map((m) => (m.id === id ? { ...m, watch_progress: wp } : m));
    shows = shows.map((sh) => {
      let changed = false;
      const nextSeasons = sh.seasons.map((sea) => ({
        ...sea,
        episodes: sea.episodes.map((ep) => {
          if (ep.id === id) {
            changed = true;
            return { ...ep, watch_progress: wp };
          }
          return ep;
        })
      }));
      return changed ? { ...sh, watch_progress: wp, seasons: nextSeasons } : sh;
    });
    if (expandedItem) {
      const nextExp = syncCandidateWithProgress(expandedItem, map);
      if (nextExp && nextExp !== expandedItem) {
        expandedItem = nextExp;
        if (nextExp.tmdb_id > 0) {
          discoverCache.deleteDetails(`${nextExp.media_type}:${nextExp.tmdb_id}`);
        }
      }
    }
    if (focusedItem) {
      const nextFoc = syncCandidateWithProgress(focusedItem, map);
      if (nextFoc && nextFoc !== focusedItem) {
        focusedItem = nextFoc;
      }
    }
    if (typeof window !== 'undefined') {
      window.dispatchEvent(new CustomEvent('mediatv:progress', { detail: wp }));
    }
  }

  async function refreshLiveProgressList() {
    if (!paired) return;
    try {
      const res = await tvFetch<{ progress?: WatchProgress[] }>('/api/watch-progress');
      for (const wp of res.progress || []) {
        applyWatchProgressToState(wp);
      }
    } catch {
      // non-fatal
    }
  }

  function setFocusedImmediate(cand: PreviewCandidate | null) {
    if (previewDebounceTimer !== null) {
      window.clearTimeout(previewDebounceTimer);
      previewDebounceTimer = null;
    }
    if (cand) appRowFocused = false;
    selectedKey = cand?.key || '';
    focusedItem = cand;
  }

  function clearTileSelectionForNav() {
    navBarFocused = true;
    appRowFocused = false;
    setFocusedImmediate(null);
  }

  function switchTabOnNavFocus(tab: TVTab) {
    navBarFocused = true;
    appRowFocused = false;
    setFocusedImmediate(null);
    if (expandedItem) expandedItem = null;
    if (actorFilter) actorFilter = null;
    if (activeTab !== tab) {
      activeTab = tab;
      activeDiscoverSection = null;
      if (tab === 'movies') movieAnchorRow = 0;
      leftScrollEl?.scrollTo({ top: 0 });
      if (tab === 'discover' && discoverSections.length === 0 && discoverItems.length === 0) {
        void loadDiscover();
      }
    }
  }

  function activateTabAndFocusFirst(tab: TVTab) {
    actorFilter = null;
    expandedItem = null;
    if (activeTab !== tab) {
      activeTab = tab;
      activeDiscoverSection = null;
      if (tab === 'movies') movieAnchorRow = 0;
      leftScrollEl?.scrollTo({ top: 0 });
      if (tab === 'discover' && discoverSections.length === 0 && discoverItems.length === 0) {
        void loadDiscover();
      }
    }
    navBarFocused = false;
    appRowFocused = false;
    if (tab === 'search') {
      navBarFocused = false;
      queueMicrotask(() => {
        const inp = document.querySelector<HTMLInputElement>('[data-tv-search-input]');
        inp?.focus();
      });
      return;
    }
    if (tab === 'home') {
      if (hasAppSwitcher) {
        appRowFocused = true;
        setFocusedImmediate(null);
      } else if (continueWatching.length > 0) {
        setFocusedImmediate(fromContinueWatching(continueWatching[0]));
      } else if (homeUnwatchedItems.length > 0) {
        setFocusedImmediate(candidateFromHomeUnwatched(homeUnwatchedItems[0]));
      } else if (popularDiscover.length > 0) {
        setFocusedImmediate(fromDiscover(popularDiscover[0]));
      }
    } else if (tab === 'tv') {
      if (filteredShows.length > 0) setFocusedImmediate(fromShow(filteredShows[0]));
    } else if (tab === 'movies') {
      if (filteredMovies.length > 0) setFocusedImmediate(fromMovie(filteredMovies[0]));
    } else if (tab === 'discover') {
      const firstDisc =
        activeDiscoverSection?.popularItems?.[0] ||
        discoverSections.find((s) => s.items.length > 0)?.items[0] ||
        discoverItems[0];
      if (firstDisc) setFocusedImmediate(fromDiscover(firstDisc));
    } else if (tab === 'for_you') {
      if (householdViewers.length > 0) {
        whoPrompt = { kind: 'for_you' };
        return;
      }
    }
    queueMicrotask(() => {
      const firstTile =
        leftScrollEl?.querySelector<HTMLElement>('.tv-home-strip [data-tv-focusable]') ||
        leftScrollEl?.querySelector<HTMLElement>('.cinema-grid [data-tv-focusable]') ||
        leftScrollEl?.querySelector<HTMLElement>('[data-tv-focusable]');
      if (firstTile) {
        focusTVElement(firstTile);
      }
    });
  }

  function scheduleFocusedItem(cand: PreviewCandidate) {
    navBarFocused = false;
    appRowFocused = false;
    lastFocusedCand = cand;
    lastFocusedExternal = null;
    selectedKey = cand.key;
    if (previewDebounceTimer !== null) {
      window.clearTimeout(previewDebounceTimer);
    }
    const targetTab = activeTab;
    // 180ms dwell debounce keeps rapid D-pad scrolling crisp while ensuring stale off-screen items never stick
    previewDebounceTimer = window.setTimeout(() => {
      previewDebounceTimer = null;
      if (navBarFocused || activeTab !== targetTab || selectedKey !== cand.key) return;
      const act = document.activeElement as HTMLElement | null;
      if (act && (act.hasAttribute('data-tv-topbar') || act.hasAttribute('data-tv-subbar'))) return;
      focusedItem = cand;
    }, 180);
  }

  function clearSelectHoldTimer() {
    if (selectHoldTimer !== null) {
      window.clearTimeout(selectHoldTimer);
      selectHoldTimer = null;
    }
  }

  function closeQuickMenu() {
    const ret = quickMenu?.returnEl || null;
    quickMenu = null;
    queueMicrotask(() => {
      if (ret && document.contains(ret)) {
        ret.focus({ preventScroll: true });
      }
    });
  }

  async function quickHideCandidate(cand: PreviewCandidate) {
    closeQuickMenu();
    if (!cand.tmdb_id) return;
    try {
      await tvFetch('/api/discover/hidden', {
        method: 'POST',
        body: JSON.stringify({
          media_type: cand.media_type === 'tv' ? 'tv' : 'movie',
          tmdb_id: cand.tmdb_id,
          title: cand.title,
          poster_url: cand.poster_url || ''
        })
      });
      const mt = cand.media_type === 'tv' ? 'tv' : 'movie';
      const matchesHidden = (x: { media_type?: string; tmdb_id?: number }) =>
        (x.media_type === 'tv' ? 'tv' : 'movie') === mt && x.tmdb_id === cand.tmdb_id;
      discoverItems = discoverItems.filter((x) => !matchesHidden(x));
      popularDiscover = popularDiscover.filter((x) => !matchesHidden(x));
      discoverSections = discoverSections.map((sec) => ({
        ...sec,
        items: sec.items.filter((x) => !matchesHidden(x))
      }));
      if (forYouFeed) {
        forYouFeed = {
          ...forYouFeed,
          sections: (forYouFeed.sections || []).map((sec) => ({
            ...sec,
            items: sec.items.filter((x) => !matchesHidden(x))
          }))
        };
      }
      if (focusedItem?.key === cand.key) setFocusedImmediate(null);
    } catch {
      // ignore
    }
  }

  async function quickSaveForLater(cand: PreviewCandidate) {
    closeQuickMenu();
    if (!cand.tmdb_id) return;
    try {
      await tvFetch('/api/watchlist', {
        method: 'POST',
        body: JSON.stringify({
          media_type: cand.media_type === 'tv' ? 'tv' : 'movie',
          tmdb_id: cand.tmdb_id,
          title: cand.title,
          poster_url: cand.poster_url || '',
          year: cand.year || 0
        })
      });
      void loadHomeAndLibrary();
    } catch {
      // ignore
    }
  }

  async function quickRemoveExternalWatch(ext: ExternalWatchProgress) {
    closeQuickMenu();
    try {
      await tvFetch(`/api/continue-watching/external/${encodeURIComponent(ext.id)}`, {
        method: 'DELETE'
      });
      externalContinueWatching = externalContinueWatching.filter((x) => x.id !== ext.id);
    } catch {
      // ignore
    }
  }

  function loadInstalledTVApps() {
    const bridge = getTVBridge();
    hasDeviceSettings =
      typeof bridge?.openDeviceSettings === 'function' || typeof bridge?.openAndroidSettings === 'function';
    if (typeof bridge?.listInstalledApps !== 'function') {
      hasAppSwitcher = false;
      installedApps = [];
      return;
    }
    hasAppSwitcher = true;
    try {
      const rawJson = bridge.listInstalledApps();
      const parsed = JSON.parse(rawJson) as InstalledTVApp[];
      const list = Array.isArray(parsed) ? parsed.filter((a) => a && a.packageName) : [];
      installedApps = list;
      const validSet = new Set(list.map((a) => a.packageName));
      let savedRaw: string | null = null;
      try {
        savedRaw = localStorage.getItem(TV_PINNED_APPS_KEY);
      } catch {
        savedRaw = null;
      }
      if (savedRaw !== null) {
        try {
          const saved = JSON.parse(savedRaw);
          if (Array.isArray(saved)) {
            pinnedAppPkgs = saved.filter((p): p is string => typeof p === 'string' && validSet.has(p));
            return;
          }
        } catch {
          // fall through to defaults
        }
      }
      const preferred = list.filter((a) => a.preferred).map((a) => a.packageName);
      pinnedAppPkgs = preferred.length > 0 ? preferred.slice(0, 12) : list.slice(0, 8).map((a) => a.packageName);
    } catch {
      installedApps = [];
    }
  }

  function isAppPinned(pkg: string): boolean {
    return pinnedAppPkgs.includes(pkg);
  }

  function togglePinApp(pkg: string) {
    if (pinnedAppPkgs.includes(pkg)) {
      pinnedAppPkgs = pinnedAppPkgs.filter((p) => p !== pkg);
    } else {
      pinnedAppPkgs = [...pinnedAppPkgs, pkg];
    }
    try {
      localStorage.setItem(TV_PINNED_APPS_KEY, JSON.stringify(pinnedAppPkgs));
    } catch {
      // ignore storage errors
    }
  }

  function launchTVApp(pkg: string) {
    getTVBridge()?.launchApp?.(pkg);
  }

  function openDeviceSettings(section = 'main') {
    const bridge = getTVBridge();
    if (typeof bridge?.openDeviceSettings === 'function') {
      bridge.openDeviceSettings(section);
      return;
    }
    bridge?.openAndroidSettings?.();
  }

  function openAndroidSystemSettings() {
    openDeviceSettings('main');
  }

  function openAllAppsModal() {
    loadInstalledTVApps();
    allAppsOpen = true;
    queueMicrotask(() => {
      const first = document.querySelector<HTMLElement>('.tv-all-apps-modal [data-tv-focusable]');
      first?.focus({ preventScroll: true });
    });
  }

  function closeAllAppsModal() {
    allAppsOpen = false;
    queueMicrotask(() => {
      const btn =
        document.querySelector<HTMLElement>('[data-tv-all-apps-tile]') ||
        leftScrollEl?.querySelector<HTMLElement>('.tv-apps-strip [data-tv-focusable]') ||
        getActiveTopNavEl();
      if (btn) focusTVElement(btn);
    });
  }

  function candidateFromHomeUnwatched(it: CinemaLibraryItem): PreviewCandidate {
    if (it.media_type === 'tv') {
      const titleLow = (it.title || '').trim().toLowerCase();
      const matchedShow = shows.find(
        (sh) => (it.tmdb_id > 0 && sh.tmdb_id === it.tmdb_id) || sh.title.trim().toLowerCase() === titleLow
      );
      if (matchedShow) {
        const cand = fromShow(matchedShow);
        if (!cand.watch_progress && it.watch_progress) {
          cand.watch_progress = it.watch_progress;
        }
        return cand;
      }
    }
    return fromMovie(it);
  }

  function itemProgressPct(it: CinemaLibraryItem): number {
    const wp = it.watch_progress;
    if (!wp || wp.completed || wp.position_sec < 30) return 0;
    const dur = wp.duration_sec > 0 ? wp.duration_sec : it.duration_sec;
    if (!dur || dur <= 0) return 0;
    return Math.min(100, Math.max(5, Math.round((wp.position_sec / dur) * 100)));
  }

  function selectTheme(id: string) {
    themeId = id;
    try {
      localStorage.setItem(TV_THEME_STORAGE_KEY, id);
    } catch {
      // ignore storage errors
    }
    void mediaStore.saveUIPrefs({ theme_id: id }, tvToken, 'tv');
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
      viewer_statuses: m.viewer_statuses || [],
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
      viewer_statuses: sh.viewer_statuses || [],
      season_count: sh.seasons.length,
      episode_count: sh.episode_count,
      show_group: sh
    };
  }

  function fromContinueWatching(cw: ContinueWatchingItem): PreviewCandidate {
    const m = cw.item;
    return {
      key: `cw:${m.id}`,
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
      watch_progress: cw.progress,
      viewer_statuses: m.viewer_statuses || [],
      library_item: m
    };
  }

  function fromWatchlistItem(w: WatchlistItem): PreviewCandidate {
    return {
      key: `wl:${w.media_type}:${w.tmdb_id}`,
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

  async function loadHouseholdViewers() {
    try {
      const res = await tvFetch<{ viewers: HouseholdViewer[] }>('/api/viewers');
      householdViewers = res.viewers || [];
    } catch {
      householdViewers = [];
    }
  }

  function recordTVWatchEvent(
    viewer: HouseholdViewer,
    source: 'local' | 'streaming_app',
    itemId: string,
    cand: PreviewCandidate | null,
    titleFallback = ''
  ) {
    const now = new Date();
    void tvFetch('/api/viewers/watch-event', {
      method: 'POST',
      body: JSON.stringify({
        viewer_id: viewer.id,
        tmdb_id: cand?.tmdb_id || 0,
        media_type: cand?.media_type === 'tv' ? 'tv' : 'movie',
        library_item_id: itemId,
        title: cand?.title || titleFallback || 'Video',
        genres: cand?.genres || [],
        source,
        day_of_week: now.getDay(),
        hour_of_day: now.getHours()
      })
    }).catch(() => {});
  }

  async function loadForYouForViewer(viewer: HouseholdViewer, refresh = false, focusFirstTile = false) {
    forYouViewer = viewer;
    forYouLoading = true;
    setFocusedImmediate(null);
    leftScrollEl?.scrollTo({ top: 0 });
    try {
      const tzOffset = new Date().getTimezoneOffset();
      const qs = new URLSearchParams({
        viewer_id: viewer.id,
        tz_offset: String(tzOffset)
      });
      if (refresh) qs.set('refresh', '1');
      const res = await tvFetch<ForYouResponse>(`/api/for-you?${qs.toString()}`);
      forYouFeed = res;
      if (focusFirstTile) {
        queueMicrotask(() => {
          const tile = leftScrollEl?.querySelector<HTMLElement>('.cinema-grid .tv-card');
          if (tile) {
            navBarFocused = false;
            focusTVElement(tile);
          }
        });
      }
    } catch {
      // keep previous feed if transient error
    } finally {
      forYouLoading = false;
    }
  }

  function requestPlayWithViewerPrompt(itemId: string, fromZero = false, cand: PreviewCandidate | null = null) {
    const resolvedCand = cand || expandedItem || focusedItem;
    if (householdViewers.length > 0) {
      smartPlayReq = {
        itemId,
        title: resolvedCand?.title || '',
        statuses: resolvedCand?.viewer_statuses || [],
        cand: resolvedCand
      };
      return;
    }
    playingViewerId = '';
    playResumeSec = null;
    playStartFromZero = fromZero;
    playingItemId = itemId;
  }

  function handleSmartPlaySelected(choice: { viewer: HouseholdViewer | null; resumeSec: number; startFromZero: boolean }) {
    const req = smartPlayReq;
    smartPlayReq = null;
    if (!req) return;
    if (choice.viewer) {
      recordTVWatchEvent(choice.viewer, 'local', req.itemId, req.cand, req.title);
    }
    playingViewerId = choice.viewer?.id || '';
    playResumeSec = choice.startFromZero ? 0 : choice.resumeSec > 0 ? choice.resumeSec : null;
    playStartFromZero = choice.startFromZero;
    playingItemId = req.itemId;
  }

  function requestStreamWithViewerPrompt(target: StreamingLaunchTarget) {
    if (householdViewers.length > 0) {
      whoPrompt = { kind: 'stream', target, cand: expandedItem || focusedItem };
      return;
    }
    launchStreamingDeepLink(target);
  }

  function handleWhoViewerSelected(viewer: HouseholdViewer) {
    const req = whoPrompt;
    whoPrompt = null;
    if (!req) return;
    if (req.kind === 'for_you') {
      void loadForYouForViewer(viewer, false, true);
      return;
    }
    if (req.kind === 'play') {
      recordTVWatchEvent(viewer, 'local', req.itemId, req.cand);
      playStartFromZero = req.fromZero;
      playingItemId = req.itemId;
      return;
    }
    if (req.kind === 'stream') {
      recordTVWatchEvent(viewer, 'streaming_app', '', req.cand, req.target.title);
      launchStreamingDeepLink(req.target);
    }
  }

  function launchStreamingDeepLink(target: StreamingLaunchTarget) {
    const bridge = getTVBridge();
    if (bridge?.launchDeepLink) {
      bridge.launchDeepLink(target.packageName, target.androidTVUrl, target.webUrl, target.title);
    } else if (bridge?.launchApp) {
      bridge.launchApp(target.packageName);
    } else if (target.webUrl && typeof window !== 'undefined') {
      window.open(target.webUrl, '_blank', 'noopener');
    }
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
      library_item_id: d.library_item_id || '',
      release_date: d.release_date
    };
  }

  function scrollContainerToCenter(container: HTMLElement, target: HTMLElement, _rapid = false) {
    const cRect = container.getBoundingClientRect();
    const tRect = target.getBoundingClientRect();
    const startTop = container.scrollTop;
    const targetCenter = startTop + (tRect.top - cRect.top) + tRect.height / 2;
    const maxScroll = Math.max(0, container.scrollHeight - container.clientHeight);
    const desiredTop = Math.max(0, Math.min(maxScroll, targetCenter - container.clientHeight * 0.46));
    if (Math.abs(desiredTop - startTop) < 6) return;
    // Direct 1-frame scrollTop jump avoids 15+ consecutive 100ms WebView smooth-scroll repaints on Chromecast Mali-G31
    container.scrollTop = desiredTop;
  }

  function scrollExpandedToTop() {
    const expScroll = document.querySelector<HTMLElement>('[data-tv-expanded-scroll]');
    if (expScroll) {
      expScroll.scrollTop = 0;
    }
  }

  function scrollHorizStripToCenter(strip: HTMLElement, target: HTMLElement) {
    const sRect = strip.getBoundingClientRect();
    const tRect = target.getBoundingClientRect();
    const targetCenter = strip.scrollLeft + (tRect.left - sRect.left) + tRect.width / 2;
    const maxScroll = Math.max(0, strip.scrollWidth - strip.clientWidth);
    const desiredLeft = Math.max(0, Math.min(maxScroll, targetCenter - strip.clientWidth / 2));
    strip.scrollLeft = desiredLeft;
  }

  function openTileDetails(cand: PreviewCandidate, ev?: MouseEvent) {
    if (Date.now() < suppressSelectClickUntil) {
      ev?.preventDefault();
      ev?.stopPropagation();
      return;
    }
    navBarFocused = false;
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
    delayDropdownOpen = false;
    regionDropdownOpen = false;
    langDropdownOpen = false;
    settingsOpen = true;
    queueMicrotask(() => {
      const first = document.querySelector<HTMLElement>('.tv-settings-drawer [data-tv-focusable]');
      first?.focus();
    });
  }

  function closeSettingsDrawer() {
    delayDropdownOpen = false;
    regionDropdownOpen = false;
    langDropdownOpen = false;
    settingsOpen = false;
    queueMicrotask(() => {
      const gear = document.querySelector<HTMLElement>('[data-tv-gear]');
      gear?.focus();
    });
  }

  function openDelayDropdown() {
    regionDropdownOpen = false;
    langDropdownOpen = false;
    delayDropdownOpen = !delayDropdownOpen;
    if (delayDropdownOpen) {
      queueMicrotask(() => {
        const active =
          document.querySelector<HTMLElement>('.tv-inline-dropdown [data-tv-focusable].active') ||
          document.querySelector<HTMLElement>('.tv-inline-dropdown [data-tv-focusable]');
        active?.focus();
      });
    }
  }

  function closeDelayDropdown() {
    delayDropdownOpen = false;
    queueMicrotask(() => {
      const btn = document.querySelector<HTMLElement>('[data-tv-delay-dropdown]');
      btn?.focus();
    });
  }

  function toggleRegionDropdown() {
    delayDropdownOpen = false;
    langDropdownOpen = false;
    regionDropdownOpen = !regionDropdownOpen;
    if (regionDropdownOpen) {
      queueMicrotask(() => {
        const active =
          document.querySelector<HTMLElement>('.tv-inline-dropdown [data-tv-focusable].active') ||
          document.querySelector<HTMLElement>('.tv-inline-dropdown [data-tv-focusable]');
        active?.focus();
      });
    }
  }

  function closeRegionDropdown() {
    regionDropdownOpen = false;
    queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-region-dropdown]')?.focus());
  }

  function toggleLangDropdown() {
    delayDropdownOpen = false;
    regionDropdownOpen = false;
    langDropdownOpen = !langDropdownOpen;
    if (langDropdownOpen) {
      queueMicrotask(() => {
        const active =
          document.querySelector<HTMLElement>('.tv-inline-dropdown [data-tv-focusable].active') ||
          document.querySelector<HTMLElement>('.tv-inline-dropdown [data-tv-focusable]');
        active?.focus();
      });
    }
  }

  function closeLangDropdown() {
    langDropdownOpen = false;
    queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lang-dropdown]')?.focus());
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

  async function reloadTVApp() {
    settingsOpen = false;
    try {
      if ('caches' in window) {
        const keys = await caches.keys();
        await Promise.all(keys.map((k) => caches.delete(k)));
      }
      if ('serviceWorker' in navigator) {
        const regs = await navigator.serviceWorker.getRegistrations();
        await Promise.all(regs.map((r) => r.update().catch(() => {})));
      }
    } catch {
      // ignore cache clear errors
    }
    window.location.replace(`/tv?r=${Date.now()}`);
  }

  function detectInstalledAPKVersion() {
    const bridge = getTVBridge();
    const uaMatch = typeof navigator !== 'undefined' ? navigator.userAgent.match(/MediaTVHybrid\/([0-9.]+)/) : null;
    isNativeAPK = Boolean(bridge?.checkForUpdate || bridge?.downloadAndInstallUpdate || uaMatch);
    const nativeCode = typeof bridge?.getAppVersionCode === 'function' ? Number(bridge.getAppVersionCode() || 0) : 0;
    const nativeName = typeof bridge?.getAppVersionName === 'function' ? String(bridge.getAppVersionName() || '').trim() : '';
    installedAppVersion = nativeName || (uaMatch ? uaMatch[1] : '');
    if (nativeCode > 0) {
      installedAppCode = nativeCode;
    } else if (installedAppVersion) {
      const parts = installedAppVersion.split('.');
      const last = Number(parts[parts.length - 1] || 0);
      if (Number.isFinite(last) && last > 0) installedAppCode = last;
    }
  }

  async function runSilentUpdateCheck(force = false) {
    detectInstalledAPKVersion();
    if (!isNativeAPK || !paired) return;
    try {
      const url = force ? '/api/tv-app/latest?force=1' : '/api/tv-app/latest';
      const res = await fetch(url, { headers: tvHeaders() });
      if (!res.ok) return;
      const meta = (await res.json()) as {
        version_code?: number;
        version_name?: string;
        apk_url?: string;
      };
      const remoteCode = Number(meta.version_code || 0);
      const remoteName = String(meta.version_name || '').trim().replace(/^v/i, '');
      const apkUrl = String(meta.apk_url || '/api/tv/app/latest.apk').trim();
      const isNewer =
        (remoteCode > 0 && installedAppCode > 0 && remoteCode > installedAppCode) ||
        (remoteName !== '' && installedAppVersion !== '' && remoteName !== installedAppVersion && remoteCode >= installedAppCode);
      if (isNewer && remoteName) {
        updateAvailable = true;
        latestAppVersion = remoteName;
        latestApkUrl = apkUrl;
      } else if (force) {
        updateAvailable = false;
      }
    } catch {
      // silent background check
    }
  }

  async function handleTopSettingsUpdateClick() {
    const bridge = getTVBridge();
    if (updateAvailable && latestAppVersion) {
      updateCheckMsg = `Downloading v${latestAppVersion}…`;
      if (typeof bridge?.downloadAndInstallUpdate === 'function') {
        bridge.downloadAndInstallUpdate(latestApkUrl || '/api/tv/app/latest.apk');
      } else if (typeof bridge?.checkForUpdate === 'function') {
        bridge.checkForUpdate();
      }
      return;
    }
    checkingUpdate = true;
    updateCheckMsg = '';
    try {
      await runSilentUpdateCheck(true);
      if (!updateAvailable) {
        updateCheckMsg = installedAppVersion ? `Up to date (v${installedAppVersion})` : 'Up to date';
      }
    } finally {
      checkingUpdate = false;
    }
  }

  function openRemoteButtonsPage() {
    settingsOpen = false;
    remoteButtonsOpen = true;
    queueMicrotask(() => {
      document.querySelector<HTMLElement>('.rb-fullscreen-panel [data-tv-focusable]')?.focus({ preventScroll: true });
    });
  }

  function closeRemoteButtonsPage() {
    remoteButtonsOpen = false;
    refreshNativeServiceStatus();
    openSettingsDrawer();
  }

  function applyVoiceSearchTranscript(rawText: string) {
    const cleaned = (rawText || '').trim();
    voiceListening = false;
    if (!cleaned) return;
    searchKeyboardOpen = false;
    searchQuery = cleaned;
    onSearchInput();
    queueMicrotask(() => {
      const inp = document.querySelector<HTMLInputElement>('[data-tv-search-input]');
      inp?.focus({ preventScroll: true });
    });
  }

  function triggerVoiceSearch() {
    const bridge = getTVBridge();
    if (typeof bridge?.startVoiceSearch === 'function') {
      voiceListening = true;
      const ok = bridge.startVoiceSearch();
      if (!ok) voiceListening = false;
      return;
    }
    const w = window as unknown as {
      SpeechRecognition?: new () => {
        lang: string;
        interimResults: boolean;
        maxAlternatives: number;
        onresult: ((ev: { results: ArrayLike<ArrayLike<{ transcript: string }>> }) => void) | null;
        onerror: (() => void) | null;
        onend: (() => void) | null;
        start: () => void;
      };
      webkitSpeechRecognition?: new () => {
        lang: string;
        interimResults: boolean;
        maxAlternatives: number;
        onresult: ((ev: { results: ArrayLike<ArrayLike<{ transcript: string }>> }) => void) | null;
        onerror: (() => void) | null;
        onend: (() => void) | null;
        start: () => void;
      };
    };
    const SR = w.SpeechRecognition || w.webkitSpeechRecognition;
    if (!SR) return;
    try {
      const rec = new SR();
      rec.lang = 'en-US';
      rec.interimResults = false;
      rec.maxAlternatives = 1;
      voiceListening = true;
      rec.onresult = (ev) => {
        const text = ev.results?.[0]?.[0]?.transcript || '';
        applyVoiceSearchTranscript(text);
      };
      rec.onerror = () => (voiceListening = false);
      rec.onend = () => (voiceListening = false);
      rec.start();
    } catch {
      voiceListening = false;
    }
  }

  function stopPolling() {
    if (pollTimer !== null) {
      window.clearInterval(pollTimer);
      pollTimer = null;
    }
    if (reconnectTimer !== null) {
      window.clearTimeout(reconnectTimer);
      reconnectTimer = null;
    }
  }

  function notifyNativeBridgePaired(tok: string) {
    if (!tok || typeof window === 'undefined') return;
    const bridge = (window as unknown as { MediaTVBridge?: { onPaired?: (t: string) => void } }).MediaTVBridge;
    bridge?.onPaired?.(tok);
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

  function formatTVPairCode(raw: string): string {
    const clean = (raw || '').toUpperCase().replace(/[^A-Z0-9]/g, '');
    if (clean.length === 6) return `${clean.slice(0, 3)}-${clean.slice(3)}`;
    return clean || '•••-•••';
  }

  function buildPairQR(url: string) {
    try {
      const qr = QRCode.create(url, { errorCorrectionLevel: 'M' });
      const size = qr.modules.size;
      const cells: { x: number; y: number }[] = [];
      for (let y = 0; y < size; y++) {
        for (let x = 0; x < size; x++) {
          if (qr.modules.get(x, y)) cells.push({ x, y });
        }
      }
      pairQrSize = size;
      pairQrCells = cells;
    } catch {
      pairQrSize = 0;
      pairQrCells = [];
    }
  }

  async function pollTVPairing() {
    if (paired || !pairCode || !pairPollSecret) return;
    try {
      const res = await fetch(
        `/api/tv/pair/poll?code=${encodeURIComponent(pairCode)}&secret=${encodeURIComponent(pairPollSecret)}`
      );
      if (!res.ok) return;
      const data = (await res.json()) as {
        status?: string;
        device_token?: string;
      };
      if (data.status === 'approved' && data.device_token) {
        stopPolling();
        tvToken = data.device_token;
        localStorage.setItem(TV_TOKEN_STORAGE_KEY, tvToken);
        notifyNativeBridgePaired(tvToken);
        paired = true;
        pairCode = '';
        pairPollSecret = '';
        pairError = '';
        connectTVStream();
        await loadAllTabs();
      } else if (data.status === 'expired') {
        void startTVPairing();
      }
    } catch {
      // Transient hiccup — keep polling
    }
  }

  async function startTVPairing() {
    stopPolling();
    pairLoading = true;
    pairError = '';
    try {
      const res = await fetch('/api/tv/pair/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ device_name: 'Living Room TV' })
      });
      const data = (await res.json()) as {
        code?: string;
        poll_secret?: string;
        error?: string;
      };
      if (!res.ok || !data.code || !data.poll_secret) {
        pairError = data.error || `HTTP ${res.status}`;
        return;
      }
      pairCode = data.code;
      pairPollSecret = data.poll_secret;
      const origin = pairOrigin || window.location.origin;
      buildPairQR(`${origin}/link?code=${encodeURIComponent(data.code)}`);
      pollTimer = window.setInterval(() => {
        void pollTVPairing();
      }, 2000);
      queueMicrotask(() => {
        document.querySelector<HTMLElement>('.tv-pair-refresh')?.focus({ preventScroll: true });
      });
    } catch {
      pairError = 'Could not reach server. Retrying…';
      reconnectTimer = window.setTimeout(() => {
        if (!paired) void startTVPairing();
      }, 3000);
    } finally {
      pairLoading = false;
    }
  }

  function scheduleAuthReconnect() {
    if (reconnectTimer !== null) window.clearTimeout(reconnectTimer);
    reconnectTimer = window.setTimeout(() => {
      reconnectTimer = null;
      if (!paired) void bootstrapTV();
    }, 2500);
  }

  function unpairTV() {
    settingsOpen = false;
    stopPolling();
    if (sseSource) {
      sseSource.close();
      sseSource = null;
    }
    tvToken = '';
    pairCode = '';
    pairPollSecret = '';
    pairError = '';
    reconnectingAuth = false;
    localStorage.removeItem(TV_TOKEN_STORAGE_KEY);
    paired = false;
    void startTVPairing();
  }

  function hydrateSnapshotFromCache() {
    try {
      const raw = localStorage.getItem(TV_CACHE_STORAGE_KEY);
      if (!raw) return;
      const snap = JSON.parse(raw) as {
        savedAt: number;
        continueWatching?: ContinueWatchingItem[];
        myListItems?: WatchlistItem[];
        popularUnwatched?: CinemaLibraryItem[];
        popularDiscover?: DiscoverItem[];
        topRated?: CinemaLibraryItem[];
        genreRows?: GenreLibraryRow[];
        movies?: CinemaLibraryItem[];
        shows?: TVShowGroup[];
      };
      if (!snap || Date.now() - (snap.savedAt || 0) > 24 * 60 * 60 * 1000) return;
      if (snap.continueWatching) continueWatching = snap.continueWatching;
      if (snap.myListItems) myListItems = snap.myListItems;
      if (snap.popularUnwatched) popularUnwatched = snap.popularUnwatched;
      if (snap.popularDiscover) popularDiscover = snap.popularDiscover;
      if (snap.topRated) topRated = snap.topRated;
      if (snap.genreRows) genreRows = snap.genreRows;
      if (snap.movies) movies = snap.movies;
      if (snap.shows) shows = snap.shows;
      if (!navBarFocused && !appRowFocused && !focusedItem) {
        if (homeUnwatchedItems.length > 0) setFocusedImmediate(candidateFromHomeUnwatched(homeUnwatchedItems[0]));
        else if (popularDiscover.length > 0) setFocusedImmediate(fromDiscover(popularDiscover[0]));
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
          myListItems: myListItems.slice(0, 36),
          popularUnwatched: popularUnwatched.slice(0, 24).map(compactMovie),
          popularDiscover: popularDiscover.slice(0, 24),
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
    const hadData = movies.length > 0 || shows.length > 0 || popularUnwatched.length > 0;
    if (!hadData) loadingContent = true;
    try {
      const [homeRes, libRes] = await Promise.all([
        tvFetch<{
          continue_watching: ContinueWatchingItem[];
          external_continue_watching?: ExternalWatchProgress[];
          popular_unwatched?: CinemaLibraryItem[];
          popular_discover?: DiscoverItem[];
          top_rated?: CinemaLibraryItem[];
          genre_rows?: GenreLibraryRow[];
          watchlist_ready?: WatchlistItem[];
          watchlist_upcoming?: WatchlistItem[];
        }>('/api/tv/home'),
        tvFetch<{ movies: CinemaLibraryItem[]; shows: TVShowGroup[] }>('/api/library')
      ]);
      continueWatching = homeRes.continue_watching || [];
      externalContinueWatching = homeRes.external_continue_watching || [];
      popularUnwatched = homeRes.popular_unwatched || [];
      popularDiscover = homeRes.popular_discover || [];
      topRated = homeRes.top_rated || [];
      genreRows = homeRes.genre_rows || [];
      const seenWL = new Set<string>();
      const combinedList: WatchlistItem[] = [];
      for (const w of [...(homeRes.watchlist_ready || []), ...(homeRes.watchlist_upcoming || [])]) {
        const k = `${w.media_type}:${w.tmdb_id}`;
        if (!seenWL.has(k)) {
          seenWL.add(k);
          combinedList.push(w);
        }
      }
      myListItems = combinedList;
      movies = libRes.movies || [];
      shows = libRes.shows || [];
      // Keep currently expanded/focused candidate watch_progress live (e.g. immediately after exiting PlayerActivity!)
      const wpMap = new Map<string, WatchProgress>();
      for (const cw of continueWatching) {
        if (cw.progress?.library_item_id) wpMap.set(cw.progress.library_item_id, cw.progress);
      }
      for (const m of movies) {
        if (m.watch_progress) wpMap.set(m.id, m.watch_progress);
      }
      for (const sh of shows) {
        for (const sea of sh.seasons) {
          for (const ep of sea.episodes) {
            if (ep.watch_progress) wpMap.set(ep.id, ep.watch_progress);
          }
        }
      }
      if (expandedItem) {
        const nextExp = syncCandidateWithProgress(expandedItem, wpMap);
        if (nextExp) expandedItem = nextExp;
      }
      if (focusedItem) {
        const nextFoc = syncCandidateWithProgress(focusedItem, wpMap);
        if (nextFoc) focusedItem = nextFoc;
      }
      persistSnapshotToCache();
      if (!navBarFocused && !appRowFocused && !focusedItem) {
        if (homeUnwatchedItems.length > 0) setFocusedImmediate(candidateFromHomeUnwatched(homeUnwatchedItems[0]));
        else if (popularDiscover.length > 0) setFocusedImmediate(fromDiscover(popularDiscover[0]));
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

  function buildDiscoverParams(opts: {
    section?: 'trending' | 'popular' | 'recent' | 'upcoming';
    mediaType: 'all' | 'movie' | 'tv';
    release: 'current' | 'future';
    genreId?: number;
    providerId?: number;
    pages?: number;
  }): URLSearchParams {
    const params = new URLSearchParams();
    if (opts.section) params.set('section', opts.section);
    params.set('media_type', opts.mediaType);
    params.set('release', opts.release);
    params.set('region', discoverRegion);
    params.set('orig_lang', discoverOrigLang);
    if (discoverRegion !== 'ALL' && discoverMajorOnly) {
      params.set('origin_country', discoverRegion);
    }
    if (discoverMajorOnly) params.set('major_only', '1');
    params.set('exclude_owned', '1');
    params.set('page', '1');
    if (opts.pages && opts.pages > 1) params.set('pages', String(opts.pages));
    if (opts.providerId && opts.providerId > 0) params.set('provider', String(opts.providerId));
    if (opts.genreId && opts.genreId > 0) params.set('genre', String(opts.genreId));
    return params;
  }

  async function fetchDiscoverQuery(params: URLSearchParams): Promise<DiscoverItem[]> {
    const qs = params.toString();
    const key = `tv2:${qs}`;
    const cached = discoverCache.getResult(key);
    if (cached && !cached.stale) {
      return cached.data.items || [];
    }
    try {
      const res = await tvFetch<DiscoverResult>(`/api/discover?${qs}`);
      discoverCache.setResult(key, res);
      return res.items || [];
    } catch {
      return cached?.data.items || [];
    }
  }

  function buildBaseDiscoverSections(): DiscoverSectionRow[] {
    const rows: DiscoverSectionRow[] = [];
    const mt = discoverKind;
    const rel = discoverRelease;
    if (rel === 'future') {
      if (mt === 'all') {
        rows.push(
          { id: 'up-movies', title: 'Upcoming Movies', section: 'upcoming', mediaType: 'movie', release: 'future', items: [], loading: true, loaded: false },
          { id: 'up-tv', title: 'Upcoming TV Shows', section: 'upcoming', mediaType: 'tv', release: 'future', items: [], loading: true, loaded: false }
        );
      } else {
        rows.push({
          id: `up-${mt}`,
          title: mt === 'tv' ? 'Upcoming TV Shows' : 'Upcoming Movies',
          section: 'upcoming',
          mediaType: mt,
          release: 'future',
          items: [],
          loading: true,
          loaded: false
        });
      }
    } else if (mt === 'all') {
      rows.push(
        { id: 'trending-all', title: 'Trending Now', section: 'trending', mediaType: 'all', release: 'current', items: [], loading: true, loaded: false },
        { id: 'popular-all', title: 'Popular Movies & TV', section: 'popular', mediaType: 'all', release: 'current', items: [], loading: true, loaded: false },
        { id: 'recent-all', title: 'Recently Released', section: 'recent', mediaType: 'all', release: 'current', items: [], loading: true, loaded: false },
        { id: 'upcoming-all', title: 'Coming Soon', section: 'upcoming', mediaType: 'all', release: 'future', items: [], loading: true, loaded: false }
      );
    } else if (mt === 'movie') {
      rows.push(
        { id: 'trending-movie', title: 'Trending Movies', section: 'trending', mediaType: 'movie', release: 'current', items: [], loading: true, loaded: false },
        { id: 'popular-movie', title: 'Popular Movies', section: 'popular', mediaType: 'movie', release: 'current', items: [], loading: true, loaded: false },
        { id: 'recent-movie', title: 'Recently Released Movies', section: 'recent', mediaType: 'movie', release: 'current', items: [], loading: true, loaded: false }
      );
    } else {
      rows.push(
        { id: 'trending-tv', title: 'Trending TV Shows', section: 'trending', mediaType: 'tv', release: 'current', items: [], loading: true, loaded: false },
        { id: 'popular-tv', title: 'Popular TV Shows', section: 'popular', mediaType: 'tv', release: 'current', items: [], loading: true, loaded: false },
        { id: 'recent-tv', title: 'New & Airing TV', section: 'recent', mediaType: 'tv', release: 'current', items: [], loading: true, loaded: false }
      );
    }
    return rows;
  }

  async function hydrateDiscoverSection(sec: DiscoverSectionRow, gen: number) {
    const params = buildDiscoverParams({
      section: sec.section,
      mediaType: sec.mediaType,
      release: sec.release,
      genreId: sec.genreId,
      providerId: discoverProvider,
      pages: 2
    });
    const items = await fetchDiscoverQuery(params);
    if (gen !== discoverGeneration) return;
    discoverSections = discoverSections.map((row) =>
      row.id === sec.id ? { ...row, items: items.slice(0, 18), loading: false, loaded: true } : row
    );
  }

  function appendMoreGenreSections(count = 2) {
    const genres = orderedDiscoverGenres;
    if (genres.length === 0) return;
    const existingIds = new Set(discoverSections.map((s) => s.id));
    const toAdd: DiscoverSectionRow[] = [];
    for (const g of genres) {
      const id = `genre-${discoverKind}-${discoverRelease}-${g.id}`;
      if (existingIds.has(id)) continue;
      toAdd.push({
        id,
        title: g.name,
        section: 'popular',
        genreId: g.id,
        mediaType: discoverKind,
        release: discoverRelease,
        items: [],
        loading: true,
        loaded: false
      });
      if (toAdd.length >= count) break;
    }
    if (toAdd.length === 0) return;
    discoverSections = [...discoverSections, ...toAdd];
    const gen = discoverGeneration;
    for (const sec of toAdd) {
      void hydrateDiscoverSection(sec, gen);
    }
  }

  async function openDiscoverSection(sec: {
    id: string;
    title: string;
    section?: 'trending' | 'popular' | 'recent' | 'upcoming';
    genreId?: number;
    mediaType: 'all' | 'movie' | 'tv';
    release: 'current' | 'future';
  }) {
    expandedItem = null;
    activeDiscoverSection = {
      ...sec,
      loading: true,
      popularItems: [],
      allItems: [],
      letter: ''
    };
    leftScrollEl?.scrollTo({ top: 0 });
    const params = buildDiscoverParams({
      section: sec.section,
      mediaType: sec.mediaType,
      release: sec.release,
      genreId: sec.genreId,
      providerId: discoverProvider,
      pages: 3
    });
    const items = await fetchDiscoverQuery(params);
    if (!activeDiscoverSection || activeDiscoverSection.id !== sec.id) return;
    activeDiscoverSection = {
      ...activeDiscoverSection,
      loading: false,
      popularItems: items.slice(0, 12),
      allItems: items
    };
    if (!navBarFocused && items.length > 0) {
      setFocusedImmediate(fromDiscover(items[0]));
    }
    queueMicrotask(() => {
      const first =
        leftScrollEl?.querySelector<HTMLElement>('.cinema-grid [data-tv-focusable]') ||
        leftScrollEl?.querySelector<HTMLElement>('[data-tv-section-back]');
      if (first) focusTVElement(first);
    });
  }

  function closeDiscoverSection() {
    activeDiscoverSection = null;
    discoverGenre = 0;
    leftScrollEl?.scrollTo({ top: 0 });
    queueMicrotask(() => {
      const first =
        leftScrollEl?.querySelector<HTMLElement>('.cinema-grid [data-tv-focusable]') ||
        getActiveTopNavEl();
      if (first) focusTVElement(first);
    });
  }

  async function loadDiscover() {
    // If a specific genre was chosen from the dropdown, open its full Popular & Trending + A-Z section view directly!
    if (discoverGenre > 0) {
      const gObj = visibleTVGenres.find((g) => g.id === discoverGenre);
      await openDiscoverSection({
        id: `genre-${discoverKind}-${discoverRelease}-${discoverGenre}`,
        title: gObj?.name || 'Genre',
        section: 'popular',
        genreId: discoverGenre,
        mediaType: discoverKind,
        release: discoverRelease
      });
      return;
    }

    activeDiscoverSection = null;
    discoverGeneration += 1;
    const gen = discoverGeneration;

    const base = buildBaseDiscoverSections();
    discoverSections = base;
    for (const sec of base) {
      void hydrateDiscoverSection(sec, gen);
    }
    appendMoreGenreSections(3);
  }

  async function loadAllTabs() {
    hydrateSnapshotFromCache();
    focusTopNav();
    const tvPrefs = await mediaStore.refreshUIPrefs(tvToken, 'tv');
    if (tvPrefs.theme_id && CINEMA_THEMES.some((t) => t.id === tvPrefs.theme_id)) {
      themeId = tvPrefs.theme_id;
    }
    void loadHouseholdViewers();
    await Promise.all([loadHomeAndLibrary(), loadDiscoverMeta()]);
    void loadDiscover();
  }

  function getActiveTopNavEl(): HTMLElement | null {
    return (
      document.querySelector<HTMLElement>('.tv-topbar [data-tv-topbar].active') ||
      document.querySelector<HTMLElement>('.tv-topbar [data-tv-focusable]')
    );
  }

  function focusTopNav() {
    clearTileSelectionForNav();
    queueMicrotask(() => {
      getActiveTopNavEl()?.focus({ preventScroll: true });
    });
  }

  function isFocusableVisible(el: HTMLElement): boolean {
    // Inactive tabs are unmounted by Svelte, so avoiding el.offsetParent eliminates 100+ forced reflows per keypress!
    return !el.hasAttribute('disabled');
  }

  function getFocusableIn(root: Element | Document | null): HTMLElement[] {
    if (!root) return [];
    return Array.from(root.querySelectorAll<HTMLElement>('[data-tv-focusable]')).filter(
      isFocusableVisible
    );
  }

  function focusTVElement(el: HTMLElement | null, rapid = false) {
    if (!el) return;
    if (el.hasAttribute('data-tv-topbar')) {
      clearTileSelectionForNav();
    } else if (el.hasAttribute('data-tv-subbar')) {
      if (previewDebounceTimer !== null) {
        window.clearTimeout(previewDebounceTimer);
        previewDebounceTimer = null;
      }
      if (!lastFocusedTileEl || !document.contains(lastFocusedTileEl)) {
        setFocusedImmediate(null);
      }
    } else {
      navBarFocused = false;
      if (el.classList.contains('tv-card')) {
        lastFocusedTileEl = el;
      }
    }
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
      const modalScroll = el.closest<HTMLElement>(
        '[data-tv-modal-scroll], .tv-settings-drawer, .tv-dropdown-grid, .tv-inline-dropdown'
      );
      if (modalScroll) {
        scrollContainerToCenter(modalScroll, el, rapid);
      }
    }
    const targetStrip = el.closest<HTMLElement>('[data-tv-horiz-strip]');
    if (targetStrip) {
      scrollHorizStripToCenter(targetStrip, el);
    }
  }

  function focusVirtualizedMovieIndex(nextIdx: number, rapid: boolean) {
    if (filteredMovies.length === 0) return;
    const clamped = Math.max(0, Math.min(filteredMovies.length - 1, nextIdx));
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
      leftScrollEl.querySelectorAll<HTMLElement>(
        '.tv-home-strip, .tv-actor-banner, .tv-section-header, .tv-alpha-bar, .tv-filters, .tv-genre-row, .cinema-grid'
      )
    ).filter((zone) => zone.querySelector('[data-tv-focusable]:not([disabled])') !== null);
  }

  function pickClosestVisibleInStrip(items: HTMLElement[], refX: number): HTMLElement | null {
    if (items.length === 0) return null;
    const vw = window.innerWidth || 1280;
    const measured = items.map((el) => {
      const r = el.getBoundingClientRect();
      return { el, x: r.left + r.width / 2, visible: r.right > 0 && r.left < vw };
    });
    const visible = measured.filter((m) => m.visible);
    const pool = visible.length > 0 ? visible : measured;
    pool.sort((a, b) => Math.abs(a.x - refX) - Math.abs(b.x - refX));
    return pool[0]?.el || items[0];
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
        '[data-tv-expanded-top-row], [data-tv-eye-popup], [data-tv-expanded-desc-group], [data-tv-season-grid], .expanded-episodes, [data-tv-horiz-strip]:not([data-tv-season-grid])'
      )
    ).filter((group) => getFocusableIn(group).length > 0);
  }

  function spatialFallbackWithin(
    scope: Element | Document,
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
    clearSelectHoldTimer();
    if (tvDeleteTarget) {
      tvDeleteTarget = null;
      return 'handled';
    }
    if (quickMenu) {
      closeQuickMenu();
      return 'handled';
    }
    if (smartPlayReq) {
      smartPlayReq = null;
      return 'handled';
    }
    if (whoPrompt) {
      whoPrompt = null;
      return 'handled';
    }
    if (allAppsOpen) {
      closeAllAppsModal();
      return 'handled';
    }
    if (libViewerModalOpen) {
      libViewerModalOpen = false;
      queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-viewer-btn]')?.focus());
      return 'handled';
    }
    if (libGenreModalOpen) {
      libGenreModalOpen = false;
      queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-genre-btn]')?.focus());
      return 'handled';
    }
    if (libSortModalOpen) {
      libSortModalOpen = false;
      queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-sort-btn]')?.focus());
      return 'handled';
    }
    if (regionDropdownOpen) {
      closeRegionDropdown();
      return 'handled';
    }
    if (langDropdownOpen) {
      closeLangDropdown();
      return 'handled';
    }
    if (delayDropdownOpen) {
      closeDelayDropdown();
      return 'handled';
    }
    if (moreGenresOpen) {
      closeMoreGenresModal();
      return 'handled';
    }
    if (platformDropdownOpen) {
      closePlatformDropdown();
      return 'handled';
    }
    if (remoteButtonsOpen) {
      if (remoteButtonsRef?.handleBack()) return 'handled';
      closeRemoteButtonsPage();
      return 'handled';
    }
    if (searchKeyboardOpen) {
      searchKeyboardOpen = false;
      queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-search-input]')?.focus({ preventScroll: true }));
      return 'handled';
    }
    if (settingsOpen) {
      closeSettingsDrawer();
      return 'handled';
    }
    if (playingItemId) {
      closeModalAndRestoreFocus();
      return 'handled';
    }
    if (expandedItem) {
      if (previewPaneRef?.handleBack()) {
        return 'handled';
      }
      closeModalAndRestoreFocus();
      return 'handled';
    }
    if (actorFilter) {
      clearActorFilter();
      return 'handled';
    }
    if (activeTab === 'discover' && activeDiscoverSection) {
      closeDiscoverSection();
      return 'handled';
    }
    if (activeTab === 'movies' && activeMovieSection) {
      closeMovieSection();
      return 'handled';
    }
    const active = document.activeElement as HTMLElement | null;
    const isOnTopbar = Boolean(active?.hasAttribute('data-tv-topbar'));
    if (!isOnTopbar) {
      exitPromptVisible = false;
      focusTopNav();
      return 'handled';
    }
    // Always navigate all the way back to Home before ever asking to exit
    if (activeTab !== 'home') {
      exitPromptVisible = false;
      switchTabOnNavFocus('home');
      leftScrollEl?.scrollTo({ top: 0 });
      queueMicrotask(() => getActiveTopNavEl()?.focus({ preventScroll: true }));
      return 'handled';
    }
    // When running as the Android TV system Home Launcher, Back NEVER exits!
    if (getTVBridge()?.isDefaultLauncher?.()) {
      exitPromptVisible = false;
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
    if (playingItemId || whoPrompt || smartPlayReq || searchKeyboardOpen) return;

    const activeEl = document.activeElement as HTMLElement | null;
    if (activeEl && activeEl.hasAttribute('data-tv-search-input')) {
      if (e.key === 'Escape' || e.key === 'Backspace' || e.key === 'ArrowUp') {
        e.preventDefault();
        focusTopNav();
        return;
      }
      if (e.key === 'ArrowRight') {
        e.preventDefault();
        const clearBtn = document.querySelector<HTMLElement>('[data-tv-search-clear]:not([disabled])') ||
          document.querySelector<HTMLElement>('[data-tv-search-voice]');
        clearBtn?.focus({ preventScroll: true });
        return;
      }
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        const first = leftScrollEl?.querySelector<HTMLElement>('.cinema-grid [data-tv-focusable]');
        if (first) {
          navBarFocused = false;
          focusTVElement(first);
        }
        return;
      }
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        searchKeyboardOpen = true;
        return;
      }
      return;
    }

    if (activeEl && activeEl.tagName === 'INPUT') {
      if (e.key === 'Escape') {
        e.preventDefault();
        if (remoteButtonsOpen) remoteButtonsRef?.handleBack();
        else focusTopNav();
      }
      return;
    }

    if (e.key === 'Enter' || e.key === ' ') {
      if (e.repeat) {
        if (quickMenu || Date.now() < suppressSelectClickUntil) {
          e.preventDefault();
        }
        return;
      }
      triggerButtonPulse(activeEl);
      if (
        activeEl &&
        activeEl.classList.contains('tv-card') &&
        !expandedItem &&
        !quickMenu &&
        !tvDeleteTarget &&
        !settingsOpen
      ) {
        const cardEl = activeEl;
        const isExtCard = cardEl.hasAttribute('data-tv-external-card');
        clearSelectHoldTimer();
        selectHoldTimer = window.setTimeout(() => {
          selectHoldTimer = null;
          if (isExtCard && lastFocusedExternal) {
            suppressSelectClickUntil = Date.now() + 450;
            quickMenu = { kind: 'external', ext: lastFocusedExternal, returnEl: cardEl };
            queueMicrotask(() => {
              document.querySelector<HTMLElement>('.tv-context-menu [data-tv-focusable]')?.focus({ preventScroll: true });
            });
          } else if (lastFocusedCand) {
            suppressSelectClickUntil = Date.now() + 450;
            quickMenu = { kind: 'cand', cand: lastFocusedCand, returnEl: cardEl };
            queueMicrotask(() => {
              document.querySelector<HTMLElement>('.tv-context-menu [data-tv-focusable]')?.focus({ preventScroll: true });
            });
          }
        }, 550);
      }
      return;
    }

    clearSelectHoldTimer();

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
      document.querySelector('.rb-submodal') ||
      document.querySelector('.rb-fullscreen-panel') ||
      document.querySelector('.ldd-card') ||
      document.querySelector('.ep-context-menu') ||
      document.querySelector('.tv-context-menu') ||
      document.querySelector('.theater-overlay') ||
      document.querySelector('.tv-inline-dropdown') ||
      document.querySelector('.tv-all-apps-modal') ||
      document.querySelector('.tv-lib-viewer-modal') ||
      document.querySelector('.tv-lib-genre-modal') ||
      document.querySelector('.tv-lib-sort-modal') ||
      document.querySelector('.tv-more-genres-modal') ||
      document.querySelector('.tv-platform-modal') ||
      document.querySelector('.tv-settings-drawer');
    if (modalScope) {
      if (modalScope.classList.contains('tv-inline-dropdown')) {
        const opts = getFocusableIn(modalScope);
        const idx = active ? opts.indexOf(active) : -1;
        if (key === 'ArrowDown' && idx + 1 < opts.length) {
          focusTVElement(opts[idx + 1]);
        } else if (key === 'ArrowUp' && idx > 0) {
          focusTVElement(opts[idx - 1]);
        } else if (key === 'ArrowUp' && idx <= 0) {
          if (delayDropdownOpen) closeDelayDropdown();
          else if (regionDropdownOpen) closeRegionDropdown();
          else if (langDropdownOpen) closeLangDropdown();
        }
        return;
      }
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
      navBarFocused = false;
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
      navBarFocused = false;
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

    // 3b. Horizontal Home Launcher & Curated Poster Strips (.tv-home-strip: Apps -> Popular Unwatched -> Popular on Discover)
    const homeStrip = active?.closest<HTMLElement>('.tv-home-strip');
    if (homeStrip && active) {
      const stripItems = getFocusableIn(homeStrip);
      const idx = stripItems.indexOf(active);
      if (idx < 0) return;

      if (key === 'ArrowRight') {
        if (idx + 1 < stripItems.length) {
          focusTVElement(stripItems[idx + 1], rapid);
        }
        return;
      }
      if (key === 'ArrowLeft') {
        if (idx - 1 >= 0) {
          focusTVElement(stripItems[idx - 1], rapid);
        }
        return;
      }

      const zones = getLeftScrollZones();
      const zIdx = zones.indexOf(homeStrip);
      const aRect = active.getBoundingClientRect();
      const ax = aRect.left + aRect.width / 2;

      if (key === 'ArrowDown') {
        if (zIdx >= 0 && zIdx + 1 < zones.length) {
          const nextZone = zones[zIdx + 1];
          const nextItems = getFocusableIn(nextZone);
          const target = nextZone.classList.contains('tv-home-strip')
            ? pickClosestVisibleInStrip(nextItems, ax)
            : nextItems[0] || null;
          focusTVElement(target, rapid);
        }
        return;
      }
      if (key === 'ArrowUp') {
        if (zIdx > 0) {
          const prevZone = zones[zIdx - 1];
          const prevItems = getFocusableIn(prevZone);
          const target = prevZone.classList.contains('tv-home-strip')
            ? pickClosestVisibleInStrip(prevItems, ax)
            : pickClosestInVisualBand(prevItems, ax, true);
          focusTVElement(target, rapid);
        } else {
          const toastFirst = getFocusableIn(document.querySelector('.tv-toast'))[0];
          focusTVElement(toastFirst || getActiveTopNavEl(), rapid);
        }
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
            if (idx + 1 < filteredMovies.length) focusVirtualizedMovieIndex(idx + 1, rapid);
            return;
          }
          if (key === 'ArrowLeft') {
            if (idx - 1 >= 0) focusVirtualizedMovieIndex(idx - 1, rapid);
            return;
          }
          if (key === 'ArrowDown') {
            const curRow = Math.floor(idx / movieCols);
            const lastRow = Math.floor((filteredMovies.length - 1) / movieCols);
            if (idx + movieCols < filteredMovies.length) focusVirtualizedMovieIndex(idx + movieCols, rapid);
            else if (curRow < lastRow && idx < filteredMovies.length - 1) focusVirtualizedMovieIndex(filteredMovies.length - 1, rapid);
            return;
          }
          if (key === 'ArrowUp') {
            if (idx - movieCols >= 0) {
              focusVirtualizedMovieIndex(idx - movieCols, rapid);
            } else {
              const toastFirst = getFocusableIn(document.querySelector('.tv-toast'))[0];
              const subbarFirst = getFocusableIn(document.querySelector('.tv-subbar'))[0];
              focusTVElement(toastFirst || subbarFirst || getActiveTopNavEl(), rapid);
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

    // 5. Horizontal Chip / Filter / Genre / Section Header / A-Z Bar Rows
    const horizRow = active?.closest<HTMLElement>(
      '.tv-actor-banner, .tv-section-header, .tv-alpha-bar, .tv-filters, .tv-genre-row, [data-tv-row]'
    );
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

  function handleTVKeyup(e: KeyboardEvent) {
    if (e.key === 'Enter' || e.key === ' ') {
      clearSelectHoldTimer();
      if (Date.now() < suppressSelectClickUntil) {
        e.preventDefault();
      }
    }
  }

  async function bootstrapTV() {
    pairOrigin = window.location.origin;
    loadInstalledTVApps();
    try {
      const savedTheme = localStorage.getItem(TV_THEME_STORAGE_KEY);
      if (savedTheme && CINEMA_THEMES.some((t) => t.id === savedTheme)) {
        themeId = savedTheme;
      }
      const savedDisc = localStorage.getItem(TV_DISCOVER_PREFS_KEY);
      if (savedDisc) {
        const parsed = JSON.parse(savedDisc) as { region?: string; orig_lang?: string; major_only?: boolean };
        if (parsed.region) discoverRegion = parsed.region;
        if (parsed.orig_lang) discoverOrigLang = parsed.orig_lang;
        if (typeof parsed.major_only === 'boolean') discoverMajorOnly = parsed.major_only;
      }
    } catch {
      // ignore
    }
    let saved = localStorage.getItem(TV_TOKEN_STORAGE_KEY) || '';
    if (!saved) {
      const provisioned = getTVBridge()?.getProvisionedToken?.() || '';
      if (provisioned) {
        saved = provisioned;
        localStorage.setItem(TV_TOKEN_STORAGE_KEY, provisioned);
      }
    }
    tvToken = saved;

    if (saved) {
      try {
        const res = await fetch('/api/tv/me', { headers: tvHeaders() });
        if (res.ok) {
          paired = true;
          checkingAuth = false;
          reconnectingAuth = false;
          if (tvToken) notifyNativeBridgePaired(tvToken);
          connectTVStream();
          await loadAllTabs();
          return;
        }
        // NEVER wipe a saved TV token on transient 5xx server restarts — keep retrying!
        if (res.status !== 401 && res.status !== 403) {
          checkingAuth = false;
          reconnectingAuth = true;
          scheduleAuthReconnect();
          return;
        }
      } catch {
        checkingAuth = false;
        reconnectingAuth = true;
        scheduleAuthReconnect();
        return;
      }
      // Explicit 401/403: token was revoked or invalid
      localStorage.removeItem(TV_TOKEN_STORAGE_KEY);
      tvToken = '';
    } else {
      try {
        const res = await fetch('/api/tv/me', { headers: tvHeaders() });
        if (res.ok) {
          paired = true;
          checkingAuth = false;
          reconnectingAuth = false;
          connectTVStream();
          await loadAllTabs();
          return;
        }
      } catch {
        // fall through to pairing
      }
    }

    reconnectingAuth = false;
    checkingAuth = false;
    void startTVPairing();
  }

  function refreshNativeServiceStatus() {
    detectInstalledAPKVersion();
    const bridge = getTVBridge();
    watchTrackerEnabled = Boolean(bridge?.isWatchTrackerEnabled?.());
    remoteRemapperEnabled = Boolean(bridge?.isRemoteServiceEnabled?.() ?? bridge?.isRemoteRemapperEnabled?.());
    try {
      const raw = bridge?.getRemoteButtonMappings?.() || '[]';
      const parsed = JSON.parse(raw) as RemoteButtonMapping[];
      remoteMappings = Array.isArray(parsed) ? parsed : [];
    } catch {
      remoteMappings = [];
    }
  }

  async function syncRemoteMappingsFromServer() {
    if (!paired) return;
    try {
      const res = await fetch('/api/tv/remote-buttons', { headers: tvHeaders() });
      if (!res.ok) return;
      const data = (await res.json()) as { mappings?: RemoteButtonEntry[] };
      if (Array.isArray(data?.mappings) && data.mappings.length > 0) {
        remoteMappings = data.mappings;
        const activeOnly = data.mappings.filter((m) => m.action && m.action.trim() !== '');
        getTVBridge()?.setButtonMappings?.(JSON.stringify(activeOnly));
      }
    } catch {
      // non-fatal background sync
    }
  }

  function handleRemoteAction(action: string) {
    const clean = (action || '').trim();
    if (!clean) return;
    allAppsOpen = false;
    settingsOpen = false;
    moreGenresOpen = false;
    platformDropdownOpen = false;
    libGenreModalOpen = false;
    libSortModalOpen = false;
    expandedItem = null;
    actorFilter = null;
    playingItemId = null;

    if (clean.startsWith('discover:')) {
      const pid = Number(clean.slice('discover:'.length)) || 0;
      activeTab = 'discover';
      activeDiscoverSection = null;
      discoverKind = 'all';
      discoverRelease = 'current';
      discoverGenre = 0;
      discoverProvider = pid;
      navBarFocused = false;
      appRowFocused = false;
      void loadDiscover().then(() => {
        queueMicrotask(() => {
          const first = leftScrollEl?.querySelector<HTMLElement>('.cinema-grid [data-tv-focusable]');
          if (first) focusTVElement(first);
        });
      });
      return;
    }

    if (clean.startsWith('tab:')) {
      const t = clean.slice('tab:'.length) as TVTab;
      if (t === 'home' || t === 'tv' || t === 'movies' || t === 'discover' || t === 'for_you' || t === 'search') {
        if (t === 'discover') {
          discoverProvider = 0;
        }
        activateTabAndFocusFirst(t);
      }
    }
  }

  function resumeExternalContinueWatching(ext: ExternalWatchProgress) {
    const bridge = getTVBridge();
    if (bridge?.launchDeepLink) {
      bridge.launchDeepLink(ext.package_name, ext.deep_link_url || '', ext.web_url || '', ext.title);
      return;
    }
    if (bridge?.launchApp && ext.package_name) {
      bridge.launchApp(ext.package_name);
      return;
    }
    if (ext.web_url) {
      window.open(ext.web_url, '_blank', 'noopener,noreferrer');
    }
  }

  $effect(() => {
    const ready = Boolean(
      activeTab === 'search' &&
        !settingsOpen &&
        !remoteButtonsOpen &&
        !expandedItem &&
        !playingItemId &&
        !whoPrompt &&
        !smartPlayReq
    );
    getTVBridge()?.setSearchVoiceReady?.(ready);
    if (activeTab !== 'search' && searchKeyboardOpen) {
      searchKeyboardOpen = false;
    }
  });

  $effect(() => {
    if (paired) {
      void runSilentUpdateCheck(false);
      void syncRemoteMappingsFromServer();
    }
  });

  $effect(() => {
    const win = window as unknown as {
      MediaTVHandleBack?: () => 'handled' | 'exit';
      MediaTVOnHomePressed?: () => void;
      MediaTVOnPlayerClosed?: (payload?: Partial<WatchProgress>) => void;
      MediaTVHandleRemoteAction?: (action: string) => void;
      MediaTVOnVoiceResult?: (transcript: string) => void;
    };
    win.MediaTVHandleBack = handleSmartTVBack;
    win.MediaTVHandleRemoteAction = handleRemoteAction;
    win.MediaTVOnVoiceResult = (transcript: string) => {
      applyVoiceSearchTranscript(transcript);
    };
    const onPreloadError = () => {
      window.location.reload();
    };
    window.addEventListener('vite:preloadError', onPreloadError);
    refreshNativeServiceStatus();
    const updatePollInterval = window.setInterval(() => {
      if (paired && !document.hidden) {
        void runSilentUpdateCheck(false);
      }
    }, 30 * 60 * 1000);
    win.MediaTVOnPlayerClosed = (payload?: Partial<WatchProgress>) => {
      if (payload?.library_item_id) {
        const wp: WatchProgress = {
          user_id: payload.user_id ?? '',
          library_item_id: payload.library_item_id,
          position_sec: payload.position_sec ?? 0,
          duration_sec: payload.duration_sec ?? 0,
          completed: Boolean(payload.completed),
          audio_track: payload.audio_track ?? 0,
          subtitle_track: payload.subtitle_track ?? -1,
          updated_at: new Date().toISOString()
        };
        applyWatchProgressToState(wp);
        window.dispatchEvent(new CustomEvent('mediatv:playerclosed', { detail: wp }));
      } else {
        window.dispatchEvent(new CustomEvent('mediatv:playerclosed'));
      }
      window.setTimeout(() => {
        void loadHomeAndLibrary();
      }, 350);
    };
    win.MediaTVOnHomePressed = () => {
      allAppsOpen = false;
      settingsOpen = false;
      moreGenresOpen = false;
      platformDropdownOpen = false;
      libGenreModalOpen = false;
      libSortModalOpen = false;
      expandedItem = null;
      actorFilter = null;
      playingItemId = null;
      loadInstalledTVApps();
      switchTabOnNavFocus('home');
      leftScrollEl?.scrollTo({ top: 0 });
      queueMicrotask(() => getActiveTopNavEl()?.focus({ preventScroll: true }));
    };
    const onVisRefresh = () => {
      if (!document.hidden && paired) {
        refreshNativeServiceStatus();
        void runSilentUpdateCheck(false);
        void syncRemoteMappingsFromServer();
        void refreshLiveProgressList();
        void loadHomeAndLibrary();
      }
    };
    const onWinFocus = () => {
      if (paired) {
        refreshNativeServiceStatus();
        void refreshLiveProgressList();
      }
    };
    const onHiddenChanged = (ev: Event) => {
      const d = (ev as CustomEvent<{ media_type: string; tmdb_id: number; hidden: boolean } | undefined>).detail;
      if (!d || !d.hidden) return;
      const keepDiscover = (it: DiscoverItem) => !(it.media_type === d.media_type && it.tmdb_id === d.tmdb_id);
      popularDiscover = popularDiscover.filter(keepDiscover);
      discoverItems = discoverItems.filter(keepDiscover);
      searchRemoteItems = searchRemoteItems.filter(keepDiscover);
      discoverSections = discoverSections.map((sec) => ({
        ...sec,
        items: sec.items.filter(keepDiscover)
      }));
      if (activeDiscoverSection) {
        activeDiscoverSection = {
          ...activeDiscoverSection,
          popularItems: activeDiscoverSection.popularItems.filter(keepDiscover),
          allItems: activeDiscoverSection.allItems.filter(keepDiscover)
        };
      }
      myListItems = myListItems.filter((wl) => !(wl.media_type === d.media_type && wl.tmdb_id === d.tmdb_id));
      if (forYouFeed) {
        forYouFeed = {
          ...forYouFeed,
          sections: forYouFeed.sections
            .map((sec) => ({ ...sec, items: sec.items.filter(keepDiscover) }))
            .filter((sec) => sec.items.length > 0)
        };
      }
      if (expandedItem && expandedItem.media_type === d.media_type && expandedItem.tmdb_id === d.tmdb_id) {
        expandedItem = null;
      }
      if (focusedItem && focusedItem.media_type === d.media_type && focusedItem.tmdb_id === d.tmdb_id) {
        setFocusedImmediate(null);
      }
    };
    const onLibraryChanged = () => {
      if (paired) {
        void loadHomeAndLibrary();
      }
    };
    document.addEventListener('visibilitychange', onVisRefresh);
    window.addEventListener('focus', onWinFocus);
    window.addEventListener('media:hidden-changed', onHiddenChanged);
    window.addEventListener('media:library-changed', onLibraryChanged);
    void bootstrapTV();
    return () => {
      window.clearInterval(updatePollInterval);
      delete win.MediaTVHandleBack;
      delete win.MediaTVOnHomePressed;
      delete win.MediaTVOnPlayerClosed;
      delete win.MediaTVHandleRemoteAction;
      delete win.MediaTVOnVoiceResult;
      window.removeEventListener('vite:preloadError', onPreloadError);
      document.removeEventListener('visibilitychange', onVisRefresh);
      window.removeEventListener('focus', onWinFocus);
      window.removeEventListener('media:hidden-changed', onHiddenChanged);
      window.removeEventListener('media:library-changed', onLibraryChanged);
      clearTileExpandOrigin();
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

<svelte:window
  onkeydown={handleTVKeydown}
  onkeyup={handleTVKeyup}
  onclick={(e) => {
    if (Date.now() < suppressSelectClickUntil) {
      e.preventDefault();
      e.stopPropagation();
      return;
    }
    triggerButtonPulse(e.target as HTMLElement | null);
  }}
/>

<div
  class="tv-shell"
  style={themeStyle}
  onfocusin={(e) => updateTileExpandOrigin(e.target as HTMLElement | null)}
>
  {#snippet chevronDown(open = false)}
    <svg
      class="tv-caret-svg"
      class:open
      width="17"
      height="17"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2.8"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <path d="m6 9 6 6 6-6" />
    </svg>
  {/snippet}

  {#snippet arrowRight()}
    <svg
      class="tv-arrow-svg"
      width="19"
      height="19"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2.8"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <path d="M5 12h14" />
      <path d="m13 6 6 6-6 6" />
    </svg>
  {/snippet}

  {#snippet arrowLeft()}
    <svg
      class="tv-arrow-svg"
      width="19"
      height="19"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2.8"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <path d="M19 12H5" />
      <path d="m11 18-6-6 6-6" />
    </svg>
  {/snippet}
  {#if checkingAuth || reconnectingAuth}
    <div class="tv-center-panel">
      <p style="font-size:1.4rem;color:#cbd5e1;margin:0;">
        {reconnectingAuth ? 'Reconnecting…' : 'Connecting…'}
      </p>
      {#if reconnectingAuth}
        <button
          type="button"
          class="tv-btn"
          data-tv-focusable
          onclick={() => void bootstrapTV()}
        >
          Retry
        </button>
      {/if}
    </div>
  {:else if !paired}
    <div class="tv-center-panel">
      <h1 style="margin:0;font-size:2.1rem;font-weight:800;">Link this TV</h1>

      <div class="tv-pair-layout">
        {#if pairQrSize > 0}
          <div class="tv-pair-qr-box">
            <svg
              viewBox="0 0 {pairQrSize} {pairQrSize}"
              width="220"
              height="220"
              role="img"
              aria-label="Scan QR code to link TV"
              shape-rendering="crispEdges"
            >
              <rect width={pairQrSize} height={pairQrSize} fill="#ffffff" />
              {#each pairQrCells as c (`${c.x}-${c.y}`)}
                <rect x={c.x} y={c.y} width="1" height="1" fill="#0f172a" />
              {/each}
            </svg>
          </div>
        {/if}

        <div class="tv-pair-info">
          <div class="tv-pair-code" aria-label="TV link code">
            {pairLoading ? '•••-•••' : formatTVPairCode(pairCode)}
          </div>
          <div style="font-size:1.1rem;font-weight:600;color:#a78bfa;">
            {pairOrigin}/link
          </div>
          {#if pairError}
            <p style="margin:0;color:#fca5a5;font-size:0.95rem;">{pairError}</p>
          {/if}
          <div>
            <button
              type="button"
              class="tv-btn tv-pair-refresh"
              disabled={pairLoading}
              data-tv-focusable
              onclick={() => void startTVPairing()}
            >
              {pairLoading ? 'Loading…' : 'New Code'}
            </button>
          </div>
        </div>
      </div>
    </div>
  {:else}
    <!-- Flush, Flat, Sharp Top Bar: Search | Home | TV | Movies | Discover + Far-Right Settings Gear -->
    <header class="tv-topbar">
      <nav class="tv-nav" aria-label="TV Navigation">
        <button
          type="button"
          class="tv-nav-tab"
          class:active={activeTab === 'search' && !actorFilter}
          data-tv-focusable
          data-tv-topbar
          onfocus={() => switchTabOnNavFocus('search')}
          onclick={() => activateTabAndFocusFirst('search')}
        >
          Search
        </button>
        <button
          type="button"
          class="tv-nav-tab"
          class:active={activeTab === 'home' && !actorFilter}
          data-tv-focusable
          data-tv-topbar
          onfocus={() => switchTabOnNavFocus('home')}
          onclick={() => activateTabAndFocusFirst('home')}
        >
          Home
        </button>
        <button
          type="button"
          class="tv-nav-tab"
          class:active={activeTab === 'tv' && !actorFilter}
          data-tv-focusable
          data-tv-topbar
          onfocus={() => switchTabOnNavFocus('tv')}
          onclick={() => activateTabAndFocusFirst('tv')}
        >
          TV
        </button>
        <button
          type="button"
          class="tv-nav-tab"
          class:active={activeTab === 'movies' && !actorFilter}
          data-tv-focusable
          data-tv-topbar
          onfocus={() => switchTabOnNavFocus('movies')}
          onclick={() => activateTabAndFocusFirst('movies')}
        >
          Movies
        </button>
        <button
          type="button"
          class="tv-nav-tab"
          class:active={activeTab === 'discover' && !actorFilter}
          data-tv-focusable
          data-tv-topbar
          onfocus={() => switchTabOnNavFocus('discover')}
          onclick={() => activateTabAndFocusFirst('discover')}
        >
          Discover
        </button>
        <button
          type="button"
          class="tv-nav-tab"
          class:active={activeTab === 'for_you' && !actorFilter}
          data-tv-focusable
          data-tv-topbar
          onfocus={() => switchTabOnNavFocus('for_you')}
          onclick={() => activateTabAndFocusFirst('for_you')}
        >
          For You
        </button>
      </nav>

      <div class="tv-topbar-actions">
        <button
          type="button"
          class="tv-nav-tab tv-gear-btn"
          class:has-update={updateAvailable}
          aria-label={updateAvailable ? `TV Settings (Update to ${latestAppVersion} available)` : 'TV Settings'}
          title={updateAvailable ? `Update to ${latestAppVersion} available` : 'TV Settings'}
          data-tv-focusable
          data-tv-topbar
          data-tv-gear
          onfocus={clearTileSelectionForNav}
          onclick={openSettingsDrawer}
        >
          <span>⚙</span>
          {#if updateAvailable}
            <span class="tv-gear-update-badge" aria-hidden="true">↓</span>
          {/if}
        </button>
      </div>
    </header>

    {#if activeTab === 'movies' && !actorFilter}
      <!-- Clean Single-Row Movies Filter Bar (All + Genre + Sort + Session Auto-Play Toggle) -->
      <div class="tv-subbar" role="toolbar" aria-label="Movies filters">
        <button
          type="button"
          class="tv-sub-btn"
          class:active={!movieGenreFilter && !activeMovieSection && movieSortBy === 'recent' && !movieViewerFilter && !movieUnwatchedOnly}
          data-tv-focusable
          data-tv-subbar
          onclick={() => {
            activeMovieSection = null;
            movieGenreFilter = '';
            movieSortBy = 'recent';
            movieViewerFilter = '';
            movieUnwatchedOnly = false;
            movieAnchorRow = 0;
            leftScrollEl?.scrollTo({ top: 0 });
          }}
        >
          All ({filteredMovies.length})
        </button>

        <span class="tv-subbar-sep" aria-hidden="true"></span>

        {#if householdViewers.length > 0}
          <button
            type="button"
            class="tv-sub-btn tv-sub-dropdown"
            class:active={Boolean(movieViewerFilter)}
            data-tv-focusable
            data-tv-subbar
            data-tv-lib-viewer-btn
            onclick={() => {
              libViewerModalOpen = true;
              queueMicrotask(() => document.querySelector<HTMLElement>('.tv-lib-viewer-modal [data-tv-focusable]')?.focus());
            }}
          >
            <span>{selectedMovieViewer ? selectedMovieViewer.name : 'All Viewers'}</span>
            {@render chevronDown(libViewerModalOpen)}
          </button>

          <button
            type="button"
            class="tv-sub-btn"
            class:active={movieUnwatchedOnly}
            data-tv-focusable
            data-tv-subbar
            onclick={() => {
              activeMovieSection = null;
              movieUnwatchedOnly = !movieUnwatchedOnly;
              movieAnchorRow = 0;
              leftScrollEl?.scrollTo({ top: 0 });
            }}
          >
            Unwatched
          </button>

          <span class="tv-subbar-sep" aria-hidden="true"></span>
        {/if}

        <button
          type="button"
          class="tv-sub-btn tv-sub-dropdown"
          class:active={Boolean(movieGenreFilter || activeMovieSection)}
          data-tv-focusable
          data-tv-subbar
          data-tv-lib-genre-btn
          onclick={() => {
            libGenreModalOpen = true;
            queueMicrotask(() => document.querySelector<HTMLElement>('.tv-lib-genre-modal [data-tv-focusable]')?.focus());
          }}
        >
          <span>{movieGenreFilter ? `Genre: ${movieGenreFilter}` : 'All Genres'}</span>
          {@render chevronDown(libGenreModalOpen)}
        </button>

        <button
          type="button"
          class="tv-sub-btn tv-sub-dropdown tv-sub-right"
          class:active={movieSortBy !== 'recent'}
          data-tv-focusable
          data-tv-subbar
          data-tv-lib-sort-btn
          onclick={() => {
            libSortModalOpen = true;
            queueMicrotask(() => document.querySelector<HTMLElement>('.tv-lib-sort-modal [data-tv-focusable]')?.focus());
          }}
        >
          <span>Sort: {movieSortBy === 'recent' ? 'Recent' : movieSortBy === 'title' ? 'A–Z' : movieSortBy === 'rating' ? 'Top Rated' : 'Release Date'}</span>
          {@render chevronDown(libSortModalOpen)}
        </button>

        <button
          type="button"
          class="tv-sub-btn"
          class:active={effectiveTrailerAutoPlay}
          data-tv-focusable
          data-tv-subbar
          onclick={toggleSessionTrailerAutoPlay}
        >
          Auto-Play: {effectiveTrailerAutoPlay ? 'ON' : 'OFF'}
        </button>
      </div>
    {:else if activeTab === 'tv' && !actorFilter}
      <!-- Clean Single-Row TV Filter Bar -->
      <div class="tv-subbar" role="toolbar" aria-label="TV filters">
        <div class="tv-subbar-group" role="group" aria-label="Status">
          <button
            type="button"
            class="tv-sub-btn"
            class:active={tvStatusFilter === 'all' && !tvViewerFilter && !tvUnwatchedOnly}
            data-tv-focusable
            data-tv-subbar
            onclick={() => {
              tvStatusFilter = 'all';
              tvViewerFilter = '';
              tvUnwatchedOnly = false;
              leftScrollEl?.scrollTo({ top: 0 });
            }}
          >
            All ({filteredShows.length})
          </button>
          <button
            type="button"
            class="tv-sub-btn"
            class:active={tvStatusFilter === 'in_progress'}
            data-tv-focusable
            data-tv-subbar
            onclick={() => { tvStatusFilter = 'in_progress'; leftScrollEl?.scrollTo({ top: 0 }); }}
          >
            In Progress
          </button>
        </div>

        <span class="tv-subbar-sep" aria-hidden="true"></span>

        {#if householdViewers.length > 0}
          <button
            type="button"
            class="tv-sub-btn tv-sub-dropdown"
            class:active={Boolean(tvViewerFilter)}
            data-tv-focusable
            data-tv-subbar
            data-tv-lib-viewer-btn
            onclick={() => {
              libViewerModalOpen = true;
              queueMicrotask(() => document.querySelector<HTMLElement>('.tv-lib-viewer-modal [data-tv-focusable]')?.focus());
            }}
          >
            <span>{selectedTVViewer ? selectedTVViewer.name : 'All Viewers'}</span>
            {@render chevronDown(libViewerModalOpen)}
          </button>

          <button
            type="button"
            class="tv-sub-btn"
            class:active={tvUnwatchedOnly}
            data-tv-focusable
            data-tv-subbar
            onclick={() => {
              tvUnwatchedOnly = !tvUnwatchedOnly;
              leftScrollEl?.scrollTo({ top: 0 });
            }}
          >
            Unwatched
          </button>

          <span class="tv-subbar-sep" aria-hidden="true"></span>
        {/if}

        <button
          type="button"
          class="tv-sub-btn tv-sub-dropdown"
          class:active={Boolean(tvGenreFilter)}
          data-tv-focusable
          data-tv-subbar
          data-tv-lib-genre-btn
          onclick={() => {
            libGenreModalOpen = true;
            queueMicrotask(() => document.querySelector<HTMLElement>('.tv-lib-genre-modal [data-tv-focusable]')?.focus());
          }}
        >
          <span>{tvGenreFilter ? `Genre: ${tvGenreFilter}` : 'All Genres'}</span>
          {@render chevronDown(libGenreModalOpen)}
        </button>

        <button
          type="button"
          class="tv-sub-btn tv-sub-dropdown tv-sub-right"
          class:active={tvSortBy !== 'recent'}
          data-tv-focusable
          data-tv-subbar
          data-tv-lib-sort-btn
          onclick={() => {
            libSortModalOpen = true;
            queueMicrotask(() => document.querySelector<HTMLElement>('.tv-lib-sort-modal [data-tv-focusable]')?.focus());
          }}
        >
          <span>Sort: {tvSortBy === 'recent' ? 'Recent' : tvSortBy === 'title' ? 'A–Z' : tvSortBy === 'rating' ? 'Top Rated' : 'Release Date'}</span>
          {@render chevronDown(libSortModalOpen)}
        </button>

        <button
          type="button"
          class="tv-sub-btn"
          class:active={effectiveTrailerAutoPlay}
          data-tv-focusable
          data-tv-subbar
          onclick={toggleSessionTrailerAutoPlay}
        >
          Auto-Play: {effectiveTrailerAutoPlay ? 'ON' : 'OFF'}
        </button>
      </div>
    {:else if activeTab === 'discover' && !actorFilter}
      <!-- Clean Single-Row Discover Lower Menu Bar: All | Movies | TV | Current | Future | Genre ▾ | Streaming Platforms ▾ | Auto-Play -->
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
          <span>{selectedGenreObj ? `Genre: ${selectedGenreObj.name}` : 'All Genres'}</span>
          {@render chevronDown(moreGenresOpen)}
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
            <span>{selectedPlatformObj ? selectedPlatformObj.name : 'Streaming Platforms'}</span>
            {@render chevronDown(platformDropdownOpen)}
          </button>
        {/if}

        <button
          type="button"
          class="tv-sub-btn"
          class:tv-sub-right={discoverProviders.length === 0}
          class:active={effectiveTrailerAutoPlay}
          data-tv-focusable
          data-tv-subbar
          onclick={toggleSessionTrailerAutoPlay}
        >
          Auto-Play: {effectiveTrailerAutoPlay ? 'ON' : 'OFF'}
        </button>
      </div>
    {:else if activeTab === 'for_you' && !actorFilter}
      <div class="tv-subbar" role="toolbar" aria-label="Who is watching">
        {#each householdViewers as v (v.id)}
          <button
            type="button"
            class="tv-sub-btn"
            class:active={forYouViewer?.id === v.id}
            data-tv-focusable
            data-tv-subbar
            onclick={() => {
              try {
                localStorage.setItem('media.last_viewer_id', v.id);
              } catch {
                // ignore
              }
              void loadForYouForViewer(v, false);
            }}
          >
            <span class="tv-viewer-dot" style="background:{v.avatar_color || '#7c3aed'};"></span>
            <span>{v.name}</span>
          </button>
        {/each}
        <button
          type="button"
          class="tv-sub-btn tv-sub-right"
          class:active={effectiveTrailerAutoPlay}
          data-tv-focusable
          data-tv-subbar
          onclick={toggleSessionTrailerAutoPlay}
        >
          Auto-Play: {effectiveTrailerAutoPlay ? 'ON' : 'OFF'}
        </button>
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

    <!-- Main Split Stage: Full-screen tiles when Nav Bar is focused; 2/3+1/3 when browsing; Full-Width Details when expanded -->
    <main class="tv-main">
      <div
        class="tv-split-body"
        class:tv-fullscreen-grid={hidePreviewPane}
        style="--cinema-cols:{movieCols};"
      >
        <div
          class="tv-left-scroll"
          class:tv-left-behind={Boolean(expandedItem)}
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
                            <img use:cachedImg={tmdbImageUrl(m.poster_url, 'w185', tvToken)} alt={m.title} decoding="async" />
                          {:else}
                            <div class="tv-poster-fallback">{m.title}</div>
                          {/if}
                        </div>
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
                            <img use:cachedImg={tmdbImageUrl(sh.poster_url, 'w185', tvToken)} alt={sh.title} decoding="async" />
                          {:else}
                            <div class="tv-poster-fallback">{sh.title}</div>
                          {/if}
                        </div>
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
                            <img use:cachedImg={tmdbImageUrl(item.poster_url, 'w185', tvToken)} alt={item.title} decoding="async" />
                          {:else}
                            <div class="tv-poster-fallback">{item.title}</div>
                          {/if}
                        </div>
                      </button>
                    {/each}
                  </div>
                </section>
              {/if}

              {#if actorFilter.libraryMovies.length === 0 && actorFilter.libraryShows.length === 0 && actorFilter.discoverItems.length === 0}
                <p class="tv-empty">No titles found for {actorFilter.actor.name}.</p>
              {/if}
            {/if}
          {:else if activeTab === 'search'}
            <section class="tv-section">
              <div class="tv-search-box">
                <input
                  type="text"
                  class="tv-search-input"
                  inputmode="none"
                  readonly={isNativeAPK}
                  placeholder={voiceListening ? 'Listening… speak now' : 'Press OK to type, or press remote mic to speak…'}
                  bind:value={searchQuery}
                  oninput={onSearchInput}
                  onfocus={() => (navBarFocused = false)}
                  onclick={() => {
                    searchKeyboardOpen = true;
                  }}
                  data-tv-focusable
                  data-tv-search-input
                />
                <button
                  type="button"
                  class="tv-btn"
                  data-tv-focusable
                  data-tv-search-clear
                  disabled={!searchQuery}
                  onclick={() => {
                    searchQuery = '';
                    searchRemoteItems = [];
                    searchKeyboardOpen = false;
                    document.querySelector<HTMLInputElement>('[data-tv-search-input]')?.focus({ preventScroll: true });
                  }}
                >
                  Clear
                </button>
                <button
                  type="button"
                  class="tv-btn"
                  class:tv-btn-primary={voiceListening}
                  data-tv-focusable
                  data-tv-search-voice
                  onclick={triggerVoiceSearch}
                >
                  {voiceListening ? 'Listening…' : 'Voice'}
                </button>
              </div>

              {#if !searchQuery.trim()}
                <p class="tv-empty">Select the search box above to type or speak a title, actor, or genre.</p>
              {:else}
                {#if searchLocalMovies.length > 0}
                  <div class="tv-section" style="margin-top:0.75rem;">
                    <h2>Movies in Your Library ({searchLocalMovies.length})</h2>
                    <div class="cinema-grid">
                      {#each searchLocalMovies as m (m.id)}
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
                              <img use:cachedImg={tmdbImageUrl(m.poster_url, 'w185', tvToken)} alt={m.title} decoding="async" />
                            {:else}
                              <div class="tv-poster-fallback">{m.title}</div>
                            {/if}
                          </div>
                        </button>
                      {/each}
                    </div>
                  </div>
                {/if}

                {#if searchLocalShows.length > 0}
                  <div class="tv-section" style="margin-top:0.75rem;">
                    <h2>TV Shows in Your Library ({searchLocalShows.length})</h2>
                    <div class="cinema-grid">
                      {#each searchLocalShows as sh (sh.key)}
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
                              <img use:cachedImg={tmdbImageUrl(sh.poster_url, 'w185', tvToken)} alt={sh.title} decoding="async" />
                            {:else}
                              <div class="tv-poster-fallback">{sh.title}</div>
                            {/if}
                          </div>
                        </button>
                      {/each}
                    </div>
                  </div>
                {/if}

                {#if searchRemoteLoading}
                  <p class="tv-empty" style="margin-top:0.6rem;">Searching TMDB catalog…</p>
                {:else if searchRemoteItems.length > 0}
                  <div class="tv-section" style="margin-top:0.75rem;">
                    <h2>Discover Catalog ({searchRemoteItems.length})</h2>
                    <div class="cinema-grid">
                      {#each searchRemoteItems as item (`srch-${item.media_type}-${item.tmdb_id}`)}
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
                              <img use:cachedImg={tmdbImageUrl(item.poster_url, 'w185', tvToken)} alt={item.title} decoding="async" />
                            {:else}
                              <div class="tv-poster-fallback">{item.title}</div>
                            {/if}
                          </div>
                        </button>
                      {/each}
                    </div>
                  </div>
                {:else if searchLocalMovies.length === 0 && searchLocalShows.length === 0}
                  <p class="tv-empty" style="margin-top:0.6rem;">No matches found for "{searchQuery}".</p>
                {/if}
              {/if}
            </section>
          {:else if activeTab === 'home'}
            <!-- Row 0 (Top of Home — Android TV App Switcher; auto-hidden on browsers & RPi 4!) -->
            {#if hasAppSwitcher}
              <section class="tv-section tv-home-row-section">
                <h2>Apps</h2>
                <div class="tv-home-strip tv-apps-strip" data-tv-horiz-strip data-tv-home-row="apps">
                  {#each pinnedApps as app (app.packageName)}
                    <button
                      type="button"
                      class="tv-app-tile"
                      data-tv-focusable
                      onfocus={() => {
                        appRowFocused = true;
                        navBarFocused = false;
                        setFocusedImmediate(null);
                      }}
                      onclick={() => launchTVApp(app.packageName)}
                    >
                      <div class="tv-app-icon-wrap" class:is-banner={Boolean(app.isBanner)}>
                        {#if app.iconDataUrl}
                          <img src={app.iconDataUrl} alt={app.label} decoding="async" />
                        {:else}
                          <span class="tv-app-monogram">{app.label.slice(0, 2).toUpperCase()}</span>
                        {/if}
                      </div>
                      <span class="tv-app-label">{app.label}</span>
                    </button>
                  {/each}
                  <button
                    type="button"
                    class="tv-app-tile tv-app-tile-all"
                    data-tv-focusable
                    data-tv-all-apps-tile
                    onfocus={() => {
                      appRowFocused = true;
                      navBarFocused = false;
                      setFocusedImmediate(null);
                    }}
                    onclick={openAllAppsModal}
                  >
                    <div class="tv-app-icon-wrap tv-app-all-icon" aria-hidden="true">⊞</div>
                    <span class="tv-app-label">All Apps</span>
                  </button>
                  <button
                    type="button"
                    class="tv-app-tile tv-app-tile-settings"
                    data-tv-focusable
                    data-tv-settings-tile
                    onfocus={() => {
                      appRowFocused = true;
                      navBarFocused = false;
                      setFocusedImmediate(null);
                    }}
                    onclick={() => openDeviceSettings('main')}
                  >
                    <div class="tv-app-icon-wrap tv-app-all-icon" aria-hidden="true">⚙</div>
                    <span class="tv-app-label">TV Settings</span>
                  </button>
                </div>
              </section>
            {/if}

            <!-- Row 1 (First Media Line on Home): Continue Watching (Local Library + Cross-App Streaming) -->
            {#if continueWatching.length > 0 || externalContinueWatching.length > 0}
              <section class="tv-section tv-home-row-section">
                <h2>Continue Watching</h2>
                <div class="tv-home-strip tv-poster-strip" data-tv-horiz-strip data-tv-home-row="continue_watching">
                  {#each continueWatching as cw (`home-cw-${cw.item.id}`)}
                    {@const item = cw.item}
                    {@const cand = fromContinueWatching(cw)}
                    {@const pct = Math.min(100, Math.max(5, Math.round(cw.progress_pct || 0)))}
                    <button
                      type="button"
                      class="tv-card tv-strip-card"
                      class:selected={selectedKey === cand.key}
                      data-tv-focusable
                      onfocus={() => scheduleFocusedItem(cand)}
                      onmouseenter={() => scheduleFocusedItem(cand)}
                      onclick={(e) => openTileDetails(cand, e)}
                    >
                      <div class="tv-poster">
                        {#if item.poster_url}
                          <img use:cachedImg={tmdbImageUrl(item.poster_url, 'w185', tvToken)} alt={item.title} decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{item.title}</div>
                        {/if}
                        <div class="tv-progress-bar">
                          <div style="width:{pct}%;"></div>
                        </div>
                        <ViewerStatusDots statuses={item.viewer_statuses} />
                      </div>
                    </button>
                  {/each}
                  {#each externalContinueWatching as ext (`home-ext-${ext.id}`)}
                    {@const pct = Math.min(100, Math.max(5, Math.round(ext.progress_pct || 0)))}
                    <button
                      type="button"
                      class="tv-card tv-strip-card"
                      data-tv-focusable
                      data-tv-external-card
                      title={`${ext.title} (${ext.app_name})`}
                      onfocus={() => {
                        appRowFocused = false;
                        navBarFocused = false;
                        lastFocusedExternal = ext;
                        lastFocusedCand = null;
                        setFocusedImmediate({
                          key: `ext:${ext.id}`,
                          media_type: ext.media_type === 'tv' ? 'tv' : 'movie',
                          tmdb_id: ext.tmdb_id || 0,
                          title: ext.title,
                          overview: ext.subtitle ? `${ext.app_name} · ${ext.subtitle}` : `Continue on ${ext.app_name}`,
                          poster_url: ext.artwork_url,
                          backdrop_url: ext.artwork_url,
                          local_status: 'not_in_library'
                        });
                      }}
                      onclick={(e) => {
                        if (Date.now() < suppressSelectClickUntil) {
                          e.preventDefault();
                          e.stopPropagation();
                          return;
                        }
                        resumeExternalContinueWatching(ext);
                      }}
                    >
                      <div class="tv-poster">
                        {#if ext.artwork_url}
                          <img src={ext.artwork_url} alt={ext.title} decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{ext.title}</div>
                        {/if}
                        <span class="tv-ext-app-badge">{ext.app_name}</span>
                        <div class="tv-progress-bar">
                          <div style="width:{pct}%;"></div>
                        </div>
                      </div>
                    </button>
                  {/each}
                </div>
              </section>
            {/if}

            <!-- Optional My List Row -->
            {#if myListItems.length > 0}
              <section class="tv-section tv-home-row-section">
                <h2>My List ({myListItems.length})</h2>
                <div class="tv-home-strip tv-poster-strip" data-tv-horiz-strip data-tv-home-row="my_list">
                  {#each myListItems as wl (`home-wl-${wl.media_type}-${wl.tmdb_id}`)}
                    {@const cand = fromWatchlistItem(wl)}
                    <button
                      type="button"
                      class="tv-card tv-strip-card"
                      class:selected={selectedKey === cand.key}
                      data-tv-focusable
                      onfocus={() => scheduleFocusedItem(cand)}
                      onmouseenter={() => scheduleFocusedItem(cand)}
                      onclick={(e) => openTileDetails(cand, e)}
                    >
                      <div class="tv-poster">
                        {#if wl.poster_url}
                          <img use:cachedImg={tmdbImageUrl(wl.poster_url, 'w185', tvToken)} alt={wl.title} decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{wl.title}</div>
                        {/if}
                      </div>
                    </button>
                  {/each}
                </div>
              </section>
            {/if}

            <!-- Row 1: Popular Unwatched (Library) -->
            <section class="tv-section tv-home-row-section">
              <h2>Popular Unwatched</h2>
              {#if homeUnwatchedItems.length === 0 && !loadingContent}
                <p class="tv-empty">No unwatched library titles yet.</p>
              {:else}
                <div class="tv-home-strip tv-poster-strip" data-tv-horiz-strip data-tv-home-row="popular_unwatched">
                  {#each homeUnwatchedItems as item (`home-unw-${item.media_type}-${item.id}`)}
                    {@const cand = candidateFromHomeUnwatched(item)}
                    {@const pct = itemProgressPct(item)}
                    <button
                      type="button"
                      class="tv-card tv-strip-card"
                      class:selected={selectedKey === cand.key}
                      data-tv-focusable
                      onfocus={() => scheduleFocusedItem(cand)}
                      onmouseenter={() => scheduleFocusedItem(cand)}
                      onclick={(e) => openTileDetails(cand, e)}
                    >
                      <div class="tv-poster">
                        {#if item.poster_url}
                          <img use:cachedImg={tmdbImageUrl(item.poster_url, 'w185', tvToken)} alt={item.title} decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{item.title}</div>
                        {/if}
                        {#if pct > 0}
                          <div class="tv-progress-bar">
                            <div style="width:{pct}%;"></div>
                          </div>
                        {/if}
                        <ViewerStatusDots statuses={cand.viewer_statuses || item.viewer_statuses} />
                      </div>
                    </button>
                  {/each}
                </div>
              {/if}
            </section>

            <!-- Row 2: Popular on Discover -->
            <section class="tv-section tv-home-row-section">
              <h2>Popular on Discover</h2>
              {#if popularDiscover.length === 0 && !loadingContent}
                <p class="tv-empty">Discover catalog is warming up…</p>
              {:else}
                <div class="tv-home-strip tv-poster-strip" data-tv-horiz-strip data-tv-home-row="popular_discover">
                  {#each popularDiscover as item (`home-disc-${item.media_type}-${item.tmdb_id}`)}
                    {@const cand = fromDiscover(item)}
                    <button
                      type="button"
                      class="tv-card tv-strip-card"
                      class:selected={selectedKey === cand.key}
                      data-tv-focusable
                      onfocus={() => scheduleFocusedItem(cand)}
                      onmouseenter={() => scheduleFocusedItem(cand)}
                      onclick={(e) => openTileDetails(cand, e)}
                    >
                      <div class="tv-poster">
                        {#if item.poster_url}
                          <img use:cachedImg={tmdbImageUrl(item.poster_url, 'w185', tvToken)} alt={item.title} decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{item.title}</div>
                        {/if}
                      </div>
                    </button>
                  {/each}
                </div>
              {/if}
            </section>
          {:else if activeTab === 'tv'}
            {#if tvStatusFilter === 'all' && !tvGenreFilter && tvSortBy === 'recent' && !tvUnwatchedOnly}
              {#if popularLibraryShows.length > 0}
                <section class="tv-section">
                  <h2>Trending &amp; Popular TV</h2>
                  <div class="cinema-grid">
                    {#each popularLibraryShows as sh (`pop-tv-${sh.key}`)}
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
                            <img use:cachedImg={tmdbImageUrl(sh.poster_url, 'w185', tvToken)} alt={sh.title} decoding="async" />
                          {:else}
                            <div class="tv-poster-fallback">{sh.title}</div>
                          {/if}
                          <ViewerStatusDots statuses={sh.viewer_statuses} filterViewerId={tvViewerFilter} />
                        </div>
                      </button>
                    {/each}
                  </div>
                </section>
              {/if}

              <section class="tv-section">
                <h2>All TV Shows ({shows.length})</h2>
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
                          <img use:cachedImg={tmdbImageUrl(sh.poster_url, 'w185', tvToken)} alt={sh.title} decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{sh.title}</div>
                        {/if}
                        <ViewerStatusDots statuses={sh.viewer_statuses} filterViewerId={tvViewerFilter} />
                      </div>
                    </button>
                  {/each}
                </div>
              </section>
            {:else}
              <section class="tv-section">
                <div class="cinema-grid">
                  {#each filteredShows as sh (sh.key)}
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
                          <img use:cachedImg={tmdbImageUrl(sh.poster_url, 'w185', tvToken)} alt={sh.title} decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{sh.title}</div>
                        {/if}
                        <ViewerStatusDots statuses={sh.viewer_statuses} filterViewerId={tvViewerFilter} />
                      </div>
                    </button>
                  {/each}
                </div>
              </section>
            {/if}
          {:else if activeTab === 'movies'}
            {#if activeMovieSection}
              <section class="tv-section">
                <div class="tv-section-header">
                  <button
                    type="button"
                    class="tv-btn"
                    data-tv-focusable
                    data-tv-section-back
                    onclick={closeMovieSection}
                  >
                    {@render arrowLeft()}
                    <span>Back</span>
                  </button>
                  <h2 style="margin:0;font-size:1.15rem;">
                    {activeMovieSection.title}
                    <span style="color:#94a3b8;font-size:0.86rem;font-weight:500;">
                      ({activeMovieSection.items.length})
                    </span>
                  </h2>
                </div>
              </section>

              {#if activeMovieSectionPopular.length > 0}
                <section class="tv-section">
                  <h2>Popular &amp; Trending</h2>
                  <div class="cinema-grid">
                    {#each activeMovieSectionPopular as m (`mpop-${m.id}`)}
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
                            <img use:cachedImg={tmdbImageUrl(m.poster_url, 'w185', tvToken)} alt={m.title} decoding="async" />
                          {:else}
                            <div class="tv-poster-fallback">{m.title}</div>
                          {/if}
                          <ViewerStatusDots statuses={m.viewer_statuses} filterViewerId={movieViewerFilter} />
                        </div>
                      </button>
                    {/each}
                  </div>
                </section>
              {/if}

              <section class="tv-section">
                <h2>Browse A–Z</h2>
                <div class="tv-alpha-bar" role="group" aria-label="Filter movies alphabetically">
                  <button
                    type="button"
                    class="tv-alpha-btn"
                    class:active={activeMovieSection.letter === ''}
                    data-tv-focusable
                    onclick={() => {
                      if (activeMovieSection) activeMovieSection = { ...activeMovieSection, letter: '' };
                    }}
                  >
                    All
                  </button>
                  {#each activeMovieSectionAlphaLetters as ch (ch)}
                    <button
                      type="button"
                      class="tv-alpha-btn"
                      class:active={activeMovieSection.letter === ch}
                      data-tv-focusable
                      onclick={() => {
                        if (activeMovieSection) {
                          activeMovieSection = {
                            ...activeMovieSection,
                            letter: activeMovieSection.letter === ch ? '' : ch
                          };
                        }
                      }}
                    >
                      {ch}
                    </button>
                  {/each}
                </div>

                <div class="cinema-grid" style="margin-top:0.55rem;">
                  {#each activeMovieSectionAZItems as m (`maz-${m.id}`)}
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
                          <img use:cachedImg={tmdbImageUrl(m.poster_url, 'w185', tvToken)} alt={m.title} decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{m.title}</div>
                        {/if}
                        <ViewerStatusDots statuses={m.viewer_statuses} filterViewerId={movieViewerFilter} />
                      </div>
                    </button>
                  {/each}
                </div>
              </section>
            {:else if !movieGenreFilter && movieSortBy === 'recent' && !movieUnwatchedOnly}
              <!-- Sectioned Movies (mirrors Discover: Trending & Popular + Recently Added + Progressive Genre Sections) -->
              {#each movieBrowseSections as sec, secIdx (sec.id)}
                <section class="tv-section">
                  <div class="tv-section-header">
                    <button
                      type="button"
                      class="tv-section-link"
                      data-tv-focusable
                      onfocus={() => {
                        navBarFocused = false;
                        if (secIdx >= movieBrowseSections.length - 2 && movieGenresShown < allMovieGenreSections.length) {
                          movieGenresShown = Math.min(allMovieGenreSections.length, movieGenresShown + 3);
                        }
                      }}
                      onclick={() => openMovieSection(sec)}
                    >
                      <span>{sec.title} ({sec.totalCount})</span>
                      <span class="tv-section-arrow">See All {@render arrowRight()}</span>
                    </button>
                  </div>
                  <div class="cinema-grid">
                    {#each sec.previewItems as m (`${sec.id}-${m.id}`)}
                      {@const cand = fromMovie(m)}
                      <button
                        type="button"
                        class="tv-card"
                        class:selected={selectedKey === cand.key}
                        data-tv-focusable
                        onfocus={() => {
                          scheduleFocusedItem(cand);
                          if (secIdx >= movieBrowseSections.length - 2 && movieGenresShown < allMovieGenreSections.length) {
                            movieGenresShown = Math.min(allMovieGenreSections.length, movieGenresShown + 3);
                          }
                        }}
                        onmouseenter={() => scheduleFocusedItem(cand)}
                        onclick={(e) => openTileDetails(cand, e)}
                      >
                        <div class="tv-poster">
                          {#if m.poster_url}
                            <img use:cachedImg={tmdbImageUrl(m.poster_url, 'w185', tvToken)} alt={m.title} decoding="async" />
                          {:else}
                            <div class="tv-poster-fallback">{m.title}</div>
                          {/if}
                          <ViewerStatusDots statuses={m.viewer_statuses} filterViewerId={movieViewerFilter} />
                        </div>
                      </button>
                    {/each}
                  </div>
                </section>
              {/each}
            {:else}
              <section class="tv-section">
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
                          <img use:cachedImg={tmdbImageUrl(m.poster_url, 'w185', tvToken)} alt={m.title} decoding="async" />
                        {:else}
                          <div class="tv-poster-fallback">{m.title}</div>
                        {/if}
                        <ViewerStatusDots statuses={m.viewer_statuses} filterViewerId={movieViewerFilter} />
                      </div>
                    </button>
                  {/each}
                </div>
                {#if movieBottomSpacerPx > 0}
                  <div style="height:{movieBottomSpacerPx}px;" aria-hidden="true"></div>
                {/if}
              </section>
            {/if}
          {:else if activeTab === 'discover'}
            {#if activeDiscoverSection}
              <section class="tv-section">
                <div class="tv-section-header">
                  <button
                    type="button"
                    class="tv-btn"
                    data-tv-focusable
                    data-tv-section-back
                    onclick={closeDiscoverSection}
                  >
                    {@render arrowLeft()}
                    <span>Back</span>
                  </button>
                  <h2 style="margin:0;font-size:1.15rem;">
                    {activeDiscoverSection.title}
                    {#if !activeDiscoverSection.loading}
                      <span style="color:#94a3b8;font-size:0.86rem;font-weight:500;">
                        ({activeDiscoverSection.allItems.length})
                      </span>
                    {/if}
                  </h2>
                </div>
              </section>

              {#if activeDiscoverSection.loading}
                <p class="tv-empty">Loading {activeDiscoverSection.title}…</p>
              {:else if activeDiscoverSection.allItems.length === 0}
                <p class="tv-empty">No new unowned titles found in {activeDiscoverSection.title} for your current filters.</p>
              {:else}
                {#if activeDiscoverSection.popularItems.length > 0}
                  <section class="tv-section">
                    <h2>Popular &amp; Trending</h2>
                    <div class="cinema-grid">
                      {#each activeDiscoverSection.popularItems as item (`pop-${item.media_type}-${item.tmdb_id}`)}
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
                              <img use:cachedImg={tmdbImageUrl(item.poster_url, 'w185', tvToken)} alt={item.title} decoding="async" />
                            {:else}
                              <div class="tv-poster-fallback">{item.title}</div>
                            {/if}
                          </div>
                        </button>
                      {/each}
                    </div>
                  </section>
                {/if}

                <!-- Alphabetical A-Z Jump Bar + A-Z Catalog Below -->
                <section class="tv-section">
                  <h2>Browse A–Z</h2>
                  <div class="tv-alpha-bar" role="group" aria-label="Filter alphabetically">
                    <button
                      type="button"
                      class="tv-alpha-btn"
                      class:active={activeDiscoverSection.letter === ''}
                      data-tv-focusable
                      onclick={() => {
                        if (activeDiscoverSection) activeDiscoverSection = { ...activeDiscoverSection, letter: '' };
                      }}
                    >
                      All
                    </button>
                    {#each activeSectionAlphaLetters as ch (ch)}
                      <button
                        type="button"
                        class="tv-alpha-btn"
                        class:active={activeDiscoverSection.letter === ch}
                        data-tv-focusable
                        onclick={() => {
                          if (activeDiscoverSection) {
                            activeDiscoverSection = {
                              ...activeDiscoverSection,
                              letter: activeDiscoverSection.letter === ch ? '' : ch
                            };
                          }
                        }}
                      >
                        {ch}
                      </button>
                    {/each}
                  </div>

                  <div class="cinema-grid" style="margin-top:0.55rem;">
                    {#each activeSectionAZItems as item (`az-${item.media_type}-${item.tmdb_id}`)}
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
                            <img use:cachedImg={tmdbImageUrl(item.poster_url, 'w185', tvToken)} alt={item.title} decoding="async" />
                          {:else}
                            <div class="tv-poster-fallback">{item.title}</div>
                          {/if}
                        </div>
                      </button>
                    {/each}
                  </div>
                </section>
              {/if}
            {:else}
              {#each discoverSections as sec, secIdx (sec.id)}
                {#if sec.loading || sec.items.length > 0}
                  <section class="tv-section">
                    <div class="tv-section-header">
                      <button
                        type="button"
                        class="tv-section-link"
                        data-tv-focusable
                        onfocus={() => {
                          navBarFocused = false;
                          if (secIdx >= discoverSections.length - 2) {
                            appendMoreGenreSections(2);
                          }
                        }}
                        onclick={() => void openDiscoverSection(sec)}
                      >
                        <span>{sec.title}</span>
                        <span class="tv-section-arrow">See All {@render arrowRight()}</span>
                      </button>
                    </div>
                    {#if sec.loading && sec.items.length === 0}
                      <p class="tv-empty" style="font-size:0.86rem;margin:0.2rem 0 0.4rem;">Loading {sec.title}…</p>
                    {:else}
                      <div class="cinema-grid">
                        {#each sec.items.slice(0, 12) as item (`${sec.id}-${item.media_type}-${item.tmdb_id}`)}
                          {@const cand = fromDiscover(item)}
                          <button
                            type="button"
                            class="tv-card"
                            class:selected={selectedKey === cand.key}
                            data-tv-focusable
                            onfocus={() => {
                              scheduleFocusedItem(cand);
                              if (secIdx >= discoverSections.length - 2) {
                                appendMoreGenreSections(2);
                              }
                            }}
                            onmouseenter={() => scheduleFocusedItem(cand)}
                            onclick={(e) => openTileDetails(cand, e)}
                          >
                            <div class="tv-poster">
                              {#if item.poster_url}
                                <img use:cachedImg={tmdbImageUrl(item.poster_url, 'w185', tvToken)} alt={item.title} decoding="async" />
                              {:else}
                                <div class="tv-poster-fallback">{item.title}</div>
                              {/if}
                            </div>
                          </button>
                        {/each}
                      </div>
                    {/if}
                  </section>
                {/if}
              {/each}
            {/if}
          {:else if activeTab === 'for_you'}
            {#if !forYouViewer}
              <section class="tv-section" style="padding:1.25rem 0;">
                <button
                  type="button"
                  class="tv-btn tv-btn-primary"
                  data-tv-focusable
                  onclick={() => {
                    if (householdViewers.length > 0) whoPrompt = { kind: 'for_you' };
                  }}
                >
                  Select Who's Watching
                </button>
              </section>
            {:else}
              <div class="tv-section-header tv-foryou-header">
                <h1 class="tv-foryou-title">
                  {forYouFeed?.context_label || `For ${forYouViewer.name}`}
                </h1>
                <button
                  type="button"
                  class="tv-btn tv-foryou-refresh"
                  disabled={forYouLoading}
                  aria-label="Refresh picks"
                  title="Refresh / Try Again"
                  data-tv-focusable
                  onclick={() => forYouViewer && void loadForYouForViewer(forYouViewer, true)}
                >
                  {forYouLoading ? 'Refreshing…' : '↻ Try Again'}
                </button>
              </div>
              {#if forYouLoading && !forYouFeed}
                <p class="tv-empty">Loading picks for {forYouViewer.name}…</p>
              {:else if forYouFeed && forYouFeed.sections.length > 0}
                {#each forYouFeed.sections as sec (sec.id)}
                  {#if sec.items.length > 0}
                    <section class="tv-section">
                      <h2>{sec.title}</h2>
                      <div class="cinema-grid">
                        {#each sec.items as item (`fy-${sec.id}-${item.media_type}-${item.tmdb_id}`)}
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
                                <img use:cachedImg={tmdbImageUrl(item.poster_url, 'w185', tvToken)} alt={item.title} decoding="async" />
                              {:else}
                                <div class="tv-poster-fallback">{item.title}</div>
                              {/if}
                            </div>
                          </button>
                        {/each}
                      </div>
                    </section>
                  {/if}
                {/each}
              {:else}
                <p class="tv-empty">No picks available yet — press Try Again.</p>
              {/if}
            {/if}
          {/if}
        </div>

        <!-- Right 1/3 Preview Pane (Hidden when Nav Bar focused; smoothly expands full-width below nav bar with continuous trailer!) -->
        <div
          class="tv-right-pane"
          class:expanded={Boolean(expandedItem)}
          class:tv-preview-hidden={hidePreviewPane}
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
            bind:this={previewPaneRef}
            item={expandedItem || focusedItem}
            {tvToken}
            dark={true}
            allowTrailerAutoPlay={effectiveTrailerAutoPlay}
            fillHeight={true}
            expanded={Boolean(expandedItem)}
            paused={Boolean(playingItemId || smartPlayReq) || hidePreviewPane || Boolean(selectedKey && focusedItem && selectedKey !== focusedItem.key && !expandedItem)}
            {installedApps}
            viewers={householdViewers}
            activeViewerId={activeTab === 'for_you' ? (forYouViewer?.id || '') : activeTab === 'movies' ? movieViewerFilter : activeTab === 'tv' ? tvViewerFilter : ''}
            onLaunchStreamingApp={requestStreamWithViewerPrompt}
            onListChanged={() => void loadHomeAndLibrary()}
            onPlayItem={(id, fromZero = false) => {
              requestPlayWithViewerPrompt(id, fromZero, expandedItem || focusedItem);
            }}
            onWatch={(it, fromZero = false) => {
              const id =
                it.watch_progress?.library_item_id ||
                it.library_item_id ||
                it.show_group?.watch_progress?.library_item_id ||
                it.show_group?.seasons?.[0]?.episodes?.[0]?.id;
              if (id) {
                requestPlayWithViewerPrompt(id, fromZero, it);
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

<!-- All modals & settings drawer stay INSIDE .tv-shell so live theme CSS variables apply immediately! -->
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

<!-- D-Pad-Friendly Streaming Platforms Dropdown Modal -->
{#if platformDropdownOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div
    class="tv-overlay-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label="Streaming platforms"
    tabindex={-1}
    onclick={(e) => {
      if (e.target === e.currentTarget) closePlatformDropdown();
    }}
  >
    <div class="tv-more-genres-modal tv-platform-modal">
      <h2 style="margin:0;font-size:1.15rem;">Streaming Platforms</h2>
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
          All Streaming Platforms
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

<!-- Library Movies/TV Viewer Filter Modal -->
{#if libViewerModalOpen}
  {@const curViewer = activeTab === 'tv' ? tvViewerFilter : movieViewerFilter}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div
    class="tv-overlay-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label="Filter by viewer"
    tabindex={-1}
    onclick={(e) => {
      if (e.target === e.currentTarget) {
        libViewerModalOpen = false;
        queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-viewer-btn]')?.focus());
      }
    }}
  >
    <div class="tv-more-genres-modal tv-lib-viewer-modal">
      <h2 style="margin:0;font-size:1.15rem;">Filter by Viewer</h2>
      <div class="tv-dropdown-grid">
        <button
          type="button"
          class="tv-chip"
          class:active={!curViewer}
          data-tv-focusable
          onclick={() => {
            if (activeTab === 'tv') tvViewerFilter = '';
            else {
              movieViewerFilter = '';
              movieAnchorRow = 0;
            }
            libViewerModalOpen = false;
            leftScrollEl?.scrollTo({ top: 0 });
            queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-viewer-btn]')?.focus());
          }}
        >
          All Viewers
        </button>
        {#each householdViewers as v (v.id)}
          <button
            type="button"
            class="tv-chip"
            class:active={curViewer === v.id}
            data-tv-focusable
            onclick={() => {
              if (activeTab === 'tv') tvViewerFilter = v.id;
              else {
                movieViewerFilter = v.id;
                movieAnchorRow = 0;
              }
              libViewerModalOpen = false;
              leftScrollEl?.scrollTo({ top: 0 });
              queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-viewer-btn]')?.focus());
            }}
          >
            <span class="tv-viewer-dot" style="background:{v.avatar_color || '#7c3aed'};"></span>
            <span>{v.name}</span>
          </button>
        {/each}
      </div>
    </div>
  </div>
{/if}

<!-- Library Movies/TV Genre Dropdown Modal -->
{#if libGenreModalOpen}
  {@const genreOpts = activeTab === 'tv' ? libraryTVGenreNames : libraryMovieGenreNames}
  {@const curGenre = activeTab === 'tv' ? tvGenreFilter : movieGenreFilter}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div
    class="tv-overlay-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label="Filter by genre"
    tabindex={-1}
    onclick={(e) => {
      if (e.target === e.currentTarget) {
        libGenreModalOpen = false;
        queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-genre-btn]')?.focus());
      }
    }}
  >
    <div class="tv-more-genres-modal tv-lib-genre-modal">
      <h2 style="margin:0;font-size:1.15rem;">Select Genre</h2>
      <div class="tv-dropdown-grid">
        <button
          type="button"
          class="tv-chip"
          class:active={!curGenre}
          data-tv-focusable
          onclick={() => {
            if (activeTab === 'tv') tvGenreFilter = '';
            else {
              activeMovieSection = null;
              movieGenreFilter = '';
              movieAnchorRow = 0;
            }
            libGenreModalOpen = false;
            leftScrollEl?.scrollTo({ top: 0 });
            queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-genre-btn]')?.focus());
          }}
        >
          All Genres
        </button>
        {#each genreOpts as g (g)}
          <button
            type="button"
            class="tv-chip"
            class:active={curGenre === g}
            data-tv-focusable
            onclick={() => {
              if (activeTab === 'tv') {
                tvGenreFilter = g;
                libGenreModalOpen = false;
                leftScrollEl?.scrollTo({ top: 0 });
                queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-genre-btn]')?.focus());
              } else {
                movieGenreFilter = g;
                movieAnchorRow = 0;
                libGenreModalOpen = false;
                const sec = allMovieGenreSections.find((s) => s.title.toLowerCase() === g.toLowerCase());
                if (sec) {
                  openMovieSection(sec);
                } else {
                  leftScrollEl?.scrollTo({ top: 0 });
                  queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-genre-btn]')?.focus());
                }
              }
            }}
          >
            {g}
          </button>
        {/each}
      </div>
    </div>
  </div>
{/if}

<!-- Library Movies/TV Sort Dropdown Modal -->
{#if libSortModalOpen}
  {@const curSort = activeTab === 'tv' ? tvSortBy : movieSortBy}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div
    class="tv-overlay-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label="Sort library"
    tabindex={-1}
    onclick={(e) => {
      if (e.target === e.currentTarget) {
        libSortModalOpen = false;
        queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-sort-btn]')?.focus());
      }
    }}
  >
    <div class="tv-more-genres-modal tv-lib-sort-modal">
      <h2 style="margin:0;font-size:1.15rem;">Sort By</h2>
      <div class="tv-dropdown-grid">
        {#each [['recent', 'Recently Added'], ['title', 'Title (A–Z)'], ['rating', 'Top Rated'], ['release_date', 'Release Date']] as [val, label] (val)}
          <button
            type="button"
            class="tv-chip"
            class:active={curSort === val}
            data-tv-focusable
            onclick={() => {
              if (activeTab === 'tv') tvSortBy = val as typeof tvSortBy;
              else { activeMovieSection = null; movieSortBy = val as typeof movieSortBy; movieAnchorRow = 0; }
              libSortModalOpen = false;
              leftScrollEl?.scrollTo({ top: 0 });
              queueMicrotask(() => document.querySelector<HTMLElement>('[data-tv-lib-sort-btn]')?.focus());
            }}
          >
            {label}
          </button>
        {/each}
      </div>
    </div>
  </div>
{/if}

<!-- Far-Right Gear TV Settings Drawer (inherits live theme CSS variables from .tv-shell!) -->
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
    <aside class="tv-settings-drawer" data-tv-modal-scroll>
      <h2 style="margin:0;font-size:1.3rem;">TV Settings</h2>

      {#if isNativeAPK}
        <section class="tv-settings-group tv-settings-update-top">
          <div style="display:flex;align-items:center;gap:0.65rem;flex-wrap:wrap;">
            <button
              type="button"
              class="tv-btn"
              class:tv-btn-primary={updateAvailable}
              disabled={checkingUpdate}
              data-tv-focusable
              onclick={() => void handleTopSettingsUpdateClick()}
            >
              {#if checkingUpdate}
                Checking…
              {:else if updateAvailable && latestAppVersion}
                Update to {latestAppVersion}
              {:else}
                Check for Update
              {/if}
            </button>
            {#if updateCheckMsg}
              <span style="font-size:0.84rem;color:#94a3b8;">{updateCheckMsg}</span>
            {/if}
          </div>
        </section>
      {/if}

      <section class="tv-settings-group">
        <h3>Auto-Play Trailers on Focus</h3>
        <div style="display:flex;gap:0.6rem;flex-wrap:wrap;align-items:flex-start;">
          <button
            type="button"
            class="tv-btn"
            class:tv-btn-primary={mediaStore.uiPrefs.autoplay_trailers}
            data-tv-focusable
            onclick={() => {
              delayDropdownOpen = false;
              sessionTrailerAutoPlay = null;
              void mediaStore.saveUIPrefs(
                { autoplay_trailers: !mediaStore.uiPrefs.autoplay_trailers },
                tvToken,
                'tv'
              );
            }}
          >
            {mediaStore.uiPrefs.autoplay_trailers ? 'Auto-Play: ON' : 'Auto-Play: OFF'}
          </button>
          {#if mediaStore.uiPrefs.autoplay_trailers}
            <div class="tv-dropdown-anchor">
              <button
                type="button"
                class="tv-btn"
                aria-expanded={delayDropdownOpen}
                data-tv-focusable
                data-tv-delay-dropdown
                onclick={openDelayDropdown}
              >
                <span>Delay: {Math.min(10, Math.max(1, mediaStore.uiPrefs.trailer_delay_sec || 5))}s</span>
                {@render chevronDown(delayDropdownOpen)}
              </button>
              {#if delayDropdownOpen}
                <div class="tv-inline-dropdown" role="listbox" aria-label="Trailer countdown delay">
                  {#each [1, 2, 3, 4, 5, 6, 7, 8, 9, 10] as sec (sec)}
                    <button
                      type="button"
                      class="tv-inline-opt"
                      class:active={mediaStore.uiPrefs.trailer_delay_sec === sec}
                      data-tv-focusable
                      onclick={() => {
                        void mediaStore.saveUIPrefs({ trailer_delay_sec: sec }, tvToken, 'tv');
                        closeDelayDropdown();
                      }}
                    >
                      {sec} {sec === 1 ? 'second' : 'seconds'}
                    </button>
                  {/each}
                </div>
              {/if}
            </div>
          {/if}
        </div>
      </section>

      <section class="tv-settings-group">
        <h3>Discover Region &amp; Language</h3>
        <div style="display:flex;gap:0.55rem;flex-wrap:wrap;align-items:flex-start;">
          <div class="tv-dropdown-anchor">
            <button
              type="button"
              class="tv-btn"
              aria-expanded={regionDropdownOpen}
              data-tv-focusable
              data-tv-region-dropdown
              onclick={toggleRegionDropdown}
            >
              <span>Region: {discoverRegion}</span>
              {@render chevronDown(regionDropdownOpen)}
            </button>
            {#if regionDropdownOpen}
              <div class="tv-inline-dropdown" role="listbox" aria-label="Discover region">
                {#each DISCOVER_REGION_OPTS as opt (opt.code)}
                  <button
                    type="button"
                    class="tv-inline-opt"
                    class:active={discoverRegion === opt.code}
                    data-tv-focusable
                    onclick={() => {
                      discoverRegion = opt.code;
                      closeRegionDropdown();
                      saveDiscoverPrefs();
                    }}
                  >
                    {opt.label}
                  </button>
                {/each}
              </div>
            {/if}
          </div>

          <div class="tv-dropdown-anchor">
            <button
              type="button"
              class="tv-btn"
              aria-expanded={langDropdownOpen}
              data-tv-focusable
              data-tv-lang-dropdown
              onclick={toggleLangDropdown}
            >
              <span>Language: {DISCOVER_LANG_OPTS.find((l) => l.code === discoverOrigLang)?.label || discoverOrigLang}</span>
              {@render chevronDown(langDropdownOpen)}
            </button>
            {#if langDropdownOpen}
              <div class="tv-inline-dropdown" role="listbox" aria-label="Discover language">
                {#each DISCOVER_LANG_OPTS as opt (opt.code)}
                  <button
                    type="button"
                    class="tv-inline-opt"
                    class:active={discoverOrigLang === opt.code}
                    data-tv-focusable
                    onclick={() => {
                      discoverOrigLang = opt.code;
                      closeLangDropdown();
                      saveDiscoverPrefs();
                    }}
                  >
                    {opt.label}
                  </button>
                {/each}
              </div>
            {/if}
          </div>

          <button
            type="button"
            class="tv-btn"
            class:tv-btn-primary={discoverMajorOnly}
            data-tv-focusable
            onclick={() => {
              discoverMajorOnly = !discoverMajorOnly;
              saveDiscoverPrefs();
            }}
          >
            Major Releases: {discoverMajorOnly ? 'ON' : 'OFF'}
          </button>
        </div>
      </section>

      <section class="tv-settings-group">
        <h3>App Theme</h3>
        <div class="tv-theme-grid">
          {#each CINEMA_THEMES as th (th.id)}
            <button
              type="button"
              class="tv-theme-btn"
              class:active={themeId === th.id}
              data-tv-focusable
              onclick={() => selectTheme(th.id)}
            >
              <span class="tv-theme-swatch" style="background:{th.swatch};"></span>
              <span>{th.name}</span>
            </button>
          {/each}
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
              onclick={() => mediaStore.setGridColumns(cols, tvToken, 'tv')}
            >
              {cols}×
            </button>
          {/each}
        </div>
      </section>

      {#if hasDeviceSettings}
        <section class="tv-settings-group">
          <h3>Cross-App Continue Watching</h3>
          <div style="display:flex;gap:0.55rem;flex-wrap:wrap;align-items:center;">
            <span class="status-pill {watchTrackerEnabled ? 'ok' : 'warn'}">
              {watchTrackerEnabled ? 'Active (YouTube, Netflix, Prime…)' : 'Notification Access Needed'}
            </span>
            <button
              type="button"
              class="tv-btn"
              data-tv-focusable
              onclick={() => getTVBridge()?.openNotificationListenerSettings?.()}
            >
              {watchTrackerEnabled ? 'Manage Access' : 'Enable Tracker'}
            </button>
          </div>
        </section>

        <section class="tv-settings-group">
          <h3>Remote Buttons</h3>
          <div style="display:flex;gap:0.55rem;flex-wrap:wrap;align-items:center;">
            <span class="status-pill {remoteRemapperEnabled ? 'ok' : 'warn'}">
              {remoteRemapperEnabled ? 'Hardware Partner-Key Intercept: Enabled' : 'Hardware Partner-Key Intercept: Off'}
            </span>
            <button
              type="button"
              class="tv-btn tv-btn-primary"
              data-tv-focusable
              onclick={openRemoteButtonsPage}
            >
              Remote Buttons ({remoteMappings.filter((m) => m.action).length} mapped)
            </button>
          </div>
        </section>

        <section class="tv-settings-group">
          <h3>Device Settings (Android TV)</h3>
          <div style="display:flex;gap:0.55rem;flex-wrap:wrap;">
            <button type="button" class="tv-btn" data-tv-focusable onclick={() => openDeviceSettings('main')}>
              ⚙ All Device Settings
            </button>
            <button type="button" class="tv-btn" data-tv-focusable onclick={() => openDeviceSettings('wifi')}>
              Network / Wi-Fi
            </button>
            <button type="button" class="tv-btn" data-tv-focusable onclick={() => openDeviceSettings('bluetooth')}>
              Remotes &amp; Bluetooth
            </button>
            <button type="button" class="tv-btn" data-tv-focusable onclick={() => openDeviceSettings('display')}>
              Display
            </button>
            <button type="button" class="tv-btn" data-tv-focusable onclick={() => openDeviceSettings('apps')}>
              Apps
            </button>
          </div>
        </section>
      {/if}

      <section class="tv-settings-group">
        <h3>Server &amp; App</h3>
        <p style="margin:0;color:#94a3b8;font-size:0.88rem;word-break:break-all;">
          Connected server: <strong style="color:#e2e8f0;">{pairOrigin}</strong>
        </p>
        <div style="display:flex;gap:0.55rem;flex-wrap:wrap;">
          <button type="button" class="tv-btn tv-btn-primary" data-tv-focusable onclick={() => void reloadTVApp()}>
            Reload App
          </button>
          {#if tvToken}
            <button
              type="button"
              class="tv-btn"
              style="background:#450a0a;border-color:#ef4444;"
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

{#if remoteButtonsOpen}
  <RemoteButtonsModal
    bind:this={remoteButtonsRef}
    {tvToken}
    {installedApps}
    onClose={closeRemoteButtonsPage}
    onMappingsSaved={(list) => {
      remoteMappings = list;
    }}
  />
{/if}

{#if searchKeyboardOpen && activeTab === 'search'}
  <TVCompactKeyboard
    value={searchQuery}
    onInput={(next) => {
      searchQuery = next;
      onSearchInput();
    }}
    onClear={() => {
      searchQuery = '';
      searchRemoteItems = [];
    }}
    onClose={() => {
      searchKeyboardOpen = false;
      queueMicrotask(() => {
        document.querySelector<HTMLInputElement>('[data-tv-search-input]')?.focus({ preventScroll: true });
      });
    }}
  />
{/if}

<!-- Android TV All Apps & Pin Manager Overlay -->
{#if allAppsOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events -->
  <div
    class="tv-overlay-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label="All Android TV Apps"
    tabindex={-1}
    onclick={(e) => {
      if (e.target === e.currentTarget) closeAllAppsModal();
    }}
  >
    <div class="tv-all-apps-modal">
      <div class="tv-all-apps-header">
        <div>
          <h2 style="margin:0;font-size:1.25rem;">All Apps ({installedApps.length})</h2>
          <p style="margin:0.15rem 0 0;font-size:0.82rem;color:#94a3b8;">
            Select an app to launch, or press ★ to pin/unpin it on your Home row.
          </p>
        </div>
        <div style="display:flex;gap:0.5rem;align-items:center;">
          <button
            type="button"
            class="tv-btn tv-btn-primary"
            data-tv-focusable
            onclick={openAndroidSystemSettings}
          >
            ⚙ Android Settings
          </button>
          <button type="button" class="tv-btn" data-tv-focusable onclick={closeAllAppsModal}>
            Done
          </button>
        </div>
      </div>

      {#if installedApps.length === 0}
        <p class="tv-empty">No Android TV apps reported by PackageManager.</p>
      {:else}
        <div class="tv-all-apps-grid" data-tv-modal-scroll>
          {#each installedApps as app (app.packageName)}
            {@const pinned = isAppPinned(app.packageName)}
            <div class="tv-all-apps-row">
              <button
                type="button"
                class="tv-all-apps-launch"
                data-tv-focusable
                onclick={() => {
                  closeAllAppsModal();
                  launchTVApp(app.packageName);
                }}
              >
                <span class="tv-all-apps-icon" class:is-banner={Boolean(app.isBanner)}>
                  {#if app.iconDataUrl}
                    <img src={app.iconDataUrl} alt="" decoding="async" />
                  {:else}
                    <span class="tv-app-monogram">{app.label.slice(0, 2).toUpperCase()}</span>
                  {/if}
                </span>
                <span class="tv-all-apps-name">{app.label}</span>
              </button>
              <button
                type="button"
                class="tv-all-apps-pin"
                class:pinned
                aria-label={pinned ? `Unpin ${app.label}` : `Pin ${app.label}`}
                title={pinned ? 'Pinned on Home' : 'Pin to Home'}
                data-tv-focusable
                onclick={() => togglePinApp(app.packageName)}
              >
                {pinned ? '★' : '☆'}
              </button>
            </div>
          {/each}
        </div>
      {/if}
    </div>
  </div>
{/if}

{#if quickMenu}
  <div
    class="tv-ctx-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label="Quick actions"
    tabindex="-1"
    onclick={(e) => {
      if (e.target === e.currentTarget) closeQuickMenu();
    }}
    onkeydown={(e) => {
      if (e.key === 'Escape' || e.key === 'Backspace') {
        e.preventDefault();
        closeQuickMenu();
      }
    }}
  >
    <div class="tv-context-menu">
      {#if quickMenu.kind === 'cand'}
        {@const c = quickMenu.cand}
        {@const ownedMovieId = c.media_type !== 'tv' ? c.library_item_id || c.watch_progress?.library_item_id || '' : ''}
        <div class="tv-ctx-head">
          <strong>{c.title}</strong>
        </div>
        <div class="tv-ctx-actions">
          {#if ownedMovieId}
            <button
              type="button"
              class="tv-btn"
              data-tv-focusable
              onclick={() => {
                closeQuickMenu();
                requestPlayWithViewerPrompt(ownedMovieId, false, c);
              }}
            >
              PLAY
            </button>
          {/if}
          <button
            type="button"
            class="tv-btn"
            data-tv-focusable
            onclick={() => {
              closeQuickMenu();
              openTileDetails(c);
            }}
          >
            {c.media_type === 'tv' ? 'Open Seasons' : 'Details'}
          </button>
          {#if !ownedMovieId && c.tmdb_id}
            <button
              type="button"
              class="tv-btn"
              data-tv-focusable
              onclick={() => void quickSaveForLater(c)}
            >
              Save for Later
            </button>
            {#if c.local_status !== 'in_library' && !c.library_item_id}
              <button
                type="button"
                class="tv-btn"
                data-tv-focusable
                onclick={() => void quickHideCandidate(c)}
              >
                Hide Item
              </button>
            {/if}
          {/if}
          {#if ownedMovieId}
            <button
              type="button"
              class="tv-btn tv-ctx-danger"
              data-tv-focusable
              onclick={() => {
                quickMenu = null;
                tvDeleteTarget = { id: ownedMovieId, title: c.title, mediaType: 'movie' };
              }}
            >
              🗑 Delete / Re-download Movie
            </button>
          {/if}
          <button type="button" class="tv-btn" data-tv-focusable onclick={closeQuickMenu}>
            Cancel
          </button>
        </div>
      {:else}
        {@const ext = quickMenu.ext}
        <div class="tv-ctx-head">
          <strong>{ext.title}</strong>
        </div>
        <div class="tv-ctx-actions">
          <button
            type="button"
            class="tv-btn"
            data-tv-focusable
            onclick={() => {
              closeQuickMenu();
              resumeExternalContinueWatching(ext);
            }}
          >
            ▶ Open in {ext.app_name}
          </button>
          <button
            type="button"
            class="tv-btn tv-ctx-danger"
            data-tv-focusable
            onclick={() => void quickRemoveExternalWatch(ext)}
          >
            ✕ Remove from Continue Watching
          </button>
          <button type="button" class="tv-btn" data-tv-focusable onclick={closeQuickMenu}>
            Cancel
          </button>
        </div>
      {/if}
    </div>
  </div>
{/if}

<LibraryDeleteDialog
  open={Boolean(tvDeleteTarget)}
  libraryItemId={tvDeleteTarget?.id || ''}
  title={tvDeleteTarget?.title || ''}
  mediaType={tvDeleteTarget?.mediaType || 'movie'}
  {tvToken}
  dark={true}
  onClose={() => (tvDeleteTarget = null)}
  onCompleted={() => {
    tvDeleteTarget = null;
    discoverCache.clear();
    void loadHomeAndLibrary();
  }}
/>

{#if exitPromptVisible}
  <div class="tv-exit-toast" role="status">Press Back again to exit</div>
{/if}

{#if whoPrompt && householdViewers.length > 0}
  <WhosWatchingModal
    viewers={householdViewers}
    onSelect={handleWhoViewerSelected}
    onCancel={() => (whoPrompt = null)}
  />
{/if}

{#if smartPlayReq && householdViewers.length > 0}
  <SmartPlayMenu
    itemId={smartPlayReq.itemId}
    title={smartPlayReq.title}
    viewers={householdViewers}
    statuses={smartPlayReq.statuses}
    {tvToken}
    onPlay={handleSmartPlaySelected}
    onCancel={() => (smartPlayReq = null)}
  />
{/if}

{#if playingItemId}
  <CinemaPlayer
    itemId={playingItemId}
    {tvToken}
    viewerId={playingViewerId}
    resumeSecOverride={playResumeSec}
    startFromZero={playStartFromZero}
    coverUrl={expandedItem?.backdrop_url || expandedItem?.poster_url || focusedItem?.backdrop_url || focusedItem?.poster_url || ''}
    titleHint={expandedItem?.title || focusedItem?.title || ''}
    onProgressSaved={(wp) => applyWatchProgressToState(wp)}
    onClose={() => {
      playStartFromZero = false;
      playingViewerId = '';
      playResumeSec = null;
      closeModalAndRestoreFocus();
      void loadHomeAndLibrary();
    }}
    onPlayNext={(nextId) => {
      playStartFromZero = false;
      playResumeSec = null;
      playingItemId = nextId;
    }}
  />
{/if}
</div>

<style>
  .tv-shell {
    height: 100vh;
    height: 100dvh;
    overflow: hidden;
    background: var(--tv-bg, #070b14);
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

  .tv-pair-layout {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 2.5rem;
    flex-wrap: wrap;
  }

  .tv-pair-qr-box {
    background: #ffffff;
    padding: 0.9rem;
    border-radius: 20px;
    display: inline-flex;
    flex-shrink: 0;
  }

  .tv-pair-info {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 1rem;
  }

  .tv-pair-code {
    font-size: clamp(2.4rem, 6vw, 3.6rem);
    font-weight: 800;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    letter-spacing: 0.16em;
    padding: 0.65rem 1.8rem;
    border-radius: 16px;
    background: var(--tv-accent-soft, #2e1065);
    border: 0;
    color: #fff;
  }

  /* Flush, flat, sharp top navigation bar — opaque for zero GPU alpha-blending overhead */
  .tv-topbar {
    flex-shrink: 0;
    margin: 0;
    padding: 0;
    border: none;
    background: var(--tv-topbar, #050812);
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
    padding: 0.65rem 1.2rem;
    border: none;
    border-radius: 0;
    background: transparent;
    color: #e2e8f0;
    font: inherit;
    font-size: 0.98rem;
    font-weight: 600;
    cursor: pointer;
    position: relative;
  }

  .tv-nav-tab.active {
    color: #ffffff;
    box-shadow: inset 0 -3px 0 #ffffff;
  }

  .tv-nav-tab:hover {
    background: rgba(255, 255, 255, 0.1);
    color: #ffffff;
  }

  .tv-nav-tab:focus,
  .tv-nav-tab:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
    box-shadow: inset 0 -3px 0 #ffffff;
  }

  .tv-topbar-actions {
    margin-left: auto;
    display: flex;
    align-items: stretch;
    gap: 0;
  }

  .tv-gear-btn {
    padding: 0.65rem 1.25rem;
    font-size: 1.2rem;
    line-height: 1;
  }

  /* Clean Single-Row Lower Filter Bar (Movies, TV, Discover) — borderless floating strip */
  .tv-subbar {
    flex-shrink: 0;
    display: flex;
    align-items: center;
    flex-wrap: nowrap;
    gap: 0.45rem;
    padding: 0.36rem 0.95rem;
    background: transparent;
    border: 0;
    overflow-x: auto;
    scrollbar-width: none;
  }

  .tv-subbar-group {
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
    flex-shrink: 0;
  }

  .tv-subbar-sep {
    width: 1px;
    height: 16px;
    background: rgba(255, 255, 255, 0.14);
    margin: 0 0.2rem;
    flex-shrink: 0;
  }

  .tv-sub-btn {
    border: 0;
    border-radius: 999px;
    background: var(--tv-card, #111827);
    color: #ffffff;
    padding: 0.28rem 0.72rem;
    font: inherit;
    font-size: 0.84rem;
    font-weight: 600;
    white-space: nowrap;
    cursor: pointer;
    flex-shrink: 0;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .tv-sub-btn:hover {
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .tv-sub-btn.active {
    background: #20273a;
    color: #ffffff;
  }

  .tv-sub-dropdown {
    background: #121622;
  }

  .tv-sub-dropdown.active {
    background: #20273a;
  }

  .tv-sub-right {
    margin-left: auto;
  }

  .tv-sub-btn:focus,
  .tv-sub-btn:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .tv-sub-btn:active,
  .tv-btn:active,
  .tv-chip:active,
  .tv-theme-btn:active,
  .tv-alpha-btn:active,
  .tv-inline-opt:active,
  .tv-nav-tab:active,
  .tv-section-link:active,
  .tv-all-apps-launch:active,
  .tv-all-apps-pin:active,
  :global(.tv-btn-pulsing) {
    animation: btnPulse 220ms ease-out;
  }

  @keyframes btnPulse {
    0% {
      filter: brightness(1);
      box-shadow: 0 0 0 0 transparent;
    }
    45% {
      filter: brightness(1.38);
      box-shadow: 0 0 0 2px rgba(255, 255, 255, 0.45), 0 0 20px var(--tv-accent, #7c3aed);
    }
    100% {
      filter: brightness(1);
      box-shadow: 0 0 0 0 transparent;
    }
  }

  /* Color-only focus pulse (zero transform scale bounce) */
  @keyframes tvFocusPulse {
    0%, 100% {
      filter: brightness(1);
    }
    50% {
      filter: brightness(1.24);
    }
  }

  .tv-gear-btn {
    position: relative;
  }

  .tv-gear-update-badge {
    position: absolute;
    top: 4px;
    right: 4px;
    width: 16px;
    height: 16px;
    border-radius: 999px;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
    font-size: 0.64rem;
    font-weight: 900;
    line-height: 1;
    display: grid;
    place-items: center;
    box-shadow: 0 0 10px var(--tv-accent, #7c3aed);
    pointer-events: none;
  }

  .tv-settings-update-top {
    padding-bottom: 0.4rem;
  }

  @keyframes tvTabFocusPulse {
    0%, 100% {
      filter: brightness(1);
    }
    50% {
      filter: brightness(1.26);
    }
  }

  .tv-nav-tab:focus,
  .tv-nav-tab:focus-visible {
    animation: tvTabFocusPulse 1.3s ease-in-out infinite;
  }

  .tv-sub-btn {
    display: inline-flex;
    align-items: center;
    gap: 0.38rem;
  }

  .tv-viewer-dot {
    width: 8px;
    height: 8px;
    border-radius: 999px;
    flex-shrink: 0;
  }

  .tv-foryou-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    margin: 0.05rem 0 0.25rem;
  }

  .tv-foryou-title {
    margin: 0;
    font-size: 1.32rem;
    font-weight: 800;
    letter-spacing: -0.02em;
    color: #f8fafc;
  }

  .tv-foryou-refresh {
    padding: 0.36rem 0.82rem;
    font-size: 0.84rem;
    border-radius: 999px;
  }

  .tv-sub-btn:focus,
  .tv-sub-btn:focus-visible,
  .tv-btn:focus,
  .tv-btn:focus-visible,
  .tv-chip:focus,
  .tv-chip:focus-visible,
  .tv-theme-btn:focus,
  .tv-theme-btn:focus-visible,
  .tv-alpha-btn:focus,
  .tv-alpha-btn:focus-visible,
  .tv-section-link:focus,
  .tv-section-link:focus-visible,
  .tv-inline-opt:focus,
  .tv-inline-opt:focus-visible,
  .tv-all-apps-launch:focus,
  .tv-all-apps-launch:focus-visible,
  .tv-all-apps-pin:focus,
  .tv-all-apps-pin:focus-visible {
    animation: tvFocusPulse 1.3s ease-in-out infinite;
  }

  .tv-dropdown-grid {
    display: flex;
    flex-wrap: wrap;
    gap: 0.45rem;
    max-height: 60vh;
    overflow-y: auto;
  }

  .tv-search-box {
    display: flex;
    gap: 0.6rem;
    align-items: center;
    margin-bottom: 0.75rem;
  }

  .tv-search-input {
    flex: 1;
    min-width: 0;
    background: #121622;
    color: #f8fafc;
    border: 0;
    border-radius: 10px;
    padding: 0.62rem 0.95rem;
    font: inherit;
    font-size: 1rem;
  }

  .tv-search-input:focus {
    outline: none;
    background: color-mix(in srgb, var(--tv-accent, #7c3aed) 24%, #121622);
  }

  .tv-theme-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 0.5rem;
  }

  .tv-theme-btn {
    display: flex;
    align-items: center;
    gap: 0.55rem;
    padding: 0.52rem 0.72rem;
    border-radius: 10px;
    background: #121622;
    border: 0;
    color: #ffffff;
    font: inherit;
    font-size: 0.85rem;
    font-weight: 600;
    cursor: pointer;
    text-align: left;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .tv-theme-btn.active {
    background: #20273a;
  }

  .tv-theme-btn:hover,
  .tv-theme-btn:focus,
  .tv-theme-btn:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .tv-theme-swatch {
    width: 16px;
    height: 16px;
    border-radius: 999px;
    flex-shrink: 0;
    border: 0;
  }

  .tv-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 0.38rem;
    background: var(--tv-card, #111827);
    color: #ffffff;
    border: 0;
    border-radius: 10px;
    padding: 0.52rem 1.05rem;
    font: inherit;
    font-size: 0.92rem;
    font-weight: 600;
    cursor: pointer;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .tv-chip {
    background: var(--tv-card, #111827);
    color: #ffffff;
    border: 0;
    border-radius: 999px;
    padding: 0.36rem 0.88rem;
    font: inherit;
    font-size: 0.85rem;
    font-weight: 600;
    cursor: pointer;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .tv-chip.active,
  .tv-btn-primary {
    background: #20273a;
    color: #ffffff;
  }

  .tv-btn:hover,
  .tv-btn:focus,
  .tv-btn:focus-visible,
  .tv-chip:hover,
  .tv-chip:focus,
  .tv-chip:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .tv-card:focus,
  .tv-card:focus-visible {
    outline: none;
    transform: scale(1.22);
    z-index: 25;
    box-shadow: 0 18px 34px -8px rgba(0, 0, 0, 0.92);
  }

  .tv-main {
    flex: 1;
    min-height: 0;
    overflow: hidden;
    padding: 0.65rem 0.95rem 0.75rem;
    display: flex;
    flex-direction: column;
  }

  /* 2/3 Left + 1/3 Right Cinema Split — switches to Full-Screen 1-column when Nav Bar is focused */
  .tv-split-body {
    position: relative;
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: minmax(0, 2fr) minmax(0, 1fr);
    gap: 0.9rem;
    overflow: hidden;
  }

  .tv-split-body.tv-fullscreen-grid {
    grid-template-columns: minmax(0, 1fr);
    gap: 0;
  }

  .tv-left-scroll {
    grid-column: 1;
    height: 100%;
    min-height: 0;
    overflow-y: auto;
    overflow-x: hidden;
    padding: 0.35rem 1.25rem 2.2rem 1.25rem;
    display: flex;
    flex-direction: column;
    gap: 0.65rem;
    scrollbar-width: thin;
    scrollbar-color: rgba(148, 163, 184, 0.35) transparent;
  }

  .tv-section {
    position: relative;
  }

  .tv-left-scroll :global(.cinema-grid) {
    gap: 0.68rem;
    padding: 1.15rem 0.25rem;
    overflow: visible;
  }

  .tv-left-behind {
    visibility: hidden;
    pointer-events: none;
  }

  /* Permanent right 1/3 pane -> smoothly expands FULL WIDTH below top nav bar without unmounting <video> */
  .tv-right-pane {
    grid-column: 2;
    height: 100%;
    min-height: 0;
    overflow: hidden;
    contain: layout paint;
  }

  .tv-right-pane.tv-preview-hidden {
    display: none;
  }

  .tv-right-pane.expanded {
    grid-column: 1 / -1;
    position: absolute;
    inset: 0;
    width: 100%;
    z-index: 25;
  }

  .tv-actor-banner {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    padding: 0.65rem 0.85rem;
    border-radius: 12px;
    background: var(--tv-surface, #0b1120);
    border: 0;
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
    border: 0;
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
    position: relative;
    z-index: 1;
    margin: 0;
    font-size: 1.05rem;
    letter-spacing: -0.01em;
  }

  .tv-section-header {
    position: relative;
    z-index: 1;
    display: flex;
    align-items: center;
    gap: 0.65rem;
    margin-bottom: 0;
  }

  .tv-section-link {
    display: inline-flex;
    align-items: center;
    gap: 0.55rem;
    background: transparent;
    border: 0;
    border-radius: 8px;
    padding: 0.24rem 0.55rem 0.24rem 0.3rem;
    color: #f8fafc;
    font: inherit;
    font-size: 1.05rem;
    font-weight: 700;
    cursor: pointer;
  }

  .tv-caret-svg,
  .tv-arrow-svg {
    flex-shrink: 0;
    display: inline-block;
    transition: transform 140ms ease;
  }

  .tv-caret-svg.open {
    transform: rotate(180deg);
  }

  .tv-section-arrow {
    display: inline-flex;
    align-items: center;
    gap: 0.32rem;
    font-size: 0.92rem;
    font-weight: 700;
    color: var(--tv-focus, #38bdf8);
    opacity: 0.92;
  }

  .tv-section-link:hover,
  .tv-section-link:focus,
  .tv-section-link:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .tv-section-link:focus .tv-section-arrow,
  .tv-section-link:focus-visible .tv-section-arrow {
    color: #ffffff;
    opacity: 1;
  }

  .tv-alpha-bar {
    display: flex;
    flex-wrap: wrap;
    gap: 0.25rem;
    margin-bottom: 0.4rem;
  }

  .tv-alpha-btn {
    min-width: 30px;
    padding: 0.22rem 0.48rem;
    border-radius: 6px;
    border: 0;
    background: var(--tv-card, #111827);
    color: #ffffff;
    font: inherit;
    font-size: 0.78rem;
    font-weight: 700;
    cursor: pointer;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .tv-alpha-btn.active {
    background: #20273a;
    color: #ffffff;
  }

  .tv-alpha-btn:hover,
  .tv-alpha-btn:focus,
  .tv-alpha-btn:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .tv-card {
    position: relative;
    background: transparent;
    border: 0;
    border-radius: 8px;
    overflow: hidden;
    padding: 0;
    text-align: left;
    color: inherit;
    cursor: pointer;
    transform-origin: center center;
    transition: transform 160ms cubic-bezier(0.22, 1, 0.36, 1), opacity 160ms ease, box-shadow 160ms ease;
    will-change: transform;
  }

  .tv-card.selected {
    outline: none;
  }

  /* True 2:3 theatrical poster aspect ratio — zero top/bottom title cropping on artwork-only tiles */
  .tv-poster {
    position: relative;
    aspect-ratio: 2 / 3;
    background: var(--tv-surface, #17192f);
    overflow: hidden;
  }

  .tv-poster img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    object-position: center;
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

  .tv-progress-bar {
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    height: 4px;
    background: #000000;
  }

  .tv-progress-bar > div {
    height: 100%;
    background: var(--tv-accent, #7c3aed);
  }

  .tv-ext-app-badge {
    position: absolute;
    left: 6px;
    bottom: 9px;
    padding: 0.12rem 0.42rem;
    border-radius: 6px;
    background: rgba(5, 8, 18, 0.88);
    color: #f8fafc;
    font-size: 0.66rem;
    font-weight: 700;
    letter-spacing: 0.01em;
    pointer-events: none;
  }

  .tv-dropdown-anchor {
    position: relative;
    display: inline-flex;
    flex-direction: column;
  }

  .tv-inline-dropdown {
    position: absolute;
    top: calc(100% + 0.3rem);
    left: 0;
    min-width: 170px;
    max-height: 220px;
    overflow-y: auto;
    z-index: 95;
    background: var(--tv-card, #111827);
    border: 0;
    border-radius: 12px;
    padding: 0.3rem;
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
  }

  .tv-inline-opt {
    width: 100%;
    text-align: left;
    border: 0;
    border-radius: 8px;
    background: #121622;
    color: #ffffff;
    padding: 0.4rem 0.68rem;
    font: inherit;
    font-size: 0.86rem;
    font-weight: 600;
    cursor: pointer;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .tv-inline-opt.active {
    background: #20273a;
    color: #ffffff;
  }

  .tv-inline-opt:hover,
  .tv-inline-opt:focus,
  .tv-inline-opt:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .tv-empty {
    color: #94a3b8;
    font-size: 1rem;
  }

  .tv-toast {
    margin: 0.75rem 1.6rem 0;
    padding: 0.8rem 1.15rem;
    border-radius: 14px;
    background: var(--tv-surface, #0b1120);
    border: 0;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 1rem;
  }

  .tv-overlay-backdrop {
    position: fixed;
    inset: 0;
    z-index: 85;
    background: rgba(2, 6, 23, 0.82);
    display: flex;
    justify-content: flex-end;
    align-items: stretch;
  }

  .tv-settings-drawer {
    width: min(460px, 92vw);
    height: 100%;
    max-height: 100dvh;
    background: var(--tv-surface, #0b1120);
    border-left: 0;
    padding: 1.5rem 1.5rem 3rem;
    display: flex;
    flex-direction: column;
    gap: 1.2rem;
    overflow-y: auto;
    overscroll-behavior: contain;
    color: #f8fafc;
  }

  .tv-settings-group {
    display: flex;
    flex-direction: column;
    gap: 0.65rem;
    padding-top: 0.65rem;
    border-top: 0;
  }

  .tv-settings-group h3 {
    margin: 0;
    font-size: 0.95rem;
    color: #cbd5e1;
  }

  .tv-more-genres-modal {
    margin: auto;
    width: min(640px, 92vw);
    background: var(--tv-surface, #0b1120);
    border: 0;
    border-radius: 18px;
    padding: 1.4rem;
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
    background: var(--tv-surface, #0b1120);
    border: 0;
    color: #f8fafc;
    padding: 0.7rem 1.4rem;
    border-radius: 999px;
    font-weight: 700;
    font-size: 1rem;
  }

  /* Curated Home horizontal strips (Row 0 App Switcher + Row 1 Popular Unwatched + Row 2 Popular on Discover) */
  .tv-home-row-section {
    display: flex;
    flex-direction: column;
    gap: 0.4rem;
  }

  .tv-home-strip {
    display: flex;
    flex-wrap: nowrap;
    gap: 0.72rem;
    overflow-x: auto;
    overflow-y: visible;
    padding: 1.15rem 1.3rem;
    scrollbar-width: none;
  }

  .tv-home-strip::-webkit-scrollbar {
    display: none;
  }

  .tv-strip-card {
    flex: 0 0 clamp(118px, 12.2vw, 154px);
    width: clamp(118px, 12.2vw, 154px);
  }

  .tv-apps-strip {
    gap: 0.72rem;
    padding: 0.95rem 0.65rem 0.95rem 0.35rem;
  }

  .tv-app-tile {
    position: relative;
    flex: 0 0 132px;
    width: 132px;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 0.35rem;
    padding: 0.45rem 0.4rem 0.42rem;
    border-radius: 12px;
    background: #121622;
    border: 0;
    color: #ffffff;
    font: inherit;
    cursor: pointer;
    transform-origin: center center;
    transition: transform 160ms cubic-bezier(0.22, 1, 0.36, 1), background-color 140ms ease;
    will-change: transform;
  }

  .tv-app-tile:hover,
  .tv-app-tile:focus,
  .tv-app-tile:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
    transform: scale(1.16);
    z-index: 25;
  }

  .tv-app-icon-wrap {
    width: 112px;
    height: 62px;
    border-radius: 8px;
    background: var(--tv-surface, #0b1120);
    overflow: hidden;
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .tv-app-icon-wrap img {
    max-width: 52px;
    max-height: 52px;
    object-fit: contain;
    display: block;
  }

  .tv-app-icon-wrap.is-banner img {
    width: 100%;
    height: 100%;
    max-width: 100%;
    max-height: 100%;
    object-fit: cover;
  }

  .tv-app-all-icon {
    font-size: 1.7rem;
    font-weight: 700;
    color: var(--tv-focus, #38bdf8);
    background: var(--tv-accent-soft, #2e1065);
  }

  .tv-app-monogram {
    font-size: 1.15rem;
    font-weight: 800;
    color: #cbd5e1;
  }

  .tv-app-label {
    width: 100%;
    text-align: center;
    font-size: 0.78rem;
    font-weight: 600;
    line-height: 1.15;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .tv-all-apps-modal {
    margin: auto;
    width: min(860px, 94vw);
    max-height: 86vh;
    background: var(--tv-surface, #0b1120);
    border: 0;
    border-radius: 18px;
    padding: 1.25rem 1.35rem;
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
    color: #f8fafc;
    overflow: hidden;
  }

  .tv-all-apps-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    flex-wrap: wrap;
    padding-bottom: 0.45rem;
    border-bottom: 0;
  }

  .tv-all-apps-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 0.55rem;
    overflow-y: auto;
    padding: 0.15rem 0.2rem 0.35rem;
    scrollbar-width: thin;
  }

  .tv-all-apps-row {
    display: flex;
    align-items: stretch;
    gap: 0.35rem;
    min-width: 0;
  }

  .tv-all-apps-launch {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 0.65rem;
    padding: 0.45rem 0.68rem;
    border-radius: 10px;
    background: #121622;
    border: 0;
    color: #ffffff;
    font: inherit;
    font-size: 0.9rem;
    font-weight: 600;
    text-align: left;
    cursor: pointer;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .tv-all-apps-icon {
    width: 64px;
    height: 36px;
    border-radius: 6px;
    background: var(--tv-surface, #0b1120);
    overflow: hidden;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }

  .tv-all-apps-icon img {
    max-width: 30px;
    max-height: 30px;
    object-fit: contain;
    display: block;
  }

  .tv-all-apps-icon.is-banner img {
    width: 100%;
    height: 100%;
    max-width: 100%;
    max-height: 100%;
    object-fit: cover;
  }

  .tv-all-apps-name {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .tv-all-apps-pin {
    flex-shrink: 0;
    width: 44px;
    border-radius: 10px;
    background: #121622;
    border: 0;
    color: #ffffff;
    font: inherit;
    font-size: 1.1rem;
    cursor: pointer;
    display: grid;
    place-items: center;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .tv-all-apps-pin.pinned {
    background: #20273a;
    color: #facc15;
  }

  .tv-all-apps-launch:hover,
  .tv-all-apps-launch:focus,
  .tv-all-apps-launch:focus-visible,
  .tv-all-apps-pin:hover,
  .tv-all-apps-pin:focus,
  .tv-all-apps-pin:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }
  .tv-ctx-backdrop {
    position: fixed;
    inset: 0;
    z-index: 245;
    background: rgba(3, 6, 15, 0.78);
    display: grid;
    place-items: center;
    padding: 1.5rem;
  }

  .tv-context-menu {
    width: min(420px, 90vw);
    background: var(--tv-surface, #0b1120);
    border-radius: 16px;
    padding: 1.15rem 1.25rem;
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
    box-shadow: 0 24px 60px rgba(0, 0, 0, 0.65);
  }

  .tv-ctx-head {
    font-size: 1.04rem;
    color: #f8fafc;
  }

  .tv-ctx-actions {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .tv-ctx-actions .tv-btn {
    width: 100%;
    justify-content: flex-start;
    padding: 0.65rem 0.95rem;
  }

  .tv-ctx-danger:hover,
  .tv-ctx-danger:focus,
  .tv-ctx-danger:focus-visible {
    background: #dc2626 !important;
    color: #ffffff !important;
  }
</style>
