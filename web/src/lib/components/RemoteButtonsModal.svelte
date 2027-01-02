<script lang="ts">
  import { apiFetch } from '@mwap/ui';

  export interface InstalledTVAppOption {
    packageName: string;
    label: string;
    iconDataUrl?: string;
    preferred?: boolean;
  }

  export interface RemoteButtonEntry {
    key_code: number;
    scan_code?: number;
    key_name?: string;
    label: string;
    action: string;
    app_package?: string;
    app_label?: string;
  }

  interface BridgeAPI {
    isRemoteServiceEnabled?: () => boolean;
    isRemoteRemapperEnabled?: () => boolean;
    openAccessibilitySettings?: () => boolean;
    setRemoteCaptureMode?: (enabled: boolean) => boolean;
    setButtonMappings?: (json: string) => boolean;
    getRemoteButtonMappings?: () => string;
    getInstalledApps?: () => string;
    listInstalledApps?: () => string;
  }

  const MEDIA_TV_ACTIONS: { action: string; label: string }[] = [
    { action: 'tab:home', label: 'Media TV: Home' },
    { action: 'tab:tv', label: 'Media TV: TV Shows' },
    { action: 'tab:movies', label: 'Media TV: Movies' },
    { action: 'tab:discover', label: 'Media TV: Discover' },
    { action: 'tab:search', label: 'Media TV: Search' },
    { action: 'tab:for_you', label: 'Media TV: For You' },
    { action: 'device_settings', label: 'Device Settings (Android TV)' },
    { action: '', label: 'Unassigned / Pass Through to System' }
  ];

  // Pre-seeded common Android TV / Onn 4K Pro remote buttons
  const PRESEEDED_BUTTONS: RemoteButtonEntry[] = [
    { key_code: 291, key_name: 'KEYCODE_BUTTON_YOUTUBE', label: 'YouTube', action: '' },
    { key_code: 290, key_name: 'KEYCODE_BUTTON_NETFLIX', label: 'Netflix', action: '' },
    { key_code: 292, key_name: 'KEYCODE_BUTTON_DISNEY', label: 'Disney+', action: '' },
    { key_code: 293, key_name: 'KEYCODE_BUTTON_PRIME', label: 'Prime Video', action: '' },
    { key_code: 172, key_name: 'KEYCODE_GUIDE', label: 'Live TV / Guide', action: '' },
    { key_code: 170, key_name: 'KEYCODE_TV', label: 'Free TV / Live', action: '' },
    { key_code: 174, key_name: 'KEYCODE_BOOKMARK', label: 'Star / Magic / Bookmark', action: '' },
    { key_code: 165, key_name: 'KEYCODE_INFO', label: 'Info', action: '' },
    { key_code: 84, key_name: 'KEYCODE_SEARCH', label: 'Search', action: '' },
    { key_code: 183, key_name: 'KEYCODE_PROG_RED', label: 'Red Button', action: '' },
    { key_code: 184, key_name: 'KEYCODE_PROG_GREEN', label: 'Green Button', action: '' },
    { key_code: 185, key_name: 'KEYCODE_PROG_YELLOW', label: 'Yellow Button', action: '' },
    { key_code: 186, key_name: 'KEYCODE_PROG_BLUE', label: 'Blue Button', action: '' }
  ];

  let {
    tvToken = '',
    inline = false,
    installedApps = [],
    onClose,
    onMappingsSaved
  }: {
    tvToken?: string;
    inline?: boolean;
    installedApps?: InstalledTVAppOption[];
    onClose?: () => void;
    onMappingsSaved?: (mappings: RemoteButtonEntry[]) => void;
  } = $props();

  let savedMappings = $state<RemoteButtonEntry[]>([]);
  let deviceApps = $state<InstalledTVAppOption[]>([]);
  let serviceEnabled = $state(false);
  let hasNativeBridge = $state(false);
  let loading = $state(true);
  let saving = $state(false);
  let statusMsg = $state('');
  let highlightedKeyCode = $state<number | null>(null);

  // Action Picker modal state
  let pickerTarget = $state<RemoteButtonEntry | null>(null);
  // New unknown button detected modal state
  let unknownModal = $state<{
    keyCode: number;
    scanCode: number;
    keyName: string;
    label: string;
    action: string;
    appPackage: string;
    appLabel: string;
  } | null>(null);

  function getBridge(): BridgeAPI | undefined {
    if (typeof window === 'undefined') return undefined;
    return (window as unknown as { MediaTVBridge?: BridgeAPI }).MediaTVBridge;
  }

  async function fetchAuthJSON<T>(url: string, init?: globalThis.RequestInit): Promise<T> {
    if (!tvToken) {
      return apiFetch<T>(url, init);
    }
    const res = await fetch(url, {
      ...init,
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${tvToken}`,
        ...(init?.headers as Record<string, string> | undefined)
      }
    });
    if (!res.ok) {
      throw new Error(`HTTP ${res.status}`);
    }
    return res.json() as Promise<T>;
  }

  const mergedRows = $derived.by<RemoteButtonEntry[]>(() => {
    const byKey = new Map<number, RemoteButtonEntry>();
    for (const seed of PRESEEDED_BUTTONS) {
      byKey.set(seed.key_code, { ...seed });
    }
    for (const saved of savedMappings) {
      const existing = byKey.get(saved.key_code);
      byKey.set(saved.key_code, {
        key_code: saved.key_code,
        scan_code: saved.scan_code || existing?.scan_code || 0,
        key_name: saved.key_name || existing?.key_name || '',
        label: saved.label || existing?.label || `Button #${saved.key_code}`,
        action: saved.action || '',
        app_package: saved.app_package || '',
        app_label: saved.app_label || ''
      });
    }
    return Array.from(byKey.values());
  });

  const effectiveApps = $derived(deviceApps.length > 0 ? deviceApps : installedApps);

  function describeAction(entry: RemoteButtonEntry): string {
    const act = (entry.action || '').trim();
    if (!act) return 'Unassigned';
    if (act.startsWith('app:')) {
      const pkg = act.slice(4);
      const found = effectiveApps.find((a) => a.packageName === pkg);
      return `Open App: ${entry.app_label || found?.label || pkg}`;
    }
    const known = MEDIA_TV_ACTIONS.find((o) => o.action === act);
    if (known) return known.label;
    if (act.startsWith('discover:')) return `Discover (${act})`;
    return act;
  }

  async function persistAll(nextSaved: RemoteButtonEntry[]) {
    saving = true;
    statusMsg = '';
    // Keep rows that have an active action OR custom non-preseeded keys
    const seedCodes = new Set(PRESEEDED_BUTTONS.map((p) => p.key_code));
    const filtered = nextSaved.filter((m) => (m.action && m.action.trim() !== '') || !seedCodes.has(m.key_code));
    savedMappings = filtered;

    // 1. Mirror immediately to Android SharedPreferences for 0ms execution
    const bridge = getBridge();
    try {
      const activeOnly = filtered.filter((m) => m.action.trim() !== '');
      bridge?.setButtonMappings?.(JSON.stringify(activeOnly));
    } catch {
      // non-fatal
    }

    // 2. Persist to Postgres (/api/tv/remote-buttons)
    try {
      const res = await fetchAuthJSON<{ mappings?: RemoteButtonEntry[] }>('/api/tv/remote-buttons', {
        method: 'PUT',
        body: JSON.stringify({ mappings: filtered })
      });
      if (Array.isArray(res?.mappings)) {
        savedMappings = res.mappings;
      }
      onMappingsSaved?.(savedMappings);
      statusMsg = 'Saved';
      window.setTimeout(() => {
        if (statusMsg === 'Saved') statusMsg = '';
      }, 1800);
    } catch {
      statusMsg = 'Saved locally (sync pending)';
    } finally {
      saving = false;
    }
  }

  async function applyActionToEntry(
    entry: RemoteButtonEntry,
    action: string,
    appPackage = '',
    appLabel = ''
  ) {
    const updated: RemoteButtonEntry = {
      ...entry,
      action,
      app_package: appPackage,
      app_label: appLabel
    };
    const next = [...savedMappings.filter((m) => m.key_code !== entry.key_code), updated];
    pickerTarget = null;
    await persistAll(next);
    queueMicrotask(() => {
      const el = document.querySelector<HTMLElement>(`[data-rb-action="${entry.key_code}"]`);
      el?.focus({ preventScroll: true });
    });
  }

  async function resetEntry(keyCode: number) {
    const next = savedMappings.filter((m) => m.key_code !== keyCode);
    await persistAll(next);
  }

  function handleIncomingHardwareKey(payload: { keyCode?: number; scanCode?: number; keyName?: string }) {
    const kc = Number(payload?.keyCode || 0);
    if (!kc) return;
    const sc = Number(payload?.scanCode || 0);
    const kn = String(payload?.keyName || `Key #${kc}`).trim();

    // If unknown modal or picker is already open, ignore duplicate presses for same key
    const existing = mergedRows.find((r) => r.key_code === kc);
    if (existing) {
      unknownModal = null;
      pickerTarget = null;
      highlightedKeyCode = kc;
      queueMicrotask(() => {
        const rowEl = document.querySelector<HTMLElement>(`[data-rb-row="${kc}"]`);
        rowEl?.scrollIntoView({ behavior: 'smooth', block: 'center' });
        const actionBtn = document.querySelector<HTMLElement>(`[data-rb-action="${kc}"]`);
        actionBtn?.focus({ preventScroll: true });
      });
      return;
    }

    // Unknown button -> pop up crisp "New Button Detected" modal
    pickerTarget = null;
    highlightedKeyCode = kc;
    unknownModal = {
      keyCode: kc,
      scanCode: sc,
      keyName: kn,
      label: kn,
      action: '',
      appPackage: '',
      appLabel: ''
    };
    queueMicrotask(() => {
      document.querySelector<HTMLElement>('.rb-submodal [data-tv-focusable]')?.focus({ preventScroll: true });
    });
  }

  async function saveUnknownButton() {
    if (!unknownModal) return;
    const entry: RemoteButtonEntry = {
      key_code: unknownModal.keyCode,
      scan_code: unknownModal.scanCode,
      key_name: unknownModal.keyName,
      label: unknownModal.label.trim() || unknownModal.keyName,
      action: unknownModal.action,
      app_package: unknownModal.appPackage,
      app_label: unknownModal.appLabel
    };
    unknownModal = null;
    const next = [...savedMappings.filter((m) => m.key_code !== entry.key_code), entry];
    await persistAll(next);
    queueMicrotask(() => {
      document.querySelector<HTMLElement>(`[data-rb-action="${entry.key_code}"]`)?.focus({ preventScroll: true });
    });
  }

  export function handleBack(): boolean {
    if (pickerTarget) {
      const kc = pickerTarget.key_code;
      pickerTarget = null;
      queueMicrotask(() => {
        document.querySelector<HTMLElement>(`[data-rb-action="${kc}"]`)?.focus({ preventScroll: true });
      });
      return true;
    }
    if (unknownModal) {
      unknownModal = null;
      return true;
    }
    if (onClose) {
      onClose();
      return true;
    }
    return false;
  }

  async function loadInitial() {
    loading = true;
    const bridge = getBridge();
    hasNativeBridge = Boolean(bridge?.setRemoteCaptureMode || bridge?.getRemoteButtonMappings);
    serviceEnabled = Boolean(bridge?.isRemoteServiceEnabled?.() ?? bridge?.isRemoteRemapperEnabled?.());

    // Load installed apps from Android TV bridge if available
    try {
      const rawApps = bridge?.getInstalledApps?.() ?? bridge?.listInstalledApps?.();
      if (rawApps) {
        const parsed = JSON.parse(rawApps) as InstalledTVAppOption[];
        if (Array.isArray(parsed)) {
          deviceApps = parsed;
        }
      }
    } catch {
      // non-fatal
    }

    // Load from Postgres first, merging any local SharedPreferences entries
    let serverList: RemoteButtonEntry[] = [];
    try {
      const res = await fetchAuthJSON<{ mappings?: RemoteButtonEntry[] }>('/api/tv/remote-buttons');
      if (Array.isArray(res?.mappings)) {
        serverList = res.mappings;
      }
    } catch {
      // fallback to local bridge mappings
    }

    let localList: RemoteButtonEntry[] = [];
    try {
      const rawLocal = bridge?.getRemoteButtonMappings?.();
      if (rawLocal) {
        const parsed = JSON.parse(rawLocal) as RemoteButtonEntry[];
        if (Array.isArray(parsed)) localList = parsed;
      }
    } catch {
      // ignore
    }

    const merged = new Map<number, RemoteButtonEntry>();
    for (const m of localList) merged.set(m.key_code, m);
    for (const m of serverList) merged.set(m.key_code, m);
    savedMappings = Array.from(merged.values());
    if (serverList.length > 0) {
      try {
        bridge?.setButtonMappings?.(JSON.stringify(savedMappings.filter((m) => m.action.trim() !== '')));
      } catch {
        // ignore
      }
    }
    loading = false;
  }

  $effect(() => {
    void loadInitial();
    if (!inline) {
      const bridge = getBridge();
      bridge?.setRemoteCaptureMode?.(true);
      const win = window as unknown as {
        MediaTVOnRemoteKey?: (p: { keyCode?: number; scanCode?: number; keyName?: string }) => void;
      };
      const prevHandler = win.MediaTVOnRemoteKey;
      win.MediaTVOnRemoteKey = handleIncomingHardwareKey;

      const onVis = () => {
        if (!document.hidden) {
          const b = getBridge();
          serviceEnabled = Boolean(b?.isRemoteServiceEnabled?.() ?? b?.isRemoteRemapperEnabled?.());
          b?.setRemoteCaptureMode?.(true);
        }
      };
      document.addEventListener('visibilitychange', onVis);

      return () => {
        document.removeEventListener('visibilitychange', onVis);
        getBridge()?.setRemoteCaptureMode?.(false);
        win.MediaTVOnRemoteKey = prevHandler;
      };
    }
  });
