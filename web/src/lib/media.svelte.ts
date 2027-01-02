import { apiFetch, createStreamHub, type MeResponse, type StreamHub } from '@mwap/ui';

export interface StreamingProvider {
  id: number;
  slug: string;
  name: string;
  color: string;
}

export interface Genre {
  id: number;
  name: string;
}

export interface LibraryGenreStat {
  id: number;
  name: string;
  count: number;
}

export interface DiscoverMetaResponse {
  tmdb_configured: boolean;
  usenet_configured?: boolean;
  newznab_configured?: boolean;
  region: string;
  providers: StreamingProvider[];
  movie_genres: Genre[];
  tv_genres: Genre[];
  library_movie_genres?: LibraryGenreStat[];
  library_tv_genres?: LibraryGenreStat[];
}

export interface InteractiveRelease {
  guid: string;
  title: string;
  indexer: string;
  indexer_name?: string;
  nzb_url: string;
  size_bytes: number;
  age_days: number;
  pub_date?: string;
  resolution: string;
  codec: string;
  audio: string;
  hdr: boolean;
  score: number;
  score_breakdown: string[];
  rejected: boolean;
  rejected_reasons?: string[];
  is_blocklisted: boolean;
}

export interface LibraryScanStatus {
  running: boolean;
  phase: 'idle' | 'walking' | 'scanning' | 'finalizing' | 'done' | 'failed';
  scanned: number;
  total: number;
  skipped: number;
  added: number;
  updated: number;
  failed: number;
  movies_count: number;
  tv_count: number;
  current_item?: string;
  started_at?: string;
  finished_at?: string;
  last_error?: string;
}

export interface DiscoverItem {
  tmdb_id: number;
  media_type: 'movie' | 'tv';
  title: string;
  year?: number;
  release_date?: string;
  overview?: string;
  poster_url?: string;
  backdrop_url?: string;
  vote_average: number;
  local_status: 'in_library' | 'downloading' | 'monitored' | 'not_in_library';
  local_detail?: string;
  library_item_id?: string;
}

export interface DiscoverResult {
  section: string;
  region: string;
  page: number;
  total_pages: number;
  total_results: number;
  configured: boolean;
  notice?: string;
  items: DiscoverItem[];
}

export interface CastMember {
  id?: number;
  name: string;
  character?: string;
  profile_url?: string;
}

export interface PersonProfile {
  id: number;
  name: string;
  profile_url?: string;
}

export interface PersonCreditsResponse {
  person: PersonProfile;
  library_movies: CinemaLibraryItem[];
  library_shows: TVShowGroup[];
  discover_items: DiscoverItem[];
}

export interface TrailerStreamMeta {
  key: string;
  available: boolean;
  stream_url?: string;
  width?: number;
  height?: number;
}

export type UISurface = 'web' | 'mobile' | 'tv';

export interface UserUIPrefs {
  user_id?: string;
  surface?: UISurface;
  autoplay_trailers: boolean;
  trailer_delay_sec: number;
  grid_columns: number;
  theme_id?: string;
  prompt_viewer_on_play?: boolean;
}

export interface HouseholdViewer {
  id: string;
  name: string;
  avatar_color: string;
  max_rating: string;
  max_movie_rating?: string;
  max_tv_rating?: string;
  allowed_genres?: string[];
  blocked_genres?: string[];
  sort_order: number;
  member_viewer_ids?: string[];
  watch_count?: number;
}

export interface ParentalAlert {
  id: string;
  viewer_id: string;
  viewer_name: string;
  library_item_id: string;
  title: string;
  media_type: string;
  certification: string;
  genres: string[];
  reason: string;
  dismissed: boolean;
  created_at: string;
}

export interface PostCreditScene {
  start_sec: number;
  end_sec: number;
  label: string;
}

export interface MediaMarkers {
  library_item_id: string;
  intro_start_sec: number;
  intro_end_sec: number;
  credits_start_sec: number;
  has_post_credits: boolean;
  post_credit_scenes: PostCreditScene[];
  detection_source: string;
  analyzed_at?: string;
}

export interface UpNextRecommendation {
  library_item_id: string;
  tmdb_id: number;
  media_type: 'movie' | 'tv';
  title: string;
  subtitle?: string;
  year?: number;
  poster_url?: string;
  backdrop_url?: string;
  certification?: string;
  duration_sec?: number;
  reason: string;
  viewer_id?: string;
  viewer_name?: string;
}

export interface MarkerScanStatus {
  running: boolean;
  phase: string;
  scanned: number;
  total: number;
  detected: number;
  skipped: number;
  failed: number;
  current_item?: string;
  started_at?: string;
  finished_at?: string;
  last_error?: string;
}

export interface ViewerStatusBadge {
  viewer_id: string;
  name: string;
  initials: string;
  color: string;
  position_sec: number;
  duration_sec: number;
  watched: boolean;
  in_progress: boolean;
}

export function viewerInitials(name: string): string {
  const cleaned = (name || '').replace(/[^a-zA-Z0-9]/g, '').toUpperCase();
  if (cleaned.length >= 2) return cleaned.slice(0, 2);
  if (cleaned.length === 1) return cleaned;
  return '??';
}

export function formatPlayTimePill(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return '';
  const totalMins = Math.max(1, Math.round(sec / 60));
  const h = Math.floor(totalMins / 60);
  const m = totalMins % 60;
  if (h > 0) return `${h}:${String(m).padStart(2, '0')}`;
  return `${totalMins}m`;
}

export function formatResumeStamp(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return ':00';
  const totalMins = Math.max(1, Math.floor(sec / 60));
  const h = Math.floor(totalMins / 60);
  const m = totalMins % 60;
  if (h > 0) return `${h}:${String(m).padStart(2, '0')}`;
  return `:${String(m).padStart(2, '0')}`;
}

