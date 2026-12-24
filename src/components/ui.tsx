import { useEffect, useId, useLayoutEffect, useRef, useState, type ComponentProps, type ReactNode } from 'react';
import { ChevronRight, Loader2, X } from 'lucide-react';
import { formatBytes } from '../format';

export function MemoryEstimate({ bytes, budget, target }: { bytes?: number; budget?: number; target?: number }) {
  if (!bytes) return null;
  const over = !!budget && bytes > budget;
  const tight = !!target && bytes > target;
  const title = over ? 'Above the estimated memory limit. Open the model for suggestions.'
    : tight ? 'Little room for temporary buffers. Open the model for suggestions.' : 'Estimated memory for this model';
  return (
    <span className={`tabular shrink-0 text-xs ${over || tight ? 'text-warning' : 'text-fg-dim'}`} title={title}>
      {over ? 'Over · ' : tight ? 'Tight · ' : '≈ '}{formatBytes(bytes)}
    </span>
  );
}

/** Keep an action's name available on hover and to assistive technology. */
export function IconButton({
  label,
  title = label,
  className = 'btn-ghost',
  ...props
}: ComponentProps<'button'> & { label: string }) {
  return <button type="button" className={`btn btn-icon ${className}`} title={title} aria-label={label} {...props} />;
}

/**
 * A labelled control. Use group for controls made of buttons, which a
 * <label> would click when its text is clicked.
 */
export function Field({
  label,
  hint,
  group,
  children,
}: {
  label: string;
  hint?: ReactNode;
  group?: boolean;
  children: ReactNode;
}) {
  const body = (
    <>
      <span className="label">{label}</span>
      {children}
      {hint && <span className="hint">{hint}</span>}
    </>
  );
  return group ? (
    <div role="group" aria-label={label} className="flex flex-col gap-1">
      {body}
    </div>
  ) : (
    <label className="flex flex-col gap-1">{body}</label>
  );
}

/** A titled group of settings, divided from the one before it. */
export function Group({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-2.5">
      <div className="flex min-h-7 items-center gap-1">
        <h2 className="flex-1 text-[13px] font-semibold">{title}</h2>
        {action}
      </div>
      {children}
    </section>
  );
}

export interface Option<T> {
  value: T;
  label: string;
  /** Select only: options with a group are listed under its heading. */
  group?: string;
}

/** A styled native select: keyboard and screen readers work as usual. */
export function Select<T extends string | number>({
  value,
  options,
  onChange,
  label,
  disabled,
  className = '',
}: {
  value: T;
  options: Option<T>[];
  onChange: (value: T) => void;
  label?: string;
  disabled?: boolean;
  className?: string;
}) {
  return (
    <select
      className={`input select ${className}`}
      aria-label={label}
      disabled={disabled}
      value={String(value)}
      onChange={(e) => {
        const option = options.find((o) => String(o.value) === e.target.value);
        if (option) onChange(option.value);
      }}
    >
      {options
        .filter((o) => !o.group)
        .map((o) => (
          <option key={String(o.value)} value={String(o.value)}>
            {o.label}
          </option>
        ))}
      {[...new Set(options.map((o) => o.group).filter(Boolean))].map((group) => (
        <optgroup key={group} label={group}>
          {options
            .filter((o) => o.group === group)
            .map((o) => (
              <option key={String(o.value)} value={String(o.value)}>
                {o.label}
              </option>
            ))}
        </optgroup>
      ))}
    </select>
  );
}

