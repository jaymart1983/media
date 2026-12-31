<script lang="ts">
  import { page } from '$app/state';
  import { apiFetch } from '@mwap/ui';
  import { formatBytes, formatDuration, mediaStore, type WatchlistItem } from '$lib/media.svelte';

  type TabId = 'queue' | 'search' | 'calendar' | 'rules' | 'servers';

  interface UsenetJob {
    id: string;
    title: string;
    category: string;
    media_type: string;
    tmdb_id: number;
    season_number?: number;
    episode_number?: number;
    status: string;
    priority: number;
    total_bytes: number;
    downloaded_bytes: number;
    progress_pct: number;
    failed_articles: number;
    total_articles: number;
    speed_bps: number;
    eta_sec: number;
    indexer_name?: string;
    release_title?: string;
    output_path?: string;
    error_message?: string;
    created_at: string;
    completed_at?: string;
  }

  interface UsenetStatusResp {
    engine_mode: string;
    configured_engine: string;
    paused: boolean;
    speed_bps: number;
    speed_limit_kbps: number;
    active_connections: number;
    max_connections: number;
    queue_remaining_bytes: number;
    eta_sec: number;
    active_jobs: number;
    queued_jobs: number;
    servers_count: number;
    nzbget_configured: boolean;
    queue: UsenetJob[];
    history: UsenetJob[];
  }

  interface InteractiveRelease {
    guid: string;
    title: string;
    indexer: string;
    nzb_url: string;
    size_bytes: number;
    age_days: number;
    pub_date?: string;
    resolution: string;
    codec: string;
    audio: string;
    hdr: boolean;
    score: number;
    score_breakdown: string[];
    rejected: boolean;
    rejected_reasons?: string[];
    is_blocklisted: boolean;
  }

  interface QualityProfile {
    id: string;
    name: string;
    is_default: boolean;
    allowed_resolutions: string[];
    preferred_resolutions: string[];
    prefer_hevc: boolean;
    prefer_eac3_51: boolean;
    penalize_he_aac: boolean;
    reject_cam_ts: boolean;
    min_size_mb: number;
    max_size_mb: number;
    must_contain: string[];
    must_not_contain: string[];
    cutoff_score: number;
  }

  interface BlocklistEntry {
    id: string;
    media_type: string;
    tmdb_id: number;
    season: number;
    episode: number;
    release_title: string;
    indexer_name: string;
    reason: string;
    created_at: string;
  }

  interface CalendarEvent {
    id: string;
    media_type: string;
    tmdb_id: number;
    title: string;
    subtitle?: string;
    season_number?: number;
    episode_number?: number;
    release_date: string;
    days_until: number;
    poster_url?: string;
    status: string;
    in_library: boolean;
  }

  interface UsenetServer {
    id: string;
    name: string;
    host: string;
    port: number;
    tls: boolean;
    starttls: boolean;
    username_mask?: string;
    password_mask?: string;
    has_password: boolean;
    connections: number;
    priority: number;
    retention_days: number;
    enabled: boolean;
    source: string;
  }

  interface NewznabIndexer {
    id: string;
    name: string;
    base_url: string;
    api_key_mask?: string;
    categories: string;
    priority: number;
    enabled: boolean;
    source?: string;
  }

  let activeTab = $state<TabId>('queue');
  let notice = $state('');
  let errorMsg = $state('');

  // Queue & History state
  let status = $state<UsenetStatusResp | null>(null);
  let speedHistory = $state<number[]>(Array(24).fill(0));
  let speedLimitMBInput = $state('0');
  let uploadCategory = $state('Movies');
  let uploadPassword = $state('');
  let uploading = $state(false);
  let dragActive = $state(false);
  let fileInputEl = $state<HTMLInputElement | null>(null);

  // Interactive Search state
  let searchQuery = $state('');
  let searchMediaType = $state<'all' | 'movie' | 'tv'>('all');
  let searchTMDBID = $state('');
  let searchSeason = $state('');
  let searchEpisode = $state('');
  let searchProfileID = $state('');
  let searchResults = $state<InteractiveRelease[]>([]);
  let searching = $state(false);
  let searchSortBy = $state<'score' | 'size' | 'age' | 'title'>('score');
  let searchSortAsc = $state(false);
  let grabbingKey = $state<string | null>(null);
  let showRejected = $state(true);

  // Watchlist & Calendar state
  let calendarEvents = $state<CalendarEvent[]>([]);
  let watchlist = $state<WatchlistItem[]>([]);
  let checkingWatchlist = $state(false);

  // Quality Rules & Blocklist state
  let profiles = $state<QualityProfile[]>([]);
  let blocklist = $state<BlocklistEntry[]>([]);
  let editProfile = $state<QualityProfile>({
    id: '',
    name: '',
    is_default: false,
    allowed_resolutions: ['2160p', '1080p', '720p'],
    preferred_resolutions: ['2160p', '1080p'],
    prefer_hevc: true,
    prefer_eac3_51: true,
    penalize_he_aac: true,
    reject_cam_ts: true,
    min_size_mb: 250,
    max_size_mb: 45000,
    must_contain: [],
    must_not_contain: [],
    cutoff_score: 175
  });
  let mustContainText = $state('');
  let mustNotContainText = $state('');
  let savingProfile = $state(false);

  // Usenet Servers & Indexers state
  let servers = $state<UsenetServer[]>([]);
  let indexers = $state<NewznabIndexer[]>([]);
  let serverForm = $state({
    id: '',
    name: '',
    host: '',
    port: 563,
    tls: true,
    starttls: false,
    username: '',
    password: '',
    connections: 20,
    priority: 0,
    retention_days: 0,
    enabled: true
  });
  let testingServerId = $state<string | null>(null);
  let serverTestResult = $state<Record<string, { ok: boolean; banner?: string; latency_ms?: number; tls_version?: string; error?: string }>>({});
  let indexerForm = $state({
    id: '',
    name: '',
    base_url: '',
    api_key: '',
    categories: '2000,5000',
    priority: 50,
    enabled: true
  });
  let indexerTestResults = $state<{ name: string; ok: boolean; message: string }[]>([]);
  let testingIndexers = $state(false);

  let initializedQuery = $state(false);

  function flash(msg: string, isError = false) {
    if (isError) {
      errorMsg = msg;
      notice = '';
    } else {
      notice = msg;
      errorMsg = '';
    }
    setTimeout(() => {
      if (notice === msg) notice = '';
      if (errorMsg === msg) errorMsg = '';
    }, 5000);
  }

  function formatSpeed(bps: number): string {
    if (!bps || bps <= 0) return '0.0 MB/s';
    const mb = bps / (1024 * 1024);
    if (mb >= 1) return `${mb.toFixed(1)} MB/s`;
    return `${(bps / 1024).toFixed(0)} KB/s`;
  }

  function recordSpeedSample(bps: number) {
    speedHistory = [...speedHistory.slice(-23), Math.max(0, bps || 0)];
  }

  const sparklinePoints = $derived.by(() => {
    const maxVal = Math.max(1024 * 1024, ...speedHistory);
    const w = 160;
    const h = 34;
    return speedHistory
      .map((v, i) => {
        const x = (i / Math.max(1, speedHistory.length - 1)) * w;
        const y = h - Math.min(1, v / maxVal) * (h - 4) - 2;
        return `${x.toFixed(1)},${y.toFixed(1)}`;
      })
      .join(' ');
  });

  const sortedReleases = $derived.by(() => {
    const base = showRejected ? searchResults : searchResults.filter((r) => !r.rejected && !r.is_blocklisted);
    const arr = [...base];
    const dir = searchSortAsc ? 1 : -1;
    arr.sort((a, b) => {
      switch (searchSortBy) {
        case 'size':
          return (a.size_bytes - b.size_bytes) * dir;
        case 'age':
          return (a.age_days - b.age_days) * dir;
        case 'title':
          return a.title.localeCompare(b.title) * dir;
        default:
          return (a.score - b.score) * dir;
      }
    });
    return arr;
  });

  async function loadStatus() {
    try {
      const res = await apiFetch<UsenetStatusResp>('/api/usenet/status');
      status = res;
      recordSpeedSample(res.speed_bps || 0);
      if (document.activeElement?.id !== 'speed-limit-input') {
        speedLimitMBInput = res.speed_limit_kbps > 0 ? (res.speed_limit_kbps / 1024).toFixed(1) : '0';
      }
    } catch {
      // ignore
    }
  }

  async function loadCalendarAndWatchlist() {
    try {
      const [cal, wl] = await Promise.all([
        apiFetch<{ events: CalendarEvent[] }>('/api/downloads/calendar'),
        apiFetch<{ items: WatchlistItem[] }>('/api/watchlist')
      ]);
      calendarEvents = cal.events || [];
      watchlist = wl.items || [];
    } catch {
      // ignore
    }
  }

  async function loadRulesAndBlocklist() {
    try {
      const [pRes, bRes] = await Promise.all([
        apiFetch<{ profiles: QualityProfile[] }>('/api/downloads/profiles'),
        apiFetch<{ items: BlocklistEntry[] }>('/api/downloads/blocklist')
      ]);
      profiles = pRes.profiles || [];
      blocklist = bRes.items || [];
      if (!editProfile.id && profiles.length > 0) {
        selectProfile(profiles[0]);
      }
    } catch {
      // ignore
    }
  }

  async function loadServersAndIndexers() {
    try {
      const [sRes, iRes] = await Promise.all([
        apiFetch<{ servers: UsenetServer[] }>('/api/usenet/servers'),
        apiFetch<{ indexers: NewznabIndexer[] }>('/api/settings/newznab')
      ]);
      servers = sRes.servers || [];
      indexers = iRes.indexers || [];
    } catch {
      // ignore
    }
  }

  function selectProfile(p: QualityProfile) {
    editProfile = {
      ...p,
      allowed_resolutions: [...(p.allowed_resolutions || [])],
      preferred_resolutions: [...(p.preferred_resolutions || [])],
      must_contain: [...(p.must_contain || [])],
      must_not_contain: [...(p.must_not_contain || [])]
    };
    mustContainText = (p.must_contain || []).join(', ');
    mustNotContainText = (p.must_not_contain || []).join(', ');
  }

  function startNewProfile() {
    editProfile = {
      id: '',
      name: '',
      is_default: false,
      allowed_resolutions: ['2160p', '1080p', '720p'],
      preferred_resolutions: ['2160p', '1080p'],
      prefer_hevc: true,
      prefer_eac3_51: true,
      penalize_he_aac: true,
      reject_cam_ts: true,
      min_size_mb: 250,
      max_size_mb: 45000,
      must_contain: [],
      must_not_contain: ['cam', 'hdcam', 'telesync', 'korsub'],
      cutoff_score: 175
    };
    mustContainText = '';
    mustNotContainText = 'cam, hdcam, telesync, korsub';
  }

  async function saveProfile(e: Event) {
    e.preventDefault();
    if (!editProfile.name.trim()) return flash('Profile name is required', true);
    savingProfile = true;
    try {
      const payload: QualityProfile = {
        ...editProfile,
        must_contain: mustContainText.split(',').map((s) => s.trim()).filter(Boolean),
        must_not_contain: mustNotContainText.split(',').map((s) => s.trim()).filter(Boolean)
      };
      const url = payload.id ? `/api/downloads/profiles/${payload.id}` : '/api/downloads/profiles';
      const method = payload.id ? 'PUT' : 'POST';
      const res = await apiFetch<{ profile: QualityProfile }>(url, { method, body: JSON.stringify(payload) });
      flash(`Saved quality profile "${res.profile.name}"`);
      await loadRulesAndBlocklist();
      selectProfile(res.profile);
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Save profile failed', true);
    } finally {
      savingProfile = false;
    }
  }

  async function deleteProfile(id: string) {
    try {
      await apiFetch(`/api/downloads/profiles/${id}`, { method: 'DELETE' });
      flash('Quality profile removed');
      editProfile.id = '';
      await loadRulesAndBlocklist();
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Delete failed', true);
    }
  }

  async function removeBlocklist(id: string) {
    try {
      await apiFetch(`/api/downloads/blocklist/${id}`, { method: 'DELETE' });
      blocklist = blocklist.filter((b) => b.id !== id);
      flash('Release removed from blocklist');
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Un-blocklist failed', true);
    }
  }

  async function toggleGlobalPause() {
    if (!status) return;
    try {
      await apiFetch(status.paused ? '/api/usenet/resume' : '/api/usenet/pause', { method: 'POST' });
      await loadStatus();
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Action failed', true);
    }
  }

  async function applySpeedLimit(e: Event) {
    e.preventDefault();
    const mb = Number(speedLimitMBInput);
    const kbps = Number.isFinite(mb) && mb > 0 ? Math.round(mb * 1024) : 0;
    try {
      await apiFetch('/api/usenet/speed-limit', {
        method: 'PUT',
        body: JSON.stringify({ speed_limit_kbps: kbps })
      });
      flash(kbps > 0 ? `Speed limit set to ${(kbps / 1024).toFixed(1)} MB/s` : 'Speed limit set to Unlimited');
      await loadStatus();
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Failed to update speed limit', true);
    }
  }

  async function uploadNZBFile(file: File) {
    uploading = true;
    try {
      const fd = new FormData();
      fd.append('file', file);
      fd.append('category', uploadCategory);
      if (uploadPassword.trim()) fd.append('password', uploadPassword.trim());
      const res = await fetch('/api/usenet/upload', {
        method: 'POST',
        body: fd,
        credentials: 'same-origin'
      });
      if (!res.ok) {
        const body = await res.json().catch(() => ({ error: `HTTP ${res.status}` }));
        throw new Error(body.error || `Upload failed (${res.status})`);
      }
      uploadPassword = '';
      flash(`Queued NZB "${file.name}"`);
      await loadStatus();
    } catch (err) {
      flash(err instanceof Error ? err.message : 'NZB upload failed', true);
    } finally {
      uploading = false;
    }
  }

  async function jobAction(id: string, action: string, body?: Record<string, unknown>) {
    try {
      if (action === 'delete') {
        await apiFetch(`/api/usenet/jobs/${id}`, { method: 'DELETE' });
      } else {
        await apiFetch(`/api/usenet/jobs/${id}/${action}`, {
          method: 'POST',
          body: body ? JSON.stringify(body) : undefined
        });
      }
      await loadStatus();
    } catch (err) {
      flash(err instanceof Error ? err.message : `Job ${action} failed`, true);
    }
  }

  async function runInteractiveSearch(e?: Event) {
    e?.preventDefault();
    searching = true;
    try {
      const qs = new URLSearchParams();
      if (searchQuery.trim()) qs.set('q', searchQuery.trim());
      qs.set('media_type', searchMediaType);
      if (searchTMDBID.trim()) qs.set('tmdb_id', searchTMDBID.trim());
      if (searchSeason.trim()) qs.set('season', searchSeason.trim());
      if (searchEpisode.trim()) qs.set('episode', searchEpisode.trim());
      if (searchProfileID) qs.set('profile_id', searchProfileID);
      const res = await apiFetch<{ releases: InteractiveRelease[] }>(`/api/newznab/search?${qs.toString()}`);
      searchResults = res.releases || [];
      if (searchResults.length === 0) {
        flash('No releases matched your query across configured indexers.');
      }
    } catch (err) {
      searchResults = [];
      flash(err instanceof Error ? err.message : 'Newznab search failed', true);
    } finally {
      searching = false;
    }
  }

  async function grabRelease(rel: InteractiveRelease) {
    grabbingKey = rel.guid || rel.title;
    try {
      const mt = searchMediaType === 'tv' ? 'tv' : searchMediaType === 'movie' ? 'movie' : '';
      await apiFetch('/api/newznab/grab', {
        method: 'POST',
        body: JSON.stringify({
          title: searchQuery.trim() || rel.title,
          release_title: rel.title,
          nzb_url: rel.nzb_url,
          indexer_name: rel.indexer,
          media_type: mt,
          tmdb_id: Number(searchTMDBID) || 0,
          season_number: Number(searchSeason) || 0,
          episode_number: Number(searchEpisode) || 0
        })
      });
      flash(`Grabbed "${rel.title}" -> queued for download!`);
      await loadStatus();
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Grab failed', true);
    } finally {
      grabbingKey = null;
    }
  }

  function jumpToSearch(title: string, mediaType: string, tmdbId = 0, season = 0, episode = 0) {
    searchQuery = title;
    searchMediaType = mediaType === 'tv' ? 'tv' : 'movie';
    searchTMDBID = tmdbId > 0 ? String(tmdbId) : '';
    searchSeason = season > 0 ? String(season) : '';
    searchEpisode = episode > 0 ? String(episode) : '';
    activeTab = 'search';
    void runInteractiveSearch();
  }

  async function checkWatchlistNow() {
    checkingWatchlist = true;
    try {
      const res = await apiFetch<{ grabbed: number }>('/api/watchlist/check', { method: 'POST' });
      flash(`Watchlist checked — ${res.grabbed || 0} release(s) grabbed.`);
      await loadCalendarAndWatchlist();
      await loadStatus();
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Watchlist check failed', true);
    } finally {
      checkingWatchlist = false;
    }
  }

  async function deleteWatchlistItem(id: string) {
    try {
      await apiFetch(`/api/watchlist/${id}`, { method: 'DELETE' });
      watchlist = watchlist.filter((w) => w.id !== id);
      flash('Removed from watchlist');
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Remove failed', true);
    }
  }

  async function setEngineMode(mode: string) {
    try {
      await apiFetch('/api/usenet/engine', {
        method: 'PUT',
        body: JSON.stringify({ engine_mode: mode })
      });
      flash(`Download engine updated to ${mode || 'Auto'}`);
      await loadStatus();
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Failed to switch engine mode', true);
    }
  }

  async function saveUsenetServer(e: Event) {
    e.preventDefault();
    try {
      const url = serverForm.id && !serverForm.id.startsWith('env-') ? `/api/usenet/servers/${serverForm.id}` : '/api/usenet/servers';
      const method = serverForm.id && !serverForm.id.startsWith('env-') ? 'PUT' : 'POST';
      const res = await apiFetch<{ servers: UsenetServer[] }>(url, {
        method,
        body: JSON.stringify(serverForm)
      });
      servers = res.servers || [];
      serverForm = {
        id: '',
        name: '',
        host: '',
        port: 563,
        tls: true,
        starttls: false,
        username: '',
        password: '',
        connections: 20,
        priority: servers.length,
        retention_days: 0,
        enabled: true
      };
      flash('Usenet NNTP server saved & pool reloaded');
      await loadStatus();
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Save server failed', true);
    }
  }

  function editServer(s: UsenetServer) {
    serverForm = {
      id: s.source === 'db' ? s.id : '',
      name: s.name,
      host: s.host,
      port: s.port,
      tls: s.tls,
      starttls: s.starttls,
      username: '',
      password: '',
      connections: s.connections,
      priority: s.priority,
      retention_days: s.retention_days,
      enabled: s.enabled
    };
  }

  async function deleteServer(id: string) {
    try {
      const res = await apiFetch<{ servers: UsenetServer[] }>(`/api/usenet/servers/${id}`, { method: 'DELETE' });
      servers = res.servers || [];
      flash('Usenet server deleted');
      await loadStatus();
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Delete server failed', true);
    }
  }

  async function testServer(srv?: UsenetServer) {
    const key = srv ? srv.id : 'form';
    testingServerId = key;
    try {
      const body = srv
        ? { id: srv.id, name: srv.name, host: srv.host, port: srv.port, tls: srv.tls, starttls: srv.starttls }
        : serverForm;
      const res = await apiFetch<{ ok: boolean; banner?: string; latency_ms?: number; tls_version?: string; error?: string }>(
        '/api/usenet/servers/test',
        { method: 'POST', body: JSON.stringify(body) }
      );
      serverTestResult = { ...serverTestResult, [key]: res };
    } catch (err) {
      serverTestResult = {
        ...serverTestResult,
        [key]: { ok: false, error: err instanceof Error ? err.message : 'Test failed' }
      };
    } finally {
      testingServerId = null;
    }
  }

  async function saveIndexer(e: Event) {
    e.preventDefault();
    try {
      const res = await apiFetch<{ indexers: NewznabIndexer[] }>('/api/settings/newznab', {
        method: 'POST',
        body: JSON.stringify(indexerForm)
      });
      indexers = res.indexers || [];
      indexerForm = { id: '', name: '', base_url: '', api_key: '', categories: '2000,5000', priority: 50, enabled: true };
      flash('Newznab indexer saved');
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Save indexer failed', true);
    }
  }

  async function deleteIndexer(id: string) {
    try {
      const res = await apiFetch<{ indexers: NewznabIndexer[] }>(`/api/settings/newznab/${id}`, { method: 'DELETE' });
      indexers = res.indexers || [];
      flash('Indexer removed');
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Delete indexer failed', true);
    }
  }

  async function testAllIndexers() {
    testingIndexers = true;
    try {
      const res = await apiFetch<{ results: { name: string; ok: boolean; message: string }[] }>(
        '/api/settings/newznab/test',
        { method: 'POST' }
      );
      indexerTestResults = res.results || [];
    } catch (err) {
      flash(err instanceof Error ? err.message : 'Indexer caps test failed', true);
    } finally {
      testingIndexers = false;
    }
  }

  function toggleRes(list: 'allowed_resolutions' | 'preferred_resolutions', resVal: string) {
    const cur = editProfile[list];
    if (cur.includes(resVal)) {
      editProfile[list] = cur.filter((r) => r !== resVal);
    } else {
      editProfile[list] = [...cur, resVal];
    }
  }

  function stageStepIndex(st: string): number {
    switch (st) {
      case 'downloading':
        return 0;
      case 'verifying':
        return 1;
      case 'unpacking':
        return 2;
      case 'postprocessing':
        return 3;
      case 'completed':
        return 4;
      default:
        return -1;
    }
  }

  function countdownLabel(days: number): string {
    if (days === 0) return 'Today';
    if (days === 1) return 'Tomorrow';
    if (days > 1) return `In ${days}d`;
    if (days === -1) return 'Yesterday';
    return `${Math.abs(days)}d ago`;
  }

  function toggleSort(col: 'score' | 'size' | 'age' | 'title') {
    if (searchSortBy === col) {
      searchSortAsc = !searchSortAsc;
    } else {
      searchSortBy = col;
      searchSortAsc = col === 'title' || col === 'age';
    }
  }

  $effect(() => {
    void loadStatus();
    void loadCalendarAndWatchlist();
    void loadRulesAndBlocklist();
    void loadServersAndIndexers();

    if (!initializedQuery) {
      initializedQuery = true;
      const tabParam = page.url.searchParams.get('tab') as TabId | null;
      if (tabParam && ['queue', 'search', 'calendar', 'rules', 'servers'].includes(tabParam)) {
        activeTab = tabParam;
      }
      const qParam = page.url.searchParams.get('q');
      const mtParam = page.url.searchParams.get('media_type');
      const tmdbParam = page.url.searchParams.get('tmdb_id');
      const sParam = page.url.searchParams.get('season');
      const eParam = page.url.searchParams.get('episode');
      if (qParam || tmdbParam) {
        searchQuery = qParam || '';
        if (mtParam === 'tv' || mtParam === 'movie') searchMediaType = mtParam;
        searchTMDBID = tmdbParam || '';
        searchSeason = sParam || '';
        searchEpisode = eParam || '';
        if (activeTab === 'search') {
          void runInteractiveSearch();
        }
      }
    }

    const unsub = mediaStore.subscribe((type, data) => {
      if (type === 'usenet_queue_update' && data && typeof data === 'object') {
        const d = data as {
          stats?: {
            paused: boolean;
            speed_bps: number;
            speed_limit_kbps: number;
            active_connections: number;
            max_connections: number;
            queue_remaining_bytes: number;
            eta_sec: number;
            active_jobs: number;
            queued_jobs: number;
            servers_count: number;
          };
          queue?: UsenetJob[];
          history?: UsenetJob[];
        };
        if (status && d.stats) {
          status = {
            ...status,
            ...d.stats,
            queue: d.queue ?? status.queue,
            history: d.history ?? status.history
          };
          recordSpeedSample(d.stats.speed_bps || 0);
        } else {
          void loadStatus();
        }
      }
    });

    const timer = setInterval(() => {
      if (activeTab === 'queue') void loadStatus();
    }, 4000);

    return () => {
      unsub();
      clearInterval(timer);
    };
  });
