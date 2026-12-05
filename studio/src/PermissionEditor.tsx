import { useEffect, useRef, useState } from "react";
import { api, apiMessage, StudioApiError } from "./api.ts";
import type { Database, Grants, NamedKey, Permission } from "./api.ts";
import { Dialog } from "./Dialog.tsx";

export function PermissionEditor({ database, bearer, dismiss }: {
  database: Database; bearer: string; dismiss: () => void;
}) {
  const [keys, setKeys] = useState<NamedKey[]>();
  const [reviewed, setReviewed] = useState<Grants>({});
  const [draft, setDraft] = useState<Grants>({});
  const [confirmation, setConfirmation] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const submission = useRef<AbortController | null>(null);
  useEffect(() => () => submission.current?.abort(), []);

  useEffect(() => {
    const request = new AbortController();
    void Promise.all([api.listNamedKeys(bearer, request.signal), api.getGrants(database, bearer, request.signal)]).then(
      ([catalog, grants]) => {
        if (request.signal.aborted) return;
        const ids = new Set(catalog.map(({ id }) => id));
        if (Object.keys(grants).some((id) => !ids.has(id))) {
          setError("Named keys or grants changed. Reload grants to review the current assignments.");
          return;
        }
        setKeys(catalog);
        setReviewed(grants);
        setDraft(grants);
      },
      (error: unknown) => { if (!request.signal.aborted) setError(apiMessage(error)); },
    );
    return () => request.abort();
  }, [database, bearer, attempt]);

  const changed = Object.keys(reviewed).length !== Object.keys(draft).length ||
    Object.entries(reviewed).some(([id, role]) => draft[id] !== role);

  function update(id: string, role: Permission | "") {
    const next = { ...draft };
    if (role) next[id] = role;
    else delete next[id];
    setDraft(next);
    setConfirmation(false);
    setSaved(false);
    setError("");
  }

  function reload() {
    setKeys(undefined);
    setConfirmation(false);
    setSaved(false);
    setError("");
    setAttempt((value) => value + 1);
  }

  async function save() {
    if (!changed || !confirmation || !keys || submission.current) return;
    if (Object.keys(draft).length > 32) {
      setError("Assign grants to at most 32 keys per database.");
      return;
    }
    const request = new AbortController();
    submission.current = request;
    setBusy(true);
    setError("");
    setSaved(false);
    try {
      const grants = await api.saveGrants(database, draft, reviewed, bearer, request.signal);
      if (request.signal.aborted) return;
      setReviewed(grants);
      setDraft(grants);
      setConfirmation(false);
      setSaved(true);
    } catch (error) {
      if (!request.signal.aborted) setError(error instanceof StudioApiError && error.status === 409
        ? "The database or its grants changed. Reload grants before saving again." : apiMessage(error));
    } finally {
      submission.current = null;
      if (!request.signal.aborted) setBusy(false);
    }
  }

  return <Dialog title={`Permissions for ${database.name}`} busy={busy} dismiss={dismiss}>
    <form className="dialog-form" onSubmit={(event) => { event.preventDefault(); void save(); }}>
      {!keys && !error && <p role="status">Loading named keys and grants…</p>}
      {keys?.length === 0 && <p>No named API keys are registered.</p>}
      {!!keys?.length && <div className="table-wrap" tabIndex={0} role="region" aria-label="Named key grants">
        <table>
          <thead><tr><th scope="col">Named key</th><th scope="col">Database permission</th></tr></thead>
          <tbody>{keys.map(({ id, name }) => <tr key={id}>
            <th scope="row">{name}</th>
            <td><select aria-label={`Permission for ${name}`} value={draft[id] ?? ""} disabled={busy}
              onChange={(event) => update(id, event.target.value as Permission | "")}>
              <option value="">No access</option><option value="read">Read</option>
              <option value="write">Read and write</option><option value="admin">Database administrator</option>
            </select></td>
          </tr>)}</tbody>
        </table>
      </div>}
      {changed && <label className="schema-confirm"><input type="checkbox" checked={confirmation} disabled={busy}
        onChange={(event) => setConfirmation(event.target.checked)} />Confirm grant changes</label>}
      {error && <p role="alert" className="error">{error}</p>}
      {saved && <p role="status">Permissions saved.</p>}
      <div className="form-actions">
        <button type="button" className="secondary" disabled={busy} onClick={dismiss}>Close</button>
        <button type="button" className="secondary" disabled={busy} onClick={reload}>Reload grants</button>
        <button disabled={busy || !confirmation || !changed}>Save grants</button>
      </div>
    </form>
  </Dialog>;
}
