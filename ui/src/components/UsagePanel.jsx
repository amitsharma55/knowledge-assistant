import { useEffect, useState } from 'react';
import { getUsage } from '../api';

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

const barColor = { ok: 'bg-emerald-600', warn: 'bg-amber-500', over: 'bg-red-600' };

function LimitBar({ testId, label, used, limit, fraction, fmt }) {
  const level = limitLevel(used, limit, fraction);
  const pct = Math.min(100, (used / limit) * 100);
  return (
    <div data-testid={testId} data-level={level} className="min-w-0">
      <div className="flex justify-between text-xs text-ink-2 mb-0.5">
        <span>{label}</span>
        <span className={level === 'over' ? 'text-red-700 font-medium' : ''}>
          {fmt(used)} / {fmt(limit)}
        </span>
      </div>
      <div className="h-1.5 rounded bg-surface-2 border border-rule overflow-hidden">
        <div className={`h-full ${barColor[level]}`} style={{ width: `${pct}%` }} />
      </div>
    </div>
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

  useEffect(() => {
    if (!team) return;
    setError(null);
    getUsage(team, { from, to, groupBy, team: scope })
      .then(setData)
      .catch((e) => setError(e.message || 'Could not load usage.'));
  }, [team, from, to, groupBy, scope]);

  if (error) return <p className="p-3 text-xs text-red-700">{error}</p>;
  if (!data?.enabled) return <p className="p-3 text-sm text-ink-3">Loading usage…</p>;

  const { totals, limits, series, queries } = data;
  const teams = [...new Set([...Object.keys(limits), ...series.map((s) => s.team)])].sort();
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
        <section>
          <h3 className="text-xs font-semibold text-ink-2 mb-1.5">Limits · today and this month</h3>
          <ul className="space-y-2">
            {teams.map((t) => {
              const l = limits[t];
              return (
                <li key={t} data-testid={`limit-${t}`} className="grid grid-cols-[5rem_1fr_1fr] gap-3 items-center">
                  <span className="text-sm text-ink">{t}</span>
                  {l ? (
                    <>
                      <LimitBar testId={`limit-${t}-daily`} label="Today" used={l.todayTokens}
                        limit={l.dailyTokens} fraction={l.alarmFraction} fmt={(n) => `${fmtNum(n)} tok`} />
                      <LimitBar testId={`limit-${t}-monthly`} label="Month" used={l.monthCostUSD}
                        limit={l.monthlyCostUSD} fraction={l.alarmFraction} fmt={fmtUSD} />
                    </>
                  ) : (
                    <span className="col-span-2 text-xs text-ink-3">No limit set</span>
                  )}
                </li>
              );
            })}
          </ul>
        </section>
      )}

      <section>
        <h3 className="text-xs font-semibold text-ink-2 mb-1.5">By {groupBy} · team · model</h3>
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
                    <td className="pr-2">{s.team}</td>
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
      </section>

      <section>
        <h3 className="text-xs font-semibold text-ink-2 mb-1.5">Recent queries</h3>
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
                  {q.nearLimit && <span className="shrink-0 text-xs text-amber-700">near limit</span>}
                  <span className="shrink-0 text-xs text-ink-3 tabular-nums">
                    {q.team} · {fmtNum(q.inputTokens + q.outputTokens)} tok · {fmtMs(q.durationMs)} · {fmtUSD(q.costUSD)}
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
      </section>
    </div>
  );
}
