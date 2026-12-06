import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, waitFor, cleanup } from '@testing-library/react';
import ContributeDialog from './ContributeDialog.jsx';
import * as api from '../api.js';

const file = new File(['# Zebra'], 'zebra.md', { type: 'text/markdown' });

beforeEach(() => {
  vi.spyOn(api, 'listMyUploads').mockResolvedValue([
    { id: 'a', filename: 'old.pdf', status: 'rejected', reason: 'dup', createdAt: '2026-12-04T10:00:00Z' },
  ]);
  vi.spyOn(api, 'uploadFile').mockResolvedValue({ status: 'pending_review' });
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

const open = (props = {}) =>
  render(<ContributeDialog team="coupa" teamLabel="Coupa AWS Middleware" onClose={() => {}} {...props} />);

describe('ContributeDialog', () => {
  it('is a labelled modal dialog naming the team', () => {
    open();
    expect(screen.getByRole('dialog', { name: /add to coupa aws middleware knowledge base/i })).toBeTruthy();
  });

  it('lists my submissions with status and reason', async () => {
    open();
    await screen.findByText('old.pdf');
    expect(screen.getByText('rejected: dup')).toBeTruthy();
    expect(api.listMyUploads).toHaveBeenCalledWith('coupa');
  });

  it('keeps Submit disabled until a file is chosen', () => {
    open();
    expect(screen.getByRole('button', { name: 'Submit' }).disabled).toBe(true);
  });

  it('submits the file with the note, confirms, and refreshes submissions', async () => {
    open();
    fireEvent.change(screen.getByLabelText(/choose a file/i), { target: { files: [file] } });
    fireEvent.change(screen.getByLabelText(/what should this answer/i), { target: { value: 'Zebra replay steps' } });
    fireEvent.click(screen.getByRole('button', { name: 'Submit' }));
    await screen.findByText(/sent for review/i);
    expect(api.uploadFile).toHaveBeenCalledWith(file, '', true, 'coupa', 'Zebra replay steps');
    await waitFor(() => expect(api.listMyUploads).toHaveBeenCalledTimes(2));
  });

  it('accepts a dropped file', () => {
    open();
    fireEvent.drop(screen.getByText(/drop a file here/i), { dataTransfer: { files: [file] } });
    expect(screen.getByText('zebra.md')).toBeTruthy();
  });

  it('shows the PII refusal inline', async () => {
    api.uploadFile.mockRejectedValue(Object.assign(new Error('contains an SSN; redact it'), { status: 422 }));
    open();
    fireEvent.change(screen.getByLabelText(/choose a file/i), { target: { files: [file] } });
    fireEvent.click(screen.getByRole('button', { name: 'Submit' }));
    await screen.findByText(/contains an SSN; redact it/);
  });

  it('closes on Escape and on Cancel', () => {
    const onClose = vi.fn();
    open({ onClose });
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });
});
