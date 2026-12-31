<script lang="ts">
  import QRCode from 'qrcode';
  import { apiFetch } from '@mwap/ui';
  import type { TVDevice } from '$lib/media.svelte';

  interface AppDownloadCodeView {
    id: string;
    status: string;
    failed_attempts: number;
    expires_at: string;
    created_at: string;
  }

  let origin = $state('');

  // Unified 4-Digit Code (Download Auto-Linked APK OR Link an Already-Installed TV)
  let deviceNameInput = $state('');
  let mintingCode = $state(false);
  let activePlainCode = $state('');
  let activeCodeExpires = $state('');
  let codeList = $state<AppDownloadCodeView[]>([]);
  let codeError = $state('');
  let qrCells = $state<{ x: number; y: number }[]>([]);
  let qrSize = $state(0);

  // Paired TVs
  let devices = $state<TVDevice[]>([]);

  const appPageUrl = $derived(origin ? `${origin}/app` : '/app');

  function buildQR(url: string) {
    try {
      const qr = QRCode.create(url, { errorCorrectionLevel: 'M' });
      const size = qr.modules.size;
      const cells: { x: number; y: number }[] = [];
      for (let y = 0; y < size; y++) {
        for (let x = 0; x < size; x++) {
          if (qr.modules.get(x, y)) cells.push({ x, y });
        }
      }
      qrSize = size;
      qrCells = cells;
    } catch {
      qrSize = 0;
      qrCells = [];
    }
  }

  async function loadCodes() {
    try {
      const res = await apiFetch<{ codes: AppDownloadCodeView[] }>('/api/app/codes');
      codeList = res.codes || [];
    } catch {
      codeList = [];
    }
  }

  async function generateLinkCode(e?: SubmitEvent) {
    e?.preventDefault();
    mintingCode = true;
    codeError = '';
    try {
      const res = await apiFetch<{ id: string; code: string; expires_at: string }>('/api/app/codes', {
        method: 'POST',
        body: JSON.stringify({
          device_name: deviceNameInput.trim() || 'Living Room TV'
        })
      });
      activePlainCode = res.code;
      activeCodeExpires = res.expires_at;
      await loadCodes();
    } catch (err) {
      codeError = err instanceof Error ? err.message : 'Failed to generate 4-digit code';
    } finally {
      mintingCode = false;
    }
  }

  async function revokeDownloadCode(id: string) {
    try {
      await apiFetch(`/api/app/codes/${encodeURIComponent(id)}`, { method: 'DELETE' });
      await loadCodes();
    } catch {
      // ignore
    }
  }

  async function loadDevices() {
    try {
      const res = await apiFetch<{ devices: TVDevice[] }>('/api/tv/devices');
      devices = res.devices || [];
    } catch {
      devices = [];
    }
  }

  async function revokeDevice(id: string) {
    try {
      await apiFetch(`/api/tv/devices/${encodeURIComponent(id)}`, { method: 'DELETE' });
      await loadDevices();
    } catch {
      // ignore
    }
  }

  $effect(() => {
    origin = window.location.origin;
    buildQR(`${window.location.origin}/app`);
    void Promise.all([loadCodes(), loadDevices()]);
  });
</script>

<svelte:head>
  <title>Link TV &amp; Install App — Media</title>
</svelte:head>

