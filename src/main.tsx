import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { api, type QuickMessage } from './api';
import { loadPreferences } from './preferences';
import { platform } from './quickEntry';
import { QuickEntryView } from './views/QuickEntryView';
import './index.css';

// A shortcut should not wait on the charts, model management or Chat SDK.
async function page() {
  const params = new URLSearchParams(location.search);
  if (params.has('tray')) {
    document.documentElement.dataset.tray = platform ?? 'web';
    const { TrayView } = await import('./views/TrayView');
    return <TrayView />;
  }
  if (platform && params.get('view') === 'quick') return <QuickEntryView {...await loadPreferences()} />;
  if (params.get('view') === 'chat') {
    const [{ ChatWindow }, prefs] = await Promise.all([import('./views/ChatView'), loadPreferences()]);
    // Consume a one-time delivery outside React's render/effect lifecycle.
    const ticket = params.get('entry');
    let entry: QuickMessage | undefined;
    if (platform && ticket) {
      history.replaceState(null, '', '?view=chat');
      try {
        entry = await api.takeMessage(ticket);
      } catch (e) {
        return <ChatWindow {...prefs} warning={(e as Error).message} />;
      }
    }
    return <ChatWindow {...prefs} entry={entry} />;
  }
  const { App } = await import('./App');
  return <App />;
}

page().then((view) => createRoot(document.getElementById('root')!).render(<StrictMode>{view}</StrictMode>));
