import { expect, test } from "@playwright/test";
// @ts-expect-error Playwright supplies Node; the browser frontend has no Node ambient types.
import { readFile } from "node:fs/promises";
import type { WireDesktopJoinRequest } from "../../build/contracts/wire-types";

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem("ssh-launchpad-language", "zh-CN"));
});

test("live bridge reviews the access code, confirms selected components, and revokes only its session", async ({ page }) => {
  await page.addInitScript(() => {
    const fields = { calls: [] as string[], requests: [] as WireDesktopJoinRequest[], revoked: [] as unknown[][] };
    (window as any).assistAudit = fields;
    const preview = {
      token: "fixture-review-capability", sessionId: "fixture-session", expiresAt: new Date(Date.now() + 300000).toISOString(),
      expectedTailnet: "example.test", firewallPolicy: "scoped-assist",
      components: ["openssh", "tailscale", "ssh-hardening", "firewall", "telemetry"], logEndpoints: ["https://private.example.test/events"]
    };
    const report = {
      schemaVersion: 1, id: "fixture-apply", version: "1.0.0", stage: "apply", success: true, exitCode: 0,
      started: new Date().toISOString(), finished: new Date().toISOString(), profileName: "fixture",
      sessionId: preview.sessionId, manifestPath: "/synthetic/manifest.json", connection: {
        address: "100.64.0.42", port: 22, user: "示例用户", sshCommand: "ssh slp-test", sshConfig: 'Host slp-test\n    User "示例用户"', hostKeys: []
      }
    };
    (window as any).go = { main: { App: {
      DefaultProfile: async () => ({ name: "fixture" }),
      DiscoverPublicKeys: async () => [],
      ComponentDefaults: async () => ({ ids: preview.components }),
      PreviewAccessCode: async (raw: string) => {
        fields.calls.push(raw === "slp://assist.example.test/t/fixture#synthetic-seed" ? "review" : "bad input");
        return preview;
      },
      RunAccessSession: async (request: WireDesktopJoinRequest) => {
        fields.requests.push(request);
        return request.planDigest ? report : { ...report, stage: "plan", plan: {
          digest: "b".repeat(64), actions: [{ summary: "Fixture scoped rule", reason: "Fixture scope", risk: "medium" }]
        } };
      },
      RevokeAccessSession: async (...args: unknown[]) => {
        fields.revoked.push(args);
        return { ...report, stage: "revoke", connection: undefined };
      }
    } } };
  });
  await page.goto("/");
  await expect(page.getByRole("button", { name: "自定义配置（高级向导）" })).toBeVisible();
  await page.getByRole("button", { name: "我有接入码（一键协助）" }).click();
  await page.locator("#access-code").fill("slp://assist.example.test/t/fixture#synthetic-seed");
  await page.getByRole("button", { name: "读取协助设置" }).click();
  await expect(page.getByRole("heading", { name: "确认本次协助内容" })).toBeVisible();
  await expect(page.locator("#access-apply")).toBeDisabled();
  await expect(page.locator("body")).not.toContainText("synthetic-seed");
  await page.locator("#access-ack").check();
  await page.locator("#access-component-telemetry").uncheck();
  await expect(page.locator("#access-apply")).toBeDisabled();
  await page.locator("#access-firewall").selectOption("none");
  await page.locator("#access-ack").check();
  await page.locator("#access-apply").click();
  await expect(page.getByText(/Fixture scoped rule/).first()).toBeVisible();
  await expect(page.locator("#access-apply")).toBeDisabled();
  expect(await page.evaluate(() => (window as any).assistAudit.requests.length)).toBe(1);
  await page.locator("#access-ack").check();
  await page.locator("#access-firewall").selectOption("strict");
  await expect(page.getByText(/Fixture scoped rule/)).toHaveCount(0);
  await expect(page.locator("#access-apply")).toBeDisabled();
  await page.locator("#access-ack").check();
  await page.locator("#access-apply").click();
  await expect(page.locator("#access-apply")).toBeDisabled();
  await page.locator("#access-ack").check();
  await page.locator("#access-apply").click();
  await expect(page.getByRole("heading", { name: "协助设置已完成" })).toBeVisible();
  await page.getByText("查看 OpenSSH 配置").click();
  await expect(page.locator("pre")).toContainText('User "示例用户"');
  const audit = await page.evaluate(() => (window as any).assistAudit);
  expect(audit.calls).toEqual(["review"]);
  const initial = {
    token: "fixture-review-capability", selection: ["openssh", "tailscale", "ssh-hardening", "firewall"],
    firewallPolicy: "none", confirmed: true, waitSeconds: 180
  };
  const revised = { ...initial, firewallPolicy: "strict" };
  expect(audit.requests).toEqual([initial, revised, { ...revised, planDigest: "b".repeat(64) }]);
  await page.locator("#access-logout").uncheck();
  await page.locator("#access-revoke").click();
  await expect(page.locator("#confirm-dialog")).toBeVisible();
  await page.locator('#confirm-dialog button[value="ok"]').click();
  await expect(page.getByRole("heading", { name: "已结束协助" })).toBeVisible();
  await expect(page.locator("#access-revoke")).toHaveCount(0);
  expect(await page.evaluate(() => (window as any).assistAudit.revoked)).toEqual([["fixture-session", true, false]]);
});

test("advanced configuration exports the selected component cards and policy", async ({ page }) => {
  await page.goto("/");
  await page.locator("#advanced-link").click();
  await expect(page.locator("#advanced-component-tailscale")).toBeChecked();
  await page.locator("#advanced-component-tailscale").uncheck();
  await page.locator("#advanced-firewall").selectOption("none");
  const receipt = page.waitForEvent("download");
  await page.locator("#export-profile").click();
  const yaml = await readFile(await (await receipt).path(), "utf8");
  expect(yaml).toContain('firewallPolicy: "none"');
  expect(yaml).toContain('components:\n  - "openssh"');
  expect(yaml).not.toContain('- "tailscale"');
});