export function formatViewerStatusPill(badge: ViewerStatusBadge): string {
  const init = badge.initials || viewerInitials(badge.name);
  if (badge.watched) return `${init} · Watched`;
  return `${init} · ${formatResumeStamp(badge.position_sec)}`;
}

export function matchesViewerFilter(
  statuses: ViewerStatusBadge[] | undefined,
  viewerId: string,
  unwatchedOnly: boolean
): boolean {
  if (!unwatchedOnly) return true;
  const list = statuses || [];
  if (viewerId) {
    return !list.some((s) => s.viewer_id === viewerId && s.watched);
  }
  return !list.some((s) => s.watched);
}

export interface ForYouSection {
  id: string;
  title: string;
  items: DiscoverItem[];
}

export interface ForYouResponse {
  viewer: HouseholdViewer;
  context_label: string;
  holiday_label?: string;
  sections: ForYouSection[];
  generated_at?: string;
}

export function detectUISurface(tvToken = ''): UISurface {
  if (tvToken) return 'tv';
  if (typeof window === 'undefined') return 'web';
  if (window.location.pathname.startsWith('/tv')) return 'tv';
  if (isTouchOrCompactViewport()) return 'mobile';
  return 'web';
}

function clampColsForSurface(raw: unknown, surf: UISurface): number {
  const minCols = surf === 'mobile' ? 2 : 4;
  const maxCols = surf === 'mobile' ? 6 : 8;
  const fallback = surf === 'mobile' ? 3 : 6;
  const n = Number(raw);
  if (!Number.isFinite(n) || n <= 0) return fallback;
  return Math.min(maxCols, Math.max(minCols, Math.round(n)));
}

export interface WatchProviderBadge {
  id: number;
  name: string;
  logo_url?: string;
  category: string;
  android_tv_package?: string;
  android_tv_url?: string;
  web_url?: string;
}

export interface InstalledStreamingApp {
  packageName: string;
  label: string;
  iconDataUrl?: string;
  preferred?: boolean;
  isBanner?: boolean;
}

export interface StreamingLaunchTarget {
  packageName: string;
  appLabel: string;
  providerName: string;
  androidTVUrl: string;
  webUrl: string;
  title: string;
}

/** True on phones/tablets/PWA touch screens where single-tap should open Details directly (no double-tap). */
export function isTouchOrCompactViewport(): boolean {
  if (typeof window === 'undefined') return false;
  return (
    window.matchMedia('(max-width: 760px)').matches ||
    window.matchMedia('(hover: none) and (pointer: coarse)').matches
  );
}

export interface TrailerInfo {
  media_type: 'movie' | 'tv';
  tmdb_id: number;
  trailer_key: string;
  trailer_name?: string;
  embed_url?: string;
  stream_url?: string;
  width?: number;
  height?: number;
  watch_providers?: WatchProviderBadge[];
  availability_label?: string;
  blocked_by_parental?: boolean;
  parental_reason?: string;
}

export interface CinemaTheme {
  id: string;
  name: string;
  swatch: string;
  bg: string;
  topbar: string;
  subbar: string;
  surface: string;
  card: string;
  cardBorder: string;
  cardFocusBg: string;
  accent: string;
  accentSoft: string;
  focus: string;
}

export const CINEMA_THEMES: CinemaTheme[] = [
  {
    id: 'midnight',
    name: 'Midnight Violet',
    swatch: '#7c3aed',
    bg: '#070b14',
    topbar: '#050812',
    subbar: '#0b1120',
    surface: '#0b1120',
    card: '#111827',
    cardBorder: '#1e293b',
    cardFocusBg: '#1e293b',
    accent: '#7c3aed',
    accentSoft: '#2e1065',
    focus: '#38bdf8'
  },
  {
    id: 'obsidian',
    name: 'Obsidian Gold',
    swatch: '#d97706',
    bg: '#09090b',
    topbar: '#050506',
    subbar: '#111114',
    surface: '#111114',
    card: '#18181b',
    cardBorder: '#27272a',
    cardFocusBg: '#27272a',
    accent: '#b45309',
    accentSoft: '#451a03',
    focus: '#fbbf24'
  },
  {
    id: 'ocean',
    name: 'Deep Ocean',
    swatch: '#0891b2',
    bg: '#040d16',
    topbar: '#020810',
    subbar: '#071524',
    surface: '#081829',
    card: '#0c2238',
    cardBorder: '#163554',
    cardFocusBg: '#14324f',
    accent: '#0891b2',
    accentSoft: '#083344',
    focus: '#38bdf8'
  },
  {
    id: 'crimson',
    name: 'Crimson Cinema',
    swatch: '#e11d48',
    bg: '#0d0609',
    topbar: '#080305',
    subbar: '#160a0f',
    surface: '#160a0f',
    card: '#210f17',
    cardBorder: '#3b1827',
    cardFocusBg: '#361624',
    accent: '#e11d48',
    accentSoft: '#4c0519',
    focus: '#fb7185'
  },
  {
    id: 'emerald',
    name: 'Emerald Noir',
    swatch: '#059669',
    bg: '#050e0b',
    topbar: '#030806',
    subbar: '#091813',
    surface: '#091813',
    card: '#0f241d',
    cardBorder: '#1b3a30',
    cardFocusBg: '#18362c',
    accent: '#059669',
    accentSoft: '#022c22',
    focus: '#34d399'
  },
  {
    id: 'oled',
    name: 'OLED Pitch Black',
    swatch: '#3b82f6',
    bg: '#000000',
    topbar: '#000000',
    subbar: '#07090e',
    surface: '#06080c',
    card: '#0d1117',
    cardBorder: '#1f2937',
    cardFocusBg: '#161f2e',
    accent: '#2563eb',
    accentSoft: '#172554',
    focus: '#60a5fa'
  }
];

