import { useEffect, useState } from 'react';
import { getUsage, setUsageLimit } from '../api';

// limitLevel says how close usage is to a limit: 'warn' from the alarm
// fraction (the same point the CloudWatch alarm fires), 'over' at 100%.
export function limitLevel(used, limit, alarmFraction) {
  if (used >= limit) return 'over';
  if (used >= limit * alarmFraction) return 'warn';
  return 'ok';
}

// fmtUSD keeps sub-cent costs visible: a query's cost is often well under a
// cent, and "$0.00" would read as free.
export function fmtUSD(v) {
  if (v > 0 && v < 0.01) return '<$0.01';
  return `$${v.toFixed(2)}`;
}

// fmtMs shows latency: ms under a second, else seconds. Records written before
// timing was added have no durationMs and show a dash.
export function fmtMs(ms) {
  if (ms == null) return '–';
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`;
}

const fmtNum = (n) => n.toLocaleString('en-US');

const barColor = { ok: 'bg-good', warn: 'bg-accent-edge', over: 'bg-danger' };
const levelText = { ok: '', warn: 'text-accent font-medium', over: 'text-danger font-medium' };

function LimitBar({ testId, label, used, limit, fraction, fmt }) {
  const level = limitLevel(used, limit, fraction);
  const pct = Math.min(100, (used / limit) * 100);
  return (
    <div data-testid={testId} data-level={level} className="min-w-0">
      <div className="flex justify-between text-xs text-ink-2 mb-0.5">
        <span>{label}</span>
        <span className={levelText[level]}>
          {fmt(used)} / {fmt(limit)}
        </span>
      </div>
      <div className="h-1.5 rounded-full bg-surface-2 overflow-hidden">
        <div className={`h-full rounded-full ${barColor[level]}`} style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

// linkedCost and linkedTokens keep a limit's two halves consistent: monthly
// cost is the daily token limit used every day of the month at the actual
// rate (USD per 1M tokens), one rate for every team. Admins set one; the
// other follows.
export function linkedCost(dailyTokens, days, rate) {
  return Math.max(0.01, Math.round(dailyTokens * days * rate / 1e6 * 100) / 100);
}

export function linkedTokens(monthlyCostUSD, days, rate) {
  return Math.max(1, Math.round(monthlyCostUSD * 1e6 / (days * rate)));
}

// daysThisMonth is the UTC month, the one the monthly bar counts.
const daysThisMonth = (d = new Date()) => new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 0)).getUTCDate();

// LimitForm edits one team's limits in place of its bars. With a rate,
// editing either field recalculates the other.
function LimitForm({ t, limit, rate, onSave, onCancel }) {
  const days = daysThisMonth();
  const [daily, setDaily] = useState(limit?.dailyTokens ?? '');
  const [monthly, setMonthly] = useState(limit?.monthlyCostUSD ?? '');
  const onDaily = (v) => {
    setDaily(v);
    if (rate && Number(v) > 0) setMonthly(linkedCost(Number(v), days, rate));
  };
  const onMonthly = (v) => {
    setMonthly(v);
    if (rate && Number(v) > 0) setDaily(linkedTokens(Number(v), days, rate));
  };
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState(null);
  const input = 'h-7 w-full border border-rule-2 rounded-md px-2 bg-surface text-ink text-xs tabular-nums';

  async function submit(e) {
    e.preventDefault();
    setBusy(true);
    setErr(null);
    try {
      await onSave({ dailyTokens: Number(daily), monthlyCostUSD: Number(monthly) });
    } catch (ex) {
      setErr(ex.message || 'Could not save the limit.');
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} className="col-span-3 grid grid-cols-[1fr_1fr_auto] gap-3 items-end">
      <label className="flex flex-col gap-0.5 text-xs text-ink-2">Daily tokens
        <input type="number" min="1" step="1" required value={daily} onChange={(e) => onDaily(e.target.value)}
          aria-label={`${t} daily tokens`} className={input} />
      </label>
      <label className="flex flex-col gap-0.5 text-xs text-ink-2">Monthly cost (USD)
        <input type="number" min="0.01" step="0.01" required value={monthly} onChange={(e) => onMonthly(e.target.value)}
          aria-label={`${t} monthly cost`} className={input} />
      </label>
      <div className="flex gap-1">
        <button type="submit" disabled={busy} className="h-7 px-2 rounded-md bg-ink text-surface text-xs disabled:opacity-50">Save</button>
        <button type="button" onClick={onCancel} className="h-7 px-2 rounded-md text-xs text-ink-2 hover:text-ink">Cancel</button>
      </div>
      <p data-testid={`limit-${t}-basis`} className="col-span-3 text-xs text-ink-3">
        {rate
          ? `Linked: daily tokens × ${days} days × $${rate.toFixed(2)} per 1M tokens (actual rate across all teams, last 30 days). Change either one.`
          : 'No priced usage in the last 30 days, so there is no rate to link them: set both.'}
      </p>
      {err && <p role="alert" className="col-span-3 text-xs text-danger">{err}</p>}
    </form>
  );
}

// PriceBasis shows the rates every cost on this tab was computed with
// (KA_MODEL_PRICES), so an admin can see where a dollar figure comes from.
function PriceBasis({ prices = {}, asOf }) {
  const models = Object.keys(prices).sort();
  return (
    <details data-testid="price-basis" className="rounded-xl border border-rule bg-surface shadow-sm px-4 py-3 text-xs text-ink-2">
      <summary className="cursor-pointer text-sm font-semibold text-ink">How cost is calculated
        <span className="block text-xs font-normal text-ink-3 mt-0.5">The prices behind every dollar figure on this page.</span>
      </summary>
      <p className="mt-2">
        Cost = input tokens × input price + output tokens × output price, per 1M tokens, using AWS Bedrock list
        prices{asOf ? ` as of ${asOf}` : ''}. It is an estimate, not your AWS bill. Each query is priced when it
        is answered, so a price change does not reprice older queries. Models not listed here are counted as $0.
      </p>
      {models.length === 0 ? (
        <p className="mt-2 text-ink-3">No model prices are configured, so every cost shows $0.</p>
      ) : (
        <table className="mt-2 w-full tabular-nums">
          <thead className="text-ink-3 text-left">
            <tr><th className="font-normal">Model</th><th className="font-normal text-right">Input / 1M</th>
              <th className="font-normal text-right">Output / 1M</th></tr>
          </thead>
          <tbody>
            {models.map((m) => (
              <tr key={m} className="text-ink">
                <td className="py-0.5 pr-2 truncate max-w-[16rem]">{m}</td>
                <td className="text-right">${prices[m].in.toFixed(2)}</td>
                <td className="text-right">${prices[m].out.toFixed(2)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </details>
  );
}

// Section is one titled, collapsible card of the Usage tab: a plain-language
// title, one line saying what the numbers are, then the content. Native
// <details> so the long tables can be folded away without scrolling past them.
// An optional note sits at the bottom for caveats that should not compete
// with the title.
function Section({ id, title, description, note, defaultOpen = false, children }) {
  return (
    <details open={defaultOpen} aria-labelledby={id} className="rounded-xl border border-rule bg-surface shadow-sm px-4 py-3">
      <summary className="cursor-pointer">
        <h3 id={id} className="inline text-sm font-semibold text-ink">{title}</h3>
        {description && <span className="block text-xs text-ink-3 mt-0.5">{description}</span>}
      </summary>
      <div className="mt-3">{children}</div>
      {note && <p className="mt-3 pt-2 border-t border-rule text-xs text-ink-3">{note}</p>}
    </details>
  );
}

function Card({ label, testId, value }) {
  return (
    <div className="flex-1 rounded-xl border border-rule bg-surface shadow-sm px-4 py-3">
      <div className="text-xs text-ink-3">{label}</div>
      <div data-testid={testId} className="text-lg font-semibold text-ink tabular-nums">{value}</div>
    </div>
  );
}

// UsagePanel is the Admin panel's token-usage view: totals for a date range,
// each team's usage against its limits, a day/month breakdown by team and
// model, and the newest queries with their per-step calls. Days are Central
// time; the limit bars stay on UTC days, the ones the CloudWatch alarm counts.
export default function UsagePanel({ team, teams: myTeams = [] }) {
  const [from, setFrom] = useState('');
  const [to, setTo] = useState('');
  const [groupBy, setGroupBy] = useState('day');
  const [scope, setScope] = useState(team);
  const [data, setData] = useState(null);
  const [error, setError] = useState(null);
  const [open, setOpen] = useState(null);
  const [editing, setEditing] = useState(null);
  const [reload, setReload] = useState(0);

  useEffect(() => {
    if (!team) return;
    setError(null);
    getUsage(team, { from, to, groupBy, team: scope })
      .then(setData)
      .catch((e) => setError(e.message || 'Could not load usage.'));
  }, [team, from, to, groupBy, scope, reload]);

  if (error) return <p className="p-3 text-xs text-danger">{error}</p>;
  if (!data?.enabled) return <p className="p-3 text-sm text-ink-3">Loading usage…</p>;

  const { totals, limits, series, queries } = data;
  // Teams in scope are listed even with no usage yet, so a limit can be set first.
  const inScope = scope === 'all' ? (myTeams.length ? myTeams.map((t) => t.slug) : [team]) : [scope];
  const teams = [...new Set([...inScope, ...Object.keys(limits), ...series.map((s) => s.team)])].sort();
  // Teams are stored by slug (hr) but the top bar names them (Workday): show the name.
  const name = (slug) => myTeams.find((t) => t.slug === slug)?.displayName ?? slug;
  const maxTokens = Math.max(1, ...series.map((s) => s.inputTokens + s.outputTokens));
  // One fixed height: a native <select> is taller than a date input, which is
  // what pushed Teams out of line with From/To and Day/Month.
  const ctl = 'h-8 border border-rule-2 rounded-md px-2 bg-surface text-ink text-xs';

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end gap-3 text-xs text-ink-2">
        <label className="flex flex-col gap-1">From
          <input type="date" value={from || data.from} onChange={(e) => setFrom(e.target.value)} className={ctl} />
        </label>
        <label className="flex flex-col gap-1">To
          <input type="date" value={to || data.to} onChange={(e) => setTo(e.target.value)} className={ctl} />
        </label>
        <div className="flex flex-col gap-1">
          <span aria-hidden="true">Group by</span>
          <div className="flex h-8 rounded-md border border-rule-2 overflow-hidden" role="group" aria-label="Group by">
            {[['day', 'Day'], ['month', 'Month']].map(([v, label]) => (
              <button key={v} onClick={() => setGroupBy(v)} aria-pressed={groupBy === v}
                className={`px-3 ${groupBy === v ? 'bg-surface-2 text-ink font-medium' : 'bg-surface hover:text-ink'}`}>
                {label}
              </button>
            ))}
          </div>
        </div>
        <label className="flex flex-col gap-1">Teams
          <select value={scope} onChange={(e) => setScope(e.target.value)} className={ctl}>
            {(myTeams.length ? myTeams : [{ slug: team }]).map((t) => (
              <option key={t.slug} value={t.slug}>{t.displayName ?? t.slug}</option>
            ))}
            <option value="all">All teams</option>
          </select>
        </label>
      </div>

      <div className="flex gap-2">
        <Card label="Queries" testId="total-queries" value={fmtNum(totals.queries)} />
        <Card label="Tokens" testId="total-tokens" value={fmtNum(totals.inputTokens + totals.outputTokens)} />
        <Card label="Cost" testId="total-cost" value={fmtUSD(totals.costUSD)} />
      </div>

      {teams.length > 0 && (
        <Section id="usage-limits" title="Team limits" defaultOpen
          description="Tokens used today and cost so far this month, against each team's limit. Bars turn amber when close and red when over."
          note="Email alerts still use the limits set in Terraform; changes here update this view only.">
          <ul className="space-y-2">
            {teams.map((t) => {
              const l = limits[t];
              return (
                <li key={t} data-testid={`limit-${t}`} className="grid grid-cols-[5rem_1fr_1fr_auto] gap-3 items-center">
                  <span className="text-sm text-ink">{name(t)}</span>
                  {editing === t ? (
                    <LimitForm t={t} limit={l} rate={data.rate} onCancel={() => setEditing(null)}
                      onSave={async (v) => { await setUsageLimit(team, t, v); setEditing(null); setReload((n) => n + 1); }} />
                  ) : l ? (
                    <>
                      <LimitBar testId={`limit-${t}-daily`} label="Today" used={l.todayTokens}
                        limit={l.dailyTokens} fraction={l.alarmFraction} fmt={(n) => `${fmtNum(n)} tok`} />
                      <LimitBar testId={`limit-${t}-monthly`} label="Month" used={l.monthCostUSD}
                        limit={l.monthlyCostUSD} fraction={l.alarmFraction} fmt={fmtUSD} />
                    </>
                  ) : (
                    <span className="col-span-2 text-xs text-ink-3">No limit set</span>
                  )}
                  {editing !== t && (
                    <button onClick={() => setEditing(t)} aria-label={`${l ? 'Edit' : 'Set'} ${t} limit`}
                      className="h-7 px-2.5 rounded-md border border-rule-2 bg-surface text-xs text-ink-2 hover:text-ink hover:bg-surface-2">{l ? 'Edit' : 'Set'}</button>
                  )}
                </li>
              );
            })}
          </ul>
        </Section>
      )}

      <Section id="usage-breakdown" title="Usage breakdown"
        description={`Tokens, model time and cost for each ${groupBy}, split by team and model.`}>
        {series.length === 0 ? (
          <p className="text-sm text-ink-3">No usage in this range.</p>
        ) : (
          <table className="w-full text-xs tabular-nums">
            <thead className="text-ink-3 text-left">
              <tr><th className="font-normal py-1">Period</th><th className="font-normal">Team</th>
                <th className="font-normal">Model</th><th className="font-normal">Tokens</th>
                <th className="font-normal text-right">Time</th>
                <th className="font-normal text-right">Cost</th></tr>
            </thead>
            <tbody className="divide-y divide-rule">
              {series.map((s) => {
                const tok = s.inputTokens + s.outputTokens;
                return (
                  <tr key={`${s.period}|${s.team}|${s.model}`} className="text-ink">
                    <td className="py-1 pr-2">{s.period}</td>
                    <td className="pr-2">{name(s.team)}</td>
                    <td className="pr-2 truncate max-w-[12rem]">{s.model}</td>
                    <td className="pr-2 w-1/3">
                      <div className="flex items-center gap-2">
                        <div className="h-1.5 bg-info rounded" style={{ width: `${(tok / maxTokens) * 100}%` }} />
                        <span>{fmtNum(tok)}</span>
                      </div>
                    </td>
                    <td className="text-right pr-2">{fmtMs(s.durationMs)}</td>
                    <td className="text-right">{fmtUSD(s.costUSD)}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </Section>

      <PriceBasis prices={data.prices} asOf={data.pricesAsOf} />

      <Section id="usage-queries" title="Recent queries"
        description="The newest 100 questions in this range. Select one to see the cost of each step.">
        {queries.length === 0 ? (
          <p className="text-sm text-ink-3">No queries in this range.</p>
        ) : (
          <ul className="divide-y divide-rule">
            {queries.map((q) => (
              <li key={q.queryId}>
                <button onClick={() => setOpen(open === q.queryId ? null : q.queryId)}
                  aria-expanded={open === q.queryId}
                  className="w-full flex items-center gap-2 py-1.5 text-left text-sm hover:bg-surface-2">
                  <span className="min-w-0 flex-1 truncate text-ink">{q.question}</span>
                  {q.nearLimit && <span className="shrink-0 text-xs text-accent">near limit</span>}
                  <span className="shrink-0 text-xs text-ink-3 tabular-nums">
                    {name(q.team)} · {fmtNum(q.inputTokens + q.outputTokens)} tok · {fmtMs(q.durationMs)} · {fmtUSD(q.costUSD)}
                  </span>
                </button>
                {open === q.queryId && (
                  <table className="w-full text-xs tabular-nums mb-2 text-ink-2">
                    <thead className="text-ink-3 text-left">
                      <tr><th className="font-normal">Step</th><th className="font-normal">Model</th>
                        <th className="font-normal text-right">In</th><th className="font-normal text-right">Out</th>
                        <th className="font-normal text-right">Time</th>
                        <th className="font-normal text-right">Cost</th></tr>
                    </thead>
                    <tbody>
                      {q.calls.map((c, i) => (
                        <tr key={i}>
                          <td>{c.caller}</td>
                          <td className="truncate max-w-[12rem]">{c.model}</td>
                          <td className="text-right">{fmtNum(c.inputTokens)}</td>
                          <td className="text-right">{fmtNum(c.outputTokens)}</td>
                          <td className="text-right">{fmtMs(c.durationMs)}</td>
                          <td className="text-right">{fmtUSD(c.costUSD)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
              </li>
            ))}
          </ul>
        )}
      </Section>
    </div>
  );
}
