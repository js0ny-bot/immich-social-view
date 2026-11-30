<script lang="ts">
  import { onMount } from 'svelte';
  import { api, ApiError, type Asset } from './api';
  import MediaTile from './MediaTile.svelte';

  let {
    selected,
    max,
    ontoggle,
  }: { selected: string[]; max: number; ontoggle: (a: Asset) => void } = $props();

  let items = $state<Asset[]>([]);
  let cursor = $state('');
  let loading = $state(false);
  let done = $state(false);
  let error = $state('');

  async function load() {
    if (loading || done) return;
    loading = true;
    error = '';
    try {
      const page = await api.assets(cursor || undefined);
      const seen = new Set(items.map((a) => a.id));
      items = [...items, ...page.items.filter((a) => !seen.has(a.id))];
      cursor = page.nextCursor;
      done = !page.nextCursor;
    } catch (e) {
      error = e instanceof ApiError ? e.message : String(e);
    } finally {
      loading = false;
    }
  }

  onMount(() => {
    load();
  });

  const pos = (id: string) => selected.indexOf(id);
</script>

<div>
  {#if error}
    <p class="mb-2 text-sm text-red-600">加载失败：{error}</p>
  {/if}
  {#if !loading && items.length === 0 && !error}
    <p class="py-6 text-center text-sm text-zinc-500">暂无可选媒体。</p>
  {/if}
  <div class="grid grid-cols-3 gap-1 sm:grid-cols-4">
    {#each items as a (a.id)}
      {@const p = pos(a.id)}
      <button
        type="button"
        class="relative aspect-square overflow-hidden rounded focus-visible:outline-2 focus-visible:outline-accent disabled:opacity-40"
        class:ring-3={p >= 0}
        class:ring-accent={p >= 0}
        disabled={p < 0 && selected.length >= max}
        aria-pressed={p >= 0}
        aria-label={a.fileName ?? a.id}
        onclick={() => ontoggle(a)}
      >
        <MediaTile asset={a} />
        {#if p >= 0}
          <span class="absolute top-1 right-1 grid size-6 place-items-center rounded-full bg-accent text-xs font-semibold text-white">
            {p + 1}
          </span>
        {/if}
      </button>
    {/each}
  </div>
  {#if !done}
    <div class="mt-2 text-center">
      <button type="button" class="rounded px-3 py-1 text-sm text-accent hover:bg-zinc-100 dark:hover:bg-zinc-800" disabled={loading} onclick={load}>
        {loading ? '加载中…' : '加载更多'}
      </button>
    </div>
  {/if}
</div>
