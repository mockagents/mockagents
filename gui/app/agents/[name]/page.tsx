import Link from "next/link";
import { notFound } from "next/navigation";

import {
  APIError,
  canReloadAgent,
  getAgent,
  getIdentity,
} from "@/lib/api";
import { flashedErrorDetail } from "@/lib/actionError";
import { takeFlash } from "@/lib/flash";
import { Icon } from "@/lib/icons";
import { Stat } from "../../Stat";
import { ReloadAgentButton, ReloadAgentFeedback } from "./AgentReload";
import { AgentTabs } from "./AgentTabs";
import { reloadAgentFromDetail } from "./reloadAction";

type PageProps = {
  params: Promise<{ name: string }>;
  searchParams: Promise<{ error?: string; reloaded?: string }>;
};

export default async function AgentDetailPage({ params, searchParams }: PageProps) {
  const { name } = await params;
  const { error: reloadError } = await searchParams;
  const detailPath = `/agents/${encodeURIComponent(name)}`;
  let definition: Record<string, unknown>;
  try {
    definition = await getAgent(name);
  } catch (err) {
    if (err instanceof APIError && err.status === 404) {
      notFound();
    }
    throw err;
  }

  const metadata = (definition.metadata ?? {}) as Record<string, unknown>;
  const spec = (definition.spec ?? {}) as Record<string, unknown>;
  const behavior = (spec.behavior ?? {}) as Record<string, unknown>;
  const scenarios = Array.isArray(behavior.scenarios) ? behavior.scenarios : [];
  const tools = Array.isArray(spec.tools) ? spec.tools : [];
  const streaming = (behavior.streaming ?? {}) as Record<string, unknown>;
  const chaos = (behavior.chaos ?? {}) as Record<string, unknown>;
  const streamingOn = streaming.enabled === true;
  const chaosOn = chaos.enabled === true;
  const tags = Array.isArray(metadata.tags) ? metadata.tags.map(String) : [];
  const displayName = String(metadata.name ?? name);
  const description = metadata.description != null ? String(metadata.description) : "";

  // The route-level capability alone is insufficient: tenant editors can read
  // a shared global fallback but only Platform may mutate it. Match the
  // handler's owner-aware policy before offering the action. An unavailable
  // identity is not proof of authority, so the control stays hidden.
  let reloadAllowed = false;
  try {
    const identity = await getIdentity();
    const ownerTenantId = metadata.tenant_id === undefined ? "" : metadata.tenant_id;
    reloadAllowed = canReloadAgent(identity, ownerTenantId);
  } catch {
    reloadAllowed = false;
  }

  // Both outcomes are single-use server-side results. A URL can select only
  // fixed error copy; it is never proof that the reload succeeded and cannot
  // provide upstream detail.
  let reloadErrorDetail: string | null = null;
  let reloaded = false;
  const flashRaw = await takeFlash();
  if (flashRaw) {
    try {
      const flashData = JSON.parse(flashRaw) as unknown;
      if (reloadError) {
        reloadErrorDetail = flashedErrorDetail(flashData);
      } else if (flashData && typeof flashData === "object") {
        const result = (flashData as { agentReload?: unknown }).agentReload;
        if (result && typeof result === "object") {
          const reloadResult = result as { path?: unknown; status?: unknown };
          reloaded = reloadResult.status === "reloaded" && reloadResult.path === detailPath;
        }
      }
    } catch {
      /* ignore malformed flash */
    }
  }

  const reloadAction = reloadAgentFromDetail.bind(null, name);

  return (
    <div>
      <Link href="/" className="btn btn-ghost btn-sm" style={{ marginLeft: -8, marginBottom: 10 }}>
        <Icon name="arrow-left" size={15} /> Agent catalog
      </Link>

      <div className="head-row mb-4">
        <div className="agent-icon" style={{ width: 44, height: 44, flex: "0 0 44px" }}>
          <Icon name="bot" size={22} />
        </div>
        <div className="grow">
          <div className="row gap-3" style={{ flexWrap: "wrap" }}>
            <h1 className="page-title">{displayName}</h1>
            {chaosOn && <span className="badge badge-warning">chaos active</span>}
          </div>
          <div className="row gap-2 mt-2" style={{ flexWrap: "wrap" }}>
            <span className="tag">{String(spec.protocol ?? "—")}</span>
            <span className="tag">{String(spec.model ?? "—")}</span>
            {tags.map((t) => (
              <span key={t} className="tag">
                {t}
              </span>
            ))}
          </div>
          {description && (
            <p className="page-lede" style={{ marginTop: 10 }}>
              {description}
            </p>
          )}
        </div>
        <div className="row gap-2">
          <Link
            href={`/agents/${encodeURIComponent(name)}/edit`}
            className="btn btn-outline btn-sm"
            title="Edit this agent's definition with a change preview"
          >
            <Icon name="file-code" size={15} /> Edit
          </Link>
          <ReloadAgentButton allowed={reloadAllowed} action={reloadAction} />
        </div>
      </div>

      <ReloadAgentFeedback error={reloadError} errorDetail={reloadErrorDetail} reloaded={reloaded} />

      <div className="grid grid-4 mb-6">
        <Stat icon="list-tree" label="Scenarios" value={String(scenarios.length)} sub="match rules" />
        <Stat icon="wrench" label="Tools" value={String(tools.length)} sub="simulated calls" />
        <Stat
          icon="wifi"
          label="Streaming"
          value={streamingOn ? "on" : "off"}
          sub={streamingOn ? `${String(streaming.chunk_size ?? "")} tok/chunk` : "non-streamed"}
        />
        <Stat
          icon="zap"
          label="Chaos"
          value={chaosOn ? "on" : "off"}
          sub={chaosOn ? "injecting faults" : "no faults"}
        />
      </div>

      <AgentTabs definition={definition} name={name} />
    </div>
  );
}
