import { useEffect, useMemo, useState } from 'react';
import { AlertTriangle, Power, SlidersHorizontal, Trash2 } from 'lucide-react';
import { api, type ActivityRecord, type GatewayStatus, type Info, type LocalStatus, type UsageRow } from '../api';
import { LocalSettingsDialog } from '../components/LocalSettingsDialog';
import { DailyTokens, UsageCalendar } from '../components/UsageCharts';
import { CopyText, Group, IconButton, MemoryEstimate, Spinner } from '../components/ui';
import { formatContext, formatCountdown, formatDuration, formatTime, formatTokens } from '../format';
import { useNow, type Live } from '../live';

/** Days of usage the calendar can show: a year of full weeks. */
const usageDays = 371;
/** Days the stats and daily chart cover. */
const recentDays = 30;

export function GeneralView({ live, info, onSaved }: { live: Live; info?: Info; onSaved: () => void }) {
  const [editing, setEditing] = useState(false);
  const { status, models, records } = live;
  const resident = models.filter((m) => m.state !== 'unloaded');
  const now = useNow();
  const usage = useUsage();
  const recent = useMemo(() => sumSince(usage ?? [], recentDays), [usage]);

  return (
    <>
      <header className="app-toolbar window-controls-end">
        <h1 className="app-toolbar-title">General</h1>
        <IconButton label="Local settings" aria-haspopup="dialog" onClick={() => setEditing(true)}>
          <SlidersHorizontal />
        </IconButton>
      </header>

      <div className="flex-1 overflow-y-auto px-5 pb-6">
        <div className="flex max-w-5xl flex-col gap-5">
          <Endpoint status={status} />

          <Group title="Usage">
            {usage ? <UsageCalendar rows={usage} /> : <div className="card h-[150px]" />}
          </Group>

          <Group title={`Last ${recentDays} days`}>
            <div className="grid grid-cols-4 gap-2">
              <Stat label="Requests" value={recent.requests.toLocaleString()} />
              <Stat label="Errors" value={recent.errors.toLocaleString()} tone={recent.errors ? 'danger' : undefined} />
              <Stat
                label="Input"
                value={formatTokens(recent.input_tokens)}
                title={recent.cached_tokens ? `${recent.cached_tokens.toLocaleString()} cached` : undefined}
              />
              <Stat label="Output" value={formatTokens(recent.output_tokens)} />
            </div>
            {usage && <DailyTokens rows={usage} days={recentDays} />}
          </Group>

          {/* Models load on their first request; only those in memory show. */}
          {resident.length > 0 && (
            <Group title="In memory">
              <div className="grid gap-2 md:grid-cols-2">
                {resident.map((m) => (
                  <LocalModelCard key={m.model} model={m} now={now} />
                ))}
              </div>
            </Group>
          )}

          {records.length > 0 && (
            <Group
              title="Requests"
              action={
                <IconButton className="btn-ghost size-6" label="Clear requests" onClick={live.clear}>
                  <Trash2 />
                </IconButton>
              }
            >
              <Requests records={records} now={now} />
            </Group>
          )}
        </div>
      </div>
      {editing && <LocalSettingsDialog info={info} onClose={() => setEditing(false)} onSaved={onSaved} />}
    </>
  );
}

function Endpoint({ status }: { status?: GatewayStatus }) {
  if (!status) {
    return <div className="card h-[62px]" />;
  }

  const count = status.models?.length ?? 0;

  return (
    <div className="card flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="label">API endpoint</span>
        <div className="flex items-center gap-2">
          <span className="dot" data-state={status.listening ? 'ok' : 'error'} />
          {status.listening ? <CopyText text={status.url} className="-ml-1" /> : <span className="text-danger">Not serving</span>}
        </div>
      </div>
      <div className="flex flex-col items-end gap-0.5 text-right">
        <span className="label">Models</span>
        <span className="tabular text-[13px]">{count}</span>
      </div>
      {status.error && (
        <div className="selectable flex w-full items-start gap-2 text-xs text-danger">
          <AlertTriangle className="mt-px size-3.5 shrink-0" />
          {status.error}
        </div>
      )}
    </div>
  );
}

