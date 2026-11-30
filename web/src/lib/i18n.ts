import { createInstance } from 'i18next';
import { derived, readonly, writable } from 'svelte/store';
import en from './locales/en';
import zhCN from './locales/zh-CN';

export const languages = {
  en: 'English',
  'zh-CN': '简体中文',
} as const;

export type Locale = keyof typeof languages;
export type MessageKey = Exclude<keyof typeof en, 'invalidMedia_one' | 'invalidMedia_other'> | 'invalidMedia';

const fallback: Locale = 'en';
const preferenceKey = 'immich-social-view.locale';

function isLocale(value: string | null): value is Locale {
  return value !== null && Object.hasOwn(languages, value);
}

export function detectLocale(preferred: readonly string[]): Locale {
  for (const language of preferred) {
    const base = language.split('-')[0].toLowerCase();
    if (base === 'zh') return 'zh-CN';
    if (base === 'en') return 'en';
  }
  return fallback;
}

function initialLocale(): Locale {
  try {
    const saved = globalThis.localStorage?.getItem(preferenceKey) ?? null;
    if (isLocale(saved)) return saved;
  } catch {
    // The browser may disable access to local storage.
  }
  const browser = globalThis.navigator;
  return detectLocale(browser?.languages?.length ? browser.languages : browser?.language ? [browser.language] : []);
}

const initial = initialLocale();
const current = writable(initial);
export const locale = readonly(current);
const i18n = createInstance();
void i18n.init({
  lng: initial,
  fallbackLng: fallback,
  supportedLngs: Object.keys(languages),
  resources: { en: { translation: en }, 'zh-CN': { translation: zhCN } },
  initAsync: false,
  returnEmptyString: true,
  interpolation: { escapeValue: false }, // Svelte renders translations as text.
});

export const t = derived(locale, (language) => {
  const translate = i18n.getFixedT(language);
  return (key: MessageKey, values: Record<string, string | number> = {}) => translate(key, values);
});

if (typeof document !== 'undefined') document.documentElement.lang = initial;

export function setLocale(value: string) {
  if (!isLocale(value)) return;
  current.set(value);
  if (typeof document !== 'undefined') document.documentElement.lang = value;
  try {
    globalThis.localStorage?.setItem(preferenceKey, value);
  } catch {
    // The choice still applies for this session.
  }
}
