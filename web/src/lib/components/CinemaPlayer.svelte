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
  let info = $state<StreamInfo | null>(null);
  let loading = $state(true);
  let errorMsg = $state('');

  let mode = $state<'direct' | 'hls'>('hls');
  let selectedAudio = $state(0);
  let selectedSub = $state(-1);
  let playbackRate = $state(1);

  let playing = $state(false);
  let stepMode = $state(false);
  let videoHasFrame = $state(false);
  let currentTime = $state(0);
  let duration = $state(0);
  let muted = $state(false);
  let airPlaySupported = $state(false);
  let castReady = $state(false);
  let castStatus = $state('');
  let nativeHandedOff = $state(false);
  let isNativeTVApp = $state(false);
  let showNextOverlay = $state(false);
  let upNext = $state<UpNextRecommendation | null>(null);
  let markers = $state<MediaMarkers | null>(null);
  let upNextTriggerSec = $state(0);
  let upNextCountdown = $state(15);
  let upNextDismissed = $state(false);
  let upNextTimer: number | null = null;

  const showSkipIntro = $derived(
    Boolean(
      !stepMode &&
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
      !stepMode &&
        markers?.has_post_credits &&
        markers.credits_start_sec > 0 &&
        currentTime >= markers.credits_start_sec &&
        !showNextOverlay &&
        (nextPostCreditScene !== null ||
          (markers.post_credit_scenes?.length || 0) === 0 ||
          currentTime < Math.max(...(markers.post_credit_scenes || []).map((s) => s.end_sec), 0))
    )
  );

  function stopUpNextCountdown() {
    if (upNextTimer !== null) {
      window.clearInterval(upNextTimer);
      upNextTimer = null;
    }
  }

  function startUpNextOverlay() {
    if (!upNext || !onPlayNext || showNextOverlay || upNextDismissed) return;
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

  // Unified Post-Watch Prompts: Keep/Delete file -> Monitor remaining/future episodes (if not already monitored)
  let postWatchStep = $state<'none' | 'keep' | 'monitor'>('none');
  let postWatchBusy = $state(false);
  let lastWatchSample = $state<{ position_sec: number; duration_sec: number; completed: boolean } | null>(null);

  // Restrict post-playback Keep/Delete prompt STRICTLY to last 10% of runtime or completed playback
  function reachedLastTenPercent(posSec: number, durSec: number, completed = false): boolean {
    if (completed) return true;
    if (!Number.isFinite(durSec) || durSec <= 0 || !Number.isFinite(posSec) || posSec < 0) return false;
    return posSec >= durSec * 0.9;
  }
  let seriesAlreadyMonitored = $state(false);
  let seriesHasIncomplete = $state(false);
  let seriesSeasonNums = $state<number[]>([]);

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

  const splashCoverUrl = $derived(
    tmdbImageUrl(
      info?.item?.backdrop_url || info?.item?.poster_url || coverUrl || '',
      'w780',
      tvToken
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

  const remainingTime = $derived(
    Math.max(0, (Number.isFinite(duration) && duration > 0 ? duration : 0) - currentTime)
  );

  function displayTitle(): string {
    if (!info) return 'Cinema Player';
    const it = info.item;
    if (it.media_type === 'tv' && it.season_number && it.episode_number) {
      const code = `S${String(it.season_number).padStart(2, '0')}E${String(it.episode_number).padStart(2, '0')}`;
      return `${it.title} · ${code}${it.episode_title ? ` — ${it.episode_title}` : ''}`;
    }
    return `${it.title}${it.year ? ` (${it.year})` : ''}`;
  }

  function currentStreamURL(): string {
    if (!info) return '';
    if (mode === 'direct') {
      return info.direct_play_url;
    }
    const sep = info.hls_url.includes('?') ? '&' : '?';
    return `${info.hls_url}${sep}audio=${selectedAudio}`;
  }

  async function saveProgress(force = false) {
    if (!info) return;
    const pos = videoEl ? videoEl.currentTime : currentTime;
    const dur = videoEl && Number.isFinite(videoEl.duration) && videoEl.duration > 0 ? videoEl.duration : info.item.duration_sec || duration;
    if (!force && Math.abs(pos - lastSavedSec) < 5) return;
    lastSavedSec = pos;
    try {
      const res = await fetchJSON<{ progress?: WatchProgress }>(`/api/watch-progress/${encodeURIComponent(info.item.id)}`, {
        method: 'PUT',
        body: JSON.stringify({
          viewer_id: viewerId || undefined,
          position_sec: Math.floor(pos),
          duration_sec: Math.floor(dur || 0),
          audio_track: selectedAudio,
          subtitle_track: selectedSub
        })
      });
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

  function attachVideoSource(resumeAt?: number) {
    if (!videoEl || !info) return;
    destroyHls();
    const src = currentStreamURL();
    const seekTarget =
      resumeAt ??
      (startFromZero
        ? 0
        : info.progress && !info.progress.completed
          ? info.progress.position_sec
          : 0);

    const onLoaded = () => {
      if (!videoEl) return;
      if (seekTarget > 5 && Number.isFinite(videoEl.duration) && seekTarget < videoEl.duration - 15) {
        videoEl.currentTime = seekTarget;
      }
      videoEl.playbackRate = playbackRate;
      applySubtitleSelection();
      void videoEl.play().catch(() => {});
    };

    if (mode === 'direct') {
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
          errorMsg = `Playback interrupted (${data.details}). Try switching between HLS and Direct Play.`;
        }
      });
    } else {
      // Fallback to direct
      mode = 'direct';
      videoEl.src = info.direct_play_url;
      videoEl.addEventListener('loadedmetadata', onLoaded, { once: true });
      videoEl.load();
    }
  }

  function applySubtitleSelection() {
    if (!videoEl) return;
    const tracks = videoEl.textTracks;
    for (let i = 0; i < tracks.length; i++) {
      const track = tracks[i];
      track.mode = i === selectedSub ? 'showing' : 'disabled';
    }
  }

  function switchAudioTrack(idx: number) {
    selectedAudio = idx;
    mode = 'hls';
    const cur = videoEl ? videoEl.currentTime : 0;
    attachVideoSource(cur);
  }

  function switchStreamMode(next: 'direct' | 'hls') {
    if (mode === next) return;
    mode = next;
    const cur = videoEl ? videoEl.currentTime : 0;
    attachVideoSource(cur);
  }

  function togglePlay() {
    if (!videoEl) return;
    if (videoEl.paused) {
      void videoEl.play().catch(() => {});
    } else {
      videoEl.pause();
      void saveProgress(true);
    }
  }

  function enterStepMode() {
    stepMode = true;
    if (videoEl && !videoEl.paused) {
      videoEl.pause();
      void saveProgress(true);
    }
  }

  function exitStepMode(resumePlay: boolean) {
    stepMode = false;
    if (resumePlay && videoEl) {
      void videoEl.play().catch(() => {});
    }
  }

  function skipBy(delta: number) {
    if (!videoEl) return;
    const target = Math.max(0, Math.min(videoEl.duration || Infinity, videoEl.currentTime + delta));
    videoEl.currentTime = target;
    currentTime = target;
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
      const chromeObj = w.chrome as {
        cast?: {
          media?: {
            MediaInfo: new (url: string, contentType: string) => Record<string, unknown>;
            GenericMediaMetadata: new () => Record<string, unknown>;
            LoadRequest: new (mediaInfo: Record<string, unknown>) => Record<string, unknown>;
          };
        };
      } | undefined;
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

      const castUrl = absUrl(mode === 'direct' ? info.direct_play_url : currentStreamURL());
      const contentType = mode === 'direct' ? 'video/mp4' : 'application/x-mpegURL';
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
    // Retry once after Android Activity transition completes so WebView focus always sticks on TV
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
    // When Post-Watch dialog is open, handle D-pad / keyboard strictly inside the dialog!
    if (postWatchStep !== 'none') {
      const btns = Array.from(
        document.querySelectorAll<HTMLElement>('.post-watch-card [data-tv-focusable]:not([disabled])')
      );
      const active = document.activeElement as HTMLElement | null;
      const idx = active ? btns.indexOf(active) : -1;

      // Step-Through Mode: Right = +1.0s, Left = -0.5s with ZERO UI overlays!
    if (stepMode) {
      if (e.key === 'ArrowRight') {
        e.preventDefault();
        if (videoEl && !videoEl.paused) videoEl.pause();
        skipBy(1.0);
        return;
      }
      if (e.key === 'ArrowLeft') {
        e.preventDefault();
        if (videoEl && !videoEl.paused) videoEl.pause();
        skipBy(-0.5);
        return;
      }
      if (e.key === ' ' || e.key === 'Enter' || e.key === 'k') {
        e.preventDefault();
        exitStepMode(true);
        return;
      }
      if (e.key === 'Escape' || e.key === 'Backspace' || e.key === 'ArrowUp' || e.key === 'ArrowDown') {
        e.preventDefault();
        exitStepMode(false);
        return;
      }
      return;
    }

    if (e.key === 'Escape' || e.key === 'Backspace') {
        e.preventDefault();
        void finishAndClose();
        return;
      }
      if (e.key === 'ArrowRight' || e.key === 'ArrowDown') {
        e.preventDefault();
        if (btns.length > 0) {
          const next = idx >= 0 ? (idx + 1) % btns.length : 0;
          btns[next].focus({ preventScroll: true });
        }
        return;
      }
      if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') {
        e.preventDefault();
        if (btns.length > 0) {
          const prev = idx > 0 ? idx - 1 : btns.length - 1;
          btns[prev].focus({ preventScroll: true });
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

    // Step-Through Mode: Right = +1.0s, Left = -0.5s with ZERO UI overlays!
    if (stepMode) {
      if (e.key === 'ArrowRight') {
        e.preventDefault();
        if (videoEl && !videoEl.paused) videoEl.pause();
        skipBy(1.0);
        return;
      }
      if (e.key === 'ArrowLeft') {
        e.preventDefault();
        if (videoEl && !videoEl.paused) videoEl.pause();
        skipBy(-0.5);
        return;
      }
      if (e.key === ' ' || e.key === 'Enter' || e.key === 'k') {
        e.preventDefault();
        exitStepMode(true);
        return;
      }
      if (e.key === 'Escape' || e.key === 'Backspace' || e.key === 'ArrowUp' || e.key === 'ArrowDown') {
        e.preventDefault();
        exitStepMode(false);
        return;
      }
      return;
    }

    if (e.key === 'Escape' || e.key === 'Backspace') {
      if ((e.target as HTMLElement)?.tagName === 'SELECT') return;
      if (showNextOverlay) {
        e.preventDefault();
        cancelUpNextOverlay();
        return;
      }
      e.preventDefault();
      void closePlayer();
    } else if (e.key === ' ' || e.key === 'k') {
      e.preventDefault();
      togglePlay();
    } else if (e.key === 'ArrowLeft') {
      e.preventDefault();
      skipBy(-10);
    } else if (e.key === 'ArrowRight') {
      e.preventDefault();
      skipBy(30);
    } else if (e.key === 'f' || e.key === 'F') {
      e.preventDefault();
      toggleFullscreen();
    }
  }

  async function finishAndClose() {
    postWatchStep = 'none';
    destroyHls();
    // Native TV PlayerActivity already synced exact watch progress & completed state;
    // never overwrite it with WebView's 0:00 or block closing!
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
    const pos =
      sample?.position_sec ??
      (videoEl ? videoEl.currentTime : currentTime);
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
      // fallback for older servers if needed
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
      mode = data.prefer_direct ? 'direct' : 'hls';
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
          seasons?: { season_number: number; owned_count: number; missing_count: number; upcoming_count?: number; total_count: number }[];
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

      // If Watch Again / Play from Beginning was selected, reset stored watch_progress cleanly to 0:00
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

      // Native Hybrid APK / desktop mpv bridge handoff
      const bridge = (window as unknown as { MediaTVBridge?: MediaTVBridge }).MediaTVBridge;
      if (bridge?.play) {
        isNativeTVApp = true;
        const resumeSec = resolvedResumeSec;
        const headersJson = JSON.stringify(authHeaders());
        const subsJson = '[]';
        // Direct Play <=1080p H.264/HEVC natively on Chromecast HD hardware decoder (0% QuickSync);
        // use Intel QSV 1080p VOD HLS only when >1080p (4K exceeds Chromecast HD's 1920x1088 hardware decoder limit).
        const itemW = data.item.width || 0;
        const itemH = data.item.height || 0;
        const vc = (data.item.video_codec || '').toLowerCase();
        const canNativeDirect =
          itemW <= 1920 &&
          itemH <= 1088 &&
          (vc === 'h264' || vc === 'avc' || vc === 'hevc' || vc === 'h265' || vc === '');
        const playUrl = absUrl(canNativeDirect ? data.direct_play_url : currentStreamURL());
        const fullCover = splashCoverUrl ? absUrl(splashCoverUrl) : '';
        if (typeof bridge.playWithViewer === 'function') {
          bridge.playWithViewer(
            playUrl,
            displayTitle(),
            resumeSec,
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
            resumeSec,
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
            resumeSec,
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
      if (!nativeHandedOff) {
        if (document.hidden && playing) {
          void saveProgress(true);
        }
        return;
      }
      if (document.hidden) {
        sawHidden = true;
      } else if (sawHidden) {
        // User pressed Back or finished playback in native PlayerActivity.
        // Wait briefly for mediatv:playerclosed detail; if absent, fetch persisted watch_progress
        // and show Keep/Delete ONLY when within last 10% (position >= 90% or completed).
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
      if (!nativeHandedOff && playing) void saveProgress(true);
    };
    document.addEventListener('visibilitychange', onVisChange);
    window.addEventListener('mediatv:playerclosed', onNativeClosed);
    window.addEventListener('pagehide', onPageHide);

    // Save watch progress to Postgres every 1 minute (60s) during active playback
    const interval = window.setInterval(() => {
      if (playing) void saveProgress(true);
    }, 60_000);

    return () => {
      document.removeEventListener('visibilitychange', onVisChange);
      window.removeEventListener('mediatv:playerclosed', onNativeClosed);
      window.removeEventListener('pagehide', onPageHide);
      window.clearInterval(interval);
      stopUpNextCountdown();
      destroyHls();
    };
  });
</script>

<svelte:window onkeydown={handleKeydown} />

{#if isNativeTVApp && !errorMsg}
  <!-- Instant full-bleed cover art + spinning wheel while native TV playback launches -->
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
  class="cinema-player-backdrop"
  role="dialog"
  aria-modal="true"
  aria-label={displayTitle()}
>
  {#if !stepMode}
  <header class="cinema-player-topbar">
    <div style="min-width:0;">
      <strong style="font-size:1rem;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;display:block;">
        {displayTitle()}
      </strong>
      {#if info}
        <span style="font-size:0.76rem;color:#94a3b8;">
          {info.item.height && info.item.height >= 2000 ? '4K UHD' : info.item.height ? `${info.item.height}p` : 'HD'}
          {info.item.hdr ? ' · HDR' : ''}
          {info.item.video_codec ? ` · ${info.item.video_codec.toUpperCase()}` : ''}
          {info.item.audio_codec ? ` · ${info.item.audio_codec.toUpperCase()} ${info.item.audio_channels || 2}ch` : ''}
          · {mode === 'direct' ? 'Direct Play' : 'HLS Adaptive'}
        </span>
      {/if}
    </div>

    <div style="display:flex;gap:0.45rem;align-items:center;flex-wrap:wrap;">
      {#if airPlaySupported}
        <button type="button" class="player-btn" onclick={triggerAirPlay} title="Stream via AirPlay">
          AirPlay
        </button>
      {/if}
      <button
        type="button"
        class="player-btn"
        onclick={() => void startGoogleCast()}
        title={castReady ? 'Cast to Chromecast' : 'Cast via Chrome'}
      >
        Cast
      </button>
      <button type="button" class="player-btn" onclick={() => switchStreamMode(mode === 'direct' ? 'hls' : 'direct')}>
        {mode === 'direct' ? 'Use HLS' : 'Direct Play'}
      </button>
      <button type="button" class="player-btn" onclick={toggleFullscreen}>Fullscreen</button>
      <button type="button" class="player-btn player-btn-primary" onclick={() => void closePlayer()}>
        Close
      </button>
    </div>
  </header>
  {/if}

  <div class="cinema-player-stage">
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
      <div style="max-width:460px;text-align:center;color:#fca5a5;display:grid;gap:0.75rem;">
        <p style="margin:0;">{errorMsg}</p>
        <div style="display:flex;gap:0.5rem;justify-content:center;">
          <button type="button" class="player-btn player-btn-primary" onclick={() => void loadStream()}>
            Retry
          </button>
          <button type="button" class="player-btn" onclick={() => switchStreamMode(mode === 'direct' ? 'hls' : 'direct')}>
            Switch to {mode === 'direct' ? 'HLS' : 'Direct Play'}
          </button>
        </div>
      </div>
    {:else if nativeHandedOff}
      <div style="max-width:480px;text-align:center;color:#e2e8f0;display:grid;gap:0.75rem;">
        <h3 style="margin:0;">Playing in Native TV ExoPlayer</h3>
        <p style="margin:0;color:#94a3b8;font-size:0.9rem;">
          4K HDR / HEVC / EAC3 5.1 playback was handed off to the native Google TV player.
        </p>
        <div>
          <button type="button" class="player-btn player-btn-primary" onclick={() => void closePlayer()}>
            Return to Library
          </button>
        </div>
      </div>
    {:else}
      <!-- svelte-ignore a11y_media_has_caption -->
      <video
        bind:this={videoEl}
        class="cinema-video"
        playsinline
        crossorigin="anonymous"
        onclick={() => {
          if (stepMode) {
            exitStepMode(true);
          } else {
            togglePlay();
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

      {#if showSkipIntro}
        <button
          type="button"
          class="skip-intro-btn"
          data-tv-focusable
          onclick={skipIntroNow}
        >
          Skip Intro ⏭
        </button>
      {/if}

      {#if showPostCreditBanner}
        <div class="post-credit-banner" role="status">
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
    {/if}
  </div>

  {#if !loading && !nativeHandedOff && info && !stepMode}
    <footer class="cinema-player-controls">
      <div style="display:flex;align-items:center;gap:0.65rem;">
        <span
          style="font-size:0.78rem;color:#e2e8f0;font-weight:600;min-width:68px;font-variant-numeric:tabular-nums;"
          title="Time remaining"
          aria-label="Time remaining"
        >
          -{formatClockTime(remainingTime)}
        </span>
        <input
          type="range"
          min={0}
          max={Math.max(duration, 1)}
          step={1}
          value={currentTime}
          aria-label="Seek timeline"
          style="flex:1;accent-color:#7c3aed;"
          oninput={(e) => {
            const val = Number((e.currentTarget as HTMLInputElement).value);
            currentTime = val;
            if (videoEl) videoEl.currentTime = val;
          }}
        />
        <span
          style="font-size:0.78rem;color:#94a3b8;min-width:68px;text-align:right;font-variant-numeric:tabular-nums;"
          title="Total time"
          aria-label="Total time"
        >
          {formatClockTime(duration)}
        </span>
      </div>

      <div style="display:flex;flex-wrap:wrap;justify-content:space-between;align-items:center;gap:0.6rem;">
        <div style="display:flex;gap:0.45rem;align-items:center;flex-wrap:wrap;">
          <button type="button" class="player-btn player-btn-primary" onclick={togglePlay}>
            {playing ? 'Pause' : 'Play'}
          </button>
          <button type="button" class="player-btn" onclick={() => skipBy(-10)}>-10s</button>
          <button type="button" class="player-btn" onclick={() => skipBy(30)}>+30s</button>
          <button
            type="button"
            class="player-btn"
            onclick={enterStepMode}
            title="Step through video (+1s right, -0.5s left, zero UI)"
          >
            ⏭ Step
          </button>
          <button
            type="button"
            class="player-btn"
            onclick={() => {
              muted = !muted;
              if (videoEl) videoEl.muted = muted;
            }}
          >
            {muted ? 'Unmute' : 'Mute'}
          </button>
        </div>

        <div style="display:flex;gap:0.45rem;align-items:center;flex-wrap:wrap;">
          {#if info.audio_tracks.length > 0}
            <select
              class="player-select"
              aria-label="Audio track"
              value={selectedAudio}
              onchange={(e) => switchAudioTrack(Number((e.currentTarget as HTMLSelectElement).value))}
            >
              {#each info.audio_tracks as tr (tr.index)}
                <option value={tr.index}>Audio: {tr.label}</option>
              {/each}
            </select>
          {/if}

          {#if info.subtitle_tracks.length > 0}
            <select
              class="player-select"
              aria-label="Subtitle track"
              value={selectedSub}
              onchange={(e) => {
                selectedSub = Number((e.currentTarget as HTMLSelectElement).value);
                applySubtitleSelection();
                void saveProgress(true);
              }}
            >
              <option value={-1}>Subtitles: Off</option>
              {#each info.subtitle_tracks as sub, idx (sub.index)}
                <option value={idx}>CC: {sub.label}</option>
              {/each}
            </select>
          {/if}

          <select
            class="player-select"
            aria-label="Playback speed"
            value={playbackRate}
            onchange={(e) => {
              playbackRate = Number((e.currentTarget as HTMLSelectElement).value) || 1;
              if (videoEl) videoEl.playbackRate = playbackRate;
            }}
          >
            <option value={0.75}>0.75x</option>
            <option value={1}>1.0x</option>
            <option value={1.25}>1.25x</option>
            <option value={1.5}>1.5x</option>
            <option value={2}>2.0x</option>
          </select>
        </div>
      </div>

      {#if castStatus}
        <div style="font-size:0.78rem;color:#38bdf8;">{castStatus}</div>
      {/if}
    </footer>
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
          {isFirstEpisode
            ? `Monitor ${info.item.title}?`
            : `Monitor remaining & future episodes?`}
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
    z-index: 2;
    background: #000;
    overflow: hidden;
  }

  .tv-launch-spinner-wrap {
    position: absolute;
    inset: 0;
    display: grid;
    place-items: center;
    z-index: 3;
  }

  .cinema-spinner {
    width: 54px;
    height: 54px;
    border-radius: 50%;
    border: 4px solid rgba(255, 255, 255, 0.2);
    border-top-color: #a78bfa;
    animation: cinema-spin 0.8s linear infinite;
  }

  @keyframes cinema-spin {
    to {
      transform: rotate(360deg);
    }
  }

  .cinema-player-backdrop {
    position: fixed;
    inset: 0;
    z-index: 90;
    background: #05070d;
    color: #f8fafc;
    display: flex;
    flex-direction: column;
  }

  .cinema-player-topbar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 0.75rem;
    padding: 0.75rem 1.1rem;
    background: linear-gradient(180deg, rgba(5, 7, 13, 0.96), rgba(5, 7, 13, 0.72));
    border-bottom: 1px solid rgba(148, 163, 184, 0.16);
  }

  .cinema-player-stage {
    position: relative;
    flex: 1;
    min-height: 0;
    display: grid;
    place-items: center;
    background: #000;
  }

  .cinema-video {
    width: 100%;
    height: 100%;
    max-height: 100%;
    object-fit: contain;
    background: #000;
  }

  .cinema-player-controls {
    display: flex;
    flex-direction: column;
    gap: 0.55rem;
    padding: 0.75rem 1.1rem 1rem;
    background: linear-gradient(0deg, rgba(5, 7, 13, 0.98), rgba(5, 7, 13, 0.8));
    border-top: 1px solid rgba(148, 163, 184, 0.16);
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

  .player-btn:active {
    animation: btnPulse 220ms ease-out;
  }

  .player-btn-primary {
    background: #1a2030;
    color: #ffffff;
  }

  @keyframes btnPulse {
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

  .player-select {
    background: rgba(15, 23, 42, 0.92);
    color: #f8fafc;
    border: 1px solid rgba(148, 163, 184, 0.3);
    border-radius: 8px;
    padding: 0.38rem 0.6rem;
    font: inherit;
    font-size: 0.8rem;
  }

  .next-ep-card {
    position: absolute;
    right: 1.25rem;
    bottom: 1.25rem;
    z-index: 20;
    background: rgba(11, 17, 32, 0.95);
    border: 1px solid rgba(124, 58, 237, 0.72);
    border-radius: 16px;
    padding: 0.95rem 1.05rem;
    width: min(390px, calc(100vw - 2.5rem));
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
    border-color: rgba(255, 255, 255, 0.4);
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
</style>
