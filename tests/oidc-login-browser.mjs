// Real-server browser test for minihub as an OpenID Provider.
// The client application is registered from the admin page (/admin#apps).
// A minimal relying party (authorization code + PKCE, client_secret_basic)
// runs inside this script; Chrome is driven over the DevTools protocol.
//   go build -o /private/tmp/minihub-oidc ./cmd/minihub
//   node tests/oidc-login-browser.mjs /private/tmp/minihub-oidc
// BROWSER_PATH selects a Chromium-based browser (default: Google Chrome on macOS).
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import net from 'node:net';
import http from 'node:http';
import crypto from 'node:crypto';
import {spawn} from 'node:child_process';
import assert from 'node:assert/strict';

const binary = process.argv[2] || '/private/tmp/minihub-oidc';
const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'minihub-oidc-'));
const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
async function freePort() {
    const server = net.createServer();
    await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
    const {port} = server.address();
    await new Promise(resolve => server.close(resolve));
    return port;
}
const hubPort = await freePort(), rpPort = await freePort();
const hub = `http://127.0.0.1:${hubPort}`, rp = `http://127.0.0.1:${rpPort}`;
const password = 'oidc-test-password';

// clients is a leftover from configurations of earlier versions: it must be
// ignored (with a warning), not registered.
fs.writeFileSync(path.join(temp, 'minihub.json'), JSON.stringify({
    version: 1,
    auth: {
        mode: 'provider',
        provider: {
            issuer: hub,
            clients: [{id: 'legacy', secretHash: '$2a$10$abcdefghijklmnopqrstuuJ0nR1E5m6nJ8Qx4YqkO7bWl8tEcV9yS', redirectUris: [rp + '/cb']}],
        },
    },
}));
// Set from the admin page once the client is registered.
let clientSecret = '';

// Minimal relying party. State lives in memory; it sets no cookies, because
// cookies are shared across ports on 127.0.0.1.
const flows = new Map();
const results = [];
let discovery;
const rpServer = http.createServer(async (req, res) => {
    const url = new URL(req.url, rp);
    const html = body => { res.writeHead(200, {'Content-Type': 'text/html; charset=utf-8'}); res.end(`<!doctype html><title>RP</title><pre id="result">${body}</pre>`); };
    try {
        if (url.pathname === '/start') {
            const state = crypto.randomBytes(16).toString('hex'), verifier = crypto.randomBytes(32).toString('base64url');
            flows.set(state, verifier);
            const authorize = new URL(discovery.authorization_endpoint);
            authorize.search = new URLSearchParams({
                response_type: 'code', client_id: 'testrp', redirect_uri: rp + '/cb', scope: 'openid profile email groups', state,
                code_challenge: crypto.createHash('sha256').update(verifier).digest('base64url'), code_challenge_method: 'S256',
            });
            res.writeHead(302, {Location: authorize.href});
            return res.end();
        }
        if (url.pathname === '/cb') {
            const state = url.searchParams.get('state'), verifier = flows.get(state);
            flows.delete(state);
            if (!verifier) throw Error('unknown state');
            if (url.searchParams.get('error')) {
                results.push({error: url.searchParams.get('error')});
                return html(JSON.stringify({error: url.searchParams.get('error')}));
            }
            const token = await fetch(discovery.token_endpoint, {
                method: 'POST',
                headers: {Authorization: 'Basic ' + Buffer.from('testrp:' + clientSecret).toString('base64'), 'Content-Type': 'application/x-www-form-urlencoded'},
                body: new URLSearchParams({grant_type: 'authorization_code', code: url.searchParams.get('code'), redirect_uri: rp + '/cb', code_verifier: verifier}),
            });
            const tokens = await token.json();
            assert.equal(token.status, 200, JSON.stringify(tokens));
            const claims = JSON.parse(Buffer.from(tokens.id_token.split('.')[1], 'base64url'));
            const userinfo = await (await fetch(discovery.userinfo_endpoint, {headers: {Authorization: 'Bearer ' + tokens.access_token}})).json();
            results.push({claims, userinfo, idToken: tokens.id_token});
            return html(JSON.stringify({sub: claims.sub}));
        }
        if (url.pathname === '/logout') {
            const end = new URL(discovery.end_session_endpoint);
            end.search = new URLSearchParams({id_token_hint: results.at(-1).idToken, post_logout_redirect_uri: rp + '/bye'});
            res.writeHead(302, {Location: end.href});
            return res.end();
        }
        if (url.pathname === '/bye') return html('signed out');
        res.writeHead(404);
        res.end();
    } catch (error) {
        results.push({failure: error.message});
        res.writeHead(500);
        res.end(error.message);
    }
});
await new Promise(resolve => rpServer.listen(rpPort, '127.0.0.1', resolve));

