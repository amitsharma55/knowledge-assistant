import { useState } from 'react';
import { ArrowUpIcon, StopIcon, BookIcon } from '../icons.jsx';

// The box sits in the same 46rem column as the answers, so the eye does not
// jump to the screen edge between reading and asking. `hero` drops the bottom
// padding when the empty thread centres it under the headline.
export default function Composer({ onSend, onStop, streaming, disabled, teamLabel, hero = false }) {
  const [text, setText] = useState('');

  function submit() {
    const t = text.trim();
    if (!t || streaming || disabled) return;
    setText('');
    onSend(t);
  }

  return (
    <div className={hero ? '' : 'bg-surface px-4 sm:px-10 pt-2 pb-3'}>
      <div className="max-w-[46rem] mx-auto">
        <div className="rounded-2xl border border-rule-2 bg-surface shadow-float pl-4 pr-2.5 py-2.5 flex flex-col gap-1.5
                        focus-within:border-ink-3">
          <textarea
            value={text}
            onChange={e => setText(e.target.value)}
            onKeyDown={e => {
              if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); submit(); }
            }}
            rows={hero ? 2 : 1}
            /* Deliberately still editable while streaming, so the next question
               can be drafted while the current answer arrives. Only a missing
               team disables it. */
            disabled={disabled}
            aria-label="Ask a question"
            placeholder={hero ? 'Ask about an integration, its fields, its jobs…' : 'Ask a follow-up…'}
            className="resize-none bg-transparent text-base leading-normal py-1 text-ink placeholder:text-ink-3 focus:outline-none disabled:cursor-not-allowed"
          />
          <div className="flex items-center gap-2">
            {/* The team decides which documents are searched, and it is
                otherwise only visible in the top bar's switcher. */}
            {teamLabel && (
              <p className="inline-flex items-center gap-1.5 h-[26px] px-2.5 rounded-full border border-rule bg-surface-2 text-ink-2 text-xs font-medium">
                <BookIcon className="w-3 h-3" />
                Asking {teamLabel} docs
              </p>
            )}
            <div className="flex-1" />
            {streaming ? (
              <button
                onClick={onStop}
                className="h-9 px-3.5 inline-flex items-center gap-1.5 rounded-full border border-rule-2 text-ink-2 text-[13px] hover:bg-surface-2 hover:text-ink">
                <StopIcon className="w-3 h-3" />
                Stop
              </button>
            ) : (
              <button
                onClick={submit}
                disabled={disabled || !text.trim()}
                aria-label="Send"
                className="w-9 h-9 inline-flex items-center justify-center rounded-full bg-ink text-surface hover:opacity-85 disabled:bg-rule-2 disabled:text-ink-3 disabled:cursor-not-allowed">
                <ArrowUpIcon className="w-4 h-4" />
              </button>
            )}
          </div>
        </div>
        <p className="mt-2 text-xs text-ink-3 text-center">
          Knowledge Assistant is an AI chatbot and can make mistakes. Verify important information.
        </p>
      </div>
    </div>
  );
}
