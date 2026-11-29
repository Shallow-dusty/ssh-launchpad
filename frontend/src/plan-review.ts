import type { Plan } from "./types";
import type { Translate } from "./views";
import { escapeHtml } from "./browser-utils";

export function planReview(plan: Plan, t: Translate): string {
  return `<section><strong>${t("exactPlan")}</strong><ol>${(plan.actions ?? []).map(a => `<li>${escapeHtml(a.summary)} — ${escapeHtml(a.reason)} (${escapeHtml(a.risk)})</li>`).join("")}</ol>
    ${[...(plan.blockers ?? []), ...(plan.warnings ?? [])].map(s => `<p>${escapeHtml(s)}</p>`).join("")}
    <details><summary>${t("planDetails")}</summary><pre>${escapeHtml(JSON.stringify(plan, null, 2))}</pre></details></section>`;
}
