<script lang="ts">
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { apiFetch } from '@mwap/ui';
  import CinemaDetailModal from '$lib/components/CinemaDetailModal.svelte';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import CinemaPreviewPane from '$lib/components/CinemaPreviewPane.svelte';
  import GridZoomControl from '$lib/components/GridZoomControl.svelte';
  import LibraryScanBanner from '$lib/components/LibraryScanBanner.svelte';
  import NZBReleasePicker from '$lib/components/NZBReleasePicker.svelte';
  import SmartPlayMenu from '$lib/components/SmartPlayMenu.svelte';
  import ViewerStatusDots from '$lib/components/ViewerStatusDots.svelte';
  import {
    isTouchOrCompactViewport,
    matchesViewerFilter,
    mediaStore,
    type HouseholdViewer,
    type InteractiveRelease,
    type PreviewCandidate,
    type TVShowGroup,
    type ViewerStatusBadge
  } from '$lib/media.svelte';

  let shows = $state<TVShowGroup[]>([]);
  let viewers = $state<HouseholdViewer[]>([]);
  let selectedViewerId = $state('');
  let unwatchedOnly = $state(false);
  let search = $state('');
  let loading = $state(true);
  let focusedItem = $state<PreviewCandidate | null>(null);
  let detailItem = $state<PreviewCandidate | null>(null);
  let playingItemId = $state<string | null>(null);
  let playingViewerId = $state('');
  let playResumeSec = $state<number | null>(null);
  let playStartFromZero = $state(false);
  let smartPlayReq = $state<{
    itemId: string;
    title: string;
    statuses: ViewerStatusBadge[];
    cand: PreviewCandidate | null;
  } | null>(null);
  let queryHandled = $state(false);

  const visibleShows = $derived.by(() =>
    shows.filter((sh) => matchesViewerFilter(sh.viewer_statuses, selectedViewerId, unwatchedOnly))
  );

  async function loadViewers() {
    try {
      const res = await apiFetch<{ viewers?: HouseholdViewer[] }>('/api/viewers');
      viewers = res.viewers || [];
    } catch {
      viewers = [];
    }
  }

  function requestPlay(id: string, fromZero = false, cand: PreviewCandidate | null = null) {
    const resolvedCand = cand || detailItem || focusedItem;
    if (viewers.length > 0 && !fromZero) {
      smartPlayReq = {
        itemId: id,
        title: resolvedCand?.title || '',
        statuses: [],
        cand: resolvedCand
      };
      return;
    }
    playingViewerId = '';
    playResumeSec = null;
    playStartFromZero = fromZero;
    playingItemId = id;
  }

  function handleSmartPlayChoice(choice: { viewer: HouseholdViewer | null; resumeSec: number; startFromZero: boolean }) {
    const req = smartPlayReq;
    smartPlayReq = null;
    if (!req) return;
    if (choice.viewer) {
      const now = new Date();
      void apiFetch('/api/viewers/watch-event', {
        method: 'POST',
        body: JSON.stringify({
          viewer_id: choice.viewer.id,
          tmdb_id: req.cand?.tmdb_id || 0,
          media_type: 'tv',
          library_item_id: req.itemId,
          title: req.title || 'Episode',
          genres: req.cand?.genres || [],
          source: 'local',
          day_of_week: now.getDay(),
          hour_of_day: now.getHours()
        })
      }).catch(() => {});
    }
    playingViewerId = choice.viewer?.id || '';
    playResumeSec = choice.startFromZero ? 0 : choice.resumeSec > 0 ? choice.resumeSec : null;
    playStartFromZero = choice.startFromZero;
    playingItemId = req.itemId;
  }

  // Episodes & Missing Drawer state (Web UI only)
  interface TVEpisodeMonitorView {
    season_number: number;
    episode_number: number;
    name: string;
    air_date?: string;
    owned: boolean;
    aired: boolean;
    library_item_id?: string;
    video_codec?: string;
    height?: number;
    audio_codec?: string;
    audio_channels?: number;
  }
  interface TVSeasonMonitorView {
    season_number: number;
    name: string;
    monitored: boolean;
    owned_count: number;
    missing_count: number;
    total_count: number;
    episodes: TVEpisodeMonitorView[];
  }
  let monitorShow = $state<TVShowGroup | null>(null);
  let monitorMode = $state<'all' | 'future' | 'missing' | 'none'>('none');
  let monitorSeasons = $state<TVSeasonMonitorView[]>([]);
  let activeSeasonNum = $state(1);
  let monitorLoading = $state(false);
  let monitorSaving = $state(false);
  let monitorNotice = $state('');
  let grabbingEpKey = $state<string | null>(null);

  // Inline Interactive NZB Picker state inside Episodes Drawer
  let inlineSearchTarget = $state<{
    label: string;
    season: number;
    episode: number;
  } | null>(null);
  let inlineReleases = $state<InteractiveRelease[]>([]);
  let inlineSearching = $state(false);
  let inlineSearchError = $state('');

  async function openEpisodesDrawer(show: TVShowGroup) {
    monitorShow = show;
    monitorNotice = '';
    monitorSeasons = [];
    inlineSearchTarget = null;
    inlineReleases = [];
    inlineSearchError = '';
    monitorLoading = true;
    try {
      if (show.tmdb_id > 0) {
        const res = await apiFetch<{
          monitor: { monitor_mode: 'all' | 'future' | 'missing' | 'none' };
          seasons: TVSeasonMonitorView[];
        }>(`/api/library/tv/${show.tmdb_id}/monitor`);
        monitorMode = res.monitor?.monitor_mode || 'none';
        monitorSeasons = res.seasons || [];
      } else {
        monitorMode = 'none';
        monitorSeasons = show.seasons.map((s) => ({
          season_number: s.season_number,
          name: `Season ${s.season_number}`,
          monitored: false,
          owned_count: s.episodes.length,
          missing_count: 0,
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
            audio_codec: e.audio_codec,
            audio_channels: e.audio_channels
          }))
        }));
      }
      if (monitorSeasons.length > 0) {
        activeSeasonNum = monitorSeasons[0].season_number;
      }
    } catch {
      monitorNotice = 'Unable to fetch season details from TMDB.';
    } finally {
      monitorLoading = false;
    }
  }

  async function saveSeriesMonitor(nextMode: 'all' | 'future' | 'missing' | 'none') {
    if (!monitorShow || monitorShow.tmdb_id <= 0) return;
    monitorMode = nextMode;
    monitorSaving = true;
    try {
      await apiFetch(`/api/library/tv/${monitorShow.tmdb_id}/monitor`, {
        method: 'PUT',
        body: JSON.stringify({
          title: monitorShow.title,
          monitor_mode: nextMode,
          seasons: monitorSeasons.map((s) => ({
            season_number: s.season_number,
            monitored: nextMode !== 'none'
          }))
        })
      });
      monitorNotice = `Monitoring updated to "${nextMode}"`;
    } catch {
      monitorNotice = 'Failed to save monitoring state.';
    } finally {
      monitorSaving = false;
    }
  }

  async function autoGrabEpisode(show: TVShowGroup, season: number, episode = 0) {
    const key = `${season}:${episode}`;
    grabbingEpKey = key;
    monitorNotice = '';
    try {
      await apiFetch('/api/downloads', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: show.tmdb_id,
          media_type: 'tv',
          title: show.title,
          year: show.year,
          poster_url: show.poster_url,
          season_number: season,
          episode_number: episode
        })
      });
      monitorNotice = episode > 0 ? `Auto-grab queued for S${String(season).padStart(2, '0')}E${String(episode).padStart(2, '0')}` : `Auto-grab queued for Season ${season}`;
    } catch (err) {
      monitorNotice = err instanceof Error ? err.message : 'Grab failed';
    } finally {
      grabbingEpKey = null;
    }
  }

  async function interactiveSearchEpisode(show: TVShowGroup, season: number, episode = 0) {
    const label =
      episode > 0
        ? `S${String(season).padStart(2, '0')}E${String(episode).padStart(2, '0')}`
        : `Season ${season}`;
    inlineSearchTarget = { label, season, episode };
    inlineSearching = true;
    inlineSearchError = '';
    inlineReleases = [];
    try {
      const qs = new URLSearchParams({
        media_type: 'tv',
        q: show.title
      });
      if (show.tmdb_id > 0) qs.set('tmdb_id', String(show.tmdb_id));
      if (season > 0) qs.set('season', String(season));
      if (episode > 0) qs.set('episode', String(episode));
      const res = await apiFetch<{ releases: InteractiveRelease[] }>(`/api/newznab/search?${qs.toString()}`);
      inlineReleases = res.releases || [];
    } catch (err) {
      inlineSearchError = err instanceof Error ? err.message : 'Newznab search failed';
    } finally {
      inlineSearching = false;
    }
  }

  const activeSeasonView = $derived(
    monitorSeasons.find((s) => s.season_number === activeSeasonNum) || monitorSeasons[0] || null
  );

  function toCandidate(sh: TVShowGroup): PreviewCandidate {
    return {
      key: `show:${sh.key}`,
      media_type: 'tv',
      tmdb_id: sh.tmdb_id,
      title: sh.title,
      year: sh.year,
      overview: sh.overview,
      poster_url: sh.poster_url,
      backdrop_url: sh.backdrop_url,
      vote_average: sh.vote_average,
      genres: sh.genres,
      trailer_key: sh.trailer_key,
      director: sh.director,
      cast: sh.cast,
      similar: sh.similar,
      local_status: 'in_library',
      watch_progress: sh.watch_progress || null,
      viewer_statuses: sh.viewer_statuses || [],
      season_count: sh.seasons.length,
      episode_count: sh.episode_count,
      show_group: sh
    };
  }

  function selectTile(cand: PreviewCandidate) {
    if (isTouchOrCompactViewport()) {
      focusedItem = null;
      detailItem = cand;
      return;
    }
    if (focusedItem?.key === cand.key) {
      detailItem = cand;
      return;
    }
    focusedItem = cand;
  }

  async function loadTV() {
    loading = true;
    try {
      const qs = search.trim() ? `?q=${encodeURIComponent(search.trim())}` : '';
      const res = await apiFetch<{ shows: TVShowGroup[] }>(`/api/library/tv${qs}`);
      shows = res.shows || [];
      if (focusedItem && !shows.some((s) => `show:${s.key}` === focusedItem?.key)) {
        focusedItem = null;
      }
    } catch {
      shows = [];
      focusedItem = null;
    } finally {
      loading = false;
    }
  }

  async function reindex() {
    await mediaStore.startLibraryScan(false);
  }

  $effect(() => {
    void loadViewers();
    void loadTV().then(() => {
      if (queryHandled) return;
      queryHandled = true;
      const playParam = page.url.searchParams.get('play');
      if (playParam) {
        playingItemId = playParam;
        return;
      }
      const showParam = page.url.searchParams.get('show');
      if (showParam) {
        const match = shows.find((s) => s.key === showParam);
        if (match) detailItem = toCandidate(match);
      }
    });
  });