/** A row of mutually exclusive choices, for two to five short options. */
export function Segmented<T extends string | number>({
  value,
  options,
  onChange,
  label,
}: {
  value: T;
  options: Option<T>[];
  onChange: (value: T) => void;
  label?: string;
}) {
  return (
    <div role="radiogroup" aria-label={label} className="segmented">
      {options.map((o) => (
        <button
          key={String(o.value)}
          type="button"
          role="radio"
          aria-checked={o.value === value}
          onClick={() => onChange(o.value)}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** A setting that is on or off, with its explanation. */
export function SwitchField({
  label,
  hint,
  checked,
  onChange,
}: {
  label: string;
  hint?: ReactNode;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <div className="flex items-start gap-3">
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="label">{label}</span>
        {hint && <span className="hint">{hint}</span>}
      </div>
      <Toggle checked={checked} label={label} onChange={onChange} />
    </div>
  );
}

export function Toggle({
  checked,
  onChange,
  label,
  disabled,
}: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  label: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={`relative inline-flex h-4 w-7 shrink-0 items-center rounded-full transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus disabled:opacity-45 ${
        checked ? 'bg-fg' : 'bg-bg-active'
      }`}
    >
      <span
        className={`inline-block size-3 rounded-full shadow-sm transition-transform ${
          checked ? 'translate-x-[14px] bg-bg' : 'translate-x-0.5 bg-fg-dim'
        }`}
      />
    </button>
  );
}

export function Spinner({ className = 'size-3.5' }: { className?: string }) {
  return <Loader2 className={`animate-spin ${className}`} />;
}

export function ErrorText({ children }: { children?: ReactNode }) {
  if (!children) return null;
  return <div className="selectable rounded-md bg-danger/10 px-2.5 py-2 text-xs text-danger">{children}</div>;
}

export function Dialog({
  title,
  onClose,
  children,
  footer,
  width = 'max-w-xl',
}: {
  title: ReactNode;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  width?: string;
}) {
  const titleID = useId();
  const ref = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const dialog = ref.current!;
    dialog.showModal();
    return () => dialog.close();
  }, []);

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleID}
      className="window-no-drag fixed inset-0 flex size-full max-h-none max-w-none items-center justify-center bg-transparent p-6 text-fg backdrop:bg-black/30"
      onCancel={(e) => {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }}
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        className={`flex max-h-full w-full ${width} flex-col overflow-hidden rounded-xl border border-border bg-bg shadow-2xl`}
      >
        <header className="flex h-12 shrink-0 items-center gap-2 border-b border-border-subtle pr-2 pl-4">
          <h2 id={titleID} className="flex-1 truncate text-sm font-semibold">{title}</h2>
          <IconButton label="Close" onClick={onClose}>
            <X />
          </IconButton>
        </header>
        <div className="min-h-0 flex-1 overflow-y-auto p-4">{children}</div>
        {footer && (
          <footer className="flex shrink-0 items-center justify-end gap-2 border-t border-border-subtle px-4 py-3">
            {footer}
          </footer>
        )}
      </div>
    </dialog>
  );
}

export interface MenuItem {
  label: string;
  hint?: string;
  icon?: ReactNode;
  onSelect: () => void;
}

export function Menu({ trigger, items }: { trigger: (open: () => void) => ReactNode; items: MenuItem[] }) {
  const [open, setOpen] = useState(false);
  // Opens upward when the window has no room for it below the trigger.
  const [up, setUp] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const menu = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    if (!open || !menu.current || !ref.current) return;
    const below = window.innerHeight - ref.current.getBoundingClientRect().bottom;
    const above = ref.current.getBoundingClientRect().top;
    const height = menu.current.offsetHeight + 8;
    setUp(height > below && above > below);
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (!ref.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [open]);

  return (
    <div ref={ref} className="relative">
      {trigger(() => setOpen((v) => !v))}
      {open && (
        <div
          ref={menu}
          role="menu"
          className={`absolute right-0 z-40 min-w-44 overflow-hidden rounded-lg border border-border bg-bg-elevated p-1 shadow-xl ${
            up ? 'bottom-full mb-1' : 'top-full mt-1'
          }`}
        >
          {items.map((item) => (
            <button
              key={item.label}
              type="button"
              role="menuitem"
              className="flex w-full items-center gap-2.5 rounded-md px-2 py-1.5 text-left hover:bg-bg-hover"
              onClick={() => {
                setOpen(false);
                item.onSelect();
              }}
            >
              {item.icon && (
                <span className="flex size-6 shrink-0 items-center justify-center rounded-md bg-bg-active text-fg-muted [&>svg]:size-3.5">
                  {item.icon}
                </span>
              )}
              <span className="flex min-w-0 flex-col">
                <span className="text-[13px] font-medium">{item.label}</span>
                {item.hint && <span className="truncate text-[11px] text-fg-dim">{item.hint}</span>}
              </span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

/** A copyable piece of text, such as the endpoint URL. */
export function CopyText({ text, className = '' }: { text: string; className?: string }) {
  const [copied, setCopied] = useState(false);

  return (
    <button
      type="button"
      title="Copy"
      className={`selectable rounded px-1 font-mono text-[12px] hover:bg-bg-hover ${className}`}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setCopied(true);
          setTimeout(() => setCopied(false), 1200);
        } catch {
          // clipboard unavailable
        }
      }}
    >
      {copied ? 'Copied' : text}
    </button>
  );
}

/** A collapsed group of advanced options. */
export function Advanced({ children, label = 'Advanced' }: { children: ReactNode; label?: string }) {
  const [open, setOpen] = useState(false);
  const toggle = useRef<HTMLButtonElement>(null);

  // Bring the controls into view in short windows, keeping the toggle visible.
  useLayoutEffect(() => {
    if (open) toggle.current?.scrollIntoView({ block: 'start' });
  }, [open]);

  return (
    <div className="flex flex-col gap-3">
      <button
        ref={toggle}
        type="button"
        className="flex w-fit items-center gap-1 text-xs font-medium text-fg-muted hover:text-fg"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        <ChevronRight className={`size-3.5 transition-transform ${open ? 'rotate-90' : ''}`} />
        {label}
      </button>
      {open && <div className="flex flex-col gap-4">{children}</div>}
    </div>
  );
}
