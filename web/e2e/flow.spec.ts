import { expect, test } from "@playwright/test";

test("sign in, add a machine, configure, make a block and review", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => { if (m.type() === "error" && !m.text().includes("401")) errors.push(m.text()); });
  const shot = async (name: string) => { if (process.env["SHOTS"]) await page.screenshot({ path: `${process.env["SHOTS"]}/${name}.png`, fullPage: true }); };
  const unique = Date.now().toString(36);

  await page.goto("/");
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.locator("input[name=login]").fill("ada@example.com");
  await page.locator("input[name=password]").fill("password");
  await page.locator("button[type=submit]").click();
  await expect(page.getByRole("heading", { name: "What do you want to do?" })).toBeVisible();
  await shot("library");

  await page.getByRole("button", { name: "Machines" }).click();
  await page.getByRole("button", { name: "+ Add a group" }).click();
  await page.getByLabel("Group name").last().fill(`web_${unique}`);
  await page.getByRole("button", { name: "+ Add a machine" }).last().click();
  await page.getByLabel("Machine name").last().fill(`host-${unique}`);
  await page.getByRole("button", { name: "Save machines" }).click();
  await expect(page.getByText("Saved.")).toBeVisible();
  await shot("machines");

  // A new block whose user is asked for a value.
  await page.getByRole("button", { name: "Blocks", exact: true }).click();
  await page.getByRole("button", { name: "+ New block" }).click();
  await page.getByLabel("Block name").fill(`Tool ${unique}`);
  await page.getByRole("button", { name: "+ Add an action" }).click();
  await page.getByLabel("Search actions").fill("install");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("button", { name: "Save block" })).toBeDisabled();
  await page.getByLabel("Ask when run").check();
  await expect(page.getByText("package_name", { exact: true })).toBeVisible();
  await page.getByLabel("Default").fill("htop");
  await shot("block");
  await page.getByRole("button", { name: "Save block" }).click();
  await expect(page.getByText("Saved. Playbooks")).toBeVisible();

  // A new playbook that uses it, twice.
  await page.getByRole("button", { name: "Library" }).click();
  await page.getByRole("button", { name: "+ New playbook from blocks" }).click();
  await page.getByLabel("Playbook name").fill(`Book ${unique}`);
  await page.getByRole("button", { name: `+ Tool ${unique}` }).click();
  await page.getByRole("button", { name: `+ Tool ${unique}` }).click();
  await shot("build");
  await page.getByRole("button", { name: "3. Review" }).click();
  await expect(page.getByText("Choose at least one host group.")).toBeVisible();
  await page.getByRole("button", { name: "2. Configure" }).click();
  await page.getByRole("button", { name: `+ web_${unique} (1)` }).click();
  await page.getByLabel("Which package").fill("");
  await expect(page.getByText("This is required.")).toBeVisible();
  await page.getByLabel("Which package").fill("curl");
  await expect(page.locator(".yaml pre")).toContainText("package_name: curl");
  await shot("configure");
  await page.getByRole("button", { name: "Next: review" }).click();
  await expect(page.getByText("Ready to run.")).toBeVisible();
  await shot("review");

  // Autosave reached the server.
  await page.reload();
  await expect(page.locator(".yaml pre")).toContainText("package_name: curl");

  await page.setViewportSize({ width: 390, height: 844 });
  await shot("phone");
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  expect(errors).toEqual([]);
});
