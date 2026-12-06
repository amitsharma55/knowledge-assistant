import { describe, it, expect, afterEach } from 'vitest';
import { render, screen, cleanup } from '@testing-library/react';
import Thread from './Thread.jsx';

afterEach(cleanup);

describe('Thread', () => {
  it('names the attachable formats the app actually indexes well', () => {
    render(<Thread messages={[]} team="coupa" onSuggest={() => {}} />);
    const intro = screen.getByText(/attach a/i).textContent;
    expect(intro).toMatch(/PDF or Word/);
    expect(intro).not.toMatch(/markdown/i);
  });
});