</script>

<svelte:head>
  <title>Downloads — Media</title>
</svelte:head>

<section class="media-page dl-page">
  <header class="media-header">
    <div>
      <h1>Downloads & Usenet Engine</h1>
      <p class="media-subtitle">
        Native Go NNTP downloader, interactive Newznab search, release scoring rules &amp; upcoming calendar.
      </p>
    </div>

    <div class="seg-group" role="tablist" aria-label="Downloads Sections">
      <button type="button" class:active={activeTab === 'queue'} onclick={() => (activeTab = 'queue')}>
        Queue &amp; History ({status?.queue?.length ?? 0})
      </button>
      <button type="button" class:active={activeTab === 'search'} onclick={() => (activeTab = 'search')}>
        Interactive Search
      </button>
      <button type="button" class:active={activeTab === 'calendar'} onclick={() => (activeTab = 'calendar')}>
        Watchlist &amp; Calendar
      </button>
      <button type="button" class:active={activeTab === 'rules'} onclick={() => (activeTab = 'rules')}>
        Quality Rules &amp; Blocklist
      </button>
      <button type="button" class:active={activeTab === 'servers'} onclick={() => (activeTab = 'servers')}>
        Servers &amp; Indexers
      </button>
    </div>
  </header>

  {#if notice}
    <div class="dl-banner ok">{notice}</div>
  {/if}
  {#if errorMsg}
    <div class="dl-banner err">{errorMsg}</div>
  {/if}

  <!-- TAB 1: QUEUE & HISTORY -->
  {#if activeTab === 'queue'}
    <div class="dl-telemetry-grid">
      <div class="mwap-card dl-stat-card">
        <div class="dl-stat-head">
          <span class="dl-stat-label">Live Speed</span>
          <span class="dl-pill {status?.engine_mode === 'native_usenet' ? 'ok' : 'info'}">
            {status?.engine_mode === 'native_usenet' ? 'Native Go NNTP' : status?.engine_mode || 'Auto'}
          </span>
        </div>
        <div class="dl-speed-row">
          <strong class="dl-stat-big">{formatSpeed(status?.speed_bps ?? 0)}</strong>
          <svg class="dl-sparkline" viewBox="0 0 160 34" preserveAspectRatio="none" aria-hidden="true">
            <polyline fill="none" stroke="var(--accent)" stroke-width="2" points={sparklinePoints} />
          </svg>
        </div>
        <div class="dl-stat-sub">
          Remaining: {formatBytes(status?.queue_remaining_bytes ?? 0)} · ETA {formatDuration(status?.eta_sec ?? 0)}
        </div>
      </div>

      <div class="mwap-card dl-stat-card">
        <div class="dl-stat-head">
          <span class="dl-stat-label">NNTP Connections</span>
          <span class="dl-stat-sub">{status?.servers_count ?? 0} server(s)</span>
        </div>
        <strong class="dl-stat-big">
          {status?.active_connections ?? 0} <span class="dl-muted">/ {status?.max_connections ?? 0}</span>
        </strong>
        <div class="dl-meter">
          <div
            class="dl-meter-fill"
            style="width:{status && status.max_connections > 0 ? Math.min(100, (status.active_connections / status.max_connections) * 100) : 0}%"
          ></div>
        </div>
        <div class="dl-stat-sub">
          {status?.active_jobs ?? 0} active · {status?.queued_jobs ?? 0} queued
        </div>
      </div>

      <div class="mwap-card dl-stat-card">
        <div class="dl-stat-head">
          <span class="dl-stat-label">Queue Controls &amp; Speed Limit</span>
          <span class="dl-pill {status?.paused ? 'warn' : 'ok'}">{status?.paused ? 'Paused' : 'Running'}</span>
        </div>
        <div class="dl-controls-row">
          <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => void toggleGlobalPause()}>
            {status?.paused ? '▶ Resume All' : '⏸ Pause All'}
          </button>
          <form class="dl-limit-form" onsubmit={applySpeedLimit}>
            <input
              id="speed-limit-input"
              class="mwap-input"
              type="number"
              min="0"
              step="0.5"
              bind:value={speedLimitMBInput}
              style="width:86px;"
              title="0 = Unlimited"
            />
            <span class="dl-muted" style="font-size:0.8rem;">MB/s</span>
            <button type="submit" class="mwap-btn">Set Cap</button>
          </form>
        </div>
        <div class="dl-stat-sub">
          Current cap: {status && status.speed_limit_kbps > 0 ? `${(status.speed_limit_kbps / 1024).toFixed(1)} MB/s` : 'Unlimited'}
        </div>
      </div>
    </div>

    <!-- Drag-and-drop NZB upload -->
    <div
      class="mwap-card dl-dropzone"
      class:drag-over={dragActive}
      role="region"
      aria-label="Manual NZB Upload"
      ondragover={(e) => {
        e.preventDefault();
        dragActive = true;
      }}
      ondragleave={() => (dragActive = false)}
      ondrop={(e) => {
        e.preventDefault();
        dragActive = false;
        const f = e.dataTransfer?.files?.[0];
        if (f) void uploadNZBFile(f);
      }}
    >
      <div>
        <strong>Drop a <code>.nzb</code> file here</strong> or pick one to queue directly into the native Usenet engine.
      </div>
      <div class="dl-controls-row">
        <select class="mwap-input" bind:value={uploadCategory} style="width:120px;">
          <option value="Movies">Movies</option>
          <option value="TV">TV</option>
          <option value="Other">Other</option>
        </select>
        <input
          class="mwap-input"
          placeholder="Archive password (optional)"
          bind:value={uploadPassword}
          style="width:190px;"
        />
        <input
          bind:this={fileInputEl}
          type="file"
          accept=".nzb,application/x-nzb,application/xml,text/xml"
          style="display:none;"
          onchange={(e) => {
            const f = (e.currentTarget as HTMLInputElement).files?.[0];
            if (f) void uploadNZBFile(f);
            (e.currentTarget as HTMLInputElement).value = '';
          }}
        />
        <button type="button" class="mwap-btn mwap-btn-primary" disabled={uploading} onclick={() => fileInputEl?.click()}>
          {uploading ? 'Uploading…' : 'Upload .nzb'}
        </button>
      </div>
    </div>

    <!-- Active Queue -->
    <div class="mwap-card dl-section">
      <div class="dl-section-head">
        <h2>Active Queue ({status?.queue?.length ?? 0})</h2>
        <button type="button" class="mwap-btn" onclick={() => void loadStatus()}>Refresh</button>
      </div>

      {#if !status || status.queue.length === 0}
        <p class="dl-empty">Queue is empty. Grab a release from Interactive Search, Discover, or drop an .nzb above.</p>
      {:else}
        <div class="dl-job-list">
          {#each status.queue as job (job.id)}
            {@const step = stageStepIndex(job.status)}
            <div class="dl-job-row">
              <div class="dl-job-top">
                <div class="dl-job-title-wrap">
                  <strong>{job.title}</strong>
                  <span class="dl-pill">{job.category}</span>
                  {#if job.indexer_name}<span class="dl-pill muted">{job.indexer_name}</span>{/if}
                  <span class="dl-pill {job.status === 'paused' ? 'warn' : 'info'}">{job.status}</span>
                </div>
                <div class="dl-job-actions">
                  {#if job.status === 'paused'}
                    <button type="button" class="mwap-btn dl-sm" onclick={() => void jobAction(job.id, 'resume')}>Resume</button>
                  {:else}
                    <button type="button" class="mwap-btn dl-sm" onclick={() => void jobAction(job.id, 'pause')}>Pause</button>
                  {/if}
                  <button type="button" class="mwap-btn dl-sm" title="Move to Top" onclick={() => void jobAction(job.id, 'priority', { action: 'top' })}>⤒</button>
                  <button type="button" class="mwap-btn dl-sm" title="Priority Up" onclick={() => void jobAction(job.id, 'priority', { action: 'up' })}>↑</button>
                  <button type="button" class="mwap-btn dl-sm" title="Priority Down" onclick={() => void jobAction(job.id, 'priority', { action: 'down' })}>↓</button>
                  <button type="button" class="mwap-btn dl-sm" onclick={() => void jobAction(job.id, 'cancel')}>Cancel</button>
                  <button type="button" class="mwap-btn dl-sm danger" onclick={() => void jobAction(job.id, 'delete')}>✕</button>
                </div>
              </div>

              <div class="dl-stage-pills">
                {#each ['Downloading', 'PAR2 Verify', 'Unpacking', 'QSV 5.1 Fix', 'Importing'] as label, idx}
                  <span class="dl-stage-pill" class:done={step > idx} class:active={step === idx}>{label}</span>
                {/each}
              </div>

              <div class="dl-progress-track">
                <div class="dl-progress-fill" style="width:{Math.min(100, job.progress_pct || 0)}%"></div>
              </div>

              <div class="dl-job-meta">
                <span>{(job.progress_pct || 0).toFixed(1)}% · {formatBytes(job.downloaded_bytes)} / {formatBytes(job.total_bytes)}</span>
                <span>{formatSpeed(job.speed_bps)} · ETA {formatDuration(job.eta_sec)}</span>
                <span>Articles: {job.total_articles} {#if job.failed_articles > 0}(<span style="color:#ef4444;">{job.failed_articles} missed</span>){/if}</span>
              </div>
            </div>
          {/each}
        </div>
      {/if}
    </div>

    <!-- Completed & Failed History -->
    <div class="mwap-card dl-section">
      <div class="dl-section-head">
        <h2>History ({status?.history?.length ?? 0})</h2>
      </div>

      {#if !status || status.history.length === 0}
        <p class="dl-empty">No completed or failed downloads yet.</p>
      {:else}
        <div class="dl-table-wrap">
          <table class="dl-table">
            <thead>
              <tr>
                <th>Title</th>
                <th>Category</th>
                <th>Status</th>
                <th>Size</th>
                <th>Detail</th>
                <th style="text-align:right;">Actions</th>
              </tr>
            </thead>
            <tbody>
              {#each status.history as job (job.id)}
                <tr>
                  <td>
                    <div class="dl-cell-title">{job.title}</div>
                    {#if job.release_title && job.release_title !== job.title}
                      <div class="dl-muted dl-tiny">{job.release_title}</div>
                    {/if}
                  </td>
                  <td><span class="dl-pill">{job.category}</span></td>
                  <td>
                    <span class="dl-pill {job.status === 'completed' ? 'ok' : job.status === 'failed' ? 'err' : 'muted'}">
                      {job.status}
                    </span>
                  </td>
                  <td>{formatBytes(job.total_bytes || job.downloaded_bytes)}</td>
                  <td class="dl-tiny dl-muted" style="max-width:260px;">
                    {job.error_message || job.output_path || '—'}
                  </td>
                  <td style="text-align:right;white-space:nowrap;">
                    <button type="button" class="mwap-btn dl-sm" onclick={() => void jobAction(job.id, 'retry')}>Retry</button>
                    {#if job.status === 'failed'}
                      <button
                        type="button"
                        class="mwap-btn dl-sm"
                        onclick={() => void jobAction(job.id, 'blacklist-retry')}
                      >
                        Blacklist &amp; Grab Next
                      </button>
                    {/if}
                    <button type="button" class="mwap-btn dl-sm danger" onclick={() => void jobAction(job.id, 'delete')}>Delete</button>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </div>

  <!-- TAB 2: INTERACTIVE NZB SEARCH -->
  {:else if activeTab === 'search'}
    <div class="mwap-card dl-section">
      <form class="dl-search-bar" onsubmit={runInteractiveSearch}>
        <input class="mwap-input" placeholder="Search releases across configured Newznab indexers…" bind:value={searchQuery} style="flex:1;min-width:220px;" />
        <select class="mwap-input" bind:value={searchMediaType} style="width:110px;">
          <option value="all">All</option>
          <option value="movie">Movies</option>
          <option value="tv">TV</option>
        </select>
        {#if searchMediaType === 'tv'}
          <input class="mwap-input" type="number" min="1" placeholder="Season" bind:value={searchSeason} style="width:90px;" />
          <input class="mwap-input" type="number" min="1" placeholder="Ep" bind:value={searchEpisode} style="width:80px;" />
        {/if}
        <select class="mwap-input" bind:value={searchProfileID} style="width:200px;">
          <option value="">Default Quality Profile</option>
          {#each profiles as p (p.id)}
            <option value={p.id}>{p.name}</option>
          {/each}
        </select>
        <button type="submit" class="mwap-btn mwap-btn-primary" disabled={searching}>
          {searching ? 'Searching…' : 'Search Indexers'}
        </button>
      </form>

      <div class="dl-search-meta">
        <span>{sortedReleases.length} release(s) shown ({searchResults.length} total)</span>
        <label class="dl-checkbox">
          <input type="checkbox" bind:checked={showRejected} />
          Show rejected &amp; blocklisted releases
        </label>
      </div>

      {#if sortedReleases.length === 0}
        <p class="dl-empty">Enter a movie or show title above to search across your configured Newznab indexers.</p>
      {:else}
        <div class="dl-table-wrap">
          <table class="dl-table">
            <thead>
              <tr>
                <th><button type="button" class="dl-sort-btn" onclick={() => toggleSort('title')}>Release</button></th>
                <th>Indexer</th>
                <th>Quality / Audio</th>
                <th><button type="button" class="dl-sort-btn" onclick={() => toggleSort('size')}>Size</button></th>
                <th><button type="button" class="dl-sort-btn" onclick={() => toggleSort('age')}>Age</button></th>
                <th><button type="button" class="dl-sort-btn" onclick={() => toggleSort('score')}>Score</button></th>
                <th style="text-align:right;">Action</th>
              </tr>
            </thead>
            <tbody>
              {#each sortedReleases as rel (rel.guid + rel.title + rel.indexer)}
                <tr class:dl-row-dim={rel.rejected || rel.is_blocklisted}>
                  <td>
                    <div class="dl-cell-title">{rel.title}</div>
                    {#if rel.rejected_reasons && rel.rejected_reasons.length > 0}
                      <div class="dl-flag-row">
                        {#if rel.is_blocklisted}<span class="dl-pill err">Blocklisted</span>{/if}
                        {#each rel.rejected_reasons as rr}
                          <span class="dl-pill warn">{rr}</span>
                        {/each}
                      </div>
                    {/if}
                  </td>
                  <td><span class="dl-pill muted">{rel.indexer}</span></td>
                  <td>
                    <div class="dl-flag-row">
                      <span class="dl-pill {rel.resolution === '2160p' ? 'ok' : 'info'}">{rel.resolution || '—'}</span>
                      {#if rel.codec}<span class="dl-pill">{rel.codec.toUpperCase()}</span>{/if}
                      {#if rel.hdr}<span class="dl-pill ok">HDR/DV</span>{/if}
                      {#if rel.audio}
                        <span class="dl-pill {rel.audio === 'he-aac' ? 'warn' : 'ok'}">{rel.audio.toUpperCase()}</span>
                      {/if}
                    </div>
                  </td>
                  <td style="white-space:nowrap;">{formatBytes(rel.size_bytes)}</td>
                  <td style="white-space:nowrap;">{rel.age_days}d</td>
                  <td>
                    <span
                      class="dl-pill {rel.score >= 170 ? 'ok' : rel.score >= 100 ? 'info' : 'err'}"
                      title={(rel.score_breakdown || []).join(' | ')}
                    >
                      {rel.score}
                    </span>
                    {#if rel.score_breakdown && rel.score_breakdown.length > 0}
                      <div class="dl-tiny dl-muted" style="margin-top:2px;">{rel.score_breakdown.slice(0, 3).join(' · ')}</div>
                    {/if}
                  </td>
                  <td style="text-align:right;">
                    <button
                      type="button"
                      class="mwap-btn mwap-btn-primary dl-sm"
                      disabled={grabbingKey === (rel.guid || rel.title)}
                      onclick={() => void grabRelease(rel)}
                    >
                      {grabbingKey === (rel.guid || rel.title) ? 'Grabbing…' : '⬇ Grab'}
                    </button>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </div>

  <!-- TAB 3: WATCHLIST & CALENDAR -->
  {:else if activeTab === 'calendar'}
    <div class="dl-two-col">
      <div class="mwap-card dl-section">
        <div class="dl-section-head">
          <h2>Upcoming 60-Day Release Calendar ({calendarEvents.length})</h2>
          <button type="button" class="mwap-btn" onclick={() => void loadCalendarAndWatchlist()}>Refresh</button>
        </div>

        {#if calendarEvents.length === 0}
          <p class="dl-empty">No upcoming watchlisted movies or monitored TV episodes in the next 60 days.</p>
        {:else}
          <div class="dl-cal-list">
            {#each calendarEvents as ev (ev.id)}
              <div class="dl-cal-item">
                <div class="dl-cal-date">
                  <strong>{ev.release_date}</strong>
                  <span class="dl-pill {ev.days_until === 0 ? 'ok' : ev.days_until < 0 ? 'warn' : 'info'}">
                    {countdownLabel(ev.days_until)}
                  </span>
                </div>
                <div style="flex:1;min-width:0;">
                  <div class="dl-cell-title">
                    {ev.title}
                    <span class="dl-pill muted" style="margin-left:0.35rem;">{ev.media_type === 'tv' ? 'TV' : 'Movie'}</span>
                  </div>
                  {#if ev.subtitle}<div class="dl-tiny dl-muted">{ev.subtitle}</div>{/if}
                </div>
                <div class="dl-job-actions">
                  <span class="dl-pill {ev.in_library ? 'ok' : ev.status === 'aired' ? 'warn' : 'muted'}">{ev.status}</span>
                  {#if !ev.in_library}
                    <button
                      type="button"
                      class="mwap-btn dl-sm"
                      onclick={() => jumpToSearch(ev.title, ev.media_type, ev.tmdb_id, ev.season_number || 0, ev.episode_number || 0)}
                    >
                      Search
                    </button>
                  {/if}
                </div>
              </div>
            {/each}
          </div>
        {/if}
      </div>

      <div class="mwap-card dl-section">
        <div class="dl-section-head">
          <h2>Watchlist Auto-Grab ({watchlist.length})</h2>
          <button type="button" class="mwap-btn mwap-btn-primary" disabled={checkingWatchlist} onclick={() => void checkWatchlistNow()}>
            {checkingWatchlist ? 'Checking…' : 'Check All Now'}
          </button>
        </div>

        {#if watchlist.length === 0}
          <p class="dl-empty">No Future or ongoing titles in your Watchlist yet. Add titles from Discover.</p>
        {:else}
          <div class="dl-cal-list">
            {#each watchlist as w (w.id)}
              <div class="dl-cal-item">
                <div style="flex:1;min-width:0;">
                  <div class="dl-cell-title">{w.title} {#if w.year}<span class="dl-muted">({w.year})</span>{/if}</div>
                  <div class="dl-tiny dl-muted">
                    {w.media_type.toUpperCase()} · Release: {w.release_date || 'TBA'} {#if w.last_note}· {w.last_note}{/if}
                  </div>
                </div>
                <div class="dl-job-actions">
                  <span class="dl-pill {w.status === 'ready' ? 'ok' : w.status === 'failed' ? 'err' : 'info'}">{w.status}</span>
                  <button type="button" class="mwap-btn dl-sm" onclick={() => jumpToSearch(w.title, w.media_type, w.tmdb_id)}>Search</button>
                  <button type="button" class="mwap-btn dl-sm danger" onclick={() => void deleteWatchlistItem(w.id)}>✕</button>
                </div>
              </div>
            {/each}
          </div>
        {/if}
      </div>
    </div>

  <!-- TAB 4: QUALITY RULES & BLOCKLIST -->
  {:else if activeTab === 'rules'}
    <div class="dl-two-col">
      <div class="mwap-card dl-section">
        <div class="dl-section-head">
          <h2>Quality &amp; Audio Scoring Profiles</h2>
          <button type="button" class="mwap-btn" onclick={startNewProfile}>+ New Profile</button>
        </div>

        <div class="chip-row" style="margin-bottom:0.85rem;">
          {#each profiles as p (p.id)}
            <button
              type="button"
              class="mwap-btn dl-sm {editProfile.id === p.id ? 'mwap-btn-primary' : ''}"
              onclick={() => selectProfile(p)}
            >
              {p.name} {#if p.is_default}★{/if}
            </button>
          {/each}
        </div>

        <form class="dl-form-grid" onsubmit={saveProfile}>
          <label class="dl-field">
            <span>Profile Name</span>
            <input class="mwap-input" bind:value={editProfile.name} placeholder="e.g. 4K/1080p HEVC + 5.1 Surround" required />
          </label>
          <label class="dl-field">
            <span>Cutoff Score</span>
            <input class="mwap-input" type="number" bind:value={editProfile.cutoff_score} />
          </label>

          <div class="dl-field dl-full">
            <span>Allowed Resolutions</span>
            <div class="chip-row">
              {#each ['2160p', '1080p', '720p', 'sd'] as r}
                <label class="dl-checkbox">
                  <input type="checkbox" checked={editProfile.allowed_resolutions.includes(r)} onchange={() => toggleRes('allowed_resolutions', r)} />
                  {r}
                </label>
              {/each}
            </div>
          </div>

          <div class="dl-field dl-full">
            <span>Preferred Resolutions (Bonus Points)</span>
            <div class="chip-row">
              {#each ['2160p', '1080p', '720p'] as r}
                <label class="dl-checkbox">
                  <input type="checkbox" checked={editProfile.preferred_resolutions.includes(r)} onchange={() => toggleRes('preferred_resolutions', r)} />
                  {r}
                </label>
              {/each}
            </div>
          </div>

          <div class="dl-field dl-full">
            <div class="dl-toggle-grid">
              <label class="dl-checkbox"><input type="checkbox" bind:checked={editProfile.prefer_hevc} /> Prefer HEVC / x265 (+35)</label>
              <label class="dl-checkbox"><input type="checkbox" bind:checked={editProfile.prefer_eac3_51} /> Prefer DDP / EAC3 5.1 (+30)</label>
              <label class="dl-checkbox"><input type="checkbox" bind:checked={editProfile.penalize_he_aac} /> Penalize HE-AAC (-45)</label>
              <label class="dl-checkbox"><input type="checkbox" bind:checked={editProfile.reject_cam_ts} /> Reject CAM / TS / KORSUB</label>
              <label class="dl-checkbox"><input type="checkbox" bind:checked={editProfile.is_default} /> Set as Default Profile</label>
            </div>
          </div>

          <label class="dl-field">
            <span>Min Size (MB)</span>
            <input class="mwap-input" type="number" min="0" bind:value={editProfile.min_size_mb} />
          </label>
          <label class="dl-field">
            <span>Max Size (MB, 0=Unlimited)</span>
            <input class="mwap-input" type="number" min="0" bind:value={editProfile.max_size_mb} />
          </label>

          <label class="dl-field dl-full">
            <span>Must Contain Terms (comma-separated)</span>
            <input class="mwap-input" bind:value={mustContainText} placeholder="e.g. multi, proper" />
          </label>
          <label class="dl-field dl-full">
            <span>Must Not Contain / Block Terms (comma-separated)</span>
            <input class="mwap-input" bind:value={mustNotContainText} placeholder="cam, hdcam, telesync, korsub, sample, 3d" />
          </label>

          <div class="dl-full dl-controls-row">
            <button type="submit" class="mwap-btn mwap-btn-primary" disabled={savingProfile}>
              {savingProfile ? 'Saving…' : 'Save Profile'}
            </button>
            {#if editProfile.id && !editProfile.is_default}
              <button type="button" class="mwap-btn danger" onclick={() => void deleteProfile(editProfile.id)}>Delete Profile</button>
            {/if}
          </div>
        </form>
      </div>

      <div class="mwap-card dl-section">
        <div class="dl-section-head">
          <h2>Release Blocklist ({blocklist.length})</h2>
          <button type="button" class="mwap-btn" onclick={() => void loadRulesAndBlocklist()}>Refresh</button>
        </div>

        {#if blocklist.length === 0}
          <p class="dl-empty">Blocklist is clean. Failed releases are automatically added here so retries grab the next best NZB.</p>
        {:else}
          <div class="dl-table-wrap">
            <table class="dl-table">
              <thead>
                <tr>
                  <th>Release</th>
                  <th>Reason</th>
                  <th style="text-align:right;">Action</th>
                </tr>
              </thead>
              <tbody>
                {#each blocklist as b (b.id)}
                  <tr>
                    <td>
                      <div class="dl-cell-title">{b.release_title}</div>
                      <div class="dl-tiny dl-muted">{b.media_type.toUpperCase()} {#if b.indexer_name}· {b.indexer_name}{/if}</div>
                    </td>
                    <td class="dl-tiny dl-muted">{b.reason || 'Blocklisted'}</td>
                    <td style="text-align:right;">
                      <button type="button" class="mwap-btn dl-sm" onclick={() => void removeBlocklist(b.id)}>Un-blocklist</button>
                    </td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </div>
    </div>

  <!-- TAB 5: USENET SERVERS & INDEXERS -->
  {:else if activeTab === 'servers'}
    <!-- Engine Mode Selector -->
    <div class="mwap-card dl-section">
      <div class="dl-section-head">
        <div>
          <h2>Download Engine Mode</h2>
          <p class="dl-tiny dl-muted" style="margin:0.15rem 0 0;">
            Active engine: <strong>{status?.engine_mode || 'auto'}</strong>. Built-in Native Usenet replaces NZBGet with direct multi-connection TLS NNTP + PAR2 + Unpack.
          </p>
        </div>
        <div class="seg-group">
          <button type="button" class:active={!status?.configured_engine} onclick={() => void setEngineMode('')}>Auto</button>
          <button type="button" class:active={status?.configured_engine === 'native_usenet'} onclick={() => void setEngineMode('native_usenet')}>
            Built-in Native Usenet
          </button>
          <button type="button" class:active={status?.configured_engine === 'nzbget'} onclick={() => void setEngineMode('nzbget')}>
            External NZBGet
          </button>
          <button type="button" class:active={status?.configured_engine === 'arr'} onclick={() => void setEngineMode('arr')}>
            *arr Fallback
          </button>
        </div>
      </div>
    </div>

    <div class="dl-two-col">
      <!-- Usenet NNTP Servers -->
      <div class="mwap-card dl-section">
        <div class="dl-section-head">
          <h2>Usenet NNTP Servers ({servers.length})</h2>
        </div>

        {#if servers.length > 0}
          <div class="dl-cal-list" style="margin-bottom:1rem;">
            {#each servers as s (s.id)}
              <div class="dl-cal-item">
                <div style="flex:1;min-width:0;">
                  <div class="dl-cell-title">
                    {s.name}
                    <span class="dl-pill {s.priority === 0 ? 'ok' : 'info'}">Priority {s.priority}{s.priority === 0 ? ' (Primary)' : ' (Fill)'}</span>
                    <span class="dl-pill muted">{s.source}</span>
                  </div>
                  <div class="dl-tiny dl-muted">
                    {s.host}:{s.port} · {s.tls ? 'TLS' : s.starttls ? 'STARTTLS' : 'Plain'} · {s.connections} conns
                    {#if s.username_mask}· User {s.username_mask}{/if}
                  </div>
                  {#if serverTestResult[s.id]}
                    {@const tr = serverTestResult[s.id]}
                    <div class="dl-tiny" style="margin-top:3px;color:{tr.ok ? '#10b981' : '#ef4444'};">
                      {tr.ok ? `✓ ${tr.tls_version || 'TCP'} · ${tr.latency_ms}ms · ${tr.banner}` : `✕ ${tr.error}`}
                    </div>
                  {/if}
                </div>
                <div class="dl-job-actions">
                  <button type="button" class="mwap-btn dl-sm" disabled={testingServerId === s.id} onclick={() => void testServer(s)}>
                    {testingServerId === s.id ? 'Testing…' : 'Test NNTP'}
                  </button>
                  <button type="button" class="mwap-btn dl-sm" onclick={() => editServer(s)}>Edit</button>
                  {#if s.source === 'db'}
                    <button type="button" class="mwap-btn dl-sm danger" onclick={() => void deleteServer(s.id)}>✕</button>
                  {/if}
                </div>
              </div>
            {/each}
          </div>
        {/if}

        <form class="dl-form-grid" onsubmit={saveUsenetServer}>
          <label class="dl-field">
            <span>Server Name</span>
            <input class="mwap-input" bind:value={serverForm.name} placeholder="Primary Usenet" required />
          </label>
          <label class="dl-field">
            <span>Host</span>
            <input class="mwap-input" bind:value={serverForm.host} placeholder="news.provider.example" required />
          </label>
          <label class="dl-field">
            <span>Port</span>
            <input class="mwap-input" type="number" bind:value={serverForm.port} />
          </label>
          <label class="dl-field">
            <span>Priority (0=Primary, 1+=Fill)</span>
            <input class="mwap-input" type="number" min="0" bind:value={serverForm.priority} />
          </label>
          <label class="dl-field">
            <span>Username</span>
            <input class="mwap-input" bind:value={serverForm.username} placeholder="Leave blank to keep existing" />
          </label>
          <label class="dl-field">
            <span>Password</span>
            <input class="mwap-input" type="password" bind:value={serverForm.password} placeholder="Leave blank to keep existing" />
          </label>
          <label class="dl-field">
            <span>Connections ({serverForm.connections})</span>
            <input type="range" min="1" max="50" bind:value={serverForm.connections} />
          </label>
          <label class="dl-field">
            <span>Retention (Days)</span>
            <input class="mwap-input" type="number" min="0" bind:value={serverForm.retention_days} />
          </label>
          <div class="dl-field dl-full">
            <div class="chip-row">
              <label class="dl-checkbox"><input type="checkbox" bind:checked={serverForm.tls} /> SSL / TLS</label>
              <label class="dl-checkbox"><input type="checkbox" bind:checked={serverForm.starttls} /> STARTTLS</label>
              <label class="dl-checkbox"><input type="checkbox" bind:checked={serverForm.enabled} /> Enabled</label>
            </div>
          </div>
          {#if serverTestResult['form']}
            {@const tr = serverTestResult['form']}
            <div class="dl-full dl-tiny" style="color:{tr.ok ? '#10b981' : '#ef4444'};">
              {tr.ok ? `✓ Connected (${tr.tls_version || 'TCP'}, ${tr.latency_ms}ms): ${tr.banner}` : `✕ ${tr.error}`}
            </div>
          {/if}
          <div class="dl-full dl-controls-row">
            <button type="submit" class="mwap-btn mwap-btn-primary">
              {serverForm.id ? 'Update Server' : 'Add NNTP Server'}
            </button>
            <button type="button" class="mwap-btn" disabled={testingServerId === 'form'} onclick={() => void testServer()}>
              {testingServerId === 'form' ? 'Testing…' : 'Test Connection'}
            </button>
          </div>
        </form>
      </div>

      <!-- Newznab Indexers -->
      <div class="mwap-card dl-section">
        <div class="dl-section-head">
          <h2>Newznab Indexers ({indexers.length})</h2>
          <button type="button" class="mwap-btn" disabled={testingIndexers} onclick={() => void testAllIndexers()}>
            {testingIndexers ? 'Testing Caps…' : 'Test All Caps'}
          </button>
        </div>

        {#if indexerTestResults.length > 0}
          <div class="dl-cal-list" style="margin-bottom:0.85rem;">
            {#each indexerTestResults as r}
              <div class="dl-tiny" style="color:{r.ok ? '#10b981' : '#ef4444'};">
                {r.ok ? '✓' : '✕'} <strong>{r.name}</strong>: {r.message}
              </div>
            {/each}
          </div>
        {/if}

        {#if indexers.length > 0}
          <div class="dl-cal-list" style="margin-bottom:1rem;">
            {#each indexers as ix (ix.id)}
              <div class="dl-cal-item">
                <div style="flex:1;min-width:0;">
                  <div class="dl-cell-title">
                    {ix.name}
                    <span class="dl-pill muted">{ix.source || 'db'}</span>
                    <span class="dl-pill">P{ix.priority}</span>
                  </div>
                  <div class="dl-tiny dl-muted">
                    {ix.base_url} · Cats {ix.categories} {#if ix.api_key_mask}· Key {ix.api_key_mask}{/if}
                  </div>
                </div>
                {#if ix.source === 'db'}
                  <button type="button" class="mwap-btn dl-sm danger" onclick={() => void deleteIndexer(ix.id)}>✕</button>
                {/if}
              </div>
            {/each}
          </div>
        {/if}

        <form class="dl-form-grid" onsubmit={saveIndexer}>
          <label class="dl-field">
            <span>Indexer Name</span>
            <input class="mwap-input" bind:value={indexerForm.name} placeholder="Indexer Name" required />
          </label>
          <label class="dl-field">
            <span>Base URL</span>
            <input class="mwap-input" bind:value={indexerForm.base_url} placeholder="https://api.indexer.example" required />
          </label>
          <label class="dl-field">
            <span>API Key</span>
            <input class="mwap-input" type="password" bind:value={indexerForm.api_key} placeholder="Newznab API key" />
          </label>
          <label class="dl-field">
            <span>Categories</span>
            <input class="mwap-input" bind:value={indexerForm.categories} placeholder="2000,5000" />
          </label>
          <label class="dl-field">
            <span>Priority</span>
            <input class="mwap-input" type="number" bind:value={indexerForm.priority} />
          </label>
          <label class="dl-checkbox" style="align-self:end;padding-bottom:0.45rem;">
            <input type="checkbox" bind:checked={indexerForm.enabled} /> Enabled
          </label>
          <div class="dl-full">
            <button type="submit" class="mwap-btn mwap-btn-primary">Save Indexer</button>
          </div>
        </form>
      </div>
    </div>
  {/if}
</section>

<style>
  .dl-banner {
    padding: 0.65rem 0.95rem;
    border-radius: 10px;
    font-size: 0.88rem;
    font-weight: 500;
  }
  .dl-banner.ok {
    background: color-mix(in srgb, #10b981 16%, transparent);
    border: 1px solid color-mix(in srgb, #10b981 45%, transparent);
  }
  .dl-banner.err {
    background: color-mix(in srgb, #ef4444 16%, transparent);
    border: 1px solid color-mix(in srgb, #ef4444 45%, transparent);
  }
  .dl-telemetry-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
    gap: 0.85rem;
  }
  .dl-stat-card {
    padding: 0.95rem 1.05rem;
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }
  .dl-stat-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
  }
  .dl-stat-label {
    font-size: 0.78rem;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: var(--text-muted);
    font-weight: 600;
  }
  .dl-stat-big {
    font-size: 1.5rem;
    letter-spacing: -0.02em;
    line-height: 1.1;
  }
  .dl-stat-sub,
  .dl-muted {
    color: var(--text-muted);
    font-size: 0.8rem;
  }
  .dl-tiny {
    font-size: 0.76rem;
    line-height: 1.3;
  }
  .dl-speed-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
  }
  .dl-sparkline {
    width: 140px;
    height: 32px;
    flex-shrink: 0;
  }
  .dl-meter {
    height: 7px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--border) 75%, transparent);
    overflow: hidden;
  }
  .dl-meter-fill {
    height: 100%;
    background: linear-gradient(90deg, var(--accent), var(--prism-cyan));
    transition: width 250ms ease;
  }
  .dl-controls-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.5rem;
  }
  .dl-limit-form {
    display: inline-flex;
    align-items: center;
    gap: 0.35rem;
  }
  .dl-dropzone {
    padding: 0.9rem 1.05rem;
    border: 2px dashed var(--border);
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    transition: border-color 150ms ease, background 150ms ease;
  }
  .dl-dropzone.drag-over {
    border-color: var(--accent);
    background: var(--accent-soft);
  }
  .dl-section {
    padding: 1rem 1.1rem;
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
  }
  .dl-section-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.6rem;
  }
  .dl-section-head h2 {
    margin: 0;
    font-size: 1.02rem;
  }
  .dl-empty {
    margin: 0.35rem 0;
    color: var(--text-muted);
    font-size: 0.88rem;
  }
  .dl-job-list {
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
  }
  .dl-job-row {
    border: 1px solid var(--border);
    border-radius: 10px;
    padding: 0.8rem 0.9rem;
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
    background: color-mix(in srgb, var(--surface) 75%, transparent);
  }
  .dl-job-top {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
  }
  .dl-job-title-wrap {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.4rem;
    min-width: 0;
  }
  .dl-job-actions {
    display: inline-flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.35rem;
  }
  .dl-stage-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 0.35rem;
  }
  .dl-stage-pill {
    font-size: 0.72rem;
    padding: 0.16rem 0.52rem;
    border-radius: 999px;
    border: 1px solid var(--border);
    color: var(--text-muted);
  }
  .dl-stage-pill.active {
    border-color: var(--accent);
    background: var(--accent-soft);
    color: var(--text);
    font-weight: 600;
  }
  .dl-stage-pill.done {
    border-color: color-mix(in srgb, #10b981 55%, transparent);
    color: #10b981;
  }
  .dl-progress-track {
    height: 8px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--border) 75%, transparent);
    overflow: hidden;
  }
  .dl-progress-fill {
    height: 100%;
    background: linear-gradient(90deg, var(--accent), var(--prism-cyan));
    transition: width 250ms ease;
  }
  .dl-job-meta {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 0.5rem;
    font-size: 0.78rem;
    color: var(--text-muted);
  }
  .dl-table-wrap {
    overflow-x: auto;
  }
  .dl-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.85rem;
  }
  .dl-table th,
  .dl-table td {
    padding: 0.55rem 0.6rem;
    border-bottom: 1px solid var(--border);
    text-align: left;
    vertical-align: middle;
  }
  .dl-table th {
    font-size: 0.75rem;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--text-muted);
  }
  .dl-cell-title {
    font-weight: 600;
    word-break: break-word;
  }
  .dl-row-dim {
    opacity: 0.65;
  }
  .dl-pill {
    display: inline-flex;
    align-items: center;
    padding: 0.14rem 0.48rem;
    border-radius: 999px;
    font-size: 0.72rem;
    font-weight: 600;
    border: 1px solid var(--border);
    background: var(--surface);
  }
  .dl-pill.ok {
    border-color: color-mix(in srgb, #10b981 55%, transparent);
    background: color-mix(in srgb, #10b981 15%, transparent);
    color: #10b981;
  }
  .dl-pill.info {
    border-color: color-mix(in srgb, var(--prism-cyan) 55%, transparent);
    background: color-mix(in srgb, var(--prism-cyan) 15%, transparent);
    color: var(--prism-cyan);
  }
  .dl-pill.warn {
    border-color: color-mix(in srgb, #f59e0b 55%, transparent);
    background: color-mix(in srgb, #f59e0b 15%, transparent);
    color: #f59e0b;
  }
  .dl-pill.err {
    border-color: color-mix(in srgb, #ef4444 55%, transparent);
    background: color-mix(in srgb, #ef4444 15%, transparent);
    color: #ef4444;
  }
  .dl-pill.muted {
    color: var(--text-muted);
  }
  .dl-sm {
    padding: 0.28rem 0.55rem;
    min-height: 30px;
    font-size: 0.78rem;
  }
  .danger {
    color: #ef4444;
  }
  .dl-search-bar {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
    align-items: center;
  }
  .dl-search-meta {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.5rem;
    font-size: 0.8rem;
    color: var(--text-muted);
  }
  .dl-sort-btn {
    border: 0;
    background: transparent;
    color: inherit;
    font: inherit;
    text-transform: inherit;
    letter-spacing: inherit;
    cursor: pointer;
    padding: 0;
  }
  .dl-flag-row {
    display: flex;
    flex-wrap: wrap;
    gap: 0.3rem;
    margin-top: 0.25rem;
  }
  .dl-two-col {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(360px, 1fr));
    gap: 1rem;
    align-items: start;
  }
  .dl-cal-list {
    display: flex;
    flex-direction: column;
    gap: 0.55rem;
  }
  .dl-cal-item {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.65rem;
    padding: 0.6rem 0.75rem;
    border: 1px solid var(--border);
    border-radius: 10px;
  }
  .dl-cal-date {
    display: flex;
    flex-direction: column;
    gap: 0.2rem;
    min-width: 96px;
    font-size: 0.8rem;
  }
  .dl-form-grid {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 0.75rem;
  }
  .dl-field {
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
    font-size: 0.82rem;
    font-weight: 500;
  }
  .dl-full {
    grid-column: 1 / -1;
  }
  .dl-toggle-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(210px, 1fr));
    gap: 0.45rem;
  }
  .dl-checkbox {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    font-size: 0.84rem;
    cursor: pointer;
  }
</style>
