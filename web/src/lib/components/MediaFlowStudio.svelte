<script lang="ts">
  import { onMount } from 'svelte';
  import { apiFetch } from '@mwap/ui';

  interface MediaFlowNode {
    id: string;
    kind: string;
    title: string;
    subtitle: string;
    x: number;
    y: number;
    enabled: boolean;
    config: Record<string, unknown>;
  }

  interface MediaFlowEdge {
    id: string;
    from: string;
    to: string;
    label: string;
    branch?: string;
  }

  interface MediaFlowGraph {
    version: number;
    nodes: MediaFlowNode[];
    edges: MediaFlowEdge[];
  }

  interface MediaFlowRecord {
    id: string;
    name: string;
    description: string;
    kind: 'non_library_catalog' | 'download_pipeline' | 'custom' | string;
    enabled: boolean;
    locked: boolean;
    graph: MediaFlowGraph;
    sort_order: number;
    last_run_at?: string;
  }

  interface SourceOption {
    key: string;
    name: string;
    category: 'streaming' | 'feed';
    provider_id?: number;
    color: string;
  }

  interface OptionItem {
    code: string;
    name: string;
  }

  interface FlowCatalogMeta {
    sources: SourceOption[];
    regions: OptionItem[];
    languages: OptionItem[];
  }

  interface FlowSimSample {
    title: string;
    year?: number;
    media_type?: string;
    original_language?: string;
    origin_country?: string[];
    vote_count?: number;
    vote_average?: number;
    poster_url?: string;
    reason?: string;
  }

  interface FlowSimResult {
    flow_id: string;
    kind: string;
    summary: string;
    node_values: Record<string, { count: number; display: string; active: boolean; note?: string }>;
    edge_values: Record<string, { count: number; display: string; active: boolean }>;
    accepted: FlowSimSample[];
    rejected: FlowSimSample[];
    policy_hash?: string;
  }

  const NODE_W = 240;
  const NODE_H = 88;
  const CANVAS_W = 1520;
  const CANVAS_H = 580;

  let loading = $state(true);
  let errorMsg = $state('');
  let notice = $state<{ tone: 'ok' | 'danger'; text: string } | null>(null);

  let flows = $state<MediaFlowRecord[]>([]);
  let meta = $state<FlowCatalogMeta>({ sources: [], regions: [], languages: [] });
  let activeFlowId = $state('flow_non_library');

  let viewMode = $state<'canvas' | 'list'>('canvas');
  let selectedNodeId = $state('');
  let dirty = $state(false);
  let saving = $state(false);
  let simulating = $state(false);
  let simulation = $state<FlowSimResult | null>(null);

  // New flow modal/inline state
  let creatingFlow = $state(false);
  let newFlowName = $state('');
  let newFlowKind = $state<'custom' | 'non_library_catalog' | 'download_pipeline'>('custom');

  // Wire draft
  let wireTargetId = $state('');
  let wireLabel = $state('Next');
  let wireBranch = $state('');
  let customTermDraft = $state('');

  // Canvas zoom & pan
  let zoom = $state(0.86);
  let panX = $state(16);
  let panY = $state(24);
  let draggingNodeId = $state<string | null>(null);
  let dragStartClientX = 0;
  let dragStartClientY = 0;
  let dragNodeOrigX = 0;
  let dragNodeOrigY = 0;
  let panning = $state(false);
  let panStartX = 0;
  let panStartY = 0;
  let panOrigX = 0;
  let panOrigY = 0;

  const activeFlow = $derived.by(
    () => flows.find((f) => f.id === activeFlowId) || flows[0] || null
  );

  const selectedNode = $derived.by(() => {
    if (!activeFlow) return null;
    return activeFlow.graph.nodes.find((n) => n.id === selectedNodeId) || activeFlow.graph.nodes[0] || null;
  });

  const nodeById = $derived.by(() => {
    const map = new Map<string, MediaFlowNode>();
    if (activeFlow) {
      for (const n of activeFlow.graph.nodes) map.set(n.id, n);
    }
    return map;
  });

  const outgoingEdges = $derived.by(() => {
    if (!activeFlow || !selectedNode) return [];
    return activeFlow.graph.edges.filter((e) => e.from === selectedNode.id);
  });

  const streamingSources = $derived(meta.sources.filter((s) => s.category === 'streaming'));
  const feedSources = $derived(meta.sources.filter((s) => s.category === 'feed'));

  onMount(() => {
    if (typeof window !== 'undefined' && window.innerWidth < 820) {
      viewMode = 'list';
    }
    void loadFlows();
  });

  async function loadFlows() {
    loading = true;
    errorMsg = '';
    try {
      const res = await apiFetch<{ flows: MediaFlowRecord[]; meta: FlowCatalogMeta }>('/api/flows');
      flows = res.flows || [];
      meta = res.meta || { sources: [], regions: [], languages: [] };
      if (!flows.some((f) => f.id === activeFlowId) && flows.length > 0) {
        activeFlowId = flows[0].id;
      }
      const cur = flows.find((f) => f.id === activeFlowId);
      if (cur && cur.graph.nodes.length > 0) {
        selectedNodeId = cur.graph.nodes[0].id;
      }
      dirty = false;
    } catch (e) {
      errorMsg = e instanceof Error ? e.message : 'Failed to load Media Flows';
    } finally {
      loading = false;
    }
  }

  function selectFlowTab(id: string) {
    activeFlowId = id;
    simulation = null;
    dirty = false;
    const cur = flows.find((f) => f.id === id);
    selectedNodeId = cur?.graph.nodes[0]?.id || '';
  }

  function mutateActiveFlow(updater: (f: MediaFlowRecord) => MediaFlowRecord) {
    flows = flows.map((f) => (f.id === activeFlowId ? updater(f) : f));
    dirty = true;
  }

  function updateNode(nodeId: string, patch: Partial<MediaFlowNode>) {
    mutateActiveFlow((f) => ({
      ...f,
      graph: {
        ...f.graph,
        nodes: f.graph.nodes.map((n) => (n.id === nodeId ? { ...n, ...patch } : n))
      }
    }));
  }

  function getStrArray(cfg: Record<string, unknown>, key: string): string[] {
    const raw = cfg?.[key];
    if (Array.isArray(raw)) return raw.filter((v): v is string => typeof v === 'string');
    return [];
  }

  function toggleConfigArrayItem(node: MediaFlowNode, key: string, item: string) {
    const cur = getStrArray(node.config, key);
    const next = cur.includes(item) ? cur.filter((x) => x !== item) : [...cur, item];
    setNodeConfig(node.id, key, next);
  }

  function setNodeConfig(nodeId: string, key: string, value: unknown) {
    mutateActiveFlow((f) => ({
      ...f,
      graph: {
        ...f.graph,
        nodes: f.graph.nodes.map((n) => {
          if (n.id !== nodeId) return n;
          const nextCfg = { ...(n.config || {}), [key]: value };
          const nextSub = summarizeNode(n.kind, nextCfg, n.subtitle);
          return { ...n, config: nextCfg, subtitle: nextSub };
        })
      }
    }));
  }

  function summarizeNode(kind: string, cfg: Record<string, unknown>, fallback: string): string {
    if (kind === 'sources') {
      const list = getStrArray(cfg, 'sources');
      return list.length === 0 ? 'No sources selected' : `${list.length} active sources`;
    }
    if (kind === 'region') {
      const regs = getStrArray(cfg, 'regions');
      const strict = Boolean(cfg.strict_origin_country);
      return `${regs.length ? regs.join(', ') : 'Any'}${strict ? ' · Strict origin' : ''}`;
    }
    if (kind === 'language') {
      const langs = getStrArray(cfg, 'languages');
      const flags: string[] = [];
      if (cfg.no_dubbed_foreign) flags.push('No dubs');
      if (cfg.no_subtitled_only) flags.push('No sub-only');
      return `${langs.length ? langs.map((l) => l.toUpperCase()).join(', ') : 'Any'}${flags.length ? ' · ' + flags.join(' · ') : ''}`;
    }
    if (kind === 'quality_gate' || kind === 'condition') {
      const votes = Number(cfg.min_vote_count || 0);
      const rating = Number(cfg.min_rating || 0);
      const parts: string[] = [];
      if (votes > 0) parts.push(`Votes ≥ ${votes}`);
      if (rating > 0) parts.push(`★ ≥ ${rating}`);
      if (cfg.exclude_owned) parts.push('Hide owned');
      return parts.join(' · ') || 'Pass all';
    }
    if (kind === 'destination') {
      const tgts = getStrArray(cfg, 'targets');
      return tgts.length ? `Feeds ${tgts.map((t) => (t === 'for_you' ? 'For You' : 'Discover')).join(' & ')}` : 'No destination';
    }
    if (kind === 'cam_filter') {
      const terms = getStrArray(cfg, 'blocked_terms');
      return cfg.reject_cam_ts ? `Block CAM/TS + ${terms.length} terms` : 'CAM filter paused';
    }
    if (kind === 'library_dest') {
      return `${String(cfg.movie_folder || '/media/Movies')} · ${String(cfg.tv_folder || '/media/TV')}`;
    }
    return fallback;
  }

  function addNode(kind: string) {
    if (!activeFlow) return;
    const id = `n_${kind}_${Date.now().toString(36).slice(-4)}`;
    const count = activeFlow.graph.nodes.length;
    const x = 60 + (count % 4) * 285;
    const y = 320 + Math.floor(count / 4) * 130;

    const presets: Record<string, { title: string; subtitle: string; config: Record<string, unknown> }> = {
      sources: { title: 'Sources', subtitle: 'Streaming & Cinema', config: { sources: ['netflix', 'cinema'] } },
      region: { title: 'Region Filter', subtitle: 'US · Strict origin', config: { regions: ['US'], strict_origin_country: true } },
      language: { title: 'Language Filter', subtitle: 'EN · No dubs · No sub-only', config: { languages: ['en'], no_dubbed_foreign: true, no_subtitled_only: true } },
      quality_gate: { title: 'IF Quality Gate', subtitle: 'Votes ≥ 40 · Hide owned', config: { min_vote_count: 40, min_rating: 0, exclude_owned: true, exclude_adult: true } },
      destination: { title: 'Non-Library Table', subtitle: 'Feeds Discover & For You', config: { targets: ['discover', 'for_you'] } },
      search_source: { title: 'Search Newznab', subtitle: '2160p / 1080p', config: { resolutions: ['2160p', '1080p'], min_size_mb: 250, max_size_mb: 45000 } },
      cam_filter: { title: 'IF NOT CAM / TS', subtitle: 'Block CAM, TS, KORSUB', config: { reject_cam_ts: true, blocked_terms: ['cam', 'ts', 'telesync', 'hdcam', 'korsub'] } },
      av_check: { title: 'Video & Audio Fix', subtitle: 'HEVC QSV + EAC3 5.1', config: { target_video: 'hevc', target_audio: 'eac3_51', auto_transcode_qsv: true } },
      subtitle_check: { title: 'Subtitles Check & Fix', subtitle: 'Keep English · Fix forced', config: { keep_english: true, fix_forced_flags: true } },
      rename_rule: { title: 'Rename & Organize', subtitle: '{Title} ({Year})', config: { movie_template: '{Title} ({Year})/{Title} ({Year}).{ext}', tv_template: '{Show}/Season {Season}/{Show} - S{SS}E{EE} - {Title}.{ext}' } },
      library_dest: { title: 'Library Destination', subtitle: '/media/Movies · /media/TV', config: { movie_folder: '/media/Movies', tv_folder: '/media/TV' } }
    };
    const preset = presets[kind] || { title: kind, subtitle: 'Custom rule node', config: {} };
    const node: MediaFlowNode = {
      id,
      kind,
      title: preset.title,
      subtitle: preset.subtitle,
      x,
      y,
      enabled: true,
      config: preset.config
    };
    mutateActiveFlow((f) => ({
      ...f,
      graph: { ...f.graph, nodes: [...f.graph.nodes, node] }
    }));
    selectedNodeId = id;
  }

  function deleteNode(nodeId: string) {
    if (!activeFlow) return;
    mutateActiveFlow((f) => ({
      ...f,
      graph: {
        ...f.graph,
        nodes: f.graph.nodes.filter((n) => n.id !== nodeId),
        edges: f.graph.edges.filter((e) => e.from !== nodeId && e.to !== nodeId)
      }
    }));
    if (selectedNodeId === nodeId) {
      selectedNodeId = activeFlow.graph.nodes.find((n) => n.id !== nodeId)?.id || '';
    }
  }

  function addEdge(fromId: string, toId: string, label: string, branch = '') {
    if (!activeFlow || !fromId || !toId || fromId === toId) return;
    if (activeFlow.graph.edges.some((e) => e.from === fromId && e.to === toId)) return;
    const edge: MediaFlowEdge = {
      id: `e_${Date.now().toString(36)}`,
      from: fromId,
      to: toId,
      label: label.trim() || 'Flow',
      branch
    };
    mutateActiveFlow((f) => ({
      ...f,
      graph: { ...f.graph, edges: [...f.graph.edges, edge] }
    }));
    wireTargetId = '';
  }

  function removeEdge(edgeId: string) {
    mutateActiveFlow((f) => ({
      ...f,
      graph: { ...f.graph, edges: f.graph.edges.filter((e) => e.id !== edgeId) }
    }));
  }

  async function saveActiveFlow() {
    if (!activeFlow) return;
    saving = true;
    notice = null;
    try {
      const res = await apiFetch<{ flow: MediaFlowRecord }>(`/api/flows/${encodeURIComponent(activeFlow.id)}`, {
        method: 'PUT',
        body: JSON.stringify({
          name: activeFlow.name,
          description: activeFlow.description,
          enabled: activeFlow.enabled,
          graph: activeFlow.graph
        })
      });
      flows = flows.map((f) => (f.id === res.flow.id ? res.flow : f));
      dirty = false;
      notice = { tone: 'ok', text: `Saved "${res.flow.name}" — active live on Discover, For You & TV.` };
    } catch (e) {
      notice = { tone: 'danger', text: e instanceof Error ? e.message : 'Save failed' };
    } finally {
      saving = false;
    }
  }

  async function resetActiveFlow() {
    if (!activeFlow || !activeFlow.locked) return;
    if (!confirm(`Reset "${activeFlow.name}" back to defaults?`)) return;
    saving = true;
    notice = null;
    try {
      const res = await apiFetch<{ flow: MediaFlowRecord }>(
        `/api/flows/${encodeURIComponent(activeFlow.id)}/reset`,
        { method: 'POST', body: '{}' }
      );
      flows = flows.map((f) => (f.id === res.flow.id ? res.flow : f));
      dirty = false;
      simulation = null;
      notice = { tone: 'ok', text: `Reset "${res.flow.name}" to default flow.` };
    } catch (e) {
      notice = { tone: 'danger', text: e instanceof Error ? e.message : 'Reset failed' };
    } finally {
      saving = false;
    }
  }

  async function runSimulation() {
    if (!activeFlow) return;
    simulating = true;
    notice = null;
    try {
      simulation = await apiFetch<FlowSimResult>(
        `/api/flows/${encodeURIComponent(activeFlow.id)}/simulate`,
        {
          method: 'POST',
          body: JSON.stringify({ kind: activeFlow.kind, graph: activeFlow.graph })
        }
      );
    } catch (e) {
      notice = { tone: 'danger', text: e instanceof Error ? e.message : 'Simulation failed' };
    } finally {
      simulating = false;
    }
  }

  async function createNewFlow(e: SubmitEvent) {
    e.preventDefault();
    const name = newFlowName.trim();
    if (!name) return;
    saving = true;
    try {
      const created = await apiFetch<MediaFlowRecord>('/api/flows', {
        method: 'POST',
        body: JSON.stringify({ name, kind: newFlowKind })
      });
      flows = [...flows, created];
      activeFlowId = created.id;
      selectedNodeId = created.graph.nodes[0]?.id || '';
      newFlowName = '';
      creatingFlow = false;
      dirty = false;
    } catch (err) {
      notice = { tone: 'danger', text: err instanceof Error ? err.message : 'Failed to create flow' };
    } finally {
      saving = false;
    }
  }

  async function deleteCurrentFlow() {
    if (!activeFlow || activeFlow.locked) return;
    if (!confirm(`Delete flow "${activeFlow.name}"?`)) return;
    try {
      await apiFetch(`/api/flows/${encodeURIComponent(activeFlow.id)}`, { method: 'DELETE' });
      flows = flows.filter((f) => f.id !== activeFlow.id);
      activeFlowId = flows[0]?.id || '';
      selectedNodeId = flows[0]?.graph.nodes[0]?.id || '';
      simulation = null;
    } catch (err) {
      notice = { tone: 'danger', text: err instanceof Error ? err.message : 'Delete failed' };
    }
  }

  // Canvas pointer dragging & panning
  function startNodeDrag(e: PointerEvent, node: MediaFlowNode) {
    e.stopPropagation();
    selectedNodeId = node.id;
    draggingNodeId = node.id;
    dragStartClientX = e.clientX;
    dragStartClientY = e.clientY;
    dragNodeOrigX = node.x;
    dragNodeOrigY = node.y;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
  }

  function startPan(e: PointerEvent) {
    if (draggingNodeId) return;
    panning = true;
    panStartX = e.clientX;
    panStartY = e.clientY;
    panOrigX = panX;
    panOrigY = panY;
  }

  function onPointerMove(e: PointerEvent) {
    if (draggingNodeId) {
      const dx = (e.clientX - dragStartClientX) / zoom;
      const dy = (e.clientY - dragStartClientY) / zoom;
      const nx = Math.max(8, Math.min(CANVAS_W - NODE_W - 8, Math.round(dragNodeOrigX + dx)));
      const ny = Math.max(8, Math.min(CANVAS_H - NODE_H - 8, Math.round(dragNodeOrigY + dy)));
      updateNode(draggingNodeId, { x: nx, y: ny });
    } else if (panning) {
      panX = panOrigX + (e.clientX - panStartX);
      panY = panOrigY + (e.clientY - panStartY);
    }
  }

  function stopDragOrPan() {
    draggingNodeId = null;
    panning = false;
  }

  function wireGeometry(edge: MediaFlowEdge): { d: string; mx: number; my: number } | null {
    const a = nodeById.get(edge.from);
    const b = nodeById.get(edge.to);
    if (!a || !b) return null;
    const x1 = a.x + NODE_W;
    const y1 = a.y + NODE_H / 2;
    const x2 = b.x;
    const y2 = b.y + NODE_H / 2;
    const dx = Math.max(60, Math.abs(x2 - x1) * 0.45);
    const d = `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`;
    return { d, mx: (x1 + x2) / 2, my: (y1 + y2) / 2 };
  }

  function nodeKindBadge(kind: string): string {
    const map: Record<string, string> = {
      sources: 'SOURCES',
      region: 'REGION',
      language: 'LANGUAGE',
      quality_gate: 'IF / GATE',
      condition: 'IF / THEN',
      destination: 'NON-LIBRARY',
      search_source: 'SEARCH',
      cam_filter: 'CAM / TS',
      av_check: 'AV FIX',
      subtitle_check: 'SUBTITLES',
      rename_rule: 'RENAME',
      library_dest: 'LIBRARY'
    };
    return map[kind] || kind.toUpperCase();
  }

  function nodeAccent(kind: string): string {
    switch (kind) {
      case 'sources':
      case 'search_source':
        return '#06b6d4';
      case 'region':
      case 'av_check':
        return '#3b82f6';
      case 'language':
      case 'subtitle_check':
        return '#8b5cf6';
      case 'quality_gate':
      case 'condition':
      case 'cam_filter':
        return '#f59e0b';
      case 'rename_rule':
        return '#ec4899';
      case 'destination':
      case 'library_dest':
        return '#10b981';
      default:
        return '#7c3aed';
    }
  }
