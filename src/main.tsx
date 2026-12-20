import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { App } from './App';
import { ChatWindow } from './views/ChatView';
import { TrayView } from './views/TrayView';
import './index.css';

// The menu bar popover loads the same page with ?tray, a chat window with
// ?view=chat.
const params = new URLSearchParams(location.search);
const tray = params.has('tray');
const chat = params.get('view') === 'chat';
if (tray) {
  const platform = (window as { shell?: { platform?: string } }).shell?.platform;
  document.documentElement.dataset.tray = platform ?? 'web';
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>{tray ? <TrayView /> : chat ? <ChatWindow /> : <App />}</StrictMode>,
);
