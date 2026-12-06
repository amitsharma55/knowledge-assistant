import { describe, it, expect, afterEach } from 'vitest';
import { render, screen, cleanup } from '@testing-library/react';
import Composer from './Composer.jsx';

afterEach(cleanup);

describe('Composer', () => {
  it('says which team the question goes to', () => {
    render(<Composer onSend={() => {}} onUpload={() => {}} onStop={() => {}} uploads={[]} teamLabel="Coupa" />);
    expect(screen.getByText('Asking Coupa docs')).toBeTruthy();
  });
});
