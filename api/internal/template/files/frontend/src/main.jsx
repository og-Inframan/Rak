import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { BrowserRouter } from 'react-router-dom';
import App, { AppProviders } from './App.jsx';
import { ROUTER_FUTURE } from './app.js';
import './theme.css';
import './styles.css';

createRoot(document.getElementById('root')).render(
  <StrictMode>
    <AppProviders>
      <BrowserRouter future={ROUTER_FUTURE}>
        <App />
      </BrowserRouter>
    </AppProviders>
  </StrictMode>,
);
