<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import {
    formatBytes,
    mediaStore,
    type CinemaLibraryItem,
    type DiscoverItem,
    type DownloadActivity,
    type TVShowGroup,
    type WatchlistItem
  } from '$lib/media.svelte';

  let loading = $state(true);
  let indexing = $state(false);
  let notice = $state('');

  let recentMovies = $state<CinemaLibraryItem[]>([]);
  let recentTV = $state<TVShowGroup[]>([]);
  let activities = $state<DownloadActivity[]>([]);
  let watchlistReady = $state<WatchlistItem[]>([]);
  let watchlistUpcoming = $state<WatchlistItem[]>([]);
  let quickPicks = $state<DiscoverItem[]>([]);

  async function loadHome() {
    loading = true;
    try {
      const res = await apiFetch<{
        recent_movies: CinemaLibraryItem[];
        recent_tv: TVShowGroup[];
        activities: DownloadActivity[];
        watchlist_ready: WatchlistItem[];
        watchlist_upcoming: WatchlistItem[];
        quick_picks: DiscoverItem[];
      }>('/api/home');
      recentMovies = res.recent_movies || [];
      recentTV = res.recent_tv || [];
      activities = res.activities || [];
      watchlistReady = res.watchlist_ready || [];
      watchlistUpcoming = res.watchlist_upcoming || [];
      quickPicks = res.quick_picks || [];
    } catch {
      // ignore
    } finally {
      loading = false;
    }
  }

  async function triggerIndex() {
    indexing = true;
    notice = '';
    try {
      const res = await apiFetch<{ indexed: number }>('/api/library/index?sync=1', { method: 'POST' });
      notice = `Indexed ${res.indexed} local media file(s) into your Cinema library.`;
      await loadHome();
    } catch (e) {
      notice = e instanceof Error ? e.message : 'Library scan failed';
    } finally {
      indexing = false;
    }
  }

  const activeDownloads = $derived(
    (mediaStore.activities.length > 0 ? mediaStore.activities : activities).filter(
      (a) => a.stage !== 'ready' && a.stage !== 'failed'
    )
  );

  $effect(() => {
    void loadHome();
    const unsub = mediaStore.subscribe((type) => {
      if (type === 'library.updated' || type === 'activity.ready') {
        void loadHome();
      }
    });
    return unsub;
  });
</script>

