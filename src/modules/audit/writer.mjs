import { randomUUID } from 'node:crypto';

export function auditWriter(client, actor) {
  return (action, target, detail = '') => client.query(
    'INSERT INTO overline.admin_audit(id,actor,action,target,detail,created) VALUES ($1,$2,$3,$4,$5,$6)',
    [randomUUID(), actor, action, target, detail, Date.now()]);
}
