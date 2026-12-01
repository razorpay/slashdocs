import { expect, renderedDocument, reviewerOn, test, uniqueName } from "./fixtures";

// A Markdown document shows as a page that the server makes. People comment
// on its text, and do not type in it. A push shows after the reader asks.

test("a Markdown document shows as a styled page, and says why Edit mode is off", async ({
  page,
  slashdocs,
}) => {
  const title = uniqueName("Markdown");
  const document = await slashdocs.createDocument(
    title,
    `# ${title}\n\nShip **it** on Monday.\n\n> [!WARNING]\n> Do not roll back.\n\n\`\`\`go\nfunc main() {}\n\`\`\`\n`,
    "plan.md",
  );
  expect((await slashdocs.getDocument(document.id)).format).toBe("markdown");
  await page.goto(`/app/d/${document.id}`);
  const doc = renderedDocument(page);
  await expect(doc.locator("h1")).toHaveText(title);
  await expect(
    doc.locator("p", { hasText: "Ship it on Monday." }).locator("strong"),
  ).toHaveText("it");
  await expect(doc.locator('.callout[data-kind="warning"]')).toContainText(
    "Do not roll back.",
  );
  await expect(doc.locator("code.language-go .kd")).toHaveText("func");
  await expect(page.getByRole("button", { name: "Edit" })).toHaveAttribute(
    "aria-disabled",
    "true",
  );
});

test("a push of a Markdown document shows when the reader asks for the latest", async ({
  page,
  slashdocs,
}) => {
  const title = uniqueName("Markdown push");
  const document = await slashdocs.createDocument(
    title,
    `# ${title}\n\nFirst draft.\n`,
    "notes.md",
  );
  await page.goto(`/app/d/${document.id}`);
  const doc = renderedDocument(page);
  await expect(doc.getByText("First draft.")).toBeVisible();

  await slashdocs.pushVersion(document.id, `# ${title}\n\nSecond **draft**.\n`);
  await page.getByRole("button", { name: "Show the latest" }).click();
  await expect(doc.locator("strong", { hasText: "draft" })).toBeVisible();
  await expect(doc.getByText("First draft.")).toHaveCount(0);
});

test("the contents of a long Markdown document take the reader to a section, and hold no text", async ({
  page,
  slashdocs,
}) => {
  await page.setViewportSize({ width: 1920, height: 900 });
  const title = uniqueName("Markdown contents");
  const filler = "Words that fill the section.\n\n".repeat(30);
  const document = await slashdocs.createDocument(
    title,
    `# ${title}\n\n## One\n\n${filler}## Two\n\n${filler}## Three\n\n${filler}`,
    "long.md",
  );
  await page.goto(`/app/d/${document.id}`);
  const doc = renderedDocument(page);
  const contents = doc.getByRole("navigation", { name: "Contents" });
  await expect(contents).toBeVisible();
  await expect(contents).toHaveText("");
  await contents.getByRole("link", { name: "Three" }).click();
  await expect(doc.locator("h2#three")).toBeInViewport();
  await expect(contents.getByRole("link", { name: "Three" })).toHaveAttribute(
    "aria-current",
    "true",
  );
});

test("the tasks of a Markdown document are shared: a check shows to each reader, and stays", async ({
  context,
  page,
  slashdocs,
}) => {
  const title = uniqueName("Markdown tasks");
  const document = await slashdocs.createDocument(
    title,
    `# ${title}\n\n- [x] Write the plan\n- [ ] Ship it\n- [ ] Tell the team\n`,
    "tasks.md",
  );
  const other = await context.newPage();
  const otherStream = other
    .waitForEvent(
      "websocket",
      (socket) =>
        new URL(socket.url()).pathname === `/v1/documents/${document.id}/live`,
    )
    .then((socket) => socket.waitForEvent("framereceived"));
  await page.goto(`/app/d/${document.id}`);
  await other.goto(`/app/d/${document.id}`);
  const list = renderedDocument(page).locator("ul");
  const otherBox = renderedDocument(other).getByRole("checkbox").nth(1);
  await expect(list).toHaveAttribute("data-progress", "1 of 3 done");
  await expect(otherBox).not.toBeChecked();
  await otherStream;

  await renderedDocument(page).getByRole("checkbox").nth(1).check();
  await expect(list).toHaveAttribute("data-progress", "2 of 3 done");
  await expect(otherBox).toBeChecked();

  await page.reload();
  await expect(renderedDocument(page).getByRole("checkbox").nth(1)).toBeChecked();
});

