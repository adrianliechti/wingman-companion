import { useEffect, useState, type ReactNode } from 'react';
import { Activity, Boxes, Settings2 } from 'lucide-react';
import { api, type Info, type View } from './api';
import { useLive } from './live';
import { ActivityView } from './views/ActivityView';
import { GeneralView } from './views/GeneralView';
import { ModelsView } from './views/ModelsView';

const views: View[] = ['general', 'models', 'activity'];

/** Native menu commands (File ▸ General / Models / Activity) and their views. */
const commands: Record<string, View> = { general: 'general', settings: 'general', models: 'models', activity: 'activity' };

function isView(v: unknown): v is View {
  return views.includes(v as View);
}

export function App() {
  const live = useLive();
  // A window opened from the menu bar names its view in ?view=.
  const [view, setView] = useState<View>(() => {
    const v = new URLSearchParams(location.search).get('view');
    return isView(v) ? v : 'general';
  });
  const [info, setInfo] = useState<Info>();

  const loadInfo = () => {
    api.info().then(setInfo).catch(() => {});
  };
  useEffect(loadInfo, []);

  useEffect(() => {
    const onCommand = (e: Event) => {
      const v = commands[(e as CustomEvent<string>).detail];
      if (v) setView(v);
    };
    // The menu bar popover asks an open window to switch views.
    const onNavigate = (e: Event) => {
      const v = (e as CustomEvent<View>).detail;
      if (isView(v)) setView(v);
    };
    window.addEventListener('shell:command', onCommand);
    window.addEventListener('wingman:navigate', onNavigate);
    return () => {
      window.removeEventListener('shell:command', onCommand);
      window.removeEventListener('wingman:navigate', onNavigate);
    };
  }, []);

  const { status } = live;

  return (
    <div className="flex h-full">
      <aside className="sidebar w-48 shrink-0 border-r border-border-subtle">
        <div className="sidebar-titlebar">
          <span className="sidebar-title">Wingman</span>
        </div>

        <nav className="flex flex-col gap-0.5 px-2">
          <NavItem view="general" current={view} onSelect={setView} icon={<Settings2 />}>
            General
          </NavItem>
          <NavItem view="models" current={view} onSelect={setView} icon={<Boxes />}>
            Models
          </NavItem>
          <NavItem view="activity" current={view} onSelect={setView} icon={<Activity />}>
            Activity
          </NavItem>
        </nav>

        <div className="mt-auto flex flex-col gap-0.5 border-t border-border-subtle px-4 py-3 text-xs">
          <div className="flex items-center gap-2">
            <span className="dot" data-state={!live.connected ? 'error' : status?.listening ? 'ok' : 'error'} />
            <span className="font-medium">
              {!live.connected ? 'Disconnected' : status?.listening ? 'Serving' : 'Not serving'}
            </span>
          </div>
          <span className="selectable truncate font-mono text-[11px] text-fg-dim" title={status?.error || status?.url}>
            {status?.listening ? status.address : status?.error || status?.address || '…'}
          </span>
        </div>
      </aside>

      <main className="flex min-w-0 flex-1 flex-col">
        {view === 'activity' && <ActivityView live={live} />}
        {view === 'models' && <ModelsView info={info} live={live} />}
        {view === 'general' && <GeneralView info={info} onSaved={loadInfo} />}
      </main>
    </div>
  );
}

function NavItem({
  view,
  current,
  onSelect,
  icon,
  children,
}: {
  view: View;
  current: View;
  onSelect: (v: View) => void;
  icon: ReactNode;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      className="sidebar-item"
      aria-current={view === current ? 'page' : undefined}
      onClick={() => onSelect(view)}
    >
      {icon}
      {children}
    </button>
  );
}
