"use client";

import { useTransition } from "react";
import { toggleChoreAction } from "@/app/chores/actions";
import { toast } from "./Toasts";

/** The server action revalidates both the list row and the detail page. */
export function ChoreToggleButton({
  name,
  enabled,
}: {
  name: string;
  enabled: boolean;
}) {
  const [pending, startTransition] = useTransition();

  const flip = () => {
    const next = !enabled;
    startTransition(async () => {
      const result = await toggleChoreAction(name, next);
      if (result.error) {
        toast(result.error, "error");
        return;
      }
      toast(`${next ? "Enabled" : "Disabled"} ${name}`, "success");
    });
  };

  return (
    <button className="btn-secondary btn-sm" onClick={flip} disabled={pending}>
      {pending ? "Saving..." : enabled ? "Disable" : "Enable"}
    </button>
  );
}
