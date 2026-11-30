<script lang="ts">
  import { api, ApiError, setUnauthorizedHandler, type AppConfig, type Asset, type Post } from './lib/api';
  import Composer from './lib/Composer.svelte';
  import Lightbox from './lib/Lightbox.svelte';
  import Login from './lib/Login.svelte';
  import PostCard from './lib/PostCard.svelte';

  let authed = $state<boolean | null>(null);
  let config = $state<AppConfig | null>(null);
  let posts = $state<Post[]>([]);
  let cursor = $state('');
  let loading = $state(false);
  let error = $state('');

  let composerOpen = $state(false);
  let editing = $state<Post | null>(null);

  let viewerOpen = $state(false);
  let viewerAssets = $state<Asset[]>([]);
  let viewerIndex = $state(0);

  setUnauthorizedHandler(() => (authed = false));

  async function start() {
    try {
      authed = (await api.session()).authenticated;
    } catch {
      authed = false;
    }
    if (authed) await refresh();
  }

  async function refresh() {
    posts = [];
    cursor = '';
    error = '';
    api.config().then(
      (c) => (config = c),
      (e) => (error = `无法读取 Immich 标签：${e instanceof ApiError ? e.message : e}`),
    );
    await loadMore(true);
  }

  async function loadMore(first = false) {
    if (loading || (!first && !cursor)) return;
    loading = true;
    try {
      const page = await api.posts(first ? undefined : cursor);
      posts = first ? page.items : [...posts, ...page.items];
      cursor = page.nextCursor;
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 401)) error = String(e instanceof Error ? e.message : e);
    } finally {
      loading = false;
    }
  }

  function compose(p: Post | null) {
    editing = p;
    composerOpen = true;
  }

  function saved(p: Post, created: boolean) {
    posts = created ? [p, ...posts] : posts.map((x) => (x.id === p.id ? p : x));
  }

  async function remove(p: Post) {
    if (!confirm('删除这条帖子？（Immich 中的媒体不受影响）')) return;
    try {
      await api.deletePost(p.id);
      posts = posts.filter((x) => x.id !== p.id);
    } catch (e) {
      alert(e instanceof Error ? e.message : String(e));
    }
  }

  function view(p: Post, i: number) {
    viewerAssets = p.assets;
    viewerIndex = i;
    viewerOpen = true;
  }

  async function logout() {
    await api.logout().catch(() => {});
    authed = false;
    posts = [];
  }

  start();
</script>

{#if authed === false}
  <Login onlogin={() => ((authed = true), refresh())} />
{:else if authed}
  <div class="mx-auto min-h-dvh max-w-2xl border-zinc-200 bg-white sm:border-x dark:border-zinc-800 dark:bg-zinc-900">
    <header class="sticky top-0 z-30 flex items-center justify-between border-b border-zinc-200 bg-white/85 px-4 py-3 backdrop-blur dark:border-zinc-800 dark:bg-zinc-900/85">
      <div>
        <h1 class="text-lg font-semibold">时间线</h1>
        {#if config}<p class="text-xs text-zinc-500">标签 <span class="font-mono">{config.tag.value}</span></p>{/if}
      </div>
      <div class="flex items-center gap-2">
        <button class="rounded-full bg-accent px-4 py-1.5 font-medium text-white hover:bg-accent-strong" onclick={() => compose(null)}>发帖</button>
        <button class="rounded px-2 py-1 text-sm text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800" onclick={logout}>退出</button>
      </div>
    </header>

    {#if error}<p class="px-4 py-3 text-sm text-red-600">{error}</p>{/if}

    {#each posts as p (p.id)}
      <PostCard post={p} onedit={() => compose(p)} ondelete={() => remove(p)} onopen={(i) => view(p, i)} />
    {/each}

    {#if !loading && posts.length === 0 && !error}
      <p class="px-4 py-16 text-center text-zinc-500">还没有帖子。点“发帖”从标签里挑选媒体。</p>
    {/if}
    {#if cursor}
      <div class="py-4 text-center">
        <button class="rounded px-3 py-1 text-sm text-accent hover:bg-zinc-100 dark:hover:bg-zinc-800" disabled={loading} onclick={() => loadMore()}>
          {loading ? '加载中…' : '更早的帖子'}
        </button>
      </div>
    {/if}
  </div>

  <Composer bind:open={composerOpen} {editing} {config} onsaved={saved} />
  <Lightbox bind:open={viewerOpen} assets={viewerAssets} bind:index={viewerIndex} />
{/if}
