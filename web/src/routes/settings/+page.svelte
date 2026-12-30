<script lang="ts">
  import {
    apiFetch,
    ConnectedAiPanel,
    ProfileSettingsPanel,
    ThemePicker,
    type ProfileSettingsTab
  } from '@mwap/ui';
  import { mediaStore, type NewznabIndexer, type SettingView } from '$lib/media.svelte';

  interface TestResult {
    service: string;
    configured: boolean;
    ok: boolean;
    message: string;
  }

  let settings = $state<SettingView[]>([]);
  let isAdmin = $state(false);
  let draftValues = $state<Record<string, string>>({});
  let saving = $state(false);
  let testing = $state(false);
  let saveMsg = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);
  let testResults = $state<TestResult[]>([]);

  // Newznab Usenet Indexers CRUD
  let indexers = $state<NewznabIndexer[]>([]);
  let idxName = $state('');
  let idxUrl = $state('');
  let idxKey = $state('');
  let idxCats = $state('2000,5000');
  let idxPrio = $state(50);
  let idxMsg = $state('');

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
      saveMsg = { tone: 'ok', text: 'Encrypted integration overrides saved.' };
    } catch (err) {
      saveMsg = {
        tone: 'danger',
        text: err instanceof Error ? err.message : 'Failed to save integrations'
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
      saveMsg = { tone: 'danger', text: err instanceof Error ? err.message : 'Connection test failed' };
    } finally {
      testing = false;
    }
  }

  async function loadIndexers() {
    try {
      const res = await apiFetch<{ indexers: NewznabIndexer[] }>('/api/settings/newznab');
      indexers = res.indexers || [];
    } catch {
      indexers = [];
    }
  }

  async function addIndexer(e: SubmitEvent) {
    e.preventDefault();
    idxMsg = '';
    try {
      const res = await apiFetch<{ indexers: NewznabIndexer[] }>('/api/settings/newznab', {
        method: 'POST',
        body: JSON.stringify({
          name: idxName.trim(),
          base_url: idxUrl.trim(),
          api_key: idxKey.trim(),
          categories: idxCats.trim() || '2000,5000',
          priority: Number(idxPrio) || 50,
          enabled: true
        })
      });
      indexers = res.indexers || [];
      idxName = '';
      idxUrl = '';
      idxKey = '';
      idxMsg = 'Saved encrypted Newznab indexer.';
    } catch (err) {
      idxMsg = err instanceof Error ? err.message : 'Failed to save indexer';
    }
  }

  async function removeIndexer(id: string) {
    const res = await apiFetch<{ indexers: NewznabIndexer[] }>(
      `/api/settings/newznab/${encodeURIComponent(id)}`,
      { method: 'DELETE' }
    );
    indexers = res.indexers || [];
  }

  $effect(() => {
    void Promise.all([loadIntegrations(), loadIndexers()]);
  });

  const extraTabs = $derived<ProfileSettingsTab[]>([
    { id: 'integrations', label: 'Integrations', icon: 'plug', content: integrationsTab },
    { id: 'appearance', label: 'Appearance', icon: 'palette', content: appearanceTab },
    { id: 'mcp', label: 'Connected AI & MCP', icon: 'sliders', content: mcpTab },
    { id: 'notifications', label: 'Notifications', icon: 'bell', content: notificationsTab }
  ]);
</script>

<svelte:head>
  <title>Settings — Media</title>
</svelte:head>

