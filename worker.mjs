
import { evaluate } from './infrastructure.mjs';
import { fileURLToPath } from 'node:url';
import { resolve } from 'node:path';
import { runtimeStorage, sqliteStorage } from './runtime-storage.mjs';
import { probe, postDelivery } from './network.mjs';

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
      const checkCapacity = Math.min(12, 24 - checks.size);
      for (const item of checkCapacity ? await db.dueMonitors(now, checkCapacity, [...checks]) : []) {
        if (checks.has(item.id)) continue;
        checks.add(item.id);
        track(Promise.resolve().then(() => runCheck(item))
          .then(result => workspace(slug).recordCheck(item, result))
          .catch(error => console.error('Check failed to finish.', error.message))
          .finally(() => checks.delete(item.id)));
      }
      if (now - lastInfrastructure >= 10_000) {
        await db.infrastructureAlerts(now, evaluate, () => registry.latestServers(slug));
      }
      const deliveryCapacity = Math.min(6, 12 - deliveries.size);
      for (const item of deliveryCapacity ? await db.dueDeliveries(now, deliveryCapacity) : []) {
        if (deliveries.has(item.id)) continue;
        deliveries.add(item.id);
        track(Promise.resolve().then(() => sendWebhook(item)).then(result => {
          const attempts = item.attempts + 1;
          const retry = !result.ok && attempts < 4 && item.event !== 'test';
          return workspace(slug).finishDelivery(item.id, attempts,
            result.ok ? 'delivered' : retry ? 'queued' : 'failed',
            Date.now() + 30_000 * 2 ** (attempts - 1), result.detail, item.lease);
        }).catch(error => console.error('Webhook failed to finish.', error.message))
          .finally(() => deliveries.delete(item.id)));
      }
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
