import { createHash, randomUUID } from 'node:crypto';
import { sessionDuration } from './accounts.mjs';

const recent = 60 * 60_000;
const windowMs = 15 * 60_000;
const rows = async (client, sql, ...args) => (await client.query(sql, args)).rows;
const one = async (...args) => (await rows(...args))[0];
const reject = (status, message) => { throw Object.assign(new Error(message), { status }); };

function limit(value, max) {
  if (!Number.isInteger(value) || value < 0 || value > max) reject(400, 'Enter a valid limit.');
  return value;
}

export function createAdmin(db) {
  // Each operation checks the live role and the original passkey session, including visits.
  function authorized(token, fn) {
    if (!token) reject(401, 'Sign in to continue.');
    const hash = createHash('sha256').update(token).digest('hex');
    return db.transaction(async client => {
      const user = await one(client, `SELECT s.user_id, s.expires, a.granted, a.owner_since, u.handle
        FROM overline.app_sessions s JOIN overline.app_users u ON s.user_id=u.id
        JOIN overline.platform_admins a ON a.user_id=s.user_id
        WHERE s.token_hash=$1 AND s.expires>$2 AND NOT u.suspended`, hash, Date.now());
      if (!user) reject(403, 'Platform administrator access required.');
      const issued = Number(user.expires) - sessionDuration;
      if (issued < Math.max(Number(user.granted),Number(user.owner_since)) || Date.now()-issued >= recent) reject(401, 'Sign in again with your passkey.');
      const audit = (action, target, detail = '') => client.query(
        'INSERT INTO overline.admin_audit(id,actor,action,target,detail,created) VALUES ($1,$2,$3,$4,$5,$6)',
        [randomUUID(), user.user_id, action, target, detail, Date.now()]);
      return fn({client, user, hash, audit, until: issued + recent});
    });
  }

  return {
    check: token => authorized(token, () => true),
    overview: token => authorized(token, async ({client,user,until}) => {
      const now = Date.now();
      const users = await rows(client, `SELECT u.id,u.handle,u.name,u.created,u.suspended,
        EXISTS(SELECT 1 FROM overline.platform_admins a WHERE a.user_id=u.id) AS admin,
        EXISTS(SELECT 1 FROM overline.platform_admins a WHERE a.user_id=u.id AND a.owner_since IS NOT NULL) AS owner,
        (SELECT count(*)::int FROM overline.app_sessions s WHERE s.user_id=u.id AND s.expires>$1) AS sessions
        FROM overline.app_users u ORDER BY u.created DESC`,now);
      const workspaces = await rows(client, `SELECT w.slug,w.name,u.handle,w.page_enabled,
        coalesce(w.monitor_limit,CASE WHEN w.self_serve THEN 3 ELSE 100 END) AS monitor_limit,
        coalesce(w.hook_limit,CASE WHEN w.self_serve THEN 3 ELSE 25 END) AS hook_limit,
        w.server_limit,w.agent_signup,w.webhook_signup,
        (SELECT count(*)::int FROM overline.monitors WHERE workspace=w.slug) AS monitors,
        (SELECT count(*)::int FROM overline.servers WHERE workspace=w.slug) AS servers,
        (SELECT count(*)::int FROM overline.subscriptions WHERE workspace=w.slug) AS hooks,
        (SELECT count(*)::int FROM overline.incidents WHERE workspace=w.slug AND resolved IS NULL) AS incidents
        FROM overline.workspaces w LEFT JOIN overline.app_members m ON m.workspace=w.slug
        LEFT JOIN overline.app_users u ON u.id=m.user_id ORDER BY w.created DESC`);
      const monitors = await rows(client, `SELECT workspace,name,kind,state,paused,checked,failures
        FROM overline.monitors ORDER BY checked DESC NULLS LAST`);
      const servers = await rows(client, `SELECT workspace,name,history->-1->>'time' AS seen,
        history->-1->>'cpu' AS cpu,history->-1->>'memoryUsed' AS used,history->-1->>'memory' AS memory,
        history->-1->>'diskUsed' AS disk_used,history->-1->>'disk' AS disk
        FROM overline.servers ORDER BY workspace,name`);
      const deliveries = await rows(client, `SELECT workspace,event,state,attempts,created
        FROM overline.outbox ORDER BY created DESC LIMIT 50`);
      const audit = await rows(client, `SELECT a.action,a.target,a.detail,a.created,u.handle
        FROM overline.admin_audit a LEFT JOIN overline.app_users u ON u.id=a.actor ORDER BY a.created DESC LIMIT 100`);
      const settings = await one(client, `SELECT
        (SELECT value FROM overline.runtime WHERE key='worker') AS heartbeat,
        (SELECT value FROM overline.runtime WHERE key='account_limit') AS capacity`);
      return {users,workspaces,monitors,servers,deliveries,audit,settings,now,until,handle:user.handle,canManageAdmins:user.owner_since != null,
        worker:settings.heartbeat != null && now-Number(settings.heartbeat)<(process.env.OVERLINE_TICK_SECRET?90000:30000)};
    }),
    manage: (token, input) => authorized(token, async ({client,user,hash,audit,until}) => {
      const {action,target} = input ?? {};
      if (action === 'capacity') {
        const value = limit(input.value,10000);
        await client.query("SELECT key FROM overline.runtime WHERE key='app_signup_gate' FOR UPDATE");
        await client.query("UPDATE overline.runtime SET value=$1 WHERE key='account_limit'",[value]);
        await audit(action,'accounts',String(value));
        return {};
      }
      if (typeof target !== 'string' || !target || target.length>80) reject(400,'Choose a target.');
      if (action === 'grant-admin' || action === 'revoke-admin') {
        if (user.owner_since == null || target === user.user_id) reject(403,'Only the owner can change other accounts’ God Mode access.');
        const {result} = await one(client, 'SELECT overline.change_admin($1,$2,$3) AS result',hash,target,action==='grant-admin');
        if (result === 'denied') reject(403,'Owner access required.');
        if (result === 'missing') reject(404,'Account not found.');
        if (result === 'suspended') reject(409,'Restore this account before granting access.');
        if (result !== 'ok') reject(409,'Access already changed. Refresh the account list.');
        return {};
      }
      if (['suspend','restore','revoke'].includes(action)) {
        const subject = await one(client,'SELECT handle FROM overline.app_users WHERE id=$1 FOR UPDATE',target);
        if (!subject) reject(404,'Account not found.');
        if (await one(client,'SELECT user_id FROM overline.platform_admins WHERE user_id=$1',target)) reject(403,'Administrator accounts are protected.');
        if (action !== 'revoke') await client.query('UPDATE overline.app_users SET suspended=$2 WHERE id=$1',[target,action==='suspend']);
        if (action !== 'restore') await client.query('DELETE FROM overline.app_sessions WHERE user_id=$1',[target]);
        await audit(action,target,subject.handle);
        return {};
      }
      if (action === 'policy') {
        const {monitors,hooks,servers,agentSignup,webhookSignup} = input;
        if (typeof agentSignup !== 'boolean' || typeof webhookSignup !== 'boolean') reject(400,'Choose both feature settings.');
        const values = [limit(monitors,100),limit(hooks,25),limit(servers,100),agentSignup,webhookSignup];
        if (!await one(client,`UPDATE overline.workspaces SET monitor_limit=$2,hook_limit=$3,server_limit=$4,
          agent_signup=$5,webhook_signup=$6 WHERE slug=$1 RETURNING slug`,target,...values)) reject(404,'Workspace not found.');
        await audit(action,target,`Monitors ${monitors}, hooks ${hooks}, servers ${servers}, agents ${agentSignup}, webhooks ${webhookSignup}`);
        return {};
      }
      if (action === 'enter') {
        if (!await one(client,'SELECT slug FROM overline.workspaces WHERE slug=$1',target)) reject(404,'Workspace not found.');
        const id = randomUUID();
        await client.query('DELETE FROM overline.admin_visits WHERE expires<=$1 OR session_hash=$2',[Date.now(),hash]);
        await client.query('INSERT INTO overline.admin_visits(id,session_hash,actor,workspace,expires) VALUES ($1,$2,$3,$4,$5)',
          [id,hash,user.user_id,target,Math.min(until,Date.now()+windowMs)]);
        await audit(action,target);
        return {id};
      }
      if (action === 'exit') {
        const visit = await one(client,'DELETE FROM overline.admin_visits WHERE id=$1 AND session_hash=$2 AND actor=$3 RETURNING workspace',target,hash,user.user_id);
        if (visit) await audit(action,visit.workspace);
        return {};
      }
      reject(400,'Unknown action.');
    }),
    visit: (token,id,write) => authorized(token,async ({client,hash,user,audit}) => {
      const tenant = await one(client,`SELECT w.slug,w.name,w.self_serve AS "selfServe",v.expires
        FROM overline.admin_visits v JOIN overline.workspaces w ON w.slug=v.workspace
        WHERE v.id=$1 AND v.session_hash=$2 AND v.actor=$3 AND v.expires>$4`,
        id,hash,user.user_id,Date.now());
      if (!tenant) reject(403,'Workspace access expired. Return to God Mode.');
      if (write) await audit('workspace request',tenant.slug,write);
      return tenant;
    })
  };
}
