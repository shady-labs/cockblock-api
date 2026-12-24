
import { lookup } from 'node:dns/promises';
import http from 'node:http';
import https from 'node:https';
import net from 'node:net';
import { addAbortListener } from 'node:events';

const restricted = new net.BlockList();
for (const [network, prefix] of [
  ['0.0.0.0', 8], ['10.0.0.0', 8], ['100.64.0.0', 10], ['127.0.0.0', 8], ['169.254.0.0', 16],
  ['172.16.0.0', 12], ['192.0.0.0', 24], ['192.0.2.0', 24], ['192.88.99.0', 24], ['192.168.0.0', 16],
  ['198.18.0.0', 15], ['198.51.100.0', 24], ['203.0.113.0', 24], ['224.0.0.0', 4], ['240.0.0.0', 4]
]) restricted.addSubnet(network, prefix, 'ipv4');
for (const [network, prefix] of [
  ['2001::', 23], ['2001:db8::', 32], ['2002::', 16], ['3fff::', 20]
]) restricted.addSubnet(network, prefix, 'ipv6');
const internet6 = new net.BlockList();
internet6.addSubnet('2000::', 3, 'ipv6');

export function publicAddress(address) {
  const family = net.isIP(address);
  if (family === 4) return !restricted.check(address, 'ipv4');
  if (family === 6) return internet6.check(address, 'ipv6') && !restricted.check(address, 'ipv6');
  return false;
}

export function endpoint(value) {
  const url = new URL(value);
  const host = url.hostname.replace(/^\[|\]$/g, '');
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.hash) {
    throw new Error('Use an HTTP or HTTPS URL without credentials or a fragment.');
  }
  if (net.isIP(host) && !publicAddress(host)) throw new Error('The destination must use a public IP address.');
  return url;
}

export function tcpTarget(value) {
  const parts = /^(\[[0-9a-f:]+\]|[a-z0-9.-]+):(\d+)$/i.exec(value);
  const port = Number(parts?.[2]);
  if (!parts || port < 1 || port > 65_535) throw new Error('Use a host:port or [IPv6]:port TCP address.');
  const host = parts[1].replace(/^\[|\]$/g, '');
  if (net.isIP(host) && !publicAddress(host)) throw new Error('The destination must use a public IP address.');
  if (!net.isIP(host) && host.includes(':')) throw new Error('Invalid IPv6 address.');
  return { host, port };
}

async function resolvePublic(host, signal) {
  signal.throwIfAborted();
  const ips = await new Promise((resolve, reject) => {
    const abort = addAbortListener(signal, () => reject(signal.reason));
    lookup(host, { all: true, verbatim: true }).then(resolve, reject).finally(() => abort[Symbol.dispose]());
  });
  if (!ips.length || ips.some(({ address }) => !publicAddress(address))) {
    throw new Error('The destination resolved to a restricted address.');
  }
  return ips[0];
}

export async function publicHttp(url, { signal = AbortSignal.timeout(8000), method = 'GET', body, headers } = {}) {
  const target = endpoint(url);
  const host = target.hostname.replace(/^\[|\]$/g, '');
  const { address, family } = await resolvePublic(host, signal);
  const client = target.protocol === 'https:' ? https : http;
  return new Promise((resolve, reject) => {
    const request = client.request(target, {
      method, signal, headers, agent: false, family,
      lookup: (_host, options, callback) => {
        if (options.all) callback(null, [{ address, family }]);
        else callback(null, address, family);
      }
    }, response => {
      resolve(response.statusCode);
      response.destroy();
    });
    request.once('error', reject);
    request.end(body);
  });
}

async function publicTcp(target, signal) {
  const { host, port } = tcpTarget(target);
  const { address, family } = await resolvePublic(host, signal);
  signal.throwIfAborted();
  return new Promise((resolve, reject) => {
    const socket = net.connect({ host: address, port, family });
    const abort = addAbortListener(signal, () => socket.destroy(new Error('TCP connection timed out.')));
    socket.once('close', () => abort[Symbol.dispose]());
    socket.once('error', reject);
    socket.once('connect', () => {
      socket.destroy();
      resolve();
    });
  });
}

export async function probe(monitor, now = Date.now()) {
  if (monitor.kind === 'heartbeat') {
    const expired = now > (monitor.heartbeat ?? monitor.created) + (monitor.period + monitor.timeout) * 1000;
    return {
      state: expired ? 'down' : monitor.heartbeat ? 'operational' : 'pending', latency: null,
      detail: expired ? 'Heartbeat missed' : monitor.heartbeat ? 'Heartbeat received' : 'Waiting for a heartbeat'
    };
  }
  const start = performance.now();
  const signal = AbortSignal.timeout(monitor.timeout * 1000);
  try {
    let detail;
    if (monitor.kind === 'tcp') {
      await publicTcp(monitor.target, signal);
      detail = 'TCP connection accepted';
    } else {
      const status = await publicHttp(monitor.target, { signal });
      detail = 'HTTP ' + status;
      if (status < 200 || status >= 300) return { state: 'down', latency: null, detail };
    }
    const latency = Math.round(performance.now() - start);
    return { state: monitor.slow && latency >= monitor.slow ? 'degraded' : 'operational', latency, detail };
  } catch (error) {
    const detail = signal.aborted ? 'Check timed out' : (error.code ?? error.message).slice(0, 140);
    return { state: 'down', latency: null, detail };
  }
}

export async function postDelivery(item) {
  const signal = AbortSignal.timeout(8000);
  try {
    const status = await publicHttp(item.url, {
      method: 'POST', body: item.payload, signal,
      headers: {
        'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(item.payload),
        'X-Overline-Delivery': item.id
      }
    });
    return { ok: status >= 200 && status < 300, detail: 'HTTP ' + status };
  } catch (error) {
    return { ok: false, detail: signal.aborted ? 'Delivery timed out' : (error.code ?? error.message).slice(0, 140) };
  }
}
