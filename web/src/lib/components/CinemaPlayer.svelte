<script lang="ts">
  import Hls from 'hls.js';
  import { apiFetch } from '@mwap/ui';
  import {
    formatBytes,
    tmdbImageUrl,
    type MediaMarkers,
    type StreamInfo,
    type UpNextRecommendation,
    type WatchProgress
  } from '$lib/media.svelte';

  type QualityTierId = 'original' | '1080p_high' | '1080p' | '720p' | '480p';

  interface QualityOption {
    id: QualityTierId;
    label: string;
  }

  const QUALITY_OPTIONS: QualityOption[] = [
    { id: 'original', label: 'Original (Direct Play)' },
    { id: '1080p_high', label: '1080p High · 12 Mbps' },
    { id: '1080p', label: '1080p · 8 Mbps' },
    { id: '720p', label: '720p · 4 Mbps' },
    { id: '480p', label: '480p · 1.5 Mbps' }
  ];

  const SPEED_OPTIONS = [0.5, 0.75, 1, 1.25, 1.5, 2];

  interface MediaTVBridge {
    play?: (
      streamUrl: string,
      title: string,
      resumeSec: number,
      headersJson: string,
      subtitlesJson: string,
      itemId?: string,
      tvToken?: string
    ) => void;
    playWithCover?: (
      streamUrl: string,
      title: string,
      resumeSec: number,
      headersJson: string,
      subtitlesJson: string,
      itemId?: string,
      tvToken?: string,
      coverUrl?: string
    ) => void;
    playWithViewer?: (
      streamUrl: string,
      title: string,
      resumeSec: number,
      headersJson: string,
      subtitlesJson: string,
      itemId?: string,
      tvToken?: string,
      coverUrl?: string,
      viewerId?: string
    ) => void;
    playWithMeta?: (
      streamUrl: string,
      title: string,
      resumeSec: number,
      headersJson: string,
      subtitlesJson: string,
      itemId?: string,
      tvToken?: string,
      coverUrl?: string,
      viewerId?: string,
      metaJson?: string
    ) => void;
    checkForUpdate?: () => void;
  }

  interface CastSession {
    loadMedia: (req: unknown) => Promise<void>;
  }

  interface CastContext {
    setOptions: (opts: Record<string, unknown>) => void;
    getCurrentSession: () => CastSession | null;
    requestSession: () => Promise<void>;
  }

  interface WebkitVideoElement extends HTMLVideoElement {
    webkitShowPlaybackTargetPicker?: () => void;
  }

  let {
    itemId,
    tvToken = '',
    viewerId = '',
    resumeSecOverride = null,
    startFromZero = false,
    coverUrl = '',
    titleHint = '',
    onClose,
    onPlayNext,
    onProgressSaved
  }: {
    itemId: string;
    tvToken?: string;
    viewerId?: string;
    resumeSecOverride?: number | null;
    startFromZero?: boolean;
    coverUrl?: string;
    titleHint?: string;
    onClose: () => void;
    onPlayNext?: (nextId: string) => void;
    onProgressSaved?: (wp: WatchProgress) => void;
  } = $props();

  let containerEl = $state<HTMLDivElement | null>(null);
  let videoEl = $state<WebkitVideoElement | null>(null);
  let trackEl = $state<HTMLDivElement | null>(null);
  let info = $state<StreamInfo | null>(null);
  let loading = $state(true);
  let errorMsg = $state('');

  // Playback mode & options
  let selectedQuality = $state<QualityTierId>('original');
  let selectedAudio = $state(0);
  let selectedSub = $state(-1);
  let playbackRate = $state(1);

  // Playback runtime state
  let playing = $state(false);
  let videoHasFrame = $state(false);
  let currentTime = $state(0);
  let duration = $state(0);
  let muted = $state(false);
  let airPlaySupported = $state(false);
  let castReady = $state(false);
  let castStatus = $state('');
  let nativeHandedOff = $state(false);
  let isNativeTVApp = $state(false);

  // Minimal zero-center-clutter HUD state
  // hudVisible controls Top Edge Bar + Bottom Edge Bar (stays visible indefinitely while paused; hidden on resume or ArrowUp)
  let hudVisible = $state(false);
  // bottomBarTempVisible flashes ONLY the slim bottom bar briefly on +/-5s seek taps during playback
  let bottomBarTempVisible = $state(false);
  let bottomBarHideTimer: number | null = null;
  let optionsOpen = $state(false);
  let optionsRowIdx = $state(0);
  let optionsColIdx = $state(0);

  // Hold-to-scrub progressive acceleration state
  let scrubDir = $state<0 | -1 | 1>(0);
  let scrubHolding = $state(false);
  let scrubTargetSec = $state(0);
  let scrubStepSec = $state(5);
  let scrubDownAt = 0;
  let scrubHoldStartTimer: number | null = null;
  let scrubIntervalTimer: number | null = null;
  let pointerScrubbing = $state(false);

  // Intro / Credits / Post-Credit Scene & Smart Up-Next state (0021)
  let showNextOverlay = $state(false);
  let upNext = $state<UpNextRecommendation | null>(null);
  let markers = $state<MediaMarkers | null>(null);
  let upNextTriggerSec = $state(0);
  let upNextCountdown = $state(15);
  let upNextDismissed = $state(false);
  let upNextTimer: number | null = null;

  const showTopBar = $derived(Boolean(!loading && !nativeHandedOff && info && videoHasFrame && hudVisible));
  const showBottomBar = $derived(
    Boolean(
      !loading &&
        !nativeHandedOff &&
        info &&
        videoHasFrame &&
        (hudVisible || bottomBarTempVisible || scrubHolding || pointerScrubbing || optionsOpen)
    )
  );

  const displayTime = $derived(scrubHolding || pointerScrubbing ? scrubTargetSec : currentTime);
  const safeDuration = $derived(Number.isFinite(duration) && duration > 0 ? duration : info?.item?.duration_sec || 0);
  const remainingTime = $derived(Math.max(0, safeDuration - displayTime));
  const progressPct = $derived(
    safeDuration > 0 ? Math.max(0, Math.min(100, (displayTime / safeDuration) * 100)) : 0
  );

  const miniPosterUrl = $derived(
    tmdbImageUrl(info?.item?.poster_url || info?.item?.backdrop_url || coverUrl || '', 'w185', tvToken)
  );

  const splashCoverUrl = $derived(
    tmdbImageUrl(info?.item?.backdrop_url || info?.item?.poster_url || coverUrl || '', 'w780', tvToken)
  );

  const showSkipIntro = $derived(
    Boolean(
      !optionsOpen &&
        !showNextOverlay &&
        markers &&
        markers.intro_end_sec > markers.intro_start_sec &&
        currentTime >= markers.intro_start_sec &&
        currentTime < markers.intro_end_sec - 1
    )
  );

  const nextPostCreditScene = $derived.by(() => {
    if (!markers?.has_post_credits || !markers.post_credit_scenes?.length) return null;
    for (const sc of markers.post_credit_scenes) {
      if (sc.start_sec > currentTime + 2) return sc;
    }
    return null;
  });

  const showPostCreditBanner = $derived(
    Boolean(
      !optionsOpen &&
        markers?.has_post_credits &&
        markers.credits_start_sec > 0 &&
        currentTime >= markers.credits_start_sec &&
        !showNextOverlay &&
        (nextPostCreditScene !== null ||
          (markers.post_credit_scenes?.length || 0) === 0 ||
          currentTime < Math.max(...(markers.post_credit_scenes || []).map((s) => s.end_sec), 0))
    )
  );

  // Unified Post-Watch Prompts: Keep/Delete file (last 10% only) -> Monitor remaining/future episodes
  let postWatchStep = $state<'none' | 'keep' | 'monitor'>('none');
  let postWatchBusy = $state(false);
  let lastWatchSample = $state<{ position_sec: number; duration_sec: number; completed: boolean } | null>(null);
  let seriesAlreadyMonitored = $state(false);
  let seriesHasIncomplete = $state(false);
  let seriesSeasonNums = $state<number[]>([]);

  function reachedLastTenPercent(posSec: number, durSec: number, completed = false): boolean {
    if (completed) return true;
    if (!Number.isFinite(durSec) || durSec <= 0 || !Number.isFinite(posSec) || posSec < 0) return false;
    return posSec >= durSec * 0.9;
  }

  const isFirstEpisode = $derived(
    Boolean(
      info?.item?.media_type === 'tv' &&
        (info.item.season_number || 1) === 1 &&
        (info.item.episode_number || 0) === 1
    )
  );

  const shouldAskMonitorAfterKeep = $derived(
    Boolean(
      info?.item?.media_type === 'tv' &&
        (info.item.tmdb_id || 0) > 0 &&
        !seriesAlreadyMonitored &&
        (isFirstEpisode || seriesHasIncomplete)
    )
  );

  let hlsInstance: Hls | null = null;
  let lastSavedSec = 0;

  function authHeaders(): Record<string, string> {
    const h: Record<string, string> = {};
    if (tvToken) {
      h['Authorization'] = `Bearer ${tvToken}`;
    }
    return h;
  }

  async function fetchJSON<T>(url: string, init?: globalThis.RequestInit): Promise<T> {
    if (!tvToken) {
      return apiFetch<T>(url, init);
    }
    const res = await fetch(url, {
      ...init,
      headers: {
        'Content-Type': 'application/json',
        ...authHeaders(),
        ...(init?.headers as Record<string, string> | undefined)
      }
    });
    if (!res.ok) {
      const txt = await res.text();
      throw new Error(txt || `HTTP ${res.status}`);
    }
    return res.json() as Promise<T>;
  }

  function absUrl(path: string): string {
    if (!path) return '';
    if (path.startsWith('http://') || path.startsWith('https://')) return path;
    return `${window.location.origin}${path}`;
  }

  function formatClockTime(sec: number): string {
    if (!Number.isFinite(sec) || sec <= 0) return '0:00';
    const total = Math.floor(sec);
    const h = Math.floor(total / 3600);
    const m = Math.floor((total % 3600) / 60);
    const s = total % 60;
    if (h > 0) {
      return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
    }
    return `${m}:${String(s).padStart(2, '0')}`;
  }

  function displayTitle(): string {
    if (!info) return titleHint || 'Cinema Player';
    const it = info.item;
    if (it.media_type === 'tv' && it.season_number && it.episode_number) {
      const code = `S${String(it.season_number).padStart(2, '0')}E${String(it.episode_number).padStart(2, '0')}`;
      return `${it.title} · ${code}${it.episode_title ? ` ${it.episode_title}` : ''}`;
    }
    return it.title;
  }

  function buildStreamURL(quality: QualityTierId, audioIdx: number): { url: string; useDirect: boolean } {
    if (!info) return { url: '', useDirect: false };
    // Original (Direct Play) when file is browser-compatible AND audio track is 0, else HLS auto
    if (quality === 'original') {
      if (info.prefer_direct && audioIdx === 0) {
        return { url: info.direct_play_url, useDirect: true };
      }
      const sep = info.hls_url.includes('?') ? '&' : '?';
      return { url: `${info.hls_url}${sep}audio=${audioIdx}`, useDirect: false };
    }
    const sep = info.hls_url.includes('?') ? '&' : '?';
    return {
      url: `${info.hls_url}${sep}audio=${audioIdx}&quality=${encodeURIComponent(quality)}`,
      useDirect: false
    };
  }

  function clearBottomBarTimer() {
    if (bottomBarHideTimer !== null) {
      window.clearTimeout(bottomBarHideTimer);
      bottomBarHideTimer = null;
    }
  }

  function flashBottomBar(durationMs = 2500) {
    clearBottomBarTimer();
    bottomBarTempVisible = true;
    // Never auto-hide if paused (hudVisible stays pinned while paused)
    if (playing && !hudVisible && !optionsOpen) {
      bottomBarHideTimer = window.setTimeout(() => {
        bottomBarTempVisible = false;
        bottomBarHideTimer = null;
      }, durationMs);
    }
  }

  function stopUpNextCountdown() {
    if (upNextTimer !== null) {
      window.clearInterval(upNextTimer);
      upNextTimer = null;
    }
  }

  function startUpNextOverlay() {
    if (!upNext || !onPlayNext || showNextOverlay || upNextDismissed) return;
    optionsOpen = false;
    hudVisible = false;
    showNextOverlay = true;
    upNextCountdown = 15;
    stopUpNextCountdown();
    upNextTimer = window.setInterval(() => {
      if (!showNextOverlay || upNextDismissed) {
        stopUpNextCountdown();
        return;
      }
      upNextCountdown -= 1;
      if (upNextCountdown <= 0) {
        stopUpNextCountdown();
        triggerPlayUpNext();
      }
    }, 1000);
  }

  function cancelUpNextOverlay() {
    stopUpNextCountdown();
    showNextOverlay = false;
    upNextDismissed = true;
  }

  function triggerPlayUpNext() {
    const target = upNext;
    if (!target || !onPlayNext) return;
    stopUpNextCountdown();
    showNextOverlay = false;
    void saveProgress(true);
    onPlayNext(target.library_item_id);
  }

  function skipIntroNow() {
    if (!videoEl || !markers || markers.intro_end_sec <= 0) return;
    videoEl.currentTime = markers.intro_end_sec;
    currentTime = markers.intro_end_sec;
  }

  function skipToNextPostCredit() {
    if (!videoEl || !nextPostCreditScene) return;
    videoEl.currentTime = nextPostCreditScene.start_sec;
    currentTime = nextPostCreditScene.start_sec;
  }

  async function saveProgress(force = false) {
    if (!info) return;
    const pos = videoEl ? videoEl.currentTime : currentTime;
    const dur =
      videoEl && Number.isFinite(videoEl.duration) && videoEl.duration > 0
        ? videoEl.duration
        : info.item.duration_sec || duration;
    if (!force && Math.abs(pos - lastSavedSec) < 5) return;
    lastSavedSec = pos;
    try {
      const res = await fetchJSON<{ progress?: WatchProgress }>(
        `/api/watch-progress/${encodeURIComponent(info.item.id)}`,
        {
          method: 'PUT',
          body: JSON.stringify({
            viewer_id: viewerId || undefined,
            position_sec: Math.floor(pos),
            duration_sec: Math.floor(dur || 0),
            audio_track: selectedAudio,
            subtitle_track: selectedSub
          })
        }
      );
      if (res?.progress) {
        onProgressSaved?.(res.progress);
      }
    } catch {
      // non-fatal progress sync error
    }
  }

  function destroyHls() {
    if (hlsInstance) {
      hlsInstance.destroy();
      hlsInstance = null;
    }
  }

  function attachVideoSource(resumeAt?: number, keepPaused = false) {
    if (!videoEl || !info) return;
    destroyHls();
    const { url: src, useDirect } = buildStreamURL(selectedQuality, selectedAudio);
    const seekTarget =
      resumeAt ??
      (startFromZero
        ? 0
        : info.progress && !info.progress.completed
          ? info.progress.position_sec
          : 0);

    const onLoaded = () => {
      if (!videoEl) return;
      if (seekTarget > 1 && Number.isFinite(videoEl.duration) && seekTarget < videoEl.duration - 2) {
        videoEl.currentTime = seekTarget;
        currentTime = seekTarget;
      }
      videoEl.playbackRate = playbackRate;
      applySubtitleSelection();
      if (!keepPaused) {
        void videoEl.play().catch(() => {});
      }
    };

    if (useDirect) {
      videoEl.src = src;
      videoEl.addEventListener('loadedmetadata', onLoaded, { once: true });
      videoEl.load();
      return;
    }

    // Native HLS (Safari / iOS / AirPlay)
    if (videoEl.canPlayType('application/vnd.apple.mpegurl')) {
      videoEl.src = src;
      videoEl.addEventListener('loadedmetadata', onLoaded, { once: true });
      videoEl.load();
      return;
    }

    if (Hls.isSupported()) {
      const hls = new Hls({
        enableWorker: true,
        lowLatencyMode: false,
        xhrSetup: (xhr) => {
          if (tvToken) {
            xhr.setRequestHeader('Authorization', `Bearer ${tvToken}`);
          }
        }
      });
      hlsInstance = hls;
      hls.loadSource(src);
      hls.attachMedia(videoEl);
      hls.on(Hls.Events.MANIFEST_PARSED, () => {
        onLoaded();
      });
      hls.on(Hls.Events.ERROR, (_evt, data) => {
        if (data.fatal) {
          void saveProgress(true);
          if (data.type === Hls.ErrorTypes.NETWORK_ERROR) {
            hls.startLoad();
            return;
          }
          if (data.type === Hls.ErrorTypes.MEDIA_ERROR) {
            hls.recoverMediaError();
            return;
          }
          errorMsg = `Playback interrupted (${data.details}). Try switching quality mode.`;
        }
      });
    } else {
      videoEl.src = info.direct_play_url;
      videoEl.addEventListener('loadedmetadata', onLoaded, { once: true });
      videoEl.load();
    }
  }

  function applySubtitleSelection() {
    if (!videoEl) return;
    const tracks = videoEl.textTracks;
    for (let i = 0; i < tracks.length; i++) {
      tracks[i].mode = i === selectedSub ? 'showing' : 'disabled';
    }
  }

  function selectSubtitle(idx: number) {
    selectedSub = idx;
    applySubtitleSelection();
    void saveProgress(true);
  }

  function selectAudioTrack(idx: number) {
    if (selectedAudio === idx) return;
    const cur = videoEl ? videoEl.currentTime : currentTime;
    const wasPaused = videoEl ? videoEl.paused : !playing;
    selectedAudio = idx;
    attachVideoSource(cur, wasPaused);
    void saveProgress(true);
  }

  function selectPlaybackRate(rate: number) {
    playbackRate = rate;
    if (videoEl) {
      videoEl.playbackRate = rate;
    }
  }

  function selectQuality(tier: QualityTierId) {
    if (selectedQuality === tier) return;
    const cur = videoEl ? videoEl.currentTime : currentTime;
    const wasPaused = videoEl ? videoEl.paused : !playing;
    selectedQuality = tier;
    attachVideoSource(cur, wasPaused);
  }

  /**
   * Center / OK / Enter / Space / Click video behavior:
   * - While playing -> pause + show Top & Bottom edge bars INDEFINITELY while paused.
   * - While paused -> un-pause + IMMEDIATELY hide Top & Bottom edge bars (zero lingering HUD).
   */
  function togglePlayPause() {
    if (!videoEl) return;
    if (videoEl.paused) {
      optionsOpen = false;
      hudVisible = false;
      bottomBarTempVisible = false;
      clearBottomBarTimer();
      void videoEl.play().catch(() => {});
    } else {
      videoEl.pause();
      clearBottomBarTimer();
      hudVisible = true;
      void saveProgress(true);
    }
  }

  function seekToSeconds(targetSec: number, flashBar = true) {
    if (!videoEl) return;
    const maxDur = Number.isFinite(videoEl.duration) && videoEl.duration > 0 ? videoEl.duration : safeDuration;
    const clamped = Math.max(0, Math.min(maxDur > 0 ? maxDur : Infinity, targetSec));
    videoEl.currentTime = clamped;
    currentTime = clamped;
    if (flashBar) {
      flashBottomBar(2500);
    }
  }

  function computeScrubStep(holdMs: number): number {
    if (holdMs < 1500) return 5;
    if (holdMs < 3500) return 15;
    if (holdMs < 6000) return 30;
    if (holdMs < 9000) return 60;
    return 120;
  }

  function stopScrubTimers() {
    if (scrubHoldStartTimer !== null) {
      window.clearTimeout(scrubHoldStartTimer);
      scrubHoldStartTimer = null;
    }
    if (scrubIntervalTimer !== null) {
      window.clearInterval(scrubIntervalTimer);
      scrubIntervalTimer = null;
    }
  }

  function beginDirectionalScrub(dir: -1 | 1) {
    if (scrubDir === dir) return;
    stopScrubTimers();
    scrubDir = dir;
    scrubHolding = false;
    scrubDownAt = performance.now();
    scrubTargetSec = videoEl ? videoEl.currentTime : currentTime;
    scrubStepSec = 5;

    scrubHoldStartTimer = window.setTimeout(() => {
      scrubHoldStartTimer = null;
      if (scrubDir !== dir) return;
      scrubHolding = true;
      clearBottomBarTimer();
      const advance = () => {
        if (scrubDir !== dir) return;
        const holdMs = performance.now() - scrubDownAt;
        const step = computeScrubStep(holdMs);
        scrubStepSec = step;
        const maxDur = safeDuration > 0 ? safeDuration : Infinity;
        scrubTargetSec = Math.max(0, Math.min(maxDur, scrubTargetSec + dir * step));
      };
      advance();
      scrubIntervalTimer = window.setInterval(advance, 240);
    }, 260);
  }

  function finishDirectionalScrub(dir: -1 | 1) {
    if (scrubDir !== dir) return;
    stopScrubTimers();
    const wasHolding = scrubHolding;
    const target = scrubTargetSec;
    scrubDir = 0;
    scrubHolding = false;

    if (wasHolding) {
      seekToSeconds(target, true);
    } else {
      // Short tap: clean ±5 seconds
      const base = videoEl ? videoEl.currentTime : currentTime;
      seekToSeconds(base + dir * 5, true);
    }
  }

  function cancelActiveScrub() {
    stopScrubTimers();
    scrubDir = 0;
    scrubHolding = false;
  }

  function seekFromPointerEvent(ev: PointerEvent) {
    if (!trackEl || safeDuration <= 0) return;
    const rect = trackEl.getBoundingClientRect();
    if (rect.width <= 0) return;
    const frac = Math.max(0, Math.min(1, (ev.clientX - rect.left) / rect.width));
    scrubTargetSec = frac * safeDuration;
  }

  function handleTrackPointerDown(ev: PointerEvent) {
    if (!trackEl || safeDuration <= 0) return;
    ev.stopPropagation();
    pointerScrubbing = true;
    trackEl.setPointerCapture(ev.pointerId);
    seekFromPointerEvent(ev);
  }

  function handleTrackPointerMove(ev: PointerEvent) {
    if (!pointerScrubbing) return;
    ev.stopPropagation();
    seekFromPointerEvent(ev);
  }

  function handleTrackPointerUp(ev: PointerEvent) {
    if (!pointerScrubbing) return;
    ev.stopPropagation();
    seekFromPointerEvent(ev);
    pointerScrubbing = false;
    seekToSeconds(scrubTargetSec, true);
  }

  // Options Drawer D-pad / keyboard matrix
  interface DrawerRow {
    id: string;
    label: string;
    items: { key: string; label: string; active: boolean; onSelect: () => void }[];
  }

  const drawerRows = $derived.by((): DrawerRow[] => {
    const rows: DrawerRow[] = [];

    // 1. Closed Captions / Subtitles
    const ccItems = [
      {
        key: 'cc-off',
        label: 'Off',
        active: selectedSub === -1,
        onSelect: () => selectSubtitle(-1)
      },
      ...(info?.subtitle_tracks || []).map((sub, idx) => ({
        key: `cc-${sub.index}`,
        label: sub.label,
        active: selectedSub === idx,
        onSelect: () => selectSubtitle(idx)
      }))
    ];
    rows.push({ id: 'cc', label: 'Closed Captions', items: ccItems });

    // 2. Audio Track
    const audioItems =
      (info?.audio_tracks || []).length > 0
        ? (info?.audio_tracks || []).map((tr) => ({
            key: `aud-${tr.index}`,
            label: tr.label,
            active: selectedAudio === tr.index,
            onSelect: () => selectAudioTrack(tr.index)
          }))
        : [
            {
              key: 'aud-default',
              label: info?.item?.audio_codec
                ? `${info.item.audio_codec.toUpperCase()} ${info.item.audio_channels || 2}ch`
                : 'Default Audio',
              active: true,
              onSelect: () => {}
            }
          ];
    rows.push({ id: 'audio', label: 'Audio Track', items: audioItems });

    // 3. Playback Speed
    rows.push({
      id: 'speed',
      label: 'Playback Speed',
      items: SPEED_OPTIONS.map((rate) => ({
        key: `spd-${rate}`,
        label: `${rate}x`,
        active: Math.abs(playbackRate - rate) < 0.01,
        onSelect: () => selectPlaybackRate(rate)
      }))
    });

    // 4. Quality / Streaming Mode
    rows.push({
      id: 'quality',
      label: 'Quality',
      items: QUALITY_OPTIONS.map((opt) => ({
        key: `q-${opt.id}`,
        label: opt.label,
        active: selectedQuality === opt.id,
        onSelect: () => selectQuality(opt.id)
      }))
    });

    // 5. Web utilities (Cast / AirPlay / Fullscreen / Mute / Exit) on non-TV browsers
    if (!tvToken) {
      const utilItems: { key: string; label: string; active: boolean; onSelect: () => void }[] = [
        {
          key: 'util-mute',
          label: muted ? 'Unmute' : 'Mute',
          active: muted,
          onSelect: () => {
            muted = !muted;
            if (videoEl) videoEl.muted = muted;
          }
        },
        {
          key: 'util-fs',
          label: 'Fullscreen',
          active: false,
          onSelect: () => toggleFullscreen()
        },
        {
          key: 'util-cast',
          label: castReady ? 'Cast' : 'Cast (Chrome)',
          active: false,
          onSelect: () => void startGoogleCast()
        }
      ];
      if (airPlaySupported) {
        utilItems.push({
          key: 'util-airplay',
          label: 'AirPlay',
          active: false,
          onSelect: () => triggerAirPlay()
        });
      }
      utilItems.push({
        key: 'util-close',
        label: 'Exit Player',
        active: false,
        onSelect: () => void closePlayer()
      });
      rows.push({ id: 'tools', label: 'Display & Cast', items: utilItems });
    }

    return rows;
  });

  function openOptionsDrawer() {
    if (!info || loading) return;
    optionsOpen = true;
    optionsRowIdx = 0;
    const firstActive = drawerRows[0]?.items.findIndex((x) => x.active) ?? 0;
    optionsColIdx = firstActive >= 0 ? firstActive : 0;
    clearBottomBarTimer();
  }

  function closeOptionsDrawer() {
    optionsOpen = false;
    if (playing && !hudVisible) {
      bottomBarTempVisible = false;
    }
  }

  function toggleFullscreen() {
    if (!containerEl) return;
    if (document.fullscreenElement) {
      void document.exitFullscreen().catch(() => {});
    } else {
      void containerEl.requestFullscreen().catch(() => {});
    }
  }

  function triggerAirPlay() {
    if (videoEl?.webkitShowPlaybackTargetPicker) {
      videoEl.webkitShowPlaybackTargetPicker();
    }
  }

  function initGoogleCastSDK() {
    if (typeof window === 'undefined') return;
    const w = window as unknown as Record<string, unknown>;
    const setupCast = () => {
      try {
        const castObj = w.cast as { framework?: { CastContext: { getInstance: () => CastContext } } } | undefined;
        const chromeObj = w.chrome as { cast?: { AutoJoinPolicy: { ORIGIN_SCOPED: string } } } | undefined;
        if (!castObj?.framework || !chromeObj?.cast) return;
        const ctx = castObj.framework.CastContext.getInstance();
        ctx.setOptions({
          receiverApplicationId: 'CC1AD845',
          autoJoinPolicy: chromeObj.cast.AutoJoinPolicy.ORIGIN_SCOPED
        });
        castReady = true;
      } catch {
        // Cast unavailable in this browser
      }
    };

    if (w.cast) {
      setupCast();
      return;
    }

    w.__onGCastApiAvailable = (isAvailable: boolean) => {
      if (isAvailable) setupCast();
    };
    if (!document.querySelector('script[data-media-cast-sdk]')) {
      const s = document.createElement('script');
      s.src = 'https://www.gstatic.com/cv/js/sender/v1/cast_sender.js?loadCastFramework=1';
      s.async = true;
      s.dataset.mediaCastSdk = '1';
      document.head.appendChild(s);
    }
  }

  async function startGoogleCast() {
    if (!info) return;
    castStatus = '';
    try {
      const w = window as unknown as Record<string, unknown>;
      const castObj = w.cast as { framework?: { CastContext: { getInstance: () => CastContext } } } | undefined;
      const chromeObj = w.chrome as
        | {
            cast?: {
              media?: {
                MediaInfo: new (url: string, contentType: string) => Record<string, unknown>;
                GenericMediaMetadata: new () => Record<string, unknown>;
                LoadRequest: new (mediaInfo: Record<string, unknown>) => Record<string, unknown>;
              };
            };
          }
        | undefined;
      if (!castObj?.framework || !chromeObj?.cast?.media) {
        castStatus = 'Google Cast requires Chrome or a Cast-enabled browser.';
        return;
      }
      const ctx = castObj.framework.CastContext.getInstance();
      let session = ctx.getCurrentSession();
      if (!session) {
        await ctx.requestSession();
        session = ctx.getCurrentSession();
      }
      if (!session) return;

      const { url, useDirect } = buildStreamURL(selectedQuality, selectedAudio);
      const castUrl = absUrl(url);
      const contentType = useDirect ? 'video/mp4' : 'application/x-mpegURL';
      const mediaInfo = new chromeObj.cast.media.MediaInfo(castUrl, contentType);
      const metadata = new chromeObj.cast.media.GenericMediaMetadata();
      metadata.title = displayTitle();
      if (info.item.poster_url) {
        metadata.images = [{ url: info.item.poster_url }];
      }
      mediaInfo.metadata = metadata;
      const req = new chromeObj.cast.media.LoadRequest(mediaInfo);
      req.currentTime = videoEl ? videoEl.currentTime : 0;
      await session.loadMedia(req);
      videoEl?.pause();
      castStatus = 'Casting to Chromecast receiver.';
    } catch (e) {
      castStatus = e instanceof Error ? e.message : 'Cast cancelled';
    }
  }

  function focusPostWatchButton() {
    const tryFocus = () => {
      const btn = document.querySelector<HTMLElement>('.post-watch-card [data-tv-focusable]:not([disabled])');
      if (btn) {
        btn.focus({ preventScroll: true });
        return true;
      }
      return false;
    };
    requestAnimationFrame(() => {
      if (!tryFocus()) {
        window.setTimeout(tryFocus, 80);
      }
    });
    window.setTimeout(() => {
      if (postWatchStep !== 'none') {
        const active = document.activeElement as HTMLElement | null;
        if (!active || !active.closest('.post-watch-card')) {
          tryFocus();
        }
      }
    }, 180);
  }

  function handleKeydown(e: KeyboardEvent) {
    // 1. Post-Watch dialog strictly captures D-pad / keyboard
    if (postWatchStep !== 'none') {
      const btns = Array.from(
        document.querySelectorAll<HTMLElement>('.post-watch-card [data-tv-focusable]:not([disabled])')
      );
      const active = document.activeElement as HTMLElement | null;
      const idx = active ? btns.indexOf(active) : -1;
      if (e.key === 'Escape' || e.key === 'Backspace') {
        e.preventDefault();
        void finishAndClose();
        return;
      }
      if (e.key === 'ArrowRight' || e.key === 'ArrowDown') {
        e.preventDefault();
        if (btns.length > 0) {
          btns[idx >= 0 ? (idx + 1) % btns.length : 0].focus({ preventScroll: true });
        }
        return;
      }
      if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') {
        e.preventDefault();
        if (btns.length > 0) {
          btns[idx > 0 ? idx - 1 : btns.length - 1].focus({ preventScroll: true });
        }
        return;
      }
      if ((e.key === 'Enter' || e.key === ' ') && idx < 0 && btns.length > 0) {
        e.preventDefault();
        btns[0].focus({ preventScroll: true });
        return;
      }
      return;
    }

    // 2. Smart Up-Next overlay
    if (showNextOverlay) {
      if (e.key === 'Escape' || e.key === 'Backspace') {
        e.preventDefault();
        cancelUpNextOverlay();
        return;
      }
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        triggerPlayUpNext();
        return;
      }
      return;
    }

    // 3. Playback Options Drawer D-pad navigation
    if (optionsOpen) {
      if (e.key === 'Escape' || e.key === 'Backspace') {
        e.preventDefault();
        closeOptionsDrawer();
        return;
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault();
        if (optionsRowIdx <= 0) {
          closeOptionsDrawer();
        } else {
          optionsRowIdx -= 1;
          const row = drawerRows[optionsRowIdx];
          const activeIdx = row?.items.findIndex((x) => x.active) ?? 0;
          optionsColIdx = activeIdx >= 0 ? activeIdx : 0;
        }
        return;
      }
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        if (optionsRowIdx < drawerRows.length - 1) {
          optionsRowIdx += 1;
          const row = drawerRows[optionsRowIdx];
          const activeIdx = row?.items.findIndex((x) => x.active) ?? 0;
          optionsColIdx = activeIdx >= 0 ? activeIdx : 0;
        }
        return;
      }
      if (e.key === 'ArrowLeft') {
        e.preventDefault();
        const len = drawerRows[optionsRowIdx]?.items.length || 1;
        optionsColIdx = (optionsColIdx - 1 + len) % len;
        return;
      }
      if (e.key === 'ArrowRight') {
        e.preventDefault();
        const len = drawerRows[optionsRowIdx]?.items.length || 1;
        optionsColIdx = (optionsColIdx + 1) % len;
        return;
      }
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        drawerRows[optionsRowIdx]?.items[optionsColIdx]?.onSelect();
        return;
      }
      return;
    }

    // 4. Normal playback controls
    if (e.key === 'Escape' || e.key === 'Backspace') {
      e.preventDefault();
      cancelActiveScrub();
      void closePlayer();
      return;
    }

    if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (hudVisible || bottomBarTempVisible) {
        hudVisible = false;
        bottomBarTempVisible = false;
        clearBottomBarTimer();
      }
      return;
    }

    if (e.key === 'ArrowDown') {
      e.preventDefault();
      openOptionsDrawer();
      return;
    }

    if (e.key === 'ArrowLeft') {
      e.preventDefault();
      if (!e.repeat) {
        beginDirectionalScrub(-1);
      }
      return;
    }

    if (e.key === 'ArrowRight') {
      e.preventDefault();
      if (!e.repeat) {
        beginDirectionalScrub(1);
      }
      return;
    }

    if (e.key === ' ' || e.key === 'Enter' || e.key === 'k') {
      e.preventDefault();
      // When Skip Intro or Skip Post-Credit is showing cleanly during unobstructed playback, Enter triggers it
      if (!hudVisible && e.key === 'Enter') {
        if (showSkipIntro) {
          skipIntroNow();
          return;
        }
        if (showPostCreditBanner && nextPostCreditScene) {
          skipToNextPostCredit();
          return;
        }
      }
      togglePlayPause();
      return;
    }

    if (e.key === 'f' || e.key === 'F') {
      e.preventDefault();
      toggleFullscreen();
    }
  }

  function handleKeyup(e: KeyboardEvent) {
    if (e.key === 'ArrowLeft') {
      finishDirectionalScrub(-1);
    } else if (e.key === 'ArrowRight') {
      finishDirectionalScrub(1);
    }
  }

  async function finishAndClose() {
    cancelActiveScrub();
    clearBottomBarTimer();
    postWatchStep = 'none';
    destroyHls();
    if (!nativeHandedOff && videoEl) {
      await saveProgress(true);
    }
    onClose();
  }

  function triggerPostWatchFlow(sample?: { position_sec: number; duration_sec: number; completed: boolean }) {
    if (videoEl && !videoEl.paused) {
      videoEl.pause();
    }
    if (!info?.item?.id) {
      void finishAndClose();
      return;
    }
    const pos = sample?.position_sec ?? (videoEl ? videoEl.currentTime : currentTime);
    const dur =
      sample?.duration_sec ??
      (videoEl && Number.isFinite(videoEl.duration) && videoEl.duration > 0
        ? videoEl.duration
        : info.item.duration_sec || duration);
    const completed = Boolean(sample?.completed);
    lastWatchSample = { position_sec: pos, duration_sec: dur, completed };
    if (!reachedLastTenPercent(pos, dur, completed)) {
      void finishAndClose();
      return;
    }
    postWatchStep = 'keep';
    focusPostWatchButton();
  }

  async function handlePostWatchKeep(keepFile: boolean) {
    if (!info?.item || postWatchBusy) return;
    postWatchBusy = true;
    try {
      await fetchJSON(`/api/library/${encodeURIComponent(info.item.id)}/post-watch`, {
        method: 'POST',
        body: JSON.stringify({
          action: keepFile ? 'keep' : 'delete',
          position_sec: lastWatchSample?.position_sec ?? currentTime,
          duration_sec: lastWatchSample?.duration_sec ?? (info.item.duration_sec || duration),
          completed: Boolean(lastWatchSample?.completed)
        })
      });
    } catch {
      if (!keepFile) {
        await fetchJSON(`/api/library/items/${encodeURIComponent(info.item.id)}?reason=watched`, {
          method: 'DELETE'
        }).catch(() => {});
      }
    } finally {
      postWatchBusy = false;
    }

    if (shouldAskMonitorAfterKeep) {
      postWatchStep = 'monitor';
      focusPostWatchButton();
    } else {
      await finishAndClose();
    }
  }

  async function handlePostWatchMonitor(action: 'monitor' | 'save' | 'skip') {
    if (!info?.item || postWatchBusy) return;
    if (action === 'skip') {
      await finishAndClose();
      return;
    }
    postWatchBusy = true;
    try {
      const it = info.item;
      if (action === 'monitor') {
        await fetchJSON(`/api/tv/${it.tmdb_id}/monitor`, {
          method: 'PUT',
          body: JSON.stringify({
            title: it.title,
            monitor_mode: 'all',
            seasons: seriesSeasonNums.map((sn) => ({ season_number: sn, monitored: true })),
            grab_now: true
          })
        });
      }
      await fetchJSON('/api/watchlist', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: it.tmdb_id,
          media_type: 'tv',
          title: it.title,
          year: it.year || 0,
          poster_url: it.poster_url || '',
          backdrop_url: it.backdrop_url || '',
          auto_download: false
        })
      });
    } catch {
      // non-fatal
    } finally {
      postWatchBusy = false;
    }
    await finishAndClose();
  }

  async function closePlayer() {
    if (postWatchStep !== 'none') {
      await finishAndClose();
      return;
    }
    await saveProgress(true);
    const pos = videoEl ? videoEl.currentTime : currentTime;
    const dur =
      videoEl && Number.isFinite(videoEl.duration) && videoEl.duration > 0
        ? videoEl.duration
        : info?.item?.duration_sec || duration;
    triggerPostWatchFlow({ position_sec: pos, duration_sec: dur, completed: false });
  }

  async function loadStream() {
    loading = true;
    errorMsg = '';
    nativeHandedOff = false;
    hudVisible = false;
    bottomBarTempVisible = false;
    optionsOpen = false;
    cancelActiveScrub();
    stopUpNextCountdown();
    showNextOverlay = false;
    upNextDismissed = false;
    upNext = null;
    markers = null;
    upNextTriggerSec = 0;
    try {
      const vqs = viewerId ? `?viewer_id=${encodeURIComponent(viewerId)}` : '';
      const data = await fetchJSON<StreamInfo>(`/api/stream/${encodeURIComponent(itemId)}/info${vqs}`);
      info = data;
      markers = data.markers || null;
      selectedQuality = 'original';
      selectedAudio = data.progress?.audio_track ?? 0;
      selectedSub = data.progress?.subtitle_track ?? -1;
      duration = data.item.duration_sec || 0;

      // Quietly fetch Smart Up-Next (Sequel / Next Episode / Kid-Safe Match) + Markers trigger time
      void fetchJSON<{
        up_next?: UpNextRecommendation | null;
        markers?: MediaMarkers | null;
        trigger_sec?: number;
      }>(`/api/playback/${encodeURIComponent(data.item.id)}/up-next${vqs}`)
        .then((res) => {
          if (info?.item?.id !== data.item.id) return;
          if (res.up_next) upNext = res.up_next;
          if (res.markers) markers = res.markers;
          if (typeof res.trigger_sec === 'number' && res.trigger_sec > 0) {
            upNextTriggerSec = res.trigger_sec;
          }
        })
        .catch(() => {});

      // Quietly fetch TV series monitor & incomplete status for post-watch prompt
      seriesAlreadyMonitored = false;
      seriesHasIncomplete = false;
      seriesSeasonNums = [];
      if (data.item.media_type === 'tv' && data.item.tmdb_id > 0) {
        void fetchJSON<{
          monitor?: { monitor_mode?: string };
          seasons?: {
            season_number: number;
            owned_count: number;
            missing_count: number;
            upcoming_count?: number;
            total_count: number;
          }[];
        }>(`/api/tv/${data.item.tmdb_id}/monitor`)
          .then((res) => {
            seriesAlreadyMonitored = Boolean(res.monitor?.monitor_mode && res.monitor.monitor_mode !== 'none');
            const seasons = res.seasons || [];
            seriesSeasonNums = seasons.map((s) => s.season_number);
            seriesHasIncomplete = seasons.some(
              (s) => s.missing_count > 0 || (s.upcoming_count || 0) > 0 || s.owned_count < s.total_count
            );
          })
          .catch(() => {});
      }

      if (startFromZero) {
        void fetchJSON(`/api/watch-progress/${encodeURIComponent(data.item.id)}`, {
          method: 'PUT',
          body: JSON.stringify({
            viewer_id: viewerId || undefined,
            position_sec: 0,
            duration_sec: Math.floor(data.item.duration_sec || 0),
            completed: false,
            audio_track: selectedAudio,
            subtitle_track: selectedSub
          })
        }).catch(() => {});
      }

      const resolvedResumeSec = startFromZero
        ? 0
        : typeof resumeSecOverride === 'number' && Number.isFinite(resumeSecOverride) && resumeSecOverride > 0
          ? resumeSecOverride
          : data.progress && !data.progress.completed
            ? data.progress.position_sec
            : 0;

      // Native Hybrid APK bridge handoff with full metadata for top bar & options drawer
      const bridge = (window as unknown as { MediaTVBridge?: MediaTVBridge }).MediaTVBridge;
      if (bridge?.play) {
        isNativeTVApp = true;
        const headersJson = JSON.stringify(authHeaders());
        const subsList = (data.subtitle_tracks || []).map((st) => ({
          index: st.index,
          language: st.language || 'en',
          label: st.label,
          url: absUrl(st.url || '')
        }));
        const subsJson = JSON.stringify(subsList);

        const itemW = data.item.width || 0;
        const itemH = data.item.height || 0;
        const vc = (data.item.video_codec || '').toLowerCase();
        const canNativeDirect =
          itemW <= 1920 &&
          itemH <= 1088 &&
          (vc === 'h264' || vc === 'avc' || vc === 'hevc' || vc === 'h265' || vc === '');
        const directAbs = absUrl(data.direct_play_url);
        const hlsAbs = absUrl(data.hls_url);
        const playUrl = canNativeDirect ? directAbs : absUrl(buildStreamURL('original', selectedAudio).url);
        const fullCover = splashCoverUrl ? absUrl(splashCoverUrl) : '';
        const posterThumbAbs = miniPosterUrl ? absUrl(miniPosterUrl) : fullCover;

        const metaJson = JSON.stringify({
          poster_url: posterThumbAbs,
          certification: data.item.certification || '',
          vote_average: data.item.vote_average || 0,
          duration_sec: data.item.duration_sec || 0,
          direct_play_url: directAbs,
          hls_url: hlsAbs,
          prefer_direct: canNativeDirect,
          audio_tracks: data.audio_tracks || [],
          subtitle_tracks: subsList
        });

        if (typeof bridge.playWithMeta === 'function') {
          bridge.playWithMeta(
            playUrl,
            displayTitle(),
            resolvedResumeSec,
            headersJson,
            subsJson,
            data.item.id,
            tvToken,
            fullCover,
            viewerId || '',
            metaJson
          );
        } else if (typeof bridge.playWithViewer === 'function') {
          bridge.playWithViewer(
            playUrl,
            displayTitle(),
            resolvedResumeSec,
            headersJson,
            subsJson,
            data.item.id,
            tvToken,
            fullCover,
            viewerId || ''
          );
        } else if (typeof bridge.playWithCover === 'function') {
          bridge.playWithCover(
            playUrl,
            displayTitle(),
            resolvedResumeSec,
            headersJson,
            subsJson,
            data.item.id,
            tvToken,
            fullCover
          );
        } else {
          bridge.play(
            playUrl,
            displayTitle(),
            resolvedResumeSec,
            headersJson,
            subsJson,
            data.item.id,
            tvToken
          );
        }
        nativeHandedOff = true;
        loading = false;
        return;
      }

      loading = false;
      queueMicrotask(() => {
        if (videoEl) {
          videoEl.setAttribute('x-webkit-airplay', 'allow');
          videoEl.setAttribute('airplay', 'allow');
          airPlaySupported = typeof videoEl.webkitShowPlaybackTargetPicker === 'function';
          attachVideoSource(startFromZero ? 0 : resolvedResumeSec > 0 ? resolvedResumeSec : undefined);
        }
      });
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Failed to load stream';
      loading = false;
    }
  }

  $effect(() => {
    void itemId;
    isNativeTVApp = Boolean(
      typeof window !== 'undefined' &&
        (window as unknown as { MediaTVBridge?: MediaTVBridge }).MediaTVBridge?.play
    );
    initGoogleCastSDK();
    void loadStream();

    let sawHidden = false;
    let handledNativeClose = false;
    const onVisChange = () => {
      cancelActiveScrub();
      if (!nativeHandedOff) {
        if (document.hidden && playing) {
          void saveProgress(true);
        }
        return;
      }
      if (document.hidden) {
        sawHidden = true;
      } else if (sawHidden) {
        sawHidden = false;
        window.setTimeout(() => {
          if (handledNativeClose || postWatchStep !== 'none') return;
          const libId = info?.item?.id;
          if (!libId) {
            void finishAndClose();
            return;
          }
          void fetchJSON<{ progress?: WatchProgress[] }>('/api/watch-progress')
            .then((res) => {
              if (handledNativeClose || postWatchStep !== 'none') return;
              const hit = (res?.progress || []).find((p) => p.library_item_id === libId);
              if (hit) {
                handledNativeClose = true;
                triggerPostWatchFlow({
                  position_sec: hit.position_sec || 0,
                  duration_sec: hit.duration_sec || info?.item?.duration_sec || duration,
                  completed: Boolean(hit.completed)
                });
              } else {
                void finishAndClose();
              }
            })
            .catch(() => {
              void finishAndClose();
            });
        }, 220);
      }
    };
    const onNativeClosed = (ev: Event) => {
      if (!nativeHandedOff) return;
      sawHidden = false;
      handledNativeClose = true;
      const detail = (ev as CustomEvent<WatchProgress | undefined>).detail;
      if (detail) {
        onProgressSaved?.(detail);
        if (viewerId && info?.item?.id) {
          void fetchJSON(`/api/watch-progress/${encodeURIComponent(info.item.id)}`, {
            method: 'PUT',
            body: JSON.stringify({
              viewer_id: viewerId,
              position_sec: Math.floor(detail.position_sec || 0),
              duration_sec: Math.floor(detail.duration_sec || info.item.duration_sec || duration || 0),
              completed: Boolean(detail.completed),
              audio_track: selectedAudio,
              subtitle_track: selectedSub
            })
          }).catch(() => {});
        }
      }
      if (postWatchStep === 'none') {
        triggerPostWatchFlow({
          position_sec: detail?.position_sec ?? 0,
          duration_sec: detail?.duration_sec ?? (info?.item?.duration_sec || duration),
          completed: Boolean(detail?.completed)
        });
      }
    };
    const onPageHide = () => {
      cancelActiveScrub();
      if (!nativeHandedOff && playing) void saveProgress(true);
    };
    const onBlur = () => cancelActiveScrub();

    document.addEventListener('visibilitychange', onVisChange);
    window.addEventListener('mediatv:playerclosed', onNativeClosed);
    window.addEventListener('pagehide', onPageHide);
    window.addEventListener('blur', onBlur);

    const interval = window.setInterval(() => {
      if (playing) void saveProgress(true);
    }, 60_000);

    return () => {
      document.removeEventListener('visibilitychange', onVisChange);
      window.removeEventListener('mediatv:playerclosed', onNativeClosed);
      window.removeEventListener('pagehide', onPageHide);
      window.removeEventListener('blur', onBlur);
      window.clearInterval(interval);
      cancelActiveScrub();
      clearBottomBarTimer();
      stopUpNextCountdown();
      destroyHls();
    };
  });
