<script lang="ts">
  import { formatBytes, formatDuration, mediaStore, type DownloadActivity } from '$lib/media.svelte';

  let drawerOpen = $state(false);

  const activeList = $derived(mediaStore.activeDownloads);
  const recentList = $derived(mediaStore.activities.slice(0, 12));
  const primaryActive = $derived(activeList[0] ?? null);

  function stageLabel(act: DownloadActivity): string {
    switch (act.stage) {
      case 'searching':
        return 'Searching NZB…';
      case 'downloading':
        return `Downloading ${act.progress_pct.toFixed(0)}%`;
      case 'unpacking':
        return 'Unpacking & verifying…';
      case 'transcoding':
        return 'Transcoding / Fixing 5.1…';
      case 'moving':
        return 'Moving to Library…';
      case 'ready':
        return 'Ready to Watch!';
      case 'failed':
        return 'Failed';
      default:
        return act.stage;
    }
  }

  function stageTone(stage: string): 'ok' | 'info' | 'warn' | 'danger' | 'muted' {
    if (stage === 'ready') return 'ok';
    if (stage === 'failed') return 'danger';
    if (stage === 'downloading' || stage === 'transcoding') return 'info';
    return 'warn';
  }
</script>

{#if mediaStore.readyToast}
  {@const t = mediaStore.readyToast}
  <div class="ready-toast" role="status" aria-live="polite">
    <div style="display:flex;align-items:center;gap:0.75rem;min-width:0;">
      {#if t.poster_url}
        <img src={t.poster_url} alt="" style="width:40px;height:58px;object-fit:cover;border-radius:6px;" />
      {/if}
      <div style="min-width:0;">
        <div style="font-weight:700;font-size:0.9rem;">{t.title} is ready to watch!</div>
        <div style="font-size:0.78rem;color:var(--text-muted);">Processed &amp; indexed into your Cinema library.</div>
      </div>
    </div>
    <div style="display:flex;gap:0.4rem;flex-shrink:0;">
      <a href={t.watch_url} class="mwap-btn mwap-btn-primary" onclick={() => mediaStore.dismissReadyToast()}>
        Watch Now
      </a>
      <button type="button" class="mwap-btn" onclick={() => mediaStore.dismissReadyToast()} aria-label="Dismiss notification">
        ✕
      </button>
    </div>
  </div>
{/if}

{#if recentList.length > 0}
  <div class="activity-dock">
    {#if drawerOpen}
      <div class="activity-drawer mwap-card" role="region" aria-label="Download & Post-Processing Activity">
        <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:0.6rem;">
          <strong style="font-size:0.92rem;">Activity Pipeline</strong>
          <button type="button" class="mwap-btn" style="padding:0.15rem 0.5rem;min-height:28px;" onclick={() => (drawerOpen = false)}>
            Close
          </button>
        </div>
        <div style="display:flex;flex-direction:column;gap:0.55rem;max-height:340px;overflow-y:auto;">
          {#each recentList as act (act.id)}
            <div style="border:var(--card-border);background:var(--surface-bg);backdrop-filter:blur(var(--surface-blur));border-radius:10px;padding:0.65rem;display:flex;flex-direction:column;gap:0.35rem;">
              <div style="display:flex;justify-content:space-between;align-items:center;gap:0.4rem;">
                <strong style="font-size:0.84rem;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">{act.title}</strong>
                <div style="display:inline-flex;align-items:center;gap:0.35rem;flex-shrink:0;">
                  <span class="status-pill {stageTone(act.stage)}">{stageLabel(act)}</span>
                  <button
                    type="button"
                    class="activity-dismiss-btn"
                    onclick={() => void mediaStore.dismissActivity(act.id)}
                    aria-label="Dismiss {act.title}"
                    title="Dismiss / cancel"
                  >
                    ✕
                  </button>
                </div>
              </div>
              {#if act.stage !== 'ready' && act.stage !== 'failed'}
                <div class="progress-track">
                  <div class="progress-fill" style="width:{Math.min(100, Math.max(4, act.progress_pct))}%;"></div>
                </div>
                <div style="display:flex;justify-content:space-between;font-size:0.74rem;color:var(--text-muted);">
                  <span>{act.indexer_name || 'Usenet'} {act.speed_bps > 0 ? `· ${formatBytes(act.speed_bps)}/s` : ''}</span>
                  <span>{act.eta_seconds > 0 ? `ETA ${formatDuration(act.eta_seconds)}` : ''}</span>
                </div>
              {:else if act.stage === 'ready' && act.library_item_id}
                <div>
                  <a
                    href={act.media_type === 'tv' ? `/tv-shows?play=${act.library_item_id}` : `/movies?play=${act.library_item_id}`}
                    class="mwap-btn mwap-btn-primary"
                    style="padding:0.2rem 0.6rem;min-height:28px;font-size:0.78rem;"
                    onclick={() => (drawerOpen = false)}
                  >
                    Watch Now
                  </a>
                </div>
              {:else if act.error_message}
                <div style="font-size:0.75rem;color:var(--danger,#dc2626);">{act.error_message}</div>
              {/if}
            </div>
          {/each}
        </div>
      </div>
    {/if}

    <button
      type="button"
      class="activity-pill"
      onclick={() => (drawerOpen = !drawerOpen)}
      aria-expanded={drawerOpen}
    >
      <span class="pill-pulse" class:live={activeList.length > 0}></span>
      {#if primaryActive}
        <span>{primaryActive.title}: {stageLabel(primaryActive)}</span>
      {:else}
        <span>Activity ({recentList.length})</span>
      {/if}
    </button>
  </div>
{/if}

<style>
  .ready-toast {
    position: fixed;
    top: 1rem;
    right: 1rem;
    z-index: 90;
    max-width: min(440px, calc(100vw - 2rem));
    background: var(--surface);
    border: 1px solid #16a34a;
    border-radius: 14px;
    padding: 0.75rem 0.9rem;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.85rem;
    box-shadow: 0 18px 36px -14px rgba(0, 0, 0, 0.55);
  }
  .activity-dock {
    position: fixed;
    right: 1rem;
    bottom: 1rem;
    z-index: 80;
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 0.55rem;
  }
  .activity-drawer {
    width: min(390px, calc(100vw - 2rem));
    padding: 0.85rem;
    box-shadow: 0 18px 40px -12px rgba(0, 0, 0, 0.55);
  }
  .activity-pill {
    display: inline-flex;
    align-items: center;
    gap: 0.5rem;
    border: var(--card-border);
    background: var(--surface-bg);
    backdrop-filter: blur(var(--surface-blur));
    -webkit-backdrop-filter: blur(var(--surface-blur));
    color: var(--text);
    border-radius: 999px;
    padding: 0.45rem 0.9rem;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 600;
    cursor: pointer;
    box-shadow: var(--shadow-float, 0 10px 26px -10px rgba(124, 58, 237, 0.45));
  }
  .pill-pulse {
    width: 8px;
    height: 8px;
    border-radius: 999px;
    background: #16a34a;
  }
  .pill-pulse.live {
    background: #06b6d4;
    box-shadow: 0 0 0 4px rgba(6, 182, 212, 0.25);
  }
  .activity-dismiss-btn {
    border: var(--card-border);
    background: transparent;
    color: var(--text-muted);
    width: 22px;
    height: 22px;
    padding: 0;
    border-radius: 999px;
    display: grid;
    place-items: center;
    font: inherit;
    font-size: 0.72rem;
    line-height: 1;
    cursor: pointer;
    transition: background 140ms ease, color 140ms ease, border-color 140ms ease;
  }
  .activity-dismiss-btn:hover,
  .activity-dismiss-btn:focus-visible {
    background: color-mix(in srgb, #dc2626 16%, transparent);
    border-color: #dc2626;
    color: #dc2626;
    outline: none;
  }
</style>
