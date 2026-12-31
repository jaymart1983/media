#!/usr/bin/env node
/**
 * Virtual TV Browser Sandbox (Chromecast HD 960x540 exact viewport + D-pad + MediaTVBridge mock)
 *
 * Launches headless Chromium against staging (default http://192.168.10.211:8099/tv),
 * injects a realistic Android TV MediaTVBridge mock, exercises D-pad navigation across
 * Home, TV, Movies, Discover, and Expanded Details, asserts zero uncaught page errors,
 * and saves PNG screenshots to OUT_DIR for visual review.
 *
 * Usage:
 *   TV_URL=http://192.168.10.211:8099/tv TV_TOKEN=<device_token> node ops/virtual-tv/virtual-tv-browser.mjs
 */
import fs from 'node:fs';
import path from 'node:path';

const TV_URL = process.env.TV_URL || 'http://192.168.10.211:8099/tv';
const TV_TOKEN = process.env.TV_TOKEN || '';
const OUT_DIR = process.env.OUT_DIR || '/tmp/virtual-tv-shots';

const MOCK_APPS = [
  { packageName: 'com.netflix.ninja', label: 'Netflix', iconDataUrl: '', preferred: true, isBanner: false },
  { packageName: 'com.disney.disneyplus', label: 'Disney+', iconDataUrl: '', preferred: true, isBanner: false },
  { packageName: 'com.hulu.livingroomplus', label: 'Hulu', iconDataUrl: '', preferred: true, isBanner: false },
  { packageName: 'com.amazon.amazonvideo.livingroom', label: 'Prime Video', iconDataUrl: '', preferred: true, isBanner: false },
  { packageName: 'com.google.android.youtube.tv', label: 'YouTube', iconDataUrl: '', preferred: true, isBanner: false }
];

async function run() {
  let playwright;
  try {
    playwright = await import('playwright');
  } catch {
    console.error('Playwright not installed in current node_modules. Run via: npx --yes playwright');
    process.exit(1);
  }

  fs.mkdirSync(OUT_DIR, { recursive: true });
  const browser = await playwright.chromium.launch({ headless: true });
  const context = await browser.newContext({
    viewport: { width: 960, height: 540 },
    deviceScaleFactor: 2,
    userAgent: 'Mozilla/5.0 (Linux; Android 14; Chromecast HD) AppleWebKit/537.36 Chrome/130.0.0.0 Safari/537.36 MediaTVHybrid/1.0.13'
  });

  const page = await context.newPage();
  const errors = [];
  const bridgeCalls = [];

  page.on('pageerror', (err) => errors.push(`pageerror: ${err.message}`));
  page.on('console', (msg) => {
    if (msg.type() === 'error') errors.push(`console.error: ${msg.text()}`);
  });

  await page.exposeFunction('__recordBridgeCall', (name, payload) => {
    bridgeCalls.push({ name, payload, at: new Date().toISOString() });
  });

  await page.addInitScript(
    ({ token, apps }) => {
      if (token) {
        try {
          window.localStorage.setItem('media.tv.token', token);
        } catch {}
      }
      window.MediaTVBridge = {
        getProvisionedToken: () => token || '',
        onPaired: (t) => window.__recordBridgeCall('onPaired', { len: (t || '').length }),
        listInstalledApps: () => JSON.stringify(apps),
        launchApp: (pkg) => {
          window.__recordBridgeCall('launchApp', { pkg });
          return true;
        },
        launchDeepLink: (pkg, deep, web, title) => {
          window.__recordBridgeCall('launchDeepLink', { pkg, deep, web, title });
          return true;
        },
        play: (url, title, resumeSec, _h, _s, itemId) => {
          window.__recordBridgeCall('play', { url, title, resumeSec, itemId });
        },
        playWithCover: (url, title, resumeSec, _h, _s, itemId, _tok, coverUrl) => {
          window.__recordBridgeCall('playWithCover', { url, title, resumeSec, itemId, coverUrl });
        },
        checkForUpdate: () => window.__recordBridgeCall('checkForUpdate', {}),
        openAndroidSettings: () => window.__recordBridgeCall('openAndroidSettings', {}),
        isDefaultLauncher: () => false,
        quitApp: () => window.__recordBridgeCall('quitApp', {})
      };
    },
    { token: TV_TOKEN, apps: MOCK_APPS }
  );

  console.log(`[virtual-tv-browser] Opening ${TV_URL} at 960x540 (DPR 2)...`);
  await page.goto(TV_URL, { waitUntil: 'networkidle', timeout: 30000 });
  await page.waitForTimeout(1200);
  await page.screenshot({ path: path.join(OUT_DIR, '01-home.png') });

  // D-pad down into Home rows & screenshot
  await page.keyboard.press('ArrowDown');
  await page.waitForTimeout(450);
  await page.keyboard.press('ArrowDown');
  await page.waitForTimeout(450);
  await page.screenshot({ path: path.join(OUT_DIR, '02-home-focused.png') });

  // Return to top nav -> TV tab -> Movies tab -> Discover tab
  await page.keyboard.press('Escape');
  await page.waitForTimeout(300);
  await page.keyboard.press('ArrowRight');
  await page.waitForTimeout(500);
  await page.screenshot({ path: path.join(OUT_DIR, '03-tv-tab.png') });

  await page.keyboard.press('ArrowRight');
  await page.waitForTimeout(500);
  await page.screenshot({ path: path.join(OUT_DIR, '04-movies-tab.png') });

  await page.keyboard.press('ArrowRight');
  await page.waitForTimeout(800);
  await page.screenshot({ path: path.join(OUT_DIR, '05-discover-tab.png') });

  // Open first Discover tile details
  await page.keyboard.press('ArrowDown');
  await page.waitForTimeout(300);
  await page.keyboard.press('ArrowDown');
  await page.waitForTimeout(400);
  await page.keyboard.press('Enter');
  await page.waitForTimeout(1000);
  await page.screenshot({ path: path.join(OUT_DIR, '06-expanded-details.png') });

  await browser.close();

  console.log(
    JSON.stringify(
      {
        ok: errors.length === 0,
        url: TV_URL,
        out_dir: OUT_DIR,
        bridge_calls: bridgeCalls,
        errors
      },
      null,
      2
    )
  );
  if (errors.length > 0) process.exit(2);
}

run().catch((err) => {
  console.error(err);
  process.exit(1);
});
