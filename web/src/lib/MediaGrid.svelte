<script lang="ts">
  import type { Asset } from './api';
  import { t } from './i18n';
  import { gridLayout } from './layout';
  import MediaTile from './MediaTile.svelte';

  let { assets, onopen }: { assets: Asset[]; onopen: (index: number) => void } = $props();
  const layout = $derived(gridLayout(assets.length));
</script>

{#if assets.length > 0}
  <div
    class="grid grid-cols-2 gap-0.5 overflow-hidden rounded-xl border border-zinc-200 dark:border-zinc-800 {assets.length === 1
      ? 'aspect-[16/10]'
      : layout.rows === 1
        ? 'aspect-[2/1]'
        : 'aspect-[16/10]'}"
    style:grid-template-rows="repeat({layout.rows === 1 ? 2 : 2}, minmax(0, 1fr))"
  >
    {#each layout.cells as cell (cell.index)}
      {@const a = assets[cell.index]}
      <button
        type="button"
        class="relative min-h-0 cursor-zoom-in focus-visible:outline-2 focus-visible:outline-accent"
        style:grid-column="span {cell.colSpan}"
        style:grid-row="span {cell.rowSpan}"
        onclick={() => onopen(cell.index)}
        aria-label={$t('viewMedia', { index: cell.index + 1 })}
      >
        <MediaTile asset={a} size={assets.length === 1 ? 'preview' : 'thumbnail'} />
        {#if cell.more > 0}
          <span class="absolute inset-0 grid place-items-center bg-black/50 text-2xl font-semibold text-white">
            +{cell.more}
          </span>
        {/if}
      </button>
    {/each}
  </div>
{/if}
