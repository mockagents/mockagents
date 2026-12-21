"use server";

import { revalidatePath } from "next/cache";
import { redirect } from "next/navigation";

import { errorRedirect, withErrorCode } from "@/lib/actionError";
import { reloadAgent } from "@/lib/api";
import { setFlash } from "@/lib/flash";

/** Reload one agent and return to its detail page with a one-time result. */
export async function reloadAgentFromDetail(name: string, _formData: FormData): Promise<void> {
  const detailPath = `/agents/${encodeURIComponent(name)}`;
  try {
    await reloadAgent(name);
  } catch (err) {
    const to = await errorRedirect(detailPath, err);
    // fetchJSON throws a non-API error only when no trusted HTTP response is
    // available (for example a timeout). Give the operator a fixed recovery
    // hint instead of silently presenting the stale page as a success.
    return redirect(to ?? withErrorCode(detailPath, "unreachable"));
  }

  // Create proof of success only after the upstream reload completed. The
  // exact destination prevents this result from appearing on another agent.
  await setFlash(JSON.stringify({ agentReload: { path: detailPath, status: "reloaded" } }));
  revalidatePath(detailPath);
  redirect(detailPath);
}
