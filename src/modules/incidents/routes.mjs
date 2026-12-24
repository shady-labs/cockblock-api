import { states, bad, missing, text, choice, bit, monitorReference, json, send } from '../../lib/http.mjs';

function processUpdate(body) {
  return { state: choice(body.state, 'state', states), message: text(body.message, 'message', 1500) };
}


export async function incidents({ req, res, path, method, url, db }) {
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

  const match = /^\/v1\/incidents\/([a-f0-9-]+)\/updates$/.exec(path);
  if (match && method === 'POST') {
    if (!await db.updateIncident(match[1], processUpdate(await json(req)))) throw missing();
    return send(res, 204);
  }
  throw missing();
}
