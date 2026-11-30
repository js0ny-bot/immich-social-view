<script lang="ts">
  import type { Post } from './api';
  import MediaGrid from './MediaGrid.svelte';

  let {
    post,
    onedit,
    ondelete,
    onopen,
  }: { post: Post; onedit: () => void; ondelete: () => void; onopen: (index: number) => void } = $props();

  const fmt = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
  const created = $derived(fmt.format(new Date(post.createdAt)));
  const edited = $derived(post.updatedAt !== post.createdAt);
  const invalid = $derived(post.assets.filter((a) => a.status !== 'ok' && a.status !== 'unavailable').length);
</script>

<article class="border-b border-zinc-200 px-4 py-4 dark:border-zinc-800">
  <header class="mb-2 flex items-center justify-between text-sm text-zinc-500">
    <time datetime={post.createdAt} title={post.createdAt}>{created}{edited ? ' · 已编辑' : ''}</time>
    <div class="flex gap-1">
      <button class="rounded px-2 py-0.5 hover:bg-zinc-200 dark:hover:bg-zinc-800" onclick={onedit}>编辑</button>
      <button class="rounded px-2 py-0.5 text-red-600 hover:bg-red-50 dark:hover:bg-red-950" onclick={ondelete}>删除</button>
    </div>
  </header>
  {#if post.body}
    <div class="prose-post mb-3">{@html post.html}</div>
  {/if}
  <MediaGrid assets={post.assets} {onopen} />
  {#if invalid > 0}
    <p class="mt-2 text-xs text-zinc-500">{invalid} 项媒体已失效（在 Immich 中被删除、移入回收站或移除了标签）。</p>
  {/if}
</article>
