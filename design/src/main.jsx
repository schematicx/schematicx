import { StrictMode, useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import './style.css';

// ?static=1 turns off animations and transitions, so screenshots are the same every time.
if (new URLSearchParams(location.search).has('static')) document.documentElement.classList.add('static');

// Every state of the design has a hash route, so tools/shoot.mjs can screenshot it: #page[/key=value...]
function useRoute() {
  const read = () => location.hash.slice(1).split('/').filter(Boolean);
  const [parts, setParts] = useState(read);
  useEffect(() => {
    const on = () => setParts(read());
    addEventListener('hashchange', on);
    return () => removeEventListener('hashchange', on);
  }, []);
  const [page = 'sample', ...rest] = parts;
  return { page, params: Object.fromEntries(rest.map(p => p.split('='))) };
}

function Sample({ params }) {
  return (
    <main className="sample">
      <h1>Schematicx</h1>
      <p>A sample page, to show the build and the screenshots work. The real design replaces it.</p>
      {params.state === 'empty' ? <p className="empty">No work items yet.</p> : (
        <ul>
          <li><b>F-1</b> Add the work item list <span>build</span></li>
          <li><b>F-2</b> Stream a run's output <span>review</span></li>
        </ul>
      )}
    </main>
  );
}

function App() {
  const { page, params } = useRoute();
  if (page === 'sample') return <Sample params={params} />;
  return <p>Unknown page: {page}</p>;
}

createRoot(document.getElementById('app')).render(<StrictMode><App /></StrictMode>);
