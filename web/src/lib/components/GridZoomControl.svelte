<script lang="ts">
  import { detectUISurface, mediaStore } from '$lib/media.svelte';

  let {
    tvToken = '',
    tvMode = false
  }: {
    tvToken?: string;
    tvMode?: boolean;
  } = $props();

  const surface = $derived(tvMode || tvToken ? 'tv' : detectUISurface(tvToken));
  const minCols = $derived(surface === 'mobile' ? 2 : 4);
  const maxCols = $derived(surface === 'mobile' ? 6 : 8);
  const cols = $derived(
    Math.min(maxCols, Math.max(minCols, mediaStore.uiPrefs.grid_columns || (surface === 'mobile' ? 3 : 6)))
  );

  function dec() {
    if (cols > minCols) mediaStore.setGridColumns(cols - 1, tvToken, surface);
  }

  function inc() {
    if (cols < maxCols) mediaStore.setGridColumns(cols + 1, tvToken, surface);
  }
</script>

<div class="zoom-pill" class:tv-zoom={tvMode} role="group" aria-label={`Grid zoom (${minCols} to ${maxCols} columns)`}>
  <button
    type="button"
    disabled={cols <= minCols}
    title="Larger tiles"
    aria-label="Zoom in"
    data-tv-focusable={tvMode ? '' : undefined}
    data-tv-topbar={tvMode ? '' : undefined}
    onclick={dec}
  >
    −
  </button>
  <span style="min-width:30px;text-align:center;font-size:0.78rem;" title={`${cols} tiles per row`}>
    {cols}×
  </span>
  <button
    type="button"
    disabled={cols >= maxCols}
    title="Smaller tiles"
    aria-label="Zoom out"
    data-tv-focusable={tvMode ? '' : undefined}
    data-tv-topbar={tvMode ? '' : undefined}
    onclick={inc}
  >
    +
  </button>
</div>

<style>
  .tv-zoom {
    background: rgba(15, 23, 42, 0.72);
    border: 0;
    color: #f8fafc;
    padding: 0.25rem 0.45rem;
  }
</style>