const TMDB_IMG_RE = /^https:\/\/image\.tmdb\.org\/t\/p\/(?:w\d+|original)(\/[A-Za-z0-9_-]+\.(?:jpg|jpeg|png|webp))$/i;

/**
 * Rewrites TMDB CDN URLs to our Unraid local LAN image cache proxy at the optimal resolution
 * (e.g. w185 for TV grid tiles -> 7x smaller decode, ~1-2ms LAN load even when WebView HTTP cache is off).
 */
export function tmdbImageUrl(
  rawUrl: string | undefined | null,
  size: 'w185' | 'w342' | 'w500' | 'w780' | 'w1280' = 'w185',
  tvToken = ''
): string {
  if (!rawUrl) return '';
  const m = TMDB_IMG_RE.exec(rawUrl.trim());
  if (!m) return rawUrl;
  const qs = `size=${size}&path=${encodeURIComponent(m[1])}${tvToken ? `&tv_token=${encodeURIComponent(tvToken)}` : ''}`;
  return `/api/media/img?${qs}`;
}

// In-memory LRU Blob URL image cache (bypasses Android WebView LOAD_NO_CACHE so w185 posters
// never round-trip over Cloudflare Tunnel twice when switching tabs or scrolling virtualized rows).
const IMG_BLOB_MAX = 180;
const imgBlobCache = new Map<string, string>();
const imgInflight = new Map<string, Promise<string>>();

function fetchCachedBlobUrl(url: string): Promise<string> {
  const hit = imgBlobCache.get(url);
  if (hit) {
    // Refresh LRU position
    imgBlobCache.delete(url);
    imgBlobCache.set(url, hit);
    return Promise.resolve(hit);
  }
  const existing = imgInflight.get(url);
  if (existing) return existing;

  const p = fetch(url)
    .then((res) => (res.ok ? res.blob() : null))
    .then((blob) => {
      imgInflight.delete(url);
      if (!blob) return url;
      const objUrl = URL.createObjectURL(blob);
      imgBlobCache.set(url, objUrl);
      while (imgBlobCache.size > IMG_BLOB_MAX) {
        const oldestKey = imgBlobCache.keys().next().value;
        if (!oldestKey) break;
        const oldUrl = imgBlobCache.get(oldestKey);
        imgBlobCache.delete(oldestKey);
        if (oldUrl) URL.revokeObjectURL(oldUrl);
      }
      return objUrl;
    })
    .catch(() => {
      imgInflight.delete(url);
      return url;
    });
  imgInflight.set(url, p);
  return p;
}

/** Svelte action: loads an image through the in-memory Blob LRU cache so WebView LOAD_NO_CACHE never refetches it. */
export function cachedImg(node: HTMLImageElement, url: string) {
  let currentUrl = '';
  let alive = true;

  function apply(nextUrl: string) {
    if (!nextUrl || nextUrl === currentUrl) return;
    currentUrl = nextUrl;
    const hit = imgBlobCache.get(nextUrl);
    if (hit) {
      node.src = hit;
      return;
    }
    void fetchCachedBlobUrl(nextUrl).then((resolved) => {
      if (alive && currentUrl === nextUrl) {
        node.src = resolved;
      }
    });
  }

  apply(url);
  return {
    update(nextUrl: string) {
      apply(nextUrl);
    },
    destroy() {
      alive = false;
    }
  };
}

export interface GenreLibraryRow {
  genre: string;
  items: CinemaLibraryItem[];
}

export interface PreviewCandidate {
  key: string;
  media_type: 'movie' | 'tv';
  tmdb_id: number;
  title: string;
  year?: number;
  overview?: string;
  poster_url?: string;
  backdrop_url?: string;
  vote_average?: number;
  genres?: string[];
  trailer_key?: string;
  director?: string;
  cast?: CastMember[];
  similar?: DiscoverItem[];
  local_status?: string;
  library_item_id?: string;
  height?: number;
  hdr?: boolean;
  video_codec?: string;
  audio_codec?: string;
  audio_channels?: number;
  duration_sec?: number;
  season_count?: number;
  episode_count?: number;
  release_date?: string;
  watch_progress?: WatchProgress | null;
  viewer_statuses?: ViewerStatusBadge[];
  show_group?: TVShowGroup;
  library_item?: CinemaLibraryItem;
}

export interface TitleDetails {
  tmdb_id: number;
  media_type: 'movie' | 'tv';
  title: string;
  tagline?: string;
  year?: number;
  release_date?: string;
  overview?: string;
  poster_url?: string;
  backdrop_url?: string;
  vote_average: number;
  runtime_minutes?: number;
  season_count?: number;
  episode_count?: number;
  status?: string;
  genres?: Genre[];
  director?: string;
  cast?: CastMember[];
  similar?: DiscoverItem[];
  watch_providers?: WatchProviderBadge[];
  availability_label?: string;
  local_status: 'in_library' | 'downloading' | 'monitored' | 'not_in_library';
  local_detail?: string;
  can_request: boolean;
  request_service?: string;
  trailer_key?: string;
  trailer_name?: string;
  trailer_embed_url?: string;
  in_watchlist?: boolean;
  library_item_id?: string;
  watch_progress?: WatchProgress | null;
}

