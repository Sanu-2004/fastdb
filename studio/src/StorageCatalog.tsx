import { useEffect, useRef, useState } from "react";
import { api, apiMessage, StudioApiError } from "./api.ts";
import type { Database, SSTableDetails, StorageCompaction, StorageFile, StorageMetrics, StoragePage } from "./api.ts";

type Cursor = { generation: string; offset: string };
type CatalogView = { kind: "idle" | "loading" } | { kind: "error"; message: string } |
  { kind: "loaded"; page: StoragePage; offset: string };

const number = new Intl.NumberFormat();
const display = (value: string) => number.format(BigInt(value));
const pageSize = 25;

function fileKind(file: StorageFile) {
  if (file.kind === "sstable") return "SSTable";
  if (file.kind === "checkpoint") return "Checkpoint";
  return file.active ? "Active WAL" : "WAL";
}

function StorageFiles({ files, inspect }: { files: StorageFile[]; inspect: (id: string) => void }) {
  return <div className="table-wrap" tabIndex={0} role="region" aria-label="Storage files">
    <table>
      <thead><tr><th scope="col">File ID</th><th scope="col">Kind</th><th scope="col">Level</th>
        <th scope="col">Bytes</th><th scope="col">Sequence range</th></tr></thead>
      <tbody>{files.map((file) => <tr key={file.id}>
        <th scope="row" aria-label={display(file.id)}>{file.kind === "sstable"
          ? <button className="database-link" aria-label={`Inspect SSTable ${file.id}`}
              onClick={() => inspect(file.id)}>{display(file.id)}</button>
          : display(file.id)}</th>
        <td>{fileKind(file)}</td>
        <td>{file.kind === "sstable" ? `L${file.level}` : "—"}</td>
        <td>{display(file.bytes)}</td>
        <td>{display(file.sequence_begin)}–{display(file.sequence_end)}</td>
      </tr>)}</tbody>
    </table>
  </div>;
}

function StorageMeasurements({ stats, volatile }: { stats: StorageMetrics; volatile: boolean }) {
  const values: (readonly [string, string])[] = [
    ["Active memtable bytes", stats.active_memtable_bytes], ["Frozen memtable bytes", stats.frozen_memtable_bytes],
    ...(!volatile ? [
      ["WAL files", stats.wal_files], ["WAL bytes", stats.wal_bytes], ["Active WAL bytes", stats.active_wal_bytes],
      ["WAL frame bytes appended", stats.wal_frame_bytes_appended],
    ] as const : []),
    ...(stats.levels.length > 0 ? [
      ["Compaction workspace bytes", stats.compaction_workspace_bytes], ["Published compactions", stats.compaction_jobs_published],
      ["Compaction errors", stats.compaction_job_errors],
    ] as const : []),
  ];
  return <section aria-label="Storage metrics" className="configuration-actions">
    <dl className="dashboard-stats">{values.map(([label, value]) =>
      <div key={label}><dt>{label}</dt><dd>{display(value)}</dd></div>
    )}</dl>
    {stats.levels.length > 0 && <div className="table-wrap" tabIndex={0} role="region" aria-label="SSTable levels">
      <table>
        <thead><tr><th scope="col">Level</th><th scope="col">Files</th><th scope="col">Bytes</th></tr></thead>
        <tbody>{stats.levels.map((level, index) => <tr key={index}><th scope="row">L{index}</th>
          <td>{display(level.files)}</td><td>{display(level.bytes)}</td></tr>)}</tbody>
      </table>
    </div>}
  </section>;
}

function LatestCompaction({ job }: { job: StorageCompaction }) {
  return <section aria-label="Latest published compaction" className="configuration-actions">
    <h3>Latest published compaction</h3>
    <p>Manifest generation {display(job.generation)}</p>
    <div className="storage-compaction">
      <div><h4>Inputs · {display(job.input_bytes)} bytes</h4>
        <ul aria-label="Input files">{job.input_ids.map((id) => <li key={id}>{display(id)}</li>)}</ul></div>
      <div><h4>Outputs · {display(job.output_bytes)} bytes</h4>
        <ul aria-label="Output files">{job.output_ids.map((id) => <li key={id}>{display(id)}</li>)}</ul></div>
    </div>
  </section>;
}

