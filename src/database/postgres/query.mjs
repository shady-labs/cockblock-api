import { createHash } from 'node:crypto';
export const day = 86_400_000;
export const leaseTime = 90_000;
export const hash = value => createHash('sha256').update(value).digest('hex');
export const rows = async (db, sql, ...params) => (await db.query(sql, params)).rows;
export const one = async (db, sql, ...params) => (await rows(db, sql, ...params))[0];
export const changed = async (db, sql, ...params) => (await db.query(sql, params)).rowCount > 0;