</script>

<div class={inline ? 'rb-inline-wrap mwap-card' : 'rb-fullscreen-backdrop'} role={inline ? 'region' : 'dialog'} aria-label="Remote Buttons">
  <div class={inline ? 'rb-inline-inner' : 'rb-fullscreen-panel'} data-tv-modal-scroll>
    <header class="rb-header">
      <div style="display:flex;flex-direction:column;gap:0.2rem;min-width:0;">
        <h2 style="margin:0;font-size:{inline ? '1.05rem' : '1.45rem'};">Remote Buttons</h2>
        {#if !inline}
          <span style="font-size:0.84rem;color:#94a3b8;">
            Press any button on your remote to highlight or add it. All button actions are suspended on this screen.
          </span>
        {/if}
      </div>

      <div style="display:flex;align-items:center;gap:0.5rem;flex-wrap:wrap;">
        {#if statusMsg}
          <span class="rb-pill rb-pill-ok">{statusMsg}</span>
        {/if}
        {#if hasNativeBridge}
          {#if serviceEnabled}
            <span class="rb-pill rb-pill-ok">Hardware Partner-Key Intercept: Enabled</span>
          {:else}
            <button
              type="button"
              class="rb-btn rb-btn-warn"
              data-tv-focusable
              onclick={() => getBridge()?.openAccessibilitySettings?.()}
            >
              Hardware Partner-Key Intercept: Enable in 1 Click
            </button>
          {/if}
        {/if}
        {#if !inline && onClose}
          <button type="button" class="rb-btn" data-tv-focusable onclick={onClose}>
            Done
          </button>
        {/if}
      </div>
    </header>

    {#if loading}
      <p style="margin:0.5rem 0;color:#94a3b8;">Loading remote button mappings…</p>
    {:else}
      <div class="rb-list">
        {#each mergedRows as row (row.key_code)}
          {@const isHighlighted = highlightedKeyCode === row.key_code}
          {@const hasMapping = Boolean(row.action && row.action.trim() !== '')}
          <div class="rb-row" class:rb-row-highlight={isHighlighted} data-rb-row={row.key_code}>
            <div class="rb-row-left">
              <strong class="rb-row-title">{row.label}</strong>
              <span class="rb-row-meta">
                KeyCode {row.key_code}{row.scan_code ? ` · ScanCode ${row.scan_code}` : ''}{row.key_name ? ` · ${row.key_name}` : ''}
              </span>
            </div>

            <div class="rb-row-right">
              <button
                type="button"
                class="rb-action-pill"
                class:rb-action-assigned={hasMapping}
                data-tv-focusable
                data-rb-action={row.key_code}
                disabled={saving}
                onclick={() => {
                  pickerTarget = row;
                  queueMicrotask(() => {
                    document.querySelector<HTMLElement>('.rb-submodal [data-tv-focusable]')?.focus({ preventScroll: true });
                  });
                }}
              >
                {describeAction(row)}
              </button>

              {#if hasMapping}
                <button
                  type="button"
                  class="rb-reset-btn"
                  data-tv-focusable
                  disabled={saving}
                  title="Reset to default"
                  onclick={() => void resetEntry(row.key_code)}
                >
                  Reset
                </button>
              {/if}
            </div>
          </div>
        {/each}
      </div>
    {/if}
  </div>

  <!-- Action Picker Menu (Grouped: Open Installed App + Media TV Navigation & Shortcuts) -->
  {#if pickerTarget}
    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <div
      class="rb-submodal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="Choose Button Action"
      tabindex={-1}
      onclick={(e) => {
        if (e.target === e.currentTarget) pickerTarget = null;
      }}
    >
      <div class="rb-submodal" data-tv-modal-scroll>
        <div class="rb-submodal-head">
          <div>
            <h3 style="margin:0;font-size:1.15rem;">Assign Action — {pickerTarget.label}</h3>
            <span style="font-size:0.78rem;color:#94a3b8;">KeyCode {pickerTarget.key_code}</span>
          </div>
          <button type="button" class="rb-btn" data-tv-focusable onclick={() => (pickerTarget = null)}>
            Cancel
          </button>
        </div>

        <div class="rb-picker-group">
          <h4>Media TV Navigation &amp; Shortcuts</h4>
          <div class="rb-picker-grid">
            {#each MEDIA_TV_ACTIONS as opt (opt.action || 'unassigned')}
              <button
                type="button"
                class="rb-picker-item"
                class:active={pickerTarget.action === opt.action}
                data-tv-focusable
                onclick={() => {
                  if (pickerTarget) void applyActionToEntry(pickerTarget, opt.action, '', '');
                }}
              >
                <span>{opt.label}</span>
              </button>
            {/each}
          </div>
        </div>

        {#if effectiveApps.length > 0}
          <div class="rb-picker-group">
            <h4>Open Installed App ({effectiveApps.length})</h4>
            <div class="rb-picker-grid">
              {#each effectiveApps as app (app.packageName)}
                {@const act = `app:${app.packageName}`}
                <button
                  type="button"
                  class="rb-picker-item"
                  class:active={pickerTarget.action === act}
                  data-tv-focusable
                  onclick={() => {
                    if (pickerTarget) void applyActionToEntry(pickerTarget, act, app.packageName, app.label);
                  }}
                >
                  {#if app.iconDataUrl}
                    <img src={app.iconDataUrl} alt="" class="rb-app-icon" />
                  {/if}
                  <span style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">{app.label}</span>
                </button>
              {/each}
            </div>
          </div>
        {/if}
      </div>
    </div>
  {/if}

  <!-- New Button Detected Modal (unknown hardware key pressed) -->
  {#if unknownModal}
    <div class="rb-submodal-backdrop" role="dialog" aria-modal="true" aria-label="New Button Detected">
      <div class="rb-submodal" data-tv-modal-scroll>
        <div class="rb-submodal-head">
          <div>
            <h3 style="margin:0;font-size:1.18rem;">New Button Detected</h3>
            <span style="font-size:0.82rem;color:#38bdf8;">
              {unknownModal.keyName} · KeyCode {unknownModal.keyCode}{unknownModal.scanCode ? ` · ScanCode ${unknownModal.scanCode}` : ''}
            </span>
          </div>
          <button type="button" class="rb-btn" data-tv-focusable onclick={() => (unknownModal = null)}>
            Cancel
          </button>
        </div>

        <label style="display:flex;flex-direction:column;gap:0.3rem;font-size:0.84rem;">
          <span style="color:#94a3b8;font-weight:600;">Button Name</span>
          <input
            type="text"
            class="rb-input"
            bind:value={unknownModal.label}
            maxlength={60}
            data-tv-focusable
          />
        </label>

        <div class="rb-picker-group">
          <h4>Choose Action — Media TV Shortcuts</h4>
          <div class="rb-picker-grid">
            {#each MEDIA_TV_ACTIONS as opt (opt.action || 'unassigned')}
              <button
                type="button"
                class="rb-picker-item"
                class:active={unknownModal.action === opt.action}
                data-tv-focusable
                onclick={() => {
                  if (!unknownModal) return;
                  unknownModal.action = opt.action;
                  unknownModal.appPackage = '';
                  unknownModal.appLabel = '';
                }}
              >
                <span>{opt.label}</span>
              </button>
            {/each}
          </div>
        </div>

        {#if effectiveApps.length > 0}
          <div class="rb-picker-group">
            <h4>Or Open Installed App ({effectiveApps.length})</h4>
            <div class="rb-picker-grid">
              {#each effectiveApps as app (app.packageName)}
                {@const act = `app:${app.packageName}`}
                <button
                  type="button"
                  class="rb-picker-item"
                  class:active={unknownModal.action === act}
                  data-tv-focusable
                  onclick={() => {
                    if (!unknownModal) return;
                    unknownModal.action = act;
                    unknownModal.appPackage = app.packageName;
                    unknownModal.appLabel = app.label;
                  }}
                >
                  {#if app.iconDataUrl}
                    <img src={app.iconDataUrl} alt="" class="rb-app-icon" />
                  {/if}
                  <span style="overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">{app.label}</span>
                </button>
              {/each}
            </div>
          </div>
        {/if}

        <div style="display:flex;justify-content:flex-end;gap:0.55rem;padding-top:0.35rem;">
          <button type="button" class="rb-btn" data-tv-focusable onclick={() => (unknownModal = null)}>
            Cancel
          </button>
          <button
            type="button"
            class="rb-btn rb-btn-primary"
            data-tv-focusable
            onclick={() => void saveUnknownButton()}
          >
            Save Button
          </button>
        </div>
      </div>
    </div>
  {/if}
</div>

<style>
  .rb-fullscreen-backdrop {
    position: fixed;
    inset: 0;
    z-index: 120;
    background: rgba(3, 6, 14, 0.92);
    backdrop-filter: blur(10px);
    display: grid;
    place-items: center;
    padding: 1.5rem;
  }

  .rb-fullscreen-panel {
    width: min(920px, 95vw);
    max-height: 90vh;
    overflow-y: auto;
    background: var(--tv-surface, #0c1222);
    color: #f8fafc;
    border: 1px solid rgba(255, 255, 255, 0.14);
    border-radius: 18px;
    padding: 1.35rem 1.5rem;
    display: flex;
    flex-direction: column;
    gap: 1rem;
    box-shadow: 0 28px 68px rgba(0, 0, 0, 0.78);
  }

  .rb-inline-wrap {
    padding: 1rem;
  }

  .rb-inline-inner {
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
  }

  .rb-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    flex-wrap: wrap;
  }

  .rb-list {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .rb-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.85rem;
    padding: 0.62rem 0.85rem;
    border-radius: 12px;
    background: rgba(18, 24, 39, 0.78);
    border: 1px solid rgba(255, 255, 255, 0.08);
    transition: background-color 140ms ease, border-color 140ms ease, box-shadow 140ms ease;
  }

  .rb-row-highlight {
    border-color: var(--tv-accent, #7c3aed);
    background: color-mix(in srgb, var(--tv-accent, #7c3aed) 20%, #121827);
    box-shadow: 0 0 0 2px color-mix(in srgb, var(--tv-accent, #7c3aed) 45%, transparent);
  }

  .rb-row-left {
    display: flex;
    flex-direction: column;
    gap: 0.14rem;
    min-width: 0;
  }

  .rb-row-title {
    font-size: 0.94rem;
    font-weight: 700;
  }

  .rb-row-meta {
    font-size: 0.74rem;
    color: #94a3b8;
  }

  .rb-row-right {
    display: flex;
    align-items: center;
    gap: 0.45rem;
    flex-shrink: 0;
  }

  .rb-action-pill {
    border: 0;
    border-radius: 999px;
    padding: 0.4rem 0.9rem;
    background: #1a2135;
    color: #cbd5e1;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 700;
    cursor: pointer;
    transition: background-color 120ms ease, color 120ms ease, filter 120ms ease;
  }

  .rb-action-assigned {
    background: color-mix(in srgb, var(--tv-accent, #7c3aed) 30%, #141a2b);
    color: #ffffff;
  }

  .rb-action-pill:hover,
  .rb-action-pill:focus,
  .rb-action-pill:focus-visible,
  .rb-reset-btn:hover,
  .rb-reset-btn:focus,
  .rb-reset-btn:focus-visible,
  .rb-btn:hover,
  .rb-btn:focus,
  .rb-btn:focus-visible,
  .rb-picker-item:hover,
  .rb-picker-item:focus,
  .rb-picker-item:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .rb-reset-btn,
  .rb-btn {
    border: 0;
    border-radius: 10px;
    padding: 0.42rem 0.8rem;
    background: #182034;
    color: #e2e8f0;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 600;
    cursor: pointer;
  }

  .rb-btn-primary {
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
  }

  .rb-btn-warn {
    background: rgba(245, 158, 11, 0.22);
    color: #fde68a;
  }

  .rb-pill {
    font-size: 0.76rem;
    font-weight: 700;
    padding: 0.24rem 0.65rem;
    border-radius: 999px;
  }

  .rb-pill-ok {
    background: rgba(16, 185, 129, 0.2);
    color: #34d399;
  }

  .rb-submodal-backdrop {
    position: fixed;
    inset: 0;
    z-index: 140;
    background: rgba(2, 5, 12, 0.84);
    backdrop-filter: blur(8px);
    display: grid;
    place-items: center;
    padding: 1.25rem;
  }

  .rb-submodal {
    width: min(760px, 94vw);
    max-height: 84vh;
    overflow-y: auto;
    background: var(--tv-surface, #0d1324);
    color: #f8fafc;
    border: 1px solid rgba(255, 255, 255, 0.16);
    border-radius: 16px;
    padding: 1.2rem 1.3rem;
    display: flex;
    flex-direction: column;
    gap: 0.9rem;
    box-shadow: 0 24px 60px rgba(0, 0, 0, 0.82);
  }

  .rb-submodal-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
  }

  .rb-picker-group {
    display: flex;
    flex-direction: column;
    gap: 0.45rem;
  }

  .rb-picker-group h4 {
    margin: 0;
    font-size: 0.78rem;
    text-transform: uppercase;
    letter-spacing: 0.05em;
    color: #94a3b8;
  }

  .rb-picker-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(195px, 1fr));
    gap: 0.45rem;
  }

  .rb-picker-item {
    display: flex;
    align-items: center;
    gap: 0.55rem;
    padding: 0.52rem 0.72rem;
    border-radius: 10px;
    border: 0;
    background: #141c2f;
    color: #e2e8f0;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 600;
    text-align: left;
    cursor: pointer;
    min-width: 0;
  }

  .rb-picker-item.active {
    background: color-mix(in srgb, var(--tv-accent, #7c3aed) 38%, #141c2f);
    color: #ffffff;
  }

  .rb-app-icon {
    width: 28px;
    height: 28px;
    border-radius: 6px;
    object-fit: cover;
    flex-shrink: 0;
  }

  .rb-input {
    border: 1px solid rgba(255, 255, 255, 0.2);
    border-radius: 10px;
    padding: 0.5rem 0.75rem;
    background: #121827;
    color: #ffffff;
    font: inherit;
    font-size: 0.92rem;
  }
</style>
