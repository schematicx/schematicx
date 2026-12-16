import { expect, test } from "vitest";
import { openFeed, type Stream } from "./feed";

function fakeStream() {
  const stream = { onopen: null, onmessage: null, onerror: null, closes: 0, close: () => (stream.closes += 1) };
  return stream as Stream & { closes: number };
}

test("Given a stopped feed When it is stopped again Then the stream is closed only once", () => {
  // Given
  const stream = fakeStream();
  const stop = openFeed("/events", { onMessage: () => {} }, () => stream);
  stop();

  // When
  stop();

  // Then
  expect(stream.closes).toBe(1);
});

test("Given a stopped feed When the stream errors afterwards Then the handlers hear nothing", () => {
  // Given
  const stream = fakeStream();
  const errors: number[] = [];
  const onError = () => errors.push(1);
  openFeed("/events", { onMessage: () => {}, onError }, () => stream)();

  // When
  stream.onerror?.(new Event("error"));

  // Then
  expect(errors).toHaveLength(0);
});
