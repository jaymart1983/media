<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import {
    discoverCache,
    formatBytes,
    formatDuration,
    localStatusMeta,
    mediaStore,
    type DiscoverItem,
    type PreviewCandidate,
    type TitleDetails,
    type TVShowGroup
  } from '$lib/media.svelte';

  let {
    candidate,
    tvToken = '',
    onClose,
    onPlayItem,
    onSelectSimilar
  }: {
    candidate: PreviewCandidate;
    tvToken?: string;
    onClose: () => void;
    onPlayItem: (libraryItemId: string) => void;
    onSelectSimilar?: (next: PreviewCandidate) => void;
  } = $props();

  let details = $state<TitleDetails | null>(null);
  let loading = $state(false);
  let trailerPlaying = $state(false);
  let actionBusy = $state(false);
  let feedback = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);
  let activeSeasonIdx = $state(0);

  const showGroup = $derived<TVShowGroup | undefined>(candidate.show_group);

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
    trailerPlaying = false;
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
    loading = !cached;
    try {
      const fresh = await reqJSON<TitleDetails>(
        `/api/discover/${encodeURIComponent(target.media_type)}/${target.tmdb_id}`
      );
      discoverCache.setDetails(key, fresh);
      details = fresh;
    } catch {
      // keep candidate metadata fallback
    } finally {
      loading = false;
    }
  }

  async function startDownload() {
    const tmdbID = details?.tmdb_id || candidate.tmdb_id;
    const mediaType = details?.media_type || candidate.media_type;
    const title = details?.title || candidate.title;
    if (!tmdbID || actionBusy) return;
    actionBusy = true;
    feedback = null;
    try {
      await reqJSON('/api/downloads', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: tmdbID,
          media_type: mediaType,
          title,
          year: details?.year || candidate.year || 0,
          poster_url: details?.poster_url || candidate.poster_url || '',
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

  async function addToWatchlist() {
    const tmdbID = details?.tmdb_id || candidate.tmdb_id;
    const mediaType = details?.media_type || candidate.media_type;
    const title = details?.title || candidate.title;
    if (!tmdbID || actionBusy) return;
    actionBusy = true;
    feedback = null;
    try {
      await reqJSON('/api/watchlist', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: tmdbID,
          media_type: mediaType,
          title,
          year: details?.year || candidate.year || 0,
          release_date: details?.release_date || candidate.release_date || '',
          poster_url: details?.poster_url || candidate.poster_url || '',
          backdrop_url: details?.backdrop_url || candidate.backdrop_url || '',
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

  const trailerKey = $derived(details?.trailer_key || candidate.trailer_key || '');
  const trailerUrl = $derived(
    trailerKey
      ? `https://www.youtube-nocookie.com/embed/${encodeURIComponent(trailerKey)}?autoplay=1&rel=0&modestbranding=1&playsinline=1`
      : ''
  );
  const castList = $derived(details?.cast?.length ? details.cast : candidate.cast || []);
  const similarList = $derived(details?.similar?.length ? details.similar : candidate.similar || []);
  const directorName = $derived(details?.director || candidate.director || '');
  const playableId = $derived(
    candidate.library_item_id ||
      details?.library_item_id ||
      showGroup?.seasons?.[0]?.episodes?.[0]?.id ||
      ''
  );

  $effect(() => {
    void loadRichDetails(candidate);
  });
</script>

<div class="detail-backdrop" role="dialog" aria-modal="true" aria-label={candidate.title}>
  <div class="detail-sheet">
    <div class="detail-hero">
      {#if trailerPlaying && trailerUrl}
        <iframe
          src={trailerUrl}
          title="{candidate.title} Trailer"
          style="width:100%;height:100%;border:0;"
          allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture; fullscreen"
          allowfullscreen
          referrerpolicy="strict-origin-when-cross-origin"
        ></iframe>
      {:else if details?.backdrop_url || candidate.backdrop_url || candidate.poster_url}
        <img
          src={details?.backdrop_url || candidate.backdrop_url || candidate.poster_url}
          alt=""
          style="width:100%;height:100%;object-fit:cover;display:block;"
        />
      {/if}
      <div class="detail-hero-fade"></div>
      <button
        type="button"
        class="detail-close-btn"
        data-tv-focusable
        onclick={onClose}
      >
        ✕ Close
      </button>
    </div>

    <div class="detail-content">
      <div style="display:flex;justify-content:space-between;align-items:flex-start;gap:1rem;flex-wrap:wrap;">
        <div>
          <h2 style="margin:0;font-size:1.65rem;line-height:1.15;">{details?.title || candidate.title}</h2>
          {#if details?.tagline}
            <p style="margin:0.25rem 0 0;font-style:italic;color:#94a3b8;font-size:0.9rem;">{details.tagline}</p>
          {/if}
        </div>
        <div style="display:flex;gap:0.45rem;flex-wrap:wrap;">
          {#if playableId}
            <button
              type="button"
              class="mwap-btn mwap-btn-primary"
              data-tv-focusable
              onclick={() => onPlayItem(playableId)}
            >
              ▶ Play / Resume
            </button>
          {:else if candidate.tmdb_id > 0}
            <button
              type="button"
              class="mwap-btn mwap-btn-primary"
              disabled={actionBusy}
              data-tv-focusable
              onclick={() => void startDownload()}
            >
              {actionBusy ? 'Starting…' : '⬇ Download'}
            </button>
          {/if}
          {#if trailerUrl}
            <button
              type="button"
              class="mwap-btn"
              data-tv-focusable
              onclick={() => (trailerPlaying = !trailerPlaying)}
            >
              {trailerPlaying ? '■ Hide Trailer' : '▶ Play Trailer'}
            </button>
          {/if}
          {#if !details?.in_watchlist && !playableId && candidate.tmdb_id > 0}
            <button
              type="button"
              class="mwap-btn"
              disabled={actionBusy}
              data-tv-focusable
              onclick={() => void addToWatchlist()}
            >
              + Watchlist
            </button>
          {/if}
        </div>
      </div>

      <div style="display:flex;flex-wrap:wrap;gap:0.4rem;align-items:center;">
        {#if details?.local_status || candidate.local_status}
          {@const st = localStatusMeta(details?.local_status || candidate.local_status || '')}
          <span class="status-pill {st.tone}">{st.label}</span>
        {/if}
        {#if details?.year || candidate.year}<span class="status-pill muted">{details?.year || candidate.year}</span>{/if}
        {#if (details?.vote_average || candidate.vote_average || 0) > 0}
          <span class="status-pill warn">★ {(details?.vote_average || candidate.vote_average || 0).toFixed(1)}</span>
        {/if}
        {#if details?.runtime_minutes}<span class="status-pill muted">{details.runtime_minutes} min</span>{/if}
        {#if candidate.height}<span class="status-pill info">{candidate.height >= 2000 ? '4K UHD' : `${candidate.height}p`}</span>{/if}
        {#if candidate.hdr}<span class="status-pill warn">HDR</span>{/if}
        {#if candidate.audio_channels && candidate.audio_channels >= 6}<span class="status-pill ok">5.1 Surround</span>{/if}
        {#if directorName}
          <span class="status-pill muted">{candidate.media_type === 'tv' ? 'Creator' : 'Director'}: {directorName}</span>
        {/if}
        {#if details?.genres}
          {#each details.genres as g (g.id)}
            <span class="status-pill info">{g.name}</span>
          {/each}
        {/if}
      </div>

      {#if feedback}
        <div
          class="mwap-card"
          style="padding:0.65rem 0.85rem;border-color:{feedback.tone === 'ok' ? '#16a34a' : '#dc2626'};"
        >
          {feedback.text}
        </div>
      {/if}

      {#if details?.overview || candidate.overview}
        <p style="margin:0;line-height:1.55;font-size:0.95rem;color:#cbd5e1;">
          {details?.overview || candidate.overview}
        </p>
      {/if}

      {#if details?.watch_providers && details.watch_providers.length > 0}
        <div class="chip-row">
          {#each details.watch_providers.slice(0, 8) as wp (`${wp.category}-${wp.id}`)}
            <span class="status-pill muted">{wp.name} · {wp.category}</span>
          {/each}
        </div>
      {/if}

      <!-- TV Show Seasons & Episodes (when in local library) -->
      {#if showGroup && showGroup.seasons.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.6rem;">
          <div class="chip-row">
            {#each showGroup.seasons as sea, idx (sea.season_number)}
              <button
                type="button"
                class="chip-btn"
                class:active={activeSeasonIdx === idx}
                data-tv-focusable
                onclick={() => (activeSeasonIdx = idx)}
              >
                Season {sea.season_number} ({sea.episodes.length})
              </button>
            {/each}
          </div>

          {#if showGroup.seasons[activeSeasonIdx]}
            <div style="display:grid;gap:0.45rem;max-height:240px;overflow-y:auto;">
              {#each showGroup.seasons[activeSeasonIdx].episodes as ep (ep.id)}
                <button
                  type="button"
                  class="ep-row-btn"
                  data-tv-focusable
                  onclick={() => onPlayItem(ep.id)}
                >
                  <div>
                    <strong>
                      S{String(ep.season_number || 1).padStart(2, '0')}E{String(ep.episode_number || 1).padStart(2, '0')}
                      {ep.episode_title ? ` — ${ep.episode_title}` : ''}
                    </strong>
                    <div style="font-size:0.76rem;color:#94a3b8;">
                      {ep.height && ep.height >= 2000 ? '4K' : ep.height ? `${ep.height}p` : 'HD'}
                      {ep.hdr ? ' · HDR' : ''}
                      {ep.audio_channels && ep.audio_channels >= 6 ? ' · 5.1' : ''}
                      · {formatDuration(ep.duration_sec)} · {formatBytes(ep.size_bytes)}
                    </div>
                  </div>
                  <span style="color:#a78bfa;font-weight:700;">▶ Play</span>
                </button>
              {/each}
            </div>
          {/if}
        </section>
      {/if}

      <!-- Actors / Cast Row -->
      {#if castList.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.5rem;">
          <h3 style="margin:0;font-size:0.98rem;">Cast &amp; Actors</h3>
          <div class="horiz-strip">
            {#each castList.slice(0, 10) as actor (actor.name)}
              <div class="cast-card">
                {#if actor.profile_url}
                  <img src={actor.profile_url} alt={actor.name} loading="lazy" />
                {:else}
                  <div class="cast-avatar-fallback">{actor.name.slice(0, 2).toUpperCase()}</div>
                {/if}
                <strong style="font-size:0.78rem;line-height:1.2;">{actor.name}</strong>
                {#if actor.character}
                  <span style="font-size:0.7rem;color:#94a3b8;line-height:1.15;">{actor.character}</span>
                {/if}
              </div>
            {/each}
          </div>
        </section>
      {/if}

      <!-- Similar & Recommended Titles Row -->
      {#if similarList.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.5rem;">
          <h3 style="margin:0;font-size:0.98rem;">Similar &amp; Recommended</h3>
          <div class="horiz-strip">
            {#each similarList as sim (`${sim.media_type}-${sim.tmdb_id}`)}
              <button
                type="button"
                class="similar-card"
                data-tv-focusable
                onclick={() => openSimilarItem(sim)}
              >
                <div class="similar-poster">
                  {#if sim.poster_url}
                    <img src={sim.poster_url} alt={sim.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{sim.title}</div>
                  {/if}
                </div>
                <span class="similar-title">{sim.title}</span>
              </button>
            {/each}
          </div>
        </section>
      {:else if loading}
        <p style="margin:0;font-size:0.84rem;color:#94a3b8;">Loading cast &amp; similar titles…</p>
      {/if}
    </div>
  </div>
</div>

<style>
  .detail-backdrop {
    position: fixed;
    inset: 0;
    z-index: 80;
    background: rgba(2, 6, 23, 0.86);
    backdrop-filter: blur(8px);
    display: grid;
    place-items: center;
    padding: 1.25rem;
    overflow-y: auto;
  }

  .detail-sheet {
    width: min(940px, 96vw);
    max-height: 92dvh;
    overflow-y: auto;
    background: #0b1120;
    color: #f8fafc;
    border: 1px solid rgba(124, 58, 237, 0.45);
    border-radius: 20px;
    box-shadow: 0 28px 70px rgba(0, 0, 0, 0.65);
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

  .detail-close-btn {
    position: absolute;
    top: 0.9rem;
    right: 0.9rem;
    background: rgba(2, 6, 23, 0.82);
    color: #f8fafc;
    border: 1px solid rgba(148, 163, 184, 0.4);
    border-radius: 10px;
    padding: 0.42rem 0.8rem;
    font: inherit;
    font-size: 0.84rem;
    font-weight: 700;
    cursor: pointer;
  }

  .detail-close-btn:focus-visible,
  .ep-row-btn:focus-visible,
  .similar-card:focus-visible {
    outline: 2px solid #38bdf8;
    outline-offset: 2px;
  }

  .detail-content {
    padding: 1.15rem 1.4rem 1.5rem;
    display: flex;
    flex-direction: column;
    gap: 0.95rem;
  }

  .horiz-strip {
    display: flex;
    gap: 0.7rem;
    overflow-x: auto;
    padding-bottom: 0.3rem;
  }

  .cast-card {
    flex: 0 0 92px;
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 0.28rem;
  }

  .cast-card img,
  .cast-avatar-fallback {
    width: 68px;
    height: 68px;
    border-radius: 999px;
    object-fit: cover;
    border: 1px solid rgba(148, 163, 184, 0.3);
    background: #1e293b;
    display: grid;
    place-items: center;
    font-weight: 700;
    color: #cbd5e1;
  }

  .similar-card {
    flex: 0 0 118px;
    padding: 0;
    background: transparent;
    border: 2px solid transparent;
    border-radius: 10px;
    color: inherit;
    text-align: left;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
  }

  .similar-poster {
    width: 114px;
    aspect-ratio: 2 / 3;
    border-radius: 8px;
    overflow: hidden;
    background: #1e1b4b;
  }

  .similar-poster img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .similar-title {
    font-size: 0.76rem;
    font-weight: 600;
    line-height: 1.2;
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }

  .ep-row-btn {
    width: 100%;
    background: rgba(30, 41, 59, 0.72);
    color: #f8fafc;
    border: 1px solid rgba(148, 163, 184, 0.2);
    border-radius: 10px;
    padding: 0.65rem 0.9rem;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 0.75rem;
    text-align: left;
    font: inherit;
    cursor: pointer;
  }
</style>
