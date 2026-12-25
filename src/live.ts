import { useEffect, useState } from 'react';
import { api, type ActivityRecord, type GatewayStatus, type LocalStatus, type Totals, type UsageRow, type View } from './api';

const LIMIT = 500;

export interface Live {
  connected: boolean;
  status?: GatewayStatus;
  models: LocalStatus[];
  records: ActivityRecord[];
  totals: Totals;
  clear: () => Promise<void>;
}

const emptyTotals: Totals = { requests: 0, errors: 0, input_tokens: 0, output_tokens: 0 };

/** Native menu commands go to the focused window, which can be a chat. */
export function useViewCommand(show: (view: View) => void) {
  useEffect(() => {
    const onCommand = (event: Event) => {
      const command = (event as CustomEvent<string>).detail;
      const view = command === 'settings' ? 'general' : command;
      if (view === 'general' || view === 'models' || view === 'desktop') show(view);
    };
    window.addEventListener('shell:command', onCommand);
    return () => window.removeEventListener('shell:command', onCommand);
  }, [show]);
}

/** Subscribes to the backend's event stream: gateway status, local models and requests. */
export function useLive({ statusOnly = false } = {}): Live {
  const [connected, setConnected] = useState(false);
  const [status, setStatus] = useState<GatewayStatus>();
  const [models, setModels] = useState<LocalStatus[]>([]);
  const [records, setRecords] = useState<ActivityRecord[]>([]);
  const [totals, setTotals] = useState<Totals>(emptyTotals);

  useEffect(() => {
    const source = new EventSource('/api/events');
    source.onopen = () => setConnected(true);
    source.onerror = () => setConnected(false);
    source.addEventListener('status', (e) => setStatus(JSON.parse((e as MessageEvent).data)));

    // Quick Entry needs just the model list while it stays in the background.
    if (statusOnly) return () => source.close();

    let cancelled = false;
    api
      .activity()
      .then((a) => {
        if (cancelled) return;
        setRecords((current) => merge(current, a.records));
        setTotals(a.totals);
      })
      .catch(() => {});

    source.addEventListener('models', (e) => setModels(JSON.parse((e as MessageEvent).data) ?? []));
    // Today's usage after each finished request, and view changes asked for
    // by the menu bar popover, go to whoever listens.
    source.addEventListener('usage', (e) => {
      const rows = JSON.parse((e as MessageEvent).data) as UsageRow[];
      window.dispatchEvent(new CustomEvent<UsageRow[]>('wingman:usage', { detail: rows }));
    });
    source.addEventListener('navigate', (e) => {
      const view = JSON.parse((e as MessageEvent).data) as View;
      window.dispatchEvent(new CustomEvent<View>('wingman:navigate', { detail: view }));
    });

    source.addEventListener('record', (e) => {
      const { record, totals } = JSON.parse((e as MessageEvent).data) as { record: ActivityRecord; totals: Totals };
      setRecords((current) => merge(current, [record]));
      setTotals(totals);
    });

    return () => {
      cancelled = true;
      source.close();
    };
  }, [statusOnly]);

  const clear = async () => {
    await api.clearActivity();
    setRecords([]);
    setTotals(emptyTotals);
  };

  return { connected, status, models, records, totals, clear };
}

/** Upserts records by ID, newest first. */
function merge(current: ActivityRecord[], updates: ActivityRecord[]): ActivityRecord[] {
  const byId = new Map(current.map((r) => [r.id, r]));
  for (const r of updates) byId.set(r.id, r);
  return [...byId.values()].sort((a, b) => b.id - a.id).slice(0, LIMIT);
}

/** Re-renders every interval, for countdowns and relative times. */
export function useNow(interval = 1000): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), interval);
    return () => clearInterval(id);
  }, [interval]);
  return now;
}
