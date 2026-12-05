import { useCallback, useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { api, StudioApiError } from "./api.ts";
import type { Database, DatabaseStats } from "./api.ts";
import { DatabaseManagement } from "./DatabaseManagement.tsx";
import { DatabaseWizard, modes } from "./DatabaseWizard.tsx";
import { KeyExplorer } from "./KeyExplorer.tsx";
import { CollectionExplorer } from "./CollectionExplorer.tsx";
import { StorageCatalog } from "./StorageCatalog.tsx";

type Theme = "system" | "light" | "dark";
type View = { kind: "loading" | "sign-in" } | { kind: "error"; message: string } | { kind: "ready"; databases: Database[] };
type StatsView = { kind: "loading" } | { kind: "error"; message: string } | { kind: "ready"; stats: DatabaseStats };
const themeKey = "fastdb-studio-theme";
const formatCounter = new Intl.NumberFormat();
const counters: { field: keyof DatabaseStats; label: string; unit?: string }[] = [
  { field: "revision", label: "Revision" },
  { field: "record_count", label: "Memtable records" },
  { field: "memory_bytes", label: "Engine memory", unit: " B" },
  { field: "open_iterators", label: "Open iterators" },
  { field: "iterator_bytes", label: "Iterator memory", unit: " B" },
];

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
  const [selectedID, setSelectedID] = useState<string | null>(null);
  const [serverAdmin, setServerAdmin] = useState(false);
  const [creating, setCreating] = useState(false);
  const [statsVersion, setStatsVersion] = useState(0);
  const pending = useRef<AbortController | null>(null);
  const selected = view.kind === "ready" ? view.databases.find((db) => db.id === selectedID) : undefined;
  const addRestored = useCallback((database: Database) => {
    setView((current) => {
      if (current.kind !== "ready") return current;
      const databases = [...current.databases.filter((entry) => entry.name !== database.name), database];
      databases.sort((a, b) => a.name.localeCompare(b.name));
      return { kind: "ready", databases };
    });
  }, []);

  const refresh = useCallback(async (bearer: string) => {
    pending.current?.abort();
    const request = new AbortController();
    pending.current = request;
    setView({ kind: "loading" });
    setServerAdmin(false);
    setReadiness("Checking");
    void api.checkReadiness(request.signal).then(
      () => { if (!request.signal.aborted) setReadiness("Ready"); },
      () => { if (!request.signal.aborted) setReadiness("Unavailable"); },
    );

    try {
      const databases = await api.listDatabases(bearer, request.signal);
      if (request.signal.aborted) return;
      setView({ kind: "ready", databases });
      void api.isServerAdmin(bearer, request.signal).then(
        (admin) => { if (!request.signal.aborted) setServerAdmin(admin); },
        () => { if (!request.signal.aborted) setServerAdmin(false); },
      );
    } catch (error) {
      if (request.signal.aborted) return;
      if (error instanceof StudioApiError && error.status === 401) {
        setKey("");
        setSelectedID(null);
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
    setSelectedID(null);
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
          <div className="form-actions">
            <button className="secondary" disabled={view.kind === "loading"} onClick={() => void refresh(key)}>Refresh</button>
            {serverAdmin && <button onClick={() => setCreating(true)}>New database</button>}
          </div>
        </div>
        {view.kind === "loading" && <p className="empty" role="status">Loading databases…</p>}
        {view.kind === "sign-in" && <p className="empty" role="status">Enter a valid bearer key to view databases.</p>}
        {view.kind === "error" && <p className="empty error" role="alert">{view.message}</p>}
        {view.kind === "ready" && (view.databases.length === 0
          ? <p className="empty" role="status">No databases are visible to this connection.</p>
          : <DatabaseTable databases={view.databases} selectedID={selectedID} select={setSelectedID} />)}
      </section>
      {creating && serverAdmin && <DatabaseWizard bearer={key} dismiss={() => setCreating(false)} created={(database) => {
        setCreating(false);
        setSelectedID(database.id);
        void refresh(key);
      }} />}
      {selected && <>
        <DatabaseDashboard key={`${selected.id}-${statsVersion}`} name={selected.name} bearer={key} />
        <DatabaseManagement key={selected.id} database={selected} bearer={key} serverAdmin={serverAdmin} restored={addRestored}
          changed={() => setStatsVersion((previous) => previous + 1)} deleted={() => {
            setSelectedID(null);
            void refresh(key);
          }} />
        <StorageCatalog key={`storage-${selected.id}-${statsVersion}`} database={selected} bearer={key} />
        <KeyExplorer key={`keys-${selected.id}-${statsVersion}`} database={selected} bearer={key} />
        <CollectionExplorer key={`collections-${selected.id}-${statsVersion}`} database={selected} bearer={key} />
      </>}
    </main>
  </div>;
}

function DatabaseTable({ databases, selectedID, select }: {
  databases: Database[]; selectedID: string | null; select: (id: string) => void;
}) {
  return <div className="table-wrap" tabIndex={0} role="region" aria-label="Database registrations">
    <table>
      <thead><tr><th scope="col">Name</th><th scope="col">Storage mode</th><th scope="col">Registry state</th></tr></thead>
      <tbody>
        {databases.map((database) => <tr key={database.id}>
          <th scope="row">
            <button className="database-link" aria-pressed={database.id === selectedID} onClick={() => select(database.id)}>
              {database.name}
            </button>
          </th>
          <td>{modes[database.mode].label}</td>
          <td><span className="state">{database.state}</span></td>
        </tr>)}
      </tbody>
    </table>
  </div>;
}

function DatabaseDashboard({ name, bearer }: { name: string; bearer: string }) {
  const [view, setView] = useState<StatsView>({ kind: "loading" });
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    const request = new AbortController();
    void api.getDatabaseStats(name, bearer, request.signal).then(
      (stats) => { if (!request.signal.aborted) setView({ kind: "ready", stats }); },
      (error: unknown) => {
        if (request.signal.aborted) return;
        let message = "Could not reach the FastDB API.";
        if (error instanceof StudioApiError) {
          message = error.code === "closed" ? "This database is closed." : error.message;
        }
        setView({ kind: "error", message });
      },
    );
    return () => request.abort();
  }, [name, bearer, attempt]);

  function refresh() {
    setView({ kind: "loading" });
    setAttempt((previous) => previous + 1);
  }

  return <section className="panel dashboard" aria-labelledby="dashboard-title" aria-busy={view.kind === "loading"}>
    <div className="panel-heading">
      <h2 id="dashboard-title">{name} overview</h2>
      <button className="secondary" disabled={view.kind === "loading"} onClick={refresh}>Refresh stats</button>
    </div>
    {view.kind === "loading" && <p className="empty" role="status">Loading database stats…</p>}
    {view.kind === "error" && <p className="empty error" role="alert">{view.message}</p>}
    {view.kind === "ready" && <dl className="dashboard-stats">
      {counters.map(({ field, label, unit }) => <div key={field}>
        <dt>{label}</dt>
        <dd>{formatCounter.format(BigInt(view.stats[field]))}{unit}</dd>
      </div>)}
    </dl>}
  </section>;
}
