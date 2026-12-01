function alive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

async function waitGone(pid: number, limitMs: number): Promise<boolean> {
  const deadline = Date.now() + limitMs;
  while (alive(pid)) {
    if (Date.now() > deadline) return false;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  return true;
}

export default async function globalTeardown(): Promise<void> {
  const pid = Number(process.env.NRF_FACTORY_PID);
  if (!pid || !alive(pid)) return;
  process.kill(pid, "SIGTERM");
  if (await waitGone(pid, 10_000)) return;
  process.kill(pid, "SIGKILL");
  if (!(await waitGone(pid, 5_000))) throw new Error(`nRF Factory（pid ${pid}）在 SIGKILL 之後仍未結束`);
}
