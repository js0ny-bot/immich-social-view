import { afterEach, describe, expect, it } from 'vitest';
import { get } from 'svelte/store';
import { detectLocale, locale, setLocale, t } from './i18n';

afterEach(() => setLocale('en'));

describe('interface language', () => {
  it('uses the first supported browser preference and otherwise falls back to English', () => {
    expect(detectLocale(['ja-JP', 'zh-Hans-CN', 'en-US'])).toBe('zh-CN');
    expect(detectLocale(['en-GB', 'zh-CN'])).toBe('en');
    expect(detectLocale(['de-DE'])).toBe('en');
  });

  it('updates translations and plural forms when the language changes', () => {
    setLocale('en');
    expect(get(t)('invalidMedia', { count: 1 })).toBe('1 attachment is no longer available.');
    expect(get(t)('invalidMedia', { count: 2 })).toBe('2 attachments are no longer available.');

    setLocale('zh-CN');
    expect(get(t)('invalidMedia', { count: 1 })).toBe('1 项附件已失效。');
    expect(get(t)('taggedMedia', { tag: '旅行 & 相机' })).toBe('标签 旅行 & 相机 中的媒体');
    setLocale('unsupported');
    expect(get(locale)).toBe('zh-CN');
  });
});