const app = spawn(binary, ['-addr', `127.0.0.1:${hubPort}`, '-data', path.join(temp, 'data'), '-config', path.join(temp, 'minihub.json')],
    {cwd: temp, env: {...process.env, MINIHUB_ADMIN_PASSWORD: password}, stdio: ['ignore', 'pipe', 'pipe']});
let serverLog = '';
// minihub writes its own log to data/server.log; stdout and stderr carry only startup errors.
const fileLog = () => { try { return fs.readFileSync(path.join(temp, 'data', 'server.log'), 'utf8'); } catch { return ''; } };
app.stdout.on('data', chunk => { serverLog += chunk; });
app.stderr.on('data', chunk => { serverLog += chunk; });
let chrome, cdp;

try {
    for (let i = 0; i < 100; i++) {
        try { if ((await fetch(hub + '/login')).ok) break; } catch {}
        await pause(50);
    }
    discovery = await (await fetch(hub + '/.well-known/openid-configuration')).json();
    assert.equal(discovery.issuer, hub);
    async function login(userId) {
        const response = await fetch(hub + '/api/auth/login', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({userId, password})});
        assert.equal(response.status, 200);
        return {cookie: response.headers.get('set-cookie').split(';')[0], csrf: (await response.json()).csrfToken};
    }
    async function api(session, url, method = 'GET', body) {
        const response = await fetch(hub + url, {
            method, headers: {Cookie: session.cookie, 'X-CSRF-Token': session.csrf, 'Content-Type': 'application/json'},
            ...(body ? {body: JSON.stringify(body)} : {}),
        });
        const text = await response.text();
        assert.equal(response.ok, true, `${method} ${url}: ${text}`);
        return text ? JSON.parse(text) : null;
    }
    const admin = await login('admin');
    await api(admin, '/api/groups', 'POST', {id: 'apps', name: 'アプリ利用者', kind: 'role'});
    await api(admin, '/api/groups', 'POST', {id: 'team', name: '業務係'});
    await api(admin, '/api/users', 'POST', {users: [
        {id: 'bob', name: 'Bob', password, role: 'user', groups: ['apps']},
        {id: 'carol', name: 'Carol', password, role: 'user', email: 'carol@example.lg.jp', groups: ['team']},
    ]});
    assert.deepEqual(await api(admin, '/api/admin/oidc-clients'), [], 'auth.provider.clients in the file must be ignored');
    assert.match(fileLog(), /auth\.provider\.clients in the configuration file is ignored/);

    chrome = spawn(process.env.BROWSER_PATH || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
        ['--headless=new', '--no-sandbox', '--remote-debugging-port=0', '--user-data-dir=' + path.join(temp, 'chrome'), 'about:blank'],
        {stdio: ['ignore', 'ignore', 'pipe']});
    const browserURL = await new Promise((resolve, reject) => {
        let log = '';
        const timer = setTimeout(() => reject(Error('Chrome startup timeout')), 15000);
        chrome.stderr.on('data', chunk => {
            log += chunk;
            const match = log.match(/DevTools listening on (ws:\/\/\S+)/);
            if (match) { clearTimeout(timer); resolve(match[1]); }
        });
    });
    const pages = await (await fetch('http://' + new URL(browserURL).host + '/json/list')).json();
    cdp = new WebSocket(pages.find(page => page.type === 'page').webSocketDebuggerUrl);
    await new Promise(resolve => cdp.addEventListener('open', resolve, {once: true}));
    let sequence = 0;
    const pending = new Map(), errors = [];
    cdp.addEventListener('message', event => {
        const message = JSON.parse(event.data);
        if (pending.has(message.id)) { pending.get(message.id)(message); pending.delete(message.id); }
        if (message.method === 'Runtime.exceptionThrown') errors.push(message.params.exceptionDetails);
    });
    const send = (method, params = {}) => new Promise(resolve => {
        const id = ++sequence;
        pending.set(id, resolve);
        cdp.send(JSON.stringify({id, method, params}));
    });
    const run = async expression => {
        const response = await send('Runtime.evaluate', {expression, awaitPromise: true, returnByValue: true});
        if (response.result.exceptionDetails) throw Error(JSON.stringify(response.result.exceptionDetails));
        return response.result.result.value;
    };
    const wait = async expression => {
        for (let i = 0; i < 150; i++) {
            try { if (await run(expression)) return; } catch {}
            await pause(50);
        }
        throw Error('timeout: ' + expression + ' at ' + await run('location.href').catch(() => '?'));
    };
    const signIn = async userId => {
        await wait("document.getElementById('loginForm') !== null && document.readyState === 'complete' && typeof Minihub !== 'undefined'");
        await run(`(id => { id('uid').value = ${JSON.stringify(userId)}; id('pw').value = ${JSON.stringify(password)}; id('loginForm').requestSubmit(); })(x => document.getElementById(x))`);
    };
    await send('Runtime.enable');
    await send('Network.enable');

    // Register the client application from the admin page; no restart follows.
    await send('Page.navigate', {url: hub + '/login?next=' + encodeURIComponent('/admin#apps')});
    await signIn('admin');
    await wait("location.pathname === '/admin' && typeof S !== 'undefined' && S.me?.role === 'admin' && !document.getElementById('appForm').classList.contains('hidden')");
    assert.equal(await run("document.querySelector('[data-pane-link=\"apps\"]').hidden"), false);
    await run(`(id => {
        id('appID').value = 'testrp';
        id('appName').value = 'テストRP';
        id('appDescription').value = '検証用アプリ';
        id('appRedirects').value = ${JSON.stringify(rp + '/cb')};
        id('appLogoutRedirects').value = ${JSON.stringify(rp + '/bye')};
        id('appLaunchURL').value = ${JSON.stringify(rp + '/start')};
        for (const input of id('appGroups').querySelectorAll('input[type=checkbox]')) input.checked = input.value === 'apps';
        id('appForm').requestSubmit();
    })(x => document.getElementById(x))`);
    await wait("!document.getElementById('appSecretNotice').classList.contains('hidden') && document.getElementById('createdAppSecret').value !== ''");
    assert.equal(await run("document.getElementById('createdAppID').value"), 'testrp');
    clientSecret = await run("document.getElementById('createdAppSecret').value");
    assert.match(clientSecret, /^[A-Za-z0-9_-]{43}$/);
    assert.equal(await run("location.hash"), '#apps/testrp');
    const clients = await api(admin, '/api/admin/oidc-clients');
    assert.deepEqual(clients.map(c => [c.id, c.enabled, c.allowedGroups]), [['testrp', true, ['apps']]]);
    assert.equal(JSON.stringify(clients).includes('$2'), false, 'client list must not expose the secret hash');
    await run("document.getElementById('dismissAppNotice').click()");
    await send('Network.clearBrowserCookies');

    // Direct visit to the RP: hub login names the destination, then back to the RP.
    await send('Page.navigate', {url: rp + '/start'});
    await wait("location.pathname === '/login' && document.getElementById('loginDestination') !== null");
    assert.equal(await run("document.getElementById('loginDestination').textContent.includes('テストRP')"), true);
    await signIn('bob');
    await wait(`location.origin === ${JSON.stringify(rp)} && location.pathname === '/cb'`);
    let result = results.at(-1);
    assert.equal(result.claims.sub, 'bob');
    assert.equal(result.claims.iss, hub);
    assert.deepEqual([result.claims.aud].flat(), ['testrp']);
    assert.deepEqual(result.userinfo.groups, ['apps']);
    assert.equal(result.userinfo.preferred_username, 'bob');
    assert.equal('email' in result.claims || 'email' in result.userinfo, false, 'a user without an address has no email claim');

    // The "アプリ" menu lists the client for members of allowedGroups.
    await send('Page.navigate', {url: hub + '/'});
    await wait("typeof S !== 'undefined' && S.me?.id === 'bob'");
    await wait("document.querySelector('#appLinks a') !== null");
    assert.deepEqual(await run("(a => [a.textContent.trim(), a.getAttribute('href'), a.target, a.rel])(document.querySelector('#appLinks a'))"),
        ['テストRP（新しいタブで開く）', rp + '/start', 'minihub-app-testrp', 'noopener']);

    // Single sign-on: an existing hub session returns to the RP without a login page.
    const before = results.length;
    await send('Page.navigate', {url: rp + '/start'});
    await wait(`location.origin === ${JSON.stringify(rp)} && location.pathname === '/cb'`);
    assert.equal(results.length, before + 1);
    assert.equal(results.at(-1).claims.sub, 'bob');

    // RP-initiated logout ends the hub session and returns to the registered URL.
    await send('Page.navigate', {url: rp + '/logout'});
    await wait(`location.href === ${JSON.stringify(rp + '/bye')}`);
    await send('Page.navigate', {url: hub + '/'});
    await wait("location.pathname === '/login'");

    // A user outside allowedGroups gets access_denied at the RP.
    await send('Page.navigate', {url: rp + '/start'});
    await signIn('carol');
    await wait(`location.origin === ${JSON.stringify(rp)} && location.pathname === '/cb'`);
    assert.deepEqual(results.at(-1), {error: 'access_denied'});
    await send('Page.navigate', {url: hub + '/'});
    await wait("typeof S !== 'undefined' && S.me?.id === 'carol' && S.channels !== undefined");
    assert.equal(await run("document.querySelector('#appLinks a') === null"), true);

    // Assigning carol's organization group to the role lets her sign in without adding her individually.
    await api(admin, '/api/groups/apps/groups', 'PATCH', {add: ['team'], remove: []});
    const access = await api(admin, '/api/users/carol/access');
    assert.deepEqual(access.roles, [{id: 'apps', name: 'アプリ利用者', via: ['team']}]);
    assert.deepEqual(access.apps.map(app => [app.id, app.via]), [['testrp', ['apps']]]);
    const beforeGroupSignIn = results.length;
    await send('Page.navigate', {url: rp + '/start'});
    await wait(`location.origin === ${JSON.stringify(rp)} && location.pathname === '/cb'`);
    assert.equal(results.length, beforeGroupSignIn + 1);
    assert.equal(results.at(-1).claims?.sub, 'carol', JSON.stringify(results.at(-1)));
    assert.deepEqual(results.at(-1).userinfo.groups, ['team', 'apps']);

    // Disabling the client from the admin API stops sign-in at once.
    const registered = (await api(admin, '/api/admin/oidc-clients'))[0];
    await api(admin, '/api/admin/oidc-clients/testrp', 'PUT', {...registered, enabled: false});
    await send('Page.navigate', {url: rp + '/start'});
    await wait(`location.origin === ${JSON.stringify(hub)}`);
    assert.equal(results.length, beforeGroupSignIn + 1, 'a disabled client must not receive a code');

    assert.equal(results.some(entry => entry.failure), false, JSON.stringify(results));
    assert.deepEqual(errors, []);
    assert.match(fileLog(), /audit: admin request/);
    assert.equal((serverLog + fileLog()).includes(clientSecret), false, 'server log must not contain the client secret');
    console.log('OpenID Provider browser scenarios passed (registration from the admin page, login destination, SSO, app menu, logout, access_denied, role through a group, disabling).');
} catch (error) {
    console.error(serverLog + fileLog());
    throw error;
} finally {
    cdp?.close();
    chrome?.kill();
    app.kill();
    rpServer.close();
    await pause(200);
    fs.rmSync(temp, {recursive: true, force: true});
}
