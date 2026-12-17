import { useEffect, useRef } from 'react';
import Message from './Message.jsx';
import { promptsFor } from '../prompts.js';
import { ArrowUpIcon } from '../icons.jsx';

// `composer` is the message box, passed in so the empty thread can centre it
// under the headline like a search page; once a question is asked, App puts it
// back at the bottom.
export default function Thread({ messages, streaming, retrieving, team, onSuggest, activeChunkId, onSelectChunk, summary, composer }) {
  const endRef = useRef();
  useEffect(() => { endRef.current?.scrollIntoView({ behavior: 'smooth' }); }, [messages]);

  if (messages.length === 0) {
    return (
      <div className="relative flex-1 overflow-y-auto flex items-center justify-center bg-surface px-6 py-12">
        <div className="w-full max-w-[46rem] flex flex-col items-center gap-7">
          <div className="text-center">
            <h2 className="font-serif text-[34px] leading-tight font-semibold tracking-tight mb-2.5 text-balance">
              Ask about your integrations
            </h2>
            <p className="text-[15px] leading-relaxed text-ink-2 max-w-lg mx-auto">
              Answers come from your team&rsquo;s documentation, and every claim links back to the
              passage behind it. To share a document, use Add to knowledge base.
            </p>
          </div>
          {composer && <div className="w-full">{composer}</div>}
          <ul className="w-full grid gap-3 sm:grid-cols-3">
            {promptsFor(team).map(s => (
              <li key={s}>
                <button
                  onClick={() => onSuggest(s)}
                  className="w-full h-full text-left flex flex-col gap-2.5 text-sm leading-snug px-4 py-3.5 rounded-xl
                             border border-rule bg-surface text-ink-2 hover:border-ink-3 hover:text-ink hover:shadow-float">
                  <ArrowUpIcon className="w-4 h-4 text-ink-3 rotate-45" />
                  {s}
                </button>
              </li>
            ))}
          </ul>
        </div>
      </div>
    );
  }

  return (
    // relative keeps absolutely positioned children (the Copy button's
    // screen-reader label) inside this scroller. Without it they anchored to
    // the page, which grew by the thread's length and scrolled as a whole.
    <div className="relative flex-1 overflow-y-auto bg-surface" aria-busy={streaming || undefined}>
      {messages.map((m, i) => {
        const isLast = i === messages.length - 1;
        const showSummary = m.role === 'user' && i === messages.length - 2 && summary;
        return (
          <div key={m.id || i}>
            {/* A rule between turns, so a long thread reads as sections. */}
            {m.role === 'user' && i > 0 && (
              <div className="px-4 sm:px-10 pt-6">
                <div className="max-w-[46rem] mx-auto border-t border-rule" />
              </div>
            )}
            <Message
              role={m.role}
              content={m.content}
              citations={m.citations}
              team={team}
              streaming={streaming && isLast && m.role === 'assistant'}
              retrieving={retrieving && isLast && m.role === 'assistant'}
              activeChunkId={activeChunkId}
              onSelectChunk={onSelectChunk}
            />
            {showSummary && (
              <div className="px-4 sm:px-10">
                <p className="max-w-[46rem] mx-auto font-mono text-[11px] text-ink-3
                              pb-4 border-b border-rule">
                  {summary}
                </p>
              </div>
            )}
          </div>
        );
      })}
      <div ref={endRef} />
    </div>
  );
}
