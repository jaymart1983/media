<script lang="ts">
  import { apiFetch, Dialog } from '@mwap/ui';
  import { mediaStore, type AuditFinding, type AuditRun } from '$lib/media.svelte';

  let currentRun = $state<AuditRun | null>(null);
  let findings = $state<AuditFinding[]>([]);
  let history = $state<AuditRun[]>([]);
  let categoryFilter = $state('all');
  let running = $state(false);
  let fixingId = $state('');
  let notice = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);
  let contactSheetOpen = $state(false);
  let contactSheetTitle = $state('');
  let contactSheetUrl = $state('');

  interface RecentPlexItem {
    rating_key: string;
    title: string;
    year?: number;
    poster_url?: string;
  }

  const recentPlexItems = $derived.by<RecentPlexItem[]>(() => {
    const raw = currentRun?.metrics?.plex_recently_added;
    return Array.isArray(raw) ? (raw as RecentPlexItem[]) : [];
  });

  const filteredFindings = $derived(
    findings.filter((f) => categoryFilter === 'all' || f.category === categoryFilter)
  );

  async function loadLatest() {
    try {
      const res = await apiFetch<{ run: AuditRun | null; findings: AuditFinding[] }>('/api/audit/latest');
      currentRun = res.run;
      findings = res.findings || [];
    } catch {
      // ignore
    }
  }

  async function loadHistory() {
    try {
      const res = await apiFetch<{ runs: AuditRun[] }>('/api/audit/runs');
      history = res.runs || [];
    } catch {
      history = [];
    }
  }

  async function loadRunById(id: string) {
    try {
      const res = await apiFetch<{ run: AuditRun; findings: AuditFinding[] }>(
        `/api/audit/runs/${encodeURIComponent(id)}`
      );
      currentRun = res.run;
      findings = res.findings || [];
    } catch (e) {
      notice = { tone: 'danger', text: e instanceof Error ? e.message : 'Failed to load run' };
    }
  }

  async function runAuditNow() {
    running = true;
    notice = null;
    try {
      const res = await apiFetch<{ run: AuditRun; findings: AuditFinding[] }>('/api/audit/run', {
        method: 'POST'
      });
      currentRun = res.run;
      findings = res.findings || [];
      notice = {
        tone: 'ok',
        text: `Audit completed (${res.run.ai_provider === 'gemini' ? 'Gemini AI Triage' : 'Deterministic Triage'}) — ${res.run.findings_count} finding(s).`
      };
      await Promise.all([loadHistory(), mediaStore.refreshBadges()]);
    } catch (e) {
      notice = { tone: 'danger', text: e instanceof Error ? e.message : 'Audit run failed' };
    } finally {
      running = false;
    }
  }

  async function applyFix(finding: AuditFinding) {
    fixingId = finding.id;
    notice = null;
    try {
      const res = await apiFetch<{ message: string }>(
        `/api/audit/findings/${encodeURIComponent(finding.id)}/fix`,
        { method: 'POST' }
      );
      findings = findings.map((f) => (f.id === finding.id ? { ...f, resolved: true } : f));
      notice = { tone: 'ok', text: res.message || 'Fix applied!' };
      await mediaStore.refreshBadges();
    } catch (e) {
      notice = { tone: 'danger', text: e instanceof Error ? e.message : 'Failed to apply fix' };
    } finally {
      fixingId = '';
    }
  }

  function fixLabel(action: string): string {
    switch (action) {
      case 'queue_transcode':
        return 'Queue Transcode Fix';
      case 'fix_subtitles':
        return 'Fix MKV Subtitles';
      case 'act_replace':
        return 'Blocklist & Replace';
      case 'sonarr_search':
        return 'Trigger Sonarr Search';
      case 'radarr_search':
        return 'Trigger Radarr Search';
      case 'nzbget_resume':
        return 'Resume NZBGet';
      case 'nzbget_retry':
        return 'Retry NZBGet Item';
      case 'plex_scan':
        return 'Trigger Plex Scan';
      default:
        return '';
    }
  }

  function findingContactSheet(f: AuditFinding): string {
    const raw = f.fix_payload?.contact_sheet_url;
    return typeof raw === 'string' ? raw : '';
  }

  function openContactSheet(f: AuditFinding) {
    contactSheetTitle = f.title;
    contactSheetUrl = findingContactSheet(f);
    contactSheetOpen = true;
  }

  function sevTone(sev: string): 'danger' | 'warn' | 'info' {
    if (sev === 'critical') return 'danger';
    if (sev === 'warning') return 'warn';
    return 'info';
  }

  function metricBool(key: string): boolean {
    return Boolean(currentRun?.metrics?.[key]);
  }

  function metricNum(key: string): number {
    const v = currentRun?.metrics?.[key];
    return typeof v === 'number' ? v : 0;
  }

  $effect(() => {
    void Promise.all([loadLatest(), loadHistory()]);
    const unsub = mediaStore.subscribe((type) => {
      if (type === 'audit.completed') {
        void Promise.all([loadLatest(), loadHistory()]);
      }
    });
    return unsub;
  });