<svelte:head>
  <title>Home — Media</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div>
      <h1>Home</h1>
      <p class="media-subtitle">
        Continue watching, recently added library titles, active Usenet pipeline, and watchlist picks.
      </p>
    </div>
    <div class="media-toolbar">
      <button type="button" class="mwap-btn" disabled={indexing} onclick={() => void triggerIndex()}>
        {indexing ? 'Indexing Library…' : 'Scan Local Library'}
      </button>
      <a href="/discover" class="mwap-btn mwap-btn-primary">Discover New Titles</a>
    </div>
  </header>

  {#if notice}
    <div class="mwap-card" style="padding:0.75rem 1rem;border-color:var(--accent);">{notice}</div>
  {/if}

  {#if activeDownloads.length > 0}
    <section class="mwap-card" style="padding:1rem;display:flex;flex-direction:column;gap:0.65rem;">
      <div style="display:flex;justify-content:space-between;align-items:center;">
        <h2 style="margin:0;font-size:1rem;">Active Downloads &amp; Post-Processing</h2>
        <span class="status-pill info">{activeDownloads.length} active</span>
      </div>
      {#each activeDownloads as act (act.id)}
        <div style="display:flex;flex-direction:column;gap:0.3rem;">
          <div style="display:flex;justify-content:space-between;font-size:0.86rem;">
            <strong>{act.title}</strong>
            <span style="color:var(--text-muted);">
              {act.stage} · {act.progress_pct.toFixed(0)}%{act.speed_bps > 0 ? ` · ${formatBytes(act.speed_bps)}/s` : ''}
            </span>
          </div>
          <div class="progress-track">
            <div class="progress-fill" style="width:{Math.min(100, Math.max(5, act.progress_pct))}%;"></div>
          </div>
        </div>
      {/each}
    </section>
  {/if}

  {#if watchlistReady.length > 0}
    <section style="display:flex;flex-direction:column;gap:0.65rem;">
      <h2 style="margin:0;font-size:1.1rem;">Watchlist Releases Ready</h2>
      <div class="poster-grid">
        {#each watchlistReady as item (item.id)}
          <a
            href={item.media_type === 'tv' ? `/tv-shows?play=${item.library_item_id || ''}` : `/movies?play=${item.library_item_id || ''}`}
            class="poster-card"
            style="text-decoration:none;"
          >
            <div class="poster-media">
              {#if item.poster_url}
                <img src={item.poster_url} alt={item.title} loading="lazy" />
              {:else}
                <div class="poster-placeholder">{item.title}</div>
              {/if}
              <div class="poster-top-badges">
                <span class="poster-type">Ready</span>
              </div>
            </div>
            <div class="poster-body">
              <div class="poster-title">{item.title}</div>
              <div class="poster-meta">
                <span>{item.year || '—'}</span>
                <span class="status-pill ok">Watch Now</span>
              </div>
            </div>
          </a>
        {/each}
      </div>
    </section>
  {/if}

  {#if !loading && recentMovies.length === 0 && recentTV.length === 0}
    <div class="mwap-card" style="padding:1.4rem;display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:1rem;">
      <div>
        <h2 style="margin:0 0 0.25rem;font-size:1.05rem;">Your Cinema Library is ready to index</h2>
        <p style="margin:0;color:var(--text-muted);font-size:0.9rem;">
          Scan <code>/media</code> to populate your local Movies and TV Shows with TMDB posters and 4K/HDR/5.1 badges, or browse Discover to grab titles directly via Usenet.
        </p>
      </div>
      <div style="display:flex;gap:0.5rem;">
        <button type="button" class="mwap-btn mwap-btn-primary" disabled={indexing} onclick={() => void triggerIndex()}>
          {indexing ? 'Scanning…' : 'Scan Local Library'}
        </button>
        <a href="/discover" class="mwap-btn">Open Discover</a>
      </div>
    </div>
  {/if}

  {#if recentMovies.length > 0}
    <section style="display:flex;flex-direction:column;gap:0.65rem;">
      <div style="display:flex;justify-content:space-between;align-items:center;">
        <h2 style="margin:0;font-size:1.1rem;">Recently Added Movies</h2>
        <a href="/movies" style="font-size:0.86rem;color:var(--accent);">View All →</a>
      </div>
      <div class="poster-grid">
        {#each recentMovies.slice(0, 8) as m (m.id)}
          <a href="/movies?play={m.id}" class="poster-card" style="text-decoration:none;">
            <div class="poster-media">
              {#if m.poster_url}
                <img src={m.poster_url} alt={m.title} loading="lazy" />
              {:else}
                <div class="poster-placeholder">{m.title}</div>
              {/if}
              <div class="poster-top-badges">
                <span class="poster-type">{m.height && m.height >= 2000 ? '4K' : m.height ? `${m.height}p` : 'Film'}</span>
                {#if m.hdr}<span class="poster-rating">HDR</span>{/if}
              </div>
            </div>
            <div class="poster-body">
              <div class="poster-title">{m.title}</div>
              <div class="poster-meta">
                <span>{m.year || '—'}</span>
                <span class="status-pill ok">{m.audio_channels && m.audio_channels >= 6 ? '5.1' : m.video_codec?.toUpperCase() || 'Local'}</span>
              </div>
            </div>
          </a>
        {/each}
      </div>
    </section>
  {/if}

  {#if recentTV.length > 0}
    <section style="display:flex;flex-direction:column;gap:0.65rem;">
      <div style="display:flex;justify-content:space-between;align-items:center;">
        <h2 style="margin:0;font-size:1.1rem;">Recently Added TV Shows</h2>
        <a href="/tv-shows" style="font-size:0.86rem;color:var(--accent);">View All →</a>
      </div>
      <div class="poster-grid">
        {#each recentTV.slice(0, 8) as show (show.key)}
          <a href="/tv-shows?show={encodeURIComponent(show.key)}" class="poster-card" style="text-decoration:none;">
            <div class="poster-media">
              {#if show.poster_url}
                <img src={show.poster_url} alt={show.title} loading="lazy" />
              {:else}
                <div class="poster-placeholder">{show.title}</div>
              {/if}
              <div class="poster-top-badges">
                <span class="poster-type">{show.episode_count} ep{show.episode_count === 1 ? '' : 's'}</span>
              </div>
            </div>
            <div class="poster-body">
              <div class="poster-title">{show.title}</div>
              <div class="poster-meta">
                <span>{show.year || '—'}</span>
                <span class="status-pill info">{show.seasons.length} season{show.seasons.length === 1 ? '' : 's'}</span>
              </div>
            </div>
          </a>
        {/each}
      </div>
    </section>
  {/if}

  {#if watchlistUpcoming.length > 0}
    <section style="display:flex;flex-direction:column;gap:0.65rem;">
      <h2 style="margin:0;font-size:1.1rem;">Upcoming Auto-Download Watchlist</h2>
      <div class="chip-row">
        {#each watchlistUpcoming as w (w.id)}
          <span class="status-pill warn">
            {w.title} {w.release_date ? `(${w.release_date})` : ''} · {w.status}
          </span>
        {/each}
      </div>
    </section>
  {/if}

  {#if quickPicks.length > 0}
    <section style="display:flex;flex-direction:column;gap:0.65rem;">
      <div style="display:flex;justify-content:space-between;align-items:center;">
        <h2 style="margin:0;font-size:1.1rem;">Quick Picks from Discover</h2>
        <a href="/discover" style="font-size:0.86rem;color:var(--accent);">Explore All →</a>
      </div>
      <div class="poster-grid">
        {#each quickPicks.slice(0, 6) as item (`${item.media_type}-${item.tmdb_id}`)}
          <a href="/discover?q={encodeURIComponent(item.title)}" class="poster-card" style="text-decoration:none;">
            <div class="poster-media">
              {#if item.poster_url}
                <img src={item.poster_url} alt={item.title} loading="lazy" />
              {:else}
                <div class="poster-placeholder">{item.title}</div>
              {/if}
              <div class="poster-top-badges">
                <span class="poster-type">{item.media_type === 'tv' ? 'TV' : 'Film'}</span>
                {#if item.vote_average > 0}
                  <span class="poster-rating">★ {item.vote_average.toFixed(1)}</span>
                {/if}
              </div>
            </div>
            <div class="poster-body">
              <div class="poster-title">{item.title}</div>
              <div class="poster-meta">
                <span>{item.year || '—'}</span>
              </div>
            </div>
          </a>
        {/each}
      </div>
    </section>
  {/if}
</section>
