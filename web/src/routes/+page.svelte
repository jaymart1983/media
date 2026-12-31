<script lang="ts">
  import { goto } from '$app/navigation';
  import { apiFetch } from '@mwap/ui';
  import CinemaDetailModal from '$lib/components/CinemaDetailModal.svelte';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import CinemaPreviewPane from '$lib/components/CinemaPreviewPane.svelte';
  import GridZoomControl from '$lib/components/GridZoomControl.svelte';
  import LibraryScanBanner from '$lib/components/LibraryScanBanner.svelte';
  import {
    formatBytes,
    mediaStore,
    type CinemaLibraryItem,
    type ContinueWatchingItem,
    type DiscoverItem,
    type DownloadActivity,
    type GenreLibraryRow,
    type PreviewCandidate,
    type TVShowGroup,
    type WatchlistItem
  } from '$lib/media.svelte';

  let loading = $state(true);
  let notice = $state('');
  let playingItemId = $state<string | null>(null);
  let playStartFromZero = $state(false);
  let focusedItem = $state<PreviewCandidate | null>(null);
  let detailItem = $state<PreviewCandidate | null>(null);

  let continueWatching = $state<ContinueWatchingItem[]>([]);
  let recentMovies = $state<CinemaLibraryItem[]>([]);
  let recentTV = $state<TVShowGroup[]>([]);
  let topRated = $state<CinemaLibraryItem[]>([]);
  let genreRows = $state<GenreLibraryRow[]>([]);
  let activities = $state<DownloadActivity[]>([]);
  let watchlistReady = $state<WatchlistItem[]>([]);
  let quickPicks = $state<DiscoverItem[]>([]);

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

  async function loadHome() {
    loading = true;
    try {
      const res = await apiFetch<{
        continue_watching: ContinueWatchingItem[];
        recent_movies: CinemaLibraryItem[];
        recent_tv: TVShowGroup[];
        top_rated?: CinemaLibraryItem[];
        genre_rows?: GenreLibraryRow[];
        activities: DownloadActivity[];
        watchlist_ready: WatchlistItem[];
        quick_picks: DiscoverItem[];
      }>('/api/home');
      continueWatching = res.continue_watching || [];
      recentMovies = res.recent_movies || [];
      recentTV = res.recent_tv || [];
      topRated = res.top_rated || [];
      genreRows = res.genre_rows || [];
      activities = res.activities || [];
      watchlistReady = res.watchlist_ready || [];
      quickPicks = res.quick_picks || [];

      if (focusedItem) {
        const curKey = focusedItem.key;
        const stillExists =
          continueWatching.some((cw) => `movie:${cw.item.id}` === curKey) ||
          recentMovies.some((m) => `movie:${m.id}` === curKey) ||
          recentTV.some((sh) => `show:${sh.key}` === curKey) ||
          topRated.some((tr) => `movie:${tr.id}` === curKey) ||
          genreRows.some((gr) => gr.items.some((gi) => `movie:${gi.id}` === curKey)) ||
          quickPicks.some((d) => `disc:${d.media_type}:${d.tmdb_id}` === curKey);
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
    if (focusedItem?.key === cand.key) {
      detailItem = cand;
      return;
    }
    focusedItem = cand;
  }

  function handleWatch(it: PreviewCandidate, fromZero = false) {
    playStartFromZero = fromZero;
    if (it.watch_progress?.library_item_id) {
      playingItemId = it.watch_progress.library_item_id;
    } else if (it.library_item_id) {
      playingItemId = it.library_item_id;
    } else if (it.show_group?.watch_progress?.library_item_id) {
      playingItemId = it.show_group.watch_progress.library_item_id;
    } else if (it.show_group?.seasons?.[0]?.episodes?.[0]?.id) {
      playingItemId = it.show_group.seasons[0].episodes[0].id;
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
    <!-- Left 2/3 Curated Sections -->
    <div style="display:flex;flex-direction:column;gap:1.35rem;min-width:0;">
      {#if continueWatching.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.6rem;">
          <h2 style="margin:0;font-size:1.05rem;">Continue Watching</h2>
          <div class="cinema-grid">
            {#each continueWatching as cw (cw.item.id)}
              {@const cand = fromMovie(cw.item)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if cw.item.poster_url}
                    <img src={cw.item.poster_url} alt={cw.item.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{cw.item.title}</div>
                  {/if}
                  <div class="poster-top-badges">
                    <span class="poster-type">Resume</span>
                    <span class="poster-rating">{Math.round(cw.progress_pct)}%</span>
                  </div>
                  <div style="position:absolute;left:0;right:0;bottom:0;height:4px;background:rgba(0,0,0,0.65);">
                    <div style="height:100%;width:{Math.min(100, Math.max(5, cw.progress_pct))}%;background:linear-gradient(90deg,var(--accent),var(--prism-cyan));"></div>
                  </div>
                </div>
                <div class="cinema-tile-title">{cw.item.title}</div>
                <div class="cinema-tile-meta">
                  <span>{cw.item.year || '—'}</span>
                  <span>▶</span>
                </div>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      {#if watchlistReady.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.6rem;">
          <h2 style="margin:0;font-size:1.05rem;">Watchlist Releases Ready</h2>
          <div class="cinema-grid">
            {#each watchlistReady as item (item.id)}
              <button
                type="button"
                class="cinema-tile"
                onclick={() => {
                  if (item.library_item_id) playingItemId = item.library_item_id;
                }}
              >
                <div class="poster-media">
                  {#if item.poster_url}
                    <img src={item.poster_url} alt={item.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{item.title}</div>
                  {/if}
                  <div class="poster-top-badges"><span class="poster-type">Ready</span></div>
                </div>
                <div class="cinema-tile-title">{item.title}</div>
                <div class="cinema-tile-meta"><span>{item.year || '—'}</span><span>Watch</span></div>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      {#if !loading && recentMovies.length === 0 && recentTV.length === 0}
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
      {/if}

      {#if recentMovies.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.6rem;">
          <div style="display:flex;justify-content:space-between;align-items:center;">
            <h2 style="margin:0;font-size:1.05rem;">Recently Added Movies</h2>
            <a href="/movies" style="font-size:0.82rem;color:var(--accent);">All Movies →</a>
          </div>
          <div class="cinema-grid">
            {#each recentMovies.slice(0, 18) as m (m.id)}
              {@const cand = fromMovie(m)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if m.poster_url}
                    <img src={m.poster_url} alt={m.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{m.title}</div>
                  {/if}
                  <div class="poster-top-badges">
                    <span class="poster-type">{m.height && m.height >= 2000 ? '4K' : 'HD'}</span>
                    {#if m.hdr}<span class="poster-rating">HDR</span>{/if}
                  </div>
                </div>
                <div class="cinema-tile-title">{m.title}</div>
                <div class="cinema-tile-meta">
                  <span>{m.year || '—'}</span>
                  <span>{m.audio_channels && m.audio_channels >= 6 ? '5.1' : ''}</span>
                </div>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      {#if recentTV.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.6rem;">
          <div style="display:flex;justify-content:space-between;align-items:center;">
            <h2 style="margin:0;font-size:1.05rem;">Recently Added TV</h2>
            <a href="/tv-shows" style="font-size:0.82rem;color:var(--accent);">All TV →</a>
          </div>
          <div class="cinema-grid">
            {#each recentTV.slice(0, 18) as show (show.key)}
              {@const cand = fromShow(show)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if show.poster_url}
                    <img src={show.poster_url} alt={show.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{show.title}</div>
                  {/if}
                  <div class="poster-top-badges">
                    <span class="poster-type">{show.episode_count} ep</span>
                  </div>
                </div>
                <div class="cinema-tile-title">{show.title}</div>
                <div class="cinema-tile-meta">
                  <span>{show.year || '—'}</span>
                  <span>{show.seasons.length}S</span>
                </div>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      {#if topRated.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.6rem;">
          <h2 style="margin:0;font-size:1.05rem;">Top Rated in Your Library</h2>
          <div class="cinema-grid">
            {#each topRated.slice(0, 12) as tr (tr.id)}
              {@const cand = fromMovie(tr)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if tr.poster_url}
                    <img src={tr.poster_url} alt={tr.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{tr.title}</div>
                  {/if}
                  {#if tr.vote_average > 0}
                    <div class="poster-top-badges">
                      <span class="poster-rating">★ {tr.vote_average.toFixed(1)}</span>
                    </div>
                  {/if}
                </div>
                <div class="cinema-tile-title">{tr.title}</div>
                <div class="cinema-tile-meta"><span>{tr.year || '—'}</span><span>{tr.media_type === 'tv' ? 'TV' : 'Film'}</span></div>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      {#each genreRows as gr (gr.genre)}
        <section style="display:flex;flex-direction:column;gap:0.6rem;">
          <h2 style="margin:0;font-size:1.05rem;">{gr.genre} in Your Library</h2>
          <div class="cinema-grid">
            {#each gr.items.slice(0, 12) as gi (`${gr.genre}-${gi.id}`)}
              {@const cand = fromMovie(gi)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if gi.poster_url}
                    <img src={gi.poster_url} alt={gi.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{gi.title}</div>
                  {/if}
                </div>
                <div class="cinema-tile-title">{gi.title}</div>
                <div class="cinema-tile-meta"><span>{gi.year || '—'}</span></div>
              </button>
            {/each}
          </div>
        </section>
      {/each}

      {#if quickPicks.length > 0}
        <section style="display:flex;flex-direction:column;gap:0.6rem;">
          <h2 style="margin:0;font-size:1.05rem;">Trending Now</h2>
          <div class="cinema-grid">
            {#each quickPicks.slice(0, 12) as item (`${item.media_type}-${item.tmdb_id}`)}
              {@const cand = fromDiscover(item)}
              <button
                type="button"
                class="cinema-tile"
                class:selected={focusedItem?.key === cand.key}
                onclick={() => selectTile(cand)}
              >
                <div class="poster-media">
                  {#if item.poster_url}
                    <img src={item.poster_url} alt={item.title} loading="lazy" />
                  {:else}
                    <div class="poster-placeholder">{item.title}</div>
                  {/if}
                  {#if item.vote_average > 0}
                    <div class="poster-top-badges">
                      <span class="poster-rating">★ {item.vote_average.toFixed(1)}</span>
                    </div>
                  {/if}
                </div>
                <div class="cinema-tile-title">{item.title}</div>
                <div class="cinema-tile-meta"><span>{item.year || '—'}</span><span>{item.media_type === 'tv' ? 'TV' : 'Film'}</span></div>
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
          paused={Boolean(playingItemId || detailItem)}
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
    onClose={() => (detailItem = null)}
    onPlayItem={(id, fromZero = false) => {
      detailItem = null;
      playStartFromZero = fromZero;
      playingItemId = id;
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

{#if playingItemId}
  <CinemaPlayer
    itemId={playingItemId}
    startFromZero={playStartFromZero}
    onClose={() => {
      playStartFromZero = false;
      playingItemId = null;
      void loadHome();
    }}
    onPlayNext={(nextId) => {
      playStartFromZero = false;
      playingItemId = nextId;
    }}
  />
{/if}
