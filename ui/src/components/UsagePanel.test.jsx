import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, waitFor, fireEvent, cleanup, within } from '@testing-library/react';
import UsagePanel, { limitLevel, fmtUSD, fmtMs, linkedCost, linkedTokens } from './UsagePanel.jsx';
import AdminPanel from './AdminPanel.jsx';
import * as api from '../api.js';

const usage = {
  enabled: true,
  from: '2026-12-01',
  to: '2026-12-04',
  groupBy: 'day',
  totals: { queries: 2, inputTokens: 4300, outputTokens: 450, costUSD: 0.0412 },
  limits: {
    star: { dailyTokens: 1000, todayTokens: 850, monthlyCostUSD: 10, monthCostUSD: 11, alarmFraction: 0.8 },
  },
  prices: { 'us.anthropic.claude-sonnet-4-6': { in: 3.3, out: 16.5 } },
  pricesAsOf: '2026-12-04',
  rate: 5,
  series: [
    { period: '2026-12-04', team: 'star', model: 'claude', inputTokens: 4000, outputTokens: 400, costUSD: 0.04 },
    { period: '2026-12-04', team: 'coupa', model: 'gpt', inputTokens: 300, outputTokens: 50, costUSD: 0.0012 },
  ],
  queries: [
    {
      queryId: 'q1', team: 'star', question: 'what is the LA deadline?', ts: '2026-12-04T15:04:05Z',
      inputTokens: 4000, outputTokens: 400, costUSD: 0.04, nearLimit: true, durationMs: 4200,
      calls: [
        { caller: 'rerank', model: 'gpt', inputTokens: 900, outputTokens: 40, costUSD: 0.001, durationMs: 850 },
        { caller: 'answer', model: 'claude', inputTokens: 3100, outputTokens: 360, costUSD: 0.039 },
      ],
    },
  ],
};

