
import test from 'node:test';
import assert from 'node:assert/strict';
import { createHash, generateKeyPairSync, randomBytes, sign } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { once } from 'node:events';

import express from 'express';
import { PGlite } from '@electric-sql/pglite';
import { isoCBOR } from '@simplewebauthn/server/helpers';
import { createPostgresStorage } from './postgres.mjs';
import { createRequestHandler } from './api.mjs';
import { installDashboard } from './app-routes.mjs';

const b64 = bytes => Buffer.from(bytes).toString('base64url');
const sha = bytes => createHash('sha256').update(bytes).digest();

function authenticator(origin) {
  const { privateKey, publicKey } = generateKeyPairSync('ec', { namedCurve: 'prime256v1' });
  const jwk = publicKey.export({ format: 'jwk' });
  const id = randomBytes(32);
  const cose = isoCBOR.encode(new Map([
    [1, 2], [3, -7], [-1, 1], [-2, new Uint8Array(Buffer.from(jwk.x, 'base64url'))], [-3, new Uint8Array(Buffer.from(jwk.y, 'base64url'))]
  ]));
  const rp = sha(new URL(origin).hostname);
  let handle;
  let counter = 0;
  const idLength = Buffer.alloc(2);
  idLength.writeUInt16BE(id.length);
  const clientData = (type, challenge) => Buffer.from(JSON.stringify({ type, challenge, origin, crossOrigin: false }));

  return {
    register(options) {
      handle = options.user.id;
      const authData = Buffer.concat([rp, Buffer.from([0x45]), Buffer.alloc(4), Buffer.alloc(16), idLength, id, cose]);
      const attestation = isoCBOR.encode(new Map([['fmt', 'none'], ['attStmt', new Map()], ['authData', new Uint8Array(authData)]]));
      return {
        id: b64(id), rawId: b64(id), type: 'public-key', clientExtensionResults: {},
        response: { clientDataJSON: b64(clientData('webauthn.create', options.challenge)), attestationObject: b64(attestation), transports: ['internal'] }
      };
    },
    login(options) {
      const count = Buffer.alloc(4);
      count.writeUInt32BE(++counter);
      const authData = Buffer.concat([rp, Buffer.from([0x05]), count]);
      const client = clientData('webauthn.get', options.challenge);
      return {
        id: b64(id), rawId: b64(id), type: 'public-key', clientExtensionResults: {},
        response: { clientDataJSON: b64(client), authenticatorData: b64(authData), signature: b64(sign('sha256', Buffer.concat([authData, sha(client)]), privateKey)), userHandle: handle }
      };
    }
  };
}

