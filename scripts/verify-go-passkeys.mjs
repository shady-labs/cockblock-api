import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { createServer, request } from 'node:http';
import { setTimeout as delay } from 'node:timers/promises';
import express from 'express';
import { chromium } from 'playwright-core';
import { createPostgresStorage, postgresDriver } from '../src/database/postgres/index.mjs';
import { installDashboard } from '../src/modules/auth/routes.mjs';

// Local-only rehearsal. Chrome generates a fresh virtual authenticator for each
// account. No browser profile, real passkey or hosted origin is used.
const runtimeURL = process.env.OVERLINE_GO_TEST_DATABASE_URL;
const adminURL = process.env.TEST_ADMIN_URL;
const executable = process.argv[2];
if (!runtimeURL || !executable || process.env.VERCEL) {
  throw new Error('Provide the loopback test database and an API executable outside Vercel.');
}
function localDatabase(connection) {
  const url = new URL(connection);
  if (!['127.0.0.1', 'localhost', '[::1]'].includes(url.hostname) ||
      !/^\/cockblock_go_test[a-z0-9_-]*$/.test(url.pathname) || url.search || url.hash) {
    throw new Error('Expected a disposable loopback cockblock_go_test database.');
  }
  return url.host + url.pathname;
}
const target = localDatabase(runtimeURL);
if (adminURL && target !== localDatabase(adminURL)) throw new Error('Database mismatch.');
const db = await postgresDriver(runtimeURL);
const admin = adminURL && await postgresDriver(adminURL);
const fixture = 'browser-' + randomUUID().slice(0, 18);
const accounts = [fixture + '-node', fixture + '-go', fixture + '-roll', fixture + '-back'];

