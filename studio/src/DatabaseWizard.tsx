import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { api, apiMessage, StudioApiError } from "./api.ts";
import type { Database, DatabaseSettings, StorageMode, StorageProfile } from "./api.ts";
import { Dialog } from "./Dialog.tsx";

export const modes: Record<StorageMode, { label: string; description: string }> = {
  memory: { label: "Memory", description: "Data stays in RAM and is lost when the database closes." },
  memory_persistent: { label: "Persistent memory", description: "Data stays in RAM and recovers from the write-ahead log and checkpoints." },
  lsm: { label: "LSM", description: "Data is stored in memory and on disk and can exceed the RAM budget." },
};

const profiles: Record<StorageProfile, { label: string; description: string }> = {
  cache: { label: "Cache", description: "Volatile storage with a bounded memory budget and eviction disabled by default." },
  balanced: { label: "Balanced", description: "Default resource limits and synchronous write-ahead logging." },
  read_optimized: { label: "Read optimized", description: "A larger memory budget, plus a block cache and larger Bloom filters in LSM mode." },
  write_optimized: { label: "Write optimized", description: "Group commit, a larger WAL segment, and a larger memory budget." },
  durable: { label: "Durable", description: "Synchronous WAL writes, disk headroom checks, and smaller WAL segments." },
  low_memory: { label: "Low memory", description: "A smaller memory budget with tighter record, batch, and file limits." },
};

function availableProfiles(mode: StorageMode): StorageProfile[] {
  if (mode === "memory") return ["cache"];
  return ["balanced", "read_optimized", "write_optimized", "durable", "low_memory"];
}

const numberFields = [
  ["max_memory_bytes", "Memory budget (bytes)", "1", "18446744073709551615"],
  ["max_key_bytes", "Maximum key (bytes)", "1", "4294967295"],
  ["max_value_bytes", "Maximum value (bytes)", "0", "4294967295"],
  ["max_batch_operations", "Maximum batch operations", "1", "4294967295"],
] as const;
const cacheField = ["block_cache_bytes", "Block cache (bytes)", "0", "18446744073709551615"] as const;

function readSettings(form: HTMLFormElement, mode: StorageMode): Partial<DatabaseSettings> {
  const data = new FormData(form);
  const settings: Partial<DatabaseSettings> = {};
  for (const [field, label, minimum, maximum] of mode === "lsm" ? [...numberFields, cacheField] : numberFields) {
    const raw = String(data.get(field) ?? "");
    if (raw === "") continue;
    if (!/^(0|[1-9][0-9]{0,19})$/.test(raw) || BigInt(raw) < BigInt(minimum) || BigInt(raw) > BigInt(maximum)) {
      throw new RangeError(`${label} must be a whole number between ${minimum} and ${maximum}.`);
    }
    settings[field] = raw;
  }
  const durability = data.get("durability");
  if (durability === "sync" || durability === "async" || durability === "interval" || durability === "group_commit") {
    settings.durability = durability;
  }
  const strategy = data.get("compaction_strategy");
  if (strategy === "leveled" || strategy === "size_tiered") settings.compaction_strategy = strategy;
  const compaction = data.get("automatic_compaction");
  if (compaction === "enabled" || compaction === "disabled") settings.automatic_compaction = compaction === "enabled";
  return settings;
}

