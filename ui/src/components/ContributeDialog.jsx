import { useCallback, useEffect, useRef, useState } from 'react';
import { listMyUploads, uploadFile } from '../api.js';
import { CloseIcon } from '../icons.jsx';

const ACCEPT = '.pdf,.md,.txt,.markdown,.docx,.xlsx';
const statusClass = { pending: 'text-ink-3', approved: 'text-good', rejected: 'text-danger' };

// ContributeDialog is the one place to add a document to the team knowledge
// base and see what happened to past submissions. It replaces the composer's
// "Save to KB" checkbox, which only counted if ticked before picking the file,
// stayed ticked for the next one, and left status at the bottom of the sidebar.
export default function ContributeDialog({ team, teamLabel, onClose }) {
  const [file, setFile] = useState(null);
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);
  const [sent, setSent] = useState(null);
  const [mine, setMine] = useState(null);
  const [dragging, setDragging] = useState(false);
  const dialogRef = useRef();

  const refresh = useCallback(() => {
    if (!team) return;
    listMyUploads(team).then(setMine).catch(() => setMine(undefined));
  }, [team]);

  useEffect(() => { refresh(); }, [refresh]);
  // A native modal dialog traps focus and makes the rest of the page inert;
  // focus goes back to whatever opened it, since unmounting skips close().
  useEffect(() => {
    const opener = document.activeElement;
    dialogRef.current?.showModal();
    return () => opener?.focus?.();
  }, []);

  function pick(f) {
    if (!f) return;
    setFile(f);
    setError(null);
    setSent(null);
  }

  async function submit() {
    setBusy(true);
    setError(null);
    try {
      await uploadFile(file, '', true, team, note.trim());
      setSent(file.name);
      setFile(null);
      setNote('');
      refresh();
    } catch (e) {
      setError(e.message || 'The upload failed.');
    } finally {
      setBusy(false);
    }
  }

  const btn = 'text-sm px-3 py-1.5 rounded-md border border-rule-2 disabled:opacity-50 disabled:cursor-not-allowed';
  return (
    <dialog
      ref={dialogRef}
      aria-labelledby="contribute-title"
      onCancel={e => { e.preventDefault(); onClose(); }}
      onClick={e => { if (e.target === dialogRef.current) onClose(); }}
      className="m-auto w-full max-w-lg max-h-[90vh] rounded-lg bg-surface shadow-xl p-0 backdrop:bg-black/30">
      <div className="p-5">
        <div className="flex items-start justify-between mb-3">
          <h2 id="contribute-title" className="text-base font-semibold text-ink">
            Add to {teamLabel} knowledge base
          </h2>
          <button onClick={onClose} aria-label="Close" className="p-1 rounded text-ink-3 hover:bg-surface-2">
            <CloseIcon className="w-4 h-4" />
          </button>
        </div>

        <label
          onDragOver={e => { e.preventDefault(); setDragging(true); }}
          onDragLeave={() => setDragging(false)}
          onDrop={e => { e.preventDefault(); setDragging(false); pick(e.dataTransfer.files?.[0]); }}
          /* The input is visually hidden, so its keyboard focus is shown on the zone. */
          className={`block rounded-md border-2 border-dashed p-5 text-center cursor-pointer focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-accent ${dragging ? 'border-accent bg-surface-2' : 'border-rule-2'}`}>
          <input
            type="file"
            accept={ACCEPT}
            aria-label="Choose a file"
            className="sr-only"
            onChange={e => { pick(e.target.files?.[0]); e.target.value = ''; }}
          />
          {file ? (
            <span className="text-sm text-ink">{file.name}</span>
          ) : (
            <span className="text-sm text-ink-2">
              Drop a file here or <span className="underline">browse</span>
              <span className="block text-xs text-ink-3 mt-1">PDF, Word, Excel, Markdown or text · up to 25 MB</span>
            </span>
          )}
        </label>

        <label htmlFor="contribute-note" className="block text-xs font-medium text-ink-2 mt-4 mb-1">
          What should this answer? (optional)
        </label>
        <textarea
          id="contribute-note"
          value={note}
          maxLength={500}
          rows={2}
          onChange={e => setNote(e.target.value)}
          placeholder="e.g. How to replay a stuck Zebra invoice and the daily cut-off"
          className="w-full text-sm px-2 py-1.5 rounded-md border border-rule-2 bg-surface text-ink resize-none"
        />

        <p className="text-xs text-accent mt-3">
          Don't include SSNs, card numbers, bank details or other personal information.
        </p>
        <p className="text-xs text-ink-3">An admin reviews it before your team can ask about it.</p>

        {error && <p role="alert" className="text-sm text-danger mt-3">{error}</p>}
        {sent && <p role="status" className="text-sm text-good mt-3">{sent} sent for review.</p>}

        <div className="flex justify-end gap-2 mt-4">
          <button onClick={onClose} className={`${btn} text-ink-2 hover:bg-surface-2`}>Cancel</button>
          <button onClick={submit} disabled={!file || busy} className={`${btn} bg-ink text-paper border-ink`}>
            {busy ? 'Submitting…' : 'Submit'}
          </button>
        </div>

        <h3 className="text-xs font-medium text-ink-3 mt-6 mb-1 border-t border-rule pt-3">Your submissions</h3>
        {mine === null ? (
          <p className="text-xs text-ink-3">Loading…</p>
        ) : mine === undefined ? (
          <p className="text-xs text-danger">Could not load your submissions.</p>
        ) : mine.length === 0 ? (
          <p className="text-xs text-ink-3">Nothing submitted yet.</p>
        ) : (
          <ul className="divide-y divide-rule">
            {mine.map(it => (
              <li key={it.id} className="py-1.5 text-xs flex justify-between gap-3">
                <span className="truncate text-ink-2">{it.filename}</span>
                <span className={`shrink-0 text-right ${statusClass[it.status] || 'text-ink-3'}`}>
                  {it.status === 'rejected' && it.reason ? `rejected: ${it.reason}` : it.status}
                </span>
              </li>
            ))}
          </ul>
        )}
      </div>
    </dialog>
  );
}