beforeEach(() => {
  vi.spyOn(api, 'getUsage').mockResolvedValue(usage);
  vi.spyOn(api, 'listPending').mockResolvedValue([]);
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

describe('limitLevel', () => {
  it('is ok below the alarm fraction, warn from it, over at 100%', () => {
    expect(limitLevel(500, 1000, 0.8)).toBe('ok');
    expect(limitLevel(850, 1000, 0.8)).toBe('warn');
    expect(limitLevel(1100, 1000, 0.8)).toBe('over');
    expect(limitLevel(1000, 1000, 0.8)).toBe('over');
  });
});

describe('fmtUSD', () => {
  it('keeps small amounts visible instead of rounding them to $0.00', () => {
    expect(fmtUSD(12.345)).toBe('$12.35');
    expect(fmtUSD(0.0012)).toBe('<$0.01');
    expect(fmtUSD(0)).toBe('$0.00');
  });
});

describe('linkedCost / linkedTokens', () => {
  it('convert a daily token limit to a monthly cost at a rate, and back', () => {
    expect(linkedCost(100_000, 30, 5)).toBe(15);        // 3M tokens at $5/1M
    expect(linkedTokens(15, 30, 5)).toBe(100_000);
    expect(linkedCost(1, 30, 5)).toBe(0.01);            // never below the form minimum
  });
});

describe('fmtMs', () => {
  it('shows ms under a second, seconds above, and a dash for old records', () => {
    expect(fmtMs(850)).toBe('850 ms');
    expect(fmtMs(4200)).toBe('4.2 s');
    expect(fmtMs(undefined)).toBe('–');
  });
});

describe('UsagePanel', () => {
  it('shows totals for the range', async () => {
    render(<UsagePanel team="star" />);
    expect((await screen.findByTestId('total-tokens')).textContent).toBe('4,750'); // in + out
    expect(screen.getByTestId('total-cost').textContent).toBe('$0.04');
    expect(screen.getByTestId('total-queries').textContent).toBe('2');
    expect(api.getUsage).toHaveBeenCalledWith('star', expect.objectContaining({ groupBy: 'day' }));
  });

  it('colours each limit bar by how close the team is', async () => {
    render(<UsagePanel team="star" />);
    const today = await screen.findByTestId('limit-star-daily');
    const month = screen.getByTestId('limit-star-monthly');
    expect(today.dataset.level).toBe('warn');   // 850 / 1000 at 0.8
    expect(month.dataset.level).toBe('over');   // $11 / $10
  });

  it('says "no limit" for a team with usage but no configured limit', async () => {
    render(<UsagePanel team="star" />);
    const row = await screen.findByTestId('limit-coupa');
    expect(within(row).getByText(/no limit/i)).toBeTruthy();
  });

  it('edits a team limit and reloads', async () => {
    vi.spyOn(api, 'setUsageLimit').mockResolvedValue();
    render(<UsagePanel team="star" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Edit star limit' }));
    expect(screen.getByLabelText('star daily tokens').value).toBe('1000');
    fireEvent.change(screen.getByLabelText('star daily tokens'), { target: { value: '5000' } });
    const monthly = Number(screen.getByLabelText('star monthly cost').value); // linked at the shared rate
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(api.setUsageLimit).toHaveBeenCalledWith('star', 'star', { dailyTokens: 5000, monthlyCostUSD: monthly }));
    await waitFor(() => expect(api.getUsage).toHaveBeenCalledTimes(2));
    expect(screen.queryByLabelText('star daily tokens')).toBeNull();
  });

  it('recalculates monthly cost from daily tokens and back at the shared rate', async () => {
    render(<UsagePanel team="star" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Edit star limit' }));
    const days = new Date(Date.UTC(new Date().getUTCFullYear(), new Date().getUTCMonth() + 1, 0)).getUTCDate();
    fireEvent.change(screen.getByLabelText('star daily tokens'), { target: { value: '100000' } });
    expect(Number(screen.getByLabelText('star monthly cost').value)).toBeCloseTo(days * 0.5);
    fireEvent.change(screen.getByLabelText('star monthly cost'), { target: { value: String(days) } });
    expect(screen.getByLabelText('star daily tokens').value).toBe('200000');
    expect(screen.getByTestId('limit-star-basis').textContent).toMatch(/\$5\.00 per 1M/);
  });

  it('links every team at the one shared rate', async () => {
    render(<UsagePanel team="star" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Set coupa limit' }));
    fireEvent.change(screen.getByLabelText('coupa monthly cost'), { target: { value: '5' } });
    const coupa = screen.getByLabelText('coupa daily tokens').value;
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    fireEvent.click(screen.getByRole('button', { name: 'Edit star limit' }));
    fireEvent.change(screen.getByLabelText('star monthly cost'), { target: { value: '5' } });
    expect(screen.getByLabelText('star daily tokens').value).toBe(coupa);
  });

  it('leaves both fields manual when there is no rate', async () => {
    api.getUsage.mockResolvedValue({ ...usage, rate: 0 });
    render(<UsagePanel team="star" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Set coupa limit' }));
    fireEvent.change(screen.getByLabelText('coupa daily tokens'), { target: { value: '100' } });
    expect(screen.getByLabelText('coupa monthly cost').value).toBe('');
    expect(screen.getByTestId('limit-coupa-basis').textContent).toMatch(/set both/);
  });

  it('keeps the form open with the error when saving fails', async () => {
    vi.spyOn(api, 'setUsageLimit').mockRejectedValue(new Error('usage store unavailable'));
    render(<UsagePanel team="star" />);
    fireEvent.click(await screen.findByRole('button', { name: 'Set coupa limit' }));
    fireEvent.change(screen.getByLabelText('coupa daily tokens'), { target: { value: '10' } });
    fireEvent.change(screen.getByLabelText('coupa monthly cost'), { target: { value: '1' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect((await screen.findByRole('alert')).textContent).toMatch(/unavailable/);
  });

  it('shows the prices and date cost is based on', async () => {
    render(<UsagePanel team="star" />);
    const basis = await screen.findByTestId('price-basis');
    expect(basis.textContent).toMatch(/as of 2026-12-04/);
    expect(within(basis).getByText('us.anthropic.claude-sonnet-4-6')).toBeTruthy();
    expect(within(basis).getByText('$3.30')).toBeTruthy();
    expect(within(basis).getByText('$16.50')).toBeTruthy();
  });

  it('expands a query into its per-step calls', async () => {
    render(<UsagePanel team="star" />);
    fireEvent.click(await screen.findByText('what is the LA deadline?'));
    expect(screen.getByText('rerank')).toBeTruthy();
    expect(screen.getByText('850 ms')).toBeTruthy();
    expect(screen.getByText(/4\.2 s/)).toBeTruthy(); // the query's total
    expect(screen.getByText('answer')).toBeTruthy();
    expect(screen.getByText(/near limit/i)).toBeTruthy();
  });

  it('refetches by month and for all teams', async () => {
    render(<UsagePanel team="star" />);
    await screen.findByText('4,750');
    fireEvent.click(screen.getByRole('button', { name: 'Month' }));
    await waitFor(() => expect(api.getUsage).toHaveBeenLastCalledWith('star', expect.objectContaining({ groupBy: 'month' })));
    fireEvent.change(screen.getByLabelText('Teams'), { target: { value: 'all' } });
    await waitFor(() => expect(api.getUsage).toHaveBeenLastCalledWith('star', expect.objectContaining({ team: 'all' })));
  });
});

describe('AdminPanel usage tab', () => {
  it('is hidden when metering is off', async () => {
    api.getUsage.mockResolvedValue({ enabled: false });
    render(<AdminPanel team="star" />);
    await waitFor(() => expect(api.getUsage).toHaveBeenCalled());
    expect(screen.queryByRole('tab', { name: 'Usage' })).toBeNull();
  });

  it('is hidden when the usage call fails', async () => {
    api.getUsage.mockRejectedValue(new Error('admin access required'));
    render(<AdminPanel team="star" />);
    await waitFor(() => expect(api.getUsage).toHaveBeenCalled());
    expect(screen.queryByRole('tab', { name: 'Usage' })).toBeNull();
  });

  it('opens the usage view when metering is on', async () => {
    render(<AdminPanel team="star" />);
    fireEvent.click(await screen.findByRole('tab', { name: 'Usage' }));
    expect(await screen.findByText('4,750')).toBeTruthy();
  });

  it('lists each team by name and fetches the one picked', async () => {
    const teams = [{ slug: 'star', displayName: 'STAR' }, { slug: 'coupa', displayName: 'Coupa' }];
    render(<UsagePanel team="star" teams={teams} />);
    await screen.findByText('4,750');
    const sel = screen.getByLabelText('Teams');
    expect(sel.value).toBe('star');
    expect([...sel.options].map((o) => o.text)).toEqual(['STAR', 'Coupa', 'All teams']);
    expect(screen.getByTestId('limit-star').textContent).toMatch(/^STAR/);
    fireEvent.change(sel, { target: { value: 'coupa' } });
    await waitFor(() => expect(api.getUsage).toHaveBeenLastCalledWith('star', expect.objectContaining({ team: 'coupa' })));
  });
});