export interface CinemaLibraryItem {
  id: string;
  media_type: 'movie' | 'tv';
  tmdb_id: number;
  title: string;
  sort_title?: string;
  year: number;
  overview?: string;
  poster_url?: string;
  backdrop_url?: string;
  vote_average: number;
  genres?: string[];
  certification?: string;
  trailer_key?: string;
  director?: string;
  cast?: CastMember[];
  similar?: DiscoverItem[];
  season_number?: number;
  episode_number?: number;
  episode_title?: string;
  file_id?: string;
  file_path?: string;
  size_bytes: number;
  duration_sec: number;
  video_codec?: string;
  width?: number;
  height?: number;
  hdr?: boolean;
  audio_codec?: string;
  audio_channels?: number;
  watch_progress?: WatchProgress | null;
  viewer_statuses?: ViewerStatusBadge[];
  added_at: string;
}

export interface TVSeasonGroup {
  season_number: number;
  episodes: CinemaLibraryItem[];
}

export interface TVShowGroup {
  key: string;
  tmdb_id: number;
  title: string;
  year: number;
  overview?: string;
  poster_url?: string;
  backdrop_url?: string;
  vote_average: number;
  genres?: string[];
  certification?: string;
  trailer_key?: string;
  director?: string;
  cast?: CastMember[];
  similar?: DiscoverItem[];
  watch_progress?: WatchProgress | null;
  viewer_statuses?: ViewerStatusBadge[];
  episode_count: number;
  latest_added: string;
  seasons: TVSeasonGroup[];
}

export interface WatchlistItem {
  id: string;
  tmdb_id: number;
  media_type: 'movie' | 'tv';
  title: string;
  year: number;
  release_date?: string;
  poster_url?: string;
  backdrop_url?: string;
  status: string;
  auto_download: boolean;
  library_item_id?: string;
  last_note?: string;
}

export interface DownloadActivity {
  id: string;
  tmdb_id: number;
  media_type: 'movie' | 'tv';
  title: string;
  year: number;
  poster_url?: string;
  stage: 'searching' | 'downloading' | 'unpacking' | 'transcoding' | 'moving' | 'ready' | 'failed' | 'cancelled';
  progress_pct: number;
  speed_bps: number;
  eta_seconds: number;
  nzb_name?: string;
  indexer_name?: string;
  retry_count: number;
  library_item_id?: string;
  error_message?: string;
  updated_at: string;
}

export interface ReadyToast {
  activity_id: string;
  library_item_id: string;
  media_type: 'movie' | 'tv';
  title: string;
  poster_url?: string;
  watch_url: string;
}

export interface WatchProgress {
  user_id: string;
  library_item_id: string;
  position_sec: number;
  duration_sec: number;
  completed: boolean;
  audio_track: number;
  subtitle_track: number;
  updated_at: string;
}

export interface ContinueWatchingItem {
  item: CinemaLibraryItem;
  progress: WatchProgress;
  progress_pct: number;
}

export interface ExternalWatchProgress {
  id: string;
  user_id: string;
  package_name: string;
  app_name: string;
  content_key: string;
  title: string;
  subtitle?: string;
  media_type: 'movie' | 'tv' | 'video' | string;
  tmdb_id?: number;
  artwork_url?: string;
  deep_link_url?: string;
  web_url?: string;
  position_sec: number;
  duration_sec: number;
  progress_pct: number;
  completed: boolean;
  source: string;
  updated_at: string;
}

export interface PlaybackButtonState {
  mode: 'play' | 'resume' | 'watch_again';
  label: string;
  resumeTimestamp: string;
  startFromZero: boolean;
  remainingSec: number;
}

export function formatTimestamp(sec: number): string {
  const total = Math.max(0, Math.floor(Number.isFinite(sec) ? sec : 0));
  const hours = Math.floor(total / 3600);
  const mins = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  return `${hours}:${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`;
}

export function formatRemainingTime(sec: number): string {
  const totalMins = Math.max(1, Math.round(sec / 60));
  const hours = Math.floor(totalMins / 60);
  const mins = totalMins % 60;
  if (hours > 0) return mins > 0 ? `${hours}h ${mins}m left` : `${hours}h left`;
  return `${totalMins}m left`;
}

export function getPlaybackButtonState(
  progress?: WatchProgress | null,
  fallbackDurationSec = 0
): PlaybackButtonState {
  const pos = progress?.position_sec ?? 0;
  const dur =
    progress?.duration_sec && progress.duration_sec > 0 ? progress.duration_sec : fallbackDurationSec;
  const pct = dur > 0 ? pos / dur : 0;
  const isCompleted = Boolean(progress?.completed) || (dur > 0 && pct >= 0.92);
  if (isCompleted) {
    return {
      mode: 'watch_again',
      label: '↺ Watch Again',
      resumeTimestamp: '',
      startFromZero: true,
      remainingSec: 0
    };
  }
  if (pos >= 30) {
    const rem = dur > pos ? dur - pos : 0;
    const ts = formatTimestamp(pos);
    return {
      mode: 'resume',
      label: `▶ Resume | ${ts}`,
      resumeTimestamp: ts,
      startFromZero: false,
      remainingSec: rem
    };
  }
  return {
    mode: 'play',
    label: '▶ Play',
    resumeTimestamp: '',
    startFromZero: false,
    remainingSec: dur
  };
}

export interface StreamTrackOption {
  index: number;
  language: string;
  label: string;
  codec: string;
  channels?: number;
  default: boolean;
  forced?: boolean;
  url?: string;
}

export interface StreamInfo {
  item: CinemaLibraryItem;
  direct_play_url: string;
  hls_url: string;
  prefer_direct: boolean;
  audio_tracks: StreamTrackOption[];
  subtitle_tracks: StreamTrackOption[];
  progress?: WatchProgress | null;
  next_episode?: CinemaLibraryItem | null;
  markers?: MediaMarkers | null;
  parental_alert?: ParentalAlert | null;
}