<section class="media-page" style="max-width:960px;">
  <header class="media-header">
    <div>
      <h1>Link TV &amp; Google TV App</h1>
      <p class="media-subtitle">
        One 4-digit code downloads the pre-linked Google TV app (auto-connects on install) or links an already-installed TV.
      </p>
    </div>
    <a href="/tv" class="mwap-btn">Preview 10-Foot /tv Mode</a>
  </header>

  <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(310px,1fr));gap:1rem;align-items:start;">
    <!-- Unified 4-Digit Code Card -->
    <article class="mwap-card" style="padding:1.25rem;display:flex;flex-direction:column;gap:0.95rem;">
      <div>
        <div style="display:flex;justify-content:space-between;align-items:center;gap:0.5rem;flex-wrap:wrap;">
          <h2 style="margin:0;font-size:1.12rem;">TV Link &amp; App Code (4-Digit)</h2>
          <span class="status-pill info">10-Min · Single-Use</span>
        </div>
        <p style="margin:0.35rem 0 0;font-size:0.86rem;color:var(--text-muted);line-height:1.45;">
          Generate a 4-digit code, then enter it at <strong>{appPageUrl}</strong> to download an auto-linked Google TV APK — or type it directly on an already-installed TV to connect immediately.
        </p>
      </div>

      <form style="display:grid;gap:0.65rem;" onsubmit={generateLinkCode}>
        <div style="display:flex;flex-direction:column;gap:0.3rem;">
          <label for="link-tv-name" style="font-size:0.82rem;font-weight:600;">TV Name (Optional)</label>
          <input
            id="link-tv-name"
            class="mwap-input"
            placeholder="Living Room Chromecast"
            bind:value={deviceNameInput}
          />
        </div>

        <div style="display:flex;gap:0.6rem;align-items:center;flex-wrap:wrap;">
          <button
            type="submit"
            class="mwap-btn mwap-btn-primary"
            disabled={mintingCode}
          >
            {mintingCode ? 'Generating…' : 'Generate 4-Digit Code'}
          </button>
          <a href="/app" class="mwap-btn">Open /app Page</a>
        </div>
      </form>

      {#if activePlainCode}
        <div
          style="padding:1rem;border-radius:14px;background:var(--accent-soft);border:1px solid var(--accent);text-align:center;display:grid;gap:0.35rem;"
        >
          <span style="font-size:0.74rem;text-transform:uppercase;letter-spacing:0.06em;color:var(--text-muted);font-weight:700;">
            Enter at {appPageUrl} or on your TV
          </span>
          <strong style="font-size:2.5rem;letter-spacing:0.28em;font-family:ui-monospace,monospace;">
            {activePlainCode}
          </strong>
          <span style="font-size:0.76rem;color:var(--text-muted);">
            Expires at {new Date(activeCodeExpires).toLocaleTimeString()} · APK auto-connects when installed
          </span>
        </div>
      {/if}

      {#if codeError}
        <div style="color:#dc2626;font-size:0.84rem;">{codeError}</div>
      {/if}

      {#if qrSize > 0}
        <div style="display:flex;align-items:center;gap:0.9rem;padding-top:0.2rem;">
          <div style="background:#fff;padding:0.45rem;border-radius:10px;border:1px solid var(--border);display:inline-flex;flex-shrink:0;">
            <svg
              viewBox="0 0 {qrSize} {qrSize}"
              width="92"
              height="92"
              role="img"
              aria-label="QR code to open /app download page"
              shape-rendering="crispEdges"
            >
              <rect width={qrSize} height={qrSize} fill="#ffffff" />
              {#each qrCells as c (`${c.x}-${c.y}`)}
                <rect x={c.x} y={c.y} width="1" height="1" fill="#0f172a" />
              {/each}
            </svg>
          </div>
          <div style="font-size:0.8rem;color:var(--text-muted);line-height:1.45;">
            Scan or open <code>/app</code> on your TV, enter the 4-digit code, and install <code>media-tv-latest.apk</code>. Your server URL &amp; link code are embedded inside the APK so it signs in automatically on first launch.
          </div>
        </div>
      {/if}

      {#if codeList.length > 0}
        <div style="display:flex;flex-direction:column;gap:0.4rem;border-top:1px solid var(--border);padding-top:0.75rem;">
          <strong style="font-size:0.82rem;color:var(--text-muted);">Recent Codes</strong>
          {#each codeList.slice(0, 5) as c (c.id)}
            <div style="display:flex;justify-content:space-between;align-items:center;gap:0.5rem;font-size:0.8rem;">
              <span>
                <span class="status-pill {c.status === 'active' ? 'ok' : c.status === 'used' ? 'info' : 'muted'}">
                  {c.status}
                </span>
                <span style="color:var(--text-muted);margin-left:0.35rem;">
                  {new Date(c.created_at).toLocaleTimeString()}
                </span>
              </span>
              {#if c.status === 'active'}
                <button
                  type="button"
                  style="background:none;border:0;color:var(--accent);cursor:pointer;font-size:0.78rem;padding:0;"
                  onclick={() => void revokeDownloadCode(c.id)}
                >
                  Revoke
                </button>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    </article>

    <!-- Paired TVs Management Card -->
    <article class="mwap-card" style="padding:1.25rem;display:flex;flex-direction:column;gap:0.85rem;">
      <div style="display:flex;justify-content:space-between;align-items:center;gap:0.5rem;">
        <h2 style="margin:0;font-size:1.12rem;">Paired TVs</h2>
        <span class="status-pill muted">{devices.filter((d) => !d.revoked_at).length} active</span>
      </div>
      <p style="margin:0;font-size:0.84rem;color:var(--text-muted);line-height:1.45;">
        Every TV installed with your 4-digit code appears here automatically. Revoke access anytime.
      </p>

      {#if devices.length === 0}
        <span style="font-size:0.84rem;color:var(--text-muted);">No paired TVs yet.</span>
      {:else}
        <div style="display:flex;flex-direction:column;gap:0.55rem;">
          {#each devices as dev (dev.id)}
            <div
              style="border:1px solid var(--border);border-radius:10px;padding:0.65rem 0.8rem;display:flex;justify-content:space-between;align-items:center;gap:0.5rem;flex-wrap:wrap;"
            >
              <div>
                <strong style="font-size:0.9rem;">{dev.device_name}</strong>
                <div style="font-size:0.74rem;color:var(--text-muted);">
                  {dev.last_seen_at ? `Active ${new Date(dev.last_seen_at).toLocaleString()}` : `Paired ${new Date(dev.created_at).toLocaleDateString()}`}
                </div>
              </div>
              {#if !dev.revoked_at}
                <button
                  type="button"
                  class="mwap-btn"
                  style="padding:0.25rem 0.65rem;min-height:30px;font-size:0.78rem;"
                  onclick={() => void revokeDevice(dev.id)}
                >
                  Revoke
                </button>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
    </article>
  </div>
</section>
