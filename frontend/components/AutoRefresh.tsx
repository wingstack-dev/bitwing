"use client";

import { useRouter } from "next/navigation";
import { useCallback } from "react";
import { useLiveRefresh } from "@/lib/useLiveRefresh";

/**
 * Re-renders the current route's server data on the live-refresh cadence.
 * Client component state (form drafts, open panels, filters) survives each one.
 */
export function AutoRefresh() {
  const router = useRouter();
  const refresh = useCallback(() => router.refresh(), [router]);
  useLiveRefresh(refresh);
  return null;
}
