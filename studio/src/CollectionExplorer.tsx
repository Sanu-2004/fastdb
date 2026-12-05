import { useEffect, useState } from "react";
import { api, apiMessage } from "./api.ts";
import type { CollectionPage, Database, DocumentPage } from "./api.ts";
import { DocumentEditor } from "./DocumentEditor.tsx";
import { SchemaViewer } from "./SchemaViewer.tsx";
import { QueryWorkspace } from "./QueryWorkspace.tsx";
import { IndexManager } from "./IndexManager.tsx";

type Browse = { kind: "collections"; after?: string } | { kind: "documents"; name: string; id: string; cursor?: string };
type View = { kind: "loading" } | { kind: "error"; message: string }
  | { kind: "collections"; page: CollectionPage } | { kind: "documents"; page: DocumentPage };

export function CollectionExplorer({ database, bearer }: { database: Database; bearer: string }) {
  const [browse, setBrowse] = useState<Browse | null>(null);
  const [view, setView] = useState<View>({ kind: "loading" });
  const [editor, setEditor] = useState<{ id?: string } | null>(null);
  const [showSchema, setShowSchema] = useState(false);
  const [showQuery, setShowQuery] = useState(false);
  const [showIndexes, setShowIndexes] = useState(false);
  const [access, setAccess] = useState({ writable: false, manageable: false });
  const { writable, manageable } = access;
  const [notice, setNotice] = useState("");
  const browsing = browse !== null;

  useEffect(() => {
    if (!browsing) return;
    const request = new AbortController();
    void api.getDatabase(database.name, bearer, request.signal).then((details) => {
      if (!request.signal.aborted && details.id === database.id) {
        setAccess({ writable: details.can_write, manageable: details.can_manage });
      }
    }, () => { if (!request.signal.aborted) setAccess({ writable: false, manageable: false }); });
    return () => request.abort();
  }, [database, bearer, browsing]);

  useEffect(() => {
    if (!browse) return;
    const request = new AbortController();
    const load = async () => {
      try {
        const result: View = browse.kind === "collections"
          ? { kind: "collections", page: await api.listCollections(database, browse.after, bearer, request.signal) }
          : { kind: "documents", page: await api.listDocuments(database, browse.name, browse.cursor, bearer, request.signal) };
        if (!request.signal.aborted) setView(result);
      } catch (error) {
        if (!request.signal.aborted) setView({ kind: "error", message: apiMessage(error) });
      }
    };
    void load();
    return () => request.abort();
  }, [database, bearer, browse]);

  function load(target: Browse | null) {
    setView({ kind: "loading" });
    setBrowse(target);
  }

  const next: Browse | null =
    browse?.kind === "collections" && view.kind === "collections" && view.page.next_after
      ? { kind: "collections", after: view.page.next_after }
      : browse?.kind === "documents" && view.kind === "documents" && view.page.next_cursor
        ? { ...browse, cursor: view.page.next_cursor }
        : null;
  const continued = browse?.kind === "collections" ? browse.after !== undefined : browse?.cursor !== undefined;

  return <section className="panel" aria-labelledby="collections-title">
    <div className="panel-heading">
      <h2 id="collections-title">Collection explorer</h2>
      <div className="form-actions">
        {browse?.kind === "documents" &&
          <button className="secondary" onClick={() => load({ kind: "collections" })}>Back to collections</button>}
        <button className="secondary" aria-expanded={browse !== null} onClick={() => {
          if (browse) setAccess({ writable: false, manageable: false });
          setNotice("");
          load(browse ? null : { kind: "collections" });
        }}>
          {browse ? "Hide collections" : "Browse collections"}
        </button>
      </div>
    </div>
    {browse && <>
      {browse.kind === "documents" && <div className="collection-heading form-actions">
        <h3>Documents in {browse.name}</h3>
        <button className="secondary" onClick={() => setShowSchema(true)}>View schema</button>
        <button className="secondary" onClick={() => setShowQuery(true)}>Query workspace</button>
        <button className="secondary" onClick={() => setShowIndexes(true)}>Manage indexes</button>
        {writable && <button onClick={() => setEditor({})}>New document</button>}
      </div>}
      {notice && !editor && <p className="empty" role="status">{notice}</p>}
      {view.kind === "loading" && <p className="empty" role="status">Loading {browse.kind}…</p>}
      {view.kind === "error" && <p className="empty error" role="alert">{view.message}</p>}
      {view.kind === "collections" && (view.page.collections.length === 0
        ? <p className="empty" role="status">No collections in this database.</p>
        : <div className="table-wrap" tabIndex={0} role="region" aria-label="Collections">
          <table>
            <thead><tr><th scope="col">Collection</th><th scope="col">Revision</th></tr></thead>
            <tbody>{view.page.collections.map((collection) => <tr key={collection.id}>
              <th scope="row"><button className="database-link" onClick={() => load({ kind: "documents", name: collection.name, id: collection.id })}>
                {collection.name}
              </button></th>
              <td>{collection.revision}</td>
            </tr>)}</tbody>
          </table>
        </div>)}
      {view.kind === "documents" && (view.page.documents.length === 0
        ? <p className="empty" role="status">No documents in this collection.</p>
        : <div className="table-wrap" tabIndex={0} role="region" aria-label="Documents">
          <table>
            <thead><tr><th scope="col">Document ID</th><th scope="col">Revision</th><th scope="col">Actions</th></tr></thead>
            <tbody>{view.page.documents.map((document) => <tr key={document.id}>
              <th scope="row">{document.id}</th><td>{document.revision}</td>
              <td><button className="secondary" onClick={() => setEditor({ id: document.id })}>Inspect document</button></td>
            </tr>)}</tbody>
          </table>
        </div>)}
      <div className="key-pagination form-actions" role="group" aria-label="Collection pagination">
        <button className="secondary" disabled={!continued || view.kind === "loading"} onClick={() => load(browse.kind === "collections"
          ? { kind: "collections" } : { ...browse, cursor: undefined })}>First page</button>
        <button className="secondary" disabled={!next} onClick={() => load(next)}>Next page</button>
        {view.kind === "error" && <button className="secondary" onClick={() => load({ ...browse })}>Retry page</button>}
      </div>
      {editor && browse.kind === "documents" && <DocumentEditor database={database} collection={browse.name}
        id={editor.id} bearer={bearer} writable={writable} dismiss={() => setEditor(null)} changed={(message) => {
          setNotice(message);
          load({ ...browse, cursor: undefined });
        }} />}
      {showSchema && browse.kind === "documents" && <SchemaViewer database={database} collection={browse}
        bearer={bearer} editable={manageable} dismiss={() => setShowSchema(false)} />}
      {showQuery && browse.kind === "documents" && <QueryWorkspace database={database} collection={browse.name}
        bearer={bearer} dismiss={() => setShowQuery(false)} />}
      {showIndexes && browse.kind === "documents" && <IndexManager database={database} collection={browse}
        bearer={bearer} manageable={manageable} dismiss={() => setShowIndexes(false)} />}
    </>}
  </section>;
}
