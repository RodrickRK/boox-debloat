// A small in-memory file system with the callback API Go's WebAssembly
// runtime expects from globalThis.fs (the same calls as wasm_exec.js's
// stub). The server writes temporary files while it works (uploads, app
// installs, copies from the tablet); in the browser they live here.

const S_IFDIR = 0o040000;
const S_IFREG = 0o100000;

export const constants = {
  O_RDONLY: 0, O_WRONLY: 1, O_RDWR: 2, O_CREAT: 64, O_EXCL: 128,
  O_TRUNC: 512, O_APPEND: 1024, O_DIRECTORY: 65536, O_SYNC: 1052672,
};

let nextIno = 1;
const nodes = new Map(); // path -> node
const fds = new Map();   // fd -> { node, pos, flags }
let nextFd = 10;

function newNode(dir, mode) {
  const now = Date.now();
  return { dir, mode: (dir ? S_IFDIR : S_IFREG) | (mode & 0o7777), data: new Uint8Array(0), size: 0, ino: nextIno++, atime: now, mtime: now, ctime: now };
}
nodes.set("/", newNode(true, 0o755));

function err(code, path) {
  const e = new Error(`${code}: ${path || ""}`);
  e.code = code;
  return e;
}

function norm(p) {
  const out = [];
  for (const part of String(p).split("/")) {
    if (!part || part === ".") continue;
    if (part === "..") out.pop();
    else out.push(part);
  }
  return "/" + out.join("/");
}

const parentOf = (p) => p.slice(0, p.lastIndexOf("/")) || "/";

function lookup(p) {
  const n = nodes.get(norm(p));
  if (!n) throw err("ENOENT", p);
  return n;
}

function needParent(p) {
  const parent = nodes.get(parentOf(p));
  if (!parent) throw err("ENOENT", p);
  if (!parent.dir) throw err("ENOTDIR", p);
}

function children(p) {
  const prefix = p === "/" ? "/" : p + "/";
  const out = [];
  for (const k of nodes.keys()) {
    if (k !== p && k.startsWith(prefix) && !k.slice(prefix.length).includes("/")) out.push(k.slice(prefix.length));
  }
  return out;
}

function statOf(n) {
  return {
    dev: 1, ino: n.ino, mode: n.mode, nlink: 1, uid: 0, gid: 0, rdev: 0,
    size: n.dir ? 4096 : n.size, blksize: 4096, blocks: Math.ceil(n.size / 512),
    atimeMs: n.atime, mtimeMs: n.mtime, ctimeMs: n.ctime,
    isDirectory: () => n.dir, isFile: () => !n.dir,
  };
}

function grow(n, need) {
  if (need <= n.data.length) return;
  const d = new Uint8Array(Math.max(need, n.data.length * 2, 4096));
  d.set(n.data.subarray(0, n.size));
  n.data = d;
}

function fdOf(fd) {
  const f = fds.get(fd);
  if (!f) throw err("EBADF");
  return f;
}

// Runs fn and passes its result or error to the Node-style callback.
const cb = (fn) => (...args) => {
  const callback = args.pop();
  let res;
  try {
    res = fn(...args);
  } catch (e) {
    callback(e);
    return;
  }
  callback(null, res);
};

const decoder = new TextDecoder();
let lineBuf = "";
function console_(buf) {
  lineBuf += decoder.decode(buf);
  const nl = lineBuf.lastIndexOf("\n");
  if (nl !== -1) {
    console.log(lineBuf.slice(0, nl));
    lineBuf = lineBuf.slice(nl + 1);
  }
  return buf.length;
}

function writeTo(fd, buf, offset, length, position) {
  if (fd === 1 || fd === 2) return console_(buf.subarray(offset, offset + length));
  const f = fdOf(fd);
  if ((f.flags & 3) === constants.O_RDONLY) throw err("EBADF");
  const n = f.node;
  let pos = position == null ? f.pos : position;
  if (f.flags & constants.O_APPEND) pos = n.size;
  grow(n, pos + length);
  n.data.set(buf.subarray(offset, offset + length), pos);
  n.size = Math.max(n.size, pos + length);
  n.mtime = Date.now();
  if (position == null) f.pos = pos + length;
  return length;
}

