<script lang="ts">
  import { goto } from '$app/navigation';
  import { apiFetch } from '@mwap/ui';
  import CinemaDetailModal from '$lib/components/CinemaDetailModal.svelte';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import CinemaPreviewPane from '$lib/components/CinemaPreviewPane.svelte';
  import GridZoomControl from '$lib/components/GridZoomControl.svelte';
  import LibraryScanBanner from '$lib/components/LibraryScanBanner.svelte';
  import SmartPlayMenu from '$lib/components/SmartPlayMenu.svelte';
  import ViewerStatusDots from '$lib/components/ViewerStatusDots.svelte';
  import {
    formatBytes,
    isTouchOrCompactViewport,
    mediaStore,
    type CinemaLibraryItem,
    type ContinueWatchingItem,
    type DiscoverItem,
    type DownloadActivity,
    type ExternalWatchProgress,
    type HouseholdViewer,
    type PreviewCandidate,
    type TVShowGroup,
    type ViewerStatusBadge
  } from '$lib/media.svelte';

  let loading = $state(true);
  let notice = $state('');
  let viewers = $state<HouseholdViewer[]>([]);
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
  let focusedItem = $state<PreviewCandidate | null>(null);
  let detailItem = $state<PreviewCandidate | null>(null);

  let continueWatching = $state<ContinueWatchingItem[]>([]);
  let externalContinueWatching = $state<ExternalWatchProgress[]>([]);
  let popularUnwatched = $state<CinemaLibraryItem[]>([]);
  let popularDiscover = $state<DiscoverItem[]>([]);
  let recentTV = $state<TVShowGroup[]>([]);
  let activities = $state<DownloadActivity[]>([]);

  function fromMovie(m: CinemaLibraryItem): PreviewCandidate {
    return {
      key: `movie:${m.id}`,
      media_type: m.media_type,
      tmdb_id: m.tmdb_id,
      title: m.title,
      year: m.year,
      overview: m.overview,
      poster_url: m.poster_url,
      backdrop_url: m.backdrop_url,
      vote_average: m.vote_average,
      genres: m.genres,
      trailer_key: m.trailer_key,
      director: m.director,
      cast: m.cast,
      similar: m.similar,
      local_status: 'in_library',
      library_item_id: m.id,
      height: m.height,
      hdr: m.hdr,
      video_codec: m.video_codec,
      audio_codec: m.audio_codec,
      audio_channels: m.audio_channels,
      duration_sec: m.duration_sec,
      watch_progress: m.watch_progress || null,
      viewer_statuses: m.viewer_statuses || [],
      library_item: m
    };
  }

  function fromShow(sh: TVShowGroup): PreviewCandidate {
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

  function fromDiscover(d: DiscoverItem): PreviewCandidate {
    return {
      key: `disc:${d.media_type}:${d.tmdb_id}`,
      media_type: d.media_type,
      tmdb_id: d.tmdb_id,
      title: d.title,
      year: d.year,
      overview: d.overview,
      poster_url: d.poster_url,
      backdrop_url: d.backdrop_url,
      vote_average: d.vote_average,
      local_status: d.local_status,
      release_date: d.release_date
    };
  }

  function candidateFromUnwatched(it: CinemaLibraryItem): PreviewCandidate {
    if (it.media_type === 'tv') {
      const titleLow = (it.title || '').trim().toLowerCase();
      const matchedShow = recentTV.find(
        (sh) => (it.tmdb_id > 0 && sh.tmdb_id === it.tmdb_id) || sh.title.trim().toLowerCase() === titleLow
      );
      if (matchedShow) {
        const cand = fromShow(matchedShow);
        if (!cand.watch_progress && it.watch_progress) {
          cand.watch_progress = it.watch_progress;
        }
        return cand;
      }
    }
    return fromMovie(it);
  }

  function fromContinueWatching(cw: ContinueWatchingItem): PreviewCandidate {
    const it = cw.item;
    return {
      key: `cw:${it.id}`,
      media_type: it.media_type,
      tmdb_id: it.tmdb_id,
      title: it.title,
      year: it.year,
      overview: it.overview,
      poster_url: it.poster_url,
      backdrop_url: it.backdrop_url,
      vote_average: it.vote_average,
      genres: it.genres,
      trailer_key: it.trailer_key,
      director: it.director,
      cast: it.cast,
      similar: it.similar,
      local_status: 'in_library',
      library_item_id: it.id,
      height: it.height,
      hdr: it.hdr,
      video_codec: it.video_codec,
      audio_codec: it.audio_codec,
      audio_channels: it.audio_channels,
      duration_sec: it.duration_sec,
      watch_progress: cw.progress,
      viewer_statuses: it.viewer_statuses || [],
      library_item: it
    };
  }

  function itemProgressPct(it: CinemaLibraryItem): number {
    const wp = it.watch_progress;
    if (!wp || wp.completed || wp.position_sec < 30) return 0;
    const dur = wp.duration_sec > 0 ? wp.duration_sec : it.duration_sec;
    if (!dur || dur <= 0) return 0;
    return Math.min(100, Math.max(5, Math.round((wp.position_sec / dur) * 100)));
  }

  async function loadHome() {
    loading = true;
    try {
      const res = await apiFetch<{
        continue_watching?: ContinueWatchingItem[];
        external_continue_watching?: ExternalWatchProgress[];
        popular_unwatched?: CinemaLibraryItem[];
        popular_discover?: DiscoverItem[];
        recent_movies?: CinemaLibraryItem[];
        recent_tv?: TVShowGroup[];
        quick_picks?: DiscoverItem[];
        activities?: DownloadActivity[];
      }>('/api/home');
      continueWatching = res.continue_watching || [];
      externalContinueWatching = res.external_continue_watching || [];
      recentTV = res.recent_tv || [];
      popularUnwatched =
        res.popular_unwatched && res.popular_unwatched.length > 0
          ? res.popular_unwatched
          : (res.recent_movies || []).slice(0, 24);
      popularDiscover =
        res.popular_discover && res.popular_discover.length > 0
          ? res.popular_discover
          : res.quick_picks || [];
      activities = res.activities || [];

      if (focusedItem) {
        const curKey = focusedItem.key;
        const stillExists =
          continueWatching.some((cw) => `cw:${cw.item.id}` === curKey) ||
          popularUnwatched.some((it) => candidateFromUnwatched(it).key === curKey) ||
          popularDiscover.some((d) => `disc:${d.media_type}:${d.tmdb_id}` === curKey);
        if (!stillExists) focusedItem = null;
      }
    } catch {
      // ignore
    } finally {
      loading = false;
    }
  }

  async function triggerIndex() {
    notice = '';
    try {
      await mediaStore.startLibraryScan(false);
    } catch (e) {
      notice = e instanceof Error ? e.message : 'Library scan failed to start';
    }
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
        statuses: resolvedCand?.viewer_statuses || [],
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
          media_type: req.cand?.media_type === 'tv' ? 'tv' : 'movie',
          library_item_id: req.itemId,
          title: req.title || 'Video',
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

  function handleWatch(it: PreviewCandidate, fromZero = false) {
    if (it.watch_progress?.library_item_id) {
      requestPlay(it.watch_progress.library_item_id, fromZero, it);
    } else if (it.library_item_id) {
      requestPlay(it.library_item_id, fromZero, it);
    } else if (it.show_group?.watch_progress?.library_item_id) {
      requestPlay(it.show_group.watch_progress.library_item_id, fromZero, it);
    } else if (it.show_group?.seasons?.[0]?.episodes?.[0]?.id) {
      requestPlay(it.show_group.seasons[0].episodes[0].id, fromZero, it);
    } else {
      detailItem = it;
    }
  }

  const activeDownloads = $derived(
    (mediaStore.activitiesLoaded ? mediaStore.activities : activities).filter(
      (a) => a.stage !== 'ready' && a.stage !== 'failed' && a.stage !== 'cancelled'
    )
  );

  async function dismissActivity(id: string) {
    activities = activities.filter((a) => a.id !== id);
    await mediaStore.dismissActivity(id);
  }

  $effect(() => {
    void loadViewers();
    void loadHome();
    const unsub = mediaStore.subscribe((type, data) => {
      if (type === 'library.updated' || type === 'activity.ready') {
        void loadHome();
      } else if (type === 'activity.deleted' && data && typeof data === 'object') {
        const id = (data as { id?: string }).id;
        if (id) {
          activities = activities.filter((a) => a.id !== id);
        }
      }
    });
    return unsub;
  });
</script>

<svelte:window
  onkeydown={(e) => {
    if (e.key === 'Escape' && focusedItem && !detailItem && !playingItemId) {
      focusedItem = null;
    }
  }}
/>

<svelte:head>
  <title>Home — Cinema</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div style="display:flex;align-items:center;gap:0.75rem;flex-wrap:wrap;">
      <GridZoomControl />
      <h1 style="margin:0;">Home</h1>
    </div>
    <div class="media-toolbar">
      <button
        type="button"
        class="mwap-btn mwap-btn-primary"
        disabled={Boolean(mediaStore.libraryScan?.running)}
        onclick={() => void triggerIndex()}
      >
        {mediaStore.libraryScan?.running ? 'Scanning Library…' : 'Scan Local Library'}
      </button>
    </div>
  </header>

  <LibraryScanBanner onRefresh={() => void loadHome()} />

  {#if notice}
    <div class="mwap-card" style="padding:0.75rem 1rem;border-color:var(--accent);">{notice}</div>
  {/if}

  {#if activeDownloads.length > 0}
    <section class="mwap-card" style="padding:0.85rem 1rem;display:flex;flex-direction:column;gap:0.55rem;">
      <div style="display:flex;justify-content:space-between;align-items:center;">
        <h2 style="margin:0;font-size:0.95rem;">Active Downloads &amp; Post-Processing</h2>
        <span class="status-pill info">{activeDownloads.length} active</span>
      </div>
      {#each activeDownloads as act (act.id)}
        <div style="display:flex;flex-direction:column;gap:0.25rem;">
          <div style="display:flex;justify-content:space-between;align-items:center;gap:0.5rem;font-size:0.84rem;">
            <strong style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">{act.title}</strong>
            <div style="display:inline-flex;align-items:center;gap:0.45rem;flex-shrink:0;">
              <span style="color:var(--text-muted);">
                {act.stage} · {act.progress_pct.toFixed(0)}%{act.speed_bps > 0 ? ` · ${formatBytes(act.speed_bps)}/s` : ''}
              </span>
              <button
                type="button"
                class="mwap-btn"
                style="padding:0.1rem 0.42rem;min-height:24px;font-size:0.74rem;line-height:1;"
                aria-label="Dismiss {act.title}"
                title="Dismiss / cancel"
                onclick={() => void dismissActivity(act.id)}
              >
                ✕
              </button>
            </div>
          </div>
          <div class="progress-track">
            <div class="progress-fill" style="width:{Math.min(100, Math.max(5, act.progress_pct))}%;"></div>
          </div>
        </div>
      {/each}
    </section>
  {/if}

  <div class="cinema-split-layout" class:no-preview={!focusedItem} style="--cinema-cols:{mediaStore.uiPrefs.grid_columns};">
    <!-- Left Curated Home Rows (Continue Watching FIRST -> Popular Unwatched -> Popular on Discover) -->
    <div style="display:flex;flex-direction:column;gap:1.5rem;min-width:0;">
      {#if continueWatching.length > 0 || externalContinueWatching.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.65rem;">
          <h2 style="margin:0;font-size:1.08rem;">Continue Watching</h2>
          <div class="cinema-grid">
            {#each continueWatching as cw (`cw-${cw.item.id}`)}
              {@const item = cw.item}
              {@const cand = fromContinueWatching(cw)}
              {@const pct = Math.min(100, Math.max(5, Math.round(cw.progress_pct || 0)))}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                title={item.title}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if item.poster_url}
                    <img src={item.poster_url} alt={item.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{item.title}</div>
                  {/if}
                  <div style="position:absolute;left:0;right:0;bottom:0;height:4px;background:rgba(0,0,0,0.65);">
                    <div style="height:100%;width:{pct}%;background:linear-gradient(90deg,var(--accent),var(--prism-cyan));"></div>
                  </div>
                  <ViewerStatusDots statuses={item.viewer_statuses} />
                </div>
              </button>
            {/each}
            {#each externalContinueWatching as ext (`ext-cw-${ext.id}`)}
              {@const pct = Math.min(100, Math.max(5, Math.round(ext.progress_pct || 0)))}
              <button
                type="button"
                class="cinema-tile"
                title={`${ext.title} (${ext.app_name})`}
                onclick={() => {
                  if (ext.web_url) window.open(ext.web_url, '_blank', 'noopener,noreferrer');
                }}
              >
                <div class="poster-media">
                  {#if ext.artwork_url}
                    <img src={ext.artwork_url} alt={ext.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{ext.title}</div>
                  {/if}
                  <span style="position:absolute;left:6px;bottom:9px;padding:0.12rem 0.42rem;border-radius:6px;background:rgba(5,8,18,0.88);color:#f8fafc;font-size:0.66rem;font-weight:700;">
                    {ext.app_name}
                  </span>
                  <div style="position:absolute;left:0;right:0;bottom:0;height:4px;background:rgba(0,0,0,0.65);">
                    <div style="height:100%;width:{pct}%;background:linear-gradient(90deg,var(--accent),var(--prism-cyan));"></div>
                  </div>
                </div>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      {#if !loading && popularUnwatched.length === 0 && continueWatching.length === 0}
        <div class="mwap-card" style="padding:1.3rem;display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:1rem;">
          <div>
            <h2 style="margin:0 0 0.25rem;font-size:1.05rem;">Your Cinema Library is ready to index</h2>
            <p style="margin:0;color:var(--text-muted);font-size:0.88rem;">
              Scan <code>/media</code> in the background to populate Movies and TV Shows with posters, trailers, cast, and 4K/HDR/5.1 badges.
            </p>
          </div>
          <button
            type="button"
            class="mwap-btn mwap-btn-primary"
            disabled={Boolean(mediaStore.libraryScan?.running)}
            onclick={() => void triggerIndex()}
          >
            {mediaStore.libraryScan?.running ? 'Scanning…' : 'Scan Local Library'}
          </button>
        </div>
      {:else if popularUnwatched.length > 0}
        <!-- Row 1: Popular Unwatched (Library) -->
        <section style="display:flex;flex-direction:column;gap:0.65rem;">
          <div style="display:flex;justify-content:space-between;align-items:center;gap:0.75rem;flex-wrap:wrap;">
            <h2 style="margin:0;font-size:1.08rem;">Popular Unwatched</h2>
            <div style="display:flex;gap:0.85rem;font-size:0.82rem;">
              <a href="/movies" style="color:var(--accent);">All Movies →</a>
              <a href="/tv-shows" style="color:var(--accent);">All TV →</a>
            </div>
          </div>
          <div class="cinema-grid">
            {#each popularUnwatched as item (`unw-${item.media_type}-${item.id}`)}
              {@const cand = candidateFromUnwatched(item)}
              {@const pct = itemProgressPct(item)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                title={item.title}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if item.poster_url}
                    <img src={item.poster_url} alt={item.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{item.title}</div>
                  {/if}
                  {#if pct > 0}
                    <div style="position:absolute;left:0;right:0;bottom:0;height:4px;background:rgba(0,0,0,0.65);">
                      <div style="height:100%;width:{pct}%;background:linear-gradient(90deg,var(--accent),var(--prism-cyan));"></div>
                    </div>
                  {/if}
                  <ViewerStatusDots statuses={cand.viewer_statuses || item.viewer_statuses} />
                </div>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      <!-- Row 2: Popular on Discover -->
      {#if popularDiscover.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.65rem;">
          <div style="display:flex;justify-content:space-between;align-items:center;gap:0.75rem;flex-wrap:wrap;">
            <h2 style="margin:0;font-size:1.08rem;">Popular on Discover</h2>
            <a href="/discover" style="font-size:0.82rem;color:var(--accent);">Explore Discover →</a>
          </div>
          <div class="cinema-grid">
            {#each popularDiscover as item (`disc-${item.media_type}-${item.tmdb_id}`)}
              {@const cand = fromDiscover(item)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                title={item.title}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if item.poster_url}
                    <img src={item.poster_url} alt={item.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{item.title}</div>
                  {/if}
                </div>
              </button>
            {/each}
          </div>
        </section>
      {/if}
    </div>

    <!-- Right 1/3 Sticky Preview Pane (hidden until a tile is clicked in Web UI) -->
    {#if focusedItem}
      <div class="cinema-preview-sticky">
        <CinemaPreviewPane
          item={focusedItem}
          {viewers}
          allowTrailerAutoPlay={false}
          paused={Boolean(playingItemId || detailItem || smartPlayReq)}
          onListChanged={() => void loadHome()}
          onWatch={handleWatch}
          onMoreInfo={(it) => (detailItem = it)}
          onDismiss={() => (focusedItem = null)}
        />
      </div>
    {/if}
  </div>
</section>

{#if detailItem}
  <CinemaDetailModal
    candidate={detailItem}
    {viewers}
    onClose={() => (detailItem = null)}
    onLibraryChanged={() => void loadHome()}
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
      void loadHome();
    }}
    onPlayNext={(nextId) => {
      playStartFromZero = false;
      playResumeSec = null;
      playingItemId = nextId;
    }}
  />
{/if}
