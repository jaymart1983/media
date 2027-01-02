<script lang="ts">
  import { apiFetch } from '@mwap/ui';
  import type { TVDevice } from '$lib/media.svelte';

  let codeInput = $state('');
  let deviceName = $state('');
  let approving = $state(false);
  let feedback = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);
  let devices = $state<TVDevice[]>([]);
  let loading = $state(true);

  async function loadDevices() {
    loading = true;
    try {
      const res = await apiFetch<{ devices: TVDevice[] }>('/api/tv/devices');
      devices = res.devices || [];
    } catch {
      devices = [];
    } finally {
      loading = false;
    }
  }

  function formatPairCodeInput(raw: string): string {
    const clean = raw.toUpperCase().replace(/[^A-Z0-9]/g, '').slice(0, 6);
    if (clean.length > 3) return `${clean.slice(0, 3)}-${clean.slice(3)}`;
    return clean;
  }

  async function approveTV(e: SubmitEvent) {
    e.preventDefault();
    approving = true;
    feedback = null;
    try {
      const res = await apiFetch<{ ok: boolean; device: TVDevice }>('/api/tv/pair/approve', {
        method: 'POST',
        body: JSON.stringify({
          code: codeInput.trim().toUpperCase(),
          device_name: deviceName.trim()
        })
      });
      codeInput = '';
      deviceName = '';
      feedback = {
        tone: 'ok',
        text: `Paired "${res.device.device_name}"! Your TV will sign in automatically within seconds.`
      };
      await loadDevices();
    } catch (err) {
      feedback = {
        tone: 'danger',
        text: err instanceof Error ? err.message : 'Could not pair TV code'
      };
    } finally {
      approving = false;
    }
  }

  async function revokeDevice(id: string) {
    try {
      await apiFetch(`/api/tv/devices/${encodeURIComponent(id)}`, { method: 'DELETE' });
      await loadDevices();
    } catch (err) {
      feedback = {
        tone: 'danger',
        text: err instanceof Error ? err.message : 'Failed to revoke device'
      };
    }
  }

  $effect(() => {
    const urlCode = new URLSearchParams(window.location.search).get('code');
    if (urlCode) {
      codeInput = formatPairCodeInput(urlCode);
    }
    void loadDevices();
  });
</script>

<svelte:head>
  <title>Pair a TV — Media</title>
</svelte:head>

<section class="media-page" style="max-width:760px;">
  <header class="media-header">
    <div>
      <h1>Pair a TV Device</h1>
      <p class="media-subtitle">
        Enter the 6-character code displayed on your Google TV, Chromecast, or <code>/tv</code> screen to link it to your household account.
      </p>
    </div>
    <div style="display:flex;gap:0.5rem;flex-wrap:wrap;">
      <a href="/link" class="mwap-btn mwap-btn-primary">TV Download Code &amp; LAN ADB (/link)</a>
      <a href="/tv" class="mwap-btn">Open 10-Foot /tv View</a>
    </div>
  </header>

  <form class="mwap-card" style="padding:1.25rem;display:grid;gap:0.85rem;" onsubmit={approveTV}>
    <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(200px,1fr));gap:0.75rem;">
      <div style="display:flex;flex-direction:column;gap:0.35rem;">
        <label for="tv-code" style="font-size:0.84rem;font-weight:600;">6-Character TV Code</label>
        <input
          id="tv-code"
          class="mwap-input"
          required
          maxlength={7}
          spellcheck={false}
          autocomplete="off"
          autocapitalize="characters"
          placeholder="ABC-DEF"
          value={codeInput}
          oninput={(e) => {
            const formatted = formatPairCodeInput((e.currentTarget as HTMLInputElement).value);
            codeInput = formatted;
            (e.currentTarget as HTMLInputElement).value = formatted;
          }}
          style="font-size:1.35rem;letter-spacing:0.2em;text-transform:uppercase;font-weight:700;"
        />
      </div>
      <div style="display:flex;flex-direction:column;gap:0.35rem;">
        <label for="tv-name" style="font-size:0.84rem;font-weight:600;">Device Label (Optional)</label>
        <input
          id="tv-name"
          class="mwap-input"
          placeholder="Living Room Chromecast"
          bind:value={deviceName}
        />
      </div>
    </div>

    {#if feedback}
      <div
        class="mwap-card"
        style="padding:0.7rem 0.85rem;border-color:{feedback.tone === 'ok' ? '#16a34a' : '#dc2626'};"
      >
        {feedback.text}
      </div>
    {/if}

    <div>
      <button type="submit" class="mwap-btn mwap-btn-primary" disabled={approving}>
        {approving ? 'Approving…' : 'Approve & Link TV'}
      </button>
    </div>
  </form>

  <section class="mwap-card" style="padding:1.15rem;display:flex;flex-direction:column;gap:0.75rem;">
    <div style="display:flex;justify-content:space-between;align-items:center;">
      <h2 style="margin:0;font-size:1.05rem;">Paired TV Devices</h2>
      <span class="status-pill muted">{devices.filter((d) => !d.revoked_at).length} active</span>
    </div>

    {#if loading}
      <p style="margin:0;color:var(--text-muted);font-size:0.9rem;">Loading paired TVs…</p>
    {:else if devices.length === 0}
      <p style="margin:0;color:var(--text-muted);font-size:0.9rem;">
        No TVs paired yet. Open <code>/tv</code> on your TV or launch the Media Google TV app to get a pairing code.
      </p>
    {:else}
      <div style="display:flex;flex-direction:column;gap:0.55rem;">
        {#each devices as dev (dev.id)}
          <div
            style="border:var(--card-border);background:var(--surface-bg);backdrop-filter:blur(var(--surface-blur));border-radius:10px;padding:0.75rem 0.9rem;display:flex;justify-content:space-between;align-items:center;gap:0.75rem;flex-wrap:wrap;"
          >
            <div>
              <strong>{dev.device_name}</strong>
              <span class="status-pill {dev.revoked_at ? 'danger' : 'ok'}" style="margin-left:0.45rem;">
                {dev.revoked_at ? 'Revoked' : 'Paired'}
              </span>
              <div style="font-size:0.78rem;color:var(--text-muted);margin-top:0.2rem;">
                Added {new Date(dev.created_at).toLocaleDateString()}
                {#if dev.last_seen_at}
                  · Last active {new Date(dev.last_seen_at).toLocaleString()}
                {/if}
              </div>
            </div>
            {#if !dev.revoked_at}
              <button type="button" class="mwap-btn" onclick={() => void revokeDevice(dev.id)}>
                Revoke Access
              </button>
            {/if}
          </div>
        {/each}
      </div>
    {/if}
  </section>
</section>
