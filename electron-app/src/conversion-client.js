// The desktop supplies authenticated fetch. Keep the Java routes out of UI event handlers.
function createConversionClient(base, request) {
    const call = (route, options) => request(base + '/api/pdf/' + route, options);
    const post = body => ({ method: 'POST', body });
    const timeout = () => AbortSignal.timeout(15000);
    return Object.freeze({
        upload: form => call('upload', post(form)),
        submitDirectory: form => call('convert-directory', post(form)),
        directoryStatus: id => call('directory-status/' + encodeURIComponent(id), { signal: timeout() }),
        statuses: ids => call('record-statuses', {
            ...post(JSON.stringify(ids)), headers: { 'Content-Type': 'application/json' }, signal: timeout()
        }),
        cancelDirectory: () => call('cancel-convert', { method: 'POST' }),
        cancelRecords: ids => call('cancel-records?ids=' + encodeURIComponent(ids.join(',')), {
            method: 'POST', signal: timeout()
        })
    });
}
