"use client";

export const ring = "outline-none focus-visible:ring-2 focus-visible:ring-accent/60";
export const field = `h-8 rounded-lg border border-line bg-canvas px-2.5 text-[13px] text-fg placeholder:text-muted ${ring}`;
export const card = "rounded-xl border border-line bg-surface";
// Small uppercase labels over sections and form fields.
export const label = "font-mono text-[10.5px] font-medium tracking-[0.08em] text-muted uppercase";

export function Select({ label, value, onChange, className = "", children }: { label: string; value: string | number; onChange: (v: string) => void; className?: string; children: React.ReactNode }) {
  return (
    <label className={`relative inline-flex ${className}`}>
      <span className="sr-only">{label}</span>
      <select value={value} onChange={(e) => onChange(e.target.value)} className={`${field} w-full appearance-none pr-7`}>
        {children}
      </select>
      <svg aria-hidden viewBox="0 0 12 12" className="pointer-events-none absolute top-1/2 right-2 size-3 -translate-y-1/2 text-muted">
        <path d="M3 4.5 6 7.5 9 4.5" fill="none" stroke="currentColor" strokeWidth="1.5" />
      </svg>
    </label>
  );
}

// A row of toggle buttons, one of them on.
export function Segmented<T extends string>({ label, value, options, onChange }: { label: string; value: T; options: readonly (readonly [T, string])[]; onChange: (v: T) => void }) {
  return (
    <div role="group" aria-label={label} className="inline-flex rounded-lg border border-line bg-canvas p-0.5 text-[12px]">
      {options.map(([v, text]) => (
        <button
          key={v}
          type="button"
          aria-pressed={value === v}
          onClick={() => onChange(v)}
          className={`rounded-md px-2.5 py-1 ${ring} ${value === v ? "bg-raised font-medium text-fg" : "text-muted hover:text-fg"}`}
        >
          {text}
        </button>
      ))}
    </div>
  );
}

// Three log lines, longest first: a log, and a histogram on its side.
export function Logo() {
  return (
    <svg aria-hidden viewBox="0 0 20 20" className="size-6 shrink-0">
      <rect width="20" height="20" rx="5" fill="var(--accent-fill)" />
      <path d="M5 6.5h10M5 10h6.5M5 13.5h3.5" stroke="var(--on-accent)" strokeWidth="2" strokeLinecap="round" />
    </svg>
  );
}
