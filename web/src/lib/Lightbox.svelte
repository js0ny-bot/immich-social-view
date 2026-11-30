<script lang="ts">
  import { Dialog } from 'bits-ui';
  import { mediaUrl, type Asset } from './api';

  import { t } from './i18n';

  let {
    open = $bindable(false),
    assets,
    index = $bindable(0),
  }: { open?: boolean; assets: Asset[]; index?: number } = $props();

  const asset = $derived(assets[index]);
  const prev = () => (index = (index - 1 + assets.length) % assets.length);
  const next = () => (index = (index + 1) % assets.length);

  function onkeydown(e: KeyboardEvent) {
    if (!open || assets.length < 2) return;
    if (e.key === 'ArrowLeft') prev();
    if (e.key === 'ArrowRight') next();
  }
</script>

<svelte:window {onkeydown} />

<Dialog.Root bind:open>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 z-40 bg-black/90" />
    <Dialog.Content class="fixed inset-0 z-50 flex flex-col text-white outline-none">
      <Dialog.Title class="sr-only">{$t('mediaViewer')}</Dialog.Title>
      <div class="flex items-center justify-between gap-2 p-3 text-sm">
        <span class="tabular-nums opacity-80">{index + 1} / {assets.length}</span>
        <div class="flex items-center gap-3">
          {#if asset?.status === 'ok'}
            <a class="opacity-80 hover:opacity-100" href={mediaUrl(asset.id, 'original')} target="_blank" rel="noopener">{$t('originalFile')}</a>
          {/if}
          <Dialog.Close class="rounded-full p-1.5 hover:bg-white/10" aria-label={$t('close')}>
            <svg viewBox="0 0 24 24" class="size-6" fill="none" stroke="currentColor" stroke-width="2"><path d="M6 6l12 12M18 6L6 18" /></svg>
          </Dialog.Close>
        </div>
      </div>
      <div class="relative flex min-h-0 flex-1 items-center justify-center px-2 pb-4">
        {#if asset}
          {#key asset.id}
            {#if asset.status !== 'ok'}
              <div class="text-center opacity-80">
                <p class="text-lg">{$t(asset.status === 'unavailable' ? 'mediaUnavailable' : 'mediaInvalid')}</p>
                <p class="text-sm">{$t(`asset_${asset.status}`)}</p>
              </div>
            {:else if asset.type === 'VIDEO'}
              <!-- svelte-ignore a11y_media_has_caption -->
              <video
                class="max-h-full max-w-full"
                src={mediaUrl(asset.id, 'video')}
                poster={asset.withoutThumbnail ? undefined : mediaUrl(asset.id, 'preview')}
                controls
                autoplay
                playsinline
              ></video>
            {:else}
              <img class="max-h-full max-w-full object-contain" src={mediaUrl(asset.id, 'preview')} alt={asset.fileName ?? ''} />
            {/if}
          {/key}
        {/if}
        {#if assets.length > 1}
          <button class="absolute top-1/2 left-2 -translate-y-1/2 rounded-full bg-white/10 p-2 hover:bg-white/20" onclick={prev} aria-label={$t('previousMedia')}>
            <svg viewBox="0 0 24 24" class="size-6" fill="none" stroke="currentColor" stroke-width="2"><path d="M15 6l-6 6 6 6" /></svg>
          </button>
          <button class="absolute top-1/2 right-2 -translate-y-1/2 rounded-full bg-white/10 p-2 hover:bg-white/20" onclick={next} aria-label={$t('nextMedia')}>
            <svg viewBox="0 0 24 24" class="size-6" fill="none" stroke="currentColor" stroke-width="2"><path d="M9 6l6 6-6 6" /></svg>
          </button>
        {/if}
      </div>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
