<script lang="ts">
  import { mediaStore } from '$lib/media.svelte';

  let {
    tvToken = '',
    tvMode = false
  }: {
    tvToken?: string;
    tvMode?: boolean;
  } = $props();

  const cols = $derived(mediaStore.uiPrefs.grid_columns);

  function dec() {
    if (cols > 4) mediaStore.setGridColumns(cols - 1, tvToken);
  }

  function inc() {
    if (cols < 8) mediaStore.setGridColumns(cols + 1, tvToken);
  }
</script>

<div class="zoom-pill" class:tv-zoom={tvMode} role="group" aria-label="Grid zoom (4 to 8 columns)">
  <button
    type="button"
    disabled={cols <= 4}
    title="Larger tiles (fewer per row)"
    aria-label="Zoom in (fewer columns)"
    data-tv-focusable={tvMode ? '' : undefined}
    data-tv-topbar={tvMode ? '' : undefined}
    onclick={dec}
  >
    −
  </button>
  <span style="min-width:34px;text-align:center;font-size:0.78rem;" title="{cols} tiles per row">
    {cols}×
  </span>
  <button
    type="button"
    disabled={cols >= 8}
    title="Smaller tiles (more per row)"
    aria-label="Zoom out (more columns)"
    data-tv-focusable={tvMode ? '' : undefined}
    data-tv-topbar={tvMode ? '' : undefined}
    onclick={inc}
  >
    +
  </button>
</div>

<style>
  .tv-zoom {
    background: rgba(30, 41, 59, 0.8);
    border-color: rgba(148, 163, 184, 0.28);
    color: #f8fafc;
    padding: 0.25rem 0.45rem;
  }
</style>