test("a check follows its task when an agent edits the text and adds tasks around it", async ({
  page,
  slashdocs,
}) => {
  const title = uniqueName("Markdown follow");
  const document = await slashdocs.createDocument(
    title,
    `# ${title}\n\n- [ ] Write the plan\n- [ ] Ship it\n`,
    "follow.md",
  );
  await page.goto(`/app/d/${document.id}`);
  const doc = renderedDocument(page);
  await doc
    .getByRole("listitem")
    .filter({ hasText: "Ship it" })
    .getByRole("checkbox")
    .check();
  await expect
    .poll(async () => Object.keys(await slashdocs.listKV(document.id)))
    .toHaveLength(1);

  await slashdocs.pushVersion(
    document.id,
    `# ${title}\n\n- [ ] Book the room\n- [ ] Write the plan\n- [ ] Ship it on Monday\n- [ ] Ship docs\n`,
  );
  await page.getByRole("button", { name: "Show the latest" }).click();
  const task = (text: string) =>
    doc.getByRole("listitem").filter({ hasText: text }).getByRole("checkbox");
  await expect(task("Ship it on Monday")).toBeChecked();
  await expect(task("Book the room")).not.toBeChecked();
  await expect(task("Ship docs")).not.toBeChecked();
  await expect(task("Write the plan")).not.toBeChecked();
});

test("the controls of an MDX document keep the choice and the text of the reader", async ({
  page,
  slashdocs,
}) => {
  const title = uniqueName("MDX controls");
  const document = await slashdocs.createDocument(
    title,
    `# ${title}\n\n<Choice name="status" options="Todo, Doing, Done" value="Todo" />\n\n<Field label="Owner" />\n`,
    "plan.mdx",
  );
  await page.goto(`/app/d/${document.id}`);
  const doc = renderedDocument(page);
  await expect(doc.getByRole("button", { name: "Todo" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await doc.getByRole("button", { name: "Done" }).click();
  await doc.getByRole("textbox", { name: "Owner" }).fill("Ana");
  await doc.getByRole("textbox", { name: "Owner" }).press("Enter");
  await expect
    .poll(async () => (await slashdocs.listKV(document.id))["field:owner"])
    .toBe("Ana");

  await page.reload();
  await expect(doc.getByRole("button", { name: "Done" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await expect(doc.getByRole("button", { name: "Todo" })).toHaveAttribute(
    "aria-pressed",
    "false",
  );
  await expect(doc.getByRole("textbox", { name: "Owner" })).toHaveValue("Ana");
});

test("a poll and a rating of an MDX document count each reader once, and the page knows who reads", async ({
  browser,
  page,
  slashdocs,
}) => {
  const title = uniqueName("MDX poll");
  const document = await slashdocs.createDocument(
    title,
    `# ${title}\n\n<Poll label="Launch day" options="Mon, Tue" />\n\n<Rating label="Clear" />\n\n<Choice name="status" options="Go, Hold" />\n`,
    "poll.mdx",
  );
  await slashdocs.share(document.id, "reviewer@example.com", "commenter");
  await page.goto(`/app/d/${document.id}`);
  const doc = renderedDocument(page);
  const tue = doc.getByRole("button", { name: "Tue" });
  await expect(tue).toBeEnabled();
  await tue.click();
  await expect(tue).toHaveAttribute("aria-pressed", "true");
  await expect(tue).toHaveAttribute("data-count", "1");

  const reviewer = await reviewerOn(browser, `/app/d/${document.id}`);
  const theirs = renderedDocument(reviewer);
  expect(
    await theirs
      .locator("body")
      .evaluate(() =>
        (window as unknown as { slashdocs: { me(): Promise<unknown> } }).slashdocs.me(),
      ),
  ).toMatchObject({
    role: "commenter",
  });
  // A commenter votes and rates, but sets no shared value.
  await expect(theirs.getByRole("button", { name: "Go" })).toBeDisabled();
  await theirs.getByRole("button", { name: "Mon" }).click();
  await theirs.getByRole("button", { name: "4 of 5" }).click();
  await expect(theirs.getByRole("group", { name: "Clear" })).toHaveAttribute(
    "data-summary",
    "4.0 from 1 rating",
  );

  // The votes of the reviewer show to the owner at once, beside their own.
  await expect(doc.getByRole("button", { name: "Mon" })).toHaveAttribute(
    "data-count",
    "1",
  );
  await expect(tue).toHaveAttribute("data-count", "1");
  await expect(doc.getByRole("button", { name: "Mon" })).toHaveAttribute(
    "aria-pressed",
    "false",
  );
  // A second press takes the vote back.
  await tue.click();
  await expect(tue).toHaveAttribute("data-count", "0");
  await reviewer.context().close();
});

test("a CSV document sorts its rows for the reader, with no boxes", async ({
  page,
  slashdocs,
}) => {
  const title = uniqueName("CSV rows");
  const document = await slashdocs.createDocument(
    title,
    "region,orders\nNorth,30\nSouth,4\nEast,120\n",
    "orders.csv",
  );
  await page.goto(`/app/d/${document.id}`);
  const doc = renderedDocument(page);
  await expect(doc.getByRole("checkbox")).toHaveCount(0);

  await doc.getByRole("columnheader", { name: "orders" }).click();
  await expect(doc.locator("tbody tr").first()).toContainText("South");
  await doc.getByRole("columnheader", { name: "orders" }).click();
  await expect(doc.locator("tbody tr").first()).toContainText("East");

  await page.reload();
  await expect(doc.locator("tbody tr").first()).toContainText("North");
});
