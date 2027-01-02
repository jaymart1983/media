<script lang="ts">
  import { apiFetch, AppearanceSettingsPanel, ConnectedAiPanel } from '@mwap/ui';
  import MediaFlowStudio from '$lib/components/MediaFlowStudio.svelte';
  import RemoteButtonsModal from '$lib/components/RemoteButtonsModal.svelte';
  import {
    mediaStore,
    type HouseholdViewer,
    type MarkerScanStatus,
    type SettingView
  } from '$lib/media.svelte';

  interface TestResult {
    service: string;
    configured: boolean;
    ok: boolean;
    message: string;
  }

  type ConfigTab = 'flows' | 'native_stack' | 'playback_ui' | 'mcp';

  let activeTab = $state<ConfigTab>('flows');
  let settings = $state<SettingView[]>([]);
  let isAdmin = $state(false);
  let draftValues = $state<Record<string, string>>({});
  let saving = $state(false);
  let testing = $state(false);
  let saveMsg = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);
  let testResults = $state<TestResult[]>([]);

  // Admin Watch Profiles & Parental Controls ("Who's Watching?", Auto-Play Next & Parental Alerts)
  let viewers = $state<HouseholdViewer[]>([]);
  let newViewerName = $state('');
  let newViewerColor = $state('#7c3aed');
  let newViewerMovieRating = $state('');
  let newViewerTVRating = $state('');
  let viewerBusy = $state(false);
  let viewerMsg = $state('');
  let expandedViewerId = $state<string | null>(null);

  // Intro, Credits & Post-Credit Scene Detection worker status
  let markerStats = $state<{
    status: MarkerScanStatus;
    analyzed_count: number;
    total_items: number;
    intros_count: number;
    credits_count: number;
    post_credit_count: number;
  } | null>(null);
  let markerBusy = $state(false);

  const VIEWER_COLORS = ['#10b981', '#7c3aed', '#ec4899', '#3b82f6', '#f59e0b', '#ef4444', '#06b6d4'];
  const MOVIE_RATINGS = ['', 'G', 'PG', 'PG-13', 'R', 'NC-17'];
  const TV_RATINGS = ['', 'TV-Y', 'TV-Y7', 'TV-G', 'TV-PG', 'TV-14', 'TV-MA'];
  const POLICY_GENRES = [
    'Action',
    'Adventure',
    'Animation',
    'Comedy',
    'Crime',
    'Documentary',
    'Drama',
    'Family',
    'Fantasy',
    'Horror',
    'Mystery',
    'Romance',
    'Science Fiction',
    'Thriller',
    'War'
  ];

  async function loadMarkerStatus() {
    try {
      markerStats = await apiFetch('/api/markers/status');
    } catch {
      // ignore
    }
  }

  async function startMarkerScan(force = false) {
    markerBusy = true;
    try {
      await apiFetch('/api/markers/scan', {
        method: 'POST',
        body: JSON.stringify({ force })
      });
      await loadMarkerStatus();
    } finally {
      markerBusy = false;
    }
  }

  async function stopMarkerScan() {
    markerBusy = true;
    try {
      await apiFetch('/api/markers/scan/stop', { method: 'POST' });
      await loadMarkerStatus();
    } finally {
      markerBusy = false;
    }
  }

  async function loadViewers() {
    try {
      const res = await apiFetch<{ viewers: HouseholdViewer[] }>('/api/viewers');
      viewers = res.viewers || [];
    } catch {
      // ignore
    }
  }

  async function addViewer(e: SubmitEvent) {
    e.preventDefault();
    const name = newViewerName.trim();
    if (!name || viewerBusy) return;
    viewerBusy = true;
    viewerMsg = '';
    try {
      await apiFetch('/api/viewers', {
        method: 'POST',
        body: JSON.stringify({
          name,
          avatar_color: newViewerColor,
          max_rating: newViewerMovieRating,
          max_movie_rating: newViewerMovieRating,
          max_tv_rating: newViewerTVRating,
          allowed_genres: [],
          blocked_genres: [],
          sort_order: viewers.length + 1
        })
      });
      newViewerName = '';
      newViewerMovieRating = '';
      newViewerTVRating = '';
      await loadViewers();
    } catch (err) {
      viewerMsg = err instanceof Error ? err.message : 'Unable to add profile';
    } finally {
      viewerBusy = false;
    }
  }

  async function saveViewerPatch(v: HouseholdViewer, patch: Partial<HouseholdViewer>) {
    viewerBusy = true;
    try {
      const merged = { ...v, ...patch };
      await apiFetch(`/api/viewers/${encodeURIComponent(v.id)}`, {
        method: 'PUT',
        body: JSON.stringify({
          name: merged.name,
          avatar_color: merged.avatar_color,
          max_rating: merged.max_movie_rating || merged.max_rating || '',
          max_movie_rating: merged.max_movie_rating ?? '',
          max_tv_rating: merged.max_tv_rating ?? '',
          allowed_genres: merged.allowed_genres || [],
          blocked_genres: merged.blocked_genres || [],
          sort_order: merged.sort_order,
          member_viewer_ids: merged.member_viewer_ids || []
        })
      });
      await loadViewers();
    } finally {
      viewerBusy = false;
    }
  }

  async function toggleViewerGenreList(v: HouseholdViewer, field: 'blocked_genres' | 'allowed_genres', genre: string) {
    const cur = new Set(v[field] || []);
    if (cur.has(genre)) cur.delete(genre);
    else cur.add(genre);
    await saveViewerPatch(v, { [field]: Array.from(cur) });
  }

  async function toggleViewerGroupMember(group: HouseholdViewer, memberId: string) {
    if (viewerBusy || group.id === memberId) return;
    const cur = new Set(group.member_viewer_ids || []);
    if (cur.has(memberId)) cur.delete(memberId);
    else cur.add(memberId);
    await saveViewerPatch(group, { member_viewer_ids: Array.from(cur) });
  }

  async function removeViewer(id: string) {
    viewerBusy = true;
    try {
      await apiFetch(`/api/viewers/${encodeURIComponent(id)}`, { method: 'DELETE' });
      await loadViewers();
    } finally {
      viewerBusy = false;
    }
  }

  const groupedSettings = $derived.by(() => {
    const map = new Map<string, SettingView[]>();
    for (const s of settings) {
      const list = map.get(s.group) || [];
      list.push(s);
      map.set(s.group, list);
    }
    return Array.from(map.entries());
  });

  async function loadIntegrations() {
    try {
      const res = await apiFetch<{ is_admin: boolean; settings: SettingView[] }>(
        '/api/settings/integrations'
      );
      isAdmin = res.is_admin;
      settings = res.settings || [];
      const nextDraft: Record<string, string> = {};
      for (const s of settings) {
        nextDraft[s.key] = s.is_secret ? '' : s.value;
      }
      draftValues = nextDraft;
    } catch {
      // ignore
    }
  }

  async function saveIntegrations(e: SubmitEvent) {
    e.preventDefault();
    saving = true;
    saveMsg = null;
    try {
      const updates: Record<string, string> = {};
      for (const s of settings) {
        const val = (draftValues[s.key] ?? '').trim();
        if (s.is_secret) {
          if (val !== '') updates[s.key] = val;
        } else if (val !== s.value) {
          updates[s.key] = val;
        }
      }
      const res = await apiFetch<{ settings: SettingView[] }>('/api/settings/integrations', {
        method: 'PUT',
        body: JSON.stringify({ updates })
      });
      settings = res.settings || [];
      const nextDraft: Record<string, string> = {};
      for (const s of settings) {
        nextDraft[s.key] = s.is_secret ? '' : s.value;
      }
      draftValues = nextDraft;
      saveMsg = { tone: 'ok', text: 'Encrypted configuration overrides saved.' };
    } catch (err) {
      saveMsg = {
        tone: 'danger',
        text: err instanceof Error ? err.message : 'Failed to save configuration'
      };
    } finally {
      saving = false;
    }
  }

  async function clearOverride(key: string) {
    saving = true;
    saveMsg = null;
    try {
      const res = await apiFetch<{ settings: SettingView[] }>('/api/settings/integrations', {
        method: 'PUT',
        body: JSON.stringify({ updates: {}, clear_keys: [key] })
      });
      settings = res.settings || [];
      const nextDraft: Record<string, string> = {};
      for (const s of settings) {
        nextDraft[s.key] = s.is_secret ? '' : s.value;
      }
      draftValues = nextDraft;
      saveMsg = { tone: 'ok', text: `Cleared DB override for ${key} (reverted to environment default).` };
    } catch (err) {
      saveMsg = { tone: 'danger', text: err instanceof Error ? err.message : 'Failed to clear override' };
    } finally {
      saving = false;
    }
  }

  async function runConnectionTests() {
    testing = true;
    testResults = [];
    try {
      const res = await apiFetch<{ results: TestResult[] }>('/api/settings/integrations/test', {
        method: 'POST'
      });
      testResults = res.results || [];
    } catch (err) {
      saveMsg = { tone: 'danger', text: err instanceof Error ? err.message : 'Health check failed' };
    } finally {
      testing = false;
    }
  }

  $effect(() => {
    void loadIntegrations();
    void loadViewers();
    void loadMarkerStatus();
    const unsub = mediaStore.subscribe((type) => {
      if (type === 'marker_scan_progress') {
        void loadMarkerStatus();
      }
    });
    return unsub;
  });
