<script lang="ts">
  import CinemaPlayer from '$lib/components/CinemaPlayer.svelte';
  import {
    discoverCache,
    formatDuration,
    localStatusMeta,
    type CinemaLibraryItem,
    type ContinueWatchingItem,
    type DiscoverItem,
    type DiscoverResult,
    type ReadyToast,
    type TitleDetails,
    type TVShowGroup
  } from '$lib/media.svelte';

  const TV_TOKEN_STORAGE_KEY = 'media.tv.token';

  type TVTab = 'home' | 'tv' | 'movies' | 'discover';

  let tvToken = $state('');
  let paired = $state(false);
  let checkingAuth = $state(true);

  // Pairing flow state
  let pairCode = $state('');
  let pollSecret = $state('');
  let pairStatus = $state<'idle' | 'pending' | 'expired' | 'error'>('idle');
  let pairOrigin = $state('');
  let pairError = $state('');

  // Active 4-tab 10-foot UI state (ZERO admin controls)
  let activeTab = $state<TVTab>('home');
  let continueWatching = $state<ContinueWatchingItem[]>([]);
  let movies = $state<CinemaLibraryItem[]>([]);
  let shows = $state<TVShowGroup[]>([]);
  let discoverKind = $state<'movie' | 'tv'>('movie');
  let discoverRelease = $state<'current' | 'future'>('current');
  let discoverItems = $state<DiscoverItem[]>([]);
  let loadingContent = $state(false);

  // Detail / Show overlay state
  let selectedShow = $state<TVShowGroup | null>(null);
  let selectedSeasonIdx = $state(0);
  let selectedDiscover = $state<TitleDetails | null>(null);
  let trailerPlaying = $state(false);
  let discoverActionMsg = $state('');
  let playingItemId = $state<string | null>(null);
  let readyToast = $state<ReadyToast | null>(null);

  let pollTimer: number | null = null;
  let sseSource: EventSource | null = null;

  function tvHeaders(): Record<string, string> {
    const h: Record<string, string> = { 'Content-Type': 'application/json' };
    if (tvToken) h['Authorization'] = `Bearer ${tvToken}`;
    return h;
  }

  async function tvFetch<T>(url: string, init?: globalThis.RequestInit): Promise<T> {
    const res = await fetch(url, {
      ...init,
      headers: {
        ...tvHeaders(),
        ...(init?.headers as Record<string, string> | undefined)
      }
    });
    if (res.status === 401) {
      unpairTV();
      throw new Error('TV session expired or revoked');
    }
    if (!res.ok) {
      const txt = await res.text();
      throw new Error(txt || `HTTP ${res.status}`);
    }
    return res.json() as Promise<T>;
  }

  function formattedPairCode(): string {
    if (pairCode.length === 6) {
      return `${pairCode.slice(0, 3)}-${pairCode.slice(3)}`;
    }
    return pairCode;
  }

  async function startPairing() {
    pairStatus = 'pending';
    pairError = '';
    try {
      const res = await fetch('/api/tv/pair/start', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ device_name: 'Living Room TV' })
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = (await res.json()) as { code: string; poll_secret: string };
      pairCode = data.code;
      pollSecret = data.poll_secret;
      beginPolling();
    } catch (e) {
      pairStatus = 'error';
      pairError = e instanceof Error ? e.message : 'Unable to start pairing';
    }
  }

  function stopPolling() {
    if (pollTimer !== null) {
      window.clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  function beginPolling() {
    stopPolling();
    pollTimer = window.setInterval(async () => {
      if (!pairCode || !pollSecret) return;
      try {
        const res = await fetch(
          `/api/tv/pair/poll?code=${encodeURIComponent(pairCode)}&secret=${encodeURIComponent(pollSecret)}`
        );
        if (!res.ok) return;
        const data = (await res.json()) as { status: string; device_token?: string };
        if (data.status === 'approved' && data.device_token) {
          stopPolling();
          tvToken = data.device_token;
          localStorage.setItem(TV_TOKEN_STORAGE_KEY, tvToken);
          notifyNativeBridgePaired(tvToken);
          paired = true;
          connectTVStream();
          await loadAllTabs();
        } else if (data.status === 'expired') {
          stopPolling();
          pairStatus = 'expired';
        }
      } catch {
        // retry on next tick
      }
    }, 3000);
  }

  function connectTVStream() {
    if (sseSource) {
      sseSource.close();
      sseSource = null;
    }
    const qs = tvToken ? `?tv_token=${encodeURIComponent(tvToken)}` : '';
    const es = new EventSource(`/api/tv/events/stream${qs}`);
    sseSource = es;
    es.addEventListener('message', (evt) => {
      try {
        const parsed = JSON.parse((evt as MessageEvent).data) as { type: string; data: unknown };
        if (parsed.type === 'activity.ready' && parsed.data && typeof parsed.data === 'object') {
          readyToast = parsed.data as ReadyToast;
          void loadHomeAndLibrary();
        } else if (parsed.type === 'library.updated') {
          void loadHomeAndLibrary();
        }
      } catch {
        // ignore malformed frames
      }
    });
  }

  function unpairTV() {
    stopPolling();
    if (sseSource) {
      sseSource.close();
      sseSource = null;
    }
    tvToken = '';
    localStorage.removeItem(TV_TOKEN_STORAGE_KEY);
    paired = false;
    void startPairing();
  }

  async function loadHomeAndLibrary() {
    loadingContent = true;
    try {
      const [homeRes, movRes, tvRes] = await Promise.all([
        tvFetch<{ continue_watching: ContinueWatchingItem[] }>('/api/home'),
        tvFetch<{ movies: CinemaLibraryItem[] }>('/api/library/movies'),
        tvFetch<{ shows: TVShowGroup[] }>('/api/library/tv')
      ]);
      continueWatching = homeRes.continue_watching || [];
      movies = movRes.movies || [];
      shows = tvRes.shows || [];
    } catch {
      // handled in tvFetch
    } finally {
      loadingContent = false;
    }
  }

  async function loadDiscover() {
    const key = `tv:${discoverKind}:${discoverRelease}`;
    const cached = discoverCache.getResult(key);
    if (cached) {
      discoverItems = cached.data.items || [];
      if (!cached.stale) return;
      void tvFetch<DiscoverResult>(
        `/api/discover?media_type=${discoverKind}&release=${discoverRelease}&page=1`
      )
        .then((fresh) => {
          discoverCache.setResult(key, fresh);
          discoverItems = fresh.items || [];
        })
        .catch(() => {});
      return;
    }
    try {
      const res = await tvFetch<DiscoverResult>(
        `/api/discover?media_type=${discoverKind}&release=${discoverRelease}&page=1`
      );
      discoverCache.setResult(key, res);
      discoverItems = res.items || [];
    } catch {
      discoverItems = [];
    }
  }

  async function loadAllTabs() {
    await Promise.all([loadHomeAndLibrary(), loadDiscover()]);
    focusFirstElement();
  }

  async function openDiscoverDetails(item: DiscoverItem) {
    trailerPlaying = false;
    discoverActionMsg = '';
    try {
      selectedDiscover = await tvFetch<TitleDetails>(
        `/api/discover/${encodeURIComponent(item.media_type)}/${item.tmdb_id}`
      );
    } catch {
      selectedDiscover = null;
    }
  }

  async function downloadDiscoverTitle() {
    if (!selectedDiscover) return;
    discoverActionMsg = 'Starting Usenet download…';
    try {
      await tvFetch('/api/downloads', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: selectedDiscover.tmdb_id,
          media_type: selectedDiscover.media_type,
          title: selectedDiscover.title,
          year: selectedDiscover.year || 0,
          poster_url: selectedDiscover.poster_url || '',
          search_now: true
        })
      });
      discoverActionMsg = 'Downloading in background! You will see a notification when ready.';
    } catch (e) {
      discoverActionMsg = e instanceof Error ? e.message : 'Download failed';
    }
  }

  async function watchlistDiscoverTitle() {
    if (!selectedDiscover) return;
    try {
      await tvFetch('/api/watchlist', {
        method: 'POST',
        body: JSON.stringify({
          tmdb_id: selectedDiscover.tmdb_id,
          media_type: selectedDiscover.media_type,
          title: selectedDiscover.title,
          year: selectedDiscover.year || 0,
          release_date: selectedDiscover.release_date || '',
          poster_url: selectedDiscover.poster_url || '',
          auto_download: true
        })
      });
      selectedDiscover = { ...selectedDiscover, in_watchlist: true };
      discoverActionMsg = 'Added to Auto-Download Watchlist!';
    } catch (e) {
      discoverActionMsg = e instanceof Error ? e.message : 'Watchlist failed';
    }
  }

  function focusFirstElement() {
    queueMicrotask(() => {
      const first = document.querySelector<HTMLElement>('[data-tv-focusable]');
      first?.focus();
    });
  }

  // 10-foot D-pad spatial navigation (ArrowUp/Down/Left/Right + Backspace/Escape)
  function handleTVKeydown(e: KeyboardEvent) {
    if (playingItemId) return; // CinemaPlayer owns keys while playing

    if (e.key === 'Backspace' || e.key === 'Escape') {
      if (trailerPlaying) {
        e.preventDefault();
        trailerPlaying = false;
        return;
      }
      if (selectedDiscover) {
        e.preventDefault();
        selectedDiscover = null;
        return;
      }
      if (selectedShow) {
        e.preventDefault();
        selectedShow = null;
        return;
      }
      return;
    }

    if (!['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight'].includes(e.key)) return;
    const scope: Element | Document =
      document.querySelector('.tv-modal-overlay') || document.querySelector('.tv-shell') || document;
    const candidates = Array.from(scope.querySelectorAll<HTMLElement>('[data-tv-focusable]')).filter(
      (el) => el.offsetParent !== null && !el.hasAttribute('disabled')
    );
    if (candidates.length === 0) return;

    const active = document.activeElement as HTMLElement | null;
    if (!active || !candidates.includes(active)) {
      e.preventDefault();
      candidates[0].focus();
      candidates[0].scrollIntoView({ block: 'nearest', inline: 'nearest' });
      return;
    }

    e.preventDefault();
    const aRect = active.getBoundingClientRect();
    const ax = aRect.left + aRect.width / 2;
    const ay = aRect.top + aRect.height / 2;

    let best: HTMLElement | null = null;
    let bestScore = Infinity;

    for (const el of candidates) {
      if (el === active) continue;
      const r = el.getBoundingClientRect();
      const bx = r.left + r.width / 2;
      const by = r.top + r.height / 2;
      const dx = bx - ax;
      const dy = by - ay;

      let primary = 0;
      let secondary = 0;
      if (e.key === 'ArrowRight' && dx > 12) {
        primary = dx;
        secondary = Math.abs(dy);
      } else if (e.key === 'ArrowLeft' && dx < -12) {
        primary = -dx;
        secondary = Math.abs(dy);
      } else if (e.key === 'ArrowDown' && dy > 12) {
        primary = dy;
        secondary = Math.abs(dx);
      } else if (e.key === 'ArrowUp' && dy < -12) {
        primary = -dy;
        secondary = Math.abs(dx);
      } else {
        continue;
      }

      const score = primary + secondary * 2.4;
      if (score < bestScore) {
        bestScore = score;
        best = el;
      }
    }

    if (best) {
      best.focus();
      best.scrollIntoView({ behavior: 'smooth', block: 'nearest', inline: 'nearest' });
    }
  }

  function notifyNativeBridgePaired(tok: string) {
    if (!tok || typeof window === 'undefined') return;
    const bridge = (window as unknown as { MediaTVBridge?: { onPaired?: (t: string) => void } }).MediaTVBridge;
    bridge?.onPaired?.(tok);
  }

  async function bootstrapTV() {
    pairOrigin = window.location.origin;
    const saved = localStorage.getItem(TV_TOKEN_STORAGE_KEY) || '';
    tvToken = saved;

    // Verify existing TV token OR existing browser cookie session
    try {
      const res = await fetch('/api/tv/me', { headers: tvHeaders() });
      if (res.ok) {
        paired = true;
        checkingAuth = false;
        if (tvToken) notifyNativeBridgePaired(tvToken);
        connectTVStream();
        await loadAllTabs();
        return;
      }
    } catch {
      // fall through to pairing
    }

    if (saved) {
      localStorage.removeItem(TV_TOKEN_STORAGE_KEY);
      tvToken = '';
    }
    checkingAuth = false;
    await startPairing();
  }

  $effect(() => {
    void bootstrapTV();
    return () => {
      stopPolling();
      if (sseSource) sseSource.close();
    };
  });
