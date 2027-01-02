<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import DownloadAndPlayOverlay from '$lib/components/DownloadAndPlayOverlay.svelte';
  import LibraryDeleteDialog from '$lib/components/LibraryDeleteDialog.svelte';
  import ViewerStatusDots from '$lib/components/ViewerStatusDots.svelte';
  import {
    cachedImg,
    discoverCache,
    formatPlayTimePill,
    formatViewerStatusPill,
    localStatusMeta,
    mediaStore,
    tmdbImageUrl,
    viewerInitials,
    type CastMember,
    type DiscoverItem,
    type HouseholdViewer,
    type InstalledStreamingApp,
    type PreviewCandidate,
    type StreamingLaunchTarget,
    type TitleDetails,
    type TrailerInfo,
    type TrailerStreamMeta,
    type TVShowGroup,
    type ViewerStatusBadge,
    type WatchProgress,
    type WatchProviderBadge
  } from '$lib/media.svelte';

  interface TVEpisodeMonitorView {
    season_number: number;
    episode_number: number;
    name: string;
    air_date?: string;
    overview?: string;
    still_url?: string;
    owned: boolean;
    aired: boolean;
    library_item_id?: string;
    video_codec?: string;
    height?: number;
    hdr?: boolean;
    audio_codec?: string;
    audio_channels?: number;
    duration_sec?: number;
    size_bytes?: number;
    watch_progress?: WatchProgress | null;
    viewer_statuses?: ViewerStatusBadge[];
  }

  interface TVSeasonMonitorView {
    season_number: number;
    name: string;
    overview?: string;
    air_date?: string;
    poster_url?: string;
    monitored: boolean;
    owned_count: number;
    missing_count: number;
    upcoming_count?: number;
    next_air_date?: string;
    total_count: number;
    episodes: TVEpisodeMonitorView[];
  }

  type TVDrillLevel = 'show' | 'season' | 'episode';

  let {
    item = null,
    tvToken = '',
    dark = false,
    allowTrailerAutoPlay = undefined,
    fillHeight = false,
    expanded = false,
    paused = false,
    installedApps = [],
    viewers = [],
    activeViewerId = '',
    onWatch,
    onMoreInfo,
    onPlayItem,
    onLaunchStreamingApp,
    onListChanged,
    onHiddenItem,
    onSelectSimilar,
    onSelectActor,
    onDismiss
  }: {
    item: PreviewCandidate | null;
    tvToken?: string;
    dark?: boolean;
    allowTrailerAutoPlay?: boolean;
    fillHeight?: boolean;
    expanded?: boolean;
    paused?: boolean;
    installedApps?: InstalledStreamingApp[];
    viewers?: HouseholdViewer[];
    activeViewerId?: string;
    onWatch?: (it: PreviewCandidate, startFromZero?: boolean) => void;
    onMoreInfo?: (it: PreviewCandidate) => void;
    onDownload?: (it: PreviewCandidate) => void;
    onWatchlist?: (it: PreviewCandidate) => void;
    onPickNZB?: (it: PreviewCandidate) => void;
    onPlayItem?: (libraryItemId: string, startFromZero?: boolean) => void;
    onLaunchStreamingApp?: (target: StreamingLaunchTarget) => void;
    onListChanged?: () => void;
    onHiddenItem?: (mediaType: 'movie' | 'tv', tmdbId: number) => void;
    onSelectSimilar?: (next: PreviewCandidate) => void;
    onSelectActor?: (actor: CastMember) => void;
    onDismiss?: () => void;
  } = $props();

  let paneScrollEl = $state<HTMLDivElement | null>(null);
  let trailerBlockedByParental = $state(false);
  let resolvedTrailerKey = $state('');
  let trailerAvailability = $state('');
  let trailerProviders = $state<WatchProviderBadge[]>([]);
  let nativeStream = $state<TrailerStreamMeta | null>(null);
  let nativeFailed = $state(false);
  let videoReady = $state(false);
  let videoNaturalWidth = $state(0);
  let videoNaturalHeight = $state(0);
  let playingTrailer = $state(false);
  let trailerFinished = $state(false);
  let manualTrailerLoading = $state(false);
  let countdownSec = $state(0);
  let pageHidden = $state(false);
  let activeVideoEl: HTMLVideoElement | null = null;

  // Expanded rich-details & drill-down state
  let details = $state<TitleDetails | null>(null);
  let loadingDetails = $state(false);
  let actionBusy = $state(false);
  let feedback = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);

  // TV Show -> Season -> Episode drill-down state
  let tvSeasons = $state<TVSeasonMonitorView[]>([]);
  let tvSeasonsLoading = $state(false);
  let tvMonitorMode = $state<'all' | 'future' | 'missing' | 'none'>('none');
  let drillLevel = $state<TVDrillLevel>('show');
  let selectedSeasonNum = $state<number | null>(null);
  let selectedEpisodeNum = $state<number | null>(null);
  let focusedEpisodeOverview = $state('');

  // Unified Eyeball popup (Save for Later | Monitor | Both) + Mark Watched popover
  let savedForLater = $state(false);
  let movieMonitored = $state(false);
  let eyePopupOpen = $state(false);
  let watchedPopupOpen = $state(false);
  let watchedBusy = $state(false);
  let liveProgress = $state<WatchProgress | null>(null);
  let liveViewerStatuses = $state<ViewerStatusBadge[] | null>(null);
  let fetchedViewers = $state<HouseholdViewer[]>([]);
  let deleteTarget = $state<{ id: string; title: string; mediaType: 'movie' | 'tv' } | null>(null);
  let epContextMenu = $state<{ ep: TVEpisodeMonitorView; returnEl: HTMLElement | null } | null>(null);
  let epHoldTimer: number | null = null;
  let epSuppressClickUntil = 0;
  let hideBusy = $state(false);

  function clearEpHoldTimer() {
    if (epHoldTimer !== null) {
      window.clearTimeout(epHoldTimer);
      epHoldTimer = null;
    }
  }

  function closeEpContextMenu() {
    const ret = epContextMenu?.returnEl || null;
    epContextMenu = null;
    queueMicrotask(() => {
      if (ret && document.contains(ret)) {
        ret.focus({ preventScroll: true });
      }
    });
  }

  function handleEpisodeKeydown(e: KeyboardEvent, ep: TVEpisodeMonitorView) {
    if (e.key !== 'Enter' && e.key !== ' ') return;
    if (e.repeat) {
      if (epContextMenu) {
        e.preventDefault();
        e.stopPropagation();
      }
      return;
    }
    const targetEl = e.currentTarget as HTMLElement | null;
    clearEpHoldTimer();
    epHoldTimer = window.setTimeout(() => {
      epHoldTimer = null;
      epSuppressClickUntil = Date.now() + 450;
      epContextMenu = { ep, returnEl: targetEl };
      queueMicrotask(() => {
        document.querySelector<HTMLElement>('.ep-context-menu [data-tv-focusable]')?.focus({ preventScroll: true });
      });
    }, 550);
  }

  function handleEpisodeKeyup(e: KeyboardEvent) {
    if (e.key !== 'Enter' && e.key !== ' ') return;
    clearEpHoldTimer();
    if (Date.now() < epSuppressClickUntil) {
      e.preventDefault();
      e.stopPropagation();
    }
  }

  // NZB availability (per-movie or per-show/season/episode)
  let nzbChecking = $state(false);
  let nzbCount = $state<number | null>(null);

  // Full-screen Download & Play trailer theater overlay + Streaming App / Action Launch Splash
  let theaterTarget = $state<{
    title: string;
    tmdbId: number;
    mediaType: 'movie' | 'tv';
    activityId: string;
  } | null>(null);
  let launchingSplash = $state<{ label: string; coverUrl: string } | null>(null);
  let launchingTimer: number | null = null;

  const isOwnedForHideCheck = $derived.by(() => {
    if (!item) return true;
    if (activePlayableId) return true;
    const st = details?.local_status || item.local_status || '';
    if (st === 'in_library') return true;
    if (isTV && tvSeasons.some((s) => s.owned_count > 0)) return true;
    return false;
  });

  async function hideCurrentItem() {
    if (!item || hideBusy) return;
    const tmdbID = details?.tmdb_id || item.tmdb_id;
    if (!tmdbID) return;
    hideBusy = true;
    eyePopupOpen = false;
    feedback = null;
    try {
      await reqJSON('/api/hidden', {
        method: 'POST',
        body: JSON.stringify({
          media_type: item.media_type,
          tmdb_id: tmdbID,
          title: showTitle,
          year: details?.year || item.year || 0,
          poster_path: details?.poster_url || item.poster_url || ''
        })
      });
      discoverCache.clear();
      if (typeof window !== 'undefined') {
        window.dispatchEvent(
          new CustomEvent('media:hidden-changed', {
            detail: { media_type: item.media_type, tmdb_id: tmdbID, hidden: true }
          })
        );
      }
      onHiddenItem?.(item.media_type, tmdbID);
      onListChanged?.();
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Failed to hide item' };
    } finally {
      hideBusy = false;
    }
  }

  function handleDeleteCompleted(_action: 'redownload' | 'unmonitor', msg: string) {
    deleteTarget = null;
    discoverCache.clear();
    feedback = { tone: 'ok', text: msg };
    onListChanged?.();
    if (!tvToken) {
      void mediaStore.refreshActivities();
    }
    if (typeof window !== 'undefined') {
      window.dispatchEvent(new CustomEvent('media:library-changed'));
    }
    if (item) {
      if (isTV) {
        void loadTVSeasonsAndMonitor(item, item.key);
      } else {
        void loadRichDetails(item);
      }
    }
  }

  function triggerStreamingLaunch(target: StreamingLaunchTarget) {
    eyePopupOpen = false;
    onLaunchStreamingApp?.(target);
  }

  // Auto-play trailers: follows explicit override (e.g. TV session quick-toggle) or global dark/TV pref
  const trailerAutoPlayAllowed = $derived(allowTrailerAutoPlay ?? dark);
  const autoplayEnabled = $derived(
    allowTrailerAutoPlay !== undefined ? allowTrailerAutoPlay : (dark && mediaStore.uiPrefs.autoplay_trailers)
  );
  const delaySec = $derived(Math.min(10, Math.max(1, mediaStore.uiPrefs.trailer_delay_sec || 5)));
  const showGroup = $derived<TVShowGroup | undefined>(item?.show_group);
  const isTV = $derived((details?.media_type || item?.media_type) === 'tv');
  const showTitle = $derived(details?.title || item?.title || '');

  const selectedSeason = $derived<TVSeasonMonitorView | null>(
    selectedSeasonNum !== null
      ? tvSeasons.find((s) => s.season_number === selectedSeasonNum) || null
      : null
  );
  const selectedEpisode = $derived<TVEpisodeMonitorView | null>(
    selectedSeason && selectedEpisodeNum !== null
      ? selectedSeason.episodes.find((e) => e.episode_number === selectedEpisodeNum) || null
      : null
  );

  const activeTrailerKey = $derived(
    trailerBlockedByParental ? '' : details?.trailer_key || resolvedTrailerKey || item?.trailer_key || ''
  );
  // Suppress show trailer while inside Season/Episode drill-down or Download & Play theater
  const trailerSuppressed = $derived(
    paused || pageHidden || Boolean(theaterTarget) || (expanded && isTV && drillLevel !== 'show')
  );

  const embedUrl = $derived(
    activeTrailerKey
      ? `https://www.youtube-nocookie.com/embed/${encodeURIComponent(activeTrailerKey)}?autoplay=1&controls=${dark ? 0 : 1}&disablekb=${dark ? 1 : 0}&fs=${dark ? 0 : 1}&cc_load_policy=0&cc_lang_pref=none&iv_load_policy=3&modestbranding=1&rel=0&playsinline=1&vq=medium`
      : ''
  );
  const mountNativeVideo = $derived(
    Boolean(
      !trailerSuppressed &&
        !trailerFinished &&
        !nativeFailed &&
        (autoplayEnabled || playingTrailer) &&
        nativeStream?.available &&
        nativeStream?.stream_url
    )
  );
  const showNativeVideo = $derived(Boolean(mountNativeVideo && playingTrailer && videoReady));
  const allowIframeFallback = $derived(
    Boolean(!dark && !trailerSuppressed && playingTrailer && embedUrl && (nativeFailed || nativeStream?.available === false))
  );

  function pad2(n: number): string {
    return String(Math.max(0, n)).padStart(2, '0');
  }

  function formatAirDate(raw?: string): string {
    if (!raw) return 'TBA';
    const d = new Date(`${raw}T00:00:00`);
    if (Number.isNaN(d.getTime())) return raw;
    return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' });
  }

  const backdropUrl = $derived.by(() => {
    if (expanded && isTV && drillLevel === 'episode' && selectedEpisode?.still_url) {
      return tmdbImageUrl(selectedEpisode.still_url, 'w780', tvToken);
    }
    if (expanded && isTV && drillLevel === 'season' && selectedSeason?.poster_url) {
      return tmdbImageUrl(selectedSeason.poster_url, 'w780', tvToken);
    }
    return tmdbImageUrl(details?.backdrop_url || item?.backdrop_url || item?.poster_url || '', 'w780', tvToken);
  });

  const activeHeading = $derived.by(() => {
    if (expanded && isTV && drillLevel === 'episode' && selectedEpisode) {
      return `${showTitle}: Season ${selectedEpisode.season_number} · Episode ${selectedEpisode.episode_number}`;
    }
    if (expanded && isTV && drillLevel === 'season' && selectedSeason) {
      return `${showTitle}: ${selectedSeason.name || `Season ${selectedSeason.season_number}`}`;
    }
    return showTitle;
  });

  const activeSubtitle = $derived.by(() => {
    if (expanded && isTV && drillLevel === 'episode' && selectedEpisode?.name) {
      return selectedEpisode.name;
    }
    if (expanded && (!isTV || drillLevel === 'show') && details?.tagline) {
      return details.tagline;
    }
    return '';
  });

  const activeDescription = $derived.by(() => {
    if (expanded && isTV && drillLevel === 'episode' && selectedEpisode) {
      return selectedEpisode.overview || selectedSeason?.overview || details?.overview || item?.overview || '';
    }
    if (expanded && isTV && drillLevel === 'season' && selectedSeason) {
      return focusedEpisodeOverview || selectedSeason.overview || details?.overview || item?.overview || '';
    }
    return details?.overview || item?.overview || '';
  });

  const activeSeasonYear = $derived.by(() => {
    if (!selectedSeason) return '';
    const raw = selectedSeason.air_date || selectedSeason.episodes[0]?.air_date || '';
    return raw ? raw.slice(0, 4) : '';
  });

  const heroAspectRatio = $derived.by(() => {
    const w = videoNaturalWidth || nativeStream?.width || 0;
    const h = videoNaturalHeight || nativeStream?.height || 0;
    if (showNativeVideo && w > 0 && h > 0) {
      const ratio = w / h;
      return Math.max(1.33, Math.min(2.55, ratio)).toFixed(3);
    }
    return '16 / 9';
  });

  const castList = $derived(details?.cast?.length ? details.cast : item?.cast || []);
  const similarList = $derived(details?.similar?.length ? details.similar : item?.similar || []);
  const directorName = $derived(details?.director || item?.director || '');
  const watchProviders = $derived(
    details?.watch_providers?.length ? details.watch_providers : trailerProviders
  );
  const availabilityLabel = $derived(details?.availability_label || trailerAvailability || '');
  const flatStreamingProviders = $derived.by(() => {
    const seen = new Set<string>();
    const out: string[] = [];
    for (const wp of watchProviders) {
      if (wp.category === 'flatrate' || wp.category === 'free' || wp.category === 'ads') {
        const k = wp.name.toLowerCase();
        if (!seen.has(k)) {
          seen.add(k);
          out.push(wp.name);
        }
      }
    }
    return out;
  });

  function resolveProviderAndroidPackage(wp: WatchProviderBadge): string {
    if (wp.android_tv_package) return wp.android_tv_package;
    switch (wp.id) {
      case 8:
      case 1796:
        return 'com.netflix.ninja';
      case 337:
        return 'com.disney.disneyplus';
      case 15:
        return 'com.hulu.livingroomplus';
      case 9:
      case 10:
      case 119:
      case 2100:
        return 'com.amazon.amazonvideo.livingroom';
      case 386:
      case 387:
        return 'com.peacocktv.peacockandroid';
      case 1899:
      case 384:
      case 1825:
        return 'com.wbd.stream';
      case 531:
      case 1853:
      case 582:
      case 2303:
        return 'com.cbs.ott';
      case 350:
      case 2:
        return 'com.apple.atve.androidtv.appletv';
      case 520:
      case 510:
        return 'com.discovery.discoveryplus.mobile';
      case 300:
        return 'tv.pluto.android';
      case 73:
        return 'com.tubitv';
      case 283:
        return 'com.crunchyroll.crunchyroid';
      case 192:
      case 188:
        return 'com.google.android.youtube.tv';
      case 538:
        return 'com.plexapp.android';
      case 257:
        return 'com.fubo.firetv.screen';
      case 299:
        return 'com.sling';
    }
    const n = (wp.name || '').toLowerCase().trim();
    if (n.includes('netflix')) return 'com.netflix.ninja';
    if (n.includes('disney')) return 'com.disney.disneyplus';
    if (n.includes('hulu')) return 'com.hulu.livingroomplus';
    if (n.includes('amazon') || n.includes('prime video')) return 'com.amazon.amazonvideo.livingroom';
    if (n.includes('peacock')) return 'com.peacocktv.peacockandroid';
    if (n === 'max' || n.includes('hbo max') || n.startsWith('max ')) return 'com.wbd.stream';
    if (n.includes('paramount')) return 'com.cbs.ott';
    if (n.includes('apple tv')) return 'com.apple.atve.androidtv.appletv';
    if (n.includes('discovery')) return 'com.discovery.discoveryplus.mobile';
    if (n.includes('pluto')) return 'tv.pluto.android';
    if (n.includes('tubi')) return 'com.tubitv';
    if (n.includes('crunchyroll')) return 'com.crunchyroll.crunchyroid';
    if (n.includes('youtube')) return 'com.google.android.youtube.tv';
    if (n === 'plex' || n.startsWith('plex ')) return 'com.plexapp.android';
    if (n.includes('fubo')) return 'com.fubo.firetv.screen';
    if (n.includes('sling')) return 'com.sling';
    return '';
  }

  interface MatchedStreamingApp {
    packageName: string;
    appLabel: string;
    providerName: string;
    iconUrl: string;
    isBanner: boolean;
    androidTVUrl: string;
    webUrl: string;
  }

  const matchedStreamingApps = $derived.by<MatchedStreamingApp[]>(() => {
    if (!installedApps || installedApps.length === 0) return [];
    const byPkg = new Map<string, InstalledStreamingApp>();
    for (const app of installedApps) {
      byPkg.set(app.packageName.toLowerCase(), app);
    }
    const findInstalled = (pkg: string): InstalledStreamingApp | undefined => {
      const k = pkg.toLowerCase();
      const exact = byPkg.get(k);
      if (exact) return exact;
      if (k === 'com.wbd.stream') return byPkg.get('com.hbo.hbonow');
      if (k === 'com.hbo.hbonow') return byPkg.get('com.wbd.stream');
      return undefined;
    };

    const seenPkgs = new Set<string>();
    const out: MatchedStreamingApp[] = [];
    for (const wp of watchProviders) {
      if (wp.category !== 'flatrate' && wp.category !== 'free' && wp.category !== 'ads') continue;
      const targetPkg = resolveProviderAndroidPackage(wp);
      if (!targetPkg) continue;
      const installed = findInstalled(targetPkg);
      if (!installed) continue;
      const pk = installed.packageName.toLowerCase();
      if (seenPkgs.has(pk)) continue;
      seenPkgs.add(pk);
      out.push({
        packageName: installed.packageName,
        appLabel: installed.label || wp.name,
        providerName: wp.name,
        iconUrl: installed.iconDataUrl || (wp.logo_url ? tmdbImageUrl(wp.logo_url, 'w185', tvToken) : ''),
        isBanner: Boolean(installed.isBanner && installed.iconDataUrl),
        androidTVUrl: wp.android_tv_url || '',
        webUrl: wp.web_url || ''
      });
    }
    return out;
  });

  // Fallback web provider if running outside Android TV APK (matches any flatrate/free/ads service!)
  const webStreamingProvider = $derived.by<WatchProviderBadge | null>(() => {
    for (const wp of watchProviders) {
      if (wp.category === 'flatrate' || wp.category === 'free' || wp.category === 'ads') {
        if (wp.android_tv_url || wp.web_url) return wp;
      }
    }
    for (const wp of watchProviders) {
      if (wp.category === 'flatrate' || wp.category === 'free' || wp.category === 'ads') {
        return wp;
      }
    }
    return null;
  });

  function openWebProvider(wp: WatchProviderBadge) {
    if (wp.web_url) {
      window.open(wp.web_url, '_blank', 'noopener');
      return;
    }
    if (wp.android_tv_url) {
      window.location.href = wp.android_tv_url;
      return;
    }
    const q = encodeURIComponent(activeHeading || showTitle);
    const n = (wp.name || '').toLowerCase();
    if (n.includes('netflix')) window.open(`https://www.netflix.com/search?q=${q}`, '_blank', 'noopener');
    else if (n.includes('disney')) window.open(`https://www.disneyplus.com/search`, '_blank', 'noopener');
    else if (n.includes('hulu')) window.open(`https://www.hulu.com/search?q=${q}`, '_blank', 'noopener');
    else if (n.includes('amazon') || n.includes('prime')) window.open(`https://www.amazon.com/s?k=${q}&i=instant-video`, '_blank', 'noopener');
    else if (n.includes('max')) window.open(`https://play.max.com/search`, '_blank', 'noopener');
    else if (n.includes('peacock')) window.open(`https://www.peacocktv.com/watch/search`, '_blank', 'noopener');
    else if (n.includes('apple')) window.open(`https://tv.apple.com/search?term=${q}`, '_blank', 'noopener');
    else window.open(`https://www.justwatch.com/us/search?q=${q}`, '_blank', 'noopener');
  }

  const tvSummary = $derived.by(() => {
    let owned = 0;
    let missing = 0;
    let total = 0;
    let nextAir = '';
    for (const s of tvSeasons) {
      owned += s.owned_count || 0;
      missing += s.missing_count || 0;
      total += s.total_count || s.episodes.length;
      const candAir =
        s.next_air_date ||
        s.episodes
          .filter((e) => !e.owned && !e.aired && Boolean(e.air_date))
          .map((e) => e.air_date || '')
          .sort()[0] ||
        '';
      if (candAir && (!nextAir || candAir < nextAir)) nextAir = candAir;
    }
    return { owned, missing, total, nextAir };
  });

  const isMonitored = $derived(isTV ? tvMonitorMode !== 'none' : movieMonitored);
  const isWatchlistedOrTracked = $derived(
    Boolean(savedForLater || details?.in_watchlist || isMonitored || tvSummary.owned > 0)
  );
  const currentSeasonMonitored = $derived(
    Boolean(selectedSeason && (selectedSeason.monitored || tvMonitorMode === 'all'))
  );
  const currentEyeActive = $derived.by(() => {
    if (!isTV) return Boolean(savedForLater || details?.in_watchlist || movieMonitored);
    if (drillLevel === 'season') return Boolean(savedForLater || details?.in_watchlist || currentSeasonMonitored);
    return Boolean(savedForLater || details?.in_watchlist || isMonitored);
  });

  // Playable library ID strictly at Movie or drilled-down Episode level (NEVER on main Show page!)
  const activePlayableId = $derived.by(() => {
    if (isTV) {
      if (expanded && drillLevel === 'episode') return selectedEpisode?.library_item_id || '';
      return '';
    }
    return item?.watch_progress?.library_item_id || item?.library_item_id || details?.library_item_id || '';
  });

  const effectiveProgress = $derived.by(() => {
    if (liveProgress && activePlayableId && liveProgress.library_item_id === activePlayableId) {
      return liveProgress;
    }
    if (isTV && expanded && drillLevel === 'episode') {
      return selectedEpisode?.watch_progress || null;
    }
    return (
      details?.watch_progress ||
      item?.watch_progress ||
      item?.library_item?.watch_progress ||
      showGroup?.watch_progress ||
      null
    );
  });

  const effectiveDurationSec = $derived.by(() => {
    if (isTV && expanded && drillLevel === 'episode') {
      return selectedEpisode?.watch_progress?.duration_sec || selectedEpisode?.duration_sec || 0;
    }
    return (
      effectiveProgress?.duration_sec ||
      item?.duration_sec ||
      item?.library_item?.duration_sec ||
      (details?.runtime_minutes ? details.runtime_minutes * 60 : 0)
    );
  });

  const totalPlayTimePill = $derived(formatPlayTimePill(effectiveDurationSec));

  const effectiveViewers = $derived(viewers.length > 0 ? viewers : fetchedViewers);

  const effectiveViewerStatuses = $derived.by<ViewerStatusBadge[]>(() => {
    if (liveViewerStatuses !== null) return liveViewerStatuses;
    if (isTV && expanded && drillLevel === 'episode' && selectedEpisode?.viewer_statuses) {
      return selectedEpisode.viewer_statuses;
    }
    return (
      item?.viewer_statuses ||
      item?.library_item?.viewer_statuses ||
      showGroup?.viewer_statuses ||
      []
    );
  });

  const canToggleWatchedHere = $derived.by(() => {
    if (!expanded || effectiveViewers.length === 0) return false;
    if (activePlayableId) return true;
    if (isTV && drillLevel === 'season' && selectedSeason && selectedSeason.owned_count > 0 && (details?.tmdb_id || item?.tmdb_id || 0) > 0) {
      return true;
    }
    return false;
  });

  function isViewerWatchedHere(viewerId: string): boolean {
    if (isTV && drillLevel === 'season' && selectedSeason) {
      const ownedEps = selectedSeason.episodes.filter((e) => e.owned);
      if (ownedEps.length === 0) return false;
      return ownedEps.every((e) => e.viewer_statuses?.some((s) => s.viewer_id === viewerId && s.watched));
    }
    return effectiveViewerStatuses.some((s) => s.viewer_id === viewerId && s.watched);
  }

  async function refreshViewerStatuses(targetId?: string) {
    const id = targetId || activePlayableId;
    if (!id) {
      liveViewerStatuses = null;
      return;
    }
    try {
      const res = await reqJSON<{ viewer_statuses?: ViewerStatusBadge[] }>(
        `/api/watch-progress/${encodeURIComponent(id)}/viewers`
      );
      if (id === activePlayableId) {
        liveViewerStatuses = res.viewer_statuses || [];
      }
    } catch {
      // non-fatal
    }
  }

  async function toggleWatchedForViewer(viewer: HouseholdViewer) {
    if (watchedBusy) return;
    const nextWatched = !isViewerWatchedHere(viewer.id);
    watchedBusy = true;
    feedback = null;
    try {
      if (activePlayableId) {
        const res = await reqJSON<{ viewer_statuses?: ViewerStatusBadge[] }>(
          `/api/watch-progress/${encodeURIComponent(activePlayableId)}/watched`,
          {
            method: 'PUT',
            body: JSON.stringify({
              viewer_id: viewer.id,
              watched: nextWatched,
              duration_sec: Math.floor(effectiveDurationSec || 0)
            })
          }
        );
        if (res.viewer_statuses) {
          liveViewerStatuses = res.viewer_statuses;
        }
        if (isTV && item) {
          discoverCache.clear();
          void loadTVSeasonsAndMonitor(item, item.key);
        }
      } else if (isTV && drillLevel === 'season' && selectedSeason) {
        const tmdbID = details?.tmdb_id || item?.tmdb_id || 0;
        if (tmdbID > 0) {
          await reqJSON(`/api/watch-progress/tv/${tmdbID}/watched`, {
            method: 'PUT',
            body: JSON.stringify({
              viewer_id: viewer.id,
              season_number: selectedSeason.season_number,
              watched: nextWatched
            })
          });
          discoverCache.clear();
          if (item) void loadTVSeasonsAndMonitor(item, item.key);
        }
      }
      feedback = {
        tone: 'ok',
        text: `${viewer.name}: ${nextWatched ? 'Watched' : 'Unwatched'}`
      };
      onListChanged?.();
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Unable to update watched status' };
    } finally {
      watchedBusy = false;
    }
  }

  function toggleWatchedPopup() {
    eyePopupOpen = false;
    watchedPopupOpen = !watchedPopupOpen;
    if (watchedPopupOpen && dark) {
      queueMicrotask(() => {
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-watched-popup] [data-tv-focusable]')?.focus({
          preventScroll: true
        });
      });
    }
  }

  export function handleBack(): boolean {
    if (deleteTarget) {
      deleteTarget = null;
      return true;
    }
    if (epContextMenu) {
      closeEpContextMenu();
      return true;
    }
    if (theaterTarget) {
      theaterTarget = null;
      queueMicrotask(() => {
        const primary =
          document.querySelector<HTMLElement>('.tv-right-pane [data-tv-expanded-primary]') ||
          document.querySelector<HTMLElement>('.tv-right-pane [data-tv-focusable]');
        primary?.focus({ preventScroll: true });
      });
      return true;
    }
    if (watchedPopupOpen) {
      watchedPopupOpen = false;
      queueMicrotask(() => {
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-watched-btn]')?.focus({ preventScroll: true });
      });
      return true;
    }
    if (eyePopupOpen) {
      eyePopupOpen = false;
      queueMicrotask(() => {
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-eye-btn]')?.focus({ preventScroll: true });
      });
      return true;
    }
    if (expanded && isTV && drillLevel === 'episode' && selectedSeasonNum !== null) {
      drillToSeason(selectedSeasonNum);
      return true;
    }
    if (expanded && isTV && drillLevel === 'season') {
      drillToShow();
      return true;
    }
    return false;
  }

  function drillToShow() {
    eyePopupOpen = false;
    watchedPopupOpen = false;
    liveViewerStatuses = null;
    focusedEpisodeOverview = '';
    drillLevel = 'show';
    selectedSeasonNum = null;
    selectedEpisodeNum = null;
    paneScrollEl?.scrollTo({ top: 0 });
    if (item && item.tmdb_id > 0) {
      void checkNZBForTarget(item, item.key, 0, 0);
    }
    queueMicrotask(() => {
      const target =
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-season-grid] [data-tv-focusable]') ||
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-expanded-primary]') ||
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-focusable]');
      target?.focus({ preventScroll: true });
    });
  }

  function drillToSeason(seasonNum: number) {
    eyePopupOpen = false;
    watchedPopupOpen = false;
    liveViewerStatuses = null;
    focusedEpisodeOverview = '';
    selectedSeasonNum = seasonNum;
    selectedEpisodeNum = null;
    drillLevel = 'season';
    paneScrollEl?.scrollTo({ top: 0 });
    if (item && item.tmdb_id > 0) {
      void checkNZBForTarget(item, item.key, seasonNum, 0);
    }
    queueMicrotask(() => {
      const target =
        document.querySelector<HTMLElement>('.tv-right-pane .expanded-episodes [data-tv-focusable]') ||
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-expanded-primary]') ||
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-focusable]');
      target?.focus({ preventScroll: true });
    });
  }

  function drillToEpisode(seasonNum: number, episodeNum: number) {
    eyePopupOpen = false;
    watchedPopupOpen = false;
    liveViewerStatuses = null;
    focusedEpisodeOverview = '';
    selectedSeasonNum = seasonNum;
    selectedEpisodeNum = episodeNum;
    drillLevel = 'episode';
    paneScrollEl?.scrollTo({ top: 0 });
    if (item && item.tmdb_id > 0) {
      void checkNZBForTarget(item, item.key, seasonNum, episodeNum);
    }
    queueMicrotask(() => {
      const target =
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-expanded-primary]') ||
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-focusable]');
      target?.focus({ preventScroll: true });
    });
  }

  function toggleEyePopup() {
    watchedPopupOpen = false;
    eyePopupOpen = !eyePopupOpen;
    if (eyePopupOpen && dark) {
      queueMicrotask(() => {
        document.querySelector<HTMLElement>('.tv-right-pane [data-tv-eye-popup] [data-tv-focusable]')?.focus({
          preventScroll: true
        });
      });
    }
  }

  async function reqJSON<T>(url: string, init?: globalThis.RequestInit): Promise<T> {
    if (!tvToken) return apiFetch<T>(url, init);
    const res = await fetch(url, {
      ...init,
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${tvToken}`,
        ...(init?.headers as Record<string, string> | undefined)
      }
    });
    if (!res.ok) throw new Error(await res.text());
    return res.json() as Promise<T>;
  }

  async function refreshLiveWatchProgress(targetId?: string) {
    const id = targetId || activePlayableId;
    if (!id) return;
    try {
      const res = await reqJSON<{ progress?: WatchProgress[] }>('/api/watch-progress');
      const match = (res.progress || []).find((p) => p.library_item_id === id) || null;
      if (id === activePlayableId && match) {
        liveProgress = match;
      }
    } catch {
      // non-fatal background progress poll
    }
  }

  async function fetchTrailerMeta(target: PreviewCandidate): Promise<TrailerInfo | null> {
    if (!target.tmdb_id || target.tmdb_id <= 0) {
      return target.trailer_key
        ? { media_type: target.media_type, tmdb_id: 0, trailer_key: target.trailer_key }
        : null;
    }
    const cacheKey = `${target.media_type}:${target.tmdb_id}:${activeViewerId || 'all'}`;
    const cached = discoverCache.getTrailer(cacheKey);
    if (cached) return cached;

    try {
      const qs = new URLSearchParams({
        media_type: target.media_type,
        tmdb_id: String(target.tmdb_id)
      });
      if (activeViewerId) qs.set('viewer_id', activeViewerId);
      const url = `/api/media/trailer?${qs.toString()}`;
      let info: TrailerInfo;
      if (tvToken) {
        const res = await fetch(url, { headers: { Authorization: `Bearer ${tvToken}` } });
        if (!res.ok) return null;
        info = (await res.json()) as TrailerInfo;
      } else {
        info = await apiFetch<TrailerInfo>(url);
      }
      discoverCache.setTrailer(cacheKey, info);
      return info;
    } catch {
      return null;
    }
  }

  async function resolveNativeStream(ytKey: string): Promise<TrailerStreamMeta> {
    if (!ytKey) return { key: '', available: false };
    const cached = discoverCache.getTrailerStream(ytKey);
    if (cached) return cached;
    try {
      const url = `/api/media/trailer/resolve?key=${encodeURIComponent(ytKey)}`;
      const meta = await reqJSON<TrailerStreamMeta>(url);
      if (meta && meta.available && meta.stream_url) {
        discoverCache.setTrailerStream(ytKey, meta);
        return meta;
      }
      return { key: ytKey, available: false };
    } catch {
      return { key: ytKey, available: false };
    }
  }

  function fallbackSeasonsFromGroup(group?: TVShowGroup): TVSeasonMonitorView[] {
    if (!group || !group.seasons || group.seasons.length === 0) return [];
    return group.seasons.map((s) => ({
      season_number: s.season_number,
      name: `Season ${s.season_number}`,
      poster_url: group.poster_url || '',
      monitored: false,
      owned_count: s.episodes.length,
      missing_count: 0,
      upcoming_count: 0,
      total_count: s.episodes.length,
      episodes: s.episodes.map((e) => ({
        season_number: s.season_number,
        episode_number: e.episode_number || 0,
        name: e.episode_title || `Episode ${e.episode_number}`,
        owned: true,
        aired: true,
        library_item_id: e.id,
        video_codec: e.video_codec,
        height: e.height,
        hdr: e.hdr,
        audio_codec: e.audio_codec,
        audio_channels: e.audio_channels,
        duration_sec: e.duration_sec,
        size_bytes: e.size_bytes,
        watch_progress: e.watch_progress || null
      }))
    }));
  }

  async function loadTVSeasonsAndMonitor(target: PreviewCandidate, currentKey: string) {
    if (target.media_type !== 'tv') {
      tvSeasons = [];
      tvMonitorMode = 'none';
      return;
    }
    if (!target.tmdb_id || target.tmdb_id <= 0) {
      tvSeasons = fallbackSeasonsFromGroup(target.show_group);
      return;
    }

    type MonResp = {
      monitor: { monitor_mode?: 'all' | 'future' | 'missing' | 'none' };
      seasons: TVSeasonMonitorView[];
    };
    const cached = discoverCache.getTVMonitor<MonResp>(target.tmdb_id);
    if (cached) {
      tvMonitorMode = cached.data.monitor?.monitor_mode || 'none';
      tvSeasons =
        cached.data.seasons && cached.data.seasons.length > 0
          ? cached.data.seasons
          : fallbackSeasonsFromGroup(target.show_group);
      tvSeasonsLoading = false;
      if (!cached.stale) return;
    } else {
      // Immediately render local library seasons if available so UI never stalls!
      const fb = fallbackSeasonsFromGroup(target.show_group);
      if (fb.length > 0) tvSeasons = fb;
      tvSeasonsLoading = fb.length === 0;
    }

    try {
      const res = await reqJSON<MonResp>(`/api/tv/${target.tmdb_id}/monitor`);
      discoverCache.setTVMonitor(target.tmdb_id, res);
      if (lastItemKey !== currentKey) return;
      tvMonitorMode = res.monitor?.monitor_mode || 'none';
      tvSeasons = res.seasons && res.seasons.length > 0 ? res.seasons : fallbackSeasonsFromGroup(target.show_group);
    } catch {
      if (lastItemKey === currentKey && tvSeasons.length === 0) {
        tvSeasons = fallbackSeasonsFromGroup(target.show_group);
      }
    } finally {
      if (lastItemKey === currentKey) tvSeasonsLoading = false;
    }
  }

  async function loadRichDetails(target: PreviewCandidate) {
    feedback = null;
    if (!target.tmdb_id || target.tmdb_id <= 0) {
      details = null;
      return;
    }
    const key = `${target.media_type}:${target.tmdb_id}`;
    const cached = discoverCache.getDetails(key);
    if (cached) {
      details = cached.data;
      savedForLater = Boolean(cached.data.in_watchlist);
      if (!cached.stale) return;
    }
    loadingDetails = !cached;
    try {
      const fresh = await reqJSON<TitleDetails>(
        `/api/discover/${encodeURIComponent(target.media_type)}/${target.tmdb_id}`
      );
      discoverCache.setDetails(key, fresh);
      if (lastItemKey === target.key) {
        details = fresh;
        savedForLater = Boolean(fresh.in_watchlist);
      }
    } catch {
      // keep candidate fallback metadata
    } finally {
      loadingDetails = false;
    }
  }

  let lastNzbCheckTag = '';
  async function checkNZBForTarget(target: PreviewCandidate, currentKey: string, season = 0, episode = 0) {
    if (!target.tmdb_id || target.tmdb_id <= 0) {
      nzbCount = 0;
      return;
    }
    const tag = `${currentKey}:${season}:${episode}`;
    if (tag === lastNzbCheckTag && nzbCount !== null) return;
    lastNzbCheckTag = tag;
    nzbChecking = true;
    try {
      const qs = new URLSearchParams({
        media_type: target.media_type,
        tmdb_id: String(target.tmdb_id),
        title: details?.title || target.title || '',
        year: String(details?.year || target.year || 0)
      });
      if (season > 0) qs.set('season', String(season));
      if (episode > 0) qs.set('episode', String(episode));
      const res = await reqJSON<{ has_nzb: boolean; nzb_count: number }>(`/api/media/nzb-check?${qs.toString()}`);
      if (lastItemKey === currentKey && lastNzbCheckTag === tag) {
        nzbCount = res.has_nzb ? Math.max(1, res.nzb_count || 1) : 0;
      }
    } catch {
      if (lastItemKey === currentKey && lastNzbCheckTag === tag) {
        nzbCount = 0;
      }
    } finally {
      if (lastItemKey === currentKey && lastNzbCheckTag === tag) {
        nzbChecking = false;
      }
    }
  }

  async function applyWatchlistAction(action: 'save' | 'monitor' | 'both') {
    if (!item || actionBusy) return;
    const tmdbID = details?.tmdb_id || item.tmdb_id;
    if (!tmdbID) return;
    actionBusy = true;
    eyePopupOpen = false;
    feedback = null;

    const doSave = action === 'save' || action === 'both';
    const doMonitor = action === 'monitor' || action === 'both';

    try {
      if (!isTV) {
        await reqJSON('/api/watchlist', {
          method: 'POST',
          body: JSON.stringify({
            tmdb_id: tmdbID,
            media_type: 'movie',
            title: showTitle,
            year: details?.year || item.year || 0,
            release_date: details?.release_date || item.release_date || '',
            poster_url: details?.poster_url || item.poster_url || '',
            backdrop_url: details?.backdrop_url || item.backdrop_url || '',
            auto_download: doMonitor
          })
        });
        if (doSave) savedForLater = true;
        if (doMonitor) {
          movieMonitored = true;
          if (nzbCount && nzbCount > 0) {
            await reqJSON('/api/downloads', {
              method: 'POST',
              body: JSON.stringify({
                tmdb_id: tmdbID,
                media_type: 'movie',
                title: showTitle,
                year: details?.year || item.year || 0,
                poster_url: details?.poster_url || item.poster_url || '',
                search_now: true
              })
            });
          }
        }
        if (details) details = { ...details, in_watchlist: true };
        feedback = {
          tone: 'ok',
          text: action === 'save' ? 'Saved' : action === 'monitor' ? 'Monitoring' : 'Saved & Monitoring'
        };
      } else {
        if (doSave) {
          await reqJSON('/api/watchlist', {
            method: 'POST',
            body: JSON.stringify({
              tmdb_id: tmdbID,
              media_type: 'tv',
              title: showTitle,
              year: details?.year || item.year || 0,
              release_date: details?.release_date || item.release_date || '',
              poster_url: details?.poster_url || item.poster_url || '',
              backdrop_url: details?.backdrop_url || item.backdrop_url || '',
              auto_download: false
            })
          });
          savedForLater = true;
          if (details) details = { ...details, in_watchlist: true };
        }
        if (doMonitor) {
          const scopeSeason =
            drillLevel === 'season' && selectedSeason
              ? selectedSeason.season_number
              : drillLevel === 'episode' && selectedEpisode
                ? selectedEpisode.season_number
                : 0;
          const nextSeasons = tvSeasons.map((s) => ({
            season_number: s.season_number,
            monitored: scopeSeason > 0 ? (s.season_number === scopeSeason ? true : s.monitored) : true
          }));
          await reqJSON(`/api/tv/${tmdbID}/monitor`, {
            method: 'PUT',
            body: JSON.stringify({
              title: showTitle,
              poster_url: details?.poster_url || item.poster_url || '',
              monitor_mode: 'all',
              seasons: nextSeasons
            })
          });
          tvMonitorMode = 'all';
          tvSeasons = tvSeasons.map((s) => ({
            ...s,
            monitored: scopeSeason > 0 ? (s.season_number === scopeSeason ? true : s.monitored) : true
          }));
          if (drillLevel === 'episode' && selectedEpisode && !selectedEpisode.owned) {
            await reqJSON('/api/downloads', {
              method: 'POST',
              body: JSON.stringify({
                tmdb_id: tmdbID,
                media_type: 'tv',
                title: showTitle,
                year: details?.year || item.year || 0,
                poster_url: details?.poster_url || item.poster_url || '',
                season_number: selectedEpisode.season_number,
                episode_number: selectedEpisode.episode_number,
                search_now: true
              })
            }).catch(() => {});
          }
        }
        feedback = {
          tone: 'ok',
          text: action === 'save' ? 'Saved' : action === 'monitor' ? 'Monitoring' : 'Saved & Monitoring'
        };
      }
      onListChanged?.();
      if (!tvToken) void mediaStore.refreshActivities();
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Action failed' };
    } finally {
      actionBusy = false;
      if (dark) {
        queueMicrotask(() => {
          document.querySelector<HTMLElement>('.tv-right-pane [data-tv-eye-btn]')?.focus({ preventScroll: true });
        });
      }
    }
  }

  async function stopMonitoring() {
    if (!item || actionBusy) return;
    const tmdbID = details?.tmdb_id || item.tmdb_id;
    if (!tmdbID) return;
    actionBusy = true;
    eyePopupOpen = false;
    try {
      if (isTV) {
        const scopeSeason = drillLevel === 'season' && selectedSeason ? selectedSeason.season_number : 0;
        const nextSeasons = tvSeasons.map((s) => ({
          season_number: s.season_number,
          monitored: scopeSeason > 0 ? (s.season_number === scopeSeason ? false : s.monitored) : false
        }));
        const anyLeft = nextSeasons.some((s) => s.monitored);
        await reqJSON(`/api/tv/${tmdbID}/monitor`, {
          method: 'PUT',
          body: JSON.stringify({
            title: showTitle,
            poster_url: details?.poster_url || item.poster_url || '',
            monitor_mode: anyLeft ? 'all' : 'none',
            seasons: nextSeasons
          })
        });
        tvMonitorMode = anyLeft ? 'all' : 'none';
        tvSeasons = tvSeasons.map((s) => ({
          ...s,
          monitored: scopeSeason > 0 ? (s.season_number === scopeSeason ? false : s.monitored) : false
        }));
      } else {
        await reqJSON('/api/watchlist', {
          method: 'POST',
          body: JSON.stringify({
            tmdb_id: tmdbID,
            media_type: 'movie',
            title: showTitle,
            year: details?.year || item.year || 0,
            poster_url: details?.poster_url || item.poster_url || '',
            auto_download: false
          })
        });
        movieMonitored = false;
      }
      feedback = { tone: 'ok', text: 'Monitoring off' };
      onListChanged?.();
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Unable to update' };
    } finally {
      actionBusy = false;
    }
  }

  async function startDownloadAndPlay() {
    if (!item || actionBusy) return;
    const tmdbID = details?.tmdb_id || item.tmdb_id;
    const mediaType = (details?.media_type || item.media_type) === 'tv' ? 'tv' : 'movie';
    if (!tmdbID) return;

    const seasonNum = isTV && drillLevel === 'episode' && selectedEpisode ? selectedEpisode.season_number : 0;
    const episodeNum = isTV && drillLevel === 'episode' && selectedEpisode ? selectedEpisode.episode_number : 0;
    const displayLabel =
      isTV && selectedEpisode
        ? `${showTitle} S${pad2(selectedEpisode.season_number)}E${pad2(selectedEpisode.episode_number)}`
        : showTitle;

    eyePopupOpen = false;
    actionBusy = true;
    feedback = null;
    launchingSplash = { label: displayLabel, coverUrl: backdropUrl };
    try {
      const res = await reqJSON<{ activity?: { id?: string } }>('/api/downloads', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: tmdbID,
          media_type: mediaType,
          title: showTitle,
          year: details?.year || item.year || 0,
          poster_url: details?.poster_url || item.poster_url || '',
          season_number: seasonNum,
          episode_number: episodeNum,
          search_now: true
        })
      });
      if (details) details = { ...details, local_status: 'downloading' };
      if (!tvToken) void mediaStore.refreshActivities();
      launchingSplash = null;
      theaterTarget = {
        title: displayLabel,
        tmdbId: tmdbID,
        mediaType,
        activityId: res?.activity?.id || ''
      };
    } catch (e) {
      launchingSplash = null;
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Download failed' };
    } finally {
      actionBusy = false;
    }
  }

  function handleSelectSimilarCard(sim: DiscoverItem) {
    if (!onSelectSimilar) return;
    onSelectSimilar({
      key: `sim:${sim.media_type}:${sim.tmdb_id}`,
      media_type: sim.media_type,
      tmdb_id: sim.tmdb_id,
      title: sim.title,
      year: sim.year,
      overview: sim.overview,
      poster_url: sim.poster_url,
      backdrop_url: sim.backdrop_url,
      vote_average: sim.vote_average,
      local_status: sim.local_status,
      release_date: sim.release_date
    });
  }

  function forceStopVideo(vid: HTMLVideoElement | null) {
    if (!vid) return;
    try {
      vid.pause();
      vid.muted = true;
      vid.removeAttribute('src');
      vid.load();
    } catch {
      // ignore teardown errors
    }
  }

  function managedTrailerVideo(node: HTMLVideoElement) {
    activeVideoEl = node;
    node.muted = !playingTrailer || trailerSuppressed;
    return {
      destroy() {
        if (activeVideoEl === node) activeVideoEl = null;
        forceStopVideo(node);
      }
    };
  }

  function handleTrailerEnded(e: Event) {
    const vid = e.currentTarget as HTMLVideoElement | null;
    clearCountdown();
    countdownSec = 0;
    manualTrailerLoading = false;
    playingTrailer = false;
    videoReady = false;
    trailerFinished = true;
    forceStopVideo(vid || activeVideoEl);
  }

  async function startManualTrailer() {
    const tKey = activeTrailerKey;
    const expectedItemKey = lastItemKey;
    if (!tKey || !expectedItemKey || trailerSuppressed) return;
    clearCountdown();
    countdownSec = 0;
    trailerFinished = false;
    playingTrailer = true;
    if (!nativeStream && !nativeFailed) {
      manualTrailerLoading = true;
      const meta = await resolveNativeStream(tKey);
      if (lastItemKey !== expectedItemKey) return;
      nativeStream = meta;
      manualTrailerLoading = false;
    }
  }

  function stopManualTrailer() {
    clearCountdown();
    countdownSec = 0;
    manualTrailerLoading = false;
    playingTrailer = false;
    videoReady = false;
    trailerFinished = true;
    forceStopVideo(activeVideoEl);
  }

  function toggleTrailerPlayback() {
    if (playingTrailer) {
      stopManualTrailer();
    } else {
      void startManualTrailer();
    }
  }

  function handleTrailerMetadata(e: Event) {
    const vid = e.currentTarget as HTMLVideoElement | null;
    if (!vid) return;
    if (vid.videoWidth > 0 && vid.videoHeight > 0) {
      videoNaturalWidth = vid.videoWidth;
      videoNaturalHeight = vid.videoHeight;
    }
    if (vid.textTracks) {
      for (let i = 0; i < vid.textTracks.length; i++) {
        vid.textTracks[i].mode = 'disabled';
      }
    }
  }

  function handleTrailerBuffered(e: Event) {
    const vid = e.currentTarget as HTMLVideoElement | null;
    if (!vid) return;
    videoReady = true;
    if (trailerSuppressed) {
      vid.muted = true;
      vid.pause();
      return;
    }
    if (!playingTrailer) {
      vid.muted = true;
      vid.pause();
      if (vid.currentTime > 0.25) {
        try {
          vid.currentTime = 0;
        } catch {
          // live fragmented stream
        }
      }
    } else {
      vid.muted = false;
      void vid.play().catch(() => {});
    }
  }

  $effect(() => {
    const suppressed = trailerSuppressed;
    const shouldPlay = playingTrailer && !suppressed;
    const vid = activeVideoEl;
    if (suppressed) {
      forceStopVideo(vid);
      if (!trailerAutoPlayAllowed && playingTrailer) {
        playingTrailer = false;
        manualTrailerLoading = false;
        videoReady = false;
      }
      return;
    }
    if (!vid) return;
    if (shouldPlay) {
      vid.muted = false;
      void vid.play().catch(() => {});
    } else {
      vid.muted = true;
      if (videoReady) vid.pause();
    }
  });

  $effect(() => {
    if (typeof document === 'undefined') return;
    const onVis = () => {
      pageHidden = document.hidden;
      if (document.hidden) {
        forceStopVideo(activeVideoEl);
        if (launchingSplash) launchingSplash = null;
      }
    };
    const onBlur = () => {
      forceStopVideo(activeVideoEl);
    };
    document.addEventListener('visibilitychange', onVis);
    window.addEventListener('pagehide', onBlur);
    return () => {
      document.removeEventListener('visibilitychange', onVis);
      window.removeEventListener('pagehide', onBlur);
    };
  });

  // When streaming app Play button finishes resolving in expanded TV mode, ensure focus sits on Primary Play
  // instead of drifting onto the Eyeball button if the action row shifted!
  let lastAutoFocusedPrimaryTag = '';
  $effect(() => {
    if (!dark || !expanded || eyePopupOpen || !item) return;
    const hasPrimaryPlay = Boolean(activePlayableId || matchedStreamingApps.length > 0);
    if (!hasPrimaryPlay) return;
    const tag = `${item.key}:${drillLevel}:${matchedStreamingApps[0]?.packageName || activePlayableId}`;
    if (tag === lastAutoFocusedPrimaryTag) return;
    lastAutoFocusedPrimaryTag = tag;
    const active = document.activeElement as HTMLElement | null;
    if (!active || active.closest('[data-tv-expanded-top-row]')) {
      queueMicrotask(() => {
        const primary = document.querySelector<HTMLElement>('.tv-right-pane [data-tv-expanded-primary]');
        if (primary && !eyePopupOpen) {
          primary.focus({ preventScroll: true });
        }
      });
    }
  });

  let lastItemKey = '';
  let countdownInterval: number | null = null;

  function clearCountdown() {
    if (countdownInterval !== null) {
      window.clearInterval(countdownInterval);
      countdownInterval = null;
    }
  }

  function startCountdownAndPrebuffer(tKey: string, expectedItemKey: string) {
    if (!tKey || !autoplayEnabled || trailerFinished) return;
    if (lastItemKey !== expectedItemKey) return;
    if (playingTrailer || countdownInterval !== null) return;

    void resolveNativeStream(tKey).then((meta) => {
      if (lastItemKey === expectedItemKey) {
        nativeStream = meta;
      }
    });

    let remaining = delaySec;
    countdownSec = remaining;
    countdownInterval = window.setInterval(() => {
      if (lastItemKey !== expectedItemKey) {
        clearCountdown();
        return;
      }
      if (trailerSuppressed) return;
      remaining -= 1;
      if (remaining <= 0) {
        clearCountdown();
        countdownSec = 0;
        playingTrailer = true;
      } else {
        countdownSec = remaining;
      }
    }, 1000);
  }

  $effect(() => {
    const current = item;
    const key = current?.key || '';
    if (key === lastItemKey) return;
    lastItemKey = key;

    clearCountdown();
    forceStopVideo(activeVideoEl);
    playingTrailer = false;
    trailerFinished = false;
    manualTrailerLoading = false;
    videoReady = false;
    countdownSec = 0;
    trailerBlockedByParental = false;
    resolvedTrailerKey = activeViewerId ? '' : current?.trailer_key || '';
    trailerAvailability = '';
    trailerProviders = [];
    nativeStream = null;
    nativeFailed = false;
    videoNaturalWidth = 0;
    videoNaturalHeight = 0;
    details = null;
    feedback = null;
    tvSeasons = [];
    tvMonitorMode = 'none';
    drillLevel = 'show';
    selectedSeasonNum = null;
    selectedEpisodeNum = null;
    focusedEpisodeOverview = '';
    savedForLater = false;
    movieMonitored = false;
    eyePopupOpen = false;
    watchedPopupOpen = false;
    liveProgress = null;
    liveViewerStatuses = null;
    nzbCount = null;
    lastNzbCheckTag = '';
    lastAutoFocusedPrimaryTag = '';
    theaterTarget = null;
    launchingSplash = null;

    if (!current) return;

    if (current.trailer_key && !activeViewerId) {
      startCountdownAndPrebuffer(current.trailer_key, key);
    }

    void fetchTrailerMeta(current).then((info) => {
      if (lastItemKey !== key || !info) return;
      if (info.blocked_by_parental) {
        trailerBlockedByParental = true;
        resolvedTrailerKey = '';
        clearCountdown();
        countdownSec = 0;
        playingTrailer = false;
        forceStopVideo(activeVideoEl);
        return;
      }
      trailerAvailability = info.availability_label || '';
      trailerProviders = info.watch_providers || [];
      const tKey = info.trailer_key || current.trailer_key || '';
      if (tKey && tKey !== resolvedTrailerKey) {
        resolvedTrailerKey = tKey;
      }
      if (tKey) {
        startCountdownAndPrebuffer(tKey, key);
      }
    });
  });

  $effect(() => {
    const dKey = details?.trailer_key || '';
    if (dKey && lastItemKey && !playingTrailer && countdownInterval === null && autoplayEnabled) {
      resolvedTrailerKey = dKey;
      startCountdownAndPrebuffer(dKey, lastItemKey);
    }
  });

  // Load rich TMDB details, TV seasons/monitor state, and lightweight NZB availability
  $effect(() => {
    const current = item;
    if (expanded && current) {
      void loadRichDetails(current);
      if (current.media_type === 'tv') {
        void loadTVSeasonsAndMonitor(current, current.key);
      }
      // Performance: ONLY query Newznab indexers when item isn't already owned locally!
      const alreadyOwned =
        current.media_type === 'movie' &&
        Boolean(current.library_item_id || current.watch_progress?.library_item_id || current.local_status === 'in_library');
      if (current.tmdb_id > 0 && !alreadyOwned) {
        void checkNZBForTarget(current, current.key, 0, 0);
      }
    } else if (!expanded) {
      drillLevel = 'show';
      selectedSeasonNum = null;
      selectedEpisodeNum = null;
      focusedEpisodeOverview = '';
      eyePopupOpen = false;
      // In compact Web preview pane (!dark && !fillHeight), fetch rich details + NZB availability for non-owned movies
      if (!dark && !fillHeight && current && current.tmdb_id > 0) {
        void loadRichDetails(current);
        const alreadyOwned =
          current.media_type === 'movie' &&
          Boolean(current.library_item_id || current.local_status === 'in_library');
        if (current.media_type === 'movie' && !alreadyOwned) {
          void checkNZBForTarget(current, current.key, 0, 0);
        }
      }
    }
  });

  $effect(() => {
    if (dark && !autoplayEnabled) {
      clearCountdown();
      countdownSec = 0;
      if (playingTrailer) {
        playingTrailer = false;
        videoReady = false;
        forceStopVideo(activeVideoEl);
      }
    }
  });

  $effect(() => {
    const id = activePlayableId;
    const isExp = expanded;
    if (isExp && viewers.length === 0 && fetchedViewers.length === 0) {
      void reqJSON<{ viewers?: HouseholdViewer[] }>('/api/viewers')
        .then((res) => {
          fetchedViewers = res.viewers || [];
        })
        .catch(() => {});
    }
    if (!id) {
      liveProgress = null;
      liveViewerStatuses = null;
      return;
    }
    if (isExp) {
      void refreshLiveWatchProgress(id);
      void refreshViewerStatuses(id);
    }
    if (typeof window === 'undefined') return;
    const onVis = () => {
      if (!document.hidden && id) {
        void refreshLiveWatchProgress(id);
      }
    };
    const onFocus = () => {
      if (id) void refreshLiveWatchProgress(id);
    };
    const onProgressEvent = (ev: Event) => {
      const wp = (ev as CustomEvent<WatchProgress | undefined>).detail;
      if (wp && wp.library_item_id === id) {
        liveProgress = wp;
      }
    };
    const onPlayerClosed = (ev: Event) => {
      const wp = (ev as CustomEvent<WatchProgress | undefined>).detail;
      if (wp && wp.library_item_id === id) {
        liveProgress = wp;
      }
      window.setTimeout(() => {
        if (id === activePlayableId) {
          void refreshLiveWatchProgress(id);
          void refreshViewerStatuses(id);
        }
      }, 350);
    };

    document.addEventListener('visibilitychange', onVis);
    window.addEventListener('focus', onFocus);
    window.addEventListener('mediatv:progress', onProgressEvent);
    window.addEventListener('mediatv:playerclosed', onPlayerClosed);

    // Refresh watch progress every 60s while details pane is active
    const timer = isExp
      ? window.setInterval(() => {
          if (!document.hidden && id === activePlayableId) {
            void refreshLiveWatchProgress(id);
          }
        }, 60_000)
      : null;

    return () => {
      document.removeEventListener('visibilitychange', onVis);
      window.removeEventListener('focus', onFocus);
      window.removeEventListener('mediatv:progress', onProgressEvent);
      window.removeEventListener('mediatv:playerclosed', onPlayerClosed);
      if (timer !== null) window.clearInterval(timer);
    };
  });

  $effect(() => {
    return () => {
      clearCountdown();
      if (launchingTimer !== null) window.clearTimeout(launchingTimer);
      forceStopVideo(activeVideoEl);
    };
  });
</script>

<aside
  class="preview-pane"
  class:preview-dark={dark}
  class:preview-fill={fillHeight}
  class:preview-expanded={expanded}
  aria-label={expanded && item ? `${activeHeading} details` : 'Selected title preview'}
>
  {#if !item}
    <div class="preview-empty"></div>
  {:else}
    {@const st = (details?.local_status || item.local_status)
      ? localStatusMeta(details?.local_status || item.local_status || '')
      : null}
    <div class="pane-scroll" data-tv-expanded-scroll bind:this={paneScrollEl}>
      <!-- Single unified grid stage: hero <video> NEVER unmounts when expanding 1/3 -> full-width! -->
      <div class="pane-stage">
        <!-- HERO / TRAILER (Compact: top full width | Expanded: Right 2/3 & Upper 2/3 quadrant) -->
        <div class="pane-hero" style="aspect-ratio:{heroAspectRatio};">
          {#if backdropUrl}
            <img
              use:cachedImg={backdropUrl}
              alt={activeHeading}
              class="preview-backdrop"
              decoding="async"
            />
          {:else}
            <div class="preview-fallback">{activeHeading}</div>
          {/if}

          {#if mountNativeVideo && nativeStream?.stream_url}
            {#key nativeStream.stream_url}
              <video
                use:managedTrailerVideo
                src={nativeStream.stream_url}
                poster={backdropUrl}
                class="preview-trailer-video"
                class:video-visible={showNativeVideo}
                autoplay={autoplayEnabled || playingTrailer}
                controls={!dark && playingTrailer}
                muted={!playingTrailer}
                playsinline
                preload="auto"
                disablepictureinpicture
                controlslist="nodownload noplaybackrate noremoteplayback"
                onloadedmetadata={handleTrailerMetadata}
                onloadeddata={handleTrailerBuffered}
                oncanplay={handleTrailerBuffered}
                onplaying={() => (videoReady = true)}
                onended={handleTrailerEnded}
                onerror={() => (nativeFailed = true)}
              ></video>
            {/key}
          {:else if allowIframeFallback}
            <iframe
              src={embedUrl}
              title="{activeHeading} Trailer"
              class="preview-trailer-iframe"
              allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture"
              referrerpolicy="strict-origin-when-cross-origin"
            ></iframe>
          {/if}

          {#if !showNativeVideo && countdownSec > 0 && activeTrailerKey && autoplayEnabled && !trailerSuppressed}
            <div class="preview-countdown-pill" aria-hidden="true">{countdownSec}</div>
          {/if}

          {#if !trailerAutoPlayAllowed && activeTrailerKey && !playingTrailer && !trailerSuppressed}
            <button
              type="button"
              class="watch-trailer-btn"
              onclick={() => void startManualTrailer()}
            >
              ▶ Trailer
            </button>
          {:else if !trailerAutoPlayAllowed && playingTrailer}
            <button
              type="button"
              class="stop-trailer-btn"
              class:stop-trailer-left={Boolean(!dark && onDismiss)}
              onclick={stopManualTrailer}
              aria-label="Close trailer"
            >
              {manualTrailerLoading ? 'Loading…' : '✕'}
            </button>
          {/if}

          {#if !dark && onDismiss}
            <button
              type="button"
              class="preview-dismiss-btn"
              onclick={onDismiss}
              aria-label="Close preview"
              title="Close"
            >
              ✕
            </button>
          {/if}
        </div>

        <!-- TITLE, INFO PILLS, STREAMING AVAILABILITY & ACTIONS (Expanded: Left 1/3 & Upper 2/3 quadrant) -->
        <div class="pane-meta">
          <div>
            <h2 class="pane-title" title={activeHeading}>{activeHeading}</h2>
            {#if activeSubtitle}
              <p class="expanded-tagline" title={activeSubtitle}>{activeSubtitle}</p>
            {/if}
          </div>

          <!-- Context-aware Info Pills -->
          <div class="preview-badges">
            {#if expanded && isTV && drillLevel === 'episode' && selectedEpisode}
              {#if selectedEpisode.owned}
                <span class="status-pill ok">In Library</span>
              {:else if selectedEpisode.aired}
                <span class="status-pill muted">Not in Library</span>
              {:else}
                <span class="status-pill info">Upcoming</span>
              {/if}
              {#if selectedEpisode.air_date}
                <span class="status-pill muted">{formatAirDate(selectedEpisode.air_date)}</span>
              {/if}
              {#if selectedEpisode.height}
                <span class="status-pill info">{selectedEpisode.height >= 2000 ? '4K' : `${selectedEpisode.height}p`}</span>
              {/if}
              {#if selectedEpisode.hdr}<span class="status-pill warn">HDR</span>{/if}
              {#if selectedEpisode.audio_channels && selectedEpisode.audio_channels >= 6}
                <span class="status-pill ok">5.1</span>
              {/if}
              {#if totalPlayTimePill}
                <span class="status-pill muted">{totalPlayTimePill}</span>
              {/if}
              {#if nzbCount && nzbCount > 0}
                <span class="status-pill ok">{nzbCount} NZBs</span>
              {/if}
            {:else if expanded && isTV && drillLevel === 'season' && selectedSeason}
              {#if selectedSeason.owned_count > 0 && selectedSeason.missing_count === 0}
                <span class="status-pill ok">In Library</span>
              {:else if selectedSeason.owned_count > 0}
                <span class="status-pill info">{selectedSeason.owned_count}/{selectedSeason.total_count} In Library</span>
              {:else}
                <span class="status-pill muted">Not in Library</span>
              {/if}
              {#if activeSeasonYear}
                <span class="status-pill muted">{activeSeasonYear}</span>
              {/if}
              <span class="status-pill info">
                {selectedSeason.total_count}
                {#if isWatchlistedOrTracked}
                  <span> | </span>
                  <span class:count-red={selectedSeason.missing_count > 0 && Boolean(nzbCount && nzbCount > 0)}>
                    {selectedSeason.owned_count}
                  </span>
                {/if}
              </span>
              {#if selectedSeason.next_air_date}
                <span class="status-pill info">Next: {formatAirDate(selectedSeason.next_air_date)}</span>
              {/if}
              {#if nzbCount && nzbCount > 0}
                <span class="status-pill ok">{nzbCount} NZBs</span>
              {/if}
            {:else}
              {#if st}<span class="status-pill {st.tone}">{st.label}</span>{/if}
              {#if details?.year || item.year}<span class="status-pill muted">{details?.year || item.year}</span>{/if}
              {#if (details?.vote_average || item.vote_average || 0) > 0}
                <span class="status-pill warn">★ {(details?.vote_average || item.vote_average || 0).toFixed(1)}</span>
              {/if}
              {#if !isTV && totalPlayTimePill}
                <span class="status-pill muted">{totalPlayTimePill}</span>
              {/if}
              {#if !isTV && item.height}
                <span class="status-pill info">{item.height >= 2000 ? '4K UHD' : `${item.height}p`}</span>
              {/if}
              {#if !isTV && item.hdr}<span class="status-pill warn">HDR</span>{/if}
              {#if !isTV && item.audio_channels && item.audio_channels >= 6}
                <span class="status-pill ok">{expanded ? '5.1 Surround' : '5.1'}</span>
              {/if}
              {#if isTV && tvSeasons.length > 0}
                <span class="status-pill info">
                  {tvSeasons.length}S · {tvSummary.total}
                  {#if isWatchlistedOrTracked}
                    <span> | </span>
                    <span class:count-red={tvSummary.missing > 0 && Boolean(nzbCount && nzbCount > 0)}>
                      {tvSummary.owned}
                    </span>
                  {/if}
                </span>
              {:else if item.season_count}
                <span class="status-pill info">{item.season_count}S · {item.episode_count || 0}E</span>
              {/if}
              {#if expanded && nzbCount && nzbCount > 0}
                <span class="status-pill ok">{nzbCount} NZBs</span>
              {/if}
              {#if expanded && directorName}
                <span class="status-pill muted">{isTV ? 'Creator' : 'Director'}: {directorName}</span>
              {/if}
            {/if}

            <!-- Streaming Service or Cinema Only pill -->
            {#if flatStreamingProviders.length > 0}
              {#each flatStreamingProviders.slice(0, expanded ? 4 : 2) as svc (svc)}
                <span class="status-pill stream-pill">{svc}</span>
              {/each}
            {:else if availabilityLabel}
              <span class="status-pill cinema-pill">{availabilityLabel}</span>
            {/if}

            <!-- Per-Profile 2-Initial Watched / Resume Pills (AL · :50, BO · Watched) -->
            {#each effectiveViewerStatuses as vs (vs.viewer_id)}
              <span
                class="status-pill viewer-status-pill"
                class:vs-watched={vs.watched}
                style="--vs-color:{vs.color || '#7c3aed'};"
                title={`${vs.name}: ${vs.watched ? 'Watched' : formatViewerStatusPill(vs)}`}
              >
                {formatViewerStatusPill(vs)}
              </span>
            {/each}
          </div>

          {#if details?.genres && details.genres.length > 0}
            <div class="preview-genres">
              {#each details.genres.slice(0, expanded ? 6 : 4) as g (g.id)}
                <span class="genre-tag">{g.name}</span>
              {/each}
            </div>
          {:else if item.genres && item.genres.length > 0}
            <div class="preview-genres">
              {#each item.genres.slice(0, expanded ? 6 : 4) as g (g)}
                <span class="genre-tag">{g}</span>
              {/each}
            </div>
          {/if}

          {#if expanded && feedback}
            <div
              class="expanded-feedback"
              style="border-color:{feedback.tone === 'ok' ? '#16a34a' : '#dc2626'};"
            >
              {feedback.text}
            </div>
          {/if}

          {#if expanded}
            <div class="preview-actions" data-tv-expanded-top-row>
              <!-- Drill-down back button for Season / Episode -->
              {#if isTV && drillLevel === 'season'}
                <button
                  type="button"
                  class="exp-btn"
                  data-tv-focusable
                  data-tv-expanded-primary
                  data-tv-expanded-top-action
                  onclick={drillToShow}
                >
                  ← {showTitle}
                </button>
              {:else if isTV && drillLevel === 'episode' && selectedSeason}
                <button
                  type="button"
                  class="exp-btn"
                  data-tv-focusable
                  data-tv-expanded-top-action
                  onclick={() => drillToSeason(selectedSeason.season_number)}
                >
                  ← Season {selectedSeason.season_number}
                </button>
              {/if}

              <!-- Primary Action Button ONLY on Movie or drilled-down Episode (PLAY / PLAY | [download], NO play triangle!) -->
              {#if !isTV || drillLevel === 'episode'}
                {#if activePlayableId && (onPlayItem || onWatch)}
                  <button
                    type="button"
                    class="exp-btn exp-btn-primary exp-play-btn"
                    aria-label="Play"
                    title="Play"
                    data-tv-focusable
                    data-tv-expanded-primary
                    data-tv-expanded-top-action
                    onclick={() => {
                      if (onPlayItem) onPlayItem(activePlayableId, false);
                      else if (onWatch && item) onWatch(item, false);
                    }}
                  >
                    <span>PLAY</span>
                  </button>
                {:else if matchedStreamingApps.length > 0}
                  {@const primaryApp = matchedStreamingApps[0]}
                  <button
                    type="button"
                    class="exp-btn exp-btn-primary exp-btn-stream exp-play-btn"
                    aria-label={`Play on ${primaryApp.appLabel}`}
                    title={`Play on ${primaryApp.appLabel}`}
                    data-tv-focusable
                    data-tv-expanded-primary
                    data-tv-expanded-top-action
                    onclick={() => {
                      if (!item) return;
                      triggerStreamingLaunch({
                        packageName: primaryApp.packageName,
                        appLabel: primaryApp.appLabel,
                        providerName: primaryApp.providerName,
                        androidTVUrl: primaryApp.androidTVUrl,
                        webUrl: primaryApp.webUrl,
                        title: activeHeading
                      });
                    }}
                  >
                    {#if primaryApp.iconUrl}
                      <img
                        src={primaryApp.iconUrl}
                        alt={primaryApp.appLabel}
                        class="exp-app-icon"
                        class:exp-app-banner={primaryApp.isBanner}
                        decoding="async"
                      />
                    {/if}
                    <span>PLAY</span>
                  </button>
                {:else if !dark && webStreamingProvider}
                  <button
                    type="button"
                    class="exp-btn exp-btn-primary exp-play-btn"
                    aria-label={`Play on ${webStreamingProvider.name}`}
                    title={`Play on ${webStreamingProvider.name}`}
                    data-tv-focusable
                    data-tv-expanded-primary
                    data-tv-expanded-top-action
                    onclick={() => openWebProvider(webStreamingProvider)}
                  >
                    {#if webStreamingProvider.logo_url}
                      <img
                        src={tmdbImageUrl(webStreamingProvider.logo_url, 'w185', tvToken)}
                        alt={webStreamingProvider.name}
                        class="exp-app-icon"
                        decoding="async"
                      />
                    {/if}
                    <span>PLAY</span>
                  </button>
                {:else if nzbCount && nzbCount > 0}
                  <button
                    type="button"
                    class="exp-btn exp-btn-primary exp-play-btn"
                    aria-label="Play & Download"
                    title="Play & Download"
                    disabled={actionBusy}
                    data-tv-focusable
                    data-tv-expanded-primary
                    data-tv-expanded-top-action
                    onclick={() => void startDownloadAndPlay()}
                  >
                    <span>PLAY</span>
                    <span class="exp-pipe" aria-hidden="true">|</span>
                    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                      <polyline points="7 10 12 15 17 10" />
                      <line x1="12" y1="15" x2="12" y2="3" />
                    </svg>
                  </button>
                {:else if item.tmdb_id > 0}
                  <button
                    type="button"
                    class="exp-btn exp-icon-btn"
                    class:exp-btn-primary={!isMonitored}
                    class:exp-btn-listed={isMonitored}
                    aria-label={isMonitored ? 'Monitoring' : 'Monitor'}
                    title={isMonitored ? 'Monitoring' : 'Monitor'}
                    disabled={actionBusy || nzbChecking}
                    data-tv-focusable
                    data-tv-expanded-primary
                    data-tv-expanded-top-action
                    onclick={() => void applyWatchlistAction('monitor')}
                  >
                    <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                      <polyline points="7 10 12 15 17 10" />
                      <line x1="12" y1="15" x2="12" y2="3" />
                    </svg>
                  </button>
                {/if}
              {/if}

              <!-- Trailer Toggle Button right of Play: highlighted while running (click stops), black/gray & white when stopped -->
              {#if activeTrailerKey && !trailerSuppressed}
                <button
                  type="button"
                  class="exp-btn exp-icon-btn exp-trailer-btn"
                  class:trailer-running={playingTrailer}
                  aria-label={playingTrailer ? 'Stop Trailer' : 'Play Trailer'}
                  title={playingTrailer ? 'Stop Trailer' : 'Play Trailer'}
                  aria-pressed={playingTrailer}
                  data-tv-focusable
                  data-tv-expanded-top-action
                  onclick={toggleTrailerPlayback}
                >
                  <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <rect x="2" y="4" width="20" height="16" rx="2" />
                    <path d="M7 4v16" />
                    <path d="M17 4v16" />
                    <path d="M2 8h5" />
                    <path d="M2 16h5" />
                    <path d="M17 8h5" />
                    <path d="M17 16h5" />
                    {#if playingTrailer}
                      <rect x="10" y="10" width="4" height="4" fill="currentColor" stroke="none" />
                    {:else}
                      <polygon points="10.5 9.2 15 12 10.5 14.8 10.5 9.2" fill="currentColor" stroke="none" />
                    {/if}
                  </svg>
                </button>
              {/if}

              <!-- Right-justified Unified Eyeball Icon -->
              {#if item.tmdb_id > 0}
                <button
                  type="button"
                  class="exp-eye-btn"
                  class:active={currentEyeActive}
                  disabled={actionBusy}
                  aria-label="Watchlist & Monitor"
                  title="Save for Later / Monitor"
                  aria-expanded={eyePopupOpen}
                  data-tv-focusable
                  data-tv-eye-btn
                  data-tv-expanded-primary={isTV && drillLevel === 'show' ? '' : undefined}
                  data-tv-expanded-top-action
                  onclick={toggleEyePopup}
                >
                  <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z" />
                    <circle cx="12" cy="12" r="3" />
                  </svg>
                </button>
              {/if}

              <!-- Hide (Eye-Off) button immediately right of Watchlist on non-library items -->
              {#if !isOwnedForHideCheck && item.tmdb_id > 0}
                <button
                  type="button"
                  class="exp-eye-btn exp-hide-btn"
                  disabled={hideBusy}
                  aria-label="Hide from Discover"
                  title="Hide from Discover"
                  data-tv-focusable
                  data-tv-expanded-top-action
                  onclick={() => void hideCurrentItem()}
                >
                  <svg viewBox="0 0 24 24" width="19" height="19" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M17.94 17.94A10.07 10.07 0 0 1 12 20c-7 0-11-8-11-8a18.45 18.45 0 0 1 5.06-5.94" />
                    <path d="M9.9 4.24A9.12 9.12 0 0 1 12 4c7 0 11 8 11 8a18.5 18.5 0 0 1-2.16 3.19" />
                    <path d="M14.12 14.12a3 3 0 1 1-4.24-4.24" />
                    <line x1="1" y1="1" x2="23" y2="23" />
                  </svg>
                </button>
              {/if}

              <!-- Mark Watched / Unwatched per-profile toggle button on owned Movies, Episodes & Seasons -->
              {#if canToggleWatchedHere}
                <button
                  type="button"
                  class="exp-eye-btn"
                  class:active={effectiveViewerStatuses.some((s) => s.watched)}
                  disabled={watchedBusy}
                  aria-label="Mark Watched / Unwatched"
                  title="Mark Watched / Unwatched"
                  aria-expanded={watchedPopupOpen}
                  data-tv-focusable
                  data-tv-watched-btn
                  data-tv-expanded-top-action
                  onclick={toggleWatchedPopup}
                >
                  <svg viewBox="0 0 24 24" width="19" height="19" fill="none" stroke="currentColor" stroke-width="2.3" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <polyline points="20 6 9 17 4 12" />
                  </svg>
                </button>
              {/if}

              <!-- Trashcan Delete (Re-download / Un-monitor) button on every downloaded Movie or Episode -->
              {#if activePlayableId}
                <button
                  type="button"
                  class="exp-eye-btn exp-trash-btn"
                  aria-label={`Remove ${isTV ? 'Episode' : 'Movie'}`}
                  title={`Delete / Re-download ${isTV ? 'Episode' : 'Movie'}`}
                  data-tv-focusable
                  data-tv-expanded-top-action
                  onclick={() => {
                    eyePopupOpen = false;
                    deleteTarget = {
                      id: activePlayableId,
                      title: activeHeading,
                      mediaType: isTV ? 'tv' : 'movie'
                    };
                  }}
                >
                  <svg viewBox="0 0 24 24" width="19" height="19" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <polyline points="3 6 5 6 21 6" />
                    <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
                    <line x1="10" y1="11" x2="10" y2="17" />
                    <line x1="14" y1="11" x2="14" y2="17" />
                  </svg>
                </button>
              {/if}
            </div>

            <!-- Mark Watched / Unwatched Per-Profile Popover -->
            {#if watchedPopupOpen && canToggleWatchedHere}
              <div class="exp-eye-popup exp-watched-popup" role="menu" data-tv-eye-popup data-tv-watched-popup>
                {#each effectiveViewers as v (v.id)}
                  {@const w = isViewerWatchedHere(v.id)}
                  <button
                    type="button"
                    class="exp-eye-opt exp-watched-opt"
                    class:is-watched={w}
                    style="--vs-color:{v.avatar_color || '#7c3aed'};"
                    disabled={watchedBusy}
                    data-tv-focusable
                    onclick={() => void toggleWatchedForViewer(v)}
                  >
                    <span class="exp-watched-dot" style="background:{v.avatar_color || '#7c3aed'};"></span>
                    <span>{viewerInitials(v.name)} · {v.name}</span>
                    <span class="exp-watched-check">{w ? '✓' : '○'}</span>
                  </button>
                {/each}
              </div>
            {/if}

            <!-- Eyeball Action Popup (Icon-first: Bookmark | Download | Bookmark | Download) -->
            {#if eyePopupOpen}
              <div class="exp-eye-popup" role="menu" data-tv-eye-popup>
                <button
                  type="button"
                  class="exp-eye-opt"
                  aria-label="Save for Later"
                  title="Save for Later"
                  disabled={actionBusy}
                  data-tv-focusable
                  onclick={() => void applyWatchlistAction('save')}
                >
                  <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="m19 21-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z" />
                  </svg>
                </button>
                <button
                  type="button"
                  class="exp-eye-opt"
                  aria-label="Monitor / Download"
                  title="Monitor / Download"
                  disabled={actionBusy}
                  data-tv-focusable
                  onclick={() => void applyWatchlistAction('monitor')}
                >
                  <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                    <polyline points="7 10 12 15 17 10" />
                    <line x1="12" y1="15" x2="12" y2="3" />
                  </svg>
                </button>
                <button
                  type="button"
                  class="exp-eye-opt exp-eye-opt-accent"
                  aria-label="Save for Later & Monitor"
                  title="Save for Later & Monitor"
                  disabled={actionBusy}
                  data-tv-focusable
                  onclick={() => void applyWatchlistAction('both')}
                >
                  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="m19 21-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z" />
                  </svg>
                  <span class="exp-pipe" aria-hidden="true">|</span>
                  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                    <polyline points="7 10 12 15 17 10" />
                    <line x1="12" y1="15" x2="12" y2="3" />
                  </svg>
                </button>
                {#if isMonitored || currentSeasonMonitored}
                  <button
                    type="button"
                    class="exp-eye-opt exp-eye-opt-danger"
                    aria-label="Stop Monitoring"
                    title="Stop Monitoring"
                    disabled={actionBusy}
                    data-tv-focusable
                    onclick={() => void stopMonitoring()}
                  >
                    ✕
                  </button>
                {/if}
              </div>
            {/if}
          {:else if !fillHeight}
            <!-- Compact Desktop Web Preview Actions: PLAY (local/app) OR PLAY | [download] (NZB) + More Info + Eyeball -->
            <div class="preview-actions">
              {#if !isTV}
                {#if activePlayableId && (onWatch || onPlayItem)}
                  <button
                    type="button"
                    class="mwap-btn mwap-btn-primary exp-play-btn"
                    aria-label="Play"
                    title="Play"
                    onclick={() => {
                      if (onPlayItem) onPlayItem(activePlayableId, false);
                      else if (onWatch && item) onWatch(item, false);
                    }}
                  >
                    <span>PLAY</span>
                  </button>
                {:else if webStreamingProvider}
                  <button
                    type="button"
                    class="mwap-btn mwap-btn-primary exp-play-btn"
                    aria-label={`Play on ${webStreamingProvider.name}`}
                    title={`Play on ${webStreamingProvider.name}`}
                    onclick={() => openWebProvider(webStreamingProvider)}
                  >
                    {#if webStreamingProvider.logo_url}
                      <img
                        src={tmdbImageUrl(webStreamingProvider.logo_url, 'w185', tvToken)}
                        alt={webStreamingProvider.name}
                        class="compact-app-icon"
                        decoding="async"
                      />
                    {/if}
                    <span>PLAY</span>
                  </button>
                {:else if nzbCount && nzbCount > 0}
                  <button
                    type="button"
                    class="mwap-btn mwap-btn-primary exp-play-btn"
                    aria-label="Play & Download"
                    title="Play & Download"
                    disabled={actionBusy}
                    onclick={() => void startDownloadAndPlay()}
                  >
                    <span>PLAY</span>
                    <span class="exp-pipe" aria-hidden="true">|</span>
                    <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                      <polyline points="7 10 12 15 17 10" />
                      <line x1="12" y1="15" x2="12" y2="3" />
                    </svg>
                  </button>
                {/if}
              {/if}

              {#if activeTrailerKey && !trailerSuppressed}
                <button
                  type="button"
                  class="exp-btn exp-icon-btn exp-trailer-btn"
                  class:trailer-running={playingTrailer}
                  aria-label={playingTrailer ? 'Stop Trailer' : 'Play Trailer'}
                  title={playingTrailer ? 'Stop Trailer' : 'Play Trailer'}
                  aria-pressed={playingTrailer}
                  onclick={toggleTrailerPlayback}
                >
                  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <rect x="2" y="4" width="20" height="16" rx="2" />
                    <path d="M7 4v16" />
                    <path d="M17 4v16" />
                    <path d="M2 8h5" />
                    <path d="M2 16h5" />
                    <path d="M17 8h5" />
                    <path d="M17 16h5" />
                    {#if playingTrailer}
                      <rect x="10" y="10" width="4" height="4" fill="currentColor" stroke="none" />
                    {:else}
                      <polygon points="10.5 9.2 15 12 10.5 14.8 10.5 9.2" fill="currentColor" stroke="none" />
                    {/if}
                  </svg>
                </button>
              {/if}

              {#if onMoreInfo}
                <button
                  type="button"
                  class="mwap-btn exp-icon-btn"
                  aria-label="More Info"
                  title="More Info"
                  onclick={() => onMoreInfo(item)}
                >
                  <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <circle cx="12" cy="12" r="10" />
                    <line x1="12" y1="16" x2="12" y2="12" />
                    <line x1="12" y1="8" x2="12.01" y2="8" />
                  </svg>
                </button>
              {/if}

              {#if item.tmdb_id > 0}
                <button
                  type="button"
                  class="exp-eye-btn compact-eye-btn"
                  class:active={currentEyeActive}
                  disabled={actionBusy}
                  aria-label="Watchlist & Monitor"
                  title="Save for Later / Monitor"
                  aria-expanded={eyePopupOpen}
                  onclick={toggleEyePopup}
                >
                  <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M1 12s4-8 11-8 11 8 11 8-4 8-11 8-11-8-11-8z" />
                    <circle cx="12" cy="12" r="3" />
                  </svg>
                </button>
              {/if}

              {#if !isOwnedForHideCheck && item.tmdb_id > 0}
                <button
                  type="button"
                  class="exp-eye-btn compact-eye-btn exp-hide-btn"
                  disabled={hideBusy}
                  aria-label="Hide from Discover"
                  title="Hide from Discover"
                  onclick={() => void hideCurrentItem()}
                >
                  <svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M17.94 17.94A10.07 10.07 0 0 1 12 20c-7 0-11-8-11-8a18.45 18.45 0 0 1 5.06-5.94" />
                    <path d="M9.9 4.24A9.12 9.12 0 0 1 12 4c7 0 11 8 11 8a18.5 18.5 0 0 1-2.16 3.19" />
                    <path d="M14.12 14.12a3 3 0 1 1-4.24-4.24" />
                    <line x1="1" y1="1" x2="23" y2="23" />
                  </svg>
                </button>
              {/if}

              {#if !isTV && activePlayableId}
                <button
                  type="button"
                  class="exp-eye-btn compact-eye-btn exp-trash-btn"
                  aria-label="Remove Movie"
                  title="Delete / Re-download Movie"
                  onclick={() => {
                    eyePopupOpen = false;
                    deleteTarget = {
                      id: activePlayableId,
                      title: activeHeading,
                      mediaType: 'movie'
                    };
                  }}
                >
                  <svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <polyline points="3 6 5 6 21 6" />
                    <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
                    <line x1="10" y1="11" x2="10" y2="17" />
                    <line x1="14" y1="11" x2="14" y2="17" />
                  </svg>
                </button>
              {/if}
            </div>

            {#if eyePopupOpen}
              <div class="exp-eye-popup" role="menu">
                <button
                  type="button"
                  class="exp-eye-opt"
                  aria-label="Save for Later"
                  title="Save for Later"
                  disabled={actionBusy}
                  onclick={() => void applyWatchlistAction('save')}
                >
                  <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="m19 21-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z" />
                  </svg>
                </button>
                <button
                  type="button"
                  class="exp-eye-opt"
                  aria-label="Monitor / Download"
                  title="Monitor / Download"
                  disabled={actionBusy}
                  onclick={() => void applyWatchlistAction('monitor')}
                >
                  <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                    <polyline points="7 10 12 15 17 10" />
                    <line x1="12" y1="15" x2="12" y2="3" />
                  </svg>
                </button>
                <button
                  type="button"
                  class="exp-eye-opt exp-eye-opt-accent"
                  aria-label="Save for Later & Monitor"
                  title="Save for Later & Monitor"
                  disabled={actionBusy}
                  onclick={() => void applyWatchlistAction('both')}
                >
                  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="m19 21-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z" />
                  </svg>
                  <span class="exp-pipe" aria-hidden="true">|</span>
                  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                    <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                    <polyline points="7 10 12 15 17 10" />
                    <line x1="12" y1="15" x2="12" y2="3" />
                  </svg>
                </button>
              </div>
            {/if}
          {/if}
        </div>

        <!-- DESCRIPTION (Expanded: Lower 1/3 full-width, focusable D-pad stop between Actions and Seasons/Episodes/Cast) -->
        {#if activeDescription}
          <div class="pane-desc" data-tv-expanded-desc-group={expanded ? '' : undefined}>
            {#if expanded}
              <button
                type="button"
                class="pane-desc-btn"
                data-tv-focusable
                data-tv-expanded-desc
                aria-label="Description"
                title={activeDescription}
                onclick={() => {}}
              >
                <p class="pane-overview">{activeDescription}</p>
              </button>
            {:else}
              <p class="pane-overview" title={activeDescription}>{activeDescription}</p>
            {/if}
          </div>
        {/if}
      </div>

      <!-- BELOW THE FOLD IN EXPANDED MODE: Borderless Seasons OR Horizontal Episodes -> Cast & Actors -> Similar -->
      {#if expanded}
        <div class="expanded-below">
          {#if isTV && drillLevel === 'show'}
            {#if tvSeasonsLoading && tvSeasons.length === 0}
              <p style="margin:0;font-size:0.82rem;color:#94a3b8;">Loading…</p>
            {:else if tvSeasons.length > 0}
              <!-- Borderless Season Cover Art Tiles (NO header, NO border, NO instructions) -->
              <div class="exp-season-strip" data-tv-horiz-strip data-tv-season-grid>
                {#each tvSeasons as sea (sea.season_number)}
                  {@const sPoster = sea.poster_url || details?.poster_url || item.poster_url || ''}
                  {@const missingHasNzb = sea.missing_count > 0 && Boolean(nzbCount && nzbCount > 0)}
                  <button
                    type="button"
                    class="exp-season-tile"
                    data-tv-focusable
                    data-tv-horiz-item
                    title={sea.name || `Season ${sea.season_number}`}
                    onclick={() => drillToSeason(sea.season_number)}
                  >
                    <div class="exp-season-poster">
                      {#if sPoster}
                        <img
                          use:cachedImg={tmdbImageUrl(sPoster, 'w185', tvToken)}
                          alt={sea.name || `Season ${sea.season_number}`}
                          decoding="async"
                        />
                      {:else}
                        <div class="preview-fallback" style="font-size:0.78rem;">S{sea.season_number}</div>
                      {/if}
                      <span class="exp-season-badge">
                        {sea.total_count}
                        {#if isWatchlistedOrTracked}
                          <span> | </span>
                          <span class:count-red={missingHasNzb}>{sea.owned_count}</span>
                        {/if}
                      </span>
                    </div>
                    <span class="exp-season-name">{sea.name || `Season ${sea.season_number}`}</span>
                  </button>
                {/each}
              </div>
            {/if}
          {:else if isTV && drillLevel === 'season' && selectedSeason}
            <!-- Horizontal Episode Rows (1..N): Row 1 Title, Row 2 2-line Description, Row 3 Info Pills -->
            <div class="expanded-episodes">
              {#if selectedSeason.episodes.length === 0}
                <div class="exp-ep-row" style="cursor:default;">
                  <div class="exp-ep-title">
                    <strong>{selectedSeason.name || `Season ${selectedSeason.season_number}`}</strong>
                  </div>
                  <div class="exp-ep-pills">
                    <span class="status-pill info">Upcoming</span>
                    <span class="status-pill muted">{selectedSeason.air_date ? formatAirDate(selectedSeason.air_date) : 'TBA'}</span>
                  </div>
                </div>
              {:else}
                {#each selectedSeason.episodes as ep (ep.episode_number)}
                  {@const epArt = ep.still_url || selectedSeason.poster_url || details?.backdrop_url || item.backdrop_url || item.poster_url || ''}
                  <button
                    type="button"
                    class="exp-ep-row"
                    data-tv-focusable
                    onfocus={() => {
                      focusedEpisodeOverview = ep.overview || '';
                    }}
                    onblur={clearEpHoldTimer}
                    onkeydown={(e) => handleEpisodeKeydown(e, ep)}
                    onkeyup={handleEpisodeKeyup}
                    onmouseenter={() => {
                      if (ep.overview) focusedEpisodeOverview = ep.overview;
                    }}
                    onclick={(e) => {
                      if (Date.now() < epSuppressClickUntil) {
                        e.preventDefault();
                        e.stopPropagation();
                        return;
                      }
                      drillToEpisode(ep.season_number, ep.episode_number);
                    }}
                  >
                    <div class="exp-ep-thumb">
                      {#if epArt}
                        <img
                          use:cachedImg={tmdbImageUrl(epArt, 'w342', tvToken)}
                          alt={ep.name || `Episode ${ep.episode_number}`}
                          decoding="async"
                        />
                      {:else}
                        <div class="exp-ep-thumb-fb">E{ep.episode_number}</div>
                      {/if}
                    </div>
                    <div class="exp-ep-body">
                      <div class="exp-ep-title" title={`Episode ${ep.episode_number}${ep.name && ep.name !== `Episode ${ep.episode_number}` ? ` — ${ep.name}` : ''}`}>
                        <strong>Episode {ep.episode_number}</strong>
                        {#if ep.name && ep.name !== `Episode ${ep.episode_number}`}
                          <span>{ep.name}</span>
                        {/if}
                      </div>
                      {#if ep.overview}
                        <p class="exp-ep-desc" title={ep.overview}>{ep.overview}</p>
                      {/if}
                      <div class="exp-ep-pills">
                        {#if ep.owned}
                          <span class="status-pill ok">In Library</span>
                        {:else if ep.aired}
                          <span class="status-pill muted">Not in Library</span>
                        {:else}
                          <span class="status-pill info">Upcoming</span>
                        {/if}
                        <span class="status-pill muted">{ep.air_date ? formatAirDate(ep.air_date) : 'TBA'}</span>
                        {#if ep.height}
                          <span class="status-pill info">{ep.height >= 2000 ? '4K' : `${ep.height}p`}</span>
                        {/if}
                        {#if ep.hdr}<span class="status-pill warn">HDR</span>{/if}
                        {#if ep.audio_channels && ep.audio_channels >= 6}
                          <span class="status-pill ok">5.1</span>
                        {/if}
                        {#if ep.duration_sec}
                          <span class="status-pill muted">{formatPlayTimePill(ep.duration_sec)}</span>
                        {/if}
                        {#if ep.viewer_statuses && ep.viewer_statuses.length > 0}
                          <ViewerStatusDots statuses={ep.viewer_statuses} position="inline" />
                        {/if}
                      </div>
                    </div>
                  </button>
                {/each}
              {/if}
            </div>
          {/if}

          {#if castList.length > 0}
            <section class="expanded-section">
              <h3>Cast &amp; Actors</h3>
              <div class="exp-horiz-strip" data-tv-horiz-strip>
                {#each castList.slice(0, 12) as actor (`${actor.id || 0}-${actor.name}`)}
                  <button
                    type="button"
                    class="exp-cast-card"
                    data-tv-focusable
                    data-tv-horiz-item
                    title={actor.character ? `${actor.name} — ${actor.character}` : actor.name}
                    onclick={() => onSelectActor?.(actor)}
                  >
                    {#if actor.profile_url}
                      <img use:cachedImg={tmdbImageUrl(actor.profile_url, 'w185', tvToken)} alt={actor.name} decoding="async" />
                    {:else}
                      <div class="exp-cast-fallback">{actor.name.slice(0, 2).toUpperCase()}</div>
                    {/if}
                    <strong class="exp-cast-name">{actor.name}</strong>
                    {#if actor.character}
                      <span class="exp-cast-char">{actor.character}</span>
                    {/if}
                  </button>
                {/each}
              </div>
            </section>
          {/if}

          {#if similarList.length > 0}
            <section class="expanded-section">
              <h3>Similar {isTV ? 'Shows' : 'Movies'}</h3>
              <div class="exp-horiz-strip" data-tv-horiz-strip>
                {#each similarList as sim (`${sim.media_type}-${sim.tmdb_id}`)}
                  <button
                    type="button"
                    class="exp-similar-card"
                    data-tv-focusable
                    data-tv-horiz-item
                    title={sim.title}
                    onclick={() => handleSelectSimilarCard(sim)}
                  >
                    <div class="exp-similar-poster">
                      {#if sim.poster_url}
                        <img use:cachedImg={tmdbImageUrl(sim.poster_url, 'w185', tvToken)} alt={sim.title} decoding="async" />
                      {:else}
                        <div class="preview-fallback" style="font-size:0.78rem;">{sim.title}</div>
                      {/if}
                    </div>
                  </button>
                {/each}
              </div>
            </section>
          {:else if loadingDetails}
            <p style="margin:0;font-size:0.82rem;color:#94a3b8;">Loading…</p>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</aside>

{#if launchingSplash}
  <div class="launch-splash-overlay" role="status" aria-live="polite" aria-label={`Opening ${launchingSplash.label}`}>
    {#if launchingSplash.coverUrl}
      <img src={launchingSplash.coverUrl} alt="" class="launch-splash-img" />
    {/if}
    <div class="launch-splash-scrim"></div>
    <div class="launch-splash-center">
      <div class="launch-spinner"></div>
    </div>
  </div>
{/if}

{#if theaterTarget}
  <DownloadAndPlayOverlay
    targetTitle={theaterTarget.title}
    tmdbId={theaterTarget.tmdbId}
    mediaType={theaterTarget.mediaType}
    activityId={theaterTarget.activityId}
    similarItems={similarList}
    {tvToken}
    onReadyToPlay={(libId) => {
      theaterTarget = null;
      onPlayItem?.(libId, false);
    }}
    onClose={() => {
      theaterTarget = null;
    }}
  />
{/if}

{#if epContextMenu}
  {@const ep = epContextMenu.ep}
  <div
    class="ep-ctx-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label={`Episode ${ep.episode_number} actions`}
    tabindex="-1"
    onclick={(e) => {
      if (e.target === e.currentTarget) closeEpContextMenu();
    }}
    onkeydown={(e) => {
      if (e.key === 'Escape' || e.key === 'Backspace') {
        e.preventDefault();
        e.stopPropagation();
        closeEpContextMenu();
      }
    }}
  >
    <div class="ep-context-menu">
      <div class="ep-ctx-head">
        <strong>Episode {ep.episode_number}{ep.name && ep.name !== `Episode ${ep.episode_number}` ? ` — ${ep.name}` : ''}</strong>
      </div>
      <div class="ep-ctx-actions">
        {#if ep.owned && ep.library_item_id}
          <button
            type="button"
            class="exp-btn"
            data-tv-focusable
            onclick={() => {
              const id = ep.library_item_id || '';
              closeEpContextMenu();
              if (id) onPlayItem?.(id, false);
            }}
          >
            ▶ Play Episode
          </button>
        {/if}
        <button
          type="button"
          class="exp-btn"
          data-tv-focusable
          onclick={() => {
            closeEpContextMenu();
            drillToEpisode(ep.season_number, ep.episode_number);
          }}
        >
          Episode Details
        </button>
        {#if ep.owned && ep.library_item_id}
          <button
            type="button"
            class="exp-btn exp-trash-btn"
            data-tv-focusable
            onclick={() => {
              const id = ep.library_item_id || '';
              const title = `${showTitle} · S${String(ep.season_number).padStart(2, '0')}E${String(ep.episode_number).padStart(2, '0')}${ep.name ? ` — ${ep.name}` : ''}`;
              epContextMenu = null;
              deleteTarget = { id, title, mediaType: 'tv' };
            }}
          >
            🗑 Delete / Re-download Episode
          </button>
        {/if}
        <button type="button" class="exp-btn" data-tv-focusable onclick={closeEpContextMenu}>
          Cancel
        </button>
      </div>
    </div>
  </div>
{/if}

<LibraryDeleteDialog
  open={Boolean(deleteTarget)}
  libraryItemId={deleteTarget?.id || ''}
  title={deleteTarget?.title || ''}
  mediaType={deleteTarget?.mediaType || 'movie'}
  {tvToken}
  {dark}
  onClose={() => (deleteTarget = null)}
  onCompleted={handleDeleteCompleted}
/>

<style>
  .preview-pane {
    border: 0;
    border-radius: 14px;
    background: var(--tv-surface, color-mix(in srgb, var(--surface) 88%, var(--bg)));
    box-shadow: 0 14px 36px -18px rgba(0, 0, 0, 0.55);
    overflow: hidden;
    display: flex;
    flex-direction: column;
    contain: layout paint;
  }

  .preview-dark {
    background: var(--tv-surface, #0b1120);
    box-shadow: none;
    color: #f8fafc;
  }

  .preview-fill {
    height: 100%;
    min-height: 0;
  }

  .preview-expanded {
    border: 0;
  }

  .preview-empty {
    padding: 1.5rem 1rem;
    text-align: center;
    margin: auto 0;
  }

  .pane-scroll {
    height: 100%;
    min-height: 0;
    overflow-y: hidden;
    display: flex;
    flex-direction: column;
  }

  .preview-expanded .pane-scroll {
    overflow-y: auto;
    scrollbar-width: thin;
    scrollbar-color: rgba(148, 163, 184, 0.35) transparent;
  }

  .pane-stage {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-template-areas:
      'hero'
      'meta'
      'desc';
    gap: 0.45rem;
    padding: 0.5rem 0.65rem 0.7rem;
    align-content: start;
  }

  .preview-expanded .pane-stage {
    grid-template-columns: minmax(0, 1fr) minmax(0, 2fr);
    grid-template-rows: auto auto;
    grid-template-areas:
      'meta hero'
      'desc desc';
    gap: 0.85rem 1.15rem;
    padding: 0.9rem 1.15rem 0.75rem;
    align-items: start;
  }

  .pane-hero {
    grid-area: hero;
    position: relative;
    width: 100%;
    aspect-ratio: 16 / 9;
    max-height: 210px;
    border-radius: 10px;
    background: #050812;
    overflow: hidden;
    border: 0;
  }

  .preview-expanded .pane-hero {
    max-height: 58vh;
  }

  .pane-meta {
    grid-area: meta;
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
    min-width: 0;
  }

  .pane-desc {
    grid-area: desc;
    min-width: 0;
  }

  .preview-expanded .pane-desc {
    padding-top: 0.45rem;
    border-top: 0;
  }

  .preview-backdrop {
    width: 100%;
    height: 100%;
    object-fit: cover;
    border: 0;
    display: block;
  }

  .preview-trailer-video {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: contain;
    border: 0;
    display: block;
    background: #000;
    opacity: 0;
    pointer-events: none;
    z-index: 1;
  }

  .preview-trailer-video.video-visible {
    opacity: 1;
  }

  .preview-trailer-iframe {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    border: 0;
    display: block;
    pointer-events: none;
    z-index: 1;
  }

  .preview-pane:not(.preview-dark) .preview-trailer-video.video-visible,
  .preview-pane:not(.preview-dark) .preview-trailer-iframe {
    pointer-events: auto;
  }

  .watch-trailer-btn {
    position: absolute;
    right: 0.55rem;
    bottom: 0.55rem;
    z-index: 2;
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    padding: 0.38rem 0.78rem;
    border-radius: 999px;
    border: 0;
    background: rgba(15, 23, 42, 0.86);
    color: #f8fafc;
    font: inherit;
    font-size: 0.78rem;
    font-weight: 600;
    cursor: pointer;
    backdrop-filter: blur(6px);
  }

  .watch-trailer-btn:hover,
  .watch-trailer-btn:focus-visible {
    background: rgba(124, 58, 237, 0.92);
    outline: none;
  }

  .stop-trailer-btn {
    position: absolute;
    top: 0.5rem;
    right: 0.5rem;
    z-index: 3;
    display: inline-flex;
    align-items: center;
    padding: 0.28rem 0.65rem;
    border-radius: 999px;
    border: 0;
    background: rgba(15, 23, 42, 0.85);
    color: #f8fafc;
    font: inherit;
    font-size: 0.74rem;
    font-weight: 600;
    cursor: pointer;
  }

  .stop-trailer-btn.stop-trailer-left {
    right: auto;
    left: 0.5rem;
  }

  .preview-dismiss-btn {
    position: absolute;
    top: 0.45rem;
    right: 0.45rem;
    z-index: 4;
    width: 28px;
    height: 28px;
    padding: 0;
    border-radius: 999px;
    border: 0;
    background: rgba(15, 23, 42, 0.78);
    color: #f8fafc;
    font: inherit;
    font-size: 0.8rem;
    font-weight: 600;
    display: grid;
    place-items: center;
    cursor: pointer;
  }

  .preview-fallback {
    width: 100%;
    height: 100%;
    display: grid;
    place-items: center;
    padding: 0.85rem;
    font-weight: 700;
    font-size: 1.05rem;
    color: #cbd5e1;
    text-align: center;
  }

  .preview-countdown-pill {
    position: absolute;
    right: 0.5rem;
    bottom: 0.5rem;
    z-index: 2;
    min-width: 1.65rem;
    height: 1.65rem;
    padding: 0 0.35rem;
    display: grid;
    place-items: center;
    background: rgba(5, 8, 18, 0.86);
    color: #f8fafc;
    border: 0;
    border-radius: 999px;
    font-size: 0.78rem;
    font-weight: 700;
    font-variant-numeric: tabular-nums;
    line-height: 1;
    pointer-events: none;
  }

  .pane-title {
    margin: 0;
    font-size: 1.08rem;
    line-height: 1.18;
    letter-spacing: -0.015em;
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .pane-title:hover {
    display: block;
    line-clamp: unset;
    -webkit-line-clamp: unset;
    overflow: visible;
  }

  .preview-expanded .pane-title {
    font-size: 1.4rem;
    line-clamp: 3;
    -webkit-line-clamp: 3;
  }

  .expanded-tagline {
    margin: 0.2rem 0 0;
    font-style: italic;
    color: #94a3b8;
    font-size: 0.82rem;
  }

  .preview-badges {
    display: flex;
    flex-wrap: wrap;
    gap: 0.3rem;
  }

  .stream-pill {
    background: #0f3a4a;
    color: #67e8f9;
  }

  .cinema-pill {
    background: #3b1d0a;
    color: #fcd34d;
  }

  .count-red {
    color: #f87171;
    font-weight: 800;
  }

  .preview-genres {
    display: flex;
    flex-wrap: wrap;
    gap: 0.3rem;
  }

  .genre-tag {
    font-size: 0.7rem;
    font-weight: 600;
    padding: 0.12rem 0.46rem;
    border-radius: 6px;
    background: var(--tv-accent-soft, #2e1065);
    color: #e9d5ff;
  }

  .pane-overview {
    margin: 0;
    font-size: 0.8rem;
    line-height: 1.42;
    color: #cbd5e1;
    display: -webkit-box;
    line-clamp: 4;
    -webkit-line-clamp: 4;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .pane-overview:hover {
    display: block;
    line-clamp: unset;
    -webkit-line-clamp: unset;
    overflow: visible;
  }

  .preview-expanded .pane-overview {
    font-size: 0.9rem;
    line-height: 1.5;
    display: block;
    line-clamp: unset;
    -webkit-line-clamp: unset;
    overflow: visible;
  }

  .preview-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.45rem;
    padding-top: 0.25rem;
  }

  .expanded-below {
    padding: 0.45rem 1.15rem 1.6rem;
    display: flex;
    flex-direction: column;
    gap: 1.05rem;
  }

  .expanded-feedback {
    padding: 0.42rem 0.72rem;
    border-radius: 8px;
    border: 0;
    background: rgba(255, 255, 255, 0.08);
    font-size: 0.8rem;
  }

  .exp-btn {
    background: #121622;
    color: #ffffff;
    border: 0;
    border-radius: 10px;
    padding: 0.48rem 0.92rem;
    font: inherit;
    font-size: 0.86rem;
    font-weight: 600;
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    gap: 0.42rem;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .exp-btn-primary {
    background: #1a2030;
    color: #ffffff;
  }

  .exp-btn-listed {
    background: #1f2638;
    color: #ffffff;
  }

  .exp-btn-stream {
    padding: 0.36rem 0.65rem 0.36rem 0.45rem;
  }

  .exp-resume-btn {
    padding: 0.44rem 0.85rem;
    white-space: nowrap;
  }

  .exp-resume-ts {
    font-variant-numeric: tabular-nums;
    font-weight: 700;
  }

  .exp-btn:active,
  .exp-eye-btn:active,
  .exp-eye-opt:active,
  :global(.tv-btn-pulsing).exp-btn,
  :global(.tv-btn-pulsing).exp-eye-btn,
  :global(.tv-btn-pulsing).exp-eye-opt {
    animation: expBtnPulse 220ms ease-out;
  }

  @keyframes expBtnPulse {
    0% {
      transform: scale(1);
      filter: brightness(1);
    }
    45% {
      transform: scale(0.93);
      filter: brightness(1.28);
    }
    100% {
      transform: scale(1.03);
      filter: brightness(1);
    }
  }

  .exp-icon-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 0.35rem;
    min-width: 40px;
    min-height: 36px;
    padding: 0.4rem 0.65rem;
  }

  .exp-pipe {
    opacity: 0.65;
    font-weight: 700;
    line-height: 1;
  }

  .compact-app-icon {
    width: 18px;
    height: 18px;
    border-radius: 4px;
    object-fit: cover;
    display: block;
  }

  .exp-app-icon {
    width: 24px;
    height: 24px;
    border-radius: 5px;
    object-fit: cover;
    display: block;
    background: #0b1120;
    flex-shrink: 0;
  }

  .exp-app-icon.exp-app-banner {
    width: 42px;
    height: 24px;
    object-fit: contain;
    border-radius: 4px;
  }

  .exp-eye-btn {
    margin-left: auto;
    width: 40px;
    height: 40px;
    padding: 0;
    border-radius: 10px;
    border: 0;
    background: #121622;
    color: #ffffff;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    flex-shrink: 0;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .exp-eye-btn.active {
    background: #1f2638;
    color: #ffffff;
  }

  .compact-eye-btn {
    width: 34px;
    height: 34px;
  }

  .exp-eye-popup {
    display: flex;
    flex-wrap: wrap;
    gap: 0.45rem;
    padding: 0.45rem;
    border-radius: 10px;
    border: 0;
    background: rgba(15, 23, 42, 0.94);
  }

  .exp-eye-opt {
    padding: 0.38rem 0.65rem;
    border-radius: 8px;
    border: 0;
    background: #121622;
    color: #ffffff;
    font: inherit;
    font-size: 0.8rem;
    font-weight: 600;
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 0.3rem;
    min-width: 38px;
    min-height: 36px;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .exp-eye-opt-accent {
    background: #1a2030;
    color: #ffffff;
  }

  .exp-eye-opt-danger {
    color: #ffffff;
  }

  .pane-desc-btn {
    width: 100%;
    text-align: left;
    background: transparent;
    color: inherit;
    font: inherit;
    border: 0;
    border-radius: 8px;
    padding: 0.4rem 0.55rem;
    margin: -0.25rem -0.55rem 0;
    cursor: default;
    display: block;
    transition: background-color 140ms ease;
  }

  .pane-desc-btn:focus-visible,
  .pane-desc-btn:focus {
    outline: none;
    background: color-mix(in srgb, var(--tv-accent, #7c3aed) 26%, #0b1120);
  }

  .exp-trailer-btn {
    background: #121622;
    color: #ffffff;
  }

  .exp-trailer-btn.trailer-running {
    background: var(--tv-accent, var(--accent, #7c3aed));
    color: #ffffff;
  }

  @keyframes expFocusPulse {
    0%, 100% {
      transform: scale(1);
      filter: brightness(1);
    }
    50% {
      transform: scale(1.06);
      filter: brightness(1.22);
    }
  }

  .exp-btn:hover,
  .exp-btn:focus,
  .exp-btn:focus-visible,
  .exp-eye-btn:hover,
  .exp-eye-btn:focus,
  .exp-eye-btn:focus-visible,
  .exp-eye-opt:hover,
  .exp-eye-opt:focus,
  .exp-eye-opt:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .exp-btn:focus,
  .exp-btn:focus-visible,
  .exp-eye-btn:focus,
  .exp-eye-btn:focus-visible,
  .exp-eye-opt:focus,
  .exp-eye-opt:focus-visible {
    animation: expFocusPulse 1.3s ease-in-out infinite;
  }

  .exp-ep-row:hover,
  .exp-ep-row:focus,
  .exp-ep-row:focus-visible {
    outline: none;
    background: color-mix(in srgb, var(--tv-accent, #7c3aed) 26%, var(--tv-card, #111827));
    box-shadow: inset 5px 0 0 var(--tv-focus, #38bdf8);
    color: #ffffff;
  }

  .exp-ep-row:focus .exp-ep-title strong,
  .exp-ep-row:focus-visible .exp-ep-title strong {
    color: var(--tv-focus, #38bdf8);
  }

  .exp-ep-row:focus .exp-ep-desc,
  .exp-ep-row:focus-visible .exp-ep-desc {
    color: #f1f5f9;
  }

  .exp-ep-row:focus .exp-ep-pills .status-pill,
  .exp-ep-row:focus-visible .exp-ep-pills .status-pill {
    background: rgba(5, 8, 18, 0.72);
    color: #f8fafc;
  }

  .exp-ep-row:focus .exp-ep-pills .status-pill.ok,
  .exp-ep-row:focus-visible .exp-ep-pills .status-pill.ok {
    background: rgba(20, 83, 45, 0.9);
    color: #bbf7d0;
  }

  .exp-ep-row:focus .exp-ep-pills .status-pill.info,
  .exp-ep-row:focus-visible .exp-ep-pills .status-pill.info {
    background: rgba(12, 74, 110, 0.9);
    color: #bae6fd;
  }

  .exp-ep-row:focus .exp-ep-pills .status-pill.warn,
  .exp-ep-row:focus-visible .exp-ep-pills .status-pill.warn {
    background: rgba(120, 53, 15, 0.92);
    color: #fde68a;
  }

  .exp-season-tile,
  .exp-cast-card,
  .exp-similar-card {
    position: relative;
    transition: transform 160ms cubic-bezier(0.22, 1, 0.36, 1);
    transform-origin: center center;
  }

  .exp-season-tile:focus,
  .exp-season-tile:focus-visible,
  .exp-cast-card:focus,
  .exp-cast-card:focus-visible,
  .exp-similar-card:focus,
  .exp-similar-card:focus-visible {
    outline: none;
    background: transparent;
    transform: scale(1.18);
    z-index: 25;
  }

  .launch-splash-overlay {
    position: fixed;
    inset: 0;
    z-index: 160;
    background: #000000;
    overflow: hidden;
  }

  .launch-splash-img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
    opacity: 0.72;
  }

  .launch-splash-scrim {
    position: absolute;
    inset: 0;
    background: radial-gradient(circle at center, rgba(0, 0, 0, 0.25), rgba(0, 0, 0, 0.82));
  }

  .launch-splash-center {
    position: absolute;
    inset: 0;
    display: grid;
    place-items: center;
    z-index: 2;
  }

  .launch-spinner {
    width: 54px;
    height: 54px;
    border-radius: 50%;
    border: 4px solid rgba(255, 255, 255, 0.22);
    border-top-color: var(--tv-accent, #7c3aed);
    animation: launch-spin 0.8s linear infinite;
  }

  @keyframes launch-spin {
    to {
      transform: rotate(360deg);
    }
  }

  /* Borderless Season Cover Art Tiles */
  .exp-season-strip {
    display: flex;
    gap: 0.72rem;
    overflow-x: auto;
    padding: 1.1rem 0.65rem 1.1rem 0.35rem;
    scrollbar-width: thin;
    scrollbar-color: rgba(148, 163, 184, 0.35) transparent;
  }

  .exp-season-tile {
    flex: 0 0 112px;
    padding: 0.18rem;
    background: transparent;
    border: 0;
    border-radius: 10px;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 0.28rem;
  }

  .exp-season-poster {
    position: relative;
    width: 106px;
    aspect-ratio: 2 / 3;
    border-radius: 8px;
    overflow: hidden;
    background: #17192f;
  }

  .exp-season-poster img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .exp-season-badge {
    position: absolute;
    right: 5px;
    bottom: 5px;
    padding: 0.12rem 0.4rem;
    border-radius: 6px;
    background: rgba(5, 8, 18, 0.88);
    color: #f8fafc;
    font-size: 0.72rem;
    font-weight: 700;
    line-height: 1.2;
  }

  .exp-season-name {
    font-size: 0.78rem;
    font-weight: 600;
    line-height: 1.18;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  /* Horizontal Episode Rows (1..N): Title, 2-line Description, Info Pills */
  .expanded-episodes {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .exp-ep-row {
    width: 100%;
    background: rgba(255, 255, 255, 0.05);
    color: #f8fafc;
    border: 0;
    border-radius: 10px;
    padding: 0.55rem 0.72rem;
    display: flex;
    flex-direction: row;
    align-items: flex-start;
    gap: 0.75rem;
    text-align: left;
    font: inherit;
    font-size: 0.84rem;
    cursor: pointer;
  }

  .exp-ep-thumb {
    flex: 0 0 132px;
    width: 132px;
    aspect-ratio: 16 / 9;
    border-radius: 7px;
    overflow: hidden;
    background: #050812;
  }

  .exp-ep-thumb img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .exp-ep-thumb-fb {
    width: 100%;
    height: 100%;
    display: grid;
    place-items: center;
    font-weight: 700;
    font-size: 0.85rem;
    color: #94a3b8;
  }

  .exp-ep-body {
    flex: 1 1 0;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 0.28rem;
  }

  .exp-ep-title {
    display: flex;
    align-items: baseline;
    gap: 0.45rem;
    font-size: 0.88rem;
    font-weight: 600;
    min-width: 0;
  }

  .exp-ep-title strong {
    color: var(--tv-focus, #38bdf8);
    font-variant-numeric: tabular-nums;
    flex-shrink: 0;
  }

  .exp-ep-title span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .exp-ep-row:hover .exp-ep-title span,
  .exp-ep-row:focus-visible .exp-ep-title span {
    white-space: normal;
  }

  .exp-ep-desc {
    margin: 0;
    font-size: 0.78rem;
    line-height: 1.38;
    color: #cbd5e1;
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .exp-ep-row:hover .exp-ep-desc {
    display: block;
    line-clamp: unset;
    -webkit-line-clamp: unset;
    overflow: visible;
  }

  .exp-ep-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 0.28rem;
  }

  .expanded-section {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .expanded-section h3 {
    position: relative;
    z-index: 1;
    margin: 0;
    font-size: 0.92rem;
    color: #e2e8f0;
  }

  .exp-horiz-strip {
    display: flex;
    gap: 0.72rem;
    overflow-x: auto;
    padding: 1.1rem 0.65rem 1.1rem 0.35rem;
    scrollbar-width: thin;
    scrollbar-color: rgba(148, 163, 184, 0.35) transparent;
  }

  .exp-cast-card {
    flex: 0 0 88px;
    padding: 0.28rem 0.25rem;
    background: transparent;
    border: 0;
    border-radius: 8px;
    color: inherit;
    font: inherit;
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 0.24rem;
    cursor: pointer;
  }

  .exp-cast-card img,
  .exp-cast-fallback {
    width: 60px;
    height: 60px;
    border-radius: 999px;
    object-fit: cover;
    border: 0;
    background: #1e293b;
    display: grid;
    place-items: center;
    font-weight: 700;
    font-size: 0.82rem;
    color: #cbd5e1;
  }

  .exp-cast-name {
    font-size: 0.76rem;
    line-height: 1.18;
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .exp-cast-char {
    font-size: 0.68rem;
    color: #94a3b8;
    line-height: 1.12;
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .exp-similar-card {
    flex: 0 0 108px;
    padding: 0.15rem;
    background: transparent;
    border: 0;
    border-radius: 8px;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
  }

  .exp-similar-poster {
    width: 104px;
    aspect-ratio: 2 / 3;
    border-radius: 8px;
    overflow: hidden;
    background: #17192f;
  }

  .exp-similar-poster img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    object-position: center;
    display: block;
  }

  .exp-trash-btn:hover,
  .exp-trash-btn:focus,
  .exp-trash-btn:focus-visible {
    background: #dc2626;
    color: #ffffff;
  }

  .ep-ctx-backdrop {
    position: fixed;
    inset: 0;
    z-index: 240;
    background: rgba(3, 6, 15, 0.78);
    display: grid;
    place-items: center;
    padding: 1.5rem;
  }

  .ep-context-menu {
    width: min(440px, 92vw);
    background: var(--tv-surface, #0b1120);
    border-radius: 16px;
    padding: 1.15rem 1.25rem;
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
    box-shadow: 0 24px 60px rgba(0, 0, 0, 0.65);
  }

  .ep-ctx-head {
    font-size: 1rem;
    color: #f8fafc;
  }

  .ep-ctx-actions {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .ep-ctx-actions .exp-btn {
    width: 100%;
    justify-content: flex-start;
    padding: 0.62rem 0.9rem;
  }

  .exp-play-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 0.4rem;
    font-weight: 800;
    letter-spacing: 0.05em;
    padding-left: 0.95rem;
    padding-right: 0.95rem;
  }

  .viewer-status-pill {
    background: color-mix(in srgb, var(--vs-color, #7c3aed) 22%, rgba(15, 23, 42, 0.9));
    border: 1px solid color-mix(in srgb, var(--vs-color, #7c3aed) 70%, transparent);
    color: #f8fafc;
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }

  .viewer-status-pill.vs-watched {
    background: color-mix(in srgb, var(--vs-color, #7c3aed) 34%, rgba(15, 23, 42, 0.85));
  }

  .exp-watched-popup {
    flex-wrap: wrap;
    gap: 0.38rem;
  }

  .exp-watched-opt {
    display: inline-flex;
    align-items: center;
    gap: 0.38rem;
    padding: 0.34rem 0.65rem;
    font-size: 0.8rem;
    font-weight: 600;
  }

  .exp-watched-opt.is-watched {
    background: color-mix(in srgb, var(--vs-color, #7c3aed) 36%, #141927);
    border-color: var(--vs-color, #7c3aed);
  }

  .exp-watched-dot {
    width: 8px;
    height: 8px;
    border-radius: 999px;
    flex-shrink: 0;
  }

  .exp-watched-check {
    font-weight: 800;
    opacity: 0.9;
  }
</style>
