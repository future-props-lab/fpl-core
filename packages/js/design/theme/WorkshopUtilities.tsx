/** @jsxRuntime automatic */
import "./workshop-utilities.css";
import { ThemeToggle } from "./ThemeToggle";

export function WorkshopUtilities() {
  return (
    <div className="studio-workshop-utilities">
      <div className="studio-header-theme">
        <ThemeToggle compact />
      </div>
    </div>
  );
}
