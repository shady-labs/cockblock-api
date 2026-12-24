
import { createHash, randomBytes, randomUUID } from 'node:crypto';
import { createAdmin } from './admin.mjs';
import { createAccounts } from './accounts.mjs';

const day = 86_400_000;
const leaseTime = 90_000;
const hash = value => createHash('sha256').update(value).digest('hex');
const token = () => 'ovl_' + randomBytes(32).toString('base64url');
const rows = async (db, sql, ...params) => (await db.query(sql, params)).rows;
const one = async (db, sql, ...params) => (await rows(db, sql, ...params))[0];
const changed = async (db, sql, ...params) => (await db.query(sql, params)).rowCount > 0;

export async function postgresDriver(connectionString) {
  const { Pool, types } = await import('pg');
  const url = new URL(connectionString);
  if (!['postgres:', 'postgresql:'].includes(url.protocol)) throw new Error('Provide a PostgreSQL connection URL.');
  for (const setting of ['sslmode', 'sslcert', 'sslkey', 'sslrootcert', 'ssl']) url.searchParams.delete(setting);
  const certificate = process.env.OVERLINE_DATABASE_CA?.replaceAll('\\n', '\n');
  const pool = new Pool({
    connectionString: url.href,
    ssl: { rejectUnauthorized: true, ...(certificate ? { ca: certificate } : {}) },
    max: 5,
    connectionTimeoutMillis: 8000,
    idleTimeoutMillis: 15_000,
    allowExitOnIdle: true,
    types: { getTypeParser: (oid, format) => oid === 20 && format !== 'binary' ? Number : types.getTypeParser(oid, format) }
  });
  pool.on('error', error => console.error('Database connection error.', error.code ?? error.name));
  return {
    query: (sql, parameters) => pool.query(sql, parameters),
    async transaction(action) {
      const client = await pool.connect();
      try {
        await client.query('BEGIN');
        const result = await action(client);
        await client.query('COMMIT');
        return result;
      } catch (error) {
        await client.query('ROLLBACK');
        throw error;
      } finally {
        client.release();
      }
    },
    close: () => pool.end()
  };
}

