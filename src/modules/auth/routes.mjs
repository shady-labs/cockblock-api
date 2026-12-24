import { adminRoutes } from '../admin/routes.mjs';
import { workspaceRoutes } from '../workspaces/routes.mjs';
import { randomUUID } from 'node:crypto';
import express from 'express';
import {
  generateAuthenticationOptions,
  generateRegistrationOptions,
  verifyAuthenticationResponse,
  verifyRegistrationResponse
} from '@simplewebauthn/server';
import { createRequestHandler } from '../../../api.mjs';

function fail(status, message) {
  return Object.assign(new Error(message), { status });
}

function cookie(req, name) {
  const match = (req.headers.cookie ?? '').split(';').map(part => part.trim()).find(part => part.startsWith(name + '='));
  const value = match?.slice(name.length + 1);
  return /^[A-Za-z0-9_-]{43}$/.test(value ?? '') ? value : null;
}

function createInput(body) {
  const name = typeof body?.name === 'string' ? body.name.trim() : '';
  const handle = typeof body?.handle === 'string' ? body.handle.trim().toLowerCase() : '';
  if (!name || name.length > 60) throw fail(400, 'Enter a workspace name of up to 60 characters.');
  if (!/^[a-z][a-z0-9_-]{2,31}$/.test(handle)) throw fail(400, 'Use 3 to 32 letters, numbers, hyphens, or underscores for your username. Start with a letter.');
  return { id: randomUUID(), name, handle };
}

