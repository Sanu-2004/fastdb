import { useEffect, useState } from "react";
import type { FormEvent } from "react";
import { api, apiMessage, StudioApiError } from "./api.ts";
import type { Database, KVPage, KVScan } from "./api.ts";
import { decodeHex, encodeBase64URL, hexPreview } from "./binary.ts";
import { KeyEditor } from "./KeyEditor.tsx";
import type { KeySelection } from "./KeyEditor.tsx";

type View = { kind: "loading" } | { kind: "error"; message: string } | { kind: "ready"; page: KVPage };

export function KeyExplorer({ database, bearer }: { database: Database; bearer: string }) {
  const { name, id } = database;
  const [format, setFormat] = useState<"text" | "hex">("text");
  const [prefix, setPrefix] = useState("");
  const [limit, setLimit] = useState(20);
  const [query, setQuery] = useState<KVScan | null>(null);
  const [view, setView] = useState<View>({ kind: "loading" });
  const [inputError, setInputError] = useState("");
  const [editor, setEditor] = useState<KeySelection | null>(null);
  const [canWrite, setCanWrite] = useState(false);
  const [notice, setNotice] = useState("");
  const browsing = query !== null;

  useEffect(() => {
    if (!browsing) return;
    const controller = new AbortController();
    void api.getDatabase(name, bearer, controller.signal).then((current) => {
      if (!controller.signal.aborted) setCanWrite(current.id === id && current.can_write);
    }, () => {
      if (!controller.signal.aborted) setCanWrite(false);
    });
    return () => controller.abort();
  }, [name, bearer, id, browsing]);

  useEffect(() => {
    if (query === null) return;
    const controller = new AbortController();
    void api.scanKeys(name, query, bearer, controller.signal, id).then((page) => {
      if (!controller.signal.aborted) setView({ kind: "ready", page });
    }, (error: unknown) => {
      if (controller.signal.aborted) return;
      const message = error instanceof StudioApiError && error.code === "closed" ? "This database is closed." : apiMessage(error);
      setView({ kind: "error", message });
    });
    return () => controller.abort();
  }, [name, bearer, query, id]);

  function run(next: KVScan) {
    setInputError("");
    setView({ kind: "loading" });
    setQuery(next);
  }

  function search(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const bytes = format === "hex" ? decodeHex(prefix) : new TextEncoder().encode(prefix);
    if (bytes === undefined) {
      setInputError("Enter complete hexadecimal byte pairs.");
      return;
    }
    run({ prefix: encodeBase64URL(bytes), limit });
  }

  const next = view.kind === "ready" ? view.page.next_after : undefined;
  const incarnation = view.kind === "ready" ? view.page.incarnation : undefined;

  return <section className="panel key-explorer" aria-labelledby="keys-title">
    <div className="panel-heading">
      <h2 id="keys-title">Key-value explorer</h2>
      <div className="form-actions">
      <button className="secondary" aria-expanded={browsing} onClick={() => {
        if (query) {
          setCanWrite(false);
          setNotice("");
          setQuery(null);
        }
        else {
          setPrefix("");
          run({ prefix: "", limit });
        }
      }}>{query ? "Hide keys" : "Browse keys"}</button>
      {query && canWrite && incarnation && <button onClick={() => setEditor({ kind: "new", incarnation })}>New key</button>}
      </div>
    </div>
    {query && <>
      <form className="key-search" onSubmit={search}>
        <label>Prefix encoding<select value={format} onChange={(event) => setFormat(event.target.value === "hex" ? "hex" : "text")}>
          <option value="text">UTF-8 text</option><option value="hex">Hex</option>
        </select></label>
        <label className="key-prefix">Key prefix<input value={prefix} onChange={(event) => setPrefix(event.target.value)} spellCheck={false} /></label>
        <label>Page size<select value={limit} onChange={(event) => setLimit(Number(event.target.value))}>
          <option>10</option><option>20</option><option>50</option>
        </select></label>
        <button>Search keys</button>
      </form>
      {notice && <p className="empty" role="status">{notice}</p>}
      {inputError && <p className="empty error" role="alert">{inputError}</p>}
      {view.kind === "loading" && <p className="empty" role="status">Loading keys…</p>}
      {view.kind === "error" && !inputError && <p className="empty error" role="alert">{view.message}</p>}
      {view.kind === "ready" && (view.page.records.length === 0
        ? <p className="empty" role="status">No keys match this prefix.</p>
        : <div className="table-wrap" tabIndex={0} role="region" aria-label="Key page">
          <table>
            <thead><tr><th scope="col">Key (hex preview)</th><th scope="col">Value (hex preview)</th><th scope="col">Revision</th><th scope="col">Actions</th></tr></thead>
            <tbody>{view.page.records.map((record) => <tr key={record.key}>
              <th scope="row"><code>{hexPreview(record.key)}</code></th>
              <td>{record.value ? <code>{hexPreview(record.value)}</code> : "Empty"}</td>
              <td>{record.revision}</td>
              <td><button className="secondary" onClick={() => setEditor({ kind: "inspect", key: record.key })}>Inspect value</button></td>
            </tr>)}</tbody>
          </table>
        </div>)}
      <div className="key-pagination form-actions" role="group" aria-label="Key pagination">
        <button className="secondary" disabled={query.after === undefined || view.kind === "loading"}
          onClick={() => run({ prefix: query.prefix, limit: query.limit })}>First page</button>
        <button className="secondary" disabled={next === undefined} onClick={() => run({ ...query, after: next })}>Next page</button>
        {view.kind === "error" && <button className="secondary" onClick={() => run({ ...query })}>Retry page</button>}
      </div>
      {editor && <KeyEditor database={database} selection={editor} bearer={bearer} canWrite={canWrite}
        dismiss={() => setEditor(null)} committed={(message) => {
          setEditor(null);
          setNotice(message);
          run({ prefix: query.prefix, limit: query.limit });
        }} />}
    </>}
  </section>;
}
