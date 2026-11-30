<script lang="ts">
  import { api, ApiError } from './api';

  let { onlogin }: { onlogin: () => void } = $props();
  let password = $state('');
  let error = $state('');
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
      error = err instanceof ApiError && err.status === 401 ? '密码错误' : String(err instanceof Error ? err.message : err);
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
      placeholder="密码"
      required
      class="w-full rounded-lg border border-zinc-300 bg-transparent px-3 py-2 focus:border-accent focus:outline-none dark:border-zinc-700"
    />
    {#if error}<p class="text-sm text-red-600">{error}</p>{/if}
    <button type="submit" disabled={busy || !password} class="w-full rounded-full bg-accent py-2 font-medium text-white hover:bg-accent-strong disabled:opacity-50">
      {busy ? '登录中…' : '登录'}
    </button>
  </form>
</main>
