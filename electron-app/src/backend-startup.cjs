'use strict';
const http = require('node:http');
const net = require('node:net');
const host = '127.0.0.1';

function checkPort(port) {
    return new Promise((resolve, reject) => {
        const probe = net.createServer();
        probe.once('error', error => reject(new Error(error.code === 'EADDRINUSE'
            ? '本机端口 ' + port + ' 已被占用，请先退出其他 DocTrans 实例或检查占用进程。'
            : '本机端口 ' + port + ' 无法使用（' + error.code + '）')));
        probe.listen({host, port, exclusive:true}, () => probe.close(resolve));
    });
}

function waitForReady(child, port, log, timeout = 90000, interval = 750) {
    return new Promise((resolve, reject) => {
        let retry, request, last = '等待连接', done = false;
        const deadline = setTimeout(() => finish(new Error('Java 启动超时，' + host + ':' + port + ' 最后一次检测结果为 ' + last)), timeout);
        function finish(error, licensed) {
            if (done) return;
            done = true;
            clearTimeout(deadline);
            clearTimeout(retry);
            child.off('error', failed);
            child.off('exit', exited);
            request?.destroy();
            if (error) reject(error);
            else resolve(licensed);
        }
        function failed(error) { finish(new Error('无法启动 Java，' + error.message)); }
        function exited(code, signal) { finish(new Error('Java 在启动完成前退出（' + (signal || code) + '）。')); }
        function poll() {
            let settled = false;
            function again(reason) {
                if (settled || done) return;
                settled = true;
                if (reason !== last) log('后端就绪检测 ' + host + ':' + port + ' ' + reason);
                last = reason;
                request.destroy();
                retry = setTimeout(poll, interval);
            }
            request = http.get({host, port, path:'/api/license/status', agent:false}, res => {
                if (res.statusCode !== 200) return again('HTTP ' + res.statusCode);
                let body = '';
                res.setEncoding('utf8');
                res.on('error', err => again(err.code || err.message));
                res.on('data', data => {
                    body += data;
                    if (body.length > 65536) again('响应过大');
                });
                res.on('end', () => {
                    if (settled || done) return;
                    try {
                        const value = JSON.parse(body);
                        if ([0,200].includes(value?.code) && typeof value?.data?.licensed === 'boolean') {
                            return finish(null, value.data.licensed);
                        }
                    } catch {}
                    again('授权状态接口返回格式异常');
                });
            });
            request.on('error', err => again(err.code || err.message));
            request.setTimeout(5000, () => again('接口响应超时'));
        }
        child.once('error', failed);
        child.once('exit', exited);
        if (child.exitCode != null || child.signalCode) return exited(child.exitCode, child.signalCode);
        poll();
    });
}
module.exports = {host, checkPort, waitForReady};
