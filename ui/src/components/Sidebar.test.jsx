import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, cleanup } from '@testing-library/react';
import Sidebar from './Sidebar.jsx';
import * as api from '../api.js';

beforeEach(() => {
  vi.spyOn(api, 'listMyUploads').mockResolvedValue([
    { id: 'a', filename: 'runbook.md', status: 'approved', createdAt: '2026-12-05T10:00:00Z' },
    { id: 'b', filename: 'old.pdf', status: 'rejected', reason: 'dup', createdAt: '2026-12-04T10:00:00Z' },
  ]);
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

describe('Sidebar', () => {
  it('lists my submissions with status', async () => {
    render(<Sidebar chats={[]} team="coupa" onSelect={() => {}} onDelete={() => {}} />);
    fireEvent.click(screen.getByText(/My submissions/));
    await screen.findByText('runbook.md');
    expect(screen.getByText('approved')).toBeTruthy();
    expect(screen.getByText('rejected: dup')).toBeTruthy();
    expect(api.listMyUploads).toHaveBeenCalledWith('coupa');
  });

  it('does not fetch submissions until expanded', () => {
    render(<Sidebar chats={[]} team="coupa" onSelect={() => {}} onDelete={() => {}} />);
    expect(api.listMyUploads).not.toHaveBeenCalled();
  });
});
