<script lang="ts">
  import '../app.css';
  import type { Snippet } from 'svelte';
  import { page } from '$app/state';
  import { apiFetch, AppShell, SignInCard, themeStore, type NavItem } from '@mwap/ui';
  import ActivityDrawer from '$lib/components/ActivityDrawer.svelte';
  import { mediaStore } from '$lib/media.svelte';

  let { children }: { children: Snippet } = $props();

  const isTVMode = $derived(page.url.pathname === '/tv' || page.url.pathname.startsWith('/tv/'));
  const isCodeGatedAppPage = $derived(page.url.pathname === '/app');

  const navItems = $derived.by<NavItem[]>(() => {
    // Primary 5-Tab Unified Cinema Navigation (Home, TV, Movies, Discover, Save for Later)
    const primary: NavItem[] = [
      { href: '/', label: 'Home' },
      { href: '/tv-shows', label: 'TV' },
      { href: '/movies', label: 'Movies' },
      { href: '/discover', label: 'Discover' },
      { href: '/for-you', label: 'For You' },
      { href: '/saved', label: 'Saved' }
    ];
    // Admin / Ops tools shown ONLY in Web UI & PWA sidebar (never in /tv 10-foot mode)
    const ops: NavItem[] = [
      {
        href: '/downloads',
        label: 'Downloads',
        badge: mediaStore.downloadsBadge || undefined
      },
      {
        href: '/activity',
        label: 'Activity',
        badge: mediaStore.parentalAlertsBadge || undefined
      },
      {
        href: '/transcode',
        label: 'Transcode',
        badge: mediaStore.transcodeBadge || undefined
      },
      {
        href: '/audit',
        label: 'AI Audit',
        badge: mediaStore.auditBadge || undefined
      },
      { href: '/assistant', label: 'Assistant' },
      { href: '/flows', label: 'Flows & Rules' },
      { href: '/link', label: 'Link TV' },
      { href: '/config', label: 'App Config' }
    ];
    return [...primary, ...ops];
  });

  // Profile avatar pop-out links (App Config sits here on Mobile/PWA, NOT inside Profile Settings tabs!)
  const extraUserItems = $derived([
    { label: 'Appearance & Layout', href: '/settings#appearance' },
    { label: 'Activity & Hidden', href: '/activity' },
    { label: 'Flows & Rules', href: '/flows' },
    { label: 'App Configuration', href: '/config' },
    {
      label: 'Downloads',
      href: '/downloads',
      badge: mediaStore.downloadsBadge || undefined
    },
    { label: 'Link TV', href: '/link' }
  ]);

  async function handleLogout() {
    try {
      await apiFetch('/auth/logout', { method: 'POST' });
    } catch {
      // Clear local state regardless.
    }
    await mediaStore.refresh();
  }

  $effect(() => {
    const cleanup = themeStore.init();
    void mediaStore.refresh();
    if (typeof window !== 'undefined' && 'serviceWorker' in navigator) {
      navigator.serviceWorker.register('/sw.js').catch(() => {});
    }
    return cleanup;
  });

  const nextPath = $derived(page.url.pathname + page.url.search);
  const authError = $derived(page.url.searchParams.get('auth_error') || '');
</script>

{#if isTVMode || isCodeGatedAppPage}
  {@render children()}
{:else if !mediaStore.loaded}
  <div style="min-height:100dvh;display:grid;place-items:center;color:var(--text-muted);">
    Loading Media…
  </div>
{:else if !mediaStore.authenticated}
  <SignInCard
    appName={mediaStore.me?.app_name || 'Media'}
    logoSrc="/logo.svg"
    {nextPath}
    error={authError}
    devLogin={Boolean(mediaStore.me?.dev_login)}
    onDevSignedIn={() => void mediaStore.refresh()}
    onSignedIn={() => void mediaStore.refresh()}
  />
{:else}
  <AppShell
    appName={mediaStore.me?.app_name || 'Media'}
    logoSrc="/logo.svg"
    currentPath={page.url.pathname}
    {navItems}
    user={mediaStore.me?.user ?? null}
    settingsHref="/config"
    profileHref="/settings#profile"
    accountHref="/settings#security"
    notificationsHref="/settings#notifications"
    {extraUserItems}
    version={mediaStore.me?.version}
    showInstallPrompt={true}
    onLogout={handleLogout}
  >
    {#if mediaStore.parentalAlerts.length > 0}
      {@const topAlert = mediaStore.parentalAlerts[0]}
      <div class="parental-alert-banner" role="alert">
        <div class="parental-alert-main">
          <span class="parental-alert-bell" aria-hidden="true">🔔</span>
          <div style="min-width:0;">
            <strong>
              Parental Alert{mediaStore.parentalAlerts.length > 1 ? ` (${mediaStore.parentalAlerts.length})` : ''}:
            </strong>
            <span>
              <strong>{topAlert.viewer_name}</strong> started <em>{topAlert.title}</em> — {topAlert.reason}
            </span>
          </div>
        </div>
        <div class="parental-alert-actions">
          <a href="/activity?tab=alerts" class="mwap-btn" style="padding:0.25rem 0.65rem;font-size:0.78rem;">
            View Alerts
          </a>
          <button
            type="button"
            class="mwap-btn"
            style="padding:0.25rem 0.65rem;font-size:0.78rem;"
            onclick={() => void mediaStore.dismissParentalAlert(topAlert.id)}
          >
            Dismiss
          </button>
        </div>
      </div>
    {/if}
    {@render children()}
  </AppShell>
  <ActivityDrawer />
{/if}

<style>
  .parental-alert-banner {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 0.75rem;
    flex-wrap: wrap;
    padding: 0.6rem 0.9rem;
    margin: 0.5rem 1rem 0;
    border-radius: 12px;
    background: rgba(245, 158, 11, 0.16);
    border: 1px solid rgba(245, 158, 11, 0.55);
    color: var(--text, #f8fafc);
    font-size: 0.85rem;
  }

  .parental-alert-main {
    display: flex;
    align-items: center;
    gap: 0.55rem;
    min-width: 0;
    flex: 1 1 260px;
  }

  .parental-alert-bell {
    font-size: 1rem;
    flex-shrink: 0;
  }

  .parental-alert-actions {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    flex-shrink: 0;
  }
</style>
