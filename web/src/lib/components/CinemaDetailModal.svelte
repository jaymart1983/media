<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import NZBReleasePicker from '$lib/components/NZBReleasePicker.svelte';
  import {
    discoverCache,
    formatBytes,
    formatDuration,
    getPlaybackButtonState,
    localStatusMeta,
    mediaStore,
    tmdbImageUrl,
    type CastMember,
    type DiscoverItem,
    type InteractiveRelease,
    type PreviewCandidate,
    type TitleDetails,
    type TrailerStreamMeta,
    type TVShowGroup
  } from '$lib/media.svelte';

  let {
    candidate,
    tvToken = '',
    initialOpenNzbPicker = false,
    onClose,
    onPlayItem,
    onSelectSimilar,
    onSelectActor
  }: {
    candidate: PreviewCandidate;
    tvToken?: string;
    initialOpenNzbPicker?: boolean;
    onClose: () => void;
    onPlayItem: (libraryItemId: string, startFromZero?: boolean) => void;
    onSelectSimilar?: (next: PreviewCandidate) => void;
    onSelectActor?: (actor: CastMember) => void;
  } = $props();

  let details = $state<TitleDetails | null>(null);
  let loading = $state(false);
  let actionBusy = $state(false);
  let feedback = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);
  let activeSeasonIdx = $state(0);

  // Web/PWA-only async NZB availability check + inline release picker (never runs on /tv)
  let nzbChecking = $state(false);
  let nzbChecked = $state(false);
  let nzbError = $state('');
  let nzbReleases = $state<InteractiveRelease[]>([]);
  let nzbPickerOpen = $state(false);

  // Web UI click-only trailer state (NEVER autoplays)
  let trailerPlaying = $state(false);
  let trailerLoading = $state(false);
  let trailerStream = $state<TrailerStreamMeta | null>(null);
  let trailerNativeFailed = $state(false);

  const modalTrailerKey = $derived(details?.trailer_key || candidate.trailer_key || '');
  const modalTrailerEmbedUrl = $derived(
    modalTrailerKey
      ? `https://www.youtube-nocookie.com/embed/${encodeURIComponent(modalTrailerKey)}?autoplay=1&controls=1&modestbranding=1&rel=0&playsinline=1`
      : ''
  );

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

  const nzbQualifiedCount = $derived(
    nzbReleases.filter((r) => !r.rejected && !r.is_blocklisted).length
  );

  async function checkNzbAvailability(target: PreviewCandidate, forceRefresh = false) {
    if (tvToken || !target.tmdb_id || target.tmdb_id <= 0) return;
    const cacheKey = `${target.media_type}:${target.tmdb_id}`;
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

  const castList = $derived(details?.cast?.length ? details.cast : candidate.cast || []);
  const similarList = $derived(details?.similar?.length ? details.similar : candidate.similar || []);
  const directorName = $derived(details?.director || candidate.director || '');
  const playableId = $derived(
    candidate.watch_progress?.library_item_id ||
      candidate.library_item_id ||
      details?.library_item_id ||
      showGroup?.watch_progress?.library_item_id ||
      showGroup?.seasons?.[0]?.episodes?.[0]?.id ||
      ''
  );
  const effectiveProgress = $derived(
    details?.watch_progress ||
      candidate.watch_progress ||
      candidate.library_item?.watch_progress ||
      showGroup?.watch_progress ||
      null
  );
  const effectiveDurationSec = $derived(
    effectiveProgress?.duration_sec ||
      candidate.duration_sec ||
      candidate.library_item?.duration_sec ||
      (details?.runtime_minutes ? details.runtime_minutes * 60 : 0)
  );
  const playbackState = $derived(getPlaybackButtonState(effectiveProgress, effectiveDurationSec));

  function handleModalKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      onClose();
    }
  }

  $effect(() => {
    const target = candidate;
    stopModalTrailer();
    nzbPickerOpen = Boolean(initialOpenNzbPicker && !tvToken);
    nzbReleases = [];
    nzbChecked = false;
    nzbError = '';
    void loadRichDetails(target);
    if (!tvToken && target.tmdb_id > 0) {
      void checkNzbAvailability(target);
    }
  });
</script>

<svelte:window onkeydown={handleModalKeydown} />

<!-- svelte-ignore a11y_click_events_have_key_events -->
<div
  class="detail-backdrop"
  role="dialog"
  aria-modal="true"
  aria-label={candidate.title}
  tabindex={-1}
  onclick={(e) => {
    if (e.target === e.currentTarget) onClose();
  }}
