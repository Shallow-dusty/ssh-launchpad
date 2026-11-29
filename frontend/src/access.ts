import type { WireDesktopJoinPreview, WireFirewallPolicy } from "../../build/contracts/wire-types";
import { planReview } from "./plan-review";
import { escapeHtml } from "./browser-utils";
import type { ControllerContext } from "./controller-context";
import type { AppState } from "./state";
import type { Translate } from "./views";

const labels: Record<string, "componentOpenSSH" | "componentTailscale" | "componentHardening" | "componentFirewall" | "componentTelemetry"> = {
  openssh: "componentOpenSSH", tailscale: "componentTailscale",
  "ssh-hardening": "componentHardening", firewall: "componentFirewall", telemetry: "componentTelemetry"
};

export function componentCards(prefix: string, available: string[], selected: string[], policy: WireFirewallPolicy, t: Translate, busy = false): string {
  return `
    <fieldset class="component-fieldset" ${busy ? "disabled" : ""}>
      <legend>${t("componentTitle")}</legend>
      <div class="component-grid">
        ${available.filter((id) => Object.hasOwn(labels, id)).map((id) => `
          <label class="component-card">
            <input id="${prefix}-component-${id}" type="checkbox" data-${prefix}-component="${id}" ${selected.includes(id) ? "checked" : ""}/>
            <span>${t(labels[id]!)}</span>
          </label>`).join("")}
      </div>
      <label class="field"><span>${t("firewallPolicyLabel")}</span>
        <select id="${prefix}-firewall">
          <option value="strict" ${policy === "strict" ? "selected" : ""}>${t("firewallStrict")}</option>
          <option value="scoped-assist" ${policy === "scoped-assist" ? "selected" : ""}>${t("firewallScoped")}</option>
          <option value="none" ${policy === "none" ? "selected" : ""}>${t("firewallNone")}</option>
        </select>
      </label>
    </fieldset>`;
}

export function renderAccess(state: AppState, t: Translate): string {
  const preview = state.accessPreview;
  const report = state.accessReport;
  const plan = report?.stage === "plan" ? report.plan : undefined;
  const blocked = plan && (!plan.digest || plan.requiresPrivilegedReview || plan.blockers?.length);
  const summary = `${state.accessError ? `<p role="alert" class="access-error">${escapeHtml(state.accessError)}</p>` : ""}
    ${report?.humanAction ? `<div class="info-note" role="status">${escapeHtml(report.humanAction.instruction)}</div>` : ""}
    ${(report?.warnings ?? []).map((message) => `<p class="small-note">${escapeHtml(message)}</p>`).join("")}`;
  return `<div class="wizard-header">
    <button id="access-back" class="text-button" ${state.busy ? "disabled" : ""}>${t("backHome")}</button>
    <h1>${t("accessEntry")}</h1>
  </div>
  <section class="panel access-panel" aria-busy="${state.busy}">
    ${state.backend ? "" : `<p class="small-note">${t("accessPreviewMode")}</p>`}
    ${preview ? `
      <h2>${t("accessReview")}</h2>
      <p>${t("accessSessionLabel")}: <code>${escapeHtml(preview.sessionId)}</code></p>
      <p>Tailnet: <code>${escapeHtml(preview.expectedTailnet)}</code></p>
      ${preview.logEndpoints?.length ? `<p class="small-note">${t("accessTelemetryDestination")} ${preview.logEndpoints.map(escapeHtml).join(", ")}</p>` : ""}
      ${componentCards("access", preview.components ?? [], state.accessSelected, state.accessFirewall, t, state.busy)}
      ${plan ? planReview(plan, t) : ""}
      <p class="small-note">${t("accessConsentDetails")}</p>
      <label class="check-row"><input id="access-ack" type="checkbox" ${state.accessAcknowledged ? "checked" : ""} ${state.busy || blocked ? "disabled" : ""}/><span>${t(plan ? "accessConsent" : "accessPlanConsent")}</span></label>
      <div class="toolbar"><button id="access-apply" class="button primary" ${state.busy || !state.accessAcknowledged ? "disabled" : ""}>${t(plan ? "accessApply" : "accessReviewAction")}</button></div>
    ` : report ? `
      <h2>${t(report.stage === "revoke" && report.success ? "accessRevoked" : report.success ? "accessReady" : "accessAttention")}</h2>
      ${report.connection ? `<div class="command-box"><code>${escapeHtml(report.connection.sshCommand)}</code></div>
        <details><summary>${t("accessConnectionConfig")}</summary><pre>${escapeHtml(report.connection.sshConfig)}</pre></details>`
        : ""}
      ${(report.humanAction || report.reasonCode === "plan_changed") && report.sessionId ? `<button id="access-resume" class="button secondary" ${state.busy ? "disabled" : ""}>${t("accessResume")}</button>` : ""}
      ${report.sessionId && ((report.stage === "revoke" ? !report.success : (report.manifestPath || report.success))) ? `<div class="toolbar">
        <label class="check-row"><input id="access-logout" type="checkbox" ${state.accessLogout ? "checked" : ""} ${state.busy ? "disabled" : ""}/><span>${t("accessLogout")}</span></label>
        <button id="access-revoke" class="button secondary" ${state.busy ? "disabled" : ""}>${t("accessRevoke")}</button></div>` : ""}
    ` : `
      <h2>${t("accessCodeLabel")}</h2>
      <p class="muted">${t("accessCodeHint")}</p>
      <form id="access-form">
        <label class="field"><span>${t("accessCodeLabel")}</span><input id="access-code" type="password" maxlength="4096" required autocomplete="off" spellcheck="false" ${state.busy ? "disabled" : ""}/></label>
        <label class="field"><span>${t("accessHubLabel")}</span><input id="access-hub" type="text" maxlength="2048" placeholder="https://assist.example.test" autocomplete="off" spellcheck="false" ${state.busy ? "disabled" : ""}/></label>
        <button class="button primary" type="submit" ${state.busy ? "disabled" : ""}>${t("accessPreview")}</button>
      </form>
    `}
    ${summary}
    ${state.busy ? `<p role="status">${t("accessBusy")}</p>` : ""}
  </section>`;
}