</script>

<svelte:head>
  <title>Media TV</title>
</svelte:head>

<svelte:window onkeydown={handleTVKeydown} />

<div class="tv-shell">
  {#if checkingAuth}
    <div class="tv-center-panel">
      <img src="/logo.svg" alt="Media" width="72" height="72" />
      <p style="font-size:1.35rem;color:#94a3b8;">Connecting to Media…</p>
    </div>
  {:else if !paired}
    <div class="tv-center-panel">
      <img src="/logo.svg" alt="Media" width="72" height="72" />
      <h1 style="margin:0;font-size:2.2rem;">Pair this TV with Media</h1>
      <p style="margin:0;font-size:1.15rem;color:#cbd5e1;max-width:600px;text-align:center;">
        On your phone or computer, open <strong style="color:#a78bfa;">{pairOrigin}/link</strong> and enter this 6-character code:
      </p>

      {#if pairCode}
        <div class="tv-pair-code">{formattedPairCode()}</div>
      {/if}

      {#if pairStatus === 'expired' || pairStatus === 'error'}
        <p style="color:#fca5a5;">{pairError || 'Code expired. Generate a fresh code below.'}</p>
        <button type="button" class="tv-btn tv-btn-primary" data-tv-focusable onclick={() => void startPairing()}>
          Generate New Code
        </button>
      {:else}
        <p style="color:#94a3b8;font-size:0.98rem;">Waiting for approval from your phone or browser…</p>
      {/if}
    </div>
  {:else}
    <!-- 10-Foot 4-Tab Header (ZERO Admin/Ops Controls) -->
    <header class="tv-header">
      <div style="display:flex;align-items:center;gap:0.75rem;">
        <img src="/logo.svg" alt="" width="38" height="38" />
        <strong style="font-size:1.35rem;letter-spacing:-0.02em;">Media</strong>
      </div>

      <nav class="tv-nav" aria-label="TV Navigation">
        <button
          type="button"
          class="tv-nav-btn"
          class:active={activeTab === 'home'}
          data-tv-focusable
          onclick={() => (activeTab = 'home')}
        >
          Home
        </button>
        <button
          type="button"
          class="tv-nav-btn"
          class:active={activeTab === 'tv'}
          data-tv-focusable
          onclick={() => (activeTab = 'tv')}
        >
          TV
        </button>
        <button
          type="button"
          class="tv-nav-btn"
          class:active={activeTab === 'movies'}
          data-tv-focusable
          onclick={() => (activeTab = 'movies')}
        >
          Movies
        </button>
        <button
          type="button"
          class="tv-nav-btn"
          class:active={activeTab === 'discover'}
          data-tv-focusable
          onclick={() => {
            activeTab = 'discover';
            if (discoverItems.length === 0) void loadDiscover();
          }}
        >
          Discover
        </button>
      </nav>

      <div style="display:flex;gap:0.5rem;">
        {#if tvToken}
          <button type="button" class="tv-btn" data-tv-focusable onclick={unpairTV}>
            Unpair TV
          </button>
        {/if}
      </div>
    </header>

    {#if readyToast}
      <div class="tv-toast">
        <div>
          <strong style="color:#4ade80;">Ready to Watch:</strong> {readyToast.title}
        </div>
        <div style="display:flex;gap:0.5rem;">
          <button
            type="button"
            class="tv-btn tv-btn-primary"
            data-tv-focusable
            onclick={() => {
              playingItemId = readyToast?.library_item_id || null;
              readyToast = null;
            }}
          >
            ▶ Watch Now
          </button>
          <button type="button" class="tv-btn" data-tv-focusable onclick={() => (readyToast = null)}>
            Dismiss
          </button>
        </div>
      </div>
    {/if}

    <main class="tv-main">
      {#if activeTab === 'home'}
        {#if continueWatching.length > 0}
          <section class="tv-section">
            <h2>Continue Watching</h2>
            <div class="tv-grid">
              {#each continueWatching as cw (cw.item.id)}
                <button
                  type="button"
                  class="tv-card"
                  data-tv-focusable
                  onclick={() => (playingItemId = cw.item.id)}
                >
                  <div class="tv-poster">
                    {#if cw.item.poster_url}
                      <img src={cw.item.poster_url} alt={cw.item.title} />
                    {:else}
                      <div class="tv-poster-fallback">{cw.item.title}</div>
                    {/if}
                    <div class="tv-progress-bar">
                      <div style="width:{Math.min(100, Math.max(5, cw.progress_pct))}%;"></div>
                    </div>
                  </div>
                  <div class="tv-card-title">{cw.item.title}</div>
                  <div class="tv-card-sub">Resume · {formatDuration(cw.progress.position_sec)}</div>
                </button>
              {/each}
            </div>
          </section>
        {/if}

        <section class="tv-section">
          <h2>Recently Added Movies</h2>
          {#if movies.length === 0 && !loadingContent}
            <p class="tv-empty">No local movies yet. Browse Discover to grab your first movie.</p>
          {:else}
            <div class="tv-grid">
              {#each movies.slice(0, 12) as m (m.id)}
                <button
                  type="button"
                  class="tv-card"
                  data-tv-focusable
                  onclick={() => (playingItemId = m.id)}
                >
                  <div class="tv-poster">
                    {#if m.poster_url}
                      <img src={m.poster_url} alt={m.title} />
                    {:else}
                      <div class="tv-poster-fallback">{m.title}</div>
                    {/if}
                    <span class="tv-badge">{m.height && m.height >= 2000 ? '4K' : 'HD'}{m.hdr ? ' HDR' : ''}</span>
                  </div>
                  <div class="tv-card-title">{m.title}</div>
                  <div class="tv-card-sub">{m.year || ''} {m.audio_channels && m.audio_channels >= 6 ? '· 5.1' : ''}</div>
                </button>
              {/each}
            </div>
          {/if}
        </section>

        <section class="tv-section">
          <h2>TV Shows</h2>
          {#if shows.length === 0 && !loadingContent}
            <p class="tv-empty">No TV shows in your library yet.</p>
          {:else}
            <div class="tv-grid">
              {#each shows.slice(0, 12) as sh (sh.key)}
                <button
                  type="button"
                  class="tv-card"
                  data-tv-focusable
                  onclick={() => {
                    selectedShow = sh;
                    selectedSeasonIdx = 0;
                  }}
                >
                  <div class="tv-poster">
                    {#if sh.poster_url}
                      <img src={sh.poster_url} alt={sh.title} />
                    {:else}
                      <div class="tv-poster-fallback">{sh.title}</div>
                    {/if}
                    <span class="tv-badge">{sh.episode_count} eps</span>
                  </div>
                  <div class="tv-card-title">{sh.title}</div>
                  <div class="tv-card-sub">{sh.seasons.length} season{sh.seasons.length === 1 ? '' : 's'}</div>
                </button>
              {/each}
            </div>
          {/if}
        </section>
      {:else if activeTab === 'tv'}
        <section class="tv-section">
          <h2>TV Library ({shows.length})</h2>
          <div class="tv-grid">
            {#each shows as sh (sh.key)}
              <button
                type="button"
                class="tv-card"
                data-tv-focusable
                onclick={() => {
                  selectedShow = sh;
                  selectedSeasonIdx = 0;
                }}
              >
                <div class="tv-poster">
                  {#if sh.poster_url}
                    <img src={sh.poster_url} alt={sh.title} />
                  {:else}
                    <div class="tv-poster-fallback">{sh.title}</div>
                  {/if}
                  <span class="tv-badge">{sh.seasons.length}S · {sh.episode_count}E</span>
                </div>
                <div class="tv-card-title">{sh.title}</div>
                <div class="tv-card-sub">{sh.year || ''}</div>
              </button>
            {/each}
          </div>
        </section>
      {:else if activeTab === 'movies'}
        <section class="tv-section">
          <h2>Movie Library ({movies.length})</h2>
          <div class="tv-grid">
            {#each movies as m (m.id)}
              <button
                type="button"
                class="tv-card"
                data-tv-focusable
                onclick={() => (playingItemId = m.id)}
              >
                <div class="tv-poster">
                  {#if m.poster_url}
                    <img src={m.poster_url} alt={m.title} />
                  {:else}
                    <div class="tv-poster-fallback">{m.title}</div>
                  {/if}
                  <span class="tv-badge">{m.height && m.height >= 2000 ? '4K' : 'HD'}{m.hdr ? ' HDR' : ''}</span>
                </div>
                <div class="tv-card-title">{m.title}</div>
                <div class="tv-card-sub">{m.year || ''}</div>
              </button>
            {/each}
          </div>
        </section>
      {:else if activeTab === 'discover'}
        <section class="tv-section">
          <div style="display:flex;flex-wrap:wrap;gap:0.65rem;align-items:center;margin-bottom:0.5rem;">
            <button
              type="button"
              class="tv-btn"
              class:tv-btn-primary={discoverKind === 'movie'}
              data-tv-focusable
              onclick={() => {
                discoverKind = 'movie';
                void loadDiscover();
              }}
            >
              Movies
            </button>
            <button
              type="button"
              class="tv-btn"
              class:tv-btn-primary={discoverKind === 'tv'}
              data-tv-focusable
              onclick={() => {
                discoverKind = 'tv';
                void loadDiscover();
              }}
            >
              TV Shows
            </button>
            <button
              type="button"
              class="tv-btn"
              class:tv-btn-primary={discoverRelease === 'current'}
              data-tv-focusable
              onclick={() => {
                discoverRelease = 'current';
                void loadDiscover();
              }}
            >
              Current
            </button>
            <button
              type="button"
              class="tv-btn"
              class:tv-btn-primary={discoverRelease === 'future'}
              data-tv-focusable
              onclick={() => {
                discoverRelease = 'future';
                void loadDiscover();
              }}
            >
              Future Watchlist
            </button>
          </div>

          <div class="tv-grid">
            {#each discoverItems as item (`${item.media_type}-${item.tmdb_id}`)}
              {@const st = localStatusMeta(item.local_status)}
              <button
                type="button"
                class="tv-card"
                data-tv-focusable
                onclick={() => void openDiscoverDetails(item)}
              >
                <div class="tv-poster">
                  {#if item.poster_url}
                    <img src={item.poster_url} alt={item.title} />
                  {:else}
                    <div class="tv-poster-fallback">{item.title}</div>
                  {/if}
                  {#if item.vote_average > 0}
                    <span class="tv-badge">★ {item.vote_average.toFixed(1)}</span>
                  {/if}
                </div>
                <div class="tv-card-title">{item.title}</div>
                <div class="tv-card-sub">{item.year || 'TBA'} · {st.label}</div>
              </button>
            {/each}
          </div>
        </section>
      {/if}
    </main>
  {/if}
</div>

{#if selectedShow}
  <div class="tv-modal-overlay">
    <div class="tv-modal">
      <div style="display:flex;justify-content:space-between;align-items:center;gap:1rem;">
        <h2 style="margin:0;font-size:1.6rem;">{selectedShow.title}</h2>
        <button type="button" class="tv-btn" data-tv-focusable onclick={() => (selectedShow = null)}>
          Close
        </button>
      </div>
      {#if selectedShow.overview}
        <p style="margin:0;color:#cbd5e1;font-size:1rem;">{selectedShow.overview}</p>
      {/if}
      <div style="display:flex;gap:0.5rem;flex-wrap:wrap;">
        {#each selectedShow.seasons as sea, idx (sea.season_number)}
          <button
            type="button"
            class="tv-btn"
            class:tv-btn-primary={selectedSeasonIdx === idx}
            data-tv-focusable
            onclick={() => (selectedSeasonIdx = idx)}
          >
            Season {sea.season_number}
          </button>
        {/each}
      </div>
      {#if selectedShow.seasons[selectedSeasonIdx]}
        <div style="display:grid;gap:0.55rem;max-height:50vh;overflow-y:auto;">
          {#each selectedShow.seasons[selectedSeasonIdx].episodes as ep (ep.id)}
            <button
              type="button"
              class="tv-episode-row"
              data-tv-focusable
              onclick={() => {
                selectedShow = null;
                playingItemId = ep.id;
              }}
            >
              <span>
                <strong>S{String(ep.season_number || 1).padStart(2, '0')}E{String(ep.episode_number || 1).padStart(2, '0')}</strong>
                {ep.episode_title ? ` — ${ep.episode_title}` : ''}
              </span>
              <span style="color:#a78bfa;font-weight:700;">▶ Play</span>
            </button>
          {/each}
        </div>
      {/if}
    </div>
  </div>
{/if}

{#if selectedDiscover}
  <div class="tv-modal-overlay">
    <div class="tv-modal">
      <div style="display:flex;justify-content:space-between;align-items:center;gap:1rem;">
        <h2 style="margin:0;font-size:1.6rem;">{selectedDiscover.title}</h2>
        <button
          type="button"
          class="tv-btn"
          data-tv-focusable
          onclick={() => {
            selectedDiscover = null;
            trailerPlaying = false;
          }}
        >
          Close
        </button>
      </div>

      {#if trailerPlaying && selectedDiscover.trailer_embed_url}
        <div style="width:100%;aspect-ratio:16/9;border-radius:12px;overflow:hidden;background:#000;">
          <iframe
            src="{selectedDiscover.trailer_embed_url}&autoplay=1"
            title="{selectedDiscover.title} Trailer"
            style="width:100%;height:100%;border:0;"
            allow="autoplay; encrypted-media; fullscreen"
            allowfullscreen
          ></iframe>
        </div>
      {/if}

      {#if selectedDiscover.overview}
        <p style="margin:0;color:#cbd5e1;font-size:1.02rem;line-height:1.5;">{selectedDiscover.overview}</p>
      {/if}

      {#if discoverActionMsg}
        <div style="color:#38bdf8;font-size:0.96rem;">{discoverActionMsg}</div>
      {/if}

      <div style="display:flex;flex-wrap:wrap;gap:0.65rem;">
        {#if selectedDiscover.library_item_id}
          <button
            type="button"
            class="tv-btn tv-btn-primary"
            data-tv-focusable
            onclick={() => {
              const id = selectedDiscover?.library_item_id || null;
              selectedDiscover = null;
              playingItemId = id;
            }}
          >
            ▶ Watch Now
          </button>
        {:else if discoverRelease === 'current'}
          <button type="button" class="tv-btn tv-btn-primary" data-tv-focusable onclick={() => void downloadDiscoverTitle()}>
            ⬇ Download Now
          </button>
        {/if}

        {#if selectedDiscover.trailer_embed_url}
          <button type="button" class="tv-btn" data-tv-focusable onclick={() => (trailerPlaying = !trailerPlaying)}>
            {trailerPlaying ? 'Hide Trailer' : '▶ Play Trailer'}
          </button>
        {/if}

        {#if !selectedDiscover.in_watchlist}
          <button type="button" class="tv-btn" data-tv-focusable onclick={() => void watchlistDiscoverTitle()}>
            + Auto-Download Watchlist
          </button>
        {/if}
      </div>
    </div>
  </div>
{/if}

{#if playingItemId}
  <CinemaPlayer
    itemId={playingItemId}
    {tvToken}
    onClose={() => {
      playingItemId = null;
      void loadHomeAndLibrary();
    }}
    onPlayNext={(nextId) => (playingItemId = nextId)}
  />
{/if}

<style>
  .tv-shell {
    min-height: 100dvh;
    background: radial-gradient(circle at top right, #1e1b4b 0%, #090d16 55%, #04060b 100%);
    color: #f8fafc;
    display: flex;
    flex-direction: column;
    font-family: system-ui, -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif;
  }

  .tv-center-panel {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 1.25rem;
    padding: 2.5rem;
  }

  .tv-pair-code {
    font-size: clamp(2.8rem, 7vw, 4.8rem);
    font-weight: 800;
    letter-spacing: 0.22em;
    padding: 1rem 2.2rem;
    border-radius: 20px;
    background: rgba(124, 58, 237, 0.2);
    border: 2px solid #7c3aed;
    color: #fff;
    box-shadow: 0 0 40px rgba(124, 58, 237, 0.35);
  }

  .tv-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1.5rem;
    padding: 1.2rem 2.2rem;
    border-bottom: 1px solid rgba(148, 163, 184, 0.14);
  }

  .tv-nav {
    display: flex;
    gap: 0.75rem;
  }

  .tv-nav-btn,
  .tv-btn {
    background: rgba(30, 41, 59, 0.75);
    color: #f1f5f9;
    border: 2px solid transparent;
    border-radius: 12px;
    padding: 0.65rem 1.35rem;
    font: inherit;
    font-size: 1.05rem;
    font-weight: 600;
    cursor: pointer;
    transition: transform 120ms ease, border-color 120ms ease, box-shadow 120ms ease;
  }

  .tv-nav-btn.active,
  .tv-btn-primary {
    background: #7c3aed;
    color: #fff;
  }

  .tv-nav-btn:focus-visible,
  .tv-btn:focus-visible,
  .tv-card:focus-visible,
  .tv-episode-row:focus-visible {
    outline: none;
    border-color: #38bdf8;
    box-shadow: 0 0 0 4px rgba(56, 189, 248, 0.45), 0 14px 32px rgba(0, 0, 0, 0.55);
    transform: scale(1.04);
  }

  .tv-main {
    flex: 1;
    padding: 1.5rem 2.2rem 2.5rem;
    display: flex;
    flex-direction: column;
    gap: 1.8rem;
  }

  .tv-section h2 {
    margin: 0 0 0.85rem;
    font-size: 1.35rem;
    letter-spacing: -0.01em;
  }

  .tv-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(195px, 1fr));
    gap: 1.15rem;
  }

  .tv-card {
    background: rgba(15, 23, 42, 0.85);
    border: 2px solid rgba(148, 163, 184, 0.16);
    border-radius: 16px;
    overflow: hidden;
    padding: 0;
    text-align: left;
    color: inherit;
    cursor: pointer;
    transition: transform 140ms ease, border-color 140ms ease, box-shadow 140ms ease;
  }

  .tv-poster {
    position: relative;
    aspect-ratio: 2 / 3;
    background: linear-gradient(135deg, #1e1b4b, #0f172a);
  }

  .tv-poster img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .tv-poster-fallback {
    width: 100%;
    height: 100%;
    display: grid;
    place-items: center;
    padding: 1rem;
    text-align: center;
    font-weight: 700;
    color: #cbd5e1;
  }

  .tv-badge {
    position: absolute;
    top: 0.55rem;
    right: 0.55rem;
    background: rgba(2, 6, 23, 0.86);
    color: #fbbf24;
    font-size: 0.78rem;
    font-weight: 700;
    padding: 0.22rem 0.5rem;
    border-radius: 8px;
  }

  .tv-progress-bar {
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    height: 6px;
    background: rgba(0, 0, 0, 0.7);
  }

  .tv-progress-bar > div {
    height: 100%;
    background: linear-gradient(90deg, #7c3aed, #06b6d4);
  }

  .tv-card-title {
    padding: 0.65rem 0.8rem 0.15rem;
    font-weight: 700;
    font-size: 1rem;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .tv-card-sub {
    padding: 0 0.8rem 0.75rem;
    font-size: 0.84rem;
    color: #94a3b8;
  }

  .tv-empty {
    color: #94a3b8;
    font-size: 1.05rem;
  }

  .tv-toast {
    margin: 1rem 2.2rem 0;
    padding: 0.9rem 1.25rem;
    border-radius: 14px;
    background: rgba(15, 23, 42, 0.95);
    border: 2px solid #22c55e;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 1rem;
  }

  .tv-modal-overlay {
    position: fixed;
    inset: 0;
    z-index: 60;
    background: rgba(2, 6, 23, 0.86);
    display: grid;
    place-items: center;
    padding: 2rem;
  }

  .tv-modal {
    width: min(820px, 94vw);
    background: #0f172a;
    border: 2px solid rgba(124, 58, 237, 0.55);
    border-radius: 20px;
    padding: 1.6rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
    color: #f8fafc;
  }

  .tv-episode-row {
    width: 100%;
    background: rgba(30, 41, 59, 0.75);
    color: #f8fafc;
    border: 2px solid transparent;
    border-radius: 12px;
    padding: 0.85rem 1.1rem;
    display: flex;
    justify-content: space-between;
    align-items: center;
    font: inherit;
    font-size: 1rem;
    cursor: pointer;
    text-align: left;
  }
</style>
