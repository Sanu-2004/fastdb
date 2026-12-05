import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { api, apiMessage, StudioApiError } from "./api.ts";
import type { Database, KeyValue } from "./api.ts";
import { decodeHex, encodeBase64URL, formatValue, parseValue } from "./binary.ts";
import type { ValueFormat } from "./binary.ts";
import { Dialog } from "./Dialog.tsx";

export type KeySelection = { kind: "inspect"; key: string } | { kind: "new"; incarnation: string };

const formats: Record<ValueFormat, string> = {
  hex: "Hex", base64: "Base64url", bytes: "Decimal bytes", text: "UTF-8 text", json: "JSON source",
};

function expirationLabel(expiresAt: string): string {
  if (expiresAt === "0") return "No expiry";
  const instant = new Date(Number(expiresAt));
  return Number.isNaN(instant.valueOf()) ? expiresAt + " ms since Unix epoch" : instant.toISOString();
}

export function KeyEditor({ database, selection, bearer, canWrite, dismiss, committed }: {
  database: Database; selection: KeySelection; bearer: string; canWrite: boolean;
  dismiss: () => void; committed: (message: string) => void;
}) {
  const [attempt, setAttempt] = useState(0);
  const [record, setRecord] = useState<KeyValue>();
  const [loading, setLoading] = useState(selection.kind === "inspect");
  const [busy, setBusy] = useState(false);
  const [keyInput, setKeyInput] = useState("");
  const [format, setFormat] = useState<ValueFormat>("hex");
  const [bytes, setBytes] = useState<Uint8Array>(new Uint8Array());
  const [text, setText] = useState("");
  const [edited, setEdited] = useState(false);
  const [expiry, setExpiry] = useState("");
  const [ttl, setTTL] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [blocked, setBlocked] = useState(false);
  const [error, setError] = useState("");
  const mutation = useRef<AbortController | null>(null);

  useEffect(() => () => mutation.current?.abort(), []);
  useEffect(() => {
    if (selection.kind !== "inspect") return;
    const request = new AbortController();
    void api.getKey(database, selection.key, bearer, request.signal).then((loaded) => {
      if (request.signal.aborted) return;
      setRecord(loaded);
      setBytes(loaded.bytes);
      setText(formatValue(loaded.bytes, "hex") ?? "");
      setFormat("hex");
      setEdited(false);
      setTTL("");
      setExpiry(loaded.expiresAt === "0" ? "none" : "");
    }, (error: unknown) => {
      if (!request.signal.aborted) setError(apiMessage(error));
    }).finally(() => {
      if (!request.signal.aborted) setLoading(false);
    });
    return () => request.abort();
  }, [database, selection, bearer, attempt]);

  function reload() {
    setBlocked(false);
    setDeleting(false);
    setError("");
    setLoading(true);
    setRecord(undefined);
    setAttempt((value) => value + 1);
  }

  function changeFormat(next: ValueFormat) {
    const draft = edited ? parseValue(text, format) : bytes;
    const display = draft === undefined ? undefined : formatValue(draft, next);
    if (draft === undefined || display === undefined) {
      setError(draft === undefined ? "Correct the current value before switching formats." : "These bytes cannot be represented in that format.");
      return;
    }
    setError("");
    setBytes(draft);
    // Textareas display LF even for CRLF input. Keep the original bytes in the draft.
    setText(display.replace(/\r\n?/g, "\n"));
    setEdited(false);
    setFormat(next);
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!canWrite || busy || blocked || (selection.kind === "inspect" && !record)) return;
    setError("");
    const newKey = selection.kind === "new" ? decodeHex(keyInput) : undefined;
    if (selection.kind === "new" && !newKey?.length) {
      setError("Enter a nonempty key using complete hexadecimal byte pairs.");
      return;
    }
    const draft = deleting ? bytes : edited ? parseValue(text, format) : bytes;
    if (draft === undefined) {
      setError("Enter a valid value for the selected format.");
      return;
    }
    const duration = selection.kind === "new" || expiry === "duration" ? ttl : "";
    if (!deleting && ((expiry === "duration" && duration === "") || (duration !== "" &&
      (!/^[1-9][0-9]{0,19}$/.test(duration) || BigInt(duration) > 18446744073709551615n)))) {
      setError("Enter a positive whole number of milliseconds.");
      return;
    }
    if (!deleting && selection.kind === "inspect" && expiry === "") return;
    const request = new AbortController();
    mutation.current = request;
    setBusy(true);
    try {
      const key = selection.kind === "inspect" ? selection.key : encodeBase64URL(newKey!);
      const incarnation = selection.kind === "inspect" ? record!.incarnation : selection.incarnation;
      await api.writeKey(database, key, record?.revision ?? "0", incarnation,
        deleting ? null : { bytes: draft, ttl: duration || undefined }, bearer, request.signal);
      if (!request.signal.aborted) committed(deleting ? "Key deleted." : selection.kind === "new" ? "Key created." : "Value saved.");
    } catch (error) {
      if (request.signal.aborted) return;
      if (error instanceof StudioApiError && error.code === "conflict") {
        if (selection.kind === "new") setError("The key already exists or the database was reopened. Reload the key page if needed.");
        else {
          setBlocked(true);
          setError("The key or database changed since you opened it. Reload the value to continue.");
        }
      } else if (!(error instanceof StudioApiError) || error.code === "commit_uncertain" || error.code === "invalid_response") {
        setBlocked(true);
        setError("The write result is uncertain. Check the current value before retrying.");
      } else setError(apiMessage(error));
    } finally {
      if (!request.signal.aborted) setBusy(false);
    }
  }

  const creating = selection.kind === "new";
  const loaded = creating || !!record;
  return <Dialog title={creating ? "New key" : "Key value"} busy={busy} dismiss={dismiss}>
    <form className="dialog-form" onSubmit={(event) => void submit(event)}>
      {loading && <p role="status">Loading value…</p>}
      {creating && <label>Key (hex)<input value={keyInput} onChange={(event) => setKeyInput(event.target.value)} disabled={busy} required /></label>}
      {record && <dl className="key-metadata">
        <div><dt>Revision</dt><dd>{record.revision}</dd></div>
        <div><dt>Expires at</dt><dd>{expirationLabel(record.expiresAt)}</dd></div>
        <div><dt>Size</dt><dd>{record.bytes.length} B</dd></div>
      </dl>}
      {loaded && <label>Value format<select value={format} disabled={busy} onChange={(event) => changeFormat(event.target.value as ValueFormat)}>
        {Object.entries(formats).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
      </select></label>}
      {loaded && <div className="key-value-field">
        <label htmlFor="raw-value">Value</label>
        <textarea id="raw-value" rows={7} value={text} spellCheck={false} readOnly={!canWrite || deleting}
          disabled={busy} onChange={(event) => { setEdited(true); setText(event.target.value); }} />
      </div>}
      {record && canWrite && !deleting && <label>Expiration<select value={expiry} disabled={busy}
        onChange={(event) => setExpiry(event.target.value)}>
        <option value="" disabled>Choose expiration for the replacement</option>
        <option value="none">No expiry</option><option value="duration">Set new TTL</option>
      </select></label>}
      {(creating || (record && canWrite && !deleting && expiry === "duration")) &&
        <label>TTL (milliseconds)<input inputMode="numeric" maxLength={20} value={ttl} disabled={busy}
          placeholder={creating ? "Optional" : undefined} onChange={(event) => setTTL(event.target.value)} /></label>}
      {deleting && <p>Delete this key at the displayed revision?</p>}
      {error && <p className="error" role="alert">{error}</p>}
      <div className="form-actions">
        <button type="button" className="secondary" disabled={busy} onClick={dismiss}>Close</button>
        {!creating && (blocked || (!loaded && !loading)) && <button type="button" className="secondary" onClick={reload}>Reload value</button>}
        {record && canWrite && !deleting && !blocked &&
          <button type="button" className="danger" disabled={busy} onClick={() => { setDeleting(true); setError(""); }}>Delete key</button>}
        {deleting && <button type="button" className="secondary" disabled={busy} onClick={() => setDeleting(false)}>Cancel delete</button>}
        {loaded && canWrite && <button disabled={busy || blocked || (!creating && !deleting && expiry === "")}
          className={deleting ? "danger" : undefined}>
          {creating ? "Create key" : deleting ? "Confirm delete" : "Save value"}
        </button>}
      </div>
    </form>
  </Dialog>;
}
