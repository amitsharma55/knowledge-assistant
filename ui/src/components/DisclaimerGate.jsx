import { useState } from 'react';
import { AlertIcon } from '../icons.jsx';

const RESTRICTED = [
  ['PCI', 'Payment card data — card numbers, CVV, cardholder details.'],
  ['PHI (HIPAA)', 'Protected health information — diagnoses, treatment, insurance, medical records.'],
  ['PII', 'Personally identifiable information — names tied to SSNs, government IDs, financial accounts.'],
  ['PI', 'Personal information — any data that identifies or can be linked to an individual.'],
];

// Full-screen acknowledgement shown over everything until accepted. No
// persistence: a fresh page load is a fresh acknowledgement, which is what a
// per-session data-handling notice wants. OK stays disabled until the user
// checks the box, so acceptance is an explicit act rather than a reflex click.
export default function DisclaimerGate({ onAccept }) {
  const [confirmed, setConfirmed] = useState(false);

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-labelledby="disclaimer-title"
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/55 p-4">
      <div className="max-w-[35rem] w-full rounded-2xl bg-surface shadow-2xl overflow-hidden">
        <div className="flex items-start gap-3.5 border-b border-rule px-7 pt-6 pb-5">
          <div className="shrink-0 w-9 h-9 rounded-[10px] bg-accent-tint text-accent flex items-center justify-center">
            <AlertIcon className="w-[18px] h-[18px]" />
          </div>
          <div>
            <h2 id="disclaimer-title" className="font-serif text-xl font-semibold text-ink leading-tight">
              Acceptable use &amp; data handling
            </h2>
            <p className="mt-1 text-[13px] text-ink-3">Please review before continuing</p>
          </div>
        </div>

        <div className="px-7 pt-5 pb-6 flex flex-col gap-4">
          <p className="text-[15px] leading-relaxed text-ink-2">
            This assistant is provided for authorized business use. To protect
            our customers and comply with data-protection obligations,
            <strong className="font-semibold text-ink"> do not enter or upload any restricted data</strong>,
            including:
          </p>
          {/* A fixed label column: chips sized to their text started each
              description at a different point. */}
          <dl className="grid grid-cols-[7rem_minmax(0,1fr)] rounded-[10px] border border-rule overflow-hidden">
            {RESTRICTED.map(([tag, desc], i) => (
              <div key={tag} className={`contents ${i ? '[&>*]:border-t [&>*]:border-rule' : ''}`}>
                <dt className="px-3.5 py-3 bg-surface-2 font-mono text-xs leading-[21px] font-medium text-ink">{tag}</dt>
                <dd className="pl-4 pr-3.5 py-3 text-sm leading-normal text-ink-2">{desc}</dd>
              </div>
            ))}
          </dl>
          <p className="text-xs leading-relaxed text-ink-3">
            Conversations may be logged and reviewed for quality, security, and
            compliance. Responses may be inaccurate — verify before relying on
            them for business decisions.
          </p>

          <label className="flex items-start gap-3 px-3.5 py-3 rounded-[10px] bg-paper text-sm leading-normal text-ink cursor-pointer">
            <input
              type="checkbox"
              checked={confirmed}
              onChange={e => setConfirmed(e.target.checked)}
              className="mt-0.5 h-4 w-4 shrink-0 accent-ink"
            />
            <span>
              I understand and will not submit PCI, PHI, PII, or other personal
              or restricted information.
            </span>
          </label>
        </div>

        <div className="flex justify-end border-t border-rule bg-paper px-7 py-4">
          <button
            onClick={onAccept}
            disabled={!confirmed}
            className="h-10 rounded-[10px] bg-ink px-5 text-sm font-medium text-surface hover:opacity-85 disabled:cursor-not-allowed disabled:bg-rule-2 disabled:text-ink-3">
            Accept &amp; continue
          </button>
        </div>
      </div>
    </div>
  );
}
