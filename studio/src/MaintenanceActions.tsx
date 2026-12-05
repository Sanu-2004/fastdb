import { useEffect, useRef, useState } from "react";
import { api, apiMessage } from "./api.ts";
import type { Database, MaintenanceJob, StorageMaintenance } from "./api.ts";
import { Dialog } from "./Dialog.tsx";

const actions = {
  flush: { label: "Flush", summary: "Write the current LSM memtable to an SSTable." },
  compact: { label: "Compact", summary: "Merge eligible LSM files under the configured compaction policy." },
  checkpoint: { label: "Checkpoint", summary: "Publish a durable checkpoint for the current in-memory records." },
} as const;

const states = {
  queued: "Queued", running: "Running", succeeded: "Succeeded", failed: "Failed", canceled: "Canceled",
} as const;

export function MaintenanceActions({ database, bearer }: { database: Database; bearer: string }) {
  const options: StorageMaintenance[] = database.mode === "lsm" ? ["flush", "compact"] : ["checkpoint"];
  const [action, setAction] = useState<StorageMaintenance>();
  const [job, setJob] = useState<MaintenanceJob>();
  const [error, setError] = useState("");
  const [pollStatus, setPollStatus] = useState("");
  const [pollAttempt, setPollAttempt] = useState(0);
  const [busy, setBusy] = useState(false);
  const submission = useRef<AbortController | null>(null);
  const active = job?.state === "queued" || job?.state === "running";
  const id = job?.id;

  useEffect(() => () => submission.current?.abort(), []);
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

  async function confirm(operation: StorageMaintenance) {
    if (submission.current || active) return;
    const request = new AbortController();
    submission.current = request;
    setBusy(true);
    setError("");
    setPollStatus("");
    try {
      const accepted = await api.queueStorageMaintenance(database, operation, bearer, request.signal);
      if (!request.signal.aborted) {
        setJob(accepted);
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
      )}</div>
    </div>
    {job && !busy && <section className="configuration-actions" aria-label="Maintenance job">
      <dl className="key-metadata">
        <div><dt>Operation</dt><dd>{job.operation}</dd></div>
        <div><dt>State</dt><dd role="status">{states[job.state]}</dd></div>
        <div><dt>Job ID</dt><dd><code aria-label="Job ID">{job.id}</code></dd></div>
        {job.error_code && <div><dt>Error code</dt><dd><code>{job.error_code}</code></dd></div>}
      </dl>
      {pollStatus && <div className="form-actions">
        <p role="status">{pollStatus}</p>
        {active && <button className="secondary" onClick={() => {
          setPollStatus(""); setPollAttempt((attempt) => attempt + 1);
        }}>Refresh job</button>}
      </div>}
    </section>}
    {action && <Dialog title={`${actions[action].label} ${database.name}`} busy={busy} dismiss={() => setAction(undefined)}>
      <form className="dialog-form" onSubmit={(event) => { event.preventDefault(); void confirm(action); }}>
        <p>{actions[action].summary}</p>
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