export interface TVDevice {
  id: string;
  user_id: string;
  device_name: string;
  last_seen_at?: string;
  revoked_at?: string;
  created_at: string;
}

export interface NewznabIndexer {
  id: string;
  name: string;
  base_url: string;
  api_key_mask?: string;
  categories: string;
  priority: number;
  enabled: boolean;
  source?: string;
}

export interface AudioStreamInfo {
  stream_index: number;
  audio_index: number;
  codec: string;
  profile?: string;
  channels: number;
  channel_layout?: string;
  language?: string;
  title?: string;
  is_default: boolean;
  is_he_aac: boolean;
}

export interface MediaFile {
  id: string;
  file_path: string;
  rel_path: string;
  library_folder: string;
  file_name: string;
  container: string;
  size_bytes: number;
  duration_sec: number;
  video_codec: string;
  video_profile?: string;
  width: number;
  height: number;
  hdr: boolean;
  audio_codec: string;
  audio_profile?: string;
  audio_channels: number;
  audio_default_ok: boolean;
  audio_streams: AudioStreamInfo[];
  probe_json?: Record<string, unknown>;
  compliance_flags: string[];
  needs_transcode: boolean;
  last_scanned_at: string;
}

export interface TranscodeProfile {
  id: string;
  name: string;
  description: string;
  is_default: boolean;
  enabled: boolean;
  target_video_codec: string;
  prefer_qsv: boolean;
  cpu_fallback: boolean;
  video_crf: number;
  qsv_global_quality: number;
  skip_if_hevc: boolean;
  normalize_audio: boolean;
  target_audio_codec: string;
  target_audio_bitrate: string;
  target_audio_channels: number;
  incompatible_audio_codecs: string[];
  enforce_english_default_audio: boolean;
  keep_backup: boolean;
  output_container: string;
}

export interface TranscodeJob {
  id: string;
  file_id?: string;
  file_path: string;
  profile_id?: string;
  status: string;
  mode: 'execute' | 'dry_run';
  planned_action: string;
  ffmpeg_command: string;
  encoder_used: string;
  progress_pct: number;
  fps: number;
  eta_seconds: number;
  original_bytes: number;
  output_bytes: number;
  bytes_saved: number;
  error_message?: string;
  created_at: string;
}

export interface TranscodeCapabilities {
  ffmpeg_available: boolean;
  ffprobe_available: boolean;
  dri_available: boolean;
  dri_device?: string;
  qsv_available: boolean;
  active_encoder: string;
  ffmpeg_version?: string;
}

export interface TranscodeStats {
  total_files: number;
  needs_transcode_count: number;
  non_hevc_count: number;
  he_aac_51_count: number;
  missing_default_count: number;
  total_library_bytes: number;
  queued_jobs: number;
  running_jobs: number;
  completed_jobs: number;
  failed_jobs: number;
  total_bytes_saved: number;
  total_original_encoded: number;
}

export interface WorkerState {
  paused: boolean;
  concurrency: number;
  active_count: number;
  scanning: boolean;
  scan_scanned: number;
  scan_total: number;
  scan_last_note?: string;
}

export interface AuditRun {
  id: string;
  trigger: string;
  status: string;
  ai_provider: string;
  executive_summary: string;
  recommendations: string[];
  metrics: Record<string, unknown>;
  findings_count: number;
  critical_count: number;
  warning_count: number;
  started_at: string;
  completed_at?: string;
}

export interface AuditFinding {
  id: string;
  run_id: string;
  category: string;
  severity: 'critical' | 'warning' | 'info';
  title: string;
  detail: string;
  target_ref?: string;
  fix_action: string;
  fix_payload?: Record<string, unknown>;
  resolved: boolean;
  resolved_at?: string;
}

export interface SettingView {
  key: string;
  label: string;
  group: string;
  is_secret: boolean;
  configured: boolean;
  source: string;
  value: string;
  env_var: string;
  placeholder?: string;
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes === 0) return '0 B';
  const sign = bytes < 0 ? '-' : '';
  const abs = Math.abs(bytes);
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let val = abs;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${sign}${val.toFixed(idx >= 2 ? 2 : 0)} ${units[idx]}`;
}

export function formatDuration(sec: number): string {
  if (!Number.isFinite(sec) || sec <= 0) return '—';
  const s = Math.floor(sec);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const rem = s % 60;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m ${rem}s`;
  return `${rem}s`;
}

export function localStatusMeta(status: string): { label: string; tone: 'ok' | 'info' | 'warn' | 'muted' } {
  switch (status) {
    case 'in_library':
      return { label: 'In Library', tone: 'ok' };
    case 'downloading':
      return { label: 'Downloading', tone: 'info' };
    case 'monitored':
      return { label: 'Monitored', tone: 'warn' };
    default:
      return { label: 'Not in Library', tone: 'muted' };
  }
}

class MediaStore {
  loaded = $state(false);
  me = $state<MeResponse | null>(null);
  transcodeBadge = $state(0);
  auditBadge = $state(0);
  downloadsBadge = $state(0);
  parentalAlerts = $state<ParentalAlert[]>([]);
  parentalAlertsBadge = $state(0);
  markerScan = $state<MarkerScanStatus | null>(null);
  activities = $state<DownloadActivity[]>([]);
  activitiesLoaded = $state(false);
  readyToast = $state<ReadyToast | null>(null);
  libraryScan = $state<LibraryScanStatus | null>(null);
  uiPrefs = $state<UserUIPrefs>({
    surface: 'web',
    autoplay_trailers: true,
    trailer_delay_sec: 5,
    grid_columns: 6,
    theme_id: 'midnight',
    prompt_viewer_on_play: false
  });

