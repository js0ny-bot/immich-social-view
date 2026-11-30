<script lang="ts">
  import { api, ApiError } from './api';
  import { t, type MessageKey } from './i18n';
  import LanguageSelect from './LanguageSelect.svelte';

  let { onlogin }: { onlogin: () => void } = $props();
  let password = $state('');
  let error = $state<MessageKey | ''>('');
  let busy = $state(false);

  async function submit(e: Event) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      await api.login(password);
      password = '';
      onlogin();
    } catch (err) {
      error = err instanceof ApiError && err.status === 401 ? 'wrongPassword' : 'signInFailed';
    } finally {
      busy = false;
    }
  }
</script>

<main class="grid min-h-dvh place-items-center px-4">
  <form class="w-full max-w-xs space-y-3" onsubmit={submit}>
    <h1 class="text-center text-xl font-semibold">Immich Social View</h1>
    <input
      type="password"
      bind:value={password}
      autocomplete="current-password"
      placeholder={$t('password')}
      aria-label={$t('password')}
      required
      class="w-full rounded-lg border border-zinc-300 bg-transparent px-3 py-2 focus:border-accent focus:outline-none dark:border-zinc-700"
    />
    {#if error}<p class="text-sm text-red-600">{$t(error)}</p>{/if}
    <button type="submit" disabled={busy || !password} class="w-full rounded-full bg-accent py-2 font-medium text-white hover:bg-accent-strong disabled:opacity-50">
      {$t(busy ? 'signingIn' : 'signIn')}
    </button>
    <div class="flex justify-center"><LanguageSelect /></div>
  </form>
</main>
