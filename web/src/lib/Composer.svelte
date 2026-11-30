<script lang="ts">
  import { Dialog } from 'bits-ui';
  import { api, ApiError, type Asset, type AppConfig, type Format, type Post } from './api';
  import { move } from './layout';
  import AssetPicker from './AssetPicker.svelte';
  import MediaTile from './MediaTile.svelte';

  let {
    open = $bindable(false),
    editing = null,
    config,
    onsaved,
  }: { open?: boolean; editing?: Post | null; config: AppConfig | null; onsaved: (p: Post, created: boolean) => void } = $props();

  let body = $state('');
  let format = $state<Format>('markdown');
  let chosen = $state<Asset[]>([]);
  let saving = $state(false);
  let error = $state('');

  const maxAssets = $derived(config?.limits.assetsPerPost ?? 50);
  const maxChars = $derived(config?.limits.bodyChars ?? 10000);
  const chars = $derived([...body].length);
  const canSave = $derived(!saving && chars <= maxChars && (body.trim() !== '' || chosen.length > 0));

  // Reset the form every time the dialog opens.
  $effect(() => {
    if (open) {
      body = editing?.body ?? '';
      format = editing?.format ?? 'markdown';
      chosen = editing ? [...editing.assets] : [];
      error = '';
      saving = false;
    }
  });

  function toggle(a: Asset) {
    const i = chosen.findIndex((c) => c.id === a.id);
    if (i >= 0) chosen = chosen.filter((_, j) => j !== i);
    else if (chosen.length < maxAssets) chosen = [...chosen, a];
  }

  async function save(e: Event) {
    e.preventDefault();
    if (!canSave) return;
    saving = true;
    error = '';
    const input = { body, format, assetIds: chosen.map((a) => a.id) };
    try {
      const p = editing ? await api.updatePost(editing.id, input) : await api.createPost(input);
      onsaved(p, !editing);
      open = false;
    } catch (err) {
      error = err instanceof ApiError ? err.message : String(err);
    } finally {
      saving = false;
    }
  }
</script>

<Dialog.Root bind:open>
  <Dialog.Portal>
    <Dialog.Overlay class="fixed inset-0 z-40 bg-black/40" />
    <Dialog.Content
      class="fixed inset-x-0 top-0 z-50 mx-auto flex max-h-dvh w-full max-w-2xl flex-col bg-white shadow-xl outline-none sm:top-8 sm:max-h-[calc(100dvh-4rem)] sm:rounded-xl dark:bg-zinc-900"
    >
      <form class="flex min-h-0 flex-1 flex-col" onsubmit={save}>
        <div class="flex items-center justify-between border-b border-zinc-200 px-4 py-3 dark:border-zinc-800">
          <Dialog.Title class="font-semibold">{editing ? '编辑帖子' : '新帖子'}</Dialog.Title>
          <Dialog.Close type="button" class="rounded-full p-1 hover:bg-zinc-100 dark:hover:bg-zinc-800" aria-label="关闭">
            <svg viewBox="0 0 24 24" class="size-5" fill="none" stroke="currentColor" stroke-width="2"><path d="M6 6l12 12M18 6L6 18" /></svg>
          </Dialog.Close>
        </div>

        <div class="min-h-0 flex-1 overflow-y-auto px-4 py-3">
          <textarea
            bind:value={body}
            rows="5"
            placeholder="写点什么…"
            class="w-full resize-y rounded-lg border border-zinc-300 bg-transparent p-2 focus:border-accent focus:outline-none dark:border-zinc-700"
          ></textarea>
          <div class="mt-1 flex items-center justify-between text-xs text-zinc-500">
            <label class="flex items-center gap-1.5">
              <input type="checkbox" checked={format === 'markdown'} onchange={(e) => (format = e.currentTarget.checked ? 'markdown' : 'plain')} />
              Markdown
            </label>
            <span class:text-red-600={chars > maxChars}>{chars} / {maxChars}</span>
          </div>

          {#if chosen.length > 0}
            <h3 class="mt-4 mb-1 text-sm font-medium">已选媒体（{chosen.length} / {maxAssets}，按顺序展示）</h3>
            <ol class="flex gap-2 overflow-x-auto pb-2">
              {#each chosen as a, i (a.id)}
                <li class="relative w-24 shrink-0">
                  <div class="aspect-square overflow-hidden rounded"><MediaTile asset={a} /></div>
                  <div class="mt-1 flex justify-between text-xs">
                    <button type="button" class="rounded px-1 hover:bg-zinc-100 disabled:opacity-30 dark:hover:bg-zinc-800" disabled={i === 0} onclick={() => (chosen = move(chosen, i, -1))} aria-label="前移">←</button>
                    <button type="button" class="rounded px-1 text-red-600 hover:bg-red-50 dark:hover:bg-red-950" onclick={() => toggle(a)} aria-label="移除">移除</button>
                    <button type="button" class="rounded px-1 hover:bg-zinc-100 disabled:opacity-30 dark:hover:bg-zinc-800" disabled={i === chosen.length - 1} onclick={() => (chosen = move(chosen, i, 1))} aria-label="后移">→</button>
                  </div>
                </li>
              {/each}
            </ol>
          {/if}

          {#if open && config?.mediaSource}
            <h3 class="mt-4 mb-1 text-sm font-medium">
              {#if config.tag}
                标签 <span class="font-mono">{config.tag.value}</span> 中的媒体
              {:else}
                可选媒体
              {/if}
            </h3>
            <AssetPicker selected={chosen.map((a) => a.id)} max={maxAssets} ontoggle={toggle} />
          {/if}
        </div>

        <div class="flex items-center justify-end gap-3 border-t border-zinc-200 px-4 py-3 dark:border-zinc-800">
          {#if error}<p class="mr-auto text-sm text-red-600">{error}</p>{/if}
          <button type="submit" disabled={!canSave} class="rounded-full bg-accent px-5 py-1.5 font-medium text-white hover:bg-accent-strong disabled:opacity-50">
            {saving ? '保存中…' : editing ? '保存' : '发布'}
          </button>
        </div>
      </form>
    </Dialog.Content>
  </Dialog.Portal>
</Dialog.Root>
