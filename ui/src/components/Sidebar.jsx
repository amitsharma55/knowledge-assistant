import { useState } from 'react';
import { groupByDate } from '../dateGroups.js';
import { TrashIcon, PlusIcon, ChevronLeftIcon } from '../icons.jsx';

export default function Sidebar({ chats, currentChatId, onSelect, onDelete, onContribute }) {
  const groups = groupByDate(chats);
  // Which row is asking to confirm. Deleting a conversation is not undoable and
  // the control used to be a bare × that fired on first click.
  const [confirming, setConfirming] = useState(null);
  // Remembered like the sources rail ('ka.panel'); storage can throw in
  // locked-down browsers, so it falls back to open.
  const [open, setOpen] = useState(() => {
    try { return localStorage.getItem('ka.sidebar') !== 'closed'; } catch { return true; }
  });
  function toggle() {
    setOpen(o => {
      try { localStorage.setItem('ka.sidebar', o ? 'closed' : 'open'); } catch {}
      return !o;
    });
  }

  if (!open) {
    return (
      <aside aria-label="Conversations" className="w-14 shrink-0 border-r border-rule bg-paper flex flex-col items-center gap-2 py-2">
        <button onClick={toggle} aria-expanded="false" aria-label="Expand sidebar" title="Expand sidebar"
          className="p-2 rounded-md text-ink-3 hover:text-ink hover:bg-mute-bg/60">
          <ChevronLeftIcon className="w-4 h-4 rotate-180" />
        </button>
        <button onClick={onContribute} aria-label="Add to knowledge base" title="Add to knowledge base"
          className="p-2 rounded-md border border-accent-edge bg-accent-tint/50 hover:bg-accent-tint">
          <PlusIcon className="w-4 h-4 text-accent" />
        </button>
      </aside>
    );
  }

  return (
    <aside aria-label="Conversations" className="w-64 shrink-0 border-r border-rule bg-paper overflow-y-auto">
      {/* Pinned above the history so it is findable however long the list gets. */}
      <div className="sticky top-0 bg-paper p-2 border-b border-rule flex gap-2">
        <button
          onClick={onContribute}
          className="flex-1 min-w-0 flex items-center justify-center gap-1.5 text-sm font-medium px-3 py-2 rounded-md border border-accent-edge bg-accent-tint/50 text-ink hover:bg-accent-tint">
          <PlusIcon className="w-4 h-4 text-accent" />Add to knowledge base
        </button>
        <button onClick={toggle} aria-expanded="true" aria-label="Collapse sidebar" title="Collapse sidebar"
          className="shrink-0 p-2 rounded-md text-ink-3 hover:text-ink hover:bg-mute-bg/60">
          <ChevronLeftIcon className="w-4 h-4" />
        </button>
      </div>
      {groups.length === 0 && (
        <p className="p-4 text-sm text-ink-3">No conversations yet. Ask a question to start one.</p>
      )}
      {groups.map(group => (
        <div key={group.label} className="pt-3">
          <h2 className="px-5 pb-1 text-[11px] font-medium text-ink-3">{group.label}</h2>
          <ul>
            {group.items.map(c => {
              const current = c.id === currentChatId;
              return (
                <li key={c.id} className="group relative flex items-center">
                  <button
                    onClick={() => onSelect(c.id)}
                    aria-current={current ? 'true' : undefined}
                    className={
                      'flex-1 min-w-0 text-left truncate mx-2 px-3 py-2 text-sm rounded-md ' +
                      (current ? 'bg-surface text-ink font-medium shadow-sm ring-1 ring-rule' : 'text-ink-2 hover:bg-mute-bg/60')
                    }>
                    {c.title}
                  </button>
                  {confirming === c.id ? (
                    <span className="flex items-center gap-1 pr-2">
                      <button
                        onClick={() => { setConfirming(null); onDelete(c.id); }}
                        className="text-xs px-1.5 py-1 rounded bg-danger text-white hover:bg-danger/90">
                        Delete
                      </button>
                      <button
                        onClick={() => setConfirming(null)}
                        className="text-xs px-1.5 py-1 rounded text-ink-2 hover:bg-mute-bg">
                        Keep
                      </button>
                    </span>
                  ) : (
                    <button
                      onClick={() => setConfirming(c.id)}
                      aria-label={`Delete conversation ${c.title}`}
                      /* focus:opacity-100 keeps this reachable by keyboard;
                         opacity alone hid it from anyone not using a mouse. */
                      className="shrink-0 mr-2 p-1.5 rounded text-ink-3 opacity-0 group-hover:opacity-100 focus-visible:opacity-100 hover:text-danger hover:bg-mute-bg">
                      <TrashIcon />
                    </button>
                  )}
                </li>
              );
            })}
          </ul>
        </div>
      ))}
    </aside>
  );
}

