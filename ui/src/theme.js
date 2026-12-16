// The theme lives on <html data-theme>, where index.css swaps the colour
// tokens. A saved choice wins; with none, the OS setting decides. Storage can
// throw in locked-down browsers, so failures fall back to the OS setting.
const KEY = 'ka.theme';

export function initialTheme() {
  try {
    const saved = localStorage.getItem(KEY);
    if (saved === 'light' || saved === 'dark') return saved;
  } catch {}
  return window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

export function applyTheme(theme) {
  document.documentElement.dataset.theme = theme;
  try { localStorage.setItem(KEY, theme); } catch {}
}
