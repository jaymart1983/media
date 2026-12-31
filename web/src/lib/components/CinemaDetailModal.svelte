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
    type TVShowGroup,
    type WatchProgress
  } from '$lib/media.svelte';

  interface TVEpisodeMonitorView {
    season_number: number;
    episode_number: number;
    name: string;
    air_date?: string;
    overview?: string;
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
  }

  interface TVSeasonMonitorView {
    season_number: number;
    name: string;
    monitored: boolean;
    owned_count: number;
    missing_count: number;
    upcoming_count?: number;
    next_air_date?: string;
    total_count: number;
    episodes: TVEpisodeMonitorView[];
  }

  type TVDrillLevel = 'show' | 'season' | 'episode';
  type TVDownloadScope = 'show' | 'season' | 'episode';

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

  // TV Show drill-down (Show -> Seasons -> Episodes) + Monitor New Episodes state
  let tvSeasons = $state<TVSeasonMonitorView[]>([]);
  let tvSeasonsLoading = $state(false);
  let tvMonitorMode = $state<'all' | 'future' | 'missing' | 'none'>('none');
  let tvMonitorSaving = $state(false);
  let drillLevel = $state<TVDrillLevel>('show');
  let selectedSeasonNum = $state<number | null>(null);
  let selectedEpisodeNum = $state<number | null>(null);
  let downloadScope = $state<TVDownloadScope>('show');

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

  const isTV = $derived((details?.media_type || candidate.media_type) === 'tv');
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

  const tvSummary = $derived.by(() => {
    let owned = 0;
    let missing = 0;
    let upcoming = 0;
    let total = 0;
    let nextAir = '';
    for (const s of tvSeasons) {
      owned += s.owned_count || 0;
      missing += s.missing_count || 0;
      total += s.total_count || s.episodes.length;
      const up =
        s.upcoming_count !== undefined
          ? s.upcoming_count
          : s.episodes.filter((e) => !e.owned && !e.aired).length;
      upcoming += up;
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
    return { owned, missing, upcoming, total, nextAir };
  });

  const monitorNewEpisodes = $derived(tvMonitorMode !== 'none');

  function formatAirDate(raw?: string): string {
    if (!raw) return 'TBA';
    const d = new Date(`${raw}T00:00:00`);
    if (Number.isNaN(d.getTime())) return raw;
    return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' });
  }

  function pad2(n: number): string {
    return String(Math.max(0, n)).padStart(2, '0');
  }

  function drillToShow() {
    drillLevel = 'show';
    selectedSeasonNum = null;
    selectedEpisodeNum = null;
    downloadScope = 'show';
  }

  function drillToSeason(seasonNum: number) {
    selectedSeasonNum = seasonNum;
    selectedEpisodeNum = null;
    drillLevel = 'season';
    downloadScope = 'season';
  }

  function drillToEpisode(seasonNum: number, episodeNum: number) {
    selectedSeasonNum = seasonNum;
    selectedEpisodeNum = episodeNum;
    drillLevel = 'episode';
    downloadScope = 'episode';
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

  const nzbQualifiedCount = $derived(
    nzbReleases.filter((r) => !r.rejected && !r.is_blocklisted).length
  );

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

  function fallbackSeasonsFromGroup(group?: TVShowGroup): TVSeasonMonitorView[] {
    if (!group || !group.seasons || group.seasons.length === 0) return [];
    return group.seasons.map((s) => ({
      season_number: s.season_number,
      name: `Season ${s.season_number}`,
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
    tvSeasonsLoading = true;
    try {
      const res = await reqJSON<{
        monitor: { monitor_mode?: 'all' | 'future' | 'missing' | 'none' };
        seasons: TVSeasonMonitorView[];
      }>(`/api/tv/${target.tmdb_id}/monitor`);
      tvMonitorMode = res.monitor?.monitor_mode || 'none';
      tvSeasons = res.seasons && res.seasons.length > 0 ? res.seasons : fallbackSeasonsFromGroup(target.show_group);
    } catch {
      tvSeasons = fallbackSeasonsFromGroup(target.show_group);
    } finally {
      tvSeasonsLoading = false;
    }
  }

  async function toggleMonitorNewEpisodes(checked: boolean) {
    const tmdbID = details?.tmdb_id || candidate.tmdb_id;
    const title = details?.title || candidate.title;
    if (!tmdbID || tvMonitorSaving) return;
    const nextMode: 'future' | 'none' = checked ? 'future' : 'none';
    const prevMode = tvMonitorMode;
    tvMonitorMode = nextMode;
    tvMonitorSaving = true;
    try {
      await reqJSON(`/api/tv/${tmdbID}/monitor`, {
        method: 'PUT',
        body: JSON.stringify({
          title,
          monitor_mode: nextMode,
          seasons: tvSeasons.map((s) => ({
            season_number: s.season_number,
            monitored: checked
          }))
        })
      });
      feedback = {
        tone: 'ok',
        text: checked
          ? `Monitoring ${title} — new episodes will download automatically as they release.`
          : `Stopped monitoring new episodes for ${title}.`
      };
    } catch (e) {
      tvMonitorMode = prevMode;
      feedback = {
        tone: 'danger',
        text: e instanceof Error ? e.message : 'Unable to save episode monitoring'
      };
    } finally {
      tvMonitorSaving = false;
    }
  }

  const effectiveDownloadTarget = $derived.by(() => {
    if (!isTV) {
      return { season: 0, episode: 0, label: 'Download' };
    }
    if (downloadScope === 'episode' && selectedEpisode) {
      return {
        season: selectedEpisode.season_number,
        episode: selectedEpisode.episode_number,
        label: `Download S${pad2(selectedEpisode.season_number)}E${pad2(selectedEpisode.episode_number)}`
      };
    }
    if (downloadScope === 'season' && selectedSeason) {
      return {
        season: selectedSeason.season_number,
        episode: 0,
        label: `Download Season ${selectedSeason.season_number}`
      };
    }
    return { season: 0, episode: 0, label: 'Download Show' };
  });

  async function startDownload(explicitSeason?: number, explicitEpisode?: number) {
    const tmdbID = details?.tmdb_id || candidate.tmdb_id;
    const mediaType = details?.media_type || candidate.media_type;
    const title = details?.title || candidate.title;
    if (!tmdbID || actionBusy) return;

    const seasonNum =
      explicitSeason !== undefined ? explicitSeason : effectiveDownloadTarget.season;
    const epNum =
      explicitEpisode !== undefined ? explicitEpisode : effectiveDownloadTarget.episode;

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
          season_number: seasonNum,
          episode_number: epNum,
          search_now: true
        })
      });
      const scopeDesc =
        epNum > 0
          ? `${title} S${pad2(seasonNum)}E${pad2(epNum)}`
          : seasonNum > 0
            ? `${title} Season ${seasonNum}`
            : title;
      feedback = { tone: 'ok', text: `Started download pipeline for ${scopeDesc}!` };
      if (!tvToken) void mediaStore.refreshActivities();
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Download failed' };
    } finally {
      actionBusy = false;
    }
  }

  async function addToList() {
    const tmdbID = details?.tmdb_id || candidate.tmdb_id;
    const mediaType = details?.media_type || candidate.media_type;
    const title = details?.title || candidate.title;
    if (!tmdbID || actionBusy) return;
    actionBusy = true;
    feedback = null;
    try {
      const res = await reqJSON<{ message?: string; downloaded?: boolean }>('/api/list/add', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: tmdbID,
          media_type: mediaType,
          title,
          year: details?.year || candidate.year || 0,
          release_date: details?.release_date || candidate.release_date || '',
          poster_url: details?.poster_url || candidate.poster_url || '',
          backdrop_url: details?.backdrop_url || candidate.backdrop_url || '',
          on_installed_app: false
        })
      });
      if (details) details = { ...details, in_watchlist: true };
      feedback = { tone: 'ok', text: res.message || `Added ${title} to your List!` };
      if (!tvToken && res.downloaded) void mediaStore.refreshActivities();
    } catch (e) {
      feedback = { tone: 'danger', text: e instanceof Error ? e.message : 'Failed to add to List' };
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
  const firstOwnedTVEpisode = $derived.by<TVEpisodeMonitorView | null>(() => {
    for (const s of tvSeasons) {
      for (const e of s.episodes) {
        if (e.owned && e.library_item_id) return e;
      }
    }
    return null;
  });
  const playableId = $derived.by(() => {
    if (drillLevel === 'episode' && selectedEpisode) {
      return selectedEpisode.owned && selectedEpisode.library_item_id ? selectedEpisode.library_item_id : '';
    }
    return (
      candidate.watch_progress?.library_item_id ||
      candidate.library_item_id ||
      details?.library_item_id ||
      showGroup?.watch_progress?.library_item_id ||
      showGroup?.seasons?.[0]?.episodes?.[0]?.id ||
      firstOwnedTVEpisode?.library_item_id ||
      ''
    );
  });
  const effectiveProgress = $derived(
    drillLevel === 'episode' && selectedEpisode
      ? selectedEpisode.watch_progress || null
      : details?.watch_progress ||
          candidate.watch_progress ||
          candidate.library_item?.watch_progress ||
          showGroup?.watch_progress ||
          null
  );
  const effectiveDurationSec = $derived(
    drillLevel === 'episode' && selectedEpisode
      ? selectedEpisode.duration_sec || 0
      : effectiveProgress?.duration_sec ||
          candidate.duration_sec ||
          candidate.library_item?.duration_sec ||
          (details?.runtime_minutes ? details.runtime_minutes * 60 : 0)
  );
  const playbackState = $derived(getPlaybackButtonState(effectiveProgress, effectiveDurationSec));

  function handleModalKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.preventDefault();
      if (drillLevel === 'episode' && selectedSeasonNum !== null) {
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
    downloadScope = 'show';
    tvSeasons = [];
    tvMonitorMode = 'none';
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
        <button
          type="button"
          class="detail-close-btn"
          onclick={onClose}
          aria-label="Close details"
          title="Close (Esc)"
        >
          ✕
        </button>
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
      <div class="detail-header-row">
        <div style="min-width:0;">
          <h2 class="detail-title">{details?.title || candidate.title}</h2>
          {#if details?.tagline}
            <p class="detail-tagline">{details.tagline}</p>
          {/if}
        </div>

        <div class="detail-actions">
          {#if playableId}
            <button
              type="button"
              class="mwap-btn mwap-btn-primary"
              data-tv-focusable
              onclick={() => onPlayItem(playableId, playbackState.startFromZero)}
            >
              {drillLevel === 'episode' && selectedEpisode
                ? `▶ Play S${pad2(selectedEpisode.season_number)}E${pad2(selectedEpisode.episode_number)}`
                : playbackState.label}
            </button>
          {/if}

          {#if candidate.tmdb_id > 0 && (isTV || !playableId || nzbQualifiedCount > 0)}
            <div class="download-split">
              <button
                type="button"
                class="mwap-btn"
                class:mwap-btn-primary={!playableId}
                class:download-ready-btn={Boolean(playableId)}
                disabled={actionBusy}
                data-tv-focusable
                onclick={() => void startDownload()}
              >
                {actionBusy ? 'Starting…' : `⬇ ${effectiveDownloadTarget.label}`}
              </button>

              {#if isTV && drillLevel !== 'show'}
                <select
                  class="scope-select"
                  aria-label="Download scope"
                  bind:value={downloadScope}
                >
                  {#if drillLevel === 'episode' && selectedEpisode}
                    <option value="episode">
                      Episode S{pad2(selectedEpisode.season_number)}E{pad2(selectedEpisode.episode_number)}
                    </option>
                  {/if}
                  {#if selectedSeason}
                    <option value="season">Season {selectedSeason.season_number}</option>
                  {/if}
                  <option value="show">Entire Show</option>
                </select>
              {/if}
            </div>
          {/if}

          {#if !details?.in_watchlist && !playableId && candidate.tmdb_id > 0}
            <button
              type="button"
              class="mwap-btn"
              disabled={actionBusy}
              data-tv-focusable
              onclick={() => void addToList()}
            >
              + Add to List
            </button>
          {/if}
        </div>
      </div>

      <!-- Info Pills Row (including NZB count pill & TV owned/missing/next air pills) -->
      <div class="detail-pills">
        {#if details?.local_status || candidate.local_status}
          {@const st = localStatusMeta(details?.local_status || candidate.local_status || '')}
          <span class="status-pill {st.tone}">{st.label}</span>
        {/if}
        {#if details?.year || candidate.year}<span class="status-pill muted">{details?.year || candidate.year}</span>{/if}
        {#if (details?.vote_average || candidate.vote_average || 0) > 0}
          <span class="status-pill warn">★ {(details?.vote_average || candidate.vote_average || 0).toFixed(1)}</span>
        {/if}
        {#if details?.runtime_minutes}<span class="status-pill muted">{details.runtime_minutes} min</span>{/if}
        {#if isTV && tvSeasons.length > 0}
          <span class="status-pill info">
            {tvSeasons.length} {tvSeasons.length === 1 ? 'Season' : 'Seasons'} · {tvSummary.owned}/{tvSummary.total} Episodes
          </span>
          {#if tvSummary.missing > 0}
            <span class="status-pill warn">{tvSummary.missing} Missing</span>
          {/if}
          {#if tvSummary.nextAir}
            <span class="status-pill info">Next: {formatAirDate(tvSummary.nextAir)}</span>
          {/if}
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
                  effectiveDownloadTarget.season,
                  effectiveDownloadTarget.episode
                );
              }
            }}
            title="Tap to inspect or manually pick Usenet NZB releases"
          >
            {#if nzbChecking}
              <span class="nzb-spinner" aria-hidden="true"></span>
              <span>Checking NZBs…</span>
            {:else if nzbQualifiedCount > 0}
              <span>{nzbQualifiedCount} NZBs</span>
            {:else if nzbReleases.length > 0}
              <span>{nzbReleases.length} filtered NZBs</span>
            {:else}
              <span>0 NZBs</span>
            {/if}
          </button>
        {/if}
        {#if candidate.height}<span class="status-pill info">{candidate.height >= 2000 ? '4K UHD' : `${candidate.height}p`}</span>{/if}
        {#if candidate.hdr}<span class="status-pill warn">HDR</span>{/if}
        {#if candidate.audio_channels && candidate.audio_channels >= 6}<span class="status-pill ok">5.1 Surround</span>{/if}
        {#if directorName}
          <span class="status-pill muted">{isTV ? 'Creator' : 'Director'}: {directorName}</span>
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
          season={effectiveDownloadTarget.season}
          episode={effectiveDownloadTarget.episode}
          releases={nzbReleases}
          loading={nzbChecking}
          error={nzbError}
          onRefresh={() =>
            void checkNzbAvailability(
              candidate,
              true,
              effectiveDownloadTarget.season,
              effectiveDownloadTarget.episode
            )}
          onGrabbed={(relTitle) => {
            feedback = { tone: 'ok', text: `Grabbed "${relTitle}" via Native Usenet Engine!` };
          }}
        />
      {/if}

      {#if details?.overview || candidate.overview}
        <p class="detail-overview">
          {details?.overview || candidate.overview}
        </p>
      {/if}

      <!-- TV Show Monitor Checkbox + Drill-Down (Show -> Seasons -> Episodes with Air Dates & Missing Status) -->
      {#if isTV}
        <section class="tv-drill-card">
          <div class="tv-monitor-bar">
            <label class="tv-monitor-checkbox">
              <input
                type="checkbox"
                checked={monitorNewEpisodes}
                disabled={tvMonitorSaving || candidate.tmdb_id <= 0}
                onchange={(e) => void toggleMonitorNewEpisodes((e.currentTarget as HTMLInputElement).checked)}
              />
              <span>
                <strong>Monitor new episodes</strong>
                <small>Auto-download new episodes as they release</small>
              </span>
            </label>
          </div>

          {#if tvSeasonsLoading && tvSeasons.length === 0}
            <p class="tv-drill-muted">Loading seasons &amp; episode schedule…</p>
          {:else if tvSeasons.length === 0}
            <p class="tv-drill-muted">No season or episode schedule available on TMDB yet.</p>
          {:else if drillLevel === 'show'}
            <!-- LEVEL 0: Show -> Seasons List -->
            <div class="tv-drill-header">
              <h3>Seasons ({tvSeasons.length})</h3>
              <span class="tv-drill-sub">Tap a season to view episodes &amp; air dates</span>
            </div>
            <div class="tv-drill-list">
              {#each tvSeasons as sea (sea.season_number)}
                {@const upcomingCount =
                  sea.upcoming_count !== undefined
                    ? sea.upcoming_count
                    : sea.episodes.filter((e) => !e.owned && !e.aired).length}
                <button
                  type="button"
                  class="tv-drill-row"
                  data-tv-focusable
                  onclick={() => drillToSeason(sea.season_number)}
                >
                  <div class="tv-drill-row-main">
                    <strong>{sea.name || `Season ${sea.season_number}`}</strong>
                    <div class="tv-drill-meta">
                      <span>{sea.owned_count}/{sea.total_count} in library</span>
                      {#if sea.missing_count > 0}
                        <span class="meta-warn">· {sea.missing_count} missing</span>
                      {/if}
                      {#if upcomingCount > 0}
                        <span class="meta-info">
                          · {upcomingCount} upcoming{sea.next_air_date ? ` (${formatAirDate(sea.next_air_date)})` : ''}
                        </span>
                      {/if}
                    </div>
                  </div>
                  <span class="tv-drill-chevron" aria-hidden="true">›</span>
                </button>
              {/each}
            </div>
          {:else if drillLevel === 'season' && selectedSeason}
            <!-- LEVEL 1: Season -> Episodes List -->
            <div class="tv-drill-breadcrumb">
              <button type="button" class="tv-crumb-btn" onclick={drillToShow}>
                ← All Seasons
              </button>
              <span class="tv-crumb-title">
                {selectedSeason.name || `Season ${selectedSeason.season_number}`}
                <small>({selectedSeason.owned_count}/{selectedSeason.total_count})</small>
              </span>
            </div>

            <div class="tv-drill-list">
              {#each selectedSeason.episodes as ep (`s${ep.season_number}e${ep.episode_number}`)}
                <button
                  type="button"
                  class="tv-drill-row"
                  data-tv-focusable
                  onclick={() => drillToEpisode(ep.season_number, ep.episode_number)}
                >
                  <div class="tv-drill-row-main">
                    <div class="tv-ep-heading">
                      <span class="tv-ep-code">E{pad2(ep.episode_number)}</span>
                      <strong>{ep.name || `Episode ${ep.episode_number}`}</strong>
                    </div>
                    <div class="tv-drill-meta">
                      <span>
                        {#if ep.aired}
                          Aired {formatAirDate(ep.air_date)}
                        {:else if ep.air_date}
                          Releases {formatAirDate(ep.air_date)}
                        {:else}
                          Air date TBA
                        {/if}
                      </span>
                      {#if ep.owned && ep.height}
                        <span>
                          · {ep.height >= 2000 ? '4K' : `${ep.height}p`}{ep.hdr ? ' HDR' : ''}{ep.audio_channels && ep.audio_channels >= 6 ? ' 5.1' : ''}
                        </span>
                      {/if}
                    </div>
                  </div>
                  <div class="tv-drill-row-right">
                    {#if ep.owned}
                      <span class="status-pill ok">In Library</span>
                    {:else if ep.aired}
                      <span class="status-pill warn">Missing</span>
                    {:else if ep.air_date}
                      <span class="status-pill info">Upcoming</span>
                    {:else}
                      <span class="status-pill muted">TBA</span>
                    {/if}
                    <span class="tv-drill-chevron" aria-hidden="true">›</span>
                  </div>
                </button>
              {/each}
            </div>
          {:else if drillLevel === 'episode' && selectedSeason && selectedEpisode}
            <!-- LEVEL 2: Specific Episode Details -->
            <div class="tv-drill-breadcrumb">
              <button type="button" class="tv-crumb-btn" onclick={drillToShow}>
                Seasons
              </button>
              <span class="tv-crumb-sep">/</span>
              <button
                type="button"
                class="tv-crumb-btn"
                onclick={() => drillToSeason(selectedSeason.season_number)}
              >
                ← Season {selectedSeason.season_number}
              </button>
              <span class="tv-crumb-title">
                S{pad2(selectedEpisode.season_number)}E{pad2(selectedEpisode.episode_number)}
              </span>
            </div>

            <div class="tv-ep-detail-box">
              <div class="tv-ep-detail-top">
                <div style="min-width:0;">
                  <h4 style="margin:0;font-size:1rem;">
                    S{pad2(selectedEpisode.season_number)}E{pad2(selectedEpisode.episode_number)}
                    {selectedEpisode.name ? ` — ${selectedEpisode.name}` : ''}
                  </h4>
                  <div class="tv-drill-meta" style="margin-top:0.25rem;">
                    {#if selectedEpisode.aired}
                      <span>Aired {formatAirDate(selectedEpisode.air_date)}</span>
                    {:else if selectedEpisode.air_date}
                      <span>Releases {formatAirDate(selectedEpisode.air_date)}</span>
                    {:else}
                      <span>Air date TBA</span>
                    {/if}
                    {#if selectedEpisode.owned}
                      {#if selectedEpisode.height}
                        <span>· {selectedEpisode.height >= 2000 ? '4K' : `${selectedEpisode.height}p`}</span>
                      {/if}
                      {#if selectedEpisode.hdr}<span>· HDR</span>{/if}
                      {#if selectedEpisode.audio_channels && selectedEpisode.audio_channels >= 6}<span>· 5.1</span>{/if}
                      {#if selectedEpisode.duration_sec}<span>· {formatDuration(selectedEpisode.duration_sec)}</span>{/if}
                      {#if selectedEpisode.size_bytes}<span>· {formatBytes(selectedEpisode.size_bytes)}</span>{/if}
                    {/if}
                  </div>
                </div>
                <div>
                  {#if selectedEpisode.owned}
                    <span class="status-pill ok">In Library</span>
                  {:else if selectedEpisode.aired}
                    <span class="status-pill warn">Missing</span>
                  {:else if selectedEpisode.air_date}
                    <span class="status-pill info">Upcoming</span>
                  {:else}
                    <span class="status-pill muted">TBA</span>
                  {/if}
                </div>
              </div>

              {#if selectedEpisode.overview}
                <p class="tv-ep-overview">{selectedEpisode.overview}</p>
              {/if}

              <div class="tv-ep-actions">
                {#if selectedEpisode.owned && selectedEpisode.library_item_id}
                  {@const epPlay = getPlaybackButtonState(selectedEpisode.watch_progress, selectedEpisode.duration_sec || 0)}
                  <button
                    type="button"
                    class="mwap-btn mwap-btn-primary"
                    onclick={() => onPlayItem(selectedEpisode.library_item_id || '', epPlay.startFromZero)}
                  >
                    {epPlay.label}
                  </button>
                {/if}
                <button
                  type="button"
                  class="mwap-btn"
                  class:mwap-btn-primary={!selectedEpisode.owned}
                  disabled={actionBusy}
                  onclick={() =>
                    void startDownload(selectedEpisode.season_number, selectedEpisode.episode_number)}
                >
                  {actionBusy
                    ? 'Starting…'
                    : `⬇ Download S${pad2(selectedEpisode.season_number)}E${pad2(selectedEpisode.episode_number)}`}
                </button>
                <button
                  type="button"
                  class="mwap-btn"
                  disabled={actionBusy}
                  onclick={() => void startDownload(selectedEpisode.season_number, 0)}
                >
                  ⬇ Season {selectedEpisode.season_number}
                </button>
                <button
                  type="button"
                  class="mwap-btn"
                  disabled={actionBusy}
                  onclick={() => void startDownload(0, 0)}
                >
                  ⬇ Entire Show
                </button>
              </div>
            </div>
          {/if}
        </section>
      {/if}

      {#if details?.watch_providers && details.watch_providers.length > 0}
        <div class="chip-row">
          {#each details.watch_providers.slice(0, 8) as wp (`${wp.category}-${wp.id}`)}
            <span class="status-pill muted">{wp.name} · {wp.category}</span>
          {/each}
        </div>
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
    top: 0.7rem;
    right: 0.7rem;
    z-index: 3;
    width: 34px;
    height: 34px;
    padding: 0;
    border-radius: 999px;
    border: 1px solid rgba(255, 255, 255, 0.25);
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
    background: rgba(124, 58, 237, 0.9);
    border-color: rgba(196, 181, 253, 0.75);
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

  .detail-content {
    padding: 1.15rem 1.35rem 1.5rem;
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
    min-width: 0;
  }

  .detail-header-row {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 0.85rem;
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

  .detail-actions {
    display: flex;
    gap: 0.45rem;
    flex-wrap: wrap;
    align-items: center;
  }

  .download-split {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
    flex-wrap: wrap;
  }

  .download-ready-btn {
    border-color: rgba(16, 185, 129, 0.65);
    background: rgba(16, 185, 129, 0.16);
    color: #34d399;
  }

  .scope-select {
    background: #131c31;
    color: #f8fafc;
    border: 1px solid rgba(148, 163, 184, 0.35);
    border-radius: 9px;
    padding: 0.44rem 0.6rem;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 600;
    cursor: pointer;
  }

  .detail-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 0.38rem;
    align-items: center;
  }

  .nzb-info-pill {
    display: inline-flex;
    align-items: center;
    gap: 0.32rem;
    padding: 0.18rem 0.56rem;
    border-radius: 999px;
    border: 1px solid rgba(148, 163, 184, 0.32);
    background: rgba(30, 41, 59, 0.72);
    color: #cbd5e1;
    font: inherit;
    font-size: 0.75rem;
    font-weight: 600;
    line-height: 1.3;
    cursor: pointer;
  }

  .nzb-info-pill.has-nzb {
    border-color: rgba(16, 185, 129, 0.55);
    background: rgba(16, 185, 129, 0.16);
    color: #34d399;
  }

  .nzb-info-pill.active {
    box-shadow: 0 0 0 2px rgba(16, 185, 129, 0.38);
  }

  .detail-overview {
    margin: 0;
    line-height: 1.55;
    font-size: 0.93rem;
    color: #cbd5e1;
  }

  /* TV Show Monitor Checkbox + Drill-Down (Show -> Seasons -> Episodes) */
  .tv-drill-card {
    background: rgba(15, 23, 42, 0.72);
    border: 1px solid rgba(148, 163, 184, 0.2);
    border-radius: 14px;
    padding: 0.85rem;
    display: flex;
    flex-direction: column;
    gap: 0.7rem;
  }

  .tv-monitor-bar {
    padding-bottom: 0.65rem;
    border-bottom: 1px solid rgba(148, 163, 184, 0.16);
  }

  .tv-monitor-checkbox {
    display: flex;
    align-items: flex-start;
    gap: 0.6rem;
    cursor: pointer;
    user-select: none;
  }

  .tv-monitor-checkbox input[type='checkbox'] {
    width: 18px;
    height: 18px;
    margin-top: 0.1rem;
    accent-color: #7c3aed;
    cursor: pointer;
    flex-shrink: 0;
  }

  .tv-monitor-checkbox span {
    display: flex;
    flex-direction: column;
    gap: 0.1rem;
    font-size: 0.88rem;
  }

  .tv-monitor-checkbox small {
    color: #94a3b8;
    font-size: 0.76rem;
  }

  .tv-drill-header {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 0.5rem;
    flex-wrap: wrap;
  }

  .tv-drill-header h3 {
    margin: 0;
    font-size: 0.96rem;
  }

  .tv-drill-sub,
  .tv-drill-muted {
    margin: 0;
    font-size: 0.78rem;
    color: #94a3b8;
  }

  .tv-drill-breadcrumb {
    display: flex;
    align-items: center;
    gap: 0.45rem;
    flex-wrap: wrap;
  }

  .tv-crumb-btn {
    background: rgba(30, 41, 59, 0.9);
    color: #e2e8f0;
    border: 1px solid rgba(148, 163, 184, 0.28);
    border-radius: 8px;
    padding: 0.28rem 0.6rem;
    font: inherit;
    font-size: 0.8rem;
    font-weight: 600;
    cursor: pointer;
  }

  .tv-crumb-btn:hover {
    border-color: #7c3aed;
    color: #fff;
  }

  .tv-crumb-sep {
    color: #64748b;
    font-size: 0.82rem;
  }

  .tv-crumb-title {
    font-weight: 700;
    font-size: 0.9rem;
    color: #f8fafc;
  }

  .tv-crumb-title small {
    color: #94a3b8;
    font-weight: 500;
  }

  .tv-drill-list {
    display: flex;
    flex-direction: column;
    gap: 0.42rem;
    max-height: 320px;
    overflow-y: auto;
  }

  .tv-drill-row {
    width: 100%;
    box-sizing: border-box;
    background: rgba(30, 41, 59, 0.68);
    color: #f8fafc;
    border: 1px solid rgba(148, 163, 184, 0.18);
    border-radius: 10px;
    padding: 0.6rem 0.78rem;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 0.65rem;
    text-align: left;
    font: inherit;
    cursor: pointer;
    transition: border-color 120ms ease, background 120ms ease;
  }

  .tv-drill-row:hover,
  .tv-drill-row:focus-visible {
    border-color: #7c3aed;
    background: rgba(30, 41, 59, 0.95);
    outline: none;
  }

  .tv-drill-row-main {
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 0.18rem;
  }

  .tv-ep-heading {
    display: flex;
    align-items: baseline;
    gap: 0.4rem;
    font-size: 0.88rem;
  }

  .tv-ep-code {
    color: #a78bfa;
    font-weight: 700;
    font-size: 0.8rem;
    flex-shrink: 0;
  }

  .tv-drill-meta {
    display: flex;
    flex-wrap: wrap;
    gap: 0.28rem;
    font-size: 0.74rem;
    color: #94a3b8;
  }

  .meta-warn {
    color: #fbbf24;
    font-weight: 600;
  }

  .meta-info {
    color: #38bdf8;
    font-weight: 600;
  }

  .tv-drill-row-right {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    flex-shrink: 0;
  }

  .tv-drill-chevron {
    color: #94a3b8;
    font-size: 1.2rem;
    line-height: 1;
    font-weight: 600;
  }

  .tv-ep-detail-box {
    background: rgba(30, 41, 59, 0.55);
    border: 1px solid rgba(148, 163, 184, 0.2);
    border-radius: 10px;
    padding: 0.75rem 0.85rem;
    display: flex;
    flex-direction: column;
    gap: 0.65rem;
  }

  .tv-ep-detail-top {
    display: flex;
    justify-content: space-between;
    align-items: flex-start;
    gap: 0.6rem;
    flex-wrap: wrap;
  }

  .tv-ep-overview {
    margin: 0;
    font-size: 0.86rem;
    line-height: 1.48;
    color: #cbd5e1;
  }

  .tv-ep-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.4rem;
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
    width: 64px;
    height: 64px;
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
    flex: 0 0 112px;
    padding: 0 0 0.35rem;
    background: transparent;
    border: 2px solid transparent;
    border-radius: 10px;
    color: inherit;
    text-align: left;
    cursor: pointer;
    display: flex;
    flex-direction: column;
    gap: 0.32rem;
  }

  .similar-card:focus-visible {
    outline: 2px solid #38bdf8;
    outline-offset: 2px;
  }

  .similar-poster {
    width: 108px;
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
    line-height: 1.25;
    display: -webkit-box;
    line-clamp: 2;
    -webkit-line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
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

  /* Mobile / Phone PWA (matches AppShell 820px breakpoint): symmetric borders on all 4 sides & clean clearance above bottom tab bar */
  @media (max-width: 820px) {
    .detail-backdrop {
      align-items: stretch;
      padding:
        calc(0.65rem + env(safe-area-inset-top, 0px))
        0.65rem
        calc(84px + env(safe-area-inset-bottom, 0px))
        0.65rem;
    }

    .detail-sheet {
      width: 100%;
      max-height: 100%;
      border-radius: 16px;
    }

    .detail-hero {
      aspect-ratio: 16 / 9;
      max-height: 215px;
    }

    .detail-content {
      padding: 0.9rem 0.95rem 2rem;
      gap: 0.8rem;
    }

    .detail-title {
      font-size: 1.38rem;
    }

    .tv-drill-list {
      max-height: 280px;
    }
  }
</style>
