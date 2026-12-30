<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import {
    discoverCache,
    formatDuration,
    localStatusMeta,
    mediaStore,
    type PreviewCandidate,
    type TrailerInfo
  } from '$lib/media.svelte';

  let {
    item = null,
    tvToken = '',
    dark = false,
    onWatch,
    onMoreInfo,
    onDownload,
    onWatchlist
  }: {
    item: PreviewCandidate | null;
    tvToken?: string;
    dark?: boolean;
    onWatch?: (it: PreviewCandidate) => void;
    onMoreInfo?: (it: PreviewCandidate) => void;
    onDownload?: (it: PreviewCandidate) => void;
    onWatchlist?: (it: PreviewCandidate) => void;
  } = $props();

  let resolvedTrailerKey = $state('');
  let playingTrailer = $state(false);
  let manualStopped = $state(false);

  const autoplayEnabled = $derived(mediaStore.uiPrefs.autoplay_trailers);
  const delaySec = $derived(mediaStore.uiPrefs.trailer_delay_sec || 5);

  const embedUrl = $derived(
    resolvedTrailerKey
      ? `https://www.youtube-nocookie.com/embed/${encodeURIComponent(resolvedTrailerKey)}?autoplay=1&controls=0&rel=0&modestbranding=1&playsinline=1`
      : ''
  );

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

  $effect(() => {
    const current = item;
    playingTrailer = false;
    manualStopped = false;
    resolvedTrailerKey = current?.trailer_key || '';

    if (!current) return;

    let cancelled = false;
    let timerId: number | null = null;

    void resolveTrailer(current).then((key) => {
      if (cancelled) return;
      resolvedTrailerKey = key;
      if (key && autoplayEnabled && !manualStopped) {
        timerId = window.setTimeout(() => {
          if (!cancelled && !manualStopped) {
            playingTrailer = true;
          }
        }, delaySec * 1000);
      }
    });

    return () => {
      cancelled = true;
      if (timerId !== null) window.clearTimeout(timerId);
    };
  });
</script>

<aside class="preview-pane" class:preview-dark={dark} aria-label="Selected title preview">
  {#if !item}
    <div class="preview-empty">
      <p style="margin:0;opacity:0.75;font-size:0.9rem;">
        Hover or focus any movie or TV show to preview artwork, synopsis, specs, and trailers.
      </p>
    </div>
  {:else}
    {@const st = item.local_status ? localStatusMeta(item.local_status) : null}
    <div class="preview-hero">
      {#if playingTrailer && embedUrl}
        <iframe
          src={embedUrl}
          title="{item.title} Trailer"
          class="preview-trailer-iframe"
          allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture"
          referrerpolicy="strict-origin-when-cross-origin"
        ></iframe>
      {:else if item.backdrop_url || item.poster_url}
        <img src={item.backdrop_url || item.poster_url} alt={item.title} class="preview-backdrop" />
      {:else}
        <div class="preview-fallback">{item.title}</div>
      {/if}

      <div class="preview-hero-gradient"></div>

      {#if resolvedTrailerKey}
        <button
          type="button"
          class="preview-trailer-chip"
          onclick={() => {
            if (playingTrailer) {
              playingTrailer = false;
              manualStopped = true;
            } else {
              manualStopped = false;
              playingTrailer = true;
            }
          }}
        >
          {playingTrailer ? '■ Stop Trailer' : autoplayEnabled ? `▶ Trailer (${delaySec}s)` : '▶ Play Trailer'}
        </button>
      {/if}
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

      <div class="preview-actions">
        {#if (item.library_item_id || item.show_group) && onWatch}
          <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => onWatch(item)}>
            ▶ Watch Now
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
    </div>
  {/if}
</aside>

<style>
  .preview-pane {
    border: 1px solid var(--border);
    border-radius: 16px;
    background: var(--surface);
    overflow: hidden;
    display: flex;
    flex-direction: column;
  }

  .preview-dark {
    background: rgba(15, 23, 42, 0.92);
    border-color: rgba(148, 163, 184, 0.22);
    color: #f8fafc;
  }

  .preview-empty {
    padding: 2rem 1.25rem;
    text-align: center;
  }

  .preview-hero {
    position: relative;
    width: 100%;
    aspect-ratio: 16 / 9;
    background: linear-gradient(135deg, #1e1b4b, #0f172a);
    overflow: hidden;
  }

  .preview-backdrop,
  .preview-trailer-iframe {
    width: 100%;
    height: 100%;
    object-fit: cover;
    border: 0;
    display: block;
    animation: fadeInHero 320ms ease;
  }

  @keyframes fadeInHero {
    from {
      opacity: 0.25;
    }
    to {
      opacity: 1;
    }
  }

  .preview-fallback {
    width: 100%;
    height: 100%;
    display: grid;
    place-items: center;
    padding: 1rem;
    font-weight: 700;
    font-size: 1.15rem;
    color: #cbd5e1;
    text-align: center;
  }

  .preview-hero-gradient {
    position: absolute;
    inset: auto 0 0 0;
    height: 44%;
    background: linear-gradient(0deg, rgba(2, 6, 23, 0.85), transparent);
    pointer-events: none;
  }

  .preview-trailer-chip {
    position: absolute;
    right: 0.65rem;
    bottom: 0.65rem;
    z-index: 2;
    background: rgba(15, 23, 42, 0.85);
    color: #f8fafc;
    border: 1px solid rgba(167, 139, 250, 0.6);
    border-radius: 999px;
    padding: 0.25rem 0.65rem;
    font-size: 0.72rem;
    font-weight: 700;
    cursor: pointer;
    backdrop-filter: blur(6px);
  }

  .preview-body {
    padding: 0.95rem 1.05rem 1.15rem;
    display: flex;
    flex-direction: column;
    gap: 0.6rem;
  }

  .preview-title {
    margin: 0;
    font-size: 1.2rem;
    line-height: 1.2;
    letter-spacing: -0.015em;
  }

  .preview-badges {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
  }

  .preview-genres {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
  }

  .genre-tag {
    font-size: 0.72rem;
    font-weight: 600;
    padding: 0.14rem 0.5rem;
    border-radius: 6px;
    background: rgba(124, 58, 237, 0.16);
    color: #a78bfa;
  }

  .preview-overview {
    margin: 0;
    font-size: 0.86rem;
    line-height: 1.48;
    opacity: 0.86;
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
    padding-top: 0.25rem;
  }
</style>
