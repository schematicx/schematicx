import { expect, test } from "./fixtures.mjs";
import { seeded } from "./seed.mjs";

test("Agent chat: Given M-1's done run at answer with an agent message and a summary, When opening Answer from its page, Then the chat shows the message and the summary", async ({ signedIn: page, engine }) => {
  // Given
  const { ref, message, summary } = seeded.mergedWorkItem;
  await page.goto(`${engine.url}#work-item/${ref}`);

  // When
  await page.getByRole("region", { name: "Status" }).getByRole("button", { name: `Open ${seeded.factory.stationTitle}` }).click();

  // Then
  const conversation = page.getByRole("region", { name: `${seeded.factory.stationTitle} agent` }).getByRole("log", { name: "Conversation" });
  await expect(conversation).toBeVisible();
  await expect(conversation.getByRole("paragraph")).toHaveText([message, summary]);
});
