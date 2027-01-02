<script lang="ts">
  import { page } from '$app/state';
  import { apiFetch } from '@mwap/ui';
  import { discoverCache, mediaStore, tmdbImageUrl, type ParentalAlert } from '$lib/media.svelte';

  interface ActivityLogEntry {
    id: string;
    user_id: string;
    user_email: string;
    action_type: string;
    media_type: string;
    title: string;
    tmdb_id: number;
    summary: string;
    details?: Record<string, unknown>;
    created_at: string;
  }

  interface HiddenMediaItem {
    media_type: 'movie' | 'tv';
    tmdb_id: number;
    title: string;
    year: number;
    poster_path: string;
    hidden_by: string;
    created_at: string;
  }

  const CATEGORIES = [
    { id: 'all', label: 'All' },
    { id: 'downloads', label: 'Downloads' },
    { id: 'redownloads', label: 'Re-downloads' },
    { id: 'deleted', label: 'Deleted / Un-monitored' },
    { id: 'hidden', label: 'Hidden' },
    { id: 'watchlist', label: 'Watchlist' },
    { id: 'watched', label: 'Watched' },
    { id: 'parental', label: 'Parental Alerts' }
  ] as const;

  let activeTab = $state<'activity' | 'alerts' | 'hidden'>('activity');
  let parentalAlerts = $state<ParentalAlert[]>([]);
  let loadingAlerts = $state(true);
  let alertsBusy = $state(false);
  let category = $state<string>('all');
  let searchQuery = $state('');
  let searchTimer: number | null = null;

  let activities = $state<ActivityLogEntry[]>([]);
  let loadingActivities = $state(true);
  let activityError = $state('');
  let expandedIds = $state<Record<string, boolean>>({});

  let hiddenItems = $state<HiddenMediaItem[]>([]);
  let loadingHidden = $state(true);
  let hiddenError = $state('');
  let restoringKey = $state<string | null>(null);
  let notice = $state('');

  function actionBadge(actionType: string): { label: string; tone: string } {
    switch (actionType) {
      case 'redownload':
        return { label: 'Re-download', tone: 'warn' };
      case 'unmonitor_delete':
        return { label: 'Un-monitored', tone: 'danger' };
      case 'delete_watched':
        return { label: 'Deleted (Watched)', tone: 'danger' };
      case 'keep_watched':
        return { label: 'Kept (Watched)', tone: 'ok' };
      case 'hide':
        return { label: 'Hidden', tone: 'muted' };
      case 'unhide':
        return { label: 'Restored', tone: 'info' };
      case 'watchlist_add':
        return { label: 'Watchlist +', tone: 'info' };
      case 'watchlist_remove':
        return { label: 'Watchlist -', tone: 'muted' };
      case 'monitor_change':
        return { label: 'Monitoring', tone: 'info' };
      case 'download_queued':
        return { label: 'Queued', tone: 'info' };
      case 'download_completed':
        return { label: 'Downloaded', tone: 'ok' };
      case 'transcode_completed':
        return { label: 'Transcoded', tone: 'ok' };
      case 'parental_alert':
        return { label: 'Parental Alert', tone: 'warn' };
      default:
        return { label: actionType || 'Event', tone: 'muted' };
    }
  }

  function formatRelativeTime(iso: string): string {
    const t = new Date(iso).getTime();
    if (Number.isNaN(t)) return '';
    const diffSec = Math.max(0, Math.floor((Date.now() - t) / 1000));
    if (diffSec < 60) return `${diffSec}s ago`;
    const diffMin = Math.floor(diffSec / 60);
    if (diffMin < 60) return `${diffMin}m ago`;
    const diffHr = Math.floor(diffMin / 60);
    if (diffHr < 24) return `${diffHr}h ago`;
    const diffDay = Math.floor(diffHr / 24);
    if (diffDay < 30) return `${diffDay}d ago`;
    return new Date(t).toLocaleDateString();
  }

  function formatExactTime(iso: string): string {
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    return d.toLocaleString(undefined, {
      year: 'numeric',
      month: 'short',
      day: 'numeric',
      hour: 'numeric',
      minute: '2-digit'
    });
  }

  function toggleDetails(id: string) {
    expandedIds = { ...expandedIds, [id]: !expandedIds[id] };
  }

  async function loadActivities() {
    loadingActivities = true;
    activityError = '';
    try {
      const qs = new URLSearchParams({ category, limit: '200' });
      if (searchQuery.trim()) qs.set('q', searchQuery.trim());
      const res = await apiFetch<{ items?: ActivityLogEntry[] }>(`/api/activity-log?${qs.toString()}`);
      activities = res.items || [];
    } catch (e) {
      activityError = e instanceof Error ? e.message : 'Failed to load activity log';
    } finally {
      loadingActivities = false;
    }
  }

  async function loadHidden() {
    loadingHidden = true;
    hiddenError = '';
    try {
      const res = await apiFetch<{ items?: HiddenMediaItem[] }>('/api/hidden');
      hiddenItems = res.items || [];
    } catch (e) {
      hiddenError = e instanceof Error ? e.message : 'Failed to load hidden items';
    } finally {
      loadingHidden = false;
    }
  }

  async function unhideItem(item: HiddenMediaItem) {
    const key = `${item.media_type}:${item.tmdb_id}`;
    if (restoringKey) return;
    restoringKey = key;
    notice = '';
    try {
      await apiFetch(`/api/hidden/${encodeURIComponent(item.media_type)}/${item.tmdb_id}`, {
        method: 'DELETE'
      });
      hiddenItems = hiddenItems.filter((h) => `${h.media_type}:${h.tmdb_id}` !== key);
      discoverCache.clear();
      notice = `Restored "${item.title || `#${item.tmdb_id}`}" to Discover.`;
      window.dispatchEvent(
        new CustomEvent('media:hidden-changed', {
          detail: { media_type: item.media_type, tmdb_id: item.tmdb_id, hidden: false }
        })
      );
      void loadActivities();
    } catch (e) {
      hiddenError = e instanceof Error ? e.message : 'Failed to restore item';
    } finally {
      restoringKey = null;
    }
  }

  function onSearchInput() {
    if (searchTimer !== null) window.clearTimeout(searchTimer);
    searchTimer = window.setTimeout(() => {
      searchTimer = null;
      void loadActivities();
    }, 220);
  }

  async function loadParentalAlerts() {
    loadingAlerts = true;
    try {
      const res = await apiFetch<{ alerts?: ParentalAlert[] }>('/api/parental-alerts?include_dismissed=1');
      parentalAlerts = res.alerts || [];
    } catch {
      parentalAlerts = [];
    } finally {
      loadingAlerts = false;
    }
  }

  async function dismissOneAlert(id: string) {
    alertsBusy = true;
    try {
      await mediaStore.dismissParentalAlert(id);
      parentalAlerts = parentalAlerts.map((a) => (a.id === id ? { ...a, dismissed: true } : a));
    } finally {
      alertsBusy = false;
    }
  }

  async function dismissAllAlerts() {
    alertsBusy = true;
    try {
      await mediaStore.dismissAllParentalAlerts();
      parentalAlerts = parentalAlerts.map((a) => ({ ...a, dismissed: true }));
    } finally {
      alertsBusy = false;
    }
  }

  $effect(() => {
    const tabParam = page.url.searchParams.get('tab');
    if (tabParam === 'hidden') {
      activeTab = 'hidden';
    } else if (tabParam === 'alerts') {
      activeTab = 'alerts';
    }
  });

  $effect(() => {
    void loadActivities();
    void loadParentalAlerts();
    void loadHidden();
  });