export function DatabaseWizard({ bearer, dismiss, created }: {
  bearer: string; dismiss: () => void; created: (database: Database) => void;
}) {
  const [name, setName] = useState("");
  const [mode, setMode] = useState<StorageMode>("lsm");
  const [profile, setProfile] = useState<StorageProfile>("balanced");
  const [step, setStep] = useState<"profile" | "settings">("profile");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const pending = useRef<AbortController | null>(null);
  const settingsHeading = useRef<HTMLHeadingElement>(null);

  useEffect(() => () => pending.current?.abort(), []);
  useEffect(() => { if (step === "settings") settingsHeading.current?.focus(); }, [step]);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError("");
    if (step === "profile") {
      if (!/^[a-z0-9][a-z0-9_-]{0,62}$/.test(name)) {
        setError("Use 1–63 lowercase letters, digits, dashes or underscores, starting with a letter or digit.");
        return;
      }
      setStep("settings");
      return;
    }
    let settings: Partial<DatabaseSettings>;
    try {
      settings = readSettings(event.currentTarget, mode);
    } catch (error) {
      if (error instanceof RangeError) setError(error.message);
      return;
    }
    const request = new AbortController();
    pending.current = request;
    setBusy(true);
    try {
      const database = await api.createDatabase({ name, mode, profile, settings }, bearer, request.signal);
      if (!request.signal.aborted) created(database);
    } catch (error) {
      if (!request.signal.aborted) {
        let message = apiMessage(error);
        if (error instanceof StudioApiError && error.code === "conflict") message = "A database with this name already exists.";
        if (error instanceof StudioApiError && error.code === "invalid_argument") message = "The engine rejected these settings. Check the memory budget and limits for this profile.";
        setError(message);
      }
    } finally {
      if (!request.signal.aborted) setBusy(false);
    }
  }

  return <Dialog title="Create database" busy={busy} dismiss={dismiss}>
    <form className="dialog-form" onSubmit={(event) => void submit(event)}>
      {step === "profile" ? <div className="form-fields">
        <label>Database name<input value={name} onChange={(event) => setName(event.target.value)} required maxLength={63} /></label>
        <label>Storage mode<select value={mode} onChange={(event) => {
          const selected = event.target.value as StorageMode;
          setMode(selected);
          setProfile(availableProfiles(selected)[0]);
        }}>
          {Object.entries(modes).map(([value, mode]) => <option key={value} value={value}>{mode.label}</option>)}
        </select></label>
        <p>{modes[mode].description}</p>
        <label>Storage profile<select value={profile} onChange={(event) => setProfile(event.target.value as StorageProfile)}>
          {availableProfiles(mode).map((value) => <option key={value} value={value}>{profiles[value].label}</option>)}
        </select></label>
        <p>{profiles[profile].description}</p>
      </div> : <div className="form-fields">
        <h3 ref={settingsHeading} tabIndex={-1}>Settings for {name}</h3>
        <p>{modes[mode].label} · {profiles[profile].label}. Leave a field blank to use the profile setting.</p>
        <label>Memory budget (bytes)<input name="max_memory_bytes" inputMode="numeric" maxLength={20} disabled={busy} /></label>
        {mode !== "memory" && <><label>WAL durability<select name="durability" disabled={busy}>
          <option value="">Profile default</option><option value="sync">Synchronous</option>
          <option value="group_commit">Group commit</option><option value="interval">Interval</option><option value="async">Asynchronous</option>
        </select></label><p>Interval and asynchronous modes can lose recent acknowledged writes after a crash.</p></>}
        {mode === "lsm" && <>
          <label>Block cache (bytes)<input name="block_cache_bytes" inputMode="numeric" maxLength={20} disabled={busy} /></label>
          <label>Automatic compaction<select name="automatic_compaction" disabled={busy}>
            <option value="">Profile default</option><option value="enabled">Enabled</option><option value="disabled">Disabled</option>
          </select></label>
          <label>Compaction strategy<select name="compaction_strategy" disabled={busy}>
            <option value="">Profile default</option><option value="leveled">Leveled</option><option value="size_tiered">Size-tiered</option>
          </select></label>
        </>}
        <details>
          <summary>Advanced limits</summary>
          <div className="form-fields">
            {numberFields.slice(1).map(([field, label]) => <label key={field}>{label}
              <input name={field} inputMode="numeric" maxLength={10} disabled={busy} />
            </label>)}
          </div>
        </details>
      </div>}
      {error && <p className="error" role="alert">{error}</p>}
      <div className="form-actions">
        <button type="button" className="secondary" disabled={busy} onClick={dismiss}>Cancel</button>
        {step === "settings" && <button type="button" className="secondary" disabled={busy} onClick={() => { setStep("profile"); setError(""); }}>Back</button>}
        <button disabled={busy}>{step === "profile" ? "Next: settings" : busy ? "Creating…" : "Create database"}</button>
      </div>
    </form>
  </Dialog>;
}