</script>

<svelte:window
  onkeydown={(e) => {
    if (e.key === 'Escape' && focusedItem && !detailItem && !playingItemId && !monitorShow) {
      focusedItem = null;
    }
  }}
/>

<svelte:head>
  <title>TV — Cinema</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div style="display:flex;align-items:center;gap:0.75rem;flex-wrap:wrap;">
      <GridZoomControl />
      <h1 style="margin:0;">TV <span style="font-size:0.88rem;color:var(--text-muted);font-weight:500;">({visibleShows.length})</span></h1>
    </div>

    <form
      class="media-toolbar"
      onsubmit={(e) => {
        e.preventDefault();
        void loadTV();
      }}
    >
      {#if viewers.length > 0}
        <select
          class="mwap-input"
          style="width:auto;min-width:110px;"
          aria-label="Filter by viewer"
          bind:value={selectedViewerId}
        >
          <option value="">All Viewers</option>
          {#each viewers as v (v.id)}
            <option value={v.id}>{v.name}</option>
          {/each}
        </select>
        <button
          type="button"
          class="mwap-btn"
          class:mwap-btn-primary={unwatchedOnly}
          aria-pressed={unwatchedOnly}
          onclick={() => (unwatchedOnly = !unwatchedOnly)}
        >
          Unwatched
        </button>
      {/if}
      <input class="mwap-input" placeholder="Search TV shows…" bind:value={search} />
      <button type="submit" class="mwap-btn">Search</button>
      <button
        type="button"
        class="mwap-btn"
        disabled={Boolean(mediaStore.libraryScan?.running)}
        onclick={() => void reindex()}
      >
        {mediaStore.libraryScan?.running ? 'Scanning…' : 'Scan Library'}
      </button>
    </form>
  </header>

  <LibraryScanBanner onRefresh={() => void loadTV()} />

  {#if loading}
    <p style="color:var(--text-muted);">Loading TV library…</p>
  {:else if shows.length === 0}
    <div class="mwap-card" style="padding:1.5rem;text-align:center;display:grid;gap:0.75rem;justify-items:center;">
      <p style="margin:0;color:var(--text-muted);">
        No TV shows indexed yet. Click <strong>Scan Local Library</strong> to index your <code>/media</code> folders in the background.
      </p>
      <button
        type="button"
        class="mwap-btn mwap-btn-primary"
        disabled={Boolean(mediaStore.libraryScan?.running)}
        onclick={() => void reindex()}
      >
        {mediaStore.libraryScan?.running ? 'Scanning…' : 'Scan Local Library'}
      </button>
    </div>
  {:else}
    <div class="cinema-split-layout" class:no-preview={!focusedItem} style="--cinema-cols:{mediaStore.uiPrefs.grid_columns};">
      <div class="cinema-grid">
        {#each visibleShows as show (show.key)}
          {@const cand = toCandidate(show)}
          <button
            type="button"
            class="cinema-tile"
            class:selected={focusedItem?.key === cand.key}
            title={show.title}
            onclick={() => selectTile(cand)}
          >
            <div class="poster-media">
              {#if show.poster_url}
                <img src={show.poster_url} alt={show.title} loading="lazy" />
              {:else}
                <div class="poster-placeholder">{show.title}</div>
              {/if}
              <ViewerStatusDots statuses={show.viewer_statuses} filterViewerId={selectedViewerId} />
            </div>
          </button>
        {/each}
      </div>

      {#if focusedItem}
        <div class="cinema-preview-sticky">
          <CinemaPreviewPane
            item={focusedItem}
            {viewers}
            activeViewerId={selectedViewerId}
            paused={Boolean(playingItemId || detailItem || monitorShow || smartPlayReq)}
            onListChanged={() => void loadTV()}
            onWatch={(it, fromZero = false) => {
              const firstEp =
                it.watch_progress?.library_item_id ||
                it.show_group?.watch_progress?.library_item_id ||
                it.show_group?.seasons?.[0]?.episodes?.[0]?.id;
              if (firstEp) {
                requestPlay(firstEp, fromZero, it);
              } else {
                detailItem = it;
              }
            }}
            onMoreInfo={(it) => (detailItem = it)}
            onDismiss={() => (focusedItem = null)}
          />
          {#if focusedItem?.show_group}
            <button
              type="button"
              class="mwap-btn mwap-btn-primary"
              style="width:100%;margin-top:0.65rem;"
              onclick={() => focusedItem?.show_group && void openEpisodesDrawer(focusedItem.show_group)}
            >
              Episodes &amp; Missing Manager
            </button>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</section>

{#if detailItem}
  <CinemaDetailModal
    candidate={detailItem}
    {viewers}
    onClose={() => (detailItem = null)}
    onLibraryChanged={() => void loadTV()}
    onPlayItem={(id, fromZero = false) => {
      const cand = detailItem;
      detailItem = null;
      requestPlay(id, fromZero, cand);
    }}
    onSelectSimilar={(next) => (detailItem = next)}
    onSelectActor={(actor) => {
      detailItem = null;
      const qs = new URLSearchParams({ actor: actor.name });
      if (actor.id) qs.set('actor_id', String(actor.id));
      void goto(`/movies?${qs.toString()}`);
    }}
  />
{/if}

{#if smartPlayReq}
  <SmartPlayMenu
    itemId={smartPlayReq.itemId}
    title={smartPlayReq.title}
    {viewers}
    statuses={smartPlayReq.statuses}
    onPlay={handleSmartPlayChoice}
    onCancel={() => (smartPlayReq = null)}
  />
{/if}

{#if monitorShow}
  <div
    class="ep-drawer-backdrop"
    role="presentation"
    onclick={(e) => {
      if (e.target === e.currentTarget) monitorShow = null;
    }}
  >
    <aside class="ep-drawer mwap-card" aria-label="Episodes & Missing Manager">
      <div class="ep-drawer-head">
        <div>
          <h2 style="margin:0;font-size:1.15rem;">{monitorShow.title}</h2>
          <p style="margin:0.15rem 0 0;font-size:0.82rem;color:var(--text-muted);">
            Episodes, missing tracker &amp; per-episode Usenet grab
          </p>
        </div>
        <button type="button" class="mwap-btn" onclick={() => (monitorShow = null)}>Close</button>
      </div>

      {#if monitorShow.tmdb_id > 0}
        <div class="ep-monitor-bar">
          <span style="font-size:0.82rem;font-weight:600;">Series Monitor:</span>
          <div class="seg-group">
            {#each [['all', 'All'], ['future', 'Future'], ['missing', 'Missing'], ['none', 'Off']] as [val, label] (val)}
              <button
                type="button"
                class:active={monitorMode === val}
                disabled={monitorSaving}
                onclick={() => void saveSeriesMonitor(val as 'all' | 'future' | 'missing' | 'none')}
              >
                {label}
              </button>
            {/each}
          </div>
        </div>
      {/if}

      {#if monitorNotice}
        <div style="font-size:0.82rem;padding:0.45rem 0.7rem;border-radius:8px;background:var(--accent-soft);">
          {monitorNotice}
        </div>
      {/if}

      {#if monitorLoading}
        <p style="color:var(--text-muted);">Loading season &amp; episode catalog…</p>
      {:else if monitorSeasons.length === 0}
        <p style="color:var(--text-muted);">No season information available.</p>
      {:else}
        <div class="chip-row">
          {#each monitorSeasons as s (s.season_number)}
            <button
              type="button"
              class="mwap-btn {activeSeasonView?.season_number === s.season_number ? 'mwap-btn-primary' : ''}"
              style="padding:0.3rem 0.65rem;font-size:0.8rem;"
              onclick={() => (activeSeasonNum = s.season_number)}
            >
              S{s.season_number} ({s.owned_count}/{s.total_count}{#if s.missing_count > 0} · {s.missing_count} missing{/if})
            </button>
          {/each}
        </div>

        {#if activeSeasonView}
          <div class="ep-season-actions">
            <strong>{activeSeasonView.name}</strong>
            <div style="display:flex;gap:0.4rem;flex-wrap:wrap;">
              <button
                type="button"
                class="mwap-btn mwap-btn-primary"
                style="padding:0.3rem 0.65rem;font-size:0.8rem;"
                disabled={grabbingEpKey === `${activeSeasonView.season_number}:0`}
                onclick={() => monitorShow && void autoGrabEpisode(monitorShow, activeSeasonView.season_number, 0)}
              >
                Auto-Grab Season {activeSeasonView.season_number}
              </button>
              <button
                type="button"
                class="mwap-btn"
                style="padding:0.3rem 0.65rem;font-size:0.8rem;"
                onclick={() => monitorShow && void interactiveSearchEpisode(monitorShow, activeSeasonView.season_number, 0)}
              >
                Pick NZB (Season {activeSeasonView.season_number})
              </button>
            </div>
          </div>

          {#if inlineSearchTarget && monitorShow}
            <div style="display:flex;flex-direction:column;gap:0.4rem;">
              <div style="display:flex;justify-content:space-between;align-items:center;">
                <span style="font-size:0.82rem;font-weight:600;">
                  NZB Releases · {monitorShow.title} {inlineSearchTarget.label}
                </span>
                <button
                  type="button"
                  class="mwap-btn"
                  style="padding:0.2rem 0.5rem;font-size:0.75rem;"
                  onclick={() => (inlineSearchTarget = null)}
                >
                  Hide
                </button>
              </div>
              <NZBReleasePicker
                title={monitorShow.title}
                mediaType="tv"
                tmdbId={monitorShow.tmdb_id}
                year={monitorShow.year}
                season={inlineSearchTarget.season}
                episode={inlineSearchTarget.episode}
                posterUrl={monitorShow.poster_url || ''}
                releases={inlineReleases}
                loading={inlineSearching}
                error={inlineSearchError}
                onRefresh={() =>
                  monitorShow &&
                  inlineSearchTarget &&
                  void interactiveSearchEpisode(
                    monitorShow,
                    inlineSearchTarget.season,
                    inlineSearchTarget.episode
                  )
                }
                onGrabbed={(relTitle) => {
                  monitorNotice = `Grabbed "${relTitle}" via Native Usenet Engine!`;
                }}
              />
            </div>
          {/if}

          <div class="ep-list">
            {#each activeSeasonView.episodes as ep (`${ep.season_number}-${ep.episode_number}`)}
              <div class="ep-row">
                <div style="flex:1;min-width:0;">
                  <div style="font-weight:600;font-size:0.86rem;">
                    S{String(ep.season_number).padStart(2, '0')}E{String(ep.episode_number).padStart(2, '0')} — {ep.name || `Episode ${ep.episode_number}`}
                  </div>
                  <div style="font-size:0.75rem;color:var(--text-muted);">
                    {ep.air_date || 'TBA'}
                    {#if ep.owned}
                      · Owned {#if ep.height}{ep.height}p{/if} {#if ep.video_codec}{ep.video_codec.toUpperCase()}{/if} {#if ep.audio_codec}{ep.audio_codec.toUpperCase()}{/if}
                    {:else if ep.aired}
                      · Missing from Library
                    {:else}
                      · Upcoming
                    {/if}
                  </div>
                </div>
                <div style="display:flex;gap:0.35rem;align-items:center;flex-wrap:wrap;">
                  {#if ep.owned && ep.library_item_id}
                    <button
                      type="button"
                      class="mwap-btn"
                      style="padding:0.25rem 0.55rem;font-size:0.78rem;"
                      onclick={() => {
                        const sh = monitorShow;
                        monitorShow = null;
                        if (ep.library_item_id) {
                          requestPlay(ep.library_item_id, false, sh ? toCandidate(sh) : null);
                        }
                      }}
                    >
                      PLAY
                    </button>
                  {:else if ep.aired && monitorShow}
                    <button
                      type="button"
                      class="mwap-btn mwap-btn-primary"
                      style="padding:0.25rem 0.55rem;font-size:0.78rem;"
                      disabled={grabbingEpKey === `${ep.season_number}:${ep.episode_number}`}
                      onclick={() => monitorShow && void autoGrabEpisode(monitorShow, ep.season_number, ep.episode_number)}
                    >
                      {grabbingEpKey === `${ep.season_number}:${ep.episode_number}` ? 'Grabbing…' : '⬇ Auto-Grab'}
                    </button>
                    <button
                      type="button"
                      class="mwap-btn"
                      style="padding:0.25rem 0.55rem;font-size:0.78rem;"
                      onclick={() => monitorShow && void interactiveSearchEpisode(monitorShow, ep.season_number, ep.episode_number)}
                    >
                      Pick NZB
                    </button>
                  {:else}
                    <span style="font-size:0.75rem;color:var(--text-muted);">Unaired</span>
                  {/if}
                </div>
              </div>
            {/each}
          </div>
        {/if}
      {/if}
    </aside>
  </div>
{/if}

{#if playingItemId}
  <CinemaPlayer
    itemId={playingItemId}
    viewerId={playingViewerId}
    resumeSecOverride={playResumeSec}
    startFromZero={playStartFromZero}
    onClose={() => {
      playStartFromZero = false;
      playingViewerId = '';
      playResumeSec = null;
      playingItemId = null;
      void loadTV();
    }}
    onPlayNext={(nextId) => {
      playStartFromZero = false;
      playResumeSec = null;
      playingItemId = nextId;
    }}
  />
{/if}

<style>
  .ep-drawer-backdrop {
    position: fixed;
    inset: 0;
    z-index: 60;
    background: rgba(0, 0, 0, 0.58);
    display: flex;
    justify-content: flex-end;
  }
  .ep-drawer {
    width: min(640px, 95vw);
    height: 100%;
    overflow-y: auto;
    border-radius: 0;
    padding: 1.15rem;
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
  }
  .ep-drawer-head,
  .ep-monitor-bar,
  .ep-season-actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.55rem;
  }
  .ep-list {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }
  .ep-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    padding: 0.55rem 0.7rem;
    border: 0;
    background: color-mix(in srgb, var(--surface-2, var(--surface)) 75%, transparent);
    border-radius: 10px;
  }
</style>