function TableDetails({ database, generation, id, bearer, close }: {
  database: Database; generation: string; id: string; bearer: string; close: () => void;
}) {
  const [details, setDetails] = useState<SSTableDetails>();
  const [error, setError] = useState("");
  useEffect(() => {
    const request = new AbortController();
    void api.inspectSSTable(database, generation, id, bearer, request.signal).then(
      (result) => { if (!request.signal.aborted) setDetails(result); },
      (error: unknown) => {
        if (!request.signal.aborted) setError(error instanceof StudioApiError && error.status === 409
          ? "The manifest changed. Refresh the catalog and select a current SSTable." : apiMessage(error));
      },
    );
    return () => request.abort();
  }, [database, generation, id, bearer]);
  return <section className="configuration-actions" aria-label={`SSTable ${id} details`}>
    <div className="form-actions"><h3>SSTable {display(id)}</h3>
      <button className="secondary" onClick={close}>Close file details</button></div>
    {!details && !error && <p role="status">Loading file details…</p>}
    {error && <p className="error" role="alert">{error}</p>}
    {details && <>
      <p>Engine keys in base64url include namespace prefixes.</p>
      <dl className="key-metadata">
        <div><dt>Minimum key</dt><dd><code className="storage-key">{details.min_key}</code></dd></div>
        <div><dt>Maximum key</dt><dd><code className="storage-key">{details.max_key}</code></dd></div>
        <div><dt>Records</dt><dd>{display(details.records)}</dd></div>
        <div><dt>Tombstones</dt><dd>{display(details.tombstones)}</dd></div>
      </dl>
    </>}
  </section>;
}

export function StorageCatalog({ database, bearer }: { database: Database; bearer: string }) {
  const [view, setView] = useState<CatalogView>({ kind: "idle" });
  const [selection, setSelection] = useState<{ id: string; generation: string }>();
  const [live, setLive] = useState(false);
  const [pollError, setPollError] = useState("");
  const pending = useRef<AbortController | null>(null);
  useEffect(() => () => pending.current?.abort(), []);
  const firstPage = view.kind === "loaded" && view.offset === "0";
  useEffect(() => {
    if (!live || !firstPage) return;
    const request = new AbortController();
    let remaining = 15;
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      try {
        const page = await api.listStorage(database, { limit: pageSize }, bearer, request.signal);
        if (request.signal.aborted) return;
        setView((current) => current.kind === "loaded" && current.offset === "0" ? { ...current, page } : current);
        if (--remaining > 0) timer = setTimeout(() => void poll(), 2000);
        else setLive(false);
      } catch (error) {
        if (!request.signal.aborted) { setPollError(apiMessage(error)); setLive(false); }
      }
    }
    timer = setTimeout(() => void poll(), 2000);
    return () => { request.abort(); clearTimeout(timer); };
  }, [database, bearer, live, firstPage]);

  async function load(cursor?: Cursor) {
    if (pending.current) return;
    const request = new AbortController();
    pending.current = request;
    setSelection(undefined);
    setPollError("");
    if (cursor) setLive(false);
    setView({ kind: "loading" });
    try {
      const page = await api.listStorage(database, { limit: pageSize, ...cursor }, bearer, request.signal);
      if (!request.signal.aborted) setView({ kind: "loaded", page, offset: cursor?.offset ?? "0" });
    } catch (error) {
      if (request.signal.aborted) return;
      const message = error instanceof StudioApiError && error.status === 409 && cursor
        ? "The storage catalog changed. Refresh the catalog to start at the first page." : apiMessage(error);
      setView({ kind: "error", message });
    } finally {
      pending.current = null;
    }
  }

  const volatile = database.mode === "memory";
  const next = view.kind === "loaded" && view.page.next_offset
    ? { generation: view.page.generation, offset: view.page.next_offset } : undefined;
  return <section className="panel" aria-labelledby="storage-catalog-title" aria-busy={view.kind === "loading"}>
    <div className="panel-heading">
      <div>
        <h2 id="storage-catalog-title">Storage catalog</h2>
        {view.kind === "loaded" && <p role="status">Manifest generation {display(view.page.generation)}</p>}
      </div>
      <div className="form-actions">
        <button className="secondary" disabled={view.kind === "loading"} onClick={() => void load()}>
          {volatile ? "Read memory stats" : view.kind === "idle" ? "Browse storage files" :
            view.kind === "loaded" && view.offset !== "0" ? "First page" : "Refresh catalog"}
        </button>
        {firstPage && <button className="secondary" aria-pressed={live} onClick={() => {
          setPollError(""); setLive(!live);
        }}>Live updates</button>}
        {next && <button className="secondary" onClick={() => void load(next)}>Next page</button>}
      </div>
    </div>
    {volatile && <p className="empty">Disk storage is disabled for memory databases.</p>}
    {view.kind === "loading" && <p className="empty" role="status">Loading storage files…</p>}
    {view.kind === "error" && <p className="empty error" role="alert">{view.message}</p>}
    {pollError && <p className="empty error" role="alert">{pollError}</p>}
    {view.kind === "loaded" && <>
      {view.page.stats && <StorageMeasurements stats={view.page.stats} volatile={volatile} />}
      {view.page.last_compaction && <LatestCompaction job={view.page.last_compaction} />}
      {view.page.files.length > 0
        ? <StorageFiles files={view.page.files} inspect={(id) => setSelection({ id, generation: view.page.generation })} />
        : !volatile && <p className="empty">No storage files in this catalog.</p>}
      {selection?.generation === view.page.generation && <TableDetails key={selection.id}
        database={database} generation={selection.generation} id={selection.id} bearer={bearer}
        close={() => setSelection(undefined)} />}
    </>}
  </section>;
}
