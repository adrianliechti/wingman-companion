import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { ChevronRight, MessageSquare, Power, Settings2, SquarePen, X } from 'lucide-react';
import { api, type ActivityRecord, type LocalStatus, type UsageRow, type View } from '../api';
import { CopyText, IconButton, MemoryEstimate, Segmented, Spinner } from '../components/ui';
import { formatCountdown, formatDuration, formatTokens } from '../format';
import { useLive, useNow } from '../live';
import { platform } from '../quickEntry';

type Range = 1 | 7 | 30;

const ranges = [
  { value: 1 as Range, label: 'Today' },
  { value: 7 as Range, label: '7 days' },
  { value: 30 as Range, label: '30 days' },
];

/** Models listed under usage before the rest are summed up. */
const topModels = 5;

/** Requests listed under Recent. */
const recentCount = 4;

/** The menu bar popover: serving status, usage, models in memory and recent requests. */
export function TrayView() {
  const live = useLive();
  const now = useNow();
  const { status } = live;
  const resident = live.models.filter((m) => m.state !== 'unloaded');

  const open = (view: View | 'chat') => api.showWindow(view).catch(() => {});

  const serving = live.connected && status?.listening;
  const count = status?.models?.length ?? 0;

  return (
    <div className="flex flex-col py-1.5">
      <header className="flex items-center gap-2.5 px-4 pt-1.5 pb-1">
        <span className="dot" data-state={serving ? 'ok' : 'error'} />
        <span className="flex-1 font-semibold">Wingman</span>
        <span className="text-xs text-fg-dim">
          {!live.connected ? 'Disconnected' : serving ? `${count} model${count === 1 ? '' : 's'}` : 'Not serving'}
        </span>
      </header>

      <div className="flex min-h-6 items-center gap-1.5 px-3 pb-1">
        {serving ? (
          <CopyText text={status!.url} className="min-w-0 truncate text-fg-muted" />
        ) : (
          <span className="selectable px-1 text-xs text-danger">{status?.error || status?.address || '…'}</span>
        )}
      </div>

      <Separator />
      <Usage />

      {resident.length > 0 && (
        <>
          <Separator />
          <Section title="In memory">
            {resident.map((m) => (
              <Resident key={m.model} model={m} now={now} />
            ))}
          </Section>
        </>
      )}

      <Separator />
      <Section
        title="Recent"
        action={
          <IconButton className="btn-ghost size-6" label="View requests in General" onClick={() => open('general')}>
            <ChevronRight />
          </IconButton>
        }
      >
        {live.records.length === 0 ? (
          <Empty>No requests yet.</Empty>
        ) : (
          live.records.slice(0, recentCount).map((r) => <Recent key={r.id} record={r} now={now} />)
        )}
      </Section>

      <Separator />
      <div className="flex flex-col px-1.5">
        <MenuItem icon={<MessageSquare />} onClick={() => open('chat')}>
          Chat…
        </MenuItem>
        {platform && (
          <MenuItem icon={<SquarePen />} onClick={() => api.showQuickEntry().catch(() => open('desktop'))}>
            Quick Entry…
          </MenuItem>
        )}
        <MenuItem icon={<Settings2 />} onClick={() => open('general')}>
          Settings…
        </MenuItem>
        <MenuItem icon={<Power />} onClick={() => api.quit().catch(() => {})}>
          Quit
        </MenuItem>
      </div>
    </div>
  );
}

