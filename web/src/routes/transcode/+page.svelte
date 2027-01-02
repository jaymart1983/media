<script lang="ts">
  import { apiFetch, Dialog } from '@mwap/ui';
  import {
    formatBytes,
    formatDuration,
    mediaStore,
    type MediaFile,
    type TranscodeCapabilities,
    type TranscodeJob,
    type TranscodeProfile,
    type TranscodeStats,
    type WorkerState
  } from '$lib/media.svelte';

  interface TranscodePlan {
    needs_work: boolean;
    skip_reason?: string;
    video_action: string;
    audio_action: string;
    summary: string;
    encoder_used: string;
    command_string: string;
  }

  let activeTab = $state<'queue' | 'library' | 'profiles'>('queue');
  let stats = $state<TranscodeStats | null>(null);
  let caps = $state<TranscodeCapabilities | null>(null);
  let worker = $state<WorkerState | null>(null);
  let mediaRoot = $state('/media');
  let tempDir = $state('/temp');

  let jobs = $state<TranscodeJob[]>([]);
  let files = $state<MediaFile[]>([]);
  let filesTotal = $state(0);
  let fileFilter = $state('all');
  let fileSearch = $state('');
  let profiles = $state<TranscodeProfile[]>([]);

  let notice = $state('');
  let busyAction = $state(false);
  let markerRunning = $state(false);
  let markerProgressText = $state('');

  async function refreshMarkerStatus() {
    try {
      const res = await apiFetch<{
        status?: { running?: boolean; scanned?: number; total?: number };
        analyzed_count?: number;
        total_items?: number;
      }>('/api/markers/status');
      markerRunning = Boolean(res.status?.running);
      if (markerRunning && res.status) {
        markerProgressText = `Markers (${res.status.scanned || 0}/${res.status.total || 0})…`;
      } else {
        markerProgressText = '';
      }
    } catch {
      // ignore
    }
  }

  async function triggerMarkerScan() {
    busyAction = true;
    notice = '';
    try {
      await apiFetch('/api/markers/scan', {
        method: 'POST',
        body: JSON.stringify({ force: false })
      });
      notice = 'Intro, Credits & Post-Credit scene detection started in background.';
      await refreshMarkerStatus();
    } catch (e) {
      notice = e instanceof Error ? e.message : 'Marker scan failed to start';
    } finally {
      busyAction = false;
    }
  }

  // ffprobe Inspector modal
  let inspectOpen = $state(false);
  let inspectFile = $state<MediaFile | null>(null);
  let inspectPlan = $state<TranscodePlan | null>(null);
  let inspectLoading = $state(false);

  // Profile editor state
  let editingProfile = $state<TranscodeProfile | null>(null);
  let incompatInput = $state('');

  async function loadOverview() {
    try {
      const ov = await apiFetch<{
        stats: TranscodeStats;
        capabilities: TranscodeCapabilities;
        worker: WorkerState;
        media_root: string;
        temp_dir: string;
      }>('/api/transcode/overview');
      stats = ov.stats;
      caps = ov.capabilities;
      worker = ov.worker;
      mediaRoot = ov.media_root;
      tempDir = ov.temp_dir;
    } catch {
      // ignore
    }
  }

  async function loadJobs() {
    try {
      const res = await apiFetch<{ jobs: TranscodeJob[] }>('/api/transcode/jobs?limit=100');
      jobs = res.jobs || [];
    } catch {
      jobs = [];
    }
  }

  async function loadFiles() {
    try {
      const params = new URLSearchParams({ filter: fileFilter, limit: '100' });
      if (fileSearch.trim()) params.set('q', fileSearch.trim());
      const res = await apiFetch<{ files: MediaFile[]; total: number }>(
        `/api/transcode/files?${params.toString()}`
      );
      files = res.files || [];
      filesTotal = res.total || 0;
    } catch {
      files = [];
    }
  }

  async function loadProfiles() {
    try {
      const res = await apiFetch<{ profiles: TranscodeProfile[] }>('/api/transcode/profiles');
      profiles = res.profiles || [];
    } catch {
      profiles = [];
    }
  }

  async function refreshAll() {
    await Promise.all([loadOverview(), loadJobs(), loadFiles(), loadProfiles()]);
  }

  async function triggerScan() {
    busyAction = true;
    notice = '';
    try {
      await apiFetch('/api/transcode/scan', { method: 'POST' });
      notice = `Library scan started under ${mediaRoot}. Files will appear live as ffprobe indexes them.`;
      await loadOverview();
    } catch (e) {
      notice = e instanceof Error ? e.message : 'Scan failed to start';
    } finally {
      busyAction = false;
    }
  }

  async function queueAllNonCompliant(mode: 'execute' | 'dry_run') {
    busyAction = true;
    notice = '';
    try {
      const res = await apiFetch<{ count: number }>('/api/transcode/jobs', {
        method: 'POST',
        body: JSON.stringify({ all_non_compliant: true, mode })
      });
      notice = `Queued ${res.count} ${mode === 'dry_run' ? 'dry-run preview' : 'transcode'} job(s).`;
      activeTab = 'queue';
      await Promise.all([loadOverview(), loadJobs()]);
    } catch (e) {
      notice = e instanceof Error ? e.message : 'Failed to enqueue jobs';
    } finally {
      busyAction = false;
    }
  }

  async function queueSingleFile(fileId: string, mode: 'execute' | 'dry_run') {
    notice = '';
    try {
      await apiFetch('/api/transcode/jobs', {
        method: 'POST',
        body: JSON.stringify({ file_ids: [fileId], mode })
      });
      notice = mode === 'dry_run' ? 'Dry-run preview job queued.' : 'Transcode job queued.';
      await Promise.all([loadOverview(), loadJobs()]);
    } catch (e) {
      notice = e instanceof Error ? e.message : 'Failed to enqueue file';
    }
  }

  async function fixSubtitles(fileId: string) {
    notice = '';
    try {
      const res = await apiFetch<{ message: string }>(
        `/api/transcode/files/${encodeURIComponent(fileId)}/fix-subtitles`,
        { method: 'POST' }
      );
      notice = res.message || 'Updated MKV subtitle header flags.';
      await Promise.all([loadOverview(), loadFiles()]);
    } catch (e) {
      notice = e instanceof Error ? e.message : 'Subtitle header fix failed';
    }
  }

  async function toggleWorkerPause() {
    const action = worker?.paused ? 'resume' : 'pause';
    const res = await apiFetch<{ worker: WorkerState }>('/api/transcode/worker', {
      method: 'POST',
      body: JSON.stringify({ action })
    });
    worker = res.worker;
  }

  async function updateConcurrency(val: number) {
    const res = await apiFetch<{ worker: WorkerState }>('/api/transcode/worker', {
      method: 'POST',
      body: JSON.stringify({ action: 'concurrency', concurrency: val })
    });
    worker = res.worker;
  }

  async function cancelJob(id: string) {
    await apiFetch(`/api/transcode/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST' });
    await Promise.all([loadOverview(), loadJobs()]);
  }

  async function retryJob(id: string) {
    await apiFetch(`/api/transcode/jobs/${encodeURIComponent(id)}/retry`, { method: 'POST' });
    await Promise.all([loadOverview(), loadJobs()]);
  }

  async function openInspector(file: MediaFile) {
    inspectOpen = true;
    inspectLoading = true;
    inspectFile = file;
    inspectPlan = null;
    try {
      const res = await apiFetch<{ file: MediaFile; plan: TranscodePlan }>(
        `/api/transcode/files/${encodeURIComponent(file.id)}`
      );
      inspectFile = res.file;
      inspectPlan = res.plan;
    } catch {
      // keep summary file
    } finally {
      inspectLoading = false;
    }
  }

  function startEditProfile(p: TranscodeProfile) {
    editingProfile = { ...p, incompatible_audio_codecs: [...(p.incompatible_audio_codecs || [])] };
    incompatInput = (p.incompatible_audio_codecs || []).join(', ');
  }

  function startNewProfile() {
    editingProfile = {
      id: '',
      name: '',
      description: '',
      is_default: false,
      enabled: true,
      target_video_codec: 'hevc',
      prefer_qsv: true,
      cpu_fallback: true,
      video_crf: 22,
      qsv_global_quality: 23,
      skip_if_hevc: true,
      normalize_audio: true,
      target_audio_codec: 'eac3',
      target_audio_bitrate: '384k',
      target_audio_channels: 6,
      incompatible_audio_codecs: ['he-aac', 'aac_he', 'aac_he_v2', 'opus', 'dts', 'truehd'],
      enforce_english_default_audio: true,
      keep_backup: false,
      output_container: 'mkv'
    };
    incompatInput = editingProfile.incompatible_audio_codecs.join(', ');
  }

  async function saveProfile(e: SubmitEvent) {
    e.preventDefault();
    if (!editingProfile) return;
    const payload: TranscodeProfile = {
      ...editingProfile,
      incompatible_audio_codecs: incompatInput
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)
    };
    const url = payload.id
      ? `/api/transcode/profiles/${encodeURIComponent(payload.id)}`
      : '/api/transcode/profiles';
    await apiFetch(url, {
      method: payload.id ? 'PATCH' : 'POST',
      body: JSON.stringify(payload)
    });
    editingProfile = null;
    notice = 'Saved transcode rule profile.';
    await loadProfiles();
  }

  function jobTone(status: string): 'ok' | 'info' | 'warn' | 'danger' | 'muted' {
    switch (status) {
      case 'completed':
        return 'ok';
      case 'running':
        return 'info';
      case 'queued':
      case 'paused':
        return 'warn';
      case 'failed':
        return 'danger';
      default:
        return 'muted';
    }
  }

  $effect(() => {
    void refreshAll();
    void refreshMarkerStatus();
    const unsub = mediaStore.subscribe((type, data) => {
      if (type === 'marker_scan_progress') {
        void refreshMarkerStatus();
      }
      if (type === 'transcode.progress' && data && typeof data === 'object') {
        const prog = data as { job_id: string; progress_pct: number; fps: number; eta_seconds: number };
        jobs = jobs.map((j) =>
          j.id === prog.job_id
            ? { ...j, progress_pct: prog.progress_pct, fps: prog.fps, eta_seconds: prog.eta_seconds }
            : j
        );
      } else if (type === 'transcode.job_updated') {
        void Promise.all([loadOverview(), loadJobs()]);
      } else if (type === 'transcode.worker_state' && data && typeof data === 'object') {
        worker = data as WorkerState;
        if (!worker.scanning) {
          void Promise.all([loadOverview(), loadFiles()]);
        }
      } else if (type === 'transcode.scan_progress') {
        void loadOverview();
      }
    });
    return unsub;
  });
</script>

<svelte:head>
  <title>Transcode Engine — Media</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div>
      <h1>Transcode Engine</h1>
      <p class="media-subtitle">
        Native Intel QSV HEVC &amp; EAC3 5.1 audio transcoder with atomic <code>{tempDir}</code> → <code>{mediaRoot}</code> swap.
      </p>
    </div>

    <div class="media-toolbar">
      <button type="button" class="mwap-btn" disabled={busyAction || worker?.scanning} onclick={() => void triggerScan()}>
        {worker?.scanning ? `Scanning (${worker.scan_scanned}/${worker.scan_total})…` : 'Scan Library'}
      </button>
      <button type="button" class="mwap-btn" disabled={busyAction || markerRunning} onclick={() => void triggerMarkerScan()}>
        {markerRunning ? markerProgressText || 'Scanning Markers…' : 'Scan Intros, Credits & Post-Credits'}
      </button>
      <button type="button" class="mwap-btn" disabled={busyAction} onclick={() => void queueAllNonCompliant('dry_run')}>
        Dry-Run Non-Compliant
      </button>
      <button type="button" class="mwap-btn mwap-btn-primary" disabled={busyAction} onclick={() => void queueAllNonCompliant('execute')}>
        Queue All Non-Compliant
      </button>
    </div>
  </header>

  {#if notice}
    <div class="mwap-card" style="padding:0.75rem 1rem;border-color:var(--accent);">
      {notice}
    </div>
  {/if}

  <div class="stat-grid">
    <div class="stat-card">
      <span class="stat-label">Encoder Hardware</span>
      <span class="stat-value">
        {#if caps?.qsv_available}
          Intel QSV
        {:else if caps?.ffmpeg_available}
          CPU Fallback
        {:else}
          No FFmpeg
        {/if}
      </span>
      <span class="stat-sub">
        {caps?.qsv_available ? `${caps.active_encoder} (${caps.dri_device})` : caps?.active_encoder || 'Unavailable'}
      </span>
    </div>

    <div class="stat-card">
      <span class="stat-label">Total Storage Saved</span>
      <span class="stat-value">{formatBytes(stats?.total_bytes_saved || 0)}</span>
      <span class="stat-sub">{stats?.completed_jobs || 0} completed job(s)</span>
    </div>

    <div class="stat-card">
      <span class="stat-label">Needs Transcode</span>
      <span class="stat-value">{stats?.needs_transcode_count || 0} / {stats?.total_files || 0}</span>
      <span class="stat-sub">
        {stats?.non_hevc_count || 0} non-HEVC · {stats?.he_aac_51_count || 0} HE-AAC 5.1 · {stats?.missing_default_count || 0} no default eng
      </span>
    </div>

    <div class="stat-card">
      <span class="stat-label">Worker Pool</span>
      <div style="display:flex;align-items:center;gap:0.5rem;margin-top:0.15rem;">
        <span class="status-pill {worker?.paused ? 'warn' : 'ok'}">
          {worker?.paused ? 'Paused' : `${worker?.active_count || 0}/${worker?.concurrency || 1} Active`}
        </span>
        <button type="button" class="mwap-btn" style="padding:0.2rem 0.6rem;min-height:28px;font-size:0.78rem;" onclick={() => void toggleWorkerPause()}>
          {worker?.paused ? 'Resume' : 'Pause'}
        </button>
      </div>
      <label style="display:inline-flex;align-items:center;gap:0.4rem;font-size:0.78rem;color:var(--text-muted);margin-top:0.25rem;">
        <span>Concurrency:</span>
        <select
          class="mwap-input"
          style="width:auto;min-height:26px;padding:0.1rem 0.4rem;font-size:0.78rem;"
          value={worker?.concurrency || 1}
          onchange={(e) => void updateConcurrency(Number((e.currentTarget as HTMLSelectElement).value))}
        >
          {#each [1, 2, 3, 4] as c (c)}
            <option value={c}>{c}</option>
          {/each}
        </select>
      </label>
    </div>
  </div>

  <div class="seg-group" role="tablist">
    <button type="button" class:active={activeTab === 'queue'} onclick={() => (activeTab = 'queue')}>
      Live Queue ({jobs.length})
    </button>
    <button type="button" class:active={activeTab === 'library'} onclick={() => (activeTab = 'library')}>
      Scanned Library ({filesTotal})
    </button>
    <button type="button" class:active={activeTab === 'profiles'} onclick={() => (activeTab = 'profiles')}>
      Rule Profiles ({profiles.length})
    </button>
  </div>

  {#if activeTab === 'queue'}
    <div class="mwap-card" style="padding:1rem;display:flex;flex-direction:column;gap:0.75rem;">
      {#if jobs.length === 0}
        <p style="margin:0;color:var(--text-muted);">
          No transcode jobs yet. Scan your media library and queue non-compliant files or run a dry-run preview.
        </p>
      {:else}
        {#each jobs as job (job.id)}
          <div style="border:var(--card-border);background:var(--surface-bg);backdrop-filter:blur(var(--surface-blur));border-radius:10px;padding:0.85rem;display:flex;flex-direction:column;gap:0.5rem;">
            <div style="display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:0.5rem;">
              <div style="min-width:0;">
                <strong style="word-break:break-all;">{job.file_path}</strong>
                <div style="display:flex;flex-wrap:wrap;gap:0.4rem;margin-top:0.25rem;">
                  <span class="status-pill {jobTone(job.status)}">{job.status}</span>
                  {#if job.mode === 'dry_run'}
                    <span class="status-pill info">Dry Run</span>
                  {/if}
                  {#if job.encoder_used}
                    <span class="status-pill muted">{job.encoder_used}</span>
                  {/if}
                  {#if job.planned_action}
                    <span style="font-size:0.8rem;color:var(--text-muted);">{job.planned_action}</span>
                  {/if}
                </div>
              </div>
              <div style="display:flex;gap:0.4rem;">
                {#if job.status === 'queued' || job.status === 'running'}
                  <button type="button" class="mwap-btn" onclick={() => void cancelJob(job.id)}>Cancel</button>
                {/if}
                {#if job.status === 'failed' || job.status === 'cancelled'}
                  <button type="button" class="mwap-btn" onclick={() => void retryJob(job.id)}>Retry</button>
                {/if}
              </div>
            </div>

            {#if job.status === 'running' || job.progress_pct > 0}
              <div class="progress-track">
                <div class="progress-fill" style="width:{Math.min(100, Math.max(0, job.progress_pct))}%;"></div>
              </div>
              <div style="display:flex;justify-content:space-between;font-size:0.78rem;color:var(--text-muted);flex-wrap:wrap;gap:0.5rem;">
                <span>{job.progress_pct.toFixed(1)}% · {job.fps > 0 ? `${job.fps.toFixed(1)} FPS` : 'probing…'}</span>
                <span>
                  {#if job.status === 'running' && job.eta_seconds > 0}
                    ETA {formatDuration(job.eta_seconds)}
                  {:else if job.bytes_saved > 0}
                    Saved {formatBytes(job.bytes_saved)} ({formatBytes(job.original_bytes)} → {formatBytes(job.output_bytes)})
                  {/if}
                </span>
              </div>
            {/if}

            {#if job.error_message}
              <div style="font-size:0.82rem;color:var(--danger,#dc2626);">{job.error_message}</div>
            {/if}

            {#if job.mode === 'dry_run' && job.ffmpeg_command}
              <div class="code-block">{job.ffmpeg_command}</div>
            {/if}
          </div>
        {/each}
      {/if}
    </div>
  {:else if activeTab === 'library'}
    <div class="media-toolbar" style="justify-content:space-between;">
      <div class="chip-row">
        {#each [
          ['all', 'All Files'],
          ['needs_transcode', 'Needs Transcode'],
          ['he_aac_51', 'HE-AAC 5.1'],
          ['missing_default_audio', 'Missing Default Eng'],
          ['subtitle_flag_mismatch', 'MKV Subtitles'],
          ['non_hevc', 'Non-HEVC']
        ] as [key, label] (key)}
          <button
            type="button"
            class="chip-btn"
            class:active={fileFilter === key}
            onclick={() => {
              fileFilter = key;
              void loadFiles();
            }}
          >
            {label}
          </button>
        {/each}
      </div>

      <form
        class="media-toolbar"
        onsubmit={(e) => {
          e.preventDefault();
          void loadFiles();
        }}
      >
        <input class="mwap-input" placeholder="Filter by filename…" bind:value={fileSearch} />
        <button type="submit" class="mwap-btn">Filter</button>
      </form>
    </div>

    <div class="mwap-card table-scroll" style="padding:0.5rem;">
      {#if files.length === 0}
        <p style="padding:1rem;margin:0;color:var(--text-muted);">
          No indexed files match this filter. Click <strong>Scan Library</strong> above to run <code>ffprobe</code> on <code>{mediaRoot}</code>.
        </p>
      {:else}
        <table class="media-table">
          <thead>
            <tr>
              <th>File</th>
              <th>Video</th>
              <th>Audio</th>
              <th>Size</th>
              <th>Compliance</th>
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            {#each files as f (f.id)}
              <tr>
                <td>
                  <strong>{f.file_name}</strong>
                  <div style="font-size:0.76rem;color:var(--text-muted);">{f.rel_path}</div>
                </td>
                <td>
                  <span>{f.video_codec.toUpperCase() || '—'}</span>
                  {#if f.height > 0}
                    <span class="status-pill muted" style="margin-left:0.25rem;">{f.height}p{f.hdr ? ' HDR' : ''}</span>
                  {/if}
                </td>
                <td>
                  {f.audio_codec.toUpperCase() || '—'} {f.audio_channels}ch
                  {#if f.audio_profile}
                    <div style="font-size:0.74rem;color:var(--text-muted);">{f.audio_profile}</div>
                  {/if}
                </td>
                <td>{formatBytes(f.size_bytes)}</td>
                <td>
                  <div style="display:flex;flex-wrap:wrap;gap:0.25rem;">
                    {#if f.compliance_flags.length === 0}
                      <span class="status-pill ok">Compliant</span>
                    {:else}
                      {#each f.compliance_flags as fl (fl)}
                        <span class="status-pill {fl === 'he_aac_51' ? 'danger' : 'warn'}">{fl}</span>
                      {/each}
                    {/if}
                  </div>
                </td>
                <td>
                  <div style="display:flex;gap:0.35rem;flex-wrap:wrap;">
                    <button type="button" class="mwap-btn" onclick={() => void openInspector(f)}>Inspect</button>
                    {#if f.compliance_flags.includes('subtitle_flag_mismatch')}
                      <button type="button" class="mwap-btn" onclick={() => void fixSubtitles(f.id)}>Fix Subs</button>
                    {/if}
                    <button type="button" class="mwap-btn" onclick={() => void queueSingleFile(f.id, 'dry_run')}>Dry-Run</button>
                    <button type="button" class="mwap-btn mwap-btn-primary" onclick={() => void queueSingleFile(f.id, 'execute')}>Transcode</button>
                  </div>
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      {/if}
    </div>
  {:else}
    <div style="display:flex;flex-direction:column;gap:0.9rem;">
      <div style="display:flex;justify-content:flex-end;">
        <button type="button" class="mwap-btn mwap-btn-primary" onclick={startNewProfile}>New Rule Profile</button>
      </div>

      {#if editingProfile}
        <form class="mwap-card" style="padding:1.1rem;display:grid;gap:0.75rem;" onsubmit={saveProfile}>
          <h2 style="margin:0;font-size:1.05rem;">{editingProfile.id ? 'Edit Rule Profile' : 'Create Rule Profile'}</h2>
          <div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(200px,1fr));gap:0.65rem;">
            <label style="display:grid;gap:0.25rem;font-size:0.84rem;">
              <span>Name</span>
              <input class="mwap-input" required bind:value={editingProfile.name} />
            </label>
            <label style="display:grid;gap:0.25rem;font-size:0.84rem;">
              <span>Output Container</span>
              <select class="mwap-input" bind:value={editingProfile.output_container}>
                <option value="mkv">MKV (Matroska)</option>
                <option value="mp4">MP4</option>
              </select>
            </label>
            <label style="display:grid;gap:0.25rem;font-size:0.84rem;">
              <span>Intel QSV Global Quality (18-28)</span>
              <input class="mwap-input" type="number" min="15" max="35" bind:value={editingProfile.qsv_global_quality} />
            </label>
            <label style="display:grid;gap:0.25rem;font-size:0.84rem;">
              <span>CPU libx265 CRF (18-28)</span>
              <input class="mwap-input" type="number" min="15" max="35" bind:value={editingProfile.video_crf} />
            </label>
            <label style="display:grid;gap:0.25rem;font-size:0.84rem;">
              <span>Target Audio Bitrate</span>
              <input class="mwap-input" bind:value={editingProfile.target_audio_bitrate} placeholder="384k" />
            </label>
            <label style="display:grid;gap:0.25rem;font-size:0.84rem;">
              <span>Incompatible Multi-Channel Audio Codecs</span>
              <input class="mwap-input" bind:value={incompatInput} placeholder="he-aac, opus, dts, truehd" />
            </label>
          </div>
          <label style="display:grid;gap:0.25rem;font-size:0.84rem;">
            <span>Description</span>
            <input class="mwap-input" bind:value={editingProfile.description} />
          </label>
          <div style="display:flex;flex-wrap:wrap;gap:1rem;font-size:0.86rem;">
            <label><input type="checkbox" bind:checked={editingProfile.is_default} /> Default Profile</label>
            <label><input type="checkbox" bind:checked={editingProfile.prefer_qsv} /> Prefer Intel QSV (hevc_qsv)</label>
            <label><input type="checkbox" bind:checked={editingProfile.cpu_fallback} /> Allow CPU libx265 Fallback</label>
            <label><input type="checkbox" bind:checked={editingProfile.skip_if_hevc} /> Skip/Remux Video if Already HEVC</label>
            <label><input type="checkbox" bind:checked={editingProfile.normalize_audio} /> Normalize Incompatible 5.1 Audio → EAC3</label>
            <label><input type="checkbox" bind:checked={editingProfile.enforce_english_default_audio} /> Enforce disposition:a:0 default (English)</label>
            <label><input type="checkbox" bind:checked={editingProfile.keep_backup} /> Keep .bak Backup</label>
          </div>
          <div style="display:flex;gap:0.5rem;">
            <button type="submit" class="mwap-btn mwap-btn-primary">Save Profile</button>
            <button type="button" class="mwap-btn" onclick={() => (editingProfile = null)}>Cancel</button>
          </div>
        </form>
      {/if}

      {#each profiles as p (p.id)}
        <div class="mwap-card" style="padding:1rem;display:flex;justify-content:space-between;align-items:flex-start;gap:0.8rem;flex-wrap:wrap;">
          <div style="display:flex;flex-direction:column;gap:0.35rem;max-width:680px;">
            <div style="display:flex;align-items:center;gap:0.45rem;flex-wrap:wrap;">
              <strong>{p.name}</strong>
              {#if p.is_default}
                <span class="status-pill ok">Default</span>
              {/if}
              <span class="status-pill muted">{p.prefer_qsv ? 'Intel QSV → libx265' : 'CPU libx265'}</span>
              <span class="status-pill info">{p.target_audio_codec.toUpperCase()} 5.1 @ {p.target_audio_bitrate}</span>
            </div>
            <p style="margin:0;font-size:0.86rem;color:var(--text-muted);">{p.description}</p>
          </div>
          <button type="button" class="mwap-btn" onclick={() => startEditProfile(p)}>Edit</button>
        </div>
      {/each}
    </div>
  {/if}
</section>

<Dialog open={inspectOpen} title={inspectFile?.file_name || 'ffprobe Inspector'} onClose={() => (inspectOpen = false)}>
  {#if inspectLoading}
    <p style="margin:0;color:var(--text-muted);">Loading ffprobe streams and transcode plan…</p>
  {:else if inspectFile}
    <div style="display:flex;flex-direction:column;gap:0.85rem;">
      <div style="font-size:0.84rem;color:var(--text-muted);word-break:break-all;">{inspectFile.file_path}</div>

      <div style="display:flex;flex-wrap:wrap;gap:0.4rem;">
        <span class="status-pill muted">{inspectFile.video_codec.toUpperCase()} {inspectFile.width}×{inspectFile.height}</span>
        {#if inspectFile.hdr}<span class="status-pill info">HDR</span>{/if}
        <span class="status-pill muted">{formatDuration(inspectFile.duration_sec)}</span>
        <span class="status-pill muted">{formatBytes(inspectFile.size_bytes)}</span>
      </div>

      <div>
        <div class="stat-label" style="margin-bottom:0.35rem;">Audio Streams ({inspectFile.audio_streams.length})</div>
        <div class="table-scroll">
          <table class="media-table">
            <thead>
              <tr>
                <th>#</th>
                <th>Codec / Profile</th>
                <th>Channels</th>
                <th>Lang</th>
                <th>Default</th>
              </tr>
            </thead>
            <tbody>
              {#each inspectFile.audio_streams as s (s.stream_index)}
                <tr>
                  <td>a:{s.audio_index}</td>
                  <td>{s.codec.toUpperCase()} {s.profile ? `(${s.profile})` : ''}</td>
                  <td>{s.channels}ch {s.channel_layout || ''}</td>
                  <td>{s.language || 'und'}</td>
                  <td>
                    <span class="status-pill {s.is_default ? 'ok' : 'muted'}">
                      {s.is_default ? 'Default' : 'No'}
                    </span>
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </div>

      {#if inspectPlan}
        <div>
          <div class="stat-label" style="margin-bottom:0.35rem;">Planned Transcode Action</div>
          <p style="margin:0 0 0.45rem;font-size:0.88rem;">
            {inspectPlan.needs_work ? inspectPlan.summary : inspectPlan.skip_reason}
          </p>
          {#if inspectPlan.command_string}
            <div class="code-block">{inspectPlan.command_string}</div>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</Dialog>
