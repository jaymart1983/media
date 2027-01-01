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
      { href: '/activity', label: 'Activity' },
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
    {@render children()}
  </AppShell>
  <ActivityDrawer />
{/if}
