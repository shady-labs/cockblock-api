
import { createHash, randomBytes, randomUUID } from 'node:crypto';
import { mkdirSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { DatabaseSync } from 'node:sqlite';

const root = dirname(fileURLToPath(import.meta.url));
export const dataDirectory = resolve(process.env.OVERLINE_DATA || resolve(root, '../../../data'));
export const day = 86_400_000;
const keyHash = token => createHash('sha256').update(token).digest('hex');

function database(filename, schema) {
  mkdirSync(dataDirectory, { recursive: true });
  const connection = new DatabaseSync(resolve(dataDirectory, filename));
  connection.exec("PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON;" + schema);
  return {
    run: (query, ...args) => connection.prepare(query).run(...args),
    all: (query, ...args) => connection.prepare(query).all(...args),
    get: (query, ...args) => connection.prepare(query).get(...args),
    transaction(action) {
      connection.exec('BEGIN IMMEDIATE');
      try {
        const result = action();
        connection.exec('COMMIT');
        return result;
      } catch (error) {
        connection.exec('ROLLBACK');
        throw error;
      }
    },
    close: () => connection.close()
  };
}

export function catalog() {
  const db = database('catalog.sqlite', [
    'CREATE TABLE IF NOT EXISTS workspaces (',
    '  slug TEXT PRIMARY KEY, token_hash TEXT UNIQUE NOT NULL, name TEXT NOT NULL, created INTEGER NOT NULL',
    ');',
    'CREATE TABLE IF NOT EXISTS servers (',
    '  workspace TEXT NOT NULL REFERENCES workspaces(slug) ON DELETE CASCADE, id TEXT NOT NULL,',
    "  name TEXT NOT NULL, token_hash TEXT NOT NULL UNIQUE, created INTEGER NOT NULL, history TEXT NOT NULL DEFAULT '[]',",
    '  PRIMARY KEY (workspace,id)',
    ');',
    'CREATE TABLE IF NOT EXISTS heartbeats (',
    '  token_hash TEXT PRIMARY KEY, workspace TEXT NOT NULL REFERENCES workspaces(slug), monitor TEXT NOT NULL',
    ');',
    'CREATE INDEX IF NOT EXISTS heartbeat_monitor ON heartbeats(workspace,monitor);',
    'CREATE TABLE IF NOT EXISTS runtime (key TEXT PRIMARY KEY, value INTEGER NOT NULL);'
  ].join('\n'));
  return {
    provision(slug, name) {
      const token = 'ovl_' + randomBytes(32).toString('base64url');
      db.run('INSERT INTO workspaces VALUES (?,?,?,?)', slug, keyHash(token), name, Date.now());
      return token;
    },
    rotate(slug) {
      const token = 'ovl_' + randomBytes(32).toString('base64url');
      return db.run('UPDATE workspaces SET token_hash=? WHERE slug=?', keyHash(token), slug).changes ? token : null;
    },
    authorize: token => db.get('SELECT slug,name FROM workspaces WHERE token_hash=?', keyHash(token)),
    workspace: slug => db.get('SELECT slug,name FROM workspaces WHERE slug=?', slug),
    workspaces: () => db.all('SELECT slug,name FROM workspaces ORDER BY slug'),
    workerLastSeen: () => db.get("SELECT value FROM runtime WHERE key='worker'")?.value ?? null,
    workerSeen: time => db.run("INSERT OR REPLACE INTO runtime VALUES ('worker',?)", time),
    latestServers: slug => db.all("SELECT id,name,json_extract(history,'$[#-1]') AS sample FROM servers WHERE workspace=?", slug)
      .map(row => ({ ...row, sample: JSON.parse(row.sample) })),
    servers: slug => db.all('SELECT id,name,history FROM servers WHERE workspace=? ORDER BY created,id', slug)
      .map(row => ({ ...row, history: JSON.parse(row.history) })),
    addServer(slug, id, name, token) {
      return db.transaction(() => {
        if (db.get('SELECT count(*) AS total FROM servers WHERE workspace=?', slug).total >= 20) return false;
        db.run('INSERT INTO servers(workspace,id,name,token_hash,created) VALUES (?,?,?,?,?)', slug, id, name, keyHash(token), Date.now());
        return true;
      });
    },
    claimServer: (code, key, since) => db.run(
      'UPDATE servers SET token_hash=? WHERE token_hash=? AND created>=?', keyHash(key), keyHash(code), since
    ).changes === 1,
    removeServer: (slug, id) => db.run('DELETE FROM servers WHERE workspace=? AND id=?', slug, id).changes > 0,
    report(token, append) {
      return db.transaction(() => {
        const row = db.get('SELECT history FROM servers WHERE token_hash=?', keyHash(token));
        if (!row) return false;
        const history = append(JSON.parse(row.history));
        db.run('UPDATE servers SET history=? WHERE token_hash=?', JSON.stringify(history), keyHash(token));
        return true;
      });
    },
    heartbeat: token => db.get('SELECT workspace,monitor FROM heartbeats WHERE token_hash=?', keyHash(token)),
    addHeartbeat: (slug, id, token) => db.run('INSERT INTO heartbeats VALUES (?,?,?)', keyHash(token), slug, id),
    deleteHeartbeat: (slug, id) => db.run('DELETE FROM heartbeats WHERE workspace=? AND monitor=?', slug, id)
  };
}

function openWorkspace(slug) {
  const db = database(slug + '.workspace.sqlite', [
    'CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY,value TEXT NOT NULL);',
    'CREATE TABLE IF NOT EXISTS monitors (',
    '  id TEXT PRIMARY KEY, name TEXT NOT NULL, kind TEXT NOT NULL, target TEXT, period INTEGER NOT NULL,',
    '  timeout INTEGER NOT NULL, slow INTEGER NOT NULL, threshold INTEGER NOT NULL, published INTEGER NOT NULL,',
    "  paused INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL DEFAULT 'pending', failures INTEGER NOT NULL DEFAULT 0,",
    '  created INTEGER NOT NULL, due INTEGER NOT NULL, checked INTEGER, heartbeat INTEGER, heartbeat_hash TEXT',
    ');',
    'CREATE INDEX IF NOT EXISTS monitor_due ON monitors(due);',
    'CREATE TABLE IF NOT EXISTS checks (',
    '  monitor TEXT NOT NULL REFERENCES monitors(id) ON DELETE CASCADE, time INTEGER NOT NULL,',
    '  state TEXT NOT NULL, latency INTEGER, detail TEXT NOT NULL',
    ');',
    'CREATE INDEX IF NOT EXISTS checks_monitor_time ON checks(monitor,time);',
    'CREATE INDEX IF NOT EXISTS checks_time ON checks(time);',
    'CREATE TABLE IF NOT EXISTS incidents (',
    '  id TEXT PRIMARY KEY, monitor TEXT REFERENCES monitors(id) ON DELETE SET NULL,',
    '  title TEXT NOT NULL, impact TEXT NOT NULL, state TEXT NOT NULL, published INTEGER NOT NULL,',
    '  automatic INTEGER NOT NULL, opened INTEGER NOT NULL, resolved INTEGER',
    ');',
    'CREATE TABLE IF NOT EXISTS status_components (',
    '  id TEXT PRIMARY KEY, name TEXT NOT NULL, created INTEGER NOT NULL,',
    "  state TEXT NOT NULL CHECK (state IN ('operational', 'degraded', 'down', 'maintenance'))",
    ');',
    'CREATE TABLE IF NOT EXISTS incident_components (',
    '  incident TEXT PRIMARY KEY NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,',
    '  component TEXT NOT NULL REFERENCES status_components(id) ON DELETE CASCADE',
    ');',
    'CREATE INDEX IF NOT EXISTS incident_component ON incident_components(component);',
    'CREATE TABLE IF NOT EXISTS updates (',
    '  incident TEXT NOT NULL REFERENCES incidents(id) ON DELETE CASCADE,',
    '  time INTEGER NOT NULL, state TEXT NOT NULL, message TEXT NOT NULL',
    ');',
    'CREATE INDEX IF NOT EXISTS updates_incident ON updates(incident,time);',
    'CREATE TABLE IF NOT EXISTS subscriptions (',
    '  id TEXT PRIMARY KEY, monitor TEXT REFERENCES monitors(id) ON DELETE CASCADE, name TEXT NOT NULL,',
    "  url TEXT NOT NULL, event TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1, created INTEGER NOT NULL",
    ');',
    'CREATE TABLE IF NOT EXISTS infrastructure_alerts (',
    '  subscription TEXT PRIMARY KEY REFERENCES subscriptions(id) ON DELETE CASCADE, active TEXT NOT NULL',
    ');',
    'CREATE TABLE IF NOT EXISTS outbox (',
    '  id TEXT PRIMARY KEY, subscription TEXT NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,',
    "  event TEXT NOT NULL, payload TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'queued',",
    '  attempts INTEGER NOT NULL DEFAULT 0, due INTEGER NOT NULL, created INTEGER NOT NULL, detail TEXT',
    ');',
    'CREATE INDEX IF NOT EXISTS outbox_due ON outbox(state,due);'
  ].join('\n'));
  const monitor = id => db.get('SELECT * FROM monitors WHERE id=?', id);
  const listComponents = () => db.all('SELECT id,name,state FROM status_components ORDER BY created,id');
  const subscription = id => db.get('SELECT id,monitor,name,event,enabled,created FROM subscriptions WHERE id=?', id);
  const getSetting = (key, fallback) => db.get('SELECT value FROM settings WHERE key=?', key)?.value ?? fallback;

  function openIncident(input, now) {
    const id = randomUUID();
    db.run('INSERT INTO incidents VALUES (?,?,?,?,?,?,?,?,?)',
      id, input.monitor, input.title, input.impact, input.state, input.published,
      input.automatic ?? 0, now, input.state === 'resolved' ? now : null);
    db.run('INSERT INTO updates VALUES (?,?,?,?)', id, now, input.state, input.message);
    if (input.component) db.run('INSERT INTO incident_components VALUES (?,?)', id, input.component);
    return id;
  }

  function appendUpdate(id, state, message, now) {
    db.run('UPDATE incidents SET state=?,resolved=? WHERE id=?', state, state === 'resolved' ? now : null, id);
    db.run('INSERT INTO updates VALUES (?,?,?,?)', id, now, state, message);
  }

  function resolveAutomatic(id, now, message) {
    const incident = db.get('SELECT id FROM incidents WHERE monitor=? AND automatic=1 AND resolved IS NULL', id);
    if (incident) appendUpdate(incident.id, 'resolved', message, now);
    return incident?.id ?? null;
  }

  function enqueue(subscriptionId, event, data, now = Date.now()) {
    const id = randomUUID();
    const payload = JSON.stringify({ ...data, event, workspace: slug, deliveryId: id, time: new Date(now).toISOString() });
    db.run('INSERT INTO outbox (id,subscription,event,payload,due,created) VALUES (?,?,?,?,?,?)',
      id, subscriptionId, event, payload, now, now);
    return id;
  }

  function recordCheck(snapshot, result, now = Date.now()) {
    db.transaction(() => {
      const current = monitor(snapshot.id);
      if (!current || current.paused || current.due !== snapshot.due || current.target !== snapshot.target ||
        current.heartbeat !== snapshot.heartbeat || current.checked !== snapshot.checked) return;
      const failures = result.state === 'down' ? current.failures + 1 : 0;
      const state = result.state === 'down' && failures < current.threshold ? current.state : result.state;
      const firstFailure = state === 'down' && current.state !== 'down';
      const recovery = current.state === 'down' && ['operational', 'degraded'].includes(state);
      let due = now + current.period * 1000;
      const deadline = (current.heartbeat ?? current.created) + (current.period + current.timeout) * 1000;
      if (current.kind === 'heartbeat' && deadline >= now) due = Math.min(due, deadline + 1);
      db.run('INSERT INTO checks VALUES (?,?,?,?,?)', current.id, now, result.state, result.latency, result.detail);
      db.run('UPDATE monitors SET state=?,failures=?,due=?,checked=? WHERE id=?', state, failures, due, now, current.id);
      if (!firstFailure && !recovery) return;
      const event = firstFailure ? 'down' : 'recovery';
      const incident = firstFailure
        ? openIncident({
          monitor: current.id, title: current.name + ' is unavailable', impact: 'major', state: 'investigating',
          published: current.published, automatic: 1, message: 'Monitoring checks detected an outage.'
        }, now)
        : resolveAutomatic(current.id, now, 'Monitoring checks are passing again.');
      for (const route of db.all(
        "SELECT id FROM subscriptions WHERE enabled=1 AND (monitor IS NULL OR monitor=?) AND (event='both' OR event=?)", current.id, event
      )) {
        enqueue(route.id, event, { monitor: { id: current.id, name: current.name, type: current.kind }, incident, state, detail: result.detail }, now);
      }
    });
  }

  function incidentList(publicOnly = false) {
    return db.all(
      'SELECT i.*,ic.component FROM incidents i LEFT JOIN monitors m ON m.id=i.monitor ' +
      'LEFT JOIN incident_components ic ON ic.incident=i.id ' +
      (publicOnly ? 'WHERE i.published=1 AND (i.automatic=0 OR m.published=1) ' : '') +
      'ORDER BY i.resolved IS NOT NULL,i.opened DESC LIMIT 100'
    ).map(({ component, ...item }) => ({
      ...item, ...(component ? { component } : {}),
      updates: db.all('SELECT time,state,message FROM updates WHERE incident=? ORDER BY time DESC,rowid DESC LIMIT 30', item.id)
    }));
  }

  const pageTheme = () => getSetting('theme', getSetting('enabled', '0') === '1' ? 'graphite' : 'light');

  function publicStatus(name, now = Date.now()) {
    if (getSetting('enabled', '0') !== '1') return null;
    const components = db.all('SELECT id,name,state,paused FROM monitors WHERE published=1 ORDER BY created,id').map(item => {
      const checks = db.get(`
        SELECT 100.0 * sum(passing) / sum(total) AS uptime,
               json_group_object(bucket, 100.0 * passing / total) AS daily
        FROM (
          SELECT time / 86400000 AS bucket, count(*) AS total,
                 count(*) FILTER (WHERE state <> 'down') AS passing
          FROM checks WHERE monitor=? AND time BETWEEN ? AND ? AND state <> 'pending'
          GROUP BY bucket
        )`, item.id, now - 90 * day, now);
      return {
        id: item.id, name: item.name, state: item.paused ? 'paused' : item.state,
        uptime: checks.uptime, daily: JSON.parse(checks.daily)
      };
    });
    components.push(...listComponents().map(item => ({ ...item, uptime: null, source: 'manual' })));
    const visible = new Set(components.map(item => item.id));
    return {
      title: getSetting('title', name), description: getSetting('description', ''), theme: pageTheme(), updatedAt: new Date(now).toISOString(),
      components, incidents: incidentList(true).map(({ id, title, impact, state, opened, resolved, updates, component, monitor }) => ({
        id, title, impact, state, opened, resolved, updates,
        ...(visible.has(component ?? monitor) ? { componentId: component ?? monitor } : {})
      }))
    };
  }

  return {
    monitor, subscription, recordCheck, enqueue, incidentList, publicStatus, listComponents,
    addComponent({ name, state }) {
      return db.get('INSERT INTO status_components (id,name,state,created) VALUES (?,?,?,?) RETURNING id,name,state',
        randomUUID(), name, state, Date.now());
    },
    changeComponent: (id, { name, state }) => db.get(
      'UPDATE status_components SET name=COALESCE(?,name),state=COALESCE(?,state) WHERE id=? RETURNING id,name,state', name, state, id
    ),
    removeComponent: id => db.run('DELETE FROM status_components WHERE id=?', id).changes > 0,
    counts: () => ({
      monitors: db.get('SELECT count(*) AS n FROM monitors').n,
      subscriptions: db.get('SELECT count(*) AS n FROM subscriptions').n
    }),
    listMonitors(limit) {
      if (limit === undefined) return db.all('SELECT * FROM monitors ORDER BY created,id');
      return db.all(
        "SELECT m.*, (SELECT json_group_array(json_object('time',time,'state',state,'latency',latency)) FROM (" +
        ' SELECT time,state,latency FROM checks WHERE monitor=m.id ORDER BY time DESC LIMIT ?' +
        ')) AS recentChecks FROM monitors m ORDER BY m.created,m.id', limit
      ).map(row => ({ ...row, recentChecks: JSON.parse(row.recentChecks) }));
    },
    dueMonitors: (now, limit) => db.all('SELECT * FROM monitors WHERE paused=0 AND due<=? ORDER BY due LIMIT ?', now, limit),
    addMonitor(input, id) {
      const now = Date.now();
      db.run('INSERT INTO monitors (id,name,kind,target,period,timeout,slow,threshold,published,paused,created,due,heartbeat_hash) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)',
        id, input.name, input.kind, input.target, input.period, input.timeout, input.slow, input.threshold,
        input.published, input.paused, now, now, input.heartbeatToken ? keyHash(input.heartbeatToken) : null);
      return monitor(id);
    },
    changeMonitor(id, input) {
      return db.transaction(() => {
        const previous = monitor(id);
        if (!previous) return null;
        const now = Date.now();
        const targetChanged = previous.target !== input.target;
        db.run('UPDATE monitors SET name=?,target=?,period=?,timeout=?,slow=?,threshold=?,published=?,paused=?,due=? WHERE id=?',
          input.name, input.target, input.period, input.timeout, input.slow, input.threshold, input.published, input.paused, now, id);
        if (targetChanged) {
          db.run("UPDATE monitors SET state='pending',failures=0,checked=NULL WHERE id=?", id);
          db.run('DELETE FROM checks WHERE monitor=?', id);
          resolveAutomatic(id, now, 'The monitor target was changed.');
        }
        return monitor(id);
      });
    },
    removeMonitor: id => db.transaction(() => {
      resolveAutomatic(id, Date.now(), 'The monitor was deleted.');
      return db.run('DELETE FROM monitors WHERE id=?', id).changes;
    }),
    receiveHeartbeat(id, token) {
      const now = Date.now();
      return db.run('UPDATE monitors SET heartbeat=?,due=? WHERE id=? AND kind=? AND paused=0 AND heartbeat_hash=?',
        now, now, id, 'heartbeat', keyHash(token)).changes > 0;
    },
    checkNow: id => db.run('UPDATE monitors SET due=? WHERE id=? AND paused=0', Date.now(), id).changes > 0,
    checkHistory(id, limit, before) {
      return db.all('SELECT time,state,latency,detail FROM checks WHERE monitor=? AND time<? ORDER BY time DESC LIMIT ?', id, before, limit);
    },
    addIncident: input => db.transaction(() => {
      if (input.component && !db.get('SELECT id FROM status_components WHERE id=?', input.component)) {
        throw Object.assign(new Error('Choose a component in this workspace.'), { status: 400 });
      }
      return openIncident(input, Date.now());
    }),
    updateIncident(id, input) {
      return db.transaction(() => {
        if (!db.get('SELECT id FROM incidents WHERE id=?', id)) return false;
        appendUpdate(id, input.state, input.message, Date.now());
        return true;
      });
    },
    infrastructureAlerts: (now, evaluate, latest) => db.transaction(() => {
      const routes = db.all("SELECT id FROM subscriptions WHERE enabled=1 AND event='infrastructure'");
      if (!routes.length) return;
      const servers = latest();
      for (const { id } of routes) {
        const old = db.get('SELECT active FROM infrastructure_alerts WHERE subscription=?', id)?.active ?? '{}';
        const { active, changes } = evaluate(JSON.parse(old), servers, now);
        if (old !== JSON.stringify(active)) {
          db.run('INSERT OR REPLACE INTO infrastructure_alerts VALUES (?,?)', id, JSON.stringify(active));
        }
        for (const { event, data } of changes) enqueue(id, event, data, now);
      }
    }),
    listSubscriptions: () => db.all('SELECT id,name,monitor,event,enabled,created FROM subscriptions ORDER BY created DESC'),
    addSubscription(input) {
      const id = randomUUID();
      db.run('INSERT INTO subscriptions (id,monitor,name,url,event,created) VALUES (?,?,?,?,?,?)',
        id, input.monitor, input.name, input.url, input.event, Date.now());
      return subscription(id);
    },
    enableSubscription: (id, enabled) => db.run('UPDATE subscriptions SET enabled=? WHERE id=?', enabled, id).changes,
    deleteSubscription: id => db.run('DELETE FROM subscriptions WHERE id=?', id).changes,
    deliveries: () => db.all('SELECT id,subscription,event,state,attempts,created,detail FROM outbox ORDER BY created DESC LIMIT 100'),
    dueDeliveries: (now, limit) => db.all(
      "SELECT o.*,s.url FROM outbox o JOIN subscriptions s ON o.subscription=s.id WHERE o.state='queued' AND o.due<=? ORDER BY o.due LIMIT ?",
      now, limit
    ),
    finishDelivery(id, attempts, state, due, detail) {
      db.run('UPDATE outbox SET attempts=?,state=?,due=?,detail=? WHERE id=?', attempts, state, due, detail, id);
    },
    page: name => ({ title: getSetting('title', name), description: getSetting('description', ''), theme: pageTheme(), enabled: getSetting('enabled', '0') === '1' }),
    setPage(page) {
      db.transaction(() => {
        for (const [key, value] of Object.entries(page)) {
          db.run('INSERT OR REPLACE INTO settings VALUES (?,?)', key, String(key === 'enabled' ? Number(value) : value));
        }
      });
    },
    prune(now = Date.now()) {
      db.run('DELETE FROM checks WHERE time<?', now - 90 * day);
      db.run("DELETE FROM outbox WHERE created<? AND state<>'queued'", now - 30 * day);
    }
  };
}

export function workspacePool() {
  const stores = new Map();
  return slug => {
    if (!/^[a-z][a-z0-9-]{2,39}$/.test(slug)) throw new Error('Invalid workspace identifier');
    if (!stores.has(slug)) stores.set(slug, openWorkspace(slug));
    return stores.get(slug);
  };
}
