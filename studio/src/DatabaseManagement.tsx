import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { api, apiMessage, StudioApiError } from "./api.ts";
import type { Database, DatabaseDetails } from "./api.ts";
import { Dialog } from "./Dialog.tsx";
import { MaintenanceActions } from "./MaintenanceActions.tsx";
import { PermissionEditor } from "./PermissionEditor.tsx";
import { RawTransfer } from "./RawTransfer.tsx";

type Action = "open" | "close" | "delete";
type View = { kind: "loading" } | { kind: "error"; message: string } | { kind: "ready"; details: DatabaseDetails };
const labels = { open: "Open", close: "Close", delete: "Delete" } as const;
const numberFormat = new Intl.NumberFormat();
const format = (value: string) => numberFormat.format(BigInt(value));
const durabilities = { sync: "Synchronous", group_commit: "Group commit", interval: "Interval", async: "Asynchronous" };

export function DatabaseManagement({ database, bearer, serverAdmin, changed, deleted, restored }: {
  database: Database; bearer: string; serverAdmin: boolean; changed: () => void; deleted: () => void;
  restored: (database: Database) => void;
}) {
  const { id, name } = database;
  const [view, setView] = useState<View>({ kind: "loading" });
  const [attempt, setAttempt] = useState(0);
  const [metrics, setMetrics] = useState(false);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [action, setAction] = useState<Action | null>(null);
  const [confirmation, setConfirmation] = useState("");
  const [permissions, setPermissions] = useState(false);
  const mutation = useRef<AbortController | null>(null);

  useEffect(() => () => mutation.current?.abort(), []);
  useEffect(() => {
    const controller = new AbortController();
    void api.getDatabase(name, bearer, controller.signal).then((details) => {
      if (controller.signal.aborted) return;
      if (details.id !== id) {
        setView({ kind: "error", message: "This registration has changed. Refresh the registry to select its replacement." });
        return;
      }
      setMetrics(details.operation_metrics);
      setView({ kind: "ready", details });
    }, (error: unknown) => {
      if (!controller.signal.aborted) setView({ kind: "error", message: apiMessage(error) });
    });
    return () => controller.abort();
  }, [id, name, bearer, attempt]);

  function reload() {
    setView({ kind: "loading" });
    setAttempt((previous) => previous + 1);
  }

  function choose(next: Action | null) {
    setAction(next);
    setConfirmation("");
    setError("");
    setNotice("");
  }

  async function submit(event: FormEvent<HTMLFormElement>, operation: Action | "metrics") {
    event.preventDefault();
    if (busy || (operation === "delete" && confirmation !== name)) return;
    const request = new AbortController();
    mutation.current = request;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      if (operation === "metrics") await api.setOperationMetrics(database, metrics, bearer, request.signal);
      else await api.changeDatabase(database, operation, bearer, request.signal);
      if (request.signal.aborted) return;
      setAction(null);
      if (operation === "delete") {
        deleted();
        return;
      }
      setNotice(operation === "metrics" ? "Configuration saved." : operation === "open" ? "Database opened." : "Database closed.");
      reload();
      if (operation !== "metrics") changed();
    } catch (error) {
      if (!request.signal.aborted) {
        setError(error instanceof StudioApiError && error.code === "conflict"
          ? "This registration has changed. Refresh the registry before retrying." : apiMessage(error));
      }
    } finally {
      if (!request.signal.aborted) setBusy(false);
    }
  }

  return <><section className="panel configuration" aria-labelledby="configuration-title" aria-busy={view.kind === "loading"}>
    <div className="panel-heading">
      <h2 id="configuration-title">Configuration</h2>
      <button className="secondary" disabled={busy || view.kind === "loading"} onClick={reload}>Refresh configuration</button>
    </div>
    {view.kind === "loading" && <p className="empty" role="status">Loading configuration…</p>}
    {view.kind === "error" && <p className="empty error" role="alert">{view.message}</p>}
    {view.kind === "ready" && <>
      <dl className="dashboard-stats">
        <div><dt>Native handle</dt><dd>{view.details.open ? "Open" : "Closed"}</dd></div>
        <div><dt>Memory budget</dt><dd>{format(view.details.settings.max_memory_bytes)} B</dd></div>
        <div><dt>Maximum key</dt><dd>{format(view.details.settings.max_key_bytes)} B</dd></div>
        <div><dt>Maximum value</dt><dd>{format(view.details.settings.max_value_bytes)} B</dd></div>
        <div><dt>Batch operations</dt><dd>{format(view.details.settings.max_batch_operations)}</dd></div>
        {view.details.settings.durability && <div><dt>WAL durability</dt><dd>{durabilities[view.details.settings.durability]}</dd></div>}
        {view.details.settings.block_cache_bytes !== undefined && <div><dt>Block cache</dt><dd>{format(view.details.settings.block_cache_bytes)} B</dd></div>}
        {view.details.settings.automatic_compaction !== undefined && <div><dt>Automatic compaction</dt><dd>{view.details.settings.automatic_compaction ? "Enabled" : "Disabled"}</dd></div>}
        {view.details.settings.compaction_strategy && <div><dt>Compaction strategy</dt><dd>{view.details.settings.compaction_strategy === "leveled" ? "Leveled" : "Size-tiered"}</dd></div>}
      </dl>
      <div className="configuration-actions">
        {view.details.can_manage ? <>
          <form onSubmit={(event) => void submit(event, "metrics")}>
            <label className="check"><input type="checkbox" checked={metrics} disabled={busy || view.details.open}
              onChange={(event) => setMetrics(event.target.checked)} />Operation metrics</label>
            {view.details.open && <p>Close the database to change operation metrics.</p>}
            <button className="secondary" disabled={busy || view.details.open || view.details.operation_metrics === metrics}>Save configuration</button>
          </form>
          <div className="form-actions">
            <button className="secondary" disabled={busy} onClick={() => choose(view.details.open ? "close" : "open")}>
              {view.details.open ? "Close database" : "Open database"}
            </button>
            {serverAdmin && <button className="danger" disabled={busy} onClick={() => choose("delete")}>Delete database</button>}
            {serverAdmin && <button className="secondary" disabled={busy} onClick={() => setPermissions(true)}>Edit permissions</button>}
          </div>
        </> : <p>Operation metrics {view.details.operation_metrics ? "enabled" : "disabled"}.</p>}
        {notice && <p role="status">{notice}</p>}
        {error && !action && <p className="error" role="alert">{error}</p>}
      </div>
    </>}
    {action && <Dialog title={`${labels[action]} ${name}`} busy={busy} dismiss={() => choose(null)}>
      <form className="dialog-form" onSubmit={(event) => void submit(event, action)}>
        {action === "open" && <p>Open the native handle to make this database available for requests.</p>}
        {action === "close" && <p>{database.mode === "memory"
          ? "Closing this memory database permanently discards its records."
          : "Requests to this database will return an error until it is opened again."}</p>}
        {action === "delete" && <><p>Permanently remove this registration and its stored data.</p>
          <label>Type {name} to confirm<input value={confirmation} onChange={(event) => setConfirmation(event.target.value)} disabled={busy} /></label>
        </>}
        {error && <p className="error" role="alert">{error}</p>}
        <div className="form-actions">
          <button type="button" className="secondary" disabled={busy} onClick={() => choose(null)}>Cancel</button>
          <button className={action === "delete" ? "danger" : undefined} disabled={busy || (action === "delete" && confirmation !== name)}>
            {action === "delete" ? "Permanently delete" : `Confirm ${action}`}
          </button>
        </div>
      </form>
    </Dialog>}
  </section>
    {permissions && serverAdmin && <PermissionEditor database={database} bearer={bearer} dismiss={() => setPermissions(false)} />}
    {view.kind === "ready" && view.details.can_manage && database.mode !== "memory" &&
      <MaintenanceActions database={database} bearer={bearer} open={view.details.open} serverAdmin={serverAdmin} restored={restored} />}
    {view.kind === "ready" && view.details.open && view.details.can_manage &&
      <RawTransfer database={database} bearer={bearer} />}
  </>;
}
