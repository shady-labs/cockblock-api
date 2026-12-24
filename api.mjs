
import { issues } from './infrastructure.mjs';
import { createServer } from 'node:http';
import { randomBytes, randomUUID } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { runtimeStorage, sqliteStorage } from './runtime-storage.mjs';
import { endpoint, tcpTarget } from './network.mjs';
import { statusHtml } from './status.mjs';

// Serve only the required build inputs, with no repository credentials or host config.
const installer = readFileSync(new URL('./agent/install.sh', import.meta.url), 'utf8')
  .replace('# BUILD_INPUTS', () => [
    ['Dockerfile', readFileSync(new URL('./agent/Dockerfile', import.meta.url), 'utf8')],
    ['go.mod', readFileSync(new URL('./agent/go.mod', import.meta.url), 'utf8')],
    ['services.go', readFileSync(new URL('./agent/services.go', import.meta.url), 'utf8')],
    ['main.go', readFileSync(new URL('./agent/main.go', import.meta.url), 'utf8')]
  ].map(([name, source]) => `cat > "$build/${name}" <<'OVERLINE_EOF'\n${source}\nOVERLINE_EOF`).join('\n'));

const logo = readFileSync(new URL('./overline.svg', import.meta.url));
const stylesheet = readFileSync(new URL('./status.css', import.meta.url));
const historyScript = readFileSync(new URL('./status-history.js', import.meta.url));
const theme = readFileSync(new URL('./theme.css', import.meta.url));
const states = ['investigating', 'identified', 'monitoring', 'resolved'];
const componentStates = ['operational', 'degraded', 'down', 'maintenance'];
const scheduledPilot = Boolean(process.env.OVERLINE_TICK_SECRET);

class ApiError extends Error {
  constructor(status, message) {
    super(message);
    this.status = status;
  }
}
const bad = message => new ApiError(400, message);
const missing = () => new ApiError(404, 'Resource not found.');

function text(value, field, max, optional = false) {
  if (typeof value !== 'string' || value.trim().length > max || (!optional && !value.trim())) {
    throw bad(field + ' must be a string ' + (optional ? 'of up to ' : 'between 1 and ') + max + ' characters.');
  }
  return value.trim();
}

function choice(value, field, allowed) {
  if (!allowed.includes(value)) throw bad(field + ' must be one of ' + allowed.join(', ') + '.');
  return value;
}

function integer(value, field, min, max) {
  if (!Number.isInteger(value) || value < min || value > max) throw bad(field + ' must be an integer between ' + min + ' and ' + max + '.');
  return value;
}

function bit(value, field) {
  if (typeof value !== 'boolean') throw bad(field + ' must be a boolean.');
  return Number(value);
}

function urlTarget(value, field) {
  try {
    return endpoint(text(value, field, 2048)).href;
  } catch (error) {
    throw bad(error.message);
  }
}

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

async function monitorReference(value, db) {
  if (value == null) return null;
  if (typeof value !== 'string' || !await db.monitor(value)) throw bad('Choose a monitor in this workspace.');
  return value;
}

function processUpdate(body) {
  return { state: choice(body.state, 'state', states), message: text(body.message, 'message', 1500) };
}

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

