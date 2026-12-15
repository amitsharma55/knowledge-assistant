import { useCallback, useEffect, useState } from 'react';
import { listPending, approvePending, rejectPending, getPendingText, getPendingOriginal, getUsage } from '../api';
import UsagePanel from './UsagePanel.jsx';

// AdminPanel holds the admin views: the review queue, and token usage when
// metering is on. Usage exists only in AWS deploys; locally the endpoint
// answers { enabled: false } and the tab never appears. A failed check also
// hides it rather than showing a tab that cannot load.
export default function AdminPanel({ team, teams }) {
  const [tab, setTab] = useState('review');
  const [usageOn, setUsageOn] = useState(false);

  useEffect(() => {
    if (!team) return;
    getUsage(team).then((d) => setUsageOn(!!d?.enabled)).catch(() => setUsageOn(false));
  }, [team]);

  const tabClass = (t) =>
    `px-3 py-1 text-sm rounded-md ${tab === t ? 'bg-surface text-ink font-medium shadow-sm' : 'text-ink-2 hover:text-ink'}`;

  return (
    <div className="max-w-4xl mx-auto px-6 py-8">
      <div className="flex items-end justify-between gap-4 mb-6">
        <div>
          <h2 className="text-lg font-semibold text-ink">Admin</h2>
          <p className="text-sm text-ink-3">Review submissions{usageOn ? ' and token usage' : ''} for {teams?.find((t) => t.slug === team)?.displayName ?? team}.</p>
        </div>
      {usageOn && (
        <div role="tablist" className="inline-flex gap-1 p-1 rounded-lg bg-surface-2 border border-rule">
          <button role="tab" aria-selected={tab === 'review'} onClick={() => setTab('review')} className={tabClass('review')}>Review</button>
          <button role="tab" aria-selected={tab === 'usage'} onClick={() => setTab('usage')} className={tabClass('usage')}>Usage</button>
        </div>
      )}
      </div>
      {usageOn && tab === 'usage' ? <UsagePanel key={team} team={team} teams={teams} /> : <ReviewQueue team={team} />}
    </div>
  );
}

// ReviewQueue is the human review queue: documents uploaded with "Save to KB"
// wait here until an admin approves them into the index or rejects them. The
// list is team-scoped by the API, so it reflects the currently selected team.
function ReviewQueue({ team }) {
  const [items, setItems] = useState([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(null);

  const refresh = useCallback(() => {
    if (!team) return;
    listPending(team).then(setItems).catch(() => setItems([]));
  }, [team]);

  useEffect(() => { refresh(); }, [refresh]);

  async function act(fn) {
    setBusy(true);
    setError(null);
    try {
      await fn();
      refresh();
    } catch (e) {
      setError(e.message || 'Action failed.');
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="rounded-xl border border-rule bg-surface shadow-sm">
      <div className="flex items-center justify-between px-4 py-3 border-b border-rule">
        <h3 className="text-sm font-semibold text-ink">
          Review queue
          {items.length > 0 && <span className="ml-2 text-xs font-normal text-ink-3">{items.length} pending</span>}
        </h3>
        <button onClick={refresh} className="text-xs px-2 py-1 rounded-md text-ink-2 hover:text-ink hover:bg-surface-2">Refresh</button>
      </div>
      {error && <p className="text-xs text-danger px-4 pt-3">{error}</p>}
      {items.length === 0 ? (
        <p className="text-sm text-ink-3 px-4 py-10 text-center">No documents awaiting review.</p>
      ) : (
        <ul className="divide-y divide-rule">
          {items.map(it => (
            <ReviewRow
              key={it.id}
              item={it}
              team={team}
              busy={busy}
              onApprove={() => act(() => approvePending(it.id, team))}
              onReject={(reason) => act(() => rejectPending(it.id, team, reason))}
            />
          ))}
        </ul>
      )}
    </section>
  );
}

// ReviewRow is one pending upload. Preview loads the text on first open (it can
// be large, so the list never carries it); Reject asks for an optional reason
// that the uploader sees under "My submissions".
function ReviewRow({ item: it, team, busy, onApprove, onReject }) {
  const [text, setText] = useState(null);
  const [open, setOpen] = useState(false);
  const [rejecting, setRejecting] = useState(false);
  const [reason, setReason] = useState('');
  const [origError, setOrigError] = useState(null);

  // A PDF opens in a new tab; a .docx downloads, since browsers cannot show it.
  async function openOriginal() {
    setOrigError(null);
    try {
      const url = URL.createObjectURL(await getPendingOriginal(it.id, team));
      const a = document.createElement('a');
      a.href = url;
      if (/\.pdf$/i.test(it.filename)) a.target = '_blank';
      else a.download = it.filename;
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 60_000);
    } catch (e) {
      setOrigError(e.message);
    }
  }

  function togglePreview() {
    if (!open && text === null) {
      getPendingText(it.id, team).then(setText).catch(() => setText('Could not load the document.'));
    }
    setOpen(o => !o);
  }

  const btn = 'text-xs px-2.5 py-1 rounded-md border border-rule-2 hover:bg-surface-2 disabled:opacity-50';
  return (
    <li className="px-4 py-3">
      <div className="flex items-center justify-between gap-2">
        <span className="text-sm text-ink min-w-0 truncate">
          {it.filename}
          <span className="text-ink-3"> · {it.uploader}</span>
          {it.findings?.length ? (
            <span className="text-accent"> · {it.findings.length} flag{it.findings.length === 1 ? '' : 's'}</span>
          ) : null}
        </span>
        <span className="flex gap-2 shrink-0">
          <button onClick={togglePreview} aria-expanded={open} className={`${btn} text-ink-2`}>
            Preview text
          </button>
          <button onClick={openOriginal} className={`${btn} text-ink-2`}>
            Open original
          </button>
          <button disabled={busy} onClick={onApprove} className={`${btn} text-good`}>
            Approve
          </button>
          <button disabled={busy} onClick={() => setRejecting(true)} className={`${btn} text-danger`}>
            Reject
          </button>
        </span>
      </div>
      {it.note && <p className="text-xs text-ink-2 mt-1">“{it.note}”</p>}
      {origError && <p role="alert" className="text-xs text-danger mt-1">{origError}</p>}
      {rejecting && (
        <div className="flex items-center gap-2 mt-2">
          <label className="sr-only" htmlFor={`reason-${it.id}`}>Reject reason</label>
          <input
            id={`reason-${it.id}`}
            value={reason}
            maxLength={500}
            onChange={e => setReason(e.target.value)}
            placeholder="Reason (optional, shown to the uploader)"
            className="flex-1 min-w-0 text-xs px-2 py-1 rounded border border-rule-2 bg-paper text-ink"
          />
          <button disabled={busy} onClick={() => onReject(reason)} className={`${btn} text-danger`}>
            Confirm reject
          </button>
          <button onClick={() => { setRejecting(false); setReason(''); }} className={`${btn} text-ink-2`}>
            Cancel
          </button>
        </div>
      )}
      {open && (
        <pre className="mt-2 max-h-64 overflow-auto whitespace-pre-wrap text-xs text-ink-2 bg-surface-2 rounded p-2">
          {text ?? 'Loading…'}
        </pre>
      )}
    </li>
  );
}
