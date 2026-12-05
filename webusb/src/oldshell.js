// Running commands on tablets without adb's newer shell protocol (before
// Android 7). The library's own fallback uses the `exec:` service, which
// only exists from Android 5, so Android 4.4 refuses it ("Socket open
// failed"). The plain `shell:` service works on every version but gives
// no exit code, so the command echoes it after a marker.

const MARK = ":boox-rc=";

export const withExitCode = (cmd) => `${cmd}; echo "${MARK}$?"`;

// parseExit splits what the shell printed into the output and the exit code.
export function parseExit(text) {
  const i = text.lastIndexOf(MARK);
  if (i === -1) return { out: text, code: 1 };
  const code = parseInt(text.slice(i + MARK.length), 10);
  return { out: text.slice(0, i), code: Number.isNaN(code) ? 1 : code };
}
