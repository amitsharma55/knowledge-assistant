import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { initialTheme, applyTheme } from './theme.js';

// Same in-memory store as Sidebar.test.jsx: Node 25's localStorage global
// shadows jsdom's and is inert.
let store;
beforeEach(() => {
  store = new Map();
  vi.stubGlobal('localStorage', {
    getItem: k => (store.has(k) ? store.get(k) : null),
    setItem: (k, v) => store.set(k, String(v)),
  });
});
afterEach(() => vi.unstubAllGlobals());

describe('theme', () => {
  it('remembers the chosen theme and marks <html> with it', () => {
    applyTheme('dark');
    expect(document.documentElement.dataset.theme).toBe('dark');
    expect(initialTheme()).toBe('dark');
  });

  it('ignores a corrupt saved value', () => {
    store.set('ka.theme', 'purple');
    expect(['light', 'dark']).toContain(initialTheme());
  });
});
