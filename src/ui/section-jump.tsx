import { ArrowDown } from "lucide-react";
import "./section-jump.css";

type SectionDestination = { id: string; label: string };

export function SectionJump({
  label,
  destinations,
}: {
  label: string;
  destinations: readonly SectionDestination[];
}) {
  function jump(id: string) {
    const target = document.getElementById(id);
    if (!target) return;
    target.focus({ preventScroll: true });
    target.scrollIntoView({ block: "start", inline: "nearest", behavior: "instant" });
  }

  return (
    <nav className="section-jump" aria-label={label}>
      <span className="section-jump-label">
        <ArrowDown size={14} aria-hidden="true" />
        Jump to
      </span>
      {destinations.map(({ id, label }) => (
        <button key={id} type="button" onClick={() => jump(id)}>
          {label}
        </button>
      ))}
    </nav>
  );
}
