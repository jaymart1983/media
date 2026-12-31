<script lang="ts">
  import { apiFetch, Dialog } from '@mwap/ui';
  import { formatBytes, mediaStore, type AuditFinding, type AuditRun } from '$lib/media.svelte';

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
        return 'Queue QSV Transcode';
      case 'fix_subtitles':
        return 'Fix MKV Subtitles';
      case 'usenet_resume':
        return 'Resume Usenet Engine';
      case 'usenet_retry':
        return 'Retry Usenet Job';
      case 'usenet_blocklist_regrab':
        return 'Blocklist & Re-grab';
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

  function metricStr(key: string): string {
    const v = currentRun?.metrics?.[key];
    return typeof v === 'string' ? v : '';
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
        100% native health checks across Local Library, Built-in Go Usenet Engine, Intel QSV Transcoder, 5.1 audio, MKV subtitles &amp; file integrity.
      </p>
    </div>

    <div class="media-toolbar">
      <span class="status-pill muted">Daily Schedule: Active</span>
      <button type="button" class="mwap-btn mwap-btn-primary" disabled={running} onclick={() => void runAuditNow()}>
        {running ? 'Auditing Native Stack…' : 'Run Audit Now'}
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
        Click <strong>Run Audit Now</strong> to inspect your local Movies &amp; TV library, Native Usenet jobs, Intel QSV transcodes, 5.1 audio compliance, MKV subtitles, and file integrity.
      </p>
      <button type="button" class="mwap-btn mwap-btn-primary" disabled={running} onclick={() => void runAuditNow()}>
        {running ? 'Running…' : 'Run First Audit'}
      </button>
    </div>
  {:else}
    <div class="stat-grid">
      <div class="stat-card">
        <span class="stat-label">Library (Movies &amp; TV)</span>
        <span class="stat-value">
          {metricNum('library_movies_count')} / {metricNum('library_shows_count')}
        </span>
        <span class="stat-sub">
          {metricNum('library_movies_count')} movies · {metricNum('library_shows_count')} shows ({metricNum('library_episodes_count')} eps)
        </span>
      </div>

      <div class="stat-card">
        <span class="stat-label">Native Usenet Engine</span>
        <span class="stat-value">
          {#if metricBool('usenet_paused')}
            Paused
          {:else}
            {metricNum('usenet_active_jobs') + metricNum('usenet_queued_jobs')} active · {metricNum('usenet_failed_jobs')} failed
          {/if}
        </span>
        <span class="stat-sub">
          {metricNum('usenet_servers_count')} NNTP server(s) configured
        </span>
      </div>

      <div class="stat-card">
        <span class="stat-label">QSV Transcoder</span>
        <span class="stat-value">
          {metricBool('transcode_qsv_available') ? 'Intel QSV' : metricStr('transcode_active_encoder') || 'Ready'}
        </span>
        <span class="stat-sub">
          {formatBytes(metricNum('total_bytes_saved'))} saved · {metricNum('transcode_failed_jobs')} failed job(s)
        </span>
      </div>

      <div class="stat-card">
        <span class="stat-label">Codec &amp; 5.1 Audio Hygiene</span>
        <span class="stat-value">{metricNum('needs_transcode_count')} flagged</span>
        <span class="stat-sub">
          {metricNum('he_aac_51_count')} HE-AAC 5.1 · {metricNum('missing_default_count')} default audio · {metricNum('non_hevc_count')} non-HEVC
        </span>
      </div>

      <div class="stat-card">
        <span class="stat-label">Subtitles &amp; Integrity</span>
        <span class="stat-value">
          {metricNum('subtitle_mismatch_count') + metricNum('corrupt_count') + metricNum('cam_ts_count')} issues
        </span>
        <span class="stat-sub">
          {metricNum('subtitle_mismatch_count')} MKV subs · {metricNum('cam_ts_count')} CAM/TS · {metricNum('corrupt_count')} integrity
        </span>
      </div>
    </div>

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
        ['library', 'Library'],
        ['usenet', 'Native Usenet'],
        ['transcode', 'QSV Transcode'],
        ['subtitles', 'Subtitles'],
        ['integrity', 'Integrity']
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
              {#if f.fix_action && f.fix_action !== 'none' && !f.resolved && fixLabel(f.fix_action)}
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
