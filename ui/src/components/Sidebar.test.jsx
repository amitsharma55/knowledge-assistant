import { describe, it, expect, vi, afterEach } from 'vitest';
import { render, screen, fireEvent, cleanup } from '@testing-library/react';
import Sidebar from './Sidebar.jsx';

afterEach(cleanup);

describe('Sidebar', () => {
  it('opens the contribute dialog from the top of the sidebar', () => {
    const onContribute = vi.fn();
    render(<Sidebar chats={[]} onSelect={() => {}} onDelete={() => {}} onContribute={onContribute} />);
    fireEvent.click(screen.getByRole('button', { name: /add to knowledge base/i }));
    expect(onContribute).toHaveBeenCalled();
  });
});
