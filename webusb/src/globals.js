// Go's WebAssembly runtime reads these globals, so they're set before
// wasm_exec.js runs (it only adds stand-ins for ones that are missing).
import { fs, mkdirp } from "./memfs.js";

globalThis.fs = fs;
globalThis.process = {
  getuid: () => -1, getgid: () => -1, geteuid: () => -1, getegid: () => -1,
  getgroups() { throw new Error("not supported"); },
  pid: -1, ppid: -1,
  umask() { throw new Error("not supported"); },
  cwd: () => "/",
  chdir() { throw new Error("not supported"); },
};
mkdirp("/tmp");
