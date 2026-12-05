import { test } from "node:test";
import assert from "node:assert/strict";
import { withExitCode, parseExit } from "./oldshell.js";

test("adds the exit code echo", () => {
  assert.equal(withExitCode("getprop"), 'getprop; echo ":boox-rc=$?"');
});

test("reads output and exit code, Android 4.4 line endings", () => {
  const r = parseExit("[ro.build.version.sdk]: [19]\r\n:boox-rc=0\r\n");
  assert.deepEqual(r, { out: "[ro.build.version.sdk]: [19]\r\n", code: 0 });
});

test("keeps a failing command's code", () => {
  assert.deepEqual(parseExit("Error: unknown command\r\n:boox-rc=255\r\n"), { out: "Error: unknown command\r\n", code: 255 });
});

test("output without a final newline", () => {
  assert.deepEqual(parseExit("Success:boox-rc=0\n"), { out: "Success", code: 0 });
});

test("no marker counts as a failure", () => {
  assert.deepEqual(parseExit("cut off"), { out: "cut off", code: 1 });
});
