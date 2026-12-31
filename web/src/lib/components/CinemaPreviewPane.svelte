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
    type PreviewCandidate,
    type TitleDetails,
    type TrailerInfo,
    type TrailerStreamMeta,
    type TVShowGroup
  } from '$lib/media.svelte';

  let {
    item = null,
    tvToken = '',
    dark = false,
    fillHeight = false,
    expanded = false,
    paused = false,
    onWatch,
    onMoreInfo,
    onDownload,
    onWatchlist,
    onPlayItem,
    onSelectSimilar,
    onSelectActor
  }: {
    item: PreviewCandidate | null;
    tvToken?: string;
    dark?: boolean;
    fillHeight?: boolean;
    expanded?: boolean;
    paused?: boolean;
    onWatch?: (it: PreviewCandidate, startFromZero?: boolean) => void;
    onMoreInfo?: (it: PreviewCandidate) => void;
    onDownload?: (it: PreviewCandidate) => void;
    onWatchlist?: (it: PreviewCandidate) => void;
    onPlayItem?: (libraryItemId: string, startFromZero?: boolean) => void;
    onSelectSimilar?: (next: PreviewCandidate) => void;
    onSelectActor?: (actor: CastMember) => void;
  } = $props();

  let resolvedTrailerKey = $state('');
  let nativeStream = $state<TrailerStreamMeta | null>(null);
  let nativeFailed = $state(false);
  let videoReady = $state(false);
  let videoNaturalWidth = $state(0);
  let videoNaturalHeight = $state(0);
  let playingTrailer = $state(false);
  let countdownSec = $state(0);
  let pageHidden = $state(false);
  let activeVideoEl: HTMLVideoElement | null = null;

  // Expanded rich-details state
  let details = $state<TitleDetails | null>(null);
  let loadingDetails = $state(false);
  let actionBusy = $state(false);
  let feedback = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);
  let activeSeasonIdx = $state(0);

  const autoplayEnabled = $derived(mediaStore.uiPrefs.autoplay_trailers);
  const delaySec = $derived(mediaStore.uiPrefs.trailer_delay_sec || 5);
  const showGroup = $derived<TVShowGroup | undefined>(item?.show_group);

  const activeTrailerKey = $derived(
    details?.trailer_key || resolvedTrailerKey || item?.trailer_key || ''
  );
  const trailerSuppressed = $derived(paused || pageHidden);
  // Mount native <video> as soon as stream URL resolves (even during countdown!) to pre-buffer muted behind cover art
  const mountNativeVideo = $derived(
    Boolean(!trailerSuppressed && !nativeFailed && autoplayEnabled && nativeStream?.available && nativeStream?.stream_url)
  );
  const showNativeVideo = $derived(Boolean(mountNativeVideo && playingTrailer && videoReady));
  // Emergency fallback embed ONLY if native stream is unavailable on desktop (never on TV)
  const embedUrl = $derived(
    activeTrailerKey
      ? `https://www.youtube-nocookie.com/embed/${encodeURIComponent(activeTrailerKey)}?autoplay=1&controls=0&disablekb=1&fs=0&cc_load_policy=0&cc_lang_pref=none&iv_load_policy=3&modestbranding=1&rel=0&playsinline=1&loop=1&playlist=${encodeURIComponent(activeTrailerKey)}&vq=medium`
      : ''
  );
  // Never fall back to YouTube iframe on TV (dark mode) so subtitles/controls never appear
  const allowIframeFallback = $derived(
    Boolean(!dark && !trailerSuppressed && playingTrailer && embedUrl && (nativeFailed || nativeStream?.available === false))
  );
  const compactBackdropUrl = $derived(
    tmdbImageUrl(item?.backdrop_url || item?.poster_url || '', 'w780', tvToken)
  );
  const expandedBackdropUrl = $derived(
    tmdbImageUrl(details?.backdrop_url || item?.backdrop_url || item?.poster_url || '', 'w780', tvToken)
  );
  // Dynamic natural aspect ratio from resolved video stream / video metadata (clamped cleanly so nothing cuts off)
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

  async function resolveTrailer(target: PreviewCandidate): Promise<string> {
    if (target.trailer_key) return target.trailer_key;
    if (!target.tmdb_id || target.tmdb_id <= 0) return '';
    const cacheKey = `${target.media_type}:${target.tmdb_id}`;
    const cached = discoverCache.getTrailer(cacheKey);
    if (cached) return cached.trailer_key || '';

    try {
      const url = `/api/media/trailer?media_type=${encodeURIComponent(target.media_type)}&tmdb_id=${target.tmdb_id}`;
      let info: TrailerInfo;
      if (tvToken) {
        const res = await fetch(url, { headers: { Authorization: `Bearer ${tvToken}` } });
        if (!res.ok) return '';
        info = (await res.json()) as TrailerInfo;
      } else {
        info = await apiFetch<TrailerInfo>(url);
      }
      discoverCache.setTrailer(cacheKey, info);
      return info.trailer_key || '';
    } catch {
      return '';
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
    if (!item || actionBusy) return;
    const tmdbID = details?.tmdb_id || item.tmdb_id;
    const mediaType = details?.media_type || item.media_type;
    const title = details?.title || item.title;
    if (!tmdbID) return;
    actionBusy = true;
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
      feedback = { tone: 'ok', text: `Started download pipeline for ${title}!` };
      if (!tvToken) void mediaStore.refreshActivities();
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Download failed' };
    } finally {
      actionBusy = false;
    }
  }

  async function addExpandedWatchlist() {
    if (!item || actionBusy) return;
    const tmdbID = details?.tmdb_id || item.tmdb_id;
    const mediaType = details?.media_type || item.media_type;
    const title = details?.title || item.title;
    if (!tmdbID) return;
    actionBusy = true;
    feedback = null;
    try {
      await reqJSON('/api/watchlist', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: tmdbID,
          media_type: mediaType,
          title,
          year: details?.year || item.year || 0,
          release_date: details?.release_date || item.release_date || '',
          poster_url: details?.poster_url || item.poster_url || '',
          backdrop_url: details?.backdrop_url || item.backdrop_url || '',
          auto_download: true
        })
      });
      if (details) details = { ...details, in_watchlist: true };
      feedback = { tone: 'ok', text: `Added ${title} to Auto-Download Watchlist!` };
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Watchlist failed' };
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

  async function resolveNativeStream(ytKey: string): Promise<TrailerStreamMeta | null> {
    if (!ytKey) return null;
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

  /** Svelte action guaranteeing Chromium/Android WebView releases native AudioTrack/MediaCodec immediately on unmount. */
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
    vid.currentTime = 0;
    const p = vid.play();
    if (p && typeof p.catch === 'function') {
      p.catch(() => {
        vid.load();
        void vid.play().catch(() => {});
      });
    }
  }

  function handleTrailerMetadata(e: Event) {
    const vid = e.currentTarget as HTMLVideoElement | null;
    if (!vid) return;
    if (vid.videoWidth > 0 && vid.videoHeight > 0) {
      videoNaturalWidth = vid.videoWidth;
      videoNaturalHeight = vid.videoHeight;
    }
    // Explicitly disable any text tracks if the browser ever exposes one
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
      // Pre-buffered behind cover art during countdown — pause cleanly at 0s so CPU/GPU stays idle until countdown ends!
      vid.muted = true;
      vid.pause();
      if (vid.currentTime > 0.25) {
        try {
          vid.currentTime = 0;
        } catch {
          // non-seekable live fragmented stream — stay paused at buffered frame
        }
      }
    } else {
      vid.muted = false;
      void vid.play().catch(() => {});
    }
  }

  // Immediately sync play/pause/mute state when countdown ends or paused/hidden toggles
  $effect(() => {
    const suppressed = trailerSuppressed;
    const shouldPlay = playingTrailer && !suppressed;
    const vid = activeVideoEl;
    if (!vid) return;
    if (suppressed) {
      forceStopVideo(vid);
      return;
    }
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

  // Track item key changes cleanly so expanding the same item does NOT restart its trailer
  let lastItemKey = '';
  $effect(() => {
    const current = item;
    const key = current?.key || '';
    if (key === lastItemKey) return;
    lastItemKey = key;

    // Immediately silence & release any prior trailer before switching items
    forceStopVideo(activeVideoEl);
    playingTrailer = false;
    videoReady = false;
    countdownSec = 0;
    resolvedTrailerKey = current?.trailer_key || '';
    nativeStream = null;
    nativeFailed = false;
    videoNaturalWidth = 0;
    videoNaturalHeight = 0;
    details = null;
    feedback = null;
    activeSeasonIdx = 0;

    if (!current) return;

    let cancelled = false;
    let intervalId: number | null = null;

    void resolveTrailer(current).then((tKey) => {
      if (cancelled) return;
      resolvedTrailerKey = tKey;
      if (tKey && autoplayEnabled) {
        // Resolve and start muted pre-buffer right away during the countdown!
        void resolveNativeStream(tKey).then((meta) => {
          if (!cancelled && meta) {
            nativeStream = meta;
          }
        });

        let remaining = Math.max(1, delaySec);
        countdownSec = remaining;
        intervalId = window.setInterval(() => {
          if (cancelled) return;
          if (trailerSuppressed) return;
          remaining -= 1;
          if (remaining <= 0) {
            if (intervalId !== null) {
              window.clearInterval(intervalId);
              intervalId = null;
            }
            countdownSec = 0;
            playingTrailer = true;
          } else {
            countdownSec = remaining;
          }
        }, 1000);
      }
    });

    return () => {
      cancelled = true;
      if (intervalId !== null) window.clearInterval(intervalId);
    };
  });

  // Load rich TMDB details whenever expanded
  $effect(() => {
    const current = item;
    if (expanded && current) {
      void loadRichDetails(current);
    }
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
        Hover or focus any movie or TV show to preview artwork, synopsis, specs, and trailers.
      </p>
    </div>
  {:else if expanded}
    <!-- Expanded Full-Screen In-Place Details View (NO Close button, ZERO trailer controls) -->
    {@const st = (details?.local_status || item.local_status)
      ? localStatusMeta(details?.local_status || item.local_status || '')
      : null}
    <div class="expanded-scroll" data-tv-expanded-scroll>
      <div class="expanded-top-grid">
        <div class="expanded-hero" style="aspect-ratio:{heroAspectRatio};">
          {#if expandedBackdropUrl}
            <img
              use:cachedImg={expandedBackdropUrl}
              alt={item.title}
              class="preview-backdrop"
              decoding="async"
            />
          {:else}
            <div class="preview-fallback">{item.title}</div>
          {/if}

          {#if mountNativeVideo && nativeStream?.stream_url}
            {#key nativeStream.stream_url}
              <!-- svelte-ignore a11y_media_has_caption -->
              <video
                use:managedTrailerVideo
                src={nativeStream.stream_url}
                poster={expandedBackdropUrl}
                class="preview-trailer-video"
                class:video-visible={showNativeVideo}
                autoplay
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
        </div>

        <div class="expanded-summary">
          <div>
            <h2 class="expanded-title">{details?.title || item.title}</h2>
            {#if details?.tagline}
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
              <span class="status-pill ok">5.1 Surround</span>
            {/if}
            {#if item.duration_sec && item.duration_sec > 0 && !details?.runtime_minutes}
              <span class="status-pill muted">{formatDuration(item.duration_sec)}</span>
            {/if}
            {#if directorName}
              <span class="status-pill muted">{item.media_type === 'tv' ? 'Creator' : 'Director'}: {directorName}</span>
            {/if}
          </div>

          {#if details?.genres && details.genres.length > 0}
            <div class="preview-genres">
              {#each details.genres as g (g.id)}
                <span class="genre-tag">{g.name}</span>
              {/each}
            </div>
          {:else if item.genres && item.genres.length > 0}
            <div class="preview-genres">
              {#each item.genres as g (g)}
                <span class="genre-tag">{g}</span>
              {/each}
            </div>
          {/if}

          {#if details?.overview || item.overview}
            <p class="expanded-overview">{details?.overview || item.overview}</p>
          {/if}

          {#if feedback}
            <div
              class="expanded-feedback"
              style="border-color:{feedback.tone === 'ok' ? '#16a34a' : '#dc2626'};"
            >
              {feedback.text}
            </div>
          {/if}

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
            {:else if item.tmdb_id > 0}
              <button
                type="button"
                class="exp-btn exp-btn-primary"
                disabled={actionBusy}
                data-tv-focusable
                data-tv-expanded-primary
                data-tv-expanded-top-action
                onclick={() => void startExpandedDownload()}
              >
                {actionBusy ? 'Starting…' : '⬇ Download'}
              </button>
            {/if}

            {#if !details?.in_watchlist && !playableId && item.tmdb_id > 0}
              <button
                type="button"
                class="exp-btn"
                disabled={actionBusy}
                data-tv-focusable
                data-tv-expanded-top-action
                onclick={() => void addExpandedWatchlist()}
              >
                + Watchlist
              </button>
            {/if}
          </div>

          {#if details?.watch_providers && details.watch_providers.length > 0}
            <div class="preview-badges">
              {#each details.watch_providers.slice(0, 6) as wp (`${wp.category}-${wp.id}`)}
                <span class="status-pill muted">{wp.name} · {wp.category}</span>
              {/each}
            </div>
          {/if}
        </div>
      </div>

      <!-- TV Show Seasons & Episodes -->
      {#if showGroup && showGroup.seasons.length > 0}
        <section class="expanded-section">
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

      <!-- Actors / Cast Portraits (Focusable & selectable to filter all movies by actor) -->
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
                  <img src={tmdbImageUrl(actor.profile_url, 'w185', tvToken)} alt={actor.name} loading="lazy" decoding="async" />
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

      <!-- Similar & Recommended Titles -->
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
                    <img src={tmdbImageUrl(sim.poster_url, 'w185', tvToken)} alt={sim.title} loading="lazy" decoding="async" />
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
    </div>
  {:else}
    <!-- Compact 1/3 Permanent Right Preview Pane (Cover art stays visible until trailer frame is ready) -->
    {@const st = item.local_status ? localStatusMeta(item.local_status) : null}
    <div class="preview-hero-wrap">
      <div class="preview-hero" style="aspect-ratio:{heroAspectRatio};">
        {#if compactBackdropUrl}
          <img
            use:cachedImg={compactBackdropUrl}
            alt={item.title}
            class="preview-backdrop"
            decoding="async"
          />
        {:else}
          <div class="preview-fallback">{item.title}</div>
        {/if}

        {#if mountNativeVideo && nativeStream?.stream_url}
          {#key nativeStream.stream_url}
            <!-- svelte-ignore a11y_media_has_caption -->
            <video
              use:managedTrailerVideo
              src={nativeStream.stream_url}
              poster={compactBackdropUrl}
              class="preview-trailer-video"
              class:video-visible={showNativeVideo}
              autoplay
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
      </div>
    </div>

    <div class="preview-body">
      <h2 class="preview-title">{item.title}</h2>

      <div class="preview-badges">
        {#if item.year}<span class="status-pill muted">{item.year}</span>{/if}
        {#if item.vote_average && item.vote_average > 0}
          <span class="status-pill warn">★ {item.vote_average.toFixed(1)}</span>
        {/if}
        {#if item.height}
          <span class="status-pill info">{item.height >= 2000 ? '4K UHD' : `${item.height}p`}</span>
        {/if}
        {#if item.hdr}<span class="status-pill warn">HDR</span>{/if}
        {#if item.audio_channels && item.audio_channels >= 6}
          <span class="status-pill ok">5.1</span>
        {:else if item.video_codec}
          <span class="status-pill muted">{item.video_codec.toUpperCase()}</span>
        {/if}
        {#if item.duration_sec && item.duration_sec > 0}
          <span class="status-pill muted">{formatDuration(item.duration_sec)}</span>
        {/if}
        {#if item.season_count}
          <span class="status-pill info">{item.season_count}S · {item.episode_count || 0}E</span>
        {/if}
        {#if st}
          <span class="status-pill {st.tone}">{st.label}</span>
        {/if}
      </div>

      {#if item.genres && item.genres.length > 0}
        <div class="preview-genres">
          {#each item.genres.slice(0, 4) as g (g)}
            <span class="genre-tag">{g}</span>
          {/each}
        </div>
      {/if}

      {#if item.overview}
        <p class="preview-overview">{item.overview}</p>
      {/if}

      {#if !fillHeight}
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

          {#if onMoreInfo}
            <button type="button" class="mwap-btn" onclick={() => onMoreInfo(item)}>
              More Info
            </button>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</aside>

<style>
  .preview-pane {
    border: 1px solid var(--border);
    border-radius: 14px;
    background: var(--surface);
    overflow: hidden;
    display: flex;
    flex-direction: column;
    contain: layout paint;
  }

  .preview-dark {
    background: #0b1120;
    border-color: rgba(148, 163, 184, 0.22);
    color: #f8fafc;
  }

  .preview-fill {
    height: 100%;
    min-height: 0;
  }

  .preview-expanded {
    border-color: rgba(124, 58, 237, 0.55);
    box-shadow: 0 20px 48px rgba(0, 0, 0, 0.65);
  }

  .preview-empty {
    padding: 1.5rem 1rem;
    text-align: center;
    margin: auto 0;
  }

  .preview-hero-wrap {
    padding: 0.45rem 0.45rem 0;
    flex-shrink: 0;
  }

  /* Auto-sized trailer frame matching exact video resolution with zero cropping */
  .preview-hero {
    position: relative;
    width: 100%;
    aspect-ratio: 16 / 9;
    max-height: 220px;
    flex-shrink: 0;
    border-radius: 10px;
    background: #050812;
    overflow: hidden;
  }

  .preview-backdrop {
    width: 100%;
    height: 100%;
    object-fit: cover;
    border: 0;
    display: block;
  }

  /* Video stays invisible (opacity: 0) over cover art while pre-buffering so WebView NEVER shows a stretched play button */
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

  /* Minimal numeric countdown badge (number only, hidden once trailer starts) */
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
    background: rgba(5, 8, 18, 0.82);
    color: #f8fafc;
    border: 1px solid rgba(148, 163, 184, 0.4);
    border-radius: 999px;
    font-size: 0.78rem;
    font-weight: 700;
    font-variant-numeric: tabular-nums;
    line-height: 1;
    pointer-events: none;
  }

  .preview-body {
    padding: 0.65rem 0.85rem 0.85rem;
    display: flex;
    flex-direction: column;
    gap: 0.44rem;
    min-height: 0;
    overflow: hidden;
  }

  .preview-title {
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

  .preview-badges {
    display: flex;
    flex-wrap: wrap;
    gap: 0.3rem;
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
    background: rgba(124, 58, 237, 0.18);
    color: #c4b5fd;
  }

  .preview-overview {
    margin: 0;
    font-size: 0.8rem;
    line-height: 1.42;
    opacity: 0.88;
    display: -webkit-box;
    line-clamp: 5;
    -webkit-line-clamp: 5;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .preview-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.45rem;
    padding-top: 0.2rem;
  }

  /* Expanded Full-Screen In-Place Details Layout — clean top padding so hero/trailer never clips */
  .expanded-scroll {
    height: 100%;
    overflow-y: auto;
    padding: 1.15rem 1.35rem 1.8rem;
    display: flex;
    flex-direction: column;
    gap: 1.1rem;
    scrollbar-width: thin;
    scrollbar-color: rgba(148, 163, 184, 0.35) transparent;
  }

  .expanded-top-grid {
    display: grid;
    grid-template-columns: minmax(0, 1.15fr) minmax(0, 1fr);
    gap: 1.15rem;
    align-items: start;
  }

  .expanded-hero {
    position: relative;
    width: 100%;
    aspect-ratio: 16 / 9;
    max-height: 260px;
    border-radius: 10px;
    overflow: hidden;
    background: #050812;
    border: 1px solid rgba(148, 163, 184, 0.2);
  }

  .expanded-summary {
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
    min-width: 0;
  }

  .expanded-title {
    margin: 0;
    font-size: 1.5rem;
    line-height: 1.15;
    letter-spacing: -0.02em;
  }

  .expanded-tagline {
    margin: 0.2rem 0 0;
    font-style: italic;
    color: #94a3b8;
    font-size: 0.85rem;
  }

  .expanded-overview {
    margin: 0;
    font-size: 0.88rem;
    line-height: 1.5;
    color: #cbd5e1;
  }

  .expanded-feedback {
    padding: 0.5rem 0.75rem;
    border-radius: 10px;
    border: 1px solid var(--accent);
    background: rgba(15, 23, 42, 0.85);
    font-size: 0.82rem;
  }

  .exp-btn {
    background: rgba(30, 41, 59, 0.88);
    color: #f8fafc;
    border: 2px solid rgba(148, 163, 184, 0.25);
    border-radius: 10px;
    padding: 0.48rem 0.95rem;
    font: inherit;
    font-size: 0.88rem;
    font-weight: 600;
    cursor: pointer;
    transition: transform 120ms ease-out, border-color 120ms ease-out;
  }

  .exp-btn-primary {
    background: #7c3aed;
    border-color: #7c3aed;
    color: #ffffff;
  }

  .exp-chip {
    background: rgba(30, 41, 59, 0.78);
    color: #e2e8f0;
    border: 2px solid rgba(148, 163, 184, 0.22);
    border-radius: 999px;
    padding: 0.28rem 0.75rem;
    font: inherit;
    font-size: 0.8rem;
    font-weight: 600;
    cursor: pointer;
  }

  .exp-chip.active {
    background: #7c3aed;
    border-color: #7c3aed;
    color: #ffffff;
  }

  .exp-btn:focus-visible,
  .exp-chip:focus-visible,
  .exp-ep-row:focus-visible,
  .exp-cast-card:focus-visible,
  .exp-similar-card:focus-visible {
    outline: none;
    border-color: #38bdf8;
    box-shadow: 0 0 0 3px rgba(56, 189, 248, 0.45);
    transform: scale(1.03);
  }

  .expanded-section {
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
  }

  .expanded-section h3 {
    margin: 0;
    font-size: 0.95rem;
    color: #e2e8f0;
  }

  .expanded-episodes {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
    gap: 0.45rem;
  }

  .exp-ep-row {
    width: 100%;
    background: rgba(30, 41, 59, 0.72);
    color: #f8fafc;
    border: 2px solid rgba(148, 163, 184, 0.18);
    border-radius: 10px;
    padding: 0.55rem 0.8rem;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 0.65rem;
    text-align: left;
    font: inherit;
    font-size: 0.84rem;
    cursor: pointer;
  }

  .exp-horiz-strip {
    display: flex;
    gap: 0.65rem;
    overflow-x: auto;
    padding: 0.25rem 0.25rem 0.4rem;
    scrollbar-width: thin;
    scrollbar-color: rgba(148, 163, 184, 0.35) transparent;
  }

  .exp-cast-card {
    flex: 0 0 88px;
    padding: 0.3rem 0.25rem;
    background: transparent;
    border: 2px solid transparent;
    border-radius: 10px;
    color: inherit;
    font: inherit;
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 0.24rem;
    cursor: pointer;
    transition: transform 120ms ease-out, border-color 120ms ease-out;
  }

  .exp-cast-card img,
  .exp-cast-fallback {
    width: 60px;
    height: 60px;
    border-radius: 999px;
    object-fit: cover;
    border: 1px solid rgba(148, 163, 184, 0.3);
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
    border-radius: 10px;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 0.25rem;
    transition: transform 120ms ease-out, border-color 120ms ease-out;
  }

  .exp-similar-poster {
    width: 104px;
    aspect-ratio: 8 / 9;
    border-radius: 8px;
    overflow: hidden;
    background: #1e1b4b;
  }

  .exp-similar-poster img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    object-position: center 20%;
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