export function installDashboard(app, storage, configuredOrigin = process.env.OVERLINE_APP_ORIGIN) {
  if (process.env.VERCEL && !configuredOrigin) throw new Error('Set OVERLINE_APP_ORIGIN to the web origin');
  const origin = new URL(configuredOrigin ?? 'http://localhost:3000');
  const secure = origin.protocol === 'https:';
  if ((!secure && origin.hostname !== 'localhost') || origin.pathname !== '/' || origin.search || origin.hash || origin.username || origin.password) {
    throw new Error('OVERLINE_APP_ORIGIN must be an HTTPS origin, or localhost for development.');
  }
  const rpID = origin.hostname;
  const sessionName = secure ? '__Host-overline-session' : 'overline-session';
  const challengeName = secure ? '__Host-overline-challenge' : 'overline-challenge';
  const cookieFlags = { path: '/', httpOnly: true, secure, sameSite: 'lax' };
  const accounts = storage.accounts;

  function privateHeaders(_req, res, next) {
    res.set({
      'Cache-Control': 'no-store',
      'Referrer-Policy': 'no-referrer',
      'X-Content-Type-Options': 'nosniff',
      'X-Frame-Options': 'DENY',
      'Content-Security-Policy': "default-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; object-src 'none'"
    });
    next();
  }

  function sameOrigin(req, res, next) {
    if (!['GET', 'HEAD'].includes(req.method) && req.headers.origin !== origin.origin) {
      res.status(403).json({ error: 'Open the Overline interface to make this request.' });
      return;
    }
    next();
  }

  function available(_req, res, next) {
    if (!accounts) {
      res.status(503).json({ error: 'The account interface requires Overline’s PostgreSQL store.' });
      return;
    }
    next();
  }

  const sessionToken = req => cookie(req, sessionName);

  async function session(req) {
    const token = sessionToken(req);
    return token ? await accounts.session(token) : null;
  }

  async function requireSession(req) {
    const identity = await session(req);
    if (!identity) throw fail(401, 'Sign in to continue.');
    return identity;
  }

  async function setSession(req, res, token) {
    const previous = sessionToken(req);
    if (previous) await accounts.signOut(previous);
    res.cookie(sessionName, token, { ...cookieFlags, maxAge: accounts.sessionDuration });
    res.clearCookie(challengeName, cookieFlags);
  }

  async function challenge(req, kind) {
    const token = cookie(req, challengeName);
    const entry = token && await accounts.consumeChallenge(token, kind);
    if (!entry) throw fail(400, 'This passkey request expired. Start again.');
    return entry;
  }

  async function issue(req, res, kind, options, input) {
    const client = process.env.VERCEL ? req.get('x-vercel-forwarded-for') : null;
    const address = client?.split(',')[0].trim().slice(0, 64) || req.socket.remoteAddress || 'unknown';
    const token = await accounts.issueChallenge(kind, options.challenge, input, address, cookie(req, challengeName));
    res.cookie(challengeName, token, { ...cookieFlags, maxAge: accounts.challengeDuration });
    res.json(options);
  }

  app.use('/app', privateHeaders);
  const auth = express.Router();
  auth.use(sameOrigin, available, express.json({ limit: '32kb' }));
  app.use('/app/auth', auth);

  auth.get('/session', async (req, res) => {
    const identity = await session(req);
    if (!identity) {
      res.json({ user: null });
      return;
    }
    const workspaces = await accounts.workspaces(identity.userId);
    res.json({
      user: { name: identity.userName }, admin: identity.admin,
      workspace: { slug: identity.slug, name: identity.name, pilot: identity.selfServe },
      workspaces
    });
  });

  auth.post('/register/options', async (req, res) => {
    const input = createInput(req.body);
    if (!await accounts.signupAvailable()) throw fail(409, 'The free pilot has reached its account limit.');
    if (await accounts.handleTaken(input.handle)) throw fail(409, 'That username is already taken.');
    const options = await generateRegistrationOptions({
      rpName: 'Overline',
      rpID,
      userID: new TextEncoder().encode(input.id),
      userName: input.handle,
      userDisplayName: input.name,
      attestationType: 'none',
      timeout: 120_000,
      authenticatorSelection: { residentKey: 'required', userVerification: 'required' }
    });
    await issue(req, res, 'register', options, input);
  });

  auth.post('/register/verify', async (req, res) => {
    const entry = await challenge(req, 'register');
    let verified;
    try {
      verified = await verifyRegistrationResponse({
        response: req.body,
        expectedChallenge: entry.challenge,
        expectedOrigin: origin.origin,
        expectedRPID: rpID,
        requireUserVerification: true
      });
    } catch {
      throw fail(400, 'Passkey registration could not be verified. Start again.');
    }
    if (!verified.verified || !verified.registrationInfo) throw fail(400, 'Passkey registration could not be verified.');
    const credential = verified.registrationInfo.credential;
    const token = await accounts.createAccount(entry.context, {
      ...credential,
      transports: Array.isArray(req.body?.response?.transports) ? req.body.response.transports.filter(t => typeof t === 'string').slice(0, 8) : []
    });
    await setSession(req, res, token);
    res.status(201).json({ ok: true });
  });

  auth.post('/login/options', async (req, res) => {
    const options = await generateAuthenticationOptions({ rpID, userVerification: 'required', timeout: 120_000 });
    await issue(req, res, 'login', options, {});
  });

  auth.post('/login/verify', async (req, res) => {
    const entry = await challenge(req, 'login');
    const id = req.body?.id;
    const credential = typeof id === 'string' && id.length <= 1400 ? await accounts.passkey(id) : null;
    if (!credential) throw fail(401, 'That passkey is not registered with Overline.');
    let verified;
    try {
      verified = await verifyAuthenticationResponse({
        response: req.body,
        expectedChallenge: entry.challenge,
        expectedOrigin: origin.origin,
        expectedRPID: rpID,
        requireUserVerification: true,
        credential: {
          id: credential.id,
          publicKey: new Uint8Array(credential.public_key),
          counter: Number(credential.counter),
          transports: credential.transports
        }
      });
    } catch {
      throw fail(401, 'Passkey sign-in could not be verified. Try again.');
    }
    if (!verified.verified) throw fail(401, 'Passkey sign-in could not be verified.');
    const token = await accounts.login(credential, verified.authenticationInfo.newCounter, sessionToken(req));
    await setSession(req, res, token);
    res.json({ ok: true });
  });

  auth.post('/sign-out', async (req, res) => {
    const token = sessionToken(req);
    if (token) await accounts.signOut(token);
    res.clearCookie(sessionName, cookieFlags);
    res.clearCookie(challengeName, cookieFlags);
    res.status(204).end();
  });

  workspaceRoutes(auth, { accounts, requireSession, sessionToken, fail });
  adminRoutes(app, { storage, privateHeaders, sameOrigin, available, sessionToken });
  app.use('/app/api', sameOrigin, available, createRequestHandler(storage, { accountWorkspace: session }));
  app.use(['/app','/admin'], (error, req, res, next) => {
    if (res.headersSent) return next(error);
    if (req.originalUrl.startsWith('/admin/workspace/') && [401,403].includes(error.status)) res.set('X-Visit-Ended','1');
    if (!error.status) console.error('Account request failed.', error.code ?? error.message);
    res.status(error.status ?? 500).json({
      error: error.type === 'entity.parse.failed' ? 'Enter valid data.' :
        error.type === 'entity.too.large' ? 'The request is too large.' :
        error.status && error.status < 500 ? error.message : 'The account service is unavailable. Try again.'
    });
  });
}
