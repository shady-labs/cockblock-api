import { endpoint } from '../network.mjs';
const states = ['investigating', 'identified', 'monitoring', 'resolved'];
const componentStates = ['operational', 'degraded', 'down', 'maintenance'];
const scheduledPilot = Boolean(process.env.OVERLINE_TICK_SECRET);

class ApiError extends Error {
  constructor(status, message) {
    super(message);
    this.status = status;
  }
}
const bad = message => new ApiError(400, message);
const missing = () => new ApiError(404, 'Resource not found.');

function text(value, field, max, optional = false) {
  if (typeof value !== 'string' || value.trim().length > max || (!optional && !value.trim())) {
    throw bad(field + ' must be a string ' + (optional ? 'of up to ' : 'between 1 and ') + max + ' characters.');
  }
  return value.trim();
}

function choice(value, field, allowed) {
  if (!allowed.includes(value)) throw bad(field + ' must be one of ' + allowed.join(', ') + '.');
  return value;
}

function integer(value, field, min, max) {
  if (!Number.isInteger(value) || value < min || value > max) throw bad(field + ' must be an integer between ' + min + ' and ' + max + '.');
  return value;
}

function bit(value, field) {
  if (typeof value !== 'boolean') throw bad(field + ' must be a boolean.');
  return Number(value);
}

function urlTarget(value, field) {
  try {
    return endpoint(text(value, field, 2048)).href;
  } catch (error) {
    throw bad(error.message);
  }
}

async function monitorReference(value, db) {
  if (value == null) return null;
  if (typeof value !== 'string' || !await db.monitor(value)) throw bad('Choose a monitor in this workspace.');
  return value;
}

async function json(req) {
  if (req.headers['content-type']?.split(';')[0] !== 'application/json') {
    throw new ApiError(415, 'Send an application/json body.');
  }
  const chunks = [];
  let received = 0;
  if (Number(req.headers['content-length']) > 32_768) throw new ApiError(413, 'Body limit is 32 KiB.');
  for await (const chunk of req) {
    received += chunk.length;
    if (received > 32_768) throw new ApiError(413, 'Body limit is 32 KiB.');
    chunks.push(chunk);
  }
  try {
    const input = JSON.parse(Buffer.concat(chunks));
    if (!input || typeof input !== 'object' || Array.isArray(input)) throw new Error();
    return input;
  } catch {
    throw bad('The body must be a JSON object.');
  }
}

function send(res, status, value, type = 'application/json; charset=utf-8') {
  res.writeHead(status, {
    'Content-Type': type,
    'Cache-Control': 'no-store',
    'X-Content-Type-Options': 'nosniff',
    'Referrer-Policy': 'no-referrer',
    'Content-Security-Policy': "default-src 'none'; img-src 'self'; script-src 'self'; style-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
    ...(status === 401 ? { 'WWW-Authenticate': 'Bearer realm="overline"' } : {})
  });
  res.end(status === 204 ? undefined : type.startsWith('application/json') ? JSON.stringify(value) : value);
}


export { states, componentStates, scheduledPilot, ApiError, bad, missing, text, choice, integer, bit, urlTarget, monitorReference, json, send };
