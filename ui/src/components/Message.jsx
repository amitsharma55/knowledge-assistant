import { useState } from 'react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { groupCitations, citationTargets } from '../citations';
import { rehypeCitations } from '../markdown.jsx';
import { parseTicket } from '../ticket.js';
import { getSource } from '../api';
import { TicketIcon, CheckCircleIcon, CopyIcon, CheckIcon } from '../icons.jsx';

// TicketCard renders the create flow's deterministic messages (a draft to
// confirm, or a filed incident) as a compact card rather than serif prose: a
// ticket is a record, not a passage, and the book layout made it read like one.
function TicketCard({ ticket }) {
  if (ticket.kind === 'filed') {
    return (
      <div className="rounded-lg border border-rule bg-surface-2 px-4 py-3 not-prose">
        <div className="flex items-center gap-2 text-good text-sm font-medium">
          <CheckCircleIcon className="w-4 h-4" />
          Incident filed
        </div>
        <div className="mt-1.5 font-mono text-[15px]">
          {ticket.url ? (
            <a href={ticket.url} target="_blank" rel="noreferrer"
               className="text-accent underline underline-offset-2 decoration-accent-edge">
              {ticket.number}
            </a>
          ) : (
            <span>{ticket.number}</span>
          )}
        </div>
      </div>
    );
  }
  return (
    <div className="rounded-lg border border-accent-edge bg-accent-tint/40 px-4 py-3 not-prose">
      <div className="flex items-center gap-2 text-accent text-xs font-semibold uppercase tracking-wide">
        <TicketIcon className="w-4 h-4" />
        Draft incident{ticket.team ? ` · ${ticket.team}` : ''}
      </div>
      <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-sm">
        <dt className="text-ink-3">Issue</dt>
        <dd className="text-ink">{ticket.issue}</dd>
        <dt className="text-ink-3">Priority</dt>
        <dd className="text-ink">{ticket.priority}</dd>
      </dl>
      <p className="mt-2.5 pt-2.5 border-t border-accent-edge/50 text-xs text-ink-2">
        Reply <span className="font-semibold text-ink">confirm</span> to file it, or{' '}
        <span className="font-semibold text-ink">cancel</span>.
      </p>
    </div>
  );
}

// The user's turn is set as the question that heads a section, and the
// assistant's as the document under it. Neither is a bubble: long answers full
// of field lists and code spans read better as prose than inside a card, and
// the old right-aligned blue bubble made the question the loudest thing on a
// screen whose subject is the answer.
// Copies the answer as written, [n] markers included, so a pasted answer still
// points at its sources.
function CopyButton({ text }) {
  const [copied, setCopied] = useState(false);
  function copy() {
    navigator.clipboard?.writeText(text)
      .then(() => { setCopied(true); setTimeout(() => setCopied(false), 1500); })
      .catch(() => {});
  }
  return (
    <button
      type="button"
      onClick={copy}
      aria-label="Copy answer"
      title={copied ? 'Copied' : 'Copy'}
      /* Quiet until the reader is on this answer; focus brings it up too, so
         keyboard users are not left with a faint target. */
      className="mt-2 w-8 h-8 inline-flex items-center justify-center rounded-lg text-ink-3 opacity-40
                 group-hover:opacity-100 focus-visible:opacity-100 hover:bg-surface-2 hover:text-ink">
      {copied ? <CheckIcon className="w-4 h-4 text-good" /> : <CopyIcon className="w-4 h-4" />}
      <span aria-live="polite" className="sr-only">{copied ? 'Copied' : 'Copy'}</span>
    </button>
  );
}

// SourceLink opens the document a citation came from. s3:// sources are the
// indexed file itself and upload:// an approved upload's original, both
// fetched through chat-api (it needs the team header);
// http(s) is a system of record opened directly; anything else (file:// from
// the in-memory fixtures mode) is not openable, so it is a title, not a dead link.
function SourceLink({ url, team, className, children }) {
  if (/^https?:\/\//.test(url || '')) {
    return <a href={url} target="_blank" rel="noreferrer" className={className}>{children}</a>;
  }
  if (!/^(s3|upload):\/\//.test(url || '')) return <span className={className}>{children}</span>;
  async function open() {
    // A browser cannot show .docx, and a blob URL in a new tab downloads it
    // under a random name with no extension; save it under its own name.
    if (/\.docx$/i.test(url)) {
      const a = document.createElement('a');
      a.href = URL.createObjectURL(await getSource(url, team));
      a.download = url.split('/').pop();
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 60_000);
      return;
    }
    // Opened before the fetch: a window opened after an await is a popup the
    // browser blocks.
    const win = window.open('', '_blank');
    try {
      const blob = URL.createObjectURL(await getSource(url, team));
      if (win) win.location.href = blob;
      setTimeout(() => URL.revokeObjectURL(blob), 60_000);
    } catch (e) {
      if (win) win.document.body.textContent = e.message;
    }
  }
  return <button type="button" onClick={open} className={'text-left ' + className}>{children}</button>;
}