</script>

<svelte:window onkeydown={handleKeydown} onkeyup={handleKeyup} />

{#if isNativeTVApp && !errorMsg}
  <div
    bind:this={containerEl}
    class="tv-launch-cover"
    role="dialog"
    aria-modal="true"
    aria-label={titleHint || displayTitle()}
  >
    {#if splashCoverUrl}
      <img src={splashCoverUrl} alt={titleHint || displayTitle()} class="tv-launch-cover-img" />
    {/if}
    <div class="tv-launch-cover-scrim"></div>
    {#if postWatchStep === 'none'}
      <div class="tv-launch-spinner-wrap" aria-live="polite">
        <div class="cinema-spinner" aria-label="Loading"></div>
      </div>
    {/if}
  </div>
{:else}
  <div
    bind:this={containerEl}
    class="cinema-player-root"
    role="dialog"
    aria-modal="true"
    aria-label={displayTitle()}
  >
    {#if loading}
      <div class="stage-cover-splash">
        {#if splashCoverUrl}
          <img src={splashCoverUrl} alt={titleHint || displayTitle()} class="tv-launch-cover-img" />
        {/if}
        <div class="tv-launch-cover-scrim"></div>
        <div class="tv-launch-spinner-wrap">
          <div class="cinema-spinner" aria-label="Loading"></div>
        </div>
      </div>
    {:else if errorMsg}
      <div class="cinema-error-box">
        <p style="margin:0;">{errorMsg}</p>
        <div style="display:flex;gap:0.5rem;justify-content:center;flex-wrap:wrap;">
          <button type="button" class="player-btn player-btn-primary" onclick={() => void loadStream()}>
            Retry
          </button>
          <button
            type="button"
            class="player-btn"
            onclick={() => selectQuality(selectedQuality === 'original' ? '1080p' : 'original')}
          >
            {selectedQuality === 'original' ? 'Switch to 1080p HLS' : 'Switch to Original'}
          </button>
          <button type="button" class="player-btn" onclick={() => void closePlayer()}>
            Exit
          </button>
        </div>
      </div>
    {:else if nativeHandedOff}
      <div class="cinema-error-box" style="color:#e2e8f0;">
        <h3 style="margin:0;">Playing in Native TV Player</h3>
        <button type="button" class="player-btn player-btn-primary" onclick={() => void closePlayer()}>
          Return to Library
        </button>
      </div>
    {:else}
      <!-- Full-bleed video canvas: ZERO center-screen overlays or scrims -->
      <!-- svelte-ignore a11y_media_has_caption -->
      <video
        bind:this={videoEl}
        class="cinema-video"
        playsinline
        crossorigin="anonymous"
        onclick={() => {
          if (optionsOpen) {
            closeOptionsDrawer();
          } else {
            togglePlayPause();
          }
        }}
        onloadeddata={() => (videoHasFrame = true)}
        onplaying={() => {
          playing = true;
          videoHasFrame = true;
        }}
        onplay={() => (playing = true)}
        onpause={() => {
          playing = false;
          void saveProgress(true);
        }}
        ontimeupdate={() => {
          if (!videoEl) return;
          currentTime = videoEl.currentTime;
          if (Number.isFinite(videoEl.duration) && videoEl.duration > 0) {
            duration = videoEl.duration;
            if (upNext && onPlayNext && !upNextDismissed && !showNextOverlay && duration > 60) {
              const trigger =
                upNextTriggerSec > 0
                  ? upNextTriggerSec
                  : markers?.has_post_credits
                    ? duration - 3
                    : markers?.credits_start_sec && markers.credits_start_sec > 0
                      ? markers.credits_start_sec
                      : duration - 20;
              if (currentTime >= trigger) {
                startUpNextOverlay();
              }
            }
          }
        }}
        onended={() => {
          void saveProgress(true);
          const dur =
            videoEl && Number.isFinite(videoEl.duration) && videoEl.duration > 0
              ? videoEl.duration
              : info?.item?.duration_sec || duration;
          if (upNext && onPlayNext && !upNextDismissed) {
            startUpNextOverlay();
            return;
          }
          triggerPostWatchFlow({ position_sec: dur, duration_sec: dur, completed: true });
        }}
      >
        {#if info}
          {#each info.subtitle_tracks as sub, idx (sub.index)}
            <track
              kind="subtitles"
              src={sub.url}
              srclang={sub.language || 'en'}
              label={sub.label}
              default={idx === selectedSub}
            />
          {/each}
        {/if}
      </video>

      {#if !videoHasFrame && !errorMsg}
        <div class="stage-cover-splash" style="pointer-events:none;">
          {#if splashCoverUrl}
            <img src={splashCoverUrl} alt={titleHint || displayTitle()} class="tv-launch-cover-img" />
          {/if}
          <div class="tv-launch-cover-scrim"></div>
          <div class="tv-launch-spinner-wrap">
            <div class="cinema-spinner" aria-label="Loading"></div>
          </div>
        </div>
      {/if}

      <!-- TOP EDGE BAR: flush to top, slim translucent gradient, ZERO center clutter -->
      {#if showTopBar && info}
        <header class="edge-top-bar" aria-label="Now playing">
          <div class="edge-top-left">
            {#if miniPosterUrl}
              <img src={miniPosterUrl} alt="" class="edge-mini-poster" />
            {/if}
            <div class="edge-title-cluster">
              <span class="edge-title">{displayTitle()}</span>
              <div class="edge-meta-pills">
                {#if info.item.certification}
                  <span class="edge-rating-pill">{info.item.certification}</span>
                {/if}
                {#if info.item.vote_average > 0}
                  <span class="edge-score-pill">★ {info.item.vote_average.toFixed(1)}</span>
                {/if}
              </div>
            </div>
          </div>
          <div class="edge-top-right" title="Total duration" aria-label="Total duration">
            {formatClockTime(safeDuration)}
          </div>
        </header>
      {/if}

      <!-- Floating Skip Intro button (0021) -->
      {#if showSkipIntro}
        <button
          type="button"
          class="skip-intro-btn"
          class:raised={showBottomBar}
          data-tv-focusable
          onclick={skipIntroNow}
        >
          Skip Intro ⏭
        </button>
      {/if}

      <!-- Post-Credit Scene Detected Banner (0021) -->
      {#if showPostCreditBanner}
        <div class="post-credit-banner" class:raised={showBottomBar} role="status">
          <div class="post-credit-badge">Post-Credit Scene Detected — Keep Watching</div>
          {#if nextPostCreditScene}
            <button
              type="button"
              class="player-btn player-btn-primary"
              onclick={skipToNextPostCredit}
            >
              Skip to {nextPostCreditScene.label || 'Post-Credit Scene'} ⏭
            </button>
          {/if}
        </div>
      {/if}

      <!-- Smart Auto-Play Next Overlay (0021) -->
      {#if showNextOverlay && upNext && onPlayNext}
        <div class="next-ep-card" role="dialog" aria-label="Up Next">
          <div class="next-ep-row">
            {#if upNext.poster_url}
              <img
                src={tmdbImageUrl(upNext.poster_url, 'w185', tvToken)}
                alt={upNext.title}
                class="next-ep-poster"
              />
            {/if}
            <div style="display:flex;flex-direction:column;gap:0.25rem;min-width:0;flex:1;">
              <div style="display:flex;align-items:center;gap:0.4rem;flex-wrap:wrap;">
                <span class="next-reason-pill">{upNext.reason}</span>
                <span class="next-countdown-pill">Play in {upNextCountdown}s</span>
              </div>
              <strong style="font-size:0.98rem;line-height:1.25;">{upNext.title}</strong>
              {#if upNext.subtitle}
                <span style="font-size:0.8rem;color:#94a3b8;">{upNext.subtitle}</span>
              {/if}
            </div>
          </div>
          <div style="display:flex;gap:0.45rem;margin-top:0.4rem;">
            <button
              type="button"
              class="player-btn player-btn-primary"
              data-tv-focusable
              onclick={triggerPlayUpNext}
            >
              Continue / Play Now
            </button>
            <button
              type="button"
              class="player-btn"
              data-tv-focusable
              onclick={cancelUpNextOverlay}
            >
              Stop
            </button>
          </div>
        </div>
      {/if}

      <!-- PLAYBACK OPTIONS DRAWER (Arrow Down): sleek translucent bottom drawer -->
      {#if optionsOpen && info}
        <section class="options-drawer" aria-label="Playback options">
          {#each drawerRows as row, rIdx (row.id)}
            <div class="options-row" class:row-focused={optionsRowIdx === rIdx}>
              <span class="options-row-label">{row.label}</span>
              <div class="options-chips">
                {#each row.items as item, cIdx (item.key)}
                  <button
                    type="button"
                    class="option-chip"
                    class:is-active={item.active}
                    class:is-focused={optionsRowIdx === rIdx && optionsColIdx === cIdx}
                    onclick={() => {
                      optionsRowIdx = rIdx;
                      optionsColIdx = cIdx;
                      item.onSelect();
                    }}
                  >
                    {item.label}
                  </button>
                {/each}
              </div>
            </div>
          {/each}
          {#if castStatus}
            <div class="options-status-msg">{castStatus}</div>
          {/if}
        </section>
      {/if}

      <!-- BOTTOM EDGE BAR: Elapsed | Tracking Play/Pause Progress Bar | -Remaining -->
      {#if showBottomBar && info}
        <footer class="edge-bottom-bar" aria-label="Playback progress">
          <span class="edge-time edge-time-left" title="Time played" aria-label="Time played">
            {formatClockTime(displayTime)}
          </span>

          <div
            bind:this={trackEl}
            class="edge-track-wrap"
            role="slider"
            tabindex="-1"
            aria-label="Seek timeline"
            aria-valuemin={0}
            aria-valuemax={Math.floor(safeDuration)}
            aria-valuenow={Math.floor(displayTime)}
            onpointerdown={handleTrackPointerDown}
            onpointermove={handleTrackPointerMove}
            onpointerup={handleTrackPointerUp}
          >
            <div class="edge-track-rail">
              <div class="edge-track-fill" style="width:{progressPct}%;"></div>
            </div>

            <!-- Tracking Play/Pause glyph positioned directly along the bar -->
            <div class="edge-track-marker" style="left:{progressPct}%;">
              {#if scrubHolding && scrubDir === -1}
                <span class="scrub-speed-badge">« {scrubStepSec}s</span>
              {/if}
              <span class="track-play-badge" aria-hidden="true">
                {playing ? '❚❚' : '▶'}
              </span>
              {#if scrubHolding && scrubDir === 1}
                <span class="scrub-speed-badge">» {scrubStepSec}s</span>
              {/if}
            </div>
          </div>

          <span class="edge-time edge-time-right" title="Time remaining" aria-label="Time remaining">
            -{formatClockTime(remainingTime)}
          </span>
        </footer>
      {/if}
    {/if}
  </div>
{/if}

{#if postWatchStep !== 'none' && info?.item}
  <div class="post-watch-backdrop" role="dialog" aria-modal="true" aria-label="Post-watch options">
    <div class="post-watch-card">
      {#if postWatchStep === 'keep'}
        <h3 style="margin:0;font-size:1.2rem;">
          Keep this {info.item.media_type === 'tv' ? 'episode' : 'movie'}?
        </h3>
        <p style="margin:0;color:#cbd5e1;font-size:0.9rem;line-height:1.45;">
          <strong>{displayTitle()}</strong>
          {#if info.item.size_bytes > 0}
            <span style="color:#94a3b8;"> ({formatBytes(info.item.size_bytes)})</span>
          {/if}
        </p>
        <div class="post-watch-actions">
          <button
            type="button"
            class="player-btn player-btn-primary"
            disabled={postWatchBusy}
            data-tv-focusable
            onclick={() => void handlePostWatchKeep(true)}
          >
            Keep {info.item.media_type === 'tv' ? 'Episode' : 'Movie'}
          </button>
          <button
            type="button"
            class="player-btn player-btn-danger"
            disabled={postWatchBusy}
            data-tv-focusable
            onclick={() => void handlePostWatchKeep(false)}
          >
            {postWatchBusy ? 'Deleting…' : `Delete ${info.item.media_type === 'tv' ? 'Episode' : 'Movie'}`}
          </button>
        </div>
      {:else if postWatchStep === 'monitor'}
        <h3 style="margin:0;font-size:1.2rem;">
          {isFirstEpisode ? `Monitor ${info.item.title}?` : `Monitor remaining & future episodes?`}
        </h3>
        <div class="post-watch-actions">
          <button
            type="button"
            class="player-btn player-btn-primary"
            disabled={postWatchBusy}
            data-tv-focusable
            onclick={() => void handlePostWatchMonitor('monitor')}
          >
            {postWatchBusy ? 'Saving…' : 'Monitor'}
          </button>
          <button
            type="button"
            class="player-btn"
            disabled={postWatchBusy}
            data-tv-focusable
            onclick={() => void handlePostWatchMonitor('save')}
          >
            Save for Later
          </button>
          <button
            type="button"
            class="player-btn"
            disabled={postWatchBusy}
            data-tv-focusable
            onclick={() => void handlePostWatchMonitor('skip')}
          >
            Not Now
          </button>
        </div>
      {/if}
    </div>
  </div>
{/if}

<style>
  .tv-launch-cover {
    position: fixed;
    inset: 0;
    z-index: 90;
    background: #000;
    overflow: hidden;
  }

  .tv-launch-cover-img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
    opacity: 0.72;
  }

  .tv-launch-cover-scrim {
    position: absolute;
    inset: 0;
    background: radial-gradient(circle at center, rgba(0, 0, 0, 0.25), rgba(0, 0, 0, 0.8));
  }

  .stage-cover-splash {
    position: absolute;
    inset: 0;
    z-index: 5;
    background: #000;
    overflow: hidden;
  }

  .tv-launch-spinner-wrap {
    position: absolute;
    inset: 0;
    display: grid;
    place-items: center;
    z-index: 6;
  }

  .cinema-spinner {
    width: 54px;
    height: 54px;
    border-radius: 50%;
    border: 4px solid rgba(255, 255, 255, 0.2);
    border-top-color: var(--tv-accent, #a78bfa);
    animation: cinema-spin 0.8s linear infinite;
  }

  @keyframes cinema-spin {
    to {
      transform: rotate(360deg);
    }
  }

  .cinema-player-root {
    position: fixed;
    inset: 0;
    z-index: 90;
    background: #000;
    color: #f8fafc;
    overflow: hidden;
    user-select: none;
  }

  .cinema-video {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: contain;
    background: #000;
    cursor: pointer;
  }

  .cinema-error-box {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 0.85rem;
    padding: 1.5rem;
    text-align: center;
    color: #fca5a5;
  }

  /* TOP EDGE BAR — flush to top, slim translucent gradient, ZERO center intrusion */
  .edge-top-bar {
    position: absolute;
    top: 0;
    left: 0;
    right: 0;
    z-index: 15;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    padding: 0.75rem 1.4rem 1.6rem;
    background: linear-gradient(180deg, rgba(4, 7, 15, 0.88) 0%, rgba(4, 7, 15, 0.5) 62%, rgba(4, 7, 15, 0) 100%);
    pointer-events: none;
  }

  .edge-top-left {
    display: flex;
    align-items: center;
    gap: 0.75rem;
    min-width: 0;
    flex: 1;
  }

  .edge-mini-poster {
    width: 34px;
    height: 51px;
    object-fit: cover;
    border-radius: 5px;
    flex-shrink: 0;
    box-shadow: 0 4px 12px rgba(0, 0, 0, 0.65);
  }

  .edge-title-cluster {
    display: flex;
    align-items: center;
    gap: 0.65rem;
    min-width: 0;
    flex-wrap: wrap;
  }

  .edge-title {
    font-size: 1.08rem;
    font-weight: 700;
    color: #f8fafc;
    letter-spacing: -0.01em;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    max-width: min(56vw, 680px);
    text-shadow: 0 2px 10px rgba(0, 0, 0, 0.75);
  }

  .edge-meta-pills {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    flex-shrink: 0;
  }

  .edge-rating-pill {
    font-size: 0.72rem;
    font-weight: 700;
    letter-spacing: 0.04em;
    padding: 0.14rem 0.48rem;
    border-radius: 5px;
    background: rgba(255, 255, 255, 0.16);
    border: 1px solid rgba(255, 255, 255, 0.34);
    color: #f8fafc;
  }

  .edge-score-pill {
    font-size: 0.74rem;
    font-weight: 700;
    padding: 0.14rem 0.5rem;
    border-radius: 5px;
    background: rgba(245, 158, 11, 0.24);
    border: 1px solid rgba(245, 158, 11, 0.48);
    color: #fde68a;
    font-variant-numeric: tabular-nums;
  }

  .edge-top-right {
    font-size: 0.94rem;
    font-weight: 700;
    color: #e2e8f0;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    flex-shrink: 0;
    text-shadow: 0 2px 10px rgba(0, 0, 0, 0.75);
  }

  /* BOTTOM EDGE BAR — flush to bottom, elapsed | tracking progress bar | -remaining */
  .edge-bottom-bar {
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    z-index: 16;
    display: flex;
    align-items: center;
    gap: 0.9rem;
    padding: 1.5rem 1.4rem 0.85rem;
    background: linear-gradient(0deg, rgba(4, 7, 15, 0.9) 0%, rgba(4, 7, 15, 0.52) 60%, rgba(4, 7, 15, 0) 100%);
  }

  .edge-time {
    font-size: 0.86rem;
    font-weight: 700;
    color: #f1f5f9;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    min-width: 62px;
    text-shadow: 0 1px 8px rgba(0, 0, 0, 0.85);
  }

  .edge-time-left {
    text-align: left;
  }

  .edge-time-right {
    text-align: right;
    color: #cbd5e1;
  }

  .edge-track-wrap {
    position: relative;
    flex: 1;
    height: 30px;
    display: flex;
    align-items: center;
    cursor: pointer;
    touch-action: none;
  }

  .edge-track-rail {
    position: relative;
    width: 100%;
    height: 5px;
    border-radius: 999px;
    background: rgba(255, 255, 255, 0.26);
    overflow: hidden;
  }

  .edge-track-fill {
    height: 100%;
    border-radius: 999px;
    background: var(--tv-accent, #7c3aed);
    transition: width 80ms linear;
  }

  .edge-track-marker {
    position: absolute;
    top: 50%;
    transform: translate(-50%, -50%);
    display: flex;
    align-items: center;
    gap: 0.35rem;
    pointer-events: none;
    transition: left 80ms linear;
  }

  .track-play-badge {
    width: 26px;
    height: 26px;
    border-radius: 999px;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
    font-size: 0.68rem;
    font-weight: 900;
    display: grid;
    place-items: center;
    box-shadow: 0 2px 12px rgba(0, 0, 0, 0.75);
    line-height: 1;
  }

  .scrub-speed-badge {
    padding: 0.14rem 0.48rem;
    border-radius: 999px;
    background: rgba(4, 7, 15, 0.92);
    border: 1px solid rgba(255, 255, 255, 0.32);
    color: #fde68a;
    font-size: 0.74rem;
    font-weight: 800;
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    box-shadow: 0 4px 12px rgba(0, 0, 0, 0.65);
  }

  /* PLAYBACK OPTIONS DRAWER — translucent bottom panel triggered by Arrow Down */
  .options-drawer {
    position: absolute;
    left: 1.4rem;
    right: 1.4rem;
    bottom: 3.7rem;
    z-index: 22;
    padding: 0.85rem 1.05rem;
    border-radius: 14px;
    background: rgba(7, 11, 22, 0.92);
    border: 1px solid rgba(255, 255, 255, 0.16);
    backdrop-filter: blur(12px);
    display: flex;
    flex-direction: column;
    gap: 0.55rem;
    box-shadow: 0 18px 48px rgba(0, 0, 0, 0.72);
  }

  .options-row {
    display: flex;
    align-items: center;
    gap: 0.85rem;
    padding: 0.28rem 0.4rem;
    border-radius: 10px;
    transition: background-color 120ms ease;
  }

  .options-row.row-focused {
    background: rgba(255, 255, 255, 0.06);
  }

  .options-row-label {
    font-size: 0.76rem;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: #94a3b8;
    min-width: 118px;
    flex-shrink: 0;
  }

  .options-row.row-focused .options-row-label {
    color: #f8fafc;
  }

  .options-chips {
    display: flex;
    align-items: center;
    gap: 0.4rem;
    flex-wrap: wrap;
    min-width: 0;
  }

  .option-chip {
    border: 1px solid rgba(255, 255, 255, 0.18);
    background: rgba(18, 22, 34, 0.88);
    color: #e2e8f0;
    border-radius: 999px;
    padding: 0.28rem 0.78rem;
    font: inherit;
    font-size: 0.8rem;
    font-weight: 600;
    cursor: pointer;
    transition: background-color 120ms ease, border-color 120ms ease, transform 120ms ease;
  }

  .option-chip.is-active {
    border-color: var(--tv-accent, #7c3aed);
    background: color-mix(in srgb, var(--tv-accent, #7c3aed) 30%, #0b1120);
    color: #ffffff;
  }

  .option-chip:hover,
  .option-chip.is-focused {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    border-color: var(--tv-accent, #7c3aed);
    color: #ffffff;
    transform: scale(1.03);
  }

  .options-status-msg {
    font-size: 0.78rem;
    color: #38bdf8;
    padding-left: 0.4rem;
  }

  .player-btn {
    background: #121622;
    color: #ffffff;
    border: 0;
    border-radius: 10px;
    padding: 0.48rem 0.95rem;
    font: inherit;
    font-size: 0.86rem;
    font-weight: 600;
    cursor: pointer;
    transition: background-color 140ms ease, transform 140ms ease;
  }

  .player-btn:hover,
  .player-btn:focus,
  .player-btn:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .player-btn-primary {
    background: #1a2030;
    color: #ffffff;
  }

  .next-ep-card {
    position: absolute;
    right: 1.4rem;
    bottom: 2.2rem;
    z-index: 25;
    background: rgba(11, 17, 32, 0.95);
    border: 1px solid rgba(124, 58, 237, 0.72);
    border-radius: 16px;
    padding: 0.95rem 1.05rem;
    width: min(390px, calc(100vw - 2.8rem));
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
    box-shadow: 0 22px 52px rgba(0, 0, 0, 0.72);
    backdrop-filter: blur(8px);
  }

  .next-ep-row {
    display: flex;
    gap: 0.75rem;
    align-items: center;
  }

  .next-ep-poster {
    width: 62px;
    aspect-ratio: 2 / 3;
    object-fit: cover;
    border-radius: 8px;
    flex-shrink: 0;
  }

  .next-reason-pill {
    font-size: 0.7rem;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    padding: 0.14rem 0.5rem;
    border-radius: 999px;
    background: rgba(124, 58, 237, 0.32);
    color: #ddd6fe;
    font-weight: 700;
  }

  .next-countdown-pill {
    font-size: 0.74rem;
    padding: 0.14rem 0.5rem;
    border-radius: 999px;
    background: rgba(245, 158, 11, 0.25);
    color: #fde68a;
    font-weight: 700;
    font-variant-numeric: tabular-nums;
  }

  .skip-intro-btn {
    position: absolute;
    right: 1.5rem;
    bottom: 2.25rem;
    z-index: 18;
    padding: 0.58rem 1.1rem;
    border-radius: 12px;
    border: 1px solid rgba(255, 255, 255, 0.45);
    background: rgba(11, 17, 32, 0.88);
    color: #ffffff;
    font: inherit;
    font-size: 0.92rem;
    font-weight: 700;
    cursor: pointer;
    box-shadow: 0 12px 30px rgba(0, 0, 0, 0.55);
    transition: bottom 150ms ease, background-color 140ms ease;
  }

  .skip-intro-btn.raised {
    bottom: 4.5rem;
  }

  .skip-intro-btn:hover,
  .skip-intro-btn:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    border-color: var(--tv-accent, #7c3aed);
  }

  .post-credit-banner {
    position: absolute;
    left: 50%;
    transform: translateX(-50%);
    bottom: 2rem;
    z-index: 18;
    display: flex;
    align-items: center;
    gap: 0.65rem;
    flex-wrap: wrap;
    justify-content: center;
    padding: 0.6rem 0.95rem;
    border-radius: 14px;
    background: rgba(11, 17, 32, 0.92);
    border: 1px solid rgba(245, 158, 11, 0.65);
    box-shadow: 0 14px 36px rgba(0, 0, 0, 0.65);
    transition: bottom 150ms ease;
  }

  .post-credit-banner.raised {
    bottom: 4.5rem;
  }

  .post-credit-badge {
    font-size: 0.86rem;
    font-weight: 700;
    color: #fde68a;
  }

  .post-watch-backdrop {
    position: fixed;
    inset: 0;
    z-index: 150;
    background: rgba(2, 6, 23, 0.84);
    backdrop-filter: blur(8px);
    display: grid;
    place-items: center;
    padding: 1rem;
  }

  .post-watch-card {
    width: min(460px, 94vw);
    background: #0b1120;
    color: #f8fafc;
    border: 1px solid rgba(124, 58, 237, 0.6);
    border-radius: 18px;
    padding: 1.35rem 1.4rem;
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
    box-shadow: 0 24px 64px rgba(0, 0, 0, 0.72);
  }

  .post-watch-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
    padding-top: 0.2rem;
  }

  .player-btn-danger {
    background: #05070d;
    border: 1px solid rgba(255, 255, 255, 0.4);
    color: #ffffff;
  }

  .player-btn-danger:hover,
  .player-btn-danger:focus,
  .player-btn-danger:focus-visible {
    background: var(--tv-accent, #7c3aed);
    border-color: var(--tv-accent, #7c3aed);
    color: #ffffff;
    box-shadow: 0 0 0 3px var(--tv-accent, #7c3aed), 0 0 18px color-mix(in srgb, var(--tv-accent, #7c3aed) 60%, transparent);
  }

  @media (max-width: 720px) {
    .edge-top-bar {
      padding: 0.6rem 0.85rem 1.2rem;
    }
    .edge-bottom-bar {
      padding: 1.2rem 0.85rem 0.7rem;
      gap: 0.55rem;
    }
    .options-drawer {
      left: 0.7rem;
      right: 0.7rem;
      bottom: 3.4rem;
      padding: 0.7rem 0.75rem;
    }
    .options-row {
      flex-direction: column;
      align-items: flex-start;
      gap: 0.35rem;
    }
    .options-row-label {
      min-width: 0;
    }
  }
</style>