  private hub: StreamHub | null = null;
  private listeners = new Set<(type: string, data: unknown) => void>();

  constructor() {
    if (typeof window !== 'undefined') {
      try {
        const surf = detectUISurface();
        const raw = window.localStorage.getItem(`media.ui.prefs.${surf}`);
        if (raw) {
          const parsed = JSON.parse(raw) as Partial<UserUIPrefs>;
          this.uiPrefs = {
            surface: surf,
            autoplay_trailers: parsed.autoplay_trailers ?? true,
            trailer_delay_sec: Math.min(30, Math.max(1, Number(parsed.trailer_delay_sec) || 5)),
            grid_columns: clampColsForSurface(parsed.grid_columns, surf),
            theme_id: parsed.theme_id || 'midnight',
            prompt_viewer_on_play: parsed.prompt_viewer_on_play ?? (surf === 'tv')
          };
        } else {
          this.uiPrefs = {
            surface: surf,
            autoplay_trailers: true,
            trailer_delay_sec: 5,
            grid_columns: clampColsForSurface(0, surf),
            theme_id: 'midnight',
            prompt_viewer_on_play: surf === 'tv'
          };
        }
      } catch {
        // ignore localStorage errors
      }
    }
  }

  get authenticated(): boolean {
    return Boolean(this.me?.authenticated && this.me?.user);
  }

  get isAdmin(): boolean {
    return this.me?.user?.role === 'admin';
  }

  get activeDownloads(): DownloadActivity[] {
    return this.activities.filter(
      (a) => a.stage !== 'ready' && a.stage !== 'failed' && a.stage !== 'cancelled'
    );
  }

  async refresh(): Promise<void> {
    try {
      this.me = await apiFetch<MeResponse>('/api/me');
    } catch {
      this.me = null;
    } finally {
      this.loaded = true;
    }
    if (this.authenticated) {
      this.ensureStream();
      void this.refreshBadges();
      void this.refreshActivities();
      void this.refreshParentalAlerts();
      void this.refreshScanStatus();
      void this.refreshUIPrefs();
    } else {
      this.stopStream();
    }
  }

  async refreshUIPrefs(tvToken = '', surface?: UISurface): Promise<UserUIPrefs> {
    const surf = surface || detectUISurface(tvToken);
    const qs = `?surface=${encodeURIComponent(surf)}`;
    try {
      let data: UserUIPrefs;
      if (tvToken) {
        const res = await fetch(`/api/ui-prefs${qs}`, {
          headers: { Authorization: `Bearer ${tvToken}` }
        });
        if (!res.ok) return this.uiPrefs;
        data = (await res.json()) as UserUIPrefs;
      } else {
        data = await apiFetch<UserUIPrefs>(`/api/ui-prefs${qs}`);
      }
      this.uiPrefs = {
        surface: surf,
        autoplay_trailers: data.autoplay_trailers ?? true,
        trailer_delay_sec: Math.min(30, Math.max(1, Number(data.trailer_delay_sec) || 5)),
        grid_columns: clampColsForSurface(data.grid_columns, surf),
        theme_id: data.theme_id || this.uiPrefs.theme_id || 'midnight',
        prompt_viewer_on_play: data.prompt_viewer_on_play ?? (surf === 'tv')
      };
      if (typeof window !== 'undefined') {
        window.localStorage.setItem(`media.ui.prefs.${surf}`, JSON.stringify(this.uiPrefs));
      }
    } catch {
      // keep local defaults
    }
    return this.uiPrefs;
  }