export default function Message({ role, content, citations, team, streaming, retrieving, activeChunkId, onSelectChunk }) {
  if (role === 'user') {
    return (
      <div className="px-4 sm:px-10 pt-8">
        <div className="max-w-[46rem] mx-auto">
          <p className="text-xs text-ink-3 mb-1.5">You asked</p>
          <h2 className="font-serif text-2xl leading-tight font-semibold text-balance tracking-tight">
            {content}
          </h2>
        </div>
      </div>
    );
  }

  const sources = groupCitations(citations);
  const targets = citationTargets(citations);
  const ticket = parseTicket(content);

  if (ticket) {
    return (
      <div className="px-4 sm:px-10 pt-4 pb-2">
        <div className="max-w-[46rem] mx-auto">
          <TicketCard ticket={ticket} />
        </div>
      </div>
    );
  }

  return (
    <div className="px-4 sm:px-10 pt-4 pb-2">
      <div className="group max-w-[46rem] mx-auto">
        {retrieving && !content ? (
          <p className="text-sm text-ink-3 flex items-center gap-2 py-2">
            <span className="w-3 h-3 rounded-full border-2 border-rule-2 border-t-ink-3 animate-spin" />
            Searching your team&rsquo;s documentation…
          </p>
        ) : content || streaming ? (
          <div className="answer-prose prose max-w-none" data-cursor={streaming || undefined}>
            <ReactMarkdown
              remarkPlugins={[remarkGfm]}
              rehypePlugins={[rehypeCitations]}
              components={{
                citeref: ({ node, ...props }) => {
                  const n = Number(props['data-n']);
                  const chunkId = targets.get(n);
                  const on = chunkId && chunkId === activeChunkId;
                  return (
                    <button
                      type="button"
                      onClick={() => chunkId && onSelectChunk(chunkId)}
                      disabled={!chunkId}
                      aria-label={`Show source ${n}`}
                      aria-pressed={on ? 'true' : 'false'}
                      className={
                        'font-mono text-[0.72em] font-medium align-super px-px underline ' +
                        'underline-offset-2 decoration-1 text-accent ' +
                        (chunkId ? 'cursor-pointer hover:bg-accent-tint ' : 'cursor-default ') +
                        (on ? 'bg-accent-tint ring-2 ring-accent-tint' : '')
                      }>
                      {n}
                    </button>
                  );
                },
              }}>
              {content}
            </ReactMarkdown>
          </div>
        ) : null}

        {content && !streaming && <CopyButton text={content} />}

        {sources.length ? (
          <div className="mt-5">
            <h3 className="text-xs font-semibold text-ink-2 mb-2.5">Sources</h3>
            {/* Each section keeps its amber [n], the same mark as in the
                answer, so a marker visibly matches its passage. */}
            <ul className="grid gap-2 grid-cols-[repeat(auto-fill,minmax(14rem,1fr))]">
              {sources.map((doc, i) => (
                <li key={i}
                    className="relative flex flex-col gap-0.5 px-3 py-2.5 rounded-[10px] border border-rule bg-surface
                               hover:border-ink-3 hover:shadow-float">
                  {/* The whole card is the click target; the link stays the
                      title alone so its accessible name is the document. */}
                  <SourceLink url={doc.url} team={team}
                     className="text-[13px] font-medium text-ink leading-snug after:absolute after:inset-0 after:rounded-[10px]">
                    {doc.title}
                  </SourceLink>
                  <span className="text-xs text-ink-3">
                    {doc.sections.map((s, j) => (
                      <span key={j}>
                        {j > 0 && ' · '}
                        <span className="font-mono text-accent">{s.numbers.map((n) => `[${n}]`).join('')}</span>
                        {s.label ? ` ${s.label}` : ''}
                      </span>
                    ))}
                  </span>
                </li>
              ))}
            </ul>
          </div>
        ) : null}
      </div>
    </div>
  );
}