/** The daily usage of the last year, refreshed as requests finish. */
function useUsage() {
  const [rows, setRows] = useState<UsageRow[]>();
  useEffect(() => {
    let current = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const load = () =>
      api
        .usage(usageDays)
        .then((r) => current && setRows(r))
        .catch(() => {});
    // A burst of requests loads once.
    const onUsage = () => {
      clearTimeout(timer);
      timer = setTimeout(load, 500);
    };
    load();
    window.addEventListener('wingman:usage', onUsage);
    return () => {
      current = false;
      clearTimeout(timer);
      window.removeEventListener('wingman:usage', onUsage);
    };
  }, []);
  return rows;
}

function sumSince(rows: UsageRow[], days: number) {
  const d = new Date();
  const from = new Date(d.getFullYear(), d.getMonth(), d.getDate() - days + 1);
  const pad = (n: number) => String(n).padStart(2, '0');
  const key = `${from.getFullYear()}-${pad(from.getMonth() + 1)}-${pad(from.getDate())}`;

  const total = { requests: 0, errors: 0, input_tokens: 0, output_tokens: 0, cached_tokens: 0 };
  for (const r of rows) {
    if (r.date < key) continue;
    total.requests += r.requests;
    total.errors += r.errors;
    total.input_tokens += r.input_tokens;
    total.output_tokens += r.output_tokens;
    total.cached_tokens += r.cached_tokens ?? 0;
  }
  return total;
}

function Stat({ label, value, tone, title }: { label: string; value: string; tone?: 'danger'; title?: string }) {
  return (
    <div className="card flex min-w-0 flex-col px-3 py-2" title={title}>
      <span className="truncate text-[11px] text-fg-dim">{label}</span>
      <span className={`tabular text-base font-semibold ${tone === 'danger' ? 'text-danger' : ''}`}>{value}</span>
    </div>
  );
}

const stateLabel: Record<LocalStatus['state'], string> = {
  unloaded: 'Not loaded',
  loading: 'Loading…',
  ready: 'Loaded',
  unloading: 'Unloading…',
  error: 'Failed to load',
};

function LocalModelCard({ model: m, now }: { model: LocalStatus; now: number }) {
  const [error, setError] = useState<string>();

  const run = async (action: () => Promise<void>) => {
    setError(undefined);
    try {
      await action();
    } catch (e) {
      setError((e as Error).message);
    }
  };

  let detail: string;
  if (m.state === 'ready') {
    if (m.active > 0) {
      detail = `${m.active} active request${m.active === 1 ? '' : 's'}`;
    } else if (m.unload_at) {
      detail = `Unloads in ${formatCountdown(Date.parse(m.unload_at) - now)}`;
    } else {
      detail = 'Stays loaded';
    }
  } else if (m.state === 'loading') {
    detail = 'This can take a minute the first time';
  } else if (m.state === 'error') {
    detail = m.error ?? 'Unknown error';
  } else {
    detail = 'Freeing memory';
  }

  return (
    <div className="card flex flex-col gap-2 px-4 py-3">
      <div className="flex items-center gap-2">
        <span className="dot" data-state={m.state} />
        <span className="min-w-0 flex-1 truncate font-medium" title={m.path}>
          {m.model}
        </span>
        <MemoryEstimate bytes={m.memory_bytes} />
      </div>

      <div className="flex items-center gap-2">
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="text-xs font-medium">
            {stateLabel[m.state]}
            {m.state === 'ready' && m.context ? <span className="font-normal text-fg-dim"> · {formatContext(m.context)} context</span> : null}
          </span>
          <span
            className={`selectable truncate text-xs ${m.state === 'error' ? 'text-danger' : 'tabular text-fg-dim'}`}
            title={detail}
          >
            {detail}
          </span>
        </div>

        {(m.state === 'loading' || m.state === 'unloading') && <Spinner className="size-4 text-fg-dim" />}
        {m.state === 'ready' && (
          <IconButton
            className="btn-secondary"
            disabled={m.active > 0}
            label={`Unload ${m.model}`}
            title={m.active > 0 ? 'Serving requests' : 'Unload model to free memory'}
            onClick={() => run(() => api.unload(m.model))}
          >
            <Power />
          </IconButton>
        )}
      </div>

      {error && <span className="text-xs text-danger">{error}</span>}
    </div>
  );
}

