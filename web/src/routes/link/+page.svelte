<script lang="ts">
  import QRCode from 'qrcode';
  import { apiFetch } from '@mwap/ui';
  import { mediaStore, type TVDevice } from '$lib/media.svelte';

  interface AppDownloadCodeView {
    id: string;
    status: string;
    failed_attempts: number;
    expires_at: string;
    created_at: string;
  }

  interface ADBStatus {
    adb_available: boolean;
    key_dir: string;
    keypair_exists: boolean;
  }

  interface ADBPushJob {
    id: string;
    target: string;
    stage: string;
    message: string;
    output?: string;
    updated_at: string;
  }

  let origin = $state('');

  // Card 1: 4-Digit TV App Download Code
  let mintingCode = $state(false);
  let activePlainCode = $state('');
  let activeCodeExpires = $state('');
  let codeList = $state<AppDownloadCodeView[]>([]);
  let codeError = $state('');
  let qrCells = $state<{ x: number; y: number }[]>([]);
  let qrSize = $state(0);

  // Card 2: 6-Char TV Device Pairing
  let pairCodeInput = $state('');
  let pairDeviceName = $state('');
  let pairBusy = $state(false);
  let pairFeedback = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);
  let devices = $state<TVDevice[]>([]);

  // Card 3 (Admin-Only): 1-Click LAN ADB Push
  let adbStatus = $state<ADBStatus | null>(null);
  let adbTarget = $state('');
  let adbPushing = $state(false);
  let adbJob = $state<ADBPushJob | null>(null);
  let adbError = $state('');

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

  async function generateDownloadCode() {
    mintingCode = true;
    codeError = '';
    try {
      const res = await apiFetch<{ id: string; code: string; expires_at: string }>('/api/app/codes', {
        method: 'POST'
      });
      activePlainCode = res.code;
      activeCodeExpires = res.expires_at;
      await loadCodes();
    } catch (e) {
      codeError = e instanceof Error ? e.message : 'Failed to generate download code';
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

  function formatPairCodeInput(raw: string): string {
    const clean = raw.toUpperCase().replace(/[^A-Z0-9]/g, '').slice(0, 6);
    if (clean.length > 3) return `${clean.slice(0, 3)}-${clean.slice(3)}`;
    return clean;
  }

  async function approveTVPair(e: SubmitEvent) {
    e.preventDefault();
    pairBusy = true;
    pairFeedback = null;
    try {
      const res = await apiFetch<{ ok: boolean; device: TVDevice }>('/api/tv/pair/approve', {
        method: 'POST',
        body: JSON.stringify({
          code: pairCodeInput.trim().toUpperCase(),
          device_name: pairDeviceName.trim()
        })
      });
      pairCodeInput = '';
      pairDeviceName = '';
      pairFeedback = {
        tone: 'ok',
        text: `Linked "${res.device.device_name}"! Your TV will sign in automatically within seconds.`
      };
      await loadDevices();
    } catch (err) {
      pairFeedback = {
        tone: 'danger',
        text: err instanceof Error ? err.message : 'Failed to approve pairing code'
      };
    } finally {
      pairBusy = false;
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

  async function loadADBStatus() {
    if (!mediaStore.isAdmin) return;
    try {
      adbStatus = await apiFetch<ADBStatus>('/api/admin/adb/status');
    } catch {
      adbStatus = null;
    }
  }

  async function startADBPush(e: SubmitEvent) {
    e.preventDefault();
    adbPushing = true;
    adbError = '';
    try {
      const res = await apiFetch<{ job: ADBPushJob }>('/api/admin/adb/push', {
        method: 'POST',
        body: JSON.stringify({ target: adbTarget.trim() })
      });
      adbJob = res.job;
    } catch (err) {
      adbError = err instanceof Error ? err.message : 'ADB push failed to start';
    } finally {
      adbPushing = false;
    }
  }

  $effect(() => {
    origin = window.location.origin;
    buildQR(`${window.location.origin}/app`);
    void Promise.all([loadCodes(), loadDevices(), loadADBStatus()]);

    const unsub = mediaStore.subscribe((type, data) => {
      if (type === 'adb.push_updated' && data && typeof data === 'object') {
        const job = data as ADBPushJob;
        if (!adbJob || adbJob.id === job.id) {
          adbJob = job;
        }
      }
    });
    return unsub;
  });
</script>

<svelte:head>
  <title>Link TV &amp; Install App — Media</title>
</svelte:head>

<section class="media-page" style="max-width:1040px;">
  <header class="media-header">
    <div>
      <h1>Link TV &amp; Google TV App</h1>
      <p class="media-subtitle">
        Generate a single-use 4-digit APK download code for <code>/app</code>, pair a TV with its 6-character code, or push directly over LAN ADB.
      </p>
    </div>
    <a href="/tv" class="mwap-btn">Preview 10-Foot /tv Mode</a>
  </header>

  <!-- Clean 2-Card Primary Layout -->
  <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(320px,1fr));gap:1rem;align-items:start;">
    <!-- Card 1: TV App Download Code (4-digit) -->
    <article class="mwap-card" style="padding:1.25rem;display:flex;flex-direction:column;gap:0.9rem;">
      <div>
        <div style="display:flex;justify-content:space-between;align-items:center;gap:0.5rem;">
          <h2 style="margin:0;font-size:1.1rem;">TV App Download Code (4-Digit)</h2>
          <span class="status-pill info">10-Min · Single-Use</span>
        </div>
        <p style="margin:0.35rem 0 0;font-size:0.86rem;color:var(--text-muted);">
          Open <strong>{appPageUrl}</strong> in Chromecast <em>Downloader</em> or your TV browser and enter a 4-digit code to download the signed Google TV APK securely (never exposed publicly).
        </p>
      </div>

      {#if activePlainCode}
        <div
          style="padding:1rem;border-radius:14px;background:var(--accent-soft);border:1px solid var(--accent);text-align:center;display:grid;gap:0.3rem;"
        >
          <span style="font-size:0.74rem;text-transform:uppercase;letter-spacing:0.06em;color:var(--text-muted);font-weight:700;">
            Enter on {appPageUrl}
          </span>
          <strong style="font-size:2.4rem;letter-spacing:0.28em;font-family:ui-monospace,monospace;">
            {activePlainCode}
          </strong>
          <span style="font-size:0.76rem;color:var(--text-muted);">
            Expires at {new Date(activeCodeExpires).toLocaleTimeString()} · Invalidates after 5 wrong guesses
          </span>
        </div>
      {/if}

      {#if codeError}
        <div style="color:#dc2626;font-size:0.84rem;">{codeError}</div>
      {/if}

      <div style="display:flex;gap:0.65rem;align-items:center;flex-wrap:wrap;">
        <button
          type="button"
          class="mwap-btn mwap-btn-primary"
          disabled={mintingCode}
          onclick={() => void generateDownloadCode()}
        >
          {mintingCode ? 'Generating…' : 'Generate 4-Digit Download Code'}
        </button>
        <a href="/app" class="mwap-btn">Open /app Page</a>
      </div>

      {#if qrSize > 0}
        <div style="display:flex;align-items:center;gap:0.9rem;padding-top:0.25rem;">
          <div style="background:#fff;padding:0.45rem;border-radius:10px;border:1px solid var(--border);display:inline-flex;">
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
            Scan to open <code>/app</code>, enter the 4-digit code above, and install <code>media-tv-latest.apk</code>. Future updates auto-authenticate via your paired TV token.
          </div>
        </div>
      {/if}

      {#if codeList.length > 0}
        <div style="display:flex;flex-direction:column;gap:0.4rem;border-top:1px solid var(--border);padding-top:0.75rem;">
          <strong style="font-size:0.82rem;color:var(--text-muted);">Recent Download Codes</strong>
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

    <!-- Card 2: Pair TV Device (6-char) -->
    <article class="mwap-card" style="padding:1.25rem;display:flex;flex-direction:column;gap:0.9rem;">
      <div>
        <h2 style="margin:0;font-size:1.1rem;">Pair TV Device (6-Char)</h2>
        <p style="margin:0.35rem 0 0;font-size:0.86rem;color:var(--text-muted);">
          Enter the 6-character code shown on your TV screen after launching the Media app (or <code>/tv</code>).
        </p>
      </div>

      <form style="display:grid;gap:0.65rem;" onsubmit={approveTVPair}>
        <div style="display:flex;flex-direction:column;gap:0.3rem;">
          <label for="link-tv-code" style="font-size:0.82rem;font-weight:600;">6-Character TV Code</label>
          <input
            id="link-tv-code"
            class="mwap-input"
            required
            maxlength={7}
            spellcheck={false}
            autocomplete="off"
            autocapitalize="characters"
            placeholder="ABC-DEF"
            value={pairCodeInput}
            oninput={(e) => {
              const formatted = formatPairCodeInput((e.currentTarget as HTMLInputElement).value);
              pairCodeInput = formatted;
              (e.currentTarget as HTMLInputElement).value = formatted;
            }}
            style="font-size:1.25rem;letter-spacing:0.2em;text-transform:uppercase;font-weight:700;"
          />
        </div>
        <div style="display:flex;flex-direction:column;gap:0.3rem;">
          <label for="link-tv-name" style="font-size:0.82rem;font-weight:600;">TV Name (Optional)</label>
          <input
            id="link-tv-name"
            class="mwap-input"
            placeholder="Living Room Chromecast"
            bind:value={pairDeviceName}
          />
        </div>

        {#if pairFeedback}
          <div
            class="mwap-card"
            style="padding:0.6rem 0.75rem;border-color:{pairFeedback.tone === 'ok' ? '#16a34a' : '#dc2626'};font-size:0.84rem;"
          >
            {pairFeedback.text}
          </div>
        {/if}

        <div>
          <button type="submit" class="mwap-btn mwap-btn-primary" disabled={pairBusy}>
            {pairBusy ? 'Pairing…' : 'Approve & Pair TV'}
          </button>
        </div>
      </form>

      <div style="display:flex;flex-direction:column;gap:0.5rem;border-top:1px solid var(--border);padding-top:0.75rem;">
        <div style="display:flex;justify-content:space-between;align-items:center;">
          <strong style="font-size:0.84rem;">Paired TVs</strong>
          <span class="status-pill muted">{devices.filter((d) => !d.revoked_at).length} active</span>
        </div>
        {#if devices.length === 0}
          <span style="font-size:0.82rem;color:var(--text-muted);">No paired TVs yet.</span>
        {:else}
          {#each devices as dev (dev.id)}
            <div
              style="border:1px solid var(--border);border-radius:10px;padding:0.6rem 0.75rem;display:flex;justify-content:space-between;align-items:center;gap:0.5rem;flex-wrap:wrap;"
            >
              <div>
                <strong style="font-size:0.88rem;">{dev.device_name}</strong>
                <div style="font-size:0.74rem;color:var(--text-muted);">
                  {dev.last_seen_at ? `Active ${new Date(dev.last_seen_at).toLocaleString()}` : `Paired ${new Date(dev.created_at).toLocaleDateString()}`}
                </div>
              </div>
              {#if !dev.revoked_at}
                <button type="button" class="mwap-btn" style="padding:0.25rem 0.6rem;min-height:30px;font-size:0.78rem;" onclick={() => void revokeDevice(dev.id)}>
                  Revoke
                </button>
              {/if}
            </div>
          {/each}
        {/if}
      </div>
    </article>
  </div>

  <!-- Admin-Only 1-Click LAN ADB Push -->
  {#if mediaStore.isAdmin}
    <article class="mwap-card" style="padding:1.25rem;display:flex;flex-direction:column;gap:0.85rem;">
      <div style="display:flex;flex-wrap:wrap;justify-content:space-between;align-items:center;gap:0.5rem;">
        <div>
          <h2 style="margin:0;font-size:1.1rem;">Admin: Push APK to Chromecast (LAN ADB)</h2>
          <p style="margin:0.25rem 0 0;font-size:0.85rem;color:var(--text-muted);">
            Install or update <code>media-tv-latest.apk</code> directly from this server over your private LAN. Strictly restricted to RFC1918 private LAN IPs.
          </p>
        </div>
        {#if adbStatus}
          <div style="display:flex;gap:0.4rem;flex-wrap:wrap;">
            <span class="status-pill {adbStatus.adb_available ? 'ok' : 'warn'}">
              {adbStatus.adb_available ? 'ADB Ready' : 'ADB Unavailable'}
            </span>
            <span class="status-pill {adbStatus.keypair_exists ? 'ok' : 'muted'}">
              {adbStatus.keypair_exists ? 'RSA Key Persisted' : 'First-Run Key'}
            </span>
          </div>
        {/if}
      </div>

      <form style="display:flex;flex-wrap:wrap;gap:0.6rem;align-items:center;" onsubmit={startADBPush}>
        <input
          class="mwap-input"
          style="flex:1;min-width:220px;"
          required
          placeholder="<private-lan-ip>:5555"
          bind:value={adbTarget}
          aria-label="Chromecast private LAN IP and port"
        />
        <button
          type="submit"
          class="mwap-btn mwap-btn-primary"
          disabled={adbPushing || (adbStatus !== null && !adbStatus.adb_available)}
        >
          {adbPushing ? 'Starting…' : 'Push & Install APK'}
        </button>
      </form>

      {#if adbError}
        <div style="color:#dc2626;font-size:0.85rem;">{adbError}</div>
      {/if}

      {#if adbJob}
        <div
          class="mwap-card"
          style="padding:0.85rem 1rem;border-color:{adbJob.stage === 'installed' ? '#16a34a' : adbJob.stage === 'failed' ? '#dc2626' : 'var(--accent)'};display:flex;flex-direction:column;gap:0.35rem;"
        >
          <div style="display:flex;justify-content:space-between;align-items:center;gap:0.5rem;">
            <strong>{adbJob.target}</strong>
            <span
              class="status-pill {adbJob.stage === 'installed' ? 'ok' : adbJob.stage === 'failed' ? 'danger' : 'info'}"
            >
              {adbJob.stage}
            </span>
          </div>
          <div style="font-size:0.88rem;">{adbJob.message}</div>
          {#if adbJob.output}
            <div class="code-block">{adbJob.output}</div>
          {/if}
        </div>
      {/if}
    </article>
  {/if}
</section>
