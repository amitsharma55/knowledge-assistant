import { AlertIcon, CheckCircleIcon, CloseIcon } from '../icons.jsx';

// tone="good" is the same strip for confirmations, so a success outlives the
// dialog that produced it instead of a line nobody noticed inside it.
export default function ErrorBanner({ message, onDismiss, tone = 'danger' }) {
  const good = tone === 'good';
  const Icon = good ? CheckCircleIcon : AlertIcon;
  return (
    <div
      role={good ? 'status' : 'alert'}
      className={`flex items-start gap-2 px-4 py-2 border-b text-sm text-ink ${good ? 'bg-good-bg border-good/30' : 'bg-danger/5 border-danger/20'}`}>
      <Icon className={`w-4 h-4 mt-0.5 shrink-0 ${good ? 'text-good' : 'text-danger'}`} />
      <p className="flex-1">{message}</p>
      <button
        onClick={onDismiss}
        aria-label="Dismiss this message"
        className={`shrink-0 hover:text-ink p-1 -m-1 ${good ? 'text-good' : 'text-danger'}`}>
        <CloseIcon />
      </button>
    </div>
  );
}
