import { randomBytes } from 'node:crypto';
import { hash, rows, one, changed } from './query.mjs';
const token = () => 'ovl_' + randomBytes(32).toString('base64url');

export function createRegistry(db) {
  const findWorkspace = (slug, client = db) => one(client, 'SELECT slug,name FROM overline.workspaces WHERE slug=$1', slug);
  const registry = {
    async provision(slug, name) {
      const key = token();
      await db.query('INSERT INTO overline.workspaces (slug,token_hash,name,created) VALUES ($1,$2,$3,$4)', [slug, hash(key), name, Date.now()]);
      return key;
    },
    async rotate(slug) {
      const key = token();
      const saved = await changed(db, 'UPDATE overline.workspaces SET token_hash=$1 WHERE slug=$2', hash(key), slug);
      return saved ? key : null;
    },
    authorize: key => one(db, 'SELECT slug,name,self_serve AS "selfServe" FROM overline.workspaces WHERE token_hash=$1', hash(key)),
    workspace: findWorkspace,
    workspaces: () => rows(db, 'SELECT slug,name FROM overline.workspaces ORDER BY slug'),
    servers: slug => rows(db, 'SELECT id,name,history FROM overline.servers WHERE workspace=$1 ORDER BY created,id', slug),
    addServer: (slug, id, name, key) => db.transaction(async client => {
      const tenant = await one(client, 'SELECT agent_signup,server_limit FROM overline.workspaces WHERE slug=$1 FOR UPDATE', slug);
      if (!tenant.agent_signup) throw Object.assign(new Error('Agent enrollment is disabled.'), { status: 403 });
      const result = await one(client, 'SELECT count(*)::integer AS total FROM overline.servers WHERE workspace=$1', slug);
      if (result.total >= tenant.server_limit) return false;
      await client.query('INSERT INTO overline.servers(workspace,id,name,token_hash,created) VALUES ($1,$2,$3,$4,$5)',
        [slug, id, name, hash(key), Date.now()]);
      return true;
    }),
    claimServer: (code, key, since) => changed(db,
      'UPDATE overline.servers SET token_hash=$1 WHERE token_hash=$2 AND created>=$3', hash(key), hash(code), since),
    removeServer: (slug, id) => changed(db, 'DELETE FROM overline.servers WHERE workspace=$1 AND id=$2', slug, id),
    report: (key, append) => db.transaction(async client => {
      const row = await one(client, 'SELECT history FROM overline.servers WHERE token_hash=$1 FOR UPDATE', hash(key));
      if (!row) return false;
      await client.query('UPDATE overline.servers SET history=$2 WHERE token_hash=$1', [hash(key), JSON.stringify(append(row.history))]);
      return true;
    }),
    workerLastSeen: async () => (await one(db, "SELECT value FROM overline.runtime WHERE key='worker'"))?.value ?? null,
    workerSeen: now => db.query(
      "INSERT INTO overline.runtime (key,value) VALUES ('worker',$1) ON CONFLICT (key) DO UPDATE SET value=GREATEST(overline.runtime.value,EXCLUDED.value)",
      [now]
    )
  };

  return registry;
}
