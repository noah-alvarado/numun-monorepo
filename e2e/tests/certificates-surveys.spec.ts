import { readFile } from "node:fs/promises";

import type { Page } from "@playwright/test";

import { expect, test } from "../fixtures";
import {
  createDelegate,
  createDelegation,
  rpc,
  uniqueSchool,
  uniqueSurname,
} from "../support/api";
import { seedUsers } from "../support/seed";

// Certificate PDFs and feedback surveys (API.md §10.16–§10.17).

async function downloadPdf(page: Page, button: () => Promise<void>) {
  const [file] = await Promise.all([page.waitForEvent("download"), button()]);
  const body = await readFile((await file.path())!, "latin1");
  expect(body.startsWith("%PDF-")).toBe(true);
  return {
    name: file.suggestedFilename(),
    pages: body.split("/Type /Page\n").length - 1,
  };
}

test("staff print certificates; advisors wait for the conference", async ({
  page,
  signInAs,
  newAdvisor,
  step,
}) => {
  const school = uniqueSchool("Certs");
  const delegation = await createDelegation(newAdvisor.id, school);
  const present = await createDelegate(
    newAdvisor.id,
    delegation.id,
    "Ada",
    uniqueSurname(),
  );
  await createDelegate(newAdvisor.id, delegation.id, "Absent", uniqueSurname());
  await rpc(seedUsers.admin.id, "DelegateService/CheckIn", {
    delegateId: present.id,
  });
  const row = () => page.getByRole("listitem").filter({ hasText: school });

  await signInAs(newAdvisor);
  await step(
    "the advisor's certificates open with the conference",
    async () => {
      await page.getByRole("button", { name: /^Certificates/ }).click();
      await expect(page).toHaveURL(/\/certificates$/);
      await expect(page.getByText(/Certificates open on/)).toBeVisible();
      await expect(
        row().getByRole("button", { name: "Participation" }),
      ).toBeDisabled();
    },
  );

  await signInAs("admin");
  await step("admin prints the checked-in delegate", async () => {
    await page.goto("/certificates");
    const pdf = await downloadPdf(page, () =>
      row().getByRole("button", { name: "Participation" }).click(),
    );
    expect(pdf.name).toMatch(/^participation-e2e-certs-[0-9a-f]{8}\.pdf$/);
    expect(pdf.pages).toBe(1);
  });

  await step("or everyone on the roster", async () => {
    await page
      .getByRole("checkbox", {
        name: "Include delegates who haven't checked in",
      })
      .check();
    const pdf = await downloadPdf(page, () =>
      row().getByRole("button", { name: "Participation" }).click(),
    );
    expect(pdf.pages).toBe(2);
  });

  await step("a delegation without awards gets a message", async () => {
    await row().getByRole("button", { name: "Awards" }).click();
    await expect(page.getByRole("alert")).toHaveText(
      "No awards have been recorded yet.",
    );
  });
});

test("admin runs a survey; an advisor and a delegate answer", async ({
  page,
  browser,
  signInAs,
  newAdvisor,
  step,
}) => {
  await createDelegation(newAdvisor.id, uniqueSchool("Survey"));
  const title = `E2E Feedback ${uniqueSurname()}`;

  await signInAs("admin");
  await step("admin drafts and opens a survey", async () => {
    await page.getByRole("button", { name: /^Surveys/ }).click();
    await expect(page).toHaveURL(/\/admin\/surveys$/);
    const form = page.getByRole("form", { name: "New survey" });
    await form.getByLabel("Title").fill(title);
    await form.getByRole("button", { name: "Create draft" }).click();
    await expect(page).toHaveURL(/\/admin\/surveys\/[0-9a-f-]+$/);
    await expect(
      page.getByText("Draft · Advisors and delegates"),
    ).toBeVisible();
    await page.getByRole("button", { name: "Open survey" }).click();
    await expect(page.getByText("Open · Advisors and delegates")).toBeVisible();
  });
  const link = await page
    .getByRole("textbox", { name: "Delegate survey link" })
    .inputValue();
  expect(link).toMatch(/\/s\/[0-9a-f-]+\?t=[0-9a-f]{32}$/);
  const surveyUrl = page.url();

  await signInAs(newAdvisor);
  await step("the advisor answers", async () => {
    await page.goto("/surveys");
    const card = page.getByRole("listitem").filter({ hasText: title });
    await expect(
      card.getByRole("textbox", { name: "Delegate survey link" }),
    ).toHaveValue(link);
    await card.getByRole("button", { name: "Answer" }).click();
    await page.getByRole("button", { name: "Submit" }).click();
    await expect(page.getByText("Please answer this question.")).toBeVisible();
    await page.getByRole("radio", { name: "4" }).check();
    await page
      .getByRole("textbox", {
        name: "What should we do differently next year?",
      })
      .fill("More committee time");
    await page.getByRole("button", { name: "Submit" }).click();
    await expect(page.getByText("Thanks — your answers are in.")).toBeVisible();
    await page.getByRole("button", { name: "Back to surveys" }).click();
    await expect(
      page.getByRole("listitem").filter({ hasText: title }),
    ).toContainText("Answered — thank you");
  });

  const delegate = await browser.newPage();
  await step(
    "a delegate answers anonymously from the link",
    async () => {
      await delegate.goto(link);
      await expect(
        delegate.getByRole("heading", { name: title }),
      ).toBeVisible();
      await delegate.getByRole("radio", { name: "5" }).check();
      await delegate.getByRole("button", { name: "Submit" }).click();
      await expect(
        delegate.getByText("Thanks — your answers are in."),
      ).toBeVisible();
    },
    delegate,
  );

  await signInAs("admin");
  await step("admin reads the results and closes the survey", async () => {
    await page.goto(surveyUrl);
    await expect(
      page.getByRole("heading", { name: /Results · 1 advisor, 1 delegate/ }),
    ).toBeVisible();
    await expect(page.getByText("Average 4.5 / 5")).toBeVisible();
    await expect(page.getByText("More committee time")).toBeVisible();
    await page.getByRole("button", { name: "Close survey" }).click();
    await expect(
      page.getByText("Closed · Advisors and delegates"),
    ).toBeVisible();
  });

  await step(
    "the delegate link stops working",
    async () => {
      await delegate.goto(link);
      await expect(
        delegate.getByText(/isn't valid or the survey has closed/),
      ).toBeVisible();
    },
    delegate,
  );
  await delegate.close();
});
