import { useEffect, useRef, useState } from "react";
import { api, apiMessage } from "./api.ts";
import type { Backup, Database, MaintenanceJob, StorageMaintenance } from "./api.ts";
import { Dialog } from "./Dialog.tsx";

const actions = {
  flush: { label: "Flush", summary: "Write the current LSM memtable to an SSTable." },
  compact: { label: "Compact", summary: "Merge eligible LSM files under the configured compaction policy." },
  checkpoint: { label: "Checkpoint", summary: "Publish a durable checkpoint for the current in-memory records." },
  backup: { label: "Create backup", summary: "Capture a durable backup of this database on the server." },
} as const;
type Action = StorageMaintenance | "backup" | "restore";

const states = {
  queued: "Queued", running: "Running", succeeded: "Succeeded", failed: "Failed", canceled: "Canceled",
} as const;

export function MaintenanceActions({ database, bearer, open, serverAdmin, restored }: {
  database: Database; bearer: string; open: boolean; serverAdmin: boolean; restored: (database: Database) => void;
}) {
  const options: Exclude<Action, "restore">[] = !open ? [] :
    database.mode === "lsm" ? ["flush", "compact", "backup"] : ["checkpoint", "backup"];
  const [action, setAction] = useState<Action>();
  const [selectedBackup, setSelectedBackup] = useState<Backup>();
  const [destination, setDestination] = useState("");
  const [browse, setBrowse] = useState(false);
  const [backups, setBackups] = useState<Backup[]>();
  const [backupError, setBackupError] = useState("");
  const [backupAttempt, setBackupAttempt] = useState(0);
  const [job, setJob] = useState<MaintenanceJob>();
  const [error, setError] = useState("");
  const [pollStatus, setPollStatus] = useState("");
  const [pollAttempt, setPollAttempt] = useState(0);
  const [busy, setBusy] = useState(false);
  const submission = useRef<AbortController | null>(null);
  const active = job?.state === "queued" || job?.state === "running";
  const id = job?.id;
  const completedBackup = job?.operation === "backup" && job.state === "succeeded" ? job.id : undefined;
  const backupPending = job?.operation === "backup" && active;
  const restoredID = job?.operation === "restore" && job.state === "succeeded" ? job.resource_id : undefined;
  const restoredName = restoredID ? job?.database : undefined;

  useEffect(() => () => submission.current?.abort(), []);
  useEffect(() => {
    if (!browse || backupPending) return;
    const request = new AbortController();
    void api.listBackups(database, bearer, request.signal).then(
      (catalog) => { if (!request.signal.aborted) { setBackups(catalog); setBackupError(""); } },
      (error: unknown) => { if (!request.signal.aborted) setBackupError(apiMessage(error)); },
    );
    return () => request.abort();
  }, [database, bearer, browse, backupAttempt, completedBackup, backupPending]);
  useEffect(() => {
    if (!restoredName || !restoredID) return;
    const request = new AbortController();
    void api.getDatabase(restoredName, bearer, request.signal).then(
      (entry) => {
        if (request.signal.aborted) return;
        if (entry.id === restoredID) restored(entry);
        else setPollStatus("The restored database has changed. Refresh the registry.");
      },
      () => { if (!request.signal.aborted) setPollStatus("Refresh the registry to view the restored database."); },
    );
    return () => request.abort();
  }, [restoredID, restoredName, bearer, restored]);
  useEffect(() => {
    if (!id || !active) return;
    const request = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    let attempts = 60;
    async function read(jobID: string) {
      try {
        const current = await api.getJob(jobID, bearer, request.signal);
        if (request.signal.aborted) return;
        setJob(current);
        if (current.state === "queued" || current.state === "running") {
          if (--attempts > 0) timer = setTimeout(() => void read(jobID), 500);
          else setPollStatus("Automatic refresh paused.");
        }
      } catch (error) {
        if (!request.signal.aborted) setPollStatus(apiMessage(error));
      }
    }
    void read(id);
    return () => { request.abort(); clearTimeout(timer); };
  }, [id, active, bearer, pollAttempt]);

  async function confirm(operation: Action) {
    if (submission.current || active || (operation === "restore" && (!serverAdmin || !selectedBackup))) return;
    if (operation === "restore" && !/^[a-z0-9][a-z0-9_-]{0,62}$/.test(destination)) {
      setError("Enter a valid new database name.");
      return;
    }
    const request = new AbortController();
    submission.current = request;
    setBusy(true);
    setError("");
    setPollStatus("");
    try {
      const accepted = operation === "restore" ? await api.queueRestore(selectedBackup!.id, destination, bearer, request.signal)
        : operation === "backup" ? await api.queueBackup(database, bearer, request.signal)
        : await api.queueStorageMaintenance(database, operation, bearer, request.signal);
      if (!request.signal.aborted) {
        setJob(accepted);
        if (operation === "backup") setBrowse(true);
        setAction(undefined);
      }
    } catch (error) {
      if (!request.signal.aborted) setError(apiMessage(error));
    } finally {
      submission.current = null;
      if (!request.signal.aborted) setBusy(false);
    }
  }

  return <section className="panel" aria-labelledby="maintenance-title">
    <div className="panel-heading"><h2 id="maintenance-title">Maintenance</h2>
      <div className="form-actions">{options.map((operation) =>
        <button className="secondary" key={operation} disabled={busy || active} onClick={() => {
          setError(""); setAction(operation);
        }}>{actions[operation].label}</button>
      )}
      <button className="secondary" disabled={busy || (active && job?.operation === "backup")}
        onClick={() => { setBrowse(true); setBackupAttempt((value) => value + 1); }}>
        {browse ? "Refresh backups" : "Browse backups"}
      </button></div>
    </div>
    {browse && <section className="configuration-actions" aria-label="Backups">
      {backupError && <p className="error" role="alert">{backupError}</p>}
      {!backups && !backupError && <p role="status">Loading backups…</p>}
      {backups?.length === 0 && <p>No backups for this database.</p>}
      {!!backups?.length && <div className="table-wrap" tabIndex={0} role="region" aria-label="Backup catalog">
        <table><thead><tr><th scope="col">Backup ID</th><th scope="col">Revision</th><th scope="col">Bytes</th>
          {serverAdmin && <th scope="col">Actions</th>}</tr></thead>
          <tbody>{backups.map((backup) => <tr key={backup.id}>
            <th scope="row"><code>{backup.id}</code></th><td>{backup.revision}</td><td>{backup.bytes}</td>
            {serverAdmin && <td><button className="secondary" disabled={busy || active} onClick={() => {
              setSelectedBackup(backup); setDestination(""); setError(""); setAction("restore");
            }}>Restore</button></td>}
          </tr>)}</tbody>
        </table>
      </div>}
    </section>}
    {job && !busy && <section className="configuration-actions" aria-label="Maintenance job">
      <dl className="key-metadata">
        <div><dt>Operation</dt><dd>{job.operation}</dd></div>
        <div><dt>State</dt><dd role="status">{states[job.state]}</dd></div>
        <div><dt>Job ID</dt><dd><code aria-label="Job ID">{job.id}</code></dd></div>
        {job.resource_id && <div><dt>{job.operation === "backup" ? "Backup ID" : "Restored database ID"}</dt>
          <dd><code>{job.resource_id}</code></dd></div>}
        {job.error_code && <div><dt>Error code</dt><dd><code>{job.error_code}</code></dd></div>}
      </dl>
      {pollStatus && <div className="form-actions">
        <p role="status">{pollStatus}</p>
        {active && <button className="secondary" onClick={() => {
          setPollStatus(""); setPollAttempt((attempt) => attempt + 1);
        }}>Refresh job</button>}
      </div>}
    </section>}
    {action && <Dialog title={action === "restore" ? "Restore backup" : `${actions[action].label} ${database.name}`}
      busy={busy} dismiss={() => setAction(undefined)}>
      <form className="dialog-form" onSubmit={(event) => { event.preventDefault(); void confirm(action); }}>
        {action === "restore" ? <>
          <p>Restore backup <code>{selectedBackup?.id}</code> into a new database.</p>
          <label>New database name<input value={destination} onChange={(event) => setDestination(event.target.value)}
            disabled={busy} maxLength={63} required /></label>
        </> : <p>{actions[action].summary}</p>}
        {busy && <p role="status">Submitting maintenance job…</p>}
        {error && <p className="error" role="alert">{error}</p>}
        <div className="form-actions">
          <button type="button" className="secondary" disabled={busy} onClick={() => setAction(undefined)}>Cancel</button>
          <button disabled={busy}>Confirm {action}</button>
        </div>
      </form>
    </Dialog>}
  </section>;
}
