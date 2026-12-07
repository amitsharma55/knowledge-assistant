import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, fireEvent, cleanup } from '@testing-library/react';
import Sidebar from './Sidebar.jsx';

// Node 25's own localStorage global shadows jsdom's and is inert without
// --localstorage-file, so each test gets a fresh in-memory store.
beforeEach(() => {
  const m = new Map();
  vi.stubGlobal('localStorage', {
    getItem: k => (m.has(k) ? m.get(k) : null),
    setItem: (k, v) => m.set(k, String(v)),
  });
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

describe('Sidebar', () => {
  it('opens the contribute dialog from the top of the sidebar', () => {
    const onContribute = vi.fn();
    render(<Sidebar chats={[]} onSelect={() => {}} onDelete={() => {}} onContribute={onContribute} />);
    fireEvent.click(screen.getByRole('button', { name: /add to knowledge base/i }));
    expect(onContribute).toHaveBeenCalled();
  });

  it('collapses to a rail that keeps Add to knowledge base, and remembers it', () => {
    const chats = [{ id: 'a', title: 'First chat', updatedAt: Date.now() }];
    const props = { chats, onSelect: () => {}, onDelete: () => {}, onContribute: () => {} };
    render(<Sidebar {...props} />);
    fireEvent.click(screen.getByRole('button', { name: /collapse sidebar/i }));
    expect(screen.queryByText('First chat')).toBeNull();
    expect(screen.getByRole('button', { name: /add to knowledge base/i })).toBeTruthy();

    cleanup();
    render(<Sidebar {...props} />);
    expect(screen.queryByText('First chat')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: /expand sidebar/i }));
    expect(screen.getByText('First chat')).toBeTruthy();
  });
});