</script>

<svelte:head>
  <title>App Configuration — Media</title>
</svelte:head>

<section class="media-page" style="max-width:1280px;">
  <header class="media-header">
    <div>
      <h1>App Configuration</h1>
    </div>
  </header>

  <div class="chip-row" role="tablist" aria-label="App configuration sections">
    <button
      type="button"
      role="tab"
      class="chip-btn"
      class:active={activeTab === 'flows'}
      aria-selected={activeTab === 'flows'}
      onclick={() => (activeTab = 'flows')}
    >
      Flows &amp; Rules
    </button>
    <button
      type="button"
      role="tab"
      class="chip-btn"
      class:active={activeTab === 'native_stack'}
      aria-selected={activeTab === 'native_stack'}
      onclick={() => (activeTab = 'native_stack')}
    >
      Native Stack
    </button>
    <button
      type="button"
      role="tab"
      class="chip-btn"
      class:active={activeTab === 'playback_ui'}
      aria-selected={activeTab === 'playback_ui'}
      onclick={() => (activeTab = 'playback_ui')}
    >
      Playback &amp; UI
    </button>
    <button
      type="button"
      role="tab"
      class="chip-btn"
      class:active={activeTab === 'mcp'}
      aria-selected={activeTab === 'mcp'}
      onclick={() => (activeTab = 'mcp')}
    >
      Connected AI &amp; MCP
    </button>
  </div>

  {#if activeTab === 'flows'}
    <MediaFlowStudio />
  {:else if activeTab === 'native_stack'}
    <div style="display:flex;flex-direction:column;gap:1rem;">
      <div style="display:flex;justify-content:space-between;align-items:flex-start;flex-wrap:wrap;gap:0.75rem;">
        <div>
          <h2 style="margin:0 0 0.25rem;font-size:1.1rem;">Native Media Stack Configuration</h2>
          <p style="margin:0;color:var(--text-muted);font-size:0.88rem;">
            100% native configuration for TMDB discovery, Gemini AI Audit, local storage paths, and Intel QSV transcoding. Admin overrides are encrypted at rest with AES-256-GCM in PostgreSQL.
          </p>
        </div>
        {#if isAdmin}
          <button type="button" class="mwap-btn" disabled={testing} onclick={() => void runConnectionTests()}>
            {testing ? 'Checking…' : 'Test Native Stack'}
          </button>
        {/if}
      </div>

      {#if saveMsg}
        <div
          class="mwap-card"
          style="padding:0.75rem 0.9rem;border-color:{saveMsg.tone === 'ok' ? '#16a34a' : '#dc2626'};"
        >
          {saveMsg.text}
        </div>
      {/if}

      {#if testResults.length > 0}
        <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(190px,1fr));gap:0.55rem;">
          {#each testResults as tr (tr.service)}
            <div class="mwap-card" style="padding:0.7rem 0.85rem;display:flex;flex-direction:column;gap:0.25rem;">
              <div style="display:flex;justify-content:space-between;align-items:center;">
                <strong style="text-transform:uppercase;font-size:0.82rem;">{tr.service}</strong>
                <span class="status-pill {tr.ok ? 'ok' : tr.configured ? 'danger' : 'muted'}">
                  {tr.ok ? 'Healthy' : tr.configured ? 'Error' : 'Unset'}
                </span>
              </div>
              <span style="font-size:0.78rem;color:var(--text-muted);">{tr.message}</span>
            </div>
          {/each}
        </div>
      {/if}

      <form style="display:flex;flex-direction:column;gap:1.1rem;" onsubmit={saveIntegrations}>
        {#each groupedSettings as [groupName, items] (groupName)}
          <fieldset style="border:0;border-radius:14px;background:color-mix(in srgb, var(--surface) 86%, var(--bg));padding:0.95rem;margin:0;display:grid;gap:0.75rem;">
            <legend style="padding:0 0.4rem;font-weight:600;font-size:0.9rem;">{groupName}</legend>
            <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:0.75rem;">
              {#each items as item (item.key)}
                <div style="display:flex;flex-direction:column;gap:0.3rem;">
                  <div style="display:flex;justify-content:space-between;align-items:center;gap:0.4rem;">
                    <label for="setting-{item.key}" style="font-size:0.83rem;font-weight:500;">{item.label}</label>
                    <span class="status-pill {item.source === 'db' ? 'info' : item.source === 'env' ? 'ok' : 'muted'}">
                      {item.source === 'db' ? 'DB Override' : item.source === 'env' ? 'Env' : item.source === 'default' ? 'Default' : 'Unset'}
                    </span>
                  </div>
                  <input
                    id="setting-{item.key}"
                    class="mwap-input"
                    type={item.is_secret ? 'password' : 'text'}
                    disabled={!isAdmin}
                    placeholder={item.is_secret && item.configured ? `Saved (${item.value}) — enter new to replace` : item.placeholder || item.env_var}
                    bind:value={draftValues[item.key]}
                    autocomplete="off"
                  />
                  <div style="display:flex;justify-content:space-between;align-items:center;font-size:0.74rem;color:var(--text-muted);">
                    <code>{item.env_var}</code>
                    {#if isAdmin && item.source === 'db'}
                      <button
                        type="button"
                        style="background:none;border:0;color:var(--accent);cursor:pointer;font-size:0.74rem;padding:0;"
                        onclick={() => void clearOverride(item.key)}
                      >
                        Revert to env
                      </button>
                    {/if}
                  </div>
                </div>
              {/each}
            </div>
          </fieldset>
        {/each}

        {#if isAdmin}
          <div>
            <button type="submit" class="mwap-btn mwap-btn-primary" disabled={saving}>
              {saving ? 'Saving…' : 'Save Encrypted Overrides'}
            </button>
          </div>
        {:else}
          <p style="margin:0;font-size:0.86rem;color:var(--text-muted);">
            Sign in with an admin account to update API keys or run live stack health checks.
          </p>
        {/if}
      </form>
    </div>
  {:else if activeTab === 'playback_ui'}
    <div style="display:flex;flex-direction:column;gap:0.9rem;">
      <h2 style="margin:0;font-size:1.1rem;">Playback, Trailers &amp; TV Devices</h2>
      <AppearanceSettingsPanel />

      <div class="mwap-card" style="padding:1rem;display:flex;flex-direction:column;gap:0.75rem;">
        <div style="display:flex;justify-content:space-between;align-items:center;gap:0.5rem;flex-wrap:wrap;">
          <strong style="font-size:0.95rem;">Display &amp; Trailer Preferences</strong>
          <span class="status-pill info" style="text-transform:capitalize;">{mediaStore.uiPrefs.surface || 'web'} Profile</span>
        </div>

        <label style="display:inline-flex;align-items:center;gap:0.55rem;font-size:0.9rem;cursor:pointer;">
          <input
            type="checkbox"
            checked={mediaStore.uiPrefs.autoplay_trailers}
            onchange={(e) => {
              void mediaStore.saveUIPrefs({
                autoplay_trailers: (e.currentTarget as HTMLInputElement).checked
              });
            }}
          />
          <span><strong>Auto-play trailers on tile focus</strong></span>
        </label>

        <label style="display:inline-flex;align-items:center;gap:0.55rem;font-size:0.9rem;cursor:pointer;">
          <input
            type="checkbox"
            checked={Boolean(mediaStore.uiPrefs.prompt_viewer_on_play)}
            onchange={(e) => {
              void mediaStore.saveUIPrefs({
                prompt_viewer_on_play: (e.currentTarget as HTMLInputElement).checked
              });
            }}
          />
          <span><strong>Ask "Who's Watching?" on Play</strong></span>
        </label>

        <div style="display:flex;flex-wrap:wrap;gap:1.25rem;align-items:center;">
          <label style="display:flex;align-items:center;gap:0.5rem;font-size:0.86rem;">
            <span>Auto-play delay (seconds):</span>
            <input
              type="number"
              class="mwap-input"
              min={1}
              max={10}
              style="width:76px;"
              value={mediaStore.uiPrefs.trailer_delay_sec}
              onchange={(e) => {
                const val = Math.min(10, Math.max(1, Number((e.currentTarget as HTMLInputElement).value) || 5));
                void mediaStore.saveUIPrefs({ trailer_delay_sec: val });
              }}
            />
          </label>

          <label style="display:flex;align-items:center;gap:0.5rem;font-size:0.86rem;">
            <span>Default grid columns ({mediaStore.uiPrefs.surface === 'mobile' ? '2–6' : '4–8'}):</span>
            <input
              type="number"
              class="mwap-input"
              min={mediaStore.uiPrefs.surface === 'mobile' ? 2 : 4}
              max={mediaStore.uiPrefs.surface === 'mobile' ? 6 : 8}
              style="width:76px;"
              value={mediaStore.uiPrefs.grid_columns}
              onchange={(e) => {
                const isMob = mediaStore.uiPrefs.surface === 'mobile';
                const min = isMob ? 2 : 4;
                const max = isMob ? 6 : 8;
                const val = Math.min(max, Math.max(min, Number((e.currentTarget as HTMLInputElement).value) || (isMob ? 3 : 6)));
                void mediaStore.saveUIPrefs({ grid_columns: val });
              }}
            />
          </label>
        </div>
      </div>

      <div class="mwap-card" style="padding:1rem;display:flex;flex-direction:column;gap:0.75rem;">
        <div style="display:flex;justify-content:space-between;align-items:center;gap:0.5rem;flex-wrap:wrap;">
          <strong style="font-size:0.95rem;">Watch Profiles &amp; Parental Controls</strong>
          <span class="status-pill muted">{viewers.length} profiles</span>
        </div>

        {#if viewerMsg}
          <div style="color:#f87171;font-size:0.84rem;">{viewerMsg}</div>
        {/if}

        <div style="display:flex;flex-direction:column;gap:0.55rem;">
          {#each viewers as v (v.id)}
            {@const isExpanded = expandedViewerId === v.id}
            <div style="display:flex;flex-direction:column;gap:0.55rem;padding:0.65rem 0.75rem;border:0;background:color-mix(in srgb, var(--surface-2, var(--surface)) 75%, transparent);border-radius:10px;">
              <div style="display:flex;align-items:center;justify-content:space-between;gap:0.6rem;flex-wrap:wrap;">
                <div style="display:flex;align-items:center;gap:0.55rem;flex-wrap:wrap;">
                  <span style="width:28px;height:28px;border-radius:999px;background:{v.avatar_color || '#7c3aed'};color:#fff;display:grid;place-items:center;font-weight:700;font-size:0.78rem;">
                    {v.name.slice(0, 2).toUpperCase()}
                  </span>
                  <strong>{v.name}</strong>
                  {#if v.member_viewer_ids && v.member_viewer_ids.length > 0}
                    <span class="status-pill info">Group ({v.member_viewer_ids.length})</span>
                  {/if}
                  {#if v.max_movie_rating || v.max_rating}
                    <span class="status-pill warn">Movies ≤ {v.max_movie_rating || v.max_rating}</span>
                  {/if}
                  {#if v.max_tv_rating}
                    <span class="status-pill warn">TV ≤ {v.max_tv_rating}</span>
                  {/if}
                  {#if v.blocked_genres && v.blocked_genres.length > 0}
                    <span class="status-pill danger">{v.blocked_genres.length} blocked</span>
                  {/if}
                  {#if v.allowed_genres && v.allowed_genres.length > 0}
                    <span class="status-pill ok">{v.allowed_genres.length} allowed</span>
                  {/if}
                  {#if v.watch_count}
                    <span class="status-pill muted">{v.watch_count} watched</span>
                  {/if}
                </div>
                <div style="display:flex;align-items:center;gap:0.45rem;flex-wrap:wrap;">
                  {#if isAdmin}
                    <select
                      class="mwap-input"
                      aria-label={`Max movie rating for ${v.name}`}
                      style="width:auto;min-height:32px;padding:0.2rem 0.45rem;font-size:0.8rem;"
                      value={v.max_movie_rating ?? v.max_rating ?? ''}
                      disabled={viewerBusy}
                      onchange={(e) => void saveViewerPatch(v, { max_movie_rating: (e.currentTarget as HTMLSelectElement).value })}
                    >
                      {#each MOVIE_RATINGS as mr (mr)}
                        <option value={mr}>{mr ? `Movies: ${mr}` : 'Movies: Any'}</option>
                      {/each}
                    </select>
                    <select
                      class="mwap-input"
                      aria-label={`Max TV rating for ${v.name}`}
                      style="width:auto;min-height:32px;padding:0.2rem 0.45rem;font-size:0.8rem;"
                      value={v.max_tv_rating ?? ''}
                      disabled={viewerBusy}
                      onchange={(e) => void saveViewerPatch(v, { max_tv_rating: (e.currentTarget as HTMLSelectElement).value })}
                    >
                      {#each TV_RATINGS as tr (tr)}
                        <option value={tr}>{tr ? `TV: ${tr}` : 'TV: Any'}</option>
                      {/each}
                    </select>
                    <button
                      type="button"
                      class="mwap-btn"
                      style="padding:0.22rem 0.55rem;font-size:0.78rem;"
                      onclick={() => (expandedViewerId = isExpanded ? null : v.id)}
                    >
                      {isExpanded ? 'Hide Rules' : 'Genres & Group'}
                    </button>
                    <button
                      type="button"
                      class="mwap-btn"
                      style="padding:0.22rem 0.55rem;font-size:0.78rem;"
                      disabled={viewerBusy || viewers.length <= 1}
                      onclick={() => void removeViewer(v.id)}
                    >
                      ✕
                    </button>
                  {/if}
                </div>
              </div>

              {#if isAdmin && isExpanded}
                <div style="display:flex;flex-direction:column;gap:0.55rem;padding-left:2.25rem;padding-top:0.2rem;">
                  {#if viewers.length > 1}
                    <div style="display:flex;align-items:center;gap:0.35rem;flex-wrap:wrap;">
                      <span style="font-size:0.76rem;color:var(--text-muted);min-width:105px;">Group members:</span>
                      {#each viewers.filter((o) => o.id !== v.id) as member (member.id)}
                        {@const included = Boolean(v.member_viewer_ids?.includes(member.id))}
                        <button
                          type="button"
                          class="chip-btn"
                          class:active={included}
                          style="padding:0.14rem 0.5rem;font-size:0.74rem;min-height:24px;"
                          disabled={viewerBusy}
                          onclick={() => void toggleViewerGroupMember(v, member.id)}
                        >
                          {included ? '✓ ' : ''}{member.name}
                        </button>
                      {/each}
                    </div>
                  {/if}

                  <div style="display:flex;align-items:flex-start;gap:0.35rem;flex-wrap:wrap;">
                    <span style="font-size:0.76rem;color:var(--text-muted);min-width:105px;padding-top:0.15rem;">Blocked genres:</span>
                    <div style="display:flex;gap:0.3rem;flex-wrap:wrap;flex:1;">
                      {#each POLICY_GENRES as g (g)}
                        {@const isBlocked = Boolean(v.blocked_genres?.includes(g))}
                        <button
                          type="button"
                          class="chip-btn"
                          class:active={isBlocked}
                          style="padding:0.14rem 0.48rem;font-size:0.73rem;min-height:24px;{isBlocked ? 'background:#dc2626;color:#fff;' : ''}"
                          disabled={viewerBusy}
                          onclick={() => void toggleViewerGenreList(v, 'blocked_genres', g)}
                        >
                          {isBlocked ? '✕ ' : ''}{g}
                        </button>
                      {/each}
                    </div>
                  </div>

                  <div style="display:flex;align-items:flex-start;gap:0.35rem;flex-wrap:wrap;">
                    <span style="font-size:0.76rem;color:var(--text-muted);min-width:105px;padding-top:0.15rem;">Allowed genres:</span>
                    <div style="display:flex;gap:0.3rem;flex-wrap:wrap;flex:1;">
                      {#each POLICY_GENRES as g (g)}
                        {@const isAllowed = Boolean(v.allowed_genres?.includes(g))}
                        <button
                          type="button"
                          class="chip-btn"
                          class:active={isAllowed}
                          style="padding:0.14rem 0.48rem;font-size:0.73rem;min-height:24px;"
                          disabled={viewerBusy}
                          onclick={() => void toggleViewerGenreList(v, 'allowed_genres', g)}
                        >
                          {isAllowed ? '✓ ' : ''}{g}
                        </button>
                      {/each}
                    </div>
                  </div>
                </div>
              {/if}
            </div>
          {/each}
        </div>

        {#if isAdmin}
          <form onsubmit={addViewer} style="display:flex;flex-wrap:wrap;gap:0.5rem;align-items:center;padding-top:0.25rem;">
            <input
              type="text"
              class="mwap-input"
              placeholder="Profile name"
              style="flex:1 1 150px;"
              bind:value={newViewerName}
              maxlength={40}
            />
            <select
              class="mwap-input"
              style="width:auto;"
              bind:value={newViewerMovieRating}
              aria-label="Max movie rating"
            >
              {#each MOVIE_RATINGS as mr (mr)}
                <option value={mr}>{mr ? `Movies: ${mr}` : 'Movies: Any'}</option>
              {/each}
            </select>
            <select
              class="mwap-input"
              style="width:auto;"
              bind:value={newViewerTVRating}
              aria-label="Max TV rating"
            >
              {#each TV_RATINGS as tr (tr)}
                <option value={tr}>{tr ? `TV: ${tr}` : 'TV: Any'}</option>
              {/each}
            </select>
            <div style="display:inline-flex;gap:0.25rem;align-items:center;">
              {#each VIEWER_COLORS as col (col)}
                <button
                  type="button"
                  aria-label={`Color ${col}`}
                  style="width:22px;height:22px;border-radius:999px;background:{col};border:2px solid {newViewerColor === col ? '#ffffff' : 'transparent'};cursor:pointer;padding:0;"
                  onclick={() => (newViewerColor = col)}
                ></button>
              {/each}
            </div>
            <button type="submit" class="mwap-btn mwap-btn-primary" disabled={viewerBusy || !newViewerName.trim()}>
              + Add Profile
            </button>
          </form>
        {/if}
      </div>

      <div class="mwap-card" style="padding:1rem;display:flex;flex-direction:column;gap:0.7rem;">
        <div style="display:flex;justify-content:space-between;align-items:center;gap:0.6rem;flex-wrap:wrap;">
          <div>
            <strong style="font-size:0.95rem;">Intro, Credits &amp; Post-Credit Scene Detection</strong>
            <div style="font-size:0.8rem;color:var(--text-muted);margin-top:0.15rem;">
              {#if markerStats}
                {markerStats.analyzed_count}/{markerStats.total_items} analyzed · {markerStats.intros_count} intros · {markerStats.credits_count} credits · {markerStats.post_credit_count} post-credit scenes
              {:else}
                Detect chapters, TV intros, end credits, and post-credit scenes locally.
              {/if}
            </div>
          </div>
          <div style="display:flex;gap:0.45rem;flex-wrap:wrap;">
            {#if markerStats?.status?.running || mediaStore.markerScan?.running}
              <button type="button" class="mwap-btn" disabled={markerBusy} onclick={() => void stopMarkerScan()}>
                Stop Scan
              </button>
            {:else}
              <button
                type="button"
                class="mwap-btn mwap-btn-primary"
                disabled={markerBusy}
                onclick={() => void startMarkerScan(false)}
              >
                Scan Intros, Credits &amp; Post-Credits
              </button>
            {/if}
          </div>
        </div>
        {#if (markerStats?.status?.running || mediaStore.markerScan?.running)}
          {@const st = mediaStore.markerScan?.running ? mediaStore.markerScan : markerStats?.status}
          {#if st}
            {@const pct = st.total > 0 ? Math.min(100, Math.round((st.scanned / st.total) * 100)) : 5}
            <div style="display:flex;flex-direction:column;gap:0.25rem;">
              <div style="display:flex;justify-content:space-between;font-size:0.78rem;color:var(--text-muted);">
                <span>Scanning {st.current_item || 'library'}…</span>
                <span>{st.scanned}/{st.total} ({pct}%)</span>
              </div>
              <div class="progress-track">
                <div class="progress-fill" style="width:{pct}%;"></div>
              </div>
            </div>
          {/if}
        {/if}
      </div>

      <RemoteButtonsModal inline={true} />

      <div class="mwap-card" style="padding:1rem;display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:0.75rem;">
        <div>
          <strong style="font-size:0.95rem;">10-Foot TV Mode &amp; Device Linking</strong>
          <p style="margin:0.2rem 0 0;font-size:0.84rem;color:var(--text-muted);">
            Generate a unified 4-digit code to install an auto-linked TV app or pair an existing TV.
          </p>
        </div>
        <div style="display:flex;gap:0.5rem;flex-wrap:wrap;">
          <a href="/link" class="mwap-btn mwap-btn-primary">Link TV &amp; App Code</a>
          <a href="/tv" class="mwap-btn">Open /tv Mode</a>
        </div>
      </div>
    </div>
  {:else}
    <ConnectedAiPanel />
  {/if}
</section>
