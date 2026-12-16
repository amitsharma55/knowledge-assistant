import { useState } from 'react';
import { groupByDate } from '../dateGroups.js';
import { TrashIcon, PlusIcon, ChevronLeftIcon, UploadIcon } from '../icons.jsx';

export default function Sidebar({ chats, currentChatId, onSelect, onDelete, onContribute, onNewChat }) {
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
      <aside aria-label="Conversations" className="w-14 shrink-0 border-r border-rule bg-paper flex flex-col items-center gap-2 py-3">
        <button onClick={toggle} aria-expanded="false" aria-label="Expand sidebar" title="Expand sidebar"
          className="p-2 rounded-lg text-ink-3 hover:text-ink hover:bg-surface-2">
          <ChevronLeftIcon className="w-4 h-4 rotate-180" />
        </button>
        <button onClick={onNewChat} aria-label="New chat" title="New chat"
          className="p-2 rounded-lg bg-ink text-surface hover:opacity-85">
          <PlusIcon className="w-4 h-4" />
        </button>
        <button onClick={onContribute} aria-label="Add to knowledge base" title="Add to knowledge base"
          className="mt-auto p-2 rounded-lg border border-rule-2 bg-surface text-ink-2 hover:bg-surface-2 hover:text-ink">
          <UploadIcon className="w-4 h-4" />
        </button>
      </aside>
    );
  }

  return (
    <aside aria-label="Conversations" className="w-64 shrink-0 border-r border-rule bg-paper flex flex-col">
      {/* New chat is the main action, so it heads the list; contributing a
          document is occasional and sits at the bottom, out of the way. */}
      <div className="p-2 pt-3 flex gap-2">
        <button
          onClick={onNewChat}
          className="flex-1 min-w-0 h-10 flex items-center justify-center gap-2 text-sm font-medium rounded-[10px] bg-ink text-surface hover:opacity-85">
          <PlusIcon className="w-4 h-4" />New chat
        </button>
        <button onClick={toggle} aria-expanded="true" aria-label="Collapse sidebar" title="Collapse sidebar"
          className="shrink-0 p-2 rounded-lg text-ink-3 hover:text-ink hover:bg-surface-2">
          <ChevronLeftIcon className="w-4 h-4" />
        </button>
      </div>
      <div className="flex-1 min-h-0 overflow-y-auto pb-2">
      {groups.length === 0 && (
        <p className="p-4 text-sm text-ink-3">No conversations yet. Ask a question to start one.</p>
      )}
      {groups.map(group => (
        <div key={group.label} className="pt-3">
          <h2 className="px-5 pb-1 text-xs font-medium text-ink-3">{group.label}</h2>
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
                      (current ? 'bg-surface text-ink font-medium shadow-sm ring-1 ring-rule' : 'text-ink-2 hover:bg-surface hover:text-ink')
                    }>
                    {c.title}
                  </button>
                  {confirming === c.id ? (
                    <span className="flex items-center gap-1 pr-2">
                      <button
                        onClick={() => { setConfirming(null); onDelete(c.id); }}
                        className="text-xs px-1.5 py-1 rounded bg-danger text-surface hover:bg-danger/90">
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
      </div>
      <div className="p-2 border-t border-rule">
        <button
          onClick={onContribute}
          className="w-full h-10 flex items-center gap-2 px-3 text-sm rounded-[10px] border border-rule-2 bg-surface text-ink-2 hover:bg-surface-2 hover:text-ink">
          <UploadIcon className="w-4 h-4" />Add to knowledge base
        </button>
      </div>
    </aside>
  );
}

