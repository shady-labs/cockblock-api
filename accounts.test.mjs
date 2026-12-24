
import test from 'node:test';
import assert from 'node:assert/strict';
import { createHash, generateKeyPairSync, randomBytes, sign } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { once } from 'node:events';
import { migrations } from './scripts/migrate.mjs';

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
  for (const file of ['001_overline.sql', '002_self_service.sql', '003_status_page_components.sql', '004_status_page_theme.sql', '005_infrastructure.sql', '006_infrastructure_alerts.sql','007_platform_admin.sql']) {
    await engine.exec(readFileSync(new URL('./supabase/migrations/' + file, import.meta.url), 'utf8'));
  }
  await engine.exec('CREATE ROLE overline_runtime');
  await engine.exec(readFileSync(new URL('./supabase/migrations/007_platform_admin.sql', import.meta.url), 'utf8'));
  await engine.exec(readFileSync(new URL('./supabase/migrations/008_admin_owner.sql', import.meta.url), 'utf8'));
  for (const file of migrations().slice(8)) await engine.exec(file.sql);
  const permissions = await engine.query(`SELECT
    has_table_privilege('overline_runtime','overline.platform_admins','SELECT') AS readable,
    has_table_privilege('overline_runtime','overline.platform_admins','INSERT,UPDATE,DELETE') AS grantable,
    has_table_privilege('overline_runtime','overline.admin_audit','UPDATE,DELETE') AS editable`);
  assert.deepEqual(permissions.rows[0],{readable:true,grantable:false,editable:false});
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

  await request('/admin/overview', {status:401});
  await request('/admin', {cookie:bob.session,status:403});
  await engine.query("INSERT INTO overline.platform_admins(user_id) SELECT id FROM overline.app_users WHERE handle='alice'");
  await request('/admin/overview', {cookie:loggedIn,status:401});
  const signIn = async (device,status=200) => {
    const challenge = await request('/app/auth/login/options', {method:'POST'});
    const result = await request('/app/auth/login/verify', {cookie:challenge.cookies[0], body:device.login(challenge.result),status});
    return result.cookies.find(c=>c.startsWith('overline-session='));
  };
  const beforeOwner=await signIn(alice.device);
  await engine.query('UPDATE overline.app_sessions SET expires=expires-1000 WHERE token_hash=$1',[sha(beforeOwner.split('=')[1]).toString('hex')]);
  await engine.query('UPDATE overline.platform_admins SET owner_since=floor(extract(epoch FROM clock_timestamp())*1000)');
  await request('/admin/overview',{cookie:beforeOwner,status:401});
  const cookie = await signIn(alice.device);
  const overview = async () => (await request('/admin/overview',{cookie})).result;
  const manage = async (body,status=200) => (await request('/admin/manage',{cookie,body,status})).result;
  const state = await overview();
  assert.equal(state.workspaces.length,3);
  assert.doesNotMatch(JSON.stringify(state),/https:|token_hash|public_key/);
  const target = bSession.workspace.slug;
  const bobId = state.users.find(u=>u.handle==='bob').id;
  assert.equal(state.canManageAdmins,true);
  const ownerId=state.users.find(u=>u.owner).id;
  await manage({action:'suspend',target:ownerId},403);
  await manage({action:'revoke-admin',target:ownerId},403);
  const grant={action:'grant-admin',target:bobId};
  const revoke={action:'revoke-admin',target:bobId};
  await manage(grant);
  await manage(grant,409);
  await request('/admin/overview',{cookie:bob.session,status:401});
  const second=await signIn(bob.device);
  assert.equal((await request('/admin/overview',{cookie:second})).result.canManageAdmins,false);
  for(const action of ['grant-admin','revoke-admin']){
    await request('/admin/manage',{cookie:second,body:{action,target:ownerId,canManageAdmins:true},status:403});
  }
  const secondHash=sha(second.split('=')[1]).toString('hex');
  await engine.exec('GRANT USAGE ON SCHEMA overline TO overline_runtime; SET ROLE overline_runtime');
  const denied=await engine.query('SELECT overline.change_admin($1,$2,true) AS result',[secondHash,'unrelated']);
  const ownerHash=sha(cookie.split('=')[1]).toString('hex');
  const protectedOwner=await engine.query('SELECT overline.change_admin($1,$2,false) AS result',[ownerHash,ownerId]);
  assert.equal(protectedOwner.rows[0].result,'denied');
  const duplicate=await engine.query('SELECT overline.change_admin($1,$2,true) AS result',[ownerHash,bobId]);
  assert.equal(duplicate.rows[0].result,'unchanged');
  assert.equal(denied.rows[0].result,'denied');
  await engine.exec('RESET ROLE');
  const support=(await request('/admin/manage',{cookie:second,body:{action:'enter',target:'old-pilot'}})).result;
  await manage(revoke);
  await request('/admin/overview',{cookie:second,status:403});
  await request('/admin/workspace/'+support.id+'/context',{cookie:second,status:403});
  assert.equal((await request('/app/auth/session',{cookie:second})).result.workspace.slug,bSession.workspace.slug);
  assert.deepEqual((await overview()).audit.filter(a=>a.target===bobId).map(a=>a.action),['revoke-admin','grant-admin']);
  const entry = {action:'enter',target};
  await request('/admin/manage',{cookie,body:entry,status:403,suppliedOrigin:'https://elsewhere.example'});
  await request('/admin/manage',{cookie:bob.session,body:entry,status:403});
  const {id} = await manage(entry);
  assert.ok((await overview()).audit.some(a=>a.action==='enter' && a.target===target && a.handle==='alice' && a.detail===''));
  const path = '/admin/workspace/'+id;
  assert.equal((await request(path+'/context',{cookie})).result.workspace.slug,target);
  await request(path+'/context',{cookie:bob.session,status:403});
  await request(path+'/api/status-page',{cookie,method:'PATCH',body:{title:'Edited in support'}});
  assert.equal((await request('/app/api/status-page',{cookie:bob.session})).result.title,'Edited in support');
  assert.deepEqual((await request('/app/auth/session',{cookie})).result.workspaces,linked.workspaces);
  await manage({action:'exit',target:id});
  await request(path+'/api/status-page',{cookie,status:403});
  assert.ok((await overview()).audit.some(a=>a.detail==='PATCH /status-page' && a.target===target));
  await manage({action:'policy',target,monitors:0,hooks:1,servers:2,agentSignup:false,webhookSignup:false});
  await request('/app/api/servers',{cookie:bob.session,body:{name:'Edge'},status:403});
  await request('/app/api/webhooks',{cookie:bob.session,body:{name:'Support',url:'https://example.com/hook',event:'both'},status:403});
  await request('/app/api/monitors',{cookie:bob.session,body:{name:'Test',type:'http',target:'https://example.com'},status:409});
  await manage({action:'suspend',target:bobId});
  await request('/app/api/monitors',{cookie:bob.session,status:401});
  await signIn(bob.device,403);
  await manage(grant,409);
  await manage({action:'restore',target:bobId});
  const restored=await signIn(bob.device);
  await manage({action:'revoke',target:bobId});
  await request('/app/api/monitors',{cookie:restored,status:401});
  await manage({action:'capacity',value:0});
  assert.equal(Number((await overview()).settings.capacity),0);
  await request('/app/auth/register/options',{body:{handle:'charlie',name:'Charlie'},status:409});
  const expired=await manage(entry);
  await engine.query('UPDATE overline.admin_visits SET expires=0');
  await request('/admin/workspace/'+expired.id+'/context',{cookie,status:403});
  const visit=await manage(entry);
  const otherSession=await signIn(alice.device);
  await request('/admin/workspace/'+visit.id+'/context',{cookie:otherSession,status:403});
  await engine.query('DELETE FROM overline.platform_admins');
  await request('/admin/workspace/'+visit.id+'/context',{cookie,status:403});
  await request('/admin/overview',{cookie,status:403});
});