</script>

<svelte:head>
  <title>Activity · Media</title>
</svelte:head>

<div class="activity-page">
  <header class="activity-header">
    <div>
      <h1 class="activity-title">Activity &amp; Hidden Items</h1>
      <p class="activity-sub">
        Human-readable history of downloads, re-downloads, deletions, watched choices, watchlist updates, and hidden items.
      </p>
    </div>
    <div class="activity-mode-tabs" role="tablist">
      <button
        type="button"
        role="tab"
        aria-selected={activeTab === 'activity'}
        class="mode-tab"
        class:active={activeTab === 'activity'}
        onclick={() => (activeTab = 'activity')}
      >
        Activity Log
      </button>
      <button
        type="button"
        role="tab"
        aria-selected={activeTab === 'alerts'}
        class="mode-tab"
        class:active={activeTab === 'alerts'}
        onclick={() => (activeTab = 'alerts')}
      >
        Parental Alerts
        {#if mediaStore.parentalAlertsBadge > 0}
          <span class="tab-count">{mediaStore.parentalAlertsBadge}</span>
        {/if}
      </button>
      <button
        type="button"
        role="tab"
        aria-selected={activeTab === 'hidden'}
        class="mode-tab"
        class:active={activeTab === 'hidden'}
        onclick={() => (activeTab = 'hidden')}
      >
        Hidden Items
        {#if hiddenItems.length > 0}
          <span class="tab-count">{hiddenItems.length}</span>
        {/if}
      </button>
    </div>
  </header>

  {#if notice}
    <div class="activity-notice">{notice}</div>
  {/if}

  {#if activeTab === 'activity'}
    <section class="activity-controls">
      <div class="filter-pills" role="group" aria-label="Activity category filter">
        {#each CATEGORIES as cat (cat.id)}
          <button
            type="button"
            class="cat-pill"
            class:active={category === cat.id}
            onclick={() => {
              category = cat.id;
              void loadActivities();
            }}
          >
            {cat.label}
          </button>
        {/each}
      </div>

      <div class="search-row">
        <input
          type="search"
          class="activity-search"
          placeholder="Search title, summary, or user…"
          bind:value={searchQuery}
          oninput={onSearchInput}
        />
        <button type="button" class="mwap-btn" onclick={() => void loadActivities()}>
          Refresh
        </button>
      </div>
    </section>

    {#if activityError}
      <div class="activity-error">{activityError}</div>
    {:else if loadingActivities && activities.length === 0}
      <p class="activity-empty">Loading activity timeline…</p>
    {:else if activities.length === 0}
      <p class="activity-empty">No activity entries match this filter yet.</p>
    {:else}
      <ol class="timeline-list">
        {#each activities as entry (entry.id)}
          {@const badge = actionBadge(entry.action_type)}
          {@const hasDetails = Boolean(entry.details && Object.keys(entry.details).length > 0)}
          {@const isOpen = Boolean(expandedIds[entry.id])}
          <li class="timeline-row">
            <div class="timeline-main">
              <div class="timeline-top">
                <span class="act-badge tone-{badge.tone}">{badge.label}</span>
                {#if entry.media_type}
                  <span class="act-media-pill">{entry.media_type === 'tv' ? 'TV' : 'Movie'}</span>
                {/if}
                <strong class="timeline-summary">{entry.summary}</strong>
              </div>
              <div class="timeline-meta">
                {#if entry.user_email}
                  <span>{entry.user_email}</span>
                  <span aria-hidden="true">·</span>
                {/if}
                <time datetime={entry.created_at} title={formatExactTime(entry.created_at)}>
                  {formatRelativeTime(entry.created_at)}
                </time>
                <span class="exact-ts">({formatExactTime(entry.created_at)})</span>
                {#if hasDetails}
                  <button
                    type="button"
                    class="details-toggle"
                    onclick={() => toggleDetails(entry.id)}
                  >
                    {isOpen ? 'Hide details' : 'Details'}
                  </button>
                {/if}
              </div>

              {#if hasDetails && isOpen && entry.details}
                <dl class="timeline-details">
                  {#each Object.entries(entry.details) as [k, v] (k)}
                    {#if v !== '' && v !== null && v !== undefined}
                      <div class="detail-kv">
                        <dt>{k.replaceAll('_', ' ')}</dt>
                        <dd>{typeof v === 'object' ? JSON.stringify(v) : String(v)}</dd>
                      </div>
                    {/if}
                  {/each}
                </dl>
              {/if}
            </div>
          </li>
        {/each}
      </ol>
    {/if}
  {:else if activeTab === 'alerts'}
    <section class="hidden-section">
      <div class="hidden-toolbar">
        <p class="hidden-hint">
          Out-of-policy watch notifications when a restricted profile plays a title outside its rating or genre rules.
        </p>
        <div style="display:flex;gap:0.45rem;flex-wrap:wrap;">
          {#if parentalAlerts.some((a) => !a.dismissed)}
            <button
              type="button"
              class="mwap-btn mwap-btn-primary"
              disabled={alertsBusy}
              onclick={() => void dismissAllAlerts()}
            >
              Dismiss All
            </button>
          {/if}
          <button type="button" class="mwap-btn" onclick={() => void loadParentalAlerts()}>
            Refresh
          </button>
        </div>
      </div>

      {#if loadingAlerts && parentalAlerts.length === 0}
        <p class="activity-empty">Loading parental alerts…</p>
      {:else if parentalAlerts.length === 0}
        <p class="activity-empty">No out-of-policy parental alerts recorded.</p>
      {:else}
        <ol class="timeline-list">
          {#each parentalAlerts as alert (alert.id)}
            <li class="timeline-row" style={alert.dismissed ? 'opacity:0.65;' : ''}>
              <div class="timeline-main">
                <div class="timeline-top">
                  <span class="act-badge tone-{alert.dismissed ? 'muted' : 'warn'}">
                    {alert.dismissed ? 'Dismissed' : 'Parental Alert'}
                  </span>
                  <span class="act-media-pill">{alert.viewer_name}</span>
                  {#if alert.certification}
                    <span class="act-media-pill">{alert.certification}</span>
                  {/if}
                  <strong class="timeline-summary">{alert.title} — {alert.reason}</strong>
                </div>
                <div class="timeline-meta">
                  <time datetime={alert.created_at} title={formatExactTime(alert.created_at)}>
                    {formatRelativeTime(alert.created_at)}
                  </time>
                  <span class="exact-ts">({formatExactTime(alert.created_at)})</span>
                  {#if !alert.dismissed}
                    <button
                      type="button"
                      class="details-toggle"
                      disabled={alertsBusy}
                      onclick={() => void dismissOneAlert(alert.id)}
                    >
                      Dismiss
                    </button>
                  {/if}
                </div>
              </div>
            </li>
          {/each}
        </ol>
      {/if}
    </section>
  {:else}
    <section class="hidden-section">
      <div class="hidden-toolbar">
        <p class="hidden-hint">
          Hidden movies and shows are excluded from Discover, Home, For You, Watchlist, and Search until restored.
        </p>
        <button type="button" class="mwap-btn" onclick={() => void loadHidden()}>
          Refresh
        </button>
      </div>

      {#if hiddenError}
        <div class="activity-error">{hiddenError}</div>
      {:else if loadingHidden && hiddenItems.length === 0}
        <p class="activity-empty">Loading hidden items…</p>
      {:else if hiddenItems.length === 0}
        <p class="activity-empty">No hidden movies or TV shows. Click the eye-off icon on any non-library title to hide it.</p>
      {:else}
        <div class="hidden-grid">
          {#each hiddenItems as item (`${item.media_type}:${item.tmdb_id}`)}
            {@const key = `${item.media_type}:${item.tmdb_id}`}
            <article class="hidden-card">
              <div class="hidden-poster">
                {#if item.poster_path}
                  <img
                    src={tmdbImageUrl(item.poster_path, 'w185')}
                    alt={item.title || `#${item.tmdb_id}`}
                    loading="lazy"
                  />
                {:else}
                  <div class="hidden-poster-fb">{item.media_type === 'tv' ? 'TV' : 'Movie'}</div>
                {/if}
              </div>
              <div class="hidden-info">
                <div class="hidden-title-row">
                  <strong class="hidden-title">{item.title || `TMDB #${item.tmdb_id}`}</strong>
                  {#if item.year > 0}
                    <span class="hidden-year">{item.year}</span>
                  {/if}
                </div>
                <div class="hidden-meta">
                  <span class="act-media-pill">{item.media_type === 'tv' ? 'TV Show' : 'Movie'}</span>
                  <span>Hidden {formatRelativeTime(item.created_at)}</span>
                  {#if item.hidden_by}
                    <span>by {item.hidden_by}</span>
                  {/if}
                </div>
                <div class="hidden-exact">
                  {formatExactTime(item.created_at)}
                </div>
                <div class="hidden-actions">
                  <button
                    type="button"
                    class="mwap-btn mwap-btn-primary"
                    disabled={restoringKey === key}
                    onclick={() => void unhideItem(item)}
                  >
                    {restoringKey === key ? 'Restoring…' : 'Unhide / Restore'}
                  </button>
                </div>
              </div>
            </article>
          {/each}
        </div>
      {/if}
    </section>
  {/if}
</div>

<style>
  .activity-page {
    max-width: 1120px;
    margin: 0 auto;
    padding: 1.25rem 1rem 3rem;
    display: flex;
    flex-direction: column;
    gap: 1.1rem;
  }

  .activity-header {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    justify-content: space-between;
    gap: 1rem;
  }

  .activity-title {
    margin: 0;
    font-size: 1.55rem;
    letter-spacing: -0.02em;
  }

  .activity-sub {
    margin: 0.25rem 0 0;
    color: var(--text-muted, #94a3b8);
    font-size: 0.9rem;
  }

  .activity-mode-tabs {
    display: inline-flex;
    gap: 0.4rem;
    background: var(--bg-subtle, rgba(15, 23, 42, 0.55));
    padding: 0.3rem;
    border-radius: 12px;
  }

  .mode-tab {
    border: 0;
    border-radius: 9px;
    padding: 0.48rem 0.95rem;
    background: transparent;
    color: var(--text-muted, #94a3b8);
    font: inherit;
    font-weight: 600;
    font-size: 0.88rem;
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
  }

  .mode-tab.active {
    background: var(--accent, #7c3aed);
    color: #ffffff;
  }

  .tab-count {
    font-size: 0.74rem;
    padding: 0.08rem 0.42rem;
    border-radius: 999px;
    background: rgba(255, 255, 255, 0.2);
  }

  .activity-notice {
    padding: 0.65rem 0.9rem;
    border-radius: 10px;
    background: rgba(22, 163, 74, 0.14);
    color: #4ade80;
    font-size: 0.88rem;
    font-weight: 600;
  }

  .activity-error {
    padding: 0.75rem 0.95rem;
    border-radius: 10px;
    background: rgba(220, 38, 38, 0.14);
    color: #fca5a5;
    font-size: 0.9rem;
  }

  .activity-controls {
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
  }

  .filter-pills {
    display: flex;
    flex-wrap: wrap;
    gap: 0.45rem;
  }

  .cat-pill {
    border: 0;
    border-radius: 999px;
    padding: 0.4rem 0.85rem;
    background: var(--bg-subtle, rgba(30, 41, 59, 0.75));
    color: var(--text, #e2e8f0);
    font: inherit;
    font-size: 0.84rem;
    font-weight: 600;
    cursor: pointer;
    transition: background-color 140ms ease;
  }

  .cat-pill.active,
  .cat-pill:hover {
    background: var(--accent, #7c3aed);
    color: #ffffff;
  }

  .search-row {
    display: flex;
    gap: 0.6rem;
    align-items: center;
  }

  .activity-search {
    flex: 1;
    min-width: 200px;
    padding: 0.55rem 0.85rem;
    border-radius: 10px;
    border: var(--card-border);
    background: var(--surface-bg);
    backdrop-filter: blur(var(--surface-blur));
    -webkit-backdrop-filter: blur(var(--surface-blur));
    color: var(--text);
    font: inherit;
    font-size: 0.9rem;
  }

  .activity-empty {
    color: var(--text-muted, #94a3b8);
    font-size: 0.94rem;
    padding: 1.5rem 0;
  }

  .timeline-list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 0.55rem;
  }

  .timeline-row {
    padding: 0.85rem 1rem;
    border-radius: 12px;
    background: var(--surface-bg);
    border: var(--card-border);
    backdrop-filter: blur(var(--surface-blur));
    -webkit-backdrop-filter: blur(var(--surface-blur));
    box-shadow: var(--shadow-card);
  }

  .timeline-main {
    display: flex;
    flex-direction: column;
    gap: 0.35rem;
  }

  .timeline-top {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.45rem;
  }

  .timeline-summary {
    font-size: 0.95rem;
    font-weight: 600;
  }

  .act-badge {
    font-size: 0.73rem;
    font-weight: 700;
    padding: 0.16rem 0.55rem;
    border-radius: 999px;
    text-transform: uppercase;
    letter-spacing: 0.03em;
  }

  .tone-ok {
    background: rgba(22, 163, 74, 0.2);
    color: #4ade80;
  }

  .tone-warn {
    background: rgba(245, 158, 11, 0.22);
    color: #fbbf24;
  }

  .tone-danger {
    background: rgba(239, 68, 68, 0.2);
    color: #f87171;
  }

  .tone-info {
    background: rgba(56, 189, 248, 0.18);
    color: #38bdf8;
  }

  .tone-muted {
    background: rgba(148, 163, 184, 0.2);
    color: #cbd5e1;
  }

  .act-media-pill {
    font-size: 0.72rem;
    font-weight: 700;
    padding: 0.14rem 0.48rem;
    border-radius: 6px;
    background: rgba(148, 163, 184, 0.16);
    color: var(--text-muted, #cbd5e1);
  }

  .timeline-meta {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.45rem;
    font-size: 0.8rem;
    color: var(--text-muted, #94a3b8);
  }

  .exact-ts {
    opacity: 0.8;
  }

  .details-toggle {
    border: 0;
    background: transparent;
    color: var(--accent, #a78bfa);
    font: inherit;
    font-size: 0.8rem;
    font-weight: 600;
    cursor: pointer;
    padding: 0 0.25rem;
  }

  .timeline-details {
    margin: 0.4rem 0 0;
    padding: 0.65rem 0.8rem;
    border-radius: 8px;
    background: rgba(2, 6, 23, 0.35);
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
    gap: 0.45rem 0.9rem;
    font-size: 0.8rem;
  }

  .detail-kv dt {
    color: var(--text-muted, #94a3b8);
    text-transform: capitalize;
    font-size: 0.73rem;
  }

  .detail-kv dd {
    margin: 0.1rem 0 0;
    word-break: break-word;
    font-weight: 600;
  }

  .hidden-toolbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    flex-wrap: wrap;
    margin-bottom: 0.9rem;
  }

  .hidden-hint {
    margin: 0;
    color: var(--text-muted, #94a3b8);
    font-size: 0.88rem;
  }

  .hidden-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(290px, 1fr));
    gap: 0.85rem;
  }

  .hidden-card {
    display: flex;
    gap: 0.85rem;
    padding: 0.75rem;
    border-radius: 12px;
    background: var(--surface-bg);
    border: var(--card-border);
    backdrop-filter: blur(var(--surface-blur));
    -webkit-backdrop-filter: blur(var(--surface-blur));
    box-shadow: var(--shadow-card);
  }

  .hidden-poster {
    width: 68px;
    height: 102px;
    border-radius: 8px;
    overflow: hidden;
    background: rgba(30, 41, 59, 0.8);
    flex-shrink: 0;
  }

  .hidden-poster img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .hidden-poster-fb {
    width: 100%;
    height: 100%;
    display: grid;
    place-items: center;
    font-size: 0.74rem;
    color: #94a3b8;
    font-weight: 700;
  }

  .hidden-info {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 0.3rem;
  }

  .hidden-title-row {
    display: flex;
    align-items: baseline;
    gap: 0.4rem;
  }

  .hidden-title {
    font-size: 0.96rem;
    line-height: 1.25;
  }

  .hidden-year {
    font-size: 0.8rem;
    color: var(--text-muted, #94a3b8);
  }

  .hidden-meta {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 0.4rem;
    font-size: 0.78rem;
    color: var(--text-muted, #94a3b8);
  }

  .hidden-exact {
    font-size: 0.74rem;
    color: var(--text-muted, #94a3b8);
    opacity: 0.8;
  }

  .hidden-actions {
    margin-top: auto;
    padding-top: 0.35rem;
  }
</style>
