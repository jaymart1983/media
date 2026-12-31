<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import {
    cachedImg,
    discoverCache,
    formatBytes,
    formatDuration,
    getPlaybackButtonState,
    localStatusMeta,
    mediaStore,
    tmdbImageUrl,
    type CastMember,
    type DiscoverItem,
    type InstalledStreamingApp,
    type PreviewCandidate,
    type StreamingLaunchTarget,
    type TitleDetails,
    type TrailerInfo,
    type TrailerStreamMeta,
    type TVShowGroup,
    type WatchProviderBadge
  } from '$lib/media.svelte';

  let {
    item = null,
    tvToken = '',
    dark = false,
    allowTrailerAutoPlay = undefined,
    fillHeight = false,
    expanded = false,
    paused = false,
    installedApps = [],
    onWatch,
    onMoreInfo,
    onDownload,
    onWatchlist,
    onPickNZB,
    onPlayItem,
    onLaunchStreamingApp,
    onListChanged,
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
    onWatch?: (it: PreviewCandidate, startFromZero?: boolean) => void;
    onMoreInfo?: (it: PreviewCandidate) => void;
    onDownload?: (it: PreviewCandidate) => void;
    onWatchlist?: (it: PreviewCandidate) => void;
    onPickNZB?: (it: PreviewCandidate) => void;
    onPlayItem?: (libraryItemId: string, startFromZero?: boolean) => void;
    onLaunchStreamingApp?: (target: StreamingLaunchTarget) => void;
    onListChanged?: () => void;
    onSelectSimilar?: (next: PreviewCandidate) => void;
    onSelectActor?: (actor: CastMember) => void;
    onDismiss?: () => void;
  } = $props();

  let resolvedTrailerKey = $state('');
  let trailerAvailability = $state('');
  let trailerProviders = $state<WatchProviderBadge[]>([]);
  let nativeStream = $state<TrailerStreamMeta | null>(null);
  let nativeFailed = $state(false);
  let videoReady = $state(false);
  let videoNaturalWidth = $state(0);
  let videoNaturalHeight = $state(0);
  let playingTrailer = $state(false);
  let manualTrailerLoading = $state(false);
  let countdownSec = $state(0);
  let pageHidden = $state(false);
  let activeVideoEl: HTMLVideoElement | null = null;

  // Expanded rich-details state
  let details = $state<TitleDetails | null>(null);
  let loadingDetails = $state(false);
  let actionBusy = $state(false);
  let downloadBusy = $state(false);
  let addedToList = $state(false);
  let nzbAvailableForDownload = $state(false);
  let startedDownload = $state(false);
  let feedback = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);
  let activeSeasonIdx = $state(0);

  // Auto-play trailers: follows explicit override (e.g. TV session quick-toggle) or global dark/TV pref
  const trailerAutoPlayAllowed = $derived(allowTrailerAutoPlay ?? dark);
  const autoplayEnabled = $derived(
    allowTrailerAutoPlay !== undefined ? allowTrailerAutoPlay : (dark && mediaStore.uiPrefs.autoplay_trailers)
  );
  const delaySec = $derived(Math.min(10, Math.max(1, mediaStore.uiPrefs.trailer_delay_sec || 5)));
  const showGroup = $derived<TVShowGroup | undefined>(item?.show_group);

  const activeTrailerKey = $derived(
    details?.trailer_key || resolvedTrailerKey || item?.trailer_key || ''
  );
  const trailerSuppressed = $derived(paused || pageHidden);

  // Emergency fallback embed ONLY on desktop browsers if native stream fails (NEVER on TV dark mode)
  const embedUrl = $derived(
    activeTrailerKey
      ? `https://www.youtube-nocookie.com/embed/${encodeURIComponent(activeTrailerKey)}?autoplay=1&controls=${dark ? 0 : 1}&disablekb=${dark ? 1 : 0}&fs=${dark ? 0 : 1}&cc_load_policy=0&cc_lang_pref=none&iv_load_policy=3&modestbranding=1&rel=0&playsinline=1&loop=1&playlist=${encodeURIComponent(activeTrailerKey)}&vq=medium`
      : ''
  );
  // Mount native <video> during TV countdown (muted pre-buffer) OR when explicitly started in Web UI
  const mountNativeVideo = $derived(
    Boolean(
      !trailerSuppressed &&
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

  const backdropUrl = $derived(
    tmdbImageUrl(details?.backdrop_url || item?.backdrop_url || item?.poster_url || '', 'w780', tvToken)
  );

  // Dynamic natural aspect ratio matching the trailer's real resolution (clamped cleanly so nothing cuts off)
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

  const isOnList = $derived(Boolean(addedToList || details?.in_watchlist));
  const isDownloadingNow = $derived(
    Boolean(
      startedDownload ||
        details?.local_status === 'downloading' ||
        item?.local_status === 'downloading'
    )
  );

  const playableId = $derived(
    item?.watch_progress?.library_item_id ||
      item?.library_item_id ||
      details?.library_item_id ||
      showGroup?.watch_progress?.library_item_id ||
      showGroup?.seasons?.[0]?.episodes?.[0]?.id ||
      ''
  );
  const effectiveProgress = $derived(
    details?.watch_progress ||
      item?.watch_progress ||
      item?.library_item?.watch_progress ||
      showGroup?.watch_progress ||
      null
  );
  const effectiveDurationSec = $derived(
    effectiveProgress?.duration_sec ||
      item?.duration_sec ||
      item?.library_item?.duration_sec ||
      (details?.runtime_minutes ? details.runtime_minutes * 60 : 0)
  );
  const playbackState = $derived(getPlaybackButtonState(effectiveProgress, effectiveDurationSec));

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

  async function fetchTrailerMeta(target: PreviewCandidate): Promise<TrailerInfo | null> {
    if (!target.tmdb_id || target.tmdb_id <= 0) {
      return target.trailer_key
        ? { media_type: target.media_type, tmdb_id: 0, trailer_key: target.trailer_key }
        : null;
    }
    const cacheKey = `${target.media_type}:${target.tmdb_id}`;
    const cached = discoverCache.getTrailer(cacheKey);
    if (cached) return cached;

    try {
      const url = `/api/media/trailer?media_type=${encodeURIComponent(target.media_type)}&tmdb_id=${target.tmdb_id}`;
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

  async function loadRichDetails(target: PreviewCandidate) {
    feedback = null;
    activeSeasonIdx = 0;
    if (!target.tmdb_id || target.tmdb_id <= 0) {
      details = null;
      return;
    }
    const key = `${target.media_type}:${target.tmdb_id}`;
    const cached = discoverCache.getDetails(key);
    if (cached) {
      details = cached.data;
      if (!cached.stale) return;
    }
    loadingDetails = !cached;
    try {
      const fresh = await reqJSON<TitleDetails>(
        `/api/discover/${encodeURIComponent(target.media_type)}/${target.tmdb_id}`
      );
      discoverCache.setDetails(key, fresh);
      details = fresh;
    } catch {
      // keep candidate fallback metadata
    } finally {
      loadingDetails = false;
    }
  }

  async function startExpandedDownload() {
    if (!item || downloadBusy) return;
    const tmdbID = details?.tmdb_id || item.tmdb_id;
    const mediaType = details?.media_type || item.media_type;
    const title = details?.title || item.title;
    if (!tmdbID) return;
    downloadBusy = true;
    feedback = null;
    try {
      await reqJSON('/api/downloads', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: tmdbID,
          media_type: mediaType,
          title,
          year: details?.year || item.year || 0,
          poster_url: details?.poster_url || item.poster_url || '',
          search_now: true
        })
      });
      startedDownload = true;
      if (details) details = { ...details, local_status: 'downloading' };
      feedback = { tone: 'ok', text: `Started download pipeline for ${title}!` };
      if (!tvToken) void mediaStore.refreshActivities();
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Download failed' };
    } finally {
      downloadBusy = false;
    }
  }

  async function addExpandedToList() {
    if (!item || actionBusy) return;
    const tmdbID = details?.tmdb_id || item.tmdb_id;
    const mediaType = details?.media_type || item.media_type;
    const title = details?.title || item.title;
    if (!tmdbID) return;
    const onInstalledApp = matchedStreamingApps.length > 0;
    const primaryApp = matchedStreamingApps[0]?.appLabel || '';
    actionBusy = true;
    feedback = null;
    try {
      const res = await reqJSON<{
        in_list: boolean;
        downloaded: boolean;
        has_nzb: boolean;
        nzb_count: number;
        show_download_button: boolean;
        message?: string;
      }>('/api/list/add', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: tmdbID,
          media_type: mediaType,
          title,
          year: details?.year || item.year || 0,
          release_date: details?.release_date || item.release_date || '',
          poster_url: details?.poster_url || item.poster_url || '',
          backdrop_url: details?.backdrop_url || item.backdrop_url || '',
          on_installed_app: onInstalledApp,
          installed_app_name: primaryApp
        })
      });
      addedToList = true;
      if (details) {
        details = {
          ...details,
          in_watchlist: true,
          local_status: res.downloaded ? 'downloading' : details.local_status
        };
      }
      if (res.downloaded) {
        startedDownload = true;
        nzbAvailableForDownload = false;
      } else if (res.show_download_button) {
        nzbAvailableForDownload = true;
      }
      feedback = {
        tone: 'ok',
        text: res.message || `Added ${title} to your List!`
      };
      onListChanged?.();
      if (!tvToken && res.downloaded) void mediaStore.refreshActivities();
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Unable to add to List' };
    } finally {
      actionBusy = false;
    }
  }

  async function checkNZBForListedStreamingItem(target: PreviewCandidate, currentKey: string) {
    if (!target.tmdb_id || target.tmdb_id <= 0) return;
    try {
      const qs = new URLSearchParams({
        media_type: target.media_type,
        tmdb_id: String(target.tmdb_id),
        title: details?.title || target.title || '',
        year: String(details?.year || target.year || 0)
      });
      const res = await reqJSON<{ has_nzb: boolean; nzb_count: number }>(`/api/media/nzb-check?${qs.toString()}`);
      if (lastItemKey === currentKey && res.has_nzb) {
        nzbAvailableForDownload = true;
      }
    } catch {
      // ignore transient check failures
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

  /** Guarantees Chromium/Android WebView releases native AudioTrack/MediaCodec immediately on unmount. */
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
    if (!vid || trailerSuppressed || !playingTrailer) return;
    if (!trailerAutoPlayAllowed) {
      stopManualTrailer();
      return;
    }
    vid.currentTime = 0;
    const p = vid.play();
    if (p && typeof p.catch === 'function') {
      p.catch(() => {
        vid.load();
        void vid.play().catch(() => {});
      });
    }
  }

  async function startManualTrailer() {
    const tKey = activeTrailerKey;
    const expectedItemKey = lastItemKey;
    if (!tKey || !expectedItemKey || trailerSuppressed) return;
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
    manualTrailerLoading = false;
    playingTrailer = false;
    videoReady = false;
    forceStopVideo(activeVideoEl);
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
      // Pre-buffered muted behind cover art during countdown — pause cleanly so GPU/CPU stays idle until 0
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

  // Sync play/pause/mute cleanly whenever countdown ends or paused/hidden toggles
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

  // Kill trailer audio instantly when Android launches PlayerActivity over MainActivity or tab hides
  $effect(() => {
    if (typeof document === 'undefined') return;
    const onVis = () => {
      pageHidden = document.hidden;
      if (document.hidden) forceStopVideo(activeVideoEl);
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

  // Track item identity ONLY (never restarts when expanding/collapsing the same item!)
  let lastItemKey = '';
  let countdownInterval: number | null = null;

  function clearCountdown() {
    if (countdownInterval !== null) {
      window.clearInterval(countdownInterval);
      countdownInterval = null;
    }
  }

  function startCountdownAndPrebuffer(tKey: string, expectedItemKey: string) {
    if (!tKey || !autoplayEnabled) return;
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
    manualTrailerLoading = false;
    videoReady = false;
    countdownSec = 0;
    resolvedTrailerKey = current?.trailer_key || '';
    trailerAvailability = '';
    trailerProviders = [];
    nativeStream = null;
    nativeFailed = false;
    videoNaturalWidth = 0;
    videoNaturalHeight = 0;
    details = null;
    feedback = null;
    addedToList = false;
    nzbAvailableForDownload = false;
    startedDownload = false;
    activeSeasonIdx = 0;

    if (!current) return;

    // If item already carries trailer_key, kick off countdown & muted pre-buffer immediately
    if (current.trailer_key) {
      startCountdownAndPrebuffer(current.trailer_key, key);
    }

    // Fetch cached trailer + streaming service / Cinema Only availability metadata
    void fetchTrailerMeta(current).then((info) => {
      if (lastItemKey !== key || !info) return;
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

  // If rich details arrives with a trailer_key when initial lookup hadn't started one yet, start cleanly
  $effect(() => {
    const dKey = details?.trailer_key || '';
    if (dKey && lastItemKey && !playingTrailer && countdownInterval === null && autoplayEnabled) {
      resolvedTrailerKey = dKey;
      startCountdownAndPrebuffer(dKey, lastItemKey);
    }
  });

  // Load rich TMDB details whenever expanded
  $effect(() => {
    const current = item;
    if (expanded && current) {
      void loadRichDetails(current);
    }
  });

  // If an item is already on the user's List AND available on an installed streaming app, check NZB availability
  // so the optional "Download" button appears cleanly in the details pane.
  let lastNzbCheckKey = '';
  $effect(() => {
    const current = item;
    if (
      expanded &&
      current &&
      !playableId &&
      !isDownloadingNow &&
      isOnList &&
      matchedStreamingApps.length > 0 &&
      !nzbAvailableForDownload
    ) {
      const ck = `${current.key}:${matchedStreamingApps[0].packageName}`;
      if (ck !== lastNzbCheckKey) {
        lastNzbCheckKey = ck;
        void checkNZBForListedStreamingItem(current, current.key);
      }
    }
  });

  // Kill countdown & trailer instantly if TV user toggles session Auto-Play OFF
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

  // Cleanup timer if component unmounts
  $effect(() => {
    return () => {
      clearCountdown();
      forceStopVideo(activeVideoEl);
    };
  });
</script>

<aside
  class="preview-pane"
  class:preview-dark={dark}
  class:preview-fill={fillHeight}
  class:preview-expanded={expanded}
  aria-label={expanded && item ? `${item.title} details` : 'Selected title preview'}
>
  {#if !item}
    <div class="preview-empty">
      <p style="margin:0;opacity:0.75;font-size:0.9rem;">
        {#if dark}
          Focus any movie or TV show to preview artwork, synopsis, streaming availability, and trailers.
        {:else}
          Select a movie or show to see details, trailers &amp; NZB availability.
        {/if}
      </p>
    </div>
  {:else}
    {@const st = (details?.local_status || item.local_status)
      ? localStatusMeta(details?.local_status || item.local_status || '')
      : null}
    <div class="pane-scroll" data-tv-expanded-scroll>
      <!-- Single unified grid stage: hero <video> NEVER unmounts when expanding 1/3 -> full-width! -->
      <div class="pane-stage">
        <!-- HERO / TRAILER (Compact: top full width | Expanded: Right 2/3 & Upper 2/3 quadrant) -->
        <div class="pane-hero" style="aspect-ratio:{heroAspectRatio};">
          {#if backdropUrl}
            <img
              use:cachedImg={backdropUrl}
              alt={item.title}
              class="preview-backdrop"
              decoding="async"
            />
          {:else}
            <div class="preview-fallback">{item.title}</div>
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
              title="{item.title} Trailer"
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
              ▶ Watch Trailer
            </button>
          {:else if !trailerAutoPlayAllowed && playingTrailer}
            <button
              type="button"
              class="stop-trailer-btn"
              class:stop-trailer-left={Boolean(!dark && onDismiss)}
              onclick={stopManualTrailer}
              aria-label="Close trailer"
            >
              {manualTrailerLoading ? 'Loading…' : '✕ Close Trailer'}
            </button>
          {/if}

          {#if !dark && onDismiss}
            <button
              type="button"
              class="preview-dismiss-btn"
              onclick={onDismiss}
              aria-label="Close preview"
              title="Close preview (Esc)"
            >
              ✕
            </button>
          {/if}
        </div>

        <!-- TITLE, INFO PILLS, STREAMING AVAILABILITY & ACTIONS (Compact: middle | Expanded: Left 1/3 & Upper 2/3 quadrant) -->
        <div class="pane-meta">
          <div>
            <h2 class="pane-title">{details?.title || item.title}</h2>
            {#if expanded && details?.tagline}
              <p class="expanded-tagline">{details.tagline}</p>
            {/if}
          </div>

          <div class="preview-badges">
            {#if st}<span class="status-pill {st.tone}">{st.label}</span>{/if}
            {#if details?.year || item.year}<span class="status-pill muted">{details?.year || item.year}</span>{/if}
            {#if (details?.vote_average || item.vote_average || 0) > 0}
              <span class="status-pill warn">★ {(details?.vote_average || item.vote_average || 0).toFixed(1)}</span>
            {/if}
            {#if details?.runtime_minutes}<span class="status-pill muted">{details.runtime_minutes} min</span>{/if}
            {#if item.height}<span class="status-pill info">{item.height >= 2000 ? '4K UHD' : `${item.height}p`}</span>{/if}
            {#if item.hdr}<span class="status-pill warn">HDR</span>{/if}
            {#if item.audio_channels && item.audio_channels >= 6}
              <span class="status-pill ok">{expanded ? '5.1 Surround' : '5.1'}</span>
            {:else if !expanded && item.video_codec}
              <span class="status-pill muted">{item.video_codec.toUpperCase()}</span>
            {/if}
            {#if item.duration_sec && item.duration_sec > 0 && !details?.runtime_minutes}
              <span class="status-pill muted">{formatDuration(item.duration_sec)}</span>
            {/if}
            {#if item.season_count}
              <span class="status-pill info">{item.season_count}S · {item.episode_count || 0}E</span>
            {/if}
            {#if expanded && directorName}
              <span class="status-pill muted">{item.media_type === 'tv' ? 'Creator' : 'Director'}: {directorName}</span>
            {/if}

            <!-- Streaming Service or Cinema Only / Release Availability Pill -->
            {#if flatStreamingProviders.length > 0}
              {#each flatStreamingProviders.slice(0, expanded ? 4 : 2) as svc (svc)}
                <span class="status-pill stream-pill">{svc}</span>
              {/each}
            {:else if availabilityLabel}
              <span class="status-pill cinema-pill">{availabilityLabel}</span>
            {/if}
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
              {#if playableId && (onPlayItem || onWatch)}
                <button
                  type="button"
                  class="exp-btn exp-btn-primary"
                  data-tv-focusable
                  data-tv-expanded-primary
                  data-tv-expanded-top-action
                  onclick={() => {
                    if (onPlayItem) onPlayItem(playableId, playbackState.startFromZero);
                    else if (onWatch && item) onWatch(item, playbackState.startFromZero);
                  }}
                >
                  {playbackState.label}
                </button>
              {:else}
                <!-- Streaming App Watch Buttons (with real app icon & deep-link right to the title!) -->
                {#each matchedStreamingApps.slice(0, 2) as app, idx (app.packageName)}
                  <button
                    type="button"
                    class="exp-btn exp-btn-stream"
                    class:exp-btn-primary={idx === 0}
                    data-tv-focusable
                    data-tv-expanded-primary={idx === 0 ? '' : undefined}
                    data-tv-expanded-top-action
                    onclick={() => {
                      if (!item) return;
                      onLaunchStreamingApp?.({
                        packageName: app.packageName,
                        appLabel: app.appLabel,
                        providerName: app.providerName,
                        androidTVUrl: app.androidTVUrl,
                        webUrl: app.webUrl,
                        title: details?.title || item.title
                      });
                    }}
                  >
                    {#if app.iconUrl}
                      <img
                        src={app.iconUrl}
                        alt={app.appLabel}
                        class="exp-app-icon"
                        class:exp-app-banner={app.isBanner}
                        decoding="async"
                      />
                    {/if}
                    <span>{app.isBanner ? 'Watch' : `Watch · ${app.appLabel}`}</span>
                  </button>
                {/each}

                <!-- Combined Add to List button (replaces separate Download + Watchlist) -->
                {#if item.tmdb_id > 0}
                  <button
                    type="button"
                    class="exp-btn"
                    class:exp-btn-primary={matchedStreamingApps.length === 0 && !isOnList && !isDownloadingNow}
                    class:exp-btn-listed={isOnList || isDownloadingNow}
                    disabled={actionBusy}
                    data-tv-focusable
                    data-tv-expanded-primary={matchedStreamingApps.length === 0 ? '' : undefined}
                    data-tv-expanded-top-action
                    onclick={() => void addExpandedToList()}
                  >
                    {#if actionBusy}
                      Checking…
                    {:else if isDownloadingNow}
                      ⬇ Downloading…
                    {:else if isOnList}
                      ✓ On List
                    {:else}
                      + Add to List
                    {/if}
                  </button>
                {/if}

                <!-- Optional Download Anyway button: shown ONLY when on an installed app, added to List, AND an NZB is available -->
                {#if matchedStreamingApps.length > 0 && isOnList && nzbAvailableForDownload && !isDownloadingNow && item.tmdb_id > 0}
                  <button
                    type="button"
                    class="exp-btn"
                    disabled={downloadBusy}
                    data-tv-focusable
                    data-tv-expanded-top-action
                    onclick={() => void startExpandedDownload()}
                  >
                    {downloadBusy ? 'Starting…' : '⬇ Download'}
                  </button>
                {/if}
              {/if}
            </div>
          {:else if !fillHeight}
            <div class="preview-actions">
              {#if (item.library_item_id || item.show_group) && onWatch}
                <button
                  type="button"
                  class="mwap-btn mwap-btn-primary"
                  onclick={() => onWatch(item, playbackState.startFromZero)}
                >
                  {playbackState.label}
                </button>
              {:else if onDownload && item.local_status !== 'in_library'}
                <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => onDownload(item)}>
                  ⬇ Download
                </button>
              {/if}

              {#if onWatchlist && !item.library_item_id && !item.show_group}
                <button type="button" class="mwap-btn" onclick={() => onWatchlist(item)}>
                  + Watchlist
                </button>
              {/if}

              {#if onPickNZB && !dark && !tvToken && item.tmdb_id > 0}
                {@const cachedNzbs = discoverCache.getNZBReleases(`${item.media_type}:${item.tmdb_id}`)}
                {@const cachedCount = cachedNzbs ? cachedNzbs.filter((r) => !r.rejected && !r.is_blocklisted).length : null}
                <button
                  type="button"
                  class="mwap-btn"
                  style={cachedCount && cachedCount > 0 ? 'border-color:#10b981;color:#10b981;' : ''}
                  onclick={() => onPickNZB(item)}
                  title="View & pick available Usenet NZB releases"
                >
                  {cachedCount !== null ? (cachedCount > 0 ? `NZB · ${cachedCount}` : 'No NZBs') : 'NZB Releases'}
                </button>
              {/if}

              {#if onMoreInfo}
                <button type="button" class="mwap-btn" onclick={() => onMoreInfo(item)}>
                  More Info
                </button>
              {/if}
            </div>
          {/if}
        </div>

        <!-- DESCRIPTION (Compact: clamped preview | Expanded: Lower 1/3 full-width, focusable D-pad stop between Actions and Cast) -->
        {#if details?.overview || item.overview}
          <div class="pane-desc" data-tv-expanded-desc-group={expanded ? '' : undefined}>
            {#if expanded}
              <button
                type="button"
                class="pane-desc-btn"
                data-tv-focusable
                data-tv-expanded-desc
                aria-label="Description"
                onclick={() => {}}
              >
                <p class="pane-overview">{details?.overview || item.overview}</p>
              </button>
            {:else}
              <p class="pane-overview">{details?.overview || item.overview}</p>
            {/if}
          </div>
        {/if}
      </div>

      <!-- BELOW THE FOLD IN EXPANDED MODE (Arrow down to explore Seasons, Cast/Actors, Related & Extras) -->
      {#if expanded}
        <div class="expanded-below">
          {#if showGroup && showGroup.seasons.length > 0}
            <section class="expanded-section">
              <h3>Seasons &amp; Episodes</h3>
              <div class="preview-badges">
                {#each showGroup.seasons as sea, idx (sea.season_number)}
                  <button
                    type="button"
                    class="exp-chip"
                    class:active={activeSeasonIdx === idx}
                    data-tv-focusable
                    onclick={() => (activeSeasonIdx = idx)}
                  >
                    Season {sea.season_number} ({sea.episodes.length})
                  </button>
                {/each}
              </div>
              {#if showGroup.seasons[activeSeasonIdx]}
                <div class="expanded-episodes">
                  {#each showGroup.seasons[activeSeasonIdx].episodes as ep (ep.id)}
                    {@const epPlay = getPlaybackButtonState(ep.watch_progress, ep.duration_sec)}
                    <button
                      type="button"
                      class="exp-ep-row"
                      data-tv-focusable
                      onclick={() => onPlayItem?.(ep.id, epPlay.startFromZero)}
                    >
                      <div>
                        <strong>
                          S{String(ep.season_number || 1).padStart(2, '0')}E{String(ep.episode_number || 1).padStart(2, '0')}
                          {ep.episode_title ? ` — ${ep.episode_title}` : ''}
                        </strong>
                        <div style="font-size:0.74rem;color:#94a3b8;">
                          {ep.height && ep.height >= 2000 ? '4K' : ep.height ? `${ep.height}p` : 'HD'}
                          {ep.hdr ? ' · HDR' : ''}
                          {ep.audio_channels && ep.audio_channels >= 6 ? ' · 5.1' : ''}
                          · {formatDuration(ep.duration_sec)} · {formatBytes(ep.size_bytes)}
                        </div>
                      </div>
                      <span style="color:#a78bfa;font-weight:700;white-space:nowrap;">{epPlay.label}</span>
                    </button>
                  {/each}
                </div>
              {/if}
            </section>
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
                    onclick={() => onSelectActor?.(actor)}
                  >
                    {#if actor.profile_url}
                      <img use:cachedImg={tmdbImageUrl(actor.profile_url, 'w185', tvToken)} alt={actor.name} decoding="async" />
                    {:else}
                      <div class="exp-cast-fallback">{actor.name.slice(0, 2).toUpperCase()}</div>
                    {/if}
                    <strong style="font-size:0.76rem;line-height:1.18;">{actor.name}</strong>
                    {#if actor.character}
                      <span style="font-size:0.68rem;color:#94a3b8;line-height:1.12;">{actor.character}</span>
                    {/if}
                  </button>
                {/each}
              </div>
            </section>
          {/if}

          {#if similarList.length > 0}
            <section class="expanded-section">
              <h3>Similar &amp; Recommended</h3>
              <div class="exp-horiz-strip" data-tv-horiz-strip>
                {#each similarList as sim (`${sim.media_type}-${sim.tmdb_id}`)}
                  <button
                    type="button"
                    class="exp-similar-card"
                    data-tv-focusable
                    data-tv-horiz-item
                    onclick={() => handleSelectSimilarCard(sim)}
                  >
                    <div class="exp-similar-poster">
                      {#if sim.poster_url}
                        <img use:cachedImg={tmdbImageUrl(sim.poster_url, 'w185', tvToken)} alt={sim.title} decoding="async" />
                      {:else}
                        <div class="preview-fallback" style="font-size:0.78rem;">{sim.title}</div>
                      {/if}
                    </div>
                    <span class="exp-similar-title">{sim.title}</span>
                  </button>
                {/each}
              </div>
            </section>
          {:else if loadingDetails}
            <p style="margin:0;font-size:0.82rem;color:#94a3b8;">Loading cast &amp; similar titles…</p>
          {/if}

          {#if watchProviders.length > 0}
            <section class="expanded-section">
              <h3>Where to Watch &amp; Extras</h3>
              <div class="preview-badges">
                {#each watchProviders.slice(0, 8) as wp (`${wp.category}-${wp.id}`)}
                  <span class="status-pill muted">{wp.name} · {wp.category}</span>
                {/each}
              </div>
            </section>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</aside>

<style>
  .preview-pane {
    border: 2px solid var(--tv-card-border, var(--border));
    border-radius: 12px;
    background: var(--tv-surface, var(--surface));
    overflow: hidden;
    display: flex;
    flex-direction: column;
    contain: layout paint;
  }

  .preview-dark {
    background: var(--tv-surface, #0b1120);
    border-color: var(--tv-card-border, #1e293b);
    color: #f8fafc;
  }

  .preview-fill {
    height: 100%;
    min-height: 0;
  }

  .preview-expanded {
    border-color: var(--tv-accent, #7c3aed);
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

  /* Compact 1/3 layout: stacked Hero -> Meta -> Desc */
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

  /* Expanded full-width layout: Left 1/3 Upper 2/3 = Title/Pills, Right 2/3 Upper 2/3 = Large Trailer, Lower 1/3 = Description */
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
    border: 1px solid var(--tv-card-border, #1e293b);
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
    padding-top: 0.55rem;
    border-top: 1px solid var(--tv-card-border, #1e293b);
  }

  .preview-backdrop {
    width: 100%;
    height: 100%;
    object-fit: cover;
    border: 0;
    display: block;
  }

  /* Video stays invisible (opacity: 0) over cover art while pre-buffering so WebView NEVER shows a stretched play icon */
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
    padding: 0.38rem 0.75rem;
    border-radius: 999px;
    border: 1px solid rgba(255, 255, 255, 0.28);
    background: rgba(15, 23, 42, 0.86);
    color: #f8fafc;
    font: inherit;
    font-size: 0.78rem;
    font-weight: 600;
    cursor: pointer;
    backdrop-filter: blur(6px);
    transition: background 140ms ease, border-color 140ms ease, transform 140ms ease;
  }

  .watch-trailer-btn:hover,
  .watch-trailer-btn:focus-visible {
    background: rgba(124, 58, 237, 0.92);
    border-color: rgba(196, 181, 253, 0.7);
    transform: translateY(-1px);
    outline: none;
  }

  .stop-trailer-btn {
    position: absolute;
    top: 0.5rem;
    right: 0.5rem;
    z-index: 3;
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
    padding: 0.28rem 0.62rem;
    border-radius: 999px;
    border: 1px solid rgba(255, 255, 255, 0.25);
    background: rgba(15, 23, 42, 0.85);
    color: #f8fafc;
    font: inherit;
    font-size: 0.74rem;
    font-weight: 600;
    cursor: pointer;
    backdrop-filter: blur(6px);
  }

  .stop-trailer-btn:hover,
  .stop-trailer-btn:focus-visible {
    background: rgba(220, 38, 38, 0.88);
    border-color: rgba(252, 165, 165, 0.7);
    outline: none;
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
    border: 1px solid rgba(255, 255, 255, 0.24);
    background: rgba(15, 23, 42, 0.74);
    color: #f8fafc;
    font: inherit;
    font-size: 0.8rem;
    font-weight: 600;
    line-height: 1;
    display: grid;
    place-items: center;
    cursor: pointer;
    backdrop-filter: blur(6px);
    transition: background 140ms ease, border-color 140ms ease;
  }

  .preview-dismiss-btn:hover,
  .preview-dismiss-btn:focus-visible {
    background: rgba(15, 23, 42, 0.94);
    border-color: rgba(255, 255, 255, 0.55);
    outline: none;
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

  /* Minimal numeric countdown badge (number only) */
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
    background: #050812;
    color: #f8fafc;
    border: 1px solid #475569;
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

  .preview-expanded .pane-title {
    font-size: 1.45rem;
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
    padding: 0.45rem 0.7rem;
    border-radius: 8px;
    border: 1px solid var(--tv-accent, #7c3aed);
    background: #0f172a;
    font-size: 0.8rem;
  }

  .exp-btn {
    background: var(--tv-card, #1e293b);
    color: #f8fafc;
    border: 2px solid var(--tv-card-border, #334155);
    border-radius: 8px;
    padding: 0.46rem 0.9rem;
    font: inherit;
    font-size: 0.86rem;
    font-weight: 600;
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    gap: 0.45rem;
  }

  .exp-btn-primary {
    background: var(--tv-accent, #7c3aed);
    border-color: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .exp-btn-listed {
    border-color: #22c55e;
    color: #bbf7d0;
  }

  .exp-btn-stream {
    padding: 0.36rem 0.85rem 0.36rem 0.5rem;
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

  .pane-desc-btn {
    width: 100%;
    text-align: left;
    background: transparent;
    color: inherit;
    font: inherit;
    border: 2px solid transparent;
    border-radius: 8px;
    padding: 0.4rem 0.55rem;
    margin: -0.25rem -0.55rem 0;
    cursor: default;
    display: block;
  }

  .pane-desc-btn:focus-visible,
  .pane-desc-btn:focus {
    outline: none;
    border-color: var(--tv-focus, #38bdf8);
    background: var(--tv-card-focus-bg, #131c31);
  }

  .exp-chip {
    background: var(--tv-card, #1e293b);
    color: #e2e8f0;
    border: 2px solid var(--tv-card-border, #334155);
    border-radius: 999px;
    padding: 0.26rem 0.72rem;
    font: inherit;
    font-size: 0.78rem;
    font-weight: 600;
    cursor: pointer;
  }

  .exp-chip.active {
    background: var(--tv-accent, #7c3aed);
    border-color: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .exp-btn:focus-visible,
  .exp-chip:focus-visible,
  .exp-ep-row:focus-visible,
  .exp-cast-card:focus-visible,
  .exp-similar-card:focus-visible {
    outline: none;
    border-color: var(--tv-focus, #38bdf8);
    background: var(--tv-card-focus-bg, #1e293b);
  }

  .expanded-section {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .expanded-section h3 {
    margin: 0;
    font-size: 0.92rem;
    color: #e2e8f0;
  }

  .expanded-episodes {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
    gap: 0.45rem;
  }

  .exp-ep-row {
    width: 100%;
    background: var(--tv-card, #111827);
    color: #f8fafc;
    border: 2px solid var(--tv-card-border, #1e293b);
    border-radius: 8px;
    padding: 0.5rem 0.75rem;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 0.65rem;
    text-align: left;
    font: inherit;
    font-size: 0.82rem;
    cursor: pointer;
  }

  .exp-horiz-strip {
    display: flex;
    gap: 0.6rem;
    overflow-x: auto;
    padding: 0.2rem 0.2rem 0.35rem;
    scrollbar-width: thin;
    scrollbar-color: rgba(148, 163, 184, 0.35) transparent;
  }

  .exp-cast-card {
    flex: 0 0 88px;
    padding: 0.28rem 0.25rem;
    background: transparent;
    border: 2px solid transparent;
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
    border: 1px solid #334155;
    background: #1e293b;
    display: grid;
    place-items: center;
    font-weight: 700;
    font-size: 0.82rem;
    color: #cbd5e1;
  }

  .exp-similar-card {
    flex: 0 0 108px;
    padding: 0.15rem;
    background: transparent;
    border: 2px solid transparent;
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
    border-radius: 6px;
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

  .exp-similar-title {
    font-size: 0.74rem;
    font-weight: 600;
    line-height: 1.18;
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
</style>
