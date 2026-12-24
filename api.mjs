import { createServer } from 'node:http';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { runtimeStorage, sqliteStorage } from './src/database/runtime.mjs';
import { scheduledPilot, ApiError, missing, json, send } from './src/lib/http.mjs';
import { randomBytes } from 'node:crypto';
import { servers, serverSample } from './src/modules/infrastructure/routes.mjs';
import { monitors } from './src/modules/monitors/routes.mjs';
import { alerts } from './src/modules/alerts/routes.mjs';
import { incidents } from './src/modules/incidents/routes.mjs';
import { statusPage } from './src/modules/status-pages/routes.mjs';
export { serverState } from './src/modules/infrastructure/routes.mjs';

// Serve only the required build inputs, with no repository credentials or host config.
const installer = readFileSync(new URL('./agent/install.sh', import.meta.url), 'utf8')
  .replace('# BUILD_INPUTS', () => [
    ['Dockerfile', readFileSync(new URL('./agent/Dockerfile', import.meta.url), 'utf8')],
    ['go.mod', readFileSync(new URL('./agent/go.mod', import.meta.url), 'utf8')],
    ['report.go', readFileSync(new URL('./agent/report.go', import.meta.url), 'utf8')],
    ['services.go', readFileSync(new URL('./agent/services.go', import.meta.url), 'utf8')],
    ['main.go', readFileSync(new URL('./agent/main.go', import.meta.url), 'utf8')]
  ].map(([name, source]) => `cat > "$build/${name}" <<'OVERLINE_EOF'\n${source}\nOVERLINE_EOF`).join('\n'));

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
    let match = /^\/status\/([a-z][a-z0-9-]{2,39})(\/data)?\/?$/.exec(path);
    if (match && method === 'GET') {
      const tenant = await registry.workspace(match[1]);
      const page = tenant && await workspace(tenant.slug).publicStatus(tenant.name);
      if (!page) throw missing();
      if (match[2]) {
        const components = page.components.map(({ daily, ...component }) => component);
        return send(res, 200, { ...page, components });
      }
      return send(res, 200, page);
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

    if (path === '/v1/workspace' && method === 'GET') return send(res, 200, tenant);
    const context = { req, res, path, method, url, tenant, db, registry, storage };
    switch (path.split('/')[2]) {
      case 'servers': return servers(context);
      case 'monitors': return monitors(context);
      case 'webhooks': return alerts(context);
      case 'deliveries': return alerts(context);
      case 'incidents': return incidents(context);
      case 'status-page': return statusPage(context);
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