function Requests({ records, now }: { records: ActivityRecord[]; now: number }) {
  return (
    <div className="card @container overflow-hidden">
      <div className="grid grid-cols-[56px_minmax(0,1fr)_40px_104px_88px] @2xl:grid-cols-[64px_minmax(0,1.4fr)_minmax(0,1fr)_minmax(0,1.1fr)_44px_128px_96px] items-center gap-3 border-b border-border-subtle px-4 py-2 text-[11px] font-semibold text-fg-dim">
        <span>Time</span>
        <span>Model</span>
        <span className="hidden @2xl:block">Provider</span>
        <span className="hidden @2xl:block">Endpoint</span>
        <span>Status</span>
        <span className="text-right">Latency</span>
        <span className="text-right">Tokens</span>
      </div>
      <div className="row-list">
        {records.map((r) => (
          <RequestRow key={r.id} record={r} now={now} />
        ))}
      </div>
    </div>
  );
}

const apiNames: Record<ActivityRecord['api'], string> = {
  openai: 'OpenAI',
  anthropic: 'Anthropic',
  gemini: 'Gemini',
};

function RequestRow({ record: r, now }: { record: ActivityRecord; now: number }) {
  const path = r.path.replace(/^\/v1(beta)?/, '') || r.path;
  const running = r.state === 'running';

  return (
    <div className="flex flex-col gap-1 px-4 py-2 text-[13px]">
      <div className="grid grid-cols-[56px_minmax(0,1fr)_40px_104px_88px] @2xl:grid-cols-[64px_minmax(0,1.4fr)_minmax(0,1fr)_minmax(0,1.1fr)_44px_128px_96px] items-center gap-3">
        <span className="tabular text-xs text-fg-dim">{formatTime(r.time)}</span>
        <span className="selectable truncate font-medium" title={r.model}>
          {r.model || '—'}
        </span>
        <span className="hidden truncate text-fg-muted @2xl:block" title={r.client ? `Client: ${r.client}` : undefined}>
          {r.provider || '—'}
        </span>
        <span className="hidden min-w-0 items-center gap-1.5 text-fg-muted @2xl:flex" title={`${apiNames[r.api]} API · ${r.method} ${r.path}`}>
          <span className="truncate font-mono text-xs">{path}</span>
          {r.stream && <span className="badge bg-bg-active px-1 text-[10px] text-fg-dim">stream</span>}
        </span>
        <span>
          {running ? (
            <Spinner className="size-3.5 text-warning" />
          ) : (
            <span className={`tabular text-xs font-medium ${r.state === 'error' ? 'text-danger' : 'text-success'}`}>
              {r.status}
            </span>
          )}
        </span>
        <span className="tabular text-right text-xs whitespace-nowrap text-fg-muted">
          {running ? (
            formatDuration(now - Date.parse(r.time))
          ) : (
            <>
              {r.first_token_ms ? (
                <span className="text-fg-dim" title="Time to first token">
                  {formatDuration(r.first_token_ms)} ·{' '}
                </span>
              ) : null}
              {formatDuration(r.duration_ms)}
            </>
          )}
        </span>
        <span
          className="tabular text-right text-xs text-fg-muted"
          title={r.cached_tokens ? `${r.cached_tokens.toLocaleString()} cached input tokens` : undefined}
        >
          {r.input_tokens || r.output_tokens ? (
            <>
              {formatTokens(r.input_tokens)}
              <span className="text-fg-dim"> → </span>
              {formatTokens(r.output_tokens)}
            </>
          ) : (
            <span className="text-fg-dim">—</span>
          )}
        </span>
      </div>
      {r.error && (
        <div className="selectable truncate pl-[76px] text-xs text-danger" title={r.error}>
          {r.error}
        </div>
      )}
    </div>
  );
}
