import { useEffect, useState, type ReactNode } from "react";
import { moveTab } from "./common";
const tabs = ["details", "inspect", "collect", "write"] as const;
export function WorkspaceInspector({
  revealDetails,
  ...panels
}: Record<(typeof tabs)[number], ReactNode> & { revealDetails?: boolean }) {
  const [selected, setInspector] = useState<(typeof tabs)[number]>("details");
  const inspector = revealDetails ? "details" : selected;
  useEffect(() => {
    if (revealDetails) setInspector("details");
  }, [revealDetails]);
  return (
    <aside className="inspector-pane" aria-label="Session inspector">
      <div className="inspector-tabs" role="tablist" aria-label="Inspector views">
        {tabs.map((tab) => (
          <button
            key={tab}
            id={`inspector-tab-${tab}`}
            role="tab"
            aria-selected={inspector === tab}
            aria-controls={`inspector-panel-${tab}`}
            tabIndex={inspector === tab ? 0 : -1}
            onKeyDown={(event) => moveTab(event, tabs, tab, setInspector, "inspector-tab-")}
            onClick={() => setInspector(tab)}
          >
            {tab.charAt(0).toUpperCase() + tab.slice(1)}
          </button>
        ))}
      </div>
      {tabs.map((tab) => (
        <div
          key={tab}
          className="inspector-content"
          id={`inspector-panel-${tab}`}
          role="tabpanel"
          aria-labelledby={`inspector-tab-${tab}`}
          hidden={inspector !== tab}
        >
          {panels[tab]}
        </div>
      ))}
    </aside>
  );
}
