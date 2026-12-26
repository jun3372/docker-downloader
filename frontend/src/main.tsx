import React from 'react';
import ReactDOM from 'react-dom/client';
import App from './App';
import { PrefsProvider } from './i18n';
import './style.css';

ReactDOM.createRoot(document.getElementById('root') as HTMLElement).render(
  <React.StrictMode>
    <PrefsProvider>
      <App />
    </PrefsProvider>
  </React.StrictMode>,
);
