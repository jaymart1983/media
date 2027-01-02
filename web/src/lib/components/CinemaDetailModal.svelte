<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import DownloadAndPlayOverlay from '$lib/components/DownloadAndPlayOverlay.svelte';
  import LibraryDeleteDialog from '$lib/components/LibraryDeleteDialog.svelte';
  import NZBReleasePicker from '$lib/components/NZBReleasePicker.svelte';
  import ViewerStatusDots from '$lib/components/ViewerStatusDots.svelte';
  import {
    discoverCache,
    formatBytes,
    formatPlayTimePill,
    formatViewerStatusPill,
    localStatusMeta,
    mediaStore,
    tmdbImageUrl,
    viewerInitials,
    type CastMember,
    type DiscoverItem,
    type HouseholdViewer,
    type InteractiveRelease,
    type PreviewCandidate,
    type TitleDetails,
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
    candidate,
    tvToken = '',
    viewers = [],
    initialOpenNzbPicker = false,
    onClose,
    onPlayItem,
    onSelectSimilar,
    onSelectActor,
    onHiddenItem,
    onLibraryChanged
  }: {
    candidate: PreviewCandidate;
    tvToken?: string;
    viewers?: HouseholdViewer[];
    initialOpenNzbPicker?: boolean;
    onClose: () => void;
    onPlayItem: (libraryItemId: string, startFromZero?: boolean) => void;
    onSelectSimilar?: (next: PreviewCandidate) => void;
    onSelectActor?: (actor: CastMember) => void;
    onHiddenItem?: (mediaType: 'movie' | 'tv', tmdbId: number) => void;
    onLibraryChanged?: () => void;
  } = $props();

  let sheetEl = $state<HTMLDivElement | null>(null);
  let details = $state<TitleDetails | null>(null);
  let loading = $state(false);
  let actionBusy = $state(false);
  let feedback = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);

  // TV Show drill-down (Show -> Season -> Episode)
  let tvSeasons = $state<TVSeasonMonitorView[]>([]);
  let tvSeasonsLoading = $state(false);
  let tvMonitorMode = $state<'all' | 'future' | 'missing' | 'none'>('none');
  let drillLevel = $state<TVDrillLevel>('show');
  let selectedSeasonNum = $state<number | null>(null);
  let selectedEpisodeNum = $state<number | null>(null);

  // Unified Eyeball popup (Save for Later | Monitor | Both) + Mark Watched popover
  let savedForLater = $state(false);
  let movieMonitored = $state(false);
  let eyePopupOpen = $state(false);
  let watchedPopupOpen = $state(false);
  let watchedBusy = $state(false);
  let liveViewerStatuses = $state<ViewerStatusBadge[] | null>(null);
  let fetchedViewers = $state<HouseholdViewer[]>([]);

  // Trashcan Delete (Re-download vs Un-monitor), Hide Non-Library & Per-Item Marker Detection state
  let deleteTarget = $state<{ id: string; title: string; mediaType: 'movie' | 'tv' } | null>(null);
  let hideBusy = $state(false);
  let detectingMarkers = $state(false);

  async function detectItemMarkers() {
    if (!localPlayableId || detectingMarkers) return;
    detectingMarkers = true;
    feedback = null;
    try {
      const res = await reqJSON<{
        markers?: {
          intro_end_sec?: number;
          credits_start_sec?: number;
          has_post_credits?: boolean;
          post_credit_scenes?: { label: string }[];
          detection_source?: string;
        };
      }>(`/api/markers/detect/${encodeURIComponent(localPlayableId)}`, { method: 'POST' });
      const mk = res.markers;
      if (mk) {
        const bits: string[] = [];
        if (mk.intro_end_sec && mk.intro_end_sec > 0) bits.push('Intro');
        if (mk.credits_start_sec && mk.credits_start_sec > 0) bits.push('Credits');
        if (mk.has_post_credits) bits.push('Post-Credit Scene');
        feedback = {
          tone: 'ok',
          text: bits.length > 0 ? `Detected: ${bits.join(', ')} (${mk.detection_source || 'local'})` : 'Scanned — no chapters/markers found'
        };
      }
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Marker detection failed' };
    } finally {
      detectingMarkers = false;
    }
  }

  // Full-screen Download & Play trailer theater overlay
  let theaterTarget = $state<{
    title: string;
    tmdbId: number;
    mediaType: 'movie' | 'tv';
    activityId: string;
  } | null>(null);

  // Web/PWA NZB availability check + optional manual picker
  let nzbChecking = $state(false);
  let nzbChecked = $state(false);
  let nzbError = $state('');
  let nzbReleases = $state<InteractiveRelease[]>([]);
  let nzbPickerOpen = $state(false);

  // Web UI click-only trailer state
  let trailerPlaying = $state(false);
  let trailerLoading = $state(false);
  let trailerStream = $state<TrailerStreamMeta | null>(null);
  let trailerNativeFailed = $state(false);

  const isTV = $derived((details?.media_type || candidate.media_type) === 'tv');
  const showTitle = $derived(details?.title || candidate.title);
  const modalTrailerKey = $derived(details?.trailer_key || candidate.trailer_key || '');
  const modalTrailerEmbedUrl = $derived(
    modalTrailerKey
      ? `https://www.youtube-nocookie.com/embed/${encodeURIComponent(modalTrailerKey)}?autoplay=1&controls=1&modestbranding=1&rel=0&playsinline=1`
      : ''
  );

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

  // Context-aware Hero image, Title, Subtitle, Description
  const activeHeroImage = $derived.by(() => {
    if (isTV && drillLevel === 'episode' && selectedEpisode?.still_url) {
      return tmdbImageUrl(selectedEpisode.still_url, 'w780', tvToken);
    }
    if (isTV && drillLevel === 'season' && selectedSeason?.poster_url) {
      return tmdbImageUrl(selectedSeason.poster_url, 'w780', tvToken);
    }
    return details?.backdrop_url || candidate.backdrop_url || candidate.poster_url || '';
  });

  const activeHeading = $derived.by(() => {
    if (isTV && drillLevel === 'episode' && selectedEpisode) {
      return `${showTitle}: Season ${selectedEpisode.season_number} · Episode ${selectedEpisode.episode_number}`;
    }
    if (isTV && drillLevel === 'season' && selectedSeason) {
      return `${showTitle}: ${selectedSeason.name || `Season ${selectedSeason.season_number}`}`;
    }
    return showTitle;
  });

  const activeSubtitle = $derived.by(() => {
    if (isTV && drillLevel === 'episode' && selectedEpisode?.name) {
      return selectedEpisode.name;
    }
    if (drillLevel === 'show' && details?.tagline) {
      return details.tagline;
    }
    return '';
  });

  const activeDescription = $derived.by(() => {
    if (isTV && drillLevel === 'episode' && selectedEpisode) {
      return selectedEpisode.overview || selectedSeason?.overview || details?.overview || candidate.overview || '';
    }
    if (isTV && drillLevel === 'season' && selectedSeason) {
      return selectedSeason.overview || details?.overview || candidate.overview || '';
    }
    return details?.overview || candidate.overview || '';
  });

  const activeSeasonYear = $derived.by(() => {
    if (!selectedSeason) return '';
    const raw = selectedSeason.air_date || selectedSeason.episodes[0]?.air_date || '';
    return raw ? raw.slice(0, 4) : '';
  });

  const integratedStreamProvider = $derived.by<WatchProviderBadge | null>(() => {
    const list = details?.watch_providers || [];
    for (const wp of list) {
      if (wp.category === 'flatrate' || wp.category === 'free' || wp.category === 'ads') {
        if (wp.android_tv_url || wp.web_url) return wp;
      }
    }
    for (const wp of list) {
      if (wp.category === 'flatrate' || wp.category === 'free' || wp.category === 'ads') {
        return wp;
      }
    }
    return null;
  });

  const tvSummary = $derived.by(() => {
    let owned = 0;
    let missing = 0;
    let total = 0;
    let nextAir = '';
    for (const s of tvSeasons) {
      owned += s.owned_count || 0;
      missing += s.missing_count || 0;
      total += s.total_count || s.episodes.length;
      const candidateAir =
        s.next_air_date ||
        s.episodes
          .filter((e) => !e.owned && !e.aired && Boolean(e.air_date))
          .map((e) => e.air_date || '')
          .sort()[0] ||
        '';
      if (candidateAir && (!nextAir || candidateAir < nextAir)) {
        nextAir = candidateAir;
      }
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

  const nzbQualifiedCount = $derived(
    nzbReleases.filter((r) => !r.rejected && !r.is_blocklisted).length
  );

  const currentDownloadParams = $derived.by(() => {
    if (!isTV) return { season: 0, episode: 0 };
    if (drillLevel === 'episode' && selectedEpisode) {
      return { season: selectedEpisode.season_number, episode: selectedEpisode.episode_number };
    }
    if (drillLevel === 'season' && selectedSeason) {
      return { season: selectedSeason.season_number, episode: 0 };
    }
    return { season: 0, episode: 0 };
  });

  const currentEyeActive = $derived.by(() => {
    if (!isTV) return Boolean(savedForLater || details?.in_watchlist || movieMonitored);
    if (drillLevel === 'season') return Boolean(savedForLater || details?.in_watchlist || currentSeasonMonitored);
    return Boolean(savedForLater || details?.in_watchlist || isMonitored);
  });

  function formatAirDate(raw?: string): string {
    if (!raw) return 'TBA';
    const d = new Date(`${raw}T00:00:00`);
    if (Number.isNaN(d.getTime())) return raw;
    return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' });
  }

  function pad2(n: number): string {
    return String(Math.max(0, n)).padStart(2, '0');
  }

  function scrollTop() {
    sheetEl?.scrollTo({ top: 0, behavior: 'smooth' });
  }

  function drillToShow() {
    eyePopupOpen = false;
    watchedPopupOpen = false;
    liveViewerStatuses = null;
    drillLevel = 'show';
    selectedSeasonNum = null;
    selectedEpisodeNum = null;
    scrollTop();
  }

  function drillToSeason(seasonNum: number) {
    eyePopupOpen = false;
    watchedPopupOpen = false;
    liveViewerStatuses = null;
    selectedSeasonNum = seasonNum;
    selectedEpisodeNum = null;
    drillLevel = 'season';
    scrollTop();
    if (!tvToken && candidate.tmdb_id > 0) {
      void checkNzbAvailability(candidate, false, seasonNum, 0);
    }
  }

  function drillToEpisode(seasonNum: number, episodeNum: number) {
    eyePopupOpen = false;
    watchedPopupOpen = false;
    liveViewerStatuses = null;
    selectedSeasonNum = seasonNum;
    selectedEpisodeNum = episodeNum;
    drillLevel = 'episode';
    scrollTop();
    if (!tvToken && candidate.tmdb_id > 0) {
      void checkNzbAvailability(candidate, false, seasonNum, episodeNum);
    }
  }

  function launchIntegratedApp(wp: WatchProviderBadge) {
    const title = showTitle;
    const bridge = (
      window as unknown as {
        MediaTVBridge?: {
          launchDeepLink?: (pkg: string, deep: string, web: string, title: string) => boolean;
        };
      }
    ).MediaTVBridge;
    if (bridge?.launchDeepLink && wp.android_tv_package) {
      bridge.launchDeepLink(wp.android_tv_package, wp.android_tv_url || '', wp.web_url || '', title);
      return;
    }
    if (wp.web_url) {
      window.open(wp.web_url, '_blank', 'noopener');
    } else if (wp.android_tv_url) {
      window.location.href = wp.android_tv_url;
    } else {
      const q = encodeURIComponent(title);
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
  }

  async function startModalTrailer() {
    const key = modalTrailerKey;
    if (!key) return;
    trailerPlaying = true;
    trailerNativeFailed = false;
    const cached = discoverCache.getTrailerStream(key);
    if (cached) {
      trailerStream = cached;
      return;
    }
    trailerLoading = true;
    try {
      const meta = await reqJSON<TrailerStreamMeta>(
        `/api/media/trailer/resolve?key=${encodeURIComponent(key)}`
      );
      if (meta && meta.available && meta.stream_url) {
        discoverCache.setTrailerStream(key, meta);
        trailerStream = meta;
      } else {
        trailerStream = { key, available: false };
      }
    } catch {
      trailerStream = { key, available: false };
    } finally {
      trailerLoading = false;
    }
  }

  function stopModalTrailer() {
    trailerPlaying = false;
    trailerLoading = false;
    trailerStream = null;
    trailerNativeFailed = false;
  }

  async function checkNzbAvailability(
    target: PreviewCandidate,
    forceRefresh = false,
    season = 0,
    episode = 0
  ) {
    if (tvToken || !target.tmdb_id || target.tmdb_id <= 0) return;
    const cacheKey = `${target.media_type}:${target.tmdb_id}:${season}:${episode}`;
    if (!forceRefresh) {
      const cached = discoverCache.getNZBReleases(cacheKey);
      if (cached !== null) {
        nzbReleases = cached;
        nzbChecked = true;
        nzbError = '';
        return;
      }
    }
    nzbChecking = true;
    nzbError = '';
    try {
      const qs = new URLSearchParams({
        media_type: target.media_type,
        tmdb_id: String(target.tmdb_id),
        q: target.title
      });
      if (target.year && target.year > 0) qs.set('year', String(target.year));
      if (season > 0) qs.set('season', String(season));
      if (episode > 0) qs.set('episode', String(episode));
      const res = await apiFetch<{ releases: InteractiveRelease[] }>(`/api/newznab/search?${qs.toString()}`);
      const list = res.releases || [];
      discoverCache.setNZBReleases(cacheKey, list);
      nzbReleases = list;
      nzbChecked = true;
    } catch (e) {
      nzbError = e instanceof Error ? e.message : 'Unable to check Newznab indexers';
      nzbChecked = true;
    } finally {
      nzbChecking = false;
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
    loading = !cached;
    try {
      const fresh = await reqJSON<TitleDetails>(
        `/api/discover/${encodeURIComponent(target.media_type)}/${target.tmdb_id}`
      );
      discoverCache.setDetails(key, fresh);
      details = fresh;
      savedForLater = Boolean(fresh.in_watchlist);
    } catch {
      // keep fallback
    } finally {
      loading = false;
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

  async function loadTVSeasonsAndMonitor(target: PreviewCandidate) {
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
      const fb = fallbackSeasonsFromGroup(target.show_group);
      if (fb.length > 0) tvSeasons = fb;
      tvSeasonsLoading = fb.length === 0;
    }
    try {
      const res = await reqJSON<MonResp>(`/api/tv/${target.tmdb_id}/monitor`);
      discoverCache.setTVMonitor(target.tmdb_id, res);
      tvMonitorMode = res.monitor?.monitor_mode || 'none';
      tvSeasons = res.seasons && res.seasons.length > 0 ? res.seasons : fallbackSeasonsFromGroup(target.show_group);
    } catch {
      if (tvSeasons.length === 0) {
        tvSeasons = fallbackSeasonsFromGroup(target.show_group);
      }
    } finally {
      tvSeasonsLoading = false;
    }
  }

  async function applyWatchlistAction(action: 'save' | 'monitor' | 'both') {
    const tmdbID = details?.tmdb_id || candidate.tmdb_id;
    if (!tmdbID || actionBusy) return;
    actionBusy = true;
    eyePopupOpen = false;
    feedback = null;

    const doSave = action === 'save' || action === 'both';
    const doMonitor = action === 'monitor' || action === 'both';

    try {
      if (!isTV) {
        // Movie: Save for Later (auto_download: false) and/or Monitor (auto_download: true -> searched on sweep & downloads!)
        await reqJSON('/api/watchlist', {
          method: 'POST',
          body: JSON.stringify({
            tmdb_id: tmdbID,
            media_type: 'movie',
            title: showTitle,
            year: details?.year || candidate.year || 0,
            release_date: details?.release_date || candidate.release_date || '',
            poster_url: details?.poster_url || candidate.poster_url || '',
            backdrop_url: details?.backdrop_url || candidate.backdrop_url || '',
            auto_download: doMonitor
          })
        });
        if (doSave) savedForLater = true;
        if (doMonitor) {
          movieMonitored = true;
          if (nzbQualifiedCount > 0) {
            await reqJSON('/api/downloads', {
              method: 'POST',
              body: JSON.stringify({
                tmdb_id: tmdbID,
                media_type: 'movie',
                title: showTitle,
                year: details?.year || candidate.year || 0,
                poster_url: details?.poster_url || candidate.poster_url || '',
                search_now: true
              })
            }).catch(() => {});
          }
        }
        if (details) details = { ...details, in_watchlist: true };
        feedback = {
          tone: 'ok',
          text:
            action === 'both'
              ? `Saved & monitoring ${showTitle}`
              : action === 'monitor'
                ? `Monitoring ${showTitle}`
                : `Saved ${showTitle}`
        };
      } else {
        // TV Show / Season / Episode
        if (doSave) {
          await reqJSON('/api/watchlist', {
            method: 'POST',
            body: JSON.stringify({
              tmdb_id: tmdbID,
              media_type: 'tv',
              title: showTitle,
              year: details?.year || candidate.year || 0,
              release_date: details?.release_date || candidate.release_date || '',
              poster_url: details?.poster_url || candidate.poster_url || '',
              backdrop_url: details?.backdrop_url || candidate.backdrop_url || '',
              auto_download: false
            })
          });
          savedForLater = true;
          if (details) details = { ...details, in_watchlist: true };
        }

        if (doMonitor) {
          const isSeasonScope = drillLevel === 'season' && selectedSeason;
          const isEpScope = drillLevel === 'episode' && selectedEpisode;
          const seasonTarget = isSeasonScope
            ? selectedSeason.season_number
            : isEpScope
              ? selectedEpisode.season_number
              : 0;
          const nextSeasons = tvSeasons.map((s) => ({
            season_number: s.season_number,
            monitored:
              drillLevel === 'show'
                ? true
                : s.season_number === seasonTarget
                  ? true
                  : s.monitored
          }));
          await reqJSON(`/api/tv/${tmdbID}/monitor`, {
            method: 'PUT',
            body: JSON.stringify({
              title: showTitle,
              monitor_mode: 'all',
              seasons: nextSeasons,
              grab_now: !isEpScope,
              season_number: isSeasonScope ? seasonTarget : 0
            })
          });
          if (isEpScope && selectedEpisode) {
            await reqJSON('/api/downloads', {
              method: 'POST',
              body: JSON.stringify({
                tmdb_id: tmdbID,
                media_type: 'tv',
                title: showTitle,
                year: details?.year || candidate.year || 0,
                poster_url: details?.poster_url || candidate.poster_url || '',
                season_number: selectedEpisode.season_number,
                episode_number: selectedEpisode.episode_number,
                search_now: true
              })
            }).catch(() => {});
          }
          tvMonitorMode = 'all';
          tvSeasons = tvSeasons.map((s) => ({
            ...s,
            monitored: drillLevel === 'show' ? true : s.season_number === seasonTarget ? true : s.monitored
          }));
        }

        const label =
          drillLevel === 'episode' && selectedEpisode
            ? `${showTitle} S${pad2(selectedEpisode.season_number)}E${pad2(selectedEpisode.episode_number)}`
            : drillLevel === 'season' && selectedSeason
              ? `${showTitle} Season ${selectedSeason.season_number}`
              : showTitle;
        feedback = {
          tone: 'ok',
          text:
            action === 'both'
              ? `Saved & monitoring ${label}`
              : action === 'monitor'
                ? `Monitoring ${label}`
                : `Saved ${label}`
        };
      }
      if (!tvToken && doMonitor) void mediaStore.refreshActivities();
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Action failed' };
    } finally {
      actionBusy = false;
    }
  }

  async function stopMonitoring() {
    const tmdbID = details?.tmdb_id || candidate.tmdb_id;
    if (!tmdbID || actionBusy) return;
    actionBusy = true;
    eyePopupOpen = false;
    try {
      if (isTV) {
        await reqJSON(`/api/tv/${tmdbID}/monitor`, {
          method: 'PUT',
          body: JSON.stringify({
            title: showTitle,
            monitor_mode: 'none',
            seasons: tvSeasons.map((s) => ({ season_number: s.season_number, monitored: false }))
          })
        });
        tvMonitorMode = 'none';
        tvSeasons = tvSeasons.map((s) => ({ ...s, monitored: false }));
      } else {
        movieMonitored = false;
      }
      feedback = { tone: 'ok', text: `Stopped monitoring ${showTitle}` };
    } catch {
      // ignore
    } finally {
      actionBusy = false;
    }
  }

  async function startDownloadAndPlay() {
    const tmdbID = details?.tmdb_id || candidate.tmdb_id;
    const mediaType = details?.media_type || candidate.media_type;
    if (!tmdbID || actionBusy) return;
    const { season, episode } = currentDownloadParams;
    actionBusy = true;
    feedback = null;
    try {
      const res = await reqJSON<{ activity?: { id?: string } }>('/api/downloads', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: tmdbID,
          media_type: mediaType,
          title: showTitle,
          year: details?.year || candidate.year || 0,
          poster_url: details?.poster_url || candidate.poster_url || '',
          season_number: season,
          episode_number: episode,
          search_now: true
        })
      });
      if (!tvToken) void mediaStore.refreshActivities();
      theaterTarget = {
        title: episode > 0 ? `${showTitle} · S${pad2(season)}E${pad2(episode)}` : showTitle,
        tmdbId: tmdbID,
        mediaType: mediaType === 'tv' ? 'tv' : 'movie',
        activityId: res?.activity?.id || ''
      };
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Download failed' };
    } finally {
      actionBusy = false;
    }
  }

  function openSimilarItem(sim: DiscoverItem) {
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

  const castList = $derived(details?.cast?.length ? details.cast : candidate.cast || []);
  const similarList = $derived(details?.similar?.length ? details.similar : candidate.similar || []);
  const directorName = $derived(details?.director || candidate.director || '');

  // Playable local ID ONLY for Movies or drilled-down Episode (NEVER on Show or Season level!)
  const localPlayableId = $derived.by(() => {
    if (isTV) {
      if (drillLevel === 'episode' && selectedEpisode?.owned && selectedEpisode.library_item_id) {
        return selectedEpisode.library_item_id;
      }
      return '';
    }
    return candidate.watch_progress?.library_item_id || candidate.library_item_id || details?.library_item_id || '';
  });

  let liveProgress = $state<WatchProgress | null>(null);

  const effectiveProgress = $derived.by(() => {
    if (liveProgress && localPlayableId && liveProgress.library_item_id === localPlayableId) {
      return liveProgress;
    }
    return isTV && drillLevel === 'episode' && selectedEpisode
      ? selectedEpisode.watch_progress || null
      : details?.watch_progress ||
          candidate.watch_progress ||
          candidate.library_item?.watch_progress ||
          null;
  });
  const effectiveDurationSec = $derived(
    isTV && drillLevel === 'episode' && selectedEpisode
      ? selectedEpisode.duration_sec || 0
      : effectiveProgress?.duration_sec ||
          candidate.duration_sec ||
          candidate.library_item?.duration_sec ||
          (details?.runtime_minutes ? details.runtime_minutes * 60 : 0)
  );
  const totalPlayTimePill = $derived(formatPlayTimePill(effectiveDurationSec));

  const effectiveViewers = $derived(viewers.length > 0 ? viewers : fetchedViewers);

  const effectiveViewerStatuses = $derived.by<ViewerStatusBadge[]>(() => {
    if (liveViewerStatuses !== null) return liveViewerStatuses;
    if (isTV && drillLevel === 'episode' && selectedEpisode?.viewer_statuses) {
      return selectedEpisode.viewer_statuses;
    }
    return (
      candidate.viewer_statuses ||
      candidate.library_item?.viewer_statuses ||
      candidate.show_group?.viewer_statuses ||
      []
    );
  });

  const canToggleWatchedHere = $derived.by(() => {
    if (effectiveViewers.length === 0) return false;
    if (localPlayableId) return true;
    if (isTV && drillLevel === 'season' && selectedSeason && selectedSeason.owned_count > 0 && (details?.tmdb_id || candidate.tmdb_id) > 0) {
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

  async function toggleWatchedForViewer(viewer: HouseholdViewer) {
    if (watchedBusy) return;
    const nextWatched = !isViewerWatchedHere(viewer.id);
    watchedBusy = true;
    feedback = null;
    try {
      if (localPlayableId) {
        const res = await reqJSON<{ viewer_statuses?: ViewerStatusBadge[] }>(
          `/api/watch-progress/${encodeURIComponent(localPlayableId)}/watched`,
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
        if (isTV) {
          discoverCache.clear();
          void loadTVSeasonsAndMonitor(candidate);
        }
      } else if (isTV && drillLevel === 'season' && selectedSeason) {
        const tmdbID = details?.tmdb_id || candidate.tmdb_id;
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
          void loadTVSeasonsAndMonitor(candidate);
        }
      }
      feedback = {
        tone: 'ok',
        text: `${viewer.name}: ${nextWatched ? 'Watched' : 'Unwatched'}`
      };
      onLibraryChanged?.();
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Unable to update watched status' };
    } finally {
      watchedBusy = false;
    }
  }

  const isOwnedNonLibraryCheck = $derived.by(() => {
    if (localPlayableId) return true;
    const st = details?.local_status || candidate.local_status || '';
    if (st === 'in_library') return true;
    if (isTV && tvSeasons.some((s) => s.owned_count > 0)) return true;
    return false;
  });

  async function hideCurrentItem() {
    const tmdbID = details?.tmdb_id || candidate.tmdb_id;
    if (!tmdbID || hideBusy) return;
    hideBusy = true;
    eyePopupOpen = false;
    feedback = null;
    try {
      await reqJSON('/api/hidden', {
        method: 'POST',
        body: JSON.stringify({
          media_type: candidate.media_type,
          tmdb_id: tmdbID,
          title: showTitle,
          year: details?.year || candidate.year || 0,
          poster_path: details?.poster_url || candidate.poster_url || ''
        })
      });
      discoverCache.clear();
      if (typeof window !== 'undefined') {
        window.dispatchEvent(
          new CustomEvent('media:hidden-changed', {
            detail: { media_type: candidate.media_type, tmdb_id: tmdbID, hidden: true }
          })
        );
      }
      onHiddenItem?.(candidate.media_type, tmdbID);
      onClose();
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
    onLibraryChanged?.();
    if (!tvToken) {
      void mediaStore.refreshActivities();
    }
    if (typeof window !== 'undefined') {
      window.dispatchEvent(new CustomEvent('media:library-changed'));
    }
    if (isTV) {
      void loadTVSeasonsAndMonitor(candidate);
    } else {
      void loadRichDetails(candidate);
    }
  }

  // Primary button mode at Episode / Movie level:
  // 1) localPlayableId or integratedStreamProvider -> Play
  // 2) else if NZBs available -> Download & Play
  // 3) else -> Monitor
  const showPrimaryPlayOrAction = $derived(!isTV || drillLevel === 'episode');

  $effect(() => {
    const id = localPlayableId;
    if (viewers.length === 0 && fetchedViewers.length === 0) {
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
    const fetchProgress = async () => {
      try {
        const [pRes, vRes] = await Promise.all([
          reqJSON<{ progress?: WatchProgress[] }>('/api/watch-progress'),
          reqJSON<{ viewer_statuses?: ViewerStatusBadge[] }>(`/api/watch-progress/${encodeURIComponent(id)}/viewers`)
        ]);
        const hit = (pRes.progress || []).find((p) => p.library_item_id === id) || null;
        if (id === localPlayableId) {
          if (hit) liveProgress = hit;
          liveViewerStatuses = vRes.viewer_statuses || [];
        }
      } catch {
        // non-fatal
      }
    };
    void fetchProgress();
    if (typeof window === 'undefined') return;
    const onVis = () => {
      if (!document.hidden && id === localPlayableId) void fetchProgress();
    };
    const onFocus = () => {
      if (id === localPlayableId) void fetchProgress();
    };
    const onProgressEvent = (ev: Event) => {
      const wp = (ev as CustomEvent<WatchProgress | undefined>).detail;
      if (wp && wp.library_item_id === id) liveProgress = wp;
    };
    document.addEventListener('visibilitychange', onVis);
    window.addEventListener('focus', onFocus);
    window.addEventListener('mediatv:progress', onProgressEvent);
    const timer = window.setInterval(() => {
      if (!document.hidden && id === localPlayableId) void fetchProgress();
    }, 60_000);
    return () => {
      document.removeEventListener('visibilitychange', onVis);
      window.removeEventListener('focus', onFocus);
      window.removeEventListener('mediatv:progress', onProgressEvent);
      window.clearInterval(timer);
    };
  });

  function handleModalKeydown(e: KeyboardEvent) {
    if (theaterTarget) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      if (watchedPopupOpen) {
        watchedPopupOpen = false;
      } else if (eyePopupOpen) {
        eyePopupOpen = false;
      } else if (drillLevel === 'episode' && selectedSeasonNum !== null) {
        drillToSeason(selectedSeasonNum);
      } else if (drillLevel === 'season') {
        drillToShow();
      } else {
        onClose();
      }
    }
  }

  $effect(() => {
    const target = candidate;
    stopModalTrailer();
    drillLevel = 'show';
    selectedSeasonNum = null;
    selectedEpisodeNum = null;
    eyePopupOpen = false;
    liveProgress = null;
    movieMonitored = false;
    theaterTarget = null;
    tvSeasons = [];
    tvMonitorMode = 'none';
    savedForLater = false;
    nzbPickerOpen = Boolean(initialOpenNzbPicker && !tvToken);
    nzbReleases = [];
    nzbChecked = false;
    nzbError = '';
    void loadRichDetails(target);
    void loadTVSeasonsAndMonitor(target);
    if (!tvToken && target.tmdb_id > 0) {
      void checkNzbAvailability(target);
    }
  });
</script>

<svelte:window onkeydown={handleModalKeydown} />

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
      onPlayItem(libId, true);
    }}
    onClose={() => (theaterTarget = null)}
  />
{/if}

<LibraryDeleteDialog
  open={Boolean(deleteTarget)}
  libraryItemId={deleteTarget?.id || ''}
  title={deleteTarget?.title || ''}
  mediaType={deleteTarget?.mediaType || 'movie'}
  {tvToken}
  onClose={() => (deleteTarget = null)}
  onCompleted={handleDeleteCompleted}
/>

<!-- svelte-ignore a11y_click_events_have_key_events -->
<div
  class="detail-backdrop"
  role="dialog"
  aria-modal="true"
  aria-label={activeHeading}
  tabindex={-1}
  onclick={(e) => {
    if (e.target === e.currentTarget) onClose();
  }}
>
  <div class="detail-sheet" bind:this={sheetEl}>
    <!-- HERO: Dynamically swaps to Season cover art or Episode still when drilling down! -->
    <div class="detail-hero">
      {#if activeHeroImage}
        <img
          src={activeHeroImage}
          alt={activeHeading}
          style="width:100%;height:100%;object-fit:cover;display:block;"
        />
      {/if}
      {#if !tvToken && trailerPlaying}
        {#if !trailerNativeFailed && trailerStream?.available && trailerStream?.stream_url}
          <!-- svelte-ignore a11y_media_has_caption -->
          <video
            src={trailerStream.stream_url}
            class="detail-trailer-media"
            autoplay
            controls
            playsinline
            onended={stopModalTrailer}
            onerror={() => (trailerNativeFailed = true)}
          ></video>
        {:else if !trailerLoading && modalTrailerEmbedUrl}
          <iframe
            src={modalTrailerEmbedUrl}
            title="{showTitle} Trailer"
            class="detail-trailer-media"
            allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture"
            allowfullscreen
            referrerpolicy="strict-origin-when-cross-origin"
          ></iframe>
        {/if}
        <button
          type="button"
          class="detail-trailer-close"
          onclick={stopModalTrailer}
          aria-label="Close trailer"
        >
          {trailerLoading ? 'Loading…' : '✕ Close Trailer'}
        </button>
      {:else}
        <div class="detail-hero-fade"></div>

        {#if isTV && drillLevel === 'season'}
          <button type="button" class="hero-back-btn" onclick={drillToShow} title={showTitle}>
            ← {showTitle}
          </button>
        {:else if isTV && drillLevel === 'episode' && selectedSeason}
          <button
            type="button"
            class="hero-back-btn"
            onclick={() => drillToSeason(selectedSeason.season_number)}
          >
            ← Season {selectedSeason.season_number}
          </button>
        {/if}

        <button
          type="button"
          class="detail-close-btn"
          onclick={onClose}
          aria-label="Close"
          title="Close"
        >
          ✕
        </button>

        {#if !tvToken && modalTrailerKey && drillLevel === 'show'}
          <button
            type="button"
            class="detail-trailer-btn"
            onclick={() => void startModalTrailer()}
          >
            ▶ Watch Trailer
          </button>
        {/if}
      {/if}
    </div>

    <div class="detail-content">
      <!-- Title + Context Primary Button (Play / Download & Play / Monitor) + Right-Justified Eyeball Icon -->
      <div class="detail-header-row">
        <div style="min-width:0;flex:1 1 190px;">
          <h2 class="detail-title" title={activeHeading}>{activeHeading}</h2>
          {#if activeSubtitle}
            <p class="detail-tagline" title={activeSubtitle}>{activeSubtitle}</p>
          {/if}
        </div>

        <div class="detail-actions-right">
          {#if showPrimaryPlayOrAction}
            {#if localPlayableId}
              <button
                type="button"
                class="mwap-btn mwap-btn-primary icon-combo-btn modal-play-btn"
                aria-label="Play"
                title="Play"
                data-tv-focusable
                onclick={() => onPlayItem(localPlayableId, false)}
              >
                <span>PLAY</span>
              </button>
            {:else if integratedStreamProvider}
              <button
                type="button"
                class="mwap-btn mwap-btn-primary icon-combo-btn modal-play-btn"
                aria-label={`Play on ${integratedStreamProvider.name}`}
                title={`Play on ${integratedStreamProvider.name}`}
                data-tv-focusable
                onclick={() => launchIntegratedApp(integratedStreamProvider)}
              >
                {#if integratedStreamProvider.logo_url}
                  <img
                    src={tmdbImageUrl(integratedStreamProvider.logo_url, 'w185', tvToken)}
                    alt={integratedStreamProvider.name}
                    class="btn-provider-icon"
                  />
                {/if}
                <span>PLAY</span>
              </button>
            {:else if nzbQualifiedCount > 0 && candidate.tmdb_id > 0}
              <button
                type="button"
                class="mwap-btn mwap-btn-primary icon-combo-btn modal-play-btn"
                aria-label="Play & Download"
                title="Play & Download"
                disabled={actionBusy}
                data-tv-focusable
                onclick={() => void startDownloadAndPlay()}
              >
                <span>PLAY</span>
                <span class="icon-pipe" aria-hidden="true">|</span>
                <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
                  <polyline points="7 10 12 15 17 10" />
                  <line x1="12" y1="15" x2="12" y2="3" />
                </svg>
              </button>
            {:else if candidate.tmdb_id > 0}
              <button
                type="button"
                class="mwap-btn icon-combo-btn"
                class:mwap-btn-primary={!isMonitored}
                aria-label={isMonitored ? 'Monitoring' : 'Monitor'}
                title={isMonitored ? 'Monitoring' : 'Monitor'}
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
            {/if}
          {/if}

          <!-- Trailer Toggle Button right of Play: highlighted while running, black/gray & white when stopped -->
          {#if !tvToken && modalTrailerKey && drillLevel === 'show'}
            <button
              type="button"
              class="icon-action-btn modal-trailer-toggle"
              class:trailer-running={trailerPlaying}
              aria-label={trailerPlaying ? 'Stop Trailer' : 'Play Trailer'}
              title={trailerPlaying ? 'Stop Trailer' : 'Play Trailer'}
              aria-pressed={trailerPlaying}
              data-tv-focusable
              onclick={() => {
                if (trailerPlaying) stopModalTrailer();
                else void startModalTrailer();
              }}
            >
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <rect x="2" y="4" width="20" height="16" rx="2" />
                <path d="M7 4v16" />
                <path d="M17 4v16" />
                <path d="M2 8h5" />
                <path d="M2 16h5" />
                <path d="M17 8h5" />
                <path d="M17 16h5" />
                {#if trailerPlaying}
                  <rect x="10" y="10" width="4" height="4" fill="currentColor" stroke="none" />
                {:else}
                  <polygon points="10.5 9.2 15 12 10.5 14.8 10.5 9.2" fill="currentColor" stroke="none" />
                {/if}
              </svg>
            </button>
          {/if}

          <!-- Unified Eyeball Watchlist Icon -->
          {#if candidate.tmdb_id > 0}
            <button
              type="button"
              class="icon-action-btn"
              class:eye-active={currentEyeActive}
              aria-label="Watchlist & Monitor"
              title="Save for Later / Monitor"
              disabled={actionBusy}
              data-tv-focusable
              onclick={() => (eyePopupOpen = !eyePopupOpen)}
            >
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M2.062 12.348a1 1 0 0 1 0-.696 10.75 10.75 0 0 1 19.876 0 1 1 0 0 1 0 .696 10.75 10.75 0 0 1-19.876 0" />
                <circle cx="12" cy="12" r="3" />
              </svg>
            </button>
          {/if}

          <!-- Hide (Eye-Off) button immediately right of Watchlist on non-library items -->
          {#if !isOwnedNonLibraryCheck && candidate.tmdb_id > 0}
            <button
              type="button"
              class="icon-action-btn hide-item-btn"
              aria-label="Hide from Discover"
              title="Hide from Discover"
              disabled={hideBusy}
              data-tv-focusable
              onclick={() => void hideCurrentItem()}
            >
              <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <path d="M17.94 17.94A10.07 10.07 0 0 1 12 20c-7 0-11-8-11-8a18.45 18.45 0 0 1 5.06-5.94" />
                <path d="M9.9 4.24A9.12 9.12 0 0 1 12 4c7 0 11 8 11 8a18.5 18.5 0 0 1-2.16 3.19" />
                <path d="M14.12 14.12a3 3 0 1 1-4.24-4.24" />
                <line x1="1" y1="1" x2="23" y2="23" />
              </svg>
            </button>
          {/if}

          <!-- Mark Watched / Unwatched toggle on owned Movies, Episodes & Seasons -->
          {#if canToggleWatchedHere}
            <button
              type="button"
              class="icon-action-btn"
              class:eye-active={effectiveViewerStatuses.some((s) => s.watched)}
              aria-label="Mark Watched / Unwatched"
              title="Mark Watched / Unwatched"
              disabled={watchedBusy}
              data-tv-focusable
              onclick={() => {
                eyePopupOpen = false;
                watchedPopupOpen = !watchedPopupOpen;
              }}
            >
              <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.3" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <polyline points="20 6 9 17 4 12" />
              </svg>
            </button>
          {/if}

          <!-- Per-item Detect Markers (Intro / Credits / Post-Credits) on owned Movies & Episodes -->
          {#if localPlayableId && !tvToken}
            <button
              type="button"
              class="icon-action-btn"
              aria-label="Detect Markers"
              title="Detect Intro, Credits & Post-Credit Scenes"
              disabled={detectingMarkers}
              data-tv-focusable
              onclick={() => void detectItemMarkers()}
            >
              <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <circle cx="12" cy="12" r="9" />
                <polyline points="12 7 12 12 15.5 14" />
              </svg>
            </button>
          {/if}

          <!-- Trashcan Delete (Re-download / Un-monitor) button on every downloaded Movie or Episode -->
          {#if localPlayableId}
            <button
              type="button"
              class="icon-action-btn trash-action-btn"
              aria-label={`Remove ${isTV ? 'Episode' : 'Movie'}`}
              title={`Delete / Re-download ${isTV ? 'Episode' : 'Movie'}`}
              data-tv-focusable
              onclick={() => {
                eyePopupOpen = false;
                deleteTarget = {
                  id: localPlayableId,
                  title: activeHeading,
                  mediaType: isTV ? 'tv' : 'movie'
                };
              }}
            >
              <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                <polyline points="3 6 5 6 21 6" />
                <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
                <line x1="10" y1="11" x2="10" y2="17" />
                <line x1="14" y1="11" x2="14" y2="17" />
              </svg>
            </button>
          {/if}
        </div>
      </div>

      <!-- Mark Watched / Unwatched Popover -->
      {#if watchedPopupOpen && canToggleWatchedHere}
        <div class="watchlist-popover" role="menu" aria-label="Mark watched by profile">
          {#each effectiveViewers as v (v.id)}
            {@const w = isViewerWatchedHere(v.id)}
            <button
              type="button"
              class="mwap-btn modal-watched-opt"
              class:is-watched={w}
              style="--vs-color:{v.avatar_color || '#7c3aed'};"
              disabled={watchedBusy}
              onclick={() => void toggleWatchedForViewer(v)}
            >
              <span class="modal-watched-dot" style="background:{v.avatar_color || '#7c3aed'};"></span>
              <span>{viewerInitials(v.name)} · {v.name}</span>
              <span>{w ? '✓' : '○'}</span>
            </button>
          {/each}
        </div>
      {/if}

      <!-- Unified Eyeball Popover: Bookmark (Save for Later) | Download (Monitor) | Bookmark | Download (Both) -->
      {#if eyePopupOpen}
        <div class="watchlist-popover" role="menu" aria-label="Watchlist options">
          <button
            type="button"
            class="mwap-btn icon-combo-btn"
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
            class="mwap-btn icon-combo-btn"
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
            class="mwap-btn mwap-btn-primary icon-combo-btn"
            aria-label="Save for Later & Monitor"
            title="Save for Later & Monitor"
            disabled={actionBusy}
            onclick={() => void applyWatchlistAction('both')}
          >
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="m19 21-7-4-7 4V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z" />
            </svg>
            <span class="icon-pipe" aria-hidden="true">|</span>
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
              <polyline points="7 10 12 15 17 10" />
              <line x1="12" y1="15" x2="12" y2="3" />
            </svg>
          </button>
          {#if isMonitored}
            <button
              type="button"
              class="mwap-btn icon-combo-btn"
              aria-label="Stop Monitoring"
              title="Stop Monitoring"
              disabled={actionBusy}
              onclick={() => void stopMonitoring()}
            >
              ✕
            </button>
          {/if}
        </div>
      {/if}

      <!-- Info Pills (Context-aware for Show / Season / Episode / Movie) -->
      <div class="detail-pills">
        {#if isTV && drillLevel === 'episode' && selectedEpisode}
          {#if selectedEpisode.owned}
            <span class="status-pill ok">In Library</span>
          {:else if selectedEpisode.aired}
            <span class="status-pill muted">Not in Library</span>
          {:else if selectedEpisode.air_date}
            <span class="status-pill info">Upcoming</span>
          {:else}
            <span class="status-pill muted">TBA</span>
          {/if}
          <span class="status-pill muted">{formatAirDate(selectedEpisode.air_date)}</span>
          {#if selectedEpisode.owned && selectedEpisode.height}
            <span class="status-pill info">{selectedEpisode.height >= 2000 ? '4K UHD' : `${selectedEpisode.height}p`}</span>
          {/if}
          {#if selectedEpisode.owned && selectedEpisode.hdr}<span class="status-pill warn">HDR</span>{/if}
          {#if selectedEpisode.owned && selectedEpisode.audio_channels && selectedEpisode.audio_channels >= 6}
            <span class="status-pill ok">5.1</span>
          {/if}
          {#if selectedEpisode.owned && selectedEpisode.duration_sec}
            <span class="status-pill muted">{formatPlayTimePill(selectedEpisode.duration_sec)}</span>
          {/if}
          {#if selectedEpisode.owned && selectedEpisode.size_bytes}
            <span class="status-pill muted">{formatBytes(selectedEpisode.size_bytes)}</span>
          {/if}
        {:else if isTV && drillLevel === 'season' && selectedSeason}
          {@const seaIncompleteRed = selectedSeason.missing_count > 0 && nzbQualifiedCount > 0}
          {#if selectedSeason.owned_count > 0}
            <span class="status-pill ok">In Library</span>
          {:else}
            <span class="status-pill muted">Not in Library</span>
          {/if}
          {#if activeSeasonYear}<span class="status-pill muted">{activeSeasonYear}</span>{/if}
          <span class="status-pill info">
            {#if isWatchlistedOrTracked || selectedSeason.owned_count > 0}
              {selectedSeason.total_count} | <strong class:count-red={seaIncompleteRed}>{selectedSeason.owned_count}</strong>
            {:else}
              {selectedSeason.total_count} eps
            {/if}
          </span>
          {#if selectedSeason.next_air_date}
            <span class="status-pill info">Next {formatAirDate(selectedSeason.next_air_date)}</span>
          {/if}
        {:else}
          {#if details?.local_status || candidate.local_status}
            {@const st = localStatusMeta(details?.local_status || candidate.local_status || '')}
            <span class="status-pill {st.tone}">{st.label}</span>
          {/if}
          {#if details?.year || candidate.year}<span class="status-pill muted">{details?.year || candidate.year}</span>{/if}
          {#if (details?.vote_average || candidate.vote_average || 0) > 0}
            <span class="status-pill warn">★ {(details?.vote_average || candidate.vote_average || 0).toFixed(1)}</span>
          {/if}
          {#if !isTV && totalPlayTimePill}
            <span class="status-pill muted">{totalPlayTimePill}</span>
          {/if}
          {#if isTV && tvSeasons.length > 0}
            {@const showIncompleteRed = tvSummary.missing > 0 && nzbQualifiedCount > 0}
            <span class="status-pill info">
              {tvSeasons.length} {tvSeasons.length === 1 ? 'Season' : 'Seasons'} ·
              {#if isWatchlistedOrTracked}
                {tvSummary.total} | <strong class:count-red={showIncompleteRed}>{tvSummary.owned}</strong>
              {:else}
                {tvSummary.total} eps
              {/if}
            </span>
            {#if tvSummary.nextAir}
              <span class="status-pill info">Next {formatAirDate(tvSummary.nextAir)}</span>
            {/if}
          {/if}
          {#if candidate.height}<span class="status-pill info">{candidate.height >= 2000 ? '4K UHD' : `${candidate.height}p`}</span>{/if}
          {#if candidate.hdr}<span class="status-pill warn">HDR</span>{/if}
          {#if candidate.audio_channels && candidate.audio_channels >= 6}<span class="status-pill ok">5.1</span>{/if}
          {#if directorName}
            <span class="status-pill muted">{isTV ? 'Creator' : 'Director'}: {directorName}</span>
          {/if}
        {/if}

        {#if isMonitored}
          <span class="status-pill ok">Monitored</span>
        {/if}

        {#if !tvToken && candidate.tmdb_id > 0}
          <button
            type="button"
            class="nzb-info-pill"
            class:has-nzb={nzbChecked && nzbQualifiedCount > 0}
            class:active={nzbPickerOpen}
            onclick={() => {
              nzbPickerOpen = !nzbPickerOpen;
              if (nzbPickerOpen) {
                void checkNzbAvailability(
                  candidate,
                  false,
                  currentDownloadParams.season,
                  currentDownloadParams.episode
                );
              }
            }}
          >
            {#if nzbChecking}
              <span class="nzb-spinner" aria-hidden="true"></span>
              <span>NZBs…</span>
            {:else if nzbQualifiedCount > 0}
              <span>{nzbQualifiedCount} NZBs</span>
            {:else}
              <span>0 NZBs</span>
            {/if}
          </button>
        {/if}

        {#if details?.availability_label}
          <span class="status-pill info">{details.availability_label}</span>
        {/if}
        {#if details?.genres}
          {#each details.genres as g (g.id)}
            <span class="status-pill info">{g.name}</span>
          {/each}
        {/if}

        <!-- Per-Profile 2-Initial Watched / Resume Pills -->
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

      {#if feedback}
        <div
          class="mwap-card"
          style="padding:0.55rem 0.8rem;border-color:{feedback.tone === 'ok' ? '#16a34a' : '#dc2626'};font-size:0.86rem;"
        >
          {feedback.text}
        </div>
      {/if}

      {#if !tvToken && nzbPickerOpen && candidate.tmdb_id > 0}
        <NZBReleasePicker
          title={showTitle}
          mediaType={details?.media_type || candidate.media_type}
          tmdbId={details?.tmdb_id || candidate.tmdb_id}
          year={details?.year || candidate.year || 0}
          posterUrl={details?.poster_url || candidate.poster_url || ''}
          season={currentDownloadParams.season}
          episode={currentDownloadParams.episode}
          releases={nzbReleases}
          loading={nzbChecking}
          error={nzbError}
          onRefresh={() =>
            void checkNzbAvailability(
              candidate,
              true,
              currentDownloadParams.season,
              currentDownloadParams.episode
            )}
          onGrabbed={(relTitle) => {
            feedback = { tone: 'ok', text: `Grabbed "${relTitle}"` };
          }}
        />
      {/if}

      <!-- Description -->
      {#if activeDescription}
        <p class="detail-overview" title={activeDescription}>
          {activeDescription}
        </p>
      {/if}

      <!-- SHOW LEVEL: Borderless Season Poster Tiles (NO outer border, NO header, NO instructions) -->
      {#if isTV && drillLevel === 'show' && tvSeasons.length > 0}
        <div class="seasons-tile-grid">
          {#each tvSeasons as sea (sea.season_number)}
            {@const seaTracked = isWatchlistedOrTracked || sea.monitored || sea.owned_count > 0}
            {@const seaIncompleteRed = sea.missing_count > 0 && nzbQualifiedCount > 0}
            {@const seaPoster = sea.poster_url || details?.poster_url || candidate.poster_url || ''}
            {@const seaLabel = sea.name || `Season ${sea.season_number}`}
            <button
              type="button"
              class="season-poster-tile"
              data-tv-focusable
              title={seaLabel}
              onclick={() => drillToSeason(sea.season_number)}
            >
              <div class="season-poster-media">
                {#if seaPoster}
                  <img src={tmdbImageUrl(seaPoster, 'w342', tvToken)} alt={seaLabel} loading="lazy" />
                {:else}
                  <div class="season-poster-fallback">S{pad2(sea.season_number)}</div>
                {/if}
                <div class="season-count-badge">
                  {#if seaTracked}
                    <span>{sea.total_count}</span>
                    <span class="badge-pipe">|</span>
                    <span
                      class:count-red={seaIncompleteRed}
                      class:count-ok={!seaIncompleteRed && sea.owned_count >= sea.total_count && sea.total_count > 0}
                    >
                      {sea.owned_count}
                    </span>
                  {:else}
                    <span>{sea.total_count} eps</span>
                  {/if}
                </div>
              </div>
              <div class="season-tile-title" title={seaLabel}>{seaLabel}</div>
            </button>
          {/each}
        </div>
      {:else if isTV && drillLevel === 'show' && tvSeasonsLoading}
        <div style="font-size:0.84rem;color:#94a3b8;">Loading seasons…</div>
      {/if}

      <!-- SEASON LEVEL: Borderless Horizontal Episode Rows in Order 1..N (Episode N + Cover Art + 2-line Description + Info Pills) -->
      {#if isTV && drillLevel === 'season' && selectedSeason}
        <div class="episodes-flow-list">
          {#if selectedSeason.episodes.length === 0}
            <div class="episode-flow-row" style="cursor:default;">
              {#if selectedSeason.poster_url || details?.backdrop_url}
                <img
                  src={tmdbImageUrl(selectedSeason.poster_url || details?.backdrop_url || '', 'w342', tvToken)}
                  alt=""
                  class="episode-flow-still"
                  loading="lazy"
                />
              {/if}
              <div class="episode-flow-body">
                <div class="episode-flow-title">{selectedSeason.name || `Season ${selectedSeason.season_number}`}</div>
                <div class="episode-flow-pills">
                  <span class="status-pill info">Upcoming</span>
                  <span class="status-pill muted">{selectedSeason.air_date ? formatAirDate(selectedSeason.air_date) : 'TBA'}</span>
                </div>
              </div>
            </div>
          {:else}
            {#each selectedSeason.episodes as ep (`s${ep.season_number}e${ep.episode_number}`)}
              {@const epHeading = ep.name && ep.name !== `Episode ${ep.episode_number}` ? `Episode ${ep.episode_number} — ${ep.name}` : `Episode ${ep.episode_number}`}
              {@const epArt = ep.still_url || selectedSeason.poster_url || details?.backdrop_url || candidate.poster_url || ''}
              <div class="episode-flow-item">
                <button
                  type="button"
                  class="episode-flow-row"
                  data-tv-focusable
                  title={ep.overview ? `${epHeading} — ${ep.overview}` : epHeading}
                  onclick={() => drillToEpisode(ep.season_number, ep.episode_number)}
                >
                  {#if epArt}
                    <img
                      src={tmdbImageUrl(epArt, 'w342', tvToken)}
                      alt=""
                      class="episode-flow-still"
                      loading="lazy"
                    />
                  {/if}
                  <div class="episode-flow-body">
                    <div class="episode-flow-title" title={epHeading}>{epHeading}</div>
                    {#if ep.overview}
                      <p class="episode-flow-desc" title={ep.overview}>{ep.overview}</p>
                    {/if}
                    <div class="episode-flow-pills">
                      {#if ep.owned}
                        <span class="status-pill ok">In Library</span>
                      {:else if ep.aired}
                        <span class="status-pill muted">Not in Library</span>
                      {:else if ep.air_date}
                        <span class="status-pill info">Upcoming</span>
                      {:else}
                        <span class="status-pill muted">TBA</span>
                      {/if}
                      <span class="status-pill muted">{formatAirDate(ep.air_date)}</span>
                      {#if ep.owned && ep.height}
                        <span class="status-pill info">{ep.height >= 2000 ? '4K' : `${ep.height}p`}</span>
                      {/if}
                      {#if ep.owned && ep.hdr}<span class="status-pill warn">HDR</span>{/if}
                      {#if ep.owned && ep.audio_channels && ep.audio_channels >= 6}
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
                {#if ep.owned && ep.library_item_id}
                  <button
                    type="button"
                    class="ep-row-trash-btn"
                    aria-label={`Remove ${epHeading}`}
                    title="Delete / Re-download Episode"
                    data-tv-focusable
                    onclick={() => {
                      deleteTarget = {
                        id: ep.library_item_id || '',
                        title: `${showTitle} · S${pad2(ep.season_number)}E${pad2(ep.episode_number)}${ep.name ? ` — ${ep.name}` : ''}`,
                        mediaType: 'tv'
                      };
                    }}
                  >
                    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                      <polyline points="3 6 5 6 21 6" />
                      <path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2" />
                      <line x1="10" y1="11" x2="10" y2="17" />
                      <line x1="14" y1="11" x2="14" y2="17" />
                    </svg>
                  </button>
                {/if}
              </div>
            {/each}
          {/if}
        </div>
      {/if}

      <!-- Cast & Actors -->
      {#if castList.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.5rem;">
          <h3 style="margin:0;font-size:0.98rem;">Cast &amp; Actors</h3>
          <div class="horiz-strip">
            {#each castList.slice(0, 10) as actor (`${actor.id || 0}-${actor.name}`)}
              <button
                type="button"
                class="cast-card"
                data-tv-focusable
                title={actor.character ? `${actor.name} — ${actor.character}` : actor.name}
                onclick={() => onSelectActor?.(actor)}
              >
                {#if actor.profile_url}
                  <img src={tmdbImageUrl(actor.profile_url, 'w185', tvToken)} alt={actor.name} loading="lazy" decoding="async" />
                {:else}
                  <div class="cast-avatar-fallback">{actor.name.slice(0, 2).toUpperCase()}</div>
                {/if}
                <strong style="font-size:0.78rem;line-height:1.2;">{actor.name}</strong>
                {#if actor.character}
                  <span style="font-size:0.7rem;color:#94a3b8;line-height:1.15;">{actor.character}</span>
                {/if}
              </button>
            {/each}
          </div>
        </section>
      {/if}

      <!-- Similar & Recommended -->
      {#if similarList.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.5rem;">
          <h3 style="margin:0;font-size:0.98rem;">Similar &amp; Recommended</h3>
          <div class="horiz-strip">
            {#each similarList as sim (`${sim.media_type}-${sim.tmdb_id}`)}
              <button
                type="button"
                class="similar-card"
                data-tv-focusable
                title={sim.title}
                onclick={() => openSimilarItem(sim)}
              >
                <div class="similar-poster">
                  {#if sim.poster_url}
                    <img src={sim.poster_url} alt={sim.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{sim.title}</div>
                  {/if}
                </div>
              </button>
            {/each}
          </div>
        </section>
      {:else if loading}
        <p style="margin:0;font-size:0.84rem;color:#94a3b8;">Loading…</p>
      {/if}
    </div>
  </div>
</div>

<style>
  .detail-backdrop {
    position: fixed;
    inset: 0;
    z-index: 80;
    box-sizing: border-box;
    background: rgba(2, 6, 23, 0.86);
    backdrop-filter: blur(8px);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 1rem;
    overflow: hidden;
  }

  .detail-sheet {
    width: min(940px, 100%);
    max-width: 100%;
    max-height: 92dvh;
    box-sizing: border-box;
    overflow-y: auto;
    overflow-x: hidden;
    overscroll-behavior: contain;
    -webkit-overflow-scrolling: touch;
    background: #0b1120;
    color: #f8fafc;
    border: 0;
    border-radius: 20px;
    box-shadow: 0 28px 70px rgba(0, 0, 0, 0.72);
  }

  .detail-hero {
    position: relative;
    width: 100%;
    aspect-ratio: 16 / 8;
    max-height: 360px;
    background: linear-gradient(135deg, #1e1b4b, #0f172a);
    overflow: hidden;
  }

  .detail-hero-fade {
    position: absolute;
    inset: auto 0 0 0;
    height: 45%;
    background: linear-gradient(0deg, #0b1120, transparent);
    pointer-events: none;
  }

  .hero-back-btn {
    position: absolute;
    top: 0.7rem;
    left: 0.75rem;
    z-index: 3;
    max-width: calc(100% - 4.2rem);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    padding: 0.36rem 0.78rem;
    border-radius: 999px;
    border: 0;
    background: rgba(15, 23, 42, 0.84);
    color: #f8fafc;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 600;
    cursor: pointer;
    backdrop-filter: blur(6px);
  }

  .hero-back-btn:hover {
    background: rgba(124, 58, 237, 0.92);
  }

  .detail-close-btn {
    position: absolute;
    top: 0.7rem;
    right: 0.7rem;
    z-index: 3;
    width: 34px;
    height: 34px;
    padding: 0;
    border-radius: 999px;
    border: 0;
    background: rgba(15, 23, 42, 0.82);
    color: #f8fafc;
    font: inherit;
    font-size: 0.92rem;
    font-weight: 700;
    display: grid;
    place-items: center;
    cursor: pointer;
    backdrop-filter: blur(6px);
  }

  .detail-close-btn:hover,
  .detail-close-btn:focus-visible {
    background: rgba(124, 58, 237, 0.92);
    outline: none;
  }

  .detail-trailer-media {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    border: 0;
    background: #000;
    object-fit: contain;
    z-index: 2;
  }

  .detail-trailer-btn {
    position: absolute;
    right: 0.85rem;
    bottom: 0.85rem;
    z-index: 2;
    display: inline-flex;
    align-items: center;
    gap: 0.38rem;
    padding: 0.44rem 0.88rem;
    border-radius: 999px;
    border: 0;
    background: rgba(15, 23, 42, 0.86);
    color: #f8fafc;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 600;
    cursor: pointer;
    backdrop-filter: blur(6px);
  }

  .detail-trailer-btn:hover {
    background: rgba(124, 58, 237, 0.92);
  }

  .detail-trailer-close {
    position: absolute;
    top: 0.75rem;
    right: 0.75rem;
    z-index: 3;
    padding: 0.32rem 0.72rem;
    border-radius: 999px;
    border: 0;
    background: rgba(15, 23, 42, 0.86);
    color: #f8fafc;
    font: inherit;
    font-size: 0.76rem;
    font-weight: 600;
    cursor: pointer;
  }

  .detail-content {
    padding: 1.15rem 1.35rem 1.75rem;
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
    min-width: 0;
  }

  .detail-header-row {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 0.75rem;
    flex-wrap: wrap;
  }

  .detail-title {
    margin: 0;
    font-size: 1.55rem;
    line-height: 1.15;
    word-break: break-word;
  }

  .detail-tagline {
    margin: 0.25rem 0 0;
    font-style: italic;
    color: #94a3b8;
    font-size: 0.88rem;
  }

  .detail-actions-right {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 0.5rem;
    margin-left: auto;
    flex-wrap: wrap;
  }

  .icon-action-btn {
    width: 40px;
    height: 40px;
    padding: 0;
    border-radius: 10px;
    border: 0;
    background: rgba(255, 255, 255, 0.1);
    color: #e2e8f0;
    display: grid;
    place-items: center;
    cursor: pointer;
    transition: background 140ms ease, color 140ms ease;
  }

  .icon-action-btn:hover:not(:disabled) {
    background: rgba(124, 58, 237, 0.35);
    color: #fff;
  }

  .icon-action-btn.eye-active {
    background: rgba(124, 58, 237, 0.42);
    color: #e9d5ff;
  }

  .modal-trailer-toggle {
    background: #121622;
    color: #ffffff;
  }

  .modal-trailer-toggle.trailer-running {
    background: var(--accent, #7c3aed);
    color: #ffffff;
  }

  .icon-combo-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 0.35rem;
    min-width: 40px;
    min-height: 38px;
    padding: 0.4rem 0.65rem;
  }

  .icon-pipe {
    opacity: 0.65;
    font-weight: 700;
    line-height: 1;
  }

  .btn-provider-icon {
    width: 18px;
    height: 18px;
    border-radius: 4px;
    object-fit: cover;
    display: block;
  }

  .watchlist-popover {
    display: flex;
    flex-wrap: wrap;
    gap: 0.45rem;
    padding: 0.65rem 0.75rem;
    border-radius: 12px;
    background: rgba(30, 41, 59, 0.82);
    border: 0;
  }

  .detail-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 0.38rem;
    align-items: center;
  }

  .count-red {
    color: #f87171;
    font-weight: 800;
  }

  .count-ok {
    color: #4ade80;
    font-weight: 800;
  }

  .nzb-info-pill {
    display: inline-flex;
    align-items: center;
    gap: 0.32rem;
    padding: 0.18rem 0.58rem;
    border-radius: 999px;
    border: 0;
    background: rgba(255, 255, 255, 0.08);
    color: #cbd5e1;
    font: inherit;
    font-size: 0.75rem;
    font-weight: 600;
    line-height: 1.3;
    cursor: pointer;
  }

  .nzb-info-pill.has-nzb {
    background: rgba(16, 185, 129, 0.18);
    color: #34d399;
  }

  .nzb-info-pill.active {
    outline: 2px solid rgba(16, 185, 129, 0.55);
  }

  .detail-overview {
    margin: 0;
    line-height: 1.55;
    font-size: 0.93rem;
    color: #cbd5e1;
  }

  /* Borderless Season Poster Grid */
  .seasons-tile-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(116px, 1fr));
    gap: 0.7rem;
  }

  .season-poster-tile {
    background: transparent;
    border: 0;
    padding: 0;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 0.32rem;
    transition: transform 120ms ease;
  }

  .season-poster-tile:hover,
  .season-poster-tile:focus-visible {
    transform: translateY(-2px);
    outline: none;
  }

  .season-poster-media {
    position: relative;
    width: 100%;
    aspect-ratio: 2 / 3;
    border-radius: 10px;
    background: #17192f;
    overflow: hidden;
    border: 0;
  }

  .season-poster-tile:hover .season-poster-media,
  .season-poster-tile:focus-visible .season-poster-media {
    outline: 2.5px solid var(--accent, #7c3aed);
    outline-offset: 2px;
  }

  .season-poster-media img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .season-poster-fallback {
    width: 100%;
    height: 100%;
    display: grid;
    place-items: center;
    font-weight: 800;
    font-size: 1.2rem;
    color: #94a3b8;
  }

  .season-count-badge {
    position: absolute;
    right: 0.32rem;
    bottom: 0.32rem;
    background: rgba(2, 6, 23, 0.88);
    border: 0;
    border-radius: 999px;
    padding: 0.1rem 0.45rem;
    font-size: 0.7rem;
    font-weight: 700;
    color: #f8fafc;
    display: inline-flex;
    align-items: center;
    gap: 0.2rem;
    font-variant-numeric: tabular-nums;
  }

  .badge-pipe {
    color: #64748b;
  }

  .season-tile-title {
    font-size: 0.8rem;
    font-weight: 700;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  /* Borderless Horizontal Episode Rows (1..N) */
  .episodes-flow-list {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
  }

  .episode-flow-row {
    width: 100%;
    box-sizing: border-box;
    background: rgba(255, 255, 255, 0.05);
    color: #f8fafc;
    border: 0;
    border-radius: 12px;
    padding: 0.65rem 0.75rem;
    display: flex;
    align-items: flex-start;
    gap: 0.75rem;
    text-align: left;
    font: inherit;
    cursor: pointer;
    transition: background 120ms ease;
  }

  .episode-flow-row:hover,
  .episode-flow-row:focus-visible {
    background: rgba(124, 58, 237, 0.22);
    outline: none;
  }

  .episode-flow-still {
    width: 112px;
    aspect-ratio: 16 / 9;
    border-radius: 8px;
    object-fit: cover;
    flex-shrink: 0;
    background: #0f172a;
  }

  .episode-flow-body {
    min-width: 0;
    flex: 1 1 auto;
    display: flex;
    flex-direction: column;
    gap: 0.28rem;
  }

  .episode-flow-title {
    font-size: 0.9rem;
    font-weight: 700;
    line-height: 1.25;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .episode-flow-desc {
    margin: 0;
    font-size: 0.8rem;
    line-height: 1.38;
    color: #cbd5e1;
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .episode-flow-row:hover .episode-flow-desc {
    display: block;
    line-clamp: unset;
    -webkit-line-clamp: unset;
    overflow: visible;
  }

  .episode-flow-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 0.32rem;
    align-items: center;
    padding-top: 0.1rem;
  }

  .horiz-strip {
    display: flex;
    gap: 0.7rem;
    overflow-x: auto;
    padding-bottom: 0.55rem;
  }

  .cast-card {
    flex: 0 0 90px;
    padding: 0.25rem;
    background: transparent;
    border: 0;
    border-radius: 10px;
    color: inherit;
    font: inherit;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 0.28rem;
    transition: transform 120ms ease;
  }

  .cast-card:hover,
  .cast-card:focus-visible {
    transform: translateY(-2px);
    outline: 2px solid var(--accent, #7c3aed);
    outline-offset: 2px;
  }

  .cast-card img,
  .cast-avatar-fallback {
    width: 64px;
    height: 64px;
    border-radius: 999px;
    object-fit: cover;
    border: 0;
    background: #1e293b;
    display: grid;
    place-items: center;
    font-weight: 700;
    color: #cbd5e1;
  }

  .similar-card {
    flex: 0 0 110px;
    padding: 0;
    background: transparent;
    border: 0;
    border-radius: 10px;
    color: inherit;
    text-align: left;
    cursor: pointer;
    display: flex;
    flex-direction: column;
  }

  .similar-card:focus-visible,
  .similar-card:hover {
    outline: 2px solid var(--accent, #7c3aed);
    outline-offset: 2px;
  }

  .similar-poster {
    width: 108px;
    aspect-ratio: 2 / 3;
    border-radius: 10px;
    overflow: hidden;
    background: #1e1b4b;
  }

  .similar-poster img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .nzb-spinner {
    width: 11px;
    height: 11px;
    border-radius: 999px;
    border: 2px solid rgba(148, 163, 184, 0.35);
    border-top-color: #38bdf8;
    animation: nzbSpin 0.8s linear infinite;
  }

  @keyframes nzbSpin {
    to {
      transform: rotate(360deg);
    }
  }

  @media (max-width: 820px) {
    .detail-backdrop {
      align-items: stretch;
      padding:
        env(safe-area-inset-top, 0px)
        0
        calc(68px + env(safe-area-inset-bottom, 0px))
        0;
    }

    .detail-sheet {
      width: 100%;
      max-height: 100%;
      border-radius: 0;
      box-shadow: none;
    }

    .detail-hero {
      aspect-ratio: 16 / 9;
      max-height: 225px;
    }

    .detail-content {
      padding: 0.85rem 0.9rem 2rem;
      gap: 0.78rem;
    }

    .detail-title {
      font-size: 1.38rem;
    }

    .seasons-tile-grid {
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 0.5rem;
    }

    .episode-flow-still {
      width: 88px;
    }
  }

  .trash-action-btn:hover,
  .trash-action-btn:focus-visible {
    background: #dc2626;
    color: #ffffff;
  }

  .episode-flow-item {
    display: flex;
    align-items: center;
    gap: 0.45rem;
  }

  .episode-flow-item > .episode-flow-row {
    flex: 1;
    min-width: 0;
  }

  .ep-row-trash-btn {
    flex-shrink: 0;
    width: 36px;
    height: 36px;
    border-radius: 9px;
    border: 0;
    background: rgba(15, 23, 42, 0.72);
    color: #cbd5e1;
    display: grid;
    place-items: center;
    cursor: pointer;
    transition: background-color 140ms ease, color 140ms ease;
  }

  .ep-row-trash-btn:hover,
  .ep-row-trash-btn:focus-visible {
    outline: none;
    background: #dc2626;
    color: #ffffff;
  }

  .modal-play-btn {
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

  .modal-watched-opt {
    display: inline-flex;
    align-items: center;
    gap: 0.38rem;
    padding: 0.34rem 0.65rem;
    font-size: 0.8rem;
    font-weight: 600;
  }

  .modal-watched-opt.is-watched {
    background: color-mix(in srgb, var(--vs-color, #7c3aed) 36%, #141927);
    border-color: var(--vs-color, #7c3aed);
  }

  .modal-watched-dot {
    width: 8px;
    height: 8px;
    border-radius: 999px;
    flex-shrink: 0;
  }
</style>