function Usage() {
  const [range, setRange] = useState<Range>(1);
  const [rows, setRows] = useState<UsageRow[]>();

  // Reload when the range changes, after each request and whenever the
  // popover opens: the page stays loaded for days.
  useEffect(() => {
    let cancelled = false;
    const load = () =>
      api
        .usage(range)
        .then((r) => !cancelled && setRows(r))
        .catch(() => {});

    const onUsage = (e: Event) => {
      if (range === 1) setRows((e as CustomEvent<UsageRow[]>).detail);
      else load();
    };
    const onVisible = () => document.visibilityState === 'visible' && load();

    load();
    window.addEventListener('wingman:usage', onUsage);
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      cancelled = true;
      window.removeEventListener('wingman:usage', onUsage);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [range]);

  const models = useMemo(() => byModel(rows ?? []), [rows]);
  const total = useMemo(() => sum(models), [models]);
  const shown = models.slice(0, models.length > topModels ? topModels - 1 : topModels);
  const rest = models.length > shown.length ? sum(models.slice(shown.length)) : undefined;

  return (
    <Section
      title="Usage"
      action={
        <div className="w-52">
          <Segmented label="Usage period" value={range} options={ranges} onChange={setRange} />
        </div>
      }
    >
      {!rows ? (
        <div className="flex h-14 items-center justify-center">
          <Spinner />
        </div>
      ) : (
        <>
          <div className="grid grid-cols-3 gap-2 px-1 pb-1">
            <Stat
              label="Requests"
              value={total.requests.toLocaleString()}
              note={total.errors ? `${total.errors.toLocaleString()} failed` : undefined}
              warn
            />
            <Stat label="Input" value={formatTokens(total.input_tokens)} note={total.cached_tokens ? `${formatTokens(total.cached_tokens)} cached` : undefined} />
            <Stat label="Output" value={formatTokens(total.output_tokens)} />
          </div>

          {models.length === 0 ? (
            <Empty>{range === 1 ? 'No requests today.' : `No requests in the last ${range} days.`}</Empty>
          ) : (
            <div className="flex flex-col">
              {shown.map((r) => (
                <ModelUsage key={r.model} row={r} />
              ))}
              {rest && <ModelUsage row={rest} label={`${models.length - shown.length} more`} />}
            </div>
          )}
        </>
      )}
    </Section>
  );
}

function Stat({ label, value, note, warn }: { label: string; value: string; note?: string; warn?: boolean }) {
  return (
    <div className="flex min-w-0 flex-col rounded-md bg-fg/5 px-2.5 py-1.5">
      <span className="text-[11px] text-fg-dim">{label}</span>
      <span className="tabular text-base font-semibold">{value}</span>
      <span className={`truncate text-[11px] ${warn ? 'text-danger' : 'text-fg-dim'}`}>{note ?? '\u00a0'}</span>
    </div>
  );
}

function ModelUsage({ row, label }: { row: UsageRow; label?: string }) {
  return (
    <div className="flex h-6 items-center gap-2 px-1 text-xs">
      <span className={`min-w-0 flex-1 truncate ${label ? 'text-fg-dim' : ''}`} title={row.provider}>
        {label ?? (row.model || 'Unknown model')}
      </span>
      <span className="tabular text-fg-dim">
        {row.requests.toLocaleString()} req{row.errors > 0 && <span className="text-danger"> · {row.errors} failed</span>}
      </span>
      <span className="tabular w-14 text-right text-fg-muted">{formatTokens(row.input_tokens + row.output_tokens)}</span>
    </div>
  );
}

function Resident({ model: m, now }: { model: LocalStatus; now: number }) {
  const [busy, setBusy] = useState(false);

  let detail: string;
  if (m.state === 'ready') {
    detail = m.active > 0 ? `${m.active} active` : m.unload_at ? `Unloads in ${formatCountdown(Date.parse(m.unload_at) - now)}` : 'Stays loaded';
  } else if (m.state === 'loading') {
    detail = 'Loading…';
  } else if (m.state === 'error') {
    detail = 'Failed to load';
  } else {
    detail = 'Unloading…';
  }

  const unload = async () => {
    setBusy(true);
    try {
      await api.unload(m.model);
    } catch {
      // the state stream shows what happened
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex h-7 items-center gap-2 pl-1 text-xs">
      <span className="dot" data-state={m.state} />
      <span className="min-w-0 flex-1 truncate" title={m.error}>
        {m.model}
      </span>
      <MemoryEstimate bytes={m.memory_bytes} />
      <span className={`tabular ${m.state === 'error' ? 'text-danger' : 'text-fg-dim'}`}>{detail}</span>
      {m.state === 'ready' && (
        <IconButton
          className="btn-ghost size-6"
          label={`Unload ${m.model}`}
          disabled={busy || m.active > 0}
          onClick={unload}
        >
          {busy ? <Spinner /> : <X />}
        </IconButton>
      )}
    </div>
  );
}

function Recent({ record: r, now }: { record: ActivityRecord; now: number }) {
  const state = r.state === 'done' ? 'ok' : r.state;
  return (
    <div className="flex h-6 items-center gap-2 px-1 text-xs" title={r.error}>
      <span className="dot" data-state={state} />
      <span className="min-w-0 flex-1 truncate">{r.model || r.path}</span>
      {r.client && <span className="max-w-24 truncate text-fg-dim">{r.client}</span>}
      <span className="tabular w-12 text-right text-fg-dim">{ago(r.time, now)}</span>
      <span className="tabular w-14 text-right text-fg-muted">{r.state === 'running' ? '…' : formatDuration(r.duration_ms)}</span>
    </div>
  );
}

function Section({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-1.5 px-3 py-2">
      <div className="flex min-h-6 items-center gap-2 px-1">
        <h2 className="section-title flex-1">{title}</h2>
        {action}
      </div>
      {children}
    </section>
  );
}

function MenuItem({ icon, onClick, children }: { icon: ReactNode; onClick: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      className="flex h-7 w-full items-center gap-2 rounded-md px-2.5 text-left hover:bg-fg/10 focus-visible:bg-fg/10 focus-visible:outline-none [&>svg]:size-3.5 [&>svg]:text-fg-muted"
      onClick={onClick}
    >
      {icon}
      {children}
    </button>
  );
}

function Separator() {
  return <hr className="mx-4 border-fg/10" />;
}

function Empty({ children }: { children: ReactNode }) {
  return <div className="px-1 py-1 text-xs text-fg-dim">{children}</div>;
}

/** Sums usage rows per model, the most requested first. */
function byModel(rows: UsageRow[]): UsageRow[] {
  const models = new Map<string, UsageRow>();
  for (const r of rows) {
    const m = models.get(r.model);
    models.set(r.model, m ? add(m, r) : { ...r });
  }
  return [...models.values()].sort((a, b) => b.requests - a.requests || a.model.localeCompare(b.model));
}

function sum(rows: UsageRow[]): UsageRow {
  return rows.reduce(add, { date: '', model: '', requests: 0, errors: 0, input_tokens: 0, output_tokens: 0, cached_tokens: 0 });
}

function add(a: UsageRow, b: UsageRow): UsageRow {
  return {
    ...a,
    requests: a.requests + b.requests,
    errors: a.errors + b.errors,
    input_tokens: a.input_tokens + b.input_tokens,
    output_tokens: a.output_tokens + b.output_tokens,
    cached_tokens: (a.cached_tokens ?? 0) + (b.cached_tokens ?? 0),
  };
}

/** "now", "42s", "5m", "3h" or the date. */
function ago(iso: string, now: number): string {
  const s = Math.max(0, Math.round((now - Date.parse(iso)) / 1000));
  if (s < 5) return 'now';
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  return new Date(iso).toLocaleDateString([], { month: 'short', day: 'numeric' });
}
