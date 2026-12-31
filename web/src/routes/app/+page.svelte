<script lang="ts">
  let digits = $state('');
  let submitting = $state(false);
  let errorMsg = $state('');
  let downloadUrl = $state('');
  let filename = $state('media-tv-latest.apk');
  let origin = $state('');

  const keypad = ['1', '2', '3', '4', '5', '6', '7', '8', '9', 'Clear', '0', '⌫'];

  function pressKey(k: string) {
    errorMsg = '';
    if (k === 'Clear') {
      digits = '';
      return;
    }
    if (k === '⌫') {
      digits = digits.slice(0, -1);
      return;
    }
    if (digits.length < 4 && /^[0-9]$/.test(k)) {
      digits = digits + k;
      if (digits.length === 4) {
        void redeemCode();
      }
    }
  }

  async function redeemCode(e?: SubmitEvent) {
    e?.preventDefault();
    if (submitting || digits.trim().length !== 4) return;
    submitting = true;
    errorMsg = '';
    downloadUrl = '';
    try {
      const res = await fetch('/api/app/redeem', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ code: digits.trim() })
      });
      const data = (await res.json()) as {
        ok?: boolean;
        download_url?: string;
        filename?: string;
        error?: string;
      };
      if (!res.ok || !data.download_url) {
        errorMsg = data.error || `HTTP ${res.status}`;
        digits = '';
        return;
      }
      downloadUrl = data.download_url;
      if (data.filename) filename = data.filename;
      // Trigger direct APK download automatically for Downloader / TV browsers
      window.location.href = data.download_url;
    } catch {
      errorMsg = 'Network error verifying code. Please try again.';
    } finally {
      submitting = false;
    }
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key >= '0' && e.key <= '9' && document.activeElement?.tagName !== 'INPUT') {
      pressKey(e.key);
      return;
    }
    if (e.key === 'Backspace' && document.activeElement?.tagName !== 'INPUT') {
      pressKey('⌫');
      return;
    }
    if (!['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight'].includes(e.key)) return;
    const candidates = Array.from(document.querySelectorAll<HTMLElement>('[data-app-focusable]')).filter(
      (el) => el.offsetParent !== null && !el.hasAttribute('disabled')
    );
    if (candidates.length === 0) return;
    const active = document.activeElement as HTMLElement | null;
    if (!active || !candidates.includes(active)) {
      e.preventDefault();
      candidates[0].focus();
      return;
    }
    e.preventDefault();
    const aRect = active.getBoundingClientRect();
    const ax = aRect.left + aRect.width / 2;
    const ay = aRect.top + aRect.height / 2;
    let best: HTMLElement | null = null;
    let bestScore = Infinity;
    for (const el of candidates) {
      if (el === active) continue;
      const r = el.getBoundingClientRect();
      const dx = r.left + r.width / 2 - ax;
      const dy = r.top + r.height / 2 - ay;
      let primary = 0;
      let secondary = 0;
      if (e.key === 'ArrowRight' && dx > 10) {
        primary = dx;
        secondary = Math.abs(dy);
      } else if (e.key === 'ArrowLeft' && dx < -10) {
        primary = -dx;
        secondary = Math.abs(dy);
      } else if (e.key === 'ArrowDown' && dy > 10) {
        primary = dy;
        secondary = Math.abs(dx);
      } else if (e.key === 'ArrowUp' && dy < -10) {
        primary = -dy;
        secondary = Math.abs(dx);
      } else {
        continue;
      }
      const score = primary + secondary * 2.2;
      if (score < bestScore) {
        bestScore = score;
        best = el;
      }
    }
    best?.focus();
  }

  $effect(() => {
    origin = window.location.origin;
  });
</script>

<svelte:head>
  <title>Download Media TV App</title>
</svelte:head>

<svelte:window onkeydown={handleKeydown} />

