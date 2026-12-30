<script lang="ts">
  import { page } from '$app/state';
  import { apiFetch, Dialog } from '@mwap/ui';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import LibraryScanBanner from '$lib/components/LibraryScanBanner.svelte';
  import {
    formatBytes,
    formatDuration,
    mediaStore,
    type CinemaLibraryItem,
    type TVShowGroup
  } from '$lib/media.svelte';

  let shows = $state<TVShowGroup[]>([]);
  let search = $state('');
  let loading = $state(true);
  let selectedShow = $state<TVShowGroup | null>(null);
  let activeSeasonIdx = $state(0);
  let modalOpen = $state(false);
  let playingItemId = $state<string | null>(null);
  let queryHandled = $state(false);

  async function loadTV() {
    loading = true;
    try {
      const qs = search.trim() ? `?q=${encodeURIComponent(search.trim())}` : '';
      const res = await apiFetch<{ shows: TVShowGroup[] }>(`/api/library/tv${qs}`);
      shows = res.shows || [];
    } catch {
      shows = [];
    } finally {
      loading = false;
    }
  }

  async function reindex() {
    await mediaStore.startLibraryScan(false);
  }

  function openShow(show: TVShowGroup) {
    selectedShow = show;
    activeSeasonIdx = 0;
    modalOpen = true;
  }

  function codecLabel(ep: CinemaLibraryItem): string {
    const parts: string[] = [];
    if (ep.height && ep.height >= 2000) parts.push('4K');
    else if (ep.height) parts.push(`${ep.height}p`);
    if (ep.hdr) parts.push('HDR');
    if (ep.video_codec) parts.push(ep.video_codec.toUpperCase());
    if (ep.audio_channels && ep.audio_channels >= 6) parts.push('5.1');
    return parts.join(' · ') || 'Local';
  }

  $effect(() => {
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
        if (match) openShow(match);
      }
    });
  });
</script>

<svelte:head>
  <title>TV Shows — Media</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div>
      <h1>TV Library</h1>
      <p class="media-subtitle">
        Local TV shows organized by season and episode with codec, HDR, and 5.1 surround badges.
      </p>
    </div>

    <form
      class="media-toolbar"
      onsubmit={(e) => {
        e.preventDefault();
        void loadTV();
      }}
    >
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
      <div style="display:flex;gap:0.5rem;">
        <button
          type="button"
          class="mwap-btn mwap-btn-primary"
          disabled={Boolean(mediaStore.libraryScan?.running)}
          onclick={() => void reindex()}
        >
          {mediaStore.libraryScan?.running ? 'Scanning…' : 'Scan Local Library'}
        </button>
      </div>
    </div>
  {:else}
    <div class="poster-grid">
      {#each shows as show (show.key)}
        <button type="button" class="poster-card" onclick={() => openShow(show)}>
          <div class="poster-media">
            {#if show.poster_url}
              <img src={show.poster_url} alt={show.title} loading="lazy" />
            {:else}
              <div class="poster-placeholder">{show.title}</div>
            {/if}
            <div class="poster-top-badges">
              <span class="poster-type">{show.seasons.length}S · {show.episode_count}E</span>
              {#if show.vote_average > 0}
                <span class="poster-rating">★ {show.vote_average.toFixed(1)}</span>
              {/if}
            </div>
          </div>
          <div class="poster-body">
            <div class="poster-title">{show.title}</div>
            <div class="poster-meta">
              <span>{show.year || '—'}</span>
              <span class="status-pill ok">In Library</span>
            </div>
          </div>
        </button>
      {/each}
    </div>
  {/if}
</section>

<Dialog open={modalOpen} title={selectedShow?.title || 'TV Show'} onClose={() => (modalOpen = false)}>
  {#if selectedShow}
    <div style="display:flex;flex-direction:column;gap:0.85rem;">
      {#if selectedShow.backdrop_url}
        <img src={selectedShow.backdrop_url} alt="" style="width:100%;max-height:200px;object-fit:cover;border-radius:10px;" />
      {/if}
      {#if selectedShow.overview}
        <p style="margin:0;font-size:0.9rem;line-height:1.5;">{selectedShow.overview}</p>
      {/if}

      {#if selectedShow.seasons.length > 0}
        <div class="chip-row">
          {#each selectedShow.seasons as s, idx (s.season_number)}
            <button
              type="button"
              class="chip-btn"
              class:active={activeSeasonIdx === idx}
              onclick={() => (activeSeasonIdx = idx)}
            >
              Season {s.season_number} ({s.episodes.length})
            </button>
          {/each}
        </div>

        {@const curSeason = selectedShow.seasons[activeSeasonIdx]}
        {#if curSeason}
          <div style="display:flex;flex-direction:column;gap:0.5rem;">
            {#each curSeason.episodes as ep (ep.id)}
              <div style="border:1px solid var(--border);border-radius:10px;padding:0.7rem 0.85rem;display:flex;justify-content:space-between;align-items:center;gap:0.75rem;flex-wrap:wrap;">
                <div>
                  <strong>
                    S{String(ep.season_number || 1).padStart(2, '0')}E{String(ep.episode_number || 1).padStart(2, '0')}
                    {ep.episode_title ? ` — ${ep.episode_title}` : ''}
                  </strong>
                  <div style="font-size:0.78rem;color:var(--text-muted);display:flex;gap:0.45rem;flex-wrap:wrap;margin-top:0.2rem;">
                    <span>{codecLabel(ep)}</span>
                    <span>· {formatDuration(ep.duration_sec)}</span>
                    <span>· {formatBytes(ep.size_bytes)}</span>
                  </div>
                </div>
                <button
                  type="button"
                  class="mwap-btn mwap-btn-primary"
                  onclick={() => {
                    modalOpen = false;
                    playingItemId = ep.id;
                  }}
                >
                  ▶ Watch Now
                </button>
              </div>
            {/each}
          </div>
        {/if}
      {/if}
    </div>
  {/if}
</Dialog>

{#if playingItemId}
  <CinemaPlayer
    itemId={playingItemId}
    onClose={() => (playingItemId = null)}
    onPlayNext={(nextId) => (playingItemId = nextId)}
  />
{/if}
