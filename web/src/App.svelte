<script lang="ts">
  import { api, ApiError, setUnauthorizedHandler, type AppConfig, type Asset, type Post } from './lib/api';
  import Composer from './lib/Composer.svelte';
  import Lightbox from './lib/Lightbox.svelte';
  import Login from './lib/Login.svelte';
  import PostCard from './lib/PostCard.svelte';
  import LanguageSelect from './lib/LanguageSelect.svelte';
  import { t, type MessageKey } from './lib/i18n';

  let authed = $state<boolean | null>(null);
  let config = $state<AppConfig | null>(null);
  let posts = $state<Post[]>([]);
  let cursor = $state('');
  let loading = $state(false);
  let error = $state<MessageKey | ''>('');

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
      () => (error = 'configLoadFailed'),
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
      if (!(e instanceof ApiError && e.status === 401)) error = 'postsLoadFailed';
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
    if (!confirm($t('confirmDelete'))) return;
    try {
      await api.deletePost(p.id);
      posts = posts.filter((x) => x.id !== p.id);
    } catch {
      alert($t('postDeleteFailed'));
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
        <h1 class="text-lg font-semibold">{$t('timeline')}</h1>
        {#if config?.tag}<p class="text-xs text-zinc-500">{$t('tag', { tag: config.tag.value })}</p>{/if}
      </div>
      <div class="flex flex-wrap items-center justify-end gap-2">
        <LanguageSelect />
        <button class="rounded-full bg-accent px-4 py-1.5 font-medium text-white hover:bg-accent-strong" onclick={() => compose(null)}>{$t('newPost')}</button>
        <button class="rounded px-2 py-1 text-sm text-zinc-500 hover:bg-zinc-100 dark:hover:bg-zinc-800" onclick={logout}>{$t('signOut')}</button>
      </div>
    </header>

    {#if error}<p class="px-4 py-3 text-sm text-red-600">{$t(error)}</p>{/if}

    {#each posts as p (p.id)}
      <PostCard post={p} onedit={() => compose(p)} ondelete={() => remove(p)} onopen={(i) => view(p, i)} />
    {/each}

    {#if !loading && posts.length === 0 && !error}
      <p class="px-4 py-16 text-center text-zinc-500">{$t('emptyTimeline')}</p>
    {/if}
    {#if cursor}
      <div class="py-4 text-center">
        <button class="rounded px-3 py-1 text-sm text-accent hover:bg-zinc-100 dark:hover:bg-zinc-800" disabled={loading} onclick={() => loadMore()}>
          {$t(loading ? 'loading' : 'olderPosts')}
        </button>
      </div>
    {/if}
  </div>

  <Composer bind:open={composerOpen} {editing} {config} onsaved={saved} />
  <Lightbox bind:open={viewerOpen} assets={viewerAssets} bind:index={viewerIndex} />
{/if}
