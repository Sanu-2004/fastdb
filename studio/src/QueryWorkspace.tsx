import { useEffect, useRef, useState } from "react";
import { api, apiMessage, StudioApiError } from "./api.ts";
import type { Database, QueryPlan, QueryResult } from "./api.ts";
import { Dialog } from "./Dialog.tsx";

type Output = { kind: "query"; result: QueryResult } | { kind: "explain"; plan: QueryPlan };

function QueryRows({ result }: { result: QueryResult }) {
  return <section className="dialog-form document-source" aria-label="Query results">
    <dl className="key-metadata">
      <div><dt>Plan</dt><dd>{result.stats.plan}</dd></div>
      {result.stats.index && <div><dt>Index</dt><dd>{result.stats.index}</dd></div>}
      <div><dt>Documents examined</dt><dd>{result.stats.examined}</dd></div>
      <div><dt>Snapshot revision</dt><dd>{result.stats.snapshot_revision}</dd></div>
      <div><dt>Scanned bytes</dt><dd>{result.stats.scanned_bytes}</dd></div>
      <div><dt>Returned bytes</dt><dd>{result.stats.returned_bytes}</dd></div>
    </dl>
    {result.rows.length === 0 && <p>No documents matched.</p>}
    {result.rows.map((row) => <details key={row.id} open={result.rows.length === 1}>
      <summary>{row.id} · revision {row.revision}</summary>
      <pre>{row.source}</pre>
    </details>)}
    {result.more && <p>More matches available.</p>}
  </section>;
}

function Explain({ plan }: { plan: QueryPlan }) {
  return <section className="dialog-form" aria-label="Query plan">
    <dl className="key-metadata">
      <div><dt>Strategy</dt><dd>{plan.strategy}</dd></div>
      {plan.index && <div><dt>Index</dt><dd>{plan.index}</dd></div>}
      <div><dt>Result limit</dt><dd>{plan.limit}</dd></div>
      <div><dt>Scan limit</dt><dd>{plan.max_scanned} documents</dd></div>
      <div><dt>Maximum scan bytes</dt><dd>{plan.max_scan_bytes}</dd></div>
      <div><dt>Maximum result bytes</dt><dd>{plan.max_result_bytes}</dd></div>
      {plan.max_sort_bytes > 0 && <div><dt>Maximum sort bytes</dt><dd>{plan.max_sort_bytes}</dd></div>}
    </dl>
    <ul className="schema-violations" aria-label="Effective order">
      {plan.order.map((item) => <li key={item.field}><code>{item.field}</code> · {item.direction}</li>)}
    </ul>
  </section>;
}

export function QueryWorkspace({ database, collection, bearer, dismiss }: {
  database: Database; collection: string; bearer: string; dismiss: () => void;
}) {
  const [source, setSource] = useState('{"limit":25}');
  const [output, setOutput] = useState<Output>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [page, setPage] = useState(1);
  const [restart, setRestart] = useState(false);
  const request = useRef<AbortController | null>(null);
  useEffect(() => () => request.current?.abort(), []);

  async function run(kind: Output["kind"], cursor?: string | null, nextPage = 1) {
    if (busy) return;
    setOutput(undefined);
    setError("");
    setRestart(false);
    let continuing = typeof cursor === "string";
    try {
      const input: unknown = JSON.parse(source);
      if (typeof input !== "object" || input === null || Array.isArray(input)) throw new SyntaxError();
      continuing ||= cursor === undefined && Object.hasOwn(input, "cursor");
    } catch {
      setError("Enter a valid JSON query object.");
      return;
    }
    const pending = new AbortController();
    request.current = pending;
    setBusy(true);
    try {
      const completed: Output = kind === "query"
        ? { kind, result: await api.queryCollection(database, collection, source, bearer, pending.signal, cursor) }
        : { kind, plan: await api.explainCollectionQuery(database, collection, source, bearer, pending.signal) };
      if (!pending.signal.aborted) {
        setOutput(completed);
        setPage(nextPage);
      }
    } catch (error) {
      if (!pending.signal.aborted) {
        if (kind === "query" && continuing && error instanceof StudioApiError &&
            (error.status === 409 || error.status === 400)) {
          setRestart(true);
          setError("The query continuation is stale or invalid. Restart the query from the first page.");
        } else setError(apiMessage(error));
      }
    } finally {
      if (!pending.signal.aborted) setBusy(false);
    }
  }

  return <Dialog title={`Query ${collection}`} busy={busy} dismiss={dismiss}>
    <form className="dialog-form" onSubmit={(event) => { event.preventDefault(); void run("query"); }}>
      <div className="key-value-field">
        <label htmlFor="collection-query">Query JSON</label>
        <textarea id="collection-query" rows={7} value={source} spellCheck={false} disabled={busy}
          onChange={(event) => { setOutput(undefined); setError(""); setRestart(false); setSource(event.target.value); }} />
      </div>
      <div className="form-actions">
        <button type="button" className="secondary" disabled={busy} onClick={dismiss}>Close</button>
        <button type="button" className="secondary" disabled={busy} onClick={() => void run("explain")}>Explain query</button>
        <button disabled={busy}>Run query</button>
      </div>
      {busy && <p role="status">Waiting for FastDB…</p>}
      {error && <p className="error" role="alert">{error}</p>}
      {restart && <div className="form-actions">
        <button type="button" className="secondary" onClick={() => void run("query", null)}>Restart query</button>
      </div>}
      {output?.kind === "query" && <>
        <QueryRows result={output.result} />
        <div className="form-actions" role="group" aria-label="Query pagination">
          <button type="button" className="secondary" disabled={page === 1} onClick={() => void run("query", null)}>First page</button>
          <button type="button" className="secondary" disabled={!output.result.nextCursor}
            onClick={() => void run("query", output.result.nextCursor, page + 1)}>Next page</button>
        </div>
      </>}
      {output?.kind === "explain" && <Explain plan={output.plan} />}
    </form>
  </Dialog>;
}
