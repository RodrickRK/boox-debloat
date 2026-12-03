import { test } from "node:test";
import assert from "node:assert/strict";
import { promisify } from "node:util";
import { fs, constants as C, mkdirp, snapshot, restore } from "./memfs.js";

const p = Object.fromEntries(Object.entries(fs).filter(([, v]) => typeof v === "function").map(([k, v]) => [k, promisify(v)]));

test("write, read back, stat", async () => {
  mkdirp("/t1");
  const fd = await p.open("/t1/a.txt", C.O_WRONLY | C.O_CREAT | C.O_TRUNC, 0o644);
  const data = new TextEncoder().encode("hello world");
  assert.equal(await p.write(fd, data, 0, data.length, null), 11);
  await p.close(fd);
  const st = await p.stat("/t1/a.txt");
  assert.equal(st.size, 11);
  assert.ok(st.isFile());
  const rfd = await p.open("/t1/a.txt", C.O_RDONLY, 0);
  const buf = new Uint8Array(32);
  assert.equal(await p.read(rfd, buf, 0, 32, null), 11);
  assert.equal(await p.read(rfd, buf, 0, 32, null), 0);
  assert.equal(new TextDecoder().decode(buf.subarray(0, 11)), "hello world");
});

test("errors carry Node codes", async () => {
  await assert.rejects(p.open("/nope/x", C.O_RDONLY, 0), { code: "ENOENT" });
  mkdirp("/t2");
  await p.close(await p.open("/t2/x", C.O_RDWR | C.O_CREAT | C.O_EXCL, 0o600));
  await assert.rejects(p.open("/t2/x", C.O_RDWR | C.O_CREAT | C.O_EXCL, 0o600), { code: "EEXIST" });
  await assert.rejects(p.rmdir("/t2"), { code: "ENOTEMPTY" });
  await assert.rejects(p.mkdir("/t2", 0o755), { code: "EEXIST" });
});

test("readdir, rename a folder, remove", async () => {
  mkdirp("/t3/a/b");
  await p.close(await p.open("/t3/a/b/f", C.O_WRONLY | C.O_CREAT, 0o644));
  assert.deepEqual(await p.readdir("/t3"), ["a"]);
  await p.rename("/t3/a", "/t3/c");
  assert.deepEqual(await p.readdir("/t3/c/b"), ["f"]);
  await p.unlink("/t3/c/b/f");
  await p.rmdir("/t3/c/b");
  assert.deepEqual(await p.readdir("/t3/c"), []);
});

test("append and truncate", async () => {
  mkdirp("/t4");
  const enc = (s) => new TextEncoder().encode(s);
  let fd = await p.open("/t4/log", C.O_WRONLY | C.O_CREAT, 0o644);
  await p.write(fd, enc("one\n"), 0, 4, null);
  await p.close(fd);
  fd = await p.open("/t4/log", C.O_WRONLY | C.O_APPEND, 0);
  await p.write(fd, enc("two\n"), 0, 4, null);
  await p.ftruncate(fd, 6);
  await p.close(fd);
  assert.equal((await p.stat("/t4/log")).size, 6);
});

test("snapshot and restore keep files", async () => {
  mkdirp("/keep/dir");
  const fd = await p.open("/keep/dir/state.json", C.O_WRONLY | C.O_CREAT, 0o644);
  const data = new Uint8Array([0, 255, 10, 65]);
  await p.write(fd, data, 0, 4, null);
  await p.close(fd);
  const snap = snapshot("/keep/");
  await p.unlink("/keep/dir/state.json");
  restore(snap);
  const buf = new Uint8Array(4);
  await p.read(await p.open("/keep/dir/state.json", C.O_RDONLY, 0), buf, 0, 4, 0);
  assert.deepEqual([...buf], [0, 255, 10, 65]);
});
