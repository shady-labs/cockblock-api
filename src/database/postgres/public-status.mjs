import { day } from './query.mjs';

export function publicStatusReader({ page, all, listComponents, incidentList }) {
  return async function publicStatus(_name, now = Date.now()) {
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
  };
}
