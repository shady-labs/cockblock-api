
import { createHash, randomBytes } from 'node:crypto';

const hash = value => createHash('sha256').update(value).digest('hex');
const opaque = () => randomBytes(32).toString('base64url');
export const sessionDuration = 7 * 24 * 60 * 60 * 1000;
const challengeDuration = 5 * 60 * 1000;
async function pilotSize(client) {
  return Number((await find(client, "SELECT value FROM overline.runtime WHERE key='account_limit'"))?.value ?? 10);
}

async function find(client, sql, ...args) {
  return (await client.query(sql, args)).rows[0];
}

async function lock(client, key) {
  await client.query('INSERT INTO overline.runtime (key,value) VALUES ($1,0) ON CONFLICT DO NOTHING', [key]);
  await client.query('SELECT key FROM overline.runtime WHERE key=$1 FOR UPDATE', [key]);
}

function problem(status, message) {
  return Object.assign(new Error(message), { status });
}

export function createAccounts(db) {
  async function insertSession(client, userId, workspace) {
    const token = opaque();
    await client.query(
      'INSERT INTO overline.app_sessions (token_hash,user_id,workspace,expires) VALUES ($1,$2,$3,$4)',
      [hash(token), userId, workspace, Date.now() + sessionDuration]
    );
    return token;
  }

  return {
    sessionDuration,
    challengeDuration,
    async issueChallenge(kind, challenge, context, clientId, prior) {
      const now = Date.now();
      const token = opaque();
      await db.transaction(async client => {
        await lock(client, 'app_challenge_gate');
        await client.query('DELETE FROM overline.app_challenges WHERE expires<=$1 OR token_hash=$2',
          [now, prior ? hash(prior) : null]);
        await client.query('DELETE FROM overline.app_sessions WHERE expires<=$1', [now]);
        const hits = await find(client,
          'SELECT count(*)::integer AS total, count(*) FILTER (WHERE client_hash=$1)::integer AS per_client FROM overline.app_challenges',
          hash(clientId)
        );
        if (hits.total >= 200 || hits.per_client >= 12) throw problem(429, 'Too many sign-in attempts. Try again in a few minutes.');
        await client.query(
          'INSERT INTO overline.app_challenges (token_hash,kind,challenge,client_hash,context,expires) VALUES ($1,$2,$3,$4,$5,$6)',
          [hash(token), kind, challenge, hash(clientId), JSON.stringify(context), now + challengeDuration]
        );
      });
      return token;
    },

    consumeChallenge: (token, kind) => find(db,
      'DELETE FROM overline.app_challenges WHERE token_hash=$1 AND kind=$2 AND expires>$3 RETURNING challenge,context',
      hash(token), kind, Date.now()
    ),

    handleTaken: async handle => Boolean(await find(db, 'SELECT id FROM overline.app_users WHERE handle=$1', handle)),

    async signupAvailable() {
      const usage = await find(db, 'SELECT count(*)::integer AS count FROM overline.app_users');
      return usage.count < await pilotSize(db);
    },

    createAccount(context, credential) {
      return db.transaction(async client => {
        await lock(client, 'app_signup_gate');
        const usage = await find(client, 'SELECT count(*)::integer AS count FROM overline.app_users');
        if (usage.count >= await pilotSize(client)) throw problem(409, 'The free pilot has reached its account limit.');
        if (await find(client, 'SELECT id FROM overline.app_users WHERE handle=$1', context.handle)) {
          throw problem(409, 'That username is already taken.');
        }
        const slug = 'team-' + randomBytes(8).toString('hex');
        const now = Date.now();
        await client.query(
          'INSERT INTO overline.app_users (id,handle,name,created) VALUES ($1,$2,$3,$4)',
          [context.id, context.handle, context.name, now]
        );
        await client.query(
          'INSERT INTO overline.app_passkeys (id,user_id,public_key,counter,transports) VALUES ($1,$2,$3,$4,$5)',
          [credential.id, context.id, Buffer.from(credential.publicKey), credential.counter, JSON.stringify(credential.transports ?? [])]
        );
        await client.query(
          'INSERT INTO overline.workspaces (slug,token_hash,name,created,self_serve) VALUES ($1,$2,$3,$4,true)',
          [slug, hash(opaque()), context.name, now]
        );
        await client.query('INSERT INTO overline.app_members (user_id,workspace,joined) VALUES ($1,$2,$3)', [context.id, slug, now]);
        return insertSession(client, context.id, slug);
      });
    },

    passkey: id => find(db, 'SELECT id,user_id,public_key,counter,transports FROM overline.app_passkeys WHERE id=$1', id),

    login(passkey, nextCounter, previousToken) {
      return db.transaction(async client => {
        const current = await find(client, 'SELECT counter FROM overline.app_passkeys WHERE id=$1 FOR UPDATE', passkey.id);
        if (!current || Number(current.counter) !== Number(passkey.counter)) {
          throw problem(409, 'The passkey was used in another sign-in. Try again.');
        }
        const user = await find(client, 'SELECT suspended FROM overline.app_users WHERE id=$1 FOR UPDATE', passkey.user_id);
        if (!user || user.suspended) throw problem(403, 'Account access is suspended.');
        const member = await find(client,
          `SELECT workspace FROM overline.app_members WHERE user_id=$1
           ORDER BY (workspace=(SELECT workspace FROM overline.app_sessions
             WHERE token_hash=$2 AND user_id=$1 AND expires>$3)) DESC, joined DESC,workspace LIMIT 1`,
          passkey.user_id, hash(previousToken ?? ''), Date.now()
        );
        if (!member) throw problem(403, 'There is no workspace for this account.');
        await client.query('UPDATE overline.app_passkeys SET counter=$2 WHERE id=$1', [passkey.id, nextCounter]);
        return insertSession(client, passkey.user_id, member.workspace);
      });
    },

    session: token => find(db,
      'SELECT s.user_id AS "userId",u.name AS "userName",s.workspace AS slug,w.name,w.self_serve AS "selfServe"' +
      ', EXISTS(SELECT 1 FROM overline.platform_admins a WHERE a.user_id=u.id) AS admin' +
      ' FROM overline.app_sessions s JOIN overline.app_users u ON u.id=s.user_id AND NOT u.suspended' +
      ' JOIN overline.workspaces w ON w.slug=s.workspace WHERE s.token_hash=$1 AND s.expires>$2',
      hash(token), Date.now()
    ),

    async workspaces(userId) {
      const { rows } = await db.query(
        'SELECT w.slug,w.name FROM overline.app_members m JOIN overline.workspaces w ON w.slug=m.workspace' +
        ' WHERE m.user_id=$1 ORDER BY m.joined,w.slug',
        [userId]
      );
      return rows;
    },

    async selectWorkspace(token, slug) {
      const row = await find(db,
        'UPDATE overline.app_sessions s SET workspace=$2 WHERE s.token_hash=$1 AND s.expires>$3 AND EXISTS' +
        ' (SELECT 1 FROM overline.app_members WHERE user_id=s.user_id AND workspace=$2) RETURNING s.workspace',
        hash(token), slug, Date.now()
      );
      if (!row) throw problem(404, 'Workspace not found.');
    },

    linkWorkspace(session, token, apiKey) {
      return db.transaction(async client => {
        const workspace = await find(client, 'SELECT slug FROM overline.workspaces WHERE token_hash=$1 FOR UPDATE', hash(apiKey));
        if (!workspace) throw problem(404, 'That workspace key was not recognized.');
        const owner = await find(client, 'SELECT user_id FROM overline.app_members WHERE workspace=$1', workspace.slug);
        if (owner && owner.user_id !== session.userId) throw problem(409, 'That workspace is already linked to an account.');
        if (!owner) {
          await client.query(
            'INSERT INTO overline.app_members (user_id,workspace,joined) VALUES ($1,$2,$3)',
            [session.userId, workspace.slug, Date.now()]
          );
        }
        const current = await find(client,
          'UPDATE overline.app_sessions SET workspace=$2 WHERE token_hash=$1 AND expires>$3 RETURNING workspace',
          hash(token), workspace.slug, Date.now()
        );
        if (!current) throw problem(401, 'Sign in again to continue.');
        return workspace.slug;
      });
    },

    signOut: token => db.query('DELETE FROM overline.app_sessions WHERE token_hash=$1', [hash(token)])
  };
}
