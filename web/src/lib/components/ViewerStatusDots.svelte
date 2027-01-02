<script lang="ts">
  import type { ViewerStatusBadge } from '$lib/media.svelte';

  let {
    statuses = [],
    filterViewerId = '',
    position = 'corner'
  }: {
    statuses?: ViewerStatusBadge[];
    filterViewerId?: string;
    position?: 'corner' | 'inline';
  } = $props();

  const visibleDots = $derived.by(() => {
    const list = (statuses || []).filter((s) => s.watched || s.in_progress);
    if (!filterViewerId) return list.slice(0, 6);
    return list.filter((s) => s.viewer_id === filterViewerId).slice(0, 6);
  });
</script>

{#if visibleDots.length > 0}
  <span
    class="viewer-dots"
    class:viewer-dots-corner={position === 'corner'}
    class:viewer-dots-inline={position === 'inline'}
    aria-hidden="true"
  >
    {#each visibleDots as dot (dot.viewer_id)}
      <span
        class="viewer-dot"
        class:watched={dot.watched}
        class:in-progress={!dot.watched && dot.in_progress}
        style="--dot-color:{dot.color || '#7c3aed'};"
        title={dot.watched ? `${dot.name}: Watched` : `${dot.name}: In progress`}
      ></span>
    {/each}
  </span>
{/if}

<style>
  .viewer-dots {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    pointer-events: none;
  }

  .viewer-dots-corner {
    position: absolute;
    top: 6px;
    right: 6px;
    z-index: 3;
    padding: 3px 5px;
    border-radius: 999px;
    background: rgba(5, 8, 18, 0.72);
    backdrop-filter: blur(4px);
  }

  .viewer-dots-inline {
    vertical-align: middle;
  }

  .viewer-dot {
    width: 8px;
    height: 8px;
    border-radius: 999px;
    flex-shrink: 0;
    box-sizing: border-box;
  }

  .viewer-dot.watched {
    background: var(--dot-color);
    box-shadow: 0 0 0 1px rgba(0, 0, 0, 0.45);
  }

  .viewer-dot.in-progress {
    background: conic-gradient(var(--dot-color) 0deg 210deg, transparent 210deg 360deg);
    border: 1.5px solid var(--dot-color);
    box-shadow: 0 0 0 1px rgba(0, 0, 0, 0.45);
  }
</style>
