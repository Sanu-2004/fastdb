import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { api, apiMessage, StudioApiError } from "./api.ts";
import type { Database, DocumentChange, FullDocument, SchemaViolation } from "./api.ts";
import { Dialog } from "./Dialog.tsx";
import { DocumentTree } from "./DocumentTree.tsx";
import type { InlineField } from "./DocumentTree.tsx";

type Method = "replace" | "patch" | "operators";

function drafts(source = "{}"): Record<Method, string> {
  return { replace: source, patch: "[]", operators: '{"update":{}}' };
}

function validDraft(source: string, array: boolean): boolean {
  try {
    const value: unknown = JSON.parse(source);
    return array ? Array.isArray(value) : typeof value === "object" && value !== null && !Array.isArray(value);
  } catch {
    return false;
  }
}

export function ViolationList({ issues, truncated }: { issues: SchemaViolation[]; truncated: boolean }) {
  return <>
    {issues.length > 0 && <ul className="schema-violations">
      {issues.map((issue, i) => <li key={i}><code>{issue.instance_path || "(root)"}</code> · <code>{issue.keyword_path}</code></li>)}
    </ul>}
    {truncated && <p>FastDB reported additional violations.</p>}
  </>;
}

export function DocumentEditor({ database, collection, id, bearer, writable, dismiss, changed }: {
  database: Database; collection: string; id?: string; bearer: string; writable: boolean;
  dismiss: () => void; changed: (notice: string) => void;
}) {
  const creating = id === undefined;
  const [document, setDocument] = useState<FullDocument>();
  const [loading, setLoading] = useState(!creating);
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [method, setMethod] = useState<Method>("replace");
  const [content, setContent] = useState(drafts);
  const [field, setField] = useState<InlineField | null>(null);
  const [error, setError] = useState<StudioApiError | string>();
  const [notice, setNotice] = useState("");
  const [stale, setStale] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const mutation = useRef<AbortController | null>(null);
  const editable = writable && (!creating || !document);

  useEffect(() => () => mutation.current?.abort(), []);
  useEffect(() => {
    if (id === undefined) return;
    const controller = new AbortController();
    void api.getDocument(database, collection, id, bearer, controller.signal).then((current) => {
      if (controller.signal.aborted) return;
      setDocument(current);
      setContent(drafts(current.source));
    }, (error: unknown) => {
      if (!controller.signal.aborted) setError(apiMessage(error));
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [database, collection, id, bearer, attempt]);

  function reload() {
    setDocument(undefined);
    setLoading(true);
    setStale(false);
    setDeleting(false);
    setField(null);
    setNotice("");
    setError(undefined);
    setMethod("replace");
    setAttempt((value) => value + 1);
  }

  function stage() {
    if (!field) return;
    try {
      JSON.parse(field.source);
      if (!validDraft(content.patch, true)) throw new SyntaxError("Invalid patch draft.");
    } catch {
      setError("Enter a valid JSON field value and JSON Patch array.");
      return;
    }
    const entry = `{"op":"replace","path":${JSON.stringify(field.path)},"value":${field.source}}`;
    const patch = content.patch.trim().slice(0, -1).trimEnd();
    setContent({ ...content, patch: patch === "[" ? `[${entry}]` : `${patch},${entry}]` });
    setField(null);
    setMethod("patch");
    setNotice("");
    setError(undefined);
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!editable || busy || stale || (!creating && !document) || field) return;
    setNotice("");
    setError(undefined);
    const source = content[method];
    if (!deleting && !validDraft(source, method === "patch")) {
      setError(method === "patch" ? "Enter a valid JSON Patch array." : "Enter a valid JSON object.");
      return;
    }
    const change: DocumentChange = document
      ? deleting ? { kind: "delete", id: document.id, etag: document.etag }
        : { kind: method, id: document.id, etag: document.etag, source }
      : { kind: "insert", source };
    const request = new AbortController();
    mutation.current = request;
    setBusy(true);
    try {
      const result = await api.writeDocument(database, collection, change, bearer, request.signal);
      if (request.signal.aborted) return;
      if (creating || deleting) {
        changed(creating ? "Document created." : "Document deleted.");
        if (creating && result && (result.warnings.length > 0 || result.warningsTruncated)) {
          setDocument(result);
          setNotice("Document created.");
        } else dismiss();
      } else if (result) {
        setDocument(result);
        setContent(drafts(result.source));
        setNotice("Document saved.");
        setMethod("replace");
        changed("Document saved.");
      }
    } catch (error) {
      if (request.signal.aborted) return;
      if (error instanceof StudioApiError && error.status === 412) {
        setStale(true);
        setError("The document changed since you opened it. Reload the document to continue.");
      } else if (!(error instanceof StudioApiError) || error.code === "invalid_response" || error.code === "commit_uncertain") {
        setStale(true);
        setError("The write result is uncertain. Check the current document before retrying.");
      } else setError(error);
    } finally {
      if (!request.signal.aborted) setBusy(false);
    }
  }

  const ready = creating || !!document;
  return <Dialog title={creating && !document ? "New document" : `Document ${document?.id ?? id}`} busy={busy} dismiss={dismiss}>
    <form className="dialog-form" onSubmit={(event) => void submit(event)}>
      {loading && <p role="status">Loading document…</p>}
      {document && <>
        <p>Revision <strong>{document.revision}</strong></p>
        <DocumentTree key={document.etag} source={document.source} editable={editable && !busy && !stale && !deleting}
          field={field} select={setField} stage={stage} />
        <details className="document-source"><summary>JSON source</summary><pre>{document.source}</pre></details>
        {(document.warnings.length > 0 || document.warningsTruncated) && <div role="status">
          <p>Schema warnings</p><ViolationList issues={document.warnings} truncated={document.warningsTruncated} />
        </div>}
      </>}
      {document && editable && !deleting && <label>Edit method
        <select value={method} onChange={(event) => { setMethod(event.target.value as Method); setNotice(""); }} disabled={busy}>
          <option value="replace">Replace document</option><option value="patch">JSON Patch</option>
          <option value="operators">Typed operators</option>
        </select>
      </label>}
      {ready && editable && !deleting && <div className="key-value-field">
        <label htmlFor="document-edit-json">Edit JSON</label>
        <textarea id="document-edit-json" rows={7} value={content[method]} spellCheck={false} disabled={busy}
          onChange={(event) => setContent({ ...content, [method]: event.target.value })} />
      </div>}
      {deleting && <p>Delete this document at the displayed revision?</p>}
      {error && <div className="error" role="alert">
        <p>{typeof error === "string" ? error : error.message}</p>
        {error instanceof StudioApiError && <ViolationList issues={error.violations} truncated={error.truncated} />}
      </div>}
      {notice && <p role="status">{notice}</p>}
      <div className="form-actions">
        <button type="button" className="secondary" disabled={busy} onClick={dismiss}>Close</button>
        {!creating && (stale || (!ready && !loading)) &&
          <button type="button" className="secondary" disabled={busy} onClick={reload}>Reload document</button>}
        {document && editable && !deleting && !stale &&
          <button type="button" className="danger" disabled={busy || !!field} onClick={() => { setDeleting(true); setError(undefined); }}>Delete document</button>}
        {deleting && <button type="button" className="secondary" disabled={busy} onClick={() => setDeleting(false)}>Cancel delete</button>}
        {ready && editable && <button disabled={busy || stale || !!field} className={deleting ? "danger" : undefined}>
          {creating ? "Create document" : deleting ? "Confirm delete" : "Apply edit"}
        </button>}
      </div>
    </form>
  </Dialog>;
}