test('passkeys create isolated workspaces and let an owner manage monitors, alerts, and status', async t => {
  const engine = new PGlite();
  for (const file of ['001_overline.sql', '002_self_service.sql', '003_status_page_components.sql', '004_status_page_theme.sql', '005_infrastructure.sql', '006_infrastructure_alerts.sql']) {
    await engine.exec(readFileSync(new URL('./supabase/migrations/' + file, import.meta.url), 'utf8'));
  }
  const wrap = target => ({
    async query(sql, values) {
      const result = await target.query(sql, values);
      return { ...result, rowCount: result.affectedRows };
    }
  });
  const storage = createPostgresStorage({
    ...wrap(engine),
    transaction: operation => engine.transaction(tx => operation(wrap(tx)))
  });
  const existingKey = await storage.registry.provision('old-pilot', 'Existing Pilot');
  const app = express();
  const origin = 'http://localhost:4388';
  installDashboard(app, storage, origin);
  app.use(createRequestHandler(storage));
  const server = app.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(async () => {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await engine.close();
  });
  const base = 'http://127.0.0.1:' + server.address().port;

  async function request(path, { body, method = body === undefined ? 'GET' : 'POST', status = 200, cookie, suppliedOrigin = origin } = {}) {
    const response = await fetch(base + path, {
      method,
      headers: { Origin: suppliedOrigin, ...(body === undefined ? {} : { 'Content-Type': 'application/json' }), ...(cookie ? { Cookie: cookie } : {}) },
      body: body === undefined ? undefined : JSON.stringify(body)
    });
    const content = response.headers.get('content-type');
    const result = content?.includes('json') ? await response.json() : await response.text();
    assert.equal(response.status, status, path + ' returned ' + response.status + ' ' + JSON.stringify(result));
    return { result, cookies: response.headers.getSetCookie().map(entry => entry.split(';')[0]) };
  }

  async function register(handle, name) {
    const device = authenticator(origin);
    const beginning = await request('/app/auth/register/options', { body: { handle, name } });
    assert.equal(beginning.result.authenticatorSelection.residentKey, 'required');
    const proof = device.register(beginning.result);
    const finished = await request('/app/auth/register/verify', { body: proof, cookie: beginning.cookies[0], status: 201 });
    const session = finished.cookies.find(entry => entry.startsWith('overline-session='));
    await request('/app/auth/register/verify', { body: proof, cookie: beginning.cookies[0], status: 400 });
    return { session, device };
  }

  const home = await fetch(base + '/', { headers: { Accept: 'text/html' } });
  assert.equal(home.status, 200);
  assert.match(home.headers.get('vary'), /Accept/);
  const landing = await home.text();
  assert.match(landing, /Try live demo/);
  assert.match(landing, /Simulate outage/);
  const font = await fetch(base + '/app/geist-mono.woff2');
  assert.equal(font.headers.get('content-type'), 'font/woff2');
  assert.equal(Buffer.from(await font.arrayBuffer()).subarray(0, 4).toString(), 'wOF2');
  assert.equal((await request('/')).result.service, 'Overline');
  assert.match(landing, /href="\/docs#mcp"/);
  const docs = (await request('/docs')).result;
  assert.match(docs, /id="mcp"/);
  assert.match(docs, /id="api"/);
  const demo = await fetch(base + '/demo');
  assert.match(demo.headers.get('content-security-policy'), /connect-src 'none'/);
  assert.match(await demo.text(), /<body data-demo>/);
  assert.equal(demo.headers.get('set-cookie'), null);
  assert.match((await request('/app')).result, /Create your workspace/);
  await request('/app/api/monitors', { status: 401 });
  await request('/app/auth/register/options', {
    body: { handle: 'untrusted', name: 'Untrusted' }, suppliedOrigin: 'https://another.example', status: 403
  });
  const alice = await register('alice', 'Alice Engineering');
  const bob = await register('bob', 'Bob Engineering');
  const aSession = (await request('/app/auth/session', { cookie: alice.session })).result;
  const bSession = (await request('/app/auth/session', { cookie: bob.session })).result;
  assert.notEqual(aSession.workspace.slug, bSession.workspace.slug);

  const componentPath = '/app/api/status-page/components';
  const { result: component } = await request(componentPath, {
    cookie: bob.session, status: 201, body: { name: 'Billing' }
  });
  assert.deepEqual((await request(componentPath, { cookie: alice.session })).result.items, []);
  await request('/app/api/incidents', { cookie: bob.session, status: 201, body: {
    title: 'Billing outage', impact: 'major', state: 'investigating', message: 'We are investigating.',
    componentId: component.id, published: true
  } });
  await request('/app/api/status-page', { cookie: bob.session, method: 'PATCH', body: { enabled: true } });
  const bobStatus = (await request('/status/' + bSession.workspace.slug + '/data')).result;
  assert.equal(bobStatus.components[0].name, 'Billing');
  assert.equal(bobStatus.incidents[0].componentId, component.id);

  const monitor = (await request('/app/api/monitors', {
    cookie: alice.session, status: 201,
    body: { name: 'Production API', type: 'http', target: 'https://example.com/health', published: true }
  })).result;
  assert.equal(monitor.intervalSeconds, 120);
  await request('/app/api/monitors/' + monitor.id, { cookie: bob.session, status: 404 });
  await request('/app/api/monitors/' + monitor.id, { cookie: alice.session, status: 403, method: 'PATCH', body: { paused: true }, suppliedOrigin: 'https://another.example' });
  const hook = (await request('/app/api/webhooks', {
    cookie: alice.session, status: 201,
    body: { name: 'On-call', url: 'https://example.com/webhook', monitorId: monitor.id, event: 'both' }
  })).result;
  assert.equal(hook.monitor, monitor.id);
  await request('/app/api/webhooks/' + hook.id + '/test', { cookie: alice.session, method: 'POST', status: 202 });
  await request('/app/api/status-page', { cookie: alice.session, method: 'PATCH', body: { title: 'Alice status', enabled: true } });
  const publicStatus = (await request('/status/' + aSession.workspace.slug + '/data')).result;
  assert.equal(publicStatus.title, 'Alice status');
  assert.equal(publicStatus.components[0].name, monitor.name);
  assert.equal((await request('/app/api/monitors', { cookie: bob.session })).result.items.length, 0);

  await request('/app/auth/workspace/link', { cookie: alice.session, body: { key: existingKey } });
  await request('/app/auth/workspace/link', { cookie: bob.session, body: { key: existingKey }, status: 409 });
  const linked = (await request('/app/auth/session', { cookie: alice.session })).result;
  assert.equal(linked.workspace.slug, 'old-pilot');
  assert.deepEqual(linked.workspaces.map(item => item.slug).sort(), [aSession.workspace.slug, 'old-pilot'].sort());
  await request('/app/auth/workspace/select', { cookie: alice.session, body: { slug: bSession.workspace.slug }, status: 404 });
  await request('/app/auth/sign-out', { method: 'POST', cookie: alice.session, status: 204 });
  await request('/app/api/monitors', { cookie: alice.session, status: 401 });

  const login = await request('/app/auth/login/options', { method: 'POST' });
  const entered = await request('/app/auth/login/verify', { cookie: login.cookies[0], body: alice.device.login(login.result) });
  const loggedIn = entered.cookies.find(entry => entry.startsWith('overline-session='));
  assert.equal((await request('/app/auth/session', { cookie: loggedIn })).result.user.name, 'Alice Engineering');
});