function serverSample(body) {
  const sample = {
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

async function json(req) {
  if (req.headers['content-type']?.split(';')[0] !== 'application/json') {
    throw new ApiError(415, 'Send an application/json body.');
  }
  const chunks = [];
  let received = 0;
  if (Number(req.headers['content-length']) > 32_768) throw new ApiError(413, 'Body limit is 32 KiB.');
  for await (const chunk of req) {
    received += chunk.length;
    if (received > 32_768) throw new ApiError(413, 'Body limit is 32 KiB.');
    chunks.push(chunk);
  }
  try {
    const input = JSON.parse(Buffer.concat(chunks));
    if (!input || typeof input !== 'object' || Array.isArray(input)) throw new Error();
    return input;
  } catch {
    throw bad('The body must be a JSON object.');
  }
}

function send(res, status, value, type = 'application/json; charset=utf-8') {
  res.writeHead(status, {
    'Content-Type': type,
    'Cache-Control': 'no-store',
    'X-Content-Type-Options': 'nosniff',
    'Referrer-Policy': 'no-referrer',
    'Content-Security-Policy': "default-src 'none'; img-src 'self'; script-src 'self'; style-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
    ...(status === 401 ? { 'WWW-Authenticate': 'Bearer realm="overline"' } : {})
  });
  res.end(status === 204 ? undefined : type.startsWith('application/json') ? JSON.stringify(value) : value);
}

export function createRequestHandler(storage = sqliteStorage(), { accountWorkspace } = {}) {
  const { registry, workspace } = storage;

  async function route(req, res) {
    const url = new URL(req.url, 'http://localhost');
    const path = accountWorkspace ? '/v1' + url.pathname : url.pathname;
    const method = req.method;
    if (method === 'GET' && path === '/health') {
      const lastSeen = await registry.workerLastSeen();
      const worker = lastSeen !== null && Date.now() - lastSeen < (scheduledPilot ? 90_000 : 30_000);
      return send(res, worker ? 200 : 503, { api: 'online', worker: worker ? 'online' : 'offline' });
    }
    if (method === 'GET' && path === '/') return send(res, 200, { service: 'Overline', api: '/v1', health: '/health' });
    if (method === 'GET' && path === '/overline.svg') return send(res, 200, logo, 'image/svg+xml');
    if (method === 'GET' && path === '/status-history.js') return send(res, 200, historyScript, 'text/javascript; charset=utf-8');
    if (method === 'GET' && path === '/status.css') return send(res, 200, stylesheet, 'text/css; charset=utf-8');
    if (method === 'GET' && path === '/theme.css') return send(res, 200, theme, 'text/css; charset=utf-8');

    let match = /^\/status\/([a-z][a-z0-9-]{2,39})(\/data)?\/?$/.exec(path);
    if (match && method === 'GET') {
      const tenant = await registry.workspace(match[1]);
      const page = tenant && await workspace(tenant.slug).publicStatus(tenant.name);
      if (!page) throw missing();
      if (match[2]) {
        const components = page.components.map(({ daily, ...component }) => component);
        return send(res, 200, { ...page, components });
      }
      return send(res, 200, statusHtml(page, match[1]), 'text/html; charset=utf-8');
    }

    match = /^\/heartbeat\/([a-zA-Z0-9_-]{43})$/.exec(path);
    if (match && method === 'POST') {
      const key = match[1];
      if (!await storage.receiveHeartbeat(key)) throw missing();
      return send(res, 204);
    }

    if (!accountWorkspace && method === 'GET' && path === '/install.sh') {
      return send(res, 200, installer, 'text/plain; charset=utf-8');
    }
    if (!accountWorkspace && method === 'POST' && path === '/v1/agent/claim') {
      const code = /^Bearer (ovi_[A-Za-z0-9_-]{43})$/.exec(req.headers.authorization ?? '')?.[1];
      const token = 'ova_' + randomBytes(32).toString('base64url');
      if (!code || !await registry.claimServer(code, token, Date.now() - 15 * 60_000)) {
        throw new ApiError(401, 'Invalid, expired or already used install code.');
      }
      return send(res, 200, token, 'text/plain; charset=utf-8');
    }

    if (!accountWorkspace && path === '/v1/agent/report' && method === 'POST') {
      const key = /^Bearer (ova_[A-Za-z0-9_-]{43})$/.exec(req.headers.authorization ?? '')?.[1];
      if (!key) throw new ApiError(401, 'Invalid agent token.');
      const sample = serverSample(await json(req));
      const accepted = await registry.report(key, history => {
        const now = Date.now();
        if (history.length && now - history.at(-1).time < 15_000) throw new ApiError(429, 'Report too frequent.');
        // The inventory is a current snapshot. Keep check history for the dashboard.
        const previous = history.at(-1);
        if (previous?.services) delete previous.services.containers;
        return [...history.slice(-59), { ...sample, time: now }];
      });
      if (!accepted) throw new ApiError(401, 'Invalid agent token.');
      return send(res, 204);
    }

    if (!path.startsWith('/v1/')) throw missing();
    const token = /^Bearer (ovl_[a-zA-Z0-9_-]{43})$/i.exec(req.headers.authorization ?? '')?.[1];
    const tenant = accountWorkspace ? await accountWorkspace(req) : token && await registry.authorize(token);
    if (!tenant) throw new ApiError(401, accountWorkspace ? 'Sign in to continue.' : 'A valid workspace API key is required.');
    const db = workspace(tenant.slug);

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
    match = /^\/v1\/servers\/([a-f0-9-]+)$/.exec(path);
    if (match && method === 'DELETE') {
      if (!await registry.removeServer(tenant.slug, match[1])) throw missing();
      return send(res, 204);
    }

    if (path === '/v1/workspace' && method === 'GET') return send(res, 200, tenant);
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

    match = /^\/v1\/monitors\/([a-f0-9-]+)(\/checks|\/check)?$/.exec(path);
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

    if (path === '/v1/webhooks' && method === 'GET') return send(res, 200, { items: await db.listSubscriptions() });
    if (path === '/v1/webhooks' && method === 'POST') {
      const body = await json(req);
      if ((await db.counts()).subscriptions >= 25) throw new ApiError(409, 'This workspace has reached 25 webhooks.');
      if (body.event === 'infrastructure' && body.monitorId) throw bad('Infrastructure alerts apply to all servers.');
      const item = await db.addSubscription({
        name: text(body.name, 'name', 80), url: urlTarget(body.url, 'url'),
        monitor: await monitorReference(body.monitorId, db), event: choice(body.event ?? 'both', 'event', ['both', 'down', 'recovery', 'infrastructure'])
      });
      return send(res, 201, item);
    }

    if (path === '/v1/deliveries' && method === 'GET') return send(res, 200, { items: await db.deliveries() });
    match = /^\/v1\/webhooks\/([a-f0-9-]+)(\/test)?$/.exec(path);
    if (match) {
      const item = await db.subscription(match[1]);
      if (!item) throw missing();
      if (method === 'POST' && match[2] === '/test') {
        const testDelay = tenant.selfServe ? 60_000 : 5000;
        if ((await db.deliveries()).some(delivery => delivery.subscription === item.id && delivery.event === 'test' && delivery.created > Date.now() - testDelay)) {
          throw new ApiError(429, tenant.selfServe ? 'Wait one minute between webhook tests.' : 'Wait five seconds between webhook tests.');
        }
        return send(res, 202, { deliveryId: await db.enqueue(item.id, 'test', { detail: 'Test alert', subscription: item.name }) });
      }
      if (method === 'PATCH' && !match[2]) {
        const body = await json(req);
        await db.enableSubscription(item.id, bit(body.enabled, 'enabled'));
        return send(res, 200, await db.subscription(item.id));
      }
      if (method === 'DELETE' && !match[2]) {
        await db.deleteSubscription(item.id);
        return send(res, 204);
      }
    }

    if (path === '/v1/incidents' && method === 'GET') {
      return send(res, 200, { items: await db.incidentList(url.searchParams.get('published') === 'true') });
    }
    if (path === '/v1/incidents' && method === 'POST') {
      const body = await json(req);
      const component = body.componentId == null ? null : text(body.componentId, 'componentId', 36);
      if (component && body.monitorId != null) throw bad('Choose one affected component.');
      const id = await db.addIncident({
        ...processUpdate(body), component, monitor: await monitorReference(body.monitorId, db),
        title: text(body.title, 'title', 100), impact: choice(body.impact, 'impact', ['minor', 'major', 'maintenance']),
        published: bit(body.published ?? false, 'published')
      });
      return send(res, 201, { id });
    }

    match = /^\/v1\/incidents\/([a-f0-9-]+)\/updates$/.exec(path);
    if (match && method === 'POST') {
      if (!await db.updateIncident(match[1], processUpdate(await json(req)))) throw missing();
      return send(res, 204);
    }
    if (path === '/v1/status-page/components' && method === 'GET') {
      const [items, monitors] = await Promise.all([db.listComponents(), db.listMonitors()]);
      return send(res, 200, {
        items,
        monitors: monitors.filter(item => item.published).map(({ id, name, state, paused }) => ({
          id, name, state: paused ? 'paused' : state
        }))
      });
    }
    if (path === '/v1/status-page/components' && method === 'POST') {
      const body = await json(req);
      const item = await db.addComponent({
        name: text(body.name, 'name', 80), state: choice(body.state ?? 'operational', 'state', componentStates)
      });
      return send(res, 201, item);
    }
    match = /^\/v1\/status-page\/components\/([a-f0-9-]+)$/.exec(path);
    if (match && method === 'PATCH') {
      const body = await json(req);
      const item = await db.changeComponent(match[1], {
        name: body.name === undefined ? null : text(body.name, 'name', 80),
        state: body.state === undefined ? null : choice(body.state, 'state', componentStates)
      });
      if (!item) throw missing();
      return send(res, 200, item);
    }
    if (match && method === 'DELETE') {
      if (!await db.removeComponent(match[1])) throw missing();
      return send(res, 204);
    }

    if (path === '/v1/status-page' && method === 'GET') {
      return send(res, 200, { ...await db.page(tenant.name), path: '/status/' + tenant.slug });
    }
    if (path === '/v1/status-page' && method === 'PATCH') {
      const body = await json(req);
      const prior = await db.page(tenant.name);
      const next = {
        title: text(body.title ?? prior.title, 'title', 80),
        description: text(body.description ?? prior.description, 'description', 240, true),
        theme: body.theme === undefined ? prior.theme : choice(body.theme, 'theme', ['light', 'graphite']),
        enabled: Boolean(bit(body.enabled ?? prior.enabled, 'enabled'))
      };
      await db.setPage(next);
      return send(res, 200, { ...next, path: '/status/' + tenant.slug });
    }
    throw missing();
  }

  return (req, res) => {
    route(req, res).catch(error => {
      if (!error.status) console.error('API request error.', error.message);
      if (!res.headersSent) send(res, error.status ?? 500, { error: error.status ? error.message : 'Unexpected service error.' });
      else res.end();
    });
  };
}

export function createApi(storage) {
  return createServer({ requestTimeout: 15_000, headersTimeout: 10_000 }, createRequestHandler(storage));
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const port = Number(process.env.PORT || 4388);
  const host = process.env.OVERLINE_HOST || '127.0.0.1';
  const server = createApi(await runtimeStorage());
  const displayHost = host.includes(':') ? '[' + host + ']' : host;
  server.listen(port, host, () => console.log('Overline API listening on http://' + displayHost + ':' + server.address().port));
}
