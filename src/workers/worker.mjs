import { monitoring } from './monitoring.mjs';
import { notifications } from './notifications.mjs';

import { evaluate } from '../modules/infrastructure/alerts.mjs';
import { fileURLToPath } from 'node:url';
import { resolve } from 'node:path';
import { runtimeStorage, sqliteStorage } from '../database/runtime.mjs';
import { probe, postDelivery } from '../network.mjs';

export function createWorker({ storage = sqliteStorage(), runCheck = probe, sendWebhook = postDelivery, tickMs = 1000, autostart = true } = {}) {
  const { registry, workspace } = storage;
  const checks = new Set();
  const deliveries = new Set();
  const pending = new Set();
  let cursor = 0;
  let lastInfrastructure = 0;
  let lastPrune = 0;
  let lastSeen = 0;
  let cycle;
  let stopped = false;

  function track(task) {
    pending.add(task);
    task.then(() => pending.delete(task), () => pending.delete(task));
  }

  async function tick() {
    const clients = await registry.workspaces();
    const now = Date.now();
    for (let offset = 0; offset < clients.length; offset++) {
      if (stopped) return;
      const { slug } = clients[(cursor + offset) % clients.length];
      const db = workspace(slug);
      if (now - lastPrune >= 3_600_000) await db.prune(now);
      await monitoring(db, now, checks, runCheck, track);
      if (now - lastInfrastructure >= 10_000) {
        await db.infrastructureAlerts(now, evaluate, () => registry.latestServers(slug));
      }
      await notifications(db, now, deliveries, sendWebhook, track);
    }
    if (now - lastInfrastructure >= 10_000) lastInfrastructure = now;
    if (now - lastPrune >= 3_600_000) lastPrune = now;
    if (clients.length) cursor = (cursor + 1) % clients.length;
    if (now - lastSeen >= 10_000) {
      await registry.workerSeen(now);
      lastSeen = now;
    }
  }

  function schedule() {
    if (stopped) return Promise.resolve();
    cycle ??= tick().finally(() => { cycle = undefined; });
    return cycle;
  }
  function pulse() {
    schedule().catch(error => console.error('Worker scheduling error.', error.code ?? error.message));
  }
  const timer = autostart ? setInterval(pulse, tickMs) : undefined;
  if (autostart) pulse();
  return {
    async runOnce() {
      await schedule();
      await Promise.all([...pending]);
    },
    stop() { stopped = true; clearInterval(timer); }
  };
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const worker = createWorker({ storage: await runtimeStorage() });
  process.once('SIGTERM', () => worker.stop());
  console.log('Overline check and webhook worker running.');
}
