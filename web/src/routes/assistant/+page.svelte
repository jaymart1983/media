<script lang="ts">
  import { AiThreadPanel } from '@mwap/ui';
</script>

<svelte:head>
  <title>Assistant — Media</title>
</svelte:head>

<section class="media-page">
  <header class="media-header">
    <div>
      <h1>Media AI Assistant</h1>
      <p class="media-subtitle">
        Ask questions about streaming availability, transcode rules, and media stack diagnostics.
      </p>
    </div>
  </header>

  <AiThreadPanel />
</section>
