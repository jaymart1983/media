<script lang="ts">
  let {
    value = '',
    onInput,
    onClear,
    onClose
  }: {
    value: string;
    onInput: (next: string) => void;
    onClear: () => void;
    onClose: () => void;
  } = $props();

  let numMode = $state(false);
  let rowIdx = $state(0);
  let colIdx = $state(0);
  let kbdEl = $state<HTMLDivElement | null>(null);

  const ALPHA_ROWS = [
    ['Q', 'W', 'E', 'R', 'T', 'Y', 'U', 'I', 'O', 'P'],
    ['A', 'S', 'D', 'F', 'G', 'H', 'J', 'K', 'L'],
    ['Z', 'X', 'C', 'V', 'B', 'N', 'M', '⌫'],
    ['123', 'Space', 'Clear', 'Done']
  ];

  const NUM_ROWS = [
    ['1', '2', '3', '4', '5', '6', '7', '8', '9', '0'],
    ['-', ':', '&', "'", '.', ',', '!', '?', '/'],
    ['(', ')', '#', '+', '@', '*', '⌫'],
    ['ABC', 'Space', 'Clear', 'Done']
  ];

  const rows = $derived(numMode ? NUM_ROWS : ALPHA_ROWS);

  function pressKey(k: string) {
    if (k === 'Done') {
      onClose();
      return;
    }
    if (k === '123') {
      numMode = true;
      rowIdx = 0;
      colIdx = 0;
      focusCell(0, 0);
      return;
    }
    if (k === 'ABC') {
      numMode = false;
      rowIdx = 0;
      colIdx = 0;
      focusCell(0, 0);
      return;
    }
    if (k === 'Clear') {
      onClear();
      return;
    }
    if (k === '⌫') {
      onInput(value.slice(0, -1));
      return;
    }
    if (k === 'Space') {
      onInput(value + ' ');
      return;
    }
    onInput(value + k.toLowerCase());
  }

  function focusCell(r: number, c: number) {
    const clampedR = Math.max(0, Math.min(rows.length - 1, r));
    const clampedC = Math.max(0, Math.min(rows[clampedR].length - 1, c));
    rowIdx = clampedR;
    colIdx = clampedC;
    queueMicrotask(() => {
      const btn = kbdEl?.querySelector<HTMLElement>(
        `[data-kbd-r="${clampedR}"][data-kbd-c="${clampedC}"]`
      );
      btn?.focus({ preventScroll: true });
    });
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape' || e.key === 'Backspace') {
      e.preventDefault();
      e.stopPropagation();
      onClose();
      return;
    }
    if (e.key === 'ArrowRight') {
      e.preventDefault();
      e.stopPropagation();
      const rowLen = rows[rowIdx].length;
      focusCell(rowIdx, (colIdx + 1) % rowLen);
      return;
    }
    if (e.key === 'ArrowLeft') {
      e.preventDefault();
      e.stopPropagation();
      const rowLen = rows[rowIdx].length;
      focusCell(rowIdx, (colIdx - 1 + rowLen) % rowLen);
      return;
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      e.stopPropagation();
      if (rowIdx < rows.length - 1) {
        const nextRow = rowIdx + 1;
        const frac = colIdx / Math.max(1, rows[rowIdx].length - 1);
        const mappedCol = Math.round(frac * (rows[nextRow].length - 1));
        focusCell(nextRow, mappedCol);
      }
      return;
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault();
      e.stopPropagation();
      if (rowIdx > 0) {
        const prevRow = rowIdx - 1;
        const frac = colIdx / Math.max(1, rows[rowIdx].length - 1);
        const mappedCol = Math.round(frac * (rows[prevRow].length - 1));
        focusCell(prevRow, mappedCol);
      } else {
        onClose();
      }
      return;
    }
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      e.stopPropagation();
      pressKey(rows[rowIdx][colIdx]);
    }
  }

  $effect(() => {
    focusCell(0, 0);
  });
</script>

<!-- Compact Upper-Right 1/3 TV Keyboard: leaves left 2/3 for live results & lower-right for preview -->
<div
  bind:this={kbdEl}
  class="tv-compact-kbd"
  role="dialog"
  aria-label="On-screen keyboard"
  tabindex={-1}
  onkeydown={handleKeydown}
>
  {#each rows as row, r (r)}
    <div class="kbd-row">
      {#each row as keyLabel, c (keyLabel)}
        <button
          type="button"
          class="kbd-key"
          class:kbd-wide={keyLabel === 'Space'}
          class:kbd-action={keyLabel === 'Done' || keyLabel === '123' || keyLabel === 'ABC' || keyLabel === 'Clear' || keyLabel === '⌫'}
          class:kbd-done={keyLabel === 'Done'}
          data-tv-focusable
          data-kbd-r={r}
          data-kbd-c={c}
          onfocus={() => {
            rowIdx = r;
            colIdx = c;
          }}
          onclick={() => pressKey(keyLabel)}
        >
          {keyLabel}
        </button>
      {/each}
    </div>
  {/each}
</div>

<style>
  .tv-compact-kbd {
    position: fixed;
    top: calc(var(--tv-topbar-h, 58px) + 0.55rem);
    right: 1rem;
    width: calc(33.33% - 1.5rem);
    min-width: 280px;
    max-width: 440px;
    max-height: 36vh;
    z-index: 65;
    padding: 0.55rem 0.6rem;
    border-radius: 14px;
    background: color-mix(in srgb, var(--tv-surface, #0d1324) 94%, #000);
    border: 1px solid rgba(255, 255, 255, 0.14);
    box-shadow: 0 20px 44px rgba(0, 0, 0, 0.72);
    display: flex;
    flex-direction: column;
    gap: 0.34rem;
    backdrop-filter: blur(12px);
  }

  .kbd-row {
    display: flex;
    gap: 0.28rem;
    justify-content: center;
  }

  .kbd-key {
    flex: 1 1 0;
    min-width: 0;
    height: 34px;
    padding: 0 0.25rem;
    border: 0;
    border-radius: 8px;
    background: #141a2b;
    color: #f8fafc;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 700;
    cursor: pointer;
    display: grid;
    place-items: center;
    transition: background-color 110ms ease, filter 110ms ease, box-shadow 110ms ease;
  }

  .kbd-wide {
    flex: 2.2 1 0;
  }

  .kbd-action {
    background: #1d253b;
    font-size: 0.76rem;
  }

  .kbd-done {
    background: color-mix(in srgb, var(--tv-accent, #7c3aed) 45%, #121622);
  }

  .kbd-key:hover,
  .kbd-key:focus,
  .kbd-key:focus-visible {
    outline: none;
    background: var(--tv-accent, #7c3aed);
    color: #ffffff;
    box-shadow: 0 0 14px color-mix(in srgb, var(--tv-accent, #7c3aed) 65%, transparent);
  }

  .kbd-key:active {
    filter: brightness(1.38);
  }
</style>