export function createAccess(context: ControllerContext, home: () => void) {
  const { state, backend, renderPage, t, feedback } = context;
  function preview(value: WireDesktopJoinPreview) {
    state.accessPreview = value;
    state.accessSelected = [...(value.components ?? [])];
    state.accessFirewall = value.firewallPolicy;
    state.accessAcknowledged = false;
    state.accessReport = undefined;
  }
  async function task(fn: () => Promise<void>) {
    if (state.busy) return;
    state.busy = true;
    state.accessError = "";
    renderPage();
    try {
      await fn();
    } catch {
      state.accessError = t("accessFailure");
    } finally {
      state.busy = false;
      renderPage();
    }
  }
  function start() {
    state.view = "access";
    renderPage();
  }
  function back() {
    if (state.busy) return;
    if (state.accessPreview) void backend.discardAccessCode(state.accessPreview.token).catch(() => {});
    state.accessPreview = undefined;
    if (state.accessReport?.stage === "plan") state.accessReport = undefined;
    state.accessError = "";
    home();
  }
  function bind() {
    document.querySelector("#access-back")?.addEventListener("click", back);
    document.querySelector("#access-form")?.addEventListener("submit", (event) => {
      event.preventDefault();
      const code = document.querySelector<HTMLInputElement>("#access-code")!.value.trim();
      const hub = document.querySelector<HTMLInputElement>("#access-hub")!.value.trim();
      // Clear the secret before any rerender or await. It is never put in UI state.
      document.querySelector<HTMLInputElement>("#access-code")!.value = "";
      void task(async () => preview(await backend.previewAccessCode(code, hub)));
    });
    document.querySelectorAll<HTMLInputElement>("[data-access-component]").forEach((input) => input.addEventListener("change", () => {
      const id = input.dataset.accessComponent!;
      state.accessSelected = input.checked ? [...state.accessSelected, id] : state.accessSelected.filter((value) => value !== id);
      invalidateAcknowledgment();
    }));
    document.querySelector<HTMLSelectElement>("#access-firewall")?.addEventListener("change", (event) => {
      state.accessFirewall = (event.currentTarget as HTMLSelectElement).value as WireFirewallPolicy;
      invalidateAcknowledgment();
    });
    document.querySelector<HTMLInputElement>("#access-ack")?.addEventListener("change", (event) => {
      state.accessAcknowledged = (event.currentTarget as HTMLInputElement).checked;
      document.querySelector<HTMLButtonElement>("#access-apply")!.disabled = !state.accessAcknowledged;
    });
    document.querySelector("#access-apply")?.addEventListener("click", () => {
      if (!state.accessAcknowledged || !state.accessPreview) return;
      const plan = state.accessReport?.stage === "plan" ? state.accessReport.plan : undefined;
      if (plan && (!plan.digest || plan.blockers?.length || plan.requiresPrivilegedReview)) return;
      const request = { token: state.accessPreview.token, selection: [...state.accessSelected],
        ...(plan ? { planDigest: plan.digest } : {}), firewallPolicy: state.accessFirewall, confirmed: true, waitSeconds: 180 };
      void task(async () => {
        const report = await backend.runAccessSession(request);
        state.accessAcknowledged = false;
        if (!plan && report.success && (report.stage !== "plan" || !report.plan)) throw new Error("Missing plan");
        if (report.stage !== "plan" || !report.success || !report.plan) state.accessPreview = undefined;
        state.accessReport = report;
        if (!report.success && !report.humanAction) state.accessError = report.error ?? t("accessFailure");
      });
    });
    document.querySelector("#access-resume")?.addEventListener("click", () => {
      if (state.accessReport?.sessionId) {
        const id = state.accessReport.sessionId;
        void task(async () => preview(await backend.resumeAccessSession(id)));
      }
    });
    document.querySelector<HTMLInputElement>("#access-logout")?.addEventListener("change", (event) => {
      state.accessLogout = (event.currentTarget as HTMLInputElement).checked;
    });
    document.querySelector("#access-revoke")?.addEventListener("click", async () => {
      const id = state.accessReport?.sessionId;
      if (!id || !await feedback.confirmDialog(t("accessRevoke"), t("accessRevokeConfirm"))) return;
      await task(async () => {
        state.accessReport = await backend.revokeAccessSession(id, true, state.accessLogout);
        if (!state.accessReport.success) state.accessError = state.accessReport.error ?? t("accessFailure");
      });
    });
  }
  function invalidateAcknowledgment() {
    state.accessAcknowledged = false;
    if (state.accessReport) {
      state.accessReport = undefined;
      renderPage();
      return;
    }
    const confirm = document.querySelector<HTMLInputElement>("#access-ack");
    const run = document.querySelector<HTMLButtonElement>("#access-apply");
    if (confirm) confirm.checked = false;
    if (run) run.disabled = true;
  }
  return { start, bind };
}
