import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, waitFor, fireEvent, cleanup } from '@testing-library/react';
import AdminPanel from './AdminPanel.jsx';
import * as api from '../api.js';

beforeEach(() => {
  vi.spyOn(api, 'listPending').mockResolvedValue([
    { id: 'x', filename: 'policy.pdf', uploader: 'dev@example.com', findings: [], note: 'Zebra replay steps' },
  ]);
  vi.spyOn(api, 'approvePending').mockResolvedValue();
  vi.spyOn(api, 'rejectPending').mockResolvedValue();
  vi.spyOn(api, 'getPendingText').mockResolvedValue('# policy.pdf\n\nResend the invoice.');
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

describe('AdminPanel', () => {
  it('lists pending items for the team', async () => {
    render(<AdminPanel team="coupa" />);
    await screen.findByText(/policy\.pdf/); // throws if never rendered
    expect(api.listPending).toHaveBeenCalledWith('coupa');
  });

  it('approves an item', async () => {
    render(<AdminPanel team="coupa" />);
    await screen.findByText(/policy\.pdf/);
    fireEvent.click(screen.getByText('Approve'));
    await waitFor(() => expect(api.approvePending).toHaveBeenCalledWith('x', 'coupa'));
  });

  it('previews an item\'s text', async () => {
    render(<AdminPanel team="coupa" />);
    await screen.findByText(/policy\.pdf/);
    fireEvent.click(screen.getByText('Preview'));
    await screen.findByText(/Resend the invoice\./);
    expect(api.getPendingText).toHaveBeenCalledWith('x', 'coupa');
  });

  it('rejects with a reason', async () => {
    render(<AdminPanel team="coupa" />);
    await screen.findByText(/policy\.pdf/);
    fireEvent.click(screen.getByText('Reject'));
    fireEvent.change(screen.getByLabelText(/reason/i), { target: { value: 'dup' } });
    fireEvent.click(screen.getByText('Confirm reject'));
    await waitFor(() => expect(api.rejectPending).toHaveBeenCalledWith('x', 'coupa', 'dup'));
  });

  it('shows the uploader\'s note', async () => {
    render(<AdminPanel team="coupa" />);
    await screen.findByText(/Zebra replay steps/);
  });
});
