import { scheduledPilot, ApiError, bad, missing, text, choice, integer, bit, urlTarget, json, send } from '../../lib/http.mjs';
import { randomBytes, randomUUID } from 'node:crypto';
import { tcpTarget } from '../../network.mjs';

function checkInputs(body, prior = {}, selfServe = false) {
  const kind = prior.kind ?? choice(body.type, 'type', ['http', 'tcp', 'heartbeat']);
  if (body.type !== undefined && body.type !== kind) throw bad('Monitor type cannot change after creation.');
  let target = body.target ?? prior.target ?? null;
  if (kind === 'http') target = urlTarget(target, 'target');
  if (kind === 'tcp') {
    try { tcpTarget(text(target, 'target', 300)); } catch (error) { throw bad(error.message); }
  }
  if (kind === 'heartbeat' && target !== null) throw bad('A heartbeat monitor receives a generated URL.');
  return {
    kind, target, name: text(body.name ?? prior.name, 'name', 80),
    period: integer(body.intervalSeconds ?? prior.period ?? (selfServe ? 120 : 60), 'intervalSeconds', selfServe ? 120 : scheduledPilot ? 30 : 15, 86_400),
    timeout: integer(body.timeoutSeconds ?? prior.timeout ?? 8, 'timeoutSeconds', 1, 45),
    slow: integer(body.slowMs ?? prior.slow ?? 500, 'slowMs', 0, 45_000),
    threshold: integer(body.failureThreshold ?? prior.threshold ?? 2, 'failureThreshold', 1, 10),
    published: bit(body.published ?? Boolean(prior.published), 'published'),
    paused: bit(body.paused ?? Boolean(prior.paused), 'paused')
  };
}

function monitorJson(row) {
  return {
    id: row.id, name: row.name, type: row.kind, target: row.target, status: row.paused ? 'paused' : row.state,
    intervalSeconds: row.period, timeoutSeconds: row.timeout, slowMs: row.slow, failureThreshold: row.threshold,
    published: Boolean(row.published), paused: Boolean(row.paused), checkedAt: row.checked, createdAt: row.created,
    ...(row.recentChecks ? { recentChecks: row.recentChecks } : {})
  };
}


export async function monitors({ req, res, path, method, url, tenant, db, storage }) {
  if (path === '/v1/monitors' && method === 'GET') {
    const requested = url.searchParams.get('recentChecks');
    const limit = requested === null ? undefined : integer(Number(requested), 'recentChecks', 1, 30);
    return send(res, 200, { items: (await db.listMonitors(limit)).map(monitorJson) });
  }
  if (path === '/v1/monitors' && method === 'POST') {
    const input = checkInputs(await json(req), {}, tenant.selfServe);
    if ((await db.counts()).monitors >= 100) throw new ApiError(409, 'This workspace has reached 100 monitors.');
    const id = randomUUID();
    if (input.kind === 'heartbeat') input.heartbeatToken = randomBytes(32).toString('base64url');
    const row = await storage.createMonitor(tenant.slug, input, id);
    return send(res, 201, {
      ...monitorJson(row),
      ...(input.heartbeatToken ? { heartbeatPath: '/heartbeat/' + input.heartbeatToken } : {})
    });
  }

  const match = /^\/v1\/monitors\/([a-f0-9-]+)(\/checks|\/check)?$/.exec(path);
  if (match) {
    const current = await db.monitor(match[1]);
    if (!current) throw missing();
    if (method === 'GET' && !match[2]) return send(res, 200, monitorJson(current));
    if (method === 'GET' && match[2] === '/checks') {
      const limit = integer(Number(url.searchParams.get('limit') ?? 50), 'limit', 1, 200);
      const before = integer(Number(url.searchParams.get('before') ?? Date.now() + 1), 'before', 1, Number.MAX_SAFE_INTEGER);
      return send(res, 200, { items: await db.checkHistory(current.id, limit, before) });
    }
    if (method === 'POST' && match[2] === '/check') {
      if (current.paused) throw new ApiError(409, 'This monitor is paused.');
      if (tenant.selfServe && current.checked !== null && Date.now() - current.checked < 120_000) {
        throw new ApiError(429, 'Pilot monitors can run every two minutes.');
      }
      if (current.checked !== null && Date.now() - current.checked < 5000) {
        throw new ApiError(429, 'Wait five seconds between manual checks.');
      }
      await db.checkNow(current.id);
      return send(res, 202, { id: current.id });
    }
    if (method === 'PATCH' && !match[2]) {
      const body = await json(req);
      const latest = await db.monitor(current.id);
      if (!latest) throw missing();
      const input = checkInputs(body, latest, tenant.selfServe);
      const row = await db.changeMonitor(current.id, input);
      if (!row) throw missing();
      return send(res, 200, monitorJson(row));
    }
    if (method === 'DELETE' && !match[2]) {
      await storage.deleteMonitor(tenant.slug, current);
      return send(res, 204);
    }
  }

  throw missing();
}
