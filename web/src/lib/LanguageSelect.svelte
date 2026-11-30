<script lang="ts">
  import { languages, locale, setLocale, t } from './i18n';
</script>

<select
  aria-label={$t('language')}
  class="rounded border border-zinc-300 bg-transparent px-1.5 py-1 text-sm dark:border-zinc-700"
  value={$locale}
  onchange={(event) => setLocale(event.currentTarget.value)}
>
  {#each Object.entries(languages) as [code, name] (code)}
    <option value={code} lang={code}>{name}</option>
  {/each}
</select>