</script>

<svelte:head>
  <title>AI Media Audit — Media</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div>
      <h1>Gemini AI Media Audit</h1>
      <p class="media-subtitle">
        Scheduled daily &amp; on-demand health checks across Plex, Sonarr, Radarr, NZBGet, and local ffprobe compliance.
      </p>
    </div>

    <div class="media-toolbar">
      <span class="status-pill muted">Daily Schedule: Active</span>
      <button type="button" class="mwap-btn mwap-btn-primary" disabled={running} onclick={() => void runAuditNow()}>
        {running ? 'Auditing Media Stack…' : 'Run Audit Now'}
      </button>
    </div>
  </header>

  {#if notice}
    <div
      class="mwap-card"
      style="padding:0.8rem 1rem;border-color:{notice.tone === 'ok' ? '#16a34a' : '#dc2626'};"
    >
      {notice.text}
    </div>
  {/if}

  {#if !currentRun}
    <div class="mwap-card" style="padding:1.5rem;display:flex;flex-direction:column;gap:0.75rem;align-items:flex-start;">
      <h2 style="margin:0;font-size:1.1rem;">No media health audits recorded yet</h2>
      <p style="margin:0;color:var(--text-muted);">
        Click <strong>Run Audit Now</strong> to inspect local codec/audio compliance, NZBGet queues, Sonarr/Radarr missing media, and Plex library health.
      </p>
      <button type="button" class="mwap-btn mwap-btn-primary" disabled={running} onclick={() => void runAuditNow()}>
        {running ? 'Running…' : 'Run First Audit'}
      </button>
    </div>
  {:else}
    <div class="stat-grid">
      <div class="stat-card">
        <span class="stat-label">Plex Library</span>
        <span class="stat-value">
          {#if !metricBool('plex_configured')}Not Set{:else if metricBool('plex_reachable')}{metricNum('plex_total_items')} items{:else}Offline{/if}
        </span>
        <span class="stat-sub">{metricBool('plex_reachable') ? 'Healthy & reachable' : 'Configure in Settings'}</span>
      </div>

      <div class="stat-card">
        <span class="stat-label">Radarr / Sonarr</span>
        <span class="stat-value">{metricNum('radarr_movies')} / {metricNum('sonarr_series')}</span>
        <span class="stat-sub">{metricNum('radarr_missing')} missing films · {metricNum('sonarr_missing')} missing eps</span>
      </div>

      <div class="stat-card">
        <span class="stat-label">NZBGet Queue</span>
        <span class="stat-value">
          {#if !metricBool('nzbget_configured')}Not Set{:else if metricBool('nzbget_paused')}Paused{:else}{metricNum('nzbget_queue_count')} active{/if}
        </span>
        <span class="stat-sub">{metricBool('nzbget_reachable') ? 'JSON-RPC connected' : 'Configure in Settings'}</span>
      </div>

      <div class="stat-card">
        <span class="stat-label">Codec &amp; Hygiene</span>
        <span class="stat-value">{metricNum('needs_transcode_count')} flagged</span>
        <span class="stat-sub">
          {metricNum('he_aac_51_count')} HE-AAC 5.1 · {metricNum('subtitle_mismatch_count')} MKV subs · {metricNum('cam_ts_count')} CAM/TS · {metricNum('corrupt_count')} integrity
        </span>
      </div>
    </div>

    {#if recentPlexItems.length > 0}
      <div class="mwap-card" style="padding:0.9rem 1rem;display:flex;flex-direction:column;gap:0.55rem;">
        <div class="stat-label">Recently Added on Plex (Server-Proxied Artwork)</div>
        <div style="display:flex;gap:0.65rem;overflow-x:auto;padding-bottom:0.2rem;">
          {#each recentPlexItems as item (item.rating_key)}
            <div style="flex:0 0 96px;display:flex;flex-direction:column;gap:0.25rem;">
              {#if item.poster_url}
                <img
                  src={item.poster_url}
                  alt={item.title}
                  loading="lazy"
                  style="width:96px;height:140px;object-fit:cover;border-radius:8px;border:1px solid var(--border);"
                />
              {:else}
                <div style="width:96px;height:140px;border-radius:8px;background:var(--surface-2);display:grid;place-items:center;font-size:0.7rem;padding:0.35rem;text-align:center;">
                  {item.title}
                </div>
              {/if}
              <span style="font-size:0.74rem;line-height:1.2;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;">
                {item.title}
              </span>
            </div>
          {/each}
        </div>
      </div>
    {/if}

    <article class="mwap-card" style="padding:1.15rem;display:flex;flex-direction:column;gap:0.75rem;">
      <div style="display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:0.5rem;">
        <div style="display:flex;align-items:center;gap:0.5rem;flex-wrap:wrap;">
          <h2 style="margin:0;font-size:1.1rem;">Executive Triage Summary</h2>
          <span class="status-pill {currentRun.ai_provider === 'gemini' ? 'ok' : 'info'}">
            {currentRun.ai_provider === 'gemini' ? 'Gemini AI' : 'Deterministic Engine'}
          </span>
        </div>
        <span style="font-size:0.8rem;color:var(--text-muted);">
          {new Date(currentRun.started_at).toLocaleString()} · {currentRun.trigger}
        </span>
      </div>

      <p style="margin:0;line-height:1.55;">{currentRun.executive_summary}</p>

      {#if currentRun.recommendations && currentRun.recommendations.length > 0}
        <div>
          <div class="stat-label" style="margin-bottom:0.35rem;">Recommended Next Actions</div>
          <ul style="margin:0;padding-left:1.25rem;display:grid;gap:0.3rem;font-size:0.9rem;">
            {#each currentRun.recommendations as rec (rec)}
              <li>{rec}</li>
            {/each}
          </ul>
        </div>
      {/if}
    </article>

    <div class="chip-row">
      {#each [
        ['all', `All Findings (${findings.length})`],
        ['transcode', 'Transcode'],
        ['nzbget', 'NZBGet'],
        ['sonarr', 'Sonarr'],
        ['radarr', 'Radarr'],
        ['plex', 'Plex']
      ] as [key, label] (key)}
        <button
          type="button"
          class="chip-btn"
          class:active={categoryFilter === key}
          onclick={() => (categoryFilter = key)}
        >
          {label}
        </button>
      {/each}
    </div>

    <div style="display:flex;flex-direction:column;gap:0.65rem;">
      {#if filteredFindings.length === 0}
        <div class="mwap-card" style="padding:1rem;color:var(--text-muted);">
          No findings in this category for the selected audit run.
        </div>
      {:else}
        {#each filteredFindings as f (f.id)}
          <div class="mwap-card" style="padding:0.95rem 1.05rem;display:flex;justify-content:space-between;align-items:center;gap:0.9rem;flex-wrap:wrap;">
            <div style="display:flex;flex-direction:column;gap:0.3rem;min-width:0;flex:1 1 320px;">
              <div style="display:flex;align-items:center;gap:0.45rem;flex-wrap:wrap;">
                <span class="status-pill {sevTone(f.severity)}">{f.severity}</span>
                <span class="status-pill muted">{f.category}</span>
                {#if f.resolved}
                  <span class="status-pill ok">Fixed</span>
                {/if}
                <strong>{f.title}</strong>
              </div>
              <p style="margin:0;font-size:0.86rem;color:var(--text-muted);">{f.detail}</p>
            </div>

            <div style="display:flex;gap:0.45rem;flex-wrap:wrap;align-items:center;">
              {#if findingContactSheet(f)}
                <button type="button" class="mwap-btn" onclick={() => openContactSheet(f)}>
                  6-Frame Preview
                </button>
              {/if}
              {#if f.fix_action && f.fix_action !== 'none' && !f.resolved}
                <button
                  type="button"
                  class="mwap-btn mwap-btn-primary"
                  disabled={fixingId === f.id}
                  onclick={() => void applyFix(f)}
                >
                  {fixingId === f.id ? 'Applying…' : fixLabel(f.fix_action)}
                </button>
              {/if}
            </div>
          </div>
        {/each}
      {/if}
    </div>
  {/if}

  <Dialog open={contactSheetOpen} title={contactSheetTitle || 'CAM/TS Visual Inspection'} onClose={() => (contactSheetOpen = false)}>
    {#if contactSheetUrl}
      <div style="display:flex;flex-direction:column;gap:0.65rem;">
        <p style="margin:0;font-size:0.86rem;color:var(--text-muted);">
          6-frame ffmpeg contact sheet sampled across 10%–85% of the video for visual CAM/TS/watermark verification.
        </p>
        <img src={contactSheetUrl} alt="6-frame contact sheet preview" style="width:100%;border-radius:10px;border:1px solid var(--border);" />
      </div>
    {/if}
  </Dialog>

  {#if history.length > 0}
    <section class="mwap-card" style="padding:1rem;">
      <h2 style="margin:0 0 0.65rem;font-size:1.02rem;">Audit Run History</h2>
      <div class="table-scroll">
        <table class="media-table">
          <thead>
            <tr>
              <th>Started</th>
              <th>Trigger</th>
              <th>Engine</th>
              <th>Findings</th>
              <th>Action</th>
            </tr>
          </thead>
          <tbody>
            {#each history as r (r.id)}
              <tr>
                <td>{new Date(r.started_at).toLocaleString()}</td>
                <td><span class="status-pill muted">{r.trigger}</span></td>
                <td>{r.ai_provider}</td>
                <td>
                  <span class="status-pill {r.critical_count > 0 ? 'danger' : r.warning_count > 0 ? 'warn' : 'ok'}">
                    {r.critical_count} crit · {r.warning_count} warn · {r.findings_count} total
                  </span>
                </td>
                <td>
                  <button
                    type="button"
                    class="mwap-btn"
                    disabled={currentRun?.id === r.id}
                    onclick={() => void loadRunById(r.id)}
                  >
                    {currentRun?.id === r.id ? 'Viewing' : 'Inspect'}
                  </button>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </section>
  {/if}
</section>
