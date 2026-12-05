import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { api, apiMessage } from "./api.ts";
import type { CollectionSchema, Database, SchemaSampleResult } from "./api.ts";
import { Dialog } from "./Dialog.tsx";
import { ViolationList } from "./DocumentEditor.tsx";

const modes: Record<CollectionSchema["mode"], string> = {
  schemaless: "Schemaless", strict: "Strict", warn: "Warn",
};

export function SchemaViewer({ database, collection, bearer, dismiss }: {
  database: Database; collection: string; bearer: string; dismiss: () => void;
}) {
  const [schema, setSchema] = useState<CollectionSchema>();
  const [sample, setSample] = useState("{}");
  const [result, setResult] = useState<SchemaSampleResult>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const validation = useRef<AbortController | null>(null);

  useEffect(() => {
    const request = new AbortController();
    void api.getCollectionSchema(database, collection, bearer, request.signal).then((current) => {
      if (!request.signal.aborted) setSchema(current);
    }, (error: unknown) => {
      if (!request.signal.aborted) setError(apiMessage(error));
    });
    return () => {
      request.abort();
      validation.current?.abort();
    };
  }, [database, collection, bearer]);

  async function validate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) return;
    const request = new AbortController();
    validation.current = request;
    setResult(undefined);
    setError("");
    setBusy(true);
    try {
      const checked = await api.validateSchemaSample(database, collection, sample, bearer, request.signal);
      if (!request.signal.aborted) setResult(checked);
    } catch (error) {
      if (!request.signal.aborted) setError(apiMessage(error));
    } finally {
      if (!request.signal.aborted) setBusy(false);
    }
  }

  return <Dialog title={`Schema for ${collection}`} busy={busy} dismiss={dismiss}>
    <form className="dialog-form" onSubmit={(event) => void validate(event)}>
      {!schema && !error && <p role="status">Loading schema…</p>}
      {schema && <>
        <dl className="key-metadata">
          <div><dt>Validation mode</dt><dd>{modes[schema.mode]}</dd></div>
          <div><dt>Version</dt><dd>{schema.version}</dd></div>
        </dl>
        {schema.source === undefined ? <p>No schema is configured.</p> :
          <div className="document-source"><pre aria-label="Schema JSON source">{schema.source}</pre></div>}
        <div className="key-value-field">
          <label htmlFor="schema-sample">Sample JSON</label>
          <textarea id="schema-sample" rows={5} value={sample} spellCheck={false} disabled={busy} required
            onChange={(event) => { setSample(event.target.value); setResult(undefined); setError(""); }} />
        </div>
        <p>FastDB checks the sample against the active policy without writing a document.</p>
      </>}
      {error && <p className="error" role="alert">{error}</p>}
      {result && <div role="status">
        <p>{result.valid ? "Sample matches the active schema." : "Sample violates the active schema."}</p>
        <ViolationList issues={result.violations} truncated={result.truncated} />
      </div>}
      <div className="form-actions">
        <button type="button" className="secondary" onClick={dismiss} disabled={busy}>Close</button>
        {schema && <button disabled={busy}>{busy ? "Validating…" : "Validate sample"}</button>}
      </div>
    </form>
  </Dialog>;
}