</script>

<section class="flow-studio">
  <!-- Multi-Tab Node-RED Flow Selector Bar -->
  <div class="flow-tabs-row">
    <div class="chip-row" role="tablist" aria-label="Media Flows">
      {#each flows as f (f.id)}
        <button
          type="button"
          role="tab"
          class="chip-btn"
          class:active={activeFlow?.id === f.id}
          aria-selected={activeFlow?.id === f.id}
          onclick={() => selectFlowTab(f.id)}
        >
          <span
            class="chip-dot"
            style="background:{f.enabled ? '#10b981' : '#64748b'};"
          ></span>
          <span>{f.name}</span>
        </button>
      {/each}
      <button
        type="button"
        class="chip-btn"
        onclick={() => (creatingFlow = !creatingFlow)}
      >
        + New Flow
      </button>
    </div>

    {#if activeFlow}
      <div class="media-toolbar">
        <div class="seg-group" role="group" aria-label="View mode">
          <button type="button" class:active={viewMode === 'canvas'} onclick={() => (viewMode = 'canvas')}>Canvas</button>
          <button type="button" class:active={viewMode === 'list'} onclick={() => (viewMode = 'list')}>List</button>
        </div>

        {#if viewMode === 'canvas'}
          <div class="seg-group" role="group" aria-label="Zoom">
            <button type="button" onclick={() => (zoom = Math.max(0.55, +(zoom - 0.1).toFixed(2)))}>−</button>
            <button type="button" onclick={() => { zoom = 0.86; panX = 16; panY = 24; }}>{Math.round(zoom * 100)}%</button>
            <button type="button" onclick={() => (zoom = Math.min(1.25, +(zoom + 0.1).toFixed(2)))}>+</button>
          </div>
        {/if}

        <button type="button" class="mwap-btn" disabled={simulating} onclick={() => void runSimulation()}>
          {simulating ? 'Testing…' : '▶ Test Flow'}
        </button>

        {#if activeFlow.locked}
          <button type="button" class="mwap-btn" disabled={saving} onclick={() => void resetActiveFlow()}>
            Reset
          </button>
        {:else}
          <button type="button" class="mwap-btn" disabled={saving} onclick={() => void deleteCurrentFlow()}>
            Delete
          </button>
        {/if}

        <button type="button" class="mwap-btn mwap-btn-primary" disabled={saving} onclick={() => void saveActiveFlow()}>
          {saving ? 'Saving…' : dirty ? 'Save Flow ●' : 'Save Flow'}
        </button>
      </div>
    {/if}
  </div>

  {#if creatingFlow}
    <form class="mwap-card" style="padding:0.85rem 1rem;display:flex;flex-wrap:wrap;gap:0.55rem;align-items:center;" onsubmit={createNewFlow}>
      <input
        class="mwap-input"
        style="flex:1 1 200px;"
        placeholder="Flow name (e.g. Kids Anime Routing)"
        bind:value={newFlowName}
      />
      <select class="mwap-input" style="width:auto;" bind:value={newFlowKind}>
        <option value="custom">Custom Flow</option>
        <option value="non_library_catalog">Non-Library Catalog</option>
        <option value="download_pipeline">Download Pipeline</option>
      </select>
      <button type="submit" class="mwap-btn mwap-btn-primary" disabled={saving || !newFlowName.trim()}>Create</button>
      <button type="button" class="mwap-btn" onclick={() => (creatingFlow = false)}>Cancel</button>
    </form>
  {/if}

  {#if notice}
    <div class="mwap-card" style="padding:0.65rem 0.9rem;color:{notice.tone === 'ok' ? '#4ade80' : '#f87171'};font-size:0.88rem;">
      {notice.text}
    </div>
  {/if}
  {#if errorMsg}
    <div class="mwap-card" style="padding:0.75rem 0.9rem;color:#f87171;">{errorMsg}</div>
  {/if}

  {#if loading && !activeFlow}
    <div class="mwap-card" style="padding:1.25rem;color:var(--text-muted);">Loading Media Flows…</div>
  {:else if activeFlow}
    <!-- Add Node Palette + Flow Enable Switch -->
    <div class="mwap-card" style="padding:0.65rem 0.9rem;display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:0.6rem;">
      <div class="chip-row">
        <span style="font-size:0.78rem;color:var(--text-muted);font-weight:700;">+ Add Node:</span>
        {#if activeFlow.kind === 'download_pipeline'}
          <button type="button" class="chip-btn" onclick={() => addNode('search_source')}>+ Search</button>
          <button type="button" class="chip-btn" onclick={() => addNode('cam_filter')}>+ CAM / TS Gate</button>
          <button type="button" class="chip-btn" onclick={() => addNode('av_check')}>+ Video/Audio Fix</button>
          <button type="button" class="chip-btn" onclick={() => addNode('subtitle_check')}>+ Subtitles Fix</button>
          <button type="button" class="chip-btn" onclick={() => addNode('rename_rule')}>+ Rename</button>
          <button type="button" class="chip-btn" onclick={() => addNode('library_dest')}>+ Library Dest</button>
        {:else}
          <button type="button" class="chip-btn" onclick={() => addNode('sources')}>+ Sources</button>
          <button type="button" class="chip-btn" onclick={() => addNode('region')}>+ Region</button>
          <button type="button" class="chip-btn" onclick={() => addNode('language')}>+ Language</button>
          <button type="button" class="chip-btn" onclick={() => addNode('quality_gate')}>+ IF Quality Gate</button>
          <button type="button" class="chip-btn" onclick={() => addNode('destination')}>+ Non-Library Table</button>
        {/if}
      </div>

      <label style="display:inline-flex;align-items:center;gap:0.45rem;font-size:0.84rem;font-weight:600;cursor:pointer;">
        <input
          type="checkbox"
          checked={activeFlow.enabled}
          onchange={(e) => mutateActiveFlow((f) => ({ ...f, enabled: (e.currentTarget as HTMLInputElement).checked }))}
        />
        <span>{activeFlow.enabled ? 'Flow Active' : 'Flow Paused'}</span>
      </label>
    </div>

    <!-- Main Workspace: Interactive SVG Canvas (or List View) + Right Node Inspector -->
    <div class="flow-workspace">
      {#if viewMode === 'canvas'}
        <div
          class="canvas-viewport"
          role="application"
          aria-label="Interactive Node-RED Media Flow Canvas"
          onpointerdown={startPan}
          onpointermove={onPointerMove}
          onpointerup={stopDragOrPan}
          onpointercancel={stopDragOrPan}
        >
          <div
            class="canvas-stage"
            style="width:{CANVAS_W}px;height:{CANVAS_H}px;transform:translate({panX}px,{panY}px) scale({zoom});"
          >
            <svg class="wires-svg" width={CANVAS_W} height={CANVAS_H} viewBox="0 0 {CANVAS_W} {CANVAS_H}" aria-hidden="true">
              {#each activeFlow.graph.edges as edge (edge.id)}
                {@const g = wireGeometry(edge)}
                {@const rt = simulation?.edge_values?.[edge.id]}
                {#if g}
                  <path
                    d={g.d}
                    class="wire-path"
                    class:wire-then={edge.branch === 'then'}
                    class:wire-inactive={rt && !rt.active}
                  />
                  <g transform="translate({g.mx},{g.my})">
                    <rect x="-48" y="-11" width="96" height="22" rx="11" class="wire-pill" class:active={rt?.active} />
                    <text x="0" y="4" text-anchor="middle" class="wire-text">
                      {rt ? `${edge.label} · ${rt.display}` : edge.label}
                    </text>
                  </g>
                {/if}
              {/each}
            </svg>

            {#each activeFlow.graph.nodes as node (node.id)}
              {@const rt = simulation?.node_values?.[node.id]}
              {@const isSel = selectedNode?.id === node.id}
              <div
                class="flow-node"
                class:selected={isSel}
                class:disabled={!node.enabled}
                style="left:{node.x}px;top:{node.y}px;width:{NODE_W}px;min-height:{NODE_H}px;--node-accent:{nodeAccent(node.kind)};"
                role="button"
                tabindex="0"
                aria-pressed={isSel}
                onpointerdown={(e) => startNodeDrag(e, node)}
                onkeydown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    selectedNodeId = node.id;
                  }
                }}
              >
                {#if node.kind !== 'sources' && node.kind !== 'search_source'}
                  <span class="port port-in" aria-hidden="true"></span>
                {/if}
                {#if node.kind !== 'destination' && node.kind !== 'library_dest'}
                  <span class="port port-out" aria-hidden="true"></span>
                {/if}

                <div class="node-head">
                  <span class="node-tag">{nodeKindBadge(node.kind)}</span>
                  {#if rt}
                    <strong class="node-stat">{rt.display}</strong>
                  {:else if !node.enabled}
                    <span class="node-paused">Paused</span>
                  {/if}
                </div>
                <div class="node-title">{node.title}</div>
                <div class="node-sub">{node.subtitle}</div>
              </div>
            {/each}
          </div>
        </div>
      {:else}
        <div class="list-view">
          {#each activeFlow.graph.nodes as node, idx (node.id)}
            {@const rt = simulation?.node_values?.[node.id]}
            <button
              type="button"
              class="list-node"
              class:selected={selectedNode?.id === node.id}
              style="--node-accent:{nodeAccent(node.kind)};"
              onclick={() => (selectedNodeId = node.id)}
            >
              <div style="display:flex;align-items:center;gap:0.5rem;justify-content:space-between;width:100%;">
                <div style="display:flex;align-items:center;gap:0.45rem;">
                  <span class="node-tag">{idx + 1}. {nodeKindBadge(node.kind)}</span>
                  <strong>{node.title}</strong>
                </div>
                {#if rt}
                  <span class="status-pill info">{rt.display}</span>
                {/if}
              </div>
              <div style="font-size:0.8rem;color:var(--text-muted);">{node.subtitle}</div>
            </button>
          {/each}
        </div>
      {/if}

      <!-- Right-Hand Node Inspector -->
      {#if selectedNode}
        <aside class="mwap-card node-inspector" aria-label="Node inspector">
          <div style="display:flex;align-items:center;justify-content:space-between;gap:0.5rem;">
            <span class="node-tag" style="--node-accent:{nodeAccent(selectedNode.kind)};">
              {nodeKindBadge(selectedNode.kind)}
            </span>
            <label style="display:inline-flex;align-items:center;gap:0.35rem;font-size:0.82rem;cursor:pointer;">
              <input
                type="checkbox"
                checked={selectedNode.enabled}
                onchange={(e) => updateNode(selectedNode.id, { enabled: (e.currentTarget as HTMLInputElement).checked })}
              />
              <span>Enabled</span>
            </label>
          </div>

          <label class="insp-field">
            <span>Node Title</span>
            <input
              class="mwap-input"
              value={selectedNode.title}
              oninput={(e) => updateNode(selectedNode.id, { title: (e.currentTarget as HTMLInputElement).value })}
            />
          </label>

          {#if selectedNode.kind === 'sources'}
            {@const activeSrcs = getStrArray(selectedNode.config, 'sources')}
            <div class="insp-group">
              <div class="insp-label">Streaming Services ({activeSrcs.filter((k) => streamingSources.some((s) => s.key === k)).length})</div>
              <div class="pill-wrap">
                {#each streamingSources as src (src.key)}
                  {@const on = activeSrcs.includes(src.key)}
                  <button
                    type="button"
                    class="chip-btn"
                    class:active={on}
                    onclick={() => toggleConfigArrayItem(selectedNode, 'sources', src.key)}
                  >
                    <span class="chip-dot" style="background:{src.color};"></span>
                    <span>{src.name}</span>
                  </button>
                {/each}
              </div>
            </div>

            <div class="insp-group">
              <div class="insp-label">Cinema &amp; Curated Feeds</div>
              <div class="pill-wrap">
                {#each feedSources as src (src.key)}
                  {@const on = activeSrcs.includes(src.key)}
                  <button
                    type="button"
                    class="chip-btn"
                    class:active={on}
                    onclick={() => toggleConfigArrayItem(selectedNode, 'sources', src.key)}
                  >
                    <span class="chip-dot" style="background:{src.color};"></span>
                    <span>{src.name}</span>
                  </button>
                {/each}
              </div>
            </div>
          {:else if selectedNode.kind === 'region'}
            {@const activeRegs = getStrArray(selectedNode.config, 'regions')}
            <div class="insp-group">
              <div class="insp-label">Allowed Regions</div>
              <div class="pill-wrap">
                {#each meta.regions as reg (reg.code)}
                  <button
                    type="button"
                    class="chip-btn"
                    class:active={activeRegs.includes(reg.code)}
                    onclick={() => toggleConfigArrayItem(selectedNode, 'regions', reg.code)}
                  >
                    {reg.name} ({reg.code})
                  </button>
                {/each}
              </div>
            </div>
            <label class="insp-check">
              <input
                type="checkbox"
                checked={Boolean(selectedNode.config.strict_origin_country)}
                onchange={(e) => setNodeConfig(selectedNode.id, 'strict_origin_country', (e.currentTarget as HTMLInputElement).checked)}
              />
              <span>Strict origin country (block foreign-produced titles)</span>
            </label>
          {:else if selectedNode.kind === 'language'}
            {@const activeLangs = getStrArray(selectedNode.config, 'languages')}
            <div class="insp-group">
              <div class="insp-label">Allowed Original Languages</div>
              <div class="pill-wrap">
                {#each meta.languages as lang (lang.code)}
                  <button
                    type="button"
                    class="chip-btn"
                    class:active={activeLangs.includes(lang.code)}
                    onclick={() => toggleConfigArrayItem(selectedNode, 'languages', lang.code)}
                  >
                    {lang.name}
                  </button>
                {/each}
              </div>
            </div>
            <label class="insp-check">
              <input
                type="checkbox"
                checked={Boolean(selectedNode.config.no_dubbed_foreign)}
                onchange={(e) => setNodeConfig(selectedNode.id, 'no_dubbed_foreign', (e.currentTarget as HTMLInputElement).checked)}
              />
              <span>No English-dubbed foreign titles</span>
            </label>
            <label class="insp-check">
              <input
                type="checkbox"
                checked={Boolean(selectedNode.config.no_subtitled_only)}
                onchange={(e) => setNodeConfig(selectedNode.id, 'no_subtitled_only', (e.currentTarget as HTMLInputElement).checked)}
              />
              <span>No subtitle-only foreign titles</span>
            </label>
          {:else if selectedNode.kind === 'quality_gate' || selectedNode.kind === 'condition'}
            <label class="insp-field">
              <span>Minimum TMDB Vote Count</span>
              <input
                type="number"
                class="mwap-input"
                min={0}
                max={10000}
                value={Number(selectedNode.config.min_vote_count || 0)}
                oninput={(e) => setNodeConfig(selectedNode.id, 'min_vote_count', Number((e.currentTarget as HTMLInputElement).value) || 0)}
              />
            </label>
            <label class="insp-field">
              <span>Minimum Rating (0–10)</span>
              <input
                type="number"
                step="0.5"
                class="mwap-input"
                min={0}
                max={10}
                value={Number(selectedNode.config.min_rating || 0)}
                oninput={(e) => setNodeConfig(selectedNode.id, 'min_rating', Number((e.currentTarget as HTMLInputElement).value) || 0)}
              />
            </label>
            <label class="insp-check">
              <input
                type="checkbox"
                checked={Boolean(selectedNode.config.exclude_owned)}
                onchange={(e) => setNodeConfig(selectedNode.id, 'exclude_owned', (e.currentTarget as HTMLInputElement).checked)}
              />
              <span>Hide titles already in Library</span>
            </label>
          {:else if selectedNode.kind === 'destination'}
            {@const targets = getStrArray(selectedNode.config, 'targets')}
            <div class="insp-group">
              <div class="insp-label">Feeds Destination Tables</div>
              <div class="pill-wrap">
                <button
                  type="button"
                  class="chip-btn"
                  class:active={targets.includes('discover')}
                  onclick={() => toggleConfigArrayItem(selectedNode, 'targets', 'discover')}
                >
                  Discover
                </button>
                <button
                  type="button"
                  class="chip-btn"
                  class:active={targets.includes('for_you')}
                  onclick={() => toggleConfigArrayItem(selectedNode, 'targets', 'for_you')}
                >
                  For You
                </button>
              </div>
            </div>
          {:else if selectedNode.kind === 'cam_filter'}
            {@const terms = getStrArray(selectedNode.config, 'blocked_terms')}
            <label class="insp-check">
              <input
                type="checkbox"
                checked={Boolean(selectedNode.config.reject_cam_ts)}
                onchange={(e) => setNodeConfig(selectedNode.id, 'reject_cam_ts', (e.currentTarget as HTMLInputElement).checked)}
              />
              <span>Reject CAM / Telesync / Screener releases</span>
            </label>
            <div class="insp-group">
              <div class="insp-label">Blocked Terms ({terms.length})</div>
              <div class="pill-wrap">
                {#each terms as term (term)}
                  <button
                    type="button"
                    class="chip-btn active"
                    title="Remove term"
                    onclick={() => toggleConfigArrayItem(selectedNode, 'blocked_terms', term)}
                  >
                    {term} ✕
                  </button>
                {/each}
              </div>
              <div style="display:flex;gap:0.4rem;margin-top:0.35rem;">
                <input
                  class="mwap-input"
                  placeholder="Add blocked keyword…"
                  bind:value={customTermDraft}
                />
                <button
                  type="button"
                  class="mwap-btn"
                  onclick={() => {
                    const t = customTermDraft.trim().toLowerCase();
                    if (t && !terms.includes(t)) {
                      setNodeConfig(selectedNode.id, 'blocked_terms', [...terms, t]);
                    }
                    customTermDraft = '';
                  }}
                >
                  Add
                </button>
              </div>
            </div>
          {:else if selectedNode.kind === 'av_check'}
            <label class="insp-field">
              <span>Target Video Codec</span>
              <select
                class="mwap-input"
                value={String(selectedNode.config.target_video || 'hevc')}
                onchange={(e) => setNodeConfig(selectedNode.id, 'target_video', (e.currentTarget as HTMLSelectElement).value)}
              >
                <option value="hevc">H.265 / HEVC (Intel QSV)</option>
                <option value="h264">H.264 / AVC</option>
                <option value="copy">Direct Copy (No Video Transcode)</option>
              </select>
            </label>
            <label class="insp-field">
              <span>Target Audio Track</span>
              <select
                class="mwap-input"
                value={String(selectedNode.config.target_audio || 'eac3_51')}
                onchange={(e) => setNodeConfig(selectedNode.id, 'target_audio', (e.currentTarget as HTMLSelectElement).value)}
              >
                <option value="eac3_51">EAC3 / AC3 5.1 Surround</option>
                <option value="aac_51">AAC 5.1 / Stereo</option>
                <option value="copy">Original Audio</option>
              </select>
            </label>
            <label class="insp-check">
              <input
                type="checkbox"
                checked={Boolean(selectedNode.config.auto_transcode_qsv)}
                onchange={(e) => setNodeConfig(selectedNode.id, 'auto_transcode_qsv', (e.currentTarget as HTMLInputElement).checked)}
              />
              <span>Auto-transcode incompatible files with QSV</span>
            </label>
          {:else if selectedNode.kind === 'subtitle_check'}
            <label class="insp-check">
              <input
                type="checkbox"
                checked={Boolean(selectedNode.config.keep_english)}
                onchange={(e) => setNodeConfig(selectedNode.id, 'keep_english', (e.currentTarget as HTMLInputElement).checked)}
              />
              <span>Keep &amp; verify English subtitles</span>
            </label>
            <label class="insp-check">
              <input
                type="checkbox"
                checked={Boolean(selectedNode.config.fix_forced_flags)}
                onchange={(e) => setNodeConfig(selectedNode.id, 'fix_forced_flags', (e.currentTarget as HTMLInputElement).checked)}
              />
              <span>Fix MKV forced/default subtitle flags</span>
            </label>
          {:else if selectedNode.kind === 'rename_rule'}
            <label class="insp-field">
              <span>Movie Rename Template</span>
              <input
                class="mwap-input"
                value={String(selectedNode.config.movie_template || '')}
                oninput={(e) => setNodeConfig(selectedNode.id, 'movie_template', (e.currentTarget as HTMLInputElement).value)}
              />
            </label>
            <label class="insp-field">
              <span>TV Episode Rename Template</span>
              <input
                class="mwap-input"
                value={String(selectedNode.config.tv_template || '')}
                oninput={(e) => setNodeConfig(selectedNode.id, 'tv_template', (e.currentTarget as HTMLInputElement).value)}
              />
            </label>
          {:else if selectedNode.kind === 'library_dest'}
            <label class="insp-field">
              <span>Movies Library Folder</span>
              <input
                class="mwap-input"
                value={String(selectedNode.config.movie_folder || '/media/Movies')}
                oninput={(e) => setNodeConfig(selectedNode.id, 'movie_folder', (e.currentTarget as HTMLInputElement).value)}
              />
            </label>
            <label class="insp-field">
              <span>TV Shows Library Folder</span>
              <input
                class="mwap-input"
                value={String(selectedNode.config.tv_folder || '/media/TV')}
                oninput={(e) => setNodeConfig(selectedNode.id, 'tv_folder', (e.currentTarget as HTMLInputElement).value)}
              />
            </label>
          {/if}

          <!-- Outgoing Wire Connections -->
          <div class="insp-group" style="padding-top:0.5rem;">
            <div class="insp-label">Outgoing Wires</div>
            {#if outgoingEdges.length > 0}
              <div style="display:flex;flex-direction:column;gap:0.35rem;">
                {#each outgoingEdges as edge (edge.id)}
                  <div style="display:flex;align-items:center;justify-content:space-between;gap:0.4rem;padding:0.35rem 0.55rem;border-radius:8px;background:color-mix(in srgb,var(--surface-2,var(--surface)) 75%,transparent);font-size:0.8rem;">
                    <span>→ <strong>{nodeById.get(edge.to)?.title || edge.to}</strong> ({edge.label})</span>
                    <button type="button" class="mwap-btn" style="padding:0.15rem 0.45rem;min-height:24px;font-size:0.72rem;" onclick={() => removeEdge(edge.id)}>
                      ✕
                    </button>
                  </div>
                {/each}
              </div>
            {/if}
            <div style="display:flex;gap:0.35rem;flex-wrap:wrap;margin-top:0.35rem;">
              <select class="mwap-input" style="flex:1 1 130px;min-height:32px;padding:0.25rem 0.5rem;font-size:0.8rem;" bind:value={wireTargetId}>
                <option value="">Connect to node…</option>
                {#each activeFlow.graph.nodes.filter((n) => n.id !== selectedNode.id) as target (target.id)}
                  <option value={target.id}>{target.title}</option>
                {/each}
              </select>
              <button
                type="button"
                class="mwap-btn"
                style="min-height:32px;padding:0.25rem 0.65rem;font-size:0.8rem;"
                disabled={!wireTargetId}
                onclick={() => addEdge(selectedNode.id, wireTargetId, wireLabel, wireBranch)}
              >
                + Wire
              </button>
            </div>
          </div>

          <div style="display:flex;justify-content:flex-end;padding-top:0.35rem;">
            <button
              type="button"
              class="mwap-btn"
              style="color:#f87171;font-size:0.8rem;padding:0.3rem 0.65rem;"
              onclick={() => deleteNode(selectedNode.id)}
            >
              Remove Node
            </button>
          </div>
        </aside>
      {/if}
    </div>

    <!-- Live Simulation Results Preview -->
    {#if simulation}
      <section class="mwap-card" style="padding:1rem;display:flex;flex-direction:column;gap:0.85rem;">
        <div style="display:flex;justify-content:space-between;align-items:center;gap:0.5rem;flex-wrap:wrap;">
          <strong>{simulation.summary}</strong>
          <button type="button" class="mwap-btn" style="padding:0.2rem 0.6rem;font-size:0.78rem;" onclick={() => (simulation = null)}>
            Dismiss
          </button>
        </div>

        <div class="sim-cols">
          <div>
            <div class="insp-label" style="color:#4ade80;margin-bottom:0.45rem;">
              Passed ({simulation.accepted.length})
            </div>
            <div class="sim-list">
              {#each simulation.accepted as item (`acc-${item.title}-${item.year || 0}`)}
                <div class="sim-row">
                  <strong>{item.title}{#if item.year} ({item.year}){/if}</strong>
                  <span class="sim-meta">
                    {#if item.original_language}{item.original_language.toUpperCase()} · {/if}
                    {#if item.vote_count}{item.vote_count} votes · {/if}
                    {item.reason}
                  </span>
                </div>
              {/each}
            </div>
          </div>

          <div>
            <div class="insp-label" style="color:#f87171;margin-bottom:0.45rem;">
              Filtered Out ({simulation.rejected.length})
            </div>
            <div class="sim-list">
              {#if simulation.rejected.length === 0}
                <div class="sim-meta">No sampled titles rejected.</div>
              {:else}
                {#each simulation.rejected as item (`rej-${item.title}-${item.year || 0}`)}
                  <div class="sim-row sim-row-rej">
                    <strong>{item.title}{#if item.year} ({item.year}){/if}</strong>
                    <span class="sim-meta">{item.reason}</span>
                  </div>
                {/each}
              {/if}
            </div>
          </div>
        </div>
      </section>
    {/if}
  {/if}
</section>

<style>
  .flow-studio {
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
    min-width: 0;
  }

  .flow-tabs-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 0.65rem;
  }

  .flow-workspace {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 330px;
    gap: 0.9rem;
    align-items: start;
  }

  @media (max-width: 980px) {
    .flow-workspace {
      grid-template-columns: minmax(0, 1fr);
    }
  }

  .canvas-viewport {
    position: relative;
    height: 500px;
    border-radius: 16px;
    background:
      radial-gradient(circle at 1px 1px, rgba(148, 163, 184, 0.14) 1px, transparent 0),
      color-mix(in srgb, var(--surface) 65%, var(--bg));
    background-size: 22px 22px;
    overflow: hidden;
    cursor: grab;
    touch-action: none;
    user-select: none;
  }

  .canvas-viewport:active {
    cursor: grabbing;
  }

  .canvas-stage {
    position: relative;
    transform-origin: 0 0;
  }

  .wires-svg {
    position: absolute;
    inset: 0;
    pointer-events: none;
  }

  .wire-path {
    fill: none;
    stroke: color-mix(in srgb, var(--accent) 75%, #94a3b8);
    stroke-width: 3;
    stroke-linecap: round;
  }

  .wire-path.wire-then {
    stroke: #10b981;
  }

  .wire-path.wire-inactive {
    stroke: rgba(148, 163, 184, 0.35);
    stroke-dasharray: 6 5;
  }

  .wire-pill {
    fill: #0f172a;
    opacity: 0.92;
  }

  .wire-pill.active {
    fill: var(--accent, #7c3aed);
  }

  .wire-text {
    fill: #f8fafc;
    font-size: 10.5px;
    font-weight: 700;
  }

  .flow-node {
    position: absolute;
    padding: 0.65rem 0.78rem;
    border-radius: 12px;
    background: color-mix(in srgb, var(--surface) 92%, #0b1120);
    box-shadow: 0 12px 28px -14px rgba(0, 0, 0, 0.72), inset 4px 0 0 var(--node-accent, #7c3aed);
    cursor: move;
    display: flex;
    flex-direction: column;
    gap: 0.22rem;
    transition: transform 120ms ease, box-shadow 120ms ease;
  }

  .flow-node.selected {
    outline: 2.5px solid var(--node-accent, var(--accent));
    outline-offset: 2px;
    z-index: 6;
  }

  .flow-node.disabled {
    opacity: 0.48;
  }

  .port {
    position: absolute;
    top: 50%;
    width: 11px;
    height: 11px;
    border-radius: 999px;
    background: var(--node-accent, var(--accent));
    transform: translateY(-50%);
  }

  .port-in {
    left: -5px;
  }

  .port-out {
    right: -5px;
  }

  .node-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.4rem;
  }

  .node-tag {
    font-size: 0.66rem;
    font-weight: 800;
    letter-spacing: 0.05em;
    padding: 0.12rem 0.42rem;
    border-radius: 6px;
    background: color-mix(in srgb, var(--node-accent, var(--accent)) 22%, transparent);
    color: var(--node-accent, var(--accent));
  }

  .node-stat {
    font-size: 0.74rem;
    color: #38bdf8;
    font-variant-numeric: tabular-nums;
  }

  .node-paused {
    font-size: 0.7rem;
    color: var(--text-muted);
  }

  .node-title {
    font-size: 0.92rem;
    font-weight: 700;
    line-height: 1.2;
  }

  .node-sub {
    font-size: 0.75rem;
    color: var(--text-muted);
    line-height: 1.25;
  }

  .list-view {
    display: flex;
    flex-direction: column;
    gap: 0.55rem;
  }

  .list-node {
    width: 100%;
    border: 0;
    border-radius: 12px;
    padding: 0.75rem 0.9rem;
    background: color-mix(in srgb, var(--surface) 88%, var(--bg));
    box-shadow: inset 4px 0 0 var(--node-accent, #7c3aed);
    color: inherit;
    font: inherit;
    text-align: left;
    display: flex;
    flex-direction: column;
    gap: 0.28rem;
    cursor: pointer;
  }

  .list-node.selected {
    outline: 2px solid var(--node-accent, var(--accent));
    outline-offset: 2px;
  }

  .node-inspector {
    padding: 1rem;
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
  }

  .insp-field {
    display: flex;
    flex-direction: column;
    gap: 0.28rem;
    font-size: 0.82rem;
    font-weight: 600;
  }

  .insp-group {
    display: flex;
    flex-direction: column;
    gap: 0.42rem;
  }

  .insp-label {
    font-size: 0.74rem;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.04em;
    color: var(--text-muted);
  }

  .pill-wrap {
    display: flex;
    flex-wrap: wrap;
    gap: 0.36rem;
  }

  .insp-check {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    font-size: 0.84rem;
    cursor: pointer;
  }

  .sim-cols {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
    gap: 0.85rem;
  }

  .sim-list {
    display: flex;
    flex-direction: column;
    gap: 0.4rem;
    max-height: 260px;
    overflow-y: auto;
  }

  .sim-row {
    padding: 0.45rem 0.65rem;
    border-radius: 8px;
    background: color-mix(in srgb, var(--surface-2, var(--surface)) 75%, transparent);
    display: flex;
    flex-direction: column;
    gap: 0.12rem;
    font-size: 0.82rem;
  }

  .sim-row-rej {
    background: color-mix(in srgb, #dc2626 12%, var(--surface));
  }

  .sim-meta {
    font-size: 0.74rem;
    color: var(--text-muted);
  }
</style>
