<script lang="ts">
  import { mediaStore } from '$lib/media.svelte';

  let { onRefresh }: { onRefresh?: () => void } = $props();

  let dismissedFinishedAt = $state('');
  let lastBatchScanned = $state(0);

  const scan = $derived(mediaStore.libraryScan);
  const pct = $derived.by(() => {
    if (!scan || scan.total <= 0) return scan?.phase === 'walking' ? 6 : 0;
    return Math.min(100, Math.round((scan.scanned / scan.total) * 100));
  });

  const showDoneSummary = $derived(
    Boolean(
      scan &&
        !scan.running &&
        scan.phase === 'done' &&
        scan.finished_at &&
        scan.finished_at !== dismissedFinishedAt &&
        scan.total > 0 &&
        Date.now() - new Date(scan.finished_at).getTime() < 60_000
    )
  );

  $effect(() => {
    if (!mediaStore.libraryScan) {
      void mediaStore.refreshScanStatus();
    }
    const unsub = mediaStore.subscribe((type, data) => {
      if (type === 'library_scan_progress' && data && typeof data === 'object') {
        const st = data as { running: boolean; scanned: number; phase: string };
        if (st.running && st.scanned - lastBatchScanned >= 15) {
          lastBatchScanned = st.scanned;
          onRefresh?.();
        }
        if (!st.running && st.phase === 'done') {
          lastBatchScanned = 0;
          onRefresh?.();
        }
      } else if (type === 'library.updated') {
        onRefresh?.();
      }
    });
    return unsub;
  });
</script>

{#if scan?.running}
  <div class="mwap-card scan-banner" role="status" aria-live="polite">
    <div style="display:flex;justify-content:space-between;align-items:center;gap:0.75rem;flex-wrap:wrap;">
      <div style="display:flex;align-items:center;gap:0.55rem;min-width:0;flex:1;">
        <span class="status-pill info" style="text-transform:capitalize;">{scan.phase}</span>
        <strong style="font-size:0.9rem;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;">
          {#if scan.phase === 'walking'}
            Discovering media files in library…
          {:else if scan.phase === 'finalizing'}
            Finalizing library &amp; warming Discover genres…
          {:else}
            Scanning library: {scan.scanned} / {scan.total} ({pct}%){scan.current_item ? ` — ${scan.current_item}` : ''}
          {/if}
        </strong>
      </div>

      <div style="display:flex;gap:0.45rem;flex-wrap:wrap;font-size:0.78rem;color:var(--text-muted);">
        <span>{scan.movies_count} movies</span>
        <span>· {scan.tv_count} TV eps</span>
        {#if scan.added > 0}<span>· +{scan.added} added</span>{/if}
        {#if scan.skipped > 0}<span>· {scan.skipped} unchanged</span>{/if}
      </div>
    </div>

    <div class="progress-track">
      <div class="progress-fill" style="width:{Math.max(4, pct)}%;"></div>
    </div>
  </div>
{:else if showDoneSummary && scan}
  <div class="mwap-card scan-banner" style="border-color:#16a34a;">
    <div style="display:flex;justify-content:space-between;align-items:center;gap:0.75rem;flex-wrap:wrap;">
      <div style="display:flex;align-items:center;gap:0.5rem;flex-wrap:wrap;font-size:0.88rem;">
        <span class="status-pill ok">Scan Complete</span>
        <span>
          Indexed <strong>{scan.total}</strong> files ({scan.movies_count} movies, {scan.tv_count} TV eps · +{scan.added} added, {scan.updated} updated, {scan.skipped} unchanged).
        </span>
      </div>
      <button
        type="button"
        class="mwap-btn"
        style="padding:0.2rem 0.6rem;min-height:28px;font-size:0.78rem;"
        onclick={() => (dismissedFinishedAt = scan.finished_at || '')}
      >
        Dismiss
      </button>
    </div>
  </div>
{/if}

<style>
  .scan-banner {
    padding: 0.85rem 1rem;
    border-color: var(--accent);
    display: flex;
    flex-direction: column;
    gap: 0.55rem;
  }
</style>
