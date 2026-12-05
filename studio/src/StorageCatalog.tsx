import { useEffect, useRef, useState } from "react";
import { api, apiMessage, StudioApiError } from "./api.ts";
import type { Database, StorageFile, StoragePage } from "./api.ts";

type Cursor = { generation: string; offset: string };
type CatalogView = { kind: "idle" | "loading" } | { kind: "error"; message: string } |
  { kind: "loaded"; page: StoragePage; offset: string };

const number = new Intl.NumberFormat();
const display = (value: string) => number.format(BigInt(value));

function fileKind(file: StorageFile) {
  if (file.kind === "sstable") return "SSTable";
  if (file.kind === "checkpoint") return "Checkpoint";
  return file.active ? "Active WAL" : "WAL";
}

function StorageFiles({ files }: { files: StorageFile[] }) {
  return <div className="table-wrap" tabIndex={0} role="region" aria-label="Storage files">
    <table>
      <thead><tr><th scope="col">File ID</th><th scope="col">Kind</th><th scope="col">Level</th>
        <th scope="col">Bytes</th><th scope="col">Sequence range</th></tr></thead>
      <tbody>{files.map((file) => <tr key={file.id}>
        <th scope="row">{display(file.id)}</th>
        <td>{fileKind(file)}</td>
        <td>{file.kind === "sstable" ? `L${file.level}` : "—"}</td>
        <td>{display(file.bytes)}</td>
        <td>{display(file.sequence_begin)}–{display(file.sequence_end)}</td>
      </tr>)}</tbody>
    </table>
  </div>;
}

export function StorageCatalog({ database, bearer }: { database: Database; bearer: string }) {
  const [view, setView] = useState<CatalogView>({ kind: "idle" });
  const pending = useRef<AbortController | null>(null);
  useEffect(() => () => pending.current?.abort(), []);

  async function load(cursor?: Cursor) {
    if (pending.current) return;
    const request = new AbortController();
    pending.current = request;
    setView({ kind: "loading" });
    try {
      const page = await api.listStorage(database, { limit: 25, ...cursor }, bearer, request.signal);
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
      {!volatile && <div className="form-actions">
        <button className="secondary" disabled={view.kind === "loading"} onClick={() => void load()}>
          {view.kind === "idle" ? "Browse storage files" : view.kind === "loaded" && view.offset !== "0" ? "First page" : "Refresh catalog"}
        </button>
        {next && <button className="secondary" onClick={() => void load(next)}>Next page</button>}
      </div>}
    </div>
    {volatile && <p className="empty">Disk storage is disabled for memory databases.</p>}
    {view.kind === "loading" && <p className="empty" role="status">Loading storage files…</p>}
    {view.kind === "error" && <p className="empty error" role="alert">{view.message}</p>}
    {view.kind === "loaded" && (view.page.files.length ? <StorageFiles files={view.page.files} /> :
      <p className="empty">No storage files in this catalog.</p>)}
  </section>;
}
