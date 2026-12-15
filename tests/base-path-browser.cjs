// Requires Playwright on NODE_PATH and a built minihub executable as argv[2].
// Runs against disposable servers behind a proxy that preserves paths and Host.
const { chromium } = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const net = require('node:net');
const os = require('node:os');
const path = require('node:path');
const { spawn } = require('node:child_process');

const executable = path.resolve(process.argv[2] || '.tmp/minihub-base-path.exe');
const password = 'base-path-browser-password';
const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
const listen = server => new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
async function freePort() {
    const server = net.createServer();
    await listen(server);
    const port = server.address().port;
    await new Promise(resolve => server.close(resolve));
    return port;
}
async function waitForService(url, child) {
    for (let i = 0; i < 100; i++) {
        if (child.exitCode !== null) throw Error(`server exited: ${child.exitCode}`);
        try { if ((await fetch(url)).ok) return; } catch {}
        await pause(100);
    }
    throw Error('server startup timed out');
}

(async () => {
    const browserPath = process.env.BROWSER_PATH || (process.platform === 'win32' ? 'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe' : undefined);
    const browser = await chromium.launch({headless: true, ...(browserPath ? {executablePath: browserPath} : {})});
    try {
        for (const [basePath, override] of [['', false], ['/hub', false], ['/apps/chat', true]]) {
            const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'minihub-base-path-'));
            const upstreamPort = await freePort();
            fs.writeFileSync(path.join(temp, 'minihub.json'), JSON.stringify({
                server: {listenAddress: `127.0.0.1:${upstreamPort}`, basePath: override ? '/configured' : basePath},
                notifications: {osNotificationsEnabled: false},
                initialAdmin: {id: 'admin', name: '管理者', password},
            }), {mode: 0o600});
            const child = spawn(executable, ['-config', 'minihub.json', ...(override ? ['-base-path', basePath] : [])], {cwd: temp, stdio: 'ignore'});
            const paths = [], upgrades = [], failures = [], sockets = new Set();
            const proxy = http.createServer((req, res) => {
                paths.push(req.url);
                if (req.url === '/other/') { res.end('existing application'); return; }
                const forwarded = http.request({hostname: '127.0.0.1', port: upstreamPort, path: req.url, method: req.method, headers: req.headers}, response => {
                    res.writeHead(response.statusCode, response.headers);
                    response.pipe(res);
                });
                forwarded.on('error', error => { failures.push(error.message); res.destroy(); });
                req.pipe(forwarded);
            });
            proxy.on('connection', socket => { sockets.add(socket); socket.on('close', () => sockets.delete(socket)); });
            proxy.on('upgrade', (req, socket, head) => {
                upgrades.push(req.url);
                const upstream = net.connect(upstreamPort, '127.0.0.1', () => {
                    const headers = [];
                    for (let i = 0; i < req.rawHeaders.length; i += 2) headers.push(`${req.rawHeaders[i]}: ${req.rawHeaders[i + 1]}`);
                    upstream.write(`${req.method} ${req.url} HTTP/1.1\r\n${headers.join('\r\n')}\r\n\r\n`);
                    if (head.length) upstream.write(head);
                    socket.pipe(upstream).pipe(socket);
                });
                upstream.on('error', error => { failures.push(error.message); socket.destroy(); });
                socket.on('close', () => upstream.destroy());
                socket.on('error', () => upstream.destroy());
            });
            const context = await browser.newContext();
            try {
                await waitForService(`http://127.0.0.1:${upstreamPort}${basePath}/login`, child);
                await listen(proxy);
                const origin = `http://127.0.0.1:${proxy.address().port}`;
                const base = origin + basePath;
                assert.equal(await (await fetch(origin + '/other/')).text(), 'existing application');
                const login = await fetch(base + '/api/auth/login', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({userId: 'admin', password})});
                assert.equal(login.status, 200);
                const cookie = login.headers.get('set-cookie').split(';')[0];
                assert(login.headers.get('set-cookie').includes(`Path=${basePath}/;`));
                const csrf = (await login.json()).csrfToken;
                async function api(url, method = 'GET', body) {
                    const response = await fetch(base + url, {method, headers: {Cookie: cookie, 'X-CSRF-Token': csrf, 'Content-Type': 'application/json'}, ...(body ? {body: JSON.stringify(body)} : {})});
                    const text = await response.text();
                    assert(response.ok, `${method} ${url}: ${response.status} ${text}`);
                    return text ? JSON.parse(text) : null;
                }
                await api('/api/channels', 'POST', {id: 'general', name: '全体連絡', type: 'public'});
                const page = await context.newPage();
                const errors = [];
                page.on('pageerror', error => errors.push(error.message));
                page.on('response', response => { if (response.status() >= 400) failures.push(`${response.status()} ${response.url()}`); });
                await page.goto(`${base}/admin`);
                assert.equal(new URL(page.url()).pathname, basePath + '/login');
                assert.equal(new URL(page.url()).searchParams.get('next'), `${basePath}/admin`);
                await page.locator('#uid').fill('admin');
                await page.locator('#pw').fill(password);
                await page.locator('#loginButton').click();
                await page.waitForURL(url => new URL(url).pathname === basePath + '/admin');
                assert.equal((await context.cookies()).find(c => c.name === 'minihub_session').path, basePath + '/');

                await page.goto(base + '/');
                await page.waitForFunction(() => typeof S !== 'undefined' && S.me?.id === 'admin' && S.ws?.readyState === WebSocket.OPEN);
                await page.evaluate(() => select('general'));
                await page.waitForFunction(() => S.channel?.id === 'general' && !document.querySelector('#createPoll').disabled);
                await page.locator('#createPoll').click();
                await page.locator('#pollQuestion').fill('運用アンケート');
                await page.locator('#pollOptions input').nth(0).fill('A');
                await page.locator('#pollOptions input').nth(1).fill('B');
                await page.locator('#pollPublish').click();
                await page.locator('#messages .poll-card').first().waitFor();
                await page.locator('#activePolls .poll-side-item').filter({hasText: '運用アンケート'}).waitFor();
                await page.evaluate(() => document.body.append(svgIcon('folder')));
                // Admin screens live on their own page under the base path.
                const adminPage = await context.newPage();
                adminPage.on('pageerror', error => errors.push(error.message));
                adminPage.on('response', response => { if (response.status() >= 400) failures.push(`${response.status()} ${response.url()}`); });
                await adminPage.goto(`${base}/admin#webhooks`);
                await adminPage.locator('#pane-webhooks').waitFor({state: 'visible'});
                assert.equal(new URL(adminPage.url()).pathname, basePath + '/admin');
                assert.equal(new URL(await adminPage.locator('.admin-back').getAttribute('href'), origin).pathname, basePath + '/');
                await adminPage.evaluate(() => displayCreatedWebhookNotice('wh-test', 'token-test'));
                const webhookURL = await adminPage.locator('#createdWebhookURL').inputValue();
                const webhookCurl = await adminPage.locator('#createdWebhookCurl').inputValue();
                const webhookPowershell = await adminPage.locator('#createdWebhookPowershell').inputValue();
                await adminPage.close();
                const expectedWebhookURL = `${origin}${basePath}/api/webhooks/wh-test/token-test`;
                assert.equal(webhookURL, expectedWebhookURL);
                assert(webhookCurl.includes(expectedWebhookURL), `curl should include ${expectedWebhookURL}`);
                assert(webhookPowershell.includes(expectedWebhookURL), `powershell should include ${expectedWebhookURL}`);
                await api('/api/channels/general/messages', 'POST', {text: 'プロキシ経由のリアルタイム投稿'});
                await page.waitForFunction(() => S.msgs.some(m => m.text === 'プロキシ経由のリアルタイム投稿'));
                await page.evaluate(() => { window.previousSocket = S.ws; S.ws.close(); });
                await api('/api/channels/general/messages', 'POST', {text: '再接続で取得する投稿'});
                await page.waitForFunction(() => S.ws !== window.previousSocket && S.ws?.readyState === WebSocket.OPEN && S.msgs.some(m => m.text === '再接続で取得する投稿'));
                await page.locator('#logout').click();
                await page.waitForURL(base + '/login');
                assert.equal((await context.cookies()).some(c => c.name === 'minihub_session'), false);
                assert(upgrades.length >= 3 && upgrades.every(url => url === basePath + '/api/realtime'));
                assert(paths.filter(url => url !== '/other/').every(url => url.startsWith(basePath + '/')), `unprefixed request: ${paths}`);
                assert.deepEqual(errors, []);
                assert.deepEqual(failures, []);
                console.log(`PASS ${basePath || '/'}${override ? ' (CLI override)' : ''}: proxy, login return, polls, cookies, WebSocket and reconnect`);
            } finally {
                await context.close();
                for (const socket of sockets) socket.destroy();
                if (proxy.listening) await new Promise(resolve => proxy.close(resolve));
                const exited = new Promise(resolve => child.once('exit', resolve));
                child.kill();
                if (child.exitCode === null) await exited;
                const resolvedTemp = fs.realpathSync(temp);
                const tempRoot = fs.realpathSync(os.tmpdir());
                assert(path.dirname(resolvedTemp) === tempRoot && path.basename(resolvedTemp).startsWith('minihub-base-path-'), 'unsafe cleanup path');
                fs.rmSync(resolvedTemp, {recursive: true, force: true});
            }
        }
    } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