  async saveUIPrefs(patch: Partial<UserUIPrefs>, tvToken = '', surface?: UISurface): Promise<UserUIPrefs> {
    const surf = surface || patch.surface || detectUISurface(tvToken);
    const next: UserUIPrefs = {
      surface: surf,
      autoplay_trailers: patch.autoplay_trailers ?? this.uiPrefs.autoplay_trailers,
      trailer_delay_sec: Math.min(30, Math.max(1, Number(patch.trailer_delay_sec ?? this.uiPrefs.trailer_delay_sec) || 5)),
      grid_columns: clampColsForSurface(patch.grid_columns ?? this.uiPrefs.grid_columns, surf),
      theme_id: patch.theme_id ?? this.uiPrefs.theme_id ?? 'midnight',
      prompt_viewer_on_play: patch.prompt_viewer_on_play ?? this.uiPrefs.prompt_viewer_on_play ?? (surf === 'tv')
    };
    this.uiPrefs = next;
    if (typeof window !== 'undefined') {
      window.localStorage.setItem(`media.ui.prefs.${surf}`, JSON.stringify(next));
    }
    try {
      const qs = `?surface=${encodeURIComponent(surf)}`;
      if (tvToken) {
        await fetch(`/api/ui-prefs${qs}`, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${tvToken}` },
          body: JSON.stringify(next)
        });
      } else {
        await apiFetch<UserUIPrefs>(`/api/ui-prefs${qs}`, {
          method: 'PUT',
          body: JSON.stringify(next)
        });
      }
    } catch {
      // local state already updated
    }
    return next;
  }

  setGridColumns(cols: number, tvToken = '', surface?: UISurface): void {
    const surf = surface || detectUISurface(tvToken);
    const clamped = clampColsForSurface(cols, surf);
    void this.saveUIPrefs({ grid_columns: clamped }, tvToken, surf);
  }

  async refreshScanStatus(): Promise<LibraryScanStatus | null> {
    try {
      const st = await apiFetch<LibraryScanStatus>('/api/library/scan/status');
      this.libraryScan = st;
      return st;
    } catch {
      return null;
    }
  }

  async startLibraryScan(force = false): Promise<LibraryScanStatus | null> {
    const qs = force ? '?force=true' : '';
    const res = await apiFetch<{ ok: boolean; started: boolean; status: LibraryScanStatus }>(
      `/api/library/scan${qs}`,
      { method: 'POST' }
    );
    if (res.status) {
      this.libraryScan = res.status;
    }
    return res.status || null;
  }

  async refreshActivities(): Promise<void> {
    try {
      const res = await apiFetch<{ activities: DownloadActivity[] }>('/api/activities');
      this.activities = (res.activities || []).filter((a) => a.stage !== 'cancelled');
      this.activitiesLoaded = true;
    } catch {
      // ignore
    }
  }

  async dismissActivity(id: string): Promise<void> {
    this.activities = this.activities.filter((a) => a.id !== id);
    this.activitiesLoaded = true;
    if (this.readyToast?.activity_id === id) {
      this.readyToast = null;
    }
    try {
      await apiFetch(`/api/activities/${encodeURIComponent(id)}`, { method: 'DELETE' });
    } catch {
      // Refresh if backend rejected for a non-404 reason
      void this.refreshActivities();
    }
  }

  dismissReadyToast(): void {
    this.readyToast = null;
  }

  async refreshParentalAlerts(): Promise<void> {
    try {
      const res = await apiFetch<{ alerts?: ParentalAlert[]; unread_count?: number }>(
        '/api/parental-alerts'
      );
      this.parentalAlerts = res.alerts || [];
      this.parentalAlertsBadge = res.unread_count ?? this.parentalAlerts.filter((a) => !a.dismissed).length;
    } catch {
      // ignore
    }
  }

  async dismissParentalAlert(id: string): Promise<void> {
    this.parentalAlerts = this.parentalAlerts.filter((a) => a.id !== id);
    this.parentalAlertsBadge = this.parentalAlerts.length;
    try {
      await apiFetch(`/api/parental-alerts/${encodeURIComponent(id)}/dismiss`, { method: 'POST' });
    } catch {
      void this.refreshParentalAlerts();
    }
  }

  async dismissAllParentalAlerts(): Promise<void> {
    this.parentalAlerts = [];
    this.parentalAlertsBadge = 0;
    try {
      await apiFetch('/api/parental-alerts/dismiss-all', { method: 'POST' });
    } catch {
      void this.refreshParentalAlerts();
    }
  }

  async refreshBadges(): Promise<void> {
    try {
      const ov = await apiFetch<{ stats: TranscodeStats }>('/api/transcode/overview');
      this.transcodeBadge = (ov.stats?.running_jobs || 0) + (ov.stats?.queued_jobs || 0);
    } catch {
      // ignore
    }
    try {
      const au = await apiFetch<{ run: AuditRun | null }>('/api/audit/latest');
      this.auditBadge = au.run?.critical_count || 0;
    } catch {
      // ignore
    }
    try {
      const us = await apiFetch<{ active_jobs?: number; queued_jobs?: number }>('/api/usenet/status');
      this.downloadsBadge = (us.active_jobs || 0) + (us.queued_jobs || 0);
    } catch {
      // ignore
    }
  }

  subscribe(fn: (type: string, data: unknown) => void): () => void {
    this.listeners.add(fn);
    return () => {
      this.listeners.delete(fn);
    };
  }

  private ensureStream(): void {
    if (this.hub || typeof window === 'undefined') return;
    this.hub = createStreamHub('/api/events/stream', 'media-sse');
    this.hub.subscribe((msg) => {
      for (const fn of this.listeners) {
        fn(msg.type, msg.data);
      }
      if (msg.type === 'library_scan_progress' && msg.data && typeof msg.data === 'object') {
        this.libraryScan = msg.data as LibraryScanStatus;
      }
      if (msg.type === 'marker_scan_progress' && msg.data && typeof msg.data === 'object') {
        this.markerScan = msg.data as MarkerScanStatus;
      }
      if (msg.type === 'parental.alert' && msg.data && typeof msg.data === 'object') {
        const alert = msg.data as ParentalAlert;
        if (!this.parentalAlerts.some((a) => a.id === alert.id)) {
          this.parentalAlerts = [alert, ...this.parentalAlerts];
          this.parentalAlertsBadge = this.parentalAlerts.length;
        }
      }
      if (msg.type === 'transcode.job_updated' || msg.type === 'audit.completed') {
        void this.refreshBadges();
      }
      if (msg.type === 'usenet_queue_update' && msg.data && typeof msg.data === 'object') {
        const payload = msg.data as { stats?: { active_jobs?: number; queued_jobs?: number } };
        if (payload.stats) {
          this.downloadsBadge = (payload.stats.active_jobs || 0) + (payload.stats.queued_jobs || 0);
        }
      }
      if (msg.type === 'activity.updated' && msg.data && typeof msg.data === 'object') {
        const act = msg.data as DownloadActivity;
        this.activitiesLoaded = true;
        if (act.stage === 'cancelled') {
          this.activities = this.activities.filter((a) => a.id !== act.id);
        } else {
          const idx = this.activities.findIndex((a) => a.id === act.id);
          if (idx >= 0) {
            this.activities = this.activities.map((a) => (a.id === act.id ? act : a));
          } else {
            this.activities = [act, ...this.activities];
          }
        }
      }
      if (msg.type === 'activity.deleted' && msg.data && typeof msg.data === 'object') {
        const id = (msg.data as { id?: string }).id;
        if (id) {
          this.activitiesLoaded = true;
          this.activities = this.activities.filter((a) => a.id !== id);
          if (this.readyToast?.activity_id === id) {
            this.readyToast = null;
          }
        }
      }
      if (msg.type === 'activity.ready' && msg.data && typeof msg.data === 'object') {
        const toast = msg.data as ReadyToast;
        this.readyToast = toast;
        if (typeof Notification !== 'undefined' && Notification.permission === 'granted') {
          try {
            new Notification(`${toast.title} is ready to watch!`, {
              body: 'Download & 5.1 audio post-processing finished.'
            });
          } catch {
            // ignore
          }
        }
      }
    });
  }

  private stopStream(): void {
    if (this.hub) {
      this.hub.close();
      this.hub = null;
    }
  }
}

export const mediaStore = new MediaStore();

// Client-side 5-minute SWR cache for Discover views, meta, and title details
// so switching Home <-> TV <-> Movies <-> Discover paints instantaneously with zero spinner.
const DISCOVER_CLIENT_SWR_MS = 5 * 60 * 1000;

interface CacheBox<T> {
  data: T;
  fetchedAt: number;
}

class DiscoverClientCache {
  private results = new Map<string, CacheBox<DiscoverResult>>();
  private details = new Map<string, CacheBox<TitleDetails>>();
  private trailers = new Map<string, CacheBox<TrailerInfo>>();
  private trailerStreams = new Map<string, CacheBox<TrailerStreamMeta>>();
  private persons = new Map<string, CacheBox<PersonCreditsResponse>>();
  private nzbReleases = new Map<string, CacheBox<InteractiveRelease[]>>();
  private tvMonitors = new Map<number, CacheBox<unknown>>();
  private metaBox: CacheBox<DiscoverMetaResponse> | null = null;

  getMeta(): { data: DiscoverMetaResponse; stale: boolean } | null {
    if (!this.metaBox) return null;
    return {
      data: this.metaBox.data,
      stale: Date.now() - this.metaBox.fetchedAt > DISCOVER_CLIENT_SWR_MS
    };
  }

  setMeta(data: DiscoverMetaResponse): void {
    this.metaBox = { data, fetchedAt: Date.now() };
  }

  getResult(key: string): { data: DiscoverResult; stale: boolean } | null {
    const hit = this.results.get(key);
    if (!hit) return null;
    return {
      data: hit.data,
      stale: Date.now() - hit.fetchedAt > DISCOVER_CLIENT_SWR_MS
    };
  }

  setResult(key: string, data: DiscoverResult): void {
    this.results.set(key, { data, fetchedAt: Date.now() });
  }

  getDetails(key: string): { data: TitleDetails; stale: boolean } | null {
    const hit = this.details.get(key);
    if (!hit) return null;
    return {
      data: hit.data,
      stale: Date.now() - hit.fetchedAt > DISCOVER_CLIENT_SWR_MS
    };
  }

  setDetails(key: string, data: TitleDetails): void {
    this.details.set(key, { data, fetchedAt: Date.now() });
  }

  deleteDetails(key: string): void {
    this.details.delete(key);
  }

  getTrailer(key: string): TrailerInfo | null {
    const hit = this.trailers.get(key);
    return hit ? hit.data : null;
  }

  setTrailer(key: string, data: TrailerInfo): void {
    this.trailers.set(key, { data, fetchedAt: Date.now() });
  }

  getTrailerStream(ytKey: string): TrailerStreamMeta | null {
    const hit = this.trailerStreams.get(ytKey);
    if (!hit) return null;
    // Cached stream metadata valid for 2 hours client-side
    if (Date.now() - hit.fetchedAt > 2 * 60 * 60 * 1000) {
      this.trailerStreams.delete(ytKey);
      return null;
    }
    return hit.data;
  }

  setTrailerStream(ytKey: string, data: TrailerStreamMeta): void {
    this.trailerStreams.set(ytKey, { data, fetchedAt: Date.now() });
  }

  getPerson(key: string): { data: PersonCreditsResponse; stale: boolean } | null {
    const hit = this.persons.get(key);
    if (!hit) return null;
    return {
      data: hit.data,
      stale: Date.now() - hit.fetchedAt > DISCOVER_CLIENT_SWR_MS
    };
  }

  setPerson(key: string, data: PersonCreditsResponse): void {
    this.persons.set(key, { data, fetchedAt: Date.now() });
  }

  getNZBReleases(key: string): InteractiveRelease[] | null {
    const hit = this.nzbReleases.get(key);
    if (!hit) return null;
    // Short 3-minute frontend cache so hovering/reopening doesn't hammer indexers
    if (Date.now() - hit.fetchedAt > 3 * 60 * 1000) {
      this.nzbReleases.delete(key);
      return null;
    }
    return hit.data;
  }

  setNZBReleases(key: string, data: InteractiveRelease[]): void {
    this.nzbReleases.set(key, { data, fetchedAt: Date.now() });
  }

  getTVMonitor<T>(tmdbId: number): { data: T; stale: boolean } | null {
    const hit = this.tvMonitors.get(tmdbId);
    if (!hit) return null;
    const age = Date.now() - hit.fetchedAt;
    if (age > 60 * 60 * 1000) {
      this.tvMonitors.delete(tmdbId);
      return null;
    }
    return { data: hit.data as T, stale: age > 10 * 60 * 1000 };
  }

  setTVMonitor(tmdbId: number, data: unknown): void {
    this.tvMonitors.set(tmdbId, { data, fetchedAt: Date.now() });
  }

  clear(): void {
    this.results.clear();
    this.details.clear();
    this.trailers.clear();
    this.trailerStreams.clear();
    this.tvMonitors.clear();
    this.persons.clear();
    this.nzbReleases.clear();
    this.metaBox = null;
  }
}

export const discoverCache = new DiscoverClientCache();
