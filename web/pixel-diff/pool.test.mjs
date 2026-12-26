import assert from "node:assert/strict";
import { describe, test } from "node:test";
import { defaultWorkers, parseWorkers, runPool } from "./lib.mjs";

const deferred = () => {
  let resolve;
  let reject;
  const promise = new Promise((ok, fail) => {
    resolve = ok;
    reject = fail;
  });
  return { promise, resolve, reject };
};

// Lets every pending promise reaction run, so the pool starts whatever it will start next.
const drain = () => new Promise((resolve) => setImmediate(resolve));

describe("the worker pool", () => {
  test("Given jobs that finish in reverse order When running them in a pool Then the results come back in input order", async () => {
    // Given
    const gates = [deferred(), deferred(), deferred(), deferred()];
    const jobs = ["a", "b", "c", "d"];

    // When
    const pool = runPool(jobs, 4, async (job, index) => {
      await gates[index].promise;
      return job.toUpperCase();
    });
    await drain();
    for (const gate of [...gates].reverse()) {
      gate.resolve();
      await drain();
    }

    // Then
    assert.deepEqual(await pool, ["A", "B", "C", "D"]);
  });

  test("Given six jobs and two workers When running them in a pool Then never more than two run at once", async () => {
    // Given
    const gates = Array.from({ length: 6 }, deferred);
    let running = 0;
    let most = 0;

    // When
    const pool = runPool([0, 1, 2, 3, 4, 5], 2, async (job) => {
      running++;
      most = Math.max(most, running);
      await gates[job].promise;
      running--;
      return job;
    });
    for (const gate of gates) {
      await drain();
      gate.resolve();
    }
    await pool;

    // Then
    assert.equal(most, 2);
  });

  test("Given a job that throws while others run When running them in a pool Then it rejects with that error after the others settled", async () => {
    // Given
    const slow = deferred();
    const settled = [];
    const boom = new Error("page crashed");

    // When
    const pool = runPool(["slow", "boom", "fine"], 3, async (job) => {
      if (job === "slow") await slow.promise;
      settled.push(job);
      if (job === "boom") throw boom;
      return job;
    });
    let rejection;
    const outcome = pool.catch((error) => {
      rejection = { error, settledThen: [...settled] };
    });
    await drain();
    const rejectedBeforeSlow = rejection !== undefined;
    slow.resolve();
    await outcome;

    // Then
    assert.deepEqual({ rejectedBeforeSlow, error: rejection.error, settledThen: rejection.settledThen.sort() }, { rejectedBeforeSlow: false, error: boom, settledThen: ["boom", "fine", "slow"] });
  });

  test("Given one worker and a first job that throws When running them in a pool Then no later job starts", async () => {
    // Given
    const started = [];

    // When
    await runPool(["boom", "later", "last"], 1, async (job) => {
      started.push(job);
      if (job === "boom") throw new Error(job);
      return job;
    }).catch(() => {});

    // Then
    assert.deepEqual(started, ["boom"]);
  });

  test("Given two jobs that throw When running them in a pool Then it rejects with the earlier job's error in input order", async () => {
    // Given
    const first = deferred();
    const jobs = ["first", "second"];

    // When
    const pool = runPool(jobs, 2, async (job) => {
      if (job === "first") await first.promise;
      throw new Error(job);
    });
    await drain();
    first.resolve();

    // Then
    await assert.rejects(pool, { message: "first" });
  });
});

describe("the worker count", () => {
  for (const raw of ["0", "-1", "1.5", "abc", "two", ""])
    test(`Given --workers ${JSON.stringify(raw)} When reading it Then it is refused in one sentence`, () => {
      // Given
      const value = raw;

      // When
      const reading = () => parseWorkers(value);

      // Then
      assert.throws(reading, { message: "--workers must be a whole number of 1 or more, such as 4." });
    });

  test("Given --workers 3 When reading it Then the count is 3", () => {
    // Given
    const value = "3";

    // When
    const workers = parseWorkers(value);

    // Then
    assert.equal(workers, 3);
  });

  test("Given fewer jobs than cores When choosing the default Then it is the number of jobs", () => {
    // Given
    const jobCount = 1;

    // When
    const workers = defaultWorkers(jobCount);

    // Then
    assert.equal(workers, 1);
  });
});
