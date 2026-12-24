import { ApiError, bad, missing, text, choice, integer, bit, json, send } from '../../lib/http.mjs';
import { randomBytes, randomUUID } from 'node:crypto';
import { issues } from './alerts.mjs';

function serviceSample(input) {
  if (!input || !Array.isArray(input.containers) || input.containers.length > 50 ||
      !Array.isArray(input.checks) || input.checks.length > 8) throw bad('Invalid agent services.');
  return {
    docker: choice(input.docker, 'docker', ['off', 'ok', 'limited', 'stale', 'invalid']),
    config: choice(input.config, 'config', ['ok', 'invalid']),
    containers: input.containers.map(c => ({
      name: text(c?.name, 'container name', 128),
      state: text(c.state, 'container state', 24),
      health: choice(c.health, 'health', ['healthy', 'unhealthy', 'starting', 'none'])
    })),
    checks: input.checks.map(c => ({
      name: text(c?.name, 'check name', 48),
      type: choice(c.type, 'protocol', ['http', 'https', 'tcp']),
      up: Boolean(bit(c.up, 'up')),
      latency: integer(c.latency, 'latency', 0, 60000),
      code: integer(c.code ?? 0, 'code', 0, 999)
    }))
  };
}

export function serverSample(body) {
  const sample = {
    os: choice(body.os ?? 'linux', 'os', ['linux', 'darwin', 'windows']),
    kernel: text(body.kernel, 'kernel', 120),
    arch: text(body.arch, 'arch', 32),
    cores: integer(body.cores, 'cores', 1, 65536),
    uptime: integer(body.uptime, 'uptime', 0, Number.MAX_SAFE_INTEGER),
    cpu: integer(body.cpu, 'cpu', 0, 100)
  };
  for (const key of ['memory', 'disk']) {
    sample[key] = integer(body[key], key, 1, Number.MAX_SAFE_INTEGER);
    const used = key + 'Used';
    sample[used] = integer(body[used], used, 0, sample[key]);
  }
  for (const key of ['rx', 'tx']) sample[key] = integer(body[key], key, 0, Number.MAX_SAFE_INTEGER);
  if (body.services !== undefined) sample.services = serviceSample(body.services);
  return sample;
}

export function serverState(history, now) {
  const last = history.at(-1);
  if (!last) return 'pending';
  if (now - last.time > 90_000) return 'offline';
  if (last.cpu >= 90 || last.memoryUsed / last.memory >= .9 || last.diskUsed / last.disk >= .9) return 'warning';
  return issues(last).length ? 'attention' : 'online';
}


export async function servers({ req, res, path, method, tenant, registry }) {
  if (path === '/v1/servers' && method === 'GET') {
    const servers = await registry.servers(tenant.slug);
    const now = Date.now();
    return send(res, 200, { items: servers.map(server => ({ ...server, state: serverState(server.history, now) })) });
  }
  if (path === '/v1/servers' && method === 'POST') {
    const input = await json(req);
    const name = text(input.name, 'name', 64);
    const id = randomUUID();
    const install = input.install === true;
    const key = (install ? 'ovi_' : 'ova_') + randomBytes(32).toString('base64url');
    if (!await registry.addServer(tenant.slug, id, name, key)) throw new ApiError(409, 'This workspace has reached its server limit.');
    return send(res, 201, install ? { id, name, code: key } : { id, name, token: key });
  }
  const match = /^\/v1\/servers\/([a-f0-9-]+)$/.exec(path);
  if (match && method === 'DELETE') {
    if (!await registry.removeServer(tenant.slug, match[1])) throw missing();
    return send(res, 204);
  }

  throw missing();
}
