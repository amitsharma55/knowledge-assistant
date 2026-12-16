import { useState } from 'react';
import { GearIcon, ChevronLeftIcon, SunIcon, MoonIcon } from '../icons.jsx';
import { applyTheme } from '../theme.js';

// New chat lives at the top of the sidebar now: three equal bordered buttons
// up here gave the screen no main action.
export default function TopBar({ title, teams, team, onTeamChange, streaming, onToggleReview, reviewOpen }) {
  // main.jsx set the starting theme on <html> before the first render.
  const [theme, setTheme] = useState(() => document.documentElement.dataset.theme || 'light');
  const next = theme === 'dark' ? 'light' : 'dark';
  function toggleTheme() {
    applyTheme(next);
    setTheme(next);
  }

  return (
    <header className="h-14 border-b border-rule bg-surface flex items-center px-4 gap-4">
      <div className="flex items-center gap-2.5 shrink-0">
        <div className="w-[30px] h-[30px] rounded-lg bg-ink text-surface flex items-center justify-center font-serif font-semibold text-sm">
          K
        </div>
        <span className="font-semibold text-ink text-[15px]">Knowledge Assistant</span>
      </div>
      {/* A pill rather than a bare select: the team decides which documents
          are searched, so it should read as the current scope. */}
      <label className="flex items-center gap-2 shrink-0 h-8 pl-3 pr-1.5 rounded-full bg-surface-2 border border-rule text-[13px] text-ink-3">
        <span className="w-2 h-2 rounded-full bg-good" aria-hidden="true" />
        Team
        <select
          value={team ?? ''}
          onChange={e => onTeamChange(e.target.value)}
          /* Only streaming locks this: switching teams mid-answer would leave
             the retrieved chunks scoped to a team the user has left. */
          disabled={streaming}
          className="bg-transparent font-medium text-ink py-1 pr-1 rounded-full disabled:opacity-50 disabled:cursor-not-allowed">
          {teams.length === 0 && <option value="">No teams</option>}
          {teams.map(t => <option key={t.slug} value={t.slug}>{t.displayName}</option>)}
        </select>
      </label>
      <h1 className="flex-1 text-sm text-ink-3 truncate font-normal min-w-0">{title}</h1>
      <button
        onClick={toggleTheme}
        aria-label={`Switch to ${next} mode`}
        title={`Switch to ${next} mode`}
        className="shrink-0 w-9 h-9 inline-flex items-center justify-center rounded-lg text-ink-2 hover:bg-surface-2 hover:text-ink">
        {theme === 'dark' ? <SunIcon className="w-4 h-4" /> : <MoonIcon className="w-4 h-4" />}
      </button>
      <button
        onClick={onToggleReview}
        aria-pressed={reviewOpen}
        className="shrink-0 h-9 inline-flex items-center gap-1.5 px-3 text-sm rounded-lg text-ink-2 hover:bg-surface-2 hover:text-ink">
        {reviewOpen
          ? <><ChevronLeftIcon className="w-4 h-4" />Back to chat</>
          : <><GearIcon className="w-4 h-4" />Admin</>}
      </button>
    </header>
  );
}
