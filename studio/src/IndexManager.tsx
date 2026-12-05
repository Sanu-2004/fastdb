import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { api, apiMessage, StudioApiError } from "./api.ts";
import type { CollectionIndex, Database, IndexDefinition, MaintenanceJob } from "./api.ts";
import { Dialog } from "./Dialog.tsx";

const states = {
  queued: "Queued", running: "Running", succeeded: "Succeeded", failed: "Failed", canceled: "Canceled",
} as const;

function running(job?: MaintenanceJob): boolean {
  return job?.state === "queued" || job?.state === "running";
}

function draftIndex(): IndexDefinition {
  return { name: "", unique: false, fields: [{ field: "", direction: "asc" }] };
}

export function IndexManager({ database, collection, bearer, manageable, dismiss }: {
  database: Database; collection: { name: string; id: string }; bearer: string; manageable: boolean; dismiss: () => void;
}) {
  const name = collection.name;
  const [indexes, setIndexes] = useState<CollectionIndex[]>();
  const [incarnation, setIncarnation] = useState<string>();
  const [revision, setRevision] = useState(0);
  const [draft, setDraft] = useState<IndexDefinition>();
  const [drop, setDrop] = useState<CollectionIndex>();
  const [job, setJob] = useState<MaintenanceJob>();
  const [track, setTrack] = useState("");
  const [statusMessage, setStatusMessage] = useState("");
  const [pollRun, setPollRun] = useState(0);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const mutation = useRef<AbortController | null>(null);
  const active = running(job);
  const jobID = job?.id;

  useEffect(() => () => mutation.current?.abort(), []);
  useEffect(() => {
    const request = new AbortController();
    void api.listIndexes(database, name, bearer, request.signal).then((current) => {
      if (!request.signal.aborted) {
        setIndexes(current.indexes);
        setIncarnation(current.incarnation);
      }
    }, (error: unknown) => {
      if (!request.signal.aborted) setError(apiMessage(error));
    });
    return () => request.abort();
  }, [database, name, bearer, revision]);

  useEffect(() => {
    if (!jobID || !active) return;
    const request = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    let remaining = 60;
    async function poll() {
      try {
        const current = await api.getJob(jobID!, bearer, request.signal);
        if (request.signal.aborted) return;
        setJob(current);
        if (current.state === "succeeded") {
          setIndexes(undefined);
          setRevision((value) => value + 1);
          if (current.operation === "create_index") setDraft(undefined);
        }
        if (running(current)) {
          if (--remaining > 0) timer = setTimeout(() => void poll(), 500);
          else setStatusMessage("Automatic refresh paused. Refresh the job to resume.");
        }
      } catch (error) {
        if (!request.signal.aborted) setStatusMessage(apiMessage(error));
      }
    }
    void poll();
    return () => { request.abort(); clearTimeout(timer); };
  }, [jobID, active, bearer, pollRun]);

  async function act(work: (signal: AbortSignal) => Promise<void>) {
    if (!manageable || busy) return;
    const request = new AbortController();
    mutation.current = request;
    setError("");
    setStatusMessage("");
    setBusy(true);
    try {
      await work(request.signal);
    } catch (error) {
      if (!request.signal.aborted) {
        setError(error instanceof StudioApiError && error.code === "conflict"
          ? "The index or collection changed. Refresh the indexes and try again." : apiMessage(error));
      }
    } finally {
      if (!request.signal.aborted) setBusy(false);
    }
  }

  function reload() {
    setError("");
    setIndexes(undefined);
    setRevision((value) => value + 1);
  }

  function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!draft || active || !indexes || !incarnation) return;
    if (!/^[a-z0-9][a-z0-9_-]{0,62}$/.test(draft.name) || draft.fields.some((field) => !field.field.startsWith("/"))) {
      setError("Enter an index name and a JSON Pointer for each field.");
      return;
    }
    void act(async (signal) => {
      const queued = await api.createIndexJob(database, collection, draft, bearer, signal, incarnation);
      if (!signal.aborted) setJob(queued);
    });
  }

  function rebuild(id: string) {
    void act(async (signal) => {
      const queued = await api.rebuildIndexJob(database, collection, id, bearer, signal);
      if (!signal.aborted) setJob(queued);
    });
  }

  function remove() {
    if (!drop) return;
    void act(async (signal) => {
      await api.dropIndex(database, name, drop.id, bearer, signal);
      if (!signal.aborted) {
        setDrop(undefined);
        reload();
      }
    });
  }

  function trackJob(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!/^[a-f0-9]{32}$/.test(track)) {
      setError("Enter a valid FastDB job ID.");
      return;
    }
    void act(async (signal) => {
      const current = await api.getJob(track, bearer, signal);
      if (signal.aborted) return;
      if (current.database !== database.name || current.collection !== name ||
          (current.operation !== "create_index" && current.operation !== "rebuild_index")) {
        setError("That job does not belong to this collection.");
        return;
      }
      setJob(current);
      if (current.state === "succeeded") reload();
      else setPollRun((value) => value + 1);
    });
  }

  const locked = busy || active;
  return <Dialog title={`Indexes for ${name}`} busy={busy} dismiss={dismiss}>
    <div className="dialog-form">
      {!indexes && !error && <p role="status">Loading indexes…</p>}
      {indexes?.length === 0 && <p>No indexes in this collection.</p>}
      {!!indexes?.length && <div className="table-wrap" tabIndex={0} role="region" aria-label="Published indexes">
        <table>
          <thead><tr><th scope="col">Index</th><th scope="col">Fields</th><th scope="col">Unique</th>
            {manageable && <th scope="col">Actions</th>}</tr></thead>
          <tbody>{indexes.map((index) => <tr key={index.id}>
            <th scope="row">{index.name}</th>
            <td>{index.fields.map((field) => <div key={field.field}><code>{field.field}</code> · {field.direction}</div>)}</td>
            <td>{index.unique ? "Yes" : "No"}</td>
            {manageable && <td><div className="form-actions">
              <button className="secondary" disabled={locked} onClick={() => rebuild(index.id)}>Rebuild</button>
              <button className="danger" disabled={locked} onClick={() => setDrop(index)}>Drop</button>
            </div></td>}
          </tr>)}</tbody>
        </table>
      </div>}
      {drop && <div className="form-fields">
        <p>Drop index {drop.name}?</p>
        <div className="form-actions">
          <button className="danger" disabled={locked} onClick={remove}>Confirm drop</button>
          <button className="secondary" disabled={busy} onClick={() => setDrop(undefined)}>Cancel drop</button>
        </div>
      </div>}
      {draft && manageable && <form className="form-fields" onSubmit={create}>
        <label>Index name<input value={draft.name} maxLength={63} disabled={locked} required
          onChange={(event) => setDraft({ ...draft, name: event.target.value })} /></label>
        {draft.fields.map((field, i) => <div key={i} className="form-fields">
          <label>Field {i + 1} pointer<input value={field.field} disabled={locked} required
            onChange={(event) => setDraft({ ...draft, fields: draft.fields.map((item, index) =>
              index === i ? { ...item, field: event.target.value } : item) })} /></label>
          <label>Field {i + 1} order<select value={field.direction} disabled={locked}
            onChange={(event) => setDraft({ ...draft, fields: draft.fields.map((item, index) =>
              index === i ? { ...item, direction: event.target.value as "asc" | "desc" } : item) })}>
            <option value="asc">Ascending</option><option value="desc">Descending</option>
          </select></label>
        </div>)}
        <label className="schema-confirm"><input type="checkbox" checked={draft.unique} disabled={locked}
          onChange={(event) => setDraft({ ...draft, unique: event.target.checked })} />Unique values</label>
        <div className="form-actions">
          <button type="button" className="secondary" disabled={locked || draft.fields.length >= 4}
            onClick={() => setDraft({ ...draft, fields: [...draft.fields, { field: "", direction: "asc" }] })}>Add field</button>
          {draft.fields.length > 1 && <button type="button" className="secondary" disabled={locked}
            onClick={() => setDraft({ ...draft, fields: draft.fields.slice(0, -1) })}>Remove last field</button>}
          <button type="button" className="secondary" disabled={locked} onClick={() => setDraft(undefined)}>Cancel creation</button>
          <button disabled={locked || !indexes}>Create index</button>
        </div>
      </form>}
      {job && <section className="form-fields" aria-label="Index job">
        <dl className="key-metadata">
          <div><dt>Operation</dt><dd>{job.operation === "create_index" ? "Create index" : "Rebuild index"}</dd></div>
          <div><dt>State</dt><dd role="status">{states[job.state]}</dd></div>
          <div><dt>Job ID</dt><dd><code>{job.id}</code></dd></div>
          {job.resource_id && <div><dt>Index ID</dt><dd><code>{job.resource_id}</code></dd></div>}
          {job.error_code && <div><dt>Error code</dt><dd><code>{job.error_code}</code></dd></div>}
        </dl>
        {statusMessage && <p role="status">{statusMessage}</p>}
        <div className="form-actions">
          {active && statusMessage && <button className="secondary" disabled={busy}
            onClick={() => { setStatusMessage(""); setPollRun((value) => value + 1); }}>Refresh job</button>}
          {manageable && job.state === "queued" && <button className="secondary" disabled={busy}
            onClick={() => void act(async (signal) => {
              await api.cancelJob(job.id, bearer, signal);
              if (!signal.aborted) setPollRun((value) => value + 1);
            })}>Cancel queued job</button>}
        </div>
      </section>}
      {manageable && !active && <form className="form-fields" onSubmit={trackJob}>
        <label>Track job ID<input value={track} maxLength={32} disabled={busy} onChange={(event) => setTrack(event.target.value)} /></label>
        <div className="form-actions"><button className="secondary" disabled={busy || !track}>Track job</button></div>
      </form>}
      {error && <p className="error" role="alert">{error}</p>}
      <div className="form-actions">
        <button className="secondary" disabled={busy} onClick={dismiss}>Close</button>
        <button className="secondary" disabled={locked} onClick={reload}>Refresh indexes</button>
        {manageable && !draft && <button disabled={locked || !indexes} onClick={() => setDraft(draftIndex())}>New index</button>}
      </div>
    </div>
  </Dialog>;
}