export function createPostgresStorage(db) {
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

  function workspace(slug) {
    const all = (sql, ...values) => rows(db, sql, slug, ...values);
    const get = (sql, ...values) => one(db, sql, slug, ...values);
    const write = (sql, ...values) => changed(db, sql, slug, ...values);
    const monitor = id => get('SELECT * FROM overline.monitors WHERE workspace=$1 AND id=$2', id);
    const listComponents = () => all('SELECT id,name,state FROM overline.status_components WHERE workspace=$1 ORDER BY created,id');
    const subscription = id => get(
      'SELECT id,name,monitor,event,enabled,created FROM overline.subscriptions WHERE workspace=$1 AND id=$2', id
    );

    async function lockMonitor(client, id) {
      return one(client, 'SELECT * FROM overline.monitors WHERE workspace=$1 AND id=$2 FOR UPDATE', slug, id);
    }

    async function requireCapacity(client, resource, limit) {
      const tenant = await one(client, 'SELECT self_serve,monitor_limit,hook_limit,webhook_signup FROM overline.workspaces WHERE slug=$1 FOR UPDATE', slug);
      const result = await one(client, resource === 'monitors'
        ? 'SELECT count(*)::integer AS count FROM overline.monitors WHERE workspace=$1'
        : 'SELECT count(*)::integer AS count FROM overline.subscriptions WHERE workspace=$1', slug);
      if (resource === 'subscriptions' && !tenant.webhook_signup) {
        throw Object.assign(new Error('Webhook creation is disabled.'), { status: 403 });
      }
      const override = resource === 'monitors' ? tenant.monitor_limit : tenant.hook_limit;
      const allowance = override ?? (tenant.self_serve ? 3 : limit);
      if (result.count >= allowance) throw Object.assign(new Error('This workspace has reached ' + allowance + ' ' + resource + '.'), { status: 409 });
    }

    async function openIncident(client, input, now) {
      const id = randomUUID();
      await client.query(
        'INSERT INTO overline.incidents (workspace,id,monitor,title,impact,state,published,automatic,opened,resolved) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)',
        [slug, id, input.monitor, input.title, input.impact, input.state, Boolean(input.published),
          Boolean(input.automatic), now, input.state === 'resolved' ? now : null]
      );
      await client.query(
        'INSERT INTO overline.incident_updates (workspace,incident,time,state,message) VALUES ($1,$2,$3,$4,$5)',
        [slug, id, now, input.state, input.message]
      );
      if (input.component) {
        await client.query('INSERT INTO overline.incident_components (workspace,incident,component) VALUES ($1,$2,$3)',
          [slug, id, input.component]);
      }
      return id;
    }

    async function appendUpdate(client, id, state, message, now) {
      const found = await changed(client, 'UPDATE overline.incidents SET state=$3,resolved=$4 WHERE workspace=$1 AND id=$2',
        slug, id, state, state === 'resolved' ? now : null);
      if (!found) return false;
      await client.query('INSERT INTO overline.incident_updates (workspace,incident,time,state,message) VALUES ($1,$2,$3,$4,$5)',
        [slug, id, now, state, message]);
      return true;
    }

    async function resolveAutomatic(client, id, now, message) {
      const incident = await one(client, 'SELECT id FROM overline.incidents WHERE workspace=$1 AND monitor=$2 AND automatic AND resolved IS NULL', slug, id);
      if (incident) await appendUpdate(client, incident.id, 'resolved', message, now);
      return incident?.id ?? null;
    }

    async function enqueue(client, subscriptionId, event, data, now) {
      const id = randomUUID();
      const payload = JSON.stringify({ ...data, event, workspace: slug, deliveryId: id, time: new Date(now).toISOString() });
      await client.query('INSERT INTO overline.outbox (workspace,id,subscription,event,payload,due,created) VALUES ($1,$2,$3,$4,$5,$6,$6)',
        [slug, id, subscriptionId, event, payload, now]);
      return id;
    }

    async function recordCheck(snapshot, result, now = Date.now()) {
      await db.transaction(async client => {
        const current = await lockMonitor(client, snapshot.id);
        if (!current || current.lease !== snapshot.lease) return;
        if (current.paused || current.due !== snapshot.due || current.target !== snapshot.target || current.heartbeat !== snapshot.heartbeat) {
          await client.query('UPDATE overline.monitors SET lease=NULL,lease_until=NULL WHERE workspace=$1 AND id=$2', [slug, current.id]);
          return;
        }
        const failures = result.state === 'down' ? current.failures + 1 : 0;
        const state = result.state === 'down' && failures < current.threshold ? current.state : result.state;
        const becameUnavailable = state === 'down' && current.state !== 'down';
        const recovered = current.state === 'down' && ['operational', 'degraded'].includes(state);
        let due = now + current.period * 1000;
        const heartbeatDeadline = (current.heartbeat ?? current.created) + (current.period + current.timeout) * 1000;
        if (current.kind === 'heartbeat' && heartbeatDeadline >= now) due = Math.min(due, heartbeatDeadline + 1);
        await client.query('INSERT INTO overline.checks (workspace,monitor,time,state,latency,detail) VALUES ($1,$2,$3,$4,$5,$6)',
          [slug, current.id, now, result.state, result.latency, result.detail]);
        await client.query(
          'UPDATE overline.monitors SET state=$3,failures=$4,due=$5,checked=$6,lease=NULL,lease_until=NULL WHERE workspace=$1 AND id=$2',
          [slug, current.id, state, failures, due, now]
        );
        if (!becameUnavailable && !recovered) return;
        const event = becameUnavailable ? 'down' : 'recovery';
        const incident = becameUnavailable ? await openIncident(client, {
          monitor: current.id, title: current.name + ' is unavailable', impact: 'major', state: 'investigating',
          published: current.published, automatic: true, message: 'Monitoring checks detected an outage.'
        }, now) : await resolveAutomatic(client, current.id, now, 'Monitoring checks are passing again.');
        const subscriptions = await rows(client,
          "SELECT id FROM overline.subscriptions WHERE workspace=$1 AND enabled AND (monitor IS NULL OR monitor=$2) AND (event='both' OR event=$3)",
          slug, current.id, event);
        for (const route of subscriptions) {
          await enqueue(client, route.id, event, { monitor: { id: current.id, name: current.name, type: current.kind }, incident, state, detail: result.detail }, now);
        }
      });
    }

    async function incidentList(publicOnly = false) {
      const incidents = await all(
        'SELECT i.id,i.monitor,i.title,i.impact,i.state,i.published,i.automatic,i.opened,i.resolved,ic.component,' +
        " COALESCE(u.updates,'[]'::json) AS updates FROM overline.incidents i " +
        'LEFT JOIN overline.monitors m ON m.workspace=i.workspace AND m.id=i.monitor ' +
        'LEFT JOIN overline.incident_components ic ON ic.workspace=i.workspace AND ic.incident=i.id ' +
        'LEFT JOIN LATERAL (SELECT json_agg(r ORDER BY r.time DESC,r.ordinal DESC) AS updates FROM ' +
        '(SELECT time,state,message,ordinal FROM overline.incident_updates WHERE workspace=i.workspace AND incident=i.id ORDER BY time DESC,ordinal DESC LIMIT 30) r) u ON true ' +
        'WHERE i.workspace=$1 ' + (publicOnly ? 'AND i.published AND (NOT i.automatic OR m.published) ' : '') +
        'ORDER BY i.resolved IS NOT NULL,i.opened DESC LIMIT 100'
      );
      return incidents.map(({ component, ...item }) => ({
        ...item, ...(component ? { component } : {}),
        updates: item.updates.map(({ time, state, message }) => ({ time, state, message }))
      }));
    }

    const page = () => get(
      'SELECT COALESCE(page_title,name) AS title,page_description AS description,page_enabled AS enabled,page_theme AS theme FROM overline.workspaces WHERE slug=$1'
    );

    async function publicStatus(_name, now = Date.now()) {
      const settings = await page();
      if (!settings?.enabled) return null;
      const monitored = await all(`
        SELECT m.id, m.name, CASE WHEN m.paused THEN 'paused' ELSE m.state END AS state,
               history.uptime, history.daily
        FROM overline.monitors m
        CROSS JOIN LATERAL (
          SELECT 100.0 * sum(passing) / sum(total) AS uptime,
                 json_object_agg(bucket, 100.0 * passing / total) AS daily
          FROM (
            SELECT c.time / 86400000 AS bucket, count(*) AS total,
                   count(*) FILTER (WHERE c.state <> 'down') AS passing
            FROM overline.checks c
            WHERE c.workspace = m.workspace AND c.monitor = m.id
              AND c.time BETWEEN $2 AND $3 AND c.state <> 'pending'
            GROUP BY bucket
          ) samples
        ) history
        WHERE m.workspace = $1 AND m.published ORDER BY m.created, m.id`, now - 90 * day, now);
      const components = [
        ...monitored.map(item => ({ ...item, uptime: item.uptime == null ? null : Number(item.uptime) })),
        ...(await listComponents()).map(item => ({ ...item, uptime: null, source: 'manual' }))
      ];
      const visible = new Set(components.map(item => item.id));
      return {
        title: settings.title, description: settings.description, theme: settings.theme, updatedAt: new Date(now).toISOString(),
        components,
        incidents: (await incidentList(true)).map(({ id, title, impact, state, opened, resolved, updates, component, monitor }) => ({
          id, title, impact, state, opened, resolved, updates,
          ...(visible.has(component ?? monitor) ? { componentId: component ?? monitor } : {})
        }))
      };
    }

    return {
      monitor, subscription, recordCheck, incidentList, publicStatus, page, listComponents,
      addComponent: ({ name, state }) => get(
        'INSERT INTO overline.status_components (workspace,id,name,state,created) VALUES ($1,$2,$3,$4,$5) RETURNING id,name,state',
        randomUUID(), name, state, Date.now()
      ),
      changeComponent: (id, { name, state }) => get(
        'UPDATE overline.status_components SET name=COALESCE($3,name),state=COALESCE($4,state)' +
        ' WHERE workspace=$1 AND id=$2 RETURNING id,name,state', id, name, state
      ),
      removeComponent: id => write('DELETE FROM overline.status_components WHERE workspace=$1 AND id=$2', id),
      enqueue: (id, event, data, now = Date.now()) => db.transaction(client => enqueue(client, id, event, data, now)),
      counts: () => get(
        'SELECT (SELECT count(*)::integer FROM overline.monitors WHERE workspace=$1) AS monitors,' +
        ' (SELECT count(*)::integer FROM overline.subscriptions WHERE workspace=$1) AS subscriptions'
      ),
      listMonitors(limit) {
        if (limit === undefined) return all('SELECT * FROM overline.monitors WHERE workspace=$1 ORDER BY created,id');
        return all(
          'SELECT m.*,h."recentChecks" FROM overline.monitors m CROSS JOIN LATERAL (' +
          ' SELECT COALESCE(json_agg(c ORDER BY c.time DESC),\'[]\'::json) AS "recentChecks" FROM (' +
          ' SELECT time,state,latency FROM overline.checks WHERE workspace=m.workspace AND monitor=m.id ORDER BY time DESC LIMIT $2' +
          ' ) c) h WHERE m.workspace=$1 ORDER BY m.created,m.id', limit
        );
      },
      dueMonitors: (now, limit, active = []) => all(
        'WITH ready AS (SELECT id FROM overline.monitors WHERE workspace=$1 AND NOT paused AND due<=$2' +
        ' AND (lease_until IS NULL OR lease_until<=$2) AND NOT (id=ANY($6::text[])) ORDER BY due,id LIMIT $3 FOR UPDATE SKIP LOCKED)' +
        ' UPDATE overline.monitors m SET lease=$4,lease_until=$5 FROM ready WHERE m.workspace=$1 AND m.id=ready.id RETURNING m.*',
        now, limit, randomUUID(), now + leaseTime, active
      ),
      addMonitor: (input, id) => db.transaction(async client => {
        await requireCapacity(client, 'monitors', 100);
        const now = Date.now();
        return one(client,
          'INSERT INTO overline.monitors (workspace,id,name,kind,target,period,timeout,slow,threshold,published,paused,created,due,heartbeat_hash)' +
          ' VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$12,$13) RETURNING *',
          slug, id, input.name, input.kind, input.target, input.period, input.timeout, input.slow, input.threshold,
          Boolean(input.published), Boolean(input.paused), now, input.heartbeatToken ? hash(input.heartbeatToken) : null
        );
      }),
      changeMonitor: (id, input) => db.transaction(async client => {
        const previous = await lockMonitor(client, id);
        if (!previous) return null;
        const now = Date.now();
        if (previous.target !== input.target) {
          await client.query("UPDATE overline.monitors SET state='pending',failures=0,checked=NULL WHERE workspace=$1 AND id=$2", [slug, id]);
          await client.query('DELETE FROM overline.checks WHERE workspace=$1 AND monitor=$2', [slug, id]);
          await resolveAutomatic(client, id, now, 'The monitor target was changed.');
        }
        return one(client,
          'UPDATE overline.monitors SET name=$3,target=$4,period=$5,timeout=$6,slow=$7,threshold=$8,published=$9,paused=$10,due=$11,lease=NULL,lease_until=NULL' +
          ' WHERE workspace=$1 AND id=$2 RETURNING *',
          slug, id, input.name, input.target, input.period, input.timeout, input.slow, input.threshold, Boolean(input.published), Boolean(input.paused), now
        );
      }),
      removeMonitor: id => db.transaction(async client => {
        if (!await lockMonitor(client, id)) return false;
        await resolveAutomatic(client, id, Date.now(), 'The monitor was deleted.');
        return changed(client, 'DELETE FROM overline.monitors WHERE workspace=$1 AND id=$2', slug, id);
      }),
      checkNow: id => write('UPDATE overline.monitors SET due=$3,lease=NULL,lease_until=NULL WHERE workspace=$1 AND id=$2 AND NOT paused',
        id, Date.now()),
      checkHistory: (id, limit, before) => all(
        'SELECT time,state,latency,detail FROM overline.checks WHERE workspace=$1 AND monitor=$2 AND time<$3 ORDER BY time DESC LIMIT $4',
        id, before, limit
      ),
      addIncident: input => db.transaction(async client => {
        if (input.component && !await one(client,
          'SELECT id FROM overline.status_components WHERE workspace=$1 AND id=$2 FOR KEY SHARE', slug, input.component
        )) {
          throw Object.assign(new Error('Choose a component in this workspace.'), { status: 400 });
        }
        return openIncident(client, input, Date.now());
      }),
      updateIncident: (id, input) => db.transaction(client => appendUpdate(client, id, input.state, input.message, Date.now())),
      infrastructureAlerts: (now, evaluate) => db.transaction(async client => {
        const routes = await rows(client,
          "SELECT id FROM overline.subscriptions WHERE workspace=$1 AND enabled AND event='infrastructure' ORDER BY id FOR UPDATE", slug);
        if (!routes.length) return;
        const servers = await rows(client, 'SELECT id,name,history->-1 AS sample FROM overline.servers WHERE workspace=$1 ORDER BY id', slug);
        for (const { id } of routes) {
          const old = await one(client, 'SELECT active FROM overline.infrastructure_alerts WHERE workspace=$1 AND subscription=$2', slug, id);
          const { active, changes } = evaluate(old?.active ?? {}, servers, now);
          if (changes.length || Object.keys(old?.active ?? {}).length !== Object.keys(active).length) {
            await client.query('INSERT INTO overline.infrastructure_alerts(workspace,subscription,active) VALUES ($1,$2,$3)' +
              ' ON CONFLICT (workspace,subscription) DO UPDATE SET active=excluded.active', [slug, id, JSON.stringify(active)]);
          }
          for (const { event, data } of changes) await enqueue(client, id, event, data, now);
        }
      }),
      listSubscriptions: () => all('SELECT id,name,monitor,event,enabled,created FROM overline.subscriptions WHERE workspace=$1 ORDER BY created DESC'),
      addSubscription: input => db.transaction(async client => {
        await requireCapacity(client, 'subscriptions', 25);
        return one(client,
          'INSERT INTO overline.subscriptions (workspace,id,monitor,name,url,event,created) VALUES ($1,$2,$3,$4,$5,$6,$7)' +
          ' RETURNING id,name,monitor,event,enabled,created',
          slug, randomUUID(), input.monitor, input.name, input.url, input.event, Date.now()
        );
      }),
      enableSubscription: (id, enabled) => write('UPDATE overline.subscriptions SET enabled=$3 WHERE workspace=$1 AND id=$2', id, Boolean(enabled)),
      deleteSubscription: id => write('DELETE FROM overline.subscriptions WHERE workspace=$1 AND id=$2', id),
      deliveries: () => all('SELECT id,subscription,event,state,attempts,created,detail FROM overline.outbox WHERE workspace=$1 ORDER BY created DESC LIMIT 100'),
      dueDeliveries: (now, limit) => all(
        'WITH ready AS (SELECT id FROM overline.outbox WHERE workspace=$1 AND state=\'queued\' AND due<=$2' +
        ' AND (lease_until IS NULL OR lease_until<=$2) ORDER BY due,id LIMIT $3 FOR UPDATE SKIP LOCKED),' +
        ' claimed AS (UPDATE overline.outbox o SET lease=$4,lease_until=$5 FROM ready WHERE o.workspace=$1 AND o.id=ready.id RETURNING o.*)' +
        ' SELECT claimed.*,s.url FROM claimed JOIN overline.subscriptions s ON s.workspace=claimed.workspace AND s.id=claimed.subscription',
        now, limit, randomUUID(), now + leaseTime
      ),
      finishDelivery: (id, attempts, state, due, detail, lease) => write(
        'UPDATE overline.outbox SET attempts=$3,state=$4,due=$5,detail=$6,lease=NULL,lease_until=NULL' +
        ' WHERE workspace=$1 AND id=$2 AND lease=$7', id, attempts, state, due, detail, lease
      ),
      setPage: values => write('UPDATE overline.workspaces SET page_title=$2,page_description=$3,page_enabled=$4,page_theme=$5 WHERE slug=$1',
        values.title, values.description, values.enabled, values.theme),
      prune: async (now = Date.now()) => {
        await write('DELETE FROM overline.checks WHERE workspace=$1 AND time<$2', now - 90 * day);
        await write("DELETE FROM overline.outbox WHERE workspace=$1 AND created<$2 AND state<>'queued'", now - 30 * day);
      }
    };
  }

  return {
    registry, workspace, accounts: createAccounts(db), admin: createAdmin(db),
    createMonitor: (slug, input, id) => workspace(slug).addMonitor(input, id),
    deleteMonitor: (slug, current) => workspace(slug).removeMonitor(current.id),
    receiveHeartbeat: key => changed(db, 'UPDATE overline.monitors SET heartbeat=$2,due=$2,lease=NULL,lease_until=NULL WHERE heartbeat_hash=$1 AND NOT paused',
      hash(key), Date.now())
  };
}
