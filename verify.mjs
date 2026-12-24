
import assert from 'node:assert/strict';
import { setTimeout as delay } from 'node:timers/promises';

const base = new URL(process.argv[2] ?? 'invalid:', 'https://invalid.invalid');
if (base.protocol !== 'https:' || base.username || base.password || base.pathname !== '/' || base.search || base.hash) {
  throw new Error('Pass the HTTPS origin of your Overline deployment.');
}
const key = process.env.OVERLINE_VERIFY_API_KEY;
if (!/^ovl_[a-zA-Z0-9_-]{43}$/.test(key ?? '')) throw new Error('Set OVERLINE_VERIFY_API_KEY to the deployment-check workspace key.');

async function request(path, { method = 'GET', body, expected = 200 } = {}) {
  const headers = {};
  if (path.startsWith('/v1/')) headers.Authorization = 'Bearer ' + key;
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const response = await fetch(new URL(path, base), {
    method, headers, body: body === undefined ? undefined : JSON.stringify(body),
    signal: AbortSignal.timeout(12_000), redirect: 'error'
  });
  assert.equal(response.status, expected, method + ' ' + path.split('/').slice(0, 3).join('/') + ' returned ' + response.status);
  if (expected === 204) return null;
  return response.headers.get('content-type')?.includes('application/json') ? response.json() : response.text();
}

async function until(find, description) {
  const deadline = Date.now() + 45_000;
  do {
    const value = await find();
    if (value) return value;
    await delay(1000);
  } while (Date.now() < deadline);
  throw new Error('Timed out waiting for ' + description + '.');
}

const account = await request('/v1/workspace');
if (account.slug !== 'deployment-check') throw new Error('Use the dedicated deployment-check workspace.');
assert.equal((await request('/health')).worker, 'online');
console.log('HTTPS and worker readiness verified.');

const page = await request('/v1/status-page');
const created = [];
let hook;
let enabledPage = false;
try {
  const httpCheck = await request('/v1/monitors', {
    method: 'POST', expected: 201,
    body: { name: 'Deployment HTTPS check', type: 'http', target: new URL('/health', base).href, published: true }
  });
  created.push(httpCheck.id);
  const heartbeat = await request('/v1/monitors', {
    method: 'POST', expected: 201,
    body: { name: 'Deployment webhook receiver', type: 'heartbeat', intervalSeconds: 120 }
  });
  created.push(heartbeat.id);

  hook = await request('/v1/webhooks', {
    method: 'POST', expected: 201,
    body: { name: 'Deployment verification', url: new URL(heartbeat.heartbeatPath, base).href, monitorId: httpCheck.id }
  });
  const { deliveryId } = await request('/v1/webhooks/' + hook.id + '/test', { method: 'POST', expected: 202 });
  await until(async () => {
    const delivery = (await request('/v1/deliveries')).items.find(item => item.id === deliveryId);
    if (delivery?.state === 'failed') throw new Error('Webhook verification failed. ' + delivery.detail);
    return delivery?.state === 'delivered';
  }, 'a successful webhook delivery');
  await until(async () => (await request('/v1/monitors/' + heartbeat.id)).status === 'operational', 'heartbeat receipt');
  await until(async () => (await request('/v1/monitors/' + httpCheck.id)).status === 'operational', 'a successful HTTPS check');
  console.log('The worker completed an HTTPS check and delivered a webhook to the test heartbeat.');

  if (!page.enabled) {
    await request('/v1/status-page', { method: 'PATCH', body: { enabled: true } });
    enabledPage = true;
  }
  const published = await request(page.path + '/data');
  assert.ok(published.components.some(item => item.id === httpCheck.id && item.state === 'operational'));
  assert.ok(!published.components.some(item => item.id === heartbeat.id));
  assert.match(await request(page.path), /Deployment HTTPS check/);
  console.log('The public status page and feed show the successful check.');
} finally {
  if (enabledPage) await request('/v1/status-page', { method: 'PATCH', body: { enabled: false } });
  if (hook) await request('/v1/webhooks/' + hook.id, { method: 'DELETE', expected: 204 });
  for (const id of created) await request('/v1/monitors/' + id, { method: 'DELETE', expected: 204 });
}
