import { ApiError, bad, missing, text, choice, bit, urlTarget, monitorReference, json, send } from '../../lib/http.mjs';


export async function alerts({ req, res, path, method, url, tenant, db }) {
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
  const match = /^\/v1\/webhooks\/([a-f0-9-]+)(\/test)?$/.exec(path);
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

  throw missing();
}
