import { describe, it, expect, afterEach } from 'vitest';
import { render, screen, cleanup } from '@testing-library/react';
import Thread from './Thread.jsx';

afterEach(cleanup);

describe('Thread', () => {
  // The composer has no attach button, so the intro points at the one way in.
  it('points to Add to knowledge base for new documents, not an attachment', () => {
    render(<Thread messages={[]} team="coupa" onSuggest={() => {}} />);
    const intro = screen.getByText(/documentation/i).textContent;
    expect(intro).toMatch(/Add to knowledge base/);
    expect(intro).not.toMatch(/attach/i);
  });
});
