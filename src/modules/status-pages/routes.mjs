import { componentStates, missing, text, choice, bit, json, send } from '../../lib/http.mjs';


export async function statusPage({ req, res, path, method, tenant, db }) {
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
  const match = /^\/v1\/status-page\/components\/([a-f0-9-]+)$/.exec(path);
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