{#snippet integrationsTab()}
  <div style="display:flex;flex-direction:column;gap:1rem;">
    <div style="display:flex;justify-content:space-between;align-items:flex-start;flex-wrap:wrap;gap:0.75rem;">
      <div>
        <h2 style="margin:0 0 0.25rem;font-size:1.1rem;">Media Stack Integrations</h2>
        <p style="margin:0;color:var(--text-muted);font-size:0.88rem;">
          Values fall back automatically to environment variables. Admin overrides saved here are encrypted at rest with AES-256-GCM in PostgreSQL.
        </p>
      </div>
      {#if isAdmin}
        <button type="button" class="mwap-btn" disabled={testing} onclick={() => void runConnectionTests()}>
          {testing ? 'Testing…' : 'Test Connections'}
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
                {tr.ok ? 'Connected' : tr.configured ? 'Error' : 'Unset'}
              </span>
            </div>
            <span style="font-size:0.78rem;color:var(--text-muted);">{tr.message}</span>
          </div>
        {/each}
      </div>
    {/if}

    <form style="display:flex;flex-direction:column;gap:1.1rem;" onsubmit={saveIntegrations}>
      {#each groupedSettings as [groupName, items] (groupName)}
        <fieldset style="border:1px solid var(--border);border-radius:12px;padding:0.95rem;margin:0;display:grid;gap:0.75rem;">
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
          Sign in with an admin account to update integration keys or run live connection tests.
        </p>
      {/if}
    </form>

    <div class="mwap-card" style="padding:1rem;display:flex;flex-direction:column;gap:0.75rem;">
      <div>
        <h3 style="margin:0 0 0.2rem;font-size:1rem;">Newznab Usenet Indexers (Zero Torrents)</h3>
        <p style="margin:0;font-size:0.84rem;color:var(--text-muted);">
          Indexers load from <code>MEDIA_NEWZNAB_INDEXERS_JSON</code> and AES-256-GCM encrypted DB records below.
        </p>
      </div>
      {#if idxMsg}
        <div style="font-size:0.84rem;color:var(--accent);">{idxMsg}</div>
      {/if}
      {#if indexers.length > 0}
        <div style="display:flex;flex-direction:column;gap:0.45rem;">
          {#each indexers as ix (ix.id)}
            <div style="border:1px solid var(--border);border-radius:10px;padding:0.65rem 0.8rem;display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:0.5rem;">
              <div>
                <strong>{ix.name}</strong>
                <span class="status-pill {ix.source === 'db' ? 'info' : 'ok'}" style="margin-left:0.4rem;">{ix.source || 'db'}</span>
                <div style="font-size:0.78rem;color:var(--text-muted);">{ix.base_url} · cats {ix.categories} · key {ix.api_key_mask || 'saved'}</div>
              </div>
              {#if isAdmin && ix.source === 'db'}
                <button type="button" class="mwap-btn" onclick={() => void removeIndexer(ix.id)}>Remove</button>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
      {#if isAdmin}
        <form style="display:grid;grid-template-columns:repeat(auto-fit,minmax(170px,1fr));gap:0.55rem;" onsubmit={addIndexer}>
          <input class="mwap-input" required placeholder="Indexer Name (e.g. NZBgeek)" bind:value={idxName} />
          <input class="mwap-input" required placeholder="https://api.indexer.example" bind:value={idxUrl} />
          <input class="mwap-input" required type="password" placeholder="Newznab API Key" bind:value={idxKey} />
          <input class="mwap-input" placeholder="Categories (2000,5000)" bind:value={idxCats} />
          <button type="submit" class="mwap-btn mwap-btn-primary">Add Indexer</button>
        </form>
      {/if}
    </div>
  </div>
{/snippet}

{#snippet appearanceTab()}
  <div style="display:flex;flex-direction:column;gap:0.9rem;">
    <h2 style="margin:0;font-size:1.1rem;">Cinema UI, Trailers &amp; TV Devices</h2>
    <ThemePicker />

    <div class="mwap-card" style="padding:1rem;display:flex;flex-direction:column;gap:0.75rem;">
      <div>
        <strong style="font-size:0.95rem;">Trailer Auto-Play &amp; Grid Density (Synced to /tv &amp; Web/PWA)</strong>
        <p style="margin:0.2rem 0 0;font-size:0.84rem;color:var(--text-muted);">
          Stream YouTube trailers automatically in the 1/3 preview pane after dwelling on any tile (zero downloaded trailer files).
        </p>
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

      <div style="display:flex;flex-wrap:wrap;gap:1.25rem;align-items:center;">
        <label style="display:flex;align-items:center;gap:0.5rem;font-size:0.86rem;">
          <span>Auto-play delay (seconds):</span>
          <input
            type="number"
            class="mwap-input"
            min={1}
            max={30}
            style="width:76px;"
            value={mediaStore.uiPrefs.trailer_delay_sec}
            onchange={(e) => {
              const val = Math.min(30, Math.max(1, Number((e.currentTarget as HTMLInputElement).value) || 5));
              void mediaStore.saveUIPrefs({ trailer_delay_sec: val });
            }}
          />
        </label>

        <label style="display:flex;align-items:center;gap:0.5rem;font-size:0.86rem;">
          <span>Default grid columns (4–8):</span>
          <input
            type="number"
            class="mwap-input"
            min={4}
            max={8}
            style="width:76px;"
            value={mediaStore.uiPrefs.grid_columns}
            onchange={(e) => {
              const val = Math.min(8, Math.max(4, Number((e.currentTarget as HTMLInputElement).value) || 6));
              void mediaStore.saveUIPrefs({ grid_columns: val });
            }}
          />
        </label>
      </div>
    </div>

    <div class="mwap-card" style="padding:1rem;display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:0.75rem;">
      <div>
        <strong style="font-size:0.95rem;">10-Foot TV Mode &amp; Device Pairing</strong>
        <p style="margin:0.2rem 0 0;font-size:0.84rem;color:var(--text-muted);">
          Link a Chromecast / Google TV with a 6-character pairing code or revoke existing TV sessions.
        </p>
      </div>
      <div style="display:flex;gap:0.5rem;flex-wrap:wrap;">
        <a href="/link" class="mwap-btn mwap-btn-primary">Link TV, APK Code &amp; LAN ADB</a>
        <a href="/tv" class="mwap-btn">Open /tv Mode</a>
      </div>
    </div>
  </div>
{/snippet}

{#snippet mcpTab()}
  <ConnectedAiPanel />
{/snippet}

{#snippet notificationsTab()}
  <div style="display:flex;flex-direction:column;gap:0.5rem;">
    <h2 style="margin:0;font-size:1.1rem;">Notifications</h2>
    <p style="margin:0;color:var(--text-muted);font-size:0.9rem;">
      Real-time transcode job progress, library scan completions, and daily Gemini AI Media Audit alerts stream automatically over SSE.
    </p>
  </div>
{/snippet}

<section class="media-page">
  <ProfileSettingsPanel
    user={mediaStore.me?.user ?? null}
    me={mediaStore.me}
    {extraTabs}
    onUpdated={() => void mediaStore.refresh()}
  />
</section>
