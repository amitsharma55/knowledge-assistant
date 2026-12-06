import { describe, it, expect, afterEach } from 'vitest';
import { render, screen, cleanup } from '@testing-library/react';
import Composer from './Composer.jsx';

afterEach(cleanup);

describe('Composer', () => {
  it('says which team the question goes to', () => {
    render(<Composer onSend={() => {}} onStop={() => {}} teamLabel="Coupa" />);
    expect(screen.getByText('Asking Coupa docs')).toBeTruthy();
  });

  it('has no attach button; documents go through Add to knowledge base', () => {
    render(<Composer onSend={() => {}} onStop={() => {}} teamLabel="Coupa" />);
    expect(screen.queryByRole('button', { name: /attach/i })).toBeNull();
  });
});