// Keep the Relying Party and cookie jar stable while changing the backend
// behind one local origin, including between options and verification.
let upstream;
const site = createServer((req, res) => {
  if (req.url === '/') {
    res.writeHead(200, {'Content-Type':'text/html'});
    return res.end('<!doctype html><title>Passkey integration test</title>');
  }
  if (!req.url.startsWith('/app/') && !req.url.startsWith('/admin')) {
    res.writeHead(404);
    return res.end();
  }
  const proxy = request({
    host: '127.0.0.1', port: upstream, method: req.method, path: req.url, headers: req.headers
  }, response => {
    res.writeHead(response.statusCode, response.headers);
    response.pipe(res);
  });
  proxy.on('error', () => { res.writeHead(502); res.end(); });
  req.pipe(proxy);
});
let go, reference, browser;
try {
  site.listen(0,'127.0.0.1');
  await once(site, 'listening');
  const origin = 'http://localhost:' + site.address().port;
  const app = express();
  installDashboard(app, createPostgresStorage(db), origin);
  reference = app.listen(0,'127.0.0.1');
  await once(reference, 'listening');
  const nodePort = reference.address().port;
  go = spawn(executable, [], {
    env: {
      PATH: process.env.PATH, PORT:'0', OVERLINE_HOST:'127.0.0.1', OVERLINE_APP_ORIGIN:origin,
      OVERLINE_DATABASE_URL:runtimeURL, OVERLINE_DATABASE_CA:process.env.OVERLINE_DATABASE_CA ?? ''
    },
    stdio: ['ignore','ignore','pipe']
  });
  const goPort = await Promise.race([
    new Promise(resolve => {
      let log = '';
      go.stderr.setEncoding('utf8').on('data', chunk => {
        log += chunk;
        const match = /"address":"127\.0\.0\.1:(\d+)"/.exec(log);
        if (match) resolve(Number(match[1]));
      });
    }),
    once(go, 'exit').then(() => { throw new Error('Go server exited early.'); }),
    delay(8000, null, {ref:false}).then(() => { throw new Error('Go server failed to start.'); })
  ]);
  browser = await chromium.launch({channel:'chrome',headless:true});

  for (const [index, handle] of accounts.entries()) {
    const first = index % 2 === 0 ? nodePort : goPort;
    const next = first === nodePort ? goPort : nodePort;
    const page = await browser.newPage();
    const cdp = await page.context().newCDPSession(page);
    await cdp.send('WebAuthn.enable');
    await cdp.send('WebAuthn.addVirtualAuthenticator', {options: {
      protocol:'ctap2', transport:'internal', hasResidentKey:true, hasUserVerification:true,
      isUserVerified:true, automaticPresenceSimulation:true
    }});
    await page.goto(origin);
    const call = async (port, path, body, expected = 200) => {
      upstream = port;
      const result = await page.evaluate(async ({ path, body }) => {
        const response = await fetch(path, body ? {
          method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)
        } : {});
        return {
          status:response.status,
          body:response.headers.get('content-type')?.includes('json') && response.status !== 204
            ? await response.json() : null
        };
      }, { path, body });
      // Do not include challenges, signed responses, visit IDs, session or account records.
      assert.equal(result.status, expected, 'Unexpected ' + (port === goPort ? 'Go' : 'Node') +
        ' response for ' + path.replace(/workspace\/[a-f0-9-]{36}/, 'workspace/visit'));
      return result.body;
    };
    const ceremony = async (kind, optionsPort, verifyPort, invalid = false) => {
      const base = '/app/auth/' + kind;
      const options = await call(optionsPort, base + '/options', {name:'Browser fixture',handle});
      const credential = await page.evaluate(async ({kind, options}) => {
        const signal = AbortSignal.timeout(10000);
        const key = kind === 'register'
          ? await navigator.credentials.create({publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(options),signal})
          : await navigator.credentials.get({publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(options),signal});
        return key.toJSON();
      }, {kind, options});
      if (kind === 'register') console.log('Virtual authenticator COSE algorithm', credential.response.publicKeyAlgorithm);
      if (invalid) {
        const signature = Buffer.from(credential.response.signature, 'base64url');
        signature[0] ^= 1;
        credential.response.signature = signature.toString('base64url');
        await call(verifyPort, base + '/verify', credential, 401);
        assert.deepEqual(await call(verifyPort, '/app/auth/session'), {user:null});
        return;
      }
      const response = await call(verifyPort, base + '/verify', credential, kind === 'register' ? 201 : 200);
      assert.equal(response.ok, true);
      await call(verifyPort, base + '/verify', credential, 400);
    };
    await ceremony('register', first, index < 2 ? first : next);
    const session = await call(first, '/app/auth/session');
    assert.ok(session.workspace.slug && session.workspace.pilot);
    assert.deepEqual(await call(next, '/app/auth/session'), session);
    assert.equal((await call(next, '/app/api/workspace')).slug, session.workspace.slug);
    await call(next, '/app/auth/sign-out', {}, 204);
    assert.deepEqual(await call(first, '/app/auth/session'), {user:null});
    await call(first, '/app/api/workspace', undefined, 401);
    await ceremony('login', goPort, goPort, true);
    await ceremony('login', next, next);
    assert.deepEqual(await call(first, '/app/auth/session'), session);
    // An in-flight assertion can finish on the other side of a deployment.
    await ceremony('login', first, next);
    await ceremony('login', next, first);
    if (admin && index === 1) {
      const row = (await admin.query('SELECT id FROM overline.app_users WHERE handle=$1',[handle])).rows[0];
      await admin.query('INSERT INTO overline.platform_admins(user_id) VALUES ($1)',[row.id]);
      await ceremony('login', nodePort, goPort);
      const other = (await db.query('SELECT workspace FROM overline.app_members m JOIN overline.app_users u ON u.id=m.user_id WHERE u.handle=$1',[accounts[0]])).rows[0];
      const visit = await call(goPort, '/admin/manage', {action:'enter',target:other.workspace});
      const route = '/admin/workspace/' + visit.id;
      assert.equal((await call(nodePort, route + '/context')).workspace.slug, other.workspace);
      assert.equal((await call(goPort, route + '/api/workspace')).slug, other.workspace);
      assert.equal((await call(goPort, '/app/api/workspace')).slug, session.workspace.slug);
      await call(nodePort, '/admin/manage', {action:'exit',target:visit.id});
      await call(goPort, route + '/context', undefined, 403);
      console.log('Go visit, Node context and exit, expired visit and original workspace passed.');
    }
    await page.close();
    console.log(['Node','Go','Node → Go','Go → Node'][index] + ' registration, session reuse, cross-runtime login, invalid signature and replay rejection, logout passed.');
  }
} finally {
  await browser?.close();
  site.close();
  reference?.close();
  if (go && go.exitCode === null) go.kill('SIGTERM');
  try {
    // Limit teardown to accounts and workspaces created in this run.
    const users = await db.query('SELECT id FROM overline.app_users WHERE handle=ANY($1::text[])',[accounts]);
    const ids = users.rows.map(row => row.id);
    if (admin) await admin.query('DELETE FROM overline.admin_audit WHERE actor=ANY($1::text[])',[ids]);
    await db.transaction(async tx => {
      const links = await tx.query('SELECT workspace FROM overline.app_members WHERE user_id=ANY($1::text[])',[ids]);
      await tx.query('DELETE FROM overline.app_users WHERE id=ANY($1::text[])',[ids]);
      await tx.query('DELETE FROM overline.workspaces WHERE slug=ANY($1::text[])',[links.rows.map(row => row.workspace)]);
    });
  } finally {
    await admin?.close();
    await db.close();
  }
}
