<script lang="ts">
  import { mediaUrl, formatDuration, type Asset } from './api';

  import { t } from './i18n';

  let {
    asset,
    size = 'thumbnail',
    class: klass = '',
  }: { asset: Asset; size?: 'thumbnail' | 'preview'; class?: string } = $props();

  let failed = $state(false);
</script>

{#if asset.status === 'ok' && !failed}
  <div class="relative h-full w-full overflow-hidden bg-zinc-200 dark:bg-zinc-800 {klass}">
    {#if !asset.withoutThumbnail}
      <img
        src={mediaUrl(asset.id, size)}
        alt={asset.fileName ?? ''}
        loading="lazy"
        decoding="async"
        class="h-full w-full object-cover"
        onerror={() => (failed = true)}
      />
    {/if}
    {#if asset.type === 'VIDEO'}
      <span class="pointer-events-none absolute inset-0 grid place-items-center">
        <span class="grid size-11 place-items-center rounded-full bg-black/55 text-white">
          <svg viewBox="0 0 24 24" class="ml-0.5 size-6" fill="currentColor" aria-hidden="true"><path d="M8 5v14l11-7z" /></svg>
        </span>
      </span>
      {#if asset.withoutThumbnail && asset.fileName}
        <span class="absolute inset-x-1 bottom-1 truncate text-center text-xs">{asset.fileName}</span>
      {/if}
      {#if asset.durationMs}
        <span class="absolute bottom-1.5 left-1.5 rounded bg-black/60 px-1.5 text-xs text-white tabular-nums">
          {formatDuration(asset.durationMs)}
        </span>
      {/if}
    {/if}
  </div>
{:else}
  <!-- Invalid (deleted / trashed / untagged) or unreachable: keep the slot. -->
  <div
    class="flex h-full w-full flex-col items-center justify-center gap-1 bg-zinc-200 p-2 text-center text-zinc-500 dark:bg-zinc-800 dark:text-zinc-400 {klass}"
    title={$t(failed ? 'mediaLoadFailed' : `asset_${asset.status}`)}
  >
    <svg viewBox="0 0 24 24" class="size-6" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true">
      <rect x="3" y="4" width="18" height="16" rx="2" /><path d="M4 4l16 16" />
    </svg>
    <span class="text-sm font-medium">{$t(asset.status === 'unavailable' || failed ? 'mediaUnavailable' : 'mediaInvalid')}</span>
    {#if asset.status !== 'ok'}
      <span class="text-xs">{$t(`asset_${asset.status}`)}</span>
    {/if}
  </div>
{/if}
