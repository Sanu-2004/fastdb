import { useEffect, useRef, useState } from "react";
import { api, apiMessage } from "./api.ts";
import type { Database } from "./api.ts";
import { canonicalBase64URL } from "./binary.ts";
import { Dialog } from "./Dialog.tsx";
import { maxRawTransferBytes } from "./rawTransfer.ts";

export function RawTransfer({ database, bearer }: { database: Database; bearer: string }) {
  const [action, setAction] = useState<"import" | "export">();
  const [file, setFile] = useState<File>();
  const [prefix, setPrefix] = useState("");
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [bytes, setBytes] = useState(0);
  const [busy, setBusy] = useState(false);
  const current = useRef<AbortController | null>(null);
  useEffect(() => () => current.current?.abort(), []);

  function select(operation: typeof action) {
    setFile(undefined);
    setPrefix("");
    setError("");
    setNotice("");
    setBytes(0);
    setAction(operation);
  }

  async function transfer() {
    if (current.current || !action || (action === "import" && !file)) return;
    if (action === "export" && !canonicalBase64URL(prefix)) {
      setError("Enter an unpadded base64url key prefix.");
      return;
    }
    if (file && (file.size === 0 || file.size > maxRawTransferBytes)) {
      setError("Select a FastDB export file up to 4 MiB.");
      return;
    }
    const request = new AbortController();
    current.current = request;
    setBusy(true);
    setError("");
    setBytes(0);
    try {
      if (action === "import" && file) {
        const result = await api.importRaw(database, file, bearer, request.signal);
        if (request.signal.aborted) return;
        setNotice(`Imported ${result.imported} ${result.imported === 1 ? "record" : "records"}.`);
      } else {
        const result = await api.exportRaw(database, prefix, bearer, setBytes, request.signal);
        if (request.signal.aborted) return;
        const url = URL.createObjectURL(result.file);
        const link = document.createElement("a");
        link.href = url;
        link.download = `${database.name}-raw.jsonl`;
        document.body.append(link);
        link.click();
        link.remove();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
        setNotice(`Downloaded ${result.count} ${result.count === 1 ? "record" : "records"}.`);
      }
      setAction(undefined);
    } catch (error) {
      if (!request.signal.aborted) setError(apiMessage(error));
    } finally {
      current.current = null;
      if (!request.signal.aborted) setBusy(false);
    }
  }

  return <section className="panel" aria-labelledby="raw-transfer-title">
    <div className="panel-heading">
      <h2 id="raw-transfer-title">Raw data transfer</h2>
      <div className="form-actions">
        <button className="secondary" onClick={() => select("export")}>Export raw data</button>
        <button className="secondary" onClick={() => select("import")}>Import raw data</button>
      </div>
    </div>
    {notice && <p className="empty" role="status">{notice}</p>}
    {action && <Dialog title={action === "import" ? "Import raw data" : "Export raw data"}
      busy={busy} dismiss={() => select(undefined)}>
      <form className="dialog-form" onSubmit={(event) => { event.preventDefault(); void transfer(); }}>
        {action === "import" ? <>
          <p>Import one verified file into {database.name}. Matching keys are replaced without their previous expiration.</p>
          <label>FastDB export file<input type="file" accept=".jsonl,.ndjson,application/x-ndjson" disabled={busy}
            onChange={(event) => setFile(event.target.files?.[0])} required /></label>
        </> : <>
          <p>Download a bounded snapshot of raw key-value records. Leave the prefix blank to include all raw keys.</p>
          <label>Key prefix (base64url)<input value={prefix} spellCheck={false} disabled={busy}
            onChange={(event) => setPrefix(event.target.value)} /></label>
        </>}
        {busy && <p role="status">{action === "import" ? "Uploading and verifying file…" :
          `Received ${bytes.toLocaleString()} bytes. Verifying the export before download.`}</p>}
        {error && <p className="error" role="alert">{error}</p>}
        <div className="form-actions">
          <button type="button" className="secondary" disabled={busy} onClick={() => select(undefined)}>Cancel</button>
          <button disabled={busy || (action === "import" && !file)}>
            {action === "import" ? "Confirm import" : "Download export"}
          </button>
        </div>
      </form>
    </Dialog>}
  </section>;
}
