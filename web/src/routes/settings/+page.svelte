<script lang="ts">
  import { AppearanceSettingsPanel, ProfileSettingsPanel, type ProfileSettingsTab } from '@mwap/ui';
  import { mediaStore } from '$lib/media.svelte';

  // Profile includes Profile, Security & Sessions (built into ProfileSettingsPanel),
  // Appearance (universal v0.15.0 dynamic theme & movable layout engine), and Notifications.
  // App configuration tabs (Native Stack, Playback & UI, Connected AI & MCP) live on /config!
  const extraTabs = $derived<ProfileSettingsTab[]>([
    { id: 'appearance', label: 'Appearance', icon: 'palette', content: appearanceTab },
    { id: 'notifications', label: 'Notifications', icon: 'bell', content: notificationsTab }
  ]);
</script>

<svelte:head>
  <title>Profile &amp; Appearance — Media</title>
</svelte:head>

{#snippet appearanceTab()}
  <AppearanceSettingsPanel />
{/snippet}

{#snippet notificationsTab()}
  <div style="display:flex;flex-direction:column;gap:0.5rem;">
    <h2 style="margin:0;font-size:1.1rem;">Notifications</h2>
    <p style="margin:0;color:var(--text-muted);font-size:0.9rem;">
      Real-time Native Usenet download progress, QSV transcode updates, library scan completions, and daily Gemini AI Media Audit alerts stream automatically over SSE.
    </p>
  </div>
{/snippet}

<section class="media-page">
  <ProfileSettingsPanel
    user={mediaStore.me?.user ?? null}
    me={mediaStore.me}
    {extraTabs}
    onUpdated={() => void mediaStore.refresh()}
  />
</section>
