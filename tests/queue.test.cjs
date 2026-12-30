const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const html = require('node:fs').readFileSync(__dirname + '/../electron-app/src/index.html','utf8');
const noop = () => {};
function harness() {
    const elements = new Map();
    function element(id) {
        if (!elements.has(id)) elements.set(id, {
            value: '', style: {}, classList: {add:noop, remove:noop, toggle:noop, contains:()=>false},
            addEventListener(type, fn) { this[type] = fn; }
        });
        return elements.get(id);
    }
    const c = vm.createContext({
        document: { getElementById:element, querySelector:element }, files:[],
        isConverting:false, conversionRun:0, cancellingUpload:null, inputDirectory:null, checkInterval:null,
        API_BASE:'', console, FormData, AbortSignal, clearInterval:noop,
        setInterval(fn) { c.tick = fn; return 1; },
        updateConvertingStatus:noop, startLogPolling:noop, stopLogPolling:noop,
        showNotification:noop, showErrorReport:noop, clearErrorReport:noop,
        updateRule6Availability:noop, hideConvertingOverlay:noop
    });
    vm.runInContext(require('node:fs').readFileSync(__dirname + '/../electron-app/src/conversion-client.js','utf8'), c);
    c.conversionClient = c.createConversionClient('', (...args) => c.fetch(...args));
    for (const name of ['startConvertBtn','cancelConvertBtn','statusText','inputPath','outputPath',
        'emptyState','fileList','fileCount','clearAllBtn']) c[name] = element(name);
    c.outputPath.value = 'D:/out';
    function load(start,end) {
        const i=html.indexOf(start), j=html.indexOf(end,i);
        assert.ok(i>=0 && j>i);
        vm.runInContext(html.slice(i,j),c);
    }
    load('function qcEsc(', 'async function metaFetch');
    load("let preset = 'quick'", 'function switchOutputFormat(');
    c.updateOutputModeVisibility = noop;
    c.initPresets();
    c.selectPreset = value => element('modeChoices').change({target:{value}});
    load('async function initDefaultPaths()', '// ==================== 文件上传区域');
    load('const retryFailedBtn =', 'function removeFile(');
    load('async function convertDirectoryMode(', 'async function uploadAndConvertFile(');
    c.retry = element('retryFailedBtn').click;
    return c;
}
const response = data => ({ok:true, json: async()=>({code:200,data})});
test('all embedded scripts parse', () => {
    for(const [,src] of html.matchAll(/<script[^>]*>([\s\S]*?)<\/script>/g)) new vm.Script(src);
});
test('queued ID zero, chunking, errors and retry without rerunning successes', async () => {
    const c=harness();
    c.files=Array.from({length:503},(_,i)=>({name:i+'.pdf',i,size:20,status:'pending'}));
    c.uploadAndConvertFile=async f=>f.i===502 ? {success:false,message:'<bad>'} : {success:true,taskId:f.i};
    const counts=[];
    c.fetch=async (_,options)=>{
        const ids=JSON.parse(options.body);
        counts.push(ids.length);
        return response(ids.map(id=>({id,status:id===0?'0':id===501?'3':'2',failReason:'failed'})));
    };
    await c.convertUploadMode(c.files,'out','double');
    assert.deepEqual(counts,[500,2]);
    assert.ok(c.isConverting);
    assert.match(c.fileList.innerHTML,/&lt;bad&gt;/);
    c.fetch=async (_,opts)=>{ assert.equal(opts.body,'[0]');return response([{id:'0',status:'2'}]); };
    await c.tick();
    assert.equal(c.isConverting,false);
    c.retry();
    assert.equal(c.files.filter(f=>f.status==='pending').length,2);
    assert.equal(c.files[0].status,'completed');
});
test('missing record is never marked successful',async()=>{
    const c=harness();
    c.files=[{name:'a.png',size:10,status:'pending'}];
    c.uploadAndConvertFile=async()=>({success:true,taskId:1});
    c.fetch=async()=>response([]);
    await c.convertUploadMode(c.files,'out','double');
    for(let i=0;i<4;i++) await c.tick();
    assert.equal(c.files[0].status,'unknown');
    assert.equal(c.isConverting,false);
});
test('merge waits for the entire batch, including failed groups',async()=>{
    const c=harness();
    c.selectPreset('archive');
    c.inputDirectory='D:/in';
    c.fetch=async url=>response(url.endsWith('convert-directory') ? {taskId:'batch',fileCount:10}
        : {status:'RUNNING',success:1,failed:0,total:2});
    await c.convertDirectoryMode(c.inputDirectory,'out','merge_ofd');
    assert.ok(c.isConverting);
    c.fetch=async()=>response({status:'COMPLETED_WITH_FAILURES',success:1,failed:1,total:2});
    await c.tick();
    assert.equal(c.isConverting,false);
    assert.match(c.statusText.textContent,/失败 1 组/);
});
test('default path enables conversion and presets isolate professional settings',async()=>{
    const c=harness();
    c.outputPath.value='';
    c.window={electronAPI:{getDefaultOutputPath:async()=> 'D:/result'}};
    c.files=[{name:'scan.png',size:40,status:'pending'}];
    await c.initDefaultPaths();
    assert.equal(c.outputPath.value,'D:/result');
    assert.equal(c.startConvertBtn.disabled,false);
    assert.equal(c.getSelectedOutputMode(),'single');
    assert.equal(c.selectedFolderRule(),'0');
    c.selectPreset('hd');
    assert.equal(c.getSelectedOutputMode(),'hd');
    c.inputDirectory='D:/in';
    assert.equal(c.selectedFolderRule(),'5');
    c.selectPreset('archive');
    c.document.getElementById('folderCreateRule').value='6';
    c.document.querySelector('input[name="output_mode"]:checked').value='merge';
    assert.equal(c.getSelectedOutputMode(),'merge');
    assert.equal(c.selectedFolderRule(),'6');
    c.selectPreset('quick');
    assert.equal(c.getSelectedOutputMode(),'single');
    assert.equal(c.selectedFolderRule(),'5');
});

test('desktop adapter keeps cancellation and status requests scoped to the batch', async () => {
    const c = harness();
    const calls = [];
    c.fetch = async (url, opts) => { calls.push({url, opts}); return response([]); };
    await c.conversionClient.cancelRecords([0, 9]);
    await c.conversionClient.directoryStatus('a/b');
    await c.conversionClient.cancelDirectory();
    await c.conversionClient.statuses([0, 9]);
    assert.deepEqual(calls.map(c => c.url), [
        '/api/pdf/cancel-records?ids=0%2C9', '/api/pdf/directory-status/a%2Fb',
        '/api/pdf/cancel-convert', '/api/pdf/record-statuses'
    ]);
    assert.equal(calls[0].opts.method, 'POST');
    assert.equal(calls[3].opts.body, '[0,9]');
});

test('Studio ships three original illustrations and the live conversion adapter', () => {
    assert.equal((html.match(/class="art"/g)||[]).length, 3);
    assert.match(html, /src="\.\/conversion-client.js"/);
    for (const id of ['topTabPdf','workQueue','fileInput','startConvertBtn','modeChoices','settingsPanel']) {
        assert.equal(html.split('id="'+id+'"').length,2,id);
    }
    const loading = require('node:fs').readFileSync(__dirname + '/../electron-app/src/loading.html', 'utf8');
    assert.doesNotMatch(loading,/版本\s*\d+\./);
});
