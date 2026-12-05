import { useLayoutEffect, useRef } from "react";
import type { ReactNode } from "react";

export function Dialog({ title, busy, dismiss, children }: {
  title: string; busy: boolean; dismiss: () => void; children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const dialog = ref.current!;
    dialog.showModal();
    return () => dialog.close();
  }, []);

  return <dialog ref={ref} aria-labelledby="dialog-title" aria-busy={busy} onCancel={(event) => {
    event.preventDefault();
    if (!busy) dismiss();
  }}>
    <h2 id="dialog-title">{title}</h2>
    {children}
  </dialog>;
}
