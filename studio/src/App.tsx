import { useCallback, useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { createApi, StudioApiError } from "./api.ts";
import type { Database, StorageMode } from "./api.ts";

const api = createApi();
const labels: Record<StorageMode, string> = {
  lsm: "LSM",
  memory: "Memory",
  memory_persistent: "Persistent memory",
};

type Theme = "system" | "light" | "dark";
type View = { kind: "loading" | "sign-in" } | { kind: "error"; message: string } | { kind: "ready"; databases: Database[] };
const themeKey = "fastdb-studio-theme";

function initialTheme(): Theme {
  try {
    const stored = localStorage.getItem(themeKey);
    if (stored === "light" || stored === "dark") return stored;
  } catch {
    // The preference is optional when browser storage is unavailable.
  }
  return "system";
}

export function App() {
  const [theme, setTheme] = useState<Theme>(initialTheme);
  const [key, setKey] = useState("");
  const [draft, setDraft] = useState("");
  const [readiness, setReadiness] = useState<"Checking" | "Ready" | "Unavailable">("Checking");
  const [view, setView] = useState<View>({ kind: "loading" });
  const pending = useRef<AbortController | null>(null);

  const refresh = useCallback(async (bearer: string) => {
    pending.current?.abort();
    const request = new AbortController();
    pending.current = request;
    setView({ kind: "loading" });
    setReadiness("Checking");
    void api.checkReadiness(request.signal).then(
      () => { if (!request.signal.aborted) setReadiness("Ready"); },
      () => { if (!request.signal.aborted) setReadiness("Unavailable"); },
    );

    try {
      const databases = await api.listDatabases(bearer, request.signal);
      if (!request.signal.aborted) setView({ kind: "ready", databases });
    } catch (error) {
      if (request.signal.aborted) return;
      if (error instanceof StudioApiError && error.status === 401) {
        setKey("");
        setView({ kind: "sign-in" });
      } else {
        setView({
          kind: "error",
          message: error instanceof StudioApiError ? error.message : "Could not reach the FastDB API.",
        });
      }
    }
  }, []);

  useEffect(() => {
    void refresh("");
    return () => pending.current?.abort();
  }, [refresh]);

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    try {
      localStorage.setItem(themeKey, theme);
    } catch {
      // The selected theme still applies for this page.
    }
  }, [theme]);

  function connect(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const bearer = draft.trim();
    setKey(bearer);
    setDraft("");
    void refresh(bearer);
  }

  function disconnect() {
    setKey("");
    setDraft("");
    void refresh("");
  }

  return <div className="layout">
    <a className="skip" href="#main">Skip to content</a>
    <aside className="sidebar">
      <div className="branding">
        <span className="mark" aria-hidden="true"><span /><span /><span /></span>
        <div><strong>FastDB</strong><span>Studio</span></div>
      </div>
      <nav aria-label="Workspace">
        <a href="#main" aria-current="page">Databases</a>
        <a href="/docs">API reference <span aria-hidden="true">↗</span></a>
      </nav>
      <div className="server-status" role="status">
        <span className="indicator" data-state={readiness.toLowerCase()} aria-hidden="true" />
        <span>Server <strong>{readiness.toLowerCase()}</strong></span>
      </div>
    </aside>

    <main id="main" tabIndex={-1}>
      <header className="page-header">
        <div>
          <h1>Databases</h1>
          <p>Registrations visible to your current connection.</p>
        </div>
        <label className="theme">Theme
          <select value={theme} onChange={(event) => setTheme(event.currentTarget.value as Theme)}>
            <option value="system">System</option>
            <option value="light">Light</option>
            <option value="dark">Dark</option>
          </select>
        </label>
      </header>

      <section className="panel connection" aria-labelledby="connection-title">
        <div>
          <h2 id="connection-title">API connection</h2>
          <p>Use a server or database-scoped bearer key.</p>
        </div>
        {key ? <button className="secondary" onClick={disconnect}>Disconnect</button> :
          <form onSubmit={connect} autoComplete="off">
            <label className="sr-only" htmlFor="bearer">Bearer key</label>
            <input id="bearer" type="password" autoComplete="off" spellCheck={false} placeholder="Bearer key"
              value={draft} onChange={(event) => setDraft(event.currentTarget.value)} />
            <button type="submit">Connect</button>
          </form>}
      </section>

      <section className="panel registry" aria-labelledby="registry-title" aria-busy={view.kind === "loading"}>
        <div className="panel-heading">
          <h2 id="registry-title">Registry {view.kind === "ready" && <span className="count">{view.databases.length}</span>}</h2>
          <button className="secondary" disabled={view.kind === "loading"} onClick={() => void refresh(key)}>Refresh</button>
        </div>
        {view.kind === "loading" && <p className="empty" role="status">Loading databases…</p>}
        {view.kind === "sign-in" && <p className="empty" role="status">Enter a valid bearer key to view databases.</p>}
        {view.kind === "error" && <p className="empty error" role="alert">{view.message}</p>}
        {view.kind === "ready" && (view.databases.length === 0
          ? <p className="empty" role="status">No databases are visible to this connection.</p>
          : <DatabaseTable databases={view.databases} />)}
      </section>
    </main>
  </div>;
}

function DatabaseTable({ databases }: { databases: Database[] }) {
  return <div className="table-wrap" tabIndex={0} role="region" aria-label="Database registrations">
    <table>
      <thead><tr><th scope="col">Name</th><th scope="col">Storage mode</th><th scope="col">Registry state</th></tr></thead>
      <tbody>
        {databases.map((database) => <tr key={database.id}>
          <th scope="row">{database.name}</th>
          <td>{labels[database.mode]}</td>
          <td><span className="state">{database.state}</span></td>
        </tr>)}
      </tbody>
    </table>
  </div>;
}
