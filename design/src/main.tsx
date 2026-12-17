import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import App from './App';
import './styles/theme.css';
import './styles/mvp-tokens.css';
import './styles/app.css';
import './styles/token.css';
import './styles/work-items.css';
import './styles/work-item.css';
import './styles/map.css';
import './styles/edit.css';
import './styles/metrics.css';

// ?static=1 adds the class "static" to <html>: no animation, transition or caret blink, for pixel diffs.
if (new URLSearchParams(window.location.search).get('static') === '1') {
  document.documentElement.classList.add('static');
}

createRoot(document.getElementById('app')!).render(
  <StrictMode>
    <App />
  </StrictMode>
);
