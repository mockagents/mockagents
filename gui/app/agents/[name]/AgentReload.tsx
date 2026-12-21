import { Icon } from "@/lib/icons";
import { ErrorBanner } from "../../ErrorBanner";

interface ReloadAgentButtonProps {
  allowed: boolean;
  action: (formData: FormData) => void | Promise<void>;
}

/** Render the mutation only after identity, route capability, and ownership
 * checks agree that this caller can reload this specific agent. */
export function ReloadAgentButton({ allowed, action }: ReloadAgentButtonProps) {
  if (!allowed) return null;
  return (
    <form action={action}>
      <button
        type="submit"
        className="btn btn-outline btn-sm"
        title="Re-read this agent's YAML from disk"
      >
        <Icon name="refresh-cw" size={15} /> Reload
      </button>
    </form>
  );
}

interface ReloadAgentFeedbackProps {
  error?: string;
  errorDetail?: string | null;
  reloaded?: boolean;
}

/** Action outcomes come from server-side state: error codes select fixed copy,
 * while success and bounded upstream detail arrive through a one-time flash. */
export function ReloadAgentFeedback({
  error,
  errorDetail,
  reloaded,
}: ReloadAgentFeedbackProps) {
  return (
    <>
      <ErrorBanner code={error} title="Reload failed." detail={errorDetail} />
      {reloaded && (
        <div className="banner banner-ok" role="status">
          <strong>Reloaded.</strong> The running agent now uses its validated definition
          from disk.
        </div>
      )}
    </>
  );
}
