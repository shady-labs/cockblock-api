// Run on an EMPTY local migrated database. The worker checks all due jobs.
import { strict as assert } from 'node:assert';
import { spawn } from 'node:child_process';
import { randomBytes, createHmac, randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { mkdtemp, mkdir, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import { createApi } from '../api.mjs';
import { postgresDriver, createPostgresStorage } from '../src/database/postgres/index.mjs';

const [binary, desktop] = process.argv.slice(2);
const database = process.env.OVERLINE_GO_TEST_DATABASE_URL;
const uri = new URL(database);
if (!binary || uri.hostname !== '127.0.0.1' || !uri.pathname.startsWith('/cockblock_go_test') || uri.search)
  throw new Error('Provide an isolated, empty loopback test database and Go binary.');
const db = await postgresDriver(database);
const storage = createPostgresStorage(db);
const reference = createApi(storage);
const secret = randomBytes(32).toString('base64url');
const slug = 'agent-' + randomUUID().slice(0,10);
let candidate, child, home, started = false;
try {
  assert.equal((await storage.registry.workspaces()).length, 0, 'Worker rehearsal requires an empty database');
  const key = await storage.registry.provision(slug,'Agent test');
  started = true;
  reference.listen(0,'127.0.0.1');
  await once(reference,'listening');
  const node = 'http://127.0.0.1:' + reference.address().port;
  candidate = spawn(binary, [], {
    stdio:['ignore','ignore','pipe'],
    env:{PATH:process.env.PATH, PORT:'0', OVERLINE_TICK_SECRET:secret, OVERLINE_DATABASE_URL:database,
      OVERLINE_DATABASE_CA:process.env.OVERLINE_DATABASE_CA, OVERLINE_APP_ORIGIN:'https://localhost:3443'}
  });
  const go = await Promise.race([
    new Promise(resolve => candidate.stderr.on('data', chunk => {
      const match = /"address":"(127\.0\.0\.1:\d+)"/.exec(chunk.toString());
      if (match) resolve('http://' + match[1]);
    })),
    sleep(10000,null,{ref:false}).then(()=>{throw new Error('Startup timeout')})
  ]);

  async function call(origin, path, status, token, method='GET', body) {
    const headers = {};
    if (token) headers.authorization='Bearer '+token;
    if (body) headers['content-type']='application/json';
    const res = await fetch(origin+path,{method,headers,body:JSON.stringify(body),signal:AbortSignal.timeout(15000)});
    assert.equal(res.status,status,method+' '+path.split('/').slice(0,3).join('/'));
    if (status===204 || status>=400) return;
    return res.headers.get('content-type')?.includes('application/json') ? res.json() : res.text();
  }
  assert.ok((await call(node,'/install.sh',200)) === (await call(go,'/install.sh',200)), 'installer drift');
  const servers='/v1/servers', claim='/v1/agent/claim', report='/v1/agent/report';
  const list=async(origin=go)=>(await call(origin,servers,200,key)).items;
  const machine = await call(node,servers,201,key,'POST',{name:'legacy',install:true});
  const claims = await Promise.all([1,2].map(()=>fetch(go+claim,{method:'POST',headers:{authorization:'Bearer '+machine.code}})));
  assert.deepEqual(claims.map(r=>r.status).sort(),[200,401]);
  const token = await claims.find(r=>r.status===200).text();
  assert.ok(/^ova_[a-zA-Z0-9_-]{43}$/.test(token));
  const payload = {kernel:'11',arch:'amd64',cores:8,uptime:111,cpu:32,memory:100,memoryUsed:20,disk:100,diskUsed:55,rx:9,tx:4,
    services:{docker:'ok',config:'ok',containers:[{name:'web',state:'running',health:'healthy'}],
      checks:[{name:'API',type:'tcp',latency:5,up:false,privateAddress:'not stored'}]}};
  await call(go,report,400,token,'POST',{...payload,cpu:101});
  await call(go,report,204,token,'POST',payload);
  await call(node,report,429,token,'POST',payload);
  let [first]=await list();
  assert.equal(first.state,'attention');
  assert.equal(first.history[0].os,'linux');
  assert.equal(first.history[0].services.checks[0].privateAddress,undefined);
  assert.deepEqual(await list(node),await list());
  const age=()=>db.query("UPDATE overline.servers SET history=jsonb_set(history,'{-1,time}',to_jsonb(1::bigint)) WHERE workspace=$1 AND id=$2",[slug,machine.id]);
  await age();
  assert.equal((await list())[0].state,'offline');
  await call(go,report,204,token,'POST',{...payload,os:'windows',cpu:96});
  await call(go,report,429,token,'POST',payload);
  first=(await list())[0];
  assert.equal(first.state,'warning');
  assert.equal(first.history[0].services.containers,undefined);
  assert.equal(first.history[1].os,'windows');
  assert.deepEqual(await list(node),await list());
  const expired = await call(go,servers,201,key,'POST',{name:'expired',install:true});
  await db.query('UPDATE overline.servers SET created=0 WHERE workspace=$1 AND id=$2',[slug,expired.id]);
  await call(go,claim,401,expired.code,'POST');
  await call(go,servers+'/'+expired.id,204,key,'DELETE');
  await db.query("UPDATE overline.servers SET history=(SELECT jsonb_agg(jsonb_build_object('time',n)) FROM generate_series(1,60) n) WHERE workspace=$1 AND id=$2",[slug,machine.id]);
  await call(go,report,204,token,'POST',payload);
  const capped = (await list())[0].history;
  assert.equal(capped.length,60);
  assert.equal(capped[0].time,2);
  const legacy=await call(node,servers,201,key,'POST',{name:'existing'});
  await call(go,report,204,legacy.token,'POST',{...payload,os:'darwin'});
  const fresh=await call(go,servers,201,key,'POST',{name:'new',install:true});
  const newToken=await call(node,claim,200,fresh.code,'POST');
  if(desktop && process.platform==='darwin'){
    home=await mkdtemp(join(tmpdir(),'go-agent-check-'));
    const dir=join(home,'Library','Application Support','DownBadAgent');
    await mkdir(dir,{recursive:true});
    await writeFile(join(dir,'agent.json'),JSON.stringify({Origin:go,Token:newToken,Docker:false}),{mode:0o600});
    child=spawn(desktop,['run'],{env:{HOME:home,PATH:process.env.PATH},stdio:'ignore'});
    for(let i=0;i<20;i++){
      await sleep(500);
      if((await list()).find(s=>s.id===fresh.id).history.length) break;
    }
    assert.equal((await list()).find(s=>s.id===fresh.id).history.at(-1)?.os,'darwin');
    child.kill(); child=null;
    console.log('Native agent reported over loopback without registration or startup changes.');
  } else await call(go,report,204,newToken,'POST',payload);
  await call(go,'/internal/tick',404,'wrong','POST');
  await call(go,'/internal/tick',204,secret,'POST');
  const proof=createHmac('sha256',secret).update('overline-pilot-alert-receiver:v1').digest('base64url');
  await call(go,'/internal/test-alert/'+proof,204,null,'POST');
  assert.equal((await call(go,'/health',200)).worker,'online');
  await call(go,servers+'/'+machine.id,204,key,'DELETE');
  await call(go,report,401,token,'POST',payload);
  console.log('Installer, concurrent claim, old/new tokens, OS, service history, revocation and scheduled tick passed.');
} finally {
  child?.kill();candidate?.kill();
  reference.closeAllConnections();reference.close();
  if(home) await rm(home,{recursive:true,force:true});
  if(started) {
    await db.query('DELETE FROM overline.infrastructure_alerts WHERE workspace=$1',[slug]);
    await db.query('DELETE FROM overline.workspaces WHERE slug=$1',[slug]);
  }
  await db.close();
}
