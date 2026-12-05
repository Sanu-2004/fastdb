import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { api, apiMessage, StudioApiError, validSchemaProposal } from "./api.ts";
import type { CollectionSchema, Database, SchemaCompatibility, SchemaProposal, SchemaSampleResult } from "./api.ts";
import { Dialog } from "./Dialog.tsx";
import { ViolationList } from "./DocumentEditor.tsx";

const modes: Record<CollectionSchema["mode"], string> = {
  schemaless: "Schemaless", strict: "Strict", warn: "Warn",
};

export function SchemaViewer({ database, collection, bearer, editable, dismiss }: {
  database: Database; collection: { id: string; name: string }; bearer: string; editable: boolean; dismiss: () => void;
}) {
  const { name } = collection;
  const [schema, setSchema] = useState<CollectionSchema>();
  const [historical, setHistorical] = useState<CollectionSchema>();
  const [versionInput, setVersionInput] = useState("");
  const [sample, setSample] = useState("{}");
  const [result, setResult] = useState<SchemaSampleResult>();
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [proposal, setProposal] = useState<SchemaProposal>();
  const [report, setReport] = useState<SchemaCompatibility>();
  const [confirmed, setConfirmed] = useState(false);
  const [stale, setStale] = useState(false);
  const pending = useRef<AbortController | null>(null);

  useEffect(() => {
    const request = new AbortController();
    void api.getCollectionSchema(database, name, bearer, request.signal).then((current) => {
      if (!request.signal.aborted) setSchema(current);
    }, (error: unknown) => {
      if (!request.signal.aborted) setError(apiMessage(error));
    });
    return () => {
      request.abort();
      pending.current?.abort();
    };
  }, [database, name, bearer]);

  async function run(work: (signal: AbortSignal) => Promise<void>, onFailure = (error: unknown) => setError(apiMessage(error))) {
    if (busy) return;
    const request = new AbortController();
    pending.current = request;
    setError("");
    setBusy(true);
    try {
      await work(request.signal);
    } catch (error) {
      if (!request.signal.aborted) onFailure(error);
    } finally {
      if (!request.signal.aborted) setBusy(false);
    }
  }

  function validate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setResult(undefined);
    void run(async (signal) => {
      const checked = await api.validateSchemaSample(database, name, sample, bearer, signal);
      if (!signal.aborted) setResult(checked);
    });
  }

  function history(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!/^[1-9][0-9]{0,19}$/.test(versionInput) || BigInt(versionInput) > 18446744073709551615n) {
      setError("Enter a positive schema version.");
      return;
    }
    void run(async (signal) => {
      const stored = await api.getCollectionSchema(database, name, bearer, signal, versionInput);
      if (!signal.aborted) setHistorical(stored);
    });
  }

  function change(next?: SchemaProposal) {
    setProposal(next);
    setReport(undefined);
    setConfirmed(false);
    setError("");
    setNotice("");
    if (!next) setStale(false);
  }

  function review() {
    if (!proposal || stale) return;
    setReport(undefined);
    setConfirmed(false);
    if (!validSchemaProposal(proposal)) {
      setError("Enter a valid JSON Schema object or boolean.");
      return;
    }
    void run(async (signal) => {
      const checked = await api.previewSchema(database, name, proposal, bearer, signal);
      if (!signal.aborted) setReport(checked);
    });
  }

  function publish() {
    if (!schema || !proposal || !report || stale || (report.invalid > 0 && !confirmed)) return;
    if (!schema.incarnation) {
      setError("FastDB did not supply the database incarnation. Reload the active schema before publishing.");
      return;
    }
    void run(async (signal) => {
      const updated = await api.publishSchema(database, collection, {
        proposal, version: schema.version, snapshot: report.snapshot_revision, allowIncompatible: confirmed, incarnation: schema.incarnation,
      }, bearer, signal);
      if (signal.aborted) return;
      setSchema(updated);
      setResult(undefined);
      change();
      setNotice(`Schema version ${updated.version} published.`);
    }, (failure) => {
      setReport(undefined);
      setConfirmed(false);
      setStale(true);
      setError(failure instanceof StudioApiError && failure.status === 409
        ? "The schema or reviewed data changed. Reload the active schema and check compatibility again."
        : apiMessage(failure));
    });
  }

  function reloadActive() {
    void run(async (signal) => {
      const current = await api.getCollectionSchema(database, name, bearer, signal);
      if (!signal.aborted) {
        setSchema(current);
        setHistorical(undefined);
        setReport(undefined);
        setConfirmed(false);
        setStale(false);
        setResult(undefined);
      }
    });
  }

  const displayed = historical ?? schema;
  return <Dialog title={`Schema for ${name}`} busy={busy} dismiss={dismiss}>
    <div className="dialog-form">
      {!schema && !error && <p role="status">Loading schema…</p>}
      {displayed && <>
        {historical && <p>Historical version {historical.version}</p>}
        <dl className="key-metadata">
          <div><dt>Validation mode</dt><dd>{modes[displayed.mode]}</dd></div>
          <div><dt>Version</dt><dd>{displayed.version}</dd></div>
        </dl>
        {displayed.source === undefined ? <p>No schema is configured.</p> :
          <div className="document-source"><pre aria-label="Schema JSON source">{displayed.source}</pre></div>}
      </>}
      {schema && !proposal && schema.version !== "0" && <form className="form-fields" onSubmit={history}>
        <label>Schema version<input inputMode="numeric" value={versionInput} maxLength={20}
          disabled={busy} onChange={(event) => setVersionInput(event.target.value)} /></label>
        <div className="form-actions">
          <button className="secondary" disabled={busy}>Load version</button>
          {historical && <button type="button" className="secondary" disabled={busy}
            onClick={() => { setHistorical(undefined); setError(""); }}>Back to active schema</button>}
        </div>
      </form>}
      {schema && !historical && !proposal && <form className="form-fields" onSubmit={validate}>
        <div className="key-value-field">
          <label htmlFor="schema-sample">Sample JSON</label>
          <textarea id="schema-sample" rows={5} value={sample} spellCheck={false} disabled={busy} required
            onChange={(event) => { setSample(event.target.value); setResult(undefined); setError(""); }} />
        </div>
        <p>FastDB checks the sample against the active policy without writing a document.</p>
        <div className="form-actions"><button disabled={busy}>Validate sample</button></div>
      </form>}
      {proposal && <section className="form-fields" aria-label="Schema proposal">
        <label>Proposed mode<select value={proposal.mode} disabled={busy} onChange={(event) =>
          change({ ...proposal, mode: event.target.value as SchemaProposal["mode"] })}>
          {Object.entries(modes).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
        </select></label>
        {proposal.mode !== "schemaless" && <div className="key-value-field">
          <label htmlFor="schema-proposal">Proposed schema JSON</label>
          <textarea id="schema-proposal" rows={6} value={proposal.source} disabled={busy} spellCheck={false}
            onChange={(event) => change({ ...proposal, source: event.target.value })} />
        </div>}
        <div className="form-actions">
          <button className="secondary" disabled={busy || stale} onClick={review}>Check compatibility</button>
          <button className="secondary" disabled={busy} onClick={() => change()}>Cancel editing</button>
        </div>
        {report && <div role="status">
          <p>{report.invalid ? `${report.invalid} of ${report.checked} documents are incompatible.` : "Compatibility check passed."}</p>
          <p>{report.checked} checked at database revision {report.snapshot_revision}.</p>
          {!!report.examples.length && <ul className="schema-violations">
            {report.examples.map(({ id, validation }) => <li key={id}>
              <strong>{id}</strong><ViolationList issues={validation.violations} truncated={validation.truncated === true} />
            </li>)}
          </ul>}
        </div>}
        {!!report?.invalid && <>
          <p>Publishing applies the new policy to future writes. Plan any changes to existing documents separately.</p>
          <label className="schema-confirm"><input type="checkbox" checked={confirmed} disabled={busy}
            onChange={(event) => setConfirmed(event.target.checked)} />Confirm incompatible change</label>
        </>}
      </section>}
      {error && <p className="error" role="alert">{error}</p>}
      {notice && <p role="status">{notice}</p>}
      {result && !historical && !proposal && <div role="status">
        <p>{result.valid ? "Sample matches the active schema." : "Sample violates the active schema."}</p>
        <ViolationList issues={result.violations} truncated={result.truncated} />
      </div>}
      <div className="form-actions">
        <button type="button" className="secondary" onClick={dismiss} disabled={busy}>Close</button>
        {editable && schema && !historical && !proposal && <button disabled={busy} onClick={() => {
          setResult(undefined);
          change({ mode: schema.mode, source: schema.source ?? "{}" });
        }}>Edit schema</button>}
        {proposal && <>
          <button disabled={busy || stale || !report || (report.invalid > 0 && !confirmed)} onClick={publish}>Publish schema</button>
          {stale && <button className="secondary" disabled={busy} onClick={reloadActive}>Reload active schema</button>}
        </>}
      </div>
    </div>
  </Dialog>;
}
