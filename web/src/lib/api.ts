// Thin client for the backend API. All state-changing calls carry the
// X-ISV header the server requires (anti-CSRF).

export type AssetStatus = 'ok' | 'missing' | 'trashed' | 'untagged' | 'unavailable';

export interface Asset {
  id: string;
  status: AssetStatus;
  type?: 'IMAGE' | 'VIDEO' | 'AUDIO' | 'OTHER';
  width?: number;
  height?: number;
  durationMs?: number;
  takenAt?: string;
  fileName?: string;
  withoutThumbnail?: boolean;
}

export type Format = 'markdown' | 'plain';

export interface Post {
  id: number;
  body: string;
  format: Format;
  html: string;
  assets: Asset[];
  createdAt: string;
  updatedAt: string;
}

export interface Page<T> {
  items: T[];
  nextCursor: string;
}

export interface AppConfig {
  mediaSource: string;
  tag?: { id: string; name: string; value: string };
  limits: { bodyChars: number; assetsPerPost: number };
}

export interface PostInput {
  body: string;
  format: Format;
  assetIds: string[];
}

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

/** Called whenever the server answers 401 so the UI can show the login. */
export let onUnauthorized: () => void = () => {};
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn;
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: 'application/json' };
  if (method !== 'GET') headers['X-ISV'] = '1';
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const res = await fetch(path, {
    method,
    headers,
    credentials: 'same-origin',
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 204) return undefined as T;
  let data: any = null;
  try {
    data = await res.json();
  } catch {
    /* non-JSON error page */
  }
  if (!res.ok) {
    if (res.status === 401 && path !== '/api/login') onUnauthorized();
    throw new ApiError(res.status, data?.error ?? `HTTP ${res.status}`);
  }
  return data as T;
}

const q = (params: Record<string, string | number | undefined>) => {
  const s = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== '') s.set(k, String(v));
  const str = s.toString();
  return str ? `?${str}` : '';
};

export const api = {
  session: () => call<{ authenticated: boolean }>('GET', '/api/session'),
  login: (password: string) => call<{ authenticated: boolean }>('POST', '/api/login', { password }),
  logout: () => call<{ authenticated: boolean }>('POST', '/api/logout'),
  config: () => call<AppConfig>('GET', '/api/config'),
  posts: (cursor?: string) => call<Page<Post>>('GET', '/api/posts' + q({ cursor, limit: 20 })),
  assets: (cursor?: string) => call<Page<Asset>>('GET', '/api/assets' + q({ cursor, size: 60 })),
  createPost: (p: PostInput) => call<Post>('POST', '/api/posts', p),
  updatePost: (id: number, p: PostInput) => call<Post>('PUT', `/api/posts/${id}`, p),
  deletePost: (id: number) => call<void>('DELETE', `/api/posts/${id}`),
};

export type MediaKind = 'thumbnail' | 'preview' | 'original' | 'video';
export const mediaUrl = (id: string, kind: MediaKind) => `/media/${encodeURIComponent(id)}/${kind}`;

export const statusLabel: Record<AssetStatus, string> = {
  ok: '',
  missing: '媒体已删除或无法访问',
  trashed: '已移入 Immich 回收站',
  untagged: '已移除标签',
  unavailable: '媒体来源暂不可用',
};

export function formatDuration(ms?: number): string {
  if (!ms) return '';
  const s = Math.round(ms / 1000);
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}
