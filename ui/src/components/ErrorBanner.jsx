import { AlertIcon, CloseIcon } from '../icons.jsx';

export default function ErrorBanner({ message, onDismiss }) {
  return (
    <div
      role="alert"
      className="flex items-start gap-2 px-4 py-2 bg-danger/5 border-b border-danger/20 text-sm text-ink">
      <AlertIcon className="w-4 h-4 mt-0.5 shrink-0 text-danger" />
      <p className="flex-1">{message}</p>
      <button
        onClick={onDismiss}
        aria-label="Dismiss this message"
        className="shrink-0 text-danger hover:text-ink p-1 -m-1">
        <CloseIcon />
      </button>
    </div>
  );
}
