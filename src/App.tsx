import { useEffect, useState, type ReactNode } from 'react';
import { Activity, Boxes, Monitor } from 'lucide-react';
import { api, type Info, type View } from './api';
import { useLive, useViewCommand } from './live';
import { platform } from './quickEntry';
import { DesktopView } from './views/DesktopView';
import { GeneralView } from './views/GeneralView';
import { ModelsView } from './views/ModelsView';

function isView(v: unknown): v is View {
  return v === 'general' || v === 'models' || (v === 'desktop' && !!platform);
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
  useViewCommand(setView);

  useEffect(() => {
    // The tray or a chat can ask an open Settings window to switch views.
    const onNavigate = (e: Event) => {
      const v = (e as CustomEvent<View>).detail;
      if (isView(v)) setView(v);
    };
    window.addEventListener('wingman:navigate', onNavigate);
    return () => window.removeEventListener('wingman:navigate', onNavigate);
  }, []);

  const { status } = live;

  return (
    <div className="flex h-full">
      <aside className="sidebar w-48 shrink-0 border-r border-border-subtle">
        <div className="sidebar-titlebar">
          <span className="sidebar-title">Wingman</span>
        </div>

        <nav className="flex flex-col gap-0.5 px-2">
          <NavItem view="general" current={view} onSelect={setView} icon={<Activity />}>
            General
          </NavItem>
          <NavItem view="models" current={view} onSelect={setView} icon={<Boxes />}>
            Models
          </NavItem>
          {platform && (
            <NavItem view="desktop" current={view} onSelect={setView} icon={<Monitor />}>
              Desktop
            </NavItem>
          )}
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
        {view === 'desktop' && platform ? (
          <DesktopView />
        ) : view === 'models' ? (
          <ModelsView info={info} live={live} />
        ) : (
          <GeneralView live={live} info={info} onSaved={loadInfo} />
        )}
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
