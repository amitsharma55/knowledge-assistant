import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, cleanup } from '@testing-library/react';
import ContributeDialog from './ContributeDialog.jsx';
import * as api from '../api.js';

const file = new File(['x'], 'zebra.docx');

// jsdom has no showModal; the browser's native modal dialog is what traps
// focus, makes the page inert and restores focus, so tests only assert the
// component asks for a modal and reacts to the dialog's cancel/close events.
beforeEach(() => {
  HTMLDialogElement.prototype.showModal = vi.fn(function () { this.open = true; });
  HTMLDialogElement.prototype.close = vi.fn(function () { this.open = false; this.dispatchEvent(new Event('close')); });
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

  it('keeps Submit disabled until a file is chosen', () => {
    open();
    expect(screen.getByRole('button', { name: 'Submit' }).disabled).toBe(true);
  });

  it('submits the file with the note and hands the filename back', async () => {
    const onSubmitted = vi.fn();
    open({ onSubmitted });
    fireEvent.change(screen.getByLabelText(/choose a file/i), { target: { files: [file] } });
    fireEvent.change(screen.getByLabelText(/what should this answer/i), { target: { value: 'Zebra replay steps' } });
    fireEvent.click(screen.getByRole('button', { name: 'Submit' }));
    await vi.waitFor(() => expect(onSubmitted).toHaveBeenCalledWith('zebra.docx'));
    expect(api.uploadFile).toHaveBeenCalledWith(file, '', true, 'coupa', 'Zebra replay steps');
  });

  it('accepts a dropped file', () => {
    open();
    fireEvent.drop(screen.getByText(/drop a file here/i), { dataTransfer: { files: [file] } });
    expect(screen.getByText('zebra.docx')).toBeTruthy();
  });

  it('shows the PII refusal inline and stays open', async () => {
    api.uploadFile.mockRejectedValue(Object.assign(new Error('contains an SSN; redact it'), { status: 422 }));
    const onSubmitted = vi.fn();
    open({ onSubmitted });
    fireEvent.change(screen.getByLabelText(/choose a file/i), { target: { files: [file] } });
    fireEvent.click(screen.getByRole('button', { name: 'Submit' }));
    await screen.findByText(/contains an SSN; redact it/);
    expect(onSubmitted).not.toHaveBeenCalled();
  });

  it('opens as a native modal so focus is trapped and the page is inert', () => {
    open();
    expect(HTMLDialogElement.prototype.showModal).toHaveBeenCalled();
  });

  it('closes on Escape (dialog cancel) and on Cancel', () => {
    const onClose = vi.fn();
    open({ onClose });
    fireEvent(screen.getByRole('dialog'), new Event('cancel', { cancelable: true }));
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('shows a focus ring on the drop zone when the hidden file input has focus', () => {
    open();
    expect(screen.getByLabelText(/choose a file/i).closest('label').className).toMatch(/focus-within:outline/);
  });

  it('does not list past submissions', () => {
    open();
    expect(screen.queryByText(/your submissions/i)).toBeNull();
  });

  // Cancelling the browser's file picker fires a bubbling "cancel" on the
  // file input; it reached the dialog's Escape handler and closed it.
  it('stays open when the file picker is cancelled', () => {
    const onClose = vi.fn();
    open({ onClose });
    fireEvent(screen.getByLabelText(/choose a file/i), new Event('cancel', { bubbles: true, cancelable: true }));
    expect(onClose).not.toHaveBeenCalled();
  });

  it('offers PDF and Word only', () => {
    open();
    expect(screen.getByLabelText(/choose a file/i).getAttribute('accept')).toBe('.pdf,.docx');
    expect(screen.getByText('PDF or Word (.docx) · up to 25 MB')).toBeTruthy();
  });
});