<main class="app-gate-shell">
  <section class="app-gate-card">
    <img src="/logo.svg" alt="Media" width="64" height="64" />
    <h1>Download Media for Google TV</h1>
    <p class="app-gate-sub">
      Enter the <strong>4-digit code</strong> from <strong style="color:#a78bfa;">{origin ? `${origin}/link` : '/link'}</strong> on your phone or computer.
    </p>

    {#if downloadUrl}
      <div class="app-success-box">
        <strong style="color:#4ade80;font-size:1.15rem;">Code verified! Starting auto-linked download…</strong>
        <p style="margin:0;color:#cbd5e1;font-size:0.95rem;">
          Your server URL &amp; link code are embedded inside this APK — once installed, open Media and it will connect automatically. If the download did not start, click below:
        </p>
        <a href={downloadUrl} download={filename} class="app-btn app-btn-primary" data-app-focusable>
          ⬇ Download {filename}
        </a>
      </div>
    {:else}
      <form class="app-code-form" onsubmit={redeemCode}>
        <input
          class="app-code-input"
          type="text"
          inputmode="numeric"
          pattern="[0-9]*"
          maxlength={4}
          placeholder="0000"
          aria-label="4-digit download code"
          bind:value={digits}
          data-app-focusable
        />
        <button
          type="submit"
          class="app-btn app-btn-primary"
          disabled={submitting || digits.trim().length !== 4}
          data-app-focusable
        >
          {submitting ? 'Verifying…' : 'Unlock APK Download'}
        </button>
      </form>

      {#if errorMsg}
        <div role="alert" class="app-error">{errorMsg}</div>
      {/if}

      <div class="app-keypad" role="group" aria-label="TV Remote Numeric Keypad">
        {#each keypad as k (k)}
          <button
            type="button"
            class="app-key"
            data-app-focusable
            onclick={() => pressKey(k)}
          >
            {k}
          </button>
        {/each}
      </div>
    {/if}
  </section>
</main>

<style>
  .app-gate-shell {
    min-height: 100dvh;
    background: radial-gradient(circle at top right, #1e1b4b 0%, #090d16 58%, #04060b 100%);
    color: #f8fafc;
    display: grid;
    place-items: center;
    padding: 1.5rem;
    font-family: system-ui, -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif;
  }

  .app-gate-card {
    width: min(540px, 96vw);
    background: rgba(15, 23, 42, 0.9);
    border: 2px solid rgba(124, 58, 237, 0.45);
    border-radius: 24px;
    padding: 2rem;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 1.1rem;
    text-align: center;
    box-shadow: 0 24px 60px rgba(0, 0, 0, 0.55);
  }

  .app-gate-card h1 {
    margin: 0;
    font-size: clamp(1.5rem, 3.5vw, 2rem);
  }

  .app-gate-sub {
    margin: 0;
    color: #cbd5e1;
    font-size: 1rem;
    line-height: 1.45;
  }

  .app-code-form {
    width: 100%;
    display: flex;
    flex-direction: column;
    gap: 0.75rem;
    align-items: center;
  }

  .app-code-input {
    width: 240px;
    text-align: center;
    font-size: 2.6rem;
    font-weight: 800;
    letter-spacing: 0.32em;
    padding: 0.65rem 1rem;
    border-radius: 16px;
    border: 2px solid rgba(148, 163, 184, 0.35);
    background: #020617;
    color: #fff;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  }

  .app-keypad {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 0.65rem;
    width: min(320px, 100%);
  }

  .app-key,
  .app-btn {
    background: rgba(30, 41, 59, 0.85);
    color: #f8fafc;
    border: 2px solid transparent;
    border-radius: 14px;
    padding: 0.85rem 1.2rem;
    font: inherit;
    font-size: 1.2rem;
    font-weight: 700;
    cursor: pointer;
    text-decoration: none;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    transition: transform 120ms ease, border-color 120ms ease, box-shadow 120ms ease;
  }

  .app-btn-primary {
    background: #7c3aed;
    color: #fff;
  }

  .app-key:focus-visible,
  .app-btn:focus-visible,
  .app-code-input:focus-visible {
    outline: none;
    border-color: #38bdf8;
    box-shadow: 0 0 0 4px rgba(56, 189, 248, 0.45);
    transform: scale(1.04);
  }

  .app-error {
    width: 100%;
    padding: 0.75rem 1rem;
    border-radius: 12px;
    background: rgba(220, 38, 38, 0.16);
    border: 1px solid #ef4444;
    color: #fecaca;
    font-size: 0.92rem;
  }

  .app-success-box {
    width: 100%;
    display: flex;
    flex-direction: column;
    gap: 0.85rem;
    align-items: center;
    padding: 1rem;
    border-radius: 16px;
    background: rgba(22, 163, 74, 0.12);
    border: 1px solid #22c55e;
  }
</style>
