import { describe, it, expect, vi, afterEach } from 'vitest';
import { render, screen, fireEvent, cleanup, waitFor } from '@testing-library/react';
import Message from './Message.jsx';

afterEach(cleanup);

const citations = [
  { id: 'chunk-a', pageId: 'p1', pageTitle: 'AVR SOAP Service', url: 'https://example.test/avr', sectionPath: 'Operations' },
  { pageId: 'p1', pageTitle: 'AVR SOAP Service', url: 'https://example.test/avr', sectionPath: 'Errors' },
];

const answer = (props) =>
  render(<Message role="assistant" content="Use the push operation [1]. Failures are logged [2]." citations={citations} {...props} />);

describe('Message', () => {
  it('renders [n] markers as buttons that select the cited chunk', () => {
    const onSelectChunk = vi.fn();
    answer({ onSelectChunk });
    fireEvent.click(screen.getByRole('button', { name: 'Show source 1' }));
    expect(onSelectChunk).toHaveBeenCalledWith('chunk-a');
  });

  it('disables a marker whose citation has no chunk id', () => {
    answer({ onSelectChunk: vi.fn() });
    expect(screen.getByRole('button', { name: 'Show source 2' }).disabled).toBe(true);
  });

  it('marks the marker for the active chunk as pressed', () => {
    answer({ activeChunkId: 'chunk-a', onSelectChunk: vi.fn() });
    expect(screen.getByRole('button', { name: 'Show source 1' }).getAttribute('aria-pressed')).toBe('true');
  });

  it('lists sources once per document with each section labelled', () => {
    answer({ onSelectChunk: vi.fn() });
    const link = screen.getByRole('link', { name: 'AVR SOAP Service' });
    expect(link.closest('li').textContent).toBe('AVR SOAP Service[1] Operations · [2] Errors');
  });

  it('opens an s3 source through chat-api with the team header', async () => {
    const win = { location: {}, document: { body: {} } };
    vi.spyOn(window, 'open').mockReturnValue(win);
    URL.createObjectURL = vi.fn(() => 'blob:doc');
    URL.revokeObjectURL = vi.fn();
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('# AVR'));
    render(<Message role="assistant" content="See [1]." team="coupa" onSelectChunk={vi.fn()}
      citations={[{ id: 'c', pageId: 'p', pageTitle: 'AVR', url: 's3://docs/coupa/avr.md' }]} />);
    fireEvent.click(screen.getByRole('button', { name: 'AVR' }));
    await waitFor(() => expect(win.location.href).toBe('blob:doc'));
    const [path, init] = fetchMock.mock.calls[0];
    expect(path).toBe('/v1/source?url=' + encodeURIComponent('s3://docs/coupa/avr.md'));
    expect(init.headers['X-Team']).toBe('coupa');
    vi.restoreAllMocks();
  });

  it('downloads an approved upload under its filename', async () => {
    URL.createObjectURL = vi.fn(() => 'blob:docx');
    URL.revokeObjectURL = vi.fn();
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('PK'));
    render(<Message role="assistant" content="See [1]." team="hr" onSelectChunk={vi.fn()}
      citations={[{ id: 'c', pageId: 'p', pageTitle: 'Policy', url: 'upload://abc/Policy 2027.docx' }]} />);
    fireEvent.click(screen.getByRole('button', { name: 'Policy' }));
    await waitFor(() => expect(click).toHaveBeenCalled());
    expect(fetchMock.mock.calls[0][0]).toBe('/v1/source?url=' + encodeURIComponent('upload://abc/Policy 2027.docx'));
    expect(click.mock.contexts[0].download).toBe('Policy 2027.docx');
    vi.restoreAllMocks();
  });

  it('does not link a source it cannot open', () => {
    render(<Message role="assistant" content="See [1]." onSelectChunk={vi.fn()}
      citations={[{ id: 'c', pageId: 'p', pageTitle: 'AVR', url: 'file:///x/avr.md' }]} />);
    expect(screen.queryByRole('link', { name: 'AVR' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'AVR' })).toBeNull();
  });

  it('shows the searching state before any answer text arrives', () => {
    render(<Message role="assistant" content="" retrieving citations={[]} />);
    expect(screen.getByText(/Searching your team/)).toBeTruthy();
  });

  it('renders the user turn as the question heading', () => {
    render(<Message role="user" content="How does the AVR sync retry?" />);
    expect(screen.getByRole('heading', { name: 'How does the AVR sync retry?' })).toBeTruthy();
  });

  it('copies the answer text and confirms it', async () => {
    const writeText = vi.fn().mockResolvedValue();
    Object.assign(navigator, { clipboard: { writeText } });
    answer({ onSelectChunk: vi.fn() });
    fireEvent.click(screen.getByRole('button', { name: 'Copy answer' }));
    expect(writeText).toHaveBeenCalledWith('Use the push operation [1]. Failures are logged [2].');
    await waitFor(() => expect(screen.getByRole('button', { name: 'Copy answer' }).textContent).toMatch(/Copied/));
  });

  it('offers no copy while the answer is still streaming', () => {
    answer({ streaming: true, onSelectChunk: vi.fn() });
    expect(screen.queryByRole('button', { name: 'Copy answer' })).toBeNull();
  });

  it('shows a cursor, not an ellipsis, before the first token', () => {
    const { container } = render(<Message role="assistant" content="" streaming citations={[]} />);
    expect(container.querySelector('[data-cursor]')).toBeTruthy();
    expect(container.textContent).not.toContain('…');
  });
});
