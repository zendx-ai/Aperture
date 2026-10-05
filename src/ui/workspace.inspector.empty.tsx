import { Monitor } from "lucide-react";
export function InspectorEmpty({ tab }: { tab: "inspect" | "collect" | "write" }) {
  return (
    <div className="inspector-empty">
      <Monitor size={27} />
      <h3>Start a session</h3>
      <p>
        {tab === "collect"
          ? "Collect records from a real page and preserve their sources."
          : tab === "write"
            ? "Prepare an action and define how its outcome will be checked."
            : "Observe a page and act on its current elements."}
      </p>
    </div>
  );
}