export const fs = {
  constants,
  writeSync(fd, buf) { return writeTo(fd, buf, 0, buf.length, null); },
  write: cb(writeTo),
  open: cb((p, flags, mode) => {
    p = norm(p);
    let n = nodes.get(p);
    if (n && (flags & constants.O_CREAT) && (flags & constants.O_EXCL)) throw err("EEXIST", p);
    if (!n) {
      if (!(flags & constants.O_CREAT)) throw err("ENOENT", p);
      needParent(p);
      n = newNode(false, mode);
      nodes.set(p, n);
    }
    if (n.dir && (flags & 3) !== constants.O_RDONLY) throw err("EISDIR", p);
    if ((flags & constants.O_DIRECTORY) && !n.dir) throw err("ENOTDIR", p);
    if ((flags & constants.O_TRUNC) && !n.dir) { n.size = 0; n.data = new Uint8Array(0); }
    const fd = nextFd++;
    fds.set(fd, { node: n, pos: 0, flags });
    return fd;
  }),
  close: cb((fd) => { fdOf(fd); fds.delete(fd); }),
  read: cb((fd, buf, offset, length, position) => {
    const f = fdOf(fd);
    if (f.node.dir) throw err("EISDIR");
    const pos = position == null ? f.pos : position;
    const n = Math.max(0, Math.min(length, f.node.size - pos));
    buf.set(f.node.data.subarray(pos, pos + n), offset);
    if (position == null) f.pos = pos + n;
    return n;
  }),
  fstat: cb((fd) => statOf(fdOf(fd).node)),
  stat: cb((p) => statOf(lookup(p))),
  lstat: cb((p) => statOf(lookup(p))),
  readdir: cb((p) => {
    const n = lookup(p);
    if (!n.dir) throw err("ENOTDIR", p);
    return children(norm(p));
  }),
  mkdir: cb((p, mode) => {
    p = norm(p);
    if (nodes.has(p)) throw err("EEXIST", p);
    needParent(p);
    nodes.set(p, newNode(true, mode));
  }),
  rmdir: cb((p) => {
    p = norm(p);
    const n = lookup(p);
    if (!n.dir) throw err("ENOTDIR", p);
    if (children(p).length) throw err("ENOTEMPTY", p);
    nodes.delete(p);
  }),
  unlink: cb((p) => {
    p = norm(p);
    const n = lookup(p);
    if (n.dir) throw err("EISDIR", p);
    nodes.delete(p);
  }),
  rename: cb((from, to) => {
    from = norm(from); to = norm(to);
    const n = lookup(from);
    needParent(to);
    const target = nodes.get(to);
    if (target && target.dir && children(to).length) throw err("ENOTEMPTY", to);
    const moves = [[from, n]];
    if (n.dir) for (const [k, v] of nodes) if (k.startsWith(from + "/")) moves.push([k, v]);
    for (const [k] of moves) nodes.delete(k);
    for (const [k, v] of moves) nodes.set(to + k.slice(from.length), v);
  }),
  ftruncate: cb((fd, len) => {
    const n = fdOf(fd).node;
    grow(n, len);
    if (len < n.size) n.data.fill(0, len, n.size);
    n.size = len;
  }),
  truncate: cb((p, len) => {
    const n = lookup(p);
    grow(n, len);
    n.size = len;
  }),
  fsync: cb((fd) => { fdOf(fd); }),
  chmod: cb((p, mode) => { const n = lookup(p); n.mode = (n.mode & ~0o7777) | (mode & 0o7777); }),
  fchmod: cb((fd, mode) => { const n = fdOf(fd).node; n.mode = (n.mode & ~0o7777) | (mode & 0o7777); }),
  chown: cb((p) => { lookup(p); }),
  fchown: cb((fd) => { fdOf(fd); }),
  lchown: cb((p) => { lookup(p); }),
  utimes: cb((p, atime, mtime) => { const n = lookup(p); n.atime = atime * 1000; n.mtime = mtime * 1000; }),
  link: cb((p) => { throw err("ENOSYS", p); }),
  symlink: cb((p) => { throw err("ENOSYS", p); }),
  readlink: cb((p) => { lookup(p); throw err("EINVAL", p); }),
};

// mkdirp makes a folder and its parents (used before Go starts).
export function mkdirp(p) {
  let cur = "";
  for (const part of norm(p).split("/").filter(Boolean)) {
    cur += "/" + part;
    if (!nodes.has(cur)) nodes.set(cur, newNode(true, 0o755));
  }
}

// snapshot and restore keep small files (the backups and the list of
// unreviewed apps the tool removed) across visits in localStorage.
export function snapshot(prefix) {
  const out = {};
  for (const [k, n] of nodes) {
    if (!n.dir && k.startsWith(prefix)) {
      let s = "";
      const d = n.data.subarray(0, n.size);
      for (let i = 0; i < d.length; i += 0x8000) s += String.fromCharCode(...d.subarray(i, i + 0x8000));
      out[k] = btoa(s);
    }
  }
  return out;
}

export function restore(files) {
  for (const [k, b64] of Object.entries(files || {})) {
    mkdirp(parentOf(k));
    const bin = atob(b64);
    const n = newNode(false, 0o644);
    n.data = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) n.data[i] = bin.charCodeAt(i);
    n.size = bin.length;
    nodes.set(norm(k), n);
  }
}
