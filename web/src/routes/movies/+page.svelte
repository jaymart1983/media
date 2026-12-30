<script lang="ts">
  import { page } from '$app/state';
  import { apiFetch, Dialog } from '@mwap/ui';
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import LibraryScanBanner from '$lib/components/LibraryScanBanner.svelte';
  import { formatBytes, formatDuration, mediaStore, type CinemaLibraryItem } from '$lib/media.svelte';

  let movies = $state<CinemaLibraryItem[]>([]);
  let search = $state('');
  let loading = $state(true);
  let selectedMovie = $state<CinemaLibraryItem | null>(null);
  let modalOpen = $state(false);
  let playingItemId = $state<string | null>(null);
  let autoPlayHandled = $state(false);

  async function loadMovies() {
    loading = true;
    try {
      const qs = search.trim() ? `?q=${encodeURIComponent(search.trim())}` : '';
      const res = await apiFetch<{ movies: CinemaLibraryItem[] }>(`/api/library/movies${qs}`);
      movies = res.movies || [];
    } catch {
      movies = [];
    } finally {
      loading = false;
    }
  }

  async function reindex() {
    await mediaStore.startLibraryScan(false);
  }

  function openMovie(m: CinemaLibraryItem) {
    selectedMovie = m;
    modalOpen = true;
  }

  $effect(() => {
    void loadMovies();
    const playParam = page.url.searchParams.get('play');
    if (playParam && !autoPlayHandled) {
      autoPlayHandled = true;
      playingItemId = playParam;
    }
  });
</script>

<svelte:head>
  <title>Movies — Media</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div>
      <h1>Movies</h1>
      <p class="media-subtitle">
        Your local Cinema movie library with 4K, HDR, HEVC, and 5.1 surround metadata.
      </p>
    </div>

    <form
      class="media-toolbar"
      onsubmit={(e) => {
        e.preventDefault();
        void loadMovies();
      }}
    >
      <input class="mwap-input" placeholder="Search movies…" bind:value={search} />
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

  <LibraryScanBanner onRefresh={() => void loadMovies()} />

  {#if loading}
    <p style="color:var(--text-muted);">Loading movies…</p>
  {:else if movies.length === 0}
    <div class="mwap-card" style="padding:1.5rem;text-align:center;display:grid;gap:0.75rem;justify-items:center;">
      <p style="margin:0;color:var(--text-muted);">
        No movies indexed yet. Click <strong>Scan Local Library</strong> to index your <code>/media</code> folders in the background.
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
      {#each movies as m (m.id)}
        <button type="button" class="poster-card" onclick={() => openMovie(m)}>
          <div class="poster-media">
            {#if m.poster_url}
              <img src={m.poster_url} alt={m.title} loading="lazy" />
            {:else}
              <div class="poster-placeholder">{m.title}</div>
            {/if}
            <div class="poster-top-badges">
              <span class="poster-type">{m.height && m.height >= 2000 ? '4K' : m.height ? `${m.height}p` : 'HD'}</span>
              {#if m.hdr}
                <span class="poster-rating">HDR</span>
              {:else if m.vote_average > 0}
                <span class="poster-rating">★ {m.vote_average.toFixed(1)}</span>
              {/if}
            </div>
          </div>
          <div class="poster-body">
            <div class="poster-title">{m.title}</div>
            <div class="poster-meta">
              <span>{m.year || '—'}</span>
              <span class="status-pill ok">
                {m.audio_channels && m.audio_channels >= 6 ? '5.1' : m.video_codec?.toUpperCase() || 'Ready'}
              </span>
            </div>
          </div>
        </button>
      {/each}
    </div>
  {/if}
</section>

<Dialog open={modalOpen} title={selectedMovie?.title || 'Movie'} onClose={() => (modalOpen = false)}>
  {#if selectedMovie}
    <div style="display:flex;flex-direction:column;gap:0.85rem;">
      {#if selectedMovie.backdrop_url}
        <img src={selectedMovie.backdrop_url} alt="" style="width:100%;max-height:220px;object-fit:cover;border-radius:10px;" />
      {/if}
      <div style="display:flex;flex-wrap:wrap;gap:0.4rem;">
        {#if selectedMovie.year}<span class="status-pill muted">{selectedMovie.year}</span>{/if}
        {#if selectedMovie.height}<span class="status-pill info">{selectedMovie.height >= 2000 ? '4K UHD' : `${selectedMovie.height}p`}</span>{/if}
        {#if selectedMovie.hdr}<span class="status-pill warn">HDR</span>{/if}
        {#if selectedMovie.video_codec}<span class="status-pill muted">{selectedMovie.video_codec.toUpperCase()}</span>{/if}
        {#if selectedMovie.audio_codec}
          <span class="status-pill ok">
            {selectedMovie.audio_codec.toUpperCase()} {selectedMovie.audio_channels ? `${selectedMovie.audio_channels}ch` : ''}
          </span>
        {/if}
        <span class="status-pill muted">{formatDuration(selectedMovie.duration_sec)}</span>
        <span class="status-pill muted">{formatBytes(selectedMovie.size_bytes)}</span>
      </div>
      {#if selectedMovie.overview}
        <p style="margin:0;line-height:1.5;font-size:0.92rem;">{selectedMovie.overview}</p>
      {/if}
      <div style="display:flex;gap:0.55rem;flex-wrap:wrap;">
        <button
          type="button"
          class="mwap-btn mwap-btn-primary"
          onclick={() => {
            modalOpen = false;
            playingItemId = selectedMovie?.id || null;
          }}
        >
          ▶ Watch Now
        </button>
      </div>
      {#if selectedMovie.file_path}
        <div class="code-block">{selectedMovie.file_path}</div>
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
