import { useState } from 'react';
import { SendIcon, StopIcon } from '../icons.jsx';

export default function Composer({ onSend, onStop, streaming, disabled, teamLabel }) {
  const [text, setText] = useState('');

  function submit() {
    const t = text.trim();
    if (!t || streaming || disabled) return;
    setText('');
    onSend(t);
  }

  return (
    <div className="border-t border-rule bg-surface p-3">
      {/* The team decides which documents are searched, and it is otherwise
          only visible in the top bar's switcher. */}
      {teamLabel && (
        <p className="inline-block mb-2 px-2 py-1 text-xs rounded-full border border-rule-2 text-ink-2">
          Asking {teamLabel} docs
        </p>
      )}
      <div className="flex items-end gap-2">
        <textarea
          value={text}
          onChange={e => setText(e.target.value)}
          onKeyDown={e => {
            if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); submit(); }
          }}
          rows={2}
          /* Deliberately still editable while streaming, so the next question
             can be drafted while the current answer arrives. Only a missing
             team disables it. */
          disabled={disabled}
          aria-label="Ask a question"
          placeholder="Ask about an integration, its fields, its jobs…"
          className="flex-1 resize-none rounded-md border border-rule-2 px-3 py-2 focus:outline-none focus:ring-2 focus:ring-accent disabled:bg-paper"
        />
        {streaming ? (
          <button
            onClick={onStop}
            className="h-9 px-4 inline-flex items-center gap-1.5 rounded-md border border-rule-2 text-ink-2 text-sm hover:bg-surface-2">
            <StopIcon className="w-3 h-3" />
            Stop
          </button>
        ) : (
          <button
            onClick={submit}
            disabled={disabled || !text.trim()}
            className="h-9 px-4 inline-flex items-center gap-1.5 rounded-md bg-ink text-white text-sm hover:bg-ink/85 disabled:bg-rule-2 disabled:cursor-not-allowed">
            <SendIcon className="w-3.5 h-3.5" />
            Send
          </button>
        )}
      </div>
      <p className="mt-2 text-[11px] text-ink-3 text-center">
        Knowledge Assistant is an AI chatbot and can make mistakes. Verify important information.
      </p>
    </div>
  );
}
