const test = require('node:test');
const assert = require('node:assert/strict');
const http = require('node:http');
const {EventEmitter} = require('node:events');
const {host, checkPort, waitForReady} = require('../electron-app/src/backend-startup.cjs');

async function listen(t, handler) {
    const server = http.createServer(handler);
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    t.after(() => server.close());
    return server.address().port;
}

test('IPv4 backend accepts both activated and unactivated status after a transient error', async t => {
    assert.equal(host,'127.0.0.1');
    let n = 0;
    const port = await listen(t,(req,res)=>{
        assert.equal(req.url,'/api/license/status');
        if (++n === 1) return res.writeHead(503).end();
        res.end(JSON.stringify({code:200,data:{licensed:n>2}}));
    });
    await assert.rejects(checkPort(port), /已被占用/);
    const child = new EventEmitter();
    assert.equal(await waitForReady(child,port,()=>{},2000,10),false);
    assert.equal(await waitForReady(child,port,()=>{},2000,10),true);
    assert.equal(child.listenerCount('exit'),0);
});

test('unexpected web server cannot be mistaken for DocTrans', async t=>{
    const port = await listen(t,(_,res)=>res.end('not a status'));
    await assert.rejects(waitForReady(new EventEmitter(),port,()=>{},500,25),/格式异常/);
});

test('Java failure cancels polling without waiting for timeout',async t=>{
    const port = await listen(t,()=>{});
    const child = new EventEmitter();
    const pending = waitForReady(child,port,()=>{});
    child.emit('exit',1);
    await assert.rejects(pending,/退出（1）/);
});