>
  <div class="detail-sheet">
    <div class="detail-hero">
      {#if details?.backdrop_url || candidate.backdrop_url || candidate.poster_url}
        <img
          src={details?.backdrop_url || candidate.backdrop_url || candidate.poster_url}
          alt=""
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
            title="{details?.title || candidate.title} Trailer"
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
        {#if !tvToken && modalTrailerKey}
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
              onclick={() => onPlayItem(playableId, playbackState.startFromZero)}
            >
              {playbackState.label}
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
          {#if !tvToken && candidate.tmdb_id > 0}
            <button
              type="button"
              class="nzb-avail-btn"
              class:available={nzbChecked && nzbQualifiedCount > 0}
              class:active={nzbPickerOpen}
              onclick={() => {
                nzbPickerOpen = !nzbPickerOpen;
                if (nzbPickerOpen && !nzbChecked && !nzbChecking) {
                  void checkNzbAvailability(candidate);
                }
              }}
              title="Inspect & pick available Usenet NZB releases"
            >
              {#if nzbChecking}
                <span class="nzb-spinner" aria-hidden="true"></span>
                <span>Checking NZBs…</span>
              {:else if nzbQualifiedCount > 0}
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M12 3v12" />
                  <path d="m7 10 5 5 5-5" />
                  <path d="M5 20h14" />
                </svg>
                <span>NZB · {nzbQualifiedCount} available</span>
              {:else if nzbReleases.length > 0}
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M12 3v12" />
                  <path d="m7 10 5 5 5-5" />
                  <path d="M5 20h14" />
                </svg>
                <span>NZB · {nzbReleases.length} filtered</span>
              {:else}
                <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                  <path d="M12 3v12" />
                  <path d="m7 10 5 5 5-5" />
                  <path d="M5 20h14" />
                </svg>
                <span>No NZBs yet</span>
              {/if}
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
        {#if details?.availability_label}
          <span class="status-pill info">{details.availability_label}</span>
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

      {#if !tvToken && nzbPickerOpen && candidate.tmdb_id > 0}
        <NZBReleasePicker
          title={details?.title || candidate.title}
          mediaType={details?.media_type || candidate.media_type}
          tmdbId={details?.tmdb_id || candidate.tmdb_id}
          year={details?.year || candidate.year || 0}
          posterUrl={details?.poster_url || candidate.poster_url || ''}
          releases={nzbReleases}
          loading={nzbChecking}
          error={nzbError}
          onRefresh={() => void checkNzbAvailability(candidate, true)}
          onGrabbed={(relTitle) => {
            feedback = { tone: 'ok', text: `Grabbed "${relTitle}" via Native Usenet Engine!` };
          }}
        />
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
                {@const epPlay = getPlaybackButtonState(ep.watch_progress, ep.duration_sec)}
                <button
                  type="button"
                  class="ep-row-btn"
                  data-tv-focusable
                  onclick={() => onPlayItem(ep.id, epPlay.startFromZero)}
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
                  <span style="color:#a78bfa;font-weight:700;white-space:nowrap;">{epPlay.label}</span>
                </button>
              {/each}
            </div>
          {/if}
        </section>
      {/if}

      <!-- Actors / Cast Row (Clickable to filter by actor) -->
      {#if castList.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.5rem;">
          <h3 style="margin:0;font-size:0.98rem;">Cast &amp; Actors</h3>
          <div class="horiz-strip">
            {#each castList.slice(0, 10) as actor (`${actor.id || 0}-${actor.name}`)}
              <button
                type="button"
                class="cast-card"
                data-tv-focusable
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
    right: 1rem;
    bottom: 1rem;
    z-index: 2;
    display: inline-flex;
    align-items: center;
    gap: 0.38rem;
    padding: 0.44rem 0.85rem;
    border-radius: 999px;
    border: 1px solid rgba(255, 255, 255, 0.28);
    background: rgba(15, 23, 42, 0.86);
    color: #f8fafc;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 600;
    cursor: pointer;
    backdrop-filter: blur(6px);
    transition: background 140ms ease, border-color 140ms ease, transform 140ms ease;
  }

  .detail-trailer-btn:hover,
  .detail-trailer-btn:focus-visible {
    background: rgba(124, 58, 237, 0.92);
    border-color: rgba(196, 181, 253, 0.7);
    transform: translateY(-1px);
    outline: none;
  }

  .detail-trailer-close {
    position: absolute;
    top: 0.75rem;
    right: 0.75rem;
    z-index: 3;
    display: inline-flex;
    align-items: center;
    gap: 0.25rem;
    padding: 0.32rem 0.7rem;
    border-radius: 999px;
    border: 1px solid rgba(255, 255, 255, 0.25);
    background: rgba(15, 23, 42, 0.86);
    color: #f8fafc;
    font: inherit;
    font-size: 0.76rem;
    font-weight: 600;
    cursor: pointer;
    backdrop-filter: blur(6px);
  }

  .detail-trailer-close:hover,
  .detail-trailer-close:focus-visible {
    background: rgba(220, 38, 38, 0.88);
    border-color: rgba(252, 165, 165, 0.7);
    outline: none;
  }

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
    padding: 0.25rem;
    background: transparent;
    border: 2px solid transparent;
    border-radius: 10px;
    color: inherit;
    font: inherit;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 0.28rem;
    transition: border-color 120ms ease, transform 120ms ease;
  }

  .cast-card:hover,
  .cast-card:focus-visible {
    border-color: #7c3aed;
    transform: translateY(-2px);
    outline: none;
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

  .nzb-avail-btn {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    padding: 0.42rem 0.78rem;
    border-radius: 999px;
    border: 1px solid rgba(148, 163, 184, 0.35);
    background: rgba(30, 41, 59, 0.72);
    color: #cbd5e1;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 600;
    cursor: pointer;
    transition: border-color 140ms ease, background 140ms ease, color 140ms ease;
  }
  .nzb-avail-btn:hover {
    border-color: #38bdf8;
    color: #f8fafc;
  }
  .nzb-avail-btn.available {
    border-color: rgba(16, 185, 129, 0.65);
    background: rgba(16, 185, 129, 0.18);
    color: #34d399;
  }
  .nzb-avail-btn.active {
    box-shadow: 0 0 0 2px rgba(16, 185, 129, 0.38);
  }
  .nzb-spinner {
    width: 12px;
    height: 12px;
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
</style>
