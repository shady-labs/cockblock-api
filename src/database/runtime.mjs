
import { catalog, workspacePool } from './sqlite/index.mjs';
import { createPostgresStorage, postgresDriver } from './postgres/index.mjs';

export function sqliteStorage() {
  const registry = catalog();
  const workspace = workspacePool();
  return {
    registry, workspace,
    createMonitor(slug, input, id) {
      if (input.heartbeatToken) registry.addHeartbeat(slug, id, input.heartbeatToken);
      try {
        return workspace(slug).addMonitor(input, id);
      } catch (error) {
        if (input.heartbeatToken) registry.deleteHeartbeat(slug, id);
        throw error;
      }
    },
    deleteMonitor(slug, current) {
      const removed = workspace(slug).removeMonitor(current.id);
      if (current.kind === 'heartbeat') registry.deleteHeartbeat(slug, current.id);
      return removed;
    },
    receiveHeartbeat(key) {
      const entry = registry.heartbeat(key);
      return entry ? workspace(entry.workspace).receiveHeartbeat(entry.monitor, key) : false;
    }
  };
}

export async function runtimeStorage() {
  const url = process.env.OVERLINE_DATABASE_URL;
  if (url) return createPostgresStorage(await postgresDriver(url));
  if (process.env.VERCEL) throw new Error('Set OVERLINE_DATABASE_URL for the Vercel deployment.');
  return sqliteStorage();
}
